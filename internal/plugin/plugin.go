// Package plugin defines the CLI plugin contract, manifest validation, command builder,
// and registry shared by built-in and external agent CLIs.
package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// CurrentAPIVersion is the manifest schema version that bbflow reads and saves.
const CurrentAPIVersion = 3

// FirstMessage choices for a tool: give the draft message to the CLI at the start, or
// keep it in the message editor for the user to send. FirstArgument gives the message
// in the startup command, or with the startup step of the manifest that types it.
const (
	FirstArgument = "argument"
	FirstManual   = "manual"
)

// ID identifies a CLI plugin. Built-in plugin IDs are bare lowercase slugs without a
// slash (such as "codex", "claude", "agy", "apple"). External plugin IDs use the
// namespaced form "<namespace>/<name>" (such as "community/code-puppy").
type ID string

// Origin tells where a tool or plugin comes from.
type Origin string

const (
	OriginBuiltin  Origin = "builtin"
	OriginExternal Origin = "external"
)

// InputID identifies a launch input of a plugin, such as "issue". It is unique in its
// manifest.
type InputID string

// ModelSource tells how a plugin supplies its model list.
type ModelSource string

const (
	SourceStatic  ModelSource = "static"
	SourceCommand ModelSource = "command"
	SourcePlugin  ModelSource = "plugin"
)

// Mode is one kind of command that bbflow builds from a manifest. Each mode has its
// own arguments and its own bindings of the choices.
type Mode string

const (
	// ModeTerminal is the startup command of an interactive terminal.
	ModeTerminal Mode = "terminal"
	// ModeChat is the command of one turn of a chat session.
	ModeChat Mode = "chat"
	// ModeTitle is the automatic title command.
	ModeTitle Mode = "title"
)

// EffortStyle tells how a mode attaches a thinking effort to its command.
type EffortStyle string

const (
	// EffortSeparate passes the effort through EffortBinding.Args.
	EffortSeparate EffortStyle = "separate"
	// EffortModelSuffix appends "-<effort>" to the model ID, as Antigravity names its
	// models.
	EffortModelSuffix EffortStyle = "model-suffix"
)

// MessageArgStyle tells how a command of a plugin receives message text as an argument:
// the first message in the startup command, or the title request in the title command.
// Only dash-safe forms are supported so a message starting with "-" is never parsed as an
// option.
type MessageArgStyle string

const (
	MessageArgPositionalAfterDash MessageArgStyle = "positional-after-dash"
	MessageArgFlagEquals          MessageArgStyle = "flag-equals"
)

// Model is one choice of a model list. Efforts lists its thinking efforts. Default is the
// effort that the CLI uses when bbflow adds no effort option.
type Model struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Efforts []string `json:"efforts"`
	Default string   `json:"default,omitempty"`
}

// ModelItem is one model of a static list in a manifest. Unlike Model, its JSON leaves
// out empty efforts, so a saved manifest is not larger than its file.
type ModelItem struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Efforts []string `json:"efforts,omitempty"`
	Default string   `json:"default,omitempty"`
}

// Catalog is the model list of a plugin. Source names the command that printed it, or is
// empty for a static list. Efforts lists the efforts that the CLI accepts with any model,
// including the CLI default model.
type Catalog struct {
	Type    ID       `json:"type"`
	Source  string   `json:"source"`
	Models  []Model  `json:"models"`
	Efforts []string `json:"efforts"`
}

// UsageWindow is one usage limit of a plan, such as the 5-hour limit.
type UsageWindow struct {
	Label    string  `json:"label"`
	Model    string  `json:"model,omitempty"`
	Used     float64 `json:"used"`
	Resets   string  `json:"resets,omitempty"`
	Observed string  `json:"observed,omitempty"` // Set by the server when readings have separate times.
}

// UnmarshalJSON requires a number in used. A missing used or null would read as 0, which
// shows as a limit with all of it left.
func (w *UsageWindow) UnmarshalJSON(data []byte) error {
	type plain UsageWindow
	var window struct {
		plain
		Used *float64 `json:"used"`
	}
	if err := json.Unmarshal(data, &window); err != nil {
		return err
	}
	if window.Used == nil {
		return errors.New("a usage window needs a number in used")
	}
	*w = UsageWindow(window.plain)
	w.Used = *window.Used
	return nil
}

// UsageGroup is a set of models that share their limits. A group without a name applies
// to all models of the CLI.
type UsageGroup struct {
	Name    string        `json:"name,omitempty"`
	Windows []UsageWindow `json:"windows"`
}

// ResetCredits counts available manual resets. Codex may return fewer dates than resets.
type ResetCredits struct {
	AvailableCount int32    `json:"availableCount"`
	Expirations    []string `json:"expirations"`
}

// UsageReport is the usage of the account of one CLI.
type UsageReport struct {
	Plan         string        `json:"plan,omitempty"`
	Groups       []UsageGroup  `json:"groups"`
	ResetCredits *ResetCredits `json:"resetCredits,omitempty"`
}

// Manifest declares a CLI plugin in two parts. Models, Permissions, and Inputs are the
// choices that the user has. Terminal, Chat, and Title are the modes: each one tells how
// its command starts the CLI, and how each choice reaches the CLI in that command. A
// tool needs Terminal, Title, or both. An executable plugin puts its tools in Tools.
// Built-in and external plugins use the same format.
type Manifest struct {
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
	Icon        string        `json:"icon,omitempty"`
	Version     string        `json:"version,omitempty"`
	Executable  string        `json:"executable,omitempty"`
	Update      bool          `json:"update,omitempty"`
	Tools       []ToolSpec    `json:"tools,omitempty"`
	owner       ID
	binary      string
}

// HasSession reports whether the plugin can run interactive sessions.
func (m Manifest) HasSession() bool { return m.Terminal != nil }

// HasTitle reports whether the plugin can generate automatic session titles.
func (m Manifest) HasTitle() bool { return m.Title != nil }

// TitleDisplayName returns the display name used for the plugin in Automatic titles.
func (m Manifest) TitleDisplayName() string {
	if m.Title != nil && m.Title.Name != "" {
		return m.Title.Name
	}
	return m.Name
}

// SessionMode returns the mode of the command of a session: ModeChat for a chat with a
// plugin that has a chat mode, else ModeTerminal. A chat start rejects a plugin without a
// chat mode.
func (m Manifest) SessionMode(chat bool) Mode {
	if chat && m.Chat != nil {
		return ModeChat
	}
	return ModeTerminal
}

// Mode returns the arguments and the bindings of a mode, or nil when the manifest does
// not declare the mode.
func (m Manifest) Mode(mode Mode) *ModeSpec {
	switch mode {
	case ModeTerminal:
		if m.Terminal != nil {
			return &m.Terminal.ModeSpec
		}
	case ModeChat:
		if m.Chat != nil {
			return &m.Chat.ModeSpec
		}
	case ModeTitle:
		if m.Title != nil {
			return &ModeSpec{Env: m.Title.Env, Args: m.Title.Args, Model: m.Title.Model, Effort: m.Title.Effort, ArgsSuffix: m.Title.ArgsSuffix, Message: m.Title.Message}
		}
	}
	return nil
}

// ModelSpec describes the model list of a plugin. Efforts lists the thinking efforts that
// the CLI accepts with any model. A mode tells in its bindings how its command passes the
// model and the effort.
type ModelSpec struct {
	Source  ModelSource `json:"source"`
	Items   []ModelItem `json:"items,omitempty"`
	Command string      `json:"command,omitempty"`
	Format  Format      `json:"format,omitempty"`
	Efforts []string    `json:"efforts,omitempty"`
}

// Permission is one choice of the Permissions menu of a plugin.
type Permission struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Input is a text value that each start of the plugin needs, such as the issue that the
// CLI works on. A draft and a new terminal cannot start without it.
type Input struct {
	ID    InputID `json:"id"`
	Label string  `json:"label"`
}

// ModeSpec describes the command of one mode. The command has the variables of Env, the
// program, Args, the arguments of the chosen model, effort, permission mode, and launch
// inputs, then ArgsSuffix. Model, Effort, Permissions, and Inputs are the bindings of the
// mode: each one tells how a choice reaches the CLI. Message tells how the command gets
// its message text as its last argument.
type ModeSpec struct {
	Env         map[string]string   `json:"env,omitempty"`
	Args        []string            `json:"args,omitempty"`
	Model       *Binding            `json:"model,omitempty"`
	Effort      *EffortBinding      `json:"effort,omitempty"`
	Permissions map[string]Binding  `json:"permissions,omitempty"`
	Inputs      map[InputID]Binding `json:"inputs,omitempty"`
	ArgsSuffix  []string            `json:"argsSuffix,omitempty"`
	Message     *MessageArgSpec     `json:"message,omitempty"`
}

// Binding delivers one choice to the CLI. Args are arguments of the command. The Args of
// a model have {model} once, and the Args of a launch input have {value} once. The Args
// of a permission mode are fixed, and they can be empty. Mode is only for a permission
// mode of a chat with ChatACP: the ID of the ACP session mode that the turn sets.
type Binding struct {
	Args []string `json:"args,omitempty"`
	Mode string   `json:"mode,omitempty"`
}

// EffortBinding delivers the thinking effort. With EffortSeparate, Args have {effort}
// once. With EffortModelSuffix, the effort is a part of the model ID, and Args are empty.
type EffortBinding struct {
	Style EffortStyle `json:"style"`
	Args  []string    `json:"args,omitempty"`
}

// TerminalSpec describes the startup command of an interactive terminal, and the startup
// steps that type values in the terminal after the CLI starts. In a terminal, a launch
// input, the model, and the first message each have one way to the CLI: a binding of the
// mode, or a step. See Step.
type TerminalSpec struct {
	ModeSpec
	Startup []Step `json:"startup,omitempty"`
}

// Step is one startup step of a plugin, for a CLI that asks for a value after it
// starts. The step waits until the output of the terminal matches Expect. Then it types
// Send and a carriage return. Send is one line with one placeholder: {input.ID} for a
// launch input, {model} for the chosen model, or {message} alone for the first message.
// A step that types an input or the model then waits until the output matches Confirm,
// which can have the placeholder of Send. Expect and Confirm are regular expressions of
// the Go regexp package. See StartupSteps.
type Step struct {
	Expect  string `json:"expect"`
	Send    string `json:"send"`
	Confirm string `json:"confirm,omitempty"`
}

// ChatProtocol is the way that a chat turn talks to the CLI. The empty protocol is the
// print mode of the CLI with JSON events.
type ChatProtocol string

// ChatACP is the Agent Client Protocol (ACP) over the standard input and output of the
// CLI.
const ChatACP ChatProtocol = "acp"

// ChatCodex starts one Codex app server per turn.
const ChatCodex ChatProtocol = "codex"

func (c *ChatSpec) RPC() bool { return c != nil && (c.Protocol == ChatACP || c.Protocol == ChatCodex) }

// ChatSpec describes the command of a chat turn. Each message of a chat runs the CLI
// once, without a terminal.
//
// Without Protocol, the arguments of the mode make the CLI print its steps and its result
// as JSON events, in one of the formats that the server reads. Resume continues the
// native session of the CLI, and its {id} is the native session ID that the earlier turns
// printed. Handoff gives a turn without Resume read access to the handoff folder. Its
// token {folder} is the path of that folder. Such a chat needs Message, because the
// message is the prompt argument of each turn.
//
// With ChatCodex, the app server receives the choices, thread ID and
// message over standard input. Each permission binding is empty.
//
// With Protocol ChatACP, the command starts the ACP server of the CLI, and the server of
// bbflow talks to it. The turn passes the message, the resume, the handoff folder, the
// model, and the effort over ACP, so Model, Effort, Message, Resume, and Handoff stay
// empty. The binding of a permission mode has Args, or the Mode that the turn sets.
type ChatSpec struct {
	Protocol ChatProtocol `json:"protocol,omitempty"`
	ModeSpec
	Resume  []string `json:"resume,omitempty"`
	Handoff []string `json:"handoff,omitempty"`
}

// ACP tells if the chat turns of the plugin talk ACP.
func (c *ChatSpec) ACP() bool { return c != nil && c.Protocol == ChatACP }

// TitleSpec describes the automatic session title command of a plugin. The server sends
// the request on standard input and parses a line starting with the word "bbflow-title" on
// standard output. With Message, the command ends with an argument that reads the request
// from standard input with "$(cat)". A title command has no permission mode and no launch
// inputs.
type TitleSpec struct {
	Name          string            `json:"name,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	Args          []string          `json:"args,omitempty"`
	Model         *Binding          `json:"model,omitempty"`
	Effort        *EffortBinding    `json:"effort,omitempty"`
	ArgsSuffix    []string          `json:"argsSuffix,omitempty"`
	Message       *MessageArgSpec   `json:"message,omitempty"`
	DefaultModel  string            `json:"defaultModel,omitempty"`
	DefaultEffort string            `json:"defaultEffort,omitempty"`
}

// MessageArgSpec describes how a command passes message text as its last argument.
type MessageArgSpec struct {
	Style MessageArgStyle `json:"style"`
	Flag  string          `json:"flag,omitempty"`
}

// UsageSpec declares the usage limit check of a plugin. Command prints a UsageReport as
// JSON, or the output of Format.
type UsageSpec struct {
	Command string `json:"command"`
	Format  Format `json:"format,omitempty"`
}

// ModelDescriptor is the client-facing view of ModelSpec (omitting Command and Items).
// Effort is present when the modes of the plugin bind the thinking effort.
type ModelDescriptor struct {
	Source ModelSource       `json:"source"`
	Effort *EffortDescriptor `json:"effort,omitempty"`
}

// EffortDescriptor is the client-facing view of the thinking effort: the style of its
// binding, and the efforts that the CLI accepts with any model.
type EffortDescriptor struct {
	Style          EffortStyle `json:"style"`
	DefaultChoices []string    `json:"defaultChoices,omitempty"`
}

// PermissionDescriptor is the client-facing view of Permission.
type PermissionDescriptor struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// InputDescriptor is the client-facing view of Input.
type InputDescriptor struct {
	ID    InputID `json:"id"`
	Label string  `json:"label"`
}

// Descriptor is the client-facing capability summary of an active plugin. Clients use it
// to render menus and controls without hardcoding CLI names or building shell commands.
type Descriptor struct {
	PluginID         ID                     `json:"pluginId,omitempty"`
	Icon             string                 `json:"icon,omitempty"`
	ID               ID                     `json:"id"`
	Name             string                 `json:"name"`
	Origin           Origin                 `json:"origin"`
	Program          string                 `json:"program"`
	HasSession       bool                   `json:"hasSession,omitempty"`
	HasTitle         bool                   `json:"hasTitle,omitempty"`
	TitleUsesPath    bool                   `json:"titleUsesPath,omitempty"`
	TitleInArguments bool                   `json:"titleInArguments,omitempty"`
	Models           *ModelDescriptor       `json:"models,omitempty"`
	Permissions      []PermissionDescriptor `json:"permissions,omitempty"`
	Inputs           []InputDescriptor      `json:"inputs,omitempty"`
	FirstMessage     bool                   `json:"firstMessage,omitempty"`
	// StartupSteps reports that the plugin has startup steps, which type values in the
	// terminal after the CLI starts. MessageStep reports that a step types the first
	// message, so the message is not in the startup command.
	StartupSteps  bool `json:"startupSteps,omitempty"`
	MessageStep   bool `json:"messageStep,omitempty"`
	Chat          bool `json:"chat,omitempty"`
	ChatApprovals bool `json:"chatApprovals,omitempty"`
	HasUsage      bool `json:"hasUsage,omitempty"`
}

// Describe returns the client-facing Descriptor of a plugin.
func Describe(p *Plugin) Descriptor {
	m := p.Manifest()
	d := Descriptor{PluginID: m.owner, Icon: m.Icon,
		ID:               m.ID,
		Name:             m.Name,
		Origin:           p.Origin(),
		Program:          m.Program,
		HasSession:       m.HasSession(),
		HasTitle:         m.HasTitle(),
		TitleUsesPath:    m.HasTitle() && m.HasSession(),
		TitleInArguments: m.Title != nil && m.Title.Message != nil,
		FirstMessage:     TakesFirstMessage(m),
		StartupSteps:     m.Terminal != nil && len(m.Terminal.Startup) > 0,
		MessageStep:      hasMessageStep(m),
		Chat:             m.Chat != nil,
		ChatApprovals:    m.Chat.RPC() || m.ID == "claude",
		HasUsage:         m.Usage != nil,
	}
	if m.Models != nil {
		md := &ModelDescriptor{Source: m.Models.Source}
		if effort := m.effort(); effort != nil {
			md.Effort = &EffortDescriptor{Style: effort.Style, DefaultChoices: m.Models.Efforts}
		}
		d.Models = md
	}
	if len(m.Permissions) > 0 {
		d.Permissions = make([]PermissionDescriptor, len(m.Permissions))
		for i, perm := range m.Permissions {
			d.Permissions[i] = PermissionDescriptor{Value: perm.ID, Label: perm.Label}
		}
	}
	if len(m.Inputs) > 0 {
		d.Inputs = make([]InputDescriptor, len(m.Inputs))
		for i, input := range m.Inputs {
			d.Inputs[i] = InputDescriptor(input)
		}
	}
	return d
}

// effort returns the effort binding of the first mode that has one, or nil when the
// plugin has no thinking effort. ValidateManifest checks that each mode binds the effort
// when one mode does.
func (m Manifest) effort() *EffortBinding {
	for _, mode := range []Mode{ModeTerminal, ModeChat, ModeTitle} {
		if spec := m.Mode(mode); spec != nil && spec.Effort != nil {
			return spec.Effort
		}
	}
	return nil
}

// Plugin is an active CLI plugin: a valid manifest and its origin. Its model list and its
// usage check run the commands of its manifest.
type Plugin struct {
	manifest Manifest
	origin   Origin
}

// NewExternal returns the plugin of a manifest that ValidateManifest accepted for
// OriginExternal.
func NewExternal(m Manifest) *Plugin {
	return &Plugin{manifest: m, origin: OriginExternal}
}

func (p *Plugin) Manifest() Manifest { return p.manifest }
func (p *Plugin) Origin() Origin     { return p.origin }

// Runner executes non-interactive CLI commands in an empty temporary folder with the
// server shell environment, timeout, stdout/stderr limits, and process-group cleanup.
type Runner interface {
	ExecProgram(ctx context.Context, executable string, args, extraEnv []string, timeout time.Duration, limit int) (string, error)
	Exec(ctx context.Context, command string, extraEnv []string, timeout time.Duration, limit int) (string, error)
	ExecUntil(ctx context.Context, command, input string, done func([]byte) bool, extraEnv []string, timeout time.Duration, limit int) (string, error)
}

// The limits of a model list command and of a usage command.
const (
	ModelListTimeout = 30 * time.Second
	ModelListLimit   = 4 << 20
	UsageTimeout     = 20 * time.Second
	UsageLimit       = 1 << 20
)
