package server

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"

	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	agent "bbflow/internal/runtime"
)

func chatImageType(mime string) bool {
	return mime == "image/png" || mime == "image/jpeg" || mime == "image/webp" || mime == "image/gif"
}

func codexFiles(turn *agent.CodexTurn, first *firstMessage) {
	var paths []string
	budget := 10 << 20
	for _, file := range first.attachments {
		mime, _, _ := strings.Cut(file.MediaType, ";")
		if file.Size > 0 && file.Size <= budget && chatImageType(mime) {
			turn.Images = append(turn.Images, file.Path)
			budget -= file.Size
		} else {
			paths = append(paths, file.Path)
		}
	}
	turn.Text = editorMessage(first.draft.Text, paths)
}

// printFiles builds a command and its message for a file or standard input.
// A file that cannot travel natively keeps its quoted path in the message.
func (s *Server) printFiles(m plugin.Manifest, command string, first *firstMessage) (string, string, error) {
	native := command
	if m.ID != builtin.ClaudeID {
		native = plugin.WithMessage(m, plugin.ModeChat, command, first.file)
	}
	var paths []string
	var images []any
	budget := 10 << 20
	for _, file := range first.attachments {
		mime, _, _ := strings.Cut(file.MediaType, ";")
		image := chatImageType(mime)
		if file.Size > 0 && file.Size <= budget {
			switch m.ID {
			case builtin.ClaudeID:
				if image {
					data, err := s.store.Attachment(first.session, file.ID)
					if err != nil {
						return "", "", err
					}
					images = append(images, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": mime, "data": data.Data}})
					budget -= file.Size
					continue
				}
			case builtin.PiID:
				if image || strings.HasPrefix(mime, "text/") {
					arg := " " + shellQuote("@"+file.Path)
					candidate := plugin.WithMessage(m, plugin.ModeChat, command+arg, first.file)
					if plugin.ValidateCommand(candidate) == nil {
						command += arg
						native = candidate
						budget -= file.Size
						continue
					}
				}
			}
		}
		paths = append(paths, file.Path)
	}
	text := editorMessage(first.draft.Text, paths)
	if m.ID == builtin.ClaudeID {
		if text != "" {
			images = append([]any{map[string]string{"type": "text", "text": text}}, images...)
		}
		var id [16]byte
		rand.Read(id[:])
		id[6] = id[6]&0x0f | 0x40
		id[8] = id[8]&0x3f | 0x80
		uuid := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
		line, err := json.Marshal(map[string]any{"type": "user", "uuid": uuid, "message": map[string]any{"role": "user", "content": images}})
		if err != nil {
			return "", "", err
		}
		text = string(line)
	}
	return native, text, nil
}
