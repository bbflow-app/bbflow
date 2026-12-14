package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"bbflow/internal/acp"
	"bbflow/internal/history"
)

// chatStore returns a store and a session in a new temporary folder.
func chatStore(t *testing.T) (*history.Store, history.Session) {
	t.Helper()
	store, err := history.Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	session, err := store.CreateSession("chat", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	return store, session
}

// runChat runs a chat turn with a limit of 20 seconds. It returns the run and its events
// by kind, with the data of the events of each kind joined.
func runChat(t *testing.T, ctx context.Context, store *history.Store, session history.Session, launch Launch) (*history.Run, map[history.EventKind]string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	launch.Shell = "/bin/sh"
	launch.Env = os.Environ()
	if _, err := RunChat(ctx, store, session, launch); err != nil {
		t.Fatal(err)
	}
	run, err := store.LatestRun(session.ID)
	if err != nil || run == nil {
		t.Fatalf("LatestRun = %v, %v", run, err)
	}
	events := map[history.EventKind]string{}
	for after := int64(0); ; {
		page, err := store.ChatPage(session.ID, run.ID, after, math.MaxInt64)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, event := range page {
			events[event.Kind] += string(event.Data)
			after = event.Seq
		}
	}
	return run, events
}

// A print mode turn records the lines of the standard output and the standard error, and
// the start event of a chat turn. The CLI reads its standard input from the null device,
// and it gets the variables of a session.
func TestPrintTurn(t *testing.T) {
	store, session := chatStore(t)
	launch := Launch{Tool: "Claude Code", ToolID: "builtin-claude", Chat: &Chat{},
		Command: `cat; echo '{"type":"result"}'; echo "session $BBFLOW_SESSION"; echo oops >&2; printf 'no end'`}
	run, events := runChat(t, context.Background(), store, session, launch)
	if run.Status != history.RunExited || run.Detail != "" {
		t.Fatalf("run = %+v", run)
	}
	if want := "{\"type\":\"result\"}\nsession " + string(session.ID) + "\nno end"; events[history.EventStdout] != want {
		t.Fatalf("stdout = %q", events[history.EventStdout])
	}
	if events[history.EventStderr] != "oops\n" || events[history.EventStdin] != "" {
		t.Fatalf("events = %q", events)
	}
	runs, err := store.Runs(session.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	var start struct {
		Command []string `json:"command"`
		Chat    string   `json:"chat"`
		ToolID  string   `json:"toolId"`
	}
	if json.Unmarshal(runs[0].Start, &start); start.Chat != "print" || start.ToolID != "builtin-claude" || len(start.Command) != 3 || start.Command[1] != "-c" || history.RunChat(runs[0].Start) != "print" {
		t.Fatalf("start = %s", runs[0].Start)
	}
}

// A line longer than one event takes more than one event, and the events join to the
// line.
func TestLongLineTakesMoreEvents(t *testing.T) {
	store, session := chatStore(t)
	size := chatPiece*2 + 10
	run, events := runChat(t, context.Background(), store, session, Launch{Chat: &Chat{}, Command: "head -c " + strconv.Itoa(size) + " /dev/zero | tr '\\0' x; echo"})
	if got := events[history.EventStdout]; len(got) != size+1 || strings.Trim(got, "x\n") != "" {
		t.Fatalf("stdout has %d bytes", len(got))
	}
	page, err := store.ChatPage(session.ID, run.ID, 0, math.MaxInt64)
	if err != nil || len(page) != 3 || len(page[0].Data) != chatPiece {
		t.Fatalf("events = %d, %v", len(page), err)
	}
}

// A stop ends the process group of the turn with SIGHUP, also a process that the CLI
// started, and the run is stopped.
func TestStopEndsTheChatTurn(t *testing.T) {
	store, session := chatStore(t)
	child := filepath.Join(t.TempDir(), "child")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(child); err == nil {
				cancel()
				return
			}
		}
	}()
	// The stop comes when the file of the child exists. The line and the complete file
	// come before that, so the stop cannot be earlier than the line.
	command := "sleep 30 & echo started; echo $! > " + child + ".new; mv " + child + ".new " + child + "; wait"
	run, events := runChat(t, ctx, store, session, Launch{Chat: &Chat{}, Command: command})
	if run.Status != history.RunStopped || events[history.EventStdout] != "started\n" {
		t.Fatalf("run = %+v, events %q", run, events)
	}
	data, err := os.ReadFile(child)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	for deadline := time.Now().Add(5 * time.Second); !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the child %d of the turn still runs", pid)
		}
	}
}

// An error of Before stops the launch before the process starts.
func TestBeforeStopsTheChatTurn(t *testing.T) {
	store, session := chatStore(t)
	marker := filepath.Join(t.TempDir(), "marker")
	launch := Launch{Chat: &Chat{}, Command: "touch " + marker, Shell: "/bin/sh", Before: func() error { return errors.New("the draft changed") }}
	if _, err := RunChat(context.Background(), store, session, launch); err == nil || !strings.Contains(err.Error(), "the draft changed") {
		t.Fatalf("RunChat = %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the process started")
	}
	if run, err := store.LatestRun(session.ID); err != nil || run.Status != history.RunFailed {
		t.Fatalf("run = %+v, %v", run, err)
	}
}

// acpAgent is a stand-in ACP agent in sh. It answers initialize, session/new, and the
// prompt. With stay, it does not end after its input closes.
func acpAgent(stay bool) string {
	end := ""
	if stay {
		end = "trap '' HUP; sleep 30"
	}
	return `while IFS= read -r line; do
id=$(printf '%s\n' "$line" | sed -n 's/^{"jsonrpc":"2.0","id":\([0-9]*\),.*/\1/p')
case $line in
*'"method":"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1,"agentCapabilities":{}}}';;
*'"method":"session/new"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"a-1"}}'; echo "cwd $PWD" >&2;;
*'"method":"session/prompt"'*) echo '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"a-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Done"}}}}'
echo '{"jsonrpc":"2.0","id":'$id',"result":{"stopReason":"end_turn"}}';;
esac
done
` + end
}

// An ACP turn records each message in both directions, in the order of the protocol. The
// session gets the workspace as its folder. The turn ends when the agent answers the
// prompt, and an agent that does not end then is stopped.
func TestACPTurn(t *testing.T) {
	defer func(wait time.Duration) { chatExitWait = wait }(chatExitWait)
	chatExitWait = 200 * time.Millisecond
	for _, stay := range []bool{false, true} {
		store, session := chatStore(t)
		agent := filepath.Join(t.TempDir(), "agent")
		if err := os.WriteFile(agent, []byte(acpAgent(stay)), 0755); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		run, events := runChat(t, context.Background(), store, session, Launch{Command: agent, Chat: &Chat{ACP: &acp.Turn{Message: "Hi"}, Version: "test"}})
		if run.Status != history.RunExited || run.Detail != "" && !stay || time.Since(start) > 10*time.Second {
			t.Fatalf("stay %v: run = %+v", stay, run)
		}
		workspace, _ := filepath.EvalSymlinks(session.Workspace)
		if !strings.Contains(events[history.EventStdin], `"method":"session/new","params":{"cwd":"`+session.Workspace+`"`) ||
			!strings.Contains(events[history.EventStdin], `"method":"session/prompt","params":{"prompt":[{"text":"Hi","type":"text"}],"sessionId":"a-1"}`) ||
			!strings.Contains(events[history.EventStdout], `"stopReason":"end_turn"`) || events[history.EventStderr] != "cwd "+workspace+"\n" {
			t.Fatalf("stay %v: events = %q", stay, events)
		}
		// Each sent message comes before the answer to it.
		page, err := store.ChatPage(session.ID, run.ID, 0, math.MaxInt64)
		if err != nil {
			t.Fatal(err)
		}
		var order []string
		for _, event := range page {
			if event.Kind != history.EventStderr {
				order = append(order, string(event.Kind))
			}
		}
		if got := strings.Join(order, " "); got != "stdin stdout stdin stdout stdin stdout stdout" {
			t.Fatalf("stay %v: order = %s", stay, got)
		}
	}
}

// A stop interrupts a write of the prompt that a full pipe blocks. The CLI ignores
// SIGHUP and stops reading after one byte of the prompt, so only the kill after the
// grace time ends it.
func TestStopInterruptsABlockedACPWrite(t *testing.T) {
	store, session := chatStore(t)
	reading := filepath.Join(t.TempDir(), "reading")
	agent := `trap '' HUP
read -r line
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{}}}'
read -r line
echo '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"a-1"}}'
dd bs=1 count=1 2>/dev/null >/dev/null
touch ` + reading + `
sleep 30`
	ctx, cancel := context.WithCancel(context.Background())
	var stopped time.Time
	go func() {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(reading); err == nil {
				// The rest of the prompt fills the pipe in this time.
				time.Sleep(200 * time.Millisecond)
				stopped = time.Now()
				cancel()
				return
			}
		}
	}()
	var sent []error
	launch := Launch{Command: agent, Chat: &Chat{ACP: &acp.Turn{Message: strings.Repeat("&", 64000)}}}
	launch.Before = func() error { return nil }
	launch.After = func(err error) { sent = append(sent, err) }
	run, _ := runChat(t, ctx, store, session, launch)
	if run.Status != history.RunStopped || stopped.IsZero() || time.Since(stopped) > 5*time.Second {
		t.Fatalf("run = %+v, %v after the stop", run, time.Since(stopped))
	}
	// The prompt did not go out whole, so its message stays unconfirmed.
	if len(sent) != 1 || sent[0] == nil {
		t.Fatalf("sent = %v", sent)
	}
}

// An ACP turn that fails before its prompt ends the agent, and the run detail has the
// error. The hooks of the message do not run, because the prompt did not go out. The
// process start is reported.
func TestACPTurnFailure(t *testing.T) {
	store, session := chatStore(t)
	var calls []string
	launch := Launch{Command: `read -r line; echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":2}}'; cat >/dev/null`, Chat: &Chat{ACP: &acp.Turn{Message: "Hi"}}}
	launch.Before = func() error { calls = append(calls, "before"); return nil }
	launch.After = func(error) { calls = append(calls, "after") }
	launch.Chat.Started = func(err error) { calls = append(calls, fmt.Sprintf("started %v", err)) }
	run, events := runChat(t, context.Background(), store, session, launch)
	if run.Status != history.RunExited || !strings.Contains(run.Detail, "ACP version 2") || strings.Contains(events[history.EventStdin], "session/new") {
		t.Fatalf("run = %+v, events %q", run, events)
	}
	if !slices.Equal(calls, []string{"started <nil>"}) {
		t.Fatalf("calls = %q", calls)
	}
}

// The hooks of the message of an ACP turn run around the write of the prompt: before,
// after the session exists, and after, when the prompt is in the recording.
func TestACPTurnRecordsTheMessageAtThePrompt(t *testing.T) {
	store, session := chatStore(t)
	agent := filepath.Join(t.TempDir(), "agent")
	if err := os.WriteFile(agent, []byte(acpAgent(false)), 0755); err != nil {
		t.Fatal(err)
	}
	var calls []string
	stdin := func() string {
		latest, err := store.LatestRun(session.ID)
		if err != nil || latest == nil {
			return ""
		}
		page, _ := store.ChatPage(session.ID, latest.ID, 0, math.MaxInt64)
		text := ""
		for _, event := range page {
			if event.Kind == history.EventStdin {
				text += string(event.Data)
			}
		}
		return text
	}
	launch := Launch{Command: agent, Chat: &Chat{ACP: &acp.Turn{Message: "Hi"}}}
	launch.Before = func() error {
		calls = append(calls, fmt.Sprintf("before: session %v, prompt %v", strings.Contains(stdin(), "session/new"), strings.Contains(stdin(), "session/prompt")))
		return nil
	}
	launch.After = func(err error) {
		calls = append(calls, fmt.Sprintf("after %v: prompt %v", err, strings.Contains(stdin(), "session/prompt")))
	}
	if run, _ := runChat(t, context.Background(), store, session, launch); run.Status != history.RunExited {
		t.Fatalf("run = %+v", run)
	}
	if want := []string{"before: session true, prompt false", "after <nil>: prompt true"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %q, want %q", calls, want)
	}
}

// A stop during the setup of an ACP turn ends the input of the CLI. A CLI that ignores
// SIGHUP and answers later gets no prompt.
func TestStopEndsTheInputOfAnACPTurn(t *testing.T) {
	store, session := chatStore(t)
	asked := filepath.Join(t.TempDir(), "asked")
	agent := `trap '' HUP
while IFS= read -r line; do
id=$(printf '%s\n' "$line" | sed -n 's/^{"jsonrpc":"2.0","id":\([0-9]*\),.*/\1/p')
case $line in
*'"method":"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1,"agentCapabilities":{}}}';;
*'"method":"session/new"'*) touch ` + asked + `; sleep 0.5; echo '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"a-1"}}';;
esac
done`
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(asked); err == nil {
				cancel()
				return
			}
		}
	}()
	before := false
	launch := Launch{Command: agent, Chat: &Chat{ACP: &acp.Turn{Message: "Hi"}}, Before: func() error { before = true; return nil }}
	run, events := runChat(t, ctx, store, session, launch)
	if run.Status != history.RunStopped || strings.Contains(events[history.EventStdin], "session/prompt") || before {
		t.Fatalf("run = %+v, before %v, stdin %q", run, before, events[history.EventStdin])
	}
}

// readLines records each piece, and gives each whole line to line up to its limit.
func TestReadLines(t *testing.T) {
	input := "a\n" + strings.Repeat("b", chatPiece+5) + "\nc"
	var pieces []string
	var lines []string
	err := readLines(bytes.NewReader([]byte(input)), func(data []byte) error {
		pieces = append(pieces, string(data))
		return nil
	}, func(line []byte) { lines = append(lines, string(line)) })
	if err != nil || strings.Join(pieces, "") != input || len(pieces) != 4 || len(lines) != 3 || len(lines[1]) != chatPiece+5 || lines[2] != "c" {
		t.Fatalf("pieces %d, lines %d, %v", len(pieces), len(lines), err)
	}
	failed := errors.New("full disk")
	if err = readLines(bytes.NewReader([]byte(input)), func([]byte) error { return failed }, nil); !errors.Is(err, failed) {
		t.Fatalf("a failed record: %v", err)
	}
}

// This agent cannot load or resume. The second turn must use the open session.
func TestACPConnection(t *testing.T) {
	store, s := chatStore(t)
	c := &Connection{}
	defer c.Close()
	launch := Launch{ToolID: "test", Command: acpAgent(false), Chat: &Chat{Connection: c, ACP: &acp.Turn{Message: "one"}}}
	first, _ := runChat(t, context.Background(), store, s, launch)
	launch.Chat.ACP.Message = "two"
	second, lines := runChat(t, context.Background(), store, s, launch)
	if first.PID != second.PID || first.ID == second.ID || strings.Count(lines[history.EventStdin], "\n") != 1 || !strings.Contains(lines[history.EventStdin], `"text":"two"`) || !strings.Contains(lines[history.EventStdout], "Done") {
		t.Fatalf("wrong connection or recording: %+v %+v %v", first, second, lines)
	}
	launch.Command = "echo changed >&2; " + launch.Command
	third, lines := runChat(t, context.Background(), store, s, launch)
	if third.PID == second.PID || !strings.Contains(lines[history.EventStdin], "initialize") {
		t.Fatalf("did not replace the process: %v", lines)
	}
	if stopped, err := c.Close(); !stopped || err != nil || c.Snapshot() != nil {
		t.Fatalf("close live connection: %v, %v", stopped, err)
	}
	if stopped, err := c.Close(); stopped || err != nil {
		t.Fatalf("close ended connection: %v, %v", stopped, err)
	}
}

func TestACPCancelDuringPermission(t *testing.T) {
	store, s := chatStore(t)
	c := &Connection{}
	defer c.Close()
	script := `read -r init
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}'
read -r new
echo '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"a"}}'
read -r prompt
echo '{"jsonrpc":"2.0","method":"session/request_permission","id":7,"params":{"sessionId":"a","toolCall":{"toolCallId":"edit","title":"Edit file"},"options":[{"kind":"allow_once","optionId":"yes"}]}}'
read -r cancel
read -r answer
echo '{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}'
cat >/dev/null`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if a := c.Snapshot(); a != nil && len(a.Requests) == 1 {
				if err := c.Respond("earlier", a.Requests[0].ID, true); err == nil {
					t.Error("accepted a stale approval")
				}
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	run, lines := runChat(t, ctx, store, s, Launch{Command: script, Chat: &Chat{Connection: c, ACP: &acp.Turn{Message: "one"}}})
	<-done
	if run.Status != history.RunStopped || !strings.Contains(lines[history.EventStdin], `"method":"session/cancel"`) || !strings.Contains(lines[history.EventStdin], `"outcome":"cancelled"`) || !strings.Contains(lines[history.EventStdout], `"stopReason":"cancelled"`) {
		t.Fatalf("cancel: %+v %v", run, lines)
	}
}
