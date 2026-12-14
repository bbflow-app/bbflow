package history

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
)

// Tool is the session tool of a CLI plugin. Origin is plugin.OriginBuiltin for a bundled
// CLI plugin or plugin.OriginExternal for an installed external CLI plugin.
//
// Type is the plugin.ID. Profiles are the named choices of the tool, in the order of the
// Profile row of a draft.
// DefaultProfile is the ID of the profile that new drafts start with, and new terminals
// of another tool than the latest terminal, or empty for the defaults of the CLI. The server owns Origin, Name, Type,
// and builds Command from Path via plugin.BaseCommand. Enabled turns a tool on or off; a
// tool that is off is not a choice for new drafts and new terminals.
//
// FirstMessage tells what a session start does with the message of the message editor:
// give it to the CLI ("argument") or keep it in the editor ("manual"). The manifest of
// the plugin decides how the CLI gets it: in the startup command, or from a startup step.
type Tool struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	Command        string        `json:"command"`
	Type           string        `json:"type"`
	Origin         plugin.Origin `json:"origin"`
	Profiles       []Profile     `json:"profiles"`
	DefaultProfile ProfileID     `json:"defaultProfile"`
	Enabled        bool          `json:"enabled"`
	Path           string        `json:"path"`
	FirstMessage   string        `json:"firstMessage"`
}

// ProfileID identifies a profile of a tool. The client gives each new profile its ID.
type ProfileID string

// Profile is a named choice of the model, the thinking effort, and the permission mode
// of one plugin tool. A draft or a new terminal applies these choices. An empty value
// adds no option, so the CLI uses its own default. Names are unique in the tool without
// regard to case.
type Profile struct {
	ID         ProfileID `json:"id"`
	Name       string    `json:"name"`
	Model      string    `json:"model"`
	Effort     string    `json:"effort"`
	Permission string    `json:"permission"`
}

// maxProfiles is the most profiles of one tool.
const maxProfiles = 50

// Default returns the default profile of the tool, or nil when the tool starts with the
// defaults of the CLI.
func (t Tool) Default() *Profile {
	if t.DefaultProfile == "" {
		return nil
	}
	for i := range t.Profiles {
		if t.Profiles[i].ID == t.DefaultProfile {
			return &t.Profiles[i]
		}
	}
	return nil
}

// validProfiles checks the profiles of the plugin tool tool with the manifest m, and
// returns them with trimmed names.
func validProfiles(tool Tool, m plugin.Manifest) ([]Profile, error) {
	if len(tool.Profiles) > maxProfiles {
		return nil, fmt.Errorf("%q has more than %d profiles", tool.Name, maxProfiles)
	}
	result := make([]Profile, 0, len(tool.Profiles))
	ids, names := map[ProfileID]bool{}, map[string]bool{}
	for _, profile := range tool.Profiles {
		if profile.ID == "" || len(profile.ID) > 100 || ids[profile.ID] {
			return nil, fmt.Errorf("the profiles of %q need unique IDs", tool.Name)
		}
		ids[profile.ID] = true
		name, err := validName(profile.Name)
		if err != nil {
			return nil, err
		}
		if names[strings.ToLower(name)] {
			return nil, fmt.Errorf("%q has another profile with the name %q; enter a different name", tool.Name, name)
		}
		names[strings.ToLower(name)] = true
		if err := plugin.ValidateChoices(m, plugin.ModeTerminal, profile.Model, profile.Effort, profile.Permission); err != nil {
			return nil, fmt.Errorf("the profile %q of %q: %w", name, tool.Name, err)
		}
		profile.Name = name
		result = append(result, profile)
	}
	if tool.DefaultProfile != "" && !ids[tool.DefaultProfile] {
		return nil, fmt.Errorf("the default profile of %q does not exist", tool.Name)
	}
	return result, nil
}

// Prompt is a saved prompt. The ＋ menu of the message editor puts its text at the cursor
// of the draft. It never sends the text. The prompts are global: every session shows the
// same list, in the saved order. The client gives each new prompt its ID. Group is the
// ID of its PromptGroup, or empty for a prompt at the top level of the menu.
type Prompt struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Text  string `json:"text"`
	Group string `json:"group"`
}

// PromptGroup is a named group of saved prompts. The ＋ menu shows the prompts without a
// group first, then one item for each group that has prompts, in the saved order of the
// groups. The client gives each new group its ID, so a rename keeps the prompts of the
// group.
type PromptGroup struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Settings struct {
	Revision    int64  `json:"revision"`
	Appearance  string `json:"appearance"`
	DefaultTool string `json:"defaultTool"`
	// ShellOff turns off the built-in Shell, the tool with the empty ID. Shell is then not
	// a choice for new drafts and new terminals, and it cannot be the default tool. A
	// saved settings row without the value has Shell on.
	ShellOff bool   `json:"shellOff"`
	Worktree bool   `json:"worktree"`
	Base     string `json:"base"`
	Tools    []Tool `json:"tools"`
	// Plugins holds the manifests of the installed external plugins. Only AddPlugin and
	// RemovePlugin change this list. SaveSettings keeps the saved value.
	Plugins []plugin.Manifest `json:"plugins"`
	// TitleTool selects the CLI that makes automatic session titles: the ID of a plugin
	// with title support (see TitleToolsFor), or "none" to turn automatic titles off.
	TitleTool string `json:"titleTool"`
	// TitleModel and TitleEffort are the model and the thinking effort of a title tool of
	// an agent CLI. An empty value adds no option. SetTitleTool sets them. A plugin update
	// with resetInvalidDefaults and a plugin removal reset them.
	TitleModel  string `json:"titleModel"`
	TitleEffort string `json:"titleEffort"`
	// CheckTools tells the server to turn on the built-in tools whose CLI is on PATH, once
	// at its next start. The server owns this flag.
	CheckTools bool `json:"checkTools"`
	// UpdateCheck lets the server read the latest release from GitHub once a day.
	UpdateCheck bool `json:"updateCheck"`
	// Port is the loopback port that the server uses at its next start. 0 selects the
	// automatic port. A change applies only after a server restart.
	Port int `json:"port"`
	// RemoteOn is the switch of remote access. RemoteHost is the Host of the requests that
	// a reverse proxy on this computer, such as Tailscale Serve, forwards to the server.
	// RemoteLogin is the Tailscale login that each of these requests must carry. The
	// switch and the two values are independent. A save of the values does not turn the
	// switch on, and the switch keeps the values when it turns off.
	RemoteOn    bool   `json:"remoteOn"`
	RemoteHost  string `json:"remoteHost"`
	RemoteLogin string `json:"remoteLogin"`
	// Chat is the mode of a new draft: the mode that the user chose last in a draft. Only
	// SetDraftMode changes it.
	Chat bool `json:"chat,omitempty"`
	// Prompts are the saved prompts. Inside the top level and inside each group, the
	// prompts have the order of this list.
	Prompts []Prompt `json:"prompts"`
	// PromptGroups are the groups of the prompts, in the order of the ＋ menu.
	PromptGroups []PromptGroup `json:"promptGroups"`
}

// RemoteAccess tells if the settings admit remote requests. The switch must be on, and
// both values must be set.
func (s Settings) RemoteAccess() bool { return s.RemoteOn && s.RemoteHost != "" && s.RemoteLogin != "" }

// Registry constructs the active plugin registry from built-in plugins and s.Plugins.
func (s Settings) Registry() (*plugin.Registry, error) {
	return builtin.Registry(s.Plugins)
}

// maxPrompts is the most saved prompts. maxPromptText is the byte limit of the text of
// one prompt. The message limit of the editor is 64 KiB, so a prompt leaves room for
// other text in the same message. maxPromptGroups is the most groups of prompts.
const (
	maxPrompts      = 100
	maxPromptText   = 16 << 10
	maxPromptGroups = 50
)

// validPromptGroups checks the groups of the prompts and returns them with trimmed
// names. Names are unique without regard to case, as the names of prompts are.
func validPromptGroups(groups []PromptGroup) ([]PromptGroup, error) {
	if len(groups) > maxPromptGroups {
		return nil, fmt.Errorf("at most %d prompt groups are supported", maxPromptGroups)
	}
	result := make([]PromptGroup, 0, len(groups))
	ids, names := map[string]bool{}, map[string]bool{}
	for _, group := range groups {
		if group.ID == "" || len(group.ID) > 100 || ids[group.ID] {
			return nil, errors.New("prompt groups need unique IDs")
		}
		ids[group.ID] = true
		name, err := validName(group.Name)
		if err != nil {
			return nil, err
		}
		if names[strings.ToLower(name)] {
			return nil, fmt.Errorf("another prompt group has the name %q; enter a different name", name)
		}
		names[strings.ToLower(name)] = true
		result = append(result, PromptGroup{ID: group.ID, Name: name})
	}
	return result, nil
}

// validPrompts checks the saved prompts and returns them with trimmed names. Names are
// unique without regard to case in all groups, so that a move to another group never
// makes two prompts with the same name. The text keeps its spaces and lines. It can have tabs and newlines, but no
// other control characters, because the editor rejects them at Send. The group of each
// prompt must be one of groups, or empty.
func validPrompts(prompts []Prompt, groups []PromptGroup) ([]Prompt, error) {
	if len(prompts) > maxPrompts {
		return nil, fmt.Errorf("at most %d prompts are supported", maxPrompts)
	}
	result := make([]Prompt, 0, len(prompts))
	ids, names := map[string]bool{}, map[string]bool{}
	for _, prompt := range prompts {
		if prompt.ID == "" || len(prompt.ID) > 100 || ids[prompt.ID] {
			return nil, errors.New("prompts need unique IDs")
		}
		ids[prompt.ID] = true
		name, err := validName(prompt.Name)
		if err != nil {
			return nil, err
		}
		if names[strings.ToLower(name)] {
			return nil, fmt.Errorf("another prompt has the name %q; enter a different name", name)
		}
		names[strings.ToLower(name)] = true
		switch {
		case strings.TrimSpace(prompt.Text) == "":
			return nil, fmt.Errorf("the prompt %q has no text", name)
		case len(prompt.Text) > maxPromptText:
			return nil, fmt.Errorf("the text of the prompt %q is longer than 16 KiB", name)
		case !utf8.ValidString(prompt.Text) || strings.ContainsFunc(prompt.Text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }):
			return nil, fmt.Errorf("the text of the prompt %q has control characters; only tabs and new lines are allowed", name)
		}
		if prompt.Group != "" && !slices.ContainsFunc(groups, func(group PromptGroup) bool { return group.ID == prompt.Group }) {
			return nil, fmt.Errorf("the group of the prompt %q does not exist", name)
		}
		result = append(result, Prompt{ID: prompt.ID, Name: name, Text: prompt.Text, Group: prompt.Group})
	}
	return result, nil
}

// The lowest port that Settings accepts. Lower ports are for system services.
const MinPort = 1024

// blockedPorts lists the ports from MinPort that web browsers refuse to open. They are
// the "bad ports" of the port blocking section of the Fetch Standard.
var blockedPorts = []int{1719, 1720, 1723, 2049, 3659, 4045, 4190, 5060, 5061, 6000, 6566, 6665, 6666, 6667, 6668, 6669, 6679, 6697, 10080}

// TitleToolsFor returns all valid values of Settings.TitleTool for reg: none, and every
// built-in and external plugin that declares Title.
func TitleToolsFor(reg *plugin.Registry) []string {
	tools := []string{"none"}
	for _, p := range reg.TitlePlugins() {
		tools = append(tools, string(p.Manifest().ID))
	}
	return tools
}

// TitlePlugin returns the plugin of reg that provides the named automatic title tool, or
// nil.
func TitlePlugin(reg *plugin.Registry, id string) *plugin.Plugin {
	if p := reg.Get(plugin.ID(id)); p != nil && p.Manifest().HasTitle() {
		return p
	}
	return nil
}

// Preparation stores a snapshot of the selected tool. ToolType is the plugin ID, or empty
// for Shell. A preparation of a session that started before format 34 can have the type
// "custom". Model, Effort, and Permission are the choices of the draft. Inputs holds the
// values of the launch inputs of the plugin. The launch adds the options of the choices
// and the inputs to Command with the manifest of the plugin at that time.
type Preparation struct {
	Revision   int64                     `json:"revision"`
	State      PreparationState          `json:"state"`
	ToolID     string                    `json:"toolId"`
	ToolName   string                    `json:"toolName"`
	ToolType   string                    `json:"toolType"`
	Command    string                    `json:"command"`
	Model      string                    `json:"model"`
	Effort     string                    `json:"effort"`
	Permission string                    `json:"permission"`
	Inputs     map[plugin.InputID]string `json:"inputs,omitempty"`
	// Chat is the mode of the session: true for a chat, false for a terminal session.
	// It stays fixed after the start. See plugin.ChatSpec.
	Chat     bool   `json:"chat,omitempty"`
	Worktree bool   `json:"worktree"`
	Base     string `json:"base"`
	Branch   string `json:"branch"`
}

type Worktree struct {
	Path       string        `json:"path"`
	Repository string        `json:"repository"`
	Base       string        `json:"base"`
	Commit     string        `json:"commit"`
	Branch     string        `json:"branch"`
	State      WorktreeState `json:"state"`
}

// FallbackTool returns the default tool after the default tool turns off or leaves the
// list: Shell when it is on, else the first other tool that is on. It returns false when
// no tool is left.
func FallbackTool(settings Settings, leaving string) (string, bool) {
	if !settings.ShellOff && leaving != "" {
		return "", true
	}
	for _, tool := range settings.Tools {
		if tool.Enabled && tool.ID != leaving {
			return tool.ID, true
		}
	}
	return "", false
}

// ErrToolOptions is the error of a model, an effort, a permission mode, or an input for
// Shell.
var ErrToolOptions = errors.New("Shell has no model, effort, permissions, or inputs")

// SessionPlugin returns the plugin of reg that starts the sessions of a tool type.
func SessionPlugin(reg *plugin.Registry, toolType string) (*plugin.Plugin, error) {
	plug := reg.Get(plugin.ID(toolType))
	if plug == nil {
		return nil, fmt.Errorf("plugin %q is not installed", toolType)
	}
	if !plug.Manifest().HasSession() {
		return nil, fmt.Errorf("%s does not support interactive sessions", plug.Manifest().Name)
	}
	return plug, nil
}

// checkPreparation checks the command, the tool choice, and the inputs of a draft against
// reg. A save that keeps the tool, its choices, and its inputs of existing passes, also
// when the plugin is no longer installed or no longer accepts a choice. Then the user can
// edit the other fields of the draft before choosing another tool. A draft can save
// without a value of an input. Start checks the choices and the inputs again.
func checkPreparation(reg *plugin.Registry, p *Preparation, existing *Preparation) error {
	if err := plugin.ValidateCommand(p.Command); err != nil {
		return err
	}
	if p.ToolType == "" {
		if p.Model != "" || p.Effort != "" || p.Permission != "" || len(p.Inputs) > 0 {
			return ErrToolOptions
		}
		return nil
	}
	if existing != nil && existing.ToolID == p.ToolID && existing.ToolType == p.ToolType &&
		existing.Model == p.Model && existing.Effort == p.Effort && existing.Permission == p.Permission &&
		maps.Equal(existing.Inputs, p.Inputs) {
		return nil
	}
	plug, err := SessionPlugin(reg, p.ToolType)
	if err != nil {
		return fmt.Errorf("%w; choose another tool", err)
	}
	m := plug.Manifest()
	if err = plugin.ValidateChoices(m, m.SessionMode(p.Chat), p.Model, p.Effort, p.Permission); err != nil {
		return err
	}
	return plugin.ValidateInputs(m, p.Inputs, false)
}

// sortToolsByOrigin puts the built-in plugin tools before the external plugin tools.
func sortToolsByOrigin(tools []Tool) {
	slices.SortStableFunc(tools, func(a, b Tool) int {
		switch {
		case a.Origin == b.Origin:
			return 0
		case a.Origin == plugin.OriginBuiltin:
			return -1
		}
		return 1
	})
}

// SaveSettings saves the settings from their current revision. It preserves TitleTool,
// TitleModel, TitleEffort, CheckTools, Chat, and Plugins; only SetTitleTool,
// FinishToolCheck, SetDraftMode, AddPlugin, and RemovePlugin change those fields.
func (s *Store) SaveSettings(settings Settings) (Settings, error) {
	switch settings.Appearance {
	case "":
		settings.Appearance = "system"
	case "system", "light", "dark":
	default:
		return settings, errors.New("appearance must be system, light, or dark")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return settings, err
	}
	defer tx.Rollback()
	saved, err := loadSettings(tx)
	if err != nil {
		return settings, err
	}
	reg, err := saved.Registry()
	if err != nil {
		return settings, err
	}
	savedTools := map[string]Tool{}
	for _, tool := range saved.Tools {
		savedTools[tool.ID] = tool
	}
	seen := map[string]bool{"": true}
	for i := range settings.Tools {
		tool := &settings.Tools[i]
		original, ok := savedTools[tool.ID]
		if !ok {
			return settings, errors.New("a settings save cannot add a tool; add a CLI plugin instead")
		}
		if seen[tool.ID] {
			return settings, errors.New("tools need unique IDs")
		}
		seen[tool.ID] = true
		if tool.Type != "" && tool.Type != original.Type {
			return settings, fmt.Errorf("the type of the plugin tool %q cannot change", original.Name)
		}
		if err = plugin.ValidPath(tool.Path); err != nil {
			return settings, err
		}
		var plug *plugin.Plugin
		if plug, err = SessionPlugin(reg, original.Type); err != nil {
			return settings, err
		}
		m := plug.Manifest()
		tool.Origin = original.Origin
		tool.Name, tool.Type = original.Name, original.Type
		tool.Command = plugin.BaseCommand(m, plugin.ModeTerminal, tool.Path)
		if tool.Profiles, err = validProfiles(*tool, m); err != nil {
			return settings, err
		}
		if tool.FirstMessage, err = plugin.ValidateFirstMessage(m, tool.FirstMessage); err != nil {
			return settings, err
		}
		if err = plugin.ValidateCommand(tool.Command); err != nil {
			return settings, err
		}
	}
	// A save cannot remove a tool; only RemovePlugin removes an external plugin. Keep any
	// omitted tools.
	for _, tool := range saved.Tools {
		if !seen[tool.ID] {
			settings.Tools = append(settings.Tools, tool)
			seen[tool.ID] = true
		}
	}
	sortToolsByOrigin(settings.Tools)
	if !seen[settings.DefaultTool] {
		return settings, errors.New("default tool does not exist")
	}
	for _, tool := range settings.Tools {
		if tool.ID == settings.DefaultTool && !tool.Enabled {
			return settings, fmt.Errorf("%q is off; turn it on before you make it the default tool", tool.Name)
		}
	}
	if settings.DefaultTool == "" && settings.ShellOff {
		return settings, errors.New("Shell is off, so it cannot be the default tool; choose another default tool, or turn Shell on")
	}
	if settings.Port != 0 && (settings.Port < MinPort || settings.Port > 65535) {
		return settings, fmt.Errorf("port must be from %d to 65535, or 0 for an automatic port", MinPort)
	}
	if slices.Contains(blockedPorts, settings.Port) {
		return settings, fmt.Errorf("web browsers do not open port %d; choose another port", settings.Port)
	}
	if settings.RemoteHost, err = validRemoteHost(settings.RemoteHost); err != nil {
		return settings, err
	}
	if settings.RemoteLogin, err = validRemoteLogin(settings.RemoteLogin); err != nil {
		return settings, err
	}
	if len(settings.Base) > 250 || strings.ContainsAny(settings.Base, "\x00\r\n") {
		return settings, errors.New("invalid default Git base")
	}
	if settings.Base == "" {
		settings.Base = "HEAD"
	}
	if settings.Tools == nil {
		settings.Tools = []Tool{}
	}
	if settings.PromptGroups, err = validPromptGroups(settings.PromptGroups); err != nil {
		return settings, err
	}
	if settings.Prompts, err = validPrompts(settings.Prompts, settings.PromptGroups); err != nil {
		return settings, err
	}
	// Preserve server-owned fields not writable through settings-save.
	settings.Plugins = saved.Plugins
	settings.TitleTool, settings.CheckTools, settings.Chat = saved.TitleTool, saved.CheckTools, saved.Chat
	settings.TitleModel, settings.TitleEffort = saved.TitleModel, saved.TitleEffort
	return saveSettings(tx, saved, settings)
}

// freeToolID returns preferred if no existing tool has it, otherwise a fresh random ID.
func freeToolID(tools []Tool, preferred string) string {
	if !slices.ContainsFunc(tools, func(t Tool) bool { return t.ID == preferred }) {
		return preferred
	}
	for {
		candidate := ID()
		if !slices.ContainsFunc(tools, func(t Tool) bool { return t.ID == candidate }) {
			return candidate
		}
	}
}

// freeToolName returns preferred if no other tool (excluding skipID) uses it. Otherwise it
// adds " (plugin)", " (plugin 2)", and so on. It shortens preferred before the suffix, so
// the name stays within plugin.MaxNameRunes.
func freeToolName(tools []Tool, preferred, skipID string) string {
	taken := func(name string) bool {
		return slices.ContainsFunc(tools, func(t Tool) bool { return t.ID != skipID && t.Name == name })
	}
	if !taken(preferred) {
		return preferred
	}
	withSuffix := func(suffix string) string {
		base := []rune(preferred)
		if room := plugin.MaxNameRunes - utf8.RuneCountInString(suffix); len(base) > room {
			base = base[:room]
		}
		return strings.TrimRight(string(base), " ") + suffix
	}
	candidate := withSuffix(" (plugin)")
	for n := 2; taken(candidate); n++ {
		candidate = withSuffix(fmt.Sprintf(" (plugin %d)", n))
	}
	return candidate
}

// FinishToolCheck turns on the built-in tools whose type installed reports, and it ends
// the check that Settings.CheckTools asks for. It turns no tool off. Without a pending
// check, it changes nothing. The server runs it before it takes requests, so no view has
// read the settings yet. Thus the check keeps the settings revision, as a migration does.
// A settings save between the read and the write fails the revision guard, so the write
// then reads the settings again.
func (s *Store) FinishToolCheck(installed func(kind string) bool) (Settings, error) {
	for {
		settings, err := s.Settings()
		if err != nil || !settings.CheckTools {
			return settings, err
		}
		for i := range settings.Tools {
			tool := &settings.Tools[i]
			if tool.Origin == plugin.OriginBuiltin && !tool.Enabled && installed(tool.Type) {
				tool.Enabled = true
			}
		}
		settings.CheckTools = false
		if ok, err := s.finishCheck(settings); err != nil || ok {
			return settings, err
		}
	}
}

// SetDraftMode saves the mode of new drafts. It does not change the revision of the
// settings, so a view that saves the settings later keeps the value.
func (s *Store) SetDraftMode(chat bool) error {
	_, err := s.db.Exec("UPDATE settings SET default_mode=CASE WHEN ? THEN 'chat' ELSE 'terminal' END WHERE id=1", chat)
	return err
}

// InvalidDefaultsError tells that a plugin update makes saved settings invalid. Reason
// names each of them, and Reset tells what an update with resetInvalidDefaults does to
// each.
type InvalidDefaultsError struct {
	Reason string
	Reset  string
}

func (e *InvalidDefaultsError) Error() string {
	return e.Reason + "; pass --reset-invalid-defaults to " + e.Reset
}

// add records one invalid saved setting and what a reset does to it.
func (e *InvalidDefaultsError) add(reason, reset string) {
	if e.Reason != "" {
		e.Reason += "; "
		e.Reset += " and "
	}
	e.Reason += reason
	e.Reset += reset
}

// AddPlugin installs a new external plugin manifest or updates an installed one in SQLite.
// The tool of a new plugin with sessions starts off unless enable is true. A title-only
// plugin has no tool in settings.Tools, and it rejects enable. An update keeps the ID,
// the CLI path, the switch, and the valid defaults of the plugin tool. When an update
// makes saved settings invalid, AddPlugin returns an *InvalidDefaultsError that names
// each of them, unless resetInvalidDefaults is true.
func (s *Store) AddPlugin(m plugin.Manifest, enable, resetInvalidDefaults bool) (Settings, bool, error) {
	if err := plugin.ValidateManifest(m, plugin.OriginExternal); err != nil {
		return Settings{}, false, err
	}
	if enable && !m.HasSessionTool() {
		return Settings{}, false, errors.New("--enable applies only to plugins with session support")
	}
	var added bool
	settings, err := s.updateSettings(func(settings *Settings) (err error) {
		added, err = applyPlugin(settings, m, enable, resetInvalidDefaults)
		return err
	})
	return settings, added, err
}

// CheckPlugin runs the checks of AddPlugin without resetInvalidDefaults for a manifest
// that ParseManifest accepted, and it saves nothing. update tells that a plugin with the
// ID of m is installed.
func (s *Store) CheckPlugin(m plugin.Manifest) (update bool, err error) {
	settings, err := s.ToolSettings()
	if err != nil {
		return false, err
	}
	update = slices.ContainsFunc(settings.Plugins, func(existing plugin.Manifest) bool { return existing.ID == m.ID })
	_, err = applyPlugin(&settings, m, false, false)
	return update, err
}

// applyPlugin installs or updates the plugin of m in settings. See AddPlugin.
func applyPlugin(settings *Settings, m plugin.Manifest, enable, resetInvalidDefaults bool) (bool, error) {
	existingIdx := slices.IndexFunc(settings.Plugins, func(existing plugin.Manifest) bool { return existing.ID == m.ID })
	added := existingIdx < 0
	var invalid InvalidDefaultsError
	if added {
		if len(settings.Plugins) >= plugin.MaxExternalPlugins {
			return false, fmt.Errorf("at most %d external plugins are supported", plugin.MaxExternalPlugins)
		}
		settings.Plugins = append(settings.Plugins, m)
	} else {
		next := m.Members()
		for _, old := range settings.Plugins[existingIdx].Members() {
			if slices.ContainsFunc(next, func(tool plugin.Manifest) bool { return tool.ID == old.ID }) {
				continue
			}
			if !resetInvalidDefaults {
				invalid.add(fmt.Sprintf("updated plugin omits %q", old.Name), fmt.Sprintf("remove %q and its settings", old.Name))
			}
			if err := applyTool(settings, plugin.Manifest{ID: old.ID, Name: old.Name}, false, true); err != nil {
				return false, err
			}
		}
		settings.Plugins[existingIdx] = m
	}

	if _, err := settings.Registry(); err != nil {
		return false, err
	}
	for _, tool := range m.Members() {
		if err := applyTool(settings, tool, enable, resetInvalidDefaults); err != nil {
			var issue *InvalidDefaultsError
			if !errors.As(err, &issue) {
				return false, err
			}
			invalid.add(issue.Reason, issue.Reset)
		}
	}
	if invalid.Reason != "" {
		return false, &invalid
	}
	sortToolsByOrigin(settings.Tools)
	return added, nil
}

func applyTool(settings *Settings, m plugin.Manifest, enable, resetInvalidDefaults bool) error {
	// Each saved setting that the update makes invalid goes to invalid, unless
	// resetInvalidDefaults resets it.
	var invalid InvalidDefaultsError
	toolIdx := slices.IndexFunc(settings.Tools, func(t Tool) bool {
		return t.Origin == plugin.OriginExternal && plugin.ID(t.Type) == m.ID
	})
	if m.HasSession() {
		if toolIdx < 0 {
			first, _ := plugin.ValidateFirstMessage(m, "")
			settings.Tools = append(settings.Tools, Tool{
				ID:           freeToolID(settings.Tools, "plugin-"+string(m.ID)),
				Name:         freeToolName(settings.Tools, m.Name, ""),
				Command:      plugin.BaseCommand(m, plugin.ModeTerminal, ""),
				Type:         string(m.ID),
				Origin:       plugin.OriginExternal,
				Profiles:     []Profile{},
				Enabled:      enable,
				FirstMessage: first,
			})
		} else {
			row := &settings.Tools[toolIdx]
			row.Name = freeToolName(settings.Tools, m.Name, row.ID)
			row.Command = plugin.BaseCommand(m, plugin.ModeTerminal, row.Path)
			if err := plugin.ValidateCommand(row.Command); err != nil {
				return fmt.Errorf("the startup command of %q with its CLI path: %w", row.Name, err)
			}
			if row.FirstMessage == plugin.FirstArgument && !plugin.TakesFirstMessage(m) {
				if resetInvalidDefaults {
					row.FirstMessage = plugin.FirstManual
				} else {
					invalid.add(fmt.Sprintf("updated manifest can no longer send the first message of %q at startup", row.Name), "keep its first message in the editor")
				}
			}
			names, err := fitProfiles(row, m, resetInvalidDefaults)
			if err != nil {
				return err
			}
			if len(names) > 0 {
				invalid.add(fmt.Sprintf("updated manifest invalidates the saved profiles %s of %q", strings.Join(names, ", "), row.Name), "clear their invalid choices")
			}
			if enable {
				row.Enabled = true
			}
		}
	} else if toolIdx >= 0 {
		row := settings.Tools[toolIdx]
		used := row.Enabled || settings.DefaultTool == row.ID || len(row.Profiles) > 0 || row.Path != ""
		// When the tool cannot go, no reset helps, so the update fails at once.
		if err := toolRemovable(*settings, toolIdx); err != nil {
			return err
		}
		if used && !resetInvalidDefaults {
			invalid.add(fmt.Sprintf("updated manifest removes session support from %q, which is on, is the default tool, or has profiles", row.Name), "remove its session tool")
		} else if err := removeTool(settings, toolIdx); err != nil {
			return err
		}
	}

	if settings.TitleTool == string(m.ID) {
		if !m.HasTitle() {
			if !resetInvalidDefaults {
				invalid.add(fmt.Sprintf("updated manifest removes title support while %q is the title tool", m.Name), "reset automatic titles to none")
			} else {
				settings.TitleTool, settings.TitleModel, settings.TitleEffort = "none", "", ""
			}
		} else if err := titleChoiceFits(m, *settings, settings.TitleModel, settings.TitleEffort); err != nil {
			// The reset gives the defaults of title. When they do not fit either, no reset
			// helps, so the update fails at once.
			if err := titleChoiceFits(m, *settings, m.Title.DefaultModel, m.Title.DefaultEffort); err != nil {
				return fmt.Errorf("the title command of %q with its CLI path: %w", m.Name, err)
			}
			if !resetInvalidDefaults {
				invalid.add(fmt.Sprintf("updated manifest invalidates the saved title model or effort of %q (%v)", m.Name, err), "reset them")
			} else {
				settings.TitleModel = m.Title.DefaultModel
				settings.TitleEffort = m.Title.DefaultEffort
			}
		}
	}
	if invalid.Reason != "" {
		return &invalid
	}

	return nil
}

// fitProfiles checks the profiles of the plugin tool row with the updated manifest m.
// Without reset, it returns the quoted names of the invalid profiles. With reset, it
// clears each choice that m does not accept, and it keeps the profile.
func fitProfiles(row *Tool, m plugin.Manifest, reset bool) ([]string, error) {
	var names []string
	for i := range row.Profiles {
		profile := &row.Profiles[i]
		if plugin.ValidateChoices(m, plugin.ModeTerminal, profile.Model, profile.Effort, profile.Permission) == nil {
			continue
		}
		if !reset {
			names = append(names, strconv.Quote(profile.Name))
			continue
		}
		if m.Models == nil {
			profile.Model, profile.Effort = "", ""
		} else if effort := m.Terminal.Effort; effort == nil {
			profile.Effort = ""
		} else if effort.Style == plugin.EffortModelSuffix && profile.Model == "" {
			profile.Effort = ""
		}
		if profile.Permission != "" && plugin.ValidateChoices(m, plugin.ModeTerminal, "", "", profile.Permission) != nil {
			profile.Permission = ""
		}
		if err := plugin.ValidateChoices(m, plugin.ModeTerminal, profile.Model, profile.Effort, profile.Permission); err != nil {
			return nil, fmt.Errorf("the profile %q of %q: %w", profile.Name, row.Name, err)
		}
	}
	return names, nil
}

// titleChoiceFits checks a title model and effort of the title plugin m: the manifest
// accepts them, and the title command with them and the CLI path has at most 1,000 bytes.
func titleChoiceFits(m plugin.Manifest, settings Settings, model, effort string) error {
	if err := plugin.ValidateChoices(m, plugin.ModeTitle, model, effort, ""); err != nil {
		return err
	}
	return plugin.ValidateCommand(plugin.TitleCommand(m, settings.PluginPath(m.ID), model, effort))
}

// removeTool removes the tool at index. When it is the default tool, Shell or the first
// other tool that is on becomes the default tool.
func removeTool(settings *Settings, index int) error {
	if err := toolRemovable(*settings, index); err != nil {
		return err
	}
	if row := settings.Tools[index]; settings.DefaultTool == row.ID {
		settings.DefaultTool, _ = FallbackTool(*settings, row.ID)
	}
	settings.Tools = slices.Delete(settings.Tools, index, index+1)
	return nil
}

// toolRemovable tells why the tool at index cannot go: the default tool needs another
// tool that is on.
func toolRemovable(settings Settings, index int) error {
	row := settings.Tools[index]
	if _, ok := FallbackTool(settings, row.ID); settings.DefaultTool == row.ID && !ok {
		return fmt.Errorf("%q is the only tool that is on; turn on another tool or Shell first", row.Name)
	}
	return nil
}

// updateSettings applies change to the saved settings and saves them with the next
// revision, in one transaction. A change that returns an error saves nothing.
func (s *Store) updateSettings(change func(*Settings) error) (Settings, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Settings{}, err
	}
	defer tx.Rollback()
	settings, err := loadSettings(tx)
	if err != nil {
		return Settings{}, err
	}
	old := settings
	old.Tools = slices.Clone(settings.Tools)
	for i := range old.Tools {
		old.Tools[i].Profiles = slices.Clone(old.Tools[i].Profiles)
	}
	old.Plugins = slices.Clone(settings.Plugins)
	if err = change(&settings); err != nil {
		return Settings{}, err
	}
	return saveSettings(tx, old, settings)
}

// RemovePlugin removes an installed external plugin manifest and its tool from
// settings.Tools. If the plugin was the title tool, it turns automatic titles off.
func (s *Store) RemovePlugin(id plugin.ID) (Settings, string, bool, error) {
	if index := slices.IndexFunc(builtin.Manifests(), func(m plugin.Manifest) bool { return m.ID == id }); index >= 0 {
		if builtin.Manifests()[index].HasSession() {
			return Settings{}, "", false, fmt.Errorf("built-in plugin %q cannot be removed; turn its tool off instead", id)
		}
		return Settings{}, "", false, fmt.Errorf("built-in plugin %q cannot be removed", id)
	}
	var name string
	var titleReset bool
	settings, err := s.updateSettings(func(settings *Settings) error {
		index := slices.IndexFunc(settings.Plugins, func(m plugin.Manifest) bool { return m.ID == id })
		if index < 0 {
			return fmt.Errorf("plugin %q is not installed", id)
		}
		m := settings.Plugins[index]
		name = m.Name
		settings.Plugins = slices.Delete(settings.Plugins, index, index+1)
		for _, member := range m.Members() {
			id := member.ID
			if tool := slices.IndexFunc(settings.Tools, func(t Tool) bool { return t.Origin == plugin.OriginExternal && plugin.ID(t.Type) == id }); tool >= 0 {
				if m.Tools == nil {
					name = settings.Tools[tool].Name
				}
				if err := removeTool(settings, tool); err != nil {
					return err
				}
			}
			if settings.TitleTool == string(id) {
				settings.TitleTool, settings.TitleModel, settings.TitleEffort = "none", "", ""
				titleReset = true
			}
		}
		return nil
	})
	return settings, name, titleReset, err
}

// validRemoteHost returns the saved form of Settings.RemoteHost: lower case, without
// surrounding spaces. The host is a DNS name with at least two labels and an optional
// port, in the form that a browser sends in the Host header. An IP address is not a host
// name, and the loopback names are always local.
func validRemoteHost(host string) (string, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return "", nil
	}
	invalid := errors.New("remote host must be a DNS name such as my-mac.example.ts.net, with an optional port")
	name, port, hasPort := strings.Cut(host, ":")
	if hasPort {
		if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 || strconv.Itoa(number) != port {
			return "", invalid
		}
	}
	labels := strings.Split(name, ".")
	if len(name) > 253 || len(labels) < 2 {
		return "", invalid
	}
	numeric := true
	for _, label := range labels {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", invalid
		}
		for _, c := range []byte(label) {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return "", invalid
			}
			numeric = numeric && c >= '0' && c <= '9'
		}
	}
	if numeric || labels[len(labels)-1] == "localhost" {
		return "", invalid
	}
	return host, nil
}

// validRemoteLogin returns Settings.RemoteLogin without surrounding spaces. Tailscale
// Serve sends a login of printable ASCII characters as it is, so only such a login can
// match.
func validRemoteLogin(login string) (string, error) {
	login = strings.TrimSpace(login)
	if len(login) > 254 || strings.IndexFunc(login, func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return "", errors.New("Tailscale login must be at most 254 printable ASCII characters, without spaces")
	}
	return login, nil
}

// TitleChoice is a selected title tool, and its model and effort.
//
// Path is the CLI path of the plugin tool that a test ran, and
// TestedCommand is the exact command that passed the test (empty for direct store calls).
type TitleChoice struct {
	Tool          string
	Model         string
	Effort        string
	Path          string
	TestedCommand string
}

// PluginPath returns the CLI path of any plugin tool (built-in or external), or empty.
func (s Settings) PluginPath(id plugin.ID) string {
	for _, tool := range s.Tools {
		if plugin.ID(tool.Type) == id {
			return tool.Path
		}
	}
	return ""
}

// Choice returns the title tool, and the model and effort of the settings.
func (s Settings) Choice() TitleChoice {
	return TitleChoice{Tool: s.TitleTool, Model: s.TitleModel, Effort: s.TitleEffort}
}

// ErrTitleChanged reports that another change of the title tool, model, effort, CLI path,
// or plugin manifest saved first. SetTitleTool then saves nothing.
var ErrTitleChanged = errors.New("the title tool changed during the test")

// SetTitleTool saves next, with a new revision, and returns the saved settings. It saves
// only while the settings still have the title tool, model, and effort of from. For a
// plugin title tool, it also verifies that any session CLI path (next.Path) and resolved
// title command (next.TestedCommand, when set) did not change during the test.
func (s *Store) SetTitleTool(next, from TitleChoice) (Settings, error) {
	return s.updateSettings(func(settings *Settings) error {
		reg, err := settings.Registry()
		if err != nil {
			return err
		}
		validTools := TitleToolsFor(reg)
		if !slices.Contains(validTools, next.Tool) {
			// A plugin removed during a test is a concurrent change.
			if next.TestedCommand != "" {
				return ErrTitleChanged
			}
			return fmt.Errorf("title tool must be one of %s", strings.Join(validTools, ", "))
		}
		plug := TitlePlugin(reg, next.Tool)
		if plug != nil {
			if err := plugin.ValidateChoices(plug.Manifest(), plugin.ModeTitle, next.Model, next.Effort, ""); err != nil {
				return fmt.Errorf("invalid model or effort for title tool %s: %w", plug.Manifest().TitleDisplayName(), err)
			}
		} else if next.Model != "" || next.Effort != "" {
			return errors.New("only title tools with model support take a model and an effort")
		}
		if settings.Choice() != from {
			return ErrTitleChanged
		}
		if plug != nil {
			m := plug.Manifest()
			if m.HasSession() && settings.PluginPath(m.ID) != next.Path {
				return ErrTitleChanged
			}
			if next.TestedCommand != "" && plugin.TitleCommand(m, settings.PluginPath(m.ID), next.Model, next.Effort) != next.TestedCommand {
				return ErrTitleChanged
			}
		}
		settings.TitleTool, settings.TitleModel, settings.TitleEffort = next.Tool, next.Model, next.Effort
		return nil
	})
}

func revisionChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected() //nolint:nilaway // database/sql gives a result when the error is nil.
	if err == nil && n == 0 {
		return errors.New("settings changed or session already started; keep your edits and reload before saving")
	}
	return err
}

func (s *Store) CreatePreparation(title, workspace string, project ProjectID, p Preparation) (Session, error) {
	return s.createPreparation(Session{Title: title, Workspace: workspace, ProjectID: project}, p)
}

// CreateSubPreparation creates a sub-session draft of a top-level session. The draft has
// the project of its parent. Its workspace is the source of a new worktree. Without a
// worktree, the launch uses the workspace of the parent.
func (s *Store) CreateSubPreparation(parent SessionID, workspace string, project ProjectID, p Preparation) (Session, error) {
	if parent == "" {
		return Session{}, errors.New("choose a parent session")
	}
	return s.createPreparation(Session{Workspace: workspace, ProjectID: project, ParentID: parent}, p)
}

// CreateFork creates the draft of a fork of a session, its source. The fork is a
// top-level session. It inherits the history of the source up to the latest event of
// the archive at this time. See Session.ForkSource. The source must have a terminal,
// and it must not be archived. Its workspace is the source of a new worktree. Without a
// worktree, the launch uses the workspace of the source.
func (s *Store) CreateFork(source SessionID, title, workspace string, project ProjectID, p Preparation) (Session, error) {
	if source == "" {
		return Session{}, errors.New("choose a session to fork")
	}
	return s.createPreparation(Session{Title: title, Workspace: workspace, ProjectID: project, ForkSource: source}, p)
}

// checkForkSource accepts a source session that has a terminal and is not archived.
func checkForkSource(tx *sql.Tx, source SessionID) error {
	var archived, started bool
	err := tx.QueryRow("SELECT archived,EXISTS (SELECT 1 FROM runs WHERE session_id=sessions.id) FROM sessions WHERE id=?", source).Scan(&archived, &started)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	case archived:
		return errors.New("restore this session before you fork it")
	case !started:
		return errors.New("start this session before you fork it")
	}
	return nil
}

// createPreparation creates a draft from the title, the workspace, the project, the
// parent, and the fork source of session.
func (s *Store) createPreparation(session Session, p Preparation) (Session, error) {
	title, workspace, project, parent := session.Title, session.Workspace, session.ProjectID, session.ParentID
	if project == "" {
		return Session{}, errors.New("choose a project before preparing a session")
	}
	var err error
	if title != "" {
		title, err = validName(title)
		if err != nil {
			return Session{}, err
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	settings, err := loadTools(tx)
	if err != nil {
		return Session{}, err
	}
	reg, err := settings.Registry()
	if err != nil {
		return Session{}, err
	}
	if err = checkPreparation(reg, &p, nil); err != nil {
		return Session{}, err
	}
	if parent != "" {
		if err = checkParent(tx, parent, sql.NullString{String: string(project), Valid: true}); err != nil {
			return Session{}, err
		}
	}
	session = Session{ID: SessionID(ID()), Title: title, Workspace: workspace, ProjectID: project, ParentID: parent, ForkSource: session.ForkSource, Created: Now()}
	if session.ForkSource != "" {
		if err = checkForkSource(tx, session.ForkSource); err != nil {
			return Session{}, err
		}
		// The store has one connection, so no event can come between this read and the
		// insert. Event sequences only grow, so the cutoff is after each earlier cutoff. The
		// latest event can be in a block of a compacted terminal.
		if err = tx.QueryRow(`SELECT max(COALESCE((SELECT MAX(seq) FROM event_log),0),
            COALESCE((SELECT MAX(last_seq) FROM terminal_blocks),0))`).Scan(&session.ForkCutoff); err != nil {
			return Session{}, err
		}
	}
	p.Revision, p.State = 1, PreparationDraft
	data, err := preparationData(p)
	if err != nil {
		return session, err
	}
	_, err = tx.Exec("INSERT INTO sessions(id,title,workspace,created,project_id,parent_id,fork_source,fork_cutoff,mode) VALUES(?,?,?,?,NULLIF(?,''),NULLIF(?,''),NULLIF(?,''),?,CASE WHEN ? THEN 'chat' ELSE 'terminal' END)",
		session.ID, title, workspace, session.Created, project, parent, session.ForkSource, session.ForkCutoff, p.Chat)
	if err == nil {
		_, err = tx.Exec("INSERT INTO preparations VALUES(?,1,'draft',?)", session.ID, string(data))
	}
	if err != nil {
		return session, err
	}
	session.Preparation = &p
	return session, tx.Commit()
}

func (s *Store) SavePreparation(id SessionID, title string, p Preparation) (Session, error) {
	if len(title) > 800 || !utf8.ValidString(title) || strings.IndexFunc(title, unicode.IsControl) >= 0 {
		return Session{}, errors.New("invalid session name")
	}
	if strings.TrimSpace(title) != "" {
		var err error
		title, err = validName(title)
		if err != nil {
			return Session{}, err
		}
	}
	if len(p.ToolName) > 200 || len(p.Base) > 250 || len(p.Branch) > 250 || strings.ContainsAny(p.Base+p.Branch, "\x00\r\n") {
		return Session{}, errors.New("invalid launch settings")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	settings, err := loadTools(tx)
	if err != nil {
		return Session{}, err
	}
	reg, err := settings.Registry()
	if err != nil {
		return Session{}, err
	}
	var existing *Preparation
	var prevData string
	if scanErr := tx.QueryRow("SELECT data FROM preparations WHERE session_id=? AND state='draft'", id).Scan(&prevData); scanErr == nil {
		var prev Preparation
		if json.Unmarshal([]byte(prevData), &prev) == nil {
			existing = &prev
		}
	}
	if err := checkPreparation(reg, &p, existing); err != nil {
		return Session{}, err
	}
	p.State = PreparationDraft
	data, err := preparationData(p)
	if err != nil {
		return Session{}, err
	}
	result, err := tx.Exec("UPDATE preparations SET revision=revision+1,data=? WHERE session_id=? AND revision=? AND state='draft'", string(data), id, p.Revision)
	if err = revisionChanged(result, err); err != nil {
		return Session{}, err
	}
	_, err = tx.Exec("UPDATE sessions SET title=?,mode=CASE WHEN ? THEN 'chat' ELSE 'terminal' END WHERE id=?", title, p.Chat, id)
	if err != nil {
		return Session{}, err
	}
	if err = tx.Commit(); err != nil {
		return Session{}, err
	}
	return s.Session(id)
}

func (s *Store) launchMetadata(session *Session) error {
	var data string
	var state PreparationState
	var revision int64
	var chat bool
	err := s.db.QueryRow("SELECT revision,state,data,mode='chat' FROM preparations JOIN sessions ON sessions.id=session_id WHERE session_id=?", session.ID).Scan(&revision, &state, &data, &chat)
	if err == nil {
		var p Preparation
		if err = json.Unmarshal([]byte(data), &p); err != nil {
			return err
		}
		p.Revision, p.State, p.Chat = revision, state, chat
		session.Preparation = &p
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var w Worktree
	err = s.db.QueryRow("SELECT path,repository,base,commit_id,branch,state FROM worktrees WHERE session_id=?", session.ID).Scan(&w.Path, &w.Repository, &w.Base, &w.Commit, &w.Branch, &w.State)
	if err == nil {
		session.Worktree = &w
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

func (s *Store) SetPreparationState(id SessionID, revision int64, from, to PreparationState) error {
	result, err := s.db.Exec("UPDATE preparations SET state=? WHERE session_id=? AND revision=? AND state=?", to, id, revision, from)
	return revisionChanged(result, err)
}

// SetLaunchWorkspace records the launch workspace and the default derived title. Each
// launch sets it, also under a user title.
func (s *Store) SetLaunchWorkspace(id SessionID, autoTitle, workspace string) error {
	_, err := s.db.Exec("UPDATE sessions SET auto_title=?,workspace=? WHERE id=?", autoTitle, workspace, id)
	return err
}

// SetAutoTitle replaces the derived title. It never changes the user title.
func (s *Store) SetAutoTitle(id SessionID, title string) error {
	return changedRow(s.db.Exec("UPDATE sessions SET auto_title=? WHERE id=?", title, id))
}

func (s *Store) SaveWorktree(id SessionID, w Worktree) error {
	_, err := s.db.Exec(`INSERT INTO worktrees VALUES(?,?,?,?,?,?,?)
 ON CONFLICT(session_id) DO UPDATE SET path=excluded.path,repository=excluded.repository,base=excluded.base,commit_id=excluded.commit_id,branch=excluded.branch,state=excluded.state`, id, w.Path, w.Repository, w.Base, w.Commit, w.Branch, w.State)
	return err
}
