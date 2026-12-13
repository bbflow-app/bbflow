package history

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Concurrent terminals share transactions of the writer. Each event gets its own
// sequence, the order of each terminal stays, and each committed event is readable.
func TestConcurrentAppendsKeepOrderAndEvents(t *testing.T) {
	s := testStore(t)
	sid := create(t, s).ID
	const terminals, events = 8, 200
	seqs := make([][]int64, terminals)
	var wg sync.WaitGroup
	for terminal := range terminals {
		wg.Go(func() {
			for i := range events {
				e, err := s.Append(sid, RunID(fmt.Sprint("run", terminal)), EventOutput, []byte(fmt.Sprint(i)), "")
				if err != nil {
					t.Error(err)
					return
				}
				seqs[terminal] = append(seqs[terminal], e.Seq)
			}
		})
	}
	wg.Wait()
	seen := map[int64]bool{}
	for terminal, list := range seqs {
		if len(list) != events {
			t.Fatal("missing events", terminal, len(list))
		}
		for i, seq := range list {
			if seen[seq] || (i > 0 && seq <= list[i-1]) {
				t.Fatal("repeated or unordered sequence", terminal, i, seq)
			}
			seen[seq] = true
			var run, data string
			if err := s.db.QueryRow("SELECT run_id, data FROM events WHERE seq=?", seq).Scan(&run, &data); err != nil || run != fmt.Sprint("run", terminal) || data != fmt.Sprint(i) {
				t.Fatal("wrong committed event", seq, run, data, err)
			}
		}
	}
}

// A failed write undoes only its own changes. The other writes of its transaction commit.
func TestFailedWriteKeepsOtherWritesOfTheBatch(t *testing.T) {
	s := testStore(t)
	sid := create(t, s).ID
	failure := errors.New("synthetic failure")
	batch := make([]writeRequest, 6)
	for i := range batch {
		batch[i] = writeRequest{done: make(chan error, 1), write: func(tx *sql.Tx) error {
			if err := s.insertEvent(tx, &Event{SessionID: sid, RunID: "run", Kind: EventOutput, Data: fmt.Appendf(nil, "write %d", i), Created: Now()}, false); err != nil {
				return err
			}
			if i%2 == 1 {
				return failure
			}
			return nil
		}}
	}
	s.commitBatch(batch)
	for i, request := range batch {
		err := <-request.done
		var count int
		if scanErr := s.db.QueryRow("SELECT count(*) FROM events WHERE data=?", fmt.Appendf(nil, "write %d", i)).Scan(&count); scanErr != nil {
			t.Fatal(scanErr)
		}
		if i%2 == 1 && (!errors.Is(err, failure) || count != 0) {
			t.Fatal("kept a failed write", i, err, count)
		}
		if i%2 == 0 && (err != nil || count != 1) {
			t.Fatal("lost a write", i, err, count)
		}
	}
}

// A panic in a write fails only that write. The writer keeps its transaction state
// and commits later writes.
func TestPanicInWriteFailsOnlyThatWrite(t *testing.T) {
	writer := log.Writer()
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(writer) })
	s := testStore(t)
	sid := create(t, s).ID
	err := s.write(func(tx *sql.Tx) error {
		if err := s.insertEvent(tx, &Event{SessionID: sid, RunID: "run", Kind: EventOutput, Data: []byte("panic"), Created: Now()}, false); err != nil {
			return err
		}
		var rows []int
		_ = rows[3]
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Fatal("panic did not fail the write", err)
	}
	if _, err = s.Append(sid, "run", EventOutput, []byte("after"), ""); err != nil {
		t.Fatal("writer stopped after a panic", err)
	}
	var panicked, after int
	if err = s.db.QueryRow("SELECT count(*) FILTER (WHERE data=?), count(*) FILTER (WHERE data=?) FROM events", []byte("panic"), []byte("after")).Scan(&panicked, &after); err != nil || panicked != 0 || after != 1 {
		t.Fatal("wrong events after a panic", panicked, after, err)
	}
}

func TestWriteAfterCloseFails(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	sid := create(t, s).ID
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Append(sid, "run", EventOutput, []byte("late"), ""); !errors.Is(err, errStoreClosed) {
		t.Fatal("wrote after close", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal("second close", err)
	}
}
