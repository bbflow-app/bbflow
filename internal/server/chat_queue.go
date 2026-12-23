package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

// The draft and its files stay in history. Only the live turn remembers
// the instruction to send it, so a server restart cannot repeat a send.
func (s *Server) queueChat(sid history.SessionID, run history.RunID, revision int64, queued bool) (protocol.Composer, error) {
	r := s.running(sid)
	if r == nil || !r.chat {
		return protocol.Composer{}, errors.New("the chat turn has ended")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended || run == "" || r.runID != run {
		return protocol.Composer{}, errors.New("the chat turn has changed")
	}
	if r.delivering {
		return protocol.Composer{}, errors.New("a message is being delivered")
	}
	if (r.queued != 0) == queued || (!queued && r.queued != revision) {
		return protocol.Composer{}, errors.New("the queue has changed")
	}
	state, err := s.setQueued(sid, revision, queued)
	if err == nil {
		r.queued = 0
		if queued {
			r.queued = state.Draft.Revision
		}
	}
	return state, err
}

// Give each transition a revision so the draft watch orders it with edits
// and delivery receipts in every view. Keep the stored draft format unchanged.
func (s *Server) setQueued(sid history.SessionID, revision int64, queued bool) (protocol.Composer, error) {
	draft, err := s.latestDraft(sid)
	if err != nil {
		return protocol.Composer{}, err
	}
	if draft.Revision != revision {
		return protocol.Composer{}, history.ErrDraftChanged
	}
	if draft.Pending {
		return protocol.Composer{}, errors.New("check the pending send before queueing a message")
	}
	if strings.TrimSpace(draft.Text) == "" && len(draft.Attachments) == 0 {
		return protocol.Composer{}, errors.New("write a message or attach a file first")
	}
	return s.composerState(sid, &draft, s.store.SaveLatestDraft, queued)
}

// A stop or failure releases the draft. A newer draft, including a pending
// send with uncertain delivery, always wins.
func (s *Server) restoreQueued(r *runningSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := s.setQueued(r.id, r.queued, false); err != nil && !errors.Is(err, history.ErrDraftChanged) {
		log.Printf("session %s: cannot release the queued message: %v", r.id, err)
	}
	r.queued = 0
}

// A zero exit code alone does not confirm that the CLI completed the turn.
func (s *Server) sendQueued(ctx context.Context, r *runningSession, previous *agent.Launch, leave func()) error {
	record, err := s.store.RunRecord(r.id, previous.Chat.RunID)
	if err != nil {
		return err
	}
	var turn protocol.ChatTurn
	if err = s.readResult(ctx, record, nil, &turn); err != nil {
		return err
	}
	if !turn.Result || turn.ReplyError {
		return errors.New("the turn ended without a successful result")
	}
	// A queued send requires a successful exit, even for a reusable ACP
	// process. Only a resumable native session can receive the next turn.
	if c := previous.Chat.Connection; previous.Chat.UsesACP() && c != nil {
		if !plugin.ValidNativeID(string(c.ResumeID())) {
			return errors.New("the agent cannot resume after exit")
		}
		if _, err = c.Close(); err != nil {
			return err
		}
	}
	choices := previous.Choices
	request := protocol.Continue{
		Session: r.id, LatestRun: record.ID, Message: r.queued,
		Tool: previous.ToolID, Inputs: previous.Inputs,
		Model: choices.Model, Effort: choices.Effort, Permission: choices.Permission,
	}
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	leave()
	if err = ctx.Err(); err != nil {
		return err
	}
	session, run, err := s.prepareNext(&request, true, true)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		s.removeFirstMessage(r.id)
		return err
	}
	return s.startChat(session, run, r.queued)
}

// steerChat consumes the same revision that automatic delivery would use.
// Build attachments before claiming it, then recheck both run and revision.
func (s *Server) steerChat(sid history.SessionID, run history.RunID, revision int64) (protocol.Composer, error) {
	var empty protocol.Composer
	r := s.running(sid)
	if r == nil || !r.chat || run == "" || revision <= 0 || (r.toolType != builtin.ClaudeID && r.toolType != builtin.CodexID) {
		return empty, errors.New("this chat cannot accept a message during a turn")
	}
	connection := s.connection(sid)
	state, _, err := s.messageDraft(sid, revision)
	if err != nil {
		return empty, err
	}
	if !state.Queued {
		return empty, errors.New("the queue has changed")
	}
	first := &firstMessage{session: sid, draft: state.Draft, attachments: state.Attachments}
	var codex *agent.CodexTurn
	var claude string
	if r.toolType == builtin.CodexID {
		codex = &agent.CodexTurn{}
		codexFiles(codex, first)
	} else {
		_, claude, err = s.printFiles(plugin.Manifest{ID: builtin.ClaudeID}, "", first)
		if err != nil {
			return empty, err
		}
	}
	// Keep finish from starting the queued turn until the write has settled.
	// Do not hold the session mutex during pipe I/O or the agent's reply.
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	r.mu.Lock()
	if r.ended || r.runID != run || r.delivering || r.queued != revision {
		r.mu.Unlock()
		return empty, errors.New("the turn or its queued message has changed")
	}
	r.delivering = true
	r.mu.Unlock()
	claimed := false
	defer func() {
		r.mu.Lock()
		r.delivering = false
		if claimed {
			r.queued = 0
		}
		r.mu.Unlock()
	}()
	save := func(id history.SessionID, base int64, data []byte) (int64, error) {
		return s.store.SaveChatFollowUp(id, run, base, data)
	}
	draft := state.Draft
	draft.Pending = true
	// Save before writing for crash recovery. Publish this revision only
	// if there is no receipt, so a normal send never warns about delivery.
	pending, err := s.storeComposer(sid, &draft, save)
	if err != nil {
		return empty, err
	}
	claimed = true
	err = connection.Steer(run, codex, claude)
	if err != nil && !errors.Is(err, agent.ErrSteerRejected) {
		s.publishDraft(sid, pending)
		return empty, fmt.Errorf("message delivery is uncertain: %w", err)
	}
	// A definite rejection returns the message to the editor, never the queue.
	next := protocol.Draft{Revision: pending.Draft.Revision}
	if err != nil {
		next.Text = state.Draft.Text
		next.Attachments = state.Draft.Attachments
	}
	result, saveErr := s.saveComposer(sid, &next, save)
	if saveErr != nil {
		s.publishDraft(sid, pending)
	}
	return result, errors.Join(err, saveErr)
}
