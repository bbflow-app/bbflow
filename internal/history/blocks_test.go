package history

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// recordedRun records a terminal as the runtime does: a start event, the recording
// events, the status events, and the saved screen. The output has escape sequences and
// characters that two chunks share, and its text comes from the parser, as at record
// time. It returns the ended run.
func recordedRun(t *testing.T, s *Store, sid SessionID, chunks int) *Run {
	t.Helper()
	run, err := s.NewRun(sid)
	if err != nil {
		t.Fatal(err)
	}
	add := func(kind EventKind, data []byte, text string, quiet bool) {
		t.Helper()
		if _, err := s.append(sid, run.ID, kind, data, text, quiet); err != nil {
			t.Fatal(err)
		}
	}
	add("start", []byte(`{"command":["/bin/sh","-i"],"cols":80,"rows":24}`), "", false)
	add("run", []byte(`{"status":"running"}`), "", false)
	random := rand.New(rand.NewSource(int64(chunks)))
	parser := &Text{}
	line := []byte("\x1b[?25l\x1b[2D\x1b[38;2;153;153;153mcafé ✻ working\x1b[39m\r\n")
	for i := range chunks {
		switch i % 7 {
		case 3:
			add("input", []byte{'\x1b', '[', 'I'}, "", true)
		case 5:
			add("resize", []byte(`{"rows":34,"cols":120}`), "", false)
		case 6:
			add("terminal-response", []byte("\x1b[?1;2c"), "", false)
		default:
			// A chunk of up to 16 KiB that can end inside a character.
			var data []byte
			for target := 1 + random.Intn(16<<10); len(data) < target; {
				data = append(data, line...)
			}
			data = data[:1+random.Intn(len(data))]
			add("output", data, parser.Push(data), i%4 == 0)
		}
	}
	add("run", []byte(`{"status":"exited"}`), "", false)
	run.Status, run.Ended = "exited", Now()
	if err := s.SaveRun(run); err != nil {
		t.Fatal(err)
	}
	return run
}

type recordingRow struct {
	Seq     int64
	Kind    string
	Created string
	Quiet   bool
	Data    []byte
	Text    string
}

// terminalEventRows reads terminal_events of a run through bbflow query, in parts.
func terminalEventRows(t *testing.T, s *Store, run RunID) []recordingRow {
	t.Helper()
	var rows []recordingRow
	var after int64
	for {
		result, err := s.Query(context.Background(), fmt.Sprintf("SELECT seq,kind,created,quiet,data,text FROM terminal_events('%s') WHERE seq>%d ORDER BY seq LIMIT 500", run, after))
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Rows) == 0 {
			return rows
		}
		for _, row := range result.Rows {
			rows = append(rows, recordingRow{row[0].(int64), row[1].(string), row[2].(string), row[3].(int64) == 1, row[4].([]byte), row[5].(string)})
			after = row[0].(int64)
		}
	}
}

// recordingRows reads the recording events of a run that are rows.
func recordingRows(t *testing.T, s *Store, run RunID) []recordingRow {
	t.Helper()
	rows, err := s.db.Query("SELECT seq,kind,created,quiet,data,text FROM events WHERE run_id=? AND kind IN "+recordingKinds.sql()+" ORDER BY seq", run)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var result []recordingRow
	for rows.Next() {
		var r recordingRow
		if err = rows.Scan(&r.Seq, &r.Kind, &r.Created, &r.Quiet, &r.Data, &r.Text); err != nil {
			t.Fatal(err)
		}
		result = append(result, r)
	}
	return result
}

// replay reads every page of TerminalPage.
func replay(t *testing.T, s *Store, run *Run) []Event {
	t.Helper()
	var events []Event
	var after int64
	for {
		page, err := s.TerminalPage(run.SessionID, run.ID, after, 1<<62)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			return events
		}
		for _, e := range page {
			if e.Seq <= after {
				t.Fatal("a page went back", e.Seq, after)
			}
			after = e.Seq
			events = append(events, Event{Seq: e.Seq, Kind: e.Kind, Data: e.Data})
		}
	}
}

func TestBlockGivesBackEachEvent(t *testing.T) {
	events := []recorded{
		{Seq: 10, Kind: "output", Created: "2026-10-01T01:00:03Z", Data: []byte("\x1b[32mcaf\xc3")},
		{Seq: 11, Kind: "input", Created: "2026-10-01T01:00:03.5Z", Quiet: true, Data: []byte{}},
		{Seq: 15, Kind: "resize", Created: "2026-10-01T01:00:03.123456789Z", Data: []byte(`{"rows":24,"cols":80}`)},
		{Seq: 900, Kind: "terminal-response", Created: "2026-09-30T23:59:59.999999Z", Data: []byte("\x1b[?1;2c")},
		{Seq: 901, Kind: "output", Created: "2026-10-02T00:00:00.000001Z", Quiet: true, Data: bytes.Repeat([]byte{0, 255}, blockEventBytes/2)},
	}
	for _, e := range events {
		if !fits(e) {
			t.Fatal("an event does not fit", e.Seq)
		}
	}
	block := encodeBlock(events)
	if block.first != 10 || block.last != 901 || block.events != 5 || block.bytes != int64(9+0+21+7+blockEventBytes) {
		t.Fatal("wrong block columns", block.first, block.last, block.events, block.bytes)
	}
	back, err := decodeBlock(block)
	if err != nil {
		t.Fatal(err)
	}
	for i := range events {
		events[i].inBlock = true
	}
	if !reflect.DeepEqual(back, events) {
		t.Fatal("the block changed its events", back)
	}
	for _, damage := range []func(*storedBlock){
		func(b *storedBlock) { b.events++ },
		func(b *storedBlock) { b.bytes-- },
		func(b *storedBlock) { b.last++ },
		func(b *storedBlock) { b.meta = b.meta[:len(b.meta)-1] },
		func(b *storedBlock) { b.data = append([]byte{}, b.data...); b.data[len(b.data)-1] ^= 1 },
		func(b *storedBlock) { b.meta = compress([]byte{1, 9, 0, 0, 0}) },
		// No events.
		func(b *storedBlock) { b.events, b.bytes, b.meta = 0, 0, compress([]byte{0}) },
		// A count that is larger than a block can have, with no event after it.
		func(b *storedBlock) { b.events, b.meta = 10_000_000, compress(binary.AppendUvarint(nil, 10_000_000)) },
		func(b *storedBlock) { b.events = -1 },
		// Sequences that do not increase: 10, 10; 10, 5, 10; 10 and then a delta past MaxInt64.
		func(b *storedBlock) {
			*b = storedBlock{first: 10, last: 10, events: 2, meta: compress([]byte{2, 0, 0, 0, 0, 0, 0, 0})}
		},
		func(b *storedBlock) {
			meta := []byte{3, 0, 0, 0, 0, 0}
			meta = binary.AppendUvarint(meta, math.MaxUint64-4)
			meta = append(meta, 0, 0, 0)
			meta = binary.AppendUvarint(meta, 5)
			*b = storedBlock{first: 10, last: 10, events: 3, meta: compress(append(meta, 0, 0))}
		},
		func(b *storedBlock) {
			meta := binary.AppendUvarint([]byte{2, 0, 0, 0, 0, 0}, math.MaxInt64)
			*b = storedBlock{first: 10, last: 9, events: 2, meta: compress(append(meta, 0, 0))}
		},
		// The first event is not at first_seq.
		func(b *storedBlock) {
			*b = storedBlock{first: 10, last: 11, events: 1, meta: compress([]byte{1, 0, 1, 0, 0})}
		},
	} {
		damaged := block
		damage(&damaged)
		if _, err := decodeBlock(damaged); err == nil {
			t.Fatal("read a damaged block")
		}
	}
}

func TestEventsThatBlocksCannotHold(t *testing.T) {
	for _, e := range []recorded{
		{Kind: "output", Created: "2026-10-01T01:00:03.000Z"},  // The time text does not come back.
		{Kind: "output", Created: "2026-10-01 01:00:03"},       // Not RFC 3339.
		{Kind: "output", Created: "2026-10-01T03:00:03+02:00"}, // Not UTC.
		{Kind: "start", Created: "2026-10-01T01:00:03Z"},
		{Kind: "input", Created: "2026-10-01T01:00:03Z", Data: make([]byte, blockEventBytes+1)},
	} {
		if fits(e) {
			t.Fatal("a block takes an event that it cannot give back", e.Kind, e.Created, len(e.Data))
		}
	}
}

// Compaction keeps each original byte and time of a terminal. Each reader gives the same
// recording before and after: the replay, terminal_events with its derived text, the
// terminal list, the session order, the saved screen, and the time of a search result.
func TestCompactionKeepsTheRecording(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	session := create(t, s)
	run := recordedRun(t, s, session.ID, 3000)
	// Events that stay rows: data above the limit of a block, and a time that a block
	// cannot give back. An event after the last status event moves into a block too.
	large := bytes.Repeat([]byte("paste "), blockEventBytes/5)
	if _, err := s.Append(session.ID, run.ID, "input", large, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.write(func(tx *sql.Tx) error {
		return s.insertEvent(tx, &Event{SessionID: session.ID, RunID: run.ID, Kind: EventOutput, Data: []byte("A"), Text: "A", Created: "2026-10-01T01:00:03.000Z"}, false)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(session.ID, run.ID, "run", []byte(`{"status":"exited"}`), ""); err != nil {
		t.Fatal(err)
	}
	late, err := s.Append(session.ID, run.ID, "output", []byte("late"), "late")
	if err != nil {
		t.Fatal(err)
	}
	screen := []byte(`{"format":1,"view":{"lines":["café"]}}`)
	if err = s.SaveScreen(session.ID, run.ID, screen); err != nil {
		t.Fatal(err)
	}
	other := create(t, s)
	recordedRun(t, s, other.ID, 20)

	rows := recordingRows(t, s, run.ID)
	events := terminalEventRows(t, s, run.ID)
	if !reflect.DeepEqual(events, rows) {
		t.Fatal("terminal_events of rows differs from the rows")
	}
	replayed := replay(t, s, run)
	terminals, err := s.Runs(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	order, err := s.ListSessions(SessionFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	report, err := s.StorageReport(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	result, err := s.CompactRun(context.Background(), *run)
	if err != nil {
		t.Fatal(err)
	}
	if result.Blocks < 3 || result.Events < int64(len(rows))-2 || result.Screens != 0 || result.Stored >= result.Bytes/5 {
		t.Fatalf("wrong compaction %+v of %d rows", result, len(rows))
	}
	var kept []int64
	for _, row := range recordingRows(t, s, run.ID) {
		kept = append(kept, row.Seq)
	}
	if len(kept) != 2 || slices.Contains(kept, late.Seq) || int64(len(rows))-result.Events != 2 {
		t.Fatal("wrong rows stay", kept, result.Events)
	}
	if got := terminalEventRows(t, s, run.ID); !reflect.DeepEqual(got, rows) {
		for i := range got {
			if i < len(rows) && !reflect.DeepEqual(got[i], rows[i]) {
				t.Fatalf("terminal_events changed event %d: %+v, was %+v", rows[i].Seq, got[i], rows[i])
			}
		}
		t.Fatal("terminal_events changed the recording", len(got), len(rows))
	}
	if got := replay(t, s, run); !reflect.DeepEqual(got, replayed) {
		t.Fatal("the replay changed")
	}
	if got, err := s.Runs(session.ID); err != nil || !reflect.DeepEqual(got, terminals) {
		t.Fatal("the terminal list changed", got, terminals, err)
	}
	if got, err := s.ListSessions(SessionFilter{Limit: 10}); err != nil || !reflect.DeepEqual(got, order) {
		t.Fatal("the session order changed", got, order, err)
	}
	if got, err := s.Screen(session.ID, run.ID); err != nil || !bytes.Equal(got, screen) {
		t.Fatal("the saved screen changed", string(got), err)
	}
	var stored []byte
	if err = s.db.QueryRow("SELECT data FROM events WHERE run_id=? AND kind='terminal-screen'", run.ID).Scan(&stored); err != nil || plainScreen(stored) {
		t.Fatal("the saved screen is not compressed", err)
	}
	var blocks int
	if err = s.db.QueryRow("SELECT blocks FROM runs WHERE id=?", run.ID).Scan(&blocks); err != nil || blocks != BlockFormat {
		t.Fatal("the run is not marked as compacted", blocks, err)
	}
	if pending, err := s.RunsToCompact(); err != nil || len(pending) != 1 || pending[0].SessionID != other.ID {
		t.Fatal("wrong runs wait", pending, err)
	}

	conn, err := s.readConnection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, row := range []recordingRow{rows[0], rows[len(rows)/2], rows[len(rows)-1]} {
		if created, err := eventCreated(conn, run.ID, row.Seq); err != nil || created != row.Created {
			t.Fatal("wrong time of event", row.Seq, created, row.Created, err)
		}
	}
	if created, err := eventCreated(conn, run.ID, 1<<40); err != nil || created != "" {
		t.Fatal("a time for a missing event", created, err)
	}

	after, err := s.StorageReport(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if after.Total.Events != report.Total.Events || after.Total.Data != report.Total.Data ||
		after.Total.Compacted.Events != result.Events || after.Total.Compacted.Data != result.Bytes || after.Columns.Blocks != result.Stored {
		t.Fatalf("wrong totals after compaction: %+v, before %+v, compaction %+v", after.Total, report.Total, result)
	}
	var stores int64
	for _, kind := range after.Kinds {
		stores += kind.Compacted.Stored
	}
	if stores != result.Stored {
		t.Fatal("the shares of the blocks do not add up", stores, result.Stored)
	}
	kinds := map[string]int64{}
	for _, kind := range report.Kinds {
		kinds[kind.Kind] = kind.Events
	}
	for _, kind := range after.Kinds {
		if kinds[kind.Kind] != kind.Events {
			t.Fatal("the count of a kind changed", kind.Kind, kind.Events, kinds[kind.Kind])
		}
	}
}

// Each block moves in its own transaction. Readers merge the blocks and the rows of a
// run that a stopped compaction left, and the next compaction continues.
func TestStoppedCompactionContinues(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := recordedRun(t, s, session.ID, 600)
	rows := recordingRows(t, s, run.ID)
	replayed := replay(t, s, run)
	if _, _, _, err := s.compactBlock(*run, 0); err != nil {
		t.Fatal(err)
	}
	left := recordingRows(t, s, run.ID)
	if len(left) == 0 || len(left) == len(rows) {
		t.Fatal("the first block did not take part of the rows", len(left), len(rows))
	}
	if got := terminalEventRows(t, s, run.ID); !reflect.DeepEqual(got, rows) {
		t.Fatal("terminal_events of a partly compacted run changed")
	}
	if got := replay(t, s, run); !reflect.DeepEqual(got, replayed) {
		t.Fatal("the replay of a partly compacted run changed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.CompactRun(ctx, *run); err == nil {
		t.Fatal("a canceled compaction finished")
	}
	if pending, err := s.RunsToCompact(); err != nil || len(pending) != 1 {
		t.Fatal("the run does not wait", pending, err)
	}
	result, runs, err := s.CompactEnded(context.Background(), nil)
	if err != nil || runs != 1 || result.Events == 0 {
		t.Fatal(result, runs, err)
	}
	if got := terminalEventRows(t, s, run.ID); !reflect.DeepEqual(got, rows) {
		t.Fatal("terminal_events changed")
	}
	if got := replay(t, s, run); !reflect.DeepEqual(got, replayed) {
		t.Fatal("the replay changed")
	}
}

// A live terminal waits. Its rows stay until it ends.
func TestLiveTerminalIsNotCompacted(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := liveRun(t, s, session.ID)
	run.Status = "running"
	if err := s.SaveRun(run); err != nil {
		t.Fatal(err)
	}
	appendText(t, s, session.ID, "x")
	if pending, err := s.RunsToCompact(); err != nil || len(pending) != 0 {
		t.Fatal("a live run waits for compaction", pending, err)
	}
}

func TestTerminalEventsBounds(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := recordedRun(t, s, session.ID, 300)
	rows := recordingRows(t, s, run.ID)
	if _, err := s.CompactRun(context.Background(), *run); err != nil {
		t.Fatal(err)
	}
	a, b := rows[40].Seq, rows[200].Seq
	seqs := func(where string) []int64 {
		t.Helper()
		result, err := s.Query(context.Background(), "SELECT seq FROM terminal_events('"+string(run.ID)+"') "+where)
		if err != nil {
			t.Fatal(where, err)
		}
		var got []int64
		for _, row := range result.Rows {
			got = append(got, row[0].(int64))
		}
		return got
	}
	want := func(keep func(int64) bool) []int64 {
		var got []int64
		for _, row := range rows {
			if keep(row.Seq) {
				got = append(got, row.Seq)
			}
		}
		return got
	}
	for where, keep := range map[string]func(int64) bool{
		fmt.Sprintf("WHERE seq>%d AND seq<%d", a, b):     func(q int64) bool { return q > a && q < b },
		fmt.Sprintf("WHERE seq>=%d AND seq<=%d", a, b):   func(q int64) bool { return q >= a && q <= b },
		fmt.Sprintf("WHERE seq=%d", a):                   func(q int64) bool { return q == a },
		fmt.Sprintf("WHERE seq>%d.5 AND seq<%d.5", a, b): func(q int64) bool { return q > a && q <= b },
		fmt.Sprintf("WHERE seq>=%d.5", a):                func(q int64) bool { return q > a },
		"WHERE seq>'text'":                               func(int64) bool { return false },
		"WHERE seq<0":                                    func(int64) bool { return false },
		// SQLite orders a number before text and a BLOB. A bound of another type must
		// not hide events.
		"WHERE seq<'text'":  func(int64) bool { return true },
		"WHERE seq<='text'": func(int64) bool { return true },
		"WHERE seq<x'00'":   func(int64) bool { return true },
		"WHERE seq=NULL":    func(int64) bool { return false },
		fmt.Sprintf("WHERE seq<'text' AND seq>%d", a): func(q int64) bool { return q > a },
	} {
		if got := seqs(where + " ORDER BY seq"); !reflect.DeepEqual(got, want(keep)) {
			t.Fatalf("%s: %v", where, got)
		}
	}
	if got := seqs("ORDER BY seq DESC LIMIT 1"); len(got) != 1 || got[0] != rows[len(rows)-1].Seq {
		t.Fatal("wrong last event", got)
	}
	// The text of a later event is the same with a bound, because the function reads the
	// output before the bound.
	result, err := s.Query(context.Background(), fmt.Sprintf("SELECT text FROM terminal_events('%s') WHERE seq>%d AND kind='output' ORDER BY seq LIMIT 1", run.ID, b))
	if err != nil || len(result.Rows) != 1 {
		t.Fatal(result, err)
	}
	for _, row := range rows {
		if row.Seq > b && row.Kind == "output" {
			if result.Rows[0][0] != row.Text {
				t.Fatalf("wrong text with a bound: %q, want %q", result.Rows[0][0], row.Text)
			}
			break
		}
	}
	if _, err := s.Query(context.Background(), "SELECT seq FROM terminal_events"); err == nil {
		t.Fatal("terminal_events read without a run ID")
	}
	if got := seqs(""); len(got) != len(rows) {
		t.Fatal("wrong count without bounds", len(got), len(rows))
	}
	if result, err := s.Query(context.Background(), "SELECT count(*) FROM terminal_events('missing')"); err != nil || result.Rows[0][0] != int64(0) {
		t.Fatal("events for a missing run", result, err)
	}
}

// The first shrink of an earlier archive rewrites the file once and turns on
// incremental vacuum. Later compactions return their pages in steps.
func TestShrinkReturnsFreePages(t *testing.T) {
	t.Parallel()
	s := testStore(t)
	session := create(t, s)
	run := recordedRun(t, s, session.ID, 2000)
	if _, err := s.CompactRun(context.Background(), *run); err != nil {
		t.Fatal(err)
	}
	sizeOf := func() int64 {
		t.Helper()
		var pages, free int64
		if err := s.db.QueryRow("SELECT (SELECT page_count FROM pragma_page_count),(SELECT freelist_count FROM pragma_freelist_count)").Scan(&pages, &free); err != nil {
			t.Fatal(err)
		}
		return pages
	}
	before := sizeOf()
	// A canceled shrink, such as one at a signal during the server start, keeps the file.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if vacuumed, err := s.Shrink(canceled); err == nil || vacuumed || sizeOf() != before {
		t.Fatal("a canceled shrink changed the file", vacuumed, err)
	}
	vacuumed, err := s.Shrink(context.Background())
	if err != nil || !vacuumed {
		t.Fatal("the first shrink did not vacuum", err)
	}
	if after := sizeOf(); after >= before {
		t.Fatal("the file did not get smaller", before, after)
	}
	if info, err := os.Stat(s.Path + "-wal"); err == nil && info.Size() != 0 {
		t.Fatal("the shrink left the write-ahead log", info.Size())
	}
	next := recordedRun(t, s, session.ID, 2000)
	grown := sizeOf()
	if _, err := s.CompactRun(context.Background(), *next); err != nil {
		t.Fatal(err)
	}
	if err = s.FreePages(context.Background()); err != nil {
		t.Fatal(err)
	}
	var free int64
	if err = s.db.QueryRow("PRAGMA freelist_count").Scan(&free); err != nil || free != 0 || sizeOf() >= grown {
		t.Fatal("incremental vacuum kept free pages", free, err)
	}
	if vacuumed, err = s.Shrink(context.Background()); err != nil || vacuumed {
		t.Fatal("a later shrink rewrote the file", err)
	}
}

// Readers of a stored screen accept the plain JSON of earlier versions.
func TestPlainScreensStayReadable(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := recordedRun(t, s, session.ID, 10)
	screen := `{"format":1,"view":{"lines":["earlier"]}}`
	if _, err := s.Append(session.ID, run.ID, "terminal-screen", []byte(screen), ""); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Screen(session.ID, run.ID); err != nil || string(got) != screen {
		t.Fatal(string(got), err)
	}
	result, err := s.CompactRun(context.Background(), *run)
	if err != nil || result.Screens != 1 {
		t.Fatal(result, err)
	}
	if got, err := s.Screen(session.ID, run.ID); err != nil || string(got) != screen {
		t.Fatal(string(got), err)
	}
	if got, err := s.Screen(session.ID, "missing"); err != nil || got != nil {
		t.Fatal("a screen for a missing run", got, err)
	}
	if !strings.HasPrefix(screen, "{") {
		t.Fatal("fixture")
	}
}

// A pass leaves the runs of a live session, and a failed run does not stop the others.
func TestCompactEndedSkipsLiveSessionsAndContinues(t *testing.T) {
	s := testStore(t)
	first, second := create(t, s), create(t, s)
	recordedRun(t, s, first.ID, 30)
	ended := recordedRun(t, s, second.ID, 30)
	live := func(id SessionID) bool { return id == second.ID }
	if _, runs, err := s.CompactEnded(context.Background(), live); err != nil || runs != 1 {
		t.Fatal("wrong pass with a live session", runs, err)
	}
	if pending, err := s.RunsToCompact(); err != nil || len(pending) != 1 || pending[0].ID != ended.ID {
		t.Fatal("the run of the live session did not wait", pending, err)
	}
	// A block that is in the way makes the compaction of a run fail.
	next := recordedRun(t, s, first.ID, 30)
	rows := recordingRows(t, s, next.ID)
	if _, err := s.db.Exec("INSERT INTO terminal_blocks VALUES(?,?,?,0,0,x'',x'')", next.ID, rows[0].Seq, rows[0].Seq); err != nil {
		t.Fatal(err)
	}
	_, runs, err := s.CompactEnded(context.Background(), nil)
	if err == nil || runs != 1 {
		t.Fatal("wrong pass with a failed run", runs, err)
	}
	if pending, err := s.RunsToCompact(); err != nil || len(pending) != 1 || pending[0].ID != next.ID {
		t.Fatal("wrong runs wait", pending, err)
	}
	if got := len(recordingRows(t, s, next.ID)); got != len(rows) {
		t.Fatal("the failed run lost rows", got, len(rows))
	}
}

// A row with more data than a read connection holds fails only a read of its data.
func TestTerminalEventsWithALargeRow(t *testing.T) {
	s := testStore(t)
	session := create(t, s)
	run := recordedRun(t, s, session.ID, 30)
	large, err := s.Append(session.ID, run.ID, "input", bytes.Repeat([]byte("x"), valueLimit+1), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CompactRun(context.Background(), *run); err != nil {
		t.Fatal(err)
	}
	result, err := s.Query(context.Background(), "SELECT count(*), max(seq) FROM terminal_events('"+string(run.ID)+"')")
	if err != nil || result.Rows[0][0] != int64(len(recordingRows(t, s, run.ID))+int(mustCount(t, s, run.ID))) {
		t.Fatal(result, err)
	}
	if _, err = s.Query(context.Background(), fmt.Sprintf("SELECT data FROM terminal_events('%s') WHERE seq=%d", run.ID, large.Seq)); err == nil || !strings.Contains(err.Error(), "too big") {
		t.Fatal("read the data of a large row", err)
	}
	if result, err = s.Query(context.Background(), fmt.Sprintf("SELECT length(data) FROM terminal_events('%s') WHERE seq<%d", run.ID, large.Seq)); err != nil || len(result.Rows) == 0 {
		t.Fatal("the large row stopped the other events", result, err)
	}
}

// mustCount counts the events in the blocks of a run.
func mustCount(t *testing.T, s *Store, run RunID) int64 {
	t.Helper()
	var n int64
	if err := s.db.QueryRow("SELECT coalesce(sum(events),0) FROM terminal_blocks WHERE run_id=?", run).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Compaction can move the latest event of the archive into a block: here, output after
// the last status event of an ended run. A fork then still inherits that event, because
// its cutoff is the latest sequence of the rows and the blocks.
func TestForkCutoffCountsTheLatestEventInABlock(t *testing.T) {
	s := testStore(t)
	project, err := s.CreateProject("Project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source, err := s.CreateSession("Source", project.Workspace, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	run := recordedRun(t, s, source.ID, 20)
	late, err := s.Append(source.ID, run.ID, "output", []byte("late"), "late")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CompactRun(context.Background(), *run); err != nil {
		t.Fatal(err)
	}
	if got := sqlRows(t, s.db, "SELECT max(seq) FROM events"); got[0][0].(int64) >= late.Seq {
		t.Fatal("the latest event is still a row", got, late.Seq)
	}
	fork, err := s.CreateFork(source.ID, "Fork", source.Workspace, project.ID, Preparation{})
	if err != nil || fork.ForkCutoff != late.Seq {
		t.Fatalf("the fork has the cutoff %d, expected the latest event %d: %v", fork.ForkCutoff, late.Seq, err)
	}
}
