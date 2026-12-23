package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
	"bbflow/internal/terminal"
)

// The server owns the active session. Attachments are replaceable views. Their
// cancellation must never cancel the process or recording.
type runningSession struct {
	wait      inputWait     // Protected by mu.
	viewed    history.RunID // An early view of the ended chat turn. Protected by Server.mu.
	chatMu    sync.Mutex    // Serializes reads of live chat lines from all views.
	replay    *chatReplay
	id        history.SessionID
	controls  chan agent.Control
	cancel    context.CancelFunc
	done      chan struct{}
	mu        sync.Mutex
	clients   map[*attachment]struct{}
	controlMu sync.Mutex // Orders accepted controls.
	terminal  *terminal.State
	revision  int64
	runID     history.RunID
	tool      string    // The tool of the run. It does not change.
	toolID    string    // The tool ID of the run, or empty for Shell. It does not change.
	toolType  plugin.ID // The plugin that launched this chat. Settings can change during a turn.
	ended     bool
	exit      *pb.Exit
	activity  activity
	side      bool // A side terminal has no run, no recording, and no session status.
	chat      bool // A chat turn has no PTY, no terminal, and no views. See startChat.
	// The chat queue uses mu. While delivering, the revision belongs to
	// this turn and other views cannot unqueue or replace it.
	queued     int64
	delivering bool
	// received runs after the PTY accepts an input that has an ID. It gets the input
	// bytes. It can be nil.
	received func(id string, data []byte)
	// quiet records that a recorded output is quiet. It can be nil.
	quiet func(seq int64) error
	// logRows adds the rows that left the screen to the row log of the run. It can be
	// nil, for a side terminal or a fixture. See rows.go.
	logRows func(run history.RunID, first, seq int64, update history.RowUpdate) error
	// rowsNext is the number of the next row of the row log. rowsDone tells that the end
	// of the terminal completed the log. rowsFailed tells that a write of the log
	// failed, so the log has not each row. They require mu.
	rowsNext   int64
	rowsDone   bool
	rowsFailed bool
	// classifyMu orders publish and settle. Each of them sets quiet flags.
	classifyMu sync.Mutex
	// burst holds the latest changes of the screen until the server knows whether they
	// last. It is nil between bursts.
	burst *burst
	// settler calls settle at the next deadline of a burst. It is nil in fixtures, which
	// call settle.
	settler *time.Timer
	// unmarked holds the quiet events whose flag is not written yet, oldest first. A
	// failed write leaves them here for the next publish or settle. Requires classifyMu.
	unmarked []int64
	// published is the sequence of the latest event that apply completed.
	published int64
	shell     string // Identifies the shell of a side terminal.
	// startup is the state of the startup steps of the terminal, with a notice for the
	// user. It is empty for a terminal without steps. startupChange counts its changes.
	// They require mu.
	startup       protocol.StartupState
	startupNotice string
	startupChange int64
}

type attachment struct {
	conn     *protocol.Conn
	messages chan *pb.Receipt // Carries reliable receipts only.
	changed  chan struct{}    // Combines render requests. Excludes PTY events.
	closed   chan struct{}
	once     sync.Once
	// shown describes the reports of the frame that the view acknowledged last. pending
	// describes the frame that the view did not acknowledge yet. buttons holds the
	// mouse buttons that the view pressed on a terminal cell. Only the goroutine of the
	// attachment uses them.
	shown, pending *terminal.Reports
	buttons        terminal.Buttons
	// endsGesture is true when the pending frame makes xterm.js stop the reports of a
	// mouse gesture: a full frame, or a frame with another mouse tracking mode.
	endsGesture bool
}

// report tells whether the input of this view is a focus report or a mouse report. The
// view marks its reports, because a paste can have the same bytes. The marked input
// must also be a report in a frame of the view. report uses these frames, not the
// current modes of the application, because the view makes its reports from the frame
// that it shows. It returns the bytes for the PTY, see terminal.Reports.Translate.
func (a *attachment) report(message protocol.TerminalControl) (data []byte, ok bool) {
	if message.Type != "input" || !message.Report {
		return nil, false
	}
	for _, frame := range []*terminal.Reports{a.shown, a.pending} {
		if frame == nil {
			continue
		}
		if data, ok := frame.Translate(message.Data, &a.buttons); ok {
			return data, true
		}
	}
	return nil, false
}

func (a *attachment) close() { a.once.Do(func() { close(a.closed); a.conn.Close() }) }
func (a *attachment) wake() {
	select {
	case a.changed <- struct{}{}:
	default:
	}
}

func (r *runningSession) subscribe(conn *protocol.Conn) *attachment {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := &attachment{conn: conn, messages: make(chan *pb.Receipt, 16), changed: make(chan struct{}, 1), closed: make(chan struct{})}
	if r.clients == nil {
		r.clients = make(map[*attachment]struct{})
	}
	r.clients[a] = struct{}{}
	a.wake()
	return a
}

func (r *runningSession) leave(a *attachment) {
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.clients, a)
}
func (a *attachment) inputAck(id string, err error) {
	message := &pb.Receipt{Id: id}
	if err != nil {
		message.Error = "Input delivery is uncertain: " + protocol.WireText(err.Error())
	}
	select {
	case <-a.closed:
	case a.messages <- message:
	default:
		a.close()
	}
}

// Every view can send input, signals, and resizes. Each resize from a view resizes the
// PTY. Input and signals never change the size. A view of another size shows the
// terminal at its PTY size. Serialize accepted controls so that a resize reaches the PTY
// before input that a view sends after it. Input receipts always go to the view that
// sent the input.
func (r *runningSession) control(a *attachment, message protocol.TerminalControl) {
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	controls, burst := r.accept(a, message)
	// A view action ends a burst before the PTY gets the control, so the comparison
	// does not include an echo or a redraw. The application does not always echo.
	if burst {
		r.settleNow(true)
	}
	for _, control := range controls {
		select {
		case r.controls <- control:
		case <-r.done:
			return
		case <-a.closed:
			return
		}
	}
}

// accept is the part of control that needs r.mu. It returns the controls for the PTY,
// and whether the view action ends a burst. A view that left, or an ended terminal,
// gives no control.
func (r *runningSession) accept(a *attachment, message protocol.TerminalControl) (controls []agent.Control, burst bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, present := r.clients[a]
	if !present || r.ended {
		return nil, false
	}
	translated, report := a.report(message)
	if report {
		message.Data = translated
	}
	// The runtime records a report as a quiet event. Only input that the server accepts as
	// a report is one.
	message.Report = report
	// A report can have no bytes for the PTY, such as a click outside the terminal. A
	// requested receipt still tells the view that the server completed the input.
	ignored := report && len(message.Data) == 0
	if ignored && message.ID != "" {
		a.inputAck(message.ID, nil)
	}
	if !ignored {
		// A send of the message editor names its draft revision in its input ID.
		control := agent.Control{TerminalControl: message, Submit: message.Type == "input" && !report && strings.HasPrefix(message.ID, receiptPrefix)}
		if message.Type == "input" && message.ID != "" {
			received := r.received
			control.Ack = func(err error) {
				a.inputAck(message.ID, err)
				if err == nil && received != nil {
					received(message.ID, message.Data)
				}
			}
		}
		controls = append(controls, control)
	}
	// The runtime ignores a resize to the current PTY size, so the application does not
	// redraw. Such a resize must not hide the application output that follows it.
	action := len(controls) > 0 && (message.Type != "resize" || message.Size != r.terminal.Size())
	if action {
		r.activity.viewAction(time.Now())
	}
	return controls, action && r.burst != nil
}

// publish gives a recorded event to the emulator and wakes the views. Output of a
// session is application activity when it changes what a view shows after the echo
// window of a view action, and the change lasts. Such output starts a burst, see
// settleTime. A burst that puts the screen back as it was is not activity, as a notice
// that the application shows and erases. A view action ends a burst at once, see
// control. publish also ends a burst before the echo or the redraw, when the output
// comes before control ends the burst. publish and settle mark other output as quiet in
// the archive.
func (r *runningSession) publish(event history.Event) ([]byte, error) {
	return r.publishAt(event, time.Now())
}

func (r *runningSession) publishAt(event history.Event, now time.Time) ([]byte, error) {
	r.classifyMu.Lock()
	defer r.classifyMu.Unlock()
	// A panic below can come after the emulator gave rows to apply and before the row
	// log has them. The log then has not each row. The mark makes the end of the
	// terminal build the log from the recorded events. See finishRows.
	complete := false
	defer func() {
		if !complete {
			r.mu.Lock()
			r.rowsFailed = true
			r.mu.Unlock()
		}
	}()
	responses, quiet, left, err := r.apply(event, now)
	if err == nil {
		// apply took the rows out of the emulator. Write them also when a quiet flag
		// fails, or the log has not each row.
		r.writeRows(event, left)
		err = r.markQuiet(quiet)
	}
	complete = true
	return responses, err
}

// apply returns the events that it found quiet, and the rows that left the screen.
func (r *runningSession) apply(event history.Event, now time.Time) (responses []byte, quiet []int64, left leftRows, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.terminal == nil {
		r.terminal = terminal.New(protocol.Size{Cols: 80, Rows: 24})
	}
	switch {
	case event.Kind != history.EventOutput || r.side:
		// A start or a size change. The size change ends a burst before its redraw.
		quiet = r.endBurst()
		responses, err = r.terminal.Apply(event)
	case !r.activity.afterEcho(now):
		// The echo of typed input or the redraw after a size change. A comparison would
		// not change the status. The view action ends a burst before this output.
		quiet = append(r.endBurst(), event.Seq)
		responses, err = r.terminal.Apply(event)
	default:
		if r.burst == nil {
			r.terminal.Mark()
		}
		var changed bool
		responses, changed, err = r.terminal.ApplyChange(event)
		if !changed {
			quiet = []int64{event.Seq}
			break
		}
		if r.burst == nil {
			r.burst = &burst{start: now}
			if r.settler != nil {
				r.settler.Reset(settleTime)
			}
		}
		r.burst.last = now
		r.burst.events = append(r.burst.events, event.Seq)
		if now.Sub(r.burst.start) >= settleTime {
			// The screen changed again settleTime after the first change. That is
			// activity, also when the screen is then as it was.
			r.activity.applicationOutput(now)
			r.burst = nil
		}
	}
	if err != nil {
		return nil, nil, left, err
	}
	left.update, left.first = r.terminal.TakeRows(), r.rowsNext
	r.rowsNext += int64(len(left.update.Rows))
	r.runID = event.RunID
	r.published = event.Seq
	r.revision++
	for client := range r.clients {
		client.wake()
	}
	return responses, quiet, left, nil
}

// endBurst ends the burst now. A burst that put the screen back as it was is not
// activity, so endBurst returns its events. Requires r.mu.
func (r *runningSession) endBurst() []int64 {
	b := r.burst
	if b == nil {
		return nil
	}
	r.burst = nil
	if r.terminal.SameAsMark() {
		return b.events
	}
	r.activity.applicationOutput(b.last)
	return nil
}

// settle ends a burst at a deadline. settleTime after the first change, a burst counts
// when the screen differs from the screen before the burst. A burst that put the screen
// back as it was ends when the screen stayed the same for settleTime. With end, settle
// ends any burst now: at a view action, and after the last publish of the terminal.
func (r *runningSession) settle(now time.Time, end bool) error {
	r.classifyMu.Lock()
	defer r.classifyMu.Unlock()
	return r.markQuiet(r.settleBurst(now, end))
}

// settleBurst is the part of settle that needs r.mu. It returns the events of a burst
// that ended as quiet.
func (r *runningSession) settleBurst(now time.Time, end bool) []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.burst
	if b == nil {
		return nil
	}
	lasted := now.Sub(b.start) >= settleTime && !r.terminal.SameAsMark()
	if end || lasted || now.Sub(b.last) >= settleTime {
		return r.endBurst()
	}
	if r.settler != nil {
		next := b.start.Add(settleTime)
		if !now.Before(next) {
			next = b.last.Add(settleTime)
		}
		r.settler.Reset(next.Sub(now))
	}
	return nil
}

// settleNow calls settle at the current time. A flag that settle cannot write stays in
// unmarked for a later write, so settleNow only logs the error. Until that write, the
// output keeps quiet 0.
func (r *runningSession) settleNow(end bool) {
	if err := r.settle(time.Now(), end); err != nil {
		log.Printf("session %s: %v", r.id, err)
	}
}

// markQuiet sets the quiet flag of each event and of each earlier event whose write
// failed. Requires r.classifyMu.
func (r *runningSession) markQuiet(events []int64) error {
	r.unmarked = append(r.unmarked, events...)
	if r.quiet == nil {
		r.unmarked = nil
	}
	var err error
	for len(r.unmarked) > 0 {
		if err = r.quiet(r.unmarked[0]); err != nil {
			break
		}
		r.unmarked = r.unmarked[1:]
	}
	return err
}

// finish ends the terminal. Each view gets the exit code, the recorded run status, and
// the run ID.
func (r *runningSession) finish(code int, status history.RunStatus, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ended = true
	if r.wait.cancel != nil {
		r.wait.cancel()
	}
	r.revision++
	r.exit = &pb.Exit{Code: int32(code), Status: string(status), Run: string(r.runID)}
	if err != nil {
		r.exit.Error = protocol.WireText(err.Error())
	}
	for client := range r.clients {
		client.wake()
	}
}

// startChat returns when the process starts or the turn takes the open
// connection. The turn then runs on. The turn has no view. A view reads its steps
// with chat-turns, and the status watch shows that it runs. A server stop ends the turn.
// After the turn ends, the server writes its text to the row log, so that search finds
// it. A failed write leaves the log incomplete, and the next server start builds it
// again.
// queued is the revision from the previous turn, or zero for a manual send.
func (s *Server) startChat(session history.Session, run *agent.Launch, queued int64) error {
	// The first value is the result of the start. A failed start gives its error at the
	// end of the turn, after the run records the failure.
	started := make(chan error, 2)
	if run.Chat.Interactive() {
		s.mu.Lock()
		if s.connections == nil {
			s.connections = make(map[history.SessionID]*agent.Connection)
		}
		if s.connections[session.ID] == nil {
			s.connections[session.ID] = &agent.Connection{}
		}
		run.Chat.Connection = s.connections[session.ID]
		s.mu.Unlock()
	} else {
		s.closeConnection(session.ID)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	task := fmt.Sprintf("session %s: chat turn", session.ID)
	r := &runningSession{id: session.ID, cancel: cancel, done: make(chan struct{}), chat: true, tool: run.Tool, toolID: run.ToolID, toolType: run.ToolType}
	// Codex and ACP can spend time on setup after the process starts. Keep the queued
	// message locked until the pending revision, or restore it if setup fails.
	if before := run.Before; before != nil {
		r.queued, r.delivering = queued, true
		run.Before = func() error {
			if err := before(); err != nil {
				return err
			}
			r.mu.Lock()
			r.queued, r.delivering = 0, false
			r.mu.Unlock()
			return nil
		}
	}
	run.Chat.Started = func(err error) {
		if err == nil {
			r.mu.Lock()
			r.runID = run.Chat.RunID
			r.mu.Unlock()
			started <- nil
		}
	}
	s.mu.Lock()
	s.sessions[session.ID] = r
	s.mu.Unlock()
	s.wg.Add(1)
	guard.Go(task, func() {
		defer s.wg.Done()
		defer cancel()
		// The next turn can start once the turn leaves the sessions, also after a panic.
		left := false
		leave := func() {
			if !left {
				left = true
				s.mu.Lock()
				delete(s.sessions, session.ID)
				if !run.Chat.UsesACP() {
					delete(s.connections, session.ID)
				}
				s.mu.Unlock()
				close(r.done)
			}
		}
		defer leave()
		code := 1
		var err error
		failure := guard.Run(task, func() {
			if run.Chat.Connection != nil {
				s.watchInput(ctx, r, run.ToolType, run.Chat.Connection)
			}
			code, err = agent.RunChat(ctx, s.store, session, *run)
			s.removeFirstMessage(session.ID)
		})
		started <- errors.Join(err, failure)
		latest, lookupErr := s.store.LatestRun(session.ID)
		var status history.RunStatus
		if lookupErr == nil && latest != nil {
			status = latest.Status
		}
		r.controlMu.Lock()
		r.finish(code, status, errors.Join(err, failure))
		r.controlMu.Unlock()
		if latest != nil && latest.ID == run.Chat.RunID && ctx.Err() == nil {
			s.schedulePush(r, *latest, 30*time.Second)
		}
		// finish freezes the queue. A closed view cannot cancel a queued send.
		if r.queued != 0 {
			complete := latest != nil && latest.ID == run.Chat.RunID && status == history.RunExited && latest.Detail == ""
			if complete && !r.delivering && code == 0 && err == nil && failure == nil && ctx.Err() == nil {
				err = s.sendQueued(ctx, r, run, leave)
				if err == nil {
					return
				}
				log.Printf("%s: cannot send the queued message: %v", task, err)
			}
			s.restoreQueued(r)
		}
		leave()
		if latest == nil || !status.Ended() {
			return
		}
		if err := guard.Run(task+" row log", func() {
			err := s.rebuildRows(context.Background(), *latest)
			if err != nil {
				log.Printf("%s: cannot write the row log: %v", task, err)
			}
		}); err != nil {
			log.Printf("%s: %v", task, err)
		}
	})
	return <-started
}

func (s *Server) sessionAttachment(ctx context.Context, conn *protocol.Conn, session history.Session, run *agent.Launch, notice string) func() {
	runContext, cancel := context.WithCancel(ctx)
	task := fmt.Sprintf("session %s: terminal", session.ID)
	r := &runningSession{id: session.ID, controls: make(chan agent.Control, 16), cancel: cancel, done: make(chan struct{}), terminal: terminal.New(run.Size), revision: 1, tool: run.Tool, toolID: run.ToolID, activity: activity{output: time.Now()}}
	r.received = func(id string, data []byte) { s.titleAfterReceipt(session.ID, id, data) }
	r.quiet = s.store.MarkQuiet
	r.terminal.LogRows()
	r.logRows = s.store.AppendRows
	r.settler = time.AfterFunc(settleTime, func() { guard.Run(task+" settle", func() { r.settleNow(false) }) })
	r.settler.Stop()
	s.mu.Lock()
	s.sessions[session.ID] = r
	s.mu.Unlock()
	launch := func() {
		s.wg.Add(1)
		guard.Go(task, func() {
			defer s.wg.Done()
			defer cancel()
			// The terminal leaves the sessions also after a panic in a step below. A
			// session that stays there cannot start a new terminal.
			defer func() {
				s.mu.Lock()
				delete(s.sessions, session.ID)
				s.mu.Unlock()
				close(r.done)
				s.compactLater()
			}()
			code := 1
			var err error
			failure := guard.Run(task, func() {
				s.watchInput(runContext, r, run.ToolType, nil)
				code, err = agent.Run(runContext, s.store, session, *run, r.controls, r.publish)
				s.removeFirstMessage(session.ID)
				// Each quiet flag must be final before the terminal leaves the sessions. A flag
				// that this cannot write keeps quiet 0.
				r.settler.Stop()
				err = errors.Join(err, r.settle(time.Now(), true), s.saveScreen(r), s.finishRows(r))
			})
			r.settler.Stop()
			// A run that failed before its start event has no recorded status.
			var status history.RunStatus
			if run, lookupErr := s.store.SessionRun(session.ID, r.run()); lookupErr == nil {
				status = run.Status
			}
			r.finish(code, status, errors.Join(err, failure))
		})
	}
	return func() { s.attach(conn, r, run.Size, launch, notice, false) }
}

// Session launches always use the server environment and its shell. A terminal runs the
// interactive shell in a PTY of the requested size, with the TERM of bbflow. A chat turn
// has no PTY. It gets the environment of the server as it is, so bbflow sets no TERM for
// it.
func prepareRun(request *protocol.Run, chat *agent.Chat) (*agent.Launch, error) {
	if request == nil || (chat == nil && !terminal.ValidSize(request.Size)) {
		return nil, errors.New("invalid new session request")
	}
	run := agent.Launch{Run: *request, Chat: chat}
	if err := plugin.ValidateCommand(run.Command); err != nil {
		return nil, err
	}
	workspace, err := expandWorkspace(run.Workspace)
	if err != nil {
		return nil, err
	}
	run.Workspace = workspace
	if run.Shell, run.Env, err = serverShell(); err != nil {
		return nil, err
	}
	if chat != nil {
		run.Env = os.Environ()
	}
	return &run, nil
}

// posixShell runs the shell text that a manifest or bbflow writes, such as
// models.command and the check of installed CLIs. Its syntax does not depend on the
// shell of the user.
const posixShell = "/bin/sh"

// terminalEnv returns the environment of the server with the TERM of a new terminal.
func terminalEnv() []string {
	return append(os.Environ(), "TERM=xterm-256color")
}

// serverShell resolves $SHELL, or /bin/sh when it is unset, and the environment of a
// new terminal.
func serverShell() (string, []string, error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	if !filepath.IsAbs(shell) && filepath.Base(shell) != shell {
		return "", nil, errors.New("SHELL must be an absolute path or a name on the server PATH")
	}
	path, err := exec.LookPath(shell)
	if err != nil {
		return "", nil, err
	}
	shell, err = filepath.Abs(path)
	if err != nil {
		return "", nil, err
	}
	return shell, terminalEnv(), nil
}

// run returns the ID of the run, or an empty string before its process starts.
func (r *runningSession) run() history.RunID {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.runID
}

func (s *Server) running(id history.SessionID) *runningSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

// resumeSession shows the latest terminal of a session, or the earlier terminal of
// runID. A view joins a live terminal. Other terminals show their saved final screen. A
// view of an earlier terminal never attaches to the live process, and the process
// continues.
func (s *Server) resumeSession(conn *protocol.Conn, id history.SessionID, runID history.RunID, size protocol.Size, screenOnly bool) {
	if !terminal.ValidSize(size) {
		viewError(conn, errors.New("terminal size must be 2–512 columns and 1–256 rows"))
		return
	}
	session, err := s.store.Session(id)
	if err != nil {
		viewError(conn, err)
		return
	}
	if isChat(session) {
		viewError(conn, errors.New("this session is a chat, which has no terminal; reload the page"))
		return
	}
	if r := s.running(id); r != nil && (runID == "" || runID == r.run()) {
		s.attach(conn, r, size, nil, "", screenOnly)
		return
	}
	run := session.Run
	if runID != "" {
		earlier, err := s.store.SessionRun(id, runID)
		if err != nil {
			viewError(conn, err)
			return
		}
		run = &earlier
	}
	status := string(protocol.StatusEnded)
	if run != nil {
		status, runID = string(run.Status), run.ID
	}
	if err = conn.Send(&pb.Event{Body: &pb.Event_Session{Session: &pb.OpenedSession{Session: string(id), Status: status}}}); err != nil {
		return
	}
	view, err := s.loadScreen(id, runID)
	if err != nil {
		viewError(conn, err)
		return
	}
	data, _ := view.Render(nil)
	if err = conn.Send(&pb.Event{Body: &pb.Event_Frame{Frame: &pb.Frame{Data: data, Size: protocol.WireSize(view.Size), Revision: 1, Full: true}}}); err != nil {
		return
	}
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	for {
		ack, err := conn.Receive()
		if err != nil {
			return
		}
		if ack.GetPing() != nil {
			conn.Send(&pb.Event{Body: &pb.Event_Pong{Pong: &pb.Empty{}}})
			continue
		}
		if ack.GetFrameAck() != 1 {
			viewError(conn, errors.New("expected frame acknowledgement"))
			return
		}
		conn.Send(&pb.Event{Body: &pb.Event_HistoryEnd{HistoryEnd: &pb.Empty{}}})
		return
	}
}

// setStartup records the state of the startup steps. Each view gets it at its next
// status check. See attach.
func (r *runningSession) setStartup(state protocol.StartupState, notice string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.startup, r.startupNotice = state, notice
	r.startupChange++
}

// bracketedPaste reports that the application of the terminal turned on bracketed paste.
func (r *runningSession) bracketedPaste() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.terminal != nil && r.terminal.BracketedPaste()
}

// Only one frame can be outstanding. Capture continues to update the emulator while the
// client renders. After acknowledgment, compare the latest state with the accepted
// baseline. A non-empty notice goes to this view in its session message.
func (s *Server) attach(conn *protocol.Conn, r *runningSession, size protocol.Size, launch func(), notice string, screenOnly bool) {
	a := r.subscribe(conn)
	if launch != nil {
		launch()
	}
	defer a.close()
	defer r.leave(a)
	if err := conn.Send(&pb.Event{Body: &pb.Event_Session{Session: &pb.OpenedSession{Session: string(r.id), Active: true, Shell: r.shell, Notice: protocol.WireText(notice)}}}); err != nil {
		return
	}
	// Each live view gets the session status now and after each change.
	var status protocol.SessionStatus
	sendStatus := func() error {
		if r.side {
			return nil
		}
		next := r.status(time.Now())
		if next == status || next == protocol.StatusEnded {
			return nil
		}
		status = next
		return conn.Send(&pb.Event{Body: &pb.Event_Status{Status: string(status)}})
	}
	if sendStatus() != nil {
		return
	}
	// A view gets the state of the startup steps while they wait, and each later change.
	// A view that joins after the steps ended gets no report of them.
	startupSent := func() int64 {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.startup == protocol.StartupWaiting {
			return 0
		}
		return r.startupChange
	}()
	sendStartup := func() error {
		r.mu.Lock()
		state, notice, change := r.startup, r.startupNotice, r.startupChange
		r.mu.Unlock()
		if change == startupSent {
			return nil
		}
		startupSent = change
		return conn.Send(&pb.Event{Body: &pb.Event_Startup{Startup: &pb.Startup{Status: string(state), Notice: protocol.WireText(notice)}}})
	}
	if sendStartup() != nil {
		return
	}
	// A side terminal fits each view that joins it. A session terminal keeps its size
	// until a view asks for another size.
	if launch == nil && r.side {
		r.control(a, protocol.TerminalControl{Type: "resize", Size: size})
	}
	incoming := make(chan *pb.Control, 16)
	readerDone := make(chan struct{})
	guard.Go(fmt.Sprintf("session %s: view reader", r.id), func() {
		defer close(readerDone)
		defer a.close()
		for {
			conn.SetReadDeadline(time.Now().Add(30 * time.Second))
			message, err := conn.Receive()
			if err != nil {
				return
			}
			select {
			case incoming <- message:
			case <-a.closed:
				return
			}
		}
	})
	defer func() { a.close(); <-readerDone }()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var previous *terminal.View
	var sent, acked int64
	var sentAt time.Time
	dirty := true
	for {
		if dirty && sent == acked && (previous == nil || time.Since(sentAt) >= 50*time.Millisecond) {
			var next *terminal.View
			// The deferred unlock keeps r.mu free after a panic of the emulator.
			revision, ended, exit := func() (int64, bool, *pb.Exit) {
				r.mu.Lock()
				defer r.mu.Unlock()
				// Each view gets the screen at the PTY size. A smaller view scrolls.
				if r.revision != sent || previous == nil {
					if screenOnly {
						next = r.terminal.KeyboardView()
					} else {
						next = r.terminal.View()
						next.TrimHistory()
					}
				}
				return r.revision, r.ended, r.exit
			}()
			if next != nil {
				data, full := next.Render(previous)
				if err := conn.Send(&pb.Event{Body: &pb.Event_Frame{Frame: &pb.Frame{Data: data, Size: protocol.WireSize(next.Size), Revision: revision, Full: full}}}); err != nil {
					return
				}
				// The first frame of a view has no earlier frame, and it is full.
				a.endsGesture = full || previous == nil || previous.Reports.Tracking != next.Reports.Tracking
				previous, sent, sentAt = next, revision, time.Now()
				a.pending = &next.Reports
			} else if ended {
				conn.Send(&pb.Event{Body: &pb.Event_Exit{Exit: exit}})
				return
			}
			dirty = false
		}
		select {
		case <-a.closed:
			return
		case <-a.changed:
			dirty = true
		case <-ticker.C:
			if sent != acked && time.Since(sentAt) > 30*time.Second {
				return
			}
			if sendStatus() != nil || sendStartup() != nil {
				return
			}
			// Combine output while a frame is outstanding. Render at most 20 times per second.
			if dirty && sent == acked {
				continue
			}
		case message := <-a.messages:
			if err := conn.Send(&pb.Event{Body: &pb.Event_InputAck{InputAck: message}}); err != nil {
				return
			}
		case control := <-incoming:
			switch b := control.Body.(type) {
			case *pb.Control_FrameAck:
				if b.FrameAck != sent || sent == acked {
					viewError(conn, errors.New("unexpected frame acknowledgement"))
					return
				}
				acked = sent
				a.shown, a.pending = a.pending, nil
				// The view sent the reports of its gesture before this acknowledgment.
				if a.endsGesture {
					a.buttons = 0
				}
				dirty = true
			case *pb.Control_Ping:
				if conn.Send(&pb.Event{Body: &pb.Event_Pong{Pong: &pb.Empty{}}}) != nil {
					return
				}
			case *pb.Control_Input, *pb.Control_Resize, *pb.Control_Signal, *pb.Control_Submit:
				if acked == 0 {
					viewError(conn, errors.New("terminal is not ready for input"))
					return
				}
				if submit, ok := b.(*pb.Control_Submit); ok {
					if r.side {
						viewError(conn, errors.New("a side terminal has no message editor"))
						return
					}
					input, err := s.terminalMessage(r, submit.Submit)
					if err != nil {
						viewError(conn, err)
						return
					}
					r.control(a, input)
				} else if in := control.GetInput(); in != nil {
					if len(in.Id) > 80 {
						return
					}
					r.control(a, protocol.TerminalControl{Type: "input", ID: in.Id, Data: in.Data, Report: in.Report})
				} else if resize := control.GetResize(); resize != nil {
					size, err := protocol.ReadSize(resize)
					if err != nil || !terminal.ValidSize(size) {
						viewError(conn, errors.New("terminal size must be 2–512 columns and 1–256 rows"))
						return
					}
					r.control(a, protocol.TerminalControl{Type: "resize", Size: size})
				} else if syscall.Signal(control.GetSignal()) == syscall.SIGINT {
					r.control(a, protocol.TerminalControl{Type: "signal", Signal: int(control.GetSignal())})
				}
			default:
				viewError(conn, errors.New("unsupported terminal control"))
				return
			}
		}
	}
}

func (s *Server) listSessions(filter history.SessionFilter) (protocol.SessionPage, error) {
	page, err := s.store.ListSessions(filter)
	if err != nil {
		return protocol.SessionPage{}, err
	}
	result := protocol.SessionPage{Sessions: make([]protocol.SessionInfo, 0, len(page.Sessions)), More: page.More, Totals: page.Totals}
	now := time.Now()
	for _, session := range page.Sessions {
		info := protocol.SessionInfo{ID: session.ID, ProjectID: session.ProjectID, ParentID: session.ParentID, Context: session.Context, Archived: session.Archived, Pinned: session.Pinned, Title: session.Title, AutoTitle: session.AutoTitle, Workspace: session.Workspace, Updated: session.Updated, Status: s.sessionStatus(session.Session, now), Preparation: session.Preparation, Worktree: session.Worktree}
		if session.Run != nil {
			info.RunStatus = session.Run.Status
		}
		if r := s.running(session.ID); r != nil {
			r.mu.Lock()
			info.Viewers = len(r.clients)
			r.mu.Unlock()
		}
		result.Sessions = append(result.Sessions, info)
	}
	return result, nil
}

// archiveSession archives or restores a session. Archive of a top-level session also
// archives its sub-sessions. members are the sub-sessions that the user confirmed. Nil
// confirms none. See history.Store.SetSessionArchived for the rules.
func (s *Server) archiveSession(id history.SessionID, archived bool, members []history.SessionID) error {
	// Serialize archive changes with launch to prevent a race with a new PTY or worktree.
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	ids, err := s.store.SetSessionArchived(id, archived, func(id history.SessionID) bool { return s.running(id) != nil }, members)
	if err != nil || !archived {
		return err
	}
	// An archived session keeps no side terminal or agent.
	for _, id := range ids {
		s.closeConnection(id)
		if _, err = s.stopSide(id, ""); err != nil {
			return err
		}
	}
	return nil
}

// stopSession ends a terminal, chat turn or idle ACP agent. With members, it stops a family:
// id is a top-level session, and members are the sessions of its family that the client
// listed. They can include id. Every member must be id or a sub-session of id, or
// nothing stops. Other live sessions of the family and side terminals continue.
func (s *Server) stopSession(id history.SessionID, members []history.SessionID) (bool, error) {
	return s.stopRun(id, members, "")
}

func (s *Server) stopRun(id history.SessionID, members []history.SessionID, expected history.RunID) (bool, error) {
	if expected != "" && members != nil {
		return false, errors.New("a family stop cannot name a run")
	}
	family := members != nil
	if family {
		if err := s.checkFamily(id, members); err != nil {
			return false, err
		}
	} else {
		members = []history.SessionID{id}
	}
	closed := false
	var stopping []*runningSession
	for _, member := range members {
		if r := s.running(member); r != nil && !slices.Contains(stopping, r) {
			if expected != "" && r.run() != expected {
				return false, nil
			}
			r.cancel()
			stopping = append(stopping, r)
		} else if r == nil && expected == "" {
			s.launchMu.Lock()
			if s.running(member) == nil && s.closeConnection(member) {
				closed = true
			}
			s.launchMu.Unlock()
		}
	}
	if !family && len(stopping) == 0 {
		if _, err := s.store.Session(id); err != nil {
			return false, err
		}
	}
	deadline := time.After(10 * time.Second)
	for _, r := range stopping {
		select {
		case <-r.done:
		case <-deadline:
			if family {
				return false, errors.New("a session of this family has not finished stopping")
			}
			return false, errors.New("session has not finished stopping")
		}
	}
	return closed || len(stopping) > 0, nil
}

// checkFamily reports an error unless id is a top-level session and each member is id or
// a sub-session of id.
func (s *Server) checkFamily(id history.SessionID, members []history.SessionID) error {
	root, err := s.store.Session(id)
	if err != nil {
		return err
	}
	if root.ParentID != "" {
		return errors.New("a family stop needs a top-level session")
	}
	for _, member := range members {
		if member == id {
			continue
		}
		session, err := s.store.Session(member)
		if err != nil {
			return err
		}
		if session.ParentID != id {
			return errors.New("a session to stop is not in this family")
		}
	}
	return nil
}
