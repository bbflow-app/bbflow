package history

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestAttachmentCopyAndRollback(t *testing.T) {
	s := testStore(t)
	owner, other := create(t, s), create(t, s)
	data := []byte{1, 0, 255}
	if _, err := s.AppendAttachment(owner.ID, len(data)+1, "fixture", bytes.NewReader(data)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("short copy", err)
	}
	if n := sqlRows(t, s.db, "SELECT count(*) FROM events WHERE kind='attachment'")[0][0]; n != int64(0) {
		t.Fatal("partial attachment", n)
	}
	seq, err := s.AppendAttachment(owner.ID, len(data), "fixture", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var dst bytes.Buffer
	if err := s.CopyAttachment(other.ID, seq, &dst); err == nil || dst.Len() != 0 {
		t.Fatal("copied another session's attachment")
	}
	if err := s.CopyAttachment(owner.ID, seq, &dst); err != nil || !bytes.Equal(dst.Bytes(), data) {
		t.Fatal("copy", err, dst.Bytes())
	}
}

func TestUpgradeManyLargeAttachments(t *testing.T) {
	t.Parallel()
	for _, version := range []int{37, 45} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			path, db := oldDatabase(t, version)
			// Use the WAL mode of a live archive to reproduce the allocation failure.
			execSQL(t, db, "PRAGMA journal_mode=WAL")
			const size = 32 << 20
			data := make([]byte, size)
			for i := range 10 {
				data[0], data[size-1] = byte(i+1), byte(i+11)
				if version == 37 {
					if _, err := db.Exec("INSERT INTO events(seq,session_id,run_id,kind,data,created) VALUES(?,'saved','','attachment',?,'2026-12-01')", 1000+i, data); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if _, err := db.Exec("INSERT INTO event_log(seq,session_id,run_id,kind,created) VALUES(?,'saved','','attachment','2026-12-01')", 1000+i); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec("INSERT INTO session_event_data(seq,data,text) VALUES(?,?,'fixture')", 1000+i, data); err != nil {
					t.Fatal(err)
				}
			}
			db.Close()
			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var dst bytes.Buffer
			for i := range 10 {
				data[0], data[size-1] = byte(i+1), byte(i+11)
				dst.Reset()
				if err := s.CopyAttachment("saved", int64(1000+i), &dst); err != nil || !bytes.Equal(dst.Bytes(), data) {
					t.Fatalf("attachment %d changed during upgrade: %v", i, err)
				}
			}
		})
	}
}
