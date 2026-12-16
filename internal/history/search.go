package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"
)

const (
	// searchBytes limits the row text that one page of a search reads.
	searchBytes = 32 << 20
	// searchLine limits the wrapped rows that search joins into one line.
	searchLine = 256
	// snippetRows is the number of rows on each side of a match in a search result.
	snippetRows = 2
	// ContextRows limits the rows on each side of a match in a context read.
	ContextRows = 240
)

type SearchFilter struct {
	Query     string        `json:"query"`
	Scope     string        `json:"scope"`
	Session   SessionID     `json:"session,omitempty"`
	Project   ProjectID     `json:"project,omitempty"`
	MatchCase bool          `json:"matchCase"`
	Limit     int           `json:"limit,omitempty"`
	Cursor    *SearchCursor `json:"cursor,omitempty"`
}

// SearchAnchor identifies a match in the row log of one terminal. Row is the row where
// the match starts. Offset and Length count Unicode characters. A match can continue in
// the wrapped rows after its row. Text is the matched text. A row of a live screen can
// change, so a later read checks that the anchor still has this text.
type SearchAnchor struct {
	Session SessionID `json:"session"`
	Run     RunID     `json:"run"`
	Row     int64     `json:"row"`
	Offset  int       `json:"offset"`
	Length  int       `json:"length"`
	Text    string    `json:"text"`
}

// ContextRequest asks for the rows around a match. Before and After count rows.
type ContextRequest struct {
	Anchor SearchAnchor `json:"anchor"`
	Before int          `json:"before"`
	After  int          `json:"after"`
}

// SearchContext is the text around a match. A line break separates two rows. Wrapped
// rows of one line have no line break between them.
type SearchContext struct {
	Before     string `json:"before"`
	Match      string `json:"match"`
	After      string `json:"after"`
	MoreBefore bool   `json:"moreBefore"`
	MoreAfter  bool   `json:"moreAfter"`
}

type SearchHit struct {
	Anchor    SearchAnchor  `json:"anchor"`
	Title     string        `json:"title"`
	Workspace string        `json:"workspace"`
	Terminal  int           `json:"terminal"`
	Tool      string        `json:"tool"`
	Created   string        `json:"created"`
	Context   SearchContext `json:"context"`
	Chat      bool          `json:"chat,omitempty"`
	seq       int64
}

// SearchCursor points to the next row to scan. Run is the position of the terminal in
// start order. Matched tells that the line of Row already gave a result, when Row
// continues that line.
type SearchCursor struct {
	Run     int64 `json:"run"`
	Row     int64 `json:"row"`
	Matched bool  `json:"matched,omitempty"`
}

// SearchPage is one page of results. Preparing tells that the scope has a terminal
// without a complete row log, which search does not read. A later search can find more.
type SearchPage struct {
	Matches    []SearchHit   `json:"matches"`
	More       bool          `json:"more"`
	Cursor     *SearchCursor `json:"cursor,omitempty"`
	Incomplete bool          `json:"incomplete"`
	Preparing  bool          `json:"preparing"`
}

// LiveRows returns the rows that the screen of a live terminal shows and that its row
// log does not have yet. first is the number that the first of them gets in the log. ok
// is false for a terminal that is not live.
type LiveRows func(session SessionID, run RunID) (rows []TerminalRow, first int64, ok bool)

// Search finds text in the row logs. It uses a separate read-only connection. Each
// terminal gives its rows in order, and a match stays in one line: a row and the wrapped
// rows that continue it. Each line gives at most one result, at its first match.
func (s *Store) Search(parent context.Context, filter SearchFilter, live LiveRows) (SearchPage, error) {
	page, err := s.search(parent, filter, live, 5*time.Second)
	if err == nil {
		s.searchSnippets(parent, &page, live)
	}
	if parent.Err() != nil {
		return page, parent.Err()
	}
	return page, err
}

func (s *Store) search(parent context.Context, filter SearchFilter, live LiveRows, timeout time.Duration) (page SearchPage, err error) {
	page.Matches = []SearchHit{}
	if filter.Limit == 0 {
		filter.Limit = 20
	}
	if filter.Scope == "" {
		filter.Scope = "session"
	}
	if !utf8.ValidString(filter.Query) || strings.TrimSpace(filter.Query) == "" || utf8.RuneCountInString(filter.Query) > 256 || strings.ContainsRune(filter.Query, 0) {
		return page, errors.New("search text must contain 1–256 characters without NUL")
	}
	if filter.Limit < 1 || filter.Limit > 50 {
		return page, errors.New("invalid history search page")
	}
	next := SearchCursor{}
	if filter.Cursor != nil {
		next = *filter.Cursor
		if next.Run < 0 || next.Row < 0 {
			return page, errors.New("invalid history search cursor")
		}
	}
	initial := next
	condition := ""
	var scope []any
	switch filter.Scope {
	case "session":
		if filter.Session == "" {
			return page, errors.New("select a session for history search")
		}
		condition, scope = " AND s.id=?", []any{filter.Session}
	case "project":
		if filter.Project == "" {
			return page, errors.New("select a project for history search")
		}
		if _, err := s.Project(filter.Project); err != nil {
			return page, err
		}
		condition, scope = " AND s.project_id=?", []any{filter.Project}
	case "all":
	default:
		return page, errors.New("unknown history search scope")
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	// A scan deadline preserves completed results. Caller cancellation stops the request.
	defer func() {
		if parent.Err() != nil {
			err = parent.Err()
			return
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			page.Incomplete, err = true, nil
			page.More = next != initial
			page.Cursor = nil
			if page.More {
				page.Cursor = &next
			}
		}
	}()
	conn, err := s.readConnection(ctx)
	if err != nil {
		return page, err
	}
	defer conn.Close()
	stmt, err := searchStatement(conn, `SELECT 1 FROM runs r JOIN sessions s ON s.id=r.session_id
        WHERE r.row_log<>? AND r.status NOT IN ('starting','running')`+condition+` LIMIT 1`, append([]any{int64(RowLogFormat)}, scope...)...)
	if err != nil {
		return page, err
	}
	page.Preparing = stmt.Step()
	err = stmt.Err()
	stmt.Close()
	if err != nil {
		return page, err
	}
	needle := []rune(filter.Query)
	for i, r := range needle {
		needle[i] = searchFold(r, filter.MatchCase)
	}
	type scopedRun struct {
		position         int64
		id               RunID
		session          SessionID
		title, workspace string
		complete         bool
	}
	// Read the terminals of the scope first. The rows of one terminal then use their own
	// statement, and a terminal that starts during the scan does not move the others.
	stmt, err = searchStatement(conn, `SELECT r.rowid,r.id,r.session_id,COALESCE(NULLIF(s.title,''),s.auto_title),s.workspace,r.row_log
        FROM runs r JOIN sessions s ON s.id=r.session_id WHERE r.rowid>=?`+condition+` ORDER BY r.rowid`, append([]any{next.Run}, scope...)...)
	if err != nil {
		return page, err
	}
	var runs []scopedRun
	for stmt.Step() {
		runs = append(runs, scopedRun{stmt.ColumnInt64(0), RunID(stmt.ColumnText(1)), SessionID(stmt.ColumnText(2)), stmt.ColumnText(3), stmt.ColumnText(4), stmt.ColumnInt(5) == RowLogFormat})
	}
	err = stmt.Err()
	stmt.Close()
	if err != nil {
		return page, err
	}
	reader := searchReader{conn: conn}
	bytes := 0
	for _, run := range runs {
		from := int64(0)
		// matched tells that the line of the scanned rows already gave a result.
		matched := false
		if run.position == next.Run {
			from, matched = next.Row, next.Matched
		}
		next = SearchCursor{Run: run.position, Row: from, Matched: matched}
		source := newRowSource(conn, run.session, run.id, live)
		if !run.complete && !source.live {
			// The log of an interrupted terminal can have rows that a later erase removed.
			// The log of a terminal from before the row log has no rows. Wait for the replay.
			page.Preparing = true
			next = SearchCursor{Run: run.position + 1}
			continue
		}
		var line []LoggedRow
		// match reports the first match of the line. It returns false when the page is full.
		// A long line comes in parts, and only its first match gives a result.
		match := func() (bool, error) {
			if len(line) == 0 {
				return true, nil
			}
			if err := ctx.Err(); err != nil {
				return false, err
			}
			row, offset := -1, 0
			if !matched {
				row, offset = findInLine(line, needle, filter.MatchCase)
			}
			if row >= 0 {
				if len(page.Matches) == filter.Limit {
					page.More, page.Cursor = true, &SearchCursor{Run: run.position, Row: line[0].Row}
					return false, nil
				}
				info, err := reader.run(run.session, run.id)
				if err != nil {
					return false, err
				}
				hit := SearchHit{
					Anchor: SearchAnchor{Session: run.session, Run: run.id, Row: line[row].Row, Offset: offset, Length: len(needle)},
					Title:  run.title, Workspace: run.workspace, Terminal: info.number, Tool: info.tool, Chat: info.chat, seq: line[row].Seq,
				}
				hit.Context = lineContext(line, row, offset, len(needle))
				hit.Anchor.Text = hit.Context.Match
				page.Matches = append(page.Matches, hit)
				matched = true
			}
			next.Row, next.Matched = line[len(line)-1].Row+1, matched
			line = line[:0]
			return true, nil
		}
		full := false
		err := source.forward(from, func(row LoggedRow) (bool, error) {
			if !row.Wrapped || len(line) >= searchLine {
				if ok, err := match(); !ok || err != nil {
					full = err == nil
					return false, err
				}
				if !row.Wrapped {
					matched = false // A new line.
				}
				if bytes > searchBytes {
					page.More, page.Incomplete, page.Cursor = true, true, &SearchCursor{Run: run.position, Row: row.Row, Matched: matched}
					full = true
					return false, nil
				}
			}
			bytes += len(row.Text)
			line = append(line, row)
			return true, nil
		})
		if err != nil {
			return page, err
		}
		if full {
			return page, nil
		}
		if ok, err := match(); !ok || err != nil {
			return page, err
		}
		next = SearchCursor{Run: run.position + 1}
	}
	return page, nil
}

// findInLine returns the row and the character offset of the first match in the rows of
// one line, or -1.
func findInLine(line []LoggedRow, needle []rune, matchCase bool) (row, offset int) {
	var text []rune
	starts := make([]int, len(line))
	for i, r := range line {
		starts[i] = len(text)
		for _, char := range r.Text {
			text = append(text, searchFold(char, matchCase))
		}
	}
	for i := 0; i+len(needle) <= len(text); i++ {
		//nolint:nilaway // The loop condition gives text these characters.
		if text[i] == needle[0] && slices.Equal(text[i:i+len(needle)], needle) {
			row = len(starts) - 1
			for starts[row] > i {
				row--
			}
			return row, i - starts[row]
		}
	}
	return -1, 0
}

// lineContext returns the match with the text of its line. A search result has this
// context when the read of its snippet fails.
func lineContext(line []LoggedRow, row, offset, length int) SearchContext {
	var before, rest []rune
	for i, r := range line {
		switch {
		case i < row:
			before = append(before, []rune(r.Text)...)
		case i == row:
			text := []rune(r.Text)
			before = append(before, text[:offset]...)
			rest = append(rest, text[offset:]...)
		default:
			rest = append(rest, []rune(r.Text)...)
		}
	}
	//nolint:nilaway // The caller found the match in these rows, so rest has its characters.
	return SearchContext{Before: string(before), Match: string(rest[:length]), After: string(rest[length:])}
}

// Snippet reads have their own small budget. They cannot discard a search page.
func (s *Store) searchSnippets(parent context.Context, page *SearchPage, live LiveRows) {
	if len(page.Matches) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	conn, err := s.readConnection(ctx)
	if err != nil {
		return
	}
	defer conn.Close()
	for i := range page.Matches {
		hit := &page.Matches[i]
		hit.Created = Now()
		if created, err := eventCreated(conn, hit.Anchor.Run, hit.seq); err == nil && created != "" {
			hit.Created = created
		}
		source := newRowSource(conn, hit.Anchor.Session, hit.Anchor.Run, live)
		if text, err := source.context(hit.Anchor, snippetRows, snippetRows); err == nil {
			hit.Context = text
		}
	}
}

// SearchContext reads the rows around a match.
func (s *Store) SearchContext(ctx context.Context, request ContextRequest, live LiveRows) (result SearchContext, err error) {
	a := request.Anchor
	if a.Session == "" || a.Run == "" || a.Row < 0 || a.Offset < 0 || a.Length < 1 || a.Length > 256 || utf8.RuneCountInString(a.Text) != a.Length || request.Before < 0 || request.Before > ContextRows || request.After < 0 || request.After > ContextRows {
		return result, errors.New("invalid history context range")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := s.readConnection(ctx)
	if err != nil {
		return result, err
	}
	defer conn.Close()
	stmt, err := searchStatement(conn, "SELECT row_log FROM runs WHERE id=? AND session_id=?", a.Run, a.Session)
	if err != nil {
		return result, err
	}
	found := stmt.Step()
	complete := found && stmt.ColumnInt(0) == RowLogFormat
	err = stmt.Err()
	stmt.Close()
	if err != nil {
		return result, err
	}
	if !found {
		return result, ErrRunNotFound
	}
	source := newRowSource(conn, a.Session, a.Run, live)
	if !complete && !source.live {
		// Search does not read a log that is not complete. See search.
		return result, errNoMatch
	}
	return source.context(a, request.Before, request.After)
}

var errNoMatch = errors.New("history match no longer exists")

// rowSource reads the rows of one terminal: its row log, then the rows that the screen
// of a live terminal still shows.
type rowSource struct {
	conn   *sqlite3.Conn
	run    RunID
	live   bool // The terminal is live, and screen has the rows of its screen.
	screen []LoggedRow
	limit  int64 // The log gives the rows below this number. The screen gives the others.
}

func newRowSource(conn *sqlite3.Conn, session SessionID, run RunID, live LiveRows) *rowSource {
	source := &rowSource{conn: conn, run: run, limit: 1<<63 - 1}
	if live == nil {
		return source
	}
	// Read the screen first. A row that leaves the screen later is then not read twice.
	if rows, first, ok := live(session, run); ok {
		source.live, source.limit = true, first
		source.screen = numbered(first, 0, rows)
	}
	return source
}

// forward gives each row from the row number from, in order, until each returns false.
func (s *rowSource) forward(from int64, each func(LoggedRow) (bool, error)) error {
	stmt, err := searchStatement(s.conn, "SELECT row,wrapped,text,seq FROM search_rows WHERE run_id=? AND row>=? AND row<? ORDER BY row", s.run, from, s.limit)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for stmt.Step() {
		row := LoggedRow{TerminalRow: TerminalRow{Text: stmt.ColumnText(2), Wrapped: stmt.ColumnInt(1) != 0}, Row: stmt.ColumnInt64(0), Seq: stmt.ColumnInt64(3)}
		if ok, err := each(row); !ok || err != nil {
			return err
		}
	}
	if err = stmt.Err(); err != nil {
		return err
	}
	for _, row := range s.screen {
		if row.Row < from {
			continue
		}
		if ok, err := each(row); !ok || err != nil {
			return err
		}
	}
	return nil
}

// backward returns at most count rows before the row number before, in order.
func (s *rowSource) backward(before int64, count int) ([]LoggedRow, error) {
	var rows []LoggedRow
	for i := len(s.screen) - 1; i >= 0 && len(rows) < count; i-- {
		if s.screen[i].Row < before {
			rows = append(rows, s.screen[i])
		}
	}
	if len(rows) < count {
		stmt, err := searchStatement(s.conn, "SELECT row,wrapped,text,seq FROM search_rows WHERE run_id=? AND row<? AND row<? ORDER BY row DESC", s.run, before, s.limit)
		if err != nil {
			return nil, err
		}
		defer stmt.Close()
		for len(rows) < count && stmt.Step() {
			rows = append(rows, LoggedRow{TerminalRow: TerminalRow{Text: stmt.ColumnText(2), Wrapped: stmt.ColumnInt(1) != 0}, Row: stmt.ColumnInt64(0), Seq: stmt.ColumnInt64(3)})
		}
		if err = stmt.Err(); err != nil {
			return nil, err
		}
	}
	slices.Reverse(rows)
	return rows, nil
}

// context returns the match of an anchor with at most before rows above its row and
// after rows below the last row of the match. The anchor must still have its text.
func (s *rowSource) context(a SearchAnchor, before, after int) (result SearchContext, err error) {
	var match, below []LoggedRow
	needed := a.Offset + a.Length
	err = s.forward(a.Row, func(row LoggedRow) (bool, error) {
		switch {
		case len(match) == 0 && row.Row != a.Row:
			return false, errNoMatch
		case needed > 0:
			// A match continues only in the wrapped rows of its line.
			if len(match) > 0 && !row.Wrapped {
				return false, errNoMatch
			}
			match = append(match, row)
			needed -= utf8.RuneCountInString(row.Text)
		default:
			below = append(below, row)
		}
		return len(below) <= after, nil
	})
	if err != nil {
		return result, err
	}
	if needed > 0 || len(match) == 0 {
		return result, errNoMatch
	}
	above, err := s.backward(a.Row, before+1)
	if err != nil {
		return result, err
	}
	if len(above) > before {
		result.MoreBefore = true
		above = above[1:]
	}
	if len(below) > after {
		result.MoreAfter = true
		below = below[:after]
	}
	var text strings.Builder
	for i, row := range above {
		if i > 0 && !row.Wrapped {
			text.WriteByte('\n')
		}
		text.WriteString(row.Text)
	}
	if len(above) > 0 && !match[0].Wrapped {
		text.WriteByte('\n')
	}
	var line []rune
	for _, row := range match {
		line = append(line, []rune(row.Text)...)
	}
	// The rows of match have at least a.Offset+a.Length characters. See needed.
	result.Match = string(line[a.Offset : a.Offset+a.Length]) //nolint:nilaway
	if result.Match != a.Text {
		return SearchContext{}, errNoMatch
	}
	result.Before = text.String() + string(line[:a.Offset])
	text.Reset()
	text.WriteString(string(line[a.Offset+a.Length:]))
	for _, row := range below {
		if !row.Wrapped {
			text.WriteByte('\n')
		}
		text.WriteString(row.Text)
	}
	result.After = text.String()
	return result, nil
}

type searchRunInfo struct {
	number int
	tool   string
	chat   bool
}

type searchReader struct {
	conn *sqlite3.Conn
	runs map[RunID]*searchRunInfo
}

// run returns the terminal number and the tool of a run. It reads only the runs that
// have a result.
func (r *searchReader) run(sid SessionID, rid RunID) (*searchRunInfo, error) {
	if run := r.runs[rid]; run != nil {
		return run, nil
	}
	stmt, err := searchStatement(r.conn, `SELECT COALESCE(p.data,'{}'),
        (SELECT count(*) FROM runs prior WHERE prior.session_id=r.session_id AND prior.rowid<=r.rowid)
        ,s.mode='chat' FROM runs r JOIN sessions s ON s.id=r.session_id LEFT JOIN preparations p ON p.session_id=r.session_id WHERE r.id=? AND r.session_id=?`, rid, sid)
	if err != nil {
		return nil, err
	}
	if !stmt.Step() {
		err = errors.Join(ErrRunNotFound, stmt.Err())
		stmt.Close()
		return nil, err
	}
	run := &searchRunInfo{number: stmt.ColumnInt(1), chat: stmt.ColumnInt(2) != 0}
	var preparation Preparation
	json.Unmarshal([]byte(stmt.ColumnText(0)), &preparation)
	stmt.Close()
	stmt, err = searchStatement(r.conn, startEventSQL+" ORDER BY seq LIMIT 1", rid, sid)
	if err != nil {
		return nil, err
	}
	var start []byte
	if stmt.Step() {
		start = stmt.ColumnBlob(0, nil)
	}
	err = stmt.Err()
	stmt.Close()
	if err != nil {
		return nil, err
	}
	run.tool = RunTool(start, run.number == 1, &preparation)
	if r.runs == nil {
		r.runs = map[RunID]*searchRunInfo{}
	}
	r.runs[rid] = run
	return run, nil
}

const startEventSQL = `SELECT data FROM event_log JOIN session_event_data USING(seq) WHERE run_id=? AND session_id=? AND kind='start'`

func searchStatement(conn *sqlite3.Conn, sql string, args ...any) (*sqlite3.Stmt, error) {
	stmt, _, err := conn.Prepare(sql)
	if err != nil {
		return nil, err
	}
	for i, arg := range args {
		switch value := arg.(type) {
		case string:
			err = stmt.BindText(i+1, value)
		case SessionID:
			err = stmt.BindText(i+1, string(value))
		case RunID:
			err = stmt.BindText(i+1, string(value))
		case ProjectID:
			err = stmt.BindText(i+1, string(value))
		case int64:
			err = stmt.BindInt64(i+1, value)
		default:
			err = fmt.Errorf("unsupported search parameter %T", value)
		}
		if err != nil {
			stmt.Close()
			return nil, err
		}
	}
	return stmt, nil
}

// Simple Unicode folding preserves character offsets. It does not expand characters.
func searchFold(r rune, matchCase bool) rune {
	if matchCase {
		return r
	}
	first := r
	for next := unicode.SimpleFold(r); next != first; next = unicode.SimpleFold(next) {
		if next < r {
			r = next
		}
	}
	return r
}
