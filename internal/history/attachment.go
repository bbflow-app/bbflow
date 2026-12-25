package history

import (
	"context"
	"database/sql"
	"errors"
	"io"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
)

// AppendAttachment copies a completed upload into one event. Hold the connection
// only for the local copy so a slow network never blocks other history writes.
func (s *Store) AppendAttachment(sid SessionID, size int, metadata string, src io.Reader) (int64, error) {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	result, err := tx.Stmt(s.stmts.insertEvent).Exec(sid, "", EventAttachment, Now())
	if err != nil {
		return 0, err
	}
	seq, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err = tx.Stmt(s.stmts.insertSession).Exec(seq, sqlite3.ZeroBlob(size), metadata, false); err != nil {
		return 0, err
	}
	err = writeDataBlob(conn, "session_event_data", seq, int64(size), src)
	if err != nil {
		return 0, err
	}
	return seq, tx.Commit()
}

func writeDataBlob(conn *sql.Conn, table string, row, size int64, src io.Reader) error {
	return dataBlob(conn, table, row, true, func(blob *sqlite3.Blob) error {
		n, err := blob.ReadFrom(src)
		if err == nil && n != size {
			return io.ErrUnexpectedEOF
		}
		return err
	})
}

// CopyAttachment restores a private copy without loading the whole file into memory.
func (s *Store) CopyAttachment(sid SessionID, seq int64, dst io.Writer) error {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var id int64
	if err = conn.QueryRowContext(ctx, "SELECT seq FROM event_log WHERE session_id=? AND seq=? AND kind='attachment'", sid, seq).Scan(&id); err != nil {
		return err
	}
	return dataBlob(conn, "session_event_data", id, false, func(blob *sqlite3.Blob) error {
		_, err := blob.WriteTo(dst)
		return err
	})
}

func dataBlob(conn *sql.Conn, table string, seq int64, write bool, copyData func(*sqlite3.Blob) error) error {
	return conn.Raw(func(raw any) error {
		blob, err := raw.(driver.Conn).Raw().OpenBlob("main", table, "data", seq, write)
		if err != nil {
			return err
		}
		return errors.Join(copyData(blob), blob.Close())
	})
}
