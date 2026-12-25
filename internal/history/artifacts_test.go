package history

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestArtifactManifest(t *testing.T) {
	entry := ArtifactFile{"index.html", 1}
	for _, name := range []string{"", ".", "a/../b", "/absolute", "a//b", "a/.", ".env", "a/.git/config", "a\\b", "nul\x00", "bad\xff", "index.html", strings.Repeat("a", 1025)} {
		if _, err := ArtifactSize([]ArtifactFile{entry, {name, 1}}); err == nil {
			t.Errorf("accepted path %q", name)
		}
	}
	if _, err := ArtifactSize(make([]ArtifactFile, MaxArtifactFiles+1)); err == nil {
		t.Error("accepted too many files")
	}
	for _, f := range [][]ArtifactFile{
		{{"index.html", 64<<20 + 1}},
		{entry, {"assets/data", 64<<20 + 1}},
	} {
		if _, err := ArtifactSize(f); err == nil {
			t.Error("accepted oversized file")
		}
	}
	files := []ArtifactFile{{"index.html", 64 << 20}, {"a", 64 << 20}, {"b", 64 << 20}, {"c", 64 << 20}, {"d", 0}}
	if n, err := ArtifactSize(files); err != nil || n != MaxArtifactBytes {
		t.Fatal(n, err)
	}
	files[4].Size++
	if _, err := ArtifactSize(files); err == nil {
		t.Error("accepted oversized site")
	}
}

func TestArtifactAtomicReplacement(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	session := create(t, s)
	files := []ArtifactFile{{"index.html", 3}, {"bytes", 2}}
	id, err := s.SaveArtifact(ctx, session.ID, "", files, strings.NewReader("old\x00\xff"))
	if err != nil {
		t.Fatal(err)
	}
	// The second file fails after the old files have been deleted.
	if _, err := s.SaveArtifact(ctx, session.ID, id, files, strings.NewReader("new!")); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"index.html": "old", "bytes": "\x00\xff"} {
		f, err := s.Artifact(ctx, id, 1, name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(f)
		if err != nil || string(got) != want {
			t.Fatal(name, got, err)
		}
	}
	f, err := s.Artifact(ctx, id, 1, "bytes")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveArtifact(ctx, session.ID, id, files, strings.NewReader("new!!")); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(f); err == nil || len(data) > 0 {
		t.Fatal("stale reader saw new bytes", data)
	}
}
