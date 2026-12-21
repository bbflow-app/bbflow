package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
)

func TestDraftsTakeTheDefaultProfileAndLaunchWithTheChosenModelAndPermissions(t *testing.T) {
	s, _ := composerServer(t)
	project, err := s.addProject("Model project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// The built-in Codex tool has a default profile with a model, an effort, and a
	// permission mode. Antigravity has a profile that is not its default. Script is an
	// external plugin without models or permission modes.
	settings, script := installTool(t, s.store, "Script", "echo", "script")
	for i := range settings.Tools {
		tool := &settings.Tools[i]
		tool.Enabled = true
		switch tool.Type {
		case string(builtin.CodexID):
			tool.Profiles = []history.Profile{
				{ID: "plain", Name: "Plain"},
				{ID: "daily", Name: "Daily", Model: "gpt-6-luna", Effort: "medium", Permission: "approve-for-me"},
			}
			tool.DefaultProfile = "daily"
		case string(builtin.AgyID):
			tool.Profiles = []history.Profile{{ID: "neon", Name: "Neon", Model: "gemini-4-neon"}}
		}
	}
	settings.DefaultTool = "builtin-codex"
	if settings, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	draft, err := s.prepareProject(context.Background(), project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	p := draft.Preparation
	if p.ToolType != string(builtin.CodexID) || p.Model != "gpt-6-luna" || p.Effort != "medium" || p.Permission != "approve-for-me" || p.Command != "codex --no-alt-screen" {
		t.Fatalf("the draft did not copy the default profile: %+v", p)
	}
	// A default tool without a default profile adds no option.
	settings.DefaultTool = "builtin-agy"
	if settings, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	other, err := s.prepareProject(context.Background(), project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if p := other.Preparation; p.ToolType != string(builtin.AgyID) || p.Model != "" || p.Effort != "" || p.Permission != "" {
		t.Fatalf("the draft of a tool without a default profile has options: %+v", p)
	}
	save := func(tool, model, effort, permission string) (history.Session, error) {
		current, err := s.store.Session(draft.ID)
		if err != nil {
			t.Fatal(err)
		}
		return s.savePreparation(&protocol.Configure{Session: draft.ID, Preparation: &protocol.PreparationConfig{
			Revision: current.Preparation.Revision, ToolID: tool, Model: model, Effort: effort, Permission: permission}})
	}
	// The draft keeps its choice. Settings keep the profiles.
	saved, err := save("builtin-codex", "gpt-6-sol", "high", "read-only")
	if err != nil || saved.Preparation.Model != "gpt-6-sol" || saved.Preparation.Effort != "high" || saved.Preparation.Permission != "read-only" {
		t.Fatalf("the draft did not save its model: %+v %v", saved.Preparation, err)
	}
	for _, invalid := range [][4]string{{"builtin-codex", "gpt; id", "", ""}, {"builtin-agy", "", "high", ""}, {script, "gpt-6-luna", "", ""}, {"", "gpt-6-luna", "", ""},
		{"builtin-codex", "", "", "accept-edits"}, {script, "", "", "plan"}, {"", "", "", "approve-for-me"}} {
		if _, err = save(invalid[0], invalid[1], invalid[2], invalid[3]); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
	// A new tool brings its own type and command.
	saved, err = save(script, "", "", "")
	if err != nil || saved.Preparation.ToolType != "test/script" || saved.Preparation.Command != "echo script" {
		t.Fatalf("the tool change did not copy the type: %+v %v", saved.Preparation, err)
	}
	saved, err = save("builtin-codex", "gpt-6-sol", "high", "approve-for-me")
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := s.launchPrepared(context.Background(), draft.ID, saved.Preparation.Revision, 0, protocol.Size{Rows: 24, Cols: 80}, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := "codex --no-alt-screen --model gpt-6-sol -c model_reasoning_effort=high --approve-for-me"; run.Command != want || run.Tool != "Codex" {
		t.Fatalf("launch command %q, tool %q; want %q", run.Command, run.Tool, want)
	}
	// A new terminal of an ended session launches with the model, the effort, and the
	// permission mode of the view, as a draft does. The view sends the default profile of
	// the tool, unless the user changes it. An empty value selects the default of the CLI.
	for _, c := range []struct{ tool, model, effort, permission, name, command string }{
		{"builtin-agy", "gemini-4-neon", "high", "", "Antigravity", "agy --model gemini-4-neon-high"},
		{"builtin-codex", "gpt-6-sol", "high", "", "Codex", "codex --no-alt-screen --model gpt-6-sol -c model_reasoning_effort=high"},
		{"builtin-codex", "", "", "", "Codex", "codex --no-alt-screen"},
		{"builtin-codex", "", "", "approve-for-me", "Codex", "codex --no-alt-screen --approve-for-me"},
		{"builtin-claude", "", "", "plan", "Claude Code", "claude --permission-mode plan"},
		{script, "", "", "", "Script", "echo script"},
		{"", "", "", "", "Shell", ""},
	} {
		name, command, _, _, err := s.continueTool(c.tool, c.model, c.effort, c.permission, nil, false)
		if err != nil || name != c.name || command != c.command {
			t.Fatalf("continue %q %q %q %q: %q %q %v", c.tool, c.model, c.effort, c.permission, name, command, err)
		}
	}
	// A new terminal rejects the same choices as a draft. Shell has no model, effort, or
	// permission mode.
	for _, invalid := range [][4]string{{"builtin-codex", "gpt; id", "", ""}, {"builtin-agy", "", "high", ""}, {script, "gpt-6-luna", "", ""}, {"", "gpt-6-luna", "", ""}, {"", "", "high", ""},
		{"builtin-codex", "", "", "plan"}, {script, "", "", "approve-for-me"}, {"", "", "", "plan"}} {
		if _, _, _, _, err = s.continueTool(invalid[0], invalid[1], invalid[2], invalid[3], nil, false); err == nil {
			t.Fatalf("a new terminal accepted %q", invalid)
		}
	}
}

func TestToolModelsRunsTheListCommandUntilARefreshOrAnExpiry(t *testing.T) {
	s, _ := composerServer(t)
	dir := t.TempDir()
	count := filepath.Join(dir, "count")
	script := filepath.Join(dir, "models")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho run >> '"+count+"'\necho 'Fetching available models...'\nprintf 'gemini-4-neon-high\\tGemini 4 Neon (High)\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	failing := filepath.Join(dir, "failing")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\necho 'not signed in' >&2\nexit 3\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(dir, "claude")
	if err := os.WriteFile(claude, []byte(`#!/bin/sh
read -r request
case "$request $*" in *'"subtype":"initialize"'*--safe-mode*) ;; *) exit 4 ;; esac
echo '{"type":"control_response","response":{"response":{"models":[{"value":"opus","resolvedModel":"claude-opus-5-6","displayName":"Opus 5.6"}]}}}'
`), 0o700); err != nil {
		t.Fatal(err)
	}
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		switch settings.Tools[i].Type {
		case string(builtin.AgyID):
			settings.Tools[i].Path = script
		case string(builtin.CodexID):
			settings.Tools[i].Path = failing
		case string(builtin.ClaudeID):
			settings.Tools[i].Path = claude
		}
	}
	if _, err := s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	runs := func() int {
		data, _ := os.ReadFile(count)
		return strings.Count(string(data), "run")
	}
	for range 2 {
		list, err := s.toolModels(context.Background(), string(builtin.AgyID), false)
		if err != nil || len(list.Models) != 1 || list.Models[0].ID != "gemini-4-neon" || list.Loaded == "" {
			t.Fatalf("got %+v %v", list, err)
		}
	}
	if runs() != 1 {
		t.Fatalf("the list command ran %d times without a refresh", runs())
	}
	if _, err := s.toolModels(context.Background(), string(builtin.AgyID), true); err != nil || runs() != 2 {
		t.Fatalf("a refresh did not run the command again: %d %v", runs(), err)
	}
	// An expired list runs the command again without a refresh.
	s.models.mu.Lock()
	entry := s.models.entries[string(builtin.AgyID)]
	entry.loaded = entry.loaded.Add(-modelListFresh)
	s.models.entries[string(builtin.AgyID)] = entry
	s.models.mu.Unlock()
	if _, err := s.toolModels(context.Background(), string(builtin.AgyID), false); err != nil || runs() != 3 {
		t.Fatalf("an expired list did not run the command again: %d %v", runs(), err)
	}
	if _, err := s.toolModels(context.Background(), string(builtin.AgyID), false); err != nil || runs() != 3 {
		t.Fatalf("a new list ran the command again: %d %v", runs(), err)
	}
	// A failed list saves nothing, so the next request tries again.
	for range 2 {
		if _, err := s.toolModels(context.Background(), string(builtin.CodexID), false); err == nil || !strings.Contains(err.Error(), "not signed in") {
			t.Fatalf("failure not reported: %v", err)
		}
	}
	// The server runs the CLI itself, so it tells when the CLI is missing.
	if settings, err = s.store.Settings(); err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		if settings.Tools[i].Type == string(builtin.CodexID) {
			settings.Tools[i].Path = filepath.Join(dir, "absent")
		}
	}
	if _, err := s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolModels(context.Background(), string(builtin.CodexID), false); err == nil || !strings.Contains(err.Error(), "the CLI is not installed") {
		t.Fatalf("a missing CLI: %v", err)
	}
	// Claude Code gets its request on the standard input.
	if list, err := s.toolModels(context.Background(), string(builtin.ClaudeID), false); err != nil || len(list.Models) != 2 || list.Models[0].Name != "opus (Opus 5.6)" || list.Loaded == "" {
		t.Fatalf("got %+v %v", list, err)
	}
	// An external plugin can have a static list, and Shell has no list.
	static, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"test/static","name":"Static","program":"static","models":{"source":"static","items":[{"id":"fast","name":"Fast"}]},"terminal":{"model":{"args":["--model","{model}"]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.store.AddPlugin(static, true, false); err != nil {
		t.Fatal(err)
	}
	if list, err := s.toolModels(context.Background(), "test/static", false); err != nil || len(list.Models) != 1 || list.Loaded != "" {
		t.Fatalf("got %+v %v", list, err)
	}
	if _, err := s.toolModels(context.Background(), "", false); err == nil || err.Error() != "Shell has no model list" {
		t.Fatalf("Shell listed models: %v", err)
	}
}
