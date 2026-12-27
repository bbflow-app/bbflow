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
	"bbflow/internal/protocol"
)

// Chat makes a launch a chat turn, which runs its CLI without a PTY. See RunChat.
type Chat struct {
	Connection        *Connection
	RequireConnection bool
	// RunID links the pending message to this turn at the send attempt.
	RunID history.RunID
	Codex *CodexTurn
	ACP   *acp.Turn
	// Claude is one stream-json user message, without the line ending.
	Claude string
	// ClaudeLimit receives usage in percent and a reset time in Unix seconds.
	ClaudeLimit func(kind string, used float64, reset int64)
	// Version is the version of bbflow, which a chat client sends to the CLI.
	Version string
	// Started runs after the start of the process, with its error. It can be nil.
	Started func(error)
}

// UsesACP tells that a launch is a chat turn of a CLI with the ACP protocol. It is false
// for a nil chat.
func (c *Chat) UsesACP() bool { return c != nil && c.ACP != nil }

func (c *Chat) Interactive() bool {
	return c != nil && (c.ACP != nil || c.Claude != "" || c.Codex != nil)
}

// chatPiece is the most bytes of one stdin, stdout, or stderr event. A longer line takes
// more than one event, so that bbflow query can read the data of each event.
const chatPiece = 1 << 20

// chatMessage is the largest agent message that a turn handles. The recording keeps a
// longer line.
const chatMessage = 64 << 20

// chatExitWait limits the wait for an agent to exit after a turn.
// chatWriteWait limits a write to its standard input.
var (
	chatExitWait  = 5 * time.Second
	chatWriteWait = 10 * time.Second
)

// RunChat runs one chat turn. It starts the startup command of the turn with Shell -c,
// without a PTY, in a process group of its own. It records each line that the CLI writes
// to its standard output and its standard error. For interactive chat, it records
// each input line before the write and each output line before handling it.
// Only ACP can reuse the process.
// Stop asks Codex or an ACP agent to cancel before terminating the process group.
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
	// A process can outlive a turn. Only the server can supply a connection.
	var proc *chatProcess
	keep := false
	defer func() {
		if proc != nil && !keep {
			select {
			case <-proc.done:
			default:
				proc.close()
			}
		}
	}()
	conn := request.Chat.Connection
	if conn != nil {
		proc = conn.get()
		if proc != nil && !conn.Matches(request, session.Workspace) {
			proc.close()
			proc = nil
		}
	}
	if proc == nil {
		if request.Chat.RequireConnection {
			return fail(errors.New("the agent disconnected and cannot resume this chat. Check the handoff before sending again"))
		}
		cmd = exec.Command(command[0], command[1:]...)
		cmd.Dir = session.Workspace
		cmd.Env = append(request.Env, "BBFLOW_SESSION="+string(session.ID), "BBFLOW_DIR="+filepath.Dir(store.Path))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		pipe := func() (*os.File, *os.File, error) {
			r, w, e := os.Pipe()
			if e == nil {
				files = append(files, r, w)
			}
			return r, w, e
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
		if request.Chat.Interactive() {
			if childIn, stdin, err = pipe(); err != nil {
				return fail(err)
			}
			cmd.Stdin = childIn
		}
		if !request.Chat.UsesACP() && request.Chat.Codex == nil && request.Before != nil {
			if err = request.Before(); err != nil {
				return fail(err)
			}
		}
		err = cmd.Start()
		if request.After != nil && !request.Chat.UsesACP() && request.Chat.Codex == nil && (err != nil || request.Chat.Claude == "") {
			request.After(err)
		}
		if err != nil {
			if request.Chat.Started != nil {
				request.Chat.Started(err)
			}
			return fail(err)
		}
		for _, file := range []*os.File{childOut, childErr, childIn} {
			if file != nil {
				file.Close()
			}
		}
		proc = &chatProcess{store: store, sid: session.ID, run: run.ID, latest: run.ID, tool: request.ToolID, stdin: stdin, cmd: cmd, done: make(chan struct{})}
		if request.Chat.UsesACP() {
			proc.client = acp.NewClient(proc.writeOrKill)
			proc.live = proc.client
		} else if stdin != nil {
			approvals := &pipeApprovals{ctx: ctx, write: proc.writeOrKill, closeInput: stdin.Close}
			if request.Chat.Codex != nil {
				proc.live = newCodexChat(approvals)
			} else {
				turn := ClaudeTurn{LastInput: ClaudeInput([]byte(request.Chat.Claude))}
				proc.live = &claudeChat{pipeApprovals: approvals, turn: turn, limit: request.Chat.ClaudeLimit}
			}
		}
		proc.start(task, stdout, stderr)
		if request.Chat.Claude != "" {
			stop := context.AfterFunc(ctx, func() { stdin.Close() })
			err = proc.write([]byte(request.Chat.Claude))
			stop()
			if request.After != nil {
				request.After(err)
			}
			if err != nil {
				// A missing CLI can make the shell exit during the write.
				// Keep the draft pending, but let the shell report its error.
				waitForExit := ctx.Err() == nil && (errors.Is(err, syscall.EPIPE) || errors.Is(err, os.ErrClosed))
				if !waitForExit {
					proc.kill(syscall.SIGKILL)
				}
				proc.close()
				if !waitForExit || cmd.ProcessState.ExitCode() <= 0 {
					return fail(err)
				}
			}
		}
		if conn != nil {
			conn.mu.Lock()
			conn.proc = proc
			conn.mu.Unlock()
		}
	} else {
		proc.mu.Lock()
		proc.run, proc.latest = run.ID, run.ID
		proc.mu.Unlock()
	}
	run.PID, run.Status = proc.cmd.Process.Pid, history.RunRunning
	if err = status(); err != nil {
		return fail(err)
	}
	if request.Chat.Started != nil {
		request.Chat.Started(nil)
	}
	var turnErr error
	if proc.client != nil {
		turn := *request.Chat.ACP
		turn.Dir = session.Workspace
		turnErr = proc.turn(ctx, task, turn, request)
	} else if client, ok := proc.live.(*codexChat); ok {
		turnErr = client.run(request, session.Workspace)
	} else {
		select {
		case <-ctx.Done():
			proc.kill(syscall.SIGHUP)
			select {
			case <-proc.done:
			case <-time.After(2 * time.Second):
				proc.kill(syscall.SIGKILL)
				<-proc.done
			}
		case <-proc.done:
		}
	}
	keep = conn != nil && proc.client != nil && turnErr == nil && ctx.Err() == nil && proc.client.Active()
	if !keep {
		proc.close()
	}
	proc.mu.Lock()
	proc.run = ""
	captureErr := proc.failure
	proc.mu.Unlock()
	run.Status, run.Ended = history.RunExited, history.Now()
	switch {
	case captureErr != nil:
		run.Status, run.Detail = history.RunFailed, captureErr.Error()
	case ctx.Err() != nil:
		run.Status = history.RunStopped
	case turnErr != nil:
		run.Detail = turnErr.Error()
	case !keep && proc.waitErr != nil:
		run.Detail = proc.waitErr.Error()
	}
	code := 0
	if !keep {
		code = proc.cmd.ProcessState.ExitCode()
		if ws, ok := proc.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			code = 128 + int(ws.Signal())
		}
	}
	return code, errors.Join(captureErr, status())
}

// Connection belongs to one bbflow chat. The server serializes launches.
// A reader may still receive notifications between prompts.
type Connection struct {
	mu   sync.Mutex
	proc *chatProcess
}

type liveChat interface {
	Receive([]byte)
	End()
	Pending() protocol.ChatPermissionID
	Snapshot() *protocol.ChatAgent
	Respond(protocol.ChatPermissionID, bool) error
}

type chatProcess struct {
	live        liveChat
	cmd         *exec.Cmd
	stdin       *os.File
	client      *acp.Client
	store       *history.Store
	sid         history.SessionID
	tool        string
	done        chan struct{}
	waitErr     error
	mu          sync.Mutex
	run, latest history.RunID
	failure     error
}

func (c *Connection) get() *chatProcess {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.proc
}

func (c *Connection) Matches(r Launch, dir string) bool {
	p := c.get()
	return p != nil && p.client != nil && r.Chat.UsesACP() && p.tool == r.ToolID && p.cmd.Dir == dir && p.cmd.Args[0] == r.Shell && p.cmd.Args[2] == r.Command && p.client.Active()
}

func (c *Connection) ResumeID() history.NativeSessionID {
	if p := c.get(); p != nil && p.client != nil {
		return history.NativeSessionID(p.client.ResumeID())
	}
	return ""
}

func (c *Connection) Pending(run history.RunID) protocol.ChatPermissionID {
	p := c.get()
	if p == nil || run == "" {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run != run {
		return ""
	}
	return p.live.Pending()
}

func (c *Connection) Snapshot() *protocol.ChatAgent {
	if c == nil {
		return nil
	}
	p := c.get()
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	a := p.live.Snapshot()
	if a != nil {
		a.Tool, a.Run = p.tool, p.latest
	}
	return a
}

func (c *Connection) Respond(run history.RunID, id protocol.ChatPermissionID, allow bool) error {
	if c == nil {
		return errors.New("the turn ended")
	}
	p := c.get()
	if p == nil {
		return errors.New("the turn ended")
	}
	p.mu.Lock()
	current := p.run
	p.mu.Unlock()
	if run == "" || current != run {
		return errors.New("the turn ended")
	}
	return p.live.Respond(id, allow)
}

// Close reports whether it stopped a live process. A queued send also needs
// the exit status when the process already ended.
func (c *Connection) Close() (bool, error) {
	p := c.get()
	if p == nil {
		return false, nil
	}
	select {
	case <-p.done:
		return false, errors.Join(p.waitErr, p.failure)
	default:
		p.close()
		return true, errors.Join(p.waitErr, p.failure)
	}
}

func (p *chatProcess) kill(signal syscall.Signal) {
	select {
	case <-p.done:
		return
	default:
		syscall.Kill(-p.cmd.Process.Pid, signal)
	}
}

func (p *chatProcess) close() {
	if p.live != nil {
		p.live.End()
		p.stdin.Close()
	}
	select {
	case <-p.done:
	case <-time.After(chatExitWait):
		p.kill(syscall.SIGKILL)
		<-p.done
	}
}

func (p *chatProcess) record(kind history.EventKind, data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(data) > 0 {
		n := min(len(data), chatPiece)
		if _, err := p.store.Append(p.sid, p.run, kind, data[:n], ""); err != nil {
			p.failure = err
			p.kill(syscall.SIGKILL)
			return err
		}
		data = data[n:]
	}
	return nil
}

func (p *chatProcess) writeOrKill(line []byte) error {
	err := p.write(line)
	if err != nil {
		p.kill(syscall.SIGKILL)
	}
	return err
}

func (p *chatProcess) write(line []byte) error {
	data := append(line, '\n')
	if err := p.record(history.EventStdin, data); err != nil {
		return err
	}
	p.stdin.SetWriteDeadline(time.Now().Add(chatWriteWait))
	_, err := p.stdin.Write(data)
	return err
}

func (p *chatProcess) start(task string, stdout, stderr *os.File) {
	var readers sync.WaitGroup
	read := func(file *os.File, kind history.EventKind) {
		defer readers.Done()
		defer file.Close()
		var each func([]byte)
		if kind == history.EventStdout && p.live != nil {
			defer p.live.End()
			each = p.live.Receive
		}
		if err := readLines(file, func(data []byte) error { return p.record(kind, data) }, each); err != nil {
			p.mu.Lock()
			p.failure = err
			p.mu.Unlock()
			p.kill(syscall.SIGKILL)
		}
	}
	readers.Add(2)
	guard.Go(task+" stdout", func() { read(stdout, history.EventStdout) })
	guard.Go(task+" stderr", func() { read(stderr, history.EventStderr) })
	guard.Go(task+" exit", func() {
		defer close(p.done)
		p.waitErr = p.cmd.Wait()
		p.kill(syscall.SIGKILL)
		if p.stdin != nil {
			p.stdin.Close()
		}
		timer := time.AfterFunc(3*time.Second, func() { stdout.Close(); stderr.Close() })
		readers.Wait()
		if !timer.Stop() {
			p.mu.Lock()
			p.failure = errors.Join(p.failure, errors.New("timed out reading the output of the CLI"))
			p.mu.Unlock()
		}
	})
}

func (p *chatProcess) turn(ctx context.Context, task string, t acp.Turn, r Launch) error {
	result := make(chan error, 1)
	guard.Go(task+" ACP", func() {
		var err error
		failure := guard.Run(task, func() { err = p.client.Turn(t, r.Chat.Version, r.Before, r.After) })
		result <- errors.Join(err, failure)
	})
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		cancelled := make(chan struct{})
		guard.Go(task+" cancel", func() { defer close(cancelled); p.client.Cancel() })
		timer := time.AfterFunc(2*time.Second, func() {
			p.stdin.Close()
			p.client.End()
			p.kill(syscall.SIGKILL)
		})
		<-cancelled
		err := <-result
		if timer.Stop() {
			p.stdin.Close()
			p.kill(syscall.SIGHUP)
		}
		return err
	}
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
