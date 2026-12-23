package runtime

import (
	"encoding/json"
	"slices"

	"bbflow/internal/protocol"
)

// Claude may process input sent during the final answer in a second
// response. Close stdin after the result that covers the latest input.
type claudeChat struct {
	*pipeApprovals
	lastInput string // protected by writeMu
	limit     func(string, float64, int64)
}

// ClaudePending is shared with replay. Older CLIs that omit the list
// still need EOF to exit. A failed result cannot promise another reply.
func ClaudePending(last string, ids []string, failed bool) bool {
	return last != "" && !failed && len(ids) > 0 && !slices.Contains(ids, last)
}

type claudeWindow struct {
	Status      string
	ResetsAt    int64
	Utilization *float64
}

func (c *claudeChat) readLimit(kind string, w claudeWindow) {
	if c.limit == nil || (kind != "five_hour" && kind != "seven_day") || w.ResetsAt <= 0 {
		return
	}
	switch w.Status {
	case "rejected":
		c.limit(kind, 100, w.ResetsAt)
	case "allowed", "allowed_warning", "":
		// The fraction can exceed one when a request runs past the cap.
		if w.Utilization != nil && *w.Utilization >= 0 {
			c.limit(kind, min(*w.Utilization, 1)*100, w.ResetsAt)
		}
	}
}

func (c *claudeChat) Receive(line []byte) {
	var event struct {
		Type    string
		IsError bool          `json:"is_error"`
		Inputs  []string      `json:"user_message_uuids"`
		ID      pipeRequestID `json:"request_id"`
		Request json.RawMessage
		Limit   struct {
			claudeWindow
			RateLimitType  string
			UnifiedWindows map[string]claudeWindow
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(line, &event) != nil {
		return
	}
	switch event.Type {
	case "rate_limit_event":
		l := event.Limit
		// A normal turn can report both windows with no top-level utilization.
		for _, kind := range []string{"five_hour", "seven_day"} {
			c.readLimit(kind, l.UnifiedWindows[kind])
		}
		c.readLimit(l.RateLimitType, l.claudeWindow)
		return
	case "result":
		c.writeMu.Lock()
		if !ClaudePending(c.lastInput, event.Inputs, event.IsError) {
			c.End()
		}
		c.writeMu.Unlock()
		return
	case "control_cancel_request":
		c.cancel(event.ID)
		return
	case "control_request":
	default:
		return
	}
	if event.ID == "" {
		return
	}
	var req struct {
		Subtype string
		Name    string `json:"tool_name"`
		Input   json.RawMessage
	}

	valid := len(event.Request) <= 128<<10 && json.Unmarshal(event.Request, &req) == nil &&
		req.Subtype == "can_use_tool" && req.Name != "" && len(req.Input) > 0 && req.Input[0] == '{'
	view := protocol.ChatPermission{Title: req.Name, Input: string(event.Request), Allow: valid}
	denial := "Permission denied"
	switch req.Name {
	case "AskUserQuestion":
		view.Allow = false
		denial = "This chat cannot collect answers through AskUserQuestion."
	case "ExitPlanMode":
		view.Title = "Exit Plan mode for the rest of this turn?"
	}
	c.ask(event.ID, "", view, func(allow bool) error {
		decision := map[string]any{"behavior": "deny", "message": denial}
		if allow {
			decision = map[string]any{"behavior": "allow", "updatedInput": req.Input}
		}
		return c.send(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "success", "request_id": event.ID, "response": decision,
		}})
	})
}
