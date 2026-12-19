package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

// pipeApprovals holds only live requests for one process. Serialize replies
// with each other, but release mu before recording a write in chatProcess.
type pipeApprovals struct {
	ctx        context.Context
	write      func([]byte) error
	closeInput func() error
	writeMu    sync.Mutex
	mu         sync.Mutex
	ended      bool
	batch      protocol.ChatPermissionID
	requests   []pipeRequest
}

type pipeRequestID string

type pipeRequest struct {
	id    pipeRequestID
	item  CodexItemID
	view  protocol.ChatPermission
	reply func(bool) error
}

func (c *pipeApprovals) End() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ended {
		c.ended = true
		c.requests = nil
		c.closeInput()
	}
}

func (c *pipeApprovals) Pending() protocol.ChatPermissionID {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.requests) == 0 || c.ctx.Err() != nil {
		return ""
	}
	return c.batch
}

func (c *pipeApprovals) Snapshot() *protocol.ChatAgent {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.requests) == 0 || c.ctx.Err() != nil {
		return nil
	}
	a := &protocol.ChatAgent{}
	for _, r := range c.requests {
		a.Requests = append(a.Requests, r.view)
	}
	return a
}

func (c *pipeApprovals) cancel(id pipeRequestID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = slices.DeleteFunc(c.requests, func(r pipeRequest) bool { return r.id == id })
}

func (c *pipeApprovals) ask(id pipeRequestID, item CodexItemID, view protocol.ChatPermission, reply func(bool) error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	if c.ended || c.ctx.Err() != nil {
		c.mu.Unlock()
		return
	}
	if i := slices.IndexFunc(c.requests, func(p pipeRequest) bool { return p.id == id }); i >= 0 {
		c.requests = slices.Delete(c.requests, i, i+1)
		view.Allow = false
	}
	if view.Allow && len(view.Input) <= 128<<10 && len(c.requests) < 8 {
		view.ID = protocol.ChatPermissionID(history.ID())
		r := pipeRequest{id, item, view, reply}
		if len(c.requests) == 0 {
			c.batch = r.view.ID
		}
		c.requests = append(c.requests, r)
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	reply(false)
}

func (c *pipeApprovals) Respond(id protocol.ChatPermissionID, allow bool) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	i := slices.IndexFunc(c.requests, func(r pipeRequest) bool { return r.view.ID == id })
	if i < 0 || c.ctx.Err() != nil {
		c.mu.Unlock()
		return errors.New("the permission request is no longer pending")
	}
	r := c.requests[i]
	c.requests = slices.Delete(c.requests, i, i+1)
	c.mu.Unlock()
	return r.reply(allow)
}

func (c *pipeApprovals) send(value any) error {
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.write(line)
}
