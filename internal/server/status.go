package server

import (
	"context"
	"maps"
	"reflect"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

const (
	// An application redraws after an input, a size change, or a signal from a view.
	// Output in this time after one of them is not application activity.
	echoWindow = 300 * time.Millisecond
	// A change of the screen is application activity only when it lasts. This time after
	// the first change of a burst, the burst counts when the screen differs from the
	// screen before the burst. A change after this time also counts. A burst that put the
	// screen back as it was is quiet when the screen then stays the same for this time,
	// as a notice that an agent CLI shows and erases.
	settleTime = time.Second
	// A status watch finds a change in this time.
	watchInterval = 200 * time.Millisecond
)

// IdleAfter is the time without application output after which a live terminal is idle.
// Some agent CLIs write no output for several seconds while they work. The tests of the
// CLI shorten it.
var IdleAfter = 10 * time.Second

// activity derives running or idle from the output times of a live terminal. It is not
// durable. Only output that changes what a view shows, and does not change it back,
// counts. Idle means only that there was no such output recently. It does not mean that
// the application completed its work or is ready for input.
type activity struct {
	output time.Time // The start of the terminal, or its latest application output.
	view   time.Time // The latest input, size change, or signal from a view.
}

func (a *activity) viewAction(now time.Time) { a.view = now }

// afterEcho tells whether output at this time comes after the echo window of the latest
// view action.
func (a *activity) afterEcho(now time.Time) bool { return now.Sub(a.view) >= echoWindow }

// applicationOutput records application output at a time. The server knows that output
// is application output only after its burst ends, so the time can be in the past.
func (a *activity) applicationOutput(at time.Time) {
	if at.After(a.output) {
		a.output = at
	}
}

// burst holds the output events that changed the screen after the echo window, until
// the server knows whether the change lasts. The terminal keeps a mark of the screen
// before the first of them.
type burst struct {
	start, last time.Time // The times of the first and the latest change.
	events      []int64   // The sequences of the output events that changed the screen.
}

func (a *activity) status(now time.Time) protocol.SessionStatus {
	if now.Sub(a.output) < IdleAfter {
		return protocol.StatusRunning
	}
	return protocol.StatusIdle
}

// status gives a pending input request priority over activity.
func (r *runningSession) status(now time.Time) protocol.SessionStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statusLocked(now)
}

func (r *runningSession) statusLocked(now time.Time) protocol.SessionStatus {
	if r.ended {
		return protocol.StatusEnded
	}
	if r.wait.id != "" {
		return protocol.StatusWaiting
	}
	// A chat turn has no screen. It runs until its CLI ends.
	if r.chat {
		return protocol.StatusRunning
	}
	return r.activity.status(now)
}

// sessionStatus derives the one status that the UI shows for a session: draft,
// running, waiting, idle, or ended. The stored run and preparation states do not change.
// Worktree creation and process start show as running.
func (s *Server) sessionStatus(session history.Session, now time.Time) protocol.SessionStatus {
	if r := s.running(session.ID); r != nil {
		if status := r.status(now); status != protocol.StatusEnded {
			return status
		}
	}
	if session.Run == nil && session.Preparation != nil {
		switch session.Preparation.State {
		case history.PreparationDraft:
			return protocol.StatusDraft
		case history.PreparationCreating:
			return protocol.StatusRunning
		case history.PreparationLaunched, history.PreparationInterrupted:
		}
	}
	return protocol.StatusEnded
}

func (s *Server) sessionDetail(session history.Session) protocol.SessionDetail {
	detail := protocol.SessionDetail{Session: session, Status: s.sessionStatus(session, time.Now())}
	if run := session.Run; run != nil && !run.Status.Ended() {
		if r := s.running(session.ID); r != nil && r.canSteer() {
			r.mu.Lock()
			detail.CanSteer = !r.ended && r.runID == run.ID
			r.mu.Unlock()
		}
	}
	return detail
}

func (s *Server) liveStatuses(now time.Time) (map[history.SessionID]protocol.SessionStatus, map[history.SessionID]waitID) {
	s.mu.Lock()
	sessions := make([]*runningSession, 0, len(s.sessions))
	for _, r := range s.sessions {
		sessions = append(sessions, r)
	}
	s.mu.Unlock()
	waits := make(map[history.SessionID]waitID)
	statuses := make(map[history.SessionID]protocol.SessionStatus, len(sessions))
	for _, r := range sessions {
		r.mu.Lock()
		if status := r.statusLocked(now); status != protocol.StatusEnded {
			statuses[r.id] = status
			if r.wait.id != "" {
				waits[r.id] = r.wait.id
			}
		}
		r.mu.Unlock()
	}
	return statuses, waits
}

func sameRelease(a, b protocol.Release) bool {
	return reflect.DeepEqual(a, b)
}

// watchStatus sends the status of each live session, then all of them again after each
// change. It also sends them after a session title changes or the release check state
// changes. The statuses come from memory, not from the archive. A session whose terminal
// ended is absent. The view must send ping at least every 30 seconds. Closing the view
// only removes the watch.
func (s *Server) watchStatus(ctx context.Context, conn *protocol.Conn) {
	closed := make(chan struct{})
	guard.Go("status watch reader", func() {
		defer close(closed)
		for {
			conn.SetReadDeadline(time.Now().Add(30 * time.Second))
			message, err := conn.Receive()
			if err != nil || message.GetPing() == nil || conn.Send(&pb.Event{Body: &pb.Event_Pong{Pong: &pb.Empty{}}}) != nil {
				return
			}
		}
	})
	defer func() { conn.Close(); <-closed }()
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()
	var sent map[history.SessionID]protocol.SessionStatus
	var waits map[history.SessionID]waitID
	var titles int64
	var pluginsRev int64
	var shown protocol.Release
	for {
		next, pending := s.liveStatuses(time.Now())
		revision, pRev, release := s.titles.Load(), s.plugins.Load(), s.release()
		if sent == nil || !maps.Equal(sent, next) || !maps.Equal(waits, pending) || revision != titles || pRev != pluginsRev || !sameRelease(shown, release) {
			if conn.Send(statusEvent(next, pending, revision, pRev, release)) != nil {
				return
			}
			sent, waits, titles, pluginsRev, shown = next, pending, revision, pRev, release
		}
		select {
		case <-ctx.Done():
			return
		case <-closed:
			return
		case <-ticker.C:
		}
	}
}

func statusEvent(values map[history.SessionID]protocol.SessionStatus, pending map[history.SessionID]waitID, revision, plugins int64, release protocol.Release) *pb.Event {
	statuses := make(map[string]string, len(values))
	for id, status := range values {
		statuses[string(id)] = string(status)
	}
	waits := make(map[string]string, len(pending))
	for id, wait := range pending {
		waits[string(id)] = string(wait)
	}
	return &pb.Event{Body: &pb.Event_Statuses{Statuses: &pb.Statuses{Statuses: statuses, Waits: waits, Revision: revision, PluginsRevision: plugins, Release: bridge.ToRelease(release)}}}
}
