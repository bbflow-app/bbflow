package history

import (
	"database/sql"
	"errors"
	"fmt"

	"bbflow/internal/guard"
)

// The writer commits the writes of live terminals: events, recency, quiet flags, and row
// log updates. The writes that wait during a commit share the next transaction. In a
// shared transaction, each write runs in its own savepoint, so its error does not undo
// the other writes. A caller gets its result only after the commit. A failed commit
// fails each write of the transaction.

const maxBatch = 256

var errStoreClosed = errors.New("history store is closed")

type writeRequest struct {
	write func(*sql.Tx) error
	done  chan error
}

type statements struct {
	insertEvent, insertTerminal, insertChat, insertSession, setRecency, markQuiet, insertRow *sql.Stmt
}

func prepareStatements(db *sql.DB) (statements, error) {
	var s statements
	var err error
	for _, prepare := range []struct {
		stmt **sql.Stmt
		sql  string
	}{
		{&s.insertEvent, "INSERT INTO event_log(session_id,run_id,kind,created) SELECT ?1,?2,?3,?4 WHERE ?2='' OR NOT EXISTS(SELECT 1 FROM runs WHERE id=?2 AND session_id<>?1)"},
		{&s.insertTerminal, "INSERT INTO terminal_io(seq,data,text,quiet) VALUES(?,?,?,?)"},
		{&s.insertChat, "INSERT INTO chat_io(seq,data,text,quiet) VALUES(?,?,?,?)"},
		{&s.insertSession, "INSERT INTO session_event_data(seq,data,text,quiet) VALUES(?,?,?,?)"},
		{&s.setRecency, "UPDATE runs SET recency=?,recency_seq=? WHERE id=? AND session_id=?"},
		{&s.markQuiet, "UPDATE terminal_io SET quiet=1 WHERE seq=?"},
		{&s.insertRow, "INSERT INTO search_rows(run_id,row,wrapped,text,seq) VALUES(?,?,?,?,?)"},
	} {
		if *prepare.stmt, err = db.Prepare(prepare.sql); err != nil {
			s.close()
			return s, fmt.Errorf("prepare history statement: %w", err)
		}
	}
	return s, nil
}

func (s statements) close() {
	for _, stmt := range []*sql.Stmt{s.insertEvent, s.insertTerminal, s.insertChat, s.insertSession, s.setRecency, s.markQuiet, s.insertRow} {
		if stmt != nil {
			stmt.Close()
		}
	}
}

// write runs fn in a transaction of the writer and returns its error after the commit.
func (s *Store) write(fn func(*sql.Tx) error) error {
	request := writeRequest{write: fn, done: make(chan error, 1)}
	select {
	case s.writes <- request:
	case <-s.closing:
		return errStoreClosed
	}
	return <-request.done
}

func (s *Store) runWriter() {
	defer close(s.writerDone)
	for {
		var batch []writeRequest
		select {
		case request := <-s.writes:
			batch = append(batch, request)
		case <-s.closing:
			return
		}
	collect:
		for len(batch) < maxBatch {
			select {
			case request := <-s.writes:
				batch = append(batch, request)
			default:
				break collect
			}
		}
		if err := guard.Run("the history writer", func() { s.commitBatch(batch) }); err != nil {
			for _, request := range batch {
				select {
				case request.done <- err:
				default:
				}
			}
		}
	}
}

// commitBatch sends one result to each request of the batch.
func (s *Store) commitBatch(batch []writeRequest) {
	results := make([]error, len(batch))
	finish := func(err error) {
		for i, request := range batch {
			if err != nil {
				request.done <- err
			} else {
				request.done <- results[i]
			}
		}
	}
	write := func(request writeRequest, tx *sql.Tx) (err error) {
		if panicErr := guard.Run("a history write", func() { err = request.write(tx) }); panicErr != nil {
			return panicErr
		}
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		finish(err)
		return
	}
	defer tx.Rollback()
	if len(batch) == 1 {
		if results[0] = write(batch[0], tx); results[0] != nil {
			finish(nil)
			return
		}
		finish(tx.Commit())
		return
	}
	for i, request := range batch {
		if _, err = tx.Exec("SAVEPOINT write"); err != nil {
			finish(err)
			return
		}
		if results[i] = write(request, tx); results[i] != nil {
			// SQLite can roll back the whole transaction after some errors, such as a full
			// disk. Then the savepoint is gone, and no later write may run outside the
			// transaction.
			if _, err = tx.Exec("ROLLBACK TO write"); err != nil {
				finish(errors.Join(results[i], err))
				return
			}
		}
		if _, err = tx.Exec("RELEASE write"); err != nil {
			finish(err)
			return
		}
	}
	finish(tx.Commit())
}
