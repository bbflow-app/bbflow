package history

import (
	"bytes"
	"context"
	"errors"
	"unicode/utf8"
)

const MaxArtifactBytes = 4 << 20

// SaveArtifact creates a page for the session or replaces its contents in one
// statement. An update never creates a missing page or changes the owner.
func (s *Store) SaveArtifact(session SessionID, id ArtifactID, html []byte) (ArtifactID, error) {
	if len(html) > MaxArtifactBytes {
		return "", errors.New("an artifact cannot exceed 4 MiB")
	}
	if !utf8.Valid(html) || len(bytes.TrimSpace(html)) == 0 || bytes.IndexByte(html, 0) >= 0 {
		return "", errors.New("an artifact needs nonempty UTF-8 HTML without null bytes")
	}
	if id == "" {
		id = ArtifactID(ID())
		result, err := s.db.Exec("INSERT INTO artifacts SELECT ?,id,? FROM sessions WHERE id=?", id, html, session)
		if err != nil {
			return "", err
		}
		if n, err := result.RowsAffected(); err != nil {
			return "", err
		} else if n == 0 {
			return "", ErrNotFound
		}
		return id, nil
	}
	result, err := s.db.Exec("UPDATE artifacts SET html=? WHERE id=? AND session_id=?", html, id, session)
	if err != nil {
		return "", err
	}
	if n, err := result.RowsAffected(); err != nil {
		return "", err
	} else if n == 0 {
		return "", errors.New("artifact not found in this session")
	}
	return id, nil
}

func (s *Store) Artifact(ctx context.Context, id ArtifactID) (string, error) {
	var html string
	err := s.db.QueryRowContext(ctx, "SELECT html FROM artifacts WHERE id=?", id).Scan(&html)
	return html, err
}
