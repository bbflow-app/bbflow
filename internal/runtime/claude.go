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
	waitIdle      bool
	answered      bool
}

// ClaudeInput identifies the opening message and each subsequent follow-up.
func ClaudeInput(line []byte) string {
	var m struct{ Type, UUID string }
	if json.Unmarshal(line, &m) == nil && m.Type == "user" {
		return m.UUID
	}
	return ""
}

// Status reports whether Claude is idle after its last answer. A task can
// finish during another reply. Claude then emits both results before idle.
func (t *ClaudeTurn) Status(kind, subtype string, line []byte) bool {
	if kind == "system" && subtype == "init" {
		t.answered = false
	}
	if kind != "command_lifecycle" && subtype != "session_state_changed" && subtype != "background_tasks_changed" {
		return false
	}
	var event struct {
		State   string
		Command string `json:"command_uuid"`
		Tasks   []struct{ Ambient bool }
	}
	if json.Unmarshal(line, &event) != nil {
		return false
	}
	switch {
	case kind == "command_lifecycle":
		// A follow-up can replace LastInput before the first queued event.
		if event.State == "queued" && event.Command != "" {
			t.reportsInputs = true
		}
	case subtype == "background_tasks_changed" && event.Tasks != nil:
		t.background = slices.ContainsFunc(event.Tasks, func(task struct{ Ambient bool }) bool { return !task.Ambient })
	case subtype == "session_state_changed":
		if event.State == "running" {
			// On resume Claude can report a stopped task's result and
			// go idle before it even queues the opening message.
			t.reportsInputs = true
			t.waitIdle = true
			t.answered = false
		}
		return event.State == "idle" && t.answered && !t.background && t.LastInput == ""
	}
	return false
}

// ResultPending records which input Claude answered. A task reply can
// omit the UUID list even when a follow-up is pending. Older CLIs never
// report UUIDs and need EOF to exit. An error ends the wait in either case.
func (t *ClaudeTurn) ResultPending(ids []string, failed bool) bool {
	t.answered = false
	t.reportsInputs = t.reportsInputs || len(ids) > 0
	if !failed && t.reportsInputs && t.LastInput != "" && !slices.Contains(ids, t.LastInput) {
		return true
	}
	t.LastInput = ""
	t.answered = !failed && !t.background
	return !failed && (t.background || t.waitIdle)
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
	case "system", "command_lifecycle", "result":
		c.writeMu.Lock()
		defer c.writeMu.Unlock()
		var done bool
		if event.Type == "result" {
			done = !c.turn.ResultPending(event.Inputs, event.IsError)
		} else {
			done = c.turn.Status(event.Type, event.Subtype, line)
		}
		if done {
			c.End()
		}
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
