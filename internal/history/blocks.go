package history

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
)

// A compacted terminal keeps its recording events in blocks of the terminal_blocks
// table, in place of one events row for each event. A block holds consecutive recording
// events of one run. Its meta value has the sequence, kind, time, quiet flag, and data
// length of each event, and its data value has their data bytes, one after another.
// Both values are compressed with zlib. The derived text of an output event is not
// stored: a reader derives it again from the bytes of the run.
//
// The server compacts a run after its terminal ends. An event stays a row when a block
// cannot give it back exactly, so a run can have rows between its blocks. Each reader
// merges the rows and the blocks of a run in sequence order. Thus each block can move in
// its own transaction, and a stopped compaction leaves a consistent run.

// BlockFormat is the format of the blocks of a compacted run, in runs.blocks.
const BlockFormat = 1

const (
	blockBytes      = 256 << 10 // The data bytes that complete a block.
	blockEvents     = 4096      // The events that complete a block.
	blockEventBytes = 64 << 10  // An event with more data bytes stays a row.
)

// The recording kinds that blocks hold, in the order of their codes in meta. The start,
// run, and notice events of a run stay rows. The terminal list, search, and the recency
// fill read the start event from its row.
var blockKinds = [...]EventKind{EventOutput, EventInput, EventResize, EventTerminalResponse}

// kindSet is a set of event kinds, for a filter of rows and of block events.
type kindSet []EventKind

var (
	recordingKinds = kindSet(blockKinds[:])
	displayKinds   = kindSet{EventStart, EventResize, EventOutput}
)

func (k kindSet) has(kind EventKind) bool { return slices.Contains(k, kind) }

// sql returns the set as an SQL list, for IN. The kinds are constants.
func (k kindSet) sql() string {
	kinds := make([]string, len(k))
	for i, kind := range k {
		kinds[i] = string(kind)
	}
	return "('" + strings.Join(kinds, "','") + "')"
}

// recorded is one recording event of a run, from a row or from a block. Text is the
// stored text of a row. It is empty for an event of a block.
type recorded struct {
	Seq     int64
	Kind    EventKind
	Created string
	Quiet   bool
	Data    []byte
	Text    string
	inBlock bool
	// tooLarge marks a row whose data a read connection cannot hold. See connSource.
	tooLarge bool
}

func (e recorded) event(session SessionID, run RunID) Event {
	return Event{Seq: e.Seq, SessionID: session, RunID: run, Kind: e.Kind, Data: e.Data, Text: e.Text, Created: e.Created}
}

// storedBlock is one row of terminal_blocks.
type storedBlock struct {
	first, last int64
	events      int
	bytes       int64
	meta, data  []byte
}

// eventTime returns the time of an event as Unix nanoseconds. ok is false when the time
// does not come back as the same text, so that a block cannot hold the event.
func eventTime(created string) (nanos int64, ok bool) {
	t, err := time.Parse(time.RFC3339Nano, created)
	if err != nil || t.Year() < 1678 || t.Year() > 2261 {
		return 0, false
	}
	nanos = t.UnixNano()
	return nanos, time.Unix(0, nanos).UTC().Format(time.RFC3339Nano) == created
}

func kindCode(kind EventKind) (byte, bool) {
	for i, k := range blockKinds {
		if k == kind {
			return byte(i), true
		}
	}
	return 0, false
}

func compress(data []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	w.Write(data)
	w.Close()
	return buf.Bytes()
}

// decompress reads at most limit bytes. A longer value is an error, so that a damaged
// value cannot fill the memory.
func decompress(data []byte, limit int64) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(out)) > limit {
		err = errors.New("the value is larger than its limit")
	}
	if err == nil {
		err = r.Close()
	}
	return out, err
}

// encodeBlock returns the block of events. Each event must fit a block. See fits.
func encodeBlock(events []recorded) storedBlock {
	b := storedBlock{first: events[0].Seq, last: events[len(events)-1].Seq, events: len(events)}
	var meta, data []byte
	meta = binary.AppendUvarint(meta, uint64(len(events)))
	previous, before := b.first, int64(0)
	for _, e := range events {
		code, _ := kindCode(e.Kind)
		if e.Quiet {
			code |= 4
		}
		nanos, _ := eventTime(e.Created)
		meta = append(meta, code)
		meta = binary.AppendUvarint(meta, uint64(e.Seq-previous))
		meta = binary.AppendVarint(meta, nanos-before)
		meta = binary.AppendUvarint(meta, uint64(len(e.Data)))
		previous, before = e.Seq, nanos
		data = append(data, e.Data...)
	}
	b.bytes = int64(len(data))
	b.meta, b.data = compress(meta), compress(data)
	return b
}

// fits tells if a block can give back the event exactly.
func fits(e recorded) bool {
	_, kind := kindCode(e.Kind)
	_, created := eventTime(e.Created)
	return kind && created && len(e.Data) <= blockEventBytes
}

// decodeMeta returns the events of a block without their data. Data holds the length
// of each event.
func decodeMeta(b storedBlock) ([]recorded, error) {
	// Compaction writes 1 to blockEvents events to a block. Check the count before it
	// sets the limits, so that a damaged count cannot fill the memory.
	if b.events < 1 || b.events > blockEvents {
		return nil, fmt.Errorf("block %d: wrong event count", b.first)
	}
	meta, err := decompress(b.meta, int64(b.events)*31+10)
	if err != nil {
		return nil, fmt.Errorf("block %d: %w", b.first, err)
	}
	count, n := binary.Uvarint(meta)
	if n <= 0 || count != uint64(b.events) {
		return nil, fmt.Errorf("block %d: wrong event count", b.first)
	}
	meta = meta[n:]
	events := make([]recorded, count)
	seq, nanos := b.first, int64(0)
	var total int64
	for i := range events {
		if len(meta) == 0 || meta[0]&3 >= byte(len(blockKinds)) || meta[0] > 7 {
			return nil, fmt.Errorf("block %d: wrong event kind", b.first)
		}
		code := meta[0]
		meta = meta[1:]
		delta, n1 := binary.Uvarint(meta)
		// The first event is at first_seq. Each later event comes after the event before it.
		if n1 <= 0 || (i == 0) != (delta == 0) || delta > uint64(math.MaxInt64-seq) {
			return nil, fmt.Errorf("block %d: wrong sequence", b.first)
		}
		step, n2 := binary.Varint(meta[n1:])
		if n2 <= 0 {
			return nil, fmt.Errorf("block %d: wrong time", b.first)
		}
		size, n3 := binary.Uvarint(meta[n1+n2:])
		if n3 <= 0 || size > blockEventBytes {
			return nil, fmt.Errorf("block %d: wrong data length", b.first)
		}
		meta = meta[n1+n2+n3:]
		seq, nanos = seq+int64(delta), nanos+step
		total += int64(size)
		events[i] = recorded{Seq: seq, Kind: blockKinds[code&3], Quiet: code&4 != 0,
			Created: time.Unix(0, nanos).UTC().Format(time.RFC3339Nano), Data: make([]byte, size), inBlock: true}
	}
	if len(meta) != 0 || total != b.bytes || seq != b.last {
		return nil, fmt.Errorf("block %d: wrong events", b.first)
	}
	return events, nil
}

// decodeBlock returns the events of a block with their data.
func decodeBlock(b storedBlock) ([]recorded, error) {
	events, err := decodeMeta(b)
	if err != nil {
		return nil, err
	}
	data, err := decompress(b.data, b.bytes)
	if err != nil {
		return nil, fmt.Errorf("block %d: %w", b.first, err)
	}
	if int64(len(data)) != b.bytes {
		return nil, fmt.Errorf("block %d: wrong data length", b.first)
	}
	for i := range events {
		n := copy(events[i].Data, data)
		data = data[n:]
	}
	return events, nil
}

// recordingSource reads the rows and the blocks of one run.
type recordingSource interface {
	// rows returns at most 64 rows of the kinds, after after and through through, in
	// sequence order.
	rows(kinds kindSet, after, through int64) ([]recorded, error)
	// block returns the first block that has an event after after and through through.
	block(after, through int64) (*storedBlock, error)
}

// recordingPage returns the next events of the kinds of a run, after after and through
// through, in sequence order. It merges the rows and the blocks of the run. A page holds
// at most 64 rows or the events of one block. No events means the end.
func recordingPage(src recordingSource, kinds kindSet, after, through int64) ([]recorded, error) {
	for {
		rows, err := src.rows(kinds, after, through)
		if err != nil {
			return nil, err
		}
		block, err := src.block(after, through)
		if err != nil || block == nil {
			return rows, err
		}
		events, err := decodeBlock(*block)
		if err != nil {
			return nil, err
		}
		var page []recorded
		for _, e := range events {
			if e.Seq > after && e.Seq <= through && kinds.has(e.Kind) {
				page = append(page, e)
			}
		}
		if len(page) == 0 {
			// This block has no more events of the kinds. The rows before its end come
			// first. Without such rows, the next page starts after the block.
			var before []recorded
			for _, row := range rows {
				if row.Seq < block.last {
					before = append(before, row)
				}
			}
			if len(before) > 0 {
				return before, nil
			}
			after = block.last
			continue
		}
		if len(rows) > 0 && rows[0].Seq < page[0].Seq {
			var before []recorded
			for _, row := range rows {
				if row.Seq < page[0].Seq {
					before = append(before, row)
				}
			}
			return before, nil
		}
		if len(rows) > 0 {
			for i, e := range page {
				if e.Seq > rows[0].Seq {
					return page[:i], nil
				}
			}
		}
		return page, nil
	}
}

// sqlSource reads one run of the store connection.
type sqlSource struct {
	db interface {
		Query(string, ...any) (*sql.Rows, error)
	}
	session SessionID
	run     RunID
}

func (s sqlSource) rows(kinds kindSet, after, through int64) ([]recorded, error) {
	rows, err := s.db.Query(`SELECT seq,kind,created,coalesce(t.quiet,d.quiet),coalesce(t.data,d.data),coalesce(t.text,d.text)
        FROM event_log INDEXED BY events_run LEFT JOIN terminal_io t USING(seq) LEFT JOIN session_event_data d USING(seq)
        WHERE session_id=? AND run_id=? AND seq>? AND seq<=? AND kind IN `+kinds.sql()+` ORDER BY seq LIMIT 64`,
		s.session, s.run, after, through)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []recorded
	for rows.Next() {
		var e recorded
		if err = rows.Scan(&e.Seq, &e.Kind, &e.Created, &e.Quiet, &e.Data, &e.Text); err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	return result, rows.Err()
}

func (s sqlSource) block(after, through int64) (*storedBlock, error) {
	rows, err := s.db.Query(`SELECT first_seq,last_seq,events,bytes,meta,data FROM terminal_blocks
        WHERE run_id=? AND last_seq>? AND first_seq<=?
        AND EXISTS (SELECT 1 FROM runs WHERE id=run_id AND session_id=?) ORDER BY first_seq LIMIT 1`,
		s.run, after, through, s.session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var b storedBlock
	if err = rows.Scan(&b.first, &b.last, &b.events, &b.bytes, &b.meta, &b.data); err != nil {
		return nil, err
	}
	return &b, rows.Err()
}

// CompactResult counts the work of one compaction.
type CompactResult struct {
	Events  int64 // The events that moved into blocks.
	Blocks  int64
	Bytes   int64 // Their data bytes.
	Stored  int64 // The compressed bytes of the new blocks.
	Screens int64 // The saved screens that got compressed.
}

func (r *CompactResult) add(other CompactResult) {
	r.Events += other.Events
	r.Blocks += other.Blocks
	r.Bytes += other.Bytes
	r.Stored += other.Stored
	r.Screens += other.Screens
}

// RunsToCompact returns the ended runs that are not compacted, oldest first.
func (s *Store) RunsToCompact() ([]Run, error) {
	rows, err := s.db.Query("SELECT "+runColumns+" FROM runs WHERE blocks<>? AND NOT EXISTS(SELECT 1 FROM chat_turns WHERE run_id=runs.id AND protocol IN ('print','acp')) AND status NOT IN ('starting','running') ORDER BY rowid", BlockFormat)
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

// CompactRun moves the recording events of an ended run into blocks. Each block moves in
// its own transaction. The transaction reads the stored block again and compares its
// events with the rows before it removes them. A canceled context stops between blocks;
// the next call continues. The last transaction compresses the saved screens of the run
// and sets runs.blocks.
//
// An event that a block cannot give back exactly stays a row. See fits.
func (s *Store) CompactRun(ctx context.Context, run Run) (result CompactResult, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("compact terminal %s: %w", run.ID, err)
		}
	}()
	var after int64
	for {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		var done bool
		var moved CompactResult
		if moved, after, done, err = s.compactBlock(run, after); err != nil {
			return result, err
		}
		result.add(moved)
		if done {
			break
		}
	}
	screens, err := s.finishCompaction(run)
	result.Screens = screens
	return result, err
}

// compactBlock moves the next block of a run, from the rows after after. It returns the
// last examined sequence, and done when no rows remain.
func (s *Store) compactBlock(run Run, after int64) (result CompactResult, next int64, done bool, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return result, after, false, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT seq,session_id,kind,created,quiet,data FROM event_log JOIN terminal_io USING(seq)
        WHERE run_id=? AND seq>? AND kind IN `+recordingKinds.sql()+` ORDER BY seq LIMIT ?`, run.ID, after, blockEvents)
	if err != nil {
		return result, after, false, err
	}
	var events []recorded
	var size int
	next, done = after, true
	for rows.Next() {
		var e recorded
		var session SessionID
		if err = rows.Scan(&e.Seq, &session, &e.Kind, &e.Created, &e.Quiet, &e.Data); err != nil {
			rows.Close()
			return result, after, false, err
		}
		done = false
		next = e.Seq
		if session == run.SessionID && fits(e) {
			events = append(events, e)
			size += len(e.Data)
		}
		if size >= blockBytes {
			break
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return result, after, false, err
	}
	if len(events) == 0 {
		return result, next, done, nil
	}
	block := encodeBlock(events)
	if _, err = tx.Exec("INSERT INTO terminal_blocks(run_id,first_seq,last_seq,events,bytes,meta,data) VALUES(?,?,?,?,?,?,?)",
		run.ID, block.first, block.last, block.events, block.bytes, block.meta, block.data); err != nil {
		return result, after, false, err
	}
	// Compare the stored block with the rows before the rows go.
	var stored storedBlock
	if err = tx.QueryRow("SELECT first_seq,last_seq,events,bytes,meta,data FROM terminal_blocks WHERE run_id=? AND first_seq=?", run.ID, block.first).
		Scan(&stored.first, &stored.last, &stored.events, &stored.bytes, &stored.meta, &stored.data); err != nil {
		return result, after, false, err
	}
	back, err := decodeBlock(stored)
	if err != nil {
		return result, after, false, err
	}
	seqs := make([]int64, len(events))
	for i, e := range events {
		b := back[i]
		if b.Seq != e.Seq || b.Kind != e.Kind || b.Created != e.Created || b.Quiet != e.Quiet || !bytes.Equal(b.Data, e.Data) {
			return result, after, false, fmt.Errorf("the block does not give back event %d", e.Seq)
		}
		seqs[i] = e.Seq
	}
	list, _ := json.Marshal(seqs)
	removed, err := tx.Exec("DELETE FROM event_log WHERE run_id=? AND seq IN (SELECT value FROM json_each(?))", run.ID, string(list))
	if err != nil {
		return result, after, false, err
	}
	if n, err := removed.RowsAffected(); err != nil || n != int64(len(events)) {
		return result, after, false, errors.Join(err, fmt.Errorf("removed %d rows for a block of %d events", n, len(events)))
	}
	if err = tx.Commit(); err != nil {
		return result, after, false, err
	}
	result = CompactResult{Events: int64(len(events)), Blocks: 1, Bytes: block.bytes, Stored: int64(len(block.meta) + len(block.data))}
	return result, next, false, nil
}

// finishCompaction compresses the saved screens of a run that an earlier version stored
// as plain JSON, and marks the run as compacted.
func (s *Store) finishCompaction(run Run) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT seq,data FROM event_log JOIN terminal_io USING(seq) WHERE run_id=? AND session_id=? AND kind='terminal-screen'", run.ID, run.SessionID)
	if err != nil {
		return 0, err
	}
	type screen struct {
		seq  int64
		data []byte
	}
	var plain []screen
	for rows.Next() {
		var item screen
		if err = rows.Scan(&item.seq, &item.data); err != nil {
			rows.Close()
			return 0, err
		}
		if plainScreen(item.data) {
			plain = append(plain, item)
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}
	for _, item := range plain {
		packed := compress(item.data)
		if back, err := decompress(packed, int64(len(item.data))); err != nil || !bytes.Equal(back, item.data) {
			return 0, errors.Join(err, fmt.Errorf("the compressed screen %d does not give back its data", item.seq))
		}
		if _, err = tx.Exec("UPDATE terminal_io SET data=? WHERE seq=?", packed, item.seq); err != nil {
			return 0, err
		}
	}
	if _, err = tx.Exec("UPDATE runs SET blocks=? WHERE id=?", BlockFormat, run.ID); err != nil {
		return 0, err
	}
	return int64(len(plain)), tx.Commit()
}

// CompactEnded compacts each ended run that is not compacted, oldest first. A run that
// fails keeps its rows, and the next runs continue. A canceled context ends the work.
// live tells that the server still has a terminal of a session. The runs of such a
// session wait: the runtime saves the ended status of a run before the server sets its
// last quiet flags and saves its screen. A nil live has no live sessions.
func (s *Store) CompactEnded(ctx context.Context, live func(session SessionID) bool) (result CompactResult, runs int, err error) {
	pending, err := s.RunsToCompact()
	if err != nil {
		return result, 0, err
	}
	var failed error
	for _, run := range pending {
		if err = ctx.Err(); err != nil {
			return result, runs, errors.Join(failed, err)
		}
		if live != nil && live(run.SessionID) {
			continue
		}
		moved, err := s.CompactRun(ctx, run)
		result.add(moved)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		runs++
	}
	return result, runs, errors.Join(failed, ctx.Err())
}

// A saved screen is JSON. Format 26 and later store it compressed with zlib. An earlier
// screen starts with the brace of its JSON object, which zlib data never does.
func plainScreen(data []byte) bool { return len(data) > 0 && data[0] == '{' }

// screenLimit bounds a decompressed screen. A screen has at most 50,000 history rows of
// 512 cells with styles.
const screenLimit = 256 << 20

// SaveScreen records the final screen of a run. view is its JSON.
func (s *Store) SaveScreen(session SessionID, run RunID, view []byte) error {
	_, err := s.Append(session, run, EventTerminalScreen, compress(view), "")
	return err
}

// Screen returns the JSON of the latest saved screen of a run, or nil without one.
func (s *Store) Screen(session SessionID, run RunID) ([]byte, error) {
	data, err := s.lastRunEventData(session, run, EventTerminalScreen)
	if err != nil || len(data) == 0 || plainScreen(data) {
		return data, err
	}
	return decompress(data, screenLimit)
}

// Shrink returns the free pages of the database file to the system. A database without
// incremental auto-vacuum gets it through one VACUUM, which rewrites the file and needs
// free disk space of about its size. Run it only while no terminal records. Later calls
// free the pages with incremental vacuum. Shrink then truncates the write-ahead log.
func (s *Store) Shrink(ctx context.Context) (vacuumed bool, err error) {
	var mode int
	if err = s.db.QueryRowContext(ctx, "PRAGMA auto_vacuum").Scan(&mode); err != nil {
		return false, err
	}
	if mode != 2 {
		if _, err = s.db.ExecContext(ctx, "PRAGMA auto_vacuum=INCREMENTAL"); err != nil {
			return false, err
		}
		// A canceled context interrupts the VACUUM. SQLite then keeps the file as it was.
		if _, err = s.db.ExecContext(ctx, "VACUUM"); err != nil {
			return false, fmt.Errorf("vacuum the archive: %w", err)
		}
		vacuumed = true
	} else if err = s.FreePages(ctx); err != nil {
		return false, err
	}
	_, err = s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return vacuumed, err
}

// freeStep is the number of pages that one incremental step frees, 8 MiB with 4 KiB
// pages. Each step is a short write transaction, so terminals can record between steps.
const freeStep = 2048

// FreePages returns the free pages of a database with incremental auto-vacuum to the
// system, in short steps. It does nothing for another database.
func (s *Store) FreePages(ctx context.Context) error {
	var mode int
	if err := s.db.QueryRow("PRAGMA auto_vacuum").Scan(&mode); err != nil || mode != 2 {
		return err
	}
	// A step that frees no page ends the work.
	last := int64(-1)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var free int64
		if err := s.db.QueryRow("PRAGMA freelist_count").Scan(&free); err != nil || free == 0 || free == last {
			return err
		}
		last = free
		if _, err := s.db.Exec(fmt.Sprintf("PRAGMA incremental_vacuum(%d)", freeStep)); err != nil {
			return err
		}
	}
}
