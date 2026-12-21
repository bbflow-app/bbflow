package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxManifestBytes limits the size of a single plugin manifest file.
	MaxManifestBytes = 128 << 10
	// MaxExternalPlugins limits the number of installed external plugins.
	MaxExternalPlugins = 50
	// MaxExternalIDBytes ensures `"plugin-" + id` stays within the 100-byte Tool.ID limit.
	MaxExternalIDBytes = 93
	// MaxCommandBytes is the limit of one submitted shell line.
	MaxCommandBytes = 1000
	// MaxNameRunes is the limit of a display name, such as the name of a tool.
	MaxNameRunes = 200
	// MaxInputs limits the launch inputs of one plugin.
	MaxInputs = 8
)

var (
	builtinIDPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	externalIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9-]{0,59}$`)
	programPattern    = regexp.MustCompile(`^[A-Za-z0-9_./~+@-]+$`)
	modelPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,199}$`)
	effortPattern     = regexp.MustCompile(`^[a-z]{1,20}$`)
	permissionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,49}$`)
	inputIDPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,49}$`)
	flagNamePattern   = regexp.MustCompile(`^-[A-Za-z0-9_-]+$`)
	envNamePattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)
)

var (
	reservedBareIDs    = []ID{"custom", "shell", "none"}
	reservedNamespaces = []string{"bbflow", "builtin"}
)

// ParseManifest strictly decodes a JSON external plugin manifest and validates it for
// OriginExternal.
func ParseManifest(data []byte) (Manifest, error) {
	m, err := DecodeManifest(data)
	if err != nil {
		return Manifest{}, err
	}
	if err := ValidateManifest(m, OriginExternal); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// DecodeManifest decodes a JSON plugin manifest of apiVersion 2 or of the current
// version. It returns the manifest in the current format. It rejects unknown fields,
// trailing content, and oversized inputs. It does not validate the manifest.
func DecodeManifest(data []byte) (Manifest, error) {
	if len(data) > MaxManifestBytes {
		return Manifest{}, fmt.Errorf("plugin manifest exceeds %d bytes", MaxManifestBytes)
	}
	return decodeManifest(data, true)
}

// UnmarshalJSON reads a saved manifest of apiVersion 2 or of the current version. Unlike
// DecodeManifest, it ignores unknown fields, as the other saved settings do.
func (m *Manifest) UnmarshalJSON(data []byte) error {
	decoded, err := decodeManifest(data, false)
	if err != nil {
		return err
	}
	*m = decoded
	return nil
}

// decodeManifest decodes a manifest in the format of its apiVersion. With strict, it
// rejects unknown fields and trailing content.
func decodeManifest(data []byte, strict bool) (Manifest, error) {
	var head struct {
		APIVersion int `json:"apiVersion"`
	}
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&head); err != nil {
		return Manifest{}, fmt.Errorf("parse plugin manifest: %w", err)
	}
	if head.APIVersion > CurrentAPIVersion || head.APIVersion == 1 {
		return Manifest{}, unsupportedVersion(head.APIVersion)
	}
	decode := func(value any) error {
		dec := json.NewDecoder(bytes.NewReader(data))
		if strict {
			dec.DisallowUnknownFields()
		}
		if err := dec.Decode(value); err != nil {
			return fmt.Errorf("parse plugin manifest: %w", err)
		}
		if err := dec.Decode(&struct{}{}); strict && !errors.Is(err, io.EOF) {
			return errors.New("plugin manifest must contain one JSON object")
		}
		return nil
	}
	if head.APIVersion == 2 {
		var old manifestV2
		if err := decode(&old); err != nil {
			return Manifest{}, err
		}
		return old.upgrade(), nil
	}
	// plain has the fields of Manifest without UnmarshalJSON.
	type plain Manifest
	var m plain
	if err := decode(&m); err != nil {
		return Manifest{}, err
	}
	return Manifest(m), nil
}

func unsupportedVersion(version int) error {
	return fmt.Errorf("unsupported plugin apiVersion %d; supported versions are 2 and %d", version, CurrentAPIVersion)
}

// CheckManifest decodes and validates a JSON external plugin manifest, as ParseManifest
// does. It returns each error of the manifest, not only the first one: each unknown
// field, then each error of ManifestErrors. JSON that is not valid, or that has a value
// of another type than its field, gives that one error, because the other fields can
// then not be read.
func CheckManifest(data []byte) (Manifest, []error) {
	m, strict := DecodeManifest(data)
	if strict == nil {
		if errs := ManifestErrors(m, OriginExternal); len(errs) > 0 {
			return Manifest{}, errs
		}
		return m, nil
	}
	if len(data) > MaxManifestBytes {
		return Manifest{}, []error{strict}
	}
	loose, err := decodeManifest(data, false)
	var value any
	var head struct {
		APIVersion int `json:"apiVersion"`
	}
	if err != nil || json.Unmarshal(data, &value) != nil || json.Unmarshal(data, &head) != nil {
		return Manifest{}, []error{strict}
	}
	// A manifest has the fields of its own apiVersion.
	typ := reflect.TypeFor[Manifest]()
	if head.APIVersion == 2 {
		typ = reflect.TypeFor[manifestV2]()
	}
	unknown := unknownFields(value, typ, "")
	if len(unknown) == 0 {
		return Manifest{}, []error{strict}
	}
	return Manifest{}, append(unknown, ManifestErrors(loose, OriginExternal)...)
}

// jsonFields returns the type of each field of a struct type by its JSON name in lower
// case, with the fields of its embedded structs.
func jsonFields(typ reflect.Type) map[string]reflect.Type {
	fields := map[string]reflect.Type{}
	for i := range typ.NumField() {
		field := typ.Field(i)
		if field.Anonymous {
			maps.Copy(fields, jsonFields(field.Type))
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		fields[strings.ToLower(name)] = field.Type
	}
	return fields
}

// unknownFields returns an error for each field of a decoded JSON value that the Go
// type does not have. path names the value in the manifest, or is empty for the
// manifest. A field name matches without regard to case, as in encoding/json.
func unknownFields(value any, typ reflect.Type, path string) []error {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	var errs []error
	switch typ.Kind() {
	case reflect.Struct:
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		fields := jsonFields(typ)
		for _, key := range slices.Sorted(maps.Keys(object)) {
			field, known := fields[strings.ToLower(key)]
			switch {
			case known && path == "":
				errs = append(errs, unknownFields(object[key], field, key)...)
			case known:
				errs = append(errs, unknownFields(object[key], field, path+"."+key)...)
			case path == "":
				errs = append(errs, fmt.Errorf("unknown field %q", key))
			default:
				errs = append(errs, fmt.Errorf("%s: unknown field %q", path, key))
			}
		}
	case reflect.Slice:
		list, _ := value.([]any)
		for i, item := range list {
			errs = append(errs, unknownFields(item, typ.Elem(), fmt.Sprintf("%s[%d]", path, i))...)
		}
	case reflect.Map:
		object, _ := value.(map[string]any)
		for _, key := range slices.Sorted(maps.Keys(object)) {
			errs = append(errs, unknownFields(object[key], typ.Elem(), path+"."+key)...)
		}
	default:
		// A value of another kind, such as a text or a number, has no fields.
	}
	return errs
}

// ValidateID checks a plugin ID of OriginBuiltin or OriginExternal. Built-in IDs are
// bare slugs without "/". External IDs use "<namespace>/<name>", and the pattern keeps
// them within MaxExternalIDBytes.
func ValidateID(id ID, origin Origin) error {
	if origin == OriginBuiltin {
		if slices.Contains(reservedBareIDs, id) || !builtinIDPattern.MatchString(string(id)) {
			return fmt.Errorf("built-in plugin ID %q must be a lowercase slug without /", id)
		}
		return nil
	}
	if !externalIDPattern.MatchString(string(id)) {
		return fmt.Errorf("external plugin ID %q must use <namespace>/<name> in lowercase ASCII (at most %d bytes)", id, MaxExternalIDBytes)
	}
	ns, _, _ := strings.Cut(string(id), "/")
	if slices.Contains(reservedNamespaces, ns) {
		return fmt.Errorf("plugin namespace %q is reserved", ns)
	}
	return nil
}

// ValidPath checks an optional CLI path: empty, a bare program name, or a path starting
// with / or ~/. It permits only characters that the shell does not interpret (except a
// leading ~).
func ValidPath(path string) error {
	if path == "" {
		return nil
	}
	if len(path) > 500 || !programPattern.MatchString(path) {
		return errors.New("a CLI path has at most 500 letters, digits, and the characters _ . / ~ + @ -, without spaces")
	}
	if strings.Contains(path, "/") && !strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "~/") {
		return errors.New("a CLI path with a folder must start with / or ~/, because tools run in different folders")
	}
	return nil
}

// ValidName checks a display name: 1 to 200 Unicode characters without control characters.
func ValidName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxNameRunes || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errors.New("name must be 1 to 200 characters without control characters")
	}
	return name, nil
}

// validManifestName checks a name of a manifest. Unlike ValidName, it rejects spaces at
// the start and the end, because bbflow saves and compares the name as it is.
func validManifestName(name string) error {
	if strings.TrimSpace(name) != name {
		return errors.New("name must not start or end with a space")
	}
	_, err := ValidName(name)
	return err
}

// ValidateCommand checks one submitted shell command line.
func ValidateCommand(command string) error {
	if len(command) > MaxCommandBytes || !utf8.ValidString(command) || strings.IndexFunc(command, unicode.IsControl) >= 0 {
		return errors.New("startup command must be one line, at most 1000 bytes, without control characters")
	}
	return nil
}

// ValidModelName checks a model identifier.
func ValidModelName(model string) bool {
	return modelPattern.MatchString(model)
}

// ValidEffortName checks a thinking effort identifier.
func ValidEffortName(effort string) bool {
	return effortPattern.MatchString(effort)
}

// validateArgToken checks one literal argument token for cross-shell safety across sh,
// bash, zsh, and fish. Single quotes and backslashes behave differently inside single
// quotes in fish versus POSIX shells, so both are rejected in manifest tokens.
func validateArgToken(token string) error {
	if !utf8.ValidString(token) || strings.IndexFunc(token, unicode.IsControl) >= 0 {
		return errors.New("argument tokens must be valid UTF-8 without control characters")
	}
	if strings.ContainsAny(token, `'\`) {
		return fmt.Errorf("argument token %q cannot contain single quotes or backslashes", token)
	}
	return nil
}

// problems collects the errors of a manifest, in the order of its checks.
type problems struct{ errs []error }

func (p *problems) add(err error) {
	if err != nil {
		p.errs = append(p.errs, err)
	}
}

func (p *problems) addf(format string, args ...any) {
	p.errs = append(p.errs, fmt.Errorf(format, args...))
}

// ValidateManifest checks all fields of a plugin Manifest in the current format, and
// returns its first error. The origin selects the form of the ID.
func ValidateManifest(m Manifest, origin Origin) error {
	if errs := ManifestErrors(m, origin); len(errs) > 0 {
		return errs[0]
	}
	return nil
}

// ManifestErrors checks all fields of a plugin Manifest and returns each error, in the
// order of the checks. The origin selects the form of the ID. A check that needs the
// result of a failed check is left out, so that one mistake gives one error.
func ManifestErrors(m Manifest, origin Origin) []error {
	p := &problems{}
	if m.APIVersion != CurrentAPIVersion {
		p.add(unsupportedVersion(m.APIVersion))
	}
	p.add(ValidateID(m.ID, origin))
	if err := validManifestName(m.Name); err != nil {
		p.addf("plugin name: %w", err)
	}
	if m.Tools != nil || m.Executable != "" || m.Version != "" || m.Update {
		m.checkTools(p, origin)
		return p.errs
	}
	p.add(validateIcon(m.Icon))
	// A command with a part that failed its check has no useful length. program and
	// models tell that these parts have no error.
	before := len(p.errs)
	if m.Program == "" {
		p.addf("plugin program is required")
	} else {
		p.add(ValidPath(m.Program))
	}
	program := len(p.errs) == before
	if m.Terminal == nil && m.Title == nil {
		p.addf("plugin must declare terminal, title, or both")
	}
	if m.Terminal == nil {
		if m.Chat != nil {
			p.addf("chat requires terminal")
		}
		if len(m.Permissions) > 0 || len(m.Inputs) > 0 {
			p.addf("permissions and inputs require terminal")
		}
		if m.Usage != nil {
			p.addf("usage requires terminal")
		}
	}
	effort := m.effort() != nil
	before = len(p.errs)
	if m.Models != nil {
		validateModelSpec(p, m.Models, effort)
	}
	models := len(p.errs) == before
	validatePermissions(p, m.Permissions)
	validateInputs(p, m.Inputs)
	// typed has the launch inputs and the model that a startup step of the terminal types.
	typed := typedChoices{}
	if m.Terminal != nil {
		typed.inputs, typed.model = validateStartup(p, m)
	}
	// The protocol of a chat selects the rules of its bindings, so its error comes first.
	if m.Chat != nil && m.Chat.Protocol != "" && !m.Chat.RPC() {
		p.addf(`chat.protocol must be "acp", "codex" or absent`)
	}
	for _, mode := range []Mode{ModeTerminal, ModeChat, ModeTitle} {
		validateMode(p, m, mode, effort, program, typed)
	}
	if m.Chat != nil {
		validateChat(p, m.Chat)
	}
	if m.Title != nil {
		validateTitleSpec(p, m, program && models)
	}
	if m.Usage != nil {
		if strings.TrimSpace(m.Usage.Command) == "" {
			p.addf("usage.command is required")
		} else if err := ValidateCommand(m.Usage.Command); err != nil {
			p.addf("usage.command: %w", err)
		}
		if _, known := usageFormats[m.Usage.Format]; m.Usage.Format != "" && !known {
			p.addf("usage.format must be %q, %q, or %q", FormatCodexUsage, FormatClaudeUsage, FormatAgyUsage)
		}
	}
	return p.errs
}

// validateTitleSpec checks the title of a manifest. validateMode checks its arguments
// and its bindings. shared tells that the program and the models of the manifest have no
// error, so the title command has a useful length.
func validateTitleSpec(p *problems, m Manifest, shared bool) {
	spec := m.Title
	before := len(p.errs)
	if spec.Name != "" {
		if err := validManifestName(spec.Name); err != nil {
			p.addf("title.name: %w", err)
		}
	}
	if err := ValidateChoices(m, ModeTitle, spec.DefaultModel, spec.DefaultEffort, ""); err != nil {
		p.addf("title defaults: %w", err)
	}
	if shared && len(p.errs) == before && modeTokensValid(m.Mode(ModeTitle)) {
		if err := ValidateCommand(TitleCommand(m, "", spec.DefaultModel, spec.DefaultEffort)); err != nil {
			p.addf("title command: %w", err)
		}
	}
}

// validateModelSpec checks the model list of a manifest. effort tells that the modes
// bind the thinking effort.
func validateModelSpec(p *problems, spec *ModelSpec, effort bool) {
	switch spec.Source {
	case SourceStatic:
		if len(spec.Items) == 0 {
			p.addf("models.items must be non-empty when models.source is static")
		}
		if spec.Command != "" || spec.Format != "" {
			p.addf("models.command and models.format are allowed only when models.source is command")
		}
		seen := map[string]bool{}
		for _, item := range spec.Items {
			switch {
			case !modelPattern.MatchString(item.ID):
				p.addf("invalid model id %q", item.ID)
			case seen[item.ID]:
				p.addf("duplicate model id %q", item.ID)
			}
			seen[item.ID] = true
			if err := validManifestName(item.Name); err != nil {
				p.addf("model %q name: %w", item.ID, err)
			}
			for i, e := range item.Efforts {
				switch {
				case !effortPattern.MatchString(e):
					p.addf("model %q has invalid effort %q", item.ID, e)
				case slices.Contains(item.Efforts[:i], e):
					p.addf("model %q has the effort %q twice", item.ID, e)
				}
			}
			if item.Default != "" && !slices.Contains(item.Efforts, item.Default) {
				p.addf("model %q default effort %q is not in its efforts", item.ID, item.Default)
			}
		}
	case SourceCommand:
		if len(spec.Items) > 0 {
			p.addf("models.items is allowed only when models.source is static")
		}
		if strings.TrimSpace(spec.Command) == "" {
			p.addf("models.command is required when models.source is command")
		} else if err := ValidateCommand(spec.Command); err != nil {
			p.addf("models.command: %w", err)
		}
		if _, known := modelFormats[spec.Format]; spec.Format != "" && !known {
			p.addf("models.format must be %q, %q, %q, or %q", FormatCodexModels, FormatClaudeModels, FormatAgyModels, FormatPiModels)
		}
	default:
		p.addf("models.source must be %q or %q", SourceStatic, SourceCommand)
	}
	if len(spec.Efforts) > 0 && !effort {
		p.addf("models.efforts requires effort in each mode")
	}
	for i, e := range spec.Efforts {
		switch {
		case !effortPattern.MatchString(e):
			p.addf("models.efforts has invalid effort %q", e)
		case slices.Contains(spec.Efforts[:i], e):
			p.addf("models.efforts has the effort %q twice", e)
		}
	}
}

// typedChoices are the choices that a startup step of the terminal types, so the
// terminal needs no binding for them.
type typedChoices struct {
	inputs map[InputID]bool
	model  bool
}

// modeTokensValid reports that each fixed token of a mode passes validateArgToken, so
// that the command of the mode has a useful length.
func modeTokensValid(spec *ModeSpec) bool {
	if spec == nil {
		return false
	}
	for name, value := range spec.Env {
		if !envNamePattern.MatchString(name) || validateArgToken(value) != nil {
			return false
		}
	}
	for _, tokens := range [][]string{spec.Args, spec.ArgsSuffix} {
		for _, token := range tokens {
			if validateArgToken(token) != nil {
				return false
			}
		}
	}
	return true
}

// validateMode checks the arguments and the bindings of one mode of m. Each mode
// delivers each choice of the manifest, so that a choice of the user works in each mode.
// A mode delivers a choice with a binding. Two cases need no binding: a choice that a
// startup step of the terminal types, and the model and effort of a chat with the
// acp or codex protocol. effort tells that a mode of the manifest
// binds the thinking effort. program tells that the program has no error.
func validateMode(p *problems, m Manifest, mode Mode, effort, program bool, typed typedChoices) {
	spec := m.Mode(mode)
	if spec == nil {
		return
	}
	rpc := mode == ModeChat && m.Chat.RPC()
	validateEnv(p, fmt.Sprintf("%s.env", mode), spec.Env)
	for _, list := range []struct {
		field  string
		tokens []string
	}{{"args", spec.Args}, {"argsSuffix", spec.ArgsSuffix}} {
		for _, token := range list.tokens {
			if err := validateArgToken(token); err != nil {
				p.addf("%s.%s: %w", mode, list.field, err)
			}
		}
	}
	switch {
	case m.Models == nil && (spec.Model != nil || spec.Effort != nil):
		p.addf("%s.model and %s.effort require models", mode, mode)
	case rpc && (spec.Model != nil || spec.Effort != nil):
		p.addf("chat with the %s protocol takes no model and no effort", m.Chat.Protocol)
	case rpc:
	case m.Models != nil && spec.Model == nil && mode == ModeTerminal && !typed.model:
		p.addf("terminal needs model or a startup step with {model}, because the manifest has models")
	case m.Models != nil && spec.Model == nil && mode != ModeTerminal:
		p.addf("%s.model is required, because the manifest has models", mode)
	}
	if effort && spec.Effort == nil && !rpc {
		p.addf("%s.effort is required, because another mode has effort", mode)
	}
	if spec.Model != nil {
		p.add(validateTemplateArgs(fmt.Sprintf("%s.model.args", mode), spec.Model.Args, "{model}"))
		if spec.Model.Mode != "" {
			p.addf("%s.model: mode is only for a permission mode of a chat with the acp protocol", mode)
		}
	}
	if spec.Effort != nil {
		switch spec.Effort.Style {
		case EffortSeparate:
			p.add(validateTemplateArgs(fmt.Sprintf("%s.effort.args", mode), spec.Effort.Args, "{effort}"))
		case EffortModelSuffix:
			if len(spec.Effort.Args) > 0 {
				p.addf("%s.effort: model-suffix effort cannot define args", mode)
			}
		default:
			p.addf("%s.effort.style must be %q or %q", mode, EffortSeparate, EffortModelSuffix)
		}
		// A view offers one list of efforts for each tool, in each mode.
		if first := m.effort(); first != nil && spec.Effort.Style != first.Style {
			p.addf("%s.effort.style must be %q, as in the other modes", mode, first.Style)
		}
	}
	if spec.Message != nil {
		p.add(validateMessageArgSpec(fmt.Sprintf("%s.message", mode), spec.Message))
	}
	if mode == ModeTitle {
		return
	}
	for _, permission := range m.Permissions {
		binding, ok := spec.Permissions[permission.ID]
		if !ok {
			p.addf("%s.permissions has no binding of the permission mode %q", mode, permission.ID)
			continue
		}
		for _, arg := range binding.Args {
			if err := validateArgToken(arg); err != nil {
				p.addf("%s.permissions %q args: %w", mode, permission.ID, err)
			}
		}
		switch {
		case binding.Mode == "":
		case !rpc || !m.Chat.ACP():
			p.addf("%s.permissions %q: mode is only for a chat with the acp protocol", mode, permission.ID)
		case len(binding.Args) > 0:
			p.addf("%s.permissions %q has args and mode; declare one of them", mode, permission.ID)
		default:
			if _, err := ValidName(binding.Mode); err != nil || strings.TrimSpace(binding.Mode) != binding.Mode {
				p.addf("%s.permissions %q mode must be 1 to 200 characters without control characters", mode, permission.ID)
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(spec.Permissions)) {
		if !slices.ContainsFunc(m.Permissions, func(permission Permission) bool { return permission.ID == id }) {
			p.addf("%s.permissions binds %q, which permissions does not have", mode, id)
		}
	}
	for _, input := range m.Inputs {
		binding, ok := spec.Inputs[input.ID]
		switch {
		case ok:
			p.add(validateTemplateArgs(fmt.Sprintf("%s.inputs %q args", mode, input.ID), binding.Args, "{value}"))
			if binding.Mode != "" {
				p.addf("%s.inputs %q: mode is only for a permission mode of a chat with the acp protocol", mode, input.ID)
			}
		case mode == ModeTerminal && !typed.inputs[input.ID]:
			p.addf("terminal needs a binding in terminal.inputs or a startup step for the input %q", input.ID)
		case mode != ModeTerminal:
			p.addf("%s.inputs has no binding of the input %q", mode, input.ID)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(spec.Inputs)) {
		if _, ok := findInput(m.Inputs, id); !ok {
			p.addf("%s.inputs binds %q, which inputs does not have", mode, id)
		}
	}
	if program && modeTokensValid(spec) {
		if err := ValidateCommand(BaseCommand(m, mode, "")); err != nil {
			p.addf("%s base command: %w", mode, err)
		}
	}
}

// validateTemplateArgs checks an argument list with one placeholder. It returns the
// first error of the list.
func validateTemplateArgs(field string, tokens []string, placeholder string) error {
	if len(tokens) == 0 {
		return fmt.Errorf("%s is required", field)
	}
	count := 0
	for _, token := range tokens {
		if err := validateArgToken(token); err != nil {
			return fmt.Errorf("%s: %w", field, err)
		}
		count += strings.Count(token, placeholder)
	}
	if count != 1 {
		return fmt.Errorf("%s must contain %s exactly once", field, placeholder)
	}
	return nil
}

func validatePermissions(p *problems, perms []Permission) {
	seen := map[string]bool{}
	for _, perm := range perms {
		switch {
		case !permissionPattern.MatchString(perm.ID):
			p.addf("invalid permission id %q", perm.ID)
		case seen[perm.ID]:
			p.addf("duplicate permission id %q", perm.ID)
		}
		seen[perm.ID] = true
		if err := validManifestName(perm.Label); err != nil {
			p.addf("permission %q label: %w", perm.ID, err)
		}
	}
}

func validateInputs(p *problems, inputs []Input) {
	if len(inputs) > MaxInputs {
		p.addf("inputs has at most %d inputs", MaxInputs)
	}
	seen := map[InputID]bool{}
	for _, input := range inputs {
		switch {
		case !inputIDPattern.MatchString(string(input.ID)):
			p.addf("invalid input id %q", input.ID)
		case seen[input.ID]:
			p.addf("duplicate input id %q", input.ID)
		}
		seen[input.ID] = true
		if err := validManifestName(input.Label); err != nil {
			p.addf("input %q label: %w", input.ID, err)
		}
	}
}

// validateEnv checks the environment variables of the manifest field with the name
// field, in the order of their names. A value has the rules of an argument token.
func validateEnv(p *problems, field string, env map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(env)) {
		if !envNamePattern.MatchString(name) {
			p.addf("%s: invalid variable name %q", field, name)
		}
		if err := validateArgToken(env[name]); err != nil {
			p.addf("%s %s: %w", field, name, err)
		}
	}
}

// validateMessageArgSpec checks the manifest field with the name field.
func validateMessageArgSpec(field string, spec *MessageArgSpec) error {
	switch spec.Style {
	case MessageArgPositionalAfterDash:
		if spec.Flag != "" {
			return fmt.Errorf("%s.flag is not used with positional-after-dash", field)
		}
		return nil
	case MessageArgFlagEquals:
		if !flagNamePattern.MatchString(spec.Flag) {
			return fmt.Errorf("%s.flag %q must be a CLI flag such as --prompt", field, spec.Flag)
		}
		return nil
	}
	return fmt.Errorf("%s.style must be %q or %q", field, MessageArgPositionalAfterDash, MessageArgFlagEquals)
}

// ValidateChoices checks model, effort, and permission selections against one mode of a
// plugin's manifest. Empty values select the CLI default. A terminal with a startup step
// for the model takes a model without a binding. A chat with the acp protocol takes the
// model and the effort of the plugin without bindings. An effort with the model-suffix
// style needs a model in each mode, so that each mode accepts the same choices.
func ValidateChoices(m Manifest, mode Mode, model, effort, permission string) error {
	spec := m.Mode(mode)
	if spec == nil {
		return fmt.Errorf("%s has no %s mode", m.Name, mode)
	}
	rpc := mode == ModeChat && m.Chat.RPC()
	if model != "" {
		if m.Models == nil {
			return fmt.Errorf("%s has no model selection", m.Name)
		}
		if !modelPattern.MatchString(model) {
			return errors.New("a model name has at most 200 letters, digits, and the characters . _ : / @ + -")
		}
	}
	if effort != "" {
		if spec.Effort == nil && !(rpc && m.effort() != nil) {
			return fmt.Errorf("%s has no thinking effort selection", m.Name)
		}
		if !effortPattern.MatchString(effort) {
			return errors.New("an effort is one lowercase word")
		}
		if binding := m.effort(); binding != nil && binding.Style == EffortModelSuffix && model == "" {
			return fmt.Errorf("choose a %s model before its effort", m.Name)
		}
	}
	if permission != "" {
		if _, ok := spec.Permissions[permission]; !ok {
			return fmt.Errorf("%s has no permission mode %q", m.Name, permission)
		}
	}
	return nil
}

// ValidInputValue checks the value of a launch input. It has the rules of a model name,
// so that the value is safe in a shell line without quotes.
func ValidInputValue(value string) bool {
	return modelPattern.MatchString(value)
}

// FilledInputs returns the values that are not empty, or nil when no value is left. An
// empty value is the same as no value.
func FilledInputs(values map[InputID]string) map[InputID]string {
	var filled map[InputID]string
	for id, value := range values {
		if value == "" {
			continue
		}
		if filled == nil {
			filled = map[InputID]string{}
		}
		filled[id] = value
	}
	return filled
}

// ValidateInputs checks the values of the launch inputs of a plugin. Each key must name
// an input of the manifest, and each value must pass ValidInputValue. An empty value is
// the same as no value. With complete, each input must have a value, as a start needs.
func ValidateInputs(m Manifest, values map[InputID]string, complete bool) error {
	inputs := m.Inputs
	for id, value := range values {
		input, ok := findInput(inputs, id)
		if !ok {
			return fmt.Errorf("%s has no input %q", m.Name, id)
		}
		if value != "" && !ValidInputValue(value) {
			return fmt.Errorf("%s has at most 200 letters, digits, and the characters . _ : / @ + -, and it starts with a letter or a digit", input.Label)
		}
	}
	if complete {
		for _, input := range inputs {
			if values[input.ID] == "" {
				return fmt.Errorf("enter %s before you start %s", input.Label, m.Name)
			}
		}
	}
	return nil
}

func findInput(inputs []Input, id InputID) (Input, bool) {
	for _, input := range inputs {
		if input.ID == id {
			return input, true
		}
	}
	return Input{}, false
}

// ValidateFirstMessage normalizes and checks the firstMessage setting of a plugin.
func ValidateFirstMessage(m Manifest, value string) (string, error) {
	hasFirst := TakesFirstMessage(m)
	switch {
	case value != "" && value != FirstArgument && value != FirstManual:
		return "", errors.New("the first message is argument or manual")
	case !hasFirst && value == FirstArgument:
		return "", fmt.Errorf("%s does not take the first message at its start", m.Name)
	case !hasFirst || value == FirstManual:
		return FirstManual, nil
	}
	return FirstArgument, nil
}

// ValidateCatalog checks and normalizes a model catalog that models.command printed.
func ValidateCatalog(catalog Catalog) (Catalog, error) {
	if len(catalog.Models) == 0 {
		return Catalog{}, errors.New("the list has no models")
	}
	out := Catalog{
		Type:    catalog.Type,
		Source:  strings.TrimSpace(catalog.Source),
		Models:  make([]Model, 0, len(catalog.Models)),
		Efforts: make([]string, 0, len(catalog.Efforts)),
	}
	seen := map[string]bool{}
	for _, item := range catalog.Models {
		if !modelPattern.MatchString(item.ID) {
			return Catalog{}, fmt.Errorf("invalid model id %q", item.ID)
		}
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = item.ID
		}
		if _, err := ValidName(name); err != nil {
			return Catalog{}, fmt.Errorf("model %q name: %w", item.ID, err)
		}
		efforts := make([]string, 0, len(item.Efforts))
		for _, e := range item.Efforts {
			if !effortPattern.MatchString(e) {
				return Catalog{}, fmt.Errorf("model %q has invalid effort %q", item.ID, e)
			}
			if !slices.Contains(efforts, e) {
				efforts = append(efforts, e)
			}
		}
		def := item.Default
		if def != "" && !slices.Contains(efforts, def) {
			return Catalog{}, fmt.Errorf("model %q default effort %q is not in its efforts", item.ID, def)
		}
		out.Models = append(out.Models, Model{ID: item.ID, Name: name, Efforts: efforts, Default: def})
	}
	for _, e := range catalog.Efforts {
		if !effortPattern.MatchString(e) {
			return Catalog{}, fmt.Errorf("invalid effort %q", e)
		}
		if !slices.Contains(out.Efforts, e) {
			out.Efforts = append(out.Efforts, e)
		}
	}
	return out, nil
}

// ValidateUsageReport checks and normalizes a usage report that usage.command printed. A
// report must have finite percentages in [0, 100]. It rejects other values rather than
// clamping them.
func ValidateUsageReport(report UsageReport) (UsageReport, error) {
	if len(report.Groups) == 0 {
		return UsageReport{}, errors.New("usage command printed no usage limits")
	}
	out := UsageReport{
		Plan:         strings.TrimSpace(report.Plan),
		Groups:       make([]UsageGroup, 0, len(report.Groups)),
		ResetCredits: report.ResetCredits,
	}
	if out.Plan != "" {
		if _, err := ValidName(out.Plan); err != nil {
			return UsageReport{}, fmt.Errorf("invalid plan name: %w", err)
		}
	}
	for _, g := range report.Groups {
		if len(g.Windows) == 0 {
			continue
		}
		name := strings.TrimSpace(g.Name)
		if name != "" {
			if _, err := ValidName(name); err != nil {
				return UsageReport{}, fmt.Errorf("invalid usage group name: %w", err)
			}
		}
		group := UsageGroup{Name: name, Windows: make([]UsageWindow, 0, len(g.Windows))}
		for _, w := range g.Windows {
			label, err := ValidName(w.Label)
			if err != nil {
				return UsageReport{}, fmt.Errorf("invalid usage window label: %w", err)
			}
			model := strings.TrimSpace(w.Model)
			if model != "" {
				if _, err := ValidName(model); err != nil {
					return UsageReport{}, fmt.Errorf("invalid usage window model: %w", err)
				}
			}
			if math.IsNaN(w.Used) || math.IsInf(w.Used, 0) || w.Used < 0 || w.Used > 100 {
				return UsageReport{}, fmt.Errorf("usage window %q has used %v outside 0..100", label, w.Used)
			}
			used := math.Round(w.Used*10) / 10
			resets := strings.TrimSpace(w.Resets)
			if resets != "" {
				parsed, err := time.Parse(time.RFC3339, resets)
				if err != nil {
					return UsageReport{}, fmt.Errorf("usage window %q has invalid reset time %q", label, resets)
				}
				resets = parsed.UTC().Format(time.RFC3339)
			}
			group.Windows = append(group.Windows, UsageWindow{Label: label, Model: model, Used: used, Resets: resets})
		}
		out.Groups = append(out.Groups, group)
	}
	if len(out.Groups) == 0 {
		return UsageReport{}, errors.New("usage command printed no usage limits")
	}
	return out, nil
}

// validateChat checks the fields of a chat that validateMode does not check: the
// protocol, and the options of the native session.
func validateChat(p *problems, chat *ChatSpec) {
	switch chat.Protocol {
	case "":
	case ChatCodex, ChatACP:
		if chat.Protocol == ChatCodex {
			for id, binding := range chat.Permissions {
				if !slices.Contains([]string{"ask", "read-only", "approve-for-me", "full-access"}, id) || len(binding.Args) > 0 {
					p.addf("invalid Codex chat permission %q", id)
				}
			}
		}
		if len(chat.Resume) > 0 || len(chat.Handoff) > 0 || chat.Message != nil {
			p.addf("chat with the %s protocol takes no resume, handoff, or message", chat.Protocol)
		}
		return
	default:
		// ManifestErrors reports the protocol.
		return
	}
	if chat.Message == nil {
		p.addf("chat.message is required")
	}
	if len(chat.Args) == 0 && len(chat.ArgsSuffix) == 0 {
		p.addf("chat.args or chat.argsSuffix is required")
	}
	for _, list := range [][]string{chat.Resume, chat.Handoff} {
		for _, token := range list {
			if err := validateArgToken(token); err != nil {
				p.addf("chat: %w", err)
			}
		}
	}
	if strings.Count(strings.Join(chat.Resume, " "), "{id}") != 1 {
		p.addf("chat.resume must contain {id} once")
	}
	// The path of the folder is a whole argument, so that bbflow can quote it.
	if len(chat.Handoff) > 0 && (strings.Count(strings.Join(chat.Handoff, " "), "{folder}") != 1 || !slices.Contains(chat.Handoff, "{folder}")) {
		p.addf("chat.handoff must contain the token {folder} once")
	}
}
