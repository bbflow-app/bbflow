package acp

import (
	"encoding/base64"
	"net/url"
	"strings"
	"unicode/utf8"
)

// File comes from a draft attachment in the archive. Reference is the
// quoted path used by agents that do not accept its native content.
type File struct {
	Path, Reference, MediaType string
	Data                       []byte
}

func (c capabilities) blocks(turn Turn) []any {
	text := turn.Message
	var blocks []any
	var paths []string
	for _, f := range turn.Files {
		mime := strings.Split(f.MediaType, ";")[0]
		switch {
		case len(f.Data) == 0:
			paths = append(paths, f.Reference)
		case strings.HasPrefix(mime, "image/") && c.Prompt.Image, strings.HasPrefix(mime, "audio/") && c.Prompt.Audio:
			kind, _, _ := strings.Cut(mime, "/")
			blocks = append(blocks, map[string]string{"type": kind, "mimeType": mime, "data": base64.StdEncoding.EncodeToString(f.Data)})
		case c.Prompt.EmbeddedContext:
			u := url.URL{Scheme: "file", Path: f.Path}
			resource := map[string]string{"uri": u.String()}
			if mime != "" {
				resource["mimeType"] = mime
			}
			if utf8.Valid(f.Data) && !strings.ContainsRune(string(f.Data), 0) {
				resource["text"] = string(f.Data)
			} else {
				resource["blob"] = base64.StdEncoding.EncodeToString(f.Data)
			}
			blocks = append(blocks, map[string]any{"type": "resource", "resource": resource})
		default:
			paths = append(paths, f.Reference)
		}
	}
	if len(paths) > 0 {
		if text != "" {
			text += "\n\n"
		}
		text += strings.Join(paths, "\n")
	}
	if text != "" || len(blocks) == 0 {
		blocks = append([]any{map[string]string{"type": "text", "text": text}}, blocks...)
	}
	return blocks
}
