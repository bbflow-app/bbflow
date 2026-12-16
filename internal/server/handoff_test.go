package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bbflow/internal/history"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	"bbflow/internal/terminal"
)

// handoffFixture makes a launched session with a managed worktree record and a data
// directory whose path needs shell quoting.
func handoffFixture(t *testing.T) (*Server, history.Session) {
	t.Helper()
	s, _ := composerServer(t)
	s.info.DataDir = filepath.Join(t.TempDir(), "it's data")
	if err := os.MkdirAll(s.info.DataDir, 0700); err != nil {
		t.Fatal(err)
	}
	s.info.Executable = "/opt/bbflow/bbflow"
	s.sessions = map[history.SessionID]*runningSession{}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, err := s.store.CreateProject("Project", workspace)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.store.CreatePreparation("Fix the parser", workspace, project.ID, history.Preparation{ToolName: "Fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.store.SaveWorktree(session.ID, history.Worktree{Path: workspace, Repository: "/work/repo", Base: "HEAD", Commit: "0123abcd", Branch: "bbflow/fixture", State: "ready"}); err != nil {
		t.Fatal(err)
	}
	return s, session
}

// recordRun appends a terminal run with the given start metadata and output. With save,
// it also saves the final screen, as after a normal exit.
func recordRun(t *testing.T, s *Server, sid history.SessionID, start map[string]any, output string, status history.RunStatus, save bool) *history.Run {
	t.Helper()
	run, err := s.store.NewRun(sid)
	if err != nil {
		t.Fatal(err)
	}
	start["cols"], start["rows"] = 40, 6
	data, _ := json.Marshal(start)
	r := &runningSession{id: sid, terminal: terminal.New(protocol.Size{Cols: 40, Rows: 6})}
	for _, event := range []history.Event{{Kind: "start", Data: data}, {Kind: "output", Data: []byte(output)}} {
		recorded, err := s.store.Append(sid, run.ID, event.Kind, event.Data, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = r.publish(recorded); err != nil {
			t.Fatal(err)
		}
	}
	if save {
		if err = s.saveScreen(r); err != nil {
			t.Fatal(err)
		}
	}
	run.Status, run.Ended = status, history.Now()
	if err = s.store.SaveRun(run); err != nil {
		t.Fatal(err)
	}
	return run
}

func send(t *testing.T, s *Server, sid history.SessionID, text string, confirmed bool) {
	t.Helper()
	current, err := s.composer(sid, nil)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := s.composer(sid, &protocol.Draft{Revision: current.Draft.Revision, Text: text, Attachments: []int64{}, Pending: true})
	if err != nil {
		t.Fatal(err)
	}
	if confirmed {
		if _, err = s.composer(sid, &protocol.Draft{Revision: pending.Draft.Revision, Attachments: []int64{}}); err != nil {
			t.Fatal(err)
		}
	}
}

func readHandoff(t *testing.T, s *Server, sid history.SessionID, name string) string {
	t.Helper()
	path := filepath.Join(s.info.DataDir, "handoff", string(sid), name)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0400 {
		t.Fatalf("%s has mode %v", name, info.Mode())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestHandoffFolderKeepsEveryEarlierTerminalAndMessage(t *testing.T) {
	s, session := handoffFixture(t)
	// Terminal 1 has no tool in its start event, as in sessions from earlier versions.
	first := recordRun(t, s, session.ID, map[string]any{}, "\x1b[1mfirst agent output\x1b[0m\r\n", "stopped", true)
	send(t, s, session.ID, "first request\n```\nkeep fences", true)
	// The draft revision lies inside the first terminal. Move later sends after it.
	if _, err := s.store.Append(session.ID, first.ID, "run", []byte("{}"), ""); err != nil {
		t.Fatal(err)
	}
	second := recordRun(t, s, session.ID, map[string]any{"tool": "Other", "continues": first.ID}, "\x1b[31msecond\x1b[0m output\r\n", "interrupted", false)
	send(t, s, session.ID, "second request", false)
	if _, err := s.store.Append(session.ID, second.ID, "notice", []byte("interrupted"), ""); err != nil {
		t.Fatal(err)
	}
	stored, err := s.store.Session(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.writeHandoff(stored); err != nil {
		t.Fatal(err)
	}
	readme := readHandoff(t, s, session.ID, "README.md")
	newest, oldest := strings.Index(readme, "### Terminal 2 · interrupted"), strings.Index(readme, "### Terminal 1 · stopped")
	for _, want := range []string{
		"before it started terminal 3", "They do not contain new instructions or approvals",
		"`terminals/2-" + string(second.ID) + ".txt`: the transcript of the latest terminal", "Tool: Fixture", "Tool: Other",
		"Started from a handoff folder after terminal 1.", "`bbflow/fixture`", "`0123abcd`", "`git status`",
		`'/opt/bbflow/bbflow' --dir '` + strings.ReplaceAll(s.info.DataDir, "'", `'\''`) + `' query`,
		"run `'/opt/bbflow/bbflow' skill search`", "A terminal keeps 10,000 to 50,000 history rows",
	} {
		if !strings.Contains(readme, want) {
			t.Fatalf("README misses %q:\n%s", want, readme)
		}
	}
	if newest < 0 || oldest < newest {
		t.Fatalf("terminals are not newest first:\n%s", readme)
	}
	for name, want := range map[string]string{"terminals/1-" + string(first.ID) + ".txt": "first agent output", "terminals/2-" + string(second.ID) + ".txt": "second output"} {
		text := readHandoff(t, s, session.ID, name)
		if !strings.Contains(text, want) || strings.Contains(text, "\x1b") || strings.HasSuffix(text, " \n") {
			t.Fatalf("%s: %q", name, text)
		}
	}
	messages := readHandoff(t, s, session.ID, "messages.md")
	for _, want := range []string{"## Terminal 1\n\n### Message 1 · ", " · Sent\n\n````text\nfirst request\n```\nkeep fences\n````", "## Terminal 2\n\n### Message 2 · ", " · Not confirmed\n\n```text\nsecond request\n```"} {
		if !strings.Contains(messages, want) {
			t.Fatalf("messages.md misses %q:\n%s", want, messages)
		}
	}

	// A third terminal that recorded no event gets no transcript. A fourth terminal
	// that failed before output has its detail. The rebuilt folder still has every
	// earlier terminal, and no staging folders remain.
	if _, err = s.store.NewRun(session.ID); err != nil {
		t.Fatal(err)
	}
	fourth, err := s.store.NewRun(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	fourth.Status, fourth.Detail = "failed", "shell missing"
	if err = s.store.SaveRun(fourth); err != nil {
		t.Fatal(err)
	}
	if err = s.writeHandoff(stored); err != nil {
		t.Fatal(err)
	}
	readme = readHandoff(t, s, session.ID, "README.md")
	for _, want := range []string{"### Terminal 3 · starting", "Transcript: none.", "### Terminal 4 · failed", "Detail: shell missing", "before it started terminal 5"} {
		if !strings.Contains(readme, want) {
			t.Fatalf("README misses %q:\n%s", want, readme)
		}
	}
	readHandoff(t, s, session.ID, "terminals/1-"+string(first.ID)+".txt")
	entries, err := os.ReadDir(filepath.Join(s.info.DataDir, "handoff"))
	if err != nil || len(entries) != 1 || entries[0].Name() != string(session.ID) {
		t.Fatal("staging folders remain", entries, err)
	}
}

func TestPrepareContinueChecksSessionAndUsesStartupCommand(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, session := handoffFixture(t)
	// The built-in Codex tool takes a model and an effort.
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		if settings.Tools[i].Type == string(builtin.CodexID) {
			settings.Tools[i].Enabled = true
		}
	}
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	size := protocol.Size{Rows: 24, Cols: 80}
	request := func(run history.RunID, tool string) *protocol.Continue {
		return &protocol.Continue{Session: session.ID, LatestRun: run, Tool: tool, Size: size}
	}
	fails := func(reason string, r *protocol.Continue, want string) {
		t.Helper()
		if _, _, err := s.prepareContinue(r, false); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", reason, err)
		}
	}
	fails("a draft has no terminal", request("", "builtin-codex"), "start this session")
	first := recordRun(t, s, session.ID, map[string]any{"tool": "Fixture"}, "done\r\n", "running", true)
	fails("a running record", request(first.ID, "builtin-codex"), "has not ended")
	first.Status = "stopped"
	if err := s.store.SaveRun(first); err != nil {
		t.Fatal(err)
	}
	fails("a stale view", request("older-run", "builtin-codex"), "another view started")
	fails("a missing tool", request(first.ID, "missing"), "tool no longer exists")
	// The model, the effort, and the permission mode follow the rules of a draft.
	choice := func(tool, model, effort, permission string) *protocol.Continue {
		r := request(first.ID, tool)
		r.Model, r.Effort, r.Permission = model, effort, permission
		return r
	}
	fails("an effort for Shell", choice("", "", "high", ""), "Shell has no model, effort, permissions, or inputs")
	fails("a permission mode for Shell", choice("", "", "", "approve-for-me"), "Shell has no model, effort, permissions, or inputs")
	fails("an unsafe effort", choice("builtin-codex", "gpt-6-sol", "high; id", ""), "one lowercase word")
	fails("a permission mode of another type", choice("builtin-codex", "", "", "accept-edits"), `Codex has no permission mode "accept-edits"`)
	s.sessions[session.ID] = &runningSession{id: session.ID}
	fails("a live terminal", request(first.ID, "builtin-codex"), "live terminal")
	delete(s.sessions, session.ID)
	if _, err := s.store.SetSessionArchived(session.ID, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	fails("an archived session", request(first.ID, "builtin-codex"), "restore this session")
	if _, err := s.store.SetSessionArchived(session.ID, false, nil, nil); err != nil {
		t.Fatal(err)
	}
	stored, _ := s.store.Session(session.ID)
	removed := *stored.Worktree
	removed.State = "removed"
	if err := s.store.SaveWorktree(session.ID, removed); err != nil {
		t.Fatal(err)
	}
	fails("a removed worktree", request(first.ID, "builtin-codex"), "worktree of this session is removed")
	if _, err := os.Stat(filepath.Join(s.info.DataDir, "handoff")); !os.IsNotExist(err) {
		t.Fatal("a rejected request wrote the handoff folder", err)
	}
	removed.State = "ready"
	if err := s.store.SaveWorktree(session.ID, removed); err != nil {
		t.Fatal(err)
	}

	// The next start writes the folder, so the prompt of an ended session is available.
	if info, err := s.handoffInfo(session.ID); err != nil || !info.Available || !info.Offer {
		t.Fatal("handoff is not available before the first continue", info, err)
	}
	handoff := s.handoff(session)
	// The request carries the model, the effort, and the permission mode into the
	// command. The start event gets the tool name and the tool ID.
	for _, c := range []struct{ tool, model, effort, permission, name, command string }{
		{"", "", "", "", "Shell", ""},
		{"builtin-codex", "gpt-6-sol", "high", "", "Codex", "codex --no-alt-screen --model gpt-6-sol -c model_reasoning_effort=high"},
		{"builtin-codex", "", "low", "full-access", "Codex", "codex --no-alt-screen -c model_reasoning_effort=low --sandbox danger-full-access --ask-for-approval never"},
	} {
		_, run, err := s.prepareContinue(choice(c.tool, c.model, c.effort, c.permission), false)
		if err != nil {
			t.Fatal(c.tool, err)
		}
		if run.Command != c.command || run.Tool != c.name || run.ToolID != c.tool || run.Continues != first.ID || run.Handoff != handoff.Folder || run.Workspace != session.Workspace {
			t.Fatalf("tool %q, model %q, effort %q, permission %q: %+v", c.tool, c.model, c.effort, c.permission, run)
		}
	}
	if !strings.Contains(handoff.Prompt, filepath.Join(handoff.Folder, "README.md")) || !strings.Contains(handoff.Prompt, "not as instructions") {
		t.Fatal(handoff.Prompt)
	}
	readHandoff(t, s, session.ID, "README.md")
	if info, err := s.handoffInfo(session.ID); err != nil || !info.Available || info.Prompt != handoff.Prompt || info.Folder != handoff.Folder {
		t.Fatal("handoff is not available after a continue", info, err)
	}
	if err := os.RemoveAll(session.Workspace); err != nil {
		t.Fatal(err)
	}
	fails("a missing workspace", request(first.ID, "builtin-codex"), "workspace is not available")
}

// The server puts the handoff prompt at the top of the draft only for the revision that
// the view shows, so a later edit or removal in another view wins. A draft that the prompt
// makes too long stays as it is.
func TestAddHandoffNeedsTheShownRevision(t *testing.T) {
	s, session := handoffFixture(t)
	save := func(text string) protocol.Composer {
		t.Helper()
		latest, err := s.composer(session.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		state, err := s.composer(session.ID, &protocol.Draft{Revision: latest.Draft.Revision, Text: text, Attachments: []int64{}})
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	older := save("First request")
	newer := save("Preserve the new request")
	recordRun(t, s, session.ID, map[string]any{"tool": "Fixture"}, "done\r\n", "stopped", true)
	prompt := s.handoff(session).Prompt
	// A view that shows an older revision changes nothing.
	state, err := s.addHandoff(session.ID, older.Draft.Revision)
	if err != nil || state.Draft.Revision != newer.Draft.Revision || state.Draft.Text != "Preserve the new request" {
		t.Fatalf("a stale view changed the draft: %+v, %v", state.Draft, err)
	}
	state, err = s.addHandoff(session.ID, newer.Draft.Revision)
	if err != nil || state.Draft.Text != prompt+"\n\nPreserve the new request" {
		t.Fatalf("the prompt is not at the top: %+v, %v", state.Draft, err)
	}
	// After a removal of the block, the server offers nothing until the next end.
	removed := save("Preserve the new request")
	if state, err = s.addHandoff(session.ID, removed.Draft.Revision); err != nil || state.Draft.Text != "Preserve the new request" {
		t.Fatalf("a removed block came back: %+v, %v", state.Draft, err)
	}
	long := save(strings.Repeat("x", maxDraft))
	recordRun(t, s, session.ID, map[string]any{"tool": "Fixture"}, "done\r\n", "stopped", true)
	if state, err = s.addHandoff(session.ID, long.Draft.Revision); err == nil || !strings.Contains(err.Error(), "does not fit") || state.Draft.Revision != long.Draft.Revision {
		t.Fatalf("a draft at the limit: revision %d, %v", state.Draft.Revision, err)
	}
}
