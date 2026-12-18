// Package webui embeds the browser client so deployment needs only the Go binary.
package webui

import (
	"bytes"
	"embed"
	"html/template"
	"io/fs"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

//go:embed dist
var files embed.FS

func Register(mux *http.ServeMux, appearance func() (string, error)) {
	index := template.Must(template.ParseFS(files, "dist/index.html"))
	page := func(w http.ResponseWriter, r *http.Request) {
		mode, err := appearance()
		if err != nil {
			mode = "system"
		}
		var body bytes.Buffer
		if err := index.Execute(&body, mode); err != nil {
			http.Error(w, "Cannot render the UI page.", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(body.Bytes())
	}
	// The client selects the view from these paths.
	mux.HandleFunc("GET /{$}", page)
	mux.HandleFunc("GET /push.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		http.ServeFileFS(w, r, files, "dist/push.js")
	})
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		http.ServeFileFS(w, r, files, "dist/manifest.webmanifest")
	})
	mux.HandleFunc("GET /sessions/{id}", page)
	mux.HandleFunc("GET /settings", page)
	mux.HandleFunc("GET /assets/{path...}", func(w http.ResponseWriter, r *http.Request) {
		path := r.PathValue("path")
		name := "dist/assets/" + path
		info, err := fs.Stat(files, name)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		// Only the bundles with a content hash have a gzip copy.
		compressed := "dist/gzip/" + path
		if _, err := fs.Stat(files, compressed); err == nil {
			gzip := acceptsGzip(r.Header)
			if gzip {
				name = compressed
			}
			w = bundleWriter{ResponseWriter: w, gzip: gzip}
		}
		http.ServeFileFS(w, r, files, name)
	})
}

// Let ServeFileFS check preconditions and set the length before adding the
// bundle headers. A failed precondition has no bundle body.
type bundleWriter struct {
	http.ResponseWriter
	gzip bool
}

func (w bundleWriter) WriteHeader(status int) {
	switch status {
	case http.StatusOK, http.StatusPartialContent, http.StatusNotModified:
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Add("Vary", "Accept-Encoding")
		if w.gzip && status != http.StatusNotModified {
			w.Header().Set("Content-Encoding", "gzip")
		}
	default:
		w.Header().Set("Cache-Control", "no-store")
	}
	w.ResponseWriter.WriteHeader(status)
}

func acceptsGzip(header http.Header) bool {
	wildcard := false
	for _, line := range header.Values("Accept-Encoding") {
		for entry := range strings.SplitSeq(line, ",") {
			coding, params, err := mime.ParseMediaType(entry)
			if err != nil {
				continue
			}
			allowed := true
			if q, ok := params["q"]; ok {
				weight, err := strconv.ParseFloat(q, 64)
				allowed = err == nil && weight > 0 && weight <= 1
			}
			// An explicit gzip weight takes precedence over a wildcard.
			switch coding {
			case "gzip":
				return allowed
			case "*":
				wildcard = allowed
			}
		}
	}
	return wildcard
}
