// Package builtin provides the built-in CLI plugins of bbflow: Codex, Claude Code,
// Antigravity, Pi, and Apple Foundation Models. Each one is a manifest file in the format
// of an external plugin. The server handles the managed-worktree trust
// option of Antigravity and native attachments for built-in print mode chats.
package builtin

import (
	"embed"
	"fmt"
	"slices"

	"bbflow/internal/plugin"
)

// Built-in plugin IDs.
const (
	CodexID  plugin.ID = "codex"
	ClaudeID plugin.ID = "claude"
	AgyID    plugin.ID = "agy"
	PiID     plugin.ID = "pi"
	AppleID  plugin.ID = "apple"
)

//go:embed *.json
var files embed.FS

// manifests are the built-in manifests in registration order.
var manifests = load(CodexID, ClaudeID, AgyID, PiID, AppleID)

// load reads and validates the manifest file of each ID. It panics for an invalid file.
func load(ids ...plugin.ID) []plugin.Manifest {
	out := make([]plugin.Manifest, len(ids))
	for i, id := range ids {
		data, err := files.ReadFile(string(id) + ".json")
		if err == nil {
			out[i], err = plugin.DecodeManifest(data)
		}
		if err == nil {
			err = plugin.ValidateManifest(out[i], plugin.OriginBuiltin)
		}
		if err == nil && out[i].ID != id {
			err = fmt.Errorf("the file has the ID %q", out[i].ID)
		}
		if err != nil {
			panic(fmt.Sprintf("built-in plugin %s: %v", id, err))
		}
	}
	return out
}

// Manifests returns the built-in manifests in registration order.
func Manifests() []plugin.Manifest {
	return slices.Clone(manifests)
}

// Registry builds a plugin.Registry containing all built-in plugins and the supplied
// external manifests.
func Registry(externals []plugin.Manifest) (*plugin.Registry, error) {
	return plugin.New(manifests, externals)
}
