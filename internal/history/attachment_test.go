package history

import (
	"bytes"
	"errors"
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
