package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"net/http"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/history"
)

func (s *workspaceAPI) ArtifactCreate(ctx context.Context, req *pb.ArtifactCreateRequest) (*pb.ArtifactLink, error) {
	return s.saveArtifact(history.SessionID(req.Session), "", req.Html)
}

func (s *workspaceAPI) ArtifactUpdate(ctx context.Context, req *pb.ArtifactUpdateRequest) (*pb.ArtifactLink, error) {
	if req.Id == "" {
		return nil, errors.New("an update needs an artifact ID")
	}
	return s.saveArtifact(history.SessionID(req.Session), history.ArtifactID(req.Id), req.Html)
}

func (s *workspaceAPI) saveArtifact(session history.SessionID, id history.ArtifactID, data []byte) (*pb.ArtifactLink, error) {
	settings, err := s.store.Preferences()
	if err != nil {
		return nil, err
	}
	base := fmt.Sprintf("http://localhost:%d", s.info.Port)
	if settings.RemoteAccess() {
		base = "https://" + settings.RemoteHost
	}
	id, err = s.store.SaveArtifact(session, id, data)
	if err != nil {
		return nil, err
	}
	return &pb.ArtifactLink{Url: base + "/artifacts/" + string(id)}, nil
}

// The viewer and its srcdoc have opaque origins. The frame inherits this policy.
// Only the inline code and embedded media of the page can load. The parent has
// no script, and frame-src blocks the child from navigating to a network URL.
const artifactPolicy = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; font-src data:; media-src data:; frame-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'"

func (s *Server) viewArtifact(w http.ResponseWriter, r *http.Request) {
	page, err := s.store.Artifact(r.Context(), history.ArtifactID(r.PathValue("id")))
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Cannot read the artifact.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", artifactPolicy)
	w.Header().Set("X-DNS-Prefetch-Control", "off")
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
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
<iframe title="HTML artifact" sandbox="allow-scripts" referrerpolicy="no-referrer" srcdoc="%s"></iframe></html>`, html.EscapeString(page))
}
