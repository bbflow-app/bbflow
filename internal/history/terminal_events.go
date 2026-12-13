package history

import (
	"math"

	"github.com/ncruces/go-sqlite3"
)

// connSource reads one run of a read connection, for bbflow query and search.
type connSource struct {
	conn *sqlite3.Conn
	run  RunID
}

// rows reads the data of a row only when it fits the value limit of the connection. A
// larger row has no data, and its tooLarge flag is set. Only a read of its data then
// fails, as a read of the same row of events does.
func (s connSource) rows(kinds kindSet, after, through int64) ([]recorded, error) {
	stmt, err := searchStatement(s.conn, `SELECT seq,kind,created,quiet,CASE WHEN octet_length(data)<=? THEN data END,text FROM event_log JOIN terminal_io USING(seq)
        WHERE run_id=? AND seq>? AND seq<=? AND kind IN `+kinds.sql()+` ORDER BY seq LIMIT 64`, int64(valueLimit), s.run, after, through)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	var result []recorded
	for stmt.Step() {
		e := recorded{Seq: stmt.ColumnInt64(0), Kind: EventKind(stmt.ColumnText(1)), Created: stmt.ColumnText(2),
			Quiet: stmt.ColumnBool(3), Data: stmt.ColumnBlob(4, []byte{}), Text: stmt.ColumnText(5)}
		e.tooLarge = stmt.ColumnType(4) == sqlite3.NULL
		result = append(result, e)
	}
	return result, stmt.Err()
}

func (s connSource) block(after, through int64) (*storedBlock, error) {
	return s.find(`SELECT first_seq,last_seq,events,bytes,meta,data FROM terminal_blocks
        WHERE run_id=? AND last_seq>? AND first_seq<=? ORDER BY first_seq LIMIT 1`, s.run, after, through)
}

func (s connSource) find(query string, args ...any) (*storedBlock, error) {
	stmt, err := searchStatement(s.conn, query, args...)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()
	if !stmt.Step() {
		return nil, stmt.Err()
	}
	b := storedBlock{first: stmt.ColumnInt64(0), last: stmt.ColumnInt64(1), events: stmt.ColumnInt(2), bytes: stmt.ColumnInt64(3),
		meta: stmt.ColumnBlob(4, nil), data: stmt.ColumnBlob(5, nil)}
	return &b, stmt.Err()
}

// eventCreated returns the time of an event of a run, from its row or from its block. It
// returns an empty string for an event that the archive does not have.
func eventCreated(conn *sqlite3.Conn, run RunID, seq int64) (string, error) {
	stmt, err := searchStatement(conn, "SELECT created FROM event_log WHERE seq=?", seq)
	if err != nil {
		return "", err
	}
	if stmt.Step() {
		created := stmt.ColumnText(0)
		stmt.Close()
		return created, nil
	}
	if err = stmt.Close(); err != nil {
		return "", err
	}
	block, err := connSource{conn, run}.find(`SELECT first_seq,last_seq,events,bytes,meta,x'' FROM terminal_blocks
        WHERE run_id=? AND first_seq<=? AND last_seq>=?`, run, seq, seq)
	if err != nil || block == nil {
		return "", err
	}
	events, err := decodeMeta(*block)
	if err != nil {
		return "", err
	}
	for _, e := range events {
		if e.Seq == seq {
			return e.Created, nil
		}
	}
	return "", nil
}

// The columns of terminal_events. run_id is the hidden argument of the function.
const (
	eventsSeq = iota
	eventsKind
	eventsCreated
	eventsQuiet
	eventsData
	eventsText
	eventsRun
)

// The bits of the index number of terminal_events: the seq constraints that the
// arguments hold after run_id, in this order, and the use of the text column.
const (
	seqEqual = 1 << iota
	seqAbove
	seqFrom
	seqBelow
	seqThrough
	textUsed
)

// registerTerminalEvents adds the table function terminal_events(run_id) to a read
// connection. It returns the recording events of one run in sequence order: the events
// of its blocks and its rows. The text of an output event in a block is derived again
// from the bytes of the run.
func registerTerminalEvents(conn *sqlite3.Conn) error {
	return conn.CreateModule("terminal_events", nil,
		func(db *sqlite3.Conn, _, _, _ string, _ ...string) (terminalEvents, error) {
			err := db.DeclareVTab(`CREATE TABLE x(seq INTEGER, kind TEXT, created TEXT, quiet INTEGER, data BLOB, text TEXT, run_id HIDDEN)`)
			if err == nil {
				err = db.VTabConfig(sqlite3.VTAB_DIRECTONLY)
			}
			return terminalEvents{db}, err
		})
}

type terminalEvents struct{ conn *sqlite3.Conn }

func (t terminalEvents) BestIndex(idx *sqlite3.IndexInfo) error {
	ops := []struct {
		op  sqlite3.IndexConstraintOp
		bit int
	}{{sqlite3.INDEX_CONSTRAINT_EQ, seqEqual}, {sqlite3.INDEX_CONSTRAINT_GT, seqAbove}, {sqlite3.INDEX_CONSTRAINT_GE, seqFrom},
		{sqlite3.INDEX_CONSTRAINT_LT, seqBelow}, {sqlite3.INDEX_CONSTRAINT_LE, seqThrough}}
	run := -1
	for i, c := range idx.Constraint {
		if c.Usable && c.Column == eventsRun && c.Op == sqlite3.INDEX_CONSTRAINT_EQ {
			run = i
		}
	}
	if run < 0 {
		// The function reads one run. terminal_events needs its run ID.
		return sqlite3.CONSTRAINT
	}
	idx.ConstraintUsage[run] = sqlite3.IndexConstraintUsage{ArgvIndex: 1, Omit: true}
	argument := 2
	for _, op := range ops {
		for i, c := range idx.Constraint {
			if c.Usable && c.Column == eventsSeq && c.Op == op.op && idx.IdxNum&op.bit == 0 {
				// SQLite checks the constraint again. The bounds only skip events.
				idx.ConstraintUsage[i] = sqlite3.IndexConstraintUsage{ArgvIndex: argument}
				idx.IdxNum |= op.bit
				argument++
			}
		}
	}
	if idx.ColumnsUsed&(1<<eventsText) != 0 {
		idx.IdxNum |= textUsed
	}
	idx.OrderByConsumed = len(idx.OrderBy) == 1 && idx.OrderBy[0].Column == eventsSeq && !idx.OrderBy[0].Desc
	idx.EstimatedCost, idx.EstimatedRows = 1e5, 1e5
	if idx.IdxNum&seqEqual != 0 {
		idx.EstimatedCost, idx.EstimatedRows = 10, 1
	}
	return nil
}

func (t terminalEvents) Open() (sqlite3.VTabCursor, error) { return &eventCursor{conn: t.conn}, nil }

type eventCursor struct {
	conn    *sqlite3.Conn
	src     connSource
	from    int64 // The cursor returns events after from.
	through int64
	text    *Text // The parser of the output, for a query that uses text.
	page    []recorded
	at      int
	eof     bool
	current recorded
	derived string // The text of the current event.
}

func (c *eventCursor) Filter(idxNum int, _ string, arg ...sqlite3.Value) error {
	c.src = connSource{c.conn, RunID(arg[0].Text())} //nolint:nilaway // BestIndex requires the run_id argument.
	c.from, c.through = 0, math.MaxInt64
	// A bound only skips events, and SQLite checks each constraint again. A value that
	// is not a number, such as text, leaves the range open, because SQLite compares
	// such values by its own rules.
	next := 1
	bound := func() (float64, bool) {
		v := arg[next]
		next++
		switch v.Type() {
		case sqlite3.INTEGER:
			return float64(v.Int64()), true
		case sqlite3.FLOAT:
			return v.Float(), true
		case sqlite3.TEXT, sqlite3.BLOB, sqlite3.NULL:
		}
		return 0, false
	}
	floor := func(v float64) int64 { return clamp(math.Floor(v)) }
	ceil := func(v float64) int64 { return clamp(math.Ceil(v)) }
	if idxNum&seqEqual != 0 {
		if v, ok := bound(); ok {
			c.from, c.through = max(c.from, ceil(v)-1), min(c.through, floor(v))
		}
	}
	if idxNum&seqAbove != 0 {
		if v, ok := bound(); ok {
			c.from = max(c.from, floor(v))
		}
	}
	if idxNum&seqFrom != 0 {
		if v, ok := bound(); ok {
			c.from = max(c.from, ceil(v)-1)
		}
	}
	if idxNum&seqBelow != 0 {
		if v, ok := bound(); ok {
			c.through = min(c.through, ceil(v)-1)
		}
	}
	if idxNum&seqThrough != 0 {
		if v, ok := bound(); ok {
			c.through = min(c.through, floor(v))
		}
	}
	c.text, c.page, c.at, c.eof = nil, nil, 0, false
	after := c.from
	if idxNum&textUsed != 0 {
		// The text of an output event depends on the output before it.
		c.text, after = &Text{}, 0
	}
	return c.advance(after)
}

// clamp converts a bound to a sequence number. Sequence numbers are positive.
func clamp(v float64) int64 {
	switch {
	case v != v || v < 0:
		return 0
	case v >= math.MaxInt64:
		return math.MaxInt64
	}
	return int64(v)
}

// advance moves to the next event after after that the cursor returns.
func (c *eventCursor) advance(after int64) error {
	for {
		c.at++
		if c.at >= len(c.page) {
			page, err := recordingPage(c.src, recordingKinds, after, c.through)
			if err != nil {
				return err
			}
			if len(page) == 0 {
				c.eof = true
				return nil
			}
			c.page, c.at = page, 0
		}
		e := c.page[c.at]
		after = e.Seq
		c.derived = e.Text
		if c.text != nil && e.Kind == EventOutput {
			text := c.text.Push(e.Data)
			if e.inBlock {
				c.derived = text
			}
		}
		if e.Seq > c.from {
			c.current = e
			return nil
		}
	}
}

func (c *eventCursor) Next() error { return c.advance(c.current.Seq) }

func (c *eventCursor) EOF() bool { return c.eof }

func (c *eventCursor) RowID() (int64, error) { return c.current.Seq, nil }

func (c *eventCursor) Column(ctx sqlite3.Context, n int) error {
	e := c.current
	switch n {
	case eventsSeq:
		ctx.ResultInt64(e.Seq)
	case eventsKind:
		ctx.ResultText(string(e.Kind))
	case eventsCreated:
		ctx.ResultText(e.Created)
	case eventsQuiet:
		ctx.ResultBool(e.Quiet)
	case eventsData:
		if e.tooLarge {
			ctx.ResultError(sqlite3.TOOBIG)
		} else {
			ctx.ResultBlob(e.Data)
		}
	case eventsText:
		ctx.ResultText(c.derived)
	case eventsRun:
		ctx.ResultText(string(c.src.run))
	}
	return nil
}
