package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
	"bbflow/internal/testview"
	"github.com/creack/pty"
	"golang.org/x/term"
)

func fixtureAgent() {
	switch os.Args[2] {
	case "echo":
		term.MakeRaw(0)
		fmt.Printf("ARGS=%q\nCWD=%s\nREADY\n", os.Args[3:], mustCWD())
		size, _ := strconv.Atoi(os.Args[3])
		data := make([]byte, size)
		if _, err := io.ReadFull(os.Stdin, data); err != nil {
			os.Exit(9)
		}
		window, _ := pty.GetsizeFull(os.Stdin)
		fmt.Printf("SIZE=%dx%d\nBYTES=%x\n\x1b[32mrecorded café\x1b[0m\n", window.Rows, window.Cols, data)
		os.Exit(7)
	case "interrupt":
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, os.Interrupt)
		fmt.Println("READY")
		<-signals
		fmt.Println("INTERRUPTED")
		os.Exit(130)
	case "stream":
		term.MakeRaw(0)
		// Raw output needs CRLF. LF alone moves output right on each tick. This can split
		// marker words across rows during slower runs with the race detector.
		fmt.Print("READY\r\n")
		done := make(chan struct{})
		go func() {
			ticker := time.NewTicker(100 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ticker.C:
					fmt.Print("TICK\r\n")
				case <-done:
					return
				}
			}
		}()
		var b [1]byte
		for {
			if _, err := io.ReadFull(os.Stdin, b[:]); err != nil {
				os.Exit(9)
			}
			if b[0] == 'q' {
				close(done)
				fmt.Print("FINISHED\r\n")
				os.Exit(19)
			}
			fmt.Printf("INPUT=%x\r\n", b[0])
		}
	case "wait":
		signal.Ignore(syscall.SIGHUP, syscall.SIGTERM)
		fmt.Printf("JOB_PID=%d\nREADY\n", os.Getpid())
		for {
			time.Sleep(time.Second)
		}
	case "activity":
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGWINCH)
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		fmt.Println("READY")
		emitted := false
		for {
			select {
			case <-signals:
				size, _ := pty.GetsizeFull(os.Stdin)
				fmt.Printf("RESIZED=%dx%d\n", size.Rows, size.Cols)
			case <-ticker.C:
				if _, err := os.Stat(os.Args[3]); err == nil && !emitted {
					fmt.Println("BACKGROUND_ACTIVITY")
					emitted = true
				}
			}
		}
	case "waiting":
		// An agent CLI that waits for input. It turns focus reports on. Ten times each
		// second, it writes a frame that changes nothing on the screen, as Codex 0.172.0
		// does about every 15 seconds.
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		fmt.Print("\x1b[?1004hREADY\r\n")
		emitted := false
		for range ticker.C {
			fmt.Print("\x1b[?2026h\x1b[0m\x1b[?25h\x1b[?2026l")
			if _, err := os.Stat(os.Args[3]); err == nil && !emitted {
				fmt.Print("BACKGROUND_ACTIVITY\r\n")
				emitted = true
			}
		}
	case "notice":
		// An agent CLI that waits for input. On the trigger, it shows a notice in its
		// footer and erases it 200 milliseconds later, as Claude Code 2.1.332 does with
		// "Checking for updates…" every 30 minutes.
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		fmt.Print("READY\r\n> ")
		emitted := false
		for range ticker.C {
			if _, err := os.Stat(os.Args[3]); err == nil && !emitted {
				fmt.Print("\x1b7\x1b[24;50HChecking for updates…\x1b8")
				time.Sleep(200 * time.Millisecond)
				fmt.Print("\x1b7\x1b[24;50H\x1b[K\x1b8")
				emitted = true
			}
		}
	case "scope":
		fmt.Println("READY")
		cmd := exec.Command(os.Args[0], "query", "SELECT session_id FROM events WHERE session_id='"+os.Getenv("BBFLOW_SESSION")+"'")
		output, err := cmd.CombinedOutput()
		if err != nil {
			fmt.Print(string(output))
			os.Exit(8)
		}
		var events history.QueryResult
		if json.Unmarshal(output, &events) != nil || len(events.Rows) == 0 {
			os.Exit(9)
		}
		for _, row := range events.Rows {
			if row[0] != os.Getenv("BBFLOW_SESSION") {
				os.Exit(10)
			}
		}
		fmt.Println("SCOPED_HISTORY_OK")
	}
}

func mustCWD() string { cwd, _ := os.Getwd(); return cwd }

// A synthetic browser view tests the public session protocol without a terminal client.
// Only the server owns a PTY.
type sessionView struct {
	conn        *testview.View
	done        chan testview.Event
	mu          sync.Mutex
	output      bytes.Buffer
	statuses    []string // The session statuses that the server sent, in order.
	startups    []string // The states of the startup steps that the server sent, in order.
	shell       string   // The side terminal shell of the session message.
	launchInput []byte
}

func openSessionView(t *testing.T, request *pb.Control) *sessionView {
	t.Helper()
	conn, err := connectView(testTarget(t), request)
	if err != nil {
		t.Fatal(err)
	}
	c := &sessionView{conn: conn, done: make(chan testview.Event, 1)}
	t.Cleanup(func() { c.Close() })
	go func() {
		for {
			m, err := conn.Receive()
			if err != nil {
				c.done <- testview.Event{Type: "error", Error: err.Error()}
				return
			}
			if m.Type == "frame" {
				c.mu.Lock()
				c.output.Write(m.Data)
				c.mu.Unlock()
				if err := conn.Send(testview.Ack(m.Revision)); err != nil {
					c.done <- testview.Event{Type: "error", Error: err.Error()}
					return
				}
			}
			switch m.Type {
			case "session":
				c.mu.Lock()
				c.shell = m.Shell
				c.mu.Unlock()
			case "status":
				c.mu.Lock()
				c.statuses = append(c.statuses, m.Status)
				c.mu.Unlock()
			case "startup":
				c.mu.Lock()
				c.startups = append(c.startups, m.Status+": "+m.Notice)
				c.mu.Unlock()
			case "exit", "history-end", "error":
				c.done <- m
				return
			}
		}
	}()
	return c
}

func newShell(t *testing.T, workspace, title string) *sessionView {
	t.Helper()
	c := openSessionView(t, shellStartRequest(t, workspace, title, protocol.Size{Rows: 24, Cols: 80}))
	waitFor(t, func() bool { return strings.Contains(c.text(), "BBFLOW_SHELL_PROMPT> ") })
	return c
}

func resumeView(t *testing.T, id history.SessionID) *sessionView {
	t.Helper()
	return openSessionView(t, &pb.Control{Body: &pb.Control_SessionResume{SessionResume: &pb.Resume{Session: string(id), Size: protocol.WireSize(protocol.Size{Rows: 24, Cols: 80})}}})
}

// Type a fixture command into an ordinary interactive shell, just as in the UI.
func launchAgent(t *testing.T, workspace string, args ...string) *sessionView {
	t.Helper()
	c := newShell(t, workspace, "")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c.launchInput = fixtureInput(executable, args...)
	if _, err = c.Write(c.launchInput); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c *sessionView) Write(data []byte) (int, error) {
	err := c.conn.Send(testview.Input(&pb.Keystrokes{Data: data}))
	if err != nil {
		return 0, err
	}
	return len(data), nil
}
func (c *sessionView) Close() error { return c.conn.Close() }
func (c *sessionView) text() string { c.mu.Lock(); defer c.mu.Unlock(); return c.output.String() }
func (c *sessionView) startup() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.startups, "\n")
}
func (c *sessionView) status() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return strings.Join(c.statuses, ",")
}

func fixtureInput(executable string, args ...string) []byte {
	command := []string{executable, "--fixture-agent"}
	command = append(command, args...)
	for i, arg := range command {
		command[i] = "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
	}
	return []byte("exec " + strings.Join(command, " ") + "\r")
}

func waitFor(t *testing.T, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		if check() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out")
}

// wait checks the exit code of the terminal. It returns the exit message.
func (c *sessionView) wait(t *testing.T, expected int) testview.Event {
	t.Helper()
	select {
	case m := <-c.done:
		if m.Error != "" || m.Code != expected {
			t.Fatalf("session end = %+v, expected %d: %s", m, expected, c.text())
		}
		return m
	case <-time.After(8 * time.Second):
		t.Fatalf("session did not end: %s", c.text())
	}
	return testview.Event{}
}

func archive(t *testing.T, dataDir string) *history.Store {
	t.Helper()
	store, err := history.Open(filepath.Join(dataDir, "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestShellRunsCommandWithArgumentsBytesAndResize(t *testing.T) {
	t.Parallel()
	workspace, dataDir := t.TempDir(), t.TempDir()
	startTestServer(t, dataDir)
	input := []byte("hello\r\x03\x1b[A\x1b[200~two\nlines café\x1b[201~")
	args := []string{"echo", strconv.Itoa(len(input)), "--model", "argument with spaces"}
	c := launchAgent(t, workspace, args...)
	waitFor(t, func() bool { return strings.Contains(c.text(), "READY") })
	store := archive(t, dataDir)
	listed, err := store.ListSessions(history.SessionFilter{Limit: 100})
	sessions := listed.Sessions
	if err != nil || len(sessions) != 1 {
		t.Fatal(sessions, err)
	}
	session := sessions[0]
	if err = c.conn.Send(testview.Resize(protocol.Size{Rows: 40, Cols: 120})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		events, _ := recordedEvents(t, store, session.ID)
		for _, e := range events {
			if e.Kind == "resize" {
				return true
			}
		}
		return false
	})
	if _, err = c.Write(input); err != nil {
		t.Fatal(err)
	}
	c.wait(t, 7)
	events, err := recordedEvents(t, store, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	var inputs, outputs []byte
	for _, e := range events {
		switch e.Kind {
		case "input":
			inputs = append(inputs, e.Data...)
		case "output":
			outputs = append(outputs, e.Data...)
		case "start":
			var metadata struct{ Command []string }
			if json.Unmarshal(e.Data, &metadata) != nil || !reflect.DeepEqual(metadata.Command, []string{"/bin/sh", "-i"}) {
				t.Fatalf("did not launch interactive shell: %s", e.Data)
			}
		default:
		}
	}
	if !bytes.Equal(inputs, append(c.launchInput, input...)) {
		t.Fatalf("recorded input = %x, expected %x", inputs, input)
	}
	canonical, _ := agent.Canonical(workspace)
	for _, expected := range []string{fmt.Sprintf("ARGS=%q", args[1:]), fmt.Sprintf("BYTES=%x", input), "SIZE=40x120", "CWD=" + canonical, "\x1b[32mrecorded café\x1b[0m"} {
		if !bytes.Contains(outputs, []byte(expected)) {
			t.Fatalf("missing %q: %s", expected, outputs)
		}
	}
	matches, err := store.Query(context.Background(), "SELECT seq FROM "+recording(session.ID)+" WHERE text LIKE '%recorded café%'")
	if err != nil || len(matches.Rows) == 0 {
		t.Fatal("recorded output is not searchable", err)
	}
	latest, _ := store.LatestRun(session.ID)
	if latest.Status != "exited" || latest.Detail != "exit status 7" {
		t.Fatalf("wrong final state: %+v", latest)
	}
}

func TestSessionCtrlCReachesChild(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	startTestServer(t, dataDir)
	c := launchAgent(t, t.TempDir(), "interrupt")
	waitFor(t, func() bool { return strings.Contains(c.text(), "READY") })
	c.Write([]byte{3})
	c.wait(t, 130)
	waitFor(t, func() bool { return strings.Contains(c.text(), "INTERRUPTED") })
}

func TestViewClosureKeepsProcessAndHistory(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	startTestServer(t, dataDir)
	c := launchAgent(t, t.TempDir(), "wait")
	waitFor(t, func() bool { return strings.Contains(c.text(), "READY") })
	store := archive(t, dataDir)
	listed, _ := store.ListSessions(history.SessionFilter{Limit: 100})
	sessions := listed.Sessions
	pid := sessions[0].Run.PID
	c.Close()
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("child died with view: %v", err)
	}
	latest, _ := store.LatestRun(sessions[0].ID)
	if latest.Status != "running" {
		t.Fatalf("wrong detached state: %+v", latest)
	}
	stopTestSession(t, sessions[0].ID)
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("explicit stop left child: %v", err)
	}
	matches, err := store.Query(context.Background(), "SELECT seq FROM "+recording(sessions[0].ID)+" WHERE text LIKE '%READY%'")
	if err != nil || len(matches.Rows) == 0 {
		t.Fatal("history lost after view closure", err)
	}
}

func TestShellAgentCanReadCurrentHistory(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("BBFLOW_SESSION", "wrong-inherited-session")
	startTestServer(t, dataDir)
	c := launchAgent(t, t.TempDir(), "scope")
	c.wait(t, 0)
	if !strings.Contains(c.text(), "SCOPED_HISTORY_OK") {
		t.Fatal(c.text())
	}
}

func TestMissingShellKeepsProjectDraft(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("SHELL", "bbflow-nonexistent-fixture")
	startTestServer(t, directory)
	c := openSessionView(t, shellStartRequest(t, t.TempDir(), "", protocol.Size{Rows: 24, Cols: 80}))
	select {
	case m := <-c.done:
		if m.Type != "error" || !strings.Contains(m.Error, "bbflow-nonexistent-fixture") {
			t.Fatal(m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing shell was not rejected")
	}
	if sessions := sessionInfos(t, 10); len(sessions) != 1 || sessions[0].Status != "draft" {
		t.Fatal("failed lookup did not retain draft", sessions)
	}
}

func TestConcurrentShellsShareSameAndOverlappingWorkspaces(t *testing.T) {
	t.Parallel()
	dataDir, root := t.TempDir(), t.TempDir()
	workspace := filepath.Join(root, "workspace")
	child := filepath.Join(workspace, "child")
	alias := filepath.Join(root, "alias")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(workspace, alias); err != nil {
		t.Fatal(err)
	}
	startTestServer(t, dataDir)
	paths := []string{workspace, workspace, alias, root, child}
	clients := make([]*sessionView, 0, len(paths))
	for i, path := range paths {
		c := newShell(t, path, fmt.Sprintf("shell-%d", i))
		fmt.Fprintf(c, "printf 'SHELL_READY_%%s\\n' '%d'\r", i)
		waitFor(t, func() bool { return strings.Contains(c.text(), fmt.Sprintf("SHELL_READY_%d", i)) })
		clients = append(clients, c)
		if i == 0 {
			c.Close()
		}
	}
	store := archive(t, dataDir)
	listed, err := store.ListSessions(history.SessionFilter{Limit: 100})
	sessions := listed.Sessions
	if err != nil || len(sessions) != len(paths) {
		t.Fatal(sessions, err)
	}
	pids := map[int]bool{}
	ids, runs := map[string]history.SessionID{}, map[string]history.RunID{}
	for _, s := range sessions {
		if s.Run == nil || s.Run.Status != "running" || pids[s.Run.PID] {
			t.Fatal("sessions did not run independently", s)
		}
		pids[s.Run.PID] = true
		ids[s.Title], runs[s.Title] = s.ID, s.Run.ID
	}
	// A view that did not stop the terminal gets the recorded reason for its end and the
	// run that the reason is about.
	stopTestSession(t, ids["shell-1"])
	if exit := clients[1].wait(t, 129); exit.Status != "stopped" || exit.Run != runs["shell-1"] {
		t.Fatalf("a stopped terminal ended with %+v", exit)
	}
	clients[2].Write([]byte("exit 3\r"))
	if exit := clients[2].wait(t, 3); exit.Status != "exited" || exit.Run != runs["shell-2"] {
		t.Fatalf("an exited terminal ended with %+v", exit)
	}
	for _, title := range []string{"shell-0", "shell-3", "shell-4"} {
		run, err := store.LatestRun(ids[title])
		if err != nil || run.Status != "running" {
			t.Fatal("stopping another session affected shared workspace", run, err)
		}
		if err := syscall.Kill(run.PID, 0); err != nil {
			t.Fatal("another shell died", err)
		}
	}
	for i := range paths {
		output := recordedOutput(t, store, ids[fmt.Sprintf("shell-%d", i)])
		if !strings.Contains(output, fmt.Sprintf("SHELL_READY_%d", i)) {
			t.Fatal("lost session history", output)
		}
	}
}

func TestInterruptedHistoryDoesNotBlockNewSessionsOrReplayInput(t *testing.T) {
	t.Parallel()
	dataDir, workspace := t.TempDir(), t.TempDir()
	canonical, _ := agent.Canonical(workspace)
	store := archive(t, dataDir)
	session, err := store.CreateSession("Synthetic interrupted run", canonical, "")
	if err != nil {
		t.Fatal(err)
	}
	previous, err := store.NewRun(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Append(session.ID, previous.ID, "input", []byte("never replay me"), ""); err != nil {
		t.Fatal(err)
	}
	startTestServer(t, dataDir)
	before, err := store.LatestRun(session.ID)
	if err != nil || before.Status != "interrupted" {
		t.Fatal(before, err)
	}
	// Stopping a historical run changes neither its recorded state nor any process.
	stopTestSession(t, session.ID)
	after, err := store.LatestRun(session.ID)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatal(after, err)
	}
	c := launchAgent(t, workspace, "scope")
	c.wait(t, 0)
	listed, err := store.ListSessions(history.SessionFilter{Limit: 100})
	sessions := listed.Sessions
	if err != nil || len(sessions) != 2 {
		t.Fatal("wrong session count", sessions, err)
	}
	for _, s := range sessions {
		events, err := recordedEvents(t, store, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		if s.ID == session.ID {
			if len(events) != 2 || events[0].Kind != "input" || string(events[0].Data) != "never replay me" || events[1].Kind != "notice" {
				t.Fatal("interrupted evidence changed", events)
			}
			continue
		}
		for _, e := range events {
			if e.Kind == "input" && bytes.Contains(e.Data, []byte("never replay me")) {
				t.Fatal("old input was replayed")
			}
		}
	}
}

// sessionGroups returns the key of each session list group: each project and Standalone.
func sessionGroups(t *testing.T, target client.Target) []string {
	t.Helper()
	output, err := client.Call(target, rpc.WorkspaceServiceClient.ProjectList, &pb.ProjectListRequest{})
	projects := projectRows(output)
	if err != nil {
		t.Fatalf("projects: %s: %v", output, err)
	}
	groups := []string{history.PinnedGroup, ""}
	for _, project := range projects {
		groups = append(groups, string(project.ID))
	}
	return groups
}

// sessionInfos lists the most recent sessions of all groups. A reply holds at most
// history.MaxSessionLimit sessions, so limit is smaller for many groups.
func sessionInfos(t *testing.T, limit int) []protocol.SessionInfo {
	t.Helper()
	target := testTarget(t)
	groups := sessionGroups(t, target)
	limit = min(limit, history.MaxSessionLimit/len(groups))
	output, err := client.Call(target, rpc.WorkspaceServiceClient.SessionList, &pb.SessionListRequest{Limit: int32(limit), Groups: groups})
	if err != nil {
		t.Fatalf("list: %s: %v", output, err)
	}
	page := bridge.FromSessionPage(output)
	return page.Sessions
}

func stopTestSession(t *testing.T, id history.SessionID) {
	t.Helper()
	if output, err := client.Call(testTarget(t), rpc.WorkspaceServiceClient.SessionStop, &pb.SessionStopRequest{Session: string(id)}); err != nil {
		t.Fatalf("stop: %s: %v", output, err)
	}
}

func TestViewReconnectKeepsProcessAndBackgroundRecording(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	startTestServer(t, dataDir)
	first := launchAgent(t, t.TempDir(), "stream")
	waitFor(t, func() bool { return strings.Contains(first.text(), "READY") })
	store := archive(t, dataDir)
	listed, _ := store.ListSessions(history.SessionFilter{Limit: 100})
	sessions := listed.Sessions
	id, pid := sessions[0].ID, sessions[0].Run.PID
	first.Close()
	waitFor(t, func() bool { return sessionInfos(t, 10)[0].Viewers == 0 })
	count := strings.Count(recordedOutput(t, store, id), "TICK")
	waitFor(t, func() bool { return strings.Count(recordedOutput(t, store, id), "TICK") > count+1 })
	second := resumeView(t, id)
	waitFor(t, func() bool {
		return strings.Contains(second.text(), "READY") && strings.Contains(second.text(), "TICK")
	})
	latest, _ := store.LatestRun(id)
	if latest.PID != pid || latest.Status != "running" {
		t.Fatalf("reconnect replaced process: %+v", latest)
	}
	second.Write([]byte("q"))
	second.wait(t, 19)
	if !strings.Contains(second.text(), "FINISHED") {
		t.Fatal(second.text())
	}
	events, _ := recordedEvents(t, store, id)
	var input []byte
	starts := 0
	for _, e := range events {
		if e.Kind == "input" {
			input = append(input, e.Data...)
		}
		if e.Kind == "start" {
			starts++
		}
	}
	if !bytes.Equal(input, append(first.launchInput, 'q')) || starts != 1 {
		t.Fatalf("replayed input or run: %x, starts=%d", input, starts)
	}
	// The server compacts the ended terminal. Its saved screen stays readable.
	waitFor(t, func() bool {
		result, err := store.Query(context.Background(), "SELECT blocks FROM runs WHERE session_id='"+string(id)+"'")
		return err == nil && len(result.Rows) == 1 && result.Rows[0][0] == int64(history.BlockFormat)
	})
	ended := resumeView(t, id)
	ended.wait(t, 0)
	if !strings.Contains(ended.text(), "FINISHED") {
		t.Fatal(ended.text())
	}
	after, _ := recordedEvents(t, store, id)
	if !reflect.DeepEqual(events, after) {
		t.Fatal("ended view changed history")
	}
	listed, _ = store.ListSessions(history.SessionFilter{Limit: 100})
	sessions = listed.Sessions
	if len(sessions) != 1 || sessions[0].Run.PID != pid {
		t.Fatal("ended view created a run", sessions)
	}
	stopTestSession(t, id) // Repeated stop is safe after normal exit.
}

// A session terminal keeps its size. A new view and input from any view do not resize
// the PTY. A resize from any view does.
func TestOnlyAResizeMovesPTYSize(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	startTestServer(t, dataDir)
	first := launchAgent(t, t.TempDir(), "activity", filepath.Join(t.TempDir(), "unused"))
	waitFor(t, func() bool { return strings.Contains(first.text(), "READY") })
	store := archive(t, dataDir)
	id := sessionInfos(t, 1)[0].ID
	second := openSessionView(t, &pb.Control{Body: &pb.Control_SessionResume{SessionResume: &pb.Resume{Session: string(id), Size: protocol.WireSize(protocol.Size{Rows: 30, Cols: 100})}}})
	waitFor(t, func() bool { return strings.Contains(second.text(), "READY") })
	// input waits until the archive has the input of both views, in the order sent.
	input := func(want []byte) {
		t.Helper()
		waitFor(t, func() bool {
			events, err := recordedEvents(t, store, id)
			if err != nil {
				t.Fatal(err)
			}
			var input []byte
			for _, event := range events {
				if event.Kind == "input" {
					input = append(input, event.Data...)
				}
			}
			return bytes.Equal(input, want)
		})
	}
	if _, err := second.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	input(append(first.launchInput, 'x'))
	if _, err := first.Write([]byte("y")); err != nil {
		t.Fatal(err)
	}
	input(append(first.launchInput, 'x', 'y'))
	// Allow any accidental SIGWINCH output.
	time.Sleep(250 * time.Millisecond)
	if output := recordedOutput(t, store, id); strings.Contains(output, "RESIZED=") {
		t.Fatalf("a new view or input resized the PTY: %q", output)
	}
	if err := second.conn.Send(testview.Resize(protocol.Size{Rows: 30, Cols: 100})); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(recordedOutput(t, store, id), "RESIZED=30x100") })
	stopTestSession(t, id)
}

func TestDefaultShellAndStopForegroundJob(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("SHELL", "")
	startTestServer(t, dataDir)
	c := newShell(t, t.TempDir(), "")
	exe, _ := os.Executable()
	// The temporary test executable path contains no single quotes.
	fmt.Fprintf(c, "'%s' --fixture-agent wait\r", exe)
	waitFor(t, func() bool { return strings.Contains(c.text(), "READY") })
	var jobPID int
	for _, line := range strings.Split(c.text(), "\n") {
		if index := strings.Index(line, "JOB_PID="); index >= 0 {
			fmt.Sscanf(line[index:], "JOB_PID=%d", &jobPID)
		}
	}
	if jobPID == 0 {
		t.Fatal("missing foreground job PID", c.text())
	}
	sessions := sessionInfos(t, 10)
	stopTestSession(t, sessions[0].ID)
	c.wait(t, 129)
	waitFor(t, func() bool { return errors.Is(syscall.Kill(jobPID, 0), syscall.ESRCH) })
	store := archive(t, dataDir)
	run, _ := store.LatestRun(sessions[0].ID)
	if run.Status != "stopped" {
		t.Fatalf("shell job was not stopped: %+v", run)
	}
}

func TestRecentSessionList(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	startTestServer(t, dataDir)
	store := archive(t, dataDir)
	var created []history.Session
	for i := 0; i < 12; i++ {
		session, err := store.CreateSession(fmt.Sprintf("session %d", i), t.TempDir(), "")
		if err != nil {
			t.Fatal(err)
		}
		run, _ := store.NewRun(session.ID)
		run.Status = "exited"
		store.SaveRun(run)
		store.Append(session.ID, run.ID, "output", []byte("OLD"), "OLD")
		created = append(created, session)
	}
	// Output does not move a session. An input does.
	first, oldest := created[0], created[1]
	firstRun, _ := store.LatestRun(first.ID)
	if _, err := store.Append(first.ID, firstRun.ID, "input", []byte("LATEST"), ""); err != nil {
		t.Fatal(err)
	}
	list := func(request *pb.SessionListRequest) protocol.SessionPage {
		t.Helper()

		if request.Groups == nil {
			request.Groups = sessionGroups(t, client.Target{Dir: dataDir})
		}
		output, err := client.Call(client.Target{Dir: dataDir}, rpc.WorkspaceServiceClient.SessionList, request)
		page := bridge.FromSessionPage(output)
		if err != nil {
			t.Fatalf("list: %s %v", output, err)
		}
		return page
	}
	// The groups bound the reply, so a request needs them.
	if output, err := client.Call((client.Target{Dir: dataDir}), rpc.WorkspaceServiceClient.SessionList, &pb.SessionListRequest{}); err == nil {
		t.Fatalf("list without groups: %s", output)
	}
	// Sessions without a saved project form the Standalone group, with the key "".
	recent := list(&pb.SessionListRequest{})
	if len(recent.Sessions) != 10 || recent.Sessions[0].ID != first.ID || !slices.Equal(recent.More, []string{""}) {
		t.Fatalf("recent list: %+v", recent)
	}
	standalone := ""
	if page := list(&pb.SessionListRequest{Groups: []string{standalone}, Offset: 10, Limit: 10}); len(page.Sessions) != 2 || page.Sessions[1].ID != oldest.ID || len(page.More) != 0 {
		t.Fatalf("group window ignored: %+v", page)
	}
	// The selected session stays in the list outside the group limit.
	included := list(&pb.SessionListRequest{Session: string(oldest.ID)})
	if len(included.Sessions) != 11 || included.Sessions[10].ID != oldest.ID || !slices.Equal(included.More, []string{""}) {
		t.Fatalf("selected session missing: %+v", included)
	}
	if len(sessionInfos(t, 50)) != 12 {
		t.Fatal("limit override ignored")
	}
}

func recordedEvents(t *testing.T, store *history.Store, id history.SessionID) ([]history.Event, error) {
	t.Helper()
	// The recording events of a compacted terminal are in its blocks. terminal_events
	// reads the blocks and the rows of a run.
	result, err := store.Query(context.Background(), `SELECT kind,data FROM (
        SELECT seq,kind,data FROM events WHERE session_id='`+string(id)+`' AND kind NOT IN ('output','input','resize','terminal-response')
        UNION ALL SELECT e.seq,e.kind,e.data FROM runs AS r, terminal_events(r.id) AS e WHERE r.session_id='`+string(id)+`')
        ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	events := make([]history.Event, 0, len(result.Rows))
	for _, row := range result.Rows {
		events = append(events, history.Event{Kind: history.EventKind(row[0].(string)), Data: row[1].([]byte)})
	}
	return events, nil
}

// recording is SQL for the recording events of the terminals of a session: rows and the
// events of compacted blocks. Each row has run_id and the columns of terminal_events.
func recording(id history.SessionID) string {
	return "(SELECT r.id AS run_id,e.seq,e.kind,e.created,e.quiet,e.data,e.text FROM runs AS r, terminal_events(r.id) AS e WHERE r.session_id='" + string(id) + "')"
}

// Inspect original output for fixture assertions without a product text-replay API.
func recordedOutput(t *testing.T, store *history.Store, id history.SessionID) string {
	t.Helper()
	events, err := recordedEvents(t, store, id)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	for _, event := range events {
		if event.Kind == "output" {
			output.Write(event.Data)
		}
	}
	return output.String()
}
