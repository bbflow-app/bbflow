package server

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
	"bbflow/internal/terminal"
	"bbflow/internal/testview"
)

// Each peer consumes its own acknowledged frame stream.
type testView struct {
	t    *testing.T
	peer *testview.View
	done <-chan struct{}
}

func openTestView(t *testing.T, s *Server, r *runningSession, size protocol.Size) *testView {
	t.Helper()
	conn, peer := attachmentPair(t)
	done := make(chan struct{})
	go func() { defer close(done); s.attach(conn, r, size, nil, "", false) }()
	v := &testView{t, peer, done}
	t.Cleanup(func() { peer.Close(); <-done })
	v.read("session")
	return v
}
func (v *testView) send(m *pb.Control) {
	v.t.Helper()
	if err := v.peer.Send(m); err != nil {
		v.t.Fatal(err)
	}
}
func (v *testView) ack(m testview.Event) {
	v.send(testview.Ack(m.Revision))
}
func (v *testView) read(kind string) testview.Event {
	v.t.Helper()
	v.peer.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		m, err := v.peer.Receive()
		if err != nil {
			v.t.Fatal(err)
		}
		if m.Type == kind {
			return m
		}
		if m.Type == "error" {
			v.t.Fatal(m.Error)
		}
		if m.Type == "frame" {
			v.ack(m)
		}
	}
}

// sizeFixture gives a live session terminal of 80 columns and helpers for its views.
type sizeFixture struct {
	t *testing.T
	r *runningSession
	s *Server
}

func newSizeFixture(t *testing.T) *sizeFixture {
	r := &runningSession{id: "fixture", controls: make(chan agent.Control, 16), done: make(chan struct{}), terminal: terminal.New(protocol.Size{Cols: 80, Rows: 24}), revision: 1}
	return &sizeFixture{t, r, &Server{}}
}

func (f *sizeFixture) publish(kind history.EventKind, data []byte) {
	f.t.Helper()
	if _, err := f.r.publish(history.Event{RunID: "run-fixture", Kind: kind, Data: data}); err != nil {
		f.t.Fatal(err)
	}
}

// next returns the next control of the runtime.
func (f *sizeFixture) next() agent.Control {
	f.t.Helper()
	select {
	case control := <-f.r.controls:
		return control
	case <-time.After(5 * time.Second):
		f.t.Fatal("control missing")
		return agent.Control{}
	}
}

// none fails when the runtime got a control.
func (f *sizeFixture) none(reason string) {
	f.t.Helper()
	select {
	case control := <-f.r.controls:
		f.t.Fatalf("%s: %+v", reason, control)
	default:
	}
}

func (f *sizeFixture) latest() int64 {
	f.r.mu.Lock()
	defer f.r.mu.Unlock()
	return f.r.revision
}

// shows acknowledges the frames of a view until it shows the latest state. It returns
// the last frame.
func (f *sizeFixture) shows(view *testView) testview.Event {
	f.t.Helper()
	for {
		m := view.read("frame")
		view.ack(m)
		if m.Revision == f.latest() {
			return m
		}
	}
}

// A session terminal keeps the size of its start. Views of other sizes get frames at the
// PTY size, and neither a join, input, nor a signal resizes the PTY. A resize from any
// view resizes it.
func TestSharedViewsKeepThePTYSize(t *testing.T) {
	f := newSizeFixture(t)
	size := f.r.terminal.Size()
	first := openTestView(t, f.s, f.r, size)
	firstFrame := first.read("frame") // Intentionally never acknowledge this slow view yet.
	second := openTestView(t, f.s, f.r, protocol.Size{Cols: 40, Rows: 10})
	if initial := second.read("frame"); !initial.Full || initial.Size != size {
		t.Fatalf("a smaller view got full=%v size=%+v", initial.Full, initial.Size)
	} else {
		second.ack(initial)
	}
	f.none("a new view resized the PTY")
	for i := 0; i < 1000; i++ {
		f.publish("output", []byte(fmt.Sprintf("\x1b[24;1H\x1b[2KAnswer %d", i)))
	}
	for {
		m := second.read("frame")
		second.ack(m)
		if strings.Contains(string(m.Data), "Answer 999") {
			break
		}
	}
	second.send(testview.Input(&pb.Keystrokes{Id: "same-id", Data: []byte("typed")}))
	accepted := f.next()
	if accepted.Type != "input" || string(accepted.Data) != "typed" {
		t.Fatalf("input of a smaller view: %+v", accepted)
	}
	// The receipt must reach its sender, even when another view uses the same input ID.
	// The first view must acknowledge its baseline before it sends input.
	first.send(testview.Ack(firstFrame.Revision))
	first.send(testview.Input(&pb.Keystrokes{Id: "same-id", Data: []byte("first")}))
	returned := f.next()
	if returned.Type != "input" || string(returned.Data) != "first" {
		t.Fatal(returned)
	}
	accepted.Ack(nil)
	if m := second.read("input-ack"); m.ID != "same-id" || m.Error != "" {
		t.Fatal(m)
	}
	returned.Ack(nil)
	if m := first.read("input-ack"); m.ID != "same-id" || m.Error != "" {
		t.Fatal(m)
	}
	second.send(&pb.Control{Body: &pb.Control_Signal{Signal: 2}})
	if control := f.next(); control.Type != "signal" {
		t.Fatalf("a signal: %+v", control)
	}
	medium := protocol.Size{Cols: 50, Rows: 12}
	second.send(testview.Resize(medium))
	if control := f.next(); control.Type != "resize" || control.Size != medium {
		t.Fatalf("the resize of a view: %+v", control)
	}
	first.peer.Close()
	<-first.done
	f.r.mu.Lock()
	remaining, ended := len(f.r.clients), f.r.ended
	f.r.mu.Unlock()
	if remaining != 1 || ended {
		t.Fatal("a closed view ended work")
	}
	f.r.finish(7, "exited", nil)
	f.shows(second)
	// The exit message names its run, so a view does not apply it to a later run.
	if m := second.read("exit"); m.Code != 7 || m.Status != "exited" || m.Run != "run-fixture" {
		t.Fatal(m)
	}
}

// A resize gives each view one full frame of the new size, with the output that came
// before the emulator applied it.
func TestResizeGivesAFullFrameOfTheNewSize(t *testing.T) {
	f := newSizeFixture(t)
	view := openTestView(t, f.s, f.r, protocol.Size{Cols: 40, Rows: 10})
	other := openTestView(t, f.s, f.r, protocol.Size{Cols: 120, Rows: 40})
	f.shows(view)
	f.shows(other)
	narrow := protocol.Size{Cols: 40, Rows: 24}
	view.send(testview.Resize(narrow))
	if control := f.next(); control.Type != "resize" || control.Size != narrow {
		t.Fatalf("the runtime got %+v", control)
	}
	f.publish("output", []byte("before"))
	data, _ := json.Marshal(narrow)
	f.publish("resize", data)
	for _, v := range []*testView{view, other} {
		if m := f.shows(v); m.Size != narrow || !m.Full || !strings.Contains(string(m.Data), "before") {
			t.Fatalf("after the resize: full=%v size=%+v", m.Full, m.Size)
		}
	}
	// Later output gives a delta frame.
	f.publish("output", []byte("after"))
	if m := view.read("frame"); m.Full || m.Size != narrow {
		t.Fatalf("output after the resize gave full=%v size=%+v", m.Full, m.Size)
	}
}

// A focus report or a mouse report reaches the process as a quiet event. The server uses
// the frames of a view to identify its reports. Every view shows the terminal at its PTY
// size, so a mouse report names the same cell for each view. A paste with the bytes of a
// report is user input.
func TestReportsOfEachView(t *testing.T) {
	f := newSizeFixture(t)
	report := func(view *testView, reason, data, want string) {
		t.Helper()
		view.send(testview.Input(&pb.Keystrokes{Report: true, Data: []byte(data)}))
		if control := f.next(); control.Type != "input" || string(control.Data) != want || !control.Report {
			t.Fatalf("%s: %+v", reason, control)
		}
	}
	typed := func(view *testView, reason string, message *pb.Control) {
		t.Helper()
		view.send(message)
		if control := f.next(); control.Type != "input" || string(control.Data) != string(message.GetInput().Data) || control.Report {
			t.Fatalf("%s: %+v", reason, control)
		}
	}
	first := openTestView(t, f.s, f.r, protocol.Size{Cols: 80, Rows: 24})
	second := openTestView(t, f.s, f.r, protocol.Size{Cols: 40, Rows: 10})
	f.shows(first)
	f.shows(second)
	f.publish("output", []byte("\x1b[?1004h\x1b[?1000h\x1b[?1006h"))
	f.shows(first)
	f.shows(second)
	report(second, "a focus report", "\x1b[I", "\x1b[I")
	report(second, "a mouse report of a smaller view", "\x1b[<0;3;2M", "\x1b[<0;3;2M")
	report(second, "its release", "\x1b[<0;3;2m", "\x1b[<0;3;2m")
	// A receipt does not change a report.
	second.send(testview.Input(&pb.Keystrokes{Report: true, Id: "receipt-1", Data: []byte("\x1b[<0;3;2M")}))
	receipt := f.next()
	if receipt.Type != "input" || string(receipt.Data) != "\x1b[<0;3;2M" {
		t.Fatalf("a report with a receipt: %+v", receipt)
	}
	receipt.Ack(nil)
	if m := second.read("input-ack"); m.ID != "receipt-1" || m.Error != "" {
		t.Fatal(m)
	}
	report(second, "the release of the report with a receipt", "\x1b[<0;3;2m", "\x1b[<0;3;2m")
	// The view makes a report from the frame that it shows. The application turns focus
	// reporting off, but the view did not acknowledge that frame.
	f.publish("output", []byte("\x1b[?1004l"))
	held := second.read("frame")
	report(second, "a report of the shown frame", "\x1b[O", "\x1b[O")
	second.ack(held)
	// Marked input is user input when the frames of the view have the mode off.
	f.shows(first)
	typed(first, "input without the focus mode", testview.Input(&pb.Keystrokes{Report: true, Data: []byte("\x1b[I")}))
	// A paste has no report mark. The process and the record get the bytes of the paste.
	f.publish("output", []byte("\x1b[?1004h"))
	f.shows(first)
	f.shows(second)
	typed(second, "a paste with the bytes of a mouse report", testview.Input(&pb.Keystrokes{Data: []byte("\x1b[<0;3;2M")}))
	typed(first, "a message with the bytes of a focus report", testview.Input(&pb.Keystrokes{Id: "draft-1", Data: []byte("\x1b[I")}))
	f.none("a report or input resized the PTY")
}

func TestEndedScreenCacheAndArchiveReconstruction(t *testing.T) {
	store, err := history.Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := store.CreateSession("fixture", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store}
	r := &runningSession{id: session.ID, terminal: terminal.New(protocol.Size{Cols: 28, Rows: 8})}
	for _, event := range []history.Event{{Kind: "start", Data: []byte(`{"cols":28,"rows":8}`)}, {Kind: "output", Data: []byte("\x1b[2J\x1b[HWorking\r\x1b[2KAnswer: café 你好\r\n\x1b[6n")}, {Kind: "input", Data: []byte("NEVER REPLAY")}} {
		recorded, err := store.Append(session.ID, "run", event.Kind, event.Data, "")
		if err != nil {
			t.Fatal(err)
		}
		if event.Kind != "input" {
			r.publish(recorded)
		}
	}
	for _, cached := range []bool{false, true} {
		if cached {
			if err := s.saveScreen(r); err != nil {
				t.Fatal(err)
			}
		}
		view, err := s.loadScreen(session.ID, "run")
		if err != nil {
			t.Fatal(err)
		}
		data, _ := view.Render(nil)
		if !strings.Contains(string(data), "Answer: café 你好") || strings.Contains(string(data), "Working") || strings.Contains(string(data), "NEVER REPLAY") || strings.Contains(string(data), "[6n") {
			t.Fatalf("cached=%v: %q", cached, data)
		}
	}
}

// A narrow terminal keeps more than 10,000 history rows. Its saved screen must load.
func TestSavedScreenKeepsTheRowLimitOfItsWidth(t *testing.T) {
	store, err := history.Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := store.CreateSession("fixture", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store}
	r := &runningSession{id: session.ID, terminal: terminal.New(protocol.Size{Cols: 40, Rows: 8})}
	var out strings.Builder
	for i := range 30000 {
		fmt.Fprintf(&out, "row %05d\r\n", i)
	}
	r.terminal.Apply(history.Event{Kind: "output", Data: []byte(out.String())})
	if err = s.saveScreen(r); err != nil {
		t.Fatal(err)
	}
	view, err := s.loadScreen(session.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.History) != terminal.ScrollbackRows(40) {
		t.Fatalf("saved screen has %d history rows, want %d", len(view.History), terminal.ScrollbackRows(40))
	}
	// A saved screen with more rows than the limit of its width loads with the newest
	// rows. A rejected screen could not show its session.
	wide := &terminal.View{Size: protocol.Size{Cols: 120, Rows: 2}, Lines: []string{"a", "b"}, Offset: 5}
	for i := range terminal.ScrollbackRows(120) + 1 {
		wide.History = append(wide.History, fmt.Sprintf("row %05d", i))
	}
	data, err := json.Marshal(savedScreen{Format: 1, View: wide})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Append(session.ID, "wide", "terminal-screen", data, ""); err != nil {
		t.Fatal(err)
	}
	if view, err = s.loadScreen(session.ID, "wide"); err != nil {
		t.Fatal(err)
	}
	if len(view.History) != terminal.ScrollbackRows(120) || view.History[0] != "row 00001" || view.Offset != 6 {
		t.Fatalf("wide saved screen has %d history rows from %q at offset %d", len(view.History), view.History[0], view.Offset)
	}
}

// Each run has its own terminal. An interrupted later run must not show the saved
// screen of an earlier run, and replay must not mix the output of two runs.
func TestEachRunReplaysOnlyItsOwnTerminal(t *testing.T) {
	store, err := history.Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := store.CreateSession("fixture", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store}
	first := &runningSession{id: session.ID, terminal: terminal.New(protocol.Size{Cols: 30, Rows: 6})}
	for _, event := range []history.Event{{Kind: "start", Data: []byte(`{"cols":30,"rows":6}`)}, {Kind: "output", Data: []byte("FIRST TERMINAL\r\n")}} {
		recorded, err := store.Append(session.ID, "first", event.Kind, event.Data, "")
		if err != nil {
			t.Fatal(err)
		}
		first.publish(recorded)
	}
	if err = s.saveScreen(first); err != nil {
		t.Fatal(err)
	}
	// The second run has no saved screen, as after a server crash.
	for _, event := range []history.Event{{Kind: "start", Data: []byte(`{"cols":40,"rows":5}`)}, {Kind: "output", Data: []byte("SECOND TERMINAL\r\n")}} {
		if _, err := store.Append(session.ID, "second", event.Kind, event.Data, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, check := range []struct {
		run         history.RunID
		want, other string
	}{{"first", "FIRST TERMINAL", "SECOND"}, {"second", "SECOND TERMINAL", "FIRST"}} {
		view, err := s.loadScreen(session.ID, check.run)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := view.Render(nil)
		if !strings.Contains(string(data), check.want) || strings.Contains(string(data), check.other) {
			t.Fatalf("run %s: %q", check.run, data)
		}
	}
}
