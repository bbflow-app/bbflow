package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

const maxDraft = 64 << 10

func (s *Server) composer(sid history.SessionID, draft *protocol.Draft) (protocol.Composer, error) {
	return s.composerDraft(sid, draft, false)
}

func (s *Server) composerDraft(sid history.SessionID, draft *protocol.Draft, latest bool) (protocol.Composer, error) {
	if r := s.running(sid); r != nil && r.chat {
		// A new watcher must see the outcome of Send now, not the pending
		// revision recorded while the agent is still accepting the message.
		r.controlMu.Lock()
		defer r.controlMu.Unlock()
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.queued != 0 {
			state, err := s.saveComposer(sid, nil, s.store.SaveDraft)
			state.Queued = state.Draft.Revision == r.queued
			state.Rejected = draft != nil
			return state, err
		}
	}
	if latest {
		return s.saveComposer(sid, draft, s.store.SaveLatestDraft)
	}
	return s.saveComposer(sid, draft, s.store.SaveDraft)
}

func (s *Server) latestDraft(sid history.SessionID) (protocol.Draft, error) {
	var draft protocol.Draft
	event, err := s.store.LatestDraft(sid)
	if err != nil || event.Seq == 0 {
		return draft, err
	}
	if err = json.Unmarshal(event.Data, &draft); err != nil {
		return draft, err
	}
	draft.Revision = event.Seq
	return draft, nil
}

// saveComposer reads the latest draft or saves and publishes a new revision.
func (s *Server) saveComposer(sid history.SessionID, draft *protocol.Draft, save func(sid history.SessionID, base int64, data []byte) (int64, error)) (protocol.Composer, error) {
	return s.composerState(sid, draft, save, false)
}

// Queue transitions publish the flag with the new revision. Only the draft goes to disk.
func (s *Server) composerState(sid history.SessionID, draft *protocol.Draft, save func(history.SessionID, int64, []byte) (int64, error), queued bool) (protocol.Composer, error) {
	result, err := s.storeComposer(sid, draft, save)
	if err == nil && draft != nil && !result.Rejected {
		result.Queued = queued
		s.publishDraft(sid, result)
	}
	return result, err
}

func (s *Server) storeComposer(sid history.SessionID, draft *protocol.Draft, save func(history.SessionID, int64, []byte) (int64, error)) (protocol.Composer, error) {
	result := protocol.Composer{Attachments: []protocol.Attachment{}}
	if _, err := s.store.Session(sid); err != nil {
		return result, err
	}
	if draft == nil {
		d, err := s.latestDraft(sid)
		if err != nil {
			return result, err
		}
		result.Draft = d
	} else {
		result.Draft = *draft
	}
	if result.Draft.Attachments == nil {
		result.Draft.Attachments = []int64{}
	}
	if len(result.Draft.Text) > maxDraft || len(result.Draft.Attachments) > 8 || !utf8.ValidString(result.Draft.Text) {
		return result, errors.New("draft limit is 64 KiB of text and 8 files")
	}
	seen := map[int64]bool{}
	for _, id := range result.Draft.Attachments {
		if seen[id] {
			return result, errors.New("duplicate attachment")
		}
		seen[id] = true
		attachment, err := s.attachment(sid, id, draft == nil || draft.Pending)
		if err != nil {
			return result, err
		}
		result.Attachments = append(result.Attachments, attachment)
	}
	if draft != nil {
		data, err := json.Marshal(result.Draft)
		if err != nil {
			return result, err
		}
		result.Draft.Revision, err = save(sid, draft.Revision, data)
		if errors.Is(err, history.ErrDraftSent) {
			latest, err := s.storeComposer(sid, nil, save)
			latest.Rejected = true
			return latest, err
		}
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

// sentPage keeps a page below the 16 MiB message limit, also with escaped draft text.
const sentPage = 20

// sentMessages lists sends from the message editor that are older than revision before,
// newest first. The status is derived from the next draft revision. The editor clears
// the draft only after an input receipt. Any other next revision, or none, leaves the
// delivery unconfirmed.
func (s *Server) sentMessages(sid history.SessionID, before int64) (protocol.SentPage, error) {
	page := protocol.SentPage{Messages: []protocol.SentMessage{}}
	if _, err := s.store.Session(sid); err != nil {
		return page, err
	}
	if before < 0 {
		return page, errors.New("invalid revision")
	}
	drafts, more, err := s.store.SentDrafts(sid, before, math.MaxInt64, sentPage)
	if err != nil {
		return page, err
	}
	for _, sent := range drafts {
		message, err := s.sentMessage(sid, sent, false)
		if err != nil {
			return page, err
		}
		page.Messages = append(page.Messages, message)
	}
	page.More = more
	return page, nil
}

// sentMessage converts one pending draft revision. With restore, it also writes the
// attachment cache files, so that their paths can be read.
func (s *Server) sentMessage(sid history.SessionID, sent history.SentDraft, restore bool) (protocol.SentMessage, error) {
	var draft protocol.Draft
	if err := json.Unmarshal(sent.Data, &draft); err != nil {
		return protocol.SentMessage{}, fmt.Errorf("read draft revision %d: %w", sent.Seq, err)
	}
	message := protocol.SentMessage{Revision: sent.Seq, Created: sent.Created, Text: draft.Text, Attachments: []protocol.Attachment{}}
	for _, id := range draft.Attachments {
		attachment, err := s.attachment(sid, id, restore)
		if err != nil {
			return message, err
		}
		message.Attachments = append(message.Attachments, attachment)
	}
	var next protocol.Draft
	if sent.Next != nil && json.Unmarshal(sent.Next, &next) == nil {
		message.Confirmed = !next.Pending && next.Text == "" && len(next.Attachments) == 0
	}
	return message, nil
}

// A draft watcher keeps only the newest draft. A slow view never queues old revisions.
type draftWatcher struct {
	mu      sync.Mutex
	latest  protocol.Composer
	changed chan struct{}
}

func (w *draftWatcher) offer(state protocol.Composer) {
	w.mu.Lock()
	if state.Draft.Revision > w.latest.Draft.Revision {
		w.latest = state
	}
	w.mu.Unlock()
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

func (s *Server) publishDraft(sid history.SessionID, state protocol.Composer) {
	s.watchMu.Lock()
	defer s.watchMu.Unlock()
	for w := range s.watchers[sid] {
		w.offer(state)
	}
}

// watchComposer sends the latest draft of a session, then each newer saved draft. The
// view must send ping at least every 30 seconds. Closing the view only removes the
// watcher.
func (s *Server) watchComposer(ctx context.Context, conn *protocol.Conn, sid history.SessionID) {
	// A draft that was never saved has revision 0. Start below it.
	w := &draftWatcher{latest: protocol.Composer{Draft: protocol.Draft{Revision: -1}}, changed: make(chan struct{}, 1)}
	s.watchMu.Lock()
	if s.watchers == nil {
		s.watchers = make(map[history.SessionID]map[*draftWatcher]struct{})
	}
	if s.watchers[sid] == nil {
		s.watchers[sid] = make(map[*draftWatcher]struct{})
	}
	s.watchers[sid][w] = struct{}{}
	s.watchMu.Unlock()
	defer func() {
		s.watchMu.Lock()
		delete(s.watchers[sid], w)
		if len(s.watchers[sid]) == 0 {
			delete(s.watchers, sid)
		}
		s.watchMu.Unlock()
	}()
	// Register before the first read. Then a save during the read is never missed.
	state, err := s.composer(sid, nil)
	if err != nil {
		viewError(conn, err)
		return
	}
	w.offer(state)
	incoming := make(chan *pb.Control)
	readerDone := make(chan struct{})
	closed := make(chan struct{})
	guard.Go(fmt.Sprintf("session %s: draft watch reader", sid), func() {
		defer close(readerDone)
		for {
			conn.SetReadDeadline(time.Now().Add(30 * time.Second))
			message, err := conn.Receive()
			if err != nil {
				return
			}
			select {
			case incoming <- message:
			case <-closed:
				return
			}
		}
	})
	defer func() { close(closed); conn.Close(); <-readerDone }()
	sent := int64(-1)
	for {
		select {
		case <-ctx.Done():
			return
		case <-readerDone:
			return
		case <-w.changed:
			w.mu.Lock()
			next := w.latest
			w.mu.Unlock()
			if next.Draft.Revision > sent {
				if conn.Send(&pb.Event{Body: &pb.Event_Draft{Draft: &pb.DraftUpdate{Session: string(sid), Composer: bridge.ToComposer(next)}}}) != nil {
					return
				}
				sent = next.Draft.Revision
			}
		case message := <-incoming:
			if message.GetPing() == nil {
				viewError(conn, errors.New("unsupported draft watch message"))
				return
			}
			if conn.Send(&pb.Event{Body: &pb.Event_Pong{Pong: &pb.Empty{}}}) != nil {
				return
			}
		}
	}
}

func (s *Server) attachment(sid history.SessionID, id int64, restore bool) (protocol.Attachment, error) {
	var attachment protocol.Attachment
	event, err := s.store.AttachmentInfo(sid, id)
	if err != nil {
		return attachment, fmt.Errorf("attachment is not available in this session: %w", err)
	}
	if err = json.Unmarshal([]byte(event.Text), &attachment); err != nil {
		return attachment, err
	}
	attachment.ID = event.Seq
	directory := filepath.Join("attachment-cache", strconv.FormatInt(id, 10))
	relative := filepath.Join(directory, attachment.Name)
	attachment.Path = filepath.Join(s.info.DataDir, relative)
	if !restore {
		return attachment, nil
	}
	// Files are private, disposable copies. SQLite holds the authoritative bytes.
	// Use os.Root so a replaced cache directory cannot redirect writes outside it.
	root, err := os.OpenRoot(s.info.DataDir)
	if err != nil {
		return attachment, err
	}
	defer root.Close()
	if err = root.MkdirAll(directory, 0700); err != nil {
		return attachment, err
	}
	// Keep the agent-facing basename independent of user-supplied path syntax.
	temporary := filepath.Join(directory, "."+history.ID())
	file, err := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
	if err != nil {
		return attachment, err
	}
	defer root.Remove(temporary)
	writeErr := s.store.CopyAttachment(sid, id, file)
	closeErr := file.Close()
	if err = errors.Join(writeErr, closeErr); err != nil {
		return attachment, err
	}
	if err = root.Rename(temporary, relative); err != nil {
		return attachment, err
	}
	return attachment, nil
}

func (s *Server) messageDraft(sid history.SessionID, revision int64) (protocol.Composer, []string, error) {
	state, err := s.composer(sid, nil)
	if err != nil {
		return protocol.Composer{}, nil, err
	}
	switch {
	case state.Draft.Revision != revision:
		return protocol.Composer{}, nil, errors.New("the message changed in another view; check it before sending")
	case state.Draft.Pending:
		return protocol.Composer{}, nil, errors.New("a send of this message can have reached a terminal; unlock the draft first")
	case strings.TrimSpace(state.Draft.Text) == "" && len(state.Attachments) == 0:
		return protocol.Composer{}, nil, errors.New("the message is empty")
	}
	// The message editor refuses the same characters before a send: the C0 controls
	// except the tab and the line breaks, the delete character, and the C1 controls.
	if strings.ContainsFunc(state.Draft.Text, func(r rune) bool {
		return r < 0x20 && r != '\n' && r != '\r' && r != '\t' || r >= 0x7f && r <= 0x9f
	}) {
		return protocol.Composer{}, nil, errors.New("the message has a terminal control character")
	}
	paths := make([]string, len(state.Attachments))
	for i, attachment := range state.Attachments {
		paths[i] = attachment.Path
	}
	return state, paths, nil
}

// terminalMessage reserves the exact draft before queueing its bytes. The sending
// view clears the pending revision only after the PTY acknowledges the write.
func (s *Server) terminalMessage(r *runningSession, revision int64) (protocol.TerminalControl, error) {
	state, paths, err := s.messageDraft(r.id, revision)
	if err != nil {
		return protocol.TerminalControl{}, err
	}
	for _, path := range paths {
		if strings.ContainsFunc(path, unicode.IsControl) {
			return protocol.TerminalControl{}, errors.New("attachment path contains a control character")
		}
	}
	bracketed, plain := editorBytes(state.Draft.Text, paths)
	input := bracketed
	if !r.bracketedPaste() {
		if strings.ContainsAny(strings.TrimSuffix(plain, "\r"), "\r\t") {
			return protocol.TerminalControl{}, errors.New("multiple lines and tabs need bracketed paste")
		}
		input = plain
	}
	state.Draft.Pending = true
	pending, err := s.saveComposer(r.id, &state.Draft, s.store.SaveLatestDraft)
	if err != nil {
		return protocol.TerminalControl{}, err
	}
	if pending.Rejected {
		return protocol.TerminalControl{}, history.ErrDraftChanged
	}
	return protocol.TerminalControl{Type: "input", ID: receiptPrefix + strconv.FormatInt(pending.Draft.Revision, 10), Data: []byte(input)}, nil
}
