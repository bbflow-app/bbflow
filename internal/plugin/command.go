package plugin

import (
	"maps"
	"regexp"
	"slices"
	"strings"
)

// safeUnquotedArg matches argument tokens that sh, bash, zsh, and fish all pass unchanged
// without quotes. It excludes "~" anywhere (bash expands name=~/x) and leading "=" (zsh
// expands =word as a command path).
var safeUnquotedArg = regexp.MustCompile(`^[A-Za-z0-9_./:@+,-][A-Za-z0-9_./:@+=,-]*$`)

// FormatArg formats one manifest argument token for sh, bash, zsh, and fish. Tokens are
// assumed to have passed validateArgToken (no control characters, single quotes, or
// backslashes).
func FormatArg(token string) string {
	if token == "" {
		return `""`
	}
	if safeUnquotedArg.MatchString(token) {
		return token
	}
	return "'" + token + "'"
}

// FormatArgs formats a slice of manifest argument tokens into a space-separated fragment.
func FormatArgs(args []string) string {
	parts := make([]string, len(args))
	for i, arg := range args {
		parts[i] = FormatArg(arg)
	}
	return strings.Join(parts, " ")
}

// ResolveProgram returns the configured CLI path when non-empty, or the plugin's default
// program.
func ResolveProgram(m Manifest, path string) string {
	if path != "" {
		return path
	}
	return m.Program
}

// formatEnv returns the NAME=value words of env, sorted by name.
func formatEnv(env map[string]string) []string {
	names := slices.Sorted(maps.Keys(env))
	words := make([]string, len(names))
	for i, name := range names {
		words[i] = name + "=" + FormatArg(env[name])
	}
	return words
}

// withEnv puts the NAME=value words of env before command. sh, bash, zsh, and fish 3.1
// set these variables for the one command.
func withEnv(env map[string]string, command string) string {
	return strings.Join(append(formatEnv(env), command), " ")
}

// BaseCommand returns the start of the command of a mode, before the options of the
// choices: the environment variables of the mode, the CLI path (or the default program),
// and the fixed arguments of the mode.
func BaseCommand(m Manifest, mode Mode, path string) string {
	program := ResolveProgram(m, path)
	spec := m.Mode(mode)
	if spec == nil {
		return program
	}
	if len(spec.Args) > 0 {
		program += " " + FormatArgs(spec.Args)
	}
	return withEnv(spec.Env, program)
}

// modelValue returns the value of {model} for a chosen model and effort in a mode. With
// the model-suffix style, the effort is a part of the value.
func modelValue(spec *ModeSpec, model, effort string) string {
	if model != "" && effort != "" && spec.Effort != nil && spec.Effort.Style == EffortModelSuffix {
		return model + "-" + effort
	}
	return model
}

// WithChoices appends to base the arguments of a mode for the choices: the model, the
// effort, the permission mode, and the launch inputs in the order of the manifest. The
// ArgsSuffix of the mode follows them. An empty choice and an input without a value add
// nothing. A startup step or a chat protocol can deliver a choice without a binding.
func WithChoices(m Manifest, mode Mode, base, model, effort, permission string, inputs map[InputID]string) string {
	spec := m.Mode(mode)
	if spec == nil {
		return base
	}
	var parts []string
	if spec.Model != nil && model != "" {
		parts = append(parts, formatTemplate(spec.Model.Args, "{model}", modelValue(spec, model, effort)))
	}
	if spec.Effort != nil && spec.Effort.Style == EffortSeparate && effort != "" {
		parts = append(parts, formatTemplate(spec.Effort.Args, "{effort}", effort))
	}
	if binding, ok := spec.Permissions[permission]; ok && len(binding.Args) > 0 {
		parts = append(parts, FormatArgs(binding.Args))
	}
	for _, input := range m.Inputs {
		if binding, ok := spec.Inputs[input.ID]; ok && inputs[input.ID] != "" {
			parts = append(parts, formatTemplate(binding.Args, "{value}", inputs[input.ID]))
		}
	}
	if len(spec.ArgsSuffix) > 0 {
		parts = append(parts, FormatArgs(spec.ArgsSuffix))
	}
	if len(parts) == 0 {
		return base
	}
	if base = strings.TrimRight(base, " "); base != "" {
		parts = slices.Insert(parts, 0, base)
	}
	return strings.Join(parts, " ")
}

func formatTemplate(tokens []string, placeholder, value string) string {
	expanded := make([]string, len(tokens))
	for i, token := range tokens {
		expanded[i] = strings.ReplaceAll(token, placeholder, value)
	}
	return FormatArgs(expanded)
}

// nativeID matches a native session ID that a chat turn can pass to the shell. The ID
// comes from the output of the CLI, so the shell must read it as plain text.
var nativeID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidNativeID tells if id can be the native session ID of a chat turn.
func ValidNativeID(id string) bool { return nativeID.MatchString(id) }

// WithChat appends to the command of a chat turn the options of its native session. A
// turn that continues a native session gets the resume options with its ID, which must
// be a ValidNativeID. Another turn with a handoff folder gets the handoff options.
// quotedFolder is the shell-quoted path of the folder, or empty.
func WithChat(m Manifest, command, id, quotedFolder string) string {
	chat := m.Chat
	command = strings.TrimRight(command, " ")
	if ValidNativeID(id) {
		return command + " " + formatTemplate(chat.Resume, "{id}", id)
	}
	if quotedFolder == "" || len(chat.Handoff) == 0 {
		return command
	}
	parts := make([]string, len(chat.Handoff))
	for i, token := range chat.Handoff {
		parts[i] = FormatArg(token)
		if token == "{folder}" {
			parts[i] = quotedFolder
		}
	}
	return command + " " + strings.Join(parts, " ")
}

// WithMessage appends the message to the end of the command of a mode with Message.
// quotedFile is the shell-quoted path of a private file holding the message. The caller
// checks that the mode takes a message. For another mode, the command stays as it is.
func WithMessage(m Manifest, mode Mode, command, quotedFile string) string {
	spec := m.Mode(mode)
	if spec == nil || spec.Message == nil {
		return command
	}
	return withMessageArg(*spec.Message, command, "cat "+quotedFile)
}

// withMessageArg appends to command the argument of spec, with the output of reader as
// its value. reader is a shell command such as "cat" or "cat FILE".
func withMessageArg(spec MessageArgSpec, command, reader string) string {
	argument := `"$(` + reader + `)"`
	base := strings.TrimRight(command, " ")
	if spec.Style == MessageArgFlagEquals {
		return base + " " + spec.Flag + "=" + argument
	}
	return base + " -- " + argument
}

// TitleCommand builds the automatic title command of a plugin with Title. With
// Title.Message, its last argument reads the request from standard input. A plugin
// without sessions (such as Apple or a title-only external plugin) ignores program and
// always runs m.Program.
func TitleCommand(m Manifest, program, model, effort string) string {
	path := ""
	if m.HasSession() {
		path = program
	}
	command := WithChoices(m, ModeTitle, BaseCommand(m, ModeTitle, path), model, effort, "", nil)
	if m.Title.Message != nil {
		command = withMessageArg(*m.Title.Message, command, "cat")
	}
	return command
}

// StaticCatalog returns the model catalog of a plugin whose Models.Source is
// SourceStatic. Each model has an efforts list, also when its item has none.
func StaticCatalog(m Manifest) Catalog {
	efforts := append([]string{}, m.Models.Efforts...)
	models := make([]Model, len(m.Models.Items))
	for i, item := range m.Models.Items {
		models[i] = Model(item)
		if models[i].Efforts == nil {
			models[i].Efforts = []string{}
		}
	}
	return Catalog{Type: m.ID, Models: models, Efforts: efforts}
}
