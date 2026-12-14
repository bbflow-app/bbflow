package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
)

func TestExecutablePluginUpdate(t *testing.T) {
	s, _ := composerServer(t)
	s.ctx = t.Context()
	s.updates.load(s.store)
	dir := t.TempDir()
	exe := filepath.Join(dir, "bbflow-work")
	manifest := func(version string) []byte {
		return []byte(fmt.Sprintf(`{"apiVersion":3,"id":"work/tools","name":"Work","executable":%q,"version":%q,"update":true,"tools":[
 {"id":"work/one","name":"One","program":"one","terminal":{"model":{"args":["--model","{model}"]}},"models":{"source":"plugin"},"usage":true},
 {"id":"work/two","name":"Two","program":"two","terminal":{"message":{"style":"positional-after-dash"}}},
 {"id":"work/three","name":"Three","program":"three","terminal":{},"title":{}}]}`, exe, version))
	}
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(exe, []byte(`#!/bin/sh
set -eu
echo "$*" >> "$0.log"
case "$*" in
 "model-list work/one") echo '{"models":[{"id":"a","name":"A"}]}' ;;
 "usage work/one") echo '{"groups":[{"windows":[{"label":"Daily","used":45}]}]}' ;;
 "update --check") cat "$0.latest" ;;
 "update --version 1.1.0") ;;
 manifest) cat "$0.next" ;;
 *) exit 1 ;;
esac
`))
	check, err := s.checkPlugin(manifest("1.0.0"))
	if err != nil || !check.Plugin.HasSession || !strings.Contains(check.Session, "Three") || check.Updates != exe+" update --check" {
		t.Fatal(check, err)
	}
	added, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifest("1.0.0"), Enable: true})
	if err != nil || !added.Added || len(added.Settings.Plugins) != 1 {
		t.Fatal(added, err)
	}
	if _, err := os.Stat(exe + ".log"); !os.IsNotExist(err) {
		t.Fatal("install ran a plugin command")
	}
	reg, settings, err := s.registry()
	if err != nil {
		t.Fatal(err)
	}
	one := reg.Get("work/one")
	if one == nil || plugin.Describe(one).PluginID != "work/tools" {
		t.Fatal("missing tool owner")
	}
	catalog, err := one.ListModels(t.Context(), CLIRunner{}, "")
	if err != nil || len(catalog.Models) != 1 {
		t.Fatal(catalog, err)
	}
	report, err := one.CheckUsage(t.Context(), CLIRunner{}, "")
	if err != nil || report.Groups[0].Windows[0].Used != 45 {
		t.Fatal(report, err)
	}
	for i, row := range settings.Tools {
		if row.Type == "work/two" {
			settings.Tools[i].Path = "/opt/custom"
		}
	}
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: []byte(`{"apiVersion":3,"id":"work/two","name":"Other","program":"other","terminal":{}}`)}); err == nil {
		t.Fatal("tool ID collision succeeded")
	}
	u := &s.updates
	u.ended(&protocol.Update{Version: "0.1.0", Available: "0.2.0", PluginAPIs: "[4]"}, nil, time.Now())
	if !strings.Contains(s.release().Offer.Warning, "Work") {
		t.Fatal(s.release())
	}
	runCheck := func(api int) protocol.PluginRelease {
		write(exe+".latest", fmt.Appendf(nil, `{"version":"1.1.0","apiVersion":%d}`, api))
		u.checkPlugins(t.Context())
		return s.release().Plugins[0]
	}
	if r := runCheck(4); !strings.Contains(r.Warning, "bbflow 0.2.0 supports it") || r.Revision != 0 {
		t.Fatal(r)
	}
	r := runCheck(3)
	if r.Available != "1.1.0" || r.Revision == 0 || !strings.Contains(r.Warning, "bbflow 0.2.0 does not support") {
		t.Fatal(r)
	}
	if err := s.startPluginUpdate(r.ID, r.Available, r.Revision+1); err == nil {
		t.Fatal("accepted stale update")
	}
	write(exe+".next", manifest("1.2.0"))
	start := func() {
		t.Helper()
		if err := s.startPluginUpdate(r.ID, r.Available, r.Revision); err != nil {
			t.Fatal(err)
		}
		s.jobs.Wait()
	}
	start()
	if failed := s.release().Plugins[0]; failed.Error == "" || failed.Version != "1.0.0" || s.plugins.Load() != 1 {
		t.Fatal(failed)
	}
	r = runCheck(3)
	noMessage := strings.Replace(string(manifest("1.1.0")), `"message":{"style":"positional-after-dash"}`, "", 1)
	write(exe+".next", []byte(noMessage))
	start()
	if failed := s.release().Plugins[0]; !strings.Contains(failed.Error, "first message") || failed.Version != "1.0.0" || s.plugins.Load() != 1 {
		t.Fatal(failed)
	}
	unchanged, err := s.store.ToolSettings()
	if err != nil || unchanged.Plugins[0].Version != "1.0.0" || unchanged.Plugins[0].Tools[1].Terminal.Message == nil {
		t.Fatal(unchanged, err)
	}
	for _, tool := range unchanged.Tools {
		if tool.Type == "work/two" && tool.FirstMessage != plugin.FirstArgument {
			t.Fatal(tool)
		}
	}
	r = runCheck(3)
	write(exe+".next", manifest("1.1.0"))
	start()
	if got := s.release().Plugins[0]; got.Version != "1.1.0" || got.Error != "" || got.Available != "" || s.plugins.Load() != 2 {
		t.Fatal(got)
	}
	reg, settings, err = s.registry()
	if err != nil || settings.PluginPath("work/two") != "/opt/custom" || reg.Get("work/three") == nil {
		t.Fatal(settings, err)
	}
	for _, row := range settings.Tools {
		if strings.HasPrefix(row.Type, "work/") && !row.Enabled {
			t.Fatal(row)
		}
	}
	if _, err = s.removePlugin("work/tools"); err != nil {
		t.Fatal(err)
	}
	reg, _, err = s.registry()
	if err != nil || reg.Get("work/two") != nil || len(s.release().Plugins) != 0 || s.release().Offer.Warning != "" {
		t.Fatal(s.release(), err)
	}
	log, _ := os.ReadFile(exe + ".log")
	if strings.Count(string(log), "update --check") != 4 || strings.Count(string(log), "update --version 1.1.0") != 3 {
		t.Fatalf("commands: %s", log)
	}
}

func TestPluginChecksAreIndependent(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "fixture")
	if err := os.WriteFile(exe, []byte(`#!/bin/sh
set -eu
test "$*" = "update --check"
echo '{"version":"1.3.0","apiVersion":3}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	s, _ := composerServer(t)
	s.ctx = t.Context()
	s.updates.load(s.store)
	for _, item := range []struct {
		name, program string
		enabled       bool
	}{
		{"offline", filepath.Join(dir, "missing"), true},
		{"manual", exe, false},
		{"ready", exe, true},
	} {
		m := fmt.Sprintf(`{"apiVersion":3,"id":"work/%s","name":%q,"version":"1.2.0","executable":%q,"update":%t,
 "tools":[{"id":"tool/%s","name":%q,"program":"work","terminal":{}}]}`, item.name, item.name, item.program, item.enabled, item.name, item.name)
		if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: []byte(m)}); err != nil {
			t.Fatal(err)
		}
	}
	s.updates.checkPlugins(t.Context())
	rows := s.release().Plugins
	if len(rows) != 2 || rows[0].ID != "work/offline" || rows[0].Error == "" || rows[1].ID != "work/ready" || rows[1].Available != "1.3.0" || rows[1].Revision == 0 {
		t.Fatal(rows)
	}
}

func TestPluginCheckFollowsOnlyItsOwnRegistration(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(fmt.Sprintf("replace=%t", replace), func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "plugin")
			write := func(path, data string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(data), 0700); err != nil {
					t.Fatal(err)
				}
			}
			write(exe, `#!/bin/sh
set -eu
if [ -f "$0.hold" ]; then
 touch "$0.started"
 while [ -f "$0.hold" ]; do sleep 0.01; done
 echo '{"version":"1.1.0","apiVersion":4}'
else
 echo '{"version":"1.1.0","apiVersion":3}'
fi
`)
			a := plugin.Manifest{ID: "work/a", Name: "A", Version: "1.0.0", Executable: exe, Update: true}
			b := a
			b.ID = "work/b"
			b.Executable = filepath.Join(dir, "other")
			write(b.Executable, "#!/bin/sh\nexit 1\n")
			var u updates
			u.setPlugins([]plugin.Manifest{b, a}, "")
			u.checkPlugins(t.Context())
			if u.current().Plugins[1].Revision == 0 {
				t.Fatal(u.current())
			}
			write(exe+".hold", "")
			done := make(chan struct{})
			go func() { defer close(done); u.checkPlugins(t.Context()) }()
			// Removing B changes the index of A while its check runs.
			deadline := time.Now().Add(5 * time.Second)
			for {
				if _, err := os.Stat(exe + ".started"); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("check did not start")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if replace {
				u.setPlugins([]plugin.Manifest{b, a}, a.ID)
			} else {
				u.setPlugins([]plugin.Manifest{a}, b.ID)
			}
			if err := os.Remove(exe + ".hold"); err != nil {
				t.Fatal(err)
			}
			<-done
			rows := u.current().Plugins
			row := rows[len(rows)-1]
			if row.ID != a.ID || row.Revision != 0 {
				t.Fatal(row)
			}
			if replace && row.Available != "" {
				t.Fatal("stale result after reinstall", row)
			}
			if !replace && !strings.Contains(row.Warning, "API 4") {
				t.Fatal("lost updated compatibility after unrelated removal", row)
			}
		})
	}
}
