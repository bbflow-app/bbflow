package runtime

import (
	"bufio"
	"bytes"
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

	"bbflow/internal/acp"
	"bbflow/internal/guard"
	"bbflow/internal/history"
)

// Chat makes a launch a chat turn, which runs its CLI without a PTY. See RunChat.
type Chat struct {
	// RunID links the pending message to this turn at the send attempt.
	RunID history.RunID
	// ACP is the turn of a CLI with the ACP protocol, or nil for the print mode.
	ACP *acp.Turn
	// Version is the version of bbflow, which an ACP turn sends to the CLI.
	Version string
	// Started runs after the start of the process, with its error. It can be nil.
	Started func(error)
}

// UsesACP tells that a launch is a chat turn of a CLI with the ACP protocol. It is false
// for a nil chat.
func (c *Chat) UsesACP() bool { return c != nil && c.ACP != nil }

// chatPiece is the most bytes of one stdin, stdout, or stderr event. A longer line takes
// more than one event, so that bbflow query can read the data of each event.
const chatPiece = 1 << 20

// chatMessage is the largest ACP message that a turn handles. The recording keeps a
// longer line.
const chatMessage = 64 << 20

// chatExitWait limits the wait for an ACP CLI to end after its turn. chatWriteWait limits
// a write to the standard input of an ACP CLI.
var (
	chatExitWait  = 5 * time.Second
	chatWriteWait = 10 * time.Second
)

// RunChat runs one chat turn. It starts the startup command of the turn with Shell -c,
// without a PTY, in a process group of its own. It records each line that the CLI writes
// to its standard output and its standard error. A print mode CLI reads its standard
// input from the null device. In an ACP turn, bbflow is the ACP client: it records each
// line that it writes to the standard input of the CLI before the write, and each line of
// the CLI before it handles the line. The turn ends when the CLI answers the prompt.
// Then RunChat closes the standard input of the CLI, and it stops a CLI that does not end
// within chatExitWait. The end of ctx stops the turn with SIGHUP, and with SIGKILL after
// two seconds.
func RunChat(ctx context.Context, store *history.Store, session history.Session, request Launch) (exit int, failure error) {
	protocol := history.ChatPrint
	if request.Chat.UsesACP() {
		protocol = history.ChatACP
	}
	run, err := store.NewChatRun(session.ID, protocol, request.ToolID, request.Tool, request.Choices)
	if err != nil {
		return 1, err
	}
	request.Chat.RunID = run.ID
	task := fmt.Sprintf("session %s: chat turn", session.ID)
	record := func(kind history.EventKind, data []byte) error {
		_, err := store.Append(session.ID, run.ID, kind, data, "")
		return err
	}
	status := func() error { return store.SaveRun(run) }
	var cmd *exec.Cmd
	var files []*os.File
	// A panic below ends only this turn: the process group ends, the pipes close, and the
	// run is recorded as failed.
	defer func() {
		cause := recover()
		if cause == nil {
			return
		}
		log.Printf("%s: panic: %v\n%s", task, cause, debug.Stack())
		if cmd != nil && cmd.Process != nil {
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		for _, file := range files {
			file.Close()
		}
		run.Status, run.Ended = history.RunFailed, history.Now()
		run.Detail = task + " failed with an internal error; server.log has the details"
		exit, failure = 1, errors.Join(errors.New(run.Detail), status())
	}()
	fail := func(err error) (int, error) {
		for _, file := range files {
			file.Close()
		}
		run.Status, run.Ended, run.Detail = history.RunFailed, history.Now(), err.Error()
		return 1, errors.Join(err, status())
	}
	command := []string{request.Shell, "-c", request.Command}
	start := map[string]any{"command": command, "chat": protocol, "workspace": session.Workspace, "toolId": request.ToolID, "choices": request.Choices}

	for key, value := range map[string]string{"tool": request.Tool, "continues": string(request.Continues), "handoff": request.Handoff} {
		if value != "" {
			start[key] = value
		}
	}
	if len(request.Inputs) > 0 {
		start["inputs"] = request.Inputs
	}
	metadata, _ := json.Marshal(start)
	if err = record(history.EventStart, metadata); err != nil {
		return fail(err)
	}
	cmd = exec.Command(command[0], command[1:]...)
	cmd.Dir = session.Workspace
	cmd.Env = append(request.Env, "BBFLOW_SESSION="+string(session.ID), "BBFLOW_DIR="+filepath.Dir(store.Path))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The pipes are files of their own, so that Wait does not close the ends that the
	// readers use, and a close interrupts a read.
	pipe := func() (*os.File, *os.File, error) {
		r, w, err := os.Pipe()
		if err == nil {
			files = append(files, r, w)
		}
		return r, w, err
	}
	stdout, childOut, err := pipe()
	if err != nil {
		return fail(err)
	}
	stderr, childErr, err := pipe()
	if err != nil {
		return fail(err)
	}
	cmd.Stdout, cmd.Stderr = childOut, childErr
	var stdin, childIn *os.File
	if request.Chat.ACP != nil {
		if childIn, stdin, err = pipe(); err != nil {
			return fail(err)
		}
		cmd.Stdin = childIn
	}
	// The command of the print mode has the message, so the start of the process is its
	// delivery. An ACP turn sends the message later, in session/prompt. See Launch.
	acpTurn := request.Chat.ACP != nil
	if request.Before != nil && !acpTurn {
		if err = request.Before(); err != nil {
			return fail(err)
		}
	}
	err = cmd.Start()
	if request.After != nil && !acpTurn {
		request.After(err)
	}
	if request.Chat.Started != nil {
		request.Chat.Started(err)
	}
	if err != nil {
		return fail(err)
	}
	for _, file := range []*os.File{childOut, childErr, childIn} {
		if file != nil {
			file.Close()
		}
	}
	group := cmd.Process.Pid
	run.PID, run.Status = group, history.RunRunning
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
	var client *acp.Client
	// After a stop, the input of the CLI is closed, and the client records and writes no
	// other message. inputMu orders the record of a message and the close.
	var inputMu sync.Mutex
	inputClosed := false
	closeInput := func() {
		inputMu.Lock()
		defer inputMu.Unlock()
		inputClosed = true
		stdin.Close()
	}
	if acpTurn {
		client = acp.NewClient(func(line []byte) error {
			// The lock covers the check and the record, not the write. A close at a stop
			// then interrupts a write that a full pipe blocks.
			inputMu.Lock()
			if inputClosed {
				inputMu.Unlock()
				return errors.New("the turn stopped")
			}
			data := append(bytes.Clone(line), '\n')
			if err := record(history.EventStdin, data); err != nil {
				inputMu.Unlock()
				report(err)
				return err
			}
			inputMu.Unlock()
			stdin.SetWriteDeadline(time.Now().Add(chatWriteWait))
			_, err := stdin.Write(data)
			return err
		})
	}
	var readers sync.WaitGroup
	readers.Add(2)
	guard.Go(task+" stdout", func() {
		defer readers.Done()
		var each func([]byte)
		if client != nil {
			defer client.End()
			each = client.Receive
		}
		report(readLines(stdout, func(data []byte) error { return record(history.EventStdout, data) }, each))
	})
	guard.Go(task+" stderr", func() {
		defer readers.Done()
		report(readLines(stderr, func(data []byte) error { return record(history.EventStderr, data) }, nil))
	})
	var turnDone chan error
	if client != nil {
		turnDone = make(chan error, 1)
		turn := *request.Chat.ACP
		turn.Dir = session.Workspace
		guard.Go(task+" ACP", func() { turnDone <- client.Turn(turn, request.Chat.Version, request.Before, request.After) })
	}
	exited := make(chan error, 1)
	guard.Go(task+" exit", func() { exited <- cmd.Wait() })
	var waitErr, captureErr, turnErr error
	var deadline <-chan time.Time
	stopping := false
wait:
	for {
		select {
		case waitErr = <-exited:
			break wait
		case err := <-failures:
			captureErr = errors.Join(captureErr, err)
			syscall.Kill(-group, syscall.SIGKILL)
		case turnErr = <-turnDone:
			// The CLI ends when its input closes.
			turnDone = nil
			closeInput()
			if deadline == nil {
				deadline = time.After(chatExitWait)
			}
		case <-deadline:
			syscall.Kill(-group, syscall.SIGKILL)
			deadline = nil
		case <-ctx.Done():
			stopping = true
			// A CLI that ignores SIGHUP can still answer. The turn sends it nothing more.
			if client != nil {
				client.End()
				closeInput()
			}
			syscall.Kill(-group, syscall.SIGHUP)
			deadline = time.After(2 * time.Second)
			ctx = context.Background()
		}
	}
	// End the rest of the process group. A process outside the group can keep a pipe
	// open, so the readers get a time limit.
	syscall.Kill(-group, syscall.SIGKILL)
	if stdin != nil {
		stdin.Close()
	}
	read := make(chan struct{})
	guard.Go(task+" readers", func() { readers.Wait(); close(read) })
	select {
	case <-read:
	case <-time.After(3 * time.Second):
		stdout.Close()
		stderr.Close()
		<-read
		captureErr = errors.Join(captureErr, errors.New("timed out reading the output of the CLI"))
	}
	stdout.Close()
	stderr.Close()
	if turnDone != nil {
		turnErr = <-turnDone
	}
	for len(failures) > 0 {
		captureErr = errors.Join(captureErr, <-failures)
	}
	run.Status, run.Ended = history.RunExited, history.Now()
	if stopping {
		run.Status = history.RunStopped
	}
	switch {
	case captureErr != nil:
		run.Status, run.Detail = history.RunFailed, captureErr.Error()
	case turnErr != nil && !stopping:
		run.Detail = turnErr.Error()
	case waitErr != nil:
		run.Detail = waitErr.Error()
	}
	code := cmd.ProcessState.ExitCode()
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		code = 128 + int(ws.Signal())
	}
	return code, errors.Join(captureErr, status())
}

// readLines reads r to its end. It records each line with its line end, in pieces of at
// most chatPiece bytes. When line is not nil, it gets each whole line without its line
// end, up to chatMessage bytes. A failed record stops the read.
func readLines(r io.Reader, record func([]byte) error, line func([]byte)) error {
	reader := bufio.NewReaderSize(r, chatPiece)
	var whole []byte
	long := false
	for {
		piece, err := reader.ReadSlice('\n')
		if len(piece) > 0 {
			if err := record(bytes.Clone(piece)); err != nil {
				return fmt.Errorf("record the output of the CLI: %w", err)
			}
			if line != nil && !long {
				if long = len(whole)+len(piece) > chatMessage; long {
					whole = nil
				} else {
					whole = append(whole, piece...)
				}
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if line != nil && !long && len(whole) > 0 {
			line(bytes.TrimRight(whole, "\r\n"))
		}
		whole, long = nil, false
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, os.ErrClosed) {
				return nil
			}
			return err
		}
	}
}
