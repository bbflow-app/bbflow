package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
	agent "bbflow/internal/runtime"
)

// standInSteps installs an external plugin whose CLI asks for a ticket after it starts,
// and then reads a message at its prompt. Startup steps of the plugin type both. The
// plugin sets an environment variable for its sessions. The program writes the variable,
// the ticket, and the message to a file, each on its own line. The result is the
// program, that file, and the tool ID.
func standInSteps(t *testing.T, s *Server) (program, output, toolID string) {
	t.Helper()
	bin := t.TempDir()
	program, output = filepath.Join(bin, "steps"), filepath.Join(bin, "output")
	script := `#!/bin/sh
sleep "${FAKE_DELAY:-0}"
printf 'Ticket ID (required): '
read ticket
printf 'Tracking ticket: %s\n' "$ticket"
printf '> Type your message\n'
read message
printf '%s\n%s\n%s\n' "$FAKE_MODE" "$ticket" "$message" > ` + output + `.new
mv ` + output + `.new ` + output + `
sleep 30
`
	if err := os.WriteFile(program, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	m, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"acme/steps","name":"Steps","program":"` + program + `",` +
		`"inputs":[{"id":"ticket","label":"Ticket"}],"terminal":{"env":{"FAKE_MODE":"on"},"startup":[` +
		`{"expect":"Ticket ID \\(required\\):","send":"{input.ticket}","confirm":"Tracking ticket: {input.ticket}\\s"},` +
		`{"expect":"> Type your message","send":"{message}"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	settings, _, err := s.store.AddPlugin(m, true, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range settings.Tools {
		if tool.Type == "acme/steps" {
			toolID = tool.ID
			// A startup step for the message gives the tool the automatic delivery.
			if tool.FirstMessage != plugin.FirstArgument {
				t.Fatalf("the first message of the tool: %q", tool.FirstMessage)
			}
		}
	}
	settings.DefaultTool = toolID
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	return program, output, toolID
}

// stepsDraft makes a draft of the tool of standInSteps with a ticket and a message. The
// result is the draft with its saved launch settings, and the revision of the message.
func stepsDraft(t *testing.T, ctx context.Context, s *Server, toolID, message string) (history.Session, int64) {
	t.Helper()
	project, err := s.addProject("Steps project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.savePreparation(&protocol.Configure{Session: draft.ID, Name: "Steps", Preparation: &protocol.PreparationConfig{
		Revision: draft.Preparation.Revision, ToolID: toolID, Base: "HEAD", Inputs: map[plugin.InputID]string{"ticket": "ABC-1"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	state, err := s.composer(draft.ID, &protocol.Draft{Text: message, Attachments: []int64{}})
	if err != nil {
		t.Fatal(err)
	}
	return saved, state.Draft.Revision
}

// A plugin with startup steps starts its CLI without the launch input and without the
// message in the command. The steps type them at the prompts of the CLI, through a real
// shell. The archive records the send of the message as the message editor does.
func TestStartupStepsTypeTheInputAndTheFirstMessage(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, _ := composerServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.jobs.Wait() })
	program, output, toolID := standInSteps(t, s)
	draft, message := stepsDraft(t, ctx, s, toolID, "Hello steps")
	session, run, err := s.launchPrepared(ctx, draft.ID, draft.Preparation.Revision, message, protocol.Size{Rows: 24, Cols: 80}, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := "FAKE_MODE=on " + program; run.Command != want || run.Startup == nil || len(run.Startup.Steps) != 2 {
		t.Fatalf("startup command %q, want %q; startup %+v", run.Command, want, run.Startup)
	}
	// The draft is not pending before the prompt of the message step.
	if page, err := s.sentMessages(draft.ID, 0); err != nil || len(page.Messages) != 0 {
		t.Fatalf("sent messages before the run: %+v, %v", page, err)
	}
	if got := runUntilArguments(t, ctx, s, session, run, output); got != "on\nABC-1\nHello steps\n" {
		t.Fatalf("the CLI got %q", got)
	}
	page, err := s.sentMessages(draft.ID, 0)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].Text != "Hello steps" || !page.Messages[0].Confirmed {
		t.Fatalf("sent messages: %+v, %v", page, err)
	}
	if latest, err := s.composer(draft.ID, nil); err != nil || latest.Draft.Text != "" || latest.Draft.Pending {
		t.Fatalf("the draft after the message step: %+v, %v", latest.Draft, err)
	}
	// The message is the first message of the session.
	if claimed, err := s.store.ClaimTitle(draft.ID, page.Messages[0].Revision, "", false); err != nil || claimed {
		t.Fatalf("the message step did not record the title event: %v, %v", claimed, err)
	}
}

// A view changes the draft while the CLI starts. The message step then sends nothing,
// and the changed draft stays in the editor.
func TestStartupStepsDoNotSendAChangedDraft(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("FAKE_DELAY", "1")
	s, _ := composerServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.jobs.Wait() })
	_, output, toolID := standInSteps(t, s)
	draft, message := stepsDraft(t, ctx, s, toolID, "Message of the start")
	session, run, err := s.launchPrepared(ctx, draft.ID, draft.Preparation.Revision, message, protocol.Size{Rows: 24, Cols: 80}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.composer(draft.ID, &protocol.Draft{Revision: message, Text: "Edited later", Attachments: []int64{}}); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan string, 1)
	run.Startup.Report = func(state protocol.StartupState, notice string) {
		if state == protocol.StartupStopped {
			stopped <- notice
		}
	}
	runContext, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := agent.Run(runContext, s.store, session, *run, make(chan agent.Control), func(history.Event) ([]byte, error) { return nil, nil })
		done <- err
	}()
	var notice string
	select {
	case notice = <-stopped:
	case <-time.After(15 * time.Second):
		t.Error("the steps did not stop")
	}
	stop()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if want := "bbflow did not send the message: the message changed after the start."; notice != want {
		t.Errorf("notice %q, want %q", notice, want)
	}
	if _, err = os.Stat(output); err == nil {
		t.Error("the CLI got a message")
	}
	if page, err := s.sentMessages(draft.ID, 0); err != nil || len(page.Messages) != 0 {
		t.Errorf("sent messages: %+v, %v", page, err)
	}
	if latest, err := s.composer(draft.ID, nil); err != nil || latest.Draft.Text != "Edited later" || latest.Draft.Pending {
		t.Errorf("the draft after the stop: %+v, %v", latest.Draft, err)
	}
}

// A message with a line break needs bracketed paste, as a send of the message editor
// does. Without it, the message step sends nothing.
func TestMessageStepNeedsBracketedPasteForSeveralLines(t *testing.T) {
	s, sid := composerServer(t)
	state, err := s.composer(sid, &protocol.Draft{Text: "first\nsecond", Attachments: []int64{}})
	if err != nil {
		t.Fatal(err)
	}
	first := &firstMessage{session: sid, draft: state.Draft, text: editorMessage(state.Draft.Text, nil)}
	message, _ := s.sendAtPrompt(first)
	if _, err = message(); err == nil || !strings.Contains(err.Error(), "bracketed paste") {
		t.Fatalf("a message of two lines without bracketed paste: %v", err)
	}
	if latest, err := s.composer(sid, nil); err != nil || latest.Draft.Pending {
		t.Fatalf("the draft after the refused message: %+v, %v", latest.Draft, err)
	}
}
