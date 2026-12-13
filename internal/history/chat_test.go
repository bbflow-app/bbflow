package history

import (
	"math"
	"reflect"
	"testing"
)

func TestFormat38MixedArchive(t *testing.T) {
	path, db := oldDatabase(t, 37)
	execSQL(t, db, `
 UPDATE settings SET data=json_set(data,'$.chat',json('true'),'$.defaultTool','builtin-codex',
 '$.tools[0].profiles',json('[{"id":"daily","name":"Daily","model":"one"}]'),
 '$.tools[1].profiles',json('[{"id":"daily","name":"Daily","model":"two"}]'),
 '$.tools[1].defaultProfile','daily');
 UPDATE preparations SET data=json_set(data,'$.chat',json('true'));
 INSERT INTO runs(id,session_id,status,started) VALUES('second','saved','interrupted','2026-10-03');
 INSERT INTO events(seq,session_id,run_id,kind,data,created) VALUES
 (50,'saved','second','start',CAST('{"chat":"acp","toolId":"old","tool":"Removed","choices":{"model":"opus","effort":"low","permission":"ask"}}' AS BLOB),'2026-10-03'),
 (51,'saved','','draft',CAST('{"pending":true,"text":"hello"}' AS BLOB),'2026-10-03'),
 (52,'saved','second','stdin',x'0001ff','2026-10-03'),
 (53,'saved','second','stdout',x'80ff','2026-10-03'),
 (54,'saved','second','stderr',x'000d0a','2026-10-03'),
 (55,'active','unmatched','notice',x'0000','2026-10-03');
 INSERT INTO terminal_rows VALUES('finished',7,0,'café',43);
 UPDATE events SET quiet=1 WHERE seq=42;`)
	before := sqlRows(t, db, "SELECT * FROM events ORDER BY seq")
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := sqlRows(t, s.db, "SELECT * FROM events ORDER BY seq"); !reflect.DeepEqual(got, before) {
		t.Fatal("lost original recording", got)
	}
	if got := sqlRows(t, s.db, `SELECT (SELECT count(*) FROM event_log),(SELECT count(*) FROM terminal_io),
 (SELECT count(*) FROM chat_io),(SELECT count(*) FROM session_event_data),(SELECT count(*) FROM terminal_rows)`); !reflect.DeepEqual(got, [][]any{{int64(11), int64(2), int64(3), int64(6), int64(1)}}) {
		t.Fatal(got)
	}
	if got := sqlRows(t, s.db, `SELECT run_id,protocol,tool_id,model,permission,message_source,message_seq FROM chat_turns ORDER BY run_id`); !reflect.DeepEqual(got, [][]any{{"finished", "pty", "removed-tool", "", "", "legacy", nil}, {"second", "acp", "old", "opus", "ask", "legacy", nil}}) {
		t.Fatal(got)
	}
	if got := sqlRows(t, s.db, "SELECT mode,json_type(data,'$.chat') FROM sessions JOIN preparations ON id=session_id"); !reflect.DeepEqual(got, [][]any{{"chat", nil}}) {
		t.Fatal(got)
	}
	batch, _, err := s.ChatBatch("saved", math.MaxInt64)
	if err != nil || len(batch) != 2 {
		t.Fatal(batch, err)
	}
	sent, err := s.ChatMessage(batch[0])
	// The first pending send after the previous run is still uncertain.
	if err != nil || sent == nil || sent.Seq != 45 || sent.Next == nil {
		t.Fatal(sent, err)
	}
	settings, err := s.Settings()
	if err != nil || !settings.Chat || settings.DefaultTool != "builtin-codex" || settings.Tools[0].Profiles[0].Model != "one" || settings.Tools[1].Default().Model != "two" {
		t.Fatal(settings, err)
	}
	if err = s.SetDraftMode(false); err != nil {
		t.Fatal(err)
	}
	settings.Appearance = "light"
	saved, err := s.SaveSettings(settings)
	if err != nil || saved.Chat || saved.Revision != 10 {
		t.Fatal(saved, err)
	}
	if got := sqlRows(t, s.db, "PRAGMA integrity_check"); got[0][0] != "ok" {
		t.Fatal(got)
	}
}

func TestFormat38ReservesRemovedSequences(t *testing.T) {
	for _, blocks := range []bool{false, true} {
		path, db := oldDatabase(t, 37)
		execSQL(t, db, "DELETE FROM events")
		want := int64(901)
		if blocks {
			execSQL(t, db, "INSERT INTO terminal_blocks VALUES('finished',920,950,2,2,x'00',x'00')")
			want = 951
		}
		db.Close()
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		event, err := s.Append("saved", "", EventNotice, nil, "")
		s.Close()
		if err != nil || event.Seq != want {
			t.Fatal(event, err)
		}
	}
}

func TestFormat38FailureKeepsOriginalTables(t *testing.T) {
	path, db := oldDatabase(t, 37)
	execSQL(t, db, `UPDATE preparations SET data=json_set(data,'$.chat',json('true'));
 CREATE TRIGGER reject_mode BEFORE UPDATE ON preparations BEGIN SELECT raise(ABORT,'fixture'); END;`)
	before := snapshotDatabase(t, db)
	db.Close()
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("upgrade should roll back")
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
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
