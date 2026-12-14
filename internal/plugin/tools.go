package plugin

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image/png"
	"strings"

	"bbflow/internal/install"
)

// ToolSpec describes one tool of an executable plugin.
type ToolSpec struct {
	ID          ID            `json:"id"`
	Name        string        `json:"name"`
	Program     string        `json:"program,omitempty"`
	Models      *ModelSpec    `json:"models,omitempty"`
	Permissions []Permission  `json:"permissions,omitempty"`
	Inputs      []Input       `json:"inputs,omitempty"`
	Terminal    *TerminalSpec `json:"terminal,omitempty"`
	Chat        *ChatSpec     `json:"chat,omitempty"`
	Title       *TitleSpec    `json:"title,omitempty"`
	Icon        string        `json:"icon,omitempty"`
	Usage       bool          `json:"usage,omitempty"`
}

// Members resolves each tool into the command format used by the registry.
func (m Manifest) Members() []Manifest {
	if m.Tools == nil {
		return []Manifest{m}
	}
	members := make([]Manifest, 0, len(m.Tools))
	for _, t := range m.Tools {
		tool := Manifest{APIVersion: m.APIVersion, ID: t.ID, Name: t.Name, Icon: t.Icon, Program: t.Program, Terminal: t.Terminal, Chat: t.Chat, Title: t.Title, Permissions: t.Permissions, Inputs: t.Inputs, Models: t.Models, owner: m.ID, binary: m.Executable}
		if t.Models != nil && t.Models.Source == SourcePlugin {
			spec := *t.Models
			spec.Source = SourceCommand
			spec.Command = m.Executable + " model-list " + string(t.ID)
			tool.Models = &spec
		}
		if t.Usage {
			tool.Usage = &UsageSpec{Command: m.Executable + " usage " + string(t.ID)}
		}
		members = append(members, tool)
	}
	return members
}

func (m Manifest) HasSessionTool() bool {
	for _, t := range m.Members() {
		if t.HasSession() {
			return true
		}
	}
	return false
}

func (m Manifest) checkTools(p *problems, origin Origin) {
	if origin != OriginExternal || m.Program != "" || m.Icon != "" || m.Terminal != nil || m.Chat != nil || m.Title != nil || m.Models != nil || m.Usage != nil || len(m.Permissions) > 0 || len(m.Inputs) > 0 {
		p.addf("put tool fields inside tools")
	}
	if len(m.Tools) == 0 || len(m.Tools) > MaxExternalPlugins {
		p.addf("tools must contain 1 to %d tools", MaxExternalPlugins)
		return
	}
	if !install.ValidVersion(m.Version) {
		p.addf("version must have the form 1.2.3")
	}
	if m.Executable == "" || strings.HasPrefix(m.Executable, "-") || ValidPath(m.Executable) != nil {
		p.addf("executable must be a program name or an absolute path")
	}
	ids := map[ID]bool{}
	for i, t := range m.Members() {
		if ids[t.ID] {
			p.addf("duplicate tool %q", t.ID)
		}
		ids[t.ID] = true
		if spec := m.Tools[i].Models; spec != nil && (spec.Source == SourceCommand || spec.Command != "" || spec.Format != "") {
			p.addf("tools[%d].models must use static or plugin without command or format", i)
		}
		for _, err := range ManifestErrors(t, origin) {
			p.addf("tools[%d]: %w", i, err)
		}
	}
}

func validateIcon(icon string) error {
	if icon == "" {
		return nil
	}
	invalid := errors.New("icon must be a square PNG data URL up to 16 KiB and 128 pixels")
	encoded, ok := strings.CutPrefix(icon, "data:image/png;base64,")
	if !ok || len(encoded) > base64.StdEncoding.EncodedLen(16<<10) {
		return invalid
	}
	b, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(b) > 16<<10 {
		return invalid
	}
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width != c.Height || c.Width > 128 {
		return invalid
	}
	if _, err := png.Decode(bytes.NewReader(b)); err != nil {
		return invalid
	}
	return nil
}
