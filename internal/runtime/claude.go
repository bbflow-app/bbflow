package runtime

import (
	"encoding/json"

	"bbflow/internal/protocol"
)

// Claude Code waits for another input line after the result. Close stdin at
// that point so that it saves its session and exits before any queued turn.
type claudeChat struct{ *pipeApprovals }

func (c *claudeChat) Receive(line []byte) {
	var event struct {
		Type    string
		ID      pipeRequestID `json:"request_id"`
		Request json.RawMessage
	}
	if json.Unmarshal(line, &event) != nil {
		return
	}
	switch event.Type {
	case "result":
		c.End()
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
