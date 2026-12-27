package history

import (
	"fmt"
	"math"
	"reflect"
	"testing"
)

// A turn from before the exact message links has the source legacy and no linked
// draft. Its message is the first pending draft before the next turn.
func TestChatReadsLegacyTurns(t *testing.T) {
	s := testStore(t)
	sid := create(t, s).ID
	execSQL(t, s.db, fmt.Sprintf(`INSERT INTO runs(id,session_id,status,started,ended) VALUES('old','%s','exited','2026-10-01','2026-10-02');
 INSERT INTO chat_turns(run_id,protocol,message_source) VALUES('old','pty','legacy')`, sid))
	start := []byte(`{"tool":"Removed","toolId":"old","choices":{"model":"opus"}}`)
	if _, err := s.Append(sid, "old", EventStart, start, ""); err != nil {
		t.Fatal(err)
	}
	draft, err := s.Append(sid, "", EventDraft, []byte(`{"pending":true,"text":"hello"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	batch, _, err := s.ChatBatch(sid, math.MaxInt64)
	if err != nil || len(batch) != 1 || !batch[0].Legacy || batch[0].Protocol != "pty" || !reflect.DeepEqual(batch[0].Start, start) || batch[0].MessageSeq != 0 {
		t.Fatal(batch, err)
	}
	if sent, err := s.ChatMessage(batch[0]); err != nil || sent == nil || sent.Seq != draft.Seq {
		t.Fatal(sent, err)
	}
}

func TestChatInitAfterState(t *testing.T) {
	s := testStore(t)
	sid := create(t, s).ID
	run, err := s.NewChatRun(sid, ChatPrint, "claude", "Claude Code", Choices{})
	if err != nil {
		t.Fatal(err)
	}
	const init = `{"type":"system","subtype":"init","slash_commands":["context"]}`
	for _, line := range []string{
		`{"type":"system","subtype":"session_state_changed","state":"running"}`,
		`{"type":"command_lifecycle","state":"queued"}`,
		init,
	} {
		e, err := s.Append(sid, run.ID, EventStdout, []byte(line), "")
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.ChatInit(sid, run.ID, e.Seq)
		if err != nil || (line == init) != (string(got) == init) {
			t.Fatalf("init after %s: %s, %v", line, got, err)
		}
	}
}

func TestChatWritesAreAtomic(t *testing.T) {
	s := testStore(t)
	sid := create(t, s).ID
	other := create(t, s).ID
	run, err := s.NewChatRun(sid, ChatPrint, "builtin-claude", "Claude Code", Choices{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Append(other, run.ID, EventStdout, []byte("wrong"), ""); err == nil {
		t.Fatal("accepted another session")
	}
	if _, err = s.Append(sid, run.ID, EventStart, []byte(`{"chat":"print"}`), ""); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"pending":true,"text":"first"}`)
	if _, err = s.SaveChatDraft(other, run.ID, 0, data); err == nil {
		t.Fatal("linked a draft from another session")
	}
	if e, err := s.LatestDraft(other); err != nil || e.Seq != 0 {
		t.Fatal(e, err)
	}
	seq, err := s.SaveChatDraft(sid, run.ID, 0, data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveChatDraft(sid, run.ID, seq, data); err == nil {
		t.Fatal("overwrote the send link")
	}
	run.Status = RunExited
	if err = s.SaveRun(run); err != nil {
		t.Fatal(err)
	}
	batch, _, err := s.ChatBatch(sid, math.MaxInt64)
	if err != nil || len(batch) != 1 || batch[0].MessageSeq != seq {
		t.Fatal(batch, err)
	}
	record := batch[0].RunRecord
	result := ChatResult{Result: true, Reply: "first", Native: "native-1", Steps: []ChatStep{{Kind: ChatTool, Name: "Bash", Done: true, Error: true}}, Denials: []string{"denial", "denial"}, DenialSteps: map[int]int{1: 0}}
	if err = s.SaveChatResult(record, result, []LoggedRow{{TerminalRow: TerminalRow{Text: "first"}, Seq: record.Last}}); err != nil {
		t.Fatal(err)
	}
	execSQL(t, s.db, `CREATE TRIGGER reject_row BEFORE INSERT ON search_rows BEGIN SELECT raise(ABORT,'fixture'); END;`)
	if err = s.SaveChatResult(record, ChatResult{Reply: "second"}, []LoggedRow{{Seq: record.Last}}); err == nil {
		t.Fatal("saved an incomplete result")
	}
	if got, err := s.ChatResults(batch); err != nil || !reflect.DeepEqual(got[run.ID], &result) {
		t.Fatal(got, err)
	}
	if got := sqlRows(t, s.db, "SELECT text FROM search_rows"); got[0][0] != "first" {
		t.Fatal(got)
	}
	if turns, err := s.RunsToCompact(); err != nil || len(turns) != 0 {
		t.Fatal(turns, err)
	}
	execSQL(t, s.db, "UPDATE chat_turns SET parser_version=0")
	if got, err := s.ChatResults(batch); err != nil || len(got) != 0 {
		t.Fatal("used an old parse", got, err)
	}
	execSQL(t, s.db, "UPDATE chat_turns SET parser_version=1")
	if _, err = s.Append(sid, run.ID, EventStdout, []byte("late"), ""); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveChatResult(record, result, nil); err == nil {
		t.Fatal("accepted a stale replay")
	}
	batch, _, err = s.ChatBatch(sid, math.MaxInt64)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ChatResults(batch); err != nil || len(got) != 0 {
		t.Fatal("used a stale result", got, err)
	}
	if _, _, _, _, fresh, err := s.ChatResume(sid, math.MaxInt64); err != nil || fresh {
		t.Fatal(fresh, err)
	}
}
