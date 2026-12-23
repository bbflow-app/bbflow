package history

import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"
)

// ErrDraftSent reports that another view started a send after the base revision of a
// save. The save must not replace that send or bring back the sent text.
var ErrDraftSent = errors.New("a message was sent from another view after this draft loaded")

// LatestDraft and SaveDraft keep immutable draft revisions in the event archive. Drafts
// for a message added to a live chat carry its run ID. Only a pending revision records
// a send attempt. Never replay recorded input. See SentDrafts.
func (s *Store) LatestDraft(sid SessionID) (Event, error) {
	var event Event
	err := s.db.QueryRow("SELECT seq,data FROM event_log JOIN session_event_data USING(seq) WHERE session_id=? AND kind='draft' ORDER BY seq DESC LIMIT 1", sid).Scan(&event.Seq, &event.Data)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return event, err
}

// SaveDraft stores the whole draft as a new revision. The latest save wins, also when
// its base revision is older than the current revision. Earlier revisions stay in the
// archive. A save from an older base is rejected with ErrDraftSent when its base or a
// later revision is pending. A pending revision records a send, and another view has
// already changed the draft after it.
func (s *Store) SaveDraft(sid SessionID, base int64, data []byte) (int64, error) {
	return s.saveDraft(sid, base, data, false, "", "")
}

// ErrDraftChanged reports that a save needed its base as the latest revision, and the
// draft has a later revision.
var ErrDraftChanged = errors.New("the draft has a later revision")

// SaveLatestDraft stores the draft as SaveDraft does, but only when base is the latest
// revision. Otherwise it stores nothing and returns ErrDraftChanged. The caller thus
// knows the draft that its revision follows. The start of a session uses it, so that a
// draft that another view saved at the same time is not lost.
func (s *Store) SaveLatestDraft(sid SessionID, base int64, data []byte) (int64, error) {
	return s.saveDraft(sid, base, data, true, "", "")
}

// SaveChatFollowUp links a send attempt and its receipt to the live run.
// The opening message keeps its own link in chat_turns.
func (s *Store) SaveChatFollowUp(sid SessionID, run RunID, base int64, data []byte) (int64, error) {
	return s.saveDraft(sid, base, data, true, "", run)
}

func (s *Store) saveDraft(sid SessionID, base int64, data []byte, latest bool, chat, followUp RunID) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var current int64
	if err = tx.QueryRow("SELECT COALESCE(MAX(seq),0) FROM event_log WHERE session_id=? AND kind='draft'", sid).Scan(&current); err != nil {
		return 0, err
	}
	if base < 0 || base > current {
		return 0, errors.New("invalid draft revision")
	}
	if base < current && latest {
		return 0, ErrDraftChanged
	}
	if base < current {
		sent, err := sentSince(tx, sid, base)
		if err != nil {
			return 0, err
		}
		if sent {
			return 0, ErrDraftSent
		}
	}
	e := Event{SessionID: sid, RunID: followUp, Kind: EventDraft, Data: data, Created: Now()}
	if err = s.insertEvent(tx, &e, false); err != nil {
		return 0, err
	}
	if chat != "" {
		if err := changedRow(tx.Exec(`UPDATE chat_turns SET message_seq=? WHERE run_id=? AND message_source='recorded'
            AND message_seq IS NULL AND EXISTS(SELECT 1 FROM runs WHERE id=? AND session_id=? AND status IN ('starting','running'))`, e.Seq, chat, chat, sid)); err != nil {
			return 0, err
		}
	}
	return e.Seq, tx.Commit()
}

func sentSince(tx *sql.Tx, sid SessionID, base int64) (bool, error) {
	rows, err := tx.Query("SELECT data FROM event_log JOIN session_event_data USING(seq) WHERE session_id=? AND kind='draft' AND seq>=?", sid, base)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if err = rows.Scan(&data); err != nil {
			return false, err
		}
		if pending(data) {
			return true, nil
		}
	}
	return false, rows.Err()
}

func pending(data []byte) bool {
	var draft struct {
		Pending bool `json:"pending"`
	}
	return json.Unmarshal(data, &draft) == nil && draft.Pending
}

// SentDraft is a pending draft revision. The message editor saves one before it writes
// a message to the terminal. Next holds the draft revision after it, or nil.
type SentDraft struct {
	Seq     int64
	Created string
	Data    []byte
	Next    []byte
}

// SentDrafts returns up to limit pending draft revisions older than revision before,
// newest first. A before value of zero starts at the latest revision. More reports
// that older pending revisions exist. through is the last event sequence that the read
// uses. math.MaxInt64 sets no bound. A fork reads the drafts of its source through its
// cutoff. A later draft revision then does not count, also not as Next. A cutoff of zero
// is a bound too: such a fork inherits no message.
func (s *Store) SentDrafts(sid SessionID, before, through int64, limit int) (sent []SentDraft, more bool, err error) {
	if before <= 0 {
		before = math.MaxInt64
	}
	// The store uses one connection. Read the first next revision before the scan.
	var next []byte
	err = s.db.QueryRow("SELECT data FROM event_log JOIN session_event_data USING(seq) WHERE session_id=? AND kind='draft' AND seq>=? AND seq<=? ORDER BY seq LIMIT 1", sid, before, through).Scan(&next)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	rows, err := s.db.Query("SELECT seq,created,data FROM event_log JOIN session_event_data USING(seq) WHERE session_id=? AND kind='draft' AND seq<? AND seq<=? ORDER BY seq DESC", sid, before, through)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		draft := SentDraft{Next: next}
		if err = rows.Scan(&draft.Seq, &draft.Created, &draft.Data); err != nil {
			return nil, false, err
		}
		if pending(draft.Data) {
			if len(sent) == limit {
				return sent, true, nil
			}
			sent = append(sent, draft)
		}
		next = draft.Data
	}
	return sent, false, rows.Err()
}

// EditorSend is the text and the attachment IDs of a pending draft revision. The message
// editor saves a pending revision before it writes a send to the terminal.
type EditorSend struct {
	Text        string  `json:"text"`
	Attachments []int64 `json:"attachments"`
	Pending     bool    `json:"pending"`
}

// PendingSend returns the send that a pending draft revision of the session records. ok
// is false when revision is not a pending draft revision of the session.
func (s *Store) PendingSend(sid SessionID, revision int64) (send EditorSend, ok bool, err error) {
	var data []byte
	err = s.db.QueryRow("SELECT data FROM event_log JOIN session_event_data USING(seq) WHERE session_id=? AND seq=? AND kind='draft'", sid, revision).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return send, false, nil
	}
	if err != nil {
		return send, false, err
	}
	if err = json.Unmarshal(data, &send); err != nil {
		return send, false, err
	}
	return send, send.Pending, nil
}

// ClaimTitle records the first verified send with text of a session as a title event.
// The data holds the draft revision of the send, the selected title tool, and
// requested. requested is false when the send starts no title request, for example
// when the tool is none or the session has a user title. The event has no run. claimed
// is false when the session already has a title event, also from before a restart. The
// check and the insert are one transaction.
func (s *Store) ClaimTitle(sid SessionID, revision int64, tool string, requested bool) (claimed bool, err error) {
	data, err := json.Marshal(struct {
		Revision  int64  `json:"revision"`
		Tool      string `json:"tool"`
		Requested bool   `json:"requested"`
	}{revision, tool, requested})
	if err != nil {
		return false, err
	}
	err = s.write(func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM event_log WHERE session_id=? AND kind='title')", sid).Scan(&exists); err != nil || exists {
			return err
		}
		claimed = true
		return s.insertEvent(tx, &Event{SessionID: sid, Kind: EventTitle, Data: data, Created: Now()}, false)
	})
	return claimed && err == nil, err
}

// Verify attachment scope on every read, including draft references.
func (s *Store) Attachment(sid SessionID, seq int64) (Event, error) {
	var event Event
	err := s.db.QueryRow("SELECT seq,data,text FROM event_log JOIN session_event_data USING(seq) WHERE session_id=? AND seq=? AND kind='attachment'", sid, seq).Scan(&event.Seq, &event.Data, &event.Text)
	return event, err
}

// Draft autosaves validate references without repeated reads of file blobs.
func (s *Store) AttachmentInfo(sid SessionID, seq int64) (Event, error) {
	var event Event
	err := s.db.QueryRow("SELECT seq,text FROM event_log JOIN session_event_data USING(seq) WHERE session_id=? AND seq=? AND kind='attachment'", sid, seq).Scan(&event.Seq, &event.Text)
	return event, err
}

// DraftHadPrefix reports whether a newer draft started with the prefix.
func (s *Store) DraftHadPrefix(sid SessionID, after int64, prefix string) (bool, error) {
	rows, err := s.db.Query("SELECT data FROM event_log JOIN session_event_data USING(seq) WHERE session_id=? AND kind='draft' AND seq>? ORDER BY seq", sid, after)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		var draft EditorSend
		if err = rows.Scan(&data); err != nil {
			return false, err
		}
		if json.Unmarshal(data, &draft) != nil {
			continue
		}
		if strings.HasPrefix(draft.Text, prefix) {
			return true, nil
		}
	}
	return false, rows.Err()
}
