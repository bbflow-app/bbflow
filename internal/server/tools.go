package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
)

// toolPrograms returns the program of each active plugin: the CLI path of its plugin
// tool, or the manifest's default program when the path is empty. Model lists, usage
// checks, CLI installation checks, and agent title tools run this program. A session
// runs the startup command of its tool.
func toolPrograms(settings history.Settings) map[string]string {
	programs := map[string]string{}
	for _, m := range builtin.Manifests() {
		programs[string(m.ID)] = m.Program
	}
	if reg, err := settings.Registry(); err == nil {
		for _, p := range reg.All() {
			m := p.Manifest()
			programs[string(m.ID)] = m.Program
		}
	}
	for _, tool := range settings.Tools {
		if tool.Path != "" {
			programs[tool.Type] = tool.Path
		}
	}
	return programs
}

// programs returns toolPrograms of the saved settings. Without readable settings, each
// built-in plugin has its default program.
func (s *Server) programs() map[string]string {
	var settings history.Settings
	if s.store != nil {
		settings, _ = s.store.ToolSettings()
	}
	return toolPrograms(settings)
}

// InstalledTools returns the plugin IDs whose program the server shell finds: a name on
// PATH, or a path of an executable file. It finds only the CLI. It does not tell if the
// user is signed in. Tests replace it, so that the result does not depend on the
// computer.
var InstalledTools = func(ctx context.Context, programs map[string]string) (map[string]bool, error) {
	keys := make([]string, 0, len(programs))
	for kind := range programs {
		keys = append(keys, kind)
	}
	slices.Sort(keys)
	var lines []string
	valid := map[string]bool{}
	for _, kind := range keys {
		program := programs[kind]
		id := plugin.ID(kind)
		idOK := plugin.ValidateID(id, plugin.OriginBuiltin) == nil || plugin.ValidateID(id, plugin.OriginExternal) == nil
		if !idOK || program == "" || plugin.ValidPath(program) != nil {
			continue
		}
		valid[kind] = true
		// Every program passes ValidPath (no whitespace or shell metacharacters, only
		// an optional leading ~/), and every kind passes ValidateID (lowercase ASCII,
		// digits, hyphens, and at most one slash).
		lines = append(lines, fmt.Sprintf("command -v -- %s >/dev/null 2>&1 && printf '%%s\\n' '%s'", program, kind))
	}
	if len(lines) == 0 {
		return map[string]bool{}, nil
	}
	// Each found program prints its ID, of at most 93 bytes, on one line.
	output, err := runCLI(ctx, posixShell, strings.Join(lines, "\n")+"\nexit 0", "", nil, 10*time.Second, max(4<<10, len(lines)*128))
	if err != nil {
		return nil, err
	}
	installed := map[string]bool{}
	for _, line := range strings.Fields(output) {
		if valid[line] {
			installed[line] = true
		}
	}
	return installed, nil
}

// checkTools runs the tool check of Settings.CheckTools before the server takes
// requests. It turns on the built-in tools whose CLI the server finds. A failed check turns on
// no tool and ends the check, so that each start does not wait for it again.
func (s *Server) checkTools(ctx context.Context) error {
	settings, err := s.store.ToolSettings()
	if err != nil || !settings.CheckTools {
		return err
	}
	installed, err := InstalledTools(ctx, toolPrograms(settings))
	if err != nil {
		log.Printf("tool check: %v", err)
	}
	_, err = s.store.FinishToolCheck(func(kind string) bool { return installed[kind] })
	return err
}

// shellChoice checks that Shell is on, for a new draft choice or a new terminal.
func shellChoice(settings history.Settings) error {
	if settings.ShellOff {
		return errors.New("Shell is off; turn it on in Settings, or choose another tool")
	}
	return nil
}

// enabledTool returns the tool of Settings with the ID, for a new draft choice or a new
// terminal. A tool that is off is not a choice.
func enabledTool(settings history.Settings, id string) (history.Tool, error) {
	for _, tool := range settings.Tools {
		if tool.ID != id {
			continue
		}
		if !tool.Enabled {
			return tool, fmt.Errorf("%q is off; turn it on in Settings, or choose another tool", tool.Name)
		}
		return tool, nil
	}
	return history.Tool{}, fmt.Errorf("tool no longer exists; choose Shell or a tool from Settings")
}
