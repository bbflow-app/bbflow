package runtime

import (
	"context"
	"strings"
	"testing"
	"time"

	"bbflow/internal/history"
)

func TestCodexApprovalScope(t *testing.T) {
	var replies []string
	c := newCodexChat(&pipeApprovals{ctx: context.Background(), write: func(b []byte) error { replies = append(replies, string(b)); return nil }, closeInput: func() error { return nil }})
	defer c.End()
	c.thread, c.turn = "thread", "turn"
	event := func(method, id, params string) {
		t.Helper()
		if ended, err := c.event(method, []byte(id), []byte(params)); err != nil || ended {
			t.Fatalf("event %s: %v %v", method, ended, err)
		}
	}
	const item = `{"threadId":"thread","turnId":"turn","itemId":"item"`
	const command = "item/commandExecution/requestApproval"
	const change = "item/fileChange/requestApproval"
	const permissions = "item/permissions/requestApproval"
	event(command, "1", item+`,"command":"date","availableDecisions":["acceptForSession","cancel"]}`)
	event(change, "2", item+"}")
	event(command, "3", `{"threadId":"thread","turnId":"other","itemId":"item","command":"pwd"}`)
	if c.Pending() != "" || len(replies) != 3 {
		t.Fatal(replies)
	}
	for _, reply := range replies {
		if !strings.Contains(reply, "decline") {
			t.Fatal(reply)
		}
	}
	event(command, "4", item+`,"command":"pwd"}`)
	old := c.Pending()
	event("serverRequest/resolved", "", `{"threadId":"thread","requestId":4}`)
	if old == "" || c.Respond(old, true) == nil {
		t.Fatal("accepted a resolved request")
	}
	event(command, "7", `{"threadId":"thread","turnId":"turn","itemId":"cmd","command":"pwd"}`)
	old = c.Pending()
	event("item/completed", "", `{"threadId":"thread","turnId":"turn","item":{"id":"cmd"}}`)
	if old == "" || c.Respond(old, true) == nil {
		t.Fatal("accepted after item completion")
	}
	event("item/started", "", `{"threadId":"thread","turnId":"turn","item":{"type":"fileChange","id":"item","changes":[{"path":"x","kind":{"type":"add"},"diff":"hello"}]}}`)
	event(change, `"p"`, item+"}")
	event(permissions, "5", item+`,"permissions":{"network":{"enabled":true}}}`)
	a := c.Snapshot()
	if a == nil || len(a.Requests) != 2 {
		t.Fatal(a)
	}
	patch, grant := a.Requests[0], a.Requests[1]
	if !strings.Contains(patch.Input, "hello") || patch.ForTurn || !grant.ForTurn {
		t.Fatal(a)
	}
	if c.Respond(patch.ID, true) != nil || c.Respond(patch.ID, true) == nil || c.Respond(grant.ID, true) != nil {
		t.Fatal("one decision per request")
	}
	event(permissions, "6", item+`,"permissions":{"network":{"enabled":true}}}`)
	if c.Respond(c.Pending(), false) != nil || len(replies) != 6 ||
		replies[3] != `{"id":"p","result":{"decision":"accept"}}` ||
		replies[4] != `{"id":5,"result":{"permissions":{"network":{"enabled":true}},"scope":"turn"}}` ||
		replies[5] != `{"id":6,"result":{"permissions":{},"scope":"turn"}}` {
		t.Fatal(replies)
	}
}

func TestCodexResumePolicy(t *testing.T) {
	const script = `read init
echo '{"id":1,"result":{}}'
read initialized
read resume
echo '{"id":2,"result":{"thread":{"id":"th"},"sandbox":{"type":"readOnly"},"approvalPolicy":"on-request","approvalsReviewer":"user"}}'
if read turn; then
 echo '{"id":3,"result":{"turn":{"id":"t"}}}'
 echo '{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t","status":"completed"}}}'
fi
cat >/dev/null`
	for _, permission := range []string{"read-only", "ask", "approve-for-me", "full-access"} {
		t.Run(permission, func(t *testing.T) {
			store, s := chatStore(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var before, after bool
			r := Launch{Command: script, Choices: history.Choices{Permission: permission, Model: "test", Effort: "low"}, Chat: &Chat{Codex: &CodexTurn{Resume: "th", Text: "hello", Images: []string{"/x.png"}}},
				Before: func() error { before = true; return nil }, After: func(err error) { after = err == nil }}
			run, events := runChat(t, ctx, store, s, r)
			input := events[history.EventStdin]
			if !strings.Contains(input, "thread/resume") || !strings.Contains(input, `"model":"test"`) {
				t.Fatal(input)
			}
			if permission != "read-only" {
				if before || after || !strings.Contains(run.Detail, "selected permissions") || strings.Contains(input, "turn/start") {
					t.Fatal(run, input)
				}
				return
			}
			if !before || !after || run.Detail != "" || !strings.Contains(input, "localImage") || !strings.Contains(input, `"effort":"low"`) || !strings.Contains(input, "hello") {
				t.Fatal(run, input)
			}
		})
	}
}
