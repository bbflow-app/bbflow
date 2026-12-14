package history

import "database/sql"

// RowLogFormat is the format of the row log. Increase it when the rules that derive the
// rows change. The server then builds the log of each earlier terminal again.
const RowLogFormat = 4

// TerminalRow is one text row of a terminal without styles. Wrapped tells that the row
// continues the row before it, because the terminal wrapped a long line.
type TerminalRow struct {
	Text    string
	Wrapped bool
}

// RowUpdate is the change of the row log of one terminal by one event. Its parts apply
// in this order. Erased removes each row: the application erased the history of its
// terminal, and it prints its output again. Retract removes this number of lines from
// the end of the log: a resize moved their rows back to the screen, where they can
// change. A line is a row and the wrapped rows that continue it. Rows adds rows.
type RowUpdate struct {
	Erased  bool
	Retract int
	Rows    []TerminalRow
}

// Apply returns rows after the update. The rows of the update get numbers from first.
func (u RowUpdate) Apply(rows []LoggedRow, first, seq int64) []LoggedRow {
	if u.Erased {
		rows = rows[:0]
	}
	for lines := u.Retract; lines > 0 && len(rows) > 0; rows = rows[:len(rows)-1] {
		if !rows[len(rows)-1].Wrapped {
			lines--
		}
	}
	return append(rows, numbered(first, seq, u.Rows)...)
}

// LoggedRow is a row of the row log. Row counts the rows of one run. Seq is the output
// event that moved the row out of the screen, or the last event of the run for a row
// that the screen still showed at the end.
type LoggedRow struct {
	TerminalRow
	Row int64
	Seq int64
}

// AppendRows applies the update of one event to the row log of a live run. The first
// added row gets the number first.
func (s *Store) AppendRows(run RunID, first, seq int64, update RowUpdate) error {
	if len(update.Rows) == 0 && !update.Erased && update.Retract == 0 {
		return nil
	}
	return s.writeRows(run, update.Erased, update.Retract, numbered(first, seq, update.Rows), false)
}

// FinishRows adds the rows that the screen showed at the end of a run. Then it marks the
// row log of the run as complete.
func (s *Store) FinishRows(run RunID, first, seq int64, rows []TerminalRow) error {
	return s.writeRows(run, false, 0, numbered(first, seq, rows), true)
}

// ReplaceRows stores the complete row log of an ended run in place of its earlier rows.
func (s *Store) ReplaceRows(run RunID, rows []LoggedRow) error {
	return s.writeRows(run, true, 0, rows, true)
}

func numbered(first, seq int64, rows []TerminalRow) []LoggedRow {
	logged := make([]LoggedRow, len(rows))
	for i, row := range rows {
		logged[i] = LoggedRow{TerminalRow: row, Row: first + int64(i), Seq: seq}
	}
	return logged
}

func (s *Store) writeRows(run RunID, erase bool, retract int, rows []LoggedRow, complete bool) error {
	return s.write(func(tx *sql.Tx) error {
		return s.writeRowsTx(tx, run, erase, retract, rows, complete)
	})
}

func (s *Store) writeRowsTx(tx *sql.Tx, run RunID, erase bool, retract int, rows []LoggedRow, complete bool) error {
	if erase {
		if _, err := tx.Exec("DELETE FROM search_rows WHERE run_id=?", run); err != nil {
			return err
		}
	} else if retract > 0 {
		// The row that starts the last line number retract. Without it, the log has
		// fewer lines, and each row goes.
		if _, err := tx.Exec(`DELETE FROM search_rows WHERE run_id=? AND row>=COALESCE(
            (SELECT row FROM search_rows WHERE run_id=? AND wrapped=0 ORDER BY row DESC LIMIT 1 OFFSET ?),0)`, run, run, retract-1); err != nil {
			return err
		}
	}
	if len(rows) > 0 {
		insert := tx.Stmt(s.stmts.insertRow)
		for _, row := range rows {
			if _, err := insert.Exec(run, row.Row, row.Wrapped, row.Text, row.Seq); err != nil {
				return err
			}
		}
	}
	if complete {
		if _, err := tx.Exec("UPDATE runs SET row_log=? WHERE id=?", RowLogFormat, run); err != nil {
			return err
		}
	}
	return nil
}

// RunsWithoutRows returns the ended runs that have no complete row log in the current
// format, oldest first. A live run gets its log from its terminal.
func (s *Store) RunsWithoutRows() ([]Run, error) {
	rows, err := s.db.Query("SELECT "+runColumns+" FROM runs WHERE row_log<>? AND status NOT IN ('starting','running') ORDER BY rowid", RowLogFormat)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var runs []Run
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}
