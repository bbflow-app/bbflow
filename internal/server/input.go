package server

import (
	"context"
	"log"
	"strings"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

type waitID string

type inputWait struct {
	id     waitID
	cancel context.CancelFunc
}

// A wait has its own identity because a single run can ask several times.
// Viewing a prompt has no effect on the tool or the notification of the result.
func (s *workspaceAPI) InputViewed(_ context.Context, req *pb.InputViewedRequest) (*pb.InputViewedResult, error) {
	r := s.running(history.SessionID(req.Session))
	if r != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.ended && req.Wait != "" && r.wait.id == waitID(req.Wait) {
			r.wait.cancel()
			return &pb.InputViewedResult{Viewed: true}, nil
		}
	}
	return &pb.InputViewedResult{}, nil
}

// Monitor the live process even without a connected view. Only scan a changed
// terminal screen. A print turn has no interactive prompts.
func (s *Server) watchInput(ctx context.Context, r *runningSession, tool plugin.ID, acp *agent.Connection) {
	if acp == nil && tool != builtin.ClaudeID && tool != builtin.CodexID && tool != builtin.PiID && tool != builtin.AgyID {
		return
	}
	s.jobs.Add(1)
	guard.Go("input prompts", func() {
		defer s.jobs.Done()
		ticker := time.NewTicker(watchInterval)
		defer ticker.Stop()
		var revision int64
		var batch protocol.ChatPermissionID
		var pending bool
		var notify context.Context
		var due time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			var next protocol.ChatPermissionID
			if acp != nil {
				next = acp.Pending(r.run())
				pending = next != ""
			} else if rows, changed := r.promptRows(&revision); changed {
				pending = terminalPrompt(tool, rows)
			}
			// Check for a reply before sending, including on the tick when
			// the delay ends. Delivery must not hold up the status watch.
			if pending != (notify != nil) || next != batch {
				batch = next
				notify = r.changeWait(ctx, pending)
				due = time.Now().Add(10 * time.Second)
			}
			if notify != nil && !due.IsZero() && !time.Now().Before(due) {
				due = time.Time{}
				if notify.Err() == nil {
					s.sendInputPush(notify, r.id)
				}
			}
		}
	})
}

func (r *runningSession) promptRows(revision *int64) ([]string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.revision == *revision {
		return nil, false
	}
	*revision = r.revision
	return r.terminal.ScreenTail(16), true
}

func (r *runningSession) changeWait(ctx context.Context, pending bool) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.wait.cancel != nil {
		r.wait.cancel()
		r.wait = inputWait{}
	}
	if !pending || r.ended {
		return nil
	}
	notify, cancel := context.WithCancel(ctx)
	r.wait = inputWait{id: waitID(history.ID()), cancel: cancel}
	return notify
}

func (s *Server) sendInputPush(ctx context.Context, id history.SessionID) {
	s.jobs.Add(1)
	guard.Go("input notification", func() {
		defer s.jobs.Done()
		subs, err := s.store.PushSubscriptions("", s.info.Port)
		if err != nil {
			log.Printf("cannot read push subscriptions: %v", err)
			return
		}
		s.notifySession(ctx, subs, id, "Session needs your input")
	})
}

// These hints are specific to the interactive CLIs. Match the selection and
// footer together so an earlier question in the transcript does not count.
func terminalPrompt(tool plugin.ID, rows []string) bool {
	if len(rows) == 0 {
		return false
	}
	// The footer can wrap across two rows. Pi and Antigravity also show
	// a separator, a path or a model below it.
	text := strings.ToLower(strings.Join(rows, "\n"))
	footer := strings.ToLower(strings.Join(rows[max(0, len(rows)-2):], " "))
	switch tool {
	case builtin.ClaudeID:
		return strings.Contains(text, "❯ ") && strings.Contains(footer, "esc to cancel") &&
			(strings.Contains(footer, "enter to select") || strings.Contains(footer, "enter to confirm") ||
				strings.Contains(text, "1. yes") || strings.Contains(footer, "tab to amend"))
	case builtin.CodexID:
		return strings.Contains(text, "› ") && strings.Contains(footer, "enter") && strings.Contains(footer, "esc") &&
			(strings.Contains(text, "trust and continue") || strings.Contains(text, "yes, proceed") || strings.Contains(text, "yes, just this once"))
	case builtin.PiID:
		footer = strings.ToLower(strings.Join(rows[max(0, len(rows)-5):], " "))
		return strings.Contains(text, "→ ") && strings.Contains(footer, "↑↓ navigate") &&
			strings.Contains(footer, "enter select") && strings.Contains(footer, "escape/ctrl+c cancel")
	case builtin.AgyID:
		return strings.Contains(text, "> ") && strings.Contains(footer, "↑/↓ navigate") &&
			(strings.Contains(footer, "enter confirm") || strings.Contains(footer, "esc to cancel") && strings.Contains(text, "no, cancel"))
	}
	return false
}
