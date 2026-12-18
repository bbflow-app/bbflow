package server

import (
	"testing"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func TestChatUsageAcrossPages(t *testing.T) {
	s, _ := composerServer(t)
	dir := t.TempDir()
	project, err := s.addProject("Project", dir)
	if err != nil {
		t.Fatal(err)
	}
	se, err := s.store.CreatePreparation("Chat", dir, project.ID, history.Preparation{Chat: true, Command: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	record := func(tool string, lines ...string) int64 {
		t.Helper()
		run, err := s.store.NewChatRun(se.ID, history.ChatPrint, tool, tool, history.Choices{})
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range lines {
			if _, err := s.store.Append(se.ID, run.ID, history.EventStdout, []byte(line+"\n"), ""); err != nil {
				t.Fatal(err)
			}
		}
		run.Status, run.Ended = history.RunExited, history.Now()
		if err := s.store.SaveRun(run); err != nil {
			t.Fatal(err)
		}
		record, err := s.store.RunRecord(se.ID, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		return record.Last
	}
	var through int64
	add := func(tool string, lines ...string) protocol.ChatTurn {
		t.Helper()
		record(tool, lines...)
		page, err := s.chatTurnPage(t.Context(), se.ID, "", through)
		if err != nil || len(page.Turns) != 1 {
			t.Fatal(page, err)
		}
		through = page.Through
		return page.Turns[0]
	}
	const thread = `{"type":"thread.started","thread_id":"one"}`
	const first = `{"type":"turn.completed","usage":{"input_tokens":12000,"cached_input_tokens":9000,"output_tokens":400,"reasoning_output_tokens":30}}`
	const second = `{"type":"turn.completed","usage":{"input_tokens":13000,"cached_input_tokens":9900,"output_tokens":550,"reasoning_output_tokens":50}}`
	const claude = `{"type":"result","session_id":"two","usage":{"input_tokens":10,"cache_read_input_tokens":20,"cache_creation_input_tokens":30,"output_tokens":5},"total_cost_usd":0.01}`
	turns := []protocol.ChatTurn{
		add("codex", thread, first),
		add("codex", thread, second),
		add("codex", thread, second),
		add("codex", thread, first),
		add("codex", thread, `{"type":"turn.failed"}`),
		add("codex", thread, second),
		add("codex", `{"type":"thread.started","thread_id":"two"}`, first),
		add("claude", claude),
		add("claude", claude),
		add("claude", claude),
		add("claude", `{"type":"result","session_id":"two"}`),
		add("claude", claude),
		// Legacy turns can lack a tool ID. Never subtract across that gap.
		add("", thread, first),
		add("codex", `{"type":"thread.started","thread_id":"three"}`, second),
	}
	want := []string{
		"12400 tokens · 12400 thread tokens",
		"1150 tokens · 13550 thread tokens",
		"0 tokens · 13550 thread tokens",
		"12400 thread tokens",
		"",
		"13550 thread tokens",
		"12400 tokens · 12400 thread tokens",
		"65 tokens · thread cost $0.01 reported · 65 thread tokens",
		"65 tokens · thread cost $0.01 reported · 130 thread tokens",
		"65 tokens · thread cost $0.01 reported · 195 thread tokens",
		"",
		"65 tokens · thread cost $0.01 reported",
		"12400 thread tokens",
		"13550 thread tokens",
	}
	check := func(turn protocol.ChatTurn) {
		t.Helper()
		step := printUsage(turn)
		var text string
		if step != nil {
			text = step.Text
		}
		if text != want[turn.Number-1] {
			t.Fatalf("turn %d: got %q, want %q", turn.Number, text, want[turn.Number-1])
		}
		if turn.Number == 2 && step.Output != "1000 input · 150 output · 900 cache read · 20 reasoning" {
			t.Fatal(step.Output)
		}
	}
	for _, turn := range turns {
		check(turn)
	}
	// A complete read uses the original reports, even after incremental reads.
	all, err := s.chatTurns(t.Context(), se.ID)
	if err != nil || len(all) != len(turns) {
		t.Fatal(len(all), err)
	}
	for _, turn := range all {
		check(turn)
	}

	// Request only the latest turn before any earlier report has been parsed.
	// The Claude Code example crosses a batch boundary.
	through = record("codex", thread, first)
	if step := printUsage(add("codex", thread, second)); step == nil || step.Text != want[1] {
		t.Fatalf("uncached Codex baseline: %+v", step)
	}
	for range 17 {
		through = record("claude", claude)
	}
	if step := printUsage(add("claude", claude)); step == nil || step.Text != "65 tokens · thread cost $0.01 reported · 1170 thread tokens" {
		t.Fatalf("uncached Claude Code total: %+v", step)
	}
}
