package server

import (
	"bbflow/internal/history"
	agent "bbflow/internal/runtime"
)

// A chat keeps one connection. A turn still has its own run, recording,
// cancellation and draft. Views never own the connection.
func (s *Server) connection(id history.SessionID) *agent.Connection {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.connections[id]
}

func (s *Server) closeConnection(id history.SessionID) bool {
	s.mu.Lock()
	c := s.connections[id]
	delete(s.connections, id)
	s.mu.Unlock()
	if c == nil {
		return false
	}
	stopped, _ := c.Close()
	return stopped
}
