package server

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
)

// standInTicket installs an external plugin with a required Issue input, turns its tool
// on, and makes it the default tool. Its program writes its arguments to a file, each
// with a NUL byte after it. The result is the program, that file, and the tool ID.
func standInTicket(t *testing.T, s *Server) (program, arguments, toolID string) {
	t.Helper()
	bin := t.TempDir()
	program, arguments = filepath.Join(bin, "ticket"), filepath.Join(bin, "arguments")
	script := "#!/bin/sh\nfor argument in \"$@\"; do printf '%s\\0' \"$argument\"; done > " + arguments + ".new\nmv " + arguments + ".new " + arguments + "\n"
	if err := os.WriteFile(program, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	m, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"acme/ticket","name":"Ticket","program":"` + program + `",` +
		`"inputs":[{"id":"issue","label":"Issue"}],"terminal":{"message":{"style":"positional-after-dash"},"inputs":{"issue":{"args":["--issue","{value}"]}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	settings, _, err := s.store.AddPlugin(m, true, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range settings.Tools {
		if tool.Type == "acme/ticket" {
			toolID = tool.ID
		}
	}
	settings.DefaultTool = toolID
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	return program, arguments, toolID
}

// A start needs a value for each input of the plugin. The server checks it, so a client
// cannot skip it. The value reaches the agent through its flag and a real shell, and the
// start event records it.
func TestStartNeedsEachInputAndPassesItsFlag(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, _ := composerServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx = ctx
	t.Cleanup(func() { cancel(); s.jobs.Wait() })
	project, err := s.addProject("Ticket project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program, arguments, toolID := standInTicket(t, s)
	draft, err := s.prepareProject(ctx, project.ID, "")
	if err != nil || draft.Preparation == nil || draft.Preparation.ToolID != toolID {
		t.Fatalf("draft of the ticket tool: %+v, %v", draft.Preparation, err)
	}
	size := protocol.Size{Rows: 24, Cols: 80}
	if _, _, err = s.launchPrepared(ctx, draft.ID, draft.Preparation.Revision, 0, size, false); err == nil || !strings.Contains(err.Error(), "enter Issue before you start Ticket") {
		t.Fatalf("a start without the input: %v", err)
	}
	if kept, err := s.store.Session(draft.ID); err != nil || kept.Preparation.State != history.PreparationDraft || kept.Run != nil {
		t.Fatalf("a refused start changed the draft: %+v, %v", kept.Preparation, err)
	}
	save := func(inputs map[plugin.InputID]string) (history.Session, error) {
		current, err := s.store.Session(draft.ID)
		if err != nil {
			t.Fatal(err)
		}
		return s.savePreparation(&protocol.Configure{Session: draft.ID, Name: "Fix", Preparation: &protocol.PreparationConfig{
			Revision: current.Preparation.Revision, ToolID: toolID, Base: "HEAD", Inputs: inputs,
		}})
	}
	// An empty value is the same as no value.
	if saved, err := save(map[plugin.InputID]string{"issue": ""}); err != nil || saved.Preparation.Inputs != nil {
		t.Fatalf("a save with an empty value: %+v, %v", saved.Preparation, err)
	}
	if _, err = save(map[plugin.InputID]string{"issue": "XYZ 123; id"}); err == nil || !strings.Contains(err.Error(), "Issue has at most 200") {
		t.Fatalf("a save with an unsafe value: %v", err)
	}
	saved, err := save(map[plugin.InputID]string{"issue": "XYZABCD-123"})
	if err != nil {
		t.Fatal(err)
	}
	session, run, err := s.launchPrepared(ctx, draft.ID, saved.Preparation.Revision, 0, size, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[plugin.InputID]string{"issue": "XYZABCD-123"}
	if run.Command != program+" --issue XYZABCD-123" || !reflect.DeepEqual(run.Inputs, want) {
		t.Fatalf("startup command %q, inputs %v", run.Command, run.Inputs)
	}
	if got := runUntilArguments(t, ctx, s, session, run, arguments); got != "--issue\x00XYZABCD-123\x00" {
		t.Fatalf("the agent got %q", got)
	}
	terminals, err := s.terminals(draft.ID)
	if err != nil || len(terminals) != 1 || !reflect.DeepEqual(terminals[0].Inputs, want) {
		t.Fatalf("the start event did not record the input: %+v, %v", terminals, err)
	}
}

// A new terminal needs a value for each input, as a start does. The terminal list gives
// the values of the latest terminal, so the bar of a new terminal can fill them in.
func TestContinueNeedsEachInput(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, session := handoffFixture(t)
	program, _, toolID := standInTicket(t, s)
	first := recordRun(t, s, session.ID, map[string]any{"tool": "Ticket", "toolId": toolID, "inputs": map[string]string{"issue": "XYZABCD-123"}}, "done\r\n", "stopped", true)
	terminals, err := s.terminals(session.ID)
	if err != nil || len(terminals) != 1 || terminals[0].Inputs["issue"] != "XYZABCD-123" {
		t.Fatalf("terminal list: %+v, %v", terminals, err)
	}
	request := func(tool string, inputs map[plugin.InputID]string) *protocol.Continue {
		return &protocol.Continue{Session: session.ID, LatestRun: first.ID, Tool: tool, Inputs: inputs, Size: protocol.Size{Rows: 24, Cols: 80}}
	}
	for name, c := range map[string]struct {
		request *protocol.Continue
		want    string
	}{
		"no value":     {request(toolID, nil), "enter Issue before you start Ticket"},
		"empty value":  {request(toolID, map[plugin.InputID]string{"issue": ""}), "enter Issue"},
		"unsafe value": {request(toolID, map[plugin.InputID]string{"issue": "$(id)"}), "Issue has at most 200"},
		"other input":  {request(toolID, map[plugin.InputID]string{"issue": "XYZABCD-1", "other": "x"}), `Ticket has no input "other"`},
		"Shell":        {request("", map[plugin.InputID]string{"issue": "XYZABCD-1"}), "Shell has no model, effort, permissions, or inputs"},
	} {
		if _, _, err := s.prepareContinue(c.request, false); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
	_, run, err := s.prepareContinue(request(toolID, map[plugin.InputID]string{"issue": "XYZABCD-124"}), false)
	if err != nil {
		t.Fatal(err)
	}
	if run.Command != program+" --issue XYZABCD-124" || run.ToolID != toolID || !reflect.DeepEqual(run.Inputs, map[plugin.InputID]string{"issue": "XYZABCD-124"}) {
		t.Fatalf("new terminal: command %q, tool %q, inputs %v", run.Command, run.ToolID, run.Inputs)
	}
}

// The preview shows the flags of the inputs that have a value. A draft can lack a value
// until its start, so a missing value is no error there.
func TestPreviewShowsTheInputs(t *testing.T) {
	s, _ := composerServer(t)
	program, _, _ := standInTicket(t, s)
	for name, c := range map[string]struct {
		inputs         map[plugin.InputID]string
		command, error string
	}{
		"value":    {map[plugin.InputID]string{"issue": "XYZABCD-1"}, program + " --issue XYZABCD-1", ""},
		"no value": {nil, program, ""},
		"unsafe":   {map[plugin.InputID]string{"issue": "a b"}, program, "Issue has at most 200"},
	} {
		preview, err := s.previewTool(&protocol.Preview{ToolType: "acme/ticket", Inputs: c.inputs})
		if err != nil || preview.Command != c.command || !strings.Contains(preview.Error, c.error) || (c.error == "") != (preview.Error == "") {
			t.Errorf("%s: preview %+v, %v", name, preview, err)
		}
	}
}
