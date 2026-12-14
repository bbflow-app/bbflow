package plugin

// Version 2 uses the same command bindings as a single tool in version 3.
type manifestV2 struct {
	APIVersion  int           `json:"apiVersion"`
	ID          ID            `json:"id"`
	Name        string        `json:"name"`
	Program     string        `json:"program,omitempty"`
	Models      *ModelSpec    `json:"models,omitempty"`
	Permissions []Permission  `json:"permissions,omitempty"`
	Inputs      []Input       `json:"inputs,omitempty"`
	Terminal    *TerminalSpec `json:"terminal,omitempty"`
	Chat        *ChatSpec     `json:"chat,omitempty"`
	Title       *TitleSpec    `json:"title,omitempty"`
	Usage       *UsageSpec    `json:"usage,omitempty"`
}

func (m manifestV2) upgrade() Manifest {
	return Manifest{APIVersion: CurrentAPIVersion, ID: m.ID, Name: m.Name, Program: m.Program, Models: m.Models, Permissions: m.Permissions, Inputs: m.Inputs, Terminal: m.Terminal, Chat: m.Chat, Title: m.Title, Usage: m.Usage}
}
