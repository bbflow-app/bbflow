package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
)

// CodexTurn starts one local app server. Only the thread ID survives a turn.
type CodexTurn struct {
	Resume history.NativeSessionID
	Text   string
	Images []string
}

func (t *CodexTurn) input() []map[string]string {
	var input []map[string]string
	if t.Text != "" {
		input = append(input, map[string]string{"type": "text", "text": t.Text})
	}
	for _, path := range t.Images {
		input = append(input, map[string]string{"type": "localImage", "path": path})
	}
	return input
}

// The run loop owns the protocol state. Receive hands it each recorded
// line in order. Closing closed releases the reader during shutdown.
type codexChat struct {
	*pipeApprovals
	lines   chan []byte
	steers  chan codexSteer
	closed  chan struct{}
	once    sync.Once
	thread  history.NativeSessionID
	turn    CodexTurnID
	changes map[CodexItemID]json.RawMessage
}

type codexRequestID string
type CodexTurnID string
type CodexItemID string

func newCodexChat(a *pipeApprovals) *codexChat {
	return &codexChat{pipeApprovals: a, lines: make(chan []byte), steers: make(chan codexSteer), closed: make(chan struct{}), changes: make(map[CodexItemID]json.RawMessage)}
}

func (c *codexChat) Receive(line []byte) {
	select {
	case c.lines <- line:
	case <-c.closed:
	}
}

func (c *codexChat) End() {
	c.once.Do(func() {
		close(c.closed)
		c.pipeApprovals.End()
	})
}

func (c *codexChat) call(method string, id int, params any) error {
	m := map[string]any{"method": method, "params": params}
	if id != 0 {
		m["id"] = id
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.send(m)
}

type codexPolicy struct{ sandbox, reviewer, approval, resultType string }

func policyForCodex(permission string) (codexPolicy, error) {
	switch permission {
	case "":
		return codexPolicy{}, nil
	case "ask":
		return codexPolicy{"workspace-write", "user", "on-request", "workspaceWrite"}, nil
	case "approve-for-me":
		return codexPolicy{"workspace-write", "auto_review", "on-request", "workspaceWrite"}, nil
	case "read-only":
		return codexPolicy{"read-only", "user", "on-request", "readOnly"}, nil
	case "full-access":
		return codexPolicy{"danger-full-access", "", "never", "dangerFullAccess"}, nil
	default:
		return codexPolicy{}, errors.New("unknown Codex permission mode")
	}
}

func (c *codexChat) run(r Launch, dir string) error {
	defer c.End()
	t := r.Chat.Codex
	policy, err := policyForCodex(r.Choices.Permission)
	if err != nil {
		return err
	}
	if err = c.call("initialize", 1, map[string]any{"clientInfo": map[string]string{"name": "bbflow", "title": "bbflow", "version": r.Chat.Version}}); err != nil {
		return err
	}
	expected := codexRequestID("1")
	stop := c.ctx.Done()
	var timeout <-chan time.Time
	steerID := 4 // initialize, thread, turn and interrupt use IDs 1 to 4.
	var reply chan error
	var steers <-chan codexSteer
	defer func() {
		if reply != nil {
			reply <- errors.New("Codex ended before confirming the message")
		}
	}()
	for {
		select {
		case req := <-steers:
			if reply != nil {
				req.reply <- ErrSteerRejected
				continue
			}
			steerID++
			if err := c.writeSteer(req, steerID); err != nil {
				req.reply <- err
				if !errors.Is(err, ErrSteerRejected) {
					return err
				}
				continue
			}
			reply = req.reply
		case <-stop:
			if c.turn == "" {
				return c.ctx.Err()
			}
			if err = c.call("turn/interrupt", 4, map[string]any{"threadId": c.thread, "turnId": c.turn}); err != nil {
				return err
			}
			stop = nil
			timeout = time.After(2 * time.Second)
		case <-timeout:
			return c.ctx.Err()
		case <-c.closed:
			return errors.New("Codex closed the connection before the turn ended")
		case line := <-c.lines:
			var m struct {
				Method     string
				ID, Params json.RawMessage
				Error      *struct{ Message string }
				Result     struct {
					Thread            struct{ ID history.NativeSessionID }
					Turn              struct{ ID CodexTurnID }
					TurnID            CodexTurnID
					ApprovalPolicy    json.RawMessage
					ApprovalsReviewer string
					Sandbox           struct{ Type string }
				}
			}
			if json.Unmarshal(line, &m) != nil {
				continue
			}
			if m.Method != "" {
				finished, err := c.event(m.Method, m.ID, m.Params)
				if finished || err != nil {
					return err
				}
				continue
			}
			if reply != nil && string(m.ID) == strconv.Itoa(steerID) {
				switch {
				case m.Error != nil:
					reply <- fmt.Errorf("%w: %s", ErrSteerRejected, m.Error.Message)
				case m.Result.TurnID != c.turn:
					reply <- errors.New("Codex did not confirm the active turn")
				default:
					reply <- nil
				}
				reply = nil
				continue
			}
			if codexRequestID(m.ID) != expected || expected == "" {
				continue
			}
			if m.Error != nil {
				return fmt.Errorf("Codex: %s", m.Error.Message)
			}
			if err = c.ctx.Err(); err != nil {
				return err
			}
			switch expected {
			case "1":
				if err = c.call("initialized", 0, struct{}{}); err != nil {
					return err
				}
				params := map[string]any{"cwd": dir}
				if r.Choices.Model != "" {
					params["model"] = r.Choices.Model
				}
				if policy.sandbox != "" {
					params["sandbox"] = policy.sandbox
					params["approvalPolicy"] = policy.approval
				}
				if policy.reviewer != "" {
					params["approvalsReviewer"] = policy.reviewer
				}
				method := "thread/start"
				if t.Resume != "" {
					method = "thread/resume"
					params["threadId"] = t.Resume
					params["excludeTurns"] = true
				}
				if err = c.call(method, 2, params); err != nil {
					return err
				}
				expected = "2"
			case "2":
				got := m.Result
				c.thread = got.Thread.ID
				if !plugin.ValidNativeID(string(c.thread)) || (t.Resume != "" && t.Resume != c.thread) {
					return errors.New("Codex returned an unexpected thread")
				}
				if policy.sandbox != "" && (got.Sandbox.Type != policy.resultType || string(got.ApprovalPolicy) != fmt.Sprintf("%q", policy.approval) || policy.reviewer != "" && got.ApprovalsReviewer != policy.reviewer) {
					return errors.New("Codex did not apply the selected permissions")
				}
				params := map[string]any{"threadId": c.thread, "input": t.input()}
				if r.Choices.Effort != "" {
					params["effort"] = r.Choices.Effort
				}
				if r.Before != nil {
					if err = r.Before(); err != nil {
						return err
					}
				}
				err = c.call("turn/start", 3, params)
				if r.After != nil {
					r.After(err)
				}
				if err != nil {
					return err
				}
				expected = "3"
			case "3":
				c.turn = m.Result.Turn.ID
				if c.turn == "" {
					return errors.New("Codex returned no turn ID")
				}
				steers = c.steers
				expected = ""
			}
		}
	}
}

func (c *codexChat) event(method string, id, raw json.RawMessage) (bool, error) {
	var p struct {
		ThreadID  history.NativeSessionID
		TurnID    CodexTurnID
		ItemID    CodexItemID
		RequestID json.RawMessage
		Turn      struct {
			ID     CodexTurnID
			Status string
		}
		Item struct {
			ID      CodexItemID
			Type    string
			Changes json.RawMessage
		}
		Permissions            json.RawMessage
		Command                string
		NetworkApprovalContext json.RawMessage
		AvailableDecisions     []json.RawMessage
	}
	valid := json.Unmarshal(raw, &p) == nil && c.turn != "" && p.ThreadID == c.thread
	current := valid && p.TurnID == c.turn
	if len(id) == 0 {
		switch {
		case valid && method == "turn/completed" && p.Turn.ID == c.turn:
			if p.Turn.Status != "completed" {
				return true, fmt.Errorf("Codex turn %s", p.Turn.Status)
			}
			return true, nil
		case valid && method == "serverRequest/resolved":
			c.cancel(pipeRequestID(p.RequestID))
		case current && method == "item/started" && p.Item.Type == "fileChange":
			delete(c.changes, p.Item.ID)
			if len(c.changes) < 8 && len(p.Item.Changes) <= 128<<10 {
				c.changes[p.Item.ID] = p.Item.Changes
			}
		case current && method == "item/completed":
			delete(c.changes, p.Item.ID)
			c.mu.Lock()
			c.requests = slices.DeleteFunc(c.requests, func(r pipeRequest) bool { return r.item == p.Item.ID })
			c.mu.Unlock()
		}
		return false, nil
	}
	view := protocol.ChatPermission{Allow: current && p.ItemID != "" && len(raw) <= 128<<10}
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil || args == nil {
		args = map[string]json.RawMessage{}
		view.Allow = false
	}
	switch method {
	case "item/commandExecution/requestApproval":
		view.Title = "Run command"
		if p.AvailableDecisions != nil {
			view.Allow = view.Allow && slices.ContainsFunc(p.AvailableDecisions, func(choice json.RawMessage) bool { return string(choice) == `"accept"` })
		}
		view.Allow = view.Allow && (p.Command != "" || len(p.NetworkApprovalContext) > 0 && p.NetworkApprovalContext[0] == '{')
	case "item/fileChange/requestApproval":
		view.Title = "File changes"
		changes := c.changes[p.ItemID]
		var files []struct {
			Path string
			Kind struct{ Type string }
		}
		view.Allow = view.Allow && json.Unmarshal(changes, &files) == nil && len(files) > 0
		for _, file := range files {
			if file.Path == "" || file.Kind.Type == "" {
				view.Allow = false
			}
		}
		args["changes"] = changes
	case "item/permissions/requestApproval":
		view.Title = "Additional permissions"
		view.ForTurn = true
		view.Allow = view.Allow && len(p.Permissions) > 2 && p.Permissions[0] == '{'
	default:
		c.writeMu.Lock()
		defer c.writeMu.Unlock()
		return false, c.send(map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "Unsupported Codex request"}})
	}
	if view.Allow {
		data, _ := json.Marshal(map[string]any{"method": method, "params": args})
		view.Input = string(data)
	}
	c.ask(pipeRequestID(id), p.ItemID, view, func(allow bool) error {
		result := map[string]any{"decision": "decline"}
		if view.ForTurn {
			result = map[string]any{"permissions": struct{}{}, "scope": "turn"}
			if allow {
				result["permissions"] = p.Permissions
			}
		} else if allow {
			result["decision"] = "accept"
		}
		return c.send(map[string]any{"id": id, "result": result})
	})
	return false, nil
}
