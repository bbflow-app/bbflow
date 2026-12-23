package plugin

import (
	"reflect"
	"strings"
	"testing"
)

// texts returns the text of each error.
func texts(errs []error) []string {
	out := make([]string, len(errs))
	for i, err := range errs {
		out[i] = err.Error()
	}
	return out
}

// A manifest with several mistakes gives one error for each mistake, in the order of
// the checks. ValidateManifest and ParseManifest still give the first one.
func TestManifestErrorsReportsEachMistake(t *testing.T) {
	data := `{"apiVersion":0,"id":"Acme","name":" Acme","program":"acme",
"models":{"source":"static","items":[{"id":"fast","name":""},{"id":"fast","name":"Fast","efforts":["High"],"default":"low"}]},
"permissions":[{"id":"Safe","label":"Safe"},{"id":"safe","label":""}],
"inputs":[{"id":"ticket","label":"Ticket"},{"id":"ticket","label":"Again"}],
"terminal":{"args":["it's"],"env":{"1BAD":"x","OK":"a\\b"},"model":{"args":["--model"]},
"permissions":{"Safe":{},"safe":{}},"inputs":{"ticket":{"args":["--ticket"]}},
"startup":[{"expect":"(","send":"{input.other}","confirm":""},{"expect":"> ","send":"{message}","confirm":"ok"}]},
"usage":{"command":"","format":"other"}}`
	want := []string{
		`unsupported plugin apiVersion 0; the supported version is 3`,
		`external plugin ID "Acme" must use <namespace>/<name> in lowercase ASCII (at most 93 bytes)`,
		`plugin name: name must not start or end with a space`,
		`model "fast" name: name must be 1 to 200 characters without control characters`,
		`duplicate model id "fast"`,
		`model "fast" has invalid effort "High"`,
		`model "fast" default effort "low" is not in its efforts`,
		`invalid permission id "Safe"`,
		`permission "safe" label: name must be 1 to 200 characters without control characters`,
		`duplicate input id "ticket"`,
		"terminal.startup[0] expect: error parsing regexp: missing closing ): `(`",
		`terminal.startup[0]: inputs has no input "other"`,
		`terminal.startup[0] confirm: the pattern must have 1 to 500 bytes`,
		`terminal.startup[1]: the step with {message} has no confirm`,
		`terminal.env: invalid variable name "1BAD"`,
		`terminal.env OK: argument token "a\\b" cannot contain single quotes or backslashes`,
		`terminal.args: argument token "it's" cannot contain single quotes or backslashes`,
		`terminal.model.args must contain {model} exactly once`,
		`terminal.inputs "ticket" args must contain {value} exactly once`,
		`terminal.inputs "ticket" args must contain {value} exactly once`,
		`usage.command is required`,
		`usage.format must be "codex-usage", "claude-usage", "claude-usage-json", or "agy-usage"`,
	}
	m, errs := CheckManifest([]byte(data))
	if got := texts(errs); !reflect.DeepEqual(got, want) {
		t.Fatalf("errors:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !reflect.DeepEqual(m, Manifest{}) {
		t.Errorf("a manifest with errors gave the manifest %+v", m)
	}
	if _, err := ParseManifest([]byte(data)); err == nil || err.Error() != want[0] {
		t.Errorf("ParseManifest = %v, want the first error %q", err, want[0])
	}
}

// One mistake gives one error. A check that needs a part with an error is left out.
func TestManifestErrorsDoNotRepeatOneMistake(t *testing.T) {
	const head = `{"apiVersion":3,"id":"acme/one","name":"One",`
	for name, c := range map[string]struct{ manifest, want string }{
		// The base command and the title command have this program.
		"program":         {head + `"program":"a b","terminal":{},"title":{}}`, "a CLI path has at most 500"},
		"no program":      {head + `"terminal":{}}`, "plugin program is required"},
		"terminal token":  {head + `"program":"one","terminal":{"args":["a\u0007"]}}`, "terminal.args: argument tokens must be valid UTF-8"},
		"title token":     {head + `"program":"one","title":{"args":["a\u0007"]}}`, "title.args: argument tokens must be valid UTF-8"},
		"models in title": {head + `"program":"one","models":{"source":"static","items":[{"id":"fast","name":"Fast"}]},"title":{"model":{"args":["{model}\u0007"]}}}`, "title.model.args: argument tokens must be valid UTF-8"},
		// The step was meant to type the input, so the input needs no second error.
		"repeated step": {head + `"program":"one","inputs":[{"id":"ticket","label":"Ticket"}],"terminal":{"inputs":{"ticket":{"args":["{value}"]}},"startup":[{"expect":"ID:","send":"{input.ticket}","confirm":"ok"},{"expect":"ID:","send":"{input.ticket}","confirm":"ok"}]}}`, `terminal.inputs and a startup step both give the value of the input "ticket"`},
	} {
		_, errs := CheckManifest([]byte(c.manifest))
		got := texts(errs)
		if name == "repeated step" {
			// The second step has its own error, and the binding is reported once.
			if len(got) != 2 || !strings.Contains(got[0], c.want) || got[1] != "terminal.startup[1]: another step already types {input.ticket}" {
				t.Errorf("%s: errors %q", name, got)
			}
			continue
		}
		if len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: errors %q, want one with %q", name, got, c.want)
		}
	}
}

// CheckManifest names each unknown field with its place, and it still checks the other
// fields. JSON that cannot be read gives one error.
func TestCheckManifestReportsEachUnknownField(t *testing.T) {
	data := `{"apiVersion":3,"id":"acme/typo","name":"Typo","program":"typo","verison":2,
"models":{"source":"static","items":[{"id":"fast","name":"Fast"},{"id":"deep","name":"Deep","effort":"high"}]},
"inputs":[{"id":"ticket","label":"Ticket","required":true}],
"terminal":{"Args":["--tui"],"enviroment":{},"model":{"args":["{model}"],"flag":[]},"inputs":{"ticket":{"args":["{value}"],"flag":[]}},
"startup":[{"expect":"ID:","send":"{input.ticket}","confirm":"ok","reject":"no"}],"env":{"unknown":"a variable name is not a field"}},
"chat":{"args":["-p"],"presetArgs":[],"model":{"args":["{model}"]},"inputs":{"ticket":{"args":["{value}"]}},"message":{"style":"positional-after-dash","quote":true},"resume":["{id}"]}}`
	want := []string{
		`chat.message: unknown field "quote"`,
		`chat: unknown field "presetArgs"`,
		`inputs[0]: unknown field "required"`,
		`models.items[1]: unknown field "effort"`,
		`terminal: unknown field "enviroment"`,
		`terminal.inputs.ticket: unknown field "flag"`,
		`terminal.model: unknown field "flag"`,
		`terminal.startup[0]: unknown field "reject"`,
		`unknown field "verison"`,
		`terminal.inputs and a startup step both give the value of the input "ticket"; declare one of them`,
	}
	// Args is no error: a field name matches without regard to case, as in encoding/json.
	// The names of the variables in env are not fields.
	if _, errs := CheckManifest([]byte(data)); !reflect.DeepEqual(texts(errs), want) {
		t.Fatalf("errors:\n%s\nwant:\n%s", strings.Join(texts(errs), "\n"), strings.Join(want, "\n"))
	}
	// ParseManifest rejects the same manifest, with its first unknown field.
	if _, err := ParseManifest([]byte(data)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("ParseManifest = %v", err)
	}
	for name, c := range map[string]struct{ data, want string }{
		"not JSON":      {`{"apiVersion":3,`, "parse plugin manifest: unexpected EOF"},
		"wrong type":    {`{"apiVersion":"2","id":"Acme","name":""}`, "parse plugin manifest: json: cannot unmarshal string"},
		"two objects":   {`{"apiVersion":3,"id":"acme/two","name":"Two","program":"two","terminal":{}} {}`, "plugin manifest must contain one JSON object"},
		"too large":     {`{"name":"` + strings.Repeat("a", MaxManifestBytes) + `"}`, "plugin manifest exceeds"},
		"a list":        {`[]`, "parse plugin manifest: json: cannot unmarshal array"},
		"newer version": {`{"apiVersion":4,"id":"acme/new","name":"New","program":"new","terminal":{},"future":true}`, "unsupported plugin apiVersion 4"},
		"older version": {`{"apiVersion":2,"id":"acme/old","name":"Old","program":"old","terminal":{}}`, "unsupported plugin apiVersion 2"},
	} {
		_, errs := CheckManifest([]byte(c.data))
		if got := texts(errs); len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: errors %q, want one with %q", name, got, c.want)
			continue
		}
		if _, err := ParseManifest([]byte(c.data)); err == nil || err.Error() != errs[0].Error() {
			t.Errorf("%s: ParseManifest = %v, want %v", name, err, errs[0])
		}
	}
	valid := `{"apiVersion":3,"id":"acme/valid","name":"Valid","program":"valid","terminal":{}}`
	m, errs := CheckManifest([]byte(valid))
	if parsed, err := ParseManifest([]byte(valid)); len(errs) != 0 || err != nil || !reflect.DeepEqual(m, parsed) {
		t.Errorf("a valid manifest: %+v, %v; ParseManifest %+v, %v", m, errs, parsed, err)
	}
}
