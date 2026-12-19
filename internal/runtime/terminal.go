package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// Control associates an input receipt with the view that sent the input. Submit tells
// that the input is a send of the message editor, which ends with its Enter.
type Control struct {
	protocol.TerminalControl
	Ack    func(error)
	Submit bool
}

// enterPause is the time between the text of a send and its Enter. See submit in runPTY.
var enterPause = 100 * time.Millisecond

// Launch adds server-owned shell settings to a session request. Tool, ToolID, Choices,
// Inputs, Continues, and Handoff describe the run in its start event. Startup holds the
// startup steps of the plugin of the tool, or nil.
type Launch struct {
	protocol.Run
	Shell     string
	Env       []string
	Tool      string                    // The tool name, or Shell.
	ToolType  plugin.ID                 // The plugin of this launch, independent of the saved tool ID.
	ToolID    string                    // The tool ID of Settings, or empty for Shell.
	Choices   history.Choices           // The model, the effort, and the permission mode of the command.
	Inputs    map[plugin.InputID]string // The values of the launch inputs of the plugin.
	Continues history.RunID             // The previous run of the same session, for a new terminal.
	Handoff   string                    // The handoff folder that bbflow wrote for a new terminal.
	Chat      *Chat                     // A chat turn, which runs with RunChat, or nil for a terminal.
	// Before runs after the run starts and before the startup command goes to the PTY. An
	// error stops the launch, and the command does not go out. After runs after the write
	// of the command, with its error. Both can be nil. The server uses them to record a
	// first message that the command passes to the agent. A chat turn runs them around
	// the start of its process, and a Codex or ACP turn around the write of its prompt.
	Before  func() error
	After   func(error)
	Startup *Startup
}

// recording commits terminal events and run states. save also commits the run event of
// the state. A side terminal keeps nothing. A quiet input is not a recency event, see
// history.Store.AppendQuiet.
type recording struct {
	append func(kind history.EventKind, data []byte, text string, quiet bool) (history.Event, error)
	save   func(*history.Run) error
}

// Run owns an agent PTY on the server. Terminal controls arrive from the client. The
// server commits original output before emulation and input before delivery.
func Run(ctx context.Context, store *history.Store, session history.Session, request Launch, controls <-chan Control, publish func(history.Event) ([]byte, error)) (int, error) {
	run, err := store.NewRun(session.ID)
	if err != nil {
		return 1, err
	}
	record := recording{
		append: func(kind history.EventKind, data []byte, text string, quiet bool) (history.Event, error) {
			if quiet {
				return store.AppendQuiet(session.ID, run.ID, kind, data, text)
			}
			return store.Append(session.ID, run.ID, kind, data, text)
		},
		save: store.SaveRun,
	}
	return runPTY(ctx, record, run, filepath.Dir(store.Path), session, request, controls, publish)
}

// Side owns the PTY of a side terminal: an interactive shell for ad hoc work in the
// session workspace. It keeps no events or run in the archive. The server emulator gets
// the events in the same order as for a recorded run.
func Side(ctx context.Context, dataDir string, session history.Session, request Launch, controls <-chan Control, publish func(history.Event) ([]byte, error)) (int, error) {
	record := recording{
		append: func(kind history.EventKind, data []byte, text string, quiet bool) (history.Event, error) {
			return history.Event{SessionID: session.ID, Kind: kind, Data: data}, nil
		},
		save: func(*history.Run) error { return nil },
	}
	request.Command, request.Tool, request.ToolID, request.Continues, request.Handoff = "", "", "", "", ""
	request.Inputs, request.Choices, request.Before, request.After, request.Startup = nil, history.Choices{}, nil, nil, nil
	return runPTY(ctx, record, &history.Run{SessionID: session.ID}, dataDir, session, request, controls, publish)
}

func runPTY(ctx context.Context, record recording, run *history.Run, dataDir string, session history.Session, request Launch, controls <-chan Control, publish func(history.Event) ([]byte, error)) (exit int, failure error) {
	command := []string{request.Shell, "-i"}
	size := &pty.Winsize{Rows: request.Size.Rows, Cols: request.Size.Cols}
	// Commit and publish in the same order, including concurrent output and resize.
	// The server emulator must see the same ordering as durable reconstruction.
	var eventMu sync.Mutex
	var writeMu sync.Mutex
	var tty *os.File
	var cmd *exec.Cmd
	// outputDone and childDone are nil before their goroutines start. outputDone is nil
	// again after the control loop took its value. reaped tells that the loop took the
	// value of childDone.
	var outputDone, childDone chan error
	reaped := false
	// An interactive shell gives its foreground job a separate process group.
	// Remember that group through shutdown even if the shell exits first.
	groups := map[int]bool{}
	task := fmt.Sprintf("session %s: terminal", session.ID)
	write := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		tty.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_, err := tty.Write(data)
		return err
	}
	appendEvent := func(kind history.EventKind, data []byte, text string, quiet bool) error {
		eventMu.Lock()
		defer eventMu.Unlock()
		event, err := record.append(kind, data, text, quiet)
		if err == nil && (kind == history.EventStart || kind == history.EventResize || kind == history.EventOutput) {
			responses, renderErr := publish(event)
			if renderErr != nil {
				return renderErr
			}
			if len(responses) > 0 {
				if _, err = record.append(history.EventTerminalResponse, responses, "", false); err == nil {
					err = write(responses)
				}
			}
		}
		return err
	}
	// The run row and its run event are one commit. See history.Store.SaveRun.
	status := func() error {
		eventMu.Lock()
		defer eventMu.Unlock()
		return record.save(run)
	}
	// This function closes the PTY at each return. It also keeps a panic below, for
	// example in publish, in this terminal: the process groups end, the reader of the PTY
	// ends, and the run is recorded as failed. Without this, the panic ends the server, or
	// the run stays live in the archive and its process stays without a reader.
	defer func() {
		cause := recover()
		if cause != nil {
			log.Printf("%s: panic: %v\n%s", task, cause, debug.Stack())
			// Read the foreground group before the PTY closes.
			if tty != nil {
				if group := foregroundGroup(tty); group > 0 {
					groups[group] = true
				}
			}
			for group := range groups {
				syscall.Kill(-group, syscall.SIGKILL)
			}
		}
		if tty != nil {
			// The close ends the reader. It also lets a process with unread output end.
			tty.Close()
		}
		if cause == nil {
			return
		}
		// The reader ends before the run is recorded, so no event comes after the return.
		if outputDone != nil {
			<-outputDone
		}
		if cmd != nil && cmd.Process != nil && !reaped {
			exited := childDone
			if exited == nil {
				exited = make(chan error, 1)
				guard.Go(task+" exit", func() { exited <- cmd.Wait() })
			}
			select {
			case <-exited:
			case <-time.After(3 * time.Second):
				log.Printf("%s: the process did not end in 3 seconds after SIGKILL", task)
			}
		}
		run.Status, run.Ended = history.RunFailed, history.Now()
		run.Detail = task + " failed with an internal error; server.log has the details"
		exit, failure = 1, errors.Join(errors.New(run.Detail), status())
	}()
	start := map[string]any{"command": command, "startupCommand": request.Command, "workspace": session.Workspace, "cols": size.Cols, "rows": size.Rows}
	for key, value := range map[string]string{"tool": request.Tool, "continues": string(request.Continues), "handoff": request.Handoff} {
		if value != "" {
			start[key] = value
		}
	}
	// The empty tool ID is Shell, so the event always has the key. A new terminal selects
	// the tool of the latest terminal by this ID, and the values of its inputs.
	start["toolId"] = request.ToolID
	start["choices"] = request.Choices
	if len(request.Inputs) > 0 {
		start["inputs"] = request.Inputs
	}
	metadata, _ := json.Marshal(start)
	if err := appendEvent(history.EventStart, metadata, "", false); err != nil {
		run.Status, run.Ended, run.Detail = history.RunFailed, history.Now(), err.Error()
		return 1, errors.Join(err, status())
	}
	cmd = exec.Command(command[0], command[1:]...)
	cmd.Dir = session.Workspace
	// Inherit the server's environment and normal interactive shell startup.
	cmd.Env = append(request.Env, "BBFLOW_SESSION="+string(session.ID), "BBFLOW_DIR="+dataDir)
	tty, err := pty.StartWithSize(cmd, size)
	if err != nil {
		run.Status, run.Ended, run.Detail = history.RunFailed, history.Now(), err.Error()
		return 1, errors.Join(err, status())
	}
	groups[cmd.Process.Pid] = true
	// Register the PTY with Go's poller to enable write deadlines. Then a close can
	// interrupt a read, even when a descendant retains the slave.
	fd, err := unix.FcntlInt(tty.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	tty.Close()
	if err == nil {
		err = syscall.SetNonblock(fd, true)
	}
	if err != nil {
		if fd >= 0 {
			syscall.Close(fd)
		}
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		cmd.Wait()
		run.Status, run.Ended, run.Detail = history.RunFailed, history.Now(), err.Error()
		return 1, errors.Join(err, status())
	}
	tty = os.NewFile(uintptr(fd), "bbflow-pty")
	run.PID, run.Status = cmd.Process.Pid, history.RunRunning
	failures := make(chan error, 4)
	report := func(err error) {
		if err != nil {
			select {
			case failures <- err:
			default:
			}
		}
	}
	report(status())
	// submit records and writes the input of a send, which ends with its Enter: a send of
	// the message editor, or a line of a startup step. It writes the Enter alone after a
	// pause, as a person types it. Some CLIs do not submit a text when they read its Enter
	// in the same read. The control loop waits during the pause, so no other input comes
	// between them. After a failed write of the text, it writes no Enter. ready, when it
	// is not nil, runs before each write, and its error stops the send.
	submit := func(data []byte, ready func() error) error {
		parts := [][]byte{data}
		if len(data) > 1 && data[len(data)-1] == '\r' {
			parts = [][]byte{data[:len(data)-1], data[len(data)-1:]}
		}
		for i, part := range parts {
			if i > 0 {
				time.Sleep(enterPause)
			}
			if ready != nil {
				if err := ready(); err != nil {
					return err
				}
			}
			if err := appendEvent(history.EventInput, part, "", false); err != nil {
				return err
			}
			if err := write(part); err != nil {
				return err
			}
		}
		return nil
	}
	// A startup step types only while a program other than the shell is the foreground
	// job. The shell is the leader of its process group. Each write of a step goes to the
	// foreground job of its first write, so that an Enter after the pause never goes to
	// the shell or to another program.
	steps := newStartup(request.Startup, request.Tool, func(data []byte) error {
		target := foregroundGroup(tty)
		written := false
		err := submit(data, func() error {
			if group := foregroundGroup(tty); group <= 0 || group == cmd.Process.Pid || group != target {
				if written {
					return errLeftAfterText
				}
				return errNotForeground
			}
			written = true
			return nil
		})
		if !errors.Is(err, errLeftAfterText) && !errors.Is(err, errNotForeground) {
			report(err)
		}
		return err
	}, func() bool {
		group := foregroundGroup(tty)
		return group > 0 && group != cmd.Process.Pid
	})
	outputDone = make(chan error, 1)
	ended := outputDone
	guard.Go(task+" output", func() {
		var result error
		defer func() { ended <- result }()
		// A panic in the reader, for example in publish, is a failure of the capture. The
		// control loop then ends the process and records the run as failed.
		failure := guard.Run(task+" output", func() {
			parser := &history.Text{}
			buf := make([]byte, 16384)
			for {
				n, err := tty.Read(buf)
				if n > 0 {
					text := parser.Push(buf[:n])
					if result = appendEvent(history.EventOutput, buf[:n], text, false); result != nil {
						report(fmt.Errorf("record terminal output: %w", result))
						return
					}
					steps.push(text)
				}
				if err != nil {
					if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.EIO) && !errors.Is(err, os.ErrClosed) {
						result = err
						report(err)
					}
					return
				}
			}
		})
		if failure != nil {
			result = failure
			report(failure)
		}
		if result != nil {
			// The control loop now ends the process. On macOS, a process that ends with
			// unread output in the PTY waits until a reader takes that output. Thus read
			// the rest without a record, until the PTY ends or closes.
			io.Copy(io.Discard, tty)
		}
	})
	childDone = make(chan error, 1)
	exited := childDone
	guard.Go(task+" exit", func() { exited <- cmd.Wait() })
	// This is the user's explicit first shell command. It is separate from the composer
	// draft. Record it before delivery, once per launch. Never replay it on reconnect or
	// restart.
	if request.Command != "" {
		input := []byte(request.Command + "\r")
		var err error
		if request.Before != nil {
			err = request.Before()
		}
		if err == nil {
			if err = appendEvent(history.EventInput, input, "", false); err == nil {
				err = write(input)
			}
		}
		if request.After != nil {
			request.After(err)
		}
		report(err)
		if err == nil {
			steps.begin()
		}
	}
	var waitErr, captureErr error
	var deadline <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	stopping := false
	signalOwned := func(sig syscall.Signal) {
		if group := foregroundGroup(tty); group > 0 {
			groups[group] = true
		}
		for group := range groups {
			syscall.Kill(-group, sig)
		}
	}
	stop := func(sig syscall.Signal) {
		signalOwned(sig)
		if !stopping {
			stopping = true
			timer = time.NewTimer(2 * time.Second)
			deadline = timer.C
		}
	}
wait:
	for {
		select {
		case waitErr = <-childDone:
			reaped = true
			break wait
		case err := <-failures:
			captureErr = errors.Join(captureErr, err)
			stop(syscall.SIGKILL)
		case <-deadline:
			signalOwned(syscall.SIGKILL)
			deadline = nil
		case <-ctx.Done():
			stop(syscall.SIGHUP)
			ctx = context.Background()
		case <-steps.done():
			steps.advance()
		case <-steps.expired():
			steps.timeout()
		case control, ok := <-controls:
			if !ok {
				stop(syscall.SIGHUP)
				controls = nil
				continue
			}
			switch control.Type {
			case "input":
				// Input of the user ends the startup steps before it goes to the PTY. A
				// focus report or a mouse report of a view is quiet, and it ends nothing.
				if !control.Report {
					steps.cancel()
				}
				var err error
				if control.Submit {
					// The Enter goes to the foreground job of the text. A send in the
					// shell works while the shell keeps the terminal.
					target := foregroundGroup(tty)
					err = submit(control.Data, func() error {
						if foregroundGroup(tty) != target {
							return errLeftAfterText
						}
						return nil
					})
				} else if err = appendEvent(history.EventInput, control.Data, "", control.Report); err == nil {
					err = write(control.Data)
				}
				if control.Ack != nil {
					control.Ack(err)
				}
				// A send without its Enter has an uncertain receipt. The terminal goes on.
				if !errors.Is(err, errLeftAfterText) {
					report(err)
				}
			case "resize":
				if size.Rows == control.Size.Rows && size.Cols == control.Size.Cols {
					// A new view gets the server's current screen. Reattachment at the same size must
					// not cause fresh application output.
					continue
				}
				size = &pty.Winsize{Rows: control.Size.Rows, Cols: control.Size.Cols}
				data, _ := json.Marshal(control.Size)
				report(appendEvent(history.EventResize, data, "", false))
				// The PTY notifies its foreground process when dimensions change.
				report(resize(tty, size))
			case "signal":
				steps.cancel()
				if syscall.Signal(control.Signal) == syscall.SIGINT {
					group := foregroundGroup(tty)
					if group <= 0 {
						group = cmd.Process.Pid
					}
					syscall.Kill(-group, syscall.SIGINT)
				}
			}
		}
	}
	// End the launched command group and any foreground shell job. This PTY lifetime does
	// not control programs that deliberately detach into other sessions.
	signalOwned(syscall.SIGKILL)
	select {
	case err := <-outputDone:
		captureErr = errors.Join(captureErr, err)
	case <-time.After(3 * time.Second):
		tty.Close()
		captureErr = errors.Join(captureErr, errors.New("timed out draining terminal output"), <-outputDone)
	}
	outputDone = nil
	for len(failures) > 0 {
		captureErr = errors.Join(captureErr, <-failures)
	}
	run.Status, run.Ended = history.RunExited, history.Now()
	if stopping {
		run.Status = history.RunStopped
	}
	if captureErr != nil {
		run.Status, run.Detail = history.RunFailed, captureErr.Error()
	} else if waitErr != nil {
		run.Detail = waitErr.Error()
	}
	code := cmd.ProcessState.ExitCode()
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		code = 128 + int(ws.Signal())
	}
	return code, errors.Join(captureErr, status())
}

func resize(tty *os.File, size *pty.Winsize) error {
	// File.Fd changes pollable descriptors to blocking mode. Use the raw connection to
	// resize and preserve interruptible reads and write deadlines.
	connection, err := tty.SyscallConn()
	if err != nil {
		return err
	}
	var ioctlErr error
	err = connection.Control(func(fd uintptr) {
		ioctlErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: size.Rows, Col: size.Cols, Xpixel: size.X, Ypixel: size.Y})
	})
	return errors.Join(err, ioctlErr)
}

// The errors of a write when the CLI is no longer the foreground job: of a startup step,
// and of the Enter of a send.
var (
	errNotForeground = errors.New("the CLI is not the foreground job of the terminal, so bbflow wrote nothing")
	errLeftAfterText = errors.New("the program of the terminal changed after bbflow typed the text, so bbflow did not write the Enter; the terminal can show the text")
)

// Query through SyscallConn so the PTY stays registered with the poller.
func foregroundGroup(tty *os.File) int {
	connection, err := tty.SyscallConn()
	if err != nil {
		return 0
	}
	group := 0
	connection.Control(func(fd uintptr) { group, _ = unix.IoctlGetInt(int(fd), unix.TIOCGPGRP) })
	return group
}
