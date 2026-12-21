package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
	"bbflow/internal/protocol"
)

// manifestJSON is the plugin field of a plugin-check or plugin-add request for m.
func manifestJSON(t *testing.T, m plugin.Manifest) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPluginCheckPreviewsAManifestAndAnUpdate(t *testing.T) {
	s, _ := composerServer(t)
	manifest := json.RawMessage(`{
		"apiVersion": 3,
		"id": "acme/agent",
		"name": "Acme Agent",
		"program": "acme",
		"title": {"defaultModel": "fast", "args": ["title"], "model": {"args": ["--model", "{model}"]}},
		"models": {"source": "static", "items": [{"id": "fast", "name": "Fast"}]},
		"usage": {"command": "acme usage --json"},
		"terminal": {"permissions": {"ask": {"args": ["--ask"]}}, "args": ["chat", "--profile", "work space"], "model": {"args": ["--model", "{model}"]}},
		"permissions": [{"id": "ask", "label": "Ask"}]
	}`)
	check, err := s.checkPlugin(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if check.Update || check.Reset != "" || check.Session != "acme chat --profile 'work space'" || check.Title != "acme title --model fast" || check.Models != "" || check.Usage != "acme usage --json" {
		t.Fatalf("check = %+v", check)
	}
	if d := check.Plugin; d.ID != "acme/agent" || d.Origin != plugin.OriginExternal || !d.HasSession || !d.HasTitle || !d.HasUsage || len(d.Permissions) != 1 {
		t.Fatalf("descriptor = %+v", d)
	}
	if settings, err := s.store.Settings(); err != nil || len(settings.Plugins) != 0 {
		t.Fatalf("a check saved the plugin: %+v, err=%v", settings.Plugins, err)
	}

	// Both operations reject an unknown field, as bbflow plugin add does for a file.
	typo := json.RawMessage(`{"apiVersion":3,"id":"acme/agent","name":"Acme Agent","program":"acme","terminal":{"permission":[]}}`)
	if _, err := s.checkPlugin(typo); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("check of an unknown field: %v", err)
	}
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: typo}); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("add of an unknown field: %v", err)
	}
	if _, err := s.checkPlugin(nil); err == nil || err.Error() != "missing plugin manifest" {
		t.Fatalf("check without a manifest: %v", err)
	}

	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifest, Enable: true}); err != nil {
		t.Fatal(err)
	}
	if check, err = s.checkPlugin(manifest); err != nil || !check.Update || check.Reset != "" {
		t.Fatalf("check of the installed manifest = %+v, err=%v", check, err)
	}
	// An update keeps the CLI path of the plugin tool, so the commands of the check use it.
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		if settings.Tools[i].Type == "acme/agent" {
			settings.Tools[i].Path = "/opt/acme/bin/acme"
		}
	}
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if check, err = s.checkPlugin(manifest); err != nil ||
		check.Session != "/opt/acme/bin/acme chat --profile 'work space'" || check.Title != "/opt/acme/bin/acme title --model fast" {
		t.Fatalf("check with a CLI path = %+v, err=%v", check, err)
	}
	settings, err = s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for i := range settings.Tools {
		if settings.Tools[i].Type == "acme/agent" {
			settings.Tools[i].Profiles = []history.Profile{{ID: "ask", Name: "Ask", Permission: "ask"}}
		}
	}
	if _, err := s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	// An update without the saved permission needs a reset. The check tells why, with
	// the name of the choice of the web UI. plugin-add names the CLI option.
	update := json.RawMessage(strings.ReplaceAll(string(manifest), `"ask"`, `"auto"`))
	check, err = s.checkPlugin(update)
	if err != nil || !check.Update || !strings.HasPrefix(check.Reset, `updated manifest invalidates the saved profiles "Ask" of "Acme Agent"`) || !strings.HasSuffix(check.Reset, "; reset invalid defaults to clear their invalid choices") {
		t.Fatalf("check of an update that needs a reset = %+v, err=%v", check, err)
	}
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: update}); err == nil || !strings.HasSuffix(err.Error(), "; pass --reset-invalid-defaults to clear their invalid choices") {
		t.Fatalf("add of an update that needs a reset: %v", err)
	}
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: update, ResetInvalidDefaults: true}); err != nil {
		t.Fatal(err)
	}
}

func TestPluginListAndToolPreview(t *testing.T) {
	s, _ := composerServer(t)
	listed, err := s.listPlugins()
	if err != nil {
		t.Fatal(err)
	}
	var ids []plugin.ID
	var apple plugin.Descriptor
	for _, d := range listed.Plugins {
		ids = append(ids, d.ID)
		if d.ID == builtin.AppleID {
			apple = d
		}
	}
	wantIDs := []plugin.ID{builtin.CodexID, builtin.ClaudeID, builtin.AgyID, builtin.PiID, builtin.AppleID}
	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("plugin IDs = %v, want %v", ids, wantIDs)
	}
	if apple.Program != "/usr/bin/fm" || apple.HasSession || !apple.HasTitle || apple.TitleUsesPath || apple.Models != nil || apple.HasUsage || apple.FirstMessage {
		t.Fatalf("unexpected Apple descriptor: %+v", apple)
	}
	// Session preview on a title-only plugin returns an inline error.
	if prev, err := s.previewTool(&protocol.Preview{ToolType: "apple"}); err != nil || !strings.Contains(prev.Error, "does not support interactive sessions") {
		t.Fatalf("expected inline error for title-only session preview: %+v, err=%v", prev, err)
	}

	// Settings tool editor preview with CLI path and options.
	prev, err := s.previewTool(&protocol.Preview{
		ToolType:   "codex",
		Path:       "/opt/bin/codex",
		Model:      "gpt-6-sol",
		Effort:     "high",
		Permission: "approve-for-me",
	})
	if err != nil || prev.Error != "" || prev.Command != "/opt/bin/codex --no-alt-screen --model gpt-6-sol -c model_reasoning_effort=high --approve-for-me" {
		t.Fatalf("preview codex = %+v, err=%v", prev, err)
	}
	// Draft snapshot preview with Base.
	prev, err = s.previewTool(&protocol.Preview{
		ToolType:   "claude",
		Base:       "/custom/claude",
		Model:      "opus",
		Effort:     "low",
		Permission: "plan",
	})
	if err != nil || prev.Error != "" || prev.Command != "/custom/claude --model opus --effort low --permission-mode plan" {
		t.Fatalf("preview claude draft = %+v, err=%v", prev, err)
	}
	// Title tool preview.
	prev, err = s.previewTool(&protocol.Preview{
		TitleTool: "codex",
		Model:     "gpt-6-luna",
		Effort:    "low",
	})
	if err != nil || prev.Error != "" || !strings.HasPrefix(prev.Command, "codex exec ") || !strings.HasSuffix(prev.Command, "--model gpt-6-luna -c model_reasoning_effort=low -") {
		t.Fatalf("preview title codex = %+v, err=%v", prev, err)
	}
	// Inline validation errors on invalid Path or unknown plugin.
	if prev, err = s.previewTool(&protocol.Preview{ToolType: "codex", Path: "codex; id"}); err != nil || prev.Error == "" {
		t.Fatalf("expected inline error for bad path: %+v, %v", prev, err)
	}
	if prev, err = s.previewTool(&protocol.Preview{ToolType: "acme/missing"}); err != nil || !strings.Contains(prev.Error, "not installed") {
		t.Fatalf("expected inline error for missing plugin: %+v, %v", prev, err)
	}
}

func TestAppleIsTitleOnlyAndPinnedToSystemFM(t *testing.T) {
	s, _ := composerServer(t)
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	// Apple is title-only, so it has no row in settings.Tools.
	if slices.ContainsFunc(settings.Tools, func(tool history.Tool) bool { return tool.Type == string(builtin.AppleID) }) {
		t.Fatalf("title-only apple built-in must not appear in settings.Tools: %+v", settings.Tools)
	}
	// toolPrograms still includes Apple so tool-check detects /usr/bin/fm for Automatic titles.
	if got := s.programs()["apple"]; got != "/usr/bin/fm" {
		t.Fatalf("apple program = %q, want /usr/bin/fm", got)
	}
	const wantTitle = "/usr/bin/fm respond --model system --guardrails permissive-content-transformations --greedy --no-stream"
	tool, err := findTitleToolWith(history.TitleChoice{Tool: "apple"}, s.programs())
	if err != nil || tool.Command != wantTitle {
		t.Fatalf("Apple title command = %q (err=%v), want %q", tool.Command, err, wantTitle)
	}
	prev, err := s.previewTool(&protocol.Preview{TitleTool: "apple"})
	if err != nil || prev.Error != "" || prev.Command != wantTitle {
		t.Fatalf("Apple title preview = %+v (err=%v), want %q", prev, err, wantTitle)
	}
}

func TestExternalTitleOnlyAndSessionTitlePlugins(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, _ := composerServer(t)
	dir := t.TempDir()
	titlerScript := filepath.Join(dir, "titler.sh")
	if err := os.WriteFile(titlerScript, []byte("#!/bin/sh\necho \"bbflow-title: External Title $*\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. Title-only external plugin with static models.
	titleOnly, err := plugin.ParseManifest([]byte(`{
		"apiVersion": 3,
		"id": "acme/titler",
		"name": "Acme Titler",
		"program": "` + titlerScript + `",
		"title": {
			"args": ["--fast"],
			"model": {"args": ["--model", "{model}"]}, "defaultModel": "mini"
		},
		"models": {
			"source": "static",
			"items": [{"id": "mini", "name": "Mini"}, {"id": "pro", "name": "Pro"}]
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	addRes, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifestJSON(t, titleOnly)})
	if err != nil || !addRes.Added {
		t.Fatalf("addPlugin title-only: %+v, err=%v", addRes, err)
	}
	if slices.ContainsFunc(addRes.Settings.Tools, func(tool history.Tool) bool { return tool.Type == "acme/titler" }) {
		t.Fatalf("title-only plugin appeared in settings.Tools: %+v", addRes.Settings.Tools)
	}
	// Appears in title-tools, supports tool-preview, tool-models, title-test, and title-tool-set.
	listedTitles, err := s.listTitleTools()
	if err != nil {
		t.Fatal(err)
	}
	found := slices.ContainsFunc(listedTitles.Tools, func(tt protocol.TitleTool) bool {
		return tt.ID == "acme/titler" && tt.Origin == plugin.OriginExternal && tt.Type == "acme/titler" && tt.Model == "mini"
	})
	if !found {
		t.Fatalf("acme/titler missing from title-tools: %+v", listedTitles.Tools)
	}
	prev, err := s.previewTool(&protocol.Preview{TitleTool: "acme/titler", Model: "pro"})
	if err != nil || prev.Error != "" || prev.Command != titlerScript+" --fast --model pro" {
		t.Fatalf("preview external title tool: %+v, err=%v", prev, err)
	}
	models, err := s.toolModels(context.Background(), "acme/titler", false)
	if err != nil || len(models.Models) != 2 {
		t.Fatalf("toolModels on title-only plugin: %+v, err=%v", models, err)
	}
	setRes, err := s.setTitleTool(context.Background(), history.TitleChoice{Tool: "acme/titler", Model: "pro"})
	if err != nil || setRes.Settings.TitleTool != "acme/titler" || setRes.Title != "External Title --fast --model pro" {
		t.Fatalf("setTitleTool external: %+v, err=%v", setRes, err)
	}
	// Removing active external title plugin resets automatic titles back to none.
	remRes, err := s.removePlugin("acme/titler")
	if err != nil || !remRes.TitleReset || remRes.Settings.TitleTool != "none" {
		t.Fatalf("removePlugin active external title tool: %+v, err=%v", remRes, err)
	}

	// 2. Session + title external plugin shares its CLI path override with its title command.
	altScript := filepath.Join(dir, "alt-titler.sh")
	if err := os.WriteFile(altScript, []byte("#!/bin/sh\necho 'bbflow-title: Override Path'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	both, err := plugin.ParseManifest([]byte(`{
		"apiVersion": 3,
		"id": "acme/both",
		"name": "Acme Both",
		"program": "` + titlerScript + `",
		"terminal": {"args": ["-i"]},
		"title": {"args": ["--title"]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	addBoth, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifestJSON(t, both), Enable: true})
	if err != nil {
		t.Fatal(err)
	}
	for i := range addBoth.Settings.Tools {
		if addBoth.Settings.Tools[i].Type == "acme/both" {
			addBoth.Settings.Tools[i].Path = altScript
		}
	}
	if _, err := s.store.SaveSettings(addBoth.Settings); err != nil {
		t.Fatal(err)
	}
	prevBoth, err := s.previewTool(&protocol.Preview{TitleTool: "acme/both"})
	if err != nil || prevBoth.Command != altScript+" --title" {
		t.Fatalf("session+title external plugin did not use CLI path override: %+v, err=%v", prevBoth, err)
	}
	setBoth, err := s.setTitleTool(context.Background(), history.TitleChoice{Tool: "acme/both"})
	if err != nil || setBoth.Title != "Override Path" {
		t.Fatalf("setTitleTool session+title with CLI path override: %+v, err=%v", setBoth, err)
	}
}

func TestDraftLaunchUsesTheCurrentManifestAndRefusesAMissingPlugin(t *testing.T) {
	s, _ := composerServer(t)
	project, err := s.addProject("Guard Project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.ParseManifest([]byte(`{
		"apiVersion": 3,
		"id": "acme/guard",
		"name": "Acme Guard",
		"program": "guard",
		"terminal": {"permissions": {"read-only": {"args": ["--sandbox", "read-only"]}}},
		"permissions": [{"id": "read-only", "label": "Read Only"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	addRes, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifestJSON(t, manifest), Enable: true})
	if err != nil || !addRes.Added || addRes.PluginsRevision != 1 {
		t.Fatalf("addPlugin: %+v, err=%v", addRes, err)
	}
	draft, err := s.prepareProject(context.Background(), project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.savePreparation(&protocol.Configure{
		Session: draft.ID,
		Preparation: &protocol.PreparationConfig{
			Revision:   draft.Preparation.Revision,
			ToolID:     "plugin-acme/guard",
			Permission: "read-only",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	size := protocol.Size{Rows: 24, Cols: 80}
	// reinstall updates the plugin to a manifest with only the permission mode id, or
	// with no permission mode for an empty id.
	reinstall := func(id string, args ...string) {
		t.Helper()
		changed := manifest
		terminal := *manifest.Terminal
		changed.Permissions, terminal.Permissions = nil, nil
		if id != "" {
			changed.Permissions = []plugin.Permission{{ID: id, Label: "Read Only"}}
			terminal.Permissions = map[string]plugin.Binding{id: {Args: args}}
		}
		changed.Terminal = &terminal
		if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifestJSON(t, changed), Enable: true}); err != nil {
			t.Fatal(err)
		}
	}

	// A removed plugin, or a plugin without the permission mode of the draft, refuses the
	// start and keeps the draft.
	if _, err := s.removePlugin("acme/guard"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.launchPrepared(context.Background(), saved.ID, saved.Preparation.Revision, 0, size, false); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("expected launch refusal when plugin removed, got %v", err)
	}
	reinstall("")
	if _, _, err := s.launchPrepared(context.Background(), saved.ID, saved.Preparation.Revision, 0, size, false); err == nil || !strings.Contains(err.Error(), "no longer valid") {
		t.Fatalf("expected launch refusal without the permission mode, got %v", err)
	}

	// The start builds the options from the manifest at that time.
	reinstall("read-only", "--ro")
	_, run, err := s.launchPrepared(context.Background(), saved.ID, saved.Preparation.Revision, 0, size, false)
	if err != nil || run.Command != "guard --ro" {
		t.Fatalf("launch with the updated manifest: run=%+v err=%v", run, err)
	}
}

func TestExternalPluginModelsUsageTildeAndCacheInvalidation(t *testing.T) {
	// The commands of a plugin run with /bin/sh. They do not need the shell of the user.
	t.Setenv("SHELL", "bbflow-absent-shell")
	home := t.TempDir()
	t.Setenv("HOME", home)
	s, _ := composerServer(t)

	// Minimal session-only plugin works with zero optional capabilities.
	minimal, err := plugin.ParseManifest([]byte(`{
		"apiVersion": 3,
		"id": "acme/minimal",
		"name": "Acme Minimal",
		"program": "acme-min",
		"terminal": {}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifestJSON(t, minimal), Enable: true}); err != nil {
		t.Fatal(err)
	}
	if prev, err := s.previewTool(&protocol.Preview{ToolType: "acme/minimal"}); err != nil || prev.Command != "acme-min" {
		t.Fatalf("minimal preview: %+v, %v", prev, err)
	}
	if _, err := s.toolModels(context.Background(), "acme/minimal", false); err == nil {
		t.Fatal("minimal plugin unexpectedly listed models")
	}
	if _, err := s.toolUsage(context.Background(), "acme/minimal", false); err == nil {
		t.Fatal("minimal plugin unexpectedly checked usage")
	}

	// Dynamic external plugin: verify BBFLOW_* env, ~/ expansion, cache invalidation on
	// manifest update, and out-of-range usage error (no clamping).
	dir := t.TempDir()
	envLog := filepath.Join(dir, "env.log")
	modelsV1 := `printf '%s\n%s\n%s\n' "$BBFLOW_PLUGIN_API" "$BBFLOW_PLUGIN_ID" "$BBFLOW_PROGRAM" > '` + envLog + `'; echo '{"models":[{"id":"v1","name":"V1"}]}'`
	modelsV2 := `echo '{"models":[{"id":"v2","name":"V2"}]}'`
	usageOK := `test -n "$BBFLOW_NOW" && echo '{"plan":"team","groups":[{"windows":[{"label":"5-hour","used":42.5}]}]}'`
	usageBad := `echo '{"groups":[{"windows":[{"label":"5-hour","used":4200}]}]}'`

	dynamic := plugin.Manifest{
		APIVersion: plugin.CurrentAPIVersion,
		ID:         "acme/dyn",
		Name:       "Acme Dyn",
		Program:    "~/bin/dyn-cli",
		Models:     &plugin.ModelSpec{Source: plugin.SourceCommand, Command: modelsV1},
		Terminal:   &plugin.TerminalSpec{ModeSpec: plugin.ModeSpec{Model: &plugin.Binding{Args: []string{"--model", "{model}"}}}},
		Usage:      &plugin.UsageSpec{Command: usageOK},
	}
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifestJSON(t, dynamic), Enable: true}); err != nil {
		t.Fatal(err)
	}
	list1, err := s.toolModels(context.Background(), "acme/dyn", false)
	if err != nil || len(list1.Models) != 1 || list1.Models[0].ID != "v1" {
		t.Fatalf("models v1: %+v, err=%v", list1, err)
	}
	logged, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	wantEnv := "3\nacme/dyn\n" + filepath.Join(home, "bin/dyn-cli") + "\n"
	if string(logged) != wantEnv {
		t.Fatalf("env = %q, want %q", string(logged), wantEnv)
	}
	usageReply, err := s.toolUsage(context.Background(), "acme/dyn", false)
	if err != nil || usageReply.Error != "" || usageReply.Plan != "team" || usageReply.Groups[0].Windows[0].Used != 42.5 {
		t.Fatalf("usage OK: %+v, err=%v", usageReply, err)
	}

	// Updating manifest clears both model and usage caches immediately (no refresh flag needed).
	dynamic.Models.Command = modelsV2
	dynamic.Usage.Command = usageBad
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifestJSON(t, dynamic)}); err != nil {
		t.Fatal(err)
	}
	list2, err := s.toolModels(context.Background(), "acme/dyn", false)
	if err != nil || len(list2.Models) != 1 || list2.Models[0].ID != "v2" {
		t.Fatalf("models v2 after update (cache not invalidated?): %+v, err=%v", list2, err)
	}
	badUsage, err := s.toolUsage(context.Background(), "acme/dyn", false)
	if err != nil || !strings.Contains(badUsage.Error, "outside 0..100") {
		t.Fatalf("expected out-of-range usage error (no clamping), got %+v, err=%v", badUsage, err)
	}
}

func TestInFlightModelListDoesNotOverwriteAfterPluginUpdate(t *testing.T) {
	s, _ := composerServer(t)
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	release := filepath.Join(dir, "release")

	slowV1 := `touch '` + started + `'; while [ ! -f '` + release + `' ]; do sleep 0.02; done; echo '{"models":[{"id":"stale-v1","name":"Stale V1"}]}'`
	fastV2 := `echo '{"models":[{"id":"fresh-v2","name":"Fresh V2"}]}'`

	manifest := plugin.Manifest{
		APIVersion: plugin.CurrentAPIVersion,
		ID:         "acme/race",
		Name:       "Acme Race",
		Program:    "race-cli",
		Models:     &plugin.ModelSpec{Source: plugin.SourceCommand, Command: slowV1},
		Terminal:   &plugin.TerminalSpec{ModeSpec: plugin.ModeSpec{Model: &plugin.Binding{Args: []string{"--model", "{model}"}}}},
	}
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifestJSON(t, manifest), Enable: true}); err != nil {
		t.Fatal(err)
	}
	done := make(chan protocol.ToolModels, 1)
	go func() {
		list, _ := s.toolModels(context.Background(), "acme/race", false)
		done <- list
	}()
	for range 200 {
		if _, err := os.Stat(started); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Update manifest while the v1 model list command is still running.
	manifest.Models.Command = fastV2
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: manifestJSON(t, manifest)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-done
	// Subsequent request must run v2, never serve the stale v1 result from cache.
	got, err := s.toolModels(context.Background(), "acme/race", false)
	if err != nil || len(got.Models) != 1 || got.Models[0].ID != "fresh-v2" {
		t.Fatalf("stale in-flight model list poisoned cache: %+v, err=%v", got, err)
	}
}

// A view learns about a plugin change from status-watch. The first message has the
// current plugin revision, and each change sends the next one.
func TestStatusWatchPublishesThePluginRevision(t *testing.T) {
	t.Parallel()
	u := serveReleases(t, nil)
	revision := func(reason string, want int64) {
		t.Helper()
		for {
			u.watch.SetReadDeadline(time.Now().Add(5 * time.Second))
			message, err := u.watch.Receive()
			if err != nil {
				t.Fatalf("%s: %v", reason, err)
			}
			if message.GetStatuses() != nil && message.GetStatuses().PluginsRevision == want {
				return
			}
		}
	}
	revision("first message", 0)
	manifest := json.RawMessage(`{"apiVersion":3,"id":"acme/watch","name":"Acme Watch","program":"acme","terminal":{}}`)
	if _, err := client.Call(u.target, rpc.WorkspaceServiceClient.PluginAdd, &pb.PluginAddRequest{Plugin: manifest}); err != nil {
		t.Fatal(err)
	}
	revision("after plugin-add", 1)
	if _, err := client.Call(u.target, rpc.WorkspaceServiceClient.PluginRemove, &pb.PluginRemoveRequest{PluginId: "acme/watch"}); err != nil {
		t.Fatal(err)
	}
	revision("after plugin-remove", 2)
}

// A saved manifest near the size limit checks again as the manifest editor sends it: as
// JSON without HTML escapes. The saved form adds no field that the file left out. The
// manifest leaves out each optional field that its parts can leave out.
func TestSavedManifestChecksAgainNearTheSizeLimit(t *testing.T) {
	s, _ := composerServer(t)
	items := make([]string, 4000)
	for i := range items {
		items[i] = fmt.Sprintf(`{"id":"m%04d","name":"R&D R&D"}`, i)
	}
	file := []byte(`{"apiVersion":3,"id":"acme/large","name":"Acme Large","program":"acme-large",` +
		`"models":{"source":"static","items":[` + strings.Join(items, ",") + `]},` +
		`"permissions":[{"id":"default","label":"Use CLI default"}],` +
		`"terminal":{"model":{"args":["--model","{model}"]},"effort":{"style":"model-suffix"},"permissions":{"default":{}},"message":{"style":"positional-after-dash"}},` +
		`"title":{"model":{"args":["--model","{model}"]},"effort":{"style":"model-suffix"}},` +
		`"usage":{"command":"acme-large usage"}}`)
	if len(file) > plugin.MaxManifestBytes {
		t.Fatalf("the manifest has %d bytes", len(file))
	}
	if _, err := s.addPlugin(&pb.PluginAddRequest{Plugin: file}); err != nil {
		t.Fatal(err)
	}
	settings, err := s.store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(settings.Plugins, func(m plugin.Manifest) bool { return m.ID == "acme/large" })
	var saved bytes.Buffer
	encoder := json.NewEncoder(&saved)
	encoder.SetEscapeHTML(false)
	if err = encoder.Encode(settings.Plugins[index]); err != nil {
		t.Fatal(err)
	}
	if got := bytes.TrimSpace(saved.Bytes()); !bytes.Equal(got, file) {
		t.Fatalf("the saved manifest has %d bytes, the file %d", len(got), len(file))
	}
	if _, err = s.checkPlugin(bytes.TrimSpace(saved.Bytes())); err != nil {
		t.Fatal(err)
	}
}

func TestPluginPreviewListsMemberCapabilities(t *testing.T) {
	s, _ := composerServer(t)
	check, err := s.checkPlugin([]byte(`{"apiVersion":3,"id":"work/tools","name":"Work","version":"1.0.0","executable":"work","tools":[
 {"id":"work/agent","name":"Agent","program":"work","models":{"source":"static","items":[{"id":"fast","name":"Fast"}]},"permissions":[{"id":"ask","label":"Ask"}],
 "terminal":{"args":["agent"],"model":{"args":["--model","{model}"]},"permissions":{"ask":{"args":["--ask"]}},"message":{"style":"positional-after-dash"}}},
 {"id":"work/title","name":"Title","program":"work","title":{"args":["title"]}}]}`))
	if err != nil || !check.Plugin.HasSession || len(check.Tools) != 2 {
		t.Fatal(check, err)
	}
	agent, title := check.Tools[0], check.Tools[1]
	if agent.Models == nil || agent.Models.Source != plugin.SourceStatic || len(agent.Permissions) != 1 || !agent.FirstMessage || agent.HasTitle || !title.HasTitle || title.HasSession || title.Models != nil {
		t.Fatal(check.Tools)
	}
}
