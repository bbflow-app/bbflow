package server

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

// Print mode puts the breakdown in Output. ACP has its own summary.
func printUsage(turn protocol.ChatTurn) *protocol.ChatStep {
	if n := len(turn.Steps); n > 0 {
		step := &turn.Steps[n-1]
		if step.Kind == protocol.ChatText && step.Name == "Usage" && step.Output != "" {
			return step
		}
	}
	return nil
}

// Reserve room for the second count that pageUsage adds after paging.
func turnSize(turn protocol.ChatTurn) int {
	n := jsonSize(turn)
	if printUsage(turn) != nil {
		n += len(" · 9223372036854775807 thread tokens")
	}
	return n
}

// Read the original report from the saved Usage step. Keep the recording
// and its derived rows independent of the results of earlier turns.
func reportedUsage(step protocol.ChatStep) (turnUsage, bool) {
	var u turnUsage
	summary, _, _ := strings.Cut(step.Text, " · ")
	value, label, _ := strings.Cut(summary, " ")
	total, err := strconv.ParseInt(value, 10, 64)
	if err != nil || total <= 0 || step.Output == "" {
		return u, false
	}
	u.thread = label == "thread tokens"
	if !u.thread && label != "tokens" {
		return u, false
	}
	for part := range strings.SplitSeq(step.Output, " · ") {
		value, label, _ := strings.Cut(part, " ")
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n < 0 {
			return u, false
		}
		switch label {
		case "input":
			u.input = n
		case "output":
			u.output = n
		case "cache read":
			u.read = n
		case "cache write":
			u.write = n
		case "reasoning":
			u.reasoning = n
		default:
			return u, false
		}
	}
	return u, u.input == total-u.output
}

func (u *turnUsage) add(next turnUsage) bool {
	if next.input+next.output > math.MaxInt64-u.input-u.output {
		return false
	}
	u.input += next.input
	u.output += next.output
	return true
}

func (u turnUsage) since(prev turnUsage) (turnUsage, bool) {
	u.input -= prev.input
	u.output -= prev.output
	u.read -= prev.read
	u.write -= prev.write
	u.reasoning -= prev.reasoning
	return u, u.read >= 0 && u.write >= 0 && u.reasoning >= 0 &&
		u.input >= u.read && u.input-u.read >= u.write && u.output >= u.reasoning
}

func differentThread(turn protocol.ChatTurn, tool string, native history.NativeSessionID) bool {
	return tool != "" && turn.ToolID != "" && (tool != turn.ToolID ||
		native != "" && turn.Native != "" && native != turn.Native)
}

// For a partial page, Codex needs just the preceding report. For per-turn
// reports, sum the earlier turns of the same native session.
func (s *Server) usageBefore(ctx context.Context, sid history.SessionID, turn protocol.ChatTurn, thread bool) (turnUsage, bool, error) {
	var prev turnUsage
	before, limit := turn.Run, 16
	if thread {
		limit = 1
	}
	for {
		batch, err := s.store.EarlierChatUsage(ctx, sid, before, limit)
		if err != nil {
			return prev, false, err
		}
		for _, earlier := range batch {
			if earlier.Tool != turn.ToolID || earlier.Tool == "" {
				return prev, earlier.Tool != "" && turn.ToolID != "", nil
			}
			if !earlier.Fresh {
				run, err := s.store.RunRecord(sid, earlier.Run)
				if err != nil {
					return prev, false, err
				}
				var replay protocol.ChatTurn
				if err := s.readResult(ctx, run, nil, &replay); err != nil {
					return prev, false, err
				}
				earlier.Native = replay.Native
				earlier.Step = protocol.ChatStep{}
				if step := printUsage(replay); step != nil {
					earlier.Step = *step
				}
			}
			if differentThread(turn, earlier.Tool, earlier.Native) {
				return prev, true, nil
			}
			u, ok := reportedUsage(earlier.Step)
			if !ok || turn.Native == "" || earlier.Native == "" || u.thread != thread {
				return prev, false, nil
			}
			if thread {
				return u, true, nil
			}
			if !prev.add(u) {
				return prev, false, nil
			}
			before = earlier.Run
		}
		if len(batch) < limit {
			return prev, true, nil
		}
	}
}

func (s *Server) pageUsage(ctx context.Context, sid history.SessionID, turns []protocol.ChatTurn) error {
	var prev turnUsage
	known := true
	for i, turn := range turns {
		step := printUsage(turn)
		if step == nil {
			known = false
			continue
		}
		u, ok := reportedUsage(*step)
		if !ok {
			known = false
			continue
		}
		if i == 0 && turn.Number > 1 {
			var err error
			prev, known, err = s.usageBefore(ctx, sid, turn, u.thread)
			if err != nil {
				return err
			}
		} else if i > 0 {
			last := turns[i-1]
			if differentThread(turn, last.ToolID, last.Native) {
				prev, known = turnUsage{}, true
			} else if turn.ToolID == "" || last.ToolID == "" || turn.Native == "" || last.Native == "" || prev.thread != u.thread {
				known = false
			}
		}
		if u.thread {
			if delta, valid := u.since(prev); known && valid {
				step.Text = fmt.Sprintf("%d tokens · %s", delta.input+delta.output, step.Text)
				step.Output = delta.breakdown()
			}
			prev, known = u, true
		} else {
			known = known && prev.add(u)
			if known {
				step.Text += fmt.Sprintf(" · %d thread tokens", prev.input+prev.output)
			}
		}
	}
	return nil
}
