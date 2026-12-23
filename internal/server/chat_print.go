package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"bbflow/internal/protocol"
)

// Keep deltas separate until the final message replaces them. A snapshot
// includes unfinished text, including when Stop cuts a message short.
type printState struct {
	partial   []byte
	partialAt int // One-based step for a streaming Codex message.
	usage     turnUsage
}

func (p *printState) delta(text string) {
	if n := chatStepText + 4 - len(p.partial); n > 0 {
		p.partial = append(p.partial, text[:min(n, len(text))]...)
	}
}

type turnUsage struct {
	input, output, read, write, reasoning int64
	cost                                  float64
	estimate, thread, threadCost          bool
}

// Claude reports uncached input. Codex includes cache hits in its input
// and reasoning in its output. The breakdown must not count either twice.
func (u *turnUsage) result(data json.RawMessage, claude bool, cost float64) {
	// Claude counts tokens per result. A later error can omit the
	// cumulative session cost even when an earlier result reported it.
	if claude && cost > 0 {
		u.threadCost, u.cost = true, cost
	}
	var x struct {
		Input     int64 `json:"input_tokens"`
		Output    int64 `json:"output_tokens"`
		Cached    int64 `json:"cached_input_tokens"`
		Written   int64 `json:"cache_write_input_tokens"`
		Reasoning int64 `json:"reasoning_output_tokens"`
		Read      int64 `json:"cache_read_input_tokens"`
		Created   int64 `json:"cache_creation_input_tokens"`
		Details   struct {
			Thinking int64 `json:"thinking_tokens"`
		} `json:"output_tokens_details"`
	}
	if json.Unmarshal(data, &x) != nil {
		return
	}
	if !claude {
		*u = turnUsage{thread: true, input: x.Input, output: x.Output, read: x.Cached, write: x.Written, reasoning: x.Reasoning}
		return
	}
	u.input += x.Input + x.Read + x.Created
	u.output += x.Output
	u.read += x.Read
	u.write += x.Created
	u.reasoning += x.Details.Thinking
}

// Count each assistant message once. Pi repeats its usage in updates
// and at the end of the agent run.
func (u *turnUsage) pi(data json.RawMessage) {
	var x struct {
		Input, Output, CacheRead, CacheWrite, Reasoning int64
		Cost                                            struct {
			Total             float64
			TotalFromProvider bool
		}
	}
	if json.Unmarshal(data, &x) != nil {
		return
	}
	u.input += x.Input + x.CacheRead + x.CacheWrite
	u.output += x.Output
	u.read += x.CacheRead
	u.write += x.CacheWrite
	u.reasoning += x.Reasoning
	u.cost += x.Cost.Total
	u.estimate = u.estimate || (x.Cost.Total > 0 && !x.Cost.TotalFromProvider)
}

func (s *printState) finish(turn *protocol.ChatTurn) {
	if s.partialAt != 0 {
		step := &turn.Steps[s.partialAt-1]
		step.Text = cut(string(s.partial), chatStepText)
		if turn.Result {
			step.Name = ""
		}
	} else if len(s.partial) > 0 && !turn.Result {
		turn.Steps = append(turn.Steps, protocol.ChatStep{Kind: protocol.ChatText, Name: "Partial", Text: cut(string(s.partial), chatStepText)})
	}
	u := s.usage
	if u.input+u.output <= 0 {
		return
	}
	summary := fmt.Sprintf("%d tokens", u.input+u.output)
	if u.thread {
		summary = fmt.Sprintf("%d thread tokens", u.input+u.output)
	}
	if u.cost > 0 {
		label := "reported"
		if u.estimate {
			label = "estimated"
		}
		price := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.6f", u.cost), "0"), ".")
		if price == "0" {
			price = "<0.000001"
		}
		summary += " · "
		if u.threadCost {
			summary += "thread cost "
		}
		summary += "$" + price + " " + label
	}
	turn.Steps = append(turn.Steps, protocol.ChatStep{Kind: protocol.ChatText, Name: "Usage", Text: summary, Output: u.breakdown()})
}

func (u turnUsage) breakdown() string {
	details := fmt.Sprintf("%d input · %d output", u.input, u.output)
	if u.read > 0 {
		details += fmt.Sprintf(" · %d cache read", u.read)
	}
	if u.write > 0 {
		details += fmt.Sprintf(" · %d cache write", u.write)
	}
	if u.reasoning > 0 {
		details += fmt.Sprintf(" · %d reasoning", u.reasoning)
	}
	return details
}

type planEntry struct {
	Content, Status, Text, Step string
	Completed                   bool
}

func (p *chatParser) plan(entries []planEntry) {
	var lines []string
	for _, entry := range entries {
		text := entry.Content
		if text == "" {
			text = entry.Text
		}
		if text == "" {
			text = entry.Step
		}
		if text == "" {
			continue
		}
		mark := "○"
		if entry.Completed || entry.Status == "completed" {
			mark = "✓"
		} else if entry.Status == "in_progress" {
			mark = "▶"
		}
		lines = append(lines, mark+" "+text)
	}
	if len(lines) == 0 {
		return
	}
	step := protocol.ChatStep{Kind: protocol.ChatText, Name: "Plan", Text: cut(strings.Join(lines, "\n"), chatStepText)}
	if p.planIndex == 0 {
		p.endChunk()
		p.turn.Steps = append(p.turn.Steps, step)
		p.planIndex = len(p.turn.Steps)
	} else {
		p.turn.Steps[p.planIndex-1] = step
	}
}

// Keep the short input in the row and the structured arguments in the
// expanded tool. A proposed edit is not evidence of a successful write.
func (p *chatParser) printTool(id, name string, args json.RawMessage) {
	step := protocol.ChatStep{Kind: protocol.ChatTool, Name: name, Input: toolInput(args), Text: prettyJSON(args)}
	if name == "TodoWrite" {
		var list struct{ Todos []planEntry }
		if json.Unmarshal(args, &list) == nil {
			p.plan(list.Todos)
		}
	}
	p.step(id, step)
}

func prettyJSON(data json.RawMessage) string {
	if len(data) == 0 || string(data) == "null" {
		return ""
	}
	if len(data) > chatStepOutput {
		return cut(string(data), chatStepOutput)
	}
	var buf bytes.Buffer
	if json.Indent(&buf, data, "", "  ") != nil {
		return ""
	}
	return cut(buf.String(), chatStepOutput)
}

// Prefer the CLI's recorded patch. Never infer old file contents from
// the current workspace, which may already have changed.
func printResult(step *protocol.ChatStep, text string, raw json.RawMessage) string {
	if step.Error {
		return cut(text, chatStepOutput)
	}
	var result struct {
		StructuredPatch []struct {
			OldStart int
			Lines    []string
		}
		Details struct{ Patch, Diff string }
	}
	_ = json.Unmarshal(raw, &result)
	var patch strings.Builder
	for _, h := range result.StructuredPatch {
		fmt.Fprintf(&patch, "[diff %s] line %d\n", step.Input, h.OldStart)
		for _, line := range h.Lines {
			if strings.HasPrefix(line, "+") || strings.HasPrefix(line, "-") {
				line = line[:1] + " " + line[1:]
			}
			patch.WriteString(line + "\n")
		}
	}
	if diff := result.Details.Patch; diff != "" {
		patch.WriteString("[diff " + step.Input + "]\n" + diff + "\n")
	} else if result.Details.Diff != "" {
		patch.WriteString("[diff " + step.Input + "]\n" + result.Details.Diff + "\n")
	}
	if patch.Len() == 0 && (step.Name == "Write" || step.Name == "write") {
		var args struct{ Content *string }
		if json.Unmarshal([]byte(step.Text), &args) == nil && args.Content != nil {
			patch.WriteString("Written content\n" + *args.Content + "\n")
		}
	}
	return cut(patch.String()+text, chatStepOutput)
}

// Claude lists terminal-only and user-defined commands too. Offer only
// commands verified in print mode and present in this invocation.
func claudeCommands(line []byte) []protocol.ChatCommand {
	var init struct {
		Type, Subtype string
		Commands      []string `json:"slash_commands"`
	}
	if json.Unmarshal(line, &init) != nil || init.Type != "system" || init.Subtype != "init" {
		return nil
	}
	var commands []protocol.ChatCommand
	for _, c := range []protocol.ChatCommand{
		{Name: "context", Description: "Show context usage"},
		{Name: "usage", Description: "Show account usage"},
	} {
		for _, name := range init.Commands {
			if name == c.Name {
				commands = append(commands, c)
				break
			}
		}
	}
	return commands
}
