package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
)

// NativeSessionID is the ID of a session of an agent CLI, such as the session ID of
// Claude Code or the thread ID of Codex. It is independent of the bbflow session ID.
type NativeSessionID string

type Attachment struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	Size      int    `json:"size"`
	Path      string `json:"path"`
}

type SentMessage struct {
	Revision    int64        `json:"revision"`
	Created     string       `json:"created"`
	Text        string       `json:"text"`
	Attachments []Attachment `json:"attachments"`
	Confirmed   bool         `json:"confirmed"`
}

// ChatStepKind is the kind of a step of a chat turn.
type ChatStepKind string

const (
	ChatThinking ChatStepKind = "thinking"
	ChatText     ChatStepKind = "text"
	ChatTool     ChatStepKind = "tool"
)

// ChatStep is one step of a chat turn, derived from the recorded events of the turn. A
// tool step has the name and a short form of the input of the call, and the output of
// its result when the result arrived. Text and Output are cut at a length limit. Started
// and Ended are the times when the server recorded the line that started the call and
// the line that ended it. A call whose first line already ends it has no times.
// DurationMS is the duration that the CLI reported for the call, or zero.
type ChatStep struct {
	// The server fills Message from the draft revision of a User step for display.
	Message    *SentMessage `json:"message,omitempty"`
	Kind       ChatStepKind `json:"kind"`
	Text       string       `json:"text,omitempty"`
	Name       string       `json:"name,omitempty"`
	Input      string       `json:"input,omitempty"`
	Output     string       `json:"output,omitempty"`
	Done       bool         `json:"done,omitempty"`
	Error      bool         `json:"error,omitempty"`
	Started    string       `json:"started,omitempty"`
	Ended      string       `json:"ended,omitempty"`
	DurationMS int64        `json:"durationMs,omitempty"`
}

// ChatProtocol identifies how the server runs the CLI for one turn.
type ChatProtocol string

const (
	ChatPrint ChatProtocol = "print"
	ChatACP   ChatProtocol = "acp"
	// Bump this when the parser changes the derived result.
	ChatParserVersion = 11
)

// NewChatRun records the launch choices even if the process fails before its start event.
func (s *Store) NewChatRun(sid SessionID, protocol ChatProtocol, toolID, tool string, c Choices) (*Run, error) {
	r := &Run{ID: RunID(ID()), SessionID: sid, Status: RunStarting, Started: Now()}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO runs(id,session_id,status,started) VALUES(?,?,?,?)", r.ID, sid, r.Status, r.Started); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(`INSERT INTO chat_turns(run_id,protocol,tool_id,tool_name,model,effort,permission,message_source)
 VALUES(?,?,?,?,?,?,?,'recorded')`, r.ID, protocol, toolID, tool, c.Model, c.Effort, c.Permission); err != nil {
		return nil, err
	}
	return r, tx.Commit()
}

// SaveChatDraft commits the pending message and its exact turn together.
func (s *Store) SaveChatDraft(sid SessionID, run RunID, base int64, data []byte) (int64, error) {
	if run == "" || !pending(data) {
		return 0, errors.New("a chat send needs a run and a pending message")
	}
	return s.saveDraft(sid, base, data, true, run, "")
}

// RunRecord reads the recording bounds of a single run.
func (s *Store) RunRecord(sid SessionID, id RunID) (RunRecord, error) {
	var r RunRecord
	err := s.db.QueryRow(recordSQL+" FROM runs WHERE session_id=? AND id=?", sid, id).Scan(&r.ID, &r.SessionID, &r.Status, &r.Started, &r.Ended, &r.PID, &r.Detail, &r.First, &r.Last, &r.Start, &r.Protocol)
	return r, err
}

// ChatRecord keeps the launch facts separate from the derived result.
type ChatRecord struct {
	RunRecord
	ToolID, Tool, ToolType string
	Choices                *Choices
	Legacy                 bool
	MessageSeq             int64
}

// ChatCursor resolves the exclusive cursor in this session. The count gives the
// number of the newest turn on this page, even after earlier pages leave memory.
func (s *Store) ChatCursor(sid SessionID, before RunID) (int64, int, error) {
	upper := int64(math.MaxInt64)
	if before != "" {
		err := s.db.QueryRow("SELECT rowid FROM runs WHERE session_id=? AND id=?", sid, before).Scan(&upper)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, 0, errors.New("this turn is not in the chat")
		}
		if err != nil {
			return 0, 0, err
		}
	}
	// Freeze the newest row along with its number. A new run can start between queries.
	var number int
	err := s.db.QueryRow("SELECT count(*),coalesce(max(rowid),0)+1 FROM runs WHERE session_id=? AND rowid<?", sid, upper).Scan(&number, &upper)
	return upper, number, err
}

// ChatBatch reads newest first. Only legacy turns need the original start data.
// The next batch starts before the last returned row.
func (s *Store) ChatBatch(sid SessionID, upper int64) ([]ChatRecord, int64, error) {
	rows, err := s.db.Query(`SELECT runs.id,runs.session_id,status,started,ended,detail,`+lastSeqSQL+`,
        runs.rowid,coalesce(t.protocol,''),coalesce(t.message_source,'legacy')='legacy',
        CASE WHEN t.message_source='recorded' THEN x'' ELSE `+startDataSQL+` END,
        coalesce(t.message_seq,0),coalesce(t.tool_id,''),coalesce(t.tool_name,''),
        coalesce(t.model,''),coalesce(t.effort,''),coalesce(t.permission,''),
        coalesce((SELECT plugin_id FROM tools WHERE id=t.tool_id),'')
        FROM runs LEFT JOIN chat_turns t ON t.run_id=runs.id
        WHERE runs.session_id=? AND runs.rowid<? ORDER BY runs.rowid DESC LIMIT 16`, sid, upper)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var batch []ChatRecord
	for rows.Next() {
		r := ChatRecord{Choices: &Choices{}}
		if err = rows.Scan(&r.ID, &r.SessionID, &r.Status, &r.Started, &r.Ended, &r.Detail, &r.Last,
			&upper, &r.Protocol, &r.Legacy, &r.Start, &r.MessageSeq, &r.ToolID, &r.Tool,
			&r.Choices.Model, &r.Choices.Effort, &r.Choices.Permission, &r.ToolType); err != nil {
			return nil, 0, err
		}
		batch = append(batch, r)
	}
	return batch, upper, rows.Err()
}

// ChatMessage reads one pending draft and the next revision that can confirm it.
// Before exact links, a turn used the first send between its two neighbors.
func (s *Store) ChatMessage(r ChatRecord) (*SentDraft, error) {
	after, before := r.MessageSeq-1, r.MessageSeq+1
	if r.Legacy {
		err := s.db.QueryRow(`SELECT
 coalesce((SELECT `+lastSeqSQL+` FROM runs WHERE session_id=?1 AND rowid<current.rowid ORDER BY rowid DESC LIMIT 1),0),
 coalesce((SELECT `+firstSeqSQL+` FROM runs WHERE session_id=?1 AND rowid>current.rowid ORDER BY rowid LIMIT 1),?3)
 FROM runs current WHERE session_id=?1 AND id=?2`, r.SessionID, r.ID, int64(math.MaxInt64)).Scan(&after, &before)
		if err != nil {
			return nil, err
		}
	} else if r.MessageSeq == 0 {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT seq,created,data FROM event_log INDEXED BY events_draft_session JOIN session_event_data USING(seq)
 WHERE session_id=? AND kind='draft' AND seq>? ORDER BY seq`, r.SessionID, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sent *SentDraft
	for rows.Next() {
		var d SentDraft
		if err = rows.Scan(&d.Seq, &d.Created, &d.Data); err != nil {
			return nil, err
		}
		if sent != nil {
			sent.Next = d.Data
			break
		}
		if d.Seq >= before {
			break
		}
		if pending(d.Data) {
			sent = &d
		}
	}
	return sent, rows.Err()
}

// ChatResult holds the full parsed turn before any page limits. DenialSteps maps
// only denials that the parser could associate with a specific tool call.
type ChatResult struct {
	Native      NativeSessionID
	Result      bool
	Reply       string
	ReplyError  bool
	Problem     string
	DurationMS  int64
	Steps       []ChatStep
	Denials     []string
	DenialSteps map[int]int
}

// ChatResults reads the derived rows in one snapshot. A missing or stale result
// leaves the caller free to replay the original recording.
func (s *Store) ChatResults(runs []ChatRecord) (map[RunID]*ChatResult, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	last := map[RunID]int64{}
	for _, r := range runs {
		if r.Status.Ended() {
			last[r.ID] = r.Last
		}
	}
	out := map[RunID]*ChatResult{}
	if len(last) == 0 {
		return out, nil
	}
	bounds, err := json.Marshal(last)
	if err != nil {
		return nil, err
	}
	err = eachRow(tx, `SELECT run_id,native_session_id,has_result,reply,reply_error,problem,duration_ms
 FROM json_each(?) b CROSS JOIN chat_turns t ON t.run_id=b.key AND t.parsed_through_seq=b.value WHERE parser_version=?`, func(rows *sql.Rows) error {
		var id RunID
		r := &ChatResult{Steps: []ChatStep{}}
		if err := rows.Scan(&id, &r.Native, &r.Result, &r.Reply, &r.ReplyError, &r.Problem, &r.DurationMS); err != nil {
			return err
		}
		out[id] = r
		return nil
	}, string(bounds), ChatParserVersion)
	if err != nil || len(out) == 0 {
		return out, err
	}
	var ids []RunID
	for id := range out {
		ids = append(ids, id)
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	err = eachRow(tx, `SELECT run_id,kind,text,name,input,output,started,ended,duration_ms,done,error FROM chat_steps
 WHERE run_id IN (SELECT value FROM json_each(?)) ORDER BY run_id,position`, func(rows *sql.Rows) error {
		var id RunID
		var step ChatStep
		if err := rows.Scan(&id, &step.Kind, &step.Text, &step.Name, &step.Input, &step.Output, &step.Started, &step.Ended, &step.DurationMS, &step.Done, &step.Error); err != nil {
			return err
		}
		out[id].Steps = append(out[id].Steps, step)
		return nil
	}, string(data))
	if err != nil {
		return nil, err
	}
	err = eachRow(tx, `SELECT run_id,text,step_position FROM chat_denials WHERE run_id IN (SELECT value FROM json_each(?)) ORDER BY run_id,position`, func(rows *sql.Rows) error {
		var id RunID
		var text string
		var step sql.NullInt64
		if err := rows.Scan(&id, &text, &step); err != nil {
			return err
		}
		r := out[id]
		if step.Valid {
			if r.DenialSteps == nil {
				r.DenialSteps = map[int]int{}
			}
			r.DenialSteps[len(r.Denials)] = int(step.Int64)
		}
		r.Denials = append(r.Denials, text)
		return nil
	}, string(data))
	return out, err
}

// SaveChatResult replaces all derived rows atomically. A stale replay cannot
// overwrite a later recording. Legacy PTY runs keep their terminal search rows.
func (s *Store) SaveChatResult(run RunRecord, r ChatResult, rows []LoggedRow) error {
	return s.write(func(tx *sql.Tx) error {
		if err := changedRow(tx.Exec(`UPDATE chat_turns SET parsed_through_seq=?1,parser_version=?2,native_session_id=?3,has_result=?4,
 reply=?5,reply_error=?6,problem=?7,duration_ms=?8 WHERE run_id=?9 AND
 EXISTS(SELECT 1 FROM runs WHERE id=?9 AND session_id=?10 AND status NOT IN ('starting','running')
    AND ?1=`+lastSeqSQL+` )`, run.Last, ChatParserVersion, r.Native, r.Result, r.Reply, r.ReplyError, r.Problem, r.DurationMS, run.ID, run.SessionID)); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM chat_denials WHERE run_id=?", run.ID); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM chat_steps WHERE run_id=?", run.ID); err != nil {
			return err
		}
		insert, err := tx.Prepare("INSERT INTO chat_steps VALUES(?,?,?,?,?,?,?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer insert.Close()
		for i, x := range r.Steps {
			if _, err = insert.Exec(run.ID, i, x.Kind, x.Text, x.Name, x.Input, x.Output, x.Started, x.Ended, x.DurationMS, x.Done, x.Error); err != nil {
				return err
			}
		}
		for i, text := range r.Denials {
			var step any
			if pos, ok := r.DenialSteps[i]; ok {
				step = pos
			}
			if _, err = tx.Exec("INSERT INTO chat_denials VALUES(?,?,?,?)", run.ID, i, text, step); err != nil {
				return err
			}
		}
		if !run.PipeChat() {
			return nil
		}
		return s.writeRowsTx(tx, run.ID, true, 0, rows, true)
	})
}

// ChatUsage holds the launch identity and the last usage step of a turn.
// Fresh distinguishes a turn without usage from a recording that needs a replay.
type ChatUsage struct {
	Run    RunID
	Tool   string
	Native NativeSessionID
	Step   ChatStep
	Fresh  bool
}

// EarlierChatUsage reads newest first. Close the read before a caller
// replays a stale recording and saves the result.
func (s *Store) EarlierChatUsage(ctx context.Context, sid SessionID, before RunID, limit int) ([]ChatUsage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT runs.id,coalesce(t.tool_id,''),coalesce(t.native_session_id,''),
 coalesce(t.parser_version=? AND t.parsed_through_seq=`+lastSeqSQL+`,0),
 coalesce(s.text,''),coalesce(s.output,'')
 FROM runs LEFT JOIN chat_turns t ON t.run_id=runs.id
 LEFT JOIN chat_steps s ON s.run_id=runs.id AND s.kind='text' AND s.name='Usage'
 AND s.position=(SELECT max(position) FROM chat_steps WHERE run_id=runs.id)
 WHERE runs.session_id=? AND runs.rowid<(SELECT rowid FROM runs WHERE id=?)
 ORDER BY runs.rowid DESC LIMIT ?`, ChatParserVersion, sid, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []ChatUsage
	for rows.Next() {
		var u ChatUsage
		if err := rows.Scan(&u.Run, &u.Tool, &u.Native, &u.Fresh, &u.Step.Text, &u.Step.Output); err != nil {
			return nil, err
		}
		batch = append(batch, u)
	}
	return batch, rows.Err()
}

// ChatResume reads only the identity and freshness of the latest candidate.
// A missing parse needs a replay before the caller can try an earlier turn.
func (s *Store) ChatResume(sid SessionID, upper int64) (next int64, id RunID, tool string, native NativeSessionID, fresh bool, err error) {
	err = s.db.QueryRow(`SELECT runs.rowid,runs.id,coalesce(t.tool_id,''),coalesce(t.native_session_id,''),
 coalesce(t.parser_version=? AND runs.status NOT IN ('starting','running') AND
 t.parsed_through_seq=`+lastSeqSQL+`,0)
 FROM runs LEFT JOIN chat_turns t ON t.run_id=runs.id WHERE runs.session_id=? AND runs.rowid<? ORDER BY runs.rowid DESC LIMIT 1`, ChatParserVersion, sid, upper).Scan(&next, &id, &tool, &native, &fresh)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return
}

// ChatInit looks past the state and command events before Claude's init.
// Bound the search even when an older recording has no initialization.
func (s *Store) ChatInit(sid SessionID, run RunID, through int64) ([]byte, error) {
	var data []byte
	err := s.db.QueryRow(`SELECT data FROM (
 SELECT data FROM event_log INDEXED BY events_run JOIN chat_io USING(seq)
 WHERE session_id=? AND run_id=? AND kind='stdout' AND seq<=? ORDER BY seq LIMIT 16
) WHERE CASE WHEN json_valid(CAST(data AS TEXT)) THEN CAST(data AS TEXT)->>'subtype'='init' END LIMIT 1`, sid, run, through).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return data, err
}
