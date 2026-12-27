package runtime

import (
	"encoding/json"
	"slices"

	"bbflow/internal/protocol"
)

type claudeChat struct {
	*pipeApprovals
	turn  ClaudeTurn // writeMu serializes results with follow-ups.
	limit func(string, float64, int64)
}

// ClaudeTurn lets the live process and the transcript agree on which
// result ends the turn. Claude can reply again when a background task ends.
type ClaudeTurn struct {
	LastInput     string
	background    bool
	reportsInputs bool
}

// System reads the complete list of background tasks. An empty list
// precedes Claude's reply to the last task, so wait for the next result.
func (t *ClaudeTurn) System(subtype string, line []byte) {
	if subtype != "background_tasks_changed" {
		return
	}
	var event struct{ Tasks []struct{} }
	if json.Unmarshal(line, &event) == nil && event.Tasks != nil {
		t.background = len(event.Tasks) > 0
	}
}

// ResultPending records which input Claude answered. A task reply can
// omit the UUID list even when a follow-up is pending. Older CLIs never
// report UUIDs and need EOF to exit. An error ends the wait in either case.
func (t *ClaudeTurn) ResultPending(ids []string, failed bool) bool {
	t.reportsInputs = t.reportsInputs || len(ids) > 0
	if !failed && t.reportsInputs && t.LastInput != "" && !slices.Contains(ids, t.LastInput) {
		return true
	}
	t.LastInput = ""
	return !failed && t.background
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
		Subtype string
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
	case "system":
		c.turn.System(event.Subtype, line)
		return
	case "result":
		c.writeMu.Lock()
		if !c.turn.ResultPending(event.Inputs, event.IsError) {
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
