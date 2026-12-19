package server

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bbflow/internal/acp"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

// The startup command can pass the first message of a session to its agent. The agent
// then shows its own startup questions first, and takes the message when it is ready.
// bbflow thus does not guess when the agent can take input. A CLI without such an
// argument can get the message from a startup step of its plugin. See sendAtPrompt.
//
// The message goes into a private file, and the command reads it: "$(cat FILE)". Thus
// the command stays one short line, and the message is not in the shell history. The
// file is a derived copy. The pending draft revision in SQLite is the record of the
// send. The server removes the file when the terminal ends, and it removes all message
// files at its start, because no terminal runs then.
const firstMessageDirectory = "start-message"

// firstMessage is the first message of a session, from a draft revision.
type firstMessage struct {
	session     history.SessionID
	draft       protocol.Draft
	attachments []protocol.Attachment
	text        string // The message as the message editor sends it, with the attachment paths.
	file        string // The quoted path of the file that the startup command reads.
}

// firstMessage reads the draft revision that the start names. The revision must be the
// latest draft of the session, so that the start sends what the view shows. Only a
// tool type with a prompt argument or a startup step for the message takes a first
// message, and only when Settings does not keep the message of its tool in the message
// editor. A chat turn always passes its message, in its command or on standard input, so chat
// ignores that setting. m is the manifest of the plugin of the tool, or the zero
// manifest for Shell. mode is the mode of the command. toolID is the tool of Settings. A
// draft keeps a tool that Settings removed. Such a tool has the default of its type.
func (s *Server) firstMessage(session history.Session, m plugin.Manifest, mode plugin.Mode, settings history.Settings, toolID string, revision int64) (*firstMessage, error) {
	if !plugin.TakesMessage(m, mode) {
		return nil, errors.New("this tool takes no first message at its start; start the session, then send the message")
	}
	for _, tool := range settings.Tools {
		if mode != plugin.ModeChat && tool.ID == toolID && tool.FirstMessage != plugin.FirstArgument {
			return nil, errors.New("Settings keeps the first message of this tool in the message editor; start the session, then send the message")
		}
	}
	state, paths, err := s.messageDraft(session.ID, revision)
	if err != nil {
		return nil, err
	}
	if name := string(session.ID); name == "" || filepath.Base(name) != name || strings.HasPrefix(name, ".") {
		return nil, errors.New("invalid session ID for a first message")
	}
	file := filepath.Join(s.info.DataDir, firstMessageDirectory, string(session.ID)+".txt")
	return &firstMessage{session: session.ID, draft: state.Draft, attachments: state.Attachments, text: editorMessage(state.Draft.Text, paths), file: shellQuote(file)}, nil
}

// inCommand reports that a command of a mode of the plugin passes its message as an
// argument. Otherwise a startup step of the terminal types the message, or a chat turn
// passes it on standard input. See sendAtPrompt.
func inCommand(m plugin.Manifest, mode plugin.Mode) bool {
	spec := m.Mode(mode)
	return spec != nil && spec.Message != nil && !(mode == plugin.ModeChat && m.ID == builtin.ClaudeID)
}

// sendAtStart adds the first message to the startup command of run. Claude Code, Codex and ACP chat
// turns use standard input. command is the command without the trust option of a managed
// worktree. When the command with that option and the message is too long, the launch
// leaves the trust option out, as trustWorktree does.
//
// The launch records the send as the message editor does. Before the command goes to the
// PTY, before the CLI of a print mode turn starts, or before a Codex or ACP prompt
// goes out, the draft becomes pending. After that write or that start, the draft clears,
// and the message can give the session its title. The pending revision is saved after the run starts, so the
// message belongs to this run. A failed write leaves the draft pending, because the
// delivery is then not known.
//
// A view can save a later draft after the start named its revision, for example during
// the checkout of a worktree. The start still passes the message that it named. The
// pending revision follows that later draft, and no save can come between them. After
// the draft clears, the server saves the later draft again, so the editor keeps it.
//
// The clear draft and the later draft are saved only directly after the revision before
// them. A view can unlock the pending draft and save its own draft while the command
// goes to the PTY, or it can save a draft after the clear. That newest draft then stays,
// and the server saves nothing over it.
func (s *Server) sendAtStart(run *agent.Launch, m plugin.Manifest, mode plugin.Mode, command string, first *firstMessage) error {
	if run.Chat.UsesACP() {
		turn := run.Chat.ACP
		turn.Message = editorMessage(first.draft.Text, nil)
		// Bound the JSON line after base64 encoding and JSON escaping. Larger
		// attachments still have their quoted path in the prompt.
		budget := 10 << 20
		for _, file := range first.attachments {
			f := acp.File{Path: file.Path, Reference: editorMessage("", []string{file.Path}), MediaType: file.MediaType}
			if file.Size <= budget {
				event, err := s.store.Attachment(first.session, file.ID)
				if err != nil {
					return err
				}
				f.Data = event.Data
				budget -= len(f.Data)
			}
			turn.Files = append(turn.Files, f)
		}
	} else if run.Chat != nil && run.Chat.Codex != nil {
		codexFiles(run.Chat.Codex, first)
	} else {
		var withMessage string
		if mode == plugin.ModeChat {
			var err error
			withMessage, first.text, err = s.printFiles(m, run.Command, first)
			if err != nil {
				return err
			}
		} else {
			withMessage = plugin.WithMessage(m, mode, run.Command, first.file)
		}
		if plugin.ValidateCommand(withMessage) != nil {
			withMessage = plugin.WithMessage(m, mode, command, first.file)
		}
		if mode == plugin.ModeChat && m.ID == builtin.ClaudeID {
			run.Chat.Claude = first.text
		} else if err := s.writeFirstMessage(first); err != nil {
			return fmt.Errorf("write the first message: %w", err)
		}
		run.Command = withMessage
	}
	sid := first.session
	var pending int64
	var later *protocol.Draft
	run.Before = func() error {
		// Each new attempt follows a save of another view. Such saves are rare, so a few
		// attempts are enough.
		for attempt := 0; ; attempt++ {
			latest, err := s.composer(sid, nil)
			if err != nil {
				return err
			}
			if latest.Draft.Pending {
				return history.ErrDraftSent
			}
			draft := first.draft
			draft.Revision, draft.Pending = latest.Draft.Revision, true
			save := s.store.SaveLatestDraft
			if run.Chat != nil {
				save = func(id history.SessionID, base int64, data []byte) (int64, error) {
					return s.store.SaveChatDraft(id, run.Chat.RunID, base, data)
				}
			}
			state, err := s.saveComposer(sid, &draft, save)
			if errors.Is(err, history.ErrDraftChanged) && attempt < 10 {
				continue
			}
			if err != nil {
				return err
			}
			pending, later = state.Draft.Revision, nil
			if latest.Draft.Revision != first.draft.Revision && (latest.Draft.Text != first.draft.Text || !slices.Equal(latest.Draft.Attachments, first.draft.Attachments)) {
				later = &latest.Draft
			}
			return nil
		}
	}
	run.After = func(err error) {
		if err == nil {
			s.clearSent(sid, pending, first.draft.Text, later)
		}
	}
	return nil
}

// clearSent clears the pending draft revision of a first message that went to the PTY.
// The agent got the message, so it is the first message for the title, also when a view
// changed the draft in the meantime. later is a draft that a view saved after the start
// named its revision, or nil. The server saves it again after the clear draft. A newer
// draft of a view stays, and the server saves nothing over it.
func (s *Server) clearSent(sid history.SessionID, pending int64, text string, later *protocol.Draft) {
	defer s.titleAfterStart(sid, pending, text)
	cleared, err := s.saveComposer(sid, &protocol.Draft{Revision: pending, Attachments: []int64{}}, s.store.SaveLatestDraft)
	if errors.Is(err, history.ErrDraftChanged) {
		return
	}
	if err != nil {
		log.Printf("session %s: clear the draft after the first message: %v", sid, err)
		return
	}
	if later == nil {
		return
	}
	draft := *later
	draft.Revision = cleared.Draft.Revision
	if _, err = s.saveComposer(sid, &draft, s.store.SaveLatestDraft); err != nil && !errors.Is(err, history.ErrDraftChanged) {
		log.Printf("session %s: keep the later draft after the first message: %v", sid, err)
	}
}

// writeFirstMessage replaces the message file of the session. Use os.Root so a replaced
// directory cannot redirect the write outside the instance.
func (s *Server) writeFirstMessage(first *firstMessage) error {
	root, err := os.OpenRoot(s.info.DataDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.MkdirAll(firstMessageDirectory, 0700); err != nil {
		return err
	}
	name := filepath.Join(firstMessageDirectory, string(first.session)+".txt")
	temporary := filepath.Join(firstMessageDirectory, "."+history.ID())
	if err = root.WriteFile(temporary, []byte(first.text), 0400); err != nil {
		return err
	}
	defer root.Remove(temporary)
	return root.Rename(temporary, name)
}

// removeFirstMessage removes the message file of a session, if it has one. The shell
// read the file when it ran the startup command.
func (s *Server) removeFirstMessage(sid history.SessionID) {
	root, err := os.OpenRoot(s.info.DataDir)
	if err != nil {
		return
	}
	defer root.Close()
	if err = root.Remove(filepath.Join(firstMessageDirectory, string(sid)+".txt")); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("session %s: remove the first message file: %v", sid, err)
	}
}

// removeFirstMessages removes the message files of all sessions. The server calls it at
// its start. A file can stay after a server that stopped without a normal end.
func (s *Server) removeFirstMessages() {
	root, err := os.OpenRoot(s.info.DataDir)
	if err != nil {
		return
	}
	defer root.Close()
	if err = root.RemoveAll(firstMessageDirectory); err != nil {
		log.Printf("remove the first message files: %v", err)
	}
}
