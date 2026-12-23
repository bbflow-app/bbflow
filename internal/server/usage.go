package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
)

// A usage check asks the provider of the CLI, so it waits for the network. A request
// without refresh reuses a check that is less than usageFresh old.
const usageFresh = time.Minute

// usageReports keeps the last usage check of each plugin ID in memory. Each ID has its
// own lock, so a slow check does not delay the check of another plugin.
type usageReports struct {
	mu      sync.Mutex
	locks   map[string]*sync.Mutex
	entries map[string]usageEntry
}

// usageEntry is the last check of a plugin. Report is the last report that a check read,
// from the time Checked. Failure is the error of the last check, or empty after a check
// that read a report. Tried is the time of the last check.
type usageEntry struct {
	program string
	gen     int64
	report  *plugin.UsageReport
	checked time.Time
	failure string
	tried   time.Time
	claude  *claudeUsage
}

func (u *usageReports) lock(kind string) *sync.Mutex {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.locks == nil {
		u.locks = map[string]*sync.Mutex{}
	}
	if u.locks[kind] == nil {
		u.locks[kind] = &sync.Mutex{}
	}
	return u.locks[kind]
}

func (u *usageReports) save(kind string, entry usageEntry) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.entries == nil {
		u.entries = map[string]usageEntry{}
	}
	if entry.claude == nil || entry.claude == u.entries[kind].claude {
		u.entries[kind] = entry
	}
}

// Checks and live turns for the same program share observations. A change
// of program gives new launches a new cache. Older turns keep their own.
func (u *usageReports) forProgram(kind, program string, gen int64) usageEntry {
	u.mu.Lock()
	defer u.mu.Unlock()
	e := u.entries[kind]
	if e.program != program || e.gen != gen {
		e = usageEntry{program: program, gen: gen}
		if kind == string(builtin.ClaudeID) {
			e.claude = &claudeUsage{}
			if u.entries == nil {
				u.entries = make(map[string]usageEntry)
			}
			u.entries[kind] = e
		}
	}
	return e
}

func (e usageEntry) reply(kind string, now time.Time) protocol.ToolUsage {
	reply := protocol.ToolUsage{Type: kind, UsageReport: plugin.UsageReport{Groups: []plugin.UsageGroup{}}, Error: e.failure}
	if e.report != nil {
		reply.UsageReport = *e.report
		reply.Checked = e.checked.UTC().Format(time.RFC3339)
	}
	if e.claude != nil {
		reply.Groups = e.claude.groups(now)
	}
	return reply
}

// pluginTool returns the tool row of a plugin ID.
func pluginTool(settings history.Settings, kind string) (history.Tool, bool) {
	for _, tool := range settings.Tools {
		if tool.Type == kind {
			return tool, true
		}
	}
	return history.Tool{}, false
}

// toolUsage returns the usage of a plugin that declares usage checks. Its tool must be
// enabled in Settings. The check runs the program of the tool. See toolPrograms.
//
// A request reuses the last check when it is less than usageFresh old, unless the
// request has refresh. A request that waited for the check of another request gets the
// result of that check. A failed check keeps the last report and returns it with the
// error. A change of the program or a new plugin revision forgets the last check. A
// disconnect stops the command and saves nothing.
func (s *Server) toolUsage(ctx context.Context, kind string, refresh bool) (protocol.ToolUsage, error) {
	// The revision comes before the manifests, so a check of an old manifest never gets a
	// new revision.
	gen := s.plugins.Load()
	reg, settings, err := s.registry()
	if err != nil {
		return protocol.ToolUsage{}, err
	}
	plug := reg.Get(plugin.ID(kind))
	if plug == nil {
		return protocol.ToolUsage{}, fmt.Errorf("%s has no usage check", kind)
	}
	m := plug.Manifest()
	if m.Usage == nil {
		return protocol.ToolUsage{}, fmt.Errorf("%s has no usage check", m.Name)
	}
	if tool, ok := pluginTool(settings, kind); !ok || !tool.Enabled {
		return protocol.ToolUsage{}, fmt.Errorf("%s is off; turn it on in Settings", m.Name)
	}
	program := toolPrograms(settings)[kind]
	asked := time.Now()
	lock := s.usage.lock(kind)
	lock.Lock()
	defer lock.Unlock()
	// The client can disconnect while the request waits for the lock.
	if err := ctx.Err(); err != nil {
		return protocol.ToolUsage{}, err
	}
	entry := s.usage.forProgram(kind, program, gen)
	if !entry.tried.IsZero() && (entry.tried.After(asked) || !refresh && time.Since(entry.tried) < usageFresh) {
		return entry.reply(kind, time.Now()), nil
	}
	report, err := plug.CheckUsage(ctx, CLIRunner{}, program)
	if ctx.Err() != nil {
		return protocol.ToolUsage{}, ctx.Err()
	}
	entry.tried = time.Now()
	if err != nil {
		entry.failure = err.Error()
	} else {
		entry.report, entry.checked, entry.failure = &report, entry.tried, ""
		if entry.claude != nil {
			entry.claude.check(report, entry.tried)
		}
	}
	if s.plugins.Load() == gen {
		s.usage.save(kind, entry)
	}
	return entry.reply(kind, time.Now()), nil
}

// runUntil runs a command that answers while its standard input stays open, such as a
// JSON-RPC server. It writes input and keeps standard input open until done accepts a
// line of the standard output. Then it closes standard input, waits a short time for the
// exit, and stops the process group if it still runs. It returns the accepted line. It
// runs the command with /bin/sh in an empty temporary folder, with extraEnv added to
// terminalEnv.
func runUntil(ctx context.Context, command, input string, done func([]byte) bool, extraEnv []string, timeout time.Duration, limit int) (string, error) {
	// A canceled request starts no command.
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "bbflow-cli-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.Command(posixShell, "-c", command)
	cmd.Dir, cmd.Env = dir, append(terminalEnv(), extraEnv...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	lines := &lineWatch{limit: limit, done: done, found: make(chan struct{})}
	stderr := &limitedBuffer{limit: 4 << 10}
	cmd.Stdout, cmd.Stderr = lines, stderr
	// Stop the whole process group. An agent CLI can start child processes.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return "", err
	}
	exited := make(chan error, 1)
	guard.Go("usage check exit", func() { exited <- cmd.Wait() })
	stop := func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-exited
	}
	// A failed write means that the command ended. Its exit tells why.
	io.WriteString(stdin, input)
	select {
	case <-lines.found:
	case err := <-exited:
		// The answer and the exit can come together. A failed command fails, also after
		// an answer.
		if err != nil {
			return "", commandError(err, stderr)
		}
		if line, ok := lines.answer(); ok {
			return line, nil
		}
		return "", errors.New("the command ended without an answer")
	case <-ctx.Done():
		stop()
		return "", fmt.Errorf("the command did not finish in %s", timeout)
	}
	stdin.Close()
	select {
	case err := <-exited:
		if err != nil {
			return "", commandError(err, stderr)
		}
	case <-time.After(2 * time.Second):
		// The command still runs after its answer, so the stop is not a failure.
		stop()
	}
	line, _ := lines.answer()
	return line, nil
}

// lineWatch reads the standard output of runUntil. It closes found at the first line
// that done accepts. It keeps at most limit bytes of a line, so a longer line cannot be
// the answer.
type lineWatch struct {
	mu      sync.Mutex
	limit   int
	done    func([]byte) bool
	found   chan struct{}
	partial []byte
	long    bool // The partial line passed the limit.
	line    []byte
	matched bool
}

func (w *lineWatch) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for rest := p; len(rest) > 0 && !w.matched; {
		end := bytes.IndexByte(rest, '\n')
		chunk := rest
		if end >= 0 {
			chunk, rest = rest[:end], rest[end+1:]
		} else {
			rest = nil
		}
		if len(w.partial)+len(chunk) > w.limit {
			w.partial, w.long = nil, true
		} else if !w.long {
			w.partial = append(w.partial, chunk...)
		}
		if end < 0 {
			break
		}
		if !w.long && w.done(w.partial) {
			w.line, w.matched = w.partial, true
			close(w.found)
		}
		w.partial, w.long = nil, false
	}
	return len(p), nil
}

func (w *lineWatch) answer() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.line), w.matched
}
