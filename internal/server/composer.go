package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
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

const maxAttachment = 32 << 20
const maxDraft = 64 << 10

func (s *Server) composer(sid history.SessionID, draft *protocol.Draft) (protocol.Composer, error) {
	return s.composerDraft(sid, draft, false)
}

func (s *Server) composerDraft(sid history.SessionID, draft *protocol.Draft, latest bool) (protocol.Composer, error) {
	if r := s.running(sid); r != nil && r.chat {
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

// saveComposer reads the latest draft of the session, or saves draft with save. save is
// SaveDraft or SaveLatestDraft of the store.
func (s *Server) saveComposer(sid history.SessionID, draft *protocol.Draft, save func(sid history.SessionID, base int64, data []byte) (int64, error)) (protocol.Composer, error) {
	return s.composerState(sid, draft, save, false)
}

// Queue transitions publish the flag with the new revision. Only the draft goes to disk.
func (s *Server) composerState(sid history.SessionID, draft *protocol.Draft, save func(history.SessionID, int64, []byte) (int64, error), queued bool) (protocol.Composer, error) {
	result := protocol.Composer{Queued: queued, Attachments: []protocol.Attachment{}}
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
			latest, err := s.saveComposer(sid, nil, save)
			latest.Rejected = true
			return latest, err
		}
		if err != nil {
			return result, err
		}
		s.publishDraft(sid, result)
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

// uploadIdle limits the time without data during an upload. A large upload on a slow
// link can take minutes, while its data keeps arriving.
var uploadIdle = 5 * time.Second

// receiveUpload stores the body of an HTTP upload as an attachment of a session. The
// query has the session and the file name, and Content-Type has the media type. The
// Origin rules are those of the WebSocket upgrade: a local request can omit it, and a
// remote request needs the HTTPS origin of its Host. A request from another origin also
// needs a preflight for the protocol header, and the server answers no preflight.
func (s *Server) receiveUpload(w http.ResponseWriter, r *http.Request, local bool) {
	// net/http can read the rest of a short body before it sends a reply, also after an
	// early rejection. The deadline limits that read. Each read of the body moves it, and
	// only a complete read clears it.
	controller := http.NewResponseController(w)
	extend := func() { controller.SetReadDeadline(time.Now().Add(uploadIdle)) }
	extend()
	if !validOrigin(r, local) {
		http.Error(w, "invalid origin", http.StatusForbidden)
		return
	}
	if r.Header.Get(protocol.ProtocolHeader) != protocol.Version {
		http.Error(w, "unsupported client protocol; reload this page", http.StatusBadRequest)
		return
	}
	if r.Header.Get(protocol.InstanceHeader) != s.info.Instance {
		http.Error(w, "the server changed; reload this page", http.StatusConflict)
		return
	}
	if r.ContentLength > maxAttachment {
		http.Error(w, "file larger than 32 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	data, err := io.ReadAll(idleReader{http.MaxBytesReader(w, r.Body, maxAttachment), extend})
	if err == nil {
		controller.SetReadDeadline(time.Time{})
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "file larger than 32 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, "the upload stopped before the end of the file", http.StatusBadRequest)
		return
	}
	// Remote access can end during an upload.
	if !local {
		if err = s.remote.check(r); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
	}
	query := r.URL.Query()
	attachment, err := s.upload(history.SessionID(query.Get("session")), query.Get("name"), r.Header.Get("Content-Type"), data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(attachment)
}

// idleReader calls extend before each read, so that a read deadline moves with the data.
type idleReader struct {
	reader io.Reader
	extend func()
}

func (r idleReader) Read(p []byte) (int, error) {
	r.extend()
	return r.reader.Read(p)
}

func (s *Server) upload(sid history.SessionID, name, mediaType string, data []byte) (protocol.Attachment, error) {
	var attachment protocol.Attachment
	if _, err := s.store.Session(sid); err != nil {
		return attachment, err
	}
	if len(data) > maxAttachment || name == "" || len(name) > 255 || len(mediaType) > 200 ||
		!utf8.ValidString(name) || !utf8.ValidString(mediaType) || strings.ContainsAny(name, "/\\") || name == "." || name == ".." ||
		strings.IndexFunc(name+mediaType, unicode.IsControl) >= 0 {
		return attachment, errors.New("invalid file name or file larger than 32 MiB")
	}
	attachment = protocol.Attachment{Name: name, MediaType: mediaType, Size: len(data)}
	metadata, err := json.Marshal(attachment)
	if err != nil {
		return attachment, err
	}
	event, err := s.store.Append(sid, "", "attachment", data, string(metadata))
	if err != nil {
		return attachment, err
	}
	return s.attachment(sid, event.Seq, true)
}

func (s *Server) attachment(sid history.SessionID, id int64, restore bool) (protocol.Attachment, error) {
	var attachment protocol.Attachment
	var event history.Event
	var err error
	if restore {
		event, err = s.store.Attachment(sid, id)
	} else {
		event, err = s.store.AttachmentInfo(sid, id)
	}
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
	_, writeErr := file.Write(event.Data)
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
