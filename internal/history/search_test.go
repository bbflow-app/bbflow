package history

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// searchRun adds a terminal with a complete row log. Search reads only such a log,
// except for a live terminal. The fixtures add rows to the log later.
func searchRun(t *testing.T, s *Store, sid SessionID) *Run {
	t.Helper()
	run := liveRun(t, s, sid)
	if err := s.FinishRows(run.ID, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	return run
}

// liveRun adds a terminal without a complete row log, as a live terminal has.
func liveRun(t *testing.T, s *Store, sid SessionID) *Run {
	t.Helper()
	run, err := s.NewRun(sid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Append(sid, run.ID, "start", []byte(`{"tool":"Fixture"}`), ""); err != nil {
		t.Fatal(err)
	}
	return run
}

// searchRows adds rows to the row log of a run, after its last row. A text that starts
// with "↩" is a wrapped row, without that mark.
func searchRows(t *testing.T, s *Store, run *Run, texts ...string) int64 {
	t.Helper()
	event, err := s.Append(run.SessionID, run.ID, "output", []byte("fixture"), "")
	if err != nil {
		t.Fatal(err)
	}
	var first int64
	if err = s.db.QueryRow("SELECT COALESCE(MAX(row)+1,0) FROM search_rows WHERE run_id=?", run.ID).Scan(&first); err != nil {
		t.Fatal(err)
	}
	rows := make([]TerminalRow, len(texts))
	for i, text := range texts {
		rest, wrapped := strings.CutPrefix(text, "↩")
		rows[i] = TerminalRow{Text: rest, Wrapped: wrapped}
	}
	if err = s.AppendRows(run.ID, first, event.Seq, RowUpdate{Rows: rows}); err != nil {
		t.Fatal(err)
	}
	return first
}

func searchAll(t *testing.T, s *Store, filter SearchFilter, live LiveRows) []SearchHit {
	t.Helper()
	var hits []SearchHit
	for {
		page, err := s.Search(context.Background(), filter, live)
		if err != nil {
			t.Fatal(err)
		}
		hits = append(hits, page.Matches...)
		if !page.More {
			return hits
		}
		filter.Cursor = page.Cursor
	}
}

func hitTexts(hits []SearchHit) []string {
	texts := []string{}
	for _, hit := range hits {
		line := hit.Context.Before[strings.LastIndex(hit.Context.Before, "\n")+1:] + hit.Context.Match
		after, _, _ := strings.Cut(hit.Context.After, "\n")
		texts = append(texts, line+after)
	}
	return texts
}

func TestHistorySearchScopesTerminalOrderAndPagination(t *testing.T) {
	s := testStore(t)
	project, err := s.CreateProject("Example", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	own, err := s.CreateSession("Own", t.TempDir(), project.ID)
	if err != nil {
		t.Fatal(err)
	}
	sibling, err := s.CreateSession("Sibling", t.TempDir(), project.ID)
	if err != nil {
		t.Fatal(err)
	}
	outside := create(t, s)
	first := searchRun(t, s, own.ID)
	other := searchRun(t, s, sibling.ID)
	second := searchRun(t, s, own.ID)
	foreign := searchRun(t, s, outside.ID)
	// The rows arrive in another order than the terminals started.
	searchRows(t, s, foreign, "migration outside")
	searchRows(t, s, second, "migration later terminal")
	searchRows(t, s, other, "migration sibling")
	searchRows(t, s, first, "migration first", "no match", "migration second row")
	if _, err = s.db.Exec("UPDATE sessions SET archived=1 WHERE id=?", sibling.ID); err != nil {
		t.Fatal(err)
	}
	ownRows := []string{"migration first", "migration second row", "migration later terminal"}
	projectRows := []string{"migration first", "migration second row", "migration sibling", "migration later terminal"}
	for _, test := range []struct {
		filter SearchFilter
		want   []string
	}{
		{SearchFilter{Query: "migration", Session: own.ID}, ownRows},
		{SearchFilter{Query: "migration", Scope: "project", Project: project.ID}, projectRows},
		{SearchFilter{Query: "migration", Scope: "all"}, append(slices.Clone(projectRows), "migration outside")},
	} {
		page, err := s.Search(context.Background(), test.filter, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := hitTexts(page.Matches); !reflect.DeepEqual(got, test.want) || page.More || page.Incomplete {
			t.Fatal(got, page.More, test.want)
		}
	}
	filter := SearchFilter{Query: "migration", Scope: "all", Limit: 1}
	page, err := s.Search(context.Background(), filter, nil)
	if err != nil || len(page.Matches) != 1 || !page.More || page.Cursor == nil {
		t.Fatal(page, err)
	}
	if hit := page.Matches[0]; hit.Tool != "Fixture" || hit.Terminal != 1 || hit.Title != "Own" || hit.Workspace != own.Workspace || hit.Created == "" || hit.Anchor.Run != first.ID {
		t.Fatal(hit)
	}
	// A row after the first page is in a later page, and the earlier results stay.
	searchRows(t, s, second, "migration after the first page")
	got := hitTexts(searchAll(t, s, filter, nil))
	want := []string{"migration first", "migration second row", "migration sibling", "migration later terminal", "migration after the first page", "migration outside"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	hits := searchAll(t, s, SearchFilter{Query: "migration", Session: own.ID}, nil)
	if hits[2].Terminal != 2 || hits[2].Anchor.Run != second.ID {
		t.Fatal(hits[2])
	}
}

func TestHistorySearchMatchesInOneLineWithFolding(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := searchRun(t, s, session.ID)
	// "split phrase" is in two rows of one line. "two lines" is in two lines.
	searchRows(t, s, run, "start of a split ", "↩phrase in a wrapped line", "two", "lines", "CAFÉ and café", "needle needle")
	filter := SearchFilter{Query: "split phrase", Session: session.ID}
	page, err := s.Search(context.Background(), filter, nil)
	if err != nil || len(page.Matches) != 1 {
		t.Fatal(page, err)
	}
	hit := page.Matches[0]
	if hit.Anchor.Row != 0 || hit.Anchor.Offset != 11 || hit.Anchor.Length != 12 || hit.Context.Match != "split phrase" || hit.Context.Before != "start of a " || hit.Context.After != " in a wrapped line\ntwo\nlines" {
		t.Fatalf("%+v", hit)
	}
	filter.Query = "two lines"
	if hits := searchAll(t, s, filter, nil); len(hits) != 0 {
		t.Fatal(hits)
	}
	// A match that starts in a wrapped row has the number of that row.
	filter.Query = "wrapped"
	hits := searchAll(t, s, filter, nil)
	if len(hits) != 1 || hits[0].Anchor.Row != 1 || hits[0].Anchor.Offset != 12 || hits[0].Context.Before != "start of a split phrase in a " {
		t.Fatalf("%+v", hits)
	}
	// Simple folding ignores case. Each line gives one result, at its first match.
	filter.Query = "café"
	hits = searchAll(t, s, filter, nil)
	if len(hits) != 1 || hits[0].Context.Match != "CAFÉ" || hits[0].Anchor.Offset != 0 {
		t.Fatalf("%+v", hits)
	}
	filter.MatchCase = true
	hits = searchAll(t, s, filter, nil)
	if len(hits) != 1 || hits[0].Context.Match != "café" || hits[0].Anchor.Offset != 9 {
		t.Fatalf("%+v", hits)
	}
	filter = SearchFilter{Query: "needle", Session: session.ID}
	if hits = searchAll(t, s, filter, nil); len(hits) != 1 || hits[0].Anchor.Offset != 0 {
		t.Fatalf("%+v", hits)
	}
	// Markup and SQL characters are literal text.
	searchRows(t, s, run, "100% of a_b", "100x of axb")
	filter.Query = "100% of a_b"
	if hits = searchAll(t, s, filter, nil); len(hits) != 1 || hits[0].Anchor.Row != 6 {
		t.Fatalf("%+v", hits)
	}
}

func TestHistorySearchJoinsALimitedNumberOfWrappedRows(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := searchRun(t, s, session.ID)
	rows := []string{"ab"}
	for range searchLine {
		rows = append(rows, "↩ab")
	}
	rows = append(rows, "↩needle")
	searchRows(t, s, run, rows...)
	// The line has more rows than search joins. The match is in its second part.
	hits := searchAll(t, s, SearchFilter{Query: "needle", Session: session.ID}, nil)
	if len(hits) != 1 || hits[0].Anchor.Row != searchLine+1 || hits[0].Anchor.Offset != 0 {
		t.Fatalf("%+v", hits)
	}
	// A match across the two parts is not found.
	if hits = searchAll(t, s, SearchFilter{Query: "abneedle", Session: session.ID}, nil); len(hits) != 1 {
		t.Fatalf("%+v", hits)
	}
	rows = append(rows[:searchLine], "↩ab", "↩needle")
	other := searchRun(t, s, session.ID)
	searchRows(t, s, other, rows[1:]...)
	if hits = searchAll(t, s, SearchFilter{Query: "abneedle", Session: session.ID}, nil); len(hits) != 1 || hits[0].Anchor.Run != run.ID {
		t.Fatalf("%+v", hits)
	}
}

func TestHistorySearchContextRowsAndLimits(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := searchRun(t, s, session.ID)
	searchRows(t, s, run, "zero", "one", "two wraps ", "↩here", "the needle row", "↩ continues", "six", "seven")
	other := searchRun(t, s, session.ID)
	searchRows(t, s, other, "another terminal")
	anchor := SearchAnchor{Session: session.ID, Run: run.ID, Row: 4, Offset: 4, Length: 6, Text: "needle"}
	text, err := s.SearchContext(context.Background(), ContextRequest{Anchor: anchor, Before: 3, After: 1}, nil)
	// Before and After count rows. A wrapped row counts like each other row.
	want := SearchContext{Before: "one\ntwo wraps here\nthe ", Match: "needle", After: " row continues", MoreBefore: true, MoreAfter: true}
	if err != nil || text != want {
		t.Fatalf("%+v %v", text, err)
	}
	// The rows stay in the terminal of the match.
	text, err = s.SearchContext(context.Background(), ContextRequest{Anchor: anchor, Before: ContextRows, After: ContextRows}, nil)
	want = SearchContext{Before: "zero\none\ntwo wraps here\nthe ", Match: "needle", After: " row continues\nsix\nseven"}
	if err != nil || text != want {
		t.Fatalf("%+v %v", text, err)
	}
	text, err = s.SearchContext(context.Background(), ContextRequest{Anchor: anchor}, nil)
	if err != nil || text != (SearchContext{Before: "the ", Match: "needle", After: " row", MoreBefore: true, MoreAfter: true}) {
		t.Fatalf("%+v %v", text, err)
	}
	// A match can continue in the wrapped rows of its line.
	across := SearchAnchor{Session: session.ID, Run: run.ID, Row: 4, Offset: 11, Length: 8, Text: "row cont"}
	text, err = s.SearchContext(context.Background(), ContextRequest{Anchor: across, Before: 1, After: 1}, nil)
	if err != nil || text != (SearchContext{Before: "here\nthe needle ", Match: "row cont", After: "inues\nsix", MoreBefore: true, MoreAfter: true}) {
		t.Fatalf("%+v %v", text, err)
	}
	for name, request := range map[string]ContextRequest{
		"a row that the log does not have": {Anchor: SearchAnchor{Session: session.ID, Run: run.ID, Row: 20, Length: 1, Text: "t"}},
		"an offset after the row":          {Anchor: SearchAnchor{Session: session.ID, Run: run.ID, Row: 6, Offset: 3, Length: 1, Text: "x"}},
		"a match across two lines":         {Anchor: SearchAnchor{Session: session.ID, Run: run.ID, Row: 6, Offset: 2, Length: 3, Text: "xse"}},
		"another session":                  {Anchor: SearchAnchor{Session: "other", Run: run.ID, Row: 4, Length: 1, Text: "t"}},
		"more rows than the limit":         {Anchor: anchor, Before: ContextRows + 1},
		"more rows after than the limit":   {Anchor: anchor, After: ContextRows + 1},
		"a negative row":                   {Anchor: SearchAnchor{Session: session.ID, Run: run.ID, Row: -1, Length: 1, Text: "t"}},
		"no length":                        {Anchor: SearchAnchor{Session: session.ID, Run: run.ID, Row: 4}},
		"a long match":                     {Anchor: SearchAnchor{Session: session.ID, Run: run.ID, Row: 4, Length: 257, Text: strings.Repeat("x", 257)}},
		"a text of another length":         {Anchor: SearchAnchor{Session: session.ID, Run: run.ID, Row: 4, Offset: 4, Length: 6, Text: "needl"}},
		"another text than the row has":    {Anchor: SearchAnchor{Session: session.ID, Run: run.ID, Row: 4, Offset: 4, Length: 6, Text: "NEEDLE"}},
	} {
		if _, err := s.SearchContext(context.Background(), request, nil); err == nil {
			t.Fatal("accepted", name)
		}
	}
	// An erase of the history removes the rows of the match.
	if err = s.AppendRows(run.ID, 8, 0, RowUpdate{Erased: true, Rows: []TerminalRow{{Text: "printed again"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SearchContext(context.Background(), ContextRequest{Anchor: anchor}, nil); !errors.Is(err, errNoMatch) {
		t.Fatal(err)
	}
	hits := searchAll(t, s, SearchFilter{Query: "again", Session: session.ID}, nil)
	if len(hits) != 1 || hits[0].Anchor.Row != 8 || hits[0].Context.Before != "printed " || hits[0].Context.MoreBefore {
		t.Fatalf("%+v", hits)
	}
}

func TestHistorySearchSnippetHasRowsAroundTheMatch(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := searchRun(t, s, session.ID)
	searchRows(t, s, run, "a", "b", "c", "the needle", "d", "e", "f")
	page, err := s.Search(context.Background(), SearchFilter{Query: "needle", Session: session.ID}, nil)
	if err != nil || len(page.Matches) != 1 {
		t.Fatal(page, err)
	}
	want := SearchContext{Before: "b\nc\nthe ", Match: "needle", After: "\nd\ne", MoreBefore: true, MoreAfter: true}
	if got := page.Matches[0].Context; got != want {
		t.Fatalf("%+v", got)
	}
}

func TestHistorySearchRejectsInvalidRequestsAndCancellation(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := searchRun(t, s, session.ID)
	searchRows(t, s, run, "original")
	for _, filter := range []SearchFilter{
		{Query: ""}, {Query: "  "}, {Query: "x"}, {Query: "x", Scope: "unknown"}, {Query: "x", Scope: "project"},
		{Query: strings.Repeat("x", 257), Scope: "all"}, {Query: "x\x00", Scope: "all"},
		{Query: "x", Scope: "all", Cursor: &SearchCursor{Run: -1}}, {Query: "x", Scope: "all", Cursor: &SearchCursor{Row: -1}},
		{Query: "x", Scope: "all", Limit: 51}, {Query: "x", Scope: "all", Limit: -1},
	} {
		if _, err := s.Search(context.Background(), filter, nil); err == nil {
			t.Fatalf("accepted %+v", filter)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Search(ctx, SearchFilter{Query: "original", Session: session.ID}, nil); err == nil {
		t.Fatal("ignored cancellation")
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.Search(ctx, SearchFilter{Query: "original", Session: session.ID}, nil)
		done <- err
	}()
	searchRows(t, s, run, "capture continues")
	if err := <-done; err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestHistorySearchContinuesAcrossByteLimit(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := searchRun(t, s, session.ID)
	searchRows(t, s, run, "needle first")
	size := 64 << 10
	if _, err := s.db.Exec(`WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<?)
        INSERT INTO search_rows(run_id,row,text,seq) SELECT ?,x,?,0 FROM n`, searchBytes/size+1, run.ID, strings.Repeat(".", size)); err != nil {
		t.Fatal(err)
	}
	last := searchRows(t, s, run, "needle last")
	filter := SearchFilter{Query: "needle", Session: session.ID}
	page, err := s.Search(context.Background(), filter, nil)
	if err != nil || len(page.Matches) != 1 || !page.Incomplete || !page.More || page.Cursor == nil {
		t.Fatal(len(page.Matches), page.Incomplete, page.More, page.Cursor, err)
	}
	filter.Cursor = page.Cursor
	page, err = s.Search(context.Background(), filter, nil)
	if err != nil || len(page.Matches) != 1 || page.More || page.Incomplete || page.Matches[0].Anchor.Row != last {
		t.Fatal(len(page.Matches), page.Incomplete, page.More, err)
	}
}

func TestHistorySearchExpiredBudgetStopsUnchangedCursor(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := searchRun(t, s, session.ID)
	searchRows(t, s, run, "needle")
	for _, cursor := range []*SearchCursor{nil, {Run: 1, Row: 0}} {
		page, err := s.search(context.Background(), SearchFilter{Query: "needle", Session: session.ID, Cursor: cursor}, nil, -time.Second)
		if err != nil || !page.Incomplete || page.More || page.Cursor != nil || len(page.Matches) != 0 {
			t.Fatal(page, err)
		}
	}
}

func TestHistorySearchUsesLegacyToolFallbackOnlyForFirstRun(t *testing.T) {
	s := testStore(t)
	project, err := s.CreateProject("Legacy fixture", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.CreatePreparation("Legacy", project.Workspace, project.ID, Preparation{ToolName: "Legacy Agent"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		run, err := s.NewRun(session.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Append(session.ID, run.ID, "start", []byte(`{}`), ""); err != nil {
			t.Fatal(err)
		}
		searchRows(t, s, run, "needle")
		if err = s.FinishRows(run.ID, 1, 0, nil); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.Search(context.Background(), SearchFilter{Query: "needle", Session: session.ID}, nil)
	if err != nil || len(page.Matches) != 2 || page.Matches[0].Tool != "Legacy Agent" || page.Matches[1].Tool != "" {
		t.Fatal(page, err)
	}
}

func TestHistorySearchReadsTheScreenOfALiveTerminal(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := liveRun(t, s, session.ID)
	ended := searchRun(t, s, session.ID)
	searchRows(t, s, ended, "needle in an ended terminal")
	// Row 2 left the screen after the read of the screen. The screen still gives it.
	searchRows(t, s, run, "needle in the log", "a line that the screen ", "needle that the log repeats")
	live := func(sid SessionID, rid RunID) ([]TerminalRow, int64, bool) {
		if sid != session.ID || rid != run.ID {
			return nil, 0, false
		}
		return []TerminalRow{{Text: "continues with a needle", Wrapped: true}, {Text: "needle on the screen"}}, 2, true
	}
	hits := searchAll(t, s, SearchFilter{Query: "needle", Session: session.ID}, live)
	want := []string{"needle in the log", "a line that the screen continues with a needle", "needle on the screen", "needle in an ended terminal"}
	if got := hitTexts(hits); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	if hits[1].Anchor.Row != 2 || hits[1].Anchor.Offset != 17 || hits[2].Anchor.Row != 3 || hits[2].Created == "" {
		t.Fatalf("%+v", hits)
	}
	text, err := s.SearchContext(context.Background(), ContextRequest{Anchor: hits[2].Anchor, Before: 2, After: 2}, live)
	if err != nil || text != (SearchContext{Before: "a line that the screen continues with a needle\n", Match: "needle", After: " on the screen", MoreBefore: true}) {
		t.Fatalf("%+v %v", text, err)
	}
	// After the end of the terminal, the complete log gives its own rows.
	if err = s.FinishRows(run.ID, 3, 0, nil); err != nil {
		t.Fatal(err)
	}
	if got := hitTexts(searchAll(t, s, SearchFilter{Query: "needle", Session: session.ID}, nil)); !reflect.DeepEqual(got, []string{"needle in the log", "needle that the log repeats", "needle in an ended terminal"}) {
		t.Fatal(got)
	}
	// A page can end in the rows of the screen.
	if got := hitTexts(searchAll(t, s, SearchFilter{Query: "needle", Session: session.ID, Limit: 1}, live)); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func TestHistorySearchReportsTerminalsWithoutRowLog(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	other := create(t, s)
	run := liveRun(t, s, session.ID)
	var live LiveRows
	preparing := func(filter SearchFilter) bool {
		t.Helper()
		page, err := s.Search(context.Background(), filter, live)
		if err != nil {
			t.Fatal(err)
		}
		return page.Preparing
	}
	own, all := SearchFilter{Query: "x", Session: session.ID}, SearchFilter{Query: "x", Scope: "all"}
	// A live terminal writes its own log, and search reads it with the screen.
	live = func(sid SessionID, rid RunID) ([]TerminalRow, int64, bool) { return nil, 0, rid == run.ID }
	if preparing(own) || preparing(all) {
		t.Fatal("a live terminal waits for a row log")
	}
	live = nil
	run.Status = "exited"
	if err := s.SaveRun(run); err != nil {
		t.Fatal(err)
	}
	if !preparing(own) || !preparing(all) || preparing(SearchFilter{Query: "x", Session: other.ID}) {
		t.Fatal("wrong scope of the terminals without a row log")
	}
	runs, err := s.RunsWithoutRows()
	if err != nil || len(runs) != 1 || runs[0].ID != run.ID || runs[0].SessionID != session.ID {
		t.Fatal(runs, err)
	}
	if err = s.ReplaceRows(run.ID, []LoggedRow{{TerminalRow: TerminalRow{Text: "x"}, Row: 4, Seq: 1}}); err != nil {
		t.Fatal(err)
	}
	if preparing(own) || preparing(all) {
		t.Fatal("a complete row log still waits")
	}
	if runs, err = s.RunsWithoutRows(); err != nil || len(runs) != 0 {
		t.Fatal(runs, err)
	}
	// A complete log of an earlier format is out of date. The server builds it again.
	if _, err = s.db.Exec("UPDATE runs SET row_log=? WHERE id=?", RowLogFormat-1, run.ID); err != nil {
		t.Fatal(err)
	}
	if !preparing(own) {
		t.Fatal("search reads a log of an earlier format")
	}
	if runs, err = s.RunsWithoutRows(); err != nil || len(runs) != 1 || runs[0].ID != run.ID {
		t.Fatal(runs, err)
	}
}

func TestRowLogWritesEraseAndComplete(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := liveRun(t, s, session.ID)
	rows := func() [][]any {
		t.Helper()
		return sqlRows(t, s.db, "SELECT row,wrapped,text,seq FROM search_rows WHERE run_id='"+string(run.ID)+"' ORDER BY row")
	}
	format := func() any {
		t.Helper()
		return sqlRows(t, s.db, "SELECT row_log FROM runs WHERE id='"+string(run.ID)+"'")[0][0]
	}
	if err := s.AppendRows(run.ID, 0, 5, RowUpdate{Rows: []TerminalRow{{Text: "a"}, {Text: "b", Wrapped: true}}}); err != nil {
		t.Fatal(err)
	}
	// An empty update writes nothing.
	if err := s.AppendRows(run.ID, 2, 6, RowUpdate{}); err != nil {
		t.Fatal(err)
	}
	if got := rows(); !reflect.DeepEqual(got, [][]any{{int64(0), int64(0), "a", int64(5)}, {int64(1), int64(1), "b", int64(5)}}) || format() != int64(0) {
		t.Fatal(got, format())
	}
	// An erase removes the earlier rows. The numbers continue.
	if err := s.AppendRows(run.ID, 2, 7, RowUpdate{Erased: true, Rows: []TerminalRow{{Text: "c"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRows(run.ID, 3, 8, []TerminalRow{{Text: "d"}}); err != nil {
		t.Fatal(err)
	}
	if got := rows(); !reflect.DeepEqual(got, [][]any{{int64(2), int64(0), "c", int64(7)}, {int64(3), int64(0), "d", int64(8)}}) || format() != int64(RowLogFormat) {
		t.Fatal(got, format())
	}
	// A row number is not used twice. The failed write changes nothing.
	if err := s.AppendRows(run.ID, 3, 9, RowUpdate{Rows: []TerminalRow{{Text: "again"}}}); err == nil {
		t.Fatal("accepted a used row number")
	}
	if err := s.ReplaceRows(run.ID, []LoggedRow{{TerminalRow: TerminalRow{Text: "replay"}, Row: 0, Seq: 2}}); err != nil {
		t.Fatal(err)
	}
	if got := rows(); !reflect.DeepEqual(got, [][]any{{int64(0), int64(0), "replay", int64(2)}}) {
		t.Fatal(got)
	}
	// An empty log is complete too.
	empty := liveRun(t, s, session.ID)
	if err := s.FinishRows(empty.ID, 0, 0, nil); err != nil {
		t.Fatal(err)
	}
	if got := sqlRows(t, s.db, "SELECT row_log FROM runs WHERE id='"+string(empty.ID)+"'"); got[0][0] != int64(RowLogFormat) {
		t.Fatal(got)
	}
}

func TestHistoryRunReadsUseIndexesWithoutSessionEventAggregation(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := searchRun(t, s, session.ID)
	searchRows(t, s, run, "needle")
	for _, test := range []struct {
		query, index string
		args         []any
	}{
		{startEventSQL + " ORDER BY seq LIMIT 1", "events_start_run", []any{run.ID, session.ID}},
		{runsSQL, "events_run", []any{session.ID}},
		{runStartsSQL, "events_start_run", []any{session.ID}},
		{"SELECT row,wrapped,text,seq FROM search_rows WHERE run_id=? AND row>=? AND row<? ORDER BY row", "PRIMARY KEY", []any{run.ID, 0, 9}},
		{"SELECT row,wrapped,text,seq FROM search_rows WHERE run_id=? AND row<? AND row<? ORDER BY row DESC", "PRIMARY KEY", []any{run.ID, 9, 9}},
	} {
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+test.query, test.args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(plan, "; ")
		if !strings.Contains(joined, test.index) || strings.Contains(joined, "events_session") || strings.Contains(joined, "TEMP B-TREE") {
			t.Fatal(joined)
		}
	}
}

func TestHistorySearchDoesNotReadUnusedRunMetadata(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	own := searchRun(t, s, session.ID)
	searchRows(t, s, own, "needle")
	other, err := s.NewRun(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	// A start event above the size limit of a read. Search reads it only for a result.
	if _, err := s.Append(session.ID, other.ID, "start", []byte(strings.Repeat("x", 2<<20)), ""); err != nil {
		t.Fatal(err)
	}
	page, err := s.Search(context.Background(), SearchFilter{Query: "needle", Session: session.ID}, nil)
	if err != nil || len(page.Matches) != 1 || page.Matches[0].Tool != "Fixture" {
		t.Fatal(page, err)
	}
	if _, err := s.SearchContext(context.Background(), ContextRequest{Anchor: page.Matches[0].Anchor, Before: 12, After: 12}, nil); err != nil {
		t.Fatal(err)
	}
}

// A row of a live screen can change after the scan. The result keeps the text that the
// scan found, and a context read for the changed row is an error.
func TestHistorySearchRejectsAnAnchorWhoseTextChanged(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := liveRun(t, s, session.ID)
	searchRows(t, s, run, "above")
	reads := 0
	live := func(sid SessionID, rid RunID) ([]TerminalRow, int64, bool) {
		reads++
		if reads == 1 {
			return []TerminalRow{{Text: "the server is ready"}}, 1, true
		}
		return []TerminalRow{{Text: "the server is retry"}}, 1, true
	}
	page, err := s.Search(context.Background(), SearchFilter{Query: "ready", Session: session.ID}, live)
	if err != nil || len(page.Matches) != 1 || reads != 2 {
		t.Fatal(page, reads, err)
	}
	hit := page.Matches[0]
	if hit.Anchor.Text != "ready" || hit.Context != (SearchContext{Before: "the server is ", Match: "ready"}) {
		t.Fatalf("%+v", hit)
	}
	if _, err = s.SearchContext(context.Background(), ContextRequest{Anchor: hit.Anchor, Before: 2, After: 2}, live); !errors.Is(err, errNoMatch) {
		t.Fatal(err)
	}
	// Folding finds another case. The anchor has the text of the row.
	searchRows(t, s, run, "READY to go")
	page, err = s.Search(context.Background(), SearchFilter{Query: "ready", Session: session.ID}, nil)
	if err != nil || len(page.Matches) != 0 || !page.Preparing {
		t.Fatal(page, err)
	}
	if err = s.FinishRows(run.ID, 2, 0, nil); err != nil {
		t.Fatal(err)
	}
	page, err = s.Search(context.Background(), SearchFilter{Query: "ready", Session: session.ID}, nil)
	if err != nil || len(page.Matches) != 1 || page.Matches[0].Anchor.Text != "READY" {
		t.Fatal(page, err)
	}
	if text, err := s.SearchContext(context.Background(), ContextRequest{Anchor: page.Matches[0].Anchor, Before: 1}, nil); err != nil || text.Match != "READY" || text.Before != "above\n" {
		t.Fatalf("%+v %v", text, err)
	}
}

// A long line comes in parts of searchLine rows. It gives one result, also when a page
// ends between two of its parts.
func TestHistorySearchGivesOneResultForALongLine(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := searchRun(t, s, session.ID)
	rows := []string{"hit"}
	for range 2*searchLine + 5 {
		rows = append(rows, "↩hit")
	}
	searchRows(t, s, run, append(rows, "hit on the next line")...)
	filter := SearchFilter{Query: "hit", Session: session.ID}
	hits := searchAll(t, s, filter, nil)
	if len(hits) != 2 || hits[0].Anchor.Row != 0 || hits[1].Anchor.Row != int64(len(rows)) {
		t.Fatalf("%+v", hits)
	}
	// A cursor into the line tells whether the line gave its result.
	position := sqlRows(t, s.db, "SELECT rowid FROM runs WHERE id='"+string(run.ID)+"'")[0][0].(int64)
	filter.Cursor = &SearchCursor{Run: position, Row: searchLine, Matched: true}
	if hits = searchAll(t, s, filter, nil); len(hits) != 1 || hits[0].Anchor.Row != int64(len(rows)) {
		t.Fatalf("%+v", hits)
	}
	filter.Cursor = &SearchCursor{Run: position, Row: searchLine}
	if hits = searchAll(t, s, filter, nil); len(hits) != 2 || hits[0].Anchor.Row != searchLine {
		t.Fatalf("%+v", hits)
	}
	// A page that the byte limit ends inside the line gives such a cursor.
	wide := searchRun(t, s, session.ID)
	size := 64 << 10
	if _, err := s.db.Exec(`WITH RECURSIVE n(x) AS (VALUES(0) UNION ALL SELECT x+1 FROM n WHERE x<?)
        INSERT INTO search_rows(run_id,row,wrapped,text,seq) SELECT ?,x,x>0,?,0 FROM n`, searchBytes/size+2*searchLine, wide.ID, "hit"+strings.Repeat(".", size)); err != nil {
		t.Fatal(err)
	}
	filter = SearchFilter{Query: "hit", Scope: "all", Cursor: &SearchCursor{Run: position + 1}}
	page, err := s.Search(context.Background(), filter, nil)
	if err != nil || len(page.Matches) != 1 || !page.Incomplete || page.Cursor == nil || !page.Cursor.Matched || page.Cursor.Row == 0 {
		t.Fatal(len(page.Matches), page.Incomplete, page.Cursor, err)
	}
	filter.Cursor = page.Cursor
	if hits = searchAll(t, s, filter, nil); len(hits) != 0 {
		t.Fatal(len(hits))
	}
}

// Search does not read the log of an ended terminal before the replay completes it. A
// part of a log from an interrupted terminal can have rows that a later erase removed.
func TestHistorySearchSkipsAnIncompleteRowLog(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := liveRun(t, s, session.ID)
	searchRows(t, s, run, "needle that an erase removed later")
	run.Status = "interrupted"
	if err := s.SaveRun(run); err != nil {
		t.Fatal(err)
	}
	complete := searchRun(t, s, session.ID)
	searchRows(t, s, complete, "needle in a complete log")
	page, err := s.Search(context.Background(), SearchFilter{Query: "needle", Session: session.ID}, nil)
	if err != nil || !page.Preparing || !reflect.DeepEqual(hitTexts(page.Matches), []string{"needle in a complete log"}) {
		t.Fatal(page, err)
	}
	anchor := SearchAnchor{Session: session.ID, Run: run.ID, Row: 0, Length: 6, Text: "needle"}
	if _, err = s.SearchContext(context.Background(), ContextRequest{Anchor: anchor}, nil); !errors.Is(err, errNoMatch) {
		t.Fatal(err)
	}
	if err = s.ReplaceRows(run.ID, []LoggedRow{{TerminalRow: TerminalRow{Text: "needle of the replay"}, Seq: 1}}); err != nil {
		t.Fatal(err)
	}
	page, err = s.Search(context.Background(), SearchFilter{Query: "needle", Session: session.ID}, nil)
	if err != nil || page.Preparing || !reflect.DeepEqual(hitTexts(page.Matches), []string{"needle of the replay", "needle in a complete log"}) {
		t.Fatal(page, err)
	}
}

// A retract removes the last lines of the log: each row from the start of the line.
func TestRowLogRetractsLines(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := liveRun(t, s, session.ID)
	texts := func() []any {
		t.Helper()
		var got []any
		for _, row := range sqlRows(t, s.db, "SELECT text FROM search_rows WHERE run_id='"+string(run.ID)+"' ORDER BY row") {
			got = append(got, row[0])
		}
		return got
	}
	rows := []TerminalRow{{Text: "a"}, {Text: "b"}, {Text: "b2", Wrapped: true}, {Text: "c"}, {Text: "c2", Wrapped: true}, {Text: "c3", Wrapped: true}}
	if err := s.AppendRows(run.ID, 0, 1, RowUpdate{Rows: rows}); err != nil {
		t.Fatal(err)
	}
	// The retract comes before the rows of the same update.
	update := RowUpdate{Retract: 2, Rows: []TerminalRow{{Text: "b again"}}}
	if err := s.AppendRows(run.ID, 6, 2, update); err != nil {
		t.Fatal(err)
	}
	if got := texts(); !reflect.DeepEqual(got, []any{"a", "b again"}) {
		t.Fatal(got)
	}
	// Apply gives the same rows for a replay.
	replayed := update.Apply(RowUpdate{Rows: rows}.Apply(nil, 0, 1), 6, 2)
	if len(replayed) != 2 || replayed[0].Text != "a" || replayed[1].Text != "b again" || replayed[1].Row != 6 || replayed[1].Seq != 2 {
		t.Fatalf("%+v", replayed)
	}
	// A retract of more lines than the log has removes each row.
	if err := s.AppendRows(run.ID, 7, 3, RowUpdate{Retract: 5}); err != nil {
		t.Fatal(err)
	}
	if got := texts(); len(got) != 0 {
		t.Fatal(got)
	}
	if got := (RowUpdate{Retract: 5}).Apply(replayed, 7, 3); len(got) != 0 {
		t.Fatal(got)
	}
	// An erase removes each row before the retract counts.
	if err := s.AppendRows(run.ID, 7, 4, RowUpdate{Rows: rows}); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendRows(run.ID, 13, 5, RowUpdate{Erased: true, Retract: 1, Rows: []TerminalRow{{Text: "new"}}}); err != nil {
		t.Fatal(err)
	}
	if got := texts(); !reflect.DeepEqual(got, []any{"new"}) {
		t.Fatal(got)
	}
}
