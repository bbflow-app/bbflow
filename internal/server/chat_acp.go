package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"bbflow/internal/protocol"
)

// An ACP turn records the JSON-RPC messages between bbflow and the CLI: a stdin event
// for each message that bbflow sent, and a stdout event for each message of the CLI. The
// steps of the turn come from the session updates after the prompt. Updates before it
// replay the history of session/load.

// acpMessage is a JSON-RPC message of an ACP turn.
type acpMessage struct {
	ID      json.RawMessage `json:"id"`
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// acpToolCall is a tool call of a tool_call or a tool_call_update, or of a permission
// request. An update has only the fields that changed. Name is not in ACP, but agents
// such as Antigravity send it.
type acpToolCall struct {
	ToolCallID string          `json:"toolCallId"`
	Title      string          `json:"title"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	Content    json.RawMessage `json:"content"`
	RawInput   json.RawMessage `json:"rawInput"`
	RawOutput  json.RawMessage `json:"rawOutput"`
}

type acpPermission struct {
	step   int
	reject string
}

// acpState is the ACP part of a chatParser. The agent sends a text or a thought in
// chunks. The chunks of one kind in a row make one step. text collects the chunks of the
// open step, and chunk is the index of that step, or -1 until a chunk has a character
// other than a space. base is the number of steps when the chunks began.
type acpState struct {
	session, prompt, message string
	permissions              map[string]acpPermission
	context, usage           string
	plan                     int
	resume                   bool
	prompted                 bool
	open                     bool
	kind                     protocol.ChatStepKind
	chunk                    int
	base                     int
	text                     strings.Builder
}

// acpMessageOf reads a JSON-RPC message, and tells if the line was one.
func acpMessageOf(line []byte) (acpMessage, bool) {
	var m acpMessage
	if !bytes.Contains(line, []byte(`"jsonrpc"`)) || json.Unmarshal(line, &m) != nil || m.JSONRPC != "2.0" {
		return m, false
	}
	return m, true
}

// acpSent handles a message that bbflow sent to the CLI.
func (p *chatParser) acpSent(line []byte) {
	m, ok := acpMessageOf(line)
	if !ok {
		return
	}
	if m.Method == "" {
		key := string(m.ID)
		if pending, ok := p.acp.permissions[key]; ok {
			delete(p.acp.permissions, key)
			var result struct {
				Outcome struct{ Outcome, OptionID string }
			}
			if json.Unmarshal(m.Result, &result) == nil && result.Outcome.Outcome == "selected" &&
				result.Outcome.OptionID == pending.reject && pending.reject != "" {
				p.denied = append(p.denied, pending.step)
			}
		}
	}
	if m.Method != "session/prompt" {
		return
	}
	var params struct {
		SessionID string `json:"sessionId"`
	}
	json.Unmarshal(m.Params, &params)
	p.acp.prompted = true
	p.acp.session, p.acp.prompt = params.SessionID, string(m.ID)
	// The next turn resumes the session only when the agent can.
	if p.acp.resume {
		p.turn.Native = nativeID(params.SessionID, p.turn.Native)
	}
}

// acpReceived handles a line of the CLI, and tells if it was a JSON-RPC message.
func (p *chatParser) acpReceived(line []byte) bool {
	m, ok := acpMessageOf(line)
	if !ok {
		return false
	}
	switch {
	case !p.acp.prompted:
		// The initialize result tells if the agent can resume a session. The other
		// messages before the prompt set up the session. The run detail has the error
		// that ends a turn there.
		var result struct {
			Capabilities *struct {
				LoadSession bool `json:"loadSession"`
				Session     struct {
					Resume *json.RawMessage `json:"resume"`
				} `json:"sessionCapabilities"`
			} `json:"agentCapabilities"`
		}
		if m.Method == "" && json.Unmarshal(m.Result, &result) == nil && result.Capabilities != nil {
			p.acp.resume = result.Capabilities.LoadSession || result.Capabilities.Session.Resume != nil
		}
	case p.turn.Result:
	case m.Method == "session/update":
		p.acpUpdate(m.Params)
	case m.Method == "session/request_permission":
		var params struct {
			SessionID string
			ToolCall  acpToolCall `json:"toolCall"`
			Options   []struct{ Kind, OptionID string }
		}
		json.Unmarshal(m.Params, &params)
		if params.SessionID != p.acp.session {
			return true
		}
		p.acpTool(params.ToolCall)
		if p.acp.permissions == nil {
			p.acp.permissions = map[string]acpPermission{}
		}
		for _, o := range params.Options {
			if o.Kind == "reject_once" {
				p.acp.permissions[string(m.ID)] = acpPermission{p.tools[params.ToolCall.ToolCallID], o.OptionID}
			}
		}
	case m.Method != "" || string(m.ID) != p.acp.prompt:
	case m.Error != nil:
		p.endChunk()
		p.turn.Result, p.turn.ReplyError, p.turn.Reply = true, true, m.Error.Message
	default:
		var result struct {
			StopReason string `json:"stopReason"`
			Usage      struct{ TotalTokens, InputTokens, OutputTokens int64 }
		}
		if json.Unmarshal(m.Result, &result) != nil || result.StopReason == "" {
			break
		}
		p.endChunk()
		p.turn.Result, p.turn.Reply = true, p.reply
		u := result.Usage
		if u.TotalTokens > 0 || u.InputTokens > 0 || u.OutputTokens > 0 {
			total := u.TotalTokens
			if total == 0 {
				total = u.InputTokens + u.OutputTokens
			}
			p.acp.usage = fmt.Sprintf("%d tokens", total)
			if u.InputTokens > 0 || u.OutputTokens > 0 {
				p.acp.usage += fmt.Sprintf(" (%d input, %d output)", u.InputTokens, u.OutputTokens)
			}
		}
		switch result.StopReason {
		case "end_turn":
		case "cancelled":
			p.turn.Reply = "Cancelled."
		case "max_tokens":
			p.turn.ReplyError, p.turn.Reply = true, "The agent reached its token limit."
		case "max_turn_requests":
			p.turn.ReplyError, p.turn.Reply = true, "The agent reached its request limit for this turn."
		case "refusal":
			p.turn.ReplyError, p.turn.Reply = true, "The agent declined the request."
		default:
			p.turn.ReplyError, p.turn.Reply = true, "The agent stopped: "+result.StopReason+"."
		}
	}
	return true
}

// acpUpdate handles a session update of the turn.
func (p *chatParser) acpUpdate(raw json.RawMessage) {
	var params struct {
		SessionID string
		Update    struct {
			MessageID  string
			Used, Size int64
			Entries    []struct{ Content, Status string }
			acpToolCall
			SessionUpdate string `json:"sessionUpdate"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &params) != nil {
		return
	}
	if params.SessionID != p.acp.session {
		return
	}
	update := params.Update
	if (update.SessionUpdate == "agent_message_chunk" || update.SessionUpdate == "agent_thought_chunk") && p.acp.message != update.MessageID {
		p.endChunk()
		p.acp.message = update.MessageID
	}
	switch update.SessionUpdate {
	case "agent_message_chunk":
		if !p.media(update.Content) {
			p.acpChunk(protocol.ChatText, acpBlockText(update.Content))
		}
	case "agent_thought_chunk":
		p.acpChunk(protocol.ChatThinking, acpBlockText(update.Content))
	case "plan":
		var lines []string
		for _, entry := range update.Entries {
			mark := "○"
			switch entry.Status {
			case "completed":
				mark = "✓"
			case "in_progress":
				mark = "▶"
			}
			lines = append(lines, mark+" "+entry.Content)
		}
		step := protocol.ChatStep{Kind: protocol.ChatText, Name: "Plan", Text: cut(strings.Join(lines, "\n"), chatStepText)}
		if p.acp.plan == 0 {
			p.endChunk()
			p.turn.Steps = append(p.turn.Steps, step)
			p.acp.plan = len(p.turn.Steps)
		} else {
			p.turn.Steps[p.acp.plan-1] = step
		}
	case "usage_update":
		p.acp.context = fmt.Sprintf("%d of %d context tokens", update.Used, update.Size)
	case "tool_call", "tool_call_update":
		p.acpTool(update.acpToolCall)
	}
}

// acpChunk adds a chunk of a text or a thought.
func (p *chatParser) acpChunk(kind protocol.ChatStepKind, text string) {
	a := &p.acp
	last := len(p.turn.Steps)
	if !a.open || a.kind != kind || (a.chunk >= 0 && a.chunk != last-1) || (a.chunk < 0 && a.base != last) {
		p.endChunk()
		a.open, a.kind, a.chunk, a.base = true, kind, -1, last
	}
	a.text.WriteString(text)
	if a.chunk < 0 && strings.TrimSpace(text) != "" {
		a.chunk = last
		p.turn.Steps = append(p.turn.Steps, protocol.ChatStep{Kind: kind})
	}
}

// endChunk sets the text of the step of the open chunks. The latest text is the reply.
func (p *chatParser) endChunk() {
	a := &p.acp
	if !a.open {
		return
	}
	if a.chunk >= 0 {
		text := strings.TrimSpace(a.text.String())
		p.turn.Steps[a.chunk].Text = cut(text, chatStepText)
		if a.kind == protocol.ChatText {
			p.reply = text
		}
	}
	a.open, a.chunk = false, -1
	a.text.Reset()
}

// acpTool adds or updates the step of a tool call.
func (p *chatParser) acpTool(call acpToolCall) {
	step := protocol.ChatStep{Kind: protocol.ChatTool}
	if i, ok := p.tools[call.ToolCallID]; ok {
		step = p.turn.Steps[i]
	}
	switch {
	case call.Name != "":
		step.Name = call.Name
	case call.Kind != "" && step.Name == "":
		step.Name = call.Kind
	case step.Name == "":
		step.Name = "tool"
	}
	if input := string(call.RawInput); input != "" && input != "null" {
		step.Input = toolInput(call.RawInput)
	} else if call.Title != "" && step.Input == "" {
		step.Input = cut(strings.Join(strings.Fields(call.Title), " "), chatInputText)
	}
	switch call.Status {
	case "completed", "failed", "cancelled":
		step.Done, step.Error = true, call.Status != "completed"
	case "pending", "in_progress":
		step.Done, step.Error = false, false
	}
	if output := acpOutput(call.Content); output != "" {
		step.Output = cut(output, chatStepOutput)
	} else if output := acpRawText(call.RawOutput); output != "" {
		step.Output = cut(output, chatStepOutput)
	}
	p.step(call.ToolCallID, step)
}

// acpBlockText gives the text of a content block, or its type for another block.
func acpBlockText(raw json.RawMessage) string {
	var block struct {
		Type      string `json:"type"`
		Text      string `json:"text"`
		URI, Name string
		Resource  struct{ URI, Text string }
	}
	if json.Unmarshal(raw, &block) != nil || block.Type == "" {
		return ""
	}
	if block.Type == "text" {
		return block.Text
	}
	switch block.Type {
	case "resource":
		return strings.TrimSpace(block.Resource.URI + "\n" + block.Resource.Text)
	case "resource_link":
		return strings.TrimSpace(block.Name + " " + block.URI)
	}
	return fmt.Sprintf("[%s]", block.Type)
}

// acpOutput gives the text of the content of a tool call.
func acpOutput(raw json.RawMessage) string {
	var items []struct {
		Type             string          `json:"type"`
		Content          json.RawMessage `json:"content"`
		Path             string          `json:"path"`
		OldText, NewText string
	}
	if json.Unmarshal(raw, &items) != nil {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		switch item.Type {
		case "content":
			parts = append(parts, acpBlockText(item.Content))
		case "diff":
			parts = append(parts, acpDiff(item.Path, item.OldText, item.NewText))
		default:
			parts = append(parts, fmt.Sprintf("[%s]", item.Type))
		}
	}
	return strings.Join(parts, "\n")
}

// acpRawText gives the raw output of a tool call: a string, or compact JSON. An empty
// object has no text.
func acpRawText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil {
		return ""
	}
	if output := compact.String(); output != "{}" && output != "null" && output != "[]" {
		return output
	}
	return ""
}

// acpDiff leaves out the common prefix and suffix and shows the changed range.
func acpDiff(path, oldText, newText string) string {
	lines := func(text string) []string {
		if text == "" {
			return nil
		}
		return strings.Split(text, "\n")
	}
	a, b := lines(oldText), lines(newText)
	start := 1
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
		start++
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	var out strings.Builder
	fmt.Fprintf(&out, "[diff %s] line %d", path, start)
	for _, line := range a {
		out.WriteString("\n- " + line)
	}
	for _, line := range b {
		out.WriteString("\n+ " + line)
	}
	return out.String()
}

// Only preview small, embedded media. Never fetch a URI from an agent.
func (p *chatParser) media(raw json.RawMessage) bool {
	var b struct{ Type, MimeType, Data string }
	if json.Unmarshal(raw, &b) != nil || b.Type != "image" && b.Type != "audio" {
		return false
	}
	p.endChunk()
	step := protocol.ChatStep{Kind: protocol.ChatText, Name: b.Type, Text: cut("["+b.Type+" "+b.MimeType+"]", chatInputText)}
	if len(b.Data) <= 256<<10 && len(b.MimeType) <= 128 {
		step.Input = b.MimeType
		step.Output = b.Data
	}
	p.turn.Steps = append(p.turn.Steps, step)
	return true
}
