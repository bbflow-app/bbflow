package server

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	pb "bbflow/internal/gen/bbflow/v1"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
	"bbflow/internal/terminal"
)

func TestTerminalPrompt(t *testing.T) {
	for _, tc := range []struct {
		tool           plugin.ID
		prompt, editor []string
	}{
		{builtin.ClaudeID, []string{"❯ 1. Yes", "Esc to cancel · Tab to amend"}, []string{"❯", "? for shortcuts"}},
		{builtin.ClaudeID, []string{"Which color?", "❯ 1. Red", "2. Blue", "3. Type something else", "↑/↓ to navigate · enter to select · esc to cancel"}, []string{"❯", "? for shortcuts"}},
		{builtin.CodexID, []string{"› 1. Yes, proceed", "Press enter to confirm or esc to cancel"}, []string{"› Ask a question", "gpt-6-luna"}},
		{builtin.AgyID, []string{"> Trust", "↑/↓ Navigate · enter Confirm"}, []string{">", "Gemini 4 Hydrogen"}},
		{builtin.AgyID, []string{"Question 1/1: Pick a color", "> 1. Red", "2. Blue", "3. Write-in...", "↑/↓ Navigate · enter Select · esc Skip", "esc to cancel   ⚑ 1 needs you · alt+[ agents"},
			[]string{"> Gemini 4 Hydrogen", "↑/↓ Navigate  ←/→ Effort  enter Select  esc Go Back"}},
		{builtin.AgyID, []string{"> 1. Yes, run command", "4. No, cancel", "↑/↓ Navigate · tab Amend · ctrl+g edit/expand command", "esc to cancel   ⚑ 1 needs you · alt+[ agents"},
			[]string{">", "Gemini 4 Hydrogen"}},
		{builtin.AgyID, []string{"> 1. Yes, run command", "4. No, cancel", "↑/↓ Navigate · tab Amend · ctrl+g edit", "esc to can  ⚑ 1 needs you · alt+[ agents"},
			[]string{">", "Gemini 4 Hydrogen"}},
		{builtin.PiID, []string{"→ Yes", "No", "↑↓ navigate · enter select · escape/ctrl+c cancel", "─────", "~/demo", "Pi"}, []string{"─────", "Next task", "─────", "~/demo", "Pi"}},
	} {
		if !terminalPrompt(tc.tool, tc.prompt) {
			t.Errorf("%s missed %q", tc.tool, tc.prompt)
		}
		if terminalPrompt(tc.tool, append(tc.prompt, tc.editor...)) || terminalPrompt(tc.tool, tc.editor) {
			t.Errorf("%s matched the editor", tc.tool)
		}
	}
}

func TestInputWait(t *testing.T) {
	s, transport, req := pushFixture(t)
	if err := s.store.Subscribe(history.PushSubscription{Host: "localhost:4321", Endpoint: req.Endpoint, Auth: req.Auth, P256dh: req.P256Dh}); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		r := &runningSession{id: "session", terminal: terminal.New(protocol.Size{Cols: 80, Rows: 8})}
		s.sessions = map[history.SessionID]*runningSession{r.id: r}
		api := &workspaceAPI{s}
		s.watchInput(ctx, r, builtin.ClaudeID, nil)
		advance := func(d time.Duration, pushes int) {
			t.Helper()
			time.Sleep(d)
			synctest.Wait()
			transport.mu.Lock()
			defer transport.mu.Unlock()
			if got := len(transport.bodies); got != pushes {
				t.Fatalf("got %d pushes, want %d", got, pushes)
			}
		}
		screen := func(text string, waiting bool, pushes int) waitID {
			t.Helper()
			r.mu.Lock()
			_, err := r.terminal.Apply(history.Event{Kind: "output", Data: []byte("\x1b[2J\x1b[H" + text)})
			r.revision++
			r.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			advance(watchInterval, pushes)
			statuses, waits := s.liveStatuses(time.Now())
			if (statuses[r.id] == protocol.StatusWaiting) != waiting || (waits[r.id] != "") != waiting {
				t.Fatalf("statuses %v, waits %v", statuses, waits)
			}
			return waits[r.id]
		}
		view := func(id waitID, want bool) {
			t.Helper()
			res, err := api.InputViewed(ctx, &pb.InputViewedRequest{Session: string(r.id), Wait: string(id)})
			if err != nil || res.Viewed != want {
				t.Fatalf("view %s: %v, %v", id, res, err)
			}
		}
		const prompt = "❯ 1. Yes\r\nEsc to cancel"
		first := screen(prompt, true, 0)
		r.mu.Lock()
		_, err := r.terminal.Apply(history.Event{Kind: "resize", Data: []byte(`{"cols":40,"rows":8}`)})
		r.revision++
		r.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if screen("", true, 0) != first || screen(prompt, true, 0) != first {
			t.Fatal("a redraw after a resize started another wait")
		}
		view(first, true)
		advance(12*time.Second, 0)
		screen("working", false, 0)
		second := screen(prompt, true, 0)
		if first == second {
			t.Fatal("reused wait ID")
		}
		view(first, false)
		advance(9*time.Second, 0)
		advance(time.Second, 1)
		advance(12*time.Second, 1)
		screen("working", false, 1)
		screen(prompt, true, 1)
		screen("answered", false, 1)
		advance(12*time.Second, 1)
		screen(prompt, true, 1)
		stop()
		advance(12*time.Second, 1)
	})
}
