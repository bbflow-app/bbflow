package history

import "database/sql"

func (s *Store) Append(sid SessionID, rid RunID, kind EventKind, data []byte, text string) (Event, error) {
	return s.append(sid, rid, kind, data, text, false)
}

// AppendQuiet records a quiet event, such as a focus report of a view. A quiet input is
// not a recency event.
func (s *Store) AppendQuiet(sid SessionID, rid RunID, kind EventKind, data []byte, text string) (Event, error) {
	return s.append(sid, rid, kind, data, text, true)
}

func (s *Store) append(sid SessionID, rid RunID, kind EventKind, data []byte, text string, quiet bool) (Event, error) {
	if data == nil {
		data = []byte{}
	}
	e := Event{SessionID: sid, RunID: rid, Kind: kind, Data: data, Text: text, Created: Now()}
	err := s.write(func(tx *sql.Tx) error {
		err := s.insertEvent(tx, &e, quiet)
		if err == nil && recencyEvent(kind, quiet) {
			_, err = tx.Stmt(s.stmts.setRecency).Exec(e.Created, e.Seq, rid, sid)
		}
		return err
	})
	return e, err
}

// insertEvent allocates the sequence and writes exactly one payload in the same transaction.
func (s *Store) insertEvent(tx *sql.Tx, e *Event, quiet bool) error {
	result, err := tx.Stmt(s.stmts.insertEvent).Exec(e.SessionID, e.RunID, e.Kind, e.Created)
	if err != nil {
		return err
	}
	if err = changedRow(result, nil); err != nil {
		return err
	}
	e.Seq, err = result.LastInsertId()
	if err != nil {
		return err
	}
	stmt := s.stmts.insertSession
	switch e.Kind {
	case EventInput, EventOutput, EventResize, EventTerminalResponse, EventTerminalScreen:
		stmt = s.stmts.insertTerminal
	case EventStdin, EventStdout, EventStderr:
		stmt = s.stmts.insertChat
	case EventStart, EventRun, EventNotice, EventAttachment, EventDraft, EventTitle:
	}
	_, err = tx.Stmt(stmt).Exec(e.Seq, e.Data, e.Text, quiet)
	return err
}

// recencyEvent tells whether an event gives the recency of its run: a start, or an input
// that is not quiet. Output and run status changes are not recency events.
func recencyEvent(kind EventKind, quiet bool) bool {
	return kind == EventStart || (kind == EventInput && !quiet)
}

// MarkQuiet records that a recorded output is quiet. The server decides this after it
// records the output, see AppendQuiet.
func (s *Store) MarkQuiet(seq int64) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Stmt(s.stmts.markQuiet).Exec(seq)
		return err
	})
}

// lastRunEventData returns the data of the latest event of one kind in one run.
func (s *Store) lastRunEventData(session SessionID, run RunID, kind EventKind) ([]byte, error) {
	rows, err := s.db.Query("SELECT data FROM event_log JOIN terminal_io USING(seq) WHERE session_id=? AND run_id=? AND kind=? ORDER BY seq DESC LIMIT 1", session, run, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var data []byte
	if rows.Next() {
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
	}
	return data, rows.Err()
}
