package server

import (
	"encoding/json"
	"strings"

	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
)

// printFiles builds a command and the contents of its private message file.
// A file that cannot travel natively keeps its quoted path in the message.
func (s *Server) printFiles(m plugin.Manifest, command string, first *firstMessage) (string, string, error) {
	ordinary := plugin.WithMessage(m, plugin.ModeChat, command, first.file)
	var paths []string
	var images []any
	budget := 10 << 20
	native := ordinary
	for _, file := range first.attachments {
		mime, _, _ := strings.Cut(file.MediaType, ";")
		image := mime == "image/png" || mime == "image/jpeg" || mime == "image/webp" || mime == "image/gif"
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
			case builtin.CodexID, builtin.PiID:
				if image || m.ID == builtin.PiID && strings.HasPrefix(mime, "text/") {
					arg := " --image " + shellQuote(file.Path)
					if m.ID == builtin.PiID {
						arg = " " + shellQuote("@"+file.Path)
					}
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
	if len(images) > 0 {
		native = command + " --input-format stream-json < " + first.file
		if plugin.ValidateCommand(native) != nil {
			return ordinary, first.text, nil
		}
		if text != "" {
			images = append([]any{map[string]string{"type": "text", "text": text}}, images...)
		}
		line, err := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": images}})
		if err != nil {
			return "", "", err
		}
		text = string(line) + "\n"
	}
	return native, text, nil
}
