package plugin

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The outputs are synthetic. They have the shape of the output of Codex 0.172.0, Claude
// Code 2.1.345 (its model list: 2.1.354), agy 1.5.17, and pi 1.8.0.

func TestParseCodexModels(t *testing.T) {
	output := `{"models":[
{"slug":"gpt-6-luna","display_name":"GPT-6-Luna","visibility":"list","default_reasoning_level":"medium",
 "supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"high"}]},
{"slug":"hidden-model","visibility":"hide","supported_reasoning_levels":[]},
{"slug":"gpt-6-sol","visibility":"list","default_reasoning_level":"unknown","supported_reasoning_levels":[{"effort":"ultra"},{"effort":"Bad Value"}]},
{"slug":"gpt-6-mini","visibility":"list","supported_reasoning_levels":[]}
]}`
	catalog, err := parseCodexModels([]byte(output))
	if err != nil {
		t.Fatal(err)
	}
	want := []Model{
		{ID: "gpt-6-luna", Name: "gpt-6-luna", Efforts: []string{"low", "medium", "high"}, Default: "medium"},
		{ID: "gpt-6-sol", Name: "gpt-6-sol", Efforts: []string{"ultra"}},
		{ID: "gpt-6-mini", Name: "gpt-6-mini", Efforts: []string{}},
	}
	if !reflect.DeepEqual(catalog.Models, want) {
		t.Fatalf("got %#v", catalog)
	}
	if _, err := parseCodexModels([]byte("not json")); err == nil {
		t.Fatal("accepted output that is not JSON")
	}
	if _, err := parseCodexModels([]byte(`{"models":[]}`)); err == nil {
		t.Fatal("accepted an empty list")
	}
}

func TestParseClaudeModels(t *testing.T) {
	output := `{"type":"system","subtype":"hook_started"}
{"type":"control_response","response":{"subtype":"success","request_id":"models","response":{"models":[
{"value":"default","resolvedModel":"claude-opus-5-6","displayName":"Default (recommended)","supportedEffortLevels":["low","high"]},
{"value":"opus","resolvedModel":"claude-opus-5-6","displayName":"Opus 5.6","supportedEffortLevels":["low","Bad Value","high"]},
{"value":"claude-opus-5-5","resolvedModel":"claude-opus-5-5","displayName":"Opus 5.5","supportedEffortLevels":["low"]},
{"value":"opus[1m]","resolvedModel":"claude-opus-5-6[1m]","displayName":"Opus 5.6 (1M context)"},
{"value":"haiku","resolvedModel":"claude-haiku-5-5"},
{"value":"claude-haiku-5-5","resolvedModel":"claude-haiku-5-5","displayName":"Haiku 5.5"},
{"value":"custom-model","displayName":"Custom"},
{"value":"claude-opus-4-6","resolvedModel":"claude-opus-4-6","displayName":"Opus 4.6","overflow":true}
]}}}`
	// Claude Code writes each message on one line.
	first, reply, _ := strings.Cut(output, "\n")
	catalog, err := parseClaudeModels([]byte(first + "\n" + strings.ReplaceAll(reply, "\n", "") + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Model{
		{ID: "opus", Name: "opus (Opus 5.6)", Efforts: []string{"low", "high"}},
		{ID: "haiku", Name: "haiku (claude-haiku-5-5)", Efforts: []string{}},
		{ID: "claude-opus-5-6", Name: "claude-opus-5-6", Efforts: []string{"low", "high"}},
		{ID: "claude-opus-5-5", Name: "claude-opus-5-5", Efforts: []string{"low"}},
		{ID: "claude-haiku-5-5", Name: "claude-haiku-5-5", Efforts: []string{}},
		{ID: "custom-model", Name: "custom-model", Efforts: []string{}},
	}
	if !reflect.DeepEqual(catalog.Models, want) {
		t.Fatalf("got %#v", catalog)
	}
	for output, message := range map[string]string{
		"":                                  "did not answer",
		"not json\n{\"type\":\"system\"}\n": "did not answer",
		`{"type":"control_response","response":{"subtype":"error","error":"No."}}`:   "No.",
		`{"type":"control_response","response":{"subtype":"success","response":{}}}`: "no models",
	} {
		if _, err := parseClaudeModels([]byte(output)); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("%q: got %v, want %q", output, err, message)
		}
	}
}

func TestParseAgyModels(t *testing.T) {
	output := "Fetching available models...\n" +
		"gemini-4-neon-high\tGemini 4 Neon (High)\n" +
		"gemini-4-neon-xhigh\tGemini 4 Neon (XHigh)\n" +
		"gemini-4-neon-low\tGemini 4 Neon (Low)\n" +
		"gemini-pro-orchestrator-neon\tOrchestrator (Neon)\n" +
		"gpt-oss-120b-medium\tGPT-OSS 120B (Medium)\n" +
		"odd-high\tOdd name\n"
	catalog, err := parseAgyModels([]byte(output))
	if err != nil {
		t.Fatal(err)
	}
	want := []Model{
		{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Efforts: []string{"low", "high", "xhigh"}},
		{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", Efforts: []string{}},
		{ID: "gpt-oss-120b", Name: "GPT-OSS 120B", Efforts: []string{"medium"}},
		{ID: "odd-high", Name: "Odd name", Efforts: []string{}},
	}
	if !reflect.DeepEqual(catalog.Models, want) {
		t.Fatalf("got %#v", catalog.Models)
	}
	if _, err := parseAgyModels([]byte("Fetching available models...\n")); err == nil {
		t.Fatal("accepted an empty list")
	}
}

func TestParsePiModels(t *testing.T) {
	output := "provider   model          context  max-out  thinking  images\n" +
		"acme       fast-1         128K     16.4K    no        yes   \n" +
		"acme       deep-2         400K     128K     yes       yes   \n" +
		"other-lab  deep-2         1.0M     32.8K    yes       no    \n" +
		"acme       deep-2         400K     128K     yes       yes   \n" +
		"acme       bad'name       400K     128K     yes       yes   \n" +
		"short row\n"
	catalog, err := parsePiModels([]byte(output))
	if err != nil {
		t.Fatal(err)
	}
	all := []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	want := []Model{
		{ID: "acme/fast-1", Name: "acme/fast-1", Efforts: []string{}},
		{ID: "acme/deep-2", Name: "acme/deep-2", Efforts: all},
		{ID: "other-lab/deep-2", Name: "other-lab/deep-2", Efforts: all},
	}
	if !reflect.DeepEqual(catalog.Models, want) {
		t.Fatalf("got %#v", catalog.Models)
	}
	// The header names the columns, so another order of the columns gives the same list.
	reordered := "model   thinking  provider\nfast-1  no        acme\n"
	if catalog, err := parsePiModels([]byte(reordered)); err != nil || !reflect.DeepEqual(catalog.Models, want[:1]) {
		t.Fatalf("reordered columns: %#v %v", catalog.Models, err)
	}
	// Without a signed-in provider, pi prints a warning and no table.
	_, err = parsePiModels([]byte("Warning: No models available. Use /login to log into a provider.\n"))
	if err == nil || !strings.Contains(err.Error(), "No models available") {
		t.Fatalf("an empty list: %v", err)
	}
	if _, err := parsePiModels([]byte("provider  model  context  max-out  thinking  images\n")); err == nil {
		t.Fatal("accepted a table without rows")
	}
}

const codexSample = `{"id":0,"result":{"userAgent":"bbflow/0.172.0","codexHome":"/tmp/codex","platformFamily":"unix","platformOs":"macos"}}
{"method":"remoteControl/status/changed","params":{"status":"disabled"}}
{"id":1,"result":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":38,"windowDurationMins":300,"resetsAt":1795617124},"secondary":{"usedPercent":45.25,"windowDurationMins":10080,"resetsAt":1796114125},"credits":{"hasCredits":false,"unlimited":false,"balance":"0"},"planType":"plus","rateLimitReachedType":null}}}
{"method":"account/updated","params":{"authMode":"chatgpt","planType":"plus"}}
`

func TestCodexReadsTheRateLimitReply(t *testing.T) {
	report, err := parseCodexUsage([]byte(codexSample))
	if err != nil {
		t.Fatal(err)
	}
	want := UsageReport{Plan: "plus", Groups: []UsageGroup{{Windows: []UsageWindow{
		{Label: "5-hour", Used: 38, Resets: "2026-11-25T14:32:04Z"},
		{Label: "Weekly", Used: 45.3, Resets: "2026-12-01T08:35:25Z"},
	}}}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("got %+v", report)
	}
	// Only the reply of the request ends the wait. Other messages of the app server do not.
	for i, line := range strings.Split(strings.TrimSpace(codexSample), "\n") {
		if codexDone([]byte(line)) != (i == 2) {
			t.Fatalf("codexDone(%q) is wrong", line)
		}
	}
}

func TestCodexResetCredits(t *testing.T) {
	for summary, want := range map[string]*ResetCredits{
		`null`:                                nil,
		`{}`:                                  nil,
		`{"availableCount":0,"credits":[]}`:   {},
		`{"availableCount":2,"credits":null}`: {AvailableCount: 2},
		`{"availableCount":4,"credits":[` +
			`{"status":"available","expiresAt":1796114125},` +
			`{"status":"redeemed","expiresAt":1795617124},` +
			`{"status":"available","expiresAt":null},` +
			`{"status":"available","expiresAt":1795617124}]}`: {
			AvailableCount: 4, Expirations: []string{"2026-11-25T14:32:04Z", "2026-12-01T08:35:25Z"},
		},
	} {
		output := `{"id":1,"result":{"rateLimits":{"primary":{"usedPercent":10}},"rateLimitResetCredits":` + summary + `}}`
		report, err := parseCodexUsage([]byte(output))
		if err != nil || !reflect.DeepEqual(report.ResetCredits, want) {
			t.Errorf("summary %s: got %+v, %v, want %+v", summary, report.ResetCredits, err, want)
		}
	}
}

func TestCodexReportsErrorsAndMissingLimits(t *testing.T) {
	for output, message := range map[string]string{
		`{"id":1,"error":{"code":-32600,"message":"not logged in"}}`:         "not logged in",
		`{"id":1,"result":{"rateLimits":null}}`:                              "no rate limits",
		`{"id":1,"result":{"rateLimits":{"primary":null,"secondary":null}}}`: "no rate limits",
		`{"id":0,"result":{}}`: "did not answer",
		`{"id":1,"result":{"rateLimits":{"primary":{"usedPercent":"many"}}}}`: "cannot read",
		"": "did not answer",
	} {
		if _, err := parseCodexUsage([]byte(output)); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("%q: got %v, want %q", output, err, message)
		}
	}
	// An unknown plan and another window length.
	report, err := parseCodexUsage([]byte(`{"id":1,"result":{"rateLimits":{"primary":{"usedPercent":120,"windowDurationMins":480},"planType":"unknown"}}}`))
	if err != nil || report.Plan != "" || report.Groups[0].Windows[0] != (UsageWindow{Label: "8-hour", Used: 100}) {
		t.Fatalf("got %+v %v", report, err)
	}
}

const claudeSample = `You are currently using your subscription to power your Claude Code usage

Current session: 31% used · 3h 7m of 5h · resets Nov 25 at 4:49am (America/Los_Angeles)
Current week (all models): 71% used · day 6 of 7 · resets Nov 25 at 5:59pm (America/Los_Angeles)
Current week (Fable): 100% used · resets Nov 25 at 5:59pm (America/Los_Angeles)

What's contributing to your usage?
Last 24h · 1610 requests · 38 sessions
  83%  Start fresh when you switch tasks · run /clear
`

func TestClaudeReadsTheLimitLines(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 36, 0, 0, time.UTC) // 2:36 AM in Los Angeles.
	report, err := parseClaudeUsage([]byte(claudeSample), now)
	if err != nil {
		t.Fatal(err)
	}
	want := UsageReport{Groups: []UsageGroup{{Windows: []UsageWindow{
		{Label: "5-hour", Used: 31, Resets: "2026-11-25T12:49:00Z"},
		{Label: "Weekly", Used: 71, Resets: "2026-11-26T01:59:00Z"},
		{Label: "Weekly", Model: "Fable", Used: 100, Resets: "2026-11-26T01:59:00Z"},
	}}}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("got %+v", report)
	}
}

func TestClaudeResetTimesGetTheirYear(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 30, 22, 0, 0, 0, la)
	for text, want := range map[string]time.Time{
		// A reset in January is in the next year.
		"Jan 2 at 9am (America/Los_Angeles)": time.Date(2027, 1, 2, 9, 0, 0, 0, la),
		// A reset some hours ago stays in this year.
		"Dec 30 at 8:15pm (America/Los_Angeles)": time.Date(2026, 12, 30, 20, 15, 0, 0, la),
		"Dec 31 at 12am (America/Los_Angeles)":   time.Date(2026, 12, 31, 0, 0, 0, 0, la),
		// A time without a date is today, or tomorrow when it is past.
		"11pm (America/Los_Angeles)":    time.Date(2026, 12, 30, 23, 0, 0, 0, la),
		"3:30am (America/Los_Angeles)":  time.Date(2026, 12, 31, 3, 30, 0, 0, la),
		"12:05pm (America/Los_Angeles)": time.Date(2026, 12, 31, 12, 5, 0, 0, la),
	} {
		got, err := claudeResetTime(text, now)
		if err != nil || !got.Equal(want) {
			t.Fatalf("%q: got %v %v, want %v", text, got, err, want)
		}
	}
	// On January 1, a reset on December 31 an hour ago stays in the last year.
	newYear := time.Date(2027, 1, 1, 1, 0, 0, 0, la)
	for text, want := range map[string]time.Time{
		"Dec 31 at 11:59pm (America/Los_Angeles)": time.Date(2026, 12, 31, 23, 59, 0, 0, la),
		"Jan 1 at 4am (America/Los_Angeles)":      time.Date(2027, 1, 1, 4, 0, 0, 0, la),
		"Dec 30 at 11pm (America/Los_Angeles)":    time.Date(2027, 12, 30, 23, 0, 0, 0, la),
	} {
		got, err := claudeResetTime(text, newYear)
		if err != nil || !got.Equal(want) {
			t.Fatalf("%q on January 1: got %v %v, want %v", text, got, err, want)
		}
	}
	for _, text := range []string{"tomorrow", "Nov 25 at 13pm (America/Los_Angeles)", "Nov 25 at 4:49am (Mars/Olympus)", "Foo 25 at 4am"} {
		if _, err := claudeResetTime(text, now); err == nil {
			t.Fatalf("accepted %q", text)
		}
	}
}

func TestClaudeRejectsUnknownLimitLines(t *testing.T) {
	for output, message := range map[string]string{
		"Current session: 31% used · resets soon\n": "reset time",
		"Current session: about a third\n":          "usage line",
		// A changed segment is an error, not a limit without a reset time.
		"Current session: 31% used · renews Nov 25 at 4:49am\n":              "usage line",
		"Current session: 31% used · 3h 7m of 5h · reset Nov 25 at 4:49am\n": "usage line",
		"Current session: 31% used · 90% of extra usage used · resets 4am\n": "usage line",
		"Current session: 31% used · resets 4am · 3h 7m of 5h\n":             "reset time",
		"You are using an API key.\n\nNo limits here.":                       "printed no usage limits: You are using an API key.",
		"": "printed no usage limits",
	} {
		if _, err := parseClaudeUsage([]byte(output), time.Now()); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("%q: got %v, want %q", output, err, message)
		}
	}
	// A limit line without a reset time is valid.
	for _, line := range []string{"Current session: 0% used\n", "Current session: 0% used · 0m of 5h\n"} {
		report, err := parseClaudeUsage([]byte(line), time.Now())
		if err != nil || report.Groups[0].Windows[0] != (UsageWindow{Label: "5-hour"}) {
			t.Fatalf("%q: got %+v %v", line, report, err)
		}
	}
}

const agySample = `{"conversation_id":"","status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t33%\t2026-12-01T07:09:26Z\n","duration_seconds":0,"num_turns":0,"command":{"name":"usage","data":{"description":"Within each group, models share a weekly limit and a 5-hour limit.","groups":[
{"name":"Gemini Models","description":"Models within this group: Gemini 4 Neon","buckets":[
 {"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.32915207743644714,"reset_time":"2026-12-01T07:09:26Z"},
 {"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.9396414160728455,"reset_time":"2026-11-25T15:30:20Z"}]},
{"name":"Claude and GPT models","buckets":[
 {"id":"3p-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":1,"reset_time":"2026-12-02T10:36:22Z"},
 {"id":"3p-daily","name":"Daily Limit Remaining","window":"daily","remaining_fraction":0.5},
 {"id":"3p-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":1,"reset_time":"2026-11-25T15:36:22Z"}]}]}}}`

func TestAgyReadsEachModelGroup(t *testing.T) {
	report, err := parseAgyUsage([]byte(agySample))
	if err != nil {
		t.Fatal(err)
	}
	// The 5-hour limit comes first. An unknown window keeps the name of the CLI.
	want := UsageReport{Groups: []UsageGroup{
		{Name: "Gemini Models", Windows: []UsageWindow{
			{Label: "5-hour", Used: 6, Resets: "2026-11-25T15:30:20Z"},
			{Label: "Weekly", Used: 67.1, Resets: "2026-12-01T07:09:26Z"},
		}},
		{Name: "Claude and GPT models", Windows: []UsageWindow{
			{Label: "5-hour", Used: 0, Resets: "2026-11-25T15:36:22Z"},
			{Label: "Weekly", Used: 0, Resets: "2026-12-02T10:36:22Z"},
			{Label: "Daily Limit Remaining", Used: 50},
		}},
	}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("got %+v", report)
	}
}

func TestAgySkipsAGroupWithoutLimits(t *testing.T) {
	report, err := parseAgyUsage([]byte(`{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Empty","buckets":[]},{"name":"Gemini Models","buckets":[{"name":"Weekly","window":"weekly","remaining_fraction":0.5}]}]}}}`))
	if err != nil || len(report.Groups) != 1 || report.Groups[0].Name != "Gemini Models" || report.Groups[0].Windows == nil {
		t.Fatalf("got %+v %v", report, err)
	}
}

func TestAgyReportsFailures(t *testing.T) {
	for output, message := range map[string]string{
		`{"status":"ERROR","response":"Sign in to continue.\nRun agy."}`:                                                                        "Sign in to continue.",
		`{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[]}]}}}`:                                            "no usage limits",
		`{"status":"SUCCESS","command":{}}`:                                                                                                     "no usage limits",
		`{"status":"SUCCESS","command":{"data":{"groups":[]}}}`:                                                                                 "no usage limits",
		`{"status":"SUCCESS","command":{"data":{"groups":[{"name":"G","buckets":[{"name":"Weekly"}]}]}}}`:                                       "no remaining part",
		`{"status":"SUCCESS","command":{"data":{"groups":[{"name":"G","buckets":[{"name":"W","remaining_fraction":1,"reset_time":"soon"}]}]}}}`: "reset time",
		`Fetching usage…`: "cannot read",
	} {
		if _, err := parseAgyUsage([]byte(output)); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("%q: got %v, want %q", output, err, message)
		}
	}
}

// formatManifest returns a valid external manifest with the model list and the usage
// check of the formats.
func formatManifest(t *testing.T, models, usage Format) *Plugin {
	t.Helper()
	m := Manifest{
		APIVersion: CurrentAPIVersion, ID: "acme/formats", Name: "Formats", Program: "formats",
		Models:   &ModelSpec{Source: SourceCommand, Command: `"$BBFLOW_PROGRAM" models`, Format: models},
		Terminal: &TerminalSpec{ModeSpec: ModeSpec{Model: &Binding{Args: []string{"--model", "{model}"}}}},
		Usage:    &UsageSpec{Command: `"$BBFLOW_PROGRAM" usage`, Format: usage},
	}
	if err := ValidateManifest(m, OriginExternal); err != nil {
		t.Fatal(err)
	}
	return NewExternal(m)
}

func TestPluginReadsTheFormatOfItsCommands(t *testing.T) {
	ctx := context.Background()
	reply := func(output string, err error) stubRunner {
		return stubRunner{exec: func(context.Context, string, []string, time.Duration, int) (string, error) { return output, err }}
	}
	catalog, err := formatManifest(t, FormatAgyModels, FormatAgyUsage).ListModels(ctx, reply("gemini-4-neon-high\tGemini 4 Neon (High)\n", nil), "")
	if err != nil || len(catalog.Models) != 1 || catalog.Models[0].ID != "gemini-4-neon" || catalog.Source != `"$BBFLOW_PROGRAM" models` {
		t.Fatalf("agy-models: %+v %v", catalog, err)
	}
	report, err := formatManifest(t, FormatCodexModels, FormatClaudeUsage).CheckUsage(ctx, reply("Current session: 40% used\n", nil), "")
	if err != nil || report.Groups[0].Windows[0].Used != 40 {
		t.Fatalf("claude-usage: %+v %v", report, err)
	}
	stream := `{"type":"assistant","usage_report":{"rate_limits":{"limits":[{"kind":"session","percent":97}]}}}`
	report, err = formatManifest(t, FormatClaudeModels, FormatClaudeUsageJSON).CheckUsage(ctx, reply(stream, nil), "")
	if err != nil || report.Groups[0].Windows[0].Used != 97 {
		t.Fatalf("claude-usage-json: %+v %v", report, err)
	}
	plain := `{"groups":[{"windows":[{"label":"Daily","used":10}]}],"resetCredits":{"availableCount":1}}`
	report, err = formatManifest(t, "", "").CheckUsage(ctx, reply(plain, nil), "")
	if err != nil || report.ResetCredits != nil {
		t.Fatalf("unexpected manual resets in the JSON format: %+v %v", report, err)
	}
	// The output of a failed command is not read, even when it has a valid list.
	if _, err := formatManifest(t, FormatAgyModels, "").ListModels(ctx, reply("gemini-4-neon-high\tGemini 4 Neon (High)\n", errors.New("the command ended with exit status 1")), ""); err == nil {
		t.Fatal("a failed command gave a model list")
	}
	if _, err := formatManifest(t, FormatCodexModels, "").ListModels(ctx, reply("not json", nil), ""); err == nil || !strings.Contains(err.Error(), "cannot read the model list of Formats") {
		t.Fatalf("codex-models with bad output: %v", err)
	}
	// The Codex usage format keeps the input of the command open until the reply.
	var gotInput string
	var gotEnv []string
	run := stubRunner{until: func(command, input string, done func([]byte) bool, extraEnv []string) (string, error) {
		gotInput, gotEnv = input, extraEnv
		if command != `"$BBFLOW_PROGRAM" usage` || !done([]byte(`{"id":1,"result":{}}`)) {
			t.Errorf("ExecUntil got %q", command)
		}
		return codexSample, nil
	}}
	report, err = formatManifest(t, "", FormatCodexUsage).CheckUsage(ctx, run, "/opt/codex")
	if err != nil || report.Plan != "plus" || gotInput != codexUsageRequests || len(gotEnv) != 4 || gotEnv[2] != "BBFLOW_PROGRAM=/opt/codex" {
		t.Fatalf("codex-usage: %+v %v, input %q, env %q", report, err, gotInput, gotEnv)
	}
}

func TestManifestFormatsAreChecked(t *testing.T) {
	base := func() Manifest {
		return Manifest{
			APIVersion: CurrentAPIVersion, ID: "acme/formats", Name: "Formats", Program: "formats",
			Models:   &ModelSpec{Source: SourceCommand, Command: "list"},
			Terminal: &TerminalSpec{ModeSpec: ModeSpec{Model: &Binding{Args: []string{"--model", "{model}"}}}},
			Usage:    &UsageSpec{Command: "usage"},
		}
	}
	for name, change := range map[string]func(*Manifest){
		"unknown model format": func(m *Manifest) { m.Models.Format = "gemini-models" },
		"usage format for models": func(m *Manifest) {
			m.Models.Format = FormatCodexUsage
		},
		"format of a static list": func(m *Manifest) {
			m.Models = &ModelSpec{Source: SourceStatic, Format: FormatCodexModels, Items: []ModelItem{{ID: "m", Name: "M"}}}
		},
		"unknown usage format":   func(m *Manifest) { m.Usage.Format = "gemini-usage" },
		"model format for usage": func(m *Manifest) { m.Usage.Format = FormatAgyModels },
	} {
		m := base()
		change(&m)
		if err := ValidateManifest(m, OriginExternal); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestClaudeStructuredUsage(t *testing.T) {
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	const stream = `{"type":"assistant","usage_report":{"rate_limits":{"limits":[
{"kind":"session","percent":102,"resets_at":"2026-11-25T06:00:00-08:00"},
{"kind":"weekly_all","percent":0,"resets_at":null},
{"kind":"weekly_scoped","percent":28.5,"scope":{"model":{"display_name":"Sonnet"}}},
{"kind":"weekly_scoped","percent":5,"scope":{"surface":{"display_name":"Claude Code"}}},
{"kind":"weekly_scoped","percent":50},
{"kind":"session","percent":0,"resets_at":"2026-11-25T10:00:00Z"}
]}}}`
	output := `{"type":"system","subtype":"init"}` + "\n" + strings.ReplaceAll(stream, "\n", "") + "\n" + `{"type":"result","result":"Current session: 0% used"}`
	report, err := parseClaudeReport([]byte(output), now)
	want := []UsageWindow{
		{Label: "5-hour", Used: 100, Resets: "2026-11-25T14:00:00Z"},
		{Label: "Weekly"},
		{Label: "Weekly", Model: "Sonnet", Used: 28.5},
		{Label: "Weekly", Model: "Claude Code", Used: 5},
	}
	if err != nil || len(report.Groups) != 1 || !reflect.DeepEqual(report.Groups[0].Windows, want) {
		t.Fatalf("got %+v, %v", report, err)
	}
	for _, limits := range []string{"null", "[]", `[{"kind":"session","percent":null}]`, `[{"kind":"session"}]`, `[{"kind":"session","percent":-1}]`, `[{"kind":"unknown","percent":10}]`, `[{"kind":"session","percent":90,"resets_at":"bad"}]`} {
		raw := `{"type":"assistant","usage_report":{"rate_limits":{"limits":` + limits + `}}}` + "\nCurrent session: 0% used\n"
		if _, err := parseClaudeReport([]byte(raw), now); err == nil {
			t.Errorf("accepted missing or invalid limits %s", limits)
		}
	}
}
