package server

import (
	"bufio"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"bbflow/internal/history"
)

const artifactPrefix = "/artifact-content/"

type artifactPreview struct {
	id       history.ArtifactID
	revision int64
	origin   string
	expires  time.Time
}

type artifactPreviews struct {
	mu        sync.Mutex
	tokens    map[string]artifactPreview
	nextSweep time.Time
}

func (p *artifactPreviews) issue(id history.ArtifactID, revision int64, origin string) string {
	var key [32]byte
	rand.Read(key[:])
	token := hex.EncodeToString(key[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tokens == nil {
		p.tokens = make(map[string]artifactPreview)
	}
	now := time.Now()
	if !now.Before(p.nextSweep) {
		for k, preview := range p.tokens {
			if !now.Before(preview.expires) {
				delete(p.tokens, k)
			}
		}
		p.nextSweep = now.Add(time.Minute)
	}
	p.tokens[token] = artifactPreview{id, revision, origin, now.Add(time.Hour)}
	return token
}

func (p *artifactPreviews) lookup(token string) artifactPreview {
	p.mu.Lock()
	defer p.mu.Unlock()
	preview := p.tokens[token]
	if !time.Now().Before(preview.expires) {
		return artifactPreview{}
	}
	return preview
}

// Serve has already checked the local host or the remote host and login.
func artifactOrigin(r *http.Request) string {
	if forwarded(r) {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

func artifactError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	http.Error(w, "Cannot read the artifact.", http.StatusInternalServerError)
}

// Only the trusted wrapper can frame the site. The wrapper has no script,
// receives no uploaded markup and limits frame navigation to this preview.
func (s *Server) viewArtifact(w http.ResponseWriter, r *http.Request) {
	id := history.ArtifactID(r.PathValue("id"))
	revision, err := s.store.ArtifactRevision(r.Context(), id)
	if err != nil {
		artifactError(w, r, err)
		return
	}
	origin := artifactOrigin(r)
	token := s.previews.issue(id, revision, origin)
	root := origin + artifactPrefix + token + "/"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-src "+root+"; form-action 'none'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("X-DNS-Prefetch-Control", "off")
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	// A fresh frame name keeps tab restoration from loading a previous token.
	fmt.Fprintf(w, `<!doctype html>
<html lang="en"><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Artifact · bbflow</title>
<style>
body{margin:0;position:fixed;inset:0;display:flex;flex-direction:column;color-scheme:light dark}
a{display:none}
@media (display-mode: standalone){
  a{display:block;padding:12px 16px;font:16px/20px system-ui;color:CanvasText;background:Canvas}
}
iframe{border:0;width:100%%;flex:1;min-height:0}
</style>
<a href="/">Back to bbflow</a>
<iframe title="HTML artifact" name="%s" sandbox="allow-scripts" referrerpolicy="no-referrer" src="%sindex.html"></iframe></html>`, history.ID(), artifactPrefix+token+"/")
}

// Apply the sandbox to every file, including SVG and direct requests. Never
// grant same-origin access. Only the token-scoped responses allow CORS for
// module scripts, fonts and fetch from the opaque frame.
const artifactPolicy = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline' %[1]s; style-src 'unsafe-inline' %[1]s; img-src data: blob: %[1]s; font-src data: %[1]s; media-src data: blob: %[1]s; connect-src %[1]s; worker-src 'none'; frame-src 'none'; object-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"

func (s *Server) artifactContent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "invalid method", http.StatusMethodNotAllowed)
		return
	}
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "document", "object", "embed", "serviceworker", "worker", "sharedworker":
		http.Error(w, "open the artifact viewer", http.StatusForbidden)
		return
	}
	token, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, artifactPrefix), "/")
	preview := s.previews.lookup(token)
	if preview.origin != artifactOrigin(r) || !history.ValidArtifactPath(name) {
		http.NotFound(w, r)
		return
	}
	file, err := s.store.Artifact(r.Context(), preview.id, preview.revision, name)
	if err != nil {
		artifactError(w, r, err)
		return
	}
	mediaType := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Content-Security-Policy", fmt.Sprintf(artifactPolicy, preview.origin+artifactPrefix+token+"/"))
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-DNS-Prefetch-Control", "off")
	var content io.ReadSeeker = file
	// ServeContent reads 32 KiB at a time. Each database read walks the
	// BLOB page chain up to its offset, so read ahead on large files.
	if file.Size() > 32<<10 && r.Method != http.MethodHead {
		content = &bufferedArtifact{bufio.NewReaderSize(file, min(int(file.Size()), 1<<20)), file}
	}
	http.ServeContent(w, r, name, time.Time{}, content)
}

type bufferedArtifact struct {
	*bufio.Reader
	file *io.SectionReader
}

func (b *bufferedArtifact) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekCurrent {
		offset -= int64(b.Buffered())
	}
	pos, err := b.file.Seek(offset, whence)
	if err == nil {
		b.Reset(b.file)
	}
	return pos, err
}
