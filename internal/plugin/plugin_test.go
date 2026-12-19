package plugin

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestValidateID(t *testing.T) {
	validBuiltin := []ID{"codex", "claude", "agy", "apple", "a", "my-cli-2"}
	for _, id := range validBuiltin {
		if err := ValidateID(id, OriginBuiltin); err != nil {
			t.Errorf("ValidateID(%q, builtin) = %v, want nil", id, err)
		}
		if err := ValidateID(id, OriginExternal); err == nil {
			t.Errorf("ValidateID(%q, external) succeeded for bare ID", id)
		}
	}
	for _, reserved := range []ID{"", "custom", "shell", "none", "Codex", "acme/codex", "-codex"} {
		if err := ValidateID(reserved, OriginBuiltin); err == nil {
			t.Errorf("ValidateID(%q, builtin) succeeded, want error", reserved)
		}
	}

	validExternal := []ID{
		"acme/codex",
		"community/code-puppy",
		"a/b",
		ID(strings.Repeat("a", 32) + "/" + strings.Repeat("b", 60)), // exactly 93 bytes -> "plugin-" + id == 100 bytes
	}
	for _, id := range validExternal {
		if len(id) > MaxExternalIDBytes {
			t.Fatalf("fixture %q exceeds %d bytes", id, MaxExternalIDBytes)
		}
		if err := ValidateID(id, OriginExternal); err != nil {
			t.Errorf("ValidateID(%q, external) = %v, want nil", id, err)
		}
		if err := ValidateID(id, OriginBuiltin); err == nil {
			t.Errorf("ValidateID(%q, builtin) succeeded for namespaced ID", id)
		}
	}
	invalidExternal := []ID{
		"codex",
		"bbflow/codex",
		"builtin/codex",
		"acme/a/b",
		"Acme/codex",
		"acme/Codex",
		"acme/-codex",
		"-acme/codex",
		"acme/",
		"/codex",
		ID(strings.Repeat("a", 32) + "/" + strings.Repeat("b", 61)), // 94 bytes -> "plugin-" + id == 101 bytes
	}
	for _, id := range invalidExternal {
		if err := ValidateID(id, OriginExternal); err == nil {
			t.Errorf("ValidateID(%q, external) succeeded, want error", id)
		}
	}
}

// testModels is a static model list with one model. testModel and testEffort are the
// bindings that a mode of a manifest with models and thinking efforts needs.
const (
	testModels = `"models":{"source":"static","items":[{"id":"m1","name":"M1"}]}`
	testModel  = `"model":{"args":["--model","{model}"]}`
	testEffort = `"effort":{"style":"separate","args":["--effort","{effort}"]}`
)

func TestParseManifestStrict(t *testing.T) {
	// Minimal terminal-only, title-only, and terminal+title external manifests are all valid.
	validCases := []string{
		`{"apiVersion":2,"id":"acme/terminal-only","name":"Terminal Only","program":"minimal","terminal":{}}`,
		`{"apiVersion":2,"id":"acme/title-only","name":"Title Only","program":"/usr/local/bin/titler","title":{"args":["--short"]}}`,
		`{"apiVersion":2,"id":"acme/both","name":"Both","program":"both",` + testModels + `,"terminal":{"args":["-i"],` + testModel + `},"title":{"name":"Both Short","args":["-p"],` + testModel + `,"argsSuffix":["-"],"defaultModel":"m1"}}`,
		`{"apiVersion":2,"id":"acme/suffix","name":"Suffix","program":"x",` + testModels + `,"terminal":{` + testModel + `,"effort":{"style":"model-suffix"}}}`,
		`{"apiVersion":2,"id":"acme/plain","name":"Plain","program":"x","permissions":[{"id":"default","label":"Default"}],"terminal":{"permissions":{"default":{}}}}`,
	}
	for _, body := range validCases {
		if _, err := ParseManifest([]byte(body)); err != nil {
			t.Fatalf("valid manifest %s failed: %v", body, err)
		}
	}

	// Unknown fields and invalid capability combinations are rejected.
	head := `{"apiVersion":2,"id":"acme/x","name":"X","program":"x",`
	badCases := map[string]string{
		"no capability":    `{"apiVersion":2,"id":"acme/x","name":"X","program":"x"}`,
		"unknown field":    head + `"terminal":{},"permission":[]}`,
		"version 1 field":  head + `"session":{}}`,
		"no version":       `{"id":"acme/x","name":"X","program":"x","terminal":{}}`,
		"newer version":    `{"apiVersion":4,"id":"acme/x","name":"X","program":"x","terminal":{}}`,
		"bare id":          `{"apiVersion":2,"id":"codex","name":"X","program":"x","terminal":{}}`,
		"reserved ns":      `{"apiVersion":2,"id":"bbflow/x","name":"X","program":"x","terminal":{}}`,
		"trailing json":    head + `"terminal":{}} {}`,
		"empty static":     head + `"models":{"source":"static","items":[]},"terminal":{` + testModel + `}}`,
		"missing cmd":      head + `"models":{"source":"command"},"terminal":{` + testModel + `}}`,
		"bad quote":        head + `"terminal":{"args":["it's"]}}`,
		"bad backslash":    head + `"terminal":{"args":["a\\b"]}}`,
		"bad suffix quote": head + `"terminal":{"argsSuffix":["it's"]}}`,
		"bad title quote":  head + `"title":{"args":["it's"]}}`,
		"title bad model":  head + `"title":{"defaultModel":"m1"}}`,
		"usage title-only": head + `"title":{},"usage":{"command":"echo ok"}}`,
		"chat title-only":  head + `"title":{},"chat":{"args":["-p"],"message":{"style":"positional-after-dash"},"resume":["{id}"]}}`,
		"bad program":      `{"apiVersion":2,"id":"acme/x","name":"X","program":"x; id","terminal":{}}`,
		"rel program":      `{"apiVersion":2,"id":"acme/x","name":"X","program":"./x","terminal":{}}`,
		"suffix args":      head + testModels + `,"terminal":{` + testModel + `,"effort":{"style":"model-suffix","args":["--effort","{effort}"]}}}`,
		"empty usage":      head + `"terminal":{},"usage":{}}`,
		"bad first":        head + `"terminal":{"message":{"style":"positional"}}}`,
		"bad flag":         head + `"terminal":{"message":{"style":"flag-equals","flag":"prompt"}}}`,
		"spaced name":      `{"apiVersion":2,"id":"acme/x","name":"  X  ","program":"x","terminal":{}}`,
		"spaced title":     head + `"title":{"name":"X "}}`,
		"spaced label":     head + `"permissions":[{"id":"ask","label":" Ask"}],"terminal":{"permissions":{"ask":{}}}}`,
		"spaced model":     head + `"models":{"source":"static","items":[{"id":"m","name":"M "}]},"terminal":{` + testModel + `}}`,
		"effort twice":     head + `"models":{"source":"static","items":[{"id":"m","name":"M","efforts":["low","low"]}]},"terminal":{` + testModel + `}}`,
		"choice twice":     head + `"models":{"source":"static","items":[{"id":"m","name":"M"}],"efforts":["high","high"]},"terminal":{` + testModel + `,` + testEffort + `}}`,
	}
	for name, body := range badCases {
		if _, err := ParseManifest([]byte(body)); err == nil {
			t.Errorf("%s: ParseManifest succeeded, want error", name)
		}
	}
}

// Each mode binds each choice of the manifest, and it binds no other choice.
func TestEachModeBindsEachChoice(t *testing.T) {
	const chat = `"message":{"style":"positional-after-dash"},"resume":["--resume","{id}"]`
	manifest := func(body string) string {
		return `{"apiVersion":2,"id":"acme/x","name":"X","program":"x",` + body + `}`
	}
	valid := manifest(testModels[:len(testModels)-1] + `,"efforts":["low"]},` +
		`"permissions":[{"id":"ask","label":"Ask"}],"inputs":[{"id":"issue","label":"Issue"}],` +
		`"terminal":{` + testModel + `,` + testEffort + `,"permissions":{"ask":{"args":["--ask"]}},"inputs":{"issue":{"args":["--issue","{value}"]}}},` +
		`"chat":{"args":["-p"],` + testModel + `,` + testEffort + `,"permissions":{"ask":{}},"inputs":{"issue":{"args":["{value}"]}},` + chat + `},` +
		`"title":{` + testModel + `,` + testEffort + `}`)
	if _, err := ParseManifest([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ body, want string }{
		"model without models":    {`"terminal":{` + testModel + `}`, "terminal.model and terminal.effort require models"},
		"effort without models":   {`"terminal":{` + testEffort + `}`, "terminal.model and terminal.effort require models"},
		"models without model":    {testModels + `,"terminal":{}`, "terminal needs model or a startup step with {model}"},
		"title without model":     {testModels + `,"terminal":{` + testModel + `},"title":{}`, "title.model is required"},
		"chat without model":      {testModels + `,"terminal":{` + testModel + `},"chat":{"args":["-p"],` + chat + `}`, "chat.model is required"},
		"effort in one mode":      {testModels + `,"terminal":{` + testModel + `,` + testEffort + `},"title":{` + testModel + `}`, "title.effort is required"},
		"effort only in title":    {testModels + `,"terminal":{` + testModel + `},"title":{` + testModel + `,` + testEffort + `}`, "terminal.effort is required"},
		"efforts without effort":  {testModels[:len(testModels)-1] + `,"efforts":["low"]},"terminal":{` + testModel + `}`, "models.efforts requires effort in each mode"},
		"model without {model}":   {testModels + `,"terminal":{"model":{"args":["--model"]}}`, "terminal.model.args must contain {model} exactly once"},
		"model without args":      {testModels + `,"terminal":{"model":{}}`, "terminal.model.args is required"},
		"effort without {effort}": {testModels + `,"terminal":{` + testModel + `,"effort":{"style":"separate","args":["--effort"]}}`, "terminal.effort.args must contain {effort} exactly once"},
		"effort style":            {testModels + `,"terminal":{` + testModel + `,"effort":{"style":"flag"}}`, "terminal.effort.style"},
		"permission not bound":    {`"permissions":[{"id":"ask","label":"Ask"}],"terminal":{}`, `terminal.permissions has no binding of the permission mode "ask"`},
		"chat permission":         {`"permissions":[{"id":"ask","label":"Ask"}],"terminal":{"permissions":{"ask":{}}},"chat":{"args":["-p"],` + chat + `}`, `chat.permissions has no binding of the permission mode "ask"`},
		"unknown permission":      {`"terminal":{"permissions":{"ask":{}}}`, `terminal.permissions binds "ask", which permissions does not have`},
		"permission quote":        {`"permissions":[{"id":"ask","label":"Ask"}],"terminal":{"permissions":{"ask":{"args":["it's"]}}}`, "single quotes"},
		"permission id":           {`"permissions":[{"id":"Ask","label":"Ask"}],"terminal":{"permissions":{"Ask":{}}}`, `invalid permission id "Ask"`},
		"permission twice":        {`"permissions":[{"id":"ask","label":"Ask"},{"id":"ask","label":"Other"}],"terminal":{"permissions":{"ask":{}}}`, `duplicate permission id "ask"`},
		"input not bound":         {`"inputs":[{"id":"issue","label":"Issue"}],"terminal":{}`, `terminal needs a binding in terminal.inputs or a startup step for the input "issue"`},
		"unknown input":           {`"terminal":{"inputs":{"issue":{"args":["{value}"]}}}`, `terminal.inputs binds "issue", which inputs does not have`},
		"title permissions":       {`"title":{"permissions":{}}`, `unknown field "permissions"`},
		"title-only permissions":  {`"permissions":[{"id":"ask","label":"Ask"}],"title":{}`, "permissions and inputs require terminal"},
		"binding field":           {`"permissions":[{"id":"ask","label":"Ask"}],"terminal":{"permissions":{"ask":{"flag":["--ask"]}}}`, `unknown field "flag"`},
	} {
		_, err := ParseManifest([]byte(manifest(c.body)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
}

func TestFormatArgCrossShell(t *testing.T) {
	// Verify formatting rules directly.
	cases := map[string]string{
		"--no-alt-screen":             "--no-alt-screen",
		"model_reasoning_effort=high": "model_reasoning_effort=high",
		"":                            `""`,
		"hello world":                 "'hello world'",
		"~/dir":                       "'~/dir'",
		"name=~/x":                    "'name=~/x'",
		"=word":                       "'=word'",
		"a$b":                         "'a$b'",
		"a;b":                         "'a;b'",
	}
	for token, want := range cases {
		if got := FormatArg(token); got != want {
			t.Errorf("FormatArg(%q) = %q, want %q", token, got, want)
		}
	}

	// Verify real POSIX shells and zsh pass the exact same token text for every formatted arg.
	shells := []string{"/bin/sh"}
	for _, name := range []string{"bash", "zsh"} {
		if path, err := exec.LookPath(name); err == nil {
			shells = append(shells, path)
		}
	}
	tokens := []string{"--no-alt-screen", "model_reasoning_effort=high", "", "hello world", "~/dir", "name=~/x", "=word", "a$HOME", "a; echo bad"}
	for _, shell := range shells {
		for _, token := range tokens {
			formatted := FormatArg(token)
			cmd := exec.Command(shell, "-c", "printf '%s' "+formatted)
			out, err := cmd.Output()
			if err != nil {
				t.Errorf("%s failed on %q (%s): %v", shell, token, formatted, err)
				continue
			}
			if string(out) != token {
				t.Errorf("%s passed %q for token %q (%s)", shell, string(out), token, formatted)
			}
		}
	}
}

func TestCommandsOfEachMode(t *testing.T) {
	m, err := ParseManifest([]byte(`{
		"apiVersion": 2,
		"id": "acme/demo",
		"name": "Demo",
		"program": "demo",
		"models": {
			"source": "static",
			"items": [{"id": "m1", "name": "M1", "efforts": ["low", "high"], "default": "low"}],
			"efforts": ["low", "high"]
		},
		"permissions": [
			{"id": "read-only", "label": "Read Only"},
			{"id": "default", "label": "Default"}
		],
		"terminal": {
			"args": ["--flag", "name=~/x"],
			"model": {"args": ["--model", "{model}"]},
			"effort": {"style": "separate", "args": ["--effort", "{effort}"]},
			"permissions": {"read-only": {"args": ["--mode", "read only"]}, "default": {}},
			"argsSuffix": ["--tui"],
			"message": {"style": "flag-equals", "flag": "--prompt"}
		},
		"chat": {
			"args": ["run"],
			"model": {"args": ["-m", "{model}"]},
			"effort": {"style": "separate", "args": ["--think={effort}"]},
			"permissions": {"read-only": {"args": ["--sandbox"]}, "default": {}},
			"argsSuffix": ["--json"],
			"message": {"style": "positional-after-dash"},
			"resume": ["--resume", "{id}"],
			"handoff": ["--add-dir", "{folder}"]
		},
		"title": {
			"args": ["title", "--no-tools"],
			"model": {"args": ["--model", "{model}"]},
			"effort": {"style": "separate", "args": ["--effort", "{effort}"]},
			"argsSuffix": ["-"],
			"defaultModel": "m1",
			"defaultEffort": "low"
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	base := BaseCommand(m, ModeTerminal, "")
	if base != "demo --flag 'name=~/x'" {
		t.Fatalf("BaseCommand = %q", base)
	}
	full := WithChoices(m, ModeTerminal, base, "m1", "high", "read-only", nil)
	if want := "demo --flag 'name=~/x' --model m1 --effort high --mode 'read only' --tui"; full != want {
		t.Fatalf("WithChoices = %q, want %q", full, want)
	}
	if withMsg := WithMessage(m, ModeTerminal, full, "'/tmp/msg.txt'"); withMsg != full+` --prompt="$(cat '/tmp/msg.txt')"` {
		t.Fatalf("WithMessage = %q", withMsg)
	}
	// A permission mode without arguments and an empty choice add nothing.
	if got := WithChoices(m, ModeTerminal, base, "", "", "default", nil); got != base+" --tui" {
		t.Fatalf("WithChoices without options = %q", got)
	}

	// A chat turn has the arguments and the bindings of its own mode.
	chat := WithChoices(m, ModeChat, BaseCommand(m, ModeChat, "/opt/demo"), "m1", "high", "read-only", nil)
	if want := "/opt/demo run -m m1 --think=high --sandbox --json"; chat != want {
		t.Fatalf("chat command = %q, want %q", chat, want)
	}
	if got := WithChat(m, chat, "abc-123", "'/tmp/handoff'"); got != chat+" --resume abc-123" {
		t.Fatalf("WithChat with a native session = %q", got)
	}
	if got := WithChat(m, chat, "", "'/tmp/hand off'"); got != chat+" --add-dir '/tmp/hand off'" {
		t.Fatalf("WithChat with a handoff folder = %q", got)
	}
	if got := WithChat(m, chat, "", ""); got != chat {
		t.Fatalf("WithChat without a native session or a folder = %q", got)
	}
	if got := WithMessage(m, ModeChat, chat, "'/tmp/msg.txt'"); got != chat+` -- "$(cat '/tmp/msg.txt')"` {
		t.Fatalf("WithMessage of a chat turn = %q", got)
	}

	if titleCmd := TitleCommand(m, "/opt/demo", "m1", "high"); titleCmd != "/opt/demo title --no-tools --model m1 --effort high -" {
		t.Fatalf("TitleCommand = %q", titleCmd)
	}

	// The choices of a mode are checked against the bindings of that mode.
	for _, mode := range []Mode{ModeTerminal, ModeChat} {
		if err := ValidateChoices(m, mode, "m1", "high", "read-only"); err != nil {
			t.Errorf("%s: %v", mode, err)
		}
		if err := ValidateChoices(m, mode, "", "", "auto"); err == nil {
			t.Errorf("%s accepted an unknown permission mode", mode)
		}
	}
	if err := ValidateChoices(m, ModeTitle, "m1", "low", "read-only"); err == nil {
		t.Error("the title mode accepted a permission mode")
	}

	// Title-only plugin ignores any path argument and keeps manifest.Program.
	titleOnly, err := ParseManifest([]byte(`{
		"apiVersion": 2,
		"id": "acme/titler",
		"name": "Titler",
		"program": "/usr/local/bin/titler",
		"title": {"args": ["--once"]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if cmd := TitleCommand(titleOnly, "/other/bin", "", ""); cmd != "/usr/local/bin/titler --once" {
		t.Fatalf("title-only TitleCommand = %q", cmd)
	}
	if err := ValidateChoices(titleOnly, ModeTerminal, "", "", ""); err == nil {
		t.Error("a title-only plugin has a terminal mode")
	}
}

// With the model-suffix style, the effort is a part of the model ID, and an effort
// needs a model.
func TestModelSuffixEffort(t *testing.T) {
	m, err := ParseManifest([]byte(`{"apiVersion":2,"id":"acme/suffix","name":"Suffix","program":"x",` + testModels + `,"terminal":{` + testModel + `,"effort":{"style":"model-suffix"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := WithChoices(m, ModeTerminal, "x", "m1", "high", "", nil); got != "x --model m1-high" {
		t.Fatalf("model and effort = %q", got)
	}
	if got := WithChoices(m, ModeTerminal, "x", "m1", "", "", nil); got != "x --model m1" {
		t.Fatalf("model = %q", got)
	}
	if err := ValidateChoices(m, ModeTerminal, "", "high", ""); err == nil || !strings.Contains(err.Error(), "choose a Suffix model before its effort") {
		t.Fatalf("an effort without a model: %v", err)
	}
	if d := Describe(NewExternal(m)); d.Models == nil || d.Models.Effort == nil || d.Models.Effort.Style != EffortModelSuffix {
		t.Fatalf("descriptor = %+v", d.Models)
	}
	// A view offers one list of efforts for a tool, so each mode has the same style.
	chat := `,"chat":{"args":["-p"],"message":{"style":"positional-after-dash"},"resume":["--resume","{id}"],` + testModel + `,` + testEffort + `}`
	_, err = ParseManifest([]byte(`{"apiVersion":2,"id":"acme/suffix","name":"Suffix","program":"x",` + testModels + `,"terminal":{` + testModel + `,"effort":{"style":"model-suffix"}}` + chat + `}`))
	if err == nil || !strings.Contains(err.Error(), `chat.effort.style must be "model-suffix", as in the other modes`) {
		t.Fatalf("a chat with another effort style: %v", err)
	}
}

func TestTitleMessage(t *testing.T) {
	manifest := func(title string) string {
		return `{"apiVersion":2,"id":"acme/puppy","name":"Puppy","program":"puppy",` +
			`"models":{"source":"static","items":[{"id":"gpt-6-luna","name":"Luna"}],"efforts":["low"]},` +
			`"terminal":{` + testModel + `,` + testEffort + `},"title":{` + testModel + `,` + testEffort + `,` + title + `}}`
	}
	for name, c := range map[string]struct{ title, want string }{
		"flag-equals": {
			`"args":["--no-tools"],"argsSuffix":["--quiet"],"message":{"style":"flag-equals","flag":"--prompt"},"defaultModel":"gpt-6-luna"`,
			`/opt/puppy --no-tools --model gpt-6-luna --effort low --quiet --prompt="$(cat)"`,
		},
		"positional-after-dash": {
			`"args":["run"],"argsSuffix":["--quiet"],"message":{"style":"positional-after-dash"}`,
			`/opt/puppy run --model gpt-6-luna --effort low --quiet -- "$(cat)"`,
		},
	} {
		m, err := ParseManifest([]byte(manifest(c.title)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := TitleCommand(m, "/opt/puppy", "gpt-6-luna", "low"); got != c.want {
			t.Errorf("%s: TitleCommand = %q, want %q", name, got, c.want)
		}
		if !Describe(NewExternal(m)).TitleInArguments {
			t.Errorf("%s: titleInArguments is false", name)
		}
	}

	for name, c := range map[string]struct{ title, want string }{
		"bad flag":        {`"message":{"style":"flag-equals","flag":"prompt"}`, "title.message.flag"},
		"no flag":         {`"message":{"style":"flag-equals"}`, "title.message.flag"},
		"flag positional": {`"message":{"style":"positional-after-dash","flag":"--prompt"}`, "title.message.flag"},
		"unknown style":   {`"message":{"style":"positional"}`, "title.message.style"},
		"unknown field":   {`"message":{"style":"positional-after-dash","quote":true}`, "quote"},
	} {
		_, err := ParseManifest([]byte(manifest(c.title)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one that names %s", name, err, c.want)
		}
	}

	// Without title.message, the request stays on standard input only.
	m, err := ParseManifest([]byte(manifest(`"args":["--no-tools"]`)))
	if err != nil {
		t.Fatal(err)
	}
	if got := TitleCommand(m, "", "", ""); got != "puppy --no-tools" {
		t.Errorf("TitleCommand = %q", got)
	}
	if Describe(NewExternal(m)).TitleInArguments {
		t.Error("titleInArguments is true without title.message")
	}
}

func TestInputs(t *testing.T) {
	manifest := func(inputs, bindings string) string {
		return `{"apiVersion":2,"id":"acme/ticket","name":"Ticket","program":"ticket",` + testModels + `,` +
			`"permissions":[{"id":"auto","label":"Auto"}],"inputs":` + inputs + `,` +
			`"terminal":{` + testModel + `,"permissions":{"auto":{"args":["--auto"]}},"inputs":` + bindings + `,` +
			`"message":{"style":"positional-after-dash"}}}`
	}
	m, err := ParseManifest([]byte(manifest(
		`[{"id":"issue","label":"Issue"},{"id":"env","label":"Target"}]`,
		`{"env":{"args":["--target={value}"]},"issue":{"args":["--issue","{value}"]}}`)))
	if err != nil {
		t.Fatal(err)
	}
	values := map[InputID]string{"issue": "XYZABCD-123", "env": "stage.eu"}
	// The inputs follow the order of the inputs list, not of the bindings.
	command := WithChoices(m, ModeTerminal, "ticket", "m1", "", "auto", values)
	if want := "ticket --model m1 --auto --issue XYZABCD-123 --target=stage.eu"; command != want {
		t.Fatalf("WithChoices = %q, want %q", command, want)
	}
	if got := WithMessage(m, ModeTerminal, command, "'/tmp/msg.txt'"); got != command+` -- "$(cat '/tmp/msg.txt')"` {
		t.Fatalf("WithMessage after the inputs = %q", got)
	}
	if got := WithChoices(m, ModeTerminal, "ticket ", "", "", "", map[InputID]string{"env": "prod"}); got != "ticket --target=prod" {
		t.Fatalf("an input without a value added a flag: %q", got)
	}
	if got := WithChoices(m, ModeTerminal, "ticket", "", "", "", nil); got != "ticket" {
		t.Fatalf("WithChoices without values = %q", got)
	}
	d := Describe(NewExternal(m))
	if !reflect.DeepEqual(d.Inputs, []InputDescriptor{{ID: "issue", Label: "Issue"}, {ID: "env", Label: "Target"}}) {
		t.Fatalf("descriptor inputs = %+v", d.Inputs)
	}
	if data, _ := json.Marshal(d); strings.Contains(string(data), "{value}") {
		t.Fatal("the descriptor shows the arguments of an input", string(data))
	}
	if positional, err := ParseManifest([]byte(manifest(`[{"id":"issue","label":"Issue"}]`, `{"issue":{"args":["{value}"]}}`))); err != nil {
		t.Fatal(err)
	} else if got := WithChoices(positional, ModeTerminal, "ticket", "", "", "", map[InputID]string{"issue": "XYZABCD-1"}); got != "ticket XYZABCD-1" {
		t.Fatalf("positional input = %q", got)
	}

	if err := ValidateInputs(m, values, true); err != nil {
		t.Fatal(err)
	}
	if err := ValidateInputs(m, map[InputID]string{"issue": "XYZABCD-123"}, false); err != nil {
		t.Fatal("a draft can save without each input:", err)
	}
	for name, c := range map[string]struct {
		values   map[InputID]string
		complete bool
		want     string
	}{
		"missing":      {map[InputID]string{"issue": "XYZABCD-123"}, true, "enter Target before you start Ticket"},
		"empty":        {map[InputID]string{"issue": "XYZABCD-123", "env": ""}, true, "enter Target"},
		"unknown":      {map[InputID]string{"other": "x"}, false, `Ticket has no input "other"`},
		"space":        {map[InputID]string{"issue": "XYZ 1"}, false, "Issue has at most 200"},
		"shell":        {map[InputID]string{"issue": "$(id)"}, false, "Issue has at most 200"},
		"leading dash": {map[InputID]string{"issue": "-rf"}, false, "Issue has at most 200"},
		"quote":        {map[InputID]string{"issue": "a'b"}, false, "Issue has at most 200"},
		"too long":     {map[InputID]string{"issue": strings.Repeat("a", 201)}, false, "Issue has at most 200"},
		"no inputs":    {map[InputID]string{"issue": "x"}, false, "has no input"},
	} {
		target := m
		if name == "no inputs" {
			target.Inputs = nil
		}
		if err := ValidateInputs(target, c.values, c.complete); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}

	one := func(binding string) (string, string) {
		return `[{"id":"issue","label":"Issue"}]`, `{"issue":` + binding + `}`
	}
	for name, c := range map[string]struct{ inputs, bindings, want string }{
		"bad id":         {`[{"id":"Issue","label":"Issue"}]`, `{"Issue":{"args":["{value}"]}}`, `invalid input id "Issue"`},
		"duplicate":      {`[{"id":"issue","label":"Issue"},{"id":"issue","label":"Other"}]`, `{"issue":{"args":["{value}"]}}`, `duplicate input id "issue"`},
		"no label":       {`[{"id":"issue","label":""}]`, `{"issue":{"args":["{value}"]}}`, `input "issue" label`},
		"unknown field":  {`[{"id":"issue","label":"Issue","required":true}]`, `{"issue":{"args":["{value}"]}}`, `unknown field "required"`},
		"too many":       {`[` + strings.TrimSuffix(strings.Repeat(`{"id":"a","label":"A"},`, MaxInputs+1), ",") + `]`, `{"a":{"args":["{value}"]}}`, "at most 8 inputs"},
		"no args":        {`[{"id":"issue","label":"Issue"}]`, `{"issue":{}}`, `terminal.inputs "issue" args is required`},
		"no placeholder": {`[{"id":"issue","label":"Issue"}]`, `{"issue":{"args":["--issue"]}}`, `terminal.inputs "issue" args must contain {value} exactly once`},
	} {
		_, err := ParseManifest([]byte(manifest(c.inputs, c.bindings)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
	for name, c := range map[string]struct{ binding, want string }{
		"two values":    {`{"args":["{value}","{value}"]}`, "exactly once"},
		"quote in args": {`{"args":["--issue='{value}'"]}`, "single quotes"},
	} {
		_, err := ParseManifest([]byte(manifest(one(c.binding))))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
}

type stubRunner struct {
	exec  func(ctx context.Context, command string, extraEnv []string, timeout time.Duration, limit int) (string, error)
	until func(command, input string, done func([]byte) bool, extraEnv []string) (string, error)
}

func (s stubRunner) ExecProgram(ctx context.Context, executable string, args, env []string, timeout time.Duration, limit int) (string, error) {
	return s.Exec(ctx, executable+" "+strings.Join(args, " "), env, timeout, limit)
}

func (s stubRunner) Exec(ctx context.Context, command string, extraEnv []string, timeout time.Duration, limit int) (string, error) {
	return s.exec(ctx, command, extraEnv, timeout, limit)
}

func (s stubRunner) ExecUntil(_ context.Context, command, input string, done func([]byte) bool, extraEnv []string, _ time.Duration, _ int) (string, error) {
	return s.until(command, input, done, extraEnv)
}

func TestExternalCommandsAndValidation(t *testing.T) {
	m, err := ParseManifest([]byte(`{
		"apiVersion": 2,
		"id": "acme/runner",
		"name": "Runner",
		"program": "runner",
		"models": {
			"source": "command",
			"command": "echo models"
		},
		"terminal": {
			"model": {"args": ["--model", "{model}"]}
		},
		"usage": {
			"command": "echo usage"
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	ext := NewExternal(m)

	home, _ := os.UserHomeDir()
	var gotEnv []string
	run := stubRunner{exec: func(_ context.Context, command string, extraEnv []string, _ time.Duration, _ int) (string, error) {
		gotEnv = extraEnv
		if command == "echo models" {
			return `{"source":"runner models","models":[{"id":"m1","name":"Model 1","efforts":["low","high"],"default":"low"}],"efforts":["low","high"]}`, nil
		}
		return `{"plan":"pro","groups":[{"windows":[{"label":"5-hour","used":42.26,"resets":"2026-12-05T20:00:00Z"}]}]}`, nil
	}}

	catalog, err := ext.ListModels(context.Background(), run, "~/bin/runner")
	if err != nil {
		t.Fatal(err)
	}
	wantProgram := "BBFLOW_PROGRAM=" + filepath.Join(home, "bin/runner")
	if !reflect.DeepEqual(gotEnv, []string{"BBFLOW_PLUGIN_API=3", "BBFLOW_PLUGIN_ID=acme/runner", wantProgram}) {
		t.Fatalf("unexpected env: %#v", gotEnv)
	}
	if len(catalog.Models) != 1 || catalog.Models[0].ID != "m1" || catalog.Type != "acme/runner" {
		t.Fatalf("unexpected catalog: %+v", catalog)
	}

	report, err := ext.CheckUsage(context.Background(), run, "")
	if err != nil {
		t.Fatal(err)
	}
	if report.Plan != "pro" || len(report.Groups) != 1 || report.Groups[0].Windows[0].Used != 42.3 {
		t.Fatalf("unexpected usage report: %+v", report)
	}

	// An explicit 0 is valid.
	zeroRun := stubRunner{exec: func(context.Context, string, []string, time.Duration, int) (string, error) {
		return `{"groups":[{"windows":[{"label":"Weekly","used":0}]}]}`, nil
	}}
	if report, err := ext.CheckUsage(context.Background(), zeroRun, ""); err != nil || report.Groups[0].Windows[0].Used != 0 {
		t.Fatalf("used 0: %+v %v", report, err)
	}

	// Out-of-range used values must return an error instead of silently clamping. A
	// window without a number in used would show all of its limit left.
	for _, bad := range []string{
		`{"groups":[{"windows":[{"label":"Weekly"}]}]}`,
		`{"groups":[{"windows":[{"label":"Weekly","used":null}]}]}`,
		`{"groups":[{"windows":[{"label":"5-hour","used":4200}]}]}`,
		`{"groups":[{"windows":[{"label":"5-hour","used":-1}]}]}`,
		`{"groups":[{"windows":[{"label":"5-hour","used":100.1}]}]}`,
		`{"groups":[]}`,
		`{"groups":[{"windows":[{"label":"5-hour","used":10,"resets":"tomorrow"}]}]}`,
	} {
		badRun := stubRunner{exec: func(context.Context, string, []string, time.Duration, int) (string, error) {
			return bad, nil
		}}
		if _, err := ext.CheckUsage(context.Background(), badRun, ""); err == nil {
			t.Errorf("CheckUsage accepted invalid report %s", bad)
		}
	}
}

// The clients read the efforts of each model, so a model list always has the key.
func TestModelListsAlwaysHaveEfforts(t *testing.T) {
	m := Manifest{
		APIVersion: CurrentAPIVersion, ID: "acme/static", Name: "Static", Program: "static",
		Models:   &ModelSpec{Source: SourceStatic, Items: []ModelItem{{ID: "m1", Name: "M1"}}},
		Terminal: &TerminalSpec{ModeSpec: ModeSpec{Model: &Binding{Args: []string{"--model", "{model}"}}}},
	}
	catalog, err := json.Marshal(StaticCatalog(m))
	if err != nil || !strings.Contains(string(catalog), `{"id":"m1","name":"M1","efforts":[]}`) {
		t.Fatalf("static list %s %v", catalog, err)
	}
	listed, err := ValidateCatalog(Catalog{Models: []Model{{ID: "m2"}}})
	if err != nil {
		t.Fatal(err)
	}
	if catalog, err = json.Marshal(listed); err != nil || !strings.Contains(string(catalog), `{"id":"m2","name":"m2","efforts":[]}`) {
		t.Fatalf("command list %s %v", catalog, err)
	}
}

// A CLI path can have ~ in a folder name, as before format 30. The shell expands only a ~
// at the start of a word.
func TestValidPathAcceptsATildeInAFolderName(t *testing.T) {
	for _, path := range []string{"/opt/tools~old/claude", "~/bin/claude", "claude"} {
		if err := ValidPath(path); err != nil {
			t.Errorf("%q: %v", path, err)
		}
	}
	for _, path := range []string{"bin/claude", "/a b/claude", "$HOME/claude"} {
		if err := ValidPath(path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
}

// A chat needs fixed arguments, a message, one {id} in the resume options, and the token
// {folder} once in the handoff options. Each token follows the rules of the other
// argument lists. Its message spec follows the rules of the message of a terminal.
func TestChatSpecIsChecked(t *testing.T) {
	base := func() Manifest {
		return Manifest{
			APIVersion: CurrentAPIVersion, ID: "acme/chat", Name: "Chat", Program: "chat",
			Terminal: &TerminalSpec{},
			Chat: &ChatSpec{
				ModeSpec: ModeSpec{ArgsSuffix: []string{"-p"}, Message: &MessageArgSpec{Style: MessageArgPositionalAfterDash}},
				Resume:   []string{"--resume", "{id}"}, Handoff: []string{"--add-dir", "{folder}"},
			},
		}
	}
	if err := ValidateManifest(base(), OriginExternal); err != nil {
		t.Fatalf("a valid chat: %v", err)
	}
	for name, change := range map[string]func(*Manifest){
		"no terminal":              func(m *Manifest) { m.Terminal = nil },
		"no message":               func(m *Manifest) { m.Chat.Message = nil },
		"no arguments":             func(m *Manifest) { m.Chat.ArgsSuffix = nil },
		"no id in resume":          func(m *Manifest) { m.Chat.Resume = []string{"--resume"} },
		"two ids in resume":        func(m *Manifest) { m.Chat.Resume = []string{"{id}", "{id}"} },
		"no folder in handoff":     func(m *Manifest) { m.Chat.Handoff = []string{"--add-dir"} },
		"flag-equals without flag": func(m *Manifest) { m.Chat.Message = &MessageArgSpec{Style: MessageArgFlagEquals} },
		"quote in args":            func(m *Manifest) { m.Chat.Args = []string{"-p", "it's"} },
		"quote in the suffix":      func(m *Manifest) { m.Chat.ArgsSuffix = []string{"-p", "it's"} },
		"quote in resume":          func(m *Manifest) { m.Chat.Resume = []string{"--resume", "'{id}'; id"} },
		"backslash in handoff":     func(m *Manifest) { m.Chat.Handoff = []string{`--add-dir\`, "{folder}"} },
		"folder inside a token":    func(m *Manifest) { m.Chat.Handoff = []string{"--add-dir={folder}"} },
	} {
		m := base()
		change(&m)
		if err := ValidateManifest(m, OriginExternal); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A chat with fixed arguments only before its options is valid too.
	m := base()
	m.Chat.Args, m.Chat.ArgsSuffix = []string{"exec"}, nil
	if err := ValidateManifest(m, OriginExternal); err != nil {
		t.Fatalf("a chat with args: %v", err)
	}
}

// A chat with the acp protocol passes the model, the effort, the message, the resume, and
// the handoff folder over ACP, so it has no bindings for them. The binding of a
// permission mode has arguments, or the ACP session mode that the turn sets.
func TestACPChatIsChecked(t *testing.T) {
	manifest := func(terminal, chat string) string {
		return `{"apiVersion":2,"id":"acme/acp","name":"ACP","program":"x",` +
			`"models":{"source":"static","items":[{"id":"m1","name":"M1"}],"efforts":["low"]},` +
			`"permissions":[{"id":"auto","label":"Auto"},{"id":"skip","label":"Skip"}],"inputs":[{"id":"issue","label":"Issue"}],` +
			`"terminal":{` + testModel + `,"effort":{"style":"model-suffix"},"inputs":{"issue":{"args":["--issue","{value}"]}},` + terminal + `},` +
			`"chat":` + chat + `}`
	}
	const terminal = `"permissions":{"auto":{"args":["--auto"]},"skip":{"args":["--yolo"]}}`
	const bindings = `"permissions":{"auto":{"mode":"auto"},"skip":{"args":["--yolo"]}},"inputs":{"issue":{"args":["--issue","{value}"]}}`
	m, err := ParseManifest([]byte(manifest(terminal, `{"protocol":"acp","args":["acp"],`+bindings+`}`)))
	if err != nil {
		t.Fatal(err)
	}
	if !m.Chat.ACP() || !TakesMessage(m, ModeChat) {
		t.Fatalf("chat = %+v", m.Chat)
	}
	// The command has the arguments of a permission mode and of the inputs, and nothing
	// for the model, the effort, or a session mode.
	inputs := map[InputID]string{"issue": "QA-1"}
	base := BaseCommand(m, ModeChat, "")
	if got := WithChoices(m, ModeChat, base, "m1", "low", "auto", inputs); got != "x acp --issue QA-1" {
		t.Errorf("ACP command with a session mode = %q", got)
	}
	if got := WithChoices(m, ModeChat, base, "", "", "skip", inputs); got != "x acp --yolo --issue QA-1" {
		t.Errorf("ACP command with a permission option = %q", got)
	}
	if m.Chat.Permissions["auto"].Mode != "auto" || m.Chat.Permissions["skip"].Mode != "" {
		t.Errorf("permission bindings = %+v", m.Chat.Permissions)
	}
	// An ACP turn takes the model and the effort of the plugin without bindings. Each
	// mode accepts the same choices, so the model-suffix style of the terminal needs a
	// model before the effort also in an ACP turn.
	if err := ValidateChoices(m, ModeChat, "m1", "low", "auto"); err != nil {
		t.Errorf("choices of an ACP turn: %v", err)
	}
	for _, mode := range []Mode{ModeTerminal, ModeChat} {
		if err := ValidateChoices(m, mode, "", "low", ""); err == nil || !strings.Contains(err.Error(), "choose a ACP model before its effort") {
			t.Errorf("%s: an effort without a model: %v", mode, err)
		}
	}
	if err := ValidateChoices(m, ModeChat, "", "", "other"); err == nil {
		t.Error("an ACP turn accepted an unknown permission mode")
	}
	for name, c := range map[string]struct{ terminal, chat, want string }{
		"unknown protocol":     {terminal, `{"protocol":"rpc",` + bindings + `}`, `chat.protocol must be "acp", "codex" or absent`},
		"model":                {terminal, `{"protocol":"acp",` + testModel + `,` + bindings + `}`, "chat with the acp protocol takes no model and no effort"},
		"effort":               {terminal, `{"protocol":"acp",` + testEffort + `,` + bindings + `}`, "chat with the acp protocol takes no model and no effort"},
		"message":              {terminal, `{"protocol":"acp","message":{"style":"positional-after-dash"},` + bindings + `}`, "takes no resume, handoff, or message"},
		"resume":               {terminal, `{"protocol":"acp","resume":["--resume","{id}"],` + bindings + `}`, "takes no resume, handoff, or message"},
		"args and mode":        {terminal, `{"protocol":"acp","permissions":{"auto":{"mode":"auto","args":["--auto"]},"skip":{}},"inputs":{"issue":{"args":["{value}"]}}}`, `chat.permissions "auto" has args and mode`},
		"permission not bound": {terminal, `{"protocol":"acp","permissions":{"auto":{"mode":"auto"}},"inputs":{"issue":{"args":["{value}"]}}}`, `chat.permissions has no binding of the permission mode "skip"`},
		"input not bound":      {terminal, `{"protocol":"acp","permissions":{"auto":{},"skip":{}}}`, `chat.inputs has no binding of the input "issue"`},
		"mode with a control":  {terminal, `{"protocol":"acp","permissions":{"auto":{"mode":"a\u0007"},"skip":{}},"inputs":{"issue":{"args":["{value}"]}}}`, `chat.permissions "auto" mode must be 1 to 200 characters`},
		"mode of an input":     {terminal, `{"protocol":"acp","permissions":{"auto":{},"skip":{}},"inputs":{"issue":{"args":["{value}"],"mode":"x"}}}`, `chat.inputs "issue": mode is only for a permission mode`},
		"mode in a terminal":   {`"permissions":{"auto":{"mode":"auto"},"skip":{}}`, `{"protocol":"acp",` + bindings + `}`, `terminal.permissions "auto": mode is only for a chat with the acp protocol`},
		"mode in a print chat": {terminal, `{"args":["-p"],` + testModel + `,"effort":{"style":"model-suffix"},` + bindings + `,"message":{"style":"positional-after-dash"},"resume":["{id}"]}`, `chat.permissions "auto": mode is only for a chat with the acp protocol`},
	} {
		_, err := ParseManifest([]byte(manifest(c.terminal, c.chat)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
	// An ACP chat needs no fixed arguments: the program itself can be the ACP server.
	if _, err := ParseManifest([]byte(manifest(terminal, `{"protocol":"acp",`+bindings+`}`))); err != nil {
		t.Errorf("an ACP chat without arguments: %v", err)
	}
}
