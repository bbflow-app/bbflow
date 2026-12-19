package server

import (
	"context"
	"errors"
	"log"
	"strings"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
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
		return protocol.Composer{}, errors.New("the agent is still starting this turn")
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
