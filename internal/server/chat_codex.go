package server

import (
	"encoding/json"
	"slices"
	"strings"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

type codexReviewID string

type codexState struct {
	turn     agent.CodexTurnID
	message  agent.CodexItemID
	requests map[string]agent.CodexItemID
	reviews  map[codexReviewID]bool
	tokens   *int64
	retry    string
	updated  string
}

// Check all calls before the page size limit removes earlier steps.
func (c *codexState) activity(t *protocol.ChatTurn) {
	t.Retry, t.Reviewing = c.retry, len(c.reviews) > 0
	if !slices.ContainsFunc(t.Steps, func(s protocol.ChatStep) bool { return s.Kind == protocol.ChatTool && !s.Done }) {
		t.LastUpdate = c.updated
	}
}

// Recognize the recorded client handshake. Earlier Codex chats use the exec
// event format. Never infer an interactive connection from recorded requests.
func (p *chatParser) codexRPC(kind history.EventKind, line []byte) bool {
	if p.codex == nil && kind != history.EventStdin {
		return false
	}
	var m struct {
		Method, JSONRPC string
		ID              json.RawMessage
		Params          struct {
			ClientInfo struct{ Name string }
			ThreadID   string
			TurnID     agent.CodexTurnID
			ItemID     agent.CodexItemID
			ReviewID   codexReviewID
			WillRetry  bool
			Error      struct{ Message, AdditionalDetails string }
			Item       json.RawMessage
			Delta      string
			Plan       []planEntry
			TokenUsage struct {
				Total struct {
					TotalTokens                                                                                *int64
					InputTokens, OutputTokens, CachedInputTokens, CacheWriteInputTokens, ReasoningOutputTokens int64
				}
			}
			Turn struct {
				ID         agent.CodexTurnID
				Status     string
				DurationMS int64
				Error      struct{ Message string }
			}
		}
		Result struct {
			Turn        struct{ ID agent.CodexTurnID }
			Decision    string
			Permissions json.RawMessage
		}
	}
	if json.Unmarshal(line, &m) != nil {
		return p.codex != nil
	}
	a := m.Params
	if p.codex == nil {
		if m.Method != "initialize" || m.JSONRPC != "" || a.ClientInfo.Name != "bbflow" {
			return false
		}
		p.codex = &codexState{requests: map[string]agent.CodexItemID{}, reviews: map[codexReviewID]bool{}, updated: p.at}
	}
	c, t := p.codex, p.turn
	if t.Result {
		return true
	}
	if kind == history.EventStdin {
		if m.Method == "turn/start" {
			t.Native = nativeID(a.ThreadID, "")
		}
		if item, ok := c.requests[string(m.ID)]; ok && m.Method == "" {
			c.updated = p.at
			delete(c.requests, string(m.ID))
			if m.Result.Decision == "decline" || string(m.Result.Permissions) == "{}" {
				if i, ok := p.tools[string(item)]; ok {
					p.denied = append(p.denied, i)
				} else {
					p.unknown++
				}
			}
		}
		return true
	}
	if t.Native == "" {
		return true
	}
	if m.Method == "" && string(m.ID) == "3" && c.turn == "" {
		c.turn = m.Result.Turn.ID
	}
	if c.turn == "" || a.ThreadID != string(t.Native) {
		return true
	}
	if m.Method == "turn/completed" && a.Turn.ID == c.turn {
		c.retry = ""
		clear(c.reviews)
		t.DurationMS = a.Turn.DurationMS
		switch a.Turn.Status {
		case "completed":
			t.Result, t.Reply = true, p.reply
		case "failed":
			t.Result, t.ReplyError, t.Reply = true, true, a.Turn.Error.Message
			if t.Reply == "" {
				t.Reply = "Codex turn failed"
			}
		}
		return true
	}
	if a.TurnID != c.turn {
		return true
	}
	c.updated = p.at
	switch m.Method {
	case "error":
		c.retry = ""
		if a.WillRetry {
			message := strings.TrimSpace(a.Error.Message)
			if message == "" {
				message = "Codex is retrying"
			}
			if detail := strings.TrimSpace(a.Error.AdditionalDetails); detail != "" && detail != message {
				message += " · " + detail
			}
			c.retry = cut(message, chatInputText)
		}
	case "item/autoApprovalReview/started":
		if a.ReviewID != "" {
			c.reviews[a.ReviewID] = true
		}
	case "item/autoApprovalReview/completed":
		delete(c.reviews, a.ReviewID)
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval":
		c.requests[string(m.ID)] = a.ItemID
	case "item/started", "item/completed":
		p.codexRPCItem(a.Item, m.Method == "item/completed")
	case "item/agentMessage/delta":
		c.retry = ""
		p.codexMessage(a.ItemID)
		p.print.delta(a.Delta)
		if c.message != "" && p.print.partialAt == 0 && len(p.print.partial) > 0 {
			// Reserve the position before any follow-up or later tool step.
			t.Steps = append(t.Steps, protocol.ChatStep{Kind: protocol.ChatText, Name: "Partial"})
			p.print.partialAt = len(t.Steps)
		}
	case "item/commandExecution/outputDelta":
		if i, ok := p.tools[string(a.ItemID)]; ok && !t.Steps[i].Done {
			step := &t.Steps[i]
			step.Output = cut(step.Output+a.Delta, chatStepOutput)
		}
	case "turn/plan/updated":
		c.retry = ""
		for i, e := range a.Plan {
			if e.Status == "inProgress" {
				a.Plan[i].Status = "in_progress"
			}
		}
		p.plan(a.Plan)
	case "thread/tokenUsage/updated":
		u := a.TokenUsage.Total
		// A resumed thread can start with a nonzero total. Retries can repeat it.
		if u.TotalTokens != nil {
			if c.tokens != nil && *u.TotalTokens > *c.tokens {
				c.retry = ""
			}
			c.tokens = u.TotalTokens
		}
		p.print.usage = turnUsage{thread: true, input: u.InputTokens, output: u.OutputTokens, read: u.CachedInputTokens, write: u.CacheWriteInputTokens, reasoning: u.ReasoningOutputTokens}
	}
	return true
}

// After steering, Codex can start a new message without completing the
// previous one. Keep its unfinished text separate from the new reply.
func (p *chatParser) codexMessage(id agent.CodexItemID) {
	if id == "" {
		return
	}
	if p.codex.message != "" && p.codex.message != id && p.print.partialAt != 0 {
		p.turn.Steps[p.print.partialAt-1] = protocol.ChatStep{Kind: protocol.ChatText, Text: cut(string(p.print.partial), chatStepText)}
		p.print.partial, p.print.partialAt = nil, 0
	}
	p.codex.message = id
}

func (p *chatParser) codexRPCItem(raw json.RawMessage, done bool) {
	var item struct {
		ID                                                                 agent.CodexItemID
		Type, Text, Status, Command, AggregatedOutput, Server, Tool, Query string
		ExitCode                                                           *int
		DurationMS                                                         int64
		Summary                                                            []string
		Arguments, Result                                                  json.RawMessage
		Error                                                              struct{ Message string }
		Changes                                                            []struct {
			Path, Diff string
			Kind       struct {
				Type string
				Move string `json:"move_path"`
			}
		}
	}
	if json.Unmarshal(raw, &item) != nil || item.ID == "" {
		return
	}
	// A background command can finish while Codex is still reconnecting.
	if !done || item.Type == "agentMessage" || item.Type == "reasoning" || item.Type == "plan" {
		p.codex.retry = ""
	}
	s := protocol.ChatStep{Kind: protocol.ChatTool, Name: item.Type, Done: done, DurationMS: item.DurationMS, Error: item.Status == "failed" || item.Status == "declined"}
	switch item.Type {
	case "agentMessage":
		p.codexMessage(item.ID)
		if done {
			if i := p.print.partialAt; i != 0 {
				p.reply = strings.TrimSpace(item.Text)
				p.turn.Steps[i-1] = protocol.ChatStep{Kind: protocol.ChatText, Text: cut(p.reply, chatStepText)}
			} else {
				p.agentText(item.Text)
			}
			p.print.partial, p.print.partialAt = nil, 0
			p.codex.message = ""
		}
		return
	case "reasoning":
		if done {
			p.thinking(strings.Join(item.Summary, "\n"))
		}
		return
	case "plan":
		if done && p.planIndex == 0 {
			p.agentText(item.Text)
		}
		return
	case "commandExecution":
		s.Name = "Shell"
		s.Input = cut(strings.Join(strings.Fields(unwrapShell(item.Command)), " "), chatInputText)
		s.Output = cut(item.AggregatedOutput, chatStepOutput)
		s.Error = s.Error || item.ExitCode != nil && *item.ExitCode != 0
	case "fileChange":
		s.Name = "File changes"
		var paths, diffs []string
		for _, change := range item.Changes {
			name := change.Kind.Type + " " + change.Path
			if change.Kind.Move != "" {
				name += " → " + change.Kind.Move
			}
			paths = append(paths, name)
			diffs = append(diffs, name+"\n"+change.Diff)
		}
		s.Input = cut(strings.Join(paths, ", "), chatInputText)
		s.Output = cut(strings.Join(diffs, "\n"), chatStepOutput)
	case "mcpToolCall":
		s.Name = "MCP"
		s.Input = cut(item.Server+" · "+item.Tool, chatInputText)
		s.Text = prettyJSON(item.Arguments)
		s.Output = prettyJSON(item.Result)
	case "webSearch":
		s.Name = "Web search"
		s.Input = cut(item.Query, chatInputText)
	case "userMessage", "turnSummary":
		return
	default:
		s.Input = toolInput(raw)
	}
	if item.Error.Message != "" {
		s.Error = true
		s.Output = cut(item.Error.Message, chatStepOutput)
	}
	p.step(string(item.ID), s)
}
