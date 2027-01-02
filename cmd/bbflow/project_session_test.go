package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
	"github.com/creack/pty"
)

func projectCLI(t *testing.T, dir, folder string) func(string, ...string) string {
	t.Helper()
	return func(wantErr string, args ...string) string {
		t.Helper()
		cmd := testCommand(append([]string{"--dir", dir}, args...)...)
		cmd.Dir = folder
		out, err := cmd.CombinedOutput()
		if (err != nil) != (wantErr != "") || !strings.Contains(string(out), wantErr) {
			t.Fatalf("%v: wanted error %q, got %s %v", args, wantErr, out, err)
		}
		return string(out)
	}
}

func TestProjectAndSessionCLI(t *testing.T) {
	t.Parallel()
	dir, folder := t.TempDir(), t.TempDir()
	startTestServer(t, dir)
	target := testTarget(t)
	command := projectCLI(t, dir, folder)
	cli := func(args ...string) string {
		t.Helper()
		return command("", args...)
	}
	if got := cli("project", "list", "--json"); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
	cli("project", "add", "Backend", ".")
	command("name already exists", "project", "add", "backend", t.TempDir())
	cli("project", "add", "Web", t.TempDir())
	command("name already exists", "project", "edit", "--name", "BACKEND", "Web")
	var p history.Project
	if got := cli("project", "show", "backend"); json.Unmarshal([]byte(got), &p) != nil || p.ID == "" || p.Name != "Backend" {
		t.Fatal(got)
	}
	if got := cli("project", "list"); !strings.Contains(got, "Backend\t"+p.Workspace+"\n") {
		t.Fatal(got)
	}
	cli("project", "edit", "--name", "API", "backend")
	command("does not exist", "project", "show", "backend")
	if got := cli("project", "show", "api"); !strings.Contains(got, string(p.ID)) {
		t.Fatal(got)
	}
	command("--yes", "project", "remove", "api")

	id := strings.TrimSpace(cli("session", "create", "--project", "API", "--tool", "Shell"))
	child := strings.TrimSpace(cli("session", "create", "--parent", id))
	show := func(id string) protocol.SessionDetail {
		t.Helper()
		var d protocol.SessionDetail
		if got := cli("session", "show", id); json.Unmarshal([]byte(got), &d) != nil || string(d.ID) != id {
			t.Fatal(got)
		}
		return d
	}
	cli("session", "rename", id, "New title")
	cli("session", "pin", id)
	if got := show(id); !got.Pinned || got.Title != "New title" {
		t.Fatal(got)
	}
	if got := cli("session", "list", "--project", "api"); !strings.Contains(got, id+"\tAPI\tdraft\tNew title") || !strings.Contains(got, child) {
		t.Fatal(got)
	}
	if got := cli("session", "list", "--project", "Web", "--json"); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
	cli("session", "unpin", id)
	cli("session", "rename", id, "")
	if got := show(id); got.Pinned || got.Title != "" {
		t.Fatal(got)
	}
	cli("session", "archive", child)
	if got := cli("session", "list", "--archived"); strings.Contains(got, id) || !strings.Contains(got, child) {
		t.Fatal(got)
	}
	cli("session", "restore", child)
	command("--yes", "session", "archive", id)
	cli("session", "archive", "--yes", id)
	if !show(child).Archived || cli("session", "list") != "" {
		t.Fatal("family still visible")
	}
	cli("session", "restore", id)
	if got := show(child); got.Archived || got.Status != protocol.StatusDraft {
		t.Fatal(got)
	}

	cli("session", "configure", "--message", "keep this message", id)
	command("editor already has", "session", "start", "--message", "other", id)
	if _, err := client.Call(target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: id, Latest: true, Draft: &pb.Draft{Text: "stale"}}); err == nil {
		t.Fatal("overwrote a newer message")
	}
	cli("session", "start", id)
	command("unarchived draft", "session", "start", id)
	waitFor(t, func() bool { detail, err := readSession(target, id); return err == nil && detail.Run != nil })
	if d := testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: id}); d.Draft.Text != "keep this message" {
		t.Fatal(d)
	}
	cli("session", "start", child)
	waitFor(t, func() bool { detail, err := readSession(target, child); return err == nil && detail.Run != nil })
	cli("session", "stop", "--family", "--yes", id)
	if show(id).Status != protocol.StatusEnded || show(child).Status != protocol.StatusEnded {
		t.Fatal("family did not stop")
	}

	live := strings.TrimSpace(cli("session", "start", "--project", "api"))
	view := resumeView(t, history.SessionID(live))
	waitFor(t, func() bool { return strings.Contains(view.text(), "BBFLOW_SHELL_PROMPT> ") })
	for _, flag := range []string{"--now", "--queue"} {
		command("running chat turn", "session", "send", flag, live, "wrong mode")
	}
	cli("session", "send", live, "printf 'cli-%s\\n' delivered")
	waitFor(t, func() bool { return strings.Contains(view.text(), "cli-delivered") })
	command("no saved message", "session", "send", "--send-draft", live)
	sent := testRPC(t, target, rpc.WorkspaceServiceClient.ComposerSent, &pb.ComposerSentRequest{Session: live})
	if len(sent.Messages) != 1 || !sent.Messages[0].Confirmed {
		t.Fatal(sent)
	}
	testInteractiveAttach(t, dir, live, view, false)
	testInteractiveAttach(t, dir, live, view, true)
	command("--yes", "session", "stop", live)
	fork := strings.TrimSpace(cli("session", "fork", "--draft", "--name", "Copy", live))
	if out, err := testCommand("--dir", dir, "session", "configure", "--handoff", fork).Output(); err != nil || strings.TrimSpace(string(out)) != fork {
		t.Fatal(string(out), err)
	}
	if d := testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: fork}); !strings.Contains(d.Draft.Text, live) {
		t.Fatal(d)
	}
	if got := show(fork); got.ForkSource != history.SessionID(live) || got.Title != "Copy" || got.Run != nil || got.ForkCutoff == 0 {
		t.Fatal(got)
	}
	cli("session", "start", fork)
	cli("session", "stop", "--yes", fork)
	first := show(live).Run.ID
	cli("session", "stop", "--yes", live)
	cli("session", "continue", live)
	waitFor(t, func() bool { d, e := readSession(target, live); return e == nil && d.Run != nil && d.Run.ID != first })
	cli("project", "remove", "--yes", "api")
	if _, err := os.Stat(folder); err != nil {
		t.Fatal(err)
	}
	if got := show(live); got.ProjectID != "" || got.Status == protocol.StatusEnded {
		t.Fatal(got)
	}
	cli("session", "stop", "--yes", live)
	if got := show(live); got.Status != protocol.StatusEnded {
		t.Fatal(got)
	}
	if got := cli("session", "list", "--json"); !json.Valid([]byte(got)) || !strings.Contains(got, id) {
		t.Fatal(got)
	}
}

func TestProjectSessionUsage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	for _, args := range [][]string{
		{"project", "add", "path"},
		{"project", "add", " ", "."},
		{"project", "edit", "one"},
		{"project", "edit", "--folder", "", "one"},
		{"project", "edit", "--name", " ", "one"},
		{"project", "edit", "--folder", "."},
		{"project", "list", "x"},
		{"session", "start"},
		{"session", "start", "--project", "web", "session"},
		{"session", "start", "--message", "hi", "--send-draft", "session"},
		{"session", "create"},
		{"session", "create", "--project", "one", "--parent", "two"},
		{"session", "configure", "--mode", "other", "id"},
		{"session", "send", "id"},
		{"session", "send", "--send-draft", "id", "text"},
		{"session", "send", "--now", "--queue", "id", "text"},
		{"session", "send", "--now", "--model", "other", "id", "text"},
		{"session", "send", "--queue", "--handoff", "id", "text"},
		{"session", "start", "--now", "--send-draft", "id"},
		{"session", "continue", "--input", "bad", "id"},
		{"session", "attach"},
		{"session", "show"},
		{"session", "pin", "x", "y"},
		{"session", "stop", "--unknown"},
		{"session", "rename", "id"},
		{"session", "delete", "id"},
	} {
		if err := run(append([]string{"--dir", dir}, args...)); err == nil || strings.Contains(err.Error(), dir) {
			t.Fatal(args, err)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func chatCLIFixture(t *testing.T) client.Target {
	t.Helper()
	dir := t.TempDir()
	startTestServer(t, dir)
	t.Setenv("BBFLOW_DIR", dir)
	target := testTarget(t)
	program := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(program, []byte(`#!/bin/sh
IFS= read -r message || exit 1
echo '{"type":"system","subtype":"init","session_id":"c-1"}'
while [ -e "$BBFLOW_DIR/hold" ]; do sleep 0.05; done
echo '{"type":"result","is_error":false,"result":"Fixture reply","session_id":"c-1"}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := changeSettings(target, func(s *history.Settings) error {
		tool := &s.Tools[findTool(s.Tools, "Claude Code")]
		tool.Enabled, tool.Path = true, program
		tool.Profiles = []history.Profile{{ID: "deep", Name: "Deep work", Model: "opus", Effort: "high"}}
		s.DefaultTool = tool.ID
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Name: "Repo", Workspace: t.TempDir()})
	return target
}

func TestSessionStartChatCLI(t *testing.T) {
	target := chatCLIFixture(t)
	path := filepath.Join(t.TempDir(), "test file.txt")
	if err := os.WriteFile(path, []byte("chat fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := testCommand("session", "create", "--project", "repo", "--mode", "chat", "--tool", "Claude Code", "--message", "-", "--attach", path)
	cmd.Stdin = strings.NewReader("First")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(string(out), err)
	}
	d := strings.TrimSpace(string(out))
	if out, err := testCommand("settings", "get", "default-mode").CombinedOutput(); err != nil || string(out) != "terminal\n" {
		t.Fatalf("chat draft changed the default: %s %v", out, err)
	}
	if out, err := testCommand("session", "configure", "--profile", "Deep work", "--model", "sonnet", d).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	detail, err := readSession(target, d)
	if err != nil || detail.Preparation.Model != "sonnet" || detail.Preparation.Effort != "high" || !detail.Preparation.Chat {
		t.Fatal(detail, err)
	}
	state := testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: d})
	if state.Draft.Text != "First" || len(state.Attachments) != 1 || state.Attachments[0].Name != "test file.txt" {
		t.Fatal(state)
	}
	if out, err := testCommand("session", "start", d).CombinedOutput(); err == nil || !strings.Contains(string(out), "needs a first message") {
		t.Fatal(string(out), err)
	}
	for _, args := range [][]string{{"--send-draft", d}, {"--project", "repo", "--mode", "chat", "--message", "Second"}} {
		out, err := testCommand(append([]string{"session", "start"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
		id := strings.TrimSpace(string(out))
		waitFor(t, func() bool {
			detail, err := readSession(target, id)
			return err == nil && detail.Status == protocol.StatusEnded
		})
		turns := testRPC(t, target, rpc.WorkspaceServiceClient.ChatTurns, &pb.ChatTurnsRequest{Session: id})
		if len(turns.Turns) != 1 || turns.Turns[0].GetReply() != "Fixture reply" {
			t.Fatal(turns)
		}
		if out, err := testCommand("session", "send", id, "Another turn").CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
		waitFor(t, func() bool {
			page := testRPC(t, target, rpc.WorkspaceServiceClient.ChatTurns, &pb.ChatTurnsRequest{Session: id})
			return len(page.Turns) == 2 && page.Turns[1].GetReply() == "Fixture reply"
		})
	}
}

func TestSessionSendWithoutSteering(t *testing.T) {
	t.Parallel()
	dir, folder := t.TempDir(), t.TempDir()
	startTestServer(t, dir)
	target := testTarget(t)
	command := projectCLI(t, dir, folder)
	program := filepath.Join(folder, "pi")
	if err := os.WriteFile(program, []byte(`#!/bin/sh
case "$*" in
  *" -- First") while [ -e "$BBFLOW_DIR/hold" ]; do sleep 0.05; done ;;
  *" --session pi-1 -- Next") ;;
  *) exit 1 ;;
esac
echo '{"type":"session","id":"pi-1"}'
echo '{"type":"agent_end","messages":[]}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := changeSettings(target, func(s *history.Settings) error {
		tool := &s.Tools[findTool(s.Tools, "Pi")]
		tool.Enabled, tool.Path = true, program
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	hold := filepath.Join(dir, "hold")
	if err := os.WriteFile(hold, []byte("attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	command("", "project", "add", "Repo", ".")
	id := strings.TrimSpace(command("", "session", "start", "--project", "Repo", "--mode", "chat", "--tool", "Pi", "--message", "First"))
	if show := command("", "session", "show", id); strings.Contains(show, `"canSteer"`) {
		t.Fatal(show)
	}
	// Check the recording too. An upload can leave a file outside the draft.
	events := "SELECT seq,kind FROM event_log WHERE session_id='" + id + "' AND kind IN ('draft','attachment') ORDER BY seq"
	before := command("", "query", events)
	command("--now requires", "session", "send", "--now", id, "Update")
	command("--now requires", "session", "send", "--now", "--attach", hold, id)
	if got := command("--queue", "session", "send", id, "Update"); strings.Contains(got, "--now") {
		t.Fatal(got)
	}
	if after := command("", "query", events); after != before {
		t.Fatalf("rejected sends changed the draft or attachments: %s -> %s", before, after)
	}
	command("", "session", "send", "--queue", id, "Next")
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		page := testRPC(t, target, rpc.WorkspaceServiceClient.ChatTurns, &pb.ChatTurnsRequest{Session: id})
		return len(page.Turns) == 2 && page.Turns[1].Result && page.Turns[1].Message.GetText() == "Next"
	})
}

func TestSessionListAllPages(t *testing.T) {
	t.Parallel()
	dir, folder := t.TempDir(), t.TempDir()
	store := archive(t, dir)
	project, err := store.CreateProject("Pages", folder)
	if err != nil {
		t.Fatal(err)
	}
	for range history.MaxSessionLimit + 1 {
		if _, err := store.CreateSession("name", folder, project.ID); err != nil {
			t.Fatal(err)
		}
	}
	store.Close()
	startTestServer(t, dir)
	out, err := testCommand("--dir", dir, "session", "list", "--project", "Pages", "--json").CombinedOutput()
	var rows []protocol.SessionInfo
	if err != nil || json.Unmarshal(out, &rows) != nil || len(rows) != history.MaxSessionLimit+1 {
		t.Fatalf("got %d sessions: %v", len(rows), err)
	}
}

func testInteractiveAttach(t *testing.T, dir, id string, other *sessionView, fit bool) {
	t.Helper()
	args := []string{"--dir", dir, "session", "attach"}
	if fit {
		args = append(args, "--fit")
	}
	cmd := testCommand(append(args, id)...)
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 90, Rows: 26})
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	ready := make(chan string, 1)
	go func() {
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := tty.Read(buf)
			b.Write(buf[:n])
			if err != nil || strings.Contains(b.String(), "BBFLOW_SHELL_PROMPT>") {
				ready <- b.String()
				return
			}
		}
	}()
	select {
	case text := <-ready:
		if !strings.Contains(text, "BBFLOW_SHELL_PROMPT>") || strings.Contains(text, "\x1b[3J") {
			t.Fatalf("%q", text)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("no terminal frame")
	}
	want := "SIZE-26x90"
	if !fit {
		// A larger window must leave the shared terminal at its original size.
		if err := pty.Setsize(tty, &pty.Winsize{Cols: 110, Rows: 35}); err != nil {
			t.Fatal(err)
		}
		want = "SIZE-24x80"
	}
	if _, err = tty.WriteString("echo SIZE-$(stty size | tr ' ' x)\r"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(other.text(), want) })
	if _, err = tty.WriteString("\x1d"); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(8*time.Second, func() { cmd.Process.Kill() })
	defer timer.Stop()
	if err = cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestSessionLaunchOptionsCLI(t *testing.T) {
	dir, repo := t.TempDir(), t.TempDir()
	for _, args := range [][]string{{"init", "-b", "main"}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	startTestServer(t, dir)
	t.Setenv("BBFLOW_DIR", dir)
	target := testTarget(t)
	testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Name: "Example", Workspace: repo})
	testRPC(t, target, rpc.WorkspaceServiceClient.PluginAdd, &pb.PluginAddRequest{Enable: true, Plugin: json.RawMessage(`{"apiVersion":3,"id":"test/fixture","name":"Fixture","program":"printf","terminal":{"inputs":{"ticket":{"args":["{value}"]}},"args":["issue_%s"]},"inputs":[{"id":"ticket","label":"Ticket"}]}`)})
	out, err := testCommand("session", "start", "--project", "Example", "--tool", "Fixture", "--input", "ticket=123", "--base", "HEAD", "--branch", "feature").CombinedOutput()
	if err != nil {
		t.Fatal(string(out), err)
	}
	id := strings.TrimSpace(string(out))
	view := resumeView(t, history.SessionID(id))
	waitFor(t, func() bool { return strings.Contains(view.text(), "issue_123") })
	detail, err := readSession(target, id)
	if err != nil || detail.Worktree == nil || detail.Worktree.Branch != "feature" || detail.Preparation.Inputs["ticket"] != "123" {
		t.Fatal(detail, err)
	}
	stopTestSession(t, detail.ID)
}

func TestProjectEditCLI(t *testing.T) {
	t.Parallel()
	dir, root := t.TempDir(), t.TempDir()
	startTestServer(t, dir)
	command := projectCLI(t, dir, root)
	cli := func(args ...string) string {
		t.Helper()
		return strings.TrimSpace(command("", args...))
	}
	project := func(name string) history.Project {
		t.Helper()
		var p history.Project
		if err := json.Unmarshal([]byte(cli("project", "show", name)), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	session := func(id string) protocol.SessionDetail {
		t.Helper()
		d, err := readSession(testTarget(t), id)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, folder := range []string{"old", "new folder", "other"} {
		if err := os.Mkdir(filepath.Join(root, folder), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cli("project", "add", "API", "old")
	cli("project", "add", "Web", "other")
	before := project("API")
	draft := cli("session", "create", "--project", "api")
	live := cli("session", "start", "--project", "api", "--tool", "Shell")
	waitFor(t, func() bool { return session(live).Run != nil })
	run := session(live).Run.ID

	command("missing-folder", "project", "edit", "--folder", "missing-folder", "--name", "Service", "api")
	command("already belongs", "project", "edit", "--folder", "other", "--name", "Service", "api")
	command("name already exists", "project", "edit", "--folder", "new folder", "--name", "WEB", "api")
	if got := project("api"); got != before {
		t.Fatalf("failed edit changed the project: %+v", got)
	}
	cli("project", "edit", "--folder", "new folder", "api")
	after := project("api")
	if after.ID != before.ID || after.Name != before.Name || after.Workspace != filepath.Join(filepath.Dir(before.Workspace), "new folder") {
		t.Fatal(after)
	}
	if d := session(draft); d.Workspace != before.Workspace || d.ProjectID != before.ID {
		t.Fatal(d)
	}
	if d := session(live); d.Workspace != before.Workspace || d.Run == nil || d.Run.ID != run || d.Run.Status.Ended() {
		t.Fatal(d)
	}
	if d := session(cli("session", "create", "--project", "API")); d.Workspace != after.Workspace {
		t.Fatal(d)
	}
	cli("session", "stop", "--yes", live)

	if err := os.Rename(filepath.Join(root, "new folder"), filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	cli("project", "edit", "--name", "Service", "api")
	if got := project("service"); got.Workspace != after.Workspace || got.ID != before.ID {
		t.Fatal(got)
	}
	cli("project", "edit", "--name", "Backend", "--folder", filepath.Join(root, "moved"), "Service")
	if got := project("backend"); got.ID != before.ID || got.Workspace != filepath.Join(filepath.Dir(before.Workspace), "moved") {
		t.Fatal(got)
	}
}
