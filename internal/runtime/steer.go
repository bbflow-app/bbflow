package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"bbflow/internal/history"
)

// ErrSteerRejected means the input was not accepted. Any other error
// after the send attempt leaves delivery uncertain.
var ErrSteerRejected = errors.New("the agent did not accept the message")

// Steer addresses one live process. It never launches a turn, cancels
// work, or retries a write. Approval replies share the same write lock.
func (c *Connection) Steer(run history.RunID, codex *CodexTurn, claude string) error {
	if c == nil || run == "" {
		return ErrSteerRejected
	}
	p := c.get()
	if p == nil {
		return ErrSteerRejected
	}
	p.mu.Lock()
	current := p.run
	p.mu.Unlock()
	if current != run {
		return ErrSteerRejected
	}
	switch a := p.live.(type) {
	case *claudeChat:
		if claude != "" {
			return a.steer(p, claude)
		}
	case *codexChat:
		if codex != nil {
			return a.steer(p, codex)
		}
	}
	return ErrSteerRejected
}

func (c *claudeChat) steer(p *chatProcess, line string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	ended := c.ended
	c.mu.Unlock()
	if ended || c.ctx.Err() != nil {
		return ErrSteerRejected
	}
	var input struct{ UUID string }
	if json.Unmarshal([]byte(line), &input) != nil || input.UUID == "" {
		return ErrSteerRejected
	}
	if err := p.write([]byte(line)); err != nil {
		return err
	}
	c.lastInput = input.UUID
	return nil
}

type codexSteer struct {
	process *chatProcess
	input   *CodexTurn
	reply   chan error
}

func (c *codexChat) steer(p *chatProcess, input *CodexTurn) error {
	req := codexSteer{p, input, make(chan error, 1)}
	timer := time.NewTimer(chatWriteWait)
	defer timer.Stop()
	select {
	case c.steers <- req:
	case <-c.closed:
		return ErrSteerRejected
	case <-c.ctx.Done():
		return ErrSteerRejected
	case <-timer.C:
		return ErrSteerRejected
	}
	select {
	case err := <-req.reply:
		return err
	case <-timer.C:
		return errors.New("timed out waiting for Codex to accept the message")
	}
}

// Only the protocol loop reads the active thread and turn IDs.
func (c *codexChat) writeSteer(req codexSteer, id int) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.ctx.Err() != nil || c.turn == "" {
		return ErrSteerRejected
	}
	data, err := json.Marshal(map[string]any{"id": id, "method": "turn/steer", "params": map[string]any{
		"threadId": c.thread, "expectedTurnId": c.turn, "input": req.input.input(),
	}})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSteerRejected, err)
	}
	return req.process.write(data)
}
