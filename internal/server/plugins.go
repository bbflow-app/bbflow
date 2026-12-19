package server

import (
	"context"
	"errors"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
)

// CLIRunner runs plugin commands in an empty temporary folder. ExecProgram runs
// the executable directly. Shell commands use /bin/sh. Both have time and output limits.
type CLIRunner struct{}

func (CLIRunner) ExecProgram(ctx context.Context, executable string, args, env []string, timeout time.Duration, limit int) (string, error) {
	return runProgram(ctx, plugin.ExpandTilde(executable), args, "", env, timeout, limit)
}

func (CLIRunner) Exec(ctx context.Context, command string, extraEnv []string, timeout time.Duration, limit int) (string, error) {
	return runCLI(ctx, posixShell, command, "", extraEnv, timeout, limit)
}

func (CLIRunner) ExecUntil(ctx context.Context, command, input string, done func([]byte) bool, extraEnv []string, timeout time.Duration, limit int) (string, error) {
	return runUntil(ctx, command, input, done, extraEnv, timeout, limit)
}

// registry returns the active plugin registry built from built-in plugins and the
// external manifests stored in SQLite.
func (s *Server) registry() (*plugin.Registry, history.Settings, error) {
	settings, err := s.store.ToolSettings()
	if err != nil {
		return nil, history.Settings{}, err
	}
	reg, err := settings.Registry()
	return reg, settings, err
}

// listPlugins returns descriptors for every active built-in and external plugin and the
// server's current plugin revision.
func (s *Server) listPlugins() (protocol.PluginList, error) {
	// The revision comes before the manifests, so old descriptors never get a new revision.
	revision := s.plugins.Load()
	reg, _, err := s.registry()
	if err != nil {
		return protocol.PluginList{}, err
	}
	return protocol.PluginList{Revision: revision, Plugins: reg.Descriptors()}, nil
}

// previewTool builds a startup or title command preview using the server's single Go
// command builder. Input validation errors (such as an invalid CLI path or model name)
// are returned in ToolPreview.Error so forms can show them inline.
func (s *Server) previewTool(req *protocol.Preview) (protocol.ToolPreview, error) {
	if req.TitleTool != "" {
		if req.TitleTool == "none" {
			return protocol.ToolPreview{}, nil
		}
		reg, settings, err := s.registry()
		if err != nil {
			return protocol.ToolPreview{}, err
		}
		tool, err := findTitleToolFor(reg, history.TitleChoice{
			Tool:   req.TitleTool,
			Model:  req.Model,
			Effort: req.Effort,
		}, toolPrograms(settings))
		if err != nil {
			return protocol.ToolPreview{Error: err.Error()}, nil
		}
		return protocol.ToolPreview{Command: tool.Command}, nil
	}
	reg, settings, err := s.registry()
	if err != nil {
		return protocol.ToolPreview{}, err
	}
	plug, err := history.SessionPlugin(reg, req.ToolType)
	if err != nil {
		return protocol.ToolPreview{Error: err.Error()}, nil
	}
	m := plug.Manifest()
	mode, base := m.SessionMode(req.Chat), req.Base
	switch {
	case mode == plugin.ModeChat:
		// A chat turn starts from the CLI path of the tool, as launchPrepared builds it.
		base = plugin.BaseCommand(m, mode, settings.PluginPath(m.ID))
	case base != "":
		if err := plugin.ValidateCommand(base); err != nil {
			return protocol.ToolPreview{Command: base, Error: err.Error()}, nil
		}
	default:
		if err := plugin.ValidPath(req.Path); err != nil {
			return protocol.ToolPreview{Error: err.Error()}, nil
		}
		base = plugin.BaseCommand(m, mode, req.Path)
	}
	if err := plugin.ValidateChoices(m, mode, req.Model, req.Effort, req.Permission); err != nil {
		return protocol.ToolPreview{Command: base, Error: err.Error()}, nil
	}
	// A draft can lack the value of an input until its start, so the preview shows the
	// command with the values that it has.
	inputs := plugin.FilledInputs(req.Inputs)
	if err := plugin.ValidateInputs(m, inputs, false); err != nil {
		return protocol.ToolPreview{Command: base, Error: err.Error()}, nil
	}
	command := plugin.WithChoices(m, mode, base, req.Model, req.Effort, req.Permission, inputs)
	if mode == plugin.ModeChat {
		command = chatCommand(m, command)
	}
	if err := plugin.ValidateCommand(command); err != nil {
		return protocol.ToolPreview{Command: command, Error: err.Error()}, nil
	}
	return protocol.ToolPreview{Command: command}, nil
}

// requestManifest parses the manifest of plugin-check or plugin-add as bbflow plugin
// add parses a file.
func requestManifest(data []byte) (plugin.Manifest, error) {
	if len(data) == 0 {
		return plugin.Manifest{}, errors.New("missing plugin manifest")
	}
	return plugin.ParseManifest(data)
}

// checkPlugin tells what plugin-add would do with a manifest. It saves nothing, and it
// runs no command of the manifest.
func (s *Server) checkPlugin(data []byte) (protocol.PluginCheck, error) {
	m, err := requestManifest(data)
	if err != nil {
		return protocol.PluginCheck{}, err
	}
	settings, err := s.store.ToolSettings()
	if err != nil {
		return protocol.PluginCheck{}, err
	}
	// An update keeps the CLI path of the plugin tool, so the commands use it.
	check := protocol.PluginCheck{Plugin: plugin.Describe(plugin.NewExternal(m))}
	appendLine := func(dst *string, line string) {
		if *dst != "" {
			*dst += "\n"
		}
		*dst += line
	}
	for _, tool := range m.Members() {
		path := settings.PluginPath(tool.ID)
		prefix := ""
		if m.Tools != nil {
			prefix = tool.Name + " · "
			check.Tools = append(check.Tools, plugin.Describe(plugin.NewExternal(tool)))
		}
		if tool.HasSession() {
			check.Plugin.HasSession = true
			appendLine(&check.Session, prefix+plugin.BaseCommand(tool, plugin.ModeTerminal, path))
		}
		if tool.HasTitle() {
			check.Plugin.HasTitle = true
			appendLine(&check.Title, prefix+plugin.TitleCommand(tool, path, tool.Title.DefaultModel, tool.Title.DefaultEffort))
		}
		if tool.Models != nil && tool.Models.Command != "" {
			appendLine(&check.Models, prefix+tool.Models.Command)
		}
		if tool.Usage != nil {
			check.Plugin.HasUsage = true
			appendLine(&check.Usage, prefix+tool.Usage.Command)
		}
	}
	if m.Tools != nil {
		check.Plugin.Name += " " + m.Version
		if m.Update {
			check.Updates = m.Executable + " update --check"
		}
	}
	check.Update, err = s.store.CheckPlugin(m)
	var invalid *history.InvalidDefaultsError
	if errors.As(err, &invalid) {
		check.Reset = invalid.Reason + "; reset invalid defaults to " + invalid.Reset
	} else if err != nil {
		return protocol.PluginCheck{}, err
	}
	return check, nil
}

// addPlugin installs or updates an external CLI plugin in SQLite. The new plugin revision
// drops all cached model lists and usage reports, and it tells the open views.
func (s *Server) addPlugin(req *pb.PluginAddRequest) (protocol.PluginAddResult, error) {
	m, err := requestManifest(req.Plugin)
	if err != nil {
		return protocol.PluginAddResult{}, err
	}
	if !s.updates.beginPluginChange() {
		return protocol.PluginAddResult{}, errChanging
	}
	defer s.updates.install.Unlock()
	settings, added, err := s.store.AddPlugin(m, req.Enable, req.ResetInvalidDefaults)
	if err != nil {
		return protocol.PluginAddResult{}, err
	}
	s.updates.setPlugins(settings.Plugins, m.ID)
	rev := s.plugins.Add(1)
	return protocol.PluginAddResult{
		Settings:        settings,
		Added:           added,
		PluginsRevision: rev,
	}, nil
}

// removePlugin uninstalls an external CLI plugin from SQLite. The new plugin revision
// drops all cached model lists and usage reports, and it tells the open views.
func (s *Server) removePlugin(id plugin.ID) (protocol.PluginRemoveResult, error) {
	if !s.updates.beginPluginChange() {
		return protocol.PluginRemoveResult{}, errChanging
	}
	defer s.updates.install.Unlock()
	settings, name, titleReset, err := s.store.RemovePlugin(id)
	if err != nil {
		return protocol.PluginRemoveResult{}, err
	}
	s.updates.setPlugins(settings.Plugins, id)
	rev := s.plugins.Add(1)
	return protocol.PluginRemoveResult{
		Settings:        settings,
		Name:            name,
		TitleReset:      titleReset,
		PluginsRevision: rev,
	}, nil
}
