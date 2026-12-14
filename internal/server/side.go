package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/guard"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
	"bbflow/internal/terminal"
)

// A side terminal is an interactive shell for ad hoc work in the session workspace. It
// uses the same server emulator and frames as the session terminal. Unlike a session
// terminal, it takes the size of each view that joins it or sends a resize.
// It keeps no events in SQLite. It has no run, no session status, and no handoff. Each
// session has at most one live side terminal.

// openSide attaches a view to the side terminal of a session. With start, it starts a
// shell when the session has no live side terminal. Without start, a session without a
// live side terminal gets an inactive session message and history-end. A shell ID
// selects only that shell. A view of an ended shell must not join a later shell.
func (s *Server) openSide(ctx context.Context, conn *protocol.Conn, id history.SessionID, shell string, size protocol.Size, start bool) {
	if !terminal.ValidSize(size) {
		viewError(conn, errors.New("terminal size must be 2–512 columns and 1–256 rows"))
		return
	}
	// Serialize with archive and worktree removal. Two views cannot start two shells.
	r, err := func() (*runningSession, error) {
		s.launchMu.Lock()
		defer s.launchMu.Unlock()
		r := s.side(id)
		if r != nil && shell != "" && r.shell != shell {
			r = nil
		}
		var err error
		if r == nil && start {
			r, err = s.startSide(ctx, id, size)
		} else if r == nil {
			_, err = s.store.Session(id)
		}
		return r, err
	}()
	if err != nil {
		viewError(conn, err)
		return
	}
	if r == nil {
		if conn.Send(&pb.Event{Body: &pb.Event_Session{Session: &pb.OpenedSession{Session: string(id)}}}) == nil {
			conn.Send(&pb.Event{Body: &pb.Event_HistoryEnd{HistoryEnd: &pb.Empty{}}})
		}
		return
	}
	s.attach(conn, r, size, nil, "", false)
}

// startSide starts the shell of a side terminal. The caller holds launchMu.
func (s *Server) startSide(ctx context.Context, id history.SessionID, size protocol.Size) (*runningSession, error) {
	session, err := s.store.Session(id)
	if err != nil {
		return nil, err
	}
	if session.Archived {
		return nil, errors.New("restore the session before you open a side terminal")
	}
	if session.Run == nil && s.running(id) == nil {
		return nil, errors.New("start the session before you open a side terminal")
	}
	session.Workspace, err = agent.Canonical(session.Workspace)
	if err != nil {
		return nil, fmt.Errorf("the session workspace is not available: %w", err)
	}
	launch := agent.Launch{Run: protocol.Run{Workspace: session.Workspace, Size: size}}
	if launch.Shell, launch.Env, err = serverShell(); err != nil {
		return nil, err
	}
	runContext, cancel := context.WithCancel(ctx)
	r := &runningSession{id: id, controls: make(chan agent.Control, 16), cancel: cancel, done: make(chan struct{}), terminal: terminal.New(size), revision: 1, side: true, shell: history.ID()}
	s.mu.Lock()
	s.sides[id] = r
	s.mu.Unlock()
	s.wg.Add(1)
	task := fmt.Sprintf("session %s: side terminal", id)
	guard.Go(task, func() {
		defer s.wg.Done()
		defer cancel()
		// The side terminal leaves the server also after a panic in a step below.
		defer func() {
			s.mu.Lock()
			if s.sides[id] == r {
				delete(s.sides, id)
			}
			s.mu.Unlock()
			close(r.done)
		}()
		code := 1
		var err error
		failure := guard.Run(task, func() {
			code, err = agent.Side(runContext, s.info.DataDir, session, launch, r.controls, r.publish)
		})
		r.finish(code, "", errors.Join(err, failure))
	})
	return r, nil
}

func (s *Server) side(id history.SessionID) *runningSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sides[id]
}

// stopSide ends the shell of the side terminal and its foreground job. The session
// terminal continues. A shell ID stops only that shell. An empty ID stops the live shell.
func (s *Server) stopSide(id history.SessionID, shell string) (bool, error) {
	r := s.side(id)
	if r == nil || shell != "" && r.shell != shell {
		return false, nil
	}
	r.cancel()
	select {
	case <-r.done:
		return true, nil
	case <-time.After(10 * time.Second):
		return false, errors.New("the side terminal has not finished stopping")
	}
}
