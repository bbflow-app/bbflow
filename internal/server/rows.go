package server

import (
	"context"
	"log"
	"math"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
	"bbflow/internal/terminal"
)

// The row log holds the text rows that left the screen of each terminal. Search history
// reads it. It is derived: the original output events stay the authoritative record,
// and a replay of them gives the same rows.
//
// A live terminal adds its rows after each event. The end of the terminal adds the rows
// that the screen still shows. A terminal without a complete log gets it from a replay:
// a terminal from before the row log, or a terminal that a server stop interrupted.

// leftRows holds the update of the row log by one event. first is the number of its
// first new row.
type leftRows struct {
	update history.RowUpdate
	first  int64
}

// writeRows adds the update of one event to the row log. The log is derived, so a
// failed write does not stop the terminal. The log of this terminal then gets no more
// rows, and the end of the terminal builds it from the recorded events. Requires
// r.classifyMu.
func (r *runningSession) writeRows(event history.Event, left leftRows) {
	r.mu.Lock()
	skip := r.logRows == nil || r.rowsFailed
	r.mu.Unlock()
	if skip {
		return
	}
	if err := r.logRows(event.RunID, left.first, event.Seq, left.update); err != nil {
		log.Printf("session %s: cannot write the row log at event %d; the end of the terminal builds it again: %v", r.id, event.Seq, err)
		r.mu.Lock()
		r.rowsFailed = true
		r.mu.Unlock()
	}
}

// lastRows takes the rows that the emulator did not give to the row log, and closes the
// log of the terminal for more rows. It returns the run, the number of the first of
// these rows, the last published sequence, the rows, and whether a write of the log
// failed.
func (r *runningSession) lastRows() (run history.RunID, first, seq int64, rows []history.TerminalRow, failed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, first, seq, rows, failed = r.runID, r.rowsNext, r.published, r.terminal.UnloggedRows(), r.rowsFailed
	r.rowsNext += int64(len(rows))
	r.rowsDone = true
	return run, first, seq, rows, failed
}

// finishRows completes the row log at the end of a terminal. A terminal that failed
// before its start event has no run and no log.
func (s *Server) finishRows(r *runningSession) error {
	// A search reads the screen under classifyMu. It gets the rows of the screen from
	// the terminal before this, and from the log after this, never from both.
	r.classifyMu.Lock()
	defer r.classifyMu.Unlock()
	run, first, seq, rows, failed := r.lastRows()
	if run == "" {
		return nil
	}
	if failed {
		// The log has not each row. The recorded events have each byte.
		replayed, err := replayRows(context.Background(), s.store, history.Run{ID: run, SessionID: r.id})
		if err != nil {
			return err
		}
		return s.store.ReplaceRows(run, replayed)
	}
	return s.store.FinishRows(run, first, seq, rows)
}

// liveRows returns the rows that the screen of a live terminal shows and that its row
// log does not have yet. See history.LiveRows.
func (s *Server) liveRows(session history.SessionID, run history.RunID) ([]history.TerminalRow, int64, bool) {
	r := s.running(session)
	if r == nil {
		return nil, 0, false
	}
	// publish holds classifyMu until it wrote the rows of its event. Thus the log has
	// each row below the returned number.
	r.classifyMu.Lock()
	defer r.classifyMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.chat || r.runID != run || r.rowsDone || r.rowsFailed || r.logRows == nil {
		return nil, 0, false
	}
	return r.terminal.UnloggedRows(), r.rowsNext, true
}

// fillRowLogs builds the row log of each ended terminal that has no complete log, from
// the oldest. It runs once after the server starts. Search history reports the terminals
// that still wait.
func (s *Server) fillRowLogs(ctx context.Context) {
	runs, err := s.store.RunsWithoutRows()
	if err != nil {
		log.Printf("cannot list the terminals without a row log: %v", err)
		return
	}
	for _, run := range runs {
		err := s.rebuildRows(ctx, run)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("terminal %s: cannot build the row log: %v", run.ID, err)
		}
	}
}

// rebuildRows repairs a chat result and its search rows together.
func (s *Server) rebuildRows(ctx context.Context, run history.Run) error {
	record, err := s.store.RunRecord(run.SessionID, run.ID)
	if err != nil {
		return err
	}
	if record.PipeChat() {
		return s.rebuildChat(ctx, record)
	}
	rows, err := replayRows(ctx, s.store, run)
	if err != nil {
		return err
	}
	return s.store.ReplaceRows(run.ID, rows)
}

// replayRows returns the row log of an ended run. It applies the recorded events in the
// order and with the row numbers of a live terminal. It releases the database between
// pages of events.
func replayRows(ctx context.Context, store *history.Store, run history.Run) ([]history.LoggedRow, error) {
	state := terminal.New(protocol.Size{Cols: 80, Rows: 24})
	state.LogRows()
	var rows []history.LoggedRow
	var after int64 // The last applied event.
	var next int64  // The number of the next row.
	add := func(update history.RowUpdate) {
		rows = update.Apply(rows, next, after)
		next += int64(len(update.Rows))
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		events, err := store.TerminalPage(run.SessionID, run.ID, after, math.MaxInt64)
		if err != nil {
			return nil, err
		}
		if len(events) == 0 {
			break
		}
		for _, event := range events {
			after = event.Seq
			// An event with an unsupported size changes nothing. The other events still
			// give their rows.
			if _, err := state.Apply(event); err != nil {
				continue
			}
			add(state.TakeRows())
		}
	}
	add(history.RowUpdate{Rows: state.UnloggedRows()})
	return rows, nil
}
