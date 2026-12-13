package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
)

// FillRecency finds the unknown recency of each run with blocks, newest first. Such a run
// was compacted before format 31, so its input events are in its blocks. A run that ends
// later keeps the recency that its events gave. A canceled context stops between blocks
// and saves nothing for the current run; the next call continues. A failed run does not
// stop the others.
func (s *Store) FillRecency(ctx context.Context) error {
	rows, err := s.db.Query("SELECT " + runColumns + ` FROM runs WHERE recency_seq=0
        AND EXISTS (SELECT 1 FROM terminal_blocks WHERE run_id=runs.id) ORDER BY rowid DESC`)
	if err != nil {
		return err
	}
	var runs []Run
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			rows.Close()
			return err
		}
		runs = append(runs, run)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	var failures error
	for _, run := range runs {
		if err = s.fillRunRecency(ctx, run); ctx.Err() != nil {
			return ctx.Err()
		} else if err != nil {
			failures = errors.Join(failures, fmt.Errorf("terminal %s: %w", run.ID, err))
		}
	}
	return failures
}

// fillRunRecency saves the latest recency event of an ended run. It reads the rows first,
// then the meta of the blocks, newest first, one block for each query. A compaction can
// move rows into a new block during the read, but the rows read already hold its events.
// The first block with a recency event holds the latest one, because blocks do not
// overlap.
func (s *Store) fillRunRecency(ctx context.Context, run Run) error {
	var seq int64
	var created string
	err := s.db.QueryRow(`SELECT seq,created FROM event_log LEFT JOIN terminal_io USING(seq) WHERE run_id=? AND session_id=?
        AND (kind=? OR (kind=? AND quiet=0)) ORDER BY seq DESC LIMIT 1`,
		run.ID, run.SessionID, EventStart, EventInput).Scan(&seq, &created)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for before := int64(math.MaxInt64); ; {
		if err = ctx.Err(); err != nil {
			return err
		}
		var b storedBlock
		err = s.db.QueryRow(`SELECT first_seq,last_seq,events,bytes,meta FROM terminal_blocks
            WHERE run_id=? AND first_seq<? AND last_seq>? ORDER BY first_seq DESC LIMIT 1`, run.ID, before, seq).
			Scan(&b.first, &b.last, &b.events, &b.bytes, &b.meta)
		if errors.Is(err, sql.ErrNoRows) {
			break
		} else if err != nil {
			return err
		}
		events, err := decodeMeta(b)
		if err != nil {
			return err
		}
		found := false
		for _, e := range events {
			if recencyEvent(e.Kind, e.Quiet) && e.Seq > seq {
				seq, created, found = e.Seq, e.Created, true
			}
		}
		if found {
			break
		}
		before = b.first
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if seq == 0 {
		return nil
	}
	_, err = s.db.Exec("UPDATE runs SET recency=?,recency_seq=? WHERE id=? AND recency_seq=0", created, seq, run.ID)
	return err
}
