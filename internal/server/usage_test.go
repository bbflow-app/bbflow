package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
)

func (u *usageReports) entry(kind string) usageEntry {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.entries[kind]
}

// usageServer returns a server whose built-in tools of the types are on, and the others
// off. programs sets the CLI path of each built-in plugin to a test script.
func usageServer(t *testing.T, programs map[string]string, on ...string) *Server {
	t.Helper()
	s, _ := composerServer(t)
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		settings.Tools[i].Enabled = false
		if path := programs[settings.Tools[i].Type]; path != "" {
			settings.Tools[i].Path = path
		}
		for _, kind := range on {
			if settings.Tools[i].Type == kind {
				settings.Tools[i].Enabled = true
			}
		}
	}
	if _, err := s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	return s
}

// usageScript writes an executable shell script and returns its path.
func usageScript(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// runCount returns the number of runs that a script recorded in a file.
func runCount(path string) int {
	data, _ := os.ReadFile(path)
	return strings.Count(string(data), "run")
}

const agyUsage = `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":0.75,"reset_time":"2026-11-25T15:30:20Z"}]}]}}}`

func TestToolUsageReusesARecentCheckUntilARefresh(t *testing.T) {
	t.Parallel()
	count := filepath.Join(t.TempDir(), "count")
	agyBody := "echo run >> '" + count + "'\nsleep 0.2\necho '" + agyUsage + "'\n"
	agy := usageScript(t, "agy", agyBody)
	otherAgy := usageScript(t, "agy-other", agyBody)
	agyID := string(builtin.AgyID)
	s := usageServer(t, map[string]string{agyID: agy}, agyID)
	ctx := context.Background()
	for range 2 {
		reply, err := s.toolUsage(ctx, agyID, false)
		if err != nil || reply.Type != agyID || reply.Checked == "" || reply.Error != "" || len(reply.Groups) != 1 || reply.Groups[0].Windows[0].Used != 25 {
			t.Fatalf("got %+v %v", reply, err)
		}
	}
	if runCount(count) != 1 {
		t.Fatalf("the check ran %d times without a refresh", runCount(count))
	}
	if _, err := s.toolUsage(ctx, agyID, true); err != nil || runCount(count) != 2 {
		t.Fatalf("a refresh did not check again: %d %v", runCount(count), err)
	}
	// Requests that wait for the same check get its result. Only one check runs.
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if _, err := s.toolUsage(ctx, agyID, true); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if runCount(count) != 3 {
		t.Fatalf("waiting requests ran %d checks", runCount(count)-2)
	}
	// An old check runs again without a refresh.
	entry := s.usage.entry(agyID)
	entry.tried = entry.tried.Add(-usageFresh)
	s.usage.save(agyID, entry)
	if _, err := s.toolUsage(ctx, agyID, false); err != nil || runCount(count) != 4 {
		t.Fatalf("an old check was reused: %d %v", runCount(count), err)
	}
	// A change of the CLI path forgets the last check.
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		if settings.Tools[i].Type == agyID {
			settings.Tools[i].Path = otherAgy
		}
	}
	if _, err := s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolUsage(ctx, agyID, false); err != nil || runCount(count) != 5 {
		t.Fatalf("a new program reused the old check: %d %v", runCount(count), err)
	}
}

func TestClaudeChatRejectionOverridesStaleUsage(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	reset := time.Now().UTC().Add(time.Hour).Truncate(time.Minute)
	script := fmt.Sprintf(`if [ "$2" = /usage ]; then
  echo '{"type":"assistant","usage_report":{"rate_limits":{"limits":[{"kind":"session","percent":0,"resets_at":"%s"},{"kind":"weekly_all","percent":12,"resets_at":"%s"}]}}}'
  exit
fi
read message
case "$*" in
  *"--resume usage-test"*) ;;
  *)
    echo '{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","unifiedWindows":{"five_hour":{"status":"allowed","utilization":0.27,"resetsAt":%d}}}}'
    echo '{"type":"result","is_error":false,"result":"OK","session_id":"usage-test"}'
    exit ;;
esac
echo '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour","resetsAt":%d}}'
echo '{"type":"result","is_error":true,"result":"Limit reached"}'
`, reset.Format(time.RFC3339), reset.Add(24*time.Hour).Format(time.RFC3339), reset.Unix(), reset.Unix())
	kind := string(builtin.ClaudeID)
	program := usageScript(t, "claude", script)
	s := usageServer(t, map[string]string{kind: program}, kind)
	s.ctx = t.Context()
	t.Cleanup(s.jobs.Wait)
	check := func(refresh bool, used float64) {
		t.Helper()
		reply, err := s.toolUsage(t.Context(), kind, refresh)
		if err != nil || reply.Error != "" || len(reply.Groups) != 1 || len(reply.Groups[0].Windows) != 2 {
			t.Fatalf("usage: %+v, %v", reply, err)
		}
		windows := reply.Groups[0].Windows
		if windows[0].Used != used || windows[0].Resets != reset.Format(time.RFC3339) || windows[1].Used != 12 {
			t.Fatalf("want %v%% used and 12%% weekly, got %+v", used, windows)
		}
	}
	check(false, 0)
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	tool, _ := pluginTool(settings, kind)
	dir := t.TempDir()
	project, err := s.addProject("Chat", dir)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.store.CreatePreparation("Chat", dir, project.ID, history.Preparation{Chat: true, ToolID: tool.ID, ToolType: kind, Command: program})
	if err != nil {
		t.Fatal(err)
	}
	message, err := s.composer(draft.ID, &protocol.Draft{Text: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	session, run, err := s.launchPrepared(t.Context(), draft.ID, draft.Preparation.Revision, message.Draft.Revision, protocol.Size{Rows: 24, Cols: 80}, true)
	if err != nil {
		t.Fatal(err)
	}
	runTurn(t, s, session, run)
	check(false, 27)

	current, err := s.store.Session(draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := s.composer(draft.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	message, err = s.composer(draft.ID, &protocol.Draft{Revision: latest.Draft.Revision, Text: "Continue"})
	if err != nil {
		t.Fatal(err)
	}
	session, run, err = s.prepareContinue(&protocol.Continue{
		Session: draft.ID, LatestRun: current.Run.ID, Tool: tool.ID, Message: message.Draft.Revision,
		Size: protocol.Size{Rows: 24, Cols: 80},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	runTurn(t, s, session, run)
	check(false, 100)
	check(true, 100)

	// The correction belongs only to this program and reset. It must
	// expire even if the next check reuses the report.
	entry := s.usage.entry(kind)
	if got := entry.reply(kind, reset); len(got.Groups) != 1 || len(got.Groups[0].Windows) != 1 || got.Groups[0].Windows[0].Label != "Weekly" {
		t.Fatalf("retained expired session: %+v", got)
	}
	other := s.usage.forProgram(kind, "another-claude", entry.gen)
	if got := other.reply(kind, time.Now()); len(got.Groups) != 0 {
		t.Fatalf("applied rejection to another program: %+v", got)
	}
}

func TestToolUsageKeepsTheLastReportAfterAFailure(t *testing.T) {
	fail := filepath.Join(t.TempDir(), "fail")
	claude := usageScript(t, "claude", "if [ -e '"+fail+"' ]; then echo 'Not logged in' >&2; exit 1; fi\necho '{\"type\":\"assistant\",\"usage_report\":{\"rate_limits\":{\"limits\":[{\"kind\":\"session\",\"percent\":40}]}}}'\n")
	claudeID := string(builtin.ClaudeID)
	s := usageServer(t, map[string]string{claudeID: claude}, claudeID)
	ctx := context.Background()
	first, err := s.toolUsage(ctx, claudeID, false)
	if err != nil || first.Error != "" || first.Groups[0].Windows[0].Used != 40 {
		t.Fatalf("got %+v %v", first, err)
	}
	if err := os.WriteFile(fail, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	failed, err := s.toolUsage(ctx, claudeID, true)
	if err != nil || !strings.Contains(failed.Error, "Not logged in") || failed.Checked != first.Checked || len(failed.Groups) != 1 {
		t.Fatalf("a failure did not keep the last report: %+v %v", failed, err)
	}
	// A failure counts as a check, so a request without refresh does not run it again.
	if again, err := s.toolUsage(ctx, claudeID, false); err != nil || again.Error != failed.Error {
		t.Fatalf("got %+v %v", again, err)
	}
	// Without a report, the reply has only the error and an empty list.
	s.usage = usageReports{}
	only, err := s.toolUsage(ctx, claudeID, false)
	if err != nil || only.Error == "" || only.Checked != "" || only.Groups == nil || len(only.Groups) != 0 {
		t.Fatalf("got %+v %v", only, err)
	}
	// A disconnect stops the check and saves nothing.
	s.usage = usageReports{}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.toolUsage(canceled, claudeID, false); err == nil || !s.usage.entry(claudeID).tried.IsZero() {
		t.Fatalf("a canceled check saved a result: %v", err)
	}
}

func TestToolUsageNeedsAPluginToolThatIsOn(t *testing.T) {
	s := usageServer(t, nil, string(builtin.ClaudeID))
	for kind, message := range map[string]string{
		string(builtin.CodexID): "Codex is off",
		string(builtin.AgyID):   "Antigravity is off",
		string(builtin.AppleID): "Apple Foundation Models has no usage check",
		"custom":                "custom has no usage check",
		"":                      "has no usage check",
	} {
		if _, err := s.toolUsage(context.Background(), kind, false); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("%q: got %v, want %q", kind, err, message)
		}
	}
}

// fakeCodex acts like codex app-server. It answers the rate limit request a little
// later, and it exits at the end of its input without the answer of a pending request.
const fakeCodex = `while IFS= read -r line; do
  case "$line" in
    *'"id":0'*) echo '{"id":0,"result":{"userAgent":"fake"}}' ;;
    *'"id":1'*) (sleep 0.3; echo '{"method":"account/updated","params":{}}'; echo '{"id":1,"result":{"rateLimits":{"primary":{"usedPercent":100,"windowDurationMins":300,"resetsAt":1795617124},"planType":"pro"},"rateLimitResetCredits":{"availableCount":1}}}') & ;;
  esac
done
kill $! 2>/dev/null
exit 0
`

func TestToolUsageKeepsTheInputOfCodexOpenUntilTheAnswer(t *testing.T) {
	codex := usageScript(t, "codex", fakeCodex)
	codexID := string(builtin.CodexID)
	s := usageServer(t, map[string]string{codexID: codex}, codexID)
	reply, err := s.toolUsage(context.Background(), codexID, false)
	if err != nil || reply.Error != "" || reply.Plan != "pro" || reply.Groups[0].Windows[0].Used != 100 {
		t.Fatalf("got %+v %v", reply, err)
	}
	if reply.ResetCredits == nil || reply.ResetCredits.AvailableCount != 1 {
		t.Fatalf("got reset credits %+v", reply.ResetCredits)
	}
	// With its input closed at once, the fake drops the request, like Codex.
	reqs := "{\"method\":\"initialize\",\"id\":0,\"params\":{\"clientInfo\":{\"name\":\"bbflow\",\"version\":\"1\"}}}\n{\"method\":\"initialized\"}\n{\"method\":\"account/rateLimits/read\",\"id\":1}\n"
	if output, err := runCLI(context.Background(), posixShell, codex+" app-server --listen stdio://", reqs, nil, 5*time.Second, 1<<20); err != nil || strings.Contains(output, `"id":1`) {
		t.Fatalf("the fake answered without an open input: %q %v", output, err)
	}
}

func TestRunUntilStopsACommandWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	done := func(line []byte) bool { return string(line) == "answer" }
	ctx := context.Background()
	start := time.Now()
	if _, err := runUntil(ctx, "sleep 30", "", done, nil, 300*time.Millisecond, 1<<10); err == nil || !strings.Contains(err.Error(), "did not finish") {
		t.Fatalf("got %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("the command ran after its time limit")
	}
	for command, message := range map[string]string{
		"echo other":                  "ended without an answer",
		"echo 'no auth' >&2; exit 2":  "no auth",
		"command-that-does-not-exist": "not installed",
	} {
		if _, err := runUntil(ctx, command, "", done, nil, 5*time.Second, 1<<10); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("%q: got %v, want %q", command, err, message)
		}
	}
	// A canceled request does not start the command.
	ran := filepath.Join(t.TempDir(), "ran")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := runUntil(canceled, "touch '"+ran+"'; echo answer", "", done, nil, 5*time.Second, 1<<10); err == nil {
		t.Fatal("a canceled request ran")
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Fatalf("a canceled request started the command: %v", err)
	}
	// A command that keeps running after its answer stops when its input closes, or
	// after a short wait.
	start = time.Now()
	if line, err := runUntil(ctx, "echo answer; sleep 30", "", done, nil, 20*time.Second, 1<<10); err != nil || line != "answer" {
		t.Fatalf("got %q %v", line, err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("the command ran long after its answer")
	}
	// A command that fails after its answer fails, also when it ends only after its
	// input closes. A clean exit after the answer passes.
	for _, command := range []string{"echo answer; echo broken >&2; exit 7", "echo answer; read line; echo broken >&2; exit 7"} {
		if _, err := runUntil(ctx, command, "", done, nil, 5*time.Second, 1<<10); err == nil || !strings.Contains(err.Error(), "broken") {
			t.Fatalf("%q: got %v", command, err)
		}
	}
	if line, err := runUntil(ctx, "echo answer; cat >/dev/null", "", done, nil, 5*time.Second, 1<<10); err != nil || line != "answer" {
		t.Fatalf("a clean exit: %q %v", line, err)
	}
}

func TestLineWatchFindsALineAcrossWrites(t *testing.T) {
	w := &lineWatch{limit: 8, done: func(line []byte) bool { return string(line) == `{"id":1}` }, found: make(chan struct{})}
	for _, part := range []string{"too long line\n{\"id\"", ":1", "}\nafter\n"} {
		w.Write([]byte(part))
	}
	line, ok := w.answer()
	if !ok || line != `{"id":1}` {
		t.Fatalf("got %q %v", line, ok)
	}
	// A line over the limit cannot be the answer.
	long := &lineWatch{limit: 4, done: func(line []byte) bool { return strings.HasSuffix(string(line), "yes") }, found: make(chan struct{})}
	long.Write([]byte("abc"))
	long.Write([]byte("d yes\nyes\n"))
	if line, ok := long.answer(); !ok || line != "yes" {
		t.Fatalf("got %q %v", line, ok)
	}
}

func TestClaudeUsageStoresIndependentReadings(t *testing.T) {
	var c claudeUsage
	now := time.Now().UTC().Truncate(time.Second)
	reset := now.Add(time.Hour)
	week := now.Add(48 * time.Hour)
	c.live("five_hour", 97, reset.Unix())
	c.live("seven_day", 11, week.Unix())
	c.live("five_hour", 0, reset.Unix())
	c.live("five_hour", 100, now.Unix())
	c.live("seven_day", 140, week.Unix())
	c.live("five_hour", 100, week.Unix())
	first := c.groups(now)[0].Windows
	if first[0].Used != 97 || first[1].Used != 11 {
		t.Fatal(first)
	}
	later := now.Add(time.Minute * 2)
	c.check(plugin.UsageReport{Groups: []plugin.UsageGroup{{Windows: []plugin.UsageWindow{
		{Label: "5-hour", Used: 0, Resets: reset.Format(time.RFC3339)},
		{Label: "Weekly", Used: 20, Resets: week.Format(time.RFC3339)},
		{Label: "Weekly", Model: "Sonnet", Used: 90, Resets: week.Format(time.RFC3339)},
	}}}}, later)
	got := c.groups(later)[0].Windows
	if len(got) != 3 || got[0] != first[0] || got[1].Used != 20 || got[1].Observed != later.Format(time.RFC3339) || got[2].Model != "Sonnet" {
		t.Fatal(got)
	}
	c.live("five_hour", 100, reset.Unix())
	if w := c.groups(later)[0].Windows; w[0].Used != 100 || got[0].Used != 97 {
		t.Fatal(w)
	}
	if w := c.groups(reset)[0].Windows; len(w) != 2 || w[0].Label != "Weekly" {
		t.Fatal(w)
	}
	if w := c.groups(week); len(w) != 0 {
		t.Fatal(w)
	}
}

func TestClaudeUsageSlowCheckKeepsNewerWindow(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	reset := now.Add(4 * time.Hour)
	// A check starts before a chat rejection and finishes after the old reset.
	finished := now.Add(3 * time.Second)
	for _, older := range []time.Time{now.Add(time.Second), finished, now.Add(time.Hour)} {
		var c claudeUsage
		c.live("five_hour", 100, reset.Unix())
		c.check(plugin.UsageReport{Groups: []plugin.UsageGroup{{Windows: []plugin.UsageWindow{
			{Label: "5-hour", Used: 40, Resets: older.Format(time.RFC3339)},
			{Label: "Weekly", Used: 20},
		}}}}, finished)
		w := c.groups(finished)[0].Windows
		if len(w) != 2 || w[0].Used != 100 || w[0].Resets != reset.Format(time.RFC3339) || w[1].Used != 20 {
			t.Errorf("check with reset %v replaced a newer reading: %+v", older, w)
		}
	}
}

func TestClaudeUsageNewWindow(t *testing.T) {
	var c claudeUsage
	now := time.Now().UTC().Truncate(time.Second)
	c.live("five_hour", 100, now.Add(time.Hour).Unix())
	c.check(plugin.UsageReport{Groups: []plugin.UsageGroup{{Windows: []plugin.UsageWindow{
		{Label: "5-hour", Used: 100},
	}}}}, now)
	if w := c.groups(now.Add(usageFresh))[0].Windows; w[0].Resets != now.Add(time.Hour).Format(time.RFC3339) {
		t.Fatal(w)
	}
	c.check(plugin.UsageReport{Groups: []plugin.UsageGroup{{Windows: []plugin.UsageWindow{
		{Label: "5-hour", Used: 0, Resets: now.Add(4 * time.Hour).Format(time.RFC3339)},
		{Label: "Weekly", Used: 7},
	}}}}, now)
	if w := c.groups(now)[0].Windows; len(w) != 2 || w[0].Used != 0 {
		t.Fatal(w)
	}
	if w := c.groups(now.Add(usageFresh))[0].Windows; len(w) != 1 || w[0].Label != "5-hour" {
		t.Fatal(w)
	}
}
