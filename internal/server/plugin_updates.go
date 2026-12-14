package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"bbflow/internal/guard"
	"bbflow/internal/install"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
)

var errChanging = errors.New("an update or plugin change is in progress")

func (u *updates) beginPluginChange() bool {
	if !u.install.TryLock() {
		return false
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.offer != nil && u.offer.State == protocol.UpdateUpdating {
		u.install.Unlock()
		return false
	}
	return true
}

// setPlugins invalidates offers for a changed executable, even for a reinstall
// with the same version. Other plugins retain their latest check.
func (u *updates) setPlugins(manifests []plugin.Manifest, changed plugin.ID) {
	u.mu.Lock()
	defer u.mu.Unlock()
	// Each new registration gets a distinct pointer, even at the same version.
	// Checks keep their snapshot until they finish.
	old := u.managed
	u.managed = make(map[plugin.ID]*plugin.Manifest)
	u.manifests = manifests
	previous := u.plugins
	u.plugins = nil
	for _, m := range manifests {
		if !m.Update {
			continue
		}
		row := protocol.PluginRelease{ID: m.ID, Name: m.Name, Version: m.Version}
		if i := pluginIndex(previous, m.ID); i >= 0 && m.ID != changed {
			row = previous[i]
			u.managed[m.ID] = old[m.ID]
		} else {
			u.managed[m.ID] = &m
		}
		u.plugins = append(u.plugins, row)
	}
	if u.offer != nil {
		warning := plugin.Compatibility(manifests, u.offer.PluginAPIs)
		if warning != u.offer.Warning {
			u.offers++
			u.offer.Warning = warning
			u.offer.Revision = u.offers
		}
	}
	u.notify()
}

func pluginIndex(rows []protocol.PluginRelease, id plugin.ID) int {
	return slices.IndexFunc(rows, func(row protocol.PluginRelease) bool { return row.ID == id })
}

func (u *updates) hasPlugins() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.plugins) > 0
}

func (u *updates) checkPlugins(ctx context.Context) {
	u.mu.Lock()
	managed := u.managed
	u.mu.Unlock()
	var wg sync.WaitGroup
	for _, m := range managed {
		wg.Add(1)
		guard.Go("plugin update check", func() {
			defer wg.Done()
			u.mu.Lock()
			i := pluginIndex(u.plugins, m.ID)
			skip := u.managed[m.ID] != m || i < 0 || u.plugins[i].Updating
			u.mu.Unlock()
			if skip {
				return
			}
			row := checkPluginRelease(ctx, *m)
			u.mu.Lock()
			defer u.mu.Unlock()
			i = pluginIndex(u.plugins, m.ID)
			if u.managed[m.ID] != m || i < 0 || u.plugins[i].Updating {
				return
			}
			if row.Available != "" && row.Warning == "" {
				old := u.plugins[i]
				if old.Available == row.Available && old.Revision != 0 {
					row.Revision = old.Revision
				} else {
					u.offers++
					row.Revision = u.offers
				}
			}
			u.plugins[i] = row
		})
	}
	wg.Wait()
}

func checkPluginRelease(ctx context.Context, m plugin.Manifest) protocol.PluginRelease {
	row := protocol.PluginRelease{ID: m.ID, Name: m.Name, Version: m.Version}
	const limit = 4096
	out, err := (CLIRunner{}).ExecProgram(ctx, m.Executable, []string{"update", "--check"}, nil, 15*time.Second, limit+1)
	var latest struct {
		Version string `json:"version"`
		API     int    `json:"apiVersion"`
	}
	switch {
	case err != nil:
		row.Error = err.Error()
	case len(out) > limit || json.Unmarshal([]byte(out), &latest) != nil || !install.ValidVersion(latest.Version) || latest.API <= 0:
		row.Error = "Expected a version and apiVersion from update --check."
	case install.Newer(latest.Version, m.Version):
		row.Available = latest.Version
		row.AvailableAPI = latest.API
		if latest.API != plugin.CurrentAPIVersion {
			row.Warning = fmt.Sprintf("This release needs plugin API %d. This bbflow supports executable plugins on API %d.", latest.API, plugin.CurrentAPIVersion)
		}
	}
	return row
}

func (s *Server) startPluginUpdate(id plugin.ID, version string, revision int64) error {
	u := &s.updates
	if !u.beginPluginChange() {
		return errChanging
	}
	u.mu.Lock()
	i := pluginIndex(u.plugins, id)
	m := u.managed[id]
	if m == nil || i < 0 || revision == 0 || u.plugins[i].Revision != revision || u.plugins[i].Available != version || u.checking {
		u.mu.Unlock()
		u.install.Unlock()
		return errors.New("the plugin offer changed or a check is running. Check for updates again")
	}
	u.plugins[i].Updating = true
	u.mu.Unlock()
	s.jobs.Add(1)
	guard.Go("plugin update", func() {
		defer s.jobs.Done()
		defer u.install.Unlock()
		var err error
		if failure := guard.Run("install plugin", func() { err = s.installPluginVersion(*m, version) }); failure != nil {
			err = failure
		}
		if err != nil {
			u.mu.Lock()
			u.plugins[i] = protocol.PluginRelease{ID: id, Name: m.Name, Version: m.Version, Error: fmt.Sprintf("Update failed. The executable may have changed. bbflow kept the previous settings. %v", err)}
			u.mu.Unlock()
		}
	})
	return nil
}

func (s *Server) installPluginVersion(m plugin.Manifest, version string) error {
	runner := CLIRunner{}
	if _, err := runner.ExecProgram(s.ctx, m.Executable, []string{"update", "--version", version}, nil, 5*time.Minute, 4096); err != nil {
		return err
	}
	out, err := runner.ExecProgram(s.ctx, m.Executable, []string{"manifest"}, nil, 15*time.Second, plugin.MaxManifestBytes+1)
	if err != nil {
		return err
	}
	next, err := plugin.ParseManifest([]byte(out))
	if err != nil {
		return err
	}
	if next.ID != m.ID || next.Version != version || next.Executable != m.Executable {
		return fmt.Errorf("expected plugin %s %s from %s", m.ID, version, m.Executable)
	}
	settings, _, err := s.store.AddPlugin(next, false, false)
	if err != nil {
		return err
	}
	s.updates.setPlugins(settings.Plugins, m.ID)
	s.plugins.Add(1)
	return nil
}
