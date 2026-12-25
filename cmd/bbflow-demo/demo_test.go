package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"bbflow/internal/client"
	"bbflow/internal/instance"
)

// TestDemo seeds and cleans real servers with a built bbflow-demo. It finds a seed that
// no longer agrees with the server.
func TestDemo(t *testing.T) {
	if testing.Short() {
		t.Skip("builds two executables and starts real servers")
	}
	t.Parallel()
	bin := build(t)
	temporary := t.TempDir()
	demo := filepath.Join(temporary, "demo")
	other := filepath.Join(temporary, "other")
	crashed := filepath.Join(temporary, "crashed")
	executeWith := func(env []string, name, dir string, args ...string) (string, error) {
		command := exec.Command(filepath.Join(bin, name), append([]string{"--dir", dir}, args...)...)
		// /bin/sh keeps the test independent of the shell settings of the user.
		command.Env = append(append(os.Environ(), "SHELL=/bin/sh", "BBFLOW_DIR="), env...)
		output, err := command.CombinedOutput()
		return string(output), err
	}
	execute := func(name, dir string, args ...string) (string, error) {
		return executeWith(nil, name, dir, args...)
	}
	refused := func(want, name, dir string, args ...string) {
		t.Helper()
		if output, err := execute(name, dir, args...); err == nil || !strings.Contains(output, want) {
			t.Fatalf("%s %s: want a refusal with %q: %v\n%s", name, strings.Join(args, " "), want, err, output)
		}
	}
	// git runs Git without the Git variables and configuration of the user.
	git := func(folder string, args ...string) string {
		t.Helper()
		command := exec.Command("git", append([]string{"-C", folder}, args...)...)
		for _, variable := range os.Environ() {
			if !strings.HasPrefix(variable, "GIT_") {
				command.Env = append(command.Env, variable)
			}
		}
		command.Env = append(command.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, output)
		}
		return strings.TrimSpace(string(output))
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pass := func(name, dir string, args ...string) string {
		t.Helper()
		output, err := execute(name, dir, args...)
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, output)
		}
		return output
	}
	// This runs before t.TempDir removes the folders.
	t.Cleanup(func() {
		for _, dir := range []string{demo, other, crashed} {
			execute("bbflow", dir, "server", "stop")
		}
	})
	target := client.Target{Dir: demo}
	expect := func(sql, want string) {
		t.Helper()
		if got := fmt.Sprint(queryRows(target, sql)); got != want {
			t.Errorf("%s:\n got %s\nwant %s", sql, got, want)
		}
	}

	// seed needs a running server. Its message names the start command.
	if output, err := execute("bbflow-demo", demo, "seed"); err == nil || !strings.Contains(output, demo+" start") {
		t.Fatalf("seed without a server: %v\n%s", err, output)
	}

	// seed adds the projects, tools, and sessions. GIT_DIR and GIT_WORK_TREE select an
	// unrelated repository, which the seed must not change. Of several seeds at the same
	// time, only one adds data. An empty demo folder from a seed that stopped before its
	// marker does not prevent a new seed.
	fixture := filepath.Join(temporary, "fixture")
	write(filepath.Join(fixture, "README.md"), "fixture\n")
	git(temporary, "init", "--quiet", fixture)
	git(fixture, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "--quiet", "--allow-empty", "--message", "fixture")
	write(filepath.Join(fixture, "edit.txt"), "uncommitted\n")
	// start leaves out the variables of an agent session.
	agent := []string{"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=agent", "AI_AGENT=agent", "CODEX_SESSION_ID=agent", "CODEX_THREAD_ID=agent", "CODEX_TOOL_CALL_ID=agent", "BBFLOW_SESSION=agent"}
	if output, err := executeWith(agent, "bbflow-demo", demo, "start"); err != nil {
		t.Fatalf("bbflow-demo start: %v\n%s", err, output)
	}
	if err := os.Mkdir(filepath.Join(demo, "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	outputs, errs := make([]string, 8), make([]error, 8)
	var seeds sync.WaitGroup
	for i := range outputs {
		seeds.Go(func() {
			outputs[i], errs[i] = executeWith([]string{"GIT_DIR=" + filepath.Join(fixture, ".git"), "GIT_WORK_TREE=" + fixture}, "bbflow-demo", demo, "seed")
		})
	}
	seeds.Wait()
	added := 0
	for i, output := range outputs {
		switch {
		case errs[i] == nil && regexp.MustCompile(`Added the demo data to .*\nURL: http://localhost:\d+/\n`).MatchString(output):
			added++
		case errs[i] == nil && strings.Contains(output, "already has the demo data"):
		case errs[i] != nil && strings.Contains(output, "another seed or clean of"):
		default:
			t.Errorf("concurrent seed: %v\n%s", errs[i], output)
		}
	}
	if added != 1 {
		t.Fatalf("%d concurrent seeds added data:\n%s", added, strings.Join(outputs, "\n---\n"))
	}
	if count, config, status := git(fixture, "rev-list", "--count", "HEAD"), git(fixture, "config", "--local", "--list"), git(fixture, "status", "--porcelain"); count != "1" || strings.Contains(config, "user.") || !strings.Contains(status, "edit.txt") {
		t.Fatalf("seed changed the repository of GIT_DIR: commits %s, status %q, config:\n%s", count, status, config)
	}
	// The Changes and Files views show a long path in a deep folder.
	// They also show the old and new images of a PNG and an SVG file, an added PNG file
	// above the text limit of 1 MiB, and an added SVG file with a script. The untracked
	// report is for Open in browser.
	orbit := filepath.Join(demo, "demo", "projects", "orbit-api")
	desk := exec.Command("sh", filepath.Join(demo, "demo", "demo-agent.sh"), "--chat", "--issue", "QA-123")
	desk.Dir = orbit
	if reply, err := desk.CombinedOutput(); err != nil || !strings.Contains(string(reply), "(./reports/test-report.html)") {
		t.Fatalf("Desk Agent report link: %v\n%s", err, reply)
	}
	idBytes, err := os.ReadFile(filepath.Join(demo, "demo", "orbit.id"))
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(idBytes))
	expect("SELECT artifact_id FROM artifact_files WHERE path='index.html' AND instr(CAST(data AS TEXT),'Orbit lab')>0", "[["+id+"]]")
	desk = exec.Command("sh", filepath.Join(demo, "demo", "demo-agent.sh"), "--chat", "--issue", "ORBIT-1")
	if reply, err := desk.CombinedOutput(); err != nil || !strings.Contains(string(reply), "(/artifacts/"+id+")") {
		t.Fatalf("Desk Agent artifact link: %v\n%s", err, reply)
	}
	status := git(orbit, "status", "--porcelain")
	for _, change := range []string{" M " + controller, " M docs/orbit.png", " M docs/orbit.svg", "?? docs/large.png", "?? docs/unsafe.svg", "?? reports/"} {
		if !strings.Contains(status, change) {
			t.Fatalf("seed did not make the change %q:\n%s", change, status)
		}
	}
	if info, err := os.Stat(filepath.Join(orbit, "docs", "large.png")); err != nil || info.Size() <= 1<<20 || info.Size() > 5<<20 {
		t.Fatalf("docs/large.png must be above 1 MiB and at most 5 MiB: %v, %v", info, err)
	}
	expect("SELECT name FROM projects ORDER BY name", "[[Orbit API] [Tide Web]]")
	// The Desk Agent reply has a shell command, JavaScript, and a plain text block.
	reply, err := exec.Command("sh", filepath.Join(demo, "demo", "demo-agent.sh"), "--chat", "--issue", "QA-123").Output()
	_, result, _ := strings.Cut(string(reply), "\n")
	var review struct {
		Result     string
		DurationMS int `json:"duration_ms"`
		Usage      struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		}
	}
	if err != nil || json.Unmarshal([]byte(result), &review) != nil {
		t.Fatalf("Desk Agent reply: %s, %v", reply, err)
	}
	if review.DurationMS != 12000 || review.Usage.Input+review.Usage.Output != 3200 {
		t.Errorf("unexpected Desk Agent time or token count: %s", result)
	}
	for _, block := range []string{"```sh\ngit show", "```js\nexport", "```\nInput:"} {
		if !strings.Contains(review.Result, block) {
			t.Errorf("Desk Agent reply lacks %q: %s", block, review.Result)
		}
	}
	expect("SELECT archived, count(*) FROM sessions GROUP BY archived ORDER BY archived", "[[0 10] [1 1]]")
	// Pinned shows two sessions of different projects, the newest pin first.
	expect("SELECT title FROM sessions WHERE pinned_at IS NOT NULL ORDER BY pinned_at DESC", "[[Build tide chart] [Refactor orbit in a worktree]]")
	// The reviewer draft is a sub-session of the worktree session. Its base is the branch
	// of its parent.
	expect("SELECT s.title, p.title, CAST(r.data AS TEXT)->>'base' FROM sessions s JOIN sessions p ON p.id=s.parent_id JOIN preparations r ON r.session_id=s.id",
		"[[Review the refactor Refactor orbit in a worktree demo/refactor-orbit]]")
	expect("SELECT status, count(*) FROM runs GROUP BY status ORDER BY status", "[[exited 3] [running 4] [stopped 1]]")
	expect("SELECT branch, state FROM worktrees", "[[demo/refactor-orbit ready]]")
	// The worktree includes one upstream commit after creation and three local commits.
	worktrees, err := filepath.Glob(filepath.Join(demo, "worktrees", "*"))
	if err != nil || len(worktrees) != 1 {
		t.Fatalf("worktrees: %v, %v", worktrees, err)
	}
	if log := git(worktrees[0], "log", "--format=%s", "main..origin/main"); log != "Document the API units" {
		t.Fatalf("upstream commits: %s", log)
	}
	if log := git(worktrees[0], "log", "--format=%s", "origin/main..HEAD"); log != "Explain kepler.go in the design note\nAdd a Minutes helper\nMove the period math to kepler.go" {
		t.Fatalf("worktree commits:\n%s", log)
	}
	if status := git(worktrees[0], "status", "--porcelain"); status != "?? demo-agent-notes.md" {
		t.Fatalf("worktree status: %q", status)
	}
	// Each commit has the same date, so each demo has the same commit IDs.
	fixed, err := time.Parse(time.RFC3339, commitDate)
	if err != nil {
		t.Fatal(err)
	}
	for _, repository := range []string{orbit, filepath.Join(demo, "demo", "projects", "tide-web")} {
		dates := strings.Fields(git(repository, "log", "--all", "--format=%at %ct"))
		if len(dates) == 0 || slices.ContainsFunc(dates, func(date string) bool { return date != strconv.FormatInt(fixed.Unix(), 10) }) {
			t.Fatalf("commit dates of %s: %v", repository, dates)
		}
	}
	expect("SELECT count(*) FROM events WHERE kind='draft' AND CAST(data AS TEXT)->>'pending'=1", "[[14]]")
	expect("SELECT count(*) FROM events WHERE kind='draft' AND CAST(data AS TEXT)->>'text'='List the changes since the last release.'", "[[1]]")
	expect("SELECT (SELECT group_concat(name,',' ORDER BY position) FROM tools),default_tool_id=(SELECT id FROM tools WHERE position=4),use_worktree FROM settings",
		"[[Codex,Claude Code,Antigravity,Pi,Demo agent,Detail agent,Busy agent,Answer agent,Desk Agent 1 1]]")
	// The simulated tools are external plugin tools.
	expect("SELECT group_concat(plugin_id||':'||origin,',' ORDER BY position) FROM tools WHERE origin='external' ",
		"[[demo/agent:external,demo/detail:external,demo/busy:external,demo/answer:external,demo/desk:external]]")
	// Claude Code and Codex are on, whatever CLIs this computer has.
	expect("SELECT group_concat(name,',' ORDER BY position) FROM tools WHERE enabled",
		"[[Codex,Claude Code,Demo agent,Detail agent,Busy agent,Answer agent,Desk Agent]]")
	// Claude Code and Desk Agent both use Daily by default.
	expect(`SELECT t.name,group_concat(p.name,',' ORDER BY p.position),coalesce(t.default_profile_id,'') FROM tools t JOIN tool_profiles p ON p.tool_id=t.id GROUP BY t.position ORDER BY t.position`, "[[Codex Review,Full access ] [Claude Code Daily,Deep work,Plan first,Quick fix daily] [Desk Agent Daily,Review daily]]")
	expect("SELECT group_concat(name,',' ORDER BY position) FROM prompts",
		"[[Summarize the branch,Review PR,Review for security,Run all checks,Run the race detector,Update SPEC.md]]")
	// Each prompt names its group by ID. The first prompt is at the top level.
	expect(`SELECT group_concat(coalesce(g.name,'-'),',' ORDER BY p.position) FROM prompts p LEFT JOIN prompt_groups g ON g.id=p.group_id`,
		"[[-,Reviews,Reviews,Checks,Checks,Docs]]")
	expect("SELECT group_concat(name,',' ORDER BY position) FROM prompt_groups", "[[Reviews,Checks,Docs]]")
	// The seed calls no model, so it selects no title tool.
	expect("SELECT coalesce(title_plugin_id,'none') FROM settings", "[[none]]")
	expect(`SELECT count(*) FROM events AS input
		JOIN events AS start ON start.run_id=input.run_id AND start.kind='start'
		WHERE input.kind='input' AND CAST(start.data AS TEXT)->>'continues' IS NOT NULL`, "[[3]]")
	expect("SELECT s.title, CAST(p.data AS TEXT)->>'worktree' FROM preparations p JOIN sessions s ON s.id=p.session_id WHERE p.state='draft' ORDER BY s.title",
		"[[Explain the period formula 0] [Plan release notes 1] [Review the refactor 1] [Review the tide chart 0]]")

	// A second seed adds nothing and prints each session.
	output := pass("bbflow-demo", demo, "seed")
	expect("SELECT count(*) FROM sessions", "[[11]]")
	for _, state := range []string{"running", "ended", "draft", "archived"} {
		if !strings.Contains(output, "\n  "+state+" ") {
			t.Errorf("seed output has no %s session:\n%s", state, output)
		}
	}

	// A restart keeps the demo data.
	pass("bbflow-demo", demo, "restart")
	expect("SELECT count(*) FROM sessions", "[[11]]")
	expect("SELECT count(*) FROM runs WHERE status='running'", "[[0]]")

	// seed refuses an instance with other files or data, and writes no marker. clean
	// refuses an instance without the marker.
	pass("bbflow", other, "server", "start")
	notes := filepath.Join(other, "notes.txt")
	write(notes, "keep\n")
	refused("files that a new server does not create: notes.txt", "bbflow-demo", other, "seed")
	if err := os.Remove(notes); err != nil {
		t.Fatal(err)
	}
	pass("bbflow", other, "settings", "set", "appearance", "dark")
	refused("saved settings", "bbflow-demo", other, "seed")
	// restart ends live terminals, so it refuses an instance without the marker. The
	// server keeps its PID.
	before, err := client.Target{Dir: other}.Health()
	if err != nil {
		t.Fatal(err)
	}
	refused("is not a demo instance", "bbflow-demo", other, "restart")
	if after, err := (client.Target{Dir: other}).Health(); err != nil || after.PID != before.PID {
		t.Fatalf("a refused restart changed the server: PID %d, then %d: %v", before.PID, after.PID, err)
	}
	if exists(filepath.Join(other, "demo")) {
		t.Fatal("a refused seed wrote demo files")
	}
	if tools := pass("bbflow", other, "tool", "list"); strings.Contains(tools, "Demo agent") || strings.TrimSpace(pass("bbflow", other, "settings", "get", "appearance")) != "dark" {
		t.Fatalf("a refused seed changed the tools: %s", tools)
	}
	refused("is not a demo instance", "bbflow-demo", other, "clean", "--force")
	if !exists(filepath.Join(other, "history.sqlite")) {
		t.Fatal("a refused clean removed files")
	}

	// A marker without the seed record comes from a seed that stopped. seed refuses to
	// continue it, and clean removes it.
	pass("bbflow", crashed, "server", "start")
	write(filepath.Join(crashed, "demo", "DEMO"), "")
	refused("an earlier seed", "bbflow-demo", crashed, "seed")
	pass("bbflow-demo", crashed, "clean")
	if exists(crashed) {
		t.Fatal("clean kept the instance of a seed that stopped")
	}

	// A seed that runs holds the lock of the instance directory. Then seed and clean
	// stop at once.
	held, err := os.Open(demo)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	refused("another seed or clean", "bbflow-demo", demo, "clean")
	refused("another seed or clean", "bbflow-demo", demo, "seed")
	held.Close()
	if !exists(filepath.Join(demo, "demo", "seeded")) {
		t.Fatal("a refused clean removed files")
	}

	// clean refuses a symbolic link to the demo instance.
	link := filepath.Join(temporary, "link")
	if err := os.Symlink(demo, link); err != nil {
		t.Fatal(err)
	}
	refused("is a symbolic link", "bbflow-demo", link, "clean")

	// clean keeps a worktree of a repository outside the demo instance, unless forced.
	// Git can write the repository path relative to the worktree folder.
	outside := filepath.Join(temporary, "outside")
	worktree := filepath.Join(demo, "worktrees", "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(worktree, ".git"), "gitdir: ../../../outside\n")
	refused("outside the demo instance", "bbflow-demo", demo, "clean")
	// A repository path that does not resolve is not known, so clean keeps it too.
	write(filepath.Join(worktree, ".git"), "gitdir: ../missing\n")
	refused("unknown repositories", "bbflow-demo", demo, "clean")
	// A folder with files but no .git entry can be a worktree whose pointer moved.
	if err := os.Remove(filepath.Join(worktree, ".git")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(worktree, "edit.txt"), "uncommitted\n")
	refused("unknown repositories", "bbflow-demo", demo, "clean")
	// An empty folder holds no files, so clean can remove it.
	if err := os.MkdirAll(filepath.Join(demo, "worktrees", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	server, err := instance.Read(demo)
	if err != nil {
		t.Fatal(err)
	}

	// A relative path to a repository of the demo is not foreign. Then clean stops the
	// server and its sessions, and removes the instance directory without --force.
	write(filepath.Join(worktree, ".git"), "gitdir: ../../demo/projects/orbit-api/.git\n")
	pass("bbflow-demo", demo, "clean")
	if exists(demo) {
		t.Fatal("clean kept the demo instance")
	}
	if err := syscall.Kill(server.PID, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("the demo server (PID %d) runs after clean: %v", server.PID, err)
	}
}

func TestServerEnv(t *testing.T) {
	env := []string{
		"PATH=/usr/bin", "SHELL=/bin/zsh", "GIT_DIR=/repo/.git", "DISABLE_AUTO_UPDATE=false",
		"CLAUDE_CONFIG_DIR=/home/demo/.claude-work", "CLAUDE_CODE_USE_BEDROCK=1", "CODEX_HOME=/home/demo/.codex",
		"GIT_EDITOR=vim", "BBFLOW_INSTALL_DIR=/opt/bin",
		"CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=agent", "CLAUDE_PID=1", "CLAUDE_EFFORT=high", "AI_AGENT=agent",
		"CODEX_SESSION_ID=thread", "CODEX_THREAD_ID=thread", "CODEX_TOOL_CALL_ID=call",
		"CODEX_SANDBOX=seatbelt", "CODEX_SANDBOX_NETWORK_DISABLED=1",
		"BBFLOW_DIR=/real", "BBFLOW_SESSION=agent",
	}
	want := "PATH=/usr/bin SHELL=/bin/zsh GIT_DIR=/repo/.git CLAUDE_CONFIG_DIR=/home/demo/.claude-work CLAUDE_CODE_USE_BEDROCK=1 CODEX_HOME=/home/demo/.codex GIT_EDITOR=vim BBFLOW_INSTALL_DIR=/opt/bin DISABLE_AUTO_UPDATE=true"
	if got := strings.Join(serverEnv(env), " "); got != want {
		t.Fatalf("serverEnv:\n got %s\nwant %s", got, want)
	}
	// Claude Code sets GIT_EDITOR=true for its commands.
	if got := strings.Join(serverEnv([]string{"GIT_EDITOR=true"}), " "); got != "DISABLE_AUTO_UPDATE=true" {
		t.Fatalf("serverEnv kept the GIT_EDITOR of Claude Code: %s", got)
	}
}
