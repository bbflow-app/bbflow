package history

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"
)

const (
	MaxArtifactFileBytes = 64 << 20
	MaxArtifactBytes     = 256 << 20
	MaxArtifactFiles     = 1000
)

type ArtifactFile struct {
	Path string
	Size uint32
}

func ValidArtifactPath(name string) bool {
	return len(name) <= 1024 && fs.ValidPath(name) && !strings.HasPrefix(name, ".") &&
		!strings.Contains(name, "/.") && !strings.Contains(name, "\\") && strings.IndexFunc(name, unicode.IsControl) < 0
}

func ArtifactSize(files []ArtifactFile) (uint32, error) {
	if len(files) > MaxArtifactFiles {
		return 0, errors.New("an artifact cannot exceed 1,000 files")
	}
	seen := make(map[string]bool)
	var size uint32
	for _, f := range files {
		if !ValidArtifactPath(f.Path) || seen[f.Path] {
			return 0, fmt.Errorf("invalid or duplicate artifact path %q", f.Path)
		}
		if f.Size > MaxArtifactFileBytes {
			return 0, fmt.Errorf("artifact file %q exceeds 64 MiB", f.Path)
		}
		if f.Size > MaxArtifactBytes-size {
			return 0, errors.New("an artifact cannot exceed 256 MiB")
		}
		seen[f.Path] = true
		size += f.Size
	}
	if !seen["index.html"] {
		return 0, errors.New("an artifact needs index.html in the root folder")
	}
	return size, nil
}

func checkArtifactHTML(src io.Reader) error {
	r := bufio.NewReader(src)
	content := false
	for {
		c, n, err := r.ReadRune()
		if err == io.EOF && content {
			return nil
		}
		if err != nil || c == 0 || c == utf8.RuneError && n == 1 {
			return errors.New("an artifact needs nonempty UTF-8 HTML without null bytes")
		}
		content = content || !unicode.IsSpace(c)
	}
}

// SaveArtifact replaces a complete site in one transaction. The upload has
// finished before we take the archive connection.
func (s *Store) SaveArtifact(ctx context.Context, session SessionID, id ArtifactID, files []ArtifactFile, src io.ReaderAt) (ArtifactID, error) {
	if _, err := ArtifactSize(files); err != nil {
		return "", err
	}
	var offset int64
	for _, f := range files {
		if f.Path == "index.html" {
			if err := checkArtifactHTML(io.NewSectionReader(src, offset, int64(f.Size))); err != nil {
				return "", err
			}
			break
		}
		offset += int64(f.Size)
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if id == "" {
		id = ArtifactID(ID())
		_, err = tx.Exec("INSERT INTO artifacts(id,session_id) VALUES(?,?)", id, session)
	} else {
		result, e := tx.Exec("UPDATE artifacts SET revision=revision+1 WHERE id=? AND session_id=?", id, session)
		if e != nil {
			return "", e
		}
		if n, e := result.RowsAffected(); e != nil || n != 1 {
			return "", errors.New("artifact not found in this session")
		}
		_, err = tx.Exec("DELETE FROM artifact_files WHERE artifact_id=?", id)
	}
	if err != nil {
		return "", err
	}
	offset = 0
	for _, f := range files {
		result, err := tx.Exec("INSERT INTO artifact_files VALUES(?,?,?)", id, f.Path, sqlite3.ZeroBlob(f.Size))
		if err != nil {
			return "", err
		}
		row, err := result.LastInsertId()
		if err != nil {
			return "", err
		}
		err = writeDataBlob(conn, "artifact_files", row, int64(f.Size), io.NewSectionReader(src, offset, int64(f.Size)))
		if err != nil {
			return "", err
		}
		offset += int64(f.Size)
	}
	return id, tx.Commit()
}

func (s *Store) ArtifactRevision(ctx context.Context, id ArtifactID) (int64, error) {
	var revision int64
	err := s.db.QueryRowContext(ctx, "SELECT revision FROM artifacts WHERE id=?", id).Scan(&revision)
	return revision, err
}

type artifactReader struct {
	store    *Store
	ctx      context.Context
	id       ArtifactID
	revision int64
	path     string
}

const artifactQuery = "SELECT artifact_files.rowid,length(data) FROM artifact_files JOIN artifacts ON id=artifact_id WHERE id=? AND revision=? AND path=?"

// Release the single archive connection between reads. A slow browser must
// never hold it while the server writes to the network.
func (r artifactReader) ReadAt(p []byte, offset int64) (int, error) {
	conn, err := r.store.db.Conn(r.ctx)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	var row, size int64
	if err := conn.QueryRowContext(r.ctx, artifactQuery, r.id, r.revision, r.path).Scan(&row, &size); err != nil {
		return 0, err
	}
	var n int
	err = dataBlob(conn, "artifact_files", row, false, func(blob *sqlite3.Blob) error {
		if _, err := blob.Seek(offset, io.SeekStart); err != nil {
			return err
		}
		n, err = io.ReadFull(blob, p)
		return err
	})
	return n, err
}

func (s *Store) Artifact(ctx context.Context, id ArtifactID, revision int64, path string) (*io.SectionReader, error) {
	var row, size int64
	if err := s.db.QueryRowContext(ctx, artifactQuery, id, revision, path).Scan(&row, &size); err != nil {
		return nil, err
	}
	return io.NewSectionReader(artifactReader{s, ctx, id, revision, path}, 0, size), nil
}
