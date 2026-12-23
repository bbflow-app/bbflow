package history

// TerminalPage reads the original display events of one run from the start of its
// recording: its start, resize, and output events. Never start at an arbitrary byte
// offset. Cursor state and split escape sequences depend on earlier output. Each run has
// its own terminal, so never combine the events of two runs. A page has at most 64 rows,
// or the events of one block of a compacted run. Release the database between pages to
// let other history operations continue. No events means the end.
func (s *Store) TerminalPage(sessionID SessionID, runID RunID, after, through int64) ([]Event, error) {
	page, err := recordingPage(sqlSource{s.db, sessionID, runID}, displayKinds, after, through)
	if err != nil {
		return nil, err
	}
	events := make([]Event, len(page))
	for i, e := range page {
		events[i] = e.event(sessionID, runID)
	}
	return events, nil
}

// ChatPage reads pipe events and follow-up drafts of a chat turn after the event
// sequence after and through the sequence through, in sequence order. A page has at most
// 64 events. No events means the end.
func (s *Store) ChatPage(sessionID SessionID, runID RunID, after, through int64) ([]Event, error) {
	rows, err := s.db.Query(`SELECT seq,kind,created,coalesce(c.data,d.data),coalesce(c.text,d.text) FROM event_log INDEXED BY events_run
    LEFT JOIN chat_io c USING(seq) LEFT JOIN session_event_data d USING(seq)
    WHERE session_id=? AND run_id=? AND seq>? AND seq<=? AND (c.seq IS NOT NULL OR kind='draft') ORDER BY seq LIMIT 64`, sessionID, runID, after, through)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		e := Event{SessionID: sessionID, RunID: runID}
		if err = rows.Scan(&e.Seq, &e.Kind, &e.Created, &e.Data, &e.Text); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
