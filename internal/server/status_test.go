package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
	"bbflow/internal/terminal"
)

func TestActivityFollowsApplicationOutput(t *testing.T) {
	start := time.Unix(1000, 0)
	a := activity{output: start}
	check := func(reason string, after time.Duration, want protocol.SessionStatus) {
		t.Helper()
		if got := a.status(start.Add(after)); got != want {
			t.Fatalf("%s: status after %v is %s, expected %s", reason, after, got, want)
		}
	}
	// The idle delay is 10 seconds. The tooltip of the web client gives the same value.
	check("a new terminal", 0, "running")
	check("a new terminal", 10*time.Second-time.Millisecond, "running")
	check("a terminal without output", 10*time.Second, "idle")

	a.applicationOutput(start.Add(10 * time.Second))
	check("background output", 10*time.Second, "running")
	check("the last output", 20*time.Second-time.Millisecond, "running")
	check("the last output", 20*time.Second, "idle")
	// The server knows that output is activity only after its burst ends. A burst that
	// ends later with an older change does not move the time back.
	a.applicationOutput(start.Add(5 * time.Second))
	check("an older change", 20*time.Second-time.Millisecond, "running")

	// Output in the 300 milliseconds after a view action is the echo of typed input or
	// the redraw after a size change.
	a.viewAction(start.Add(30 * time.Second))
	if a.afterEcho(start.Add(30*time.Second+echoWindow-time.Millisecond)) || !a.afterEcho(start.Add(30*time.Second+echoWindow)) {
		t.Fatalf("the echo window is not %v", echoWindow)
	}
}

func TestSessionStatus(t *testing.T) {
	s, session := handoffFixture(t)
	now := time.Now()
	check := func(reason string, want protocol.SessionStatus) {
		t.Helper()
		current, err := s.store.Session(session.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.sessionStatus(current, now); got != want {
			t.Fatalf("%s: status is %s, expected %s", reason, got, want)
		}
		listed, err := s.listSessions(history.SessionFilter{Groups: []string{string(session.ProjectID)}})
		if err != nil || len(listed.Sessions) != 1 || listed.Sessions[0].ID != session.ID || listed.Sessions[0].Status != want {
			t.Fatalf("%s: list is %+v, %v, expected %s", reason, listed, err, want)
		}
		data, _ := json.Marshal(s.sessionDetail(current))
		var detail struct {
			ID     history.SessionID
			Status protocol.SessionStatus
		}
		if err = json.Unmarshal(data, &detail); err != nil || detail.ID != session.ID || detail.Status != want {
			t.Fatalf("%s: detail is %s, expected %s", reason, data, want)
		}
	}
	revision := session.Preparation.Revision
	check("a session that did not start", "draft")
	if err := s.store.SetPreparationState(session.ID, revision, "draft", "creating"); err != nil {
		t.Fatal(err)
	}
	check("worktree creation", "running")
	if err := s.store.SetPreparationState(session.ID, revision, "creating", "launched"); err != nil {
		t.Fatal(err)
	}
	check("a launch without a process", "ended")

	// A new terminal has no run record until its process starts.
	live := &runningSession{id: session.ID, activity: activity{output: now}}
	s.sessions[session.ID] = live
	check("a starting terminal", "running")
	run := recordRun(t, s, session.ID, map[string]any{}, "output\r\n", "running", false)
	check("a terminal with recent output", "running")
	live.activity.output = now.Add(-IdleAfter)
	check("a terminal without recent output", "idle")
	live.ended = true
	check("a terminal after its process ended", "ended")
	delete(s.sessions, session.ID)

	// The stored status of the latest run does not change the derived status.
	for _, status := range []history.RunStatus{"exited", "stopped", "failed", "interrupted"} {
		run.Status, run.Ended = status, history.Now()
		if err := s.store.SaveRun(run); err != nil {
			t.Fatal(err)
		}
		check("a run that "+string(status), "ended")
	}
	s.sessions[session.ID] = &runningSession{id: session.ID, activity: activity{output: now}}
	check("a new terminal in an ended session", "running")
}

// Only a resize that changes the PTY size makes the application redraw.
func TestOnlyChangedResizeStartsEchoWindow(t *testing.T) {
	size := protocol.Size{Cols: 80, Rows: 24}
	for _, test := range []struct {
		name string
		size protocol.Size
		want protocol.SessionStatus
	}{
		{"an unchanged size", size, "running"},
		{"a changed size", protocol.Size{Cols: 40, Rows: 10}, "idle"},
	} {
		r := &runningSession{id: "fixture", controls: make(chan agent.Control, 16), done: make(chan struct{}), terminal: terminal.New(size)}
		view := r.subscribe(nil)
		before := time.Now().Add(-time.Minute)
		r.activity = activity{output: before, view: before}
		r.control(view, protocol.TerminalControl{Type: "resize", Size: test.size})
		if control := <-r.controls; control.Type != "resize" || control.Size != test.size {
			t.Fatalf("%s: the runtime got %+v", test.name, control)
		}
		if _, err := r.publish(history.Event{Kind: "output", Data: []byte("line\r\n")}); err != nil {
			t.Fatal(err)
		}
		if err := r.settle(time.Now().Add(settleTime), false); err != nil {
			t.Fatal(err)
		}
		if got := r.status(time.Now()); got != test.want {
			t.Fatalf("output after %s has status %s, expected %s", test.name, got, test.want)
		}
	}
}

// Agent CLIs write output that changes nothing on the screen while they wait. Such output
// keeps the session idle, and the archive marks it quiet.
func TestOutputThatChangesNothingIsQuiet(t *testing.T) {
	var quiet []int64
	r := &runningSession{id: "fixture", terminal: terminal.New(protocol.Size{Cols: 80, Rows: 24}),
		quiet: func(seq int64) error { quiet = append(quiet, seq); return nil }}
	now := time.Unix(1000, 0)
	idle := now.Add(-time.Minute)
	r.activity = activity{output: idle, view: idle}
	// publish gives the event to the server, and then the screen stays the same.
	publish := func(reason string, event history.Event, status protocol.SessionStatus, marked ...int64) {
		t.Helper()
		if _, err := r.publishAt(event, now); err != nil {
			t.Fatal(err)
		}
		now = now.Add(settleTime)
		if err := r.settle(now, false); err != nil {
			t.Fatal(err)
		}
		if got := r.status(now); got != status || fmt.Sprint(quiet) != fmt.Sprint(marked) {
			t.Fatalf("%s: status %s and quiet events %v, expected %s and %v", reason, got, quiet, status, marked)
		}
	}
	output := func(seq int64, data string) history.Event {
		return history.Event{Seq: seq, Kind: "output", Data: []byte(data)}
	}
	publish("a prompt", output(1, "prompt> "), "running")
	r.activity.output = idle
	// Codex 0.172.0 writes this frame about every 15 seconds while it waits for input.
	publish("a frame that puts the cursor back", output(2, "\x1b[?2026h\x1b[39m\x1b[49m\x1b[0m\x1b[1;9H\x1b[?25h\x1b[?2026l"), "idle", 2)
	// Claude Code rings the bell while it waits for input.
	publish("a bell", output(3, "\x07"), "idle", 2, 3)
	// The application answers a focus report of a view.
	r.activity.viewAction(now)
	publish("the reply to a focus report", output(4, "\x1b(B\x1b[?2004h"), "idle", 2, 3, 4)
	// The echo of typed input changes the screen, but it is not application activity.
	r.activity.viewAction(now)
	publish("the echo of typed input", output(5, "x"), "idle", 2, 3, 4, 5)
	publish("a notice", output(6, "\r\nnotice"), "running", 2, 3, 4, 5)
	publish("a size change", history.Event{Seq: 7, Kind: "resize", Data: []byte(`{"cols":40,"rows":10}`)}, "running", 2, 3, 4, 5)
}

// Claude Code 2.1.332 shows "Checking for updates…" in its footer every 30 minutes, and
// it erases the notice about 0.2 seconds later. A burst of changes that puts the screen
// back as it was is not activity: the session stays idle, and its output is quiet.
func TestChangeThatIsChangedBackIsQuiet(t *testing.T) {
	var quiet []int64
	r := &runningSession{id: "fixture", terminal: terminal.New(protocol.Size{Cols: 173, Rows: 30}),
		quiet: func(seq int64) error { quiet = append(quiet, seq); return nil }}
	now := time.Unix(1000, 0)
	wait := func(d time.Duration) { now = now.Add(d) }
	// idle makes the latest application output old, so a change shows as running.
	idle := func() { r.activity.output = now.Add(-time.Minute) }
	idle()
	r.activity.view = now.Add(-time.Minute)
	// A dot in the first cell, and the prompt of Claude Code. The cursor is in the third
	// column of the prompt.
	if _, err := r.terminal.Apply(history.Event{Kind: "output", Data: []byte("●\x1b[6;1H❯ ")}); err != nil {
		t.Fatal(err)
	}
	var seq int64
	publish := func(data string) {
		t.Helper()
		seq++
		if _, err := r.publishAt(history.Event{Seq: seq, Kind: "output", Data: []byte(data)}, now); err != nil {
			t.Fatal(err)
		}
	}
	settle := func(final bool) {
		t.Helper()
		if err := r.settle(now, final); err != nil {
			t.Fatal(err)
		}
	}
	check := func(reason string, status protocol.SessionStatus, marked ...int64) {
		t.Helper()
		if s := r.status(now); s != status || fmt.Sprint(quiet) != fmt.Sprint(marked) {
			t.Fatalf("%s: status %s, quiet events %v; expected %s, %v", reason, s, quiet, status, marked)
		}
	}
	// lasts checks that a burst that counts gives the time of its latest change. The
	// session is running until IdleAfter after that change.
	lasts := func(reason string, change time.Time) {
		t.Helper()
		before, after := r.status(change.Add(IdleAfter-time.Millisecond)), r.status(change.Add(IdleAfter))
		if before != "running" || after != "idle" {
			t.Fatalf("%s: status %s before and %s at %v after the latest change, expected running and idle", reason, before, after, IdleAfter)
		}
	}
	// The frames that Claude Code 2.1.332 wrote in a session with 173 columns.
	notice := "\x1b[?25l\x1b[2D\x1b[3B\r\x1b[148C\x1b[1A\x1b[38;2;153;153;153mChecking for updates…\x1b[39m\r\r\n\x1b[2C\x1b[3A\x1b[?25h"
	erase := "\x1b[?25l\x1b[2D\x1b[3B\r\x1b[148C\x1b[1A\x1b[K\r\r\n\x1b[2C\x1b[3A\x1b[?25h"
	publish(notice) // 1
	check("the notice", "idle")
	wait(200 * time.Millisecond)
	publish(erase) // 2
	check("the erased notice", "idle")
	wait(settleTime - time.Millisecond)
	settle(false)
	check("the screen before it settles", "idle")
	wait(time.Millisecond)
	settle(false)
	check("the settled screen", "idle", 1, 2)

	// A notice that stays is activity.
	wait(time.Minute)
	publish("\x1b7\x1b[3;1H※ recap: the goal is a fix\x1b8") // 3
	change := now
	check("a notice that stays", "idle", 1, 2)
	wait(settleTime)
	settle(false)
	check("the settled notice", "running", 1, 2)
	lasts("the settled notice", change)

	// A burst counts settleTime after its first change, also when a later change came
	// less than settleTime before.
	wait(time.Minute)
	idle()
	publish("\x1b7\x1b[2;1HReading files\x1b8") // 4
	wait(900 * time.Millisecond)
	publish("\x1b7\x1b[3;1HRead 2 files\x1b8") // 5
	change = now
	wait(settleTime - 900*time.Millisecond - time.Millisecond)
	settle(false)
	check("two changes before one second", "idle", 1, 2)
	wait(time.Millisecond)
	settle(false)
	check("two changes after one second", "running", 1, 2)
	lasts("two changes", change)

	// A blink that keeps changing the screen for settleTime is activity, also when the
	// screen is then as it was.
	wait(time.Minute)
	idle()
	for _, cell := range []string{" ", "●", " ", "●", " ", "●"} { // 6 to 11
		change = now
		publish("\x1b7\x1b[1;1H" + cell + "\x1b8")
		wait(200 * time.Millisecond)
	}
	check("a blink for one second", "running", 1, 2)
	lasts("a blink", change)

	// The echo after a view action ends a burst, when the echo comes before the view
	// action ends the burst. The burst is quiet when the screen was back as it was.
	wait(time.Minute)
	idle()
	publish(notice) // 12
	wait(200 * time.Millisecond)
	publish(erase) // 13
	wait(300 * time.Millisecond)
	r.activity.viewAction(now)
	wait(50 * time.Millisecond)
	publish("x") // 14, the echo
	check("an input after the erased notice", "idle", 1, 2, 12, 13, 14)
	// The burst is activity when its change still shows. The echo stays quiet.
	wait(time.Minute)
	publish("\x1b7\x1b[4;1H? for shortcuts\x1b8") // 15
	r.activity.viewAction(now)
	wait(50 * time.Millisecond)
	publish("\x08 \x08") // 16, the echo
	check("an input during the change", "running", 1, 2, 12, 13, 14, 16)

	// The end of the terminal ends a burst at once.
	wait(time.Minute)
	idle()
	publish(notice) // 17
	wait(100 * time.Millisecond)
	publish(erase) // 18
	check("a burst at the end of the terminal", "idle", 1, 2, 12, 13, 14, 16)
	settle(true)
	check("the end of the terminal", "idle", 1, 2, 12, 13, 14, 16, 17, 18)
}

// A view action ends a burst when the server accepts it, also when the application
// writes no echo.
func TestViewActionEndsABurst(t *testing.T) {
	size := protocol.Size{Cols: 80, Rows: 24}
	var quiet []int64
	r := &runningSession{id: "fixture", controls: make(chan agent.Control, 16), done: make(chan struct{}), terminal: terminal.New(size),
		quiet: func(seq int64) error { quiet = append(quiet, seq); return nil }}
	view := r.subscribe(nil)
	idle := time.Now().Add(-time.Minute)
	r.activity = activity{output: idle, view: idle}
	publish := func(seq int64, data string) {
		t.Helper()
		// The output comes now, or after the echo window of the latest view action.
		at := time.Now()
		r.mu.Lock()
		if after := r.activity.view.Add(echoWindow); after.After(at) {
			at = after
		}
		r.mu.Unlock()
		if _, err := r.publishAt(history.Event{Seq: seq, Kind: "output", Data: []byte(data)}, at); err != nil {
			t.Fatal(err)
		}
	}
	input := func() {
		t.Helper()
		r.control(view, protocol.TerminalControl{Type: "input", Data: []byte("x")})
		if control := <-r.controls; control.Type != "input" {
			t.Fatalf("the runtime got %+v", control)
		}
	}
	check := func(reason string, status protocol.SessionStatus, marked ...int64) {
		t.Helper()
		if s := r.status(time.Now()); s != status || fmt.Sprint(quiet) != fmt.Sprint(marked) {
			t.Fatalf("%s: status %s, quiet events %v; expected %s, %v", reason, s, quiet, status, marked)
		}
	}
	// A notice, and an erase after the input. The input ends the burst while the notice
	// shows, so the notice counts. The erase is a change that lasts too.
	publish(1, "\x1b7\x1b[24;50Hnotice\x1b8")
	input()
	check("an input during the notice", "running")
	publish(2, "\x1b7\x1b[24;50H\x1b[K\x1b8")
	if err := r.settle(time.Now().Add(time.Minute), false); err != nil {
		t.Fatal(err)
	}
	check("the erase after the input", "running")
	// A notice and its erase before the input. The burst is quiet.
	r.activity.output = idle
	publish(3, "\x1b7\x1b[24;50Hnotice\x1b8")
	publish(4, "\x1b7\x1b[24;50H\x1b[K\x1b8")
	input()
	check("an input after the erased notice", "idle", 3, 4)
}

// A quiet flag that the server cannot write stays pending. A later write sets it.
func TestFailedQuietFlagIsWrittenLater(t *testing.T) {
	var quiet []int64
	failed := false
	r := &runningSession{id: "fixture", terminal: terminal.New(protocol.Size{Cols: 80, Rows: 24}),
		quiet: func(seq int64) error {
			if seq == 2 && !failed {
				failed = true
				return errors.New("injected failure")
			}
			quiet = append(quiet, seq)
			return nil
		}}
	now := time.Unix(1000, 0)
	r.activity = activity{output: now.Add(-time.Minute), view: now.Add(-time.Minute)}
	publish := func(seq int64, data string) error {
		_, err := r.publishAt(history.Event{Seq: seq, Kind: "output", Data: []byte(data)}, now)
		return err
	}
	check := func(reason string, marked ...int64) {
		t.Helper()
		if fmt.Sprint(quiet) != fmt.Sprint(marked) {
			t.Fatalf("%s: quiet events %v; expected %v", reason, quiet, marked)
		}
	}
	if publish(1, "\x1b7\x1b[24;50Hnotice\x1b8") != nil || publish(2, "\x1b7\x1b[24;50H\x1b[K\x1b8") != nil {
		t.Fatal("publish failed")
	}
	now = now.Add(settleTime)
	if err := r.settle(now, false); err == nil {
		t.Fatal("the injected failure did not reach settle")
	}
	check("a failed flag", 1)
	// A frame that changes nothing writes the pending flag first.
	if err := publish(3, "\x1b[?25h"); err != nil {
		t.Fatal(err)
	}
	check("the next publish", 1, 2, 3)
	if got := r.status(now); got != "idle" {
		t.Fatalf("the erased notice gave the status %s", got)
	}
}

func TestLiveStatusesOmitEndedTerminals(t *testing.T) {
	now := time.Now()
	s := &Server{sessions: map[history.SessionID]*runningSession{
		"running": {id: "running", activity: activity{output: now}},
		"idle":    {id: "idle", activity: activity{output: now.Add(-IdleAfter)}},
		"ended":   {id: "ended", activity: activity{output: now}, ended: true},
	}}
	got, _ := s.liveStatuses(now)
	if len(got) != 2 || got["running"] != "running" || got["idle"] != "idle" {
		t.Fatalf("live statuses: %v", got)
	}
}
