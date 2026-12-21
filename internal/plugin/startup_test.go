package plugin

import (
	"strings"
	"testing"
)

// stepsManifest returns a manifest of a CLI that asks for a ticket and takes its model
// and its first message at its prompt. terminal has JSON fields of the terminal, and
// rest has JSON fields of the manifest.
func stepsManifest(terminal, rest string) string {
	if rest != "" {
		rest = "," + rest
	}
	return `{"apiVersion":3,"id":"acme/steps","name":"Steps","program":"steps","terminal":{` + terminal + `}` + rest + `}`
}

const (
	ticketInput = `"inputs":[{"id":"ticket","label":"Ticket"}]`
	ticketStep  = `{"expect":"Ticket ID:","send":"{input.ticket}","confirm":"Tracking ticket: {input.ticket}\\s"}`
	modelStep   = `{"expect":"> Type","send":"/model {model}","confirm":"Model selected: {model}\\s"}`
	messageStep = `{"expect":"> Type","send":"{message}"}`
	fastModels  = `"models":{"source":"static","items":[{"id":"fast","name":"Fast"},{"id":"v1.5","name":"Version 1.5"}]}`
)

func TestStartupStepsOfAManifest(t *testing.T) {
	m, err := ParseManifest([]byte(stepsManifest(`"startup":[`+ticketStep+`,`+modelStep+`,`+messageStep+`]`, ticketInput+","+fastModels)))
	if err != nil {
		t.Fatal(err)
	}
	if !TakesFirstMessage(m) || !TakesMessage(m, ModeTerminal) || TakesMessage(m, ModeChat) {
		t.Error("a manifest with a message step takes no first message in its terminal, or it takes a chat message")
	}
	if d := Describe(NewExternal(m)); !d.FirstMessage || !d.MessageStep || !d.StartupSteps {
		t.Errorf("descriptor = %+v; want firstMessage, messageStep, and startupSteps", d)
	}
	// The command has no option for the model or the input, because steps type them.
	if got := WithChoices(m, ModeTerminal, BaseCommand(m, ModeTerminal, ""), "fast", "", "", map[InputID]string{"ticket": "ABC-1"}); got != "steps" {
		t.Errorf("startup command = %q; want steps", got)
	}
	if err := ValidateChoices(m, ModeTerminal, "fast", "", ""); err != nil {
		t.Errorf("a model that a step types: %v", err)
	}
	steps, err := StartupSteps(m, "v1.5", "", map[InputID]string{"ticket": "ABC-1"}, true)
	if err != nil || len(steps) != 3 {
		t.Fatalf("StartupSteps = %+v, %v", steps, err)
	}
	if steps[0].Kind != StepInput || steps[0].Label != "Ticket" || steps[0].Line != "ABC-1" || !steps[0].Confirm.MatchString("Tracking ticket: ABC-1\n") {
		t.Errorf("input step = %+v", steps[0])
	}
	// The value is literal text in the confirmation, so its dot matches only a dot.
	if steps[1].Kind != StepModel || steps[1].Line != "/model v1.5" || !steps[1].Confirm.MatchString("Model selected: v1.5\n") || steps[1].Confirm.MatchString("Model selected: v1x5\n") {
		t.Errorf("model step = %+v", steps[1])
	}
	if steps[2].Kind != StepMessage || steps[2].Label != "the message" || steps[2].Line != "" || steps[2].Confirm != nil {
		t.Errorf("message step = %+v", steps[2])
	}
	// The size limit applies to the confirm of the manifest. The longest value makes the
	// pattern longer, and the start still works.
	long := `{"expect":"Ticket ID:","send":"{input.ticket}","confirm":"` + strings.Repeat("x", MaxPatternBytes-len("{input.ticket}")) + `{input.ticket}"}`
	value := "a" + strings.Repeat(".", 199)
	if !ValidInputValue(value) {
		t.Fatal("the value is not valid")
	}
	if lm, err := ParseManifest([]byte(stepsManifest(`"startup":[`+long+`]`, ticketInput))); err != nil {
		t.Errorf("a confirm of %d bytes: %v", MaxPatternBytes, err)
	} else if steps, err := StartupSteps(lm, "", "", map[InputID]string{"ticket": value}, false); err != nil || len(steps) != 1 || !steps[0].Confirm.MatchString(strings.Repeat("x", MaxPatternBytes-len("{input.ticket}"))+value) {
		t.Errorf("StartupSteps with a value of %d bytes = %+v, %v", len(value), steps, err)
	}
	// A step without a value is left out.
	steps, err = StartupSteps(m, "", "", map[InputID]string{"ticket": "ABC-1"}, false)
	if err != nil || len(steps) != 1 || steps[0].Kind != StepInput {
		t.Errorf("steps without a model and a message = %+v, %v", steps, err)
	}

	// With the model-suffix style, the step types the model with its effort.
	suffix, err := ParseManifest([]byte(stepsManifest(`"effort":{"style":"model-suffix"},"startup":[`+modelStep+`]`,
		`"models":{"source":"static","items":[{"id":"fast","name":"Fast","efforts":["high"]}]}`)))
	if err != nil {
		t.Fatal(err)
	}
	if steps, err = StartupSteps(suffix, "fast", "high", nil, false); err != nil || len(steps) != 1 || steps[0].Line != "/model fast-high" {
		t.Errorf("model step with an effort = %+v, %v", steps, err)
	}
	// A manifest without steps has none, and it takes no first message.
	plain, err := ParseManifest([]byte(stepsManifest("", "")))
	if err != nil {
		t.Fatal(err)
	}
	if steps, err = StartupSteps(plain, "", "", nil, true); err != nil || steps != nil || TakesFirstMessage(plain) {
		t.Errorf("steps of a manifest without steps = %+v, %v", steps, err)
	}
}

// The steps belong to the terminal. A chat and a title of the same plugin deliver the
// same choices with their own bindings.
func TestStartupStepsWithAChatAndATitle(t *testing.T) {
	m, err := ParseManifest([]byte(stepsManifest(`"startup":[`+ticketStep+`,`+modelStep+`,`+messageStep+`]`, ticketInput+","+fastModels+
		`,"chat":{"args":["run"],"model":{"args":["--model","{model}"]},"inputs":{"ticket":{"args":["--ticket","{value}"]}},"message":{"style":"positional-after-dash"},"resume":["--resume","{id}"]}`+
		`,"title":{"args":["title"],"model":{"args":["-m","{model}"]}}`)))
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[InputID]string{"ticket": "ABC-1"}
	if got := WithChoices(m, ModeChat, BaseCommand(m, ModeChat, ""), "fast", "", "", inputs); got != "steps run --model fast --ticket ABC-1" {
		t.Errorf("chat command = %q", got)
	}
	if got := TitleCommand(m, "", "fast", ""); got != "steps title -m fast" {
		t.Errorf("title command = %q", got)
	}
	if !TakesMessage(m, ModeChat) {
		t.Error("the chat takes no message")
	}
}

func TestStartupStepRules(t *testing.T) {
	many := strings.TrimSuffix(strings.Repeat(ticketStep+",", MaxSteps+1), ",")
	for name, c := range map[string]struct{ terminal, rest, want string }{
		"too many":             {`"startup":[` + many + `]`, ticketInput, "at most 8 steps"},
		"no expect":            {`"startup":[{"send":"{input.ticket}","confirm":"ok"}]`, ticketInput, "terminal.startup[0] expect: the pattern must have 1 to 500 bytes"},
		"bad expect":           {`"startup":[{"expect":"(","send":"{input.ticket}","confirm":"ok"}]`, ticketInput, "terminal.startup[0] expect: error parsing regexp"},
		"empty match":          {`"startup":[{"expect":"x*","send":"{input.ticket}","confirm":"ok"}]`, ticketInput, "must not match empty text"},
		"long expect":          {`"startup":[{"expect":"` + strings.Repeat("a", MaxPatternBytes+1) + `","send":"{input.ticket}","confirm":"ok"}]`, ticketInput, "1 to 500 bytes"},
		"fixed answer":         {`"startup":[{"expect":"Trust this folder\\?","send":"y","confirm":"ok"}]`, "", "send must have one placeholder"},
		"two placeholders":     {`"startup":[{"expect":"a","send":"{input.ticket} {model}","confirm":"ok"}]`, ticketInput + "," + fastModels, "send must have one placeholder"},
		"other brace":          {`"startup":[{"expect":"a","send":"{input.ticket} {x}","confirm":"ok"}]`, ticketInput, "send must have one placeholder"},
		"unknown placeholder":  {`"startup":[{"expect":"a","send":"{effort}","confirm":"ok"}]`, "", "send must have one placeholder"},
		"control character":    {`"startup":[{"expect":"a","send":"{input.ticket}\u001b","confirm":"ok"}]`, ticketInput, "without control characters"},
		"message with text":    {`"startup":[{"expect":"a","send":"say {message}"}]`, "", "send with {message} must have no other text"},
		"message not last":     {`"startup":[` + messageStep + `,` + ticketStep + `]`, ticketInput, "must be the last step"},
		"message with confirm": {`"startup":[{"expect":"a","send":"{message}","confirm":"ok"}]`, "", "has no confirm"},
		"two message ways":     {`"message":{"style":"positional-after-dash"},"startup":[` + messageStep + `]`, "", "both give the first message"},
		"model without models": {`"startup":[` + modelStep + `]`, "", "{model} needs models"},
		"two model ways":       {`"model":{"args":["--model","{model}"]},"startup":[` + modelStep + `]`, fastModels, "both give the model"},
		"no model way":         {``, fastModels, "terminal needs model or a startup step with {model}"},
		"unknown input":        {`"startup":[` + ticketStep + `]`, "", `inputs has no input "ticket"`},
		"two input ways":       {`"inputs":{"ticket":{"args":["--ticket","{value}"]}},"startup":[` + ticketStep + `]`, ticketInput, `terminal.inputs and a startup step both give the value of the input "ticket"`},
		"no input way":         {``, ticketInput, `terminal needs a binding in terminal.inputs or a startup step for the input "ticket"`},
		"input twice":          {`"startup":[` + ticketStep + `,` + ticketStep + `]`, ticketInput, "another step already types {input.ticket}"},
		"no confirm":           {`"startup":[{"expect":"a","send":"{input.ticket}"}]`, ticketInput, "terminal.startup[0] confirm: the pattern must have 1 to 500 bytes"},
		"foreign placeholder":  {`"startup":[{"expect":"a","send":"{input.ticket}","confirm":"{model}"}]`, ticketInput + "," + fastModels, "only the placeholder {input.ticket}"},
		"unknown field":        {`"startup":[{"expect":"a","send":"{input.ticket}","confirm":"ok","reject":"no"}]`, ticketInput, `unknown field "reject"`},
		// A chat and a title have no steps, so they need their own bindings.
		"chat without input":  {`"startup":[` + ticketStep + `]`, ticketInput + `,"chat":{"args":["run"],"message":{"style":"positional-after-dash"},"resume":["{id}"]}`, `chat.inputs has no binding of the input "ticket"`},
		"title without model": {`"startup":[` + modelStep + `]`, fastModels + `,"title":{}`, "title.model is required"},
		"steps in a chat":     {``, `"chat":{"args":["run"],"message":{"style":"positional-after-dash"},"resume":["{id}"],"startup":[]}`, `unknown field "startup"`},
	} {
		_, err := ParseManifest([]byte(stepsManifest(c.terminal, c.rest)))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
}

func TestEnvironmentOfEachMode(t *testing.T) {
	m, err := ParseManifest([]byte(`{"apiVersion":3,"id":"acme/env","name":"Env","program":"env-agent",
"terminal":{"args":["--tui"],"env":{"ZED":"last","ACME_MODE":"deep work","ACME_EMPTY":""}},
"chat":{"env":{"ACME_CHAT":"1"},"args":["run"],"message":{"style":"positional-after-dash"},"resume":["--resume","{id}"]},
"title":{"env":{"ACME_TITLE":"1"},"args":["-p"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	// The variables come before the program, sorted by name. A value with a space has
	// single quotes.
	if got, want := BaseCommand(m, ModeTerminal, "/opt/env-agent"), `ACME_EMPTY="" ACME_MODE='deep work' ZED=last /opt/env-agent --tui`; got != want {
		t.Errorf("startup command = %q, want %q", got, want)
	}
	if got, want := BaseCommand(m, ModeChat, ""), "ACME_CHAT=1 env-agent run"; got != want {
		t.Errorf("chat command = %q, want %q", got, want)
	}
	if got, want := TitleCommand(m, "", "", ""), "ACME_TITLE=1 env-agent -p"; got != want {
		t.Errorf("title command = %q, want %q", got, want)
	}
	for name, c := range map[string]struct{ fields, want string }{
		"terminal name":  {`"terminal":{"env":{"1BAD":"x"}}`, `terminal.env: invalid variable name "1BAD"`},
		"terminal dash":  {`"terminal":{"env":{"BAD-NAME":"x"}}`, `terminal.env: invalid variable name "BAD-NAME"`},
		"terminal quote": {`"terminal":{"env":{"ACME":"it's"}}`, "terminal.env ACME: argument token"},
		"title name":     {`"title":{"env":{"":"x"}}`, `title.env: invalid variable name ""`},
		"title control":  {`"title":{"env":{"ACME":"a\nb"}}`, "title.env ACME: argument tokens must be valid UTF-8 without control characters"},
		"not text":       {`"terminal":{"env":{"ACME":1}}`, "cannot unmarshal number"},
	} {
		_, err := ParseManifest([]byte(`{"apiVersion":3,"id":"acme/env","name":"Env","program":"env-agent",` + c.fields + `}`))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
}
