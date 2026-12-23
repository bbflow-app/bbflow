package server

import (
	"strings"
	"testing"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func TestCodexAppServerReplay(t *testing.T) {
	lines := []acpLine{
		sent(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"bbflow"}}}`),
		sent(`{"id":3,"method":"turn/start","params":{"threadId":"th"}}`),
		received(`{"id":3,"result":{"turn":{"id":"t"}}}`),
		received(`{"method":"turn/completed","params":{"threadId":"other","turn":{"id":"t","status":"completed"}}}`),
		received(`{"method":"item/completed","params":{"threadId":"th","turnId":"other","item":{"type":"agentMessage","id":"msg","text":"unrelated"}}}`),
		received(`{"method":"item/started","params":{"threadId":"th","turnId":"t","item":{"type":"commandExecution","id":"cmd","command":"touch x"}}}`),
		received(`{"method":"item/commandExecution/requestApproval","id":9,"params":{"threadId":"th","turnId":"t","itemId":"cmd"}}`),
		sent(`{"id":9,"result":{"decision":"decline"}}`),
		received(`{"method":"item/completed","params":{"threadId":"th","turnId":"t","item":{"type":"commandExecution","id":"cmd","command":"touch x","status":"declined"}}}`),
		received(`{"method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"t","delta":"No"}}`),
	}
	partial := parseLines(lines)
	if partial.Native != "th" || partial.Result || len(partial.Steps) != 2 || !partial.Steps[0].Error || partial.Steps[1].Text != "No" || len(partial.Denials) != 1 || !strings.Contains(partial.Denials[0], "touch x") {
		t.Fatal(partial)
	}
	done := parseLines(append(lines,
		received(`{"method":"item/completed","params":{"threadId":"th","turnId":"t","item":{"type":"agentMessage","id":"m","text":"No changes"}}}`),
		received(`{"method":"thread/tokenUsage/updated","params":{"threadId":"th","turnId":"t","tokenUsage":{"total":{"inputTokens":23,"outputTokens":7,"cachedInputTokens":12}}}}`),
		received(`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t","status":"completed","durationMs":1200}}}`)))
	if !done.Result || done.Reply != "No changes" || done.DurationMS != 1200 || len(done.Steps) != 2 || done.Steps[1].Text != "30 thread tokens" {
		t.Fatal(done)
	}
	failed := parseLines(append(lines, received(`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t","status":"failed","error":{"message":"failed"}}}}`)))
	if !failed.Result || !failed.ReplyError || failed.Reply != "failed" {
		t.Fatal(failed)
	}
}

func TestCodexSteerDuringReply(t *testing.T) {
	lines := []acpLine{
		sent(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"bbflow"}}}`),
		sent(`{"id":3,"method":"turn/start","params":{"threadId":"th"}}`),
		received(`{"id":3,"result":{"turn":{"id":"t"}}}`),
		received(`{"method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"t","itemId":"a","delta":"Tides"}}`),
	}
	p := newChatParser(&protocol.ChatTurn{}, "")
	for _, line := range lines {
		p.line(line.kind, []byte(line.text))
	}
	p.turn.Steps = append(p.turn.Steps, protocol.ChatStep{Kind: protocol.ChatText, Name: "User", Input: "9"})
	p.line(history.EventStdout, []byte(`{"method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"t","itemId":"a","delta":" rise"}}`))
	p.line(history.EventStdout, []byte(`{"method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"t","itemId":"b","delta":"Volcano"}}`))
	p.finish()
	if s := p.turn.Steps; len(s) != 3 || s[0].Name != "" || s[0].Text != "Tides rise" || s[1].Name != "User" || s[2].Name != "Partial" || s[2].Text != "Volcano" {
		t.Fatalf("streaming: %+v", s)
	}
	p.line(history.EventStdout, []byte(`{"method":"item/completed","params":{"threadId":"th","turnId":"t","item":{"type":"agentMessage","id":"b","text":"Volcanoes erupt."}}}`))
	p.line(history.EventStdout, []byte(`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t","status":"completed"}}}`))
	p.finish()
	if s := p.turn.Steps; len(s) != 2 || s[0].Text != "Tides rise" || s[1].Name != "User" || p.turn.Reply != "Volcanoes erupt." {
		t.Fatalf("complete: %+v", p.turn)
	}
}

func TestCodexCompletionWithoutFollowUpReply(t *testing.T) {
	for _, rejected := range []bool{false, true} {
		p := newChatParser(&protocol.ChatTurn{}, "")
		for _, line := range []acpLine{
			sent(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"bbflow"}}}`),
			sent(`{"id":3,"method":"turn/start","params":{"threadId":"th"}}`),
			received(`{"id":3,"result":{"turn":{"id":"t"}}}`),
			received(`{"method":"item/completed","params":{"threadId":"th","turnId":"t","item":{"type":"agentMessage","id":"a","text":"Already done"}}}`),
		} {
			p.line(line.kind, []byte(line.text))
		}
		p.turn.Steps = append(p.turn.Steps, protocol.ChatStep{Kind: protocol.ChatText, Name: "User", Input: "9"})
		if rejected {
			p.rejected = []int{1}
		}
		p.line(history.EventStdout, []byte(`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t","status":"completed"}}}`))
		p.finish()
		if !p.turn.Result {
			t.Fatal("lost completed status")
		}
		if rejected {
			if p.turn.Reply != "Already done" || len(p.turn.Steps) != 0 {
				t.Fatalf("lost final reply: %+v", p.turn)
			}
		} else if s := p.turn.Steps; p.turn.Reply != "" || len(s) != 2 || s[0].Text != "Already done" || s[1].Name != "User" {
			t.Fatalf("unexpected answer to the follow-up: %+v", p.turn)
		}
	}
}

func TestCodexActivity(t *testing.T) {
	p := newChatParser(&protocol.ChatTurn{}, "")
	for _, line := range []acpLine{
		sent(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"bbflow"}}}`),
		sent(`{"id":3,"method":"turn/start","params":{"threadId":"th"}}`),
		received(`{"id":3,"result":{"turn":{"id":"t"}}}`),
	} {
		p.line(line.kind, []byte(line.text))
	}
	update := func(at, text string) protocol.ChatTurn {
		p.at = at
		p.line(history.EventStdout, []byte(text))
		snapshot := *p.turn
		p.codex.activity(&snapshot)
		return snapshot
	}
	const retry = `{"method":"error","params":{"threadId":"th","turnId":"t","willRetry":true,"error":{"message":"Reconnecting... 1/5","additionalDetails":"Selected model is at capacity."}}}`
	first := update("a", retry)
	if first.Retry != "Reconnecting... 1/5 · Selected model is at capacity." || first.LastUpdate != "a" || first.Result || len(first.Steps) != 0 {
		t.Fatal(first)
	}
	for _, other := range []string{strings.Replace(retry, `"th"`, `"another"`, 1), strings.Replace(retry, `"t"`, `"other"`, 1)} {
		if got := update("b", other); got.LastUpdate != "a" || got.Retry != first.Retry {
			t.Fatal(got)
		}
	}
	if got := update("c", `{"method":"thread/tokenUsage/updated","params":{"threadId":"th","turnId":"t"}}`); got.Retry != first.Retry || got.LastUpdate != "c" {
		t.Fatal(got)
	}
	if got := update("d", `{"method":"item/agentMessage/delta","params":{"threadId":"th","turnId":"t","delta":"Back"}}`); got.Retry != "" || got.LastUpdate != "d" {
		t.Fatal(got)
	}
	update("e", retry)
	if got := update("f", `{"method":"item/started","params":{"threadId":"th","turnId":"t","item":{"type":"commandExecution","id":"cmd","command":"pwd"}}}`); got.Retry != "" || got.LastUpdate != "" {
		t.Fatal(got)
	}
	const review = `{"method":"item/autoApprovalReview/started","params":{"threadId":"th","turnId":"t","reviewId":"r1"}}`
	update("g", review)
	update("h", strings.Replace(review, "r1", "r2", 1))
	end := strings.Replace(review, "started", "completed", 1)
	if got := update("i", end); !got.Reviewing || got.LastUpdate != "" || len(got.Steps) != 1 {
		t.Fatal(got)
	}
	if got := update("j", strings.Replace(end, "r1", "r2", 1)); got.Reviewing || got.LastUpdate != "" {
		t.Fatal(got)
	}
	update("k", retry)
	if got := update("l", `{"method":"item/completed","params":{"threadId":"th","turnId":"t","item":{"type":"commandExecution","id":"cmd","command":"pwd"}}}`); got.LastUpdate != "l" || got.Retry != first.Retry {
		t.Fatal(got)
	}
	if got := update("m", strings.Replace(retry, "true", "false", 1)); got.Retry != "" {
		t.Fatal(got)
	}
	if p.turn.LastUpdate != "" || p.turn.Reviewing || p.turn.Retry != "" || len(p.turn.Steps) != 1 {
		t.Fatal(p.turn)
	}
}

func TestLiveCodexActivity(t *testing.T) {
	s, sid := composerServer(t)
	run, err := s.store.NewChatRun(sid, history.ChatPrint, "codex", "Codex", history.Choices{})
	if err != nil {
		t.Fatal(err)
	}
	r := &runningSession{id: sid, chat: true}
	add := func(line acpLine) string {
		t.Helper()
		e, err := s.store.Append(sid, run.ID, line.kind, []byte(line.text+"\n"), "")
		if err != nil {
			t.Fatal(err)
		}
		return e.Created
	}
	read := func() protocol.ChatTurn {
		t.Helper()
		record, err := s.store.RunRecord(sid, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		var turn protocol.ChatTurn
		if err := r.liveChat(t.Context(), s.store, record, &turn); err != nil {
			t.Fatal(err)
		}
		return turn
	}
	add(sent(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"bbflow"}}}`))
	add(sent(`{"id":3,"method":"turn/start","params":{"threadId":"th"}}`))
	add(received(`{"id":3,"result":{"turn":{"id":"t"}}}`))
	add(received(`{"method":"item/permissions/requestApproval","id":7,"params":{"threadId":"th","turnId":"t","itemId":"access"}}`))
	answer := add(sent(`{"id":7,"result":{"permissions":{"network":{"enabled":true}}}}`))
	add(received(`{"method":"serverRequest/resolved","params":{"threadId":"th","requestId":7}}`))
	if got := read(); got.LastUpdate != answer {
		t.Fatal(got)
	}
	add(received(`{"method":"error","params":{"threadId":"th","turnId":"t","willRetry":true,"error":{"message":"Reconnecting... 1/5"}}}`))
	const usage = `{"method":"thread/tokenUsage/updated","params":{"threadId":"th","turnId":"t","tokenUsage":{"total":{"totalTokens":800}}}}`
	add(received(usage))
	add(received(usage))
	if got := read(); got.Retry != "Reconnecting... 1/5" {
		t.Fatal(got)
	}
	add(received(strings.Replace(usage, "800", "900", 1)))
	if got := read(); got.Retry != "" {
		t.Fatal(got)
	}
	add(received(`{"method":"item/autoApprovalReview/started","params":{"threadId":"th","turnId":"t","reviewId":"r1"}}`))
	if got := read(); !got.Reviewing {
		t.Fatal(got)
	}
	add(received(`{"method":"turn/completed","params":{"threadId":"th","turn":{"id":"t","status":"completed"}}}`))
	if got := read(); !got.Result || got.Reviewing || got.LastUpdate != "" || got.Retry != "" {
		t.Fatal(got)
	}
}
