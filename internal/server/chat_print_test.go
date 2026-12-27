package server

import (
	"encoding/json"
	"strings"
	"testing"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

func TestPrintStreams(t *testing.T) {
	for _, tc := range []struct{ name, delta, message, end, summary, detail string }{
		{"Claude", `{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hi"}}}`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"HiHi"}]}}`,
			`{"type":"result","result":"HiHi","usage":{"input_tokens":2,"output_tokens":6,"cache_read_input_tokens":10,"cache_creation_input_tokens":4,"output_tokens_details":{"thinking_tokens":3}},"total_cost_usd":0.012}`,
			"22 tokens · thread cost $0.012 reported", "16 input · 6 output · 10 cache read · 4 cache write · 3 reasoning"},
		{"Pi", `{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"Hi"}}`,
			`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"HiHi"}],"usage":{"input":3,"output":2,"cacheRead":7,"cacheWrite":1,"cost":{"total":0.00004}}}}`,
			`{"type":"agent_end","messages":[]}`, "13 tokens · $0.00004 estimated", "11 input · 2 output · 7 cache read · 1 cache write"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			partial := []acpLine{received(tc.delta), received(tc.delta)}
			if got := parseLines(partial); got.Result || len(got.Steps) != 1 || got.Steps[0].Text != "HiHi" || got.Steps[0].Name != "Partial" {
				t.Fatalf("partial %+v", got)
			}
			got := parseLines(append(partial, received(tc.message), received(tc.end)))
			if !got.Result || got.Reply != "HiHi" || len(got.Steps) != 1 || got.Steps[0].Text != tc.summary || got.Steps[0].Output != tc.detail {
				t.Fatalf("end %+v", got)
			}
		})
	}
}

func TestClaudeInputAfterResult(t *testing.T) {
	input := sent(`{"type":"user","uuid":"next"}`)
	failed := received(`{"type":"result","is_error":true,"result":"Limit reached","user_message_uuids":["first"]}`)
	last := received(`{"type":"result","result":"Two","user_message_uuids":["next"]}`)
	if got := parseLines([]acpLine{failed, input}); !got.Result || !got.ReplyError || got.Reply != "Limit reached" {
		t.Fatalf("lost the error after a late write: %+v", got)
	}
	first := received(`{"type":"result","result":"Context usage","user_message_uuids":["first"]}`)
	for _, lines := range [][]acpLine{{first, input, last}, {input, first, last}} {
		got := parseLines(lines)
		if !got.Result || got.Reply != "Two" || len(got.Steps) != 1 || got.Steps[0].Text != "Context usage" {
			t.Fatalf("lost the earlier result: %+v", got)
		}
	}
	partial := received(`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Tw"}}}`)
	if got := parseLines([]acpLine{failed, input, partial}); got.Result || got.ReplyError || got.Reply != "" || len(got.Steps) != 2 || got.Steps[0].Text != "Limit reached" {
		t.Fatalf("stale error while streaming: %+v", got)
	}
	assistant := received(`{"type":"assistant","message":{"content":[{"type":"text","text":"Context usage"}]}}`)
	if got := parseLines([]acpLine{assistant, first, input, last}); len(got.Steps) != 1 || got.Steps[0].Text != "Context usage" {
		t.Fatalf("duplicated the previous message: %+v", got)
	}
}

func TestClaudeBackgroundResults(t *testing.T) {
	lines := []acpLine{
		sent(`{"type":"user","uuid":"first"}`),
		received(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a"}]}`),
		received(`{"type":"assistant","message":{"content":[{"type":"text","text":"Started"}]}}`),
		received(`{"type":"result","result":"Started","user_message_uuids":["first"]}`),
	}
	if got := parseLines(lines); got.Result || got.Reply != "" || len(got.Steps) != 1 || got.Steps[0].Text != "Started" {
		t.Fatalf("expected a single progress message while Send now is available: %+v", got)
	}
	if got := parseLines(append(lines, received(`{"type":"result","is_error":true,"result":"Failed"}`))); !got.Result || !got.ReplyError || got.Reply != "Failed" {
		t.Fatalf("lost the error during background work: %+v", got)
	}
	lines = append(lines,
		sent(`{"type":"user","uuid":"second"}`),
		received(`{"type":"result","result":"Received","user_message_uuids":["second"]}`),
		received(`{"type":"system","subtype":"background_tasks_changed","tasks":[]}`),
	)
	if got := parseLines(lines); got.Result || len(got.Steps) != 2 || got.Steps[1].Text != "Received" {
		t.Fatalf("lost the follow-up while waiting for the task reply: %+v", got)
	}
	done := received(`{"type":"result","result":"Done"}`)
	if got := parseLines(append(lines, done)); !got.Result || got.Reply != "Done" || len(got.Steps) != 2 {
		t.Fatalf("missing final task reply: %+v", got)
	}
	if got := parseLines(append(lines, sent(`{"type":"user","uuid":"third"}`), done)); got.Result || len(got.Steps) != 3 || got.Steps[2].Text != "Done" {
		t.Fatalf("task reply hid the pending follow-up: %+v", got)
	}
}

func TestClaudeResumedTaskResult(t *testing.T) {
	input := sent(`{"type":"user","uuid":"first"}`)
	queued := received(`{"type":"command_lifecycle","command_uuid":"first","state":"queued"}`)
	running := received(`{"type":"system","subtype":"session_state_changed","state":"running"}`)
	idle := received(`{"type":"system","subtype":"session_state_changed","state":"idle"}`)
	init := received(`{"type":"system","subtype":"init"}`)
	stopped := received(`{"type":"result","result":""}`)
	answer := received(`{"type":"result","result":"Answer","user_message_uuids":["first"]}`)
	for _, tc := range []struct{ before, after []acpLine }{
		{[]acpLine{input, queued, stopped}, []acpLine{answer}},
		{[]acpLine{input, running, init, stopped, idle}, []acpLine{running, queued, init, answer, idle}},
	} {
		if turn := parseLines(tc.before); turn.Result || len(turn.Steps) != 0 {
			t.Fatal("the resumed task answered the opening message")
		}
		turn := parseLines(append(tc.before, tc.after...))
		if !turn.Result || turn.Reply != "Answer" || len(turn.Steps) != 0 {
			t.Fatalf("unexpected reply after resume: %+v", turn)
		}
	}
}

func TestClaudeTaskEndsDuringReply(t *testing.T) {
	long := strings.Repeat("planet ", 1600) + "last"
	lines := []acpLine{
		received(`{"type":"system","subtype":"session_state_changed","state":"running"}`),
		sent(`{"type":"user","uuid":"first"}`),
		received(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a"}]}`),
		received(`{"type":"system","subtype":"background_tasks_changed","tasks":[]}`),
		received(`{"type":"assistant","message":{"content":[{"type":"text","text":"` + long + `"}]}}`),
		received(`{"type":"result","result":"` + long + `","user_message_uuids":["first"]}`),
	}
	turn := parseLines(lines)
	if turn.Result || len(turn.Steps) != 1 || turn.Steps[0].Text != long || !strings.Contains(chatTranscript(turn, false), long) {
		t.Fatal("lost the long answer before the task reply")
	}
	lines = append(lines, received(`{"type":"system","subtype":"init"}`), received(`{"type":"result","result":"Done"}`))
	if parseLines(lines).Result {
		t.Fatal("accepted a result before idle")
	}
	turn = parseLines(append(lines, received(`{"type":"system","subtype":"session_state_changed","state":"idle"}`)))
	if !turn.Result || turn.Reply != "Done" || len(turn.Steps) != 1 || turn.Steps[0].Text != long {
		t.Fatal("expected the complete progress message and one final answer")
	}
	// An earlier recording has no session state events. The next init
	// still distinguishes the task reply from the long answer.
	turn = parseLines(lines[1:])
	if !turn.Result || turn.Reply != "Done" || len(turn.Steps) != 1 || turn.Steps[0].Text != long {
		t.Fatal("lost the long answer on replay without state events")
	}
}

func TestClaudeLongBackgroundReply(t *testing.T) {
	long := strings.Repeat("x", chatReply+1)
	turn := parseLines([]acpLine{
		received(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"a"}]}`),
		received(`{"type":"assistant","message":{"content":[{"type":"text","text":"` + long + `"}]}}`),
		received(`{"type":"result","result":"` + long + `"}`),
	})
	if turn.Result || len(turn.Steps) != 1 || turn.Steps[0].Text != long || fitTurn(turn).Steps[0].Text != cut(long, chatReply) {
		t.Fatal("expected full recorded text and the reply limit in the view")
	}
}

func TestClaudeFollowUpUsage(t *testing.T) {
	lines := []acpLine{
		sent(`{"type":"user","uuid":"next"}`),
		received(`{"type":"result","user_message_uuids":["first"],"result":"One","usage":{"input_tokens":2,"output_tokens":6,"cache_read_input_tokens":10,"cache_creation_input_tokens":4,"output_tokens_details":{"thinking_tokens":3}},"total_cost_usd":0.012}`),
	}
	for _, test := range []struct{ last, summary, breakdown string }{
		{`{"input_tokens":4,"output_tokens":5,"cache_read_input_tokens":1,"cache_creation_input_tokens":2,"output_tokens_details":{"thinking_tokens":2}}`,
			"34 tokens · thread cost $0.02 reported", "23 input · 11 output · 11 cache read · 6 cache write · 5 reasoning"},
		{`{"input_tokens":0,"output_tokens":0}`,
			"22 tokens · thread cost $0.02 reported", "16 input · 6 output · 10 cache read · 4 cache write · 3 reasoning"},
	} {
		turn := parseLines(append(lines, received(`{"type":"result","user_message_uuids":["next"],"result":"Two","usage":`+test.last+`,"total_cost_usd":0.02}`)))
		if got := printUsage(turn); got == nil || got.Text != test.summary || got.Output != test.breakdown {
			t.Fatalf("usage: %+v", got)
		}
	}
	for _, cost := range []string{"", `,"total_cost_usd":0`} {
		turn := parseLines(append(lines, received(`{"type":"result","is_error":true,"result":"Error","usage":{"input_tokens":0}`+cost+`}`)))
		if got := printUsage(turn); got == nil || got.Text != "22 tokens · thread cost $0.012 reported" {
			t.Fatalf("lost cumulative cost: %+v", got)
		}
	}
}

func TestPrintTools(t *testing.T) {
	claude := parseLines([]acpLine{
		received(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"TodoWrite","id":"a","input":{"todos":[{"content":"Edit","status":"in_progress"}]}},{"type":"tool_use","name":"Edit","id":"b","input":{"file_path":"x","old_string":"red","new_string":"blue"}}]}}`),
		received(`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b","content":"updated"}]},"tool_use_result":{"structuredPatch":[{"oldStart":3,"lines":["-red","+blue"]}]}}`),
	})
	if len(claude.Steps) != 3 || claude.Steps[0].Text != "▶ Edit" || !strings.Contains(claude.Steps[2].Text, "old_string") || claude.Steps[2].Output != "[diff x] line 3\n- red\n+ blue\nupdated" {
		t.Fatalf("Claude %+v", claude)
	}
	pi := []acpLine{
		received(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c","name":"edit","arguments":{"path":"x"}}],"usage":{"input":3}}}`),
		received(`{"type":"tool_execution_update","toolCallId":"c","partialResult":{"content":[{"type":"text","text":"working"}]}}`),
	}
	if got := parseLines(pi); got.Steps[0].Output != "working" || got.Steps[0].Done {
		t.Fatal(got)
	}
	done := parseLines(append(pi, received(`{"type":"tool_execution_end","toolCallId":"c","result":{"content":[{"type":"text","text":"ok"}],"details":{"patch":"@@ -1 +1 @@\n-abc\n+def"}}}`),
		received(`{"type":"message_end","message":{"role":"assistant","usage":{"output":2}}}`)))
	if !done.Steps[0].Done || !strings.Contains(done.Steps[0].Output, "-abc\n+def") || done.Steps[1].Text != "5 tokens" {
		t.Fatal(done)
	}
}

func TestPrintCodex(t *testing.T) {
	got := parseLines([]acpLine{
		received(`{"type":"item.started","item":{"id":"1","type":"todo_list","items":[{"text":"read","completed":false}]}}`),
		received(`{"type":"item.updated","item":{"id":"1","type":"todo_list","items":[{"text":"read","completed":true}]}}`),
		received(`{"type":"item.completed","item":{"id":"2","type":"mcp_tool_call","server":"docs","tool":"lookup","arguments":{"query":"hello"},"result":{"text":"found"}}}`),
		received(`{"type":"item.started","item":{"id":"3","type":"file_change","changes":[{"kind":"add","path":"new.txt"}]}}`),
		{history.EventStderr, "ERROR codex_core::tools::router: error=approval request failed"},
		received(`{"type":"item.completed","item":{"id":"3","type":"file_change","changes":[{"kind":"add","path":"new.txt"}],"status":"failed"}}`),
		received(`{"type":"turn.completed","usage":{"input_tokens":15,"cached_input_tokens":11,"output_tokens":4,"reasoning_output_tokens":2}}`),
	})
	if len(got.Steps) != 4 || got.Steps[0].Text != "✓ read" || got.Steps[1].Input != "docs · lookup" || !strings.Contains(got.Steps[1].Output, "found") || !got.Steps[2].Error || len(got.Denials) != 1 || got.Denials[0] != "File changes: Add new.txt" || got.Steps[3].Text != "19 thread tokens" || got.Steps[3].Output != "15 input · 4 output · 11 cache read · 2 reasoning" {
		t.Fatalf("%+v", got)
	}
}

func TestPrintAttachments(t *testing.T) {
	s, id := composerServer(t)
	file, err := s.upload(id, "a'b.png", "image/png", []byte("abc"))
	if err != nil {
		t.Fatal(err)
	}
	other := protocol.Attachment{MediaType: "application/octet-stream", Path: "/other.bin", Size: 7}
	first := &firstMessage{session: id, draft: protocol.Draft{Text: "test"}, file: "'MESSAGE'", text: "fallback", attachments: []protocol.Attachment{file, other}}
	var turn agent.CodexTurn
	codexFiles(&turn, first)
	if len(turn.Images) != 1 || turn.Images[0] != file.Path || strings.Contains(turn.Text, ".png") || !strings.Contains(turn.Text, "/other.bin") {
		t.Fatal(turn)
	}
	for _, tool := range []plugin.ID{builtin.PiID, builtin.ClaudeID} {
		cmd, text, err := s.printFiles(builtinManifest(tool), "tool", first)
		if err != nil || !strings.Contains(text, "/other.bin") || !strings.Contains(text, "test") || strings.Contains(text, ".png") {
			t.Fatalf("%s: %q %q %v", tool, cmd, text, err)
		}
		switch tool {
		case builtin.ClaudeID:
			if !json.Valid([]byte(text)) || !strings.Contains(text, `"data":"YWJj"`) || cmd != "tool" {
				t.Fatal(cmd, text)
			}
		case builtin.PiID:
			if !strings.Contains(cmd, shellQuote("@"+file.Path)+" -- ") {
				t.Fatal(cmd)
			}
		}
	}
	cmd, text, err := s.printFiles(builtinManifest(builtin.PiID), strings.Repeat("a", 950), first)
	if err != nil || strings.Contains(cmd, "@") || !strings.Contains(text, ".png") {
		t.Fatal(cmd, text, err)
	}
}

func TestClaudeCommands(t *testing.T) {
	choices := claudeCommands([]byte(`{"type":"system","subtype":"init","slash_commands":["context","unsafe","context"],"terminal_slash_commands":["usage"]}`))
	if len(choices) != 1 || choices[0].Name != "context" {
		t.Fatal(choices)
	}
}
