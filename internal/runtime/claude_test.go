package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func TestFailedFollowUpClosesInput(t *testing.T) {
	for _, name := range []string{"Claude", "Codex"} {
		t.Run(name, func(t *testing.T) {
			writes, closed := 0, false
			a := &pipeApprovals{
				ctx:        t.Context(),
				write:      func([]byte) error { writes++; return io.ErrShortWrite },
				closeInput: func() error { closed = true; return nil },
			}
			a.ask("one", "", protocol.ChatPermission{Allow: true}, func(bool) error { return a.write(nil) })
			id := a.Pending()
			var first, second error
			if name == "Claude" {
				c := &claudeChat{pipeApprovals: a}
				first = c.steer(`{"type":"user","uuid":"one"}`)
				second = c.steer(`{"type":"user","uuid":"two"}`)
			} else {
				c := newCodexChat(a)
				c.turn = "t"
				first = c.writeSteer(codexSteer{input: &CodexTurn{Text: "one"}}, 5)
				second = c.steer(&CodexTurn{Text: "two"})
			}
			if !errors.Is(first, io.ErrShortWrite) || !errors.Is(second, ErrSteerRejected) || !closed ||
				id == "" || a.Respond(id, false) == nil || writes != 1 {
				t.Fatalf("first %v, second %v, closed %v, writes %d", first, second, closed, writes)
			}
		})
	}
}

func TestClaudeFollowUpResult(t *testing.T) {
	closed := false
	c := &claudeChat{pipeApprovals: &pipeApprovals{closeInput: func() error { closed = true; return nil }}, turn: ClaudeTurn{LastInput: "second"}}
	c.Receive([]byte(`{"type":"result","user_message_uuids":["first"]}`))
	if closed {
		t.Fatal("closed before follow-up")
	}
	c.Receive([]byte(`{"type":"result","user_message_uuids":["second"]}`))
	if !closed {
		t.Fatal("stdin left open after the last reply")
	}
	legacy := ClaudeTurn{LastInput: "second"}
	failed := ClaudeTurn{LastInput: "second", background: true}
	if legacy.ResultPending(nil, false) || failed.ResultPending([]string{"first"}, true) {
		t.Fatal("waited for more output after a result without IDs or an error")
	}
}

func TestClaudeBackgroundResults(t *testing.T) {
	closed := false
	c := &claudeChat{pipeApprovals: &pipeApprovals{
		ctx:        t.Context(),
		write:      func([]byte) error { return nil },
		closeInput: func() error { closed = true; return nil },
	}}
	c.Receive([]byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a"},{"task_id":"b"}]}`))
	c.Receive([]byte(`{"type":"result","user_message_uuids":["first"]}`))
	if err := c.steer(`{"type":"user","uuid":"second"}`); err != nil {
		t.Fatal("cannot send during background work:", err)
	}
	c.Receive([]byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b"}]}`))
	c.Receive([]byte(`{"type":"result","user_message_uuids":["second"]}`))
	c.Receive([]byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[]}`))
	if err := c.steer(`{"type":"user","uuid":"third"}`); err != nil {
		t.Fatal("cannot send while Claude replies to the last task:", err)
	}
	c.Receive([]byte(`{"type":"result","result":"Task complete"}`))
	if closed {
		t.Fatal("the task result did not answer the follow-up")
	}
	c.Receive([]byte(`{"type":"result","user_message_uuids":["third"]}`))
	if !closed || !errors.Is(c.steer(`{"type":"user","uuid":"late"}`), ErrSteerRejected) {
		t.Fatal("still accepting input after the final result")
	}
}

func TestClaudeWaitsForIdle(t *testing.T) {
	const running = `{"type":"system","subtype":"session_state_changed","state":"running"}`
	const idle = `{"type":"system","subtype":"session_state_changed","state":"idle"}`
	const init = `{"type":"system","subtype":"init"}`
	const tasks = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a"}]}`
	const both = `{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a"},{"task_id":"b"}]}`
	const empty = `{"type":"system","subtype":"background_tasks_changed","tasks":[]}`
	const queued = `{"type":"command_lifecycle","command_uuid":"first","state":"queued"}`
	const stopped = `{"type":"result","result":""}`
	const answer = `{"type":"result","user_message_uuids":["first"],"result":"Answer"}`
	const done = `{"type":"result","result":"Task complete"}`
	for name, lines := range map[string][]string{
		"task ends during reply": {running, tasks, empty, answer, init, done},
		"two tasks":              {running, both, answer, idle, tasks, running, init, empty, done, init, done},
		"resumed task":           {running, queued, init, stopped, init, answer},
		"resume before input":    {running, init, stopped, idle, running, queued, init, answer},
		"ambient only":           {running, `{"type":"system","subtype":"background_tasks_changed","tasks":[{"ambient":true}]}`, answer},
	} {
		t.Run(name, func(t *testing.T) {
			c := &claudeChat{pipeApprovals: &pipeApprovals{closeInput: func() error { return nil }}, turn: ClaudeTurn{LastInput: "first"}}
			for _, line := range lines {
				c.Receive([]byte(line))
				if c.ended {
					t.Fatalf("closed early at %s", line)
				}
			}
			c.Receive([]byte(idle))
			if !c.ended {
				t.Fatal("left stdin open at idle")
			}
		})
	}
}

func TestClaudeFollowUpBeforeQueued(t *testing.T) {
	c := &claudeChat{pipeApprovals: &pipeApprovals{closeInput: func() error { return nil }}, turn: ClaudeTurn{LastInput: "second"}}
	c.Receive([]byte(`{"type":"command_lifecycle","command_uuid":"first","state":"queued"}`))
	c.Receive([]byte(`{"type":"result","result":""}`))
	if c.ended || c.turn.LastInput != "second" {
		t.Fatal("the stopped task cleared a newer follow-up")
	}
	c.Receive([]byte(`{"type":"result","user_message_uuids":["first","second"]}`))
	if !c.ended {
		t.Fatal("left stdin open after answering the follow-up")
	}
}

func TestClaudeResumeBeforeOpeningMessage(t *testing.T) {
	store, session := chatStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// An unfinished task from the preceding turn produces an empty result
	// before the new message starts. The CLI must still be able to read.
	launch := Launch{Shell: "/bin/sh", Chat: &Chat{Claude: `{"type":"user","uuid":"first"}`}, Command: `
IFS= read -r message || exit 1
echo '{"type":"command_lifecycle","command_uuid":"first","state":"queued"}'
echo '{"type":"result","result":""}'
echo '{"type":"control_request","request_id":"a","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{}}}'
IFS= read -r answer || exit 2
echo '{"type":"result","user_message_uuids":["first"],"result":"Done"}'
cat >/dev/null`}
	if code, err := RunChat(ctx, store, session, launch); code != 0 || err != nil || ctx.Err() != nil {
		t.Fatalf("resume: exit %d, %v, %v", code, err, ctx.Err())
	}
}

func TestClaudeExitsBeforeReadingMessage(t *testing.T) {
	// The message cannot fit in the pipe, even if the write starts before the shell exits.
	message := `{"type":"user","message":{"role":"user","content":"` + strings.Repeat("x", 2<<20) + `"}}`
	for _, code := range []int{127, 0} {
		t.Run(fmt.Sprintf("exit%d", code), func(t *testing.T) {
			store, session := chatStore(t)
			var sent []error
			launch := Launch{
				Shell:   "/bin/sh",
				Command: fmt.Sprintf("exit %d", code),
				Chat:    &Chat{Claude: message},
				After:   func(err error) { sent = append(sent, err) },
			}
			exit, err := RunChat(t.Context(), store, session, launch)
			if len(sent) != 1 || sent[0] == nil {
				t.Fatalf("send results = %v", sent)
			}
			run, lookupErr := store.LatestRun(session.ID)
			if lookupErr != nil || run == nil {
				t.Fatalf("LatestRun = %v, %v", run, lookupErr)
			}
			if code == 0 {
				if err == nil || run.Status != history.RunFailed || run.Detail != sent[0].Error() {
					t.Fatalf("lost write failure: run = %+v, error = %v", run, err)
				}
			} else if err != nil || exit != code || run.Status != history.RunExited || run.Detail != "exit status 127" {
				t.Fatalf("exit = %d, run = %+v, error = %v", exit, run, err)
			}
		})
	}
}

func TestClaudeLimitReadings(t *testing.T) {
	var got []string
	c := &claudeChat{limit: func(kind string, used float64, reset int64) {
		got = append(got, fmt.Sprintf("%s %g %d", kind, used, reset))
	}}
	c.Receive([]byte(`{"type":"assistant","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour","resetsAt":1}}`))
	for _, info := range []string{
		`"status":"allowed","rateLimitType":"five_hour","resetsAt":1`,
		`"status":"allowed_warning","rateLimitType":"five_hour","resetsAt":1,"utilization":-1`,
		`"status":"allowed","unifiedWindows":{"five_hour":{"status":"allowed","resetsAt":1,"utilization":0.02},"seven_day":{"resetsAt":2,"utilization":0.21},"seven_day_opus":{"resetsAt":2,"utilization":0.9}}`,
		`"status":"allowed_warning","rateLimitType":"five_hour","resetsAt":1,"utilization":1.02`,
		`"status":"rejected","rateLimitType":"seven_day_sonnet","resetsAt":1`,
		`"status":"rejected","rateLimitType":"five_hour"`,
		`"status":"allowed","rateLimitType":"seven_day","resetsAt":2,"utilization":0`,
		`"status":"allowed_warning","rateLimitType":"five_hour","resetsAt":3,"utilization":0.97`,
		`"status":"rejected","rateLimitType":"five_hour","resetsAt":3`,
		`"status":"rejected","rateLimitType":"seven_day","resetsAt":4`,
	} {
		c.Receive([]byte(`{"type":"rate_limit_event","rate_limit_info":{` + info + `}}`))
	}
	if strings.Join(got, ",") != "five_hour 2 1,seven_day 21 2,five_hour 100 1,seven_day 0 2,five_hour 97 3,five_hour 100 3,seven_day 100 4" {
		t.Fatalf("Claude limits: %v", got)
	}
}

func TestClaudePermissionTurn(t *testing.T) {
	store, s := chatStore(t)
	c := &Connection{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const message = `{"type":"user","message":{"role":"user","content":"Hi"}}`
	script := `IFS= read -r message
echo '{"type":"control_request","request_id":"a","request":{"subtype":"can_use_tool","tool_name":"Write","input":{"file_path":"x","content":"Hi"},"permission_suggestions":[{"type":"addRules"}]}}'
echo '{"type":"control_request","request_id":"b","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"date"}}}'
IFS= read -r first
IFS= read -r second
echo '{"type":"result","result":"Done"}'
cat >/dev/null`
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			a := c.Snapshot()
			if a == nil || len(a.Requests) != 2 {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			one, two := a.Requests[0], a.Requests[1]
			if one.ID == two.ID || one.Title != "Write" || !one.Allow || c.Pending(a.Run) != one.ID || c.Respond("other", one.ID, true) == nil {
				t.Error("wrong pending requests", a)
			}
			if c.Respond(a.Run, one.ID, true) != nil || c.Respond(a.Run, one.ID, false) == nil || c.Pending(a.Run) != one.ID {
				t.Error("failed one-time approval")
			}
			if c.Respond(a.Run, two.ID, false) != nil || c.Pending(a.Run) != "" {
				t.Error("failed denial")
			}
			return
		}
	}()
	run, events := runChat(t, ctx, store, s, Launch{Command: script, Chat: &Chat{Connection: c, Claude: message}})
	<-done
	lines := strings.Split(strings.TrimSpace(events[history.EventStdin]), "\n")
	if run.Status != history.RunExited || run.Detail != "" || c.Snapshot() != nil || len(lines) != 3 || lines[0] != message ||
		!strings.Contains(lines[1], `"request_id":"a"`) || !strings.Contains(lines[1], `"behavior":"allow","updatedInput":{"file_path":"x","content":"Hi"}`) || strings.Contains(lines[1], "addRules") ||
		!strings.Contains(lines[2], `"request_id":"b"`) || !strings.Contains(lines[2], `"behavior":"deny"`) {
		t.Fatalf("turn: %+v, %v", run, events)
	}
}

func TestClaudeQuestionAndPlan(t *testing.T) {
	var replies []string
	c := &claudeChat{pipeApprovals: &pipeApprovals{ctx: context.Background(), write: func(b []byte) error {
		replies = append(replies, string(b))
		return nil
	}, closeInput: func() error { return nil }}}
	defer c.End()
	c.Receive([]byte(`{"type":"control_request","request_id":"q","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[]},"requires_user_interaction":true}}`))
	if c.Snapshot() != nil || len(replies) != 1 || !strings.Contains(replies[0], `"behavior":"deny"`) || !strings.Contains(replies[0], "AskUserQuestion") {
		t.Fatal("a permission decision cannot answer questions", replies)
	}
	c.Receive([]byte(`{"type":"control_request","request_id":"p","request":{"subtype":"can_use_tool","tool_name":"ExitPlanMode","input":{"plan":"Edit x"},"requires_user_interaction":true}}`))
	a := c.Snapshot()
	if a == nil || len(a.Requests) != 1 || a.Requests[0].Title != "Exit Plan mode for the rest of this turn?" || a.Requests[0].ForTurn {
		t.Fatal("missing plan decision", a)
	}
	if c.Respond(a.Requests[0].ID, true) != nil || len(replies) != 2 || !strings.Contains(replies[1], `"behavior":"allow","updatedInput":{"plan":"Edit x"}`) {
		t.Fatal("wrong plan decision", replies)
	}
}

func TestClaudeRequestLifetime(t *testing.T) {
	var replies []string
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := &claudeChat{pipeApprovals: &pipeApprovals{ctx: ctx, write: func(p []byte) error { replies = append(replies, string(p)); return nil }, closeInput: func() error { return nil }}}
	ask := func(id int, command string) {
		c.Receive([]byte(fmt.Sprintf(`{"type":"control_request","request_id":"%d","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":%q}}}`, id, command)))
	}
	ask(0, "date")
	old := c.Pending()
	c.Receive([]byte(`{"type":"control_cancel_request","request_id":"0"}`))
	ask(0, "pwd")
	if old == "" || c.Pending() == old || c.Respond(old, true) == nil {
		t.Fatal("accepted a cancelled request")
	}
	ask(1, strings.Repeat("x", 128<<10))
	for i := 1; i <= 8; i++ {
		ask(i, "pwd")
	}
	if len(replies) != 2 || !strings.Contains(replies[0], `"behavior":"deny"`) || !strings.Contains(replies[1], `"behavior":"deny"`) || len(c.Snapshot().Requests) != 8 {
		t.Fatal("request limits", replies)
	}
	id := c.Pending()
	cancel()
	if c.Respond(id, true) == nil || c.Snapshot() != nil || c.Pending() != "" {
		t.Fatal("accepted after stop")
	}
	c.End()
}
