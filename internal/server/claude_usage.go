package server

import (
	"math"
	"slices"
	"sync"
	"time"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	agent "bbflow/internal/runtime"
)

// Each source can report just one window. Keep its observation time independent
// of the last attempt to run /usage, which can fail or return a partial report.
type claudeUsage struct {
	mu            sync.Mutex
	session, week plugin.UsageWindow
	scoped        []plugin.UsageWindow
}

func (s *Server) trackClaudeUsage(chat *agent.Chat, m plugin.Manifest, settings history.Settings) {
	if m.ID != builtin.ClaudeID {
		return
	}
	program := plugin.ResolveProgram(m, settings.PluginPath(m.ID))
	entry := s.usage.forProgram(string(m.ID), program, s.plugins.Load())
	chat.ClaudeLimit = entry.claude.live
}

func (c *claudeUsage) live(kind string, used float64, reset int64) {
	now := time.Now()
	label, duration := "5-hour", 5*time.Hour
	switch kind {
	case "five_hour":
	case "seven_day":
		label, duration = "Weekly", 7*24*time.Hour
	default:
		return
	}
	at := time.Unix(reset, 0)
	if !at.After(now) || at.After(now.Add(duration)) || math.IsNaN(used) || used < 0 || used > 100 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.record(plugin.UsageWindow{Label: label, Used: math.Round(used*10) / 10, Resets: at.UTC().Format(time.RFC3339)}, now)
}

func (c *claudeUsage) check(report plugin.UsageReport, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scoped = nil
	for _, group := range report.Groups {
		for _, w := range group.Windows {
			c.record(w, now)
		}
	}
}

// Usage accumulates until the reset. A stale report must not undo a warning
// or a rejection for the same window.
func (c *claudeUsage) record(w plugin.UsageWindow, now time.Time) {
	w.Observed = now.UTC().Format(time.RFC3339)
	// A window can expire while /usage runs.
	if w.Resets != "" && w.Resets <= w.Observed {
		return
	}
	if w.Model != "" {
		c.scoped = append(c.scoped, w)
		return
	}
	prev := &c.session
	if w.Label == "Weekly" {
		prev = &c.week
	}
	if prev.Resets > w.Observed {
		if w.Resets == "" {
			w.Resets = prev.Resets
		}
		if w.Resets < prev.Resets || (w.Resets == prev.Resets && w.Used < prev.Used) {
			return
		}
	}
	*prev = w
}

func (c *claudeUsage) groups(now time.Time) []plugin.UsageGroup {
	c.mu.Lock()
	defer c.mu.Unlock()
	windows := append([]plugin.UsageWindow{c.session, c.week}, c.scoped...)
	windows = slices.DeleteFunc(windows, func(w plugin.UsageWindow) bool {
		if w.Resets == "" {
			return w.Observed == "" || w.Observed <= now.Add(-usageFresh).UTC().Format(time.RFC3339)
		}
		return w.Resets <= now.UTC().Format(time.RFC3339)
	})
	if len(windows) == 0 {
		return []plugin.UsageGroup{}
	}
	return []plugin.UsageGroup{{Windows: windows}}
}
