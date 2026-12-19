package server

import (
	"strings"
	"testing"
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
