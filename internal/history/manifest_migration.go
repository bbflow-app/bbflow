package history

import (
	"context"
	"database/sql"
	"encoding/json"

	"bbflow/internal/plugin"
)

// Format 41 converts saved version 1 manifests to version 2.
type manifestV1 struct {
	APIVersion int               `json:"apiVersion"`
	ID         plugin.ID         `json:"id"`
	Name       string            `json:"name"`
	Program    string            `json:"program"`
	Session    *sessionV1        `json:"session,omitempty"`
	Title      *titleV1          `json:"title,omitempty"`
	Models     *modelsV1         `json:"models,omitempty"`
	Usage      *plugin.UsageSpec `json:"usage,omitempty"`
}

type sessionV1 struct {
	PresetArgs   []string               `json:"presetArgs,omitempty"`
	Permissions  []permissionV1         `json:"permissions,omitempty"`
	FirstMessage *plugin.MessageArgSpec `json:"firstMessage,omitempty"`
	Inputs       []inputV1              `json:"inputs,omitempty"`
	Chat         *chatV1                `json:"chat,omitempty"`
}

type permissionV1 struct {
	Value string   `json:"value"`
	Label string   `json:"label"`
	Args  []string `json:"args,omitempty"`
}

type inputV1 struct {
	ID    plugin.InputID `json:"id"`
	Label string         `json:"label"`
	Flag  []string       `json:"flag"`
}

type chatV1 struct {
	Args    []string               `json:"args"`
	Resume  []string               `json:"resume"`
	Handoff []string               `json:"handoff,omitempty"`
	Message *plugin.MessageArgSpec `json:"message,omitempty"`
}

type titleV1 struct {
	Name          string                 `json:"name,omitempty"`
	ArgsPrefix    []string               `json:"argsPrefix,omitempty"`
	ArgsSuffix    []string               `json:"argsSuffix,omitempty"`
	Prompt        *plugin.MessageArgSpec `json:"prompt,omitempty"`
	DefaultModel  string                 `json:"defaultModel,omitempty"`
	DefaultEffort string                 `json:"defaultEffort,omitempty"`
}

type modelsV1 struct {
	Source  plugin.ModelSource `json:"source"`
	Flag    []string           `json:"flag"`
	Items   []plugin.ModelItem `json:"items,omitempty"`
	Command string             `json:"command,omitempty"`
	Format  plugin.Format      `json:"format,omitempty"`
	Effort  *effortV1          `json:"effort,omitempty"`
}

type effortV1 struct {
	Style          plugin.EffortStyle `json:"style"`
	Flag           []string           `json:"flag,omitempty"`
	DefaultChoices []string           `json:"defaultChoices,omitempty"`
}

// upgrade returns the manifest in version 2. Each command of the result has the
// text of the command of version 1: a chat turn keeps session.presetArgs before its
// options and chat.args after them. A missing chat.message becomes
// session.firstMessage, as version 1 read it.
func (v manifestV1) upgrade() plugin.Manifest {
	m := plugin.Manifest{APIVersion: 2, ID: v.ID, Name: v.Name, Program: v.Program, Usage: v.Usage}
	var model *plugin.Binding
	var effort *plugin.EffortBinding
	if v.Models != nil {
		m.Models = &plugin.ModelSpec{Source: v.Models.Source, Items: v.Models.Items, Command: v.Models.Command, Format: v.Models.Format}
		model = &plugin.Binding{Args: v.Models.Flag}
		if v.Models.Effort != nil {
			m.Models.Efforts = v.Models.Effort.DefaultChoices
			effort = &plugin.EffortBinding{Style: v.Models.Effort.Style, Args: v.Models.Effort.Flag}
		}
	}
	if s := v.Session; s != nil {
		terminal := plugin.ModeSpec{Args: s.PresetArgs, Model: model, Effort: effort, Message: s.FirstMessage}
		if len(s.Permissions) > 0 {
			terminal.Permissions = make(map[string]plugin.Binding, len(s.Permissions))
		}
		for _, permission := range s.Permissions {
			m.Permissions = append(m.Permissions, plugin.Permission{ID: permission.Value, Label: permission.Label})
			terminal.Permissions[permission.Value] = plugin.Binding{Args: permission.Args}
		}
		if len(s.Inputs) > 0 {
			terminal.Inputs = make(map[plugin.InputID]plugin.Binding, len(s.Inputs))
		}
		for _, input := range s.Inputs {
			m.Inputs = append(m.Inputs, plugin.Input{ID: input.ID, Label: input.Label})
			terminal.Inputs[input.ID] = plugin.Binding{Args: input.Flag}
		}
		m.Terminal = &plugin.TerminalSpec{ModeSpec: terminal}
		if c := s.Chat; c != nil {
			chat := terminal
			chat.ArgsSuffix = c.Args
			if c.Message != nil {
				chat.Message = c.Message
			}
			m.Chat = &plugin.ChatSpec{ModeSpec: chat, Resume: c.Resume, Handoff: c.Handoff}
		}
	}
	if t := v.Title; t != nil {
		m.Title = &plugin.TitleSpec{
			Name: t.Name, Args: t.ArgsPrefix, Model: model, Effort: effort, ArgsSuffix: t.ArgsSuffix,
			Message: t.Prompt, DefaultModel: t.DefaultModel, DefaultEffort: t.DefaultEffort,
		}
	}
	return m
}

func migrateManifests(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, "SELECT position,manifest FROM external_plugins WHERE manifest->>'apiVersion'=1")
	if err != nil {
		return err
	}
	defer rows.Close()
	converted := map[int]string{}
	for rows.Next() {
		var pos int
		var data []byte
		var old manifestV1
		if err := rows.Scan(&pos, &data); err != nil {
			return err
		}
		if err := json.Unmarshal(data, &old); err != nil {
			return err
		}
		b, err := json.Marshal(old.upgrade())
		if err != nil {
			return err
		}
		converted[pos] = string(b)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for pos, data := range converted {
		if _, err := conn.ExecContext(ctx, "UPDATE external_plugins SET manifest=? WHERE position=?", data, pos); err != nil {
			return err
		}
	}
	return nil
}
