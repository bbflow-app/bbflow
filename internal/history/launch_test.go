package history

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"bbflow/internal/plugin"
)

func TestSettingsPersistAndRejectStaleEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := store.Settings()
	// A new database selects Use worktree, the update check, and the automatic port.
	// Upgrades keep the saved worktree choice. It has the four built-in tools, off until
	// the tool check of the server.
	if err != nil || len(settings.Tools) != 4 || !settings.CheckTools || !settings.Worktree || settings.Base != "HEAD" || settings.Appearance != "system" || !settings.UpdateCheck || settings.Port != 0 {
		t.Fatal(settings, err)
	}
	settings.Tools[0].Enabled, settings.Tools[0].Path = true, "/opt/bin/codex"
	settings.DefaultTool = "builtin-codex"
	settings.Worktree = false
	settings.UpdateCheck = false
	settings.Appearance = "invalid"
	if _, err := store.SaveSettings(settings); err == nil {
		t.Fatal("accepted invalid appearance")
	}
	settings.Appearance = "dark"
	for _, port := range []int{-1, 1, MinPort - 1, 65536, 6000, 10080} {
		settings.Port = port
		if _, err := store.SaveSettings(settings); err == nil {
			t.Fatal("accepted invalid port", port)
		}
	}
	// Browsers open the neighbors of a blocked port.
	settings.Port = 6001
	saved, err := store.SaveSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SaveSettings(settings); err == nil {
		t.Fatal("overwrote settings")
	}
	project, err := store.CreateProject("Project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.CreatePreparation("Prepared", project.Workspace, project.ID, Preparation{Command: "echo saved", ToolName: "Fixture"})
	if err != nil {
		t.Fatal(err)
	}
	// A draft keeps the permission mode of its type. A mode of another type, or a mode
	// for Shell, does not save.
	codex := Preparation{ToolID: "builtin-codex", ToolName: "Codex", ToolType: "codex", Command: "codex --no-alt-screen", Permission: "approve-for-me"}
	agent, err := store.CreatePreparation("Codex draft", project.Workspace, project.ID, codex)
	if err != nil || agent.Preparation.Permission != "approve-for-me" {
		t.Fatal("lost the permission mode of a draft", agent.Preparation, err)
	}
	for _, p := range []Preparation{{ToolID: "builtin-codex", ToolType: "codex", Command: "codex", Permission: "plan"}, {Permission: "approve-for-me"}} {
		if _, err := store.CreatePreparation("Invalid", project.Workspace, project.ID, p); err == nil {
			t.Fatal("accepted a permission mode", p)
		}
		p.Revision = agent.Preparation.Revision
		if _, err := store.SavePreparation(agent.ID, "", p); err == nil {
			t.Fatal("saved a permission mode", p)
		}
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	got, err := store.Settings()
	if err != nil || got.Revision != saved.Revision || got.DefaultTool != "builtin-codex" || got.Tools[0].Command != "/opt/bin/codex --no-alt-screen" || got.Worktree || got.Appearance != "dark" || got.UpdateCheck || got.Port != 6001 {
		t.Fatal(got, err)
	}
	restored, err := store.Session(session.ID)
	if err != nil || restored.Preparation == nil || restored.Preparation.Command != "echo saved" || restored.Preparation.State != "draft" || restored.Run != nil {
		t.Fatal("preparation changed on reopen", restored, err)
	}
	if restored, err = store.Session(agent.ID); err != nil || restored.Preparation.Permission != "approve-for-me" {
		t.Fatal("the permission mode of a draft changed on reopen", restored.Preparation, err)
	}
	got.DefaultTool = "missing"
	if _, err = store.SaveSettings(got); err == nil {
		t.Fatal("accepted absent default tool")
	}
	for _, command := range []string{"echo hi\rwhoami", "echo\x00bad", "echo hi\nexit"} {
		if plugin.ValidateCommand(command) == nil {
			t.Fatal("accepted control character")
		}
	}
}

// Saved prompts keep their order and their text. A save trims the name. It rejects a
// prompt list that a menu cannot show unambiguously, and text that Send would reject.
func TestPromptSettings(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || settings.Prompts == nil || len(settings.Prompts) != 0 {
		t.Fatal("a new database has prompts", settings.Prompts, err)
	}
	text := "Use the review-loop skill as the reviewer for PR #"
	multiline := "Summarize the branch.\n\tList the risks. "
	settings.Prompts = []Prompt{{ID: "b", Name: "  Review PR ", Text: text}, {ID: "a", Name: "Summary", Text: multiline}}
	if settings, err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	want := []Prompt{{ID: "b", Name: "Review PR", Text: text}, {ID: "a", Name: "Summary", Text: multiline}}
	if saved, err := store.Settings(); err != nil || !slices.Equal(saved.Prompts, want) || !slices.Equal(settings.Prompts, want) {
		t.Fatal("the prompts changed", saved.Prompts, settings.Prompts, err)
	}
	// A save without the field removes all prompts, as for the tools.
	empty := settings
	empty.Prompts = nil
	if saved, err := store.SaveSettings(empty); err != nil || saved.Prompts == nil || len(saved.Prompts) != 0 {
		t.Fatal("a save without prompts kept them", saved.Prompts, err)
	} else {
		settings = saved
	}
	many := make([]Prompt, maxPrompts+1)
	for i := range many {
		many[i] = Prompt{ID: strings.Repeat("x", i+1), Name: "Prompt " + strings.Repeat("x", i+1), Text: "text"}
	}
	for _, test := range []struct {
		prompts []Prompt
		message string
	}{
		{many, "at most 100 prompts"},
		{[]Prompt{{ID: "", Name: "No ID", Text: "text"}}, "unique IDs"},
		{[]Prompt{{ID: strings.Repeat("x", 101), Name: "Long ID", Text: "text"}}, "unique IDs"},
		{[]Prompt{{ID: "a", Name: "One", Text: "text"}, {ID: "a", Name: "Two", Text: "text"}}, "unique IDs"},
		{[]Prompt{{ID: "a", Name: " ", Text: "text"}}, "use a name"},
		{[]Prompt{{ID: "a", Name: "Line\nbreak", Text: "text"}}, "use a name"},
		{[]Prompt{{ID: "a", Name: "Review PR", Text: "text"}, {ID: "b", Name: "review pr ", Text: "text"}}, "another prompt has the name"},
		{[]Prompt{{ID: "a", Name: "Blank", Text: " \n\t"}}, "has no text"},
		{[]Prompt{{ID: "a", Name: "Long", Text: strings.Repeat("x", maxPromptText+1)}}, "longer than 16 KiB"},
		{[]Prompt{{ID: "a", Name: "Return", Text: "one\r\ntwo"}}, "control characters"},
		{[]Prompt{{ID: "a", Name: "Escape", Text: "red \x1b[31m"}}, "control characters"},
		{[]Prompt{{ID: "a", Name: "Bytes", Text: "bad \xff"}}, "control characters"},
	} {
		next := settings
		next.Prompts = test.prompts
		if _, err := store.SaveSettings(next); err == nil || !strings.Contains(err.Error(), test.message) {
			t.Fatalf("accepted invalid prompts %.80q: %v", test.prompts, err)
		}
	}
	// The limits themselves save.
	settings.Prompts = slices.Clone(many[:maxPrompts])
	settings.Prompts[0].Text = strings.Repeat("é", maxPromptText/2)
	if saved, err := store.SaveSettings(settings); err != nil || len(saved.Prompts) != maxPrompts {
		t.Fatal("rejected prompts at the limits", err)
	}
}

// Prompt groups keep their order and their IDs. A save trims the names. A prompt names
// its group by ID, so a group rename keeps its prompts. A save rejects a group that a
// menu cannot show unambiguously, and a prompt in a group that does not exist.
func TestPromptGroupSettings(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || settings.PromptGroups == nil || len(settings.PromptGroups) != 0 {
		t.Fatal("a new database has prompt groups", settings.PromptGroups, err)
	}
	settings.PromptGroups = []PromptGroup{{ID: "t", Name: " Tests "}, {ID: "g", Name: "Git"}}
	settings.Prompts = []Prompt{{ID: "a", Name: "Continue", Text: "Continue."}, {ID: "b", Name: "Commit", Text: "Commit.", Group: "g"}, {ID: "c", Name: "Run checks", Text: "Run make check.", Group: "t"}}
	if settings, err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	wantGroups := []PromptGroup{{ID: "t", Name: "Tests"}, {ID: "g", Name: "Git"}}
	if saved, err := store.Settings(); err != nil || !slices.Equal(saved.PromptGroups, wantGroups) || !slices.Equal(saved.Prompts, settings.Prompts) || saved.Prompts[1].Group != "g" {
		t.Fatal("the prompt groups changed", saved.PromptGroups, saved.Prompts, err)
	}
	// A rename changes only the group. Its prompts keep the group ID.
	settings.PromptGroups[1].Name = "Git and PRs"
	if saved, err := store.SaveSettings(settings); err != nil || saved.PromptGroups[1] != (PromptGroup{ID: "g", Name: "Git and PRs"}) || saved.Prompts[1].Group != "g" {
		t.Fatal("a rename lost the prompts of the group", saved, err)
	} else {
		settings = saved
	}
	many := make([]PromptGroup, maxPromptGroups+1)
	for i := range many {
		many[i] = PromptGroup{ID: strings.Repeat("x", i+1), Name: "Group " + strings.Repeat("x", i+1)}
	}
	for _, test := range []struct {
		groups  []PromptGroup
		prompts []Prompt
		message string
	}{
		{many, nil, "at most 50 prompt groups"},
		{[]PromptGroup{{ID: "", Name: "No ID"}}, nil, "unique IDs"},
		{[]PromptGroup{{ID: strings.Repeat("x", 101), Name: "Long ID"}}, nil, "unique IDs"},
		{[]PromptGroup{{ID: "a", Name: "One"}, {ID: "a", Name: "Two"}}, nil, "unique IDs"},
		{[]PromptGroup{{ID: "a", Name: " "}}, nil, "use a name"},
		{[]PromptGroup{{ID: "a", Name: "Tab\tname"}}, nil, "use a name"},
		{[]PromptGroup{{ID: "a", Name: "Tests"}, {ID: "b", Name: "tests "}}, nil, "another prompt group has the name"},
		{nil, []Prompt{{ID: "a", Name: "Lost", Text: "text", Group: "gone"}}, "the group of the prompt \"Lost\" does not exist"},
		{[]PromptGroup{{ID: "a", Name: "A"}}, []Prompt{{ID: "p", Name: "Review", Text: "text", Group: "a"}, {ID: "q", Name: "review", Text: "text"}}, "another prompt has the name"},
	} {
		next := settings
		next.PromptGroups, next.Prompts = test.groups, test.prompts
		if _, err := store.SaveSettings(next); err == nil || !strings.Contains(err.Error(), test.message) {
			t.Fatalf("accepted invalid prompt groups %.80v: %v", test.groups, err)
		}
	}
	// The limit itself saves, and a group can be empty.
	settings.PromptGroups = slices.Clone(many[:maxPromptGroups])
	settings.Prompts = []Prompt{{ID: "a", Name: "One", Text: "text", Group: many[0].ID}}
	if saved, err := store.SaveSettings(settings); err != nil || len(saved.PromptGroups) != maxPromptGroups {
		t.Fatal("rejected prompt groups at the limit", err)
	}
}

func TestRemoteAccessSettings(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || settings.RemoteOn || settings.RemoteHost != "" || settings.RemoteLogin != "" || settings.RemoteAccess() {
		t.Fatal("a new database turned remote access on", settings, err)
	}
	// The switch saves without the two values, and remote access stays off.
	settings.RemoteOn = true
	if settings, err = store.SaveSettings(settings); err != nil || !settings.RemoteOn || settings.RemoteAccess() {
		t.Fatal("the switch alone turned remote access on", settings, err)
	}
	for _, host := range []string{"localhost", "my-mac", "127.0.0.1", "100.64.0.1:443", "my-mac.localhost", "my-mac.example.ts.net:0", "my-mac.example.ts.net:65536", "my-mac.example.ts.net:08", "my-mac.example.ts.net:", "https://my-mac.example.ts.net", "my-mac.example.ts.net/", "my mac.example.ts.net", "-mac.example.ts.net", "my-mac..ts.net", "*.ts.net", strings.Repeat("a", 64) + ".ts.net", strings.Repeat("a.", 127) + "net"} {
		settings.RemoteHost = host
		if _, err := store.SaveSettings(settings); err == nil || !strings.Contains(err.Error(), "remote host must be a DNS name") {
			t.Fatal("accepted invalid remote host", host, err)
		}
	}
	settings.RemoteHost = ""
	for _, login := range []string{"two words@example.com", "café@example.com", "line\nbreak", strings.Repeat("a", 255)} {
		settings.RemoteLogin = login
		if _, err := store.SaveSettings(settings); err == nil || !strings.Contains(err.Error(), "Tailscale login must be") {
			t.Fatal("accepted invalid Tailscale login", login, err)
		}
	}
	// One value alone saves, and remote access stays off.
	settings.RemoteHost, settings.RemoteLogin = "  My-Mac.Example.ts.net ", ""
	if settings, err = store.SaveSettings(settings); err != nil || settings.RemoteHost != "my-mac.example.ts.net" || settings.RemoteAccess() {
		t.Fatal(settings, err)
	}
	settings.RemoteHost, settings.RemoteLogin = "my-mac.example.ts.net:8443", " User@Example.com "
	if settings, err = store.SaveSettings(settings); err != nil || settings.RemoteHost != "my-mac.example.ts.net:8443" || settings.RemoteLogin != "User@Example.com" || !settings.RemoteAccess() {
		t.Fatal(settings, err)
	}
	if saved, err := store.Settings(); err != nil || saved.RemoteHost != settings.RemoteHost || saved.RemoteLogin != settings.RemoteLogin || !saved.RemoteOn {
		t.Fatal(saved, err)
	}
	// The switch turns remote access off and keeps the two values.
	settings.RemoteOn = false
	if settings, err = store.SaveSettings(settings); err != nil || settings.RemoteAccess() || settings.RemoteHost != "my-mac.example.ts.net:8443" || settings.RemoteLogin != "User@Example.com" {
		t.Fatal("the switch did not turn remote access off", settings, err)
	}
	// A save of both values does not turn the switch on.
	settings.RemoteHost = "other.example.ts.net"
	if settings, err = store.SaveSettings(settings); err != nil || settings.RemoteOn || settings.RemoteAccess() {
		t.Fatal("a save of the values turned remote access on", settings, err)
	}
	settings.RemoteOn = true
	if settings, err = store.SaveSettings(settings); err != nil || !settings.RemoteAccess() {
		t.Fatal(settings, err)
	}
	// A title tool change keeps remote access.
	if settings, err = store.SetTitleTool(TitleChoice{Tool: "codex"}, settings.Choice()); err != nil || !settings.RemoteAccess() {
		t.Fatal(settings, err)
	}
}

func TestRunsListEachTerminalOfASessionInOrder(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := store.CreateSession("Runs", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if runs, err := store.Runs(session.ID); err != nil || len(runs) != 0 {
		t.Fatal(runs, err)
	}
	var ids []RunID
	var last int64
	for i := range 3 {
		run, err := store.NewRun(session.ID)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, run.ID)
		if i == 2 {
			break // A run that never started has no events.
		}
		if _, err = store.Append(session.ID, run.ID, "start", []byte(`{"tool":"Fixture"}`), ""); err != nil {
			t.Fatal(err)
		}
		event, err := store.Append(session.ID, run.ID, "output", []byte("out"), "out")
		if err != nil {
			t.Fatal(err)
		}
		last = event.Seq
	}
	runs, err := store.Runs(session.ID)
	if err != nil || len(runs) != 3 {
		t.Fatal(runs, err)
	}
	for i, run := range runs {
		if run.ID != ids[i] {
			t.Fatalf("run %d is %s, expected %s", i, run.ID, ids[i])
		}
	}
	if runs[1].Last != last || runs[1].First != last-1 || string(runs[1].Start) != `{"tool":"Fixture"}` || runs[2].First != 0 || len(runs[2].Start) != 0 {
		t.Fatalf("%+v", runs)
	}
}

// RunStarts lists only the runs of one session. Each run keeps its first start event.
func TestRunStartsAndSessionRunStayInOneSession(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := store.CreateSession("Runs", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateSession("Other", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if runs, err := store.RunStarts(session.ID); err != nil || len(runs) != 0 {
		t.Fatal(runs, err)
	}
	record := func(sid SessionID, events ...string) Run {
		t.Helper()
		run, err := store.NewRun(sid)
		if err != nil {
			t.Fatal(err)
		}
		for _, data := range events {
			kind := EventKind("output")
			if strings.HasPrefix(data, "{") {
				kind = "start"
			}
			if _, err = store.Append(sid, run.ID, kind, []byte(data), ""); err != nil {
				t.Fatal(err)
			}
		}
		return *run
	}
	first := record(session.ID, `{}`, "first output")
	foreign := record(other.ID, `{"tool":"Other"}`)
	second := record(session.ID, `{"tool":"Agent"}`, "second output", `{"tool":"Later"}`)
	third := record(session.ID) // A run that never started has no events.
	runs, err := store.RunStarts(session.ID)
	if err != nil || len(runs) != 3 {
		t.Fatal(runs, err)
	}
	for i, want := range []struct {
		id    RunID
		start string
	}{{first.ID, `{}`}, {second.ID, `{"tool":"Agent"}`}, {third.ID, ""}} {
		if runs[i].ID != want.id || runs[i].SessionID != session.ID || string(runs[i].Start) != want.start {
			t.Fatalf("run %d: %+v", i, runs[i])
		}
	}
	if run, err := store.SessionRun(session.ID, second.ID); err != nil || run.ID != second.ID {
		t.Fatal(run, err)
	}
	for _, id := range []RunID{foreign.ID, "missing", ""} {
		if _, err := store.SessionRun(session.ID, id); !errors.Is(err, ErrRunNotFound) {
			t.Fatalf("run %q: %v", id, err)
		}
	}
}

func TestToolTypesAndProfiles(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Tools[0].Profiles = []Profile{{ID: "review", Name: "Review", Permission: "approve-for-me"}}
	settings.Tools[1].Profiles = []Profile{
		{ID: "deep", Name: " Deep work ", Model: "opus", Effort: "high", Permission: "accept-edits"},
		{ID: "quick", Name: "Quick fix", Model: "sonnet", Effort: "low"},
	}
	settings.Tools[1].DefaultProfile = "deep"
	if settings, err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := []string{settings.Tools[0].Type, settings.Tools[1].Type, settings.Tools[2].Type}; !slices.Equal(got, []string{"codex", "claude", "agy"}) {
		t.Fatal("wrong types", got)
	}
	saved, err := store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	want := []Profile{{ID: "deep", Name: "Deep work", Model: "opus", Effort: "high", Permission: "accept-edits"}, {ID: "quick", Name: "Quick fix", Model: "sonnet", Effort: "low"}}
	if !reflect.DeepEqual(saved.Tools[1].Profiles, want) || saved.Tools[1].DefaultProfile != "deep" || saved.Tools[1].Default().Name != "Deep work" {
		t.Fatal("the built-in tool lost its profiles", saved.Tools[1])
	}
	if saved.Tools[0].Profiles[0].Permission != "approve-for-me" || saved.Tools[0].Default() != nil || len(saved.Tools[2].Profiles) != 0 {
		t.Fatal("wrong profiles of the other tools", saved.Tools)
	}
	for _, change := range []func(*Settings){
		func(s *Settings) { s.Tools[2].Type = "codex" },
		// A save cannot add a tool, also with a plugin type.
		func(s *Settings) {
			s.Tools = append(s.Tools, Tool{ID: "search", Name: "Codex search", Command: "codex --search"})
		},
		func(s *Settings) {
			s.Tools = append(s.Tools, Tool{ID: "mine", Name: "Mine", Type: "codex", Origin: plugin.OriginBuiltin})
		},
		func(s *Settings) { s.Tools[0].Profiles[0].Model = "gpt 6" },
		// Antigravity names the effort in the model ID, so an effort needs a model.
		func(s *Settings) { s.Tools[2].Profiles = []Profile{{ID: "p", Name: "Profile", Effort: "high"}} },
		// A permission mode belongs to the type of the tool.
		func(s *Settings) { s.Tools[0].Profiles[0].Permission = "accept-edits" },
		func(s *Settings) { s.Tools[1].Profiles[1].Permission = "bypassPermissions" },
		// The names are unique in the tool without regard to case, and each profile has
		// a name and an ID of its own.
		func(s *Settings) { s.Tools[1].Profiles[1].Name = "deep WORK" },
		func(s *Settings) { s.Tools[1].Profiles[1].Name = " " },
		func(s *Settings) { s.Tools[1].Profiles[1].ID = "deep" },
		func(s *Settings) { s.Tools[1].Profiles[1].ID = "" },
		// The default profile is a profile of the tool.
		func(s *Settings) { s.Tools[0].DefaultProfile = "deep" },
		func(s *Settings) {
			s.Tools[0].Profiles = nil
			for i := range maxProfiles + 1 {
				s.Tools[0].Profiles = append(s.Tools[0].Profiles, Profile{ID: ProfileID(fmt.Sprint(i)), Name: fmt.Sprint("Profile ", i)})
			}
		},
	} {
		changed := saved
		changed.Tools = slices.Clone(saved.Tools)
		for i := range changed.Tools {
			changed.Tools[i].Profiles = slices.Clone(saved.Tools[i].Profiles)
		}
		change(&changed)
		if _, err := store.SaveSettings(changed); err == nil {
			t.Fatal("accepted", changed.Tools)
		}
	}
	// The same name can be a profile of two tools.
	saved.Tools[0].Profiles = []Profile{{ID: "deep", Name: "Deep work", Model: "gpt-6-luna", Effort: "high"}}
	if _, err := store.SaveSettings(saved); err != nil {
		t.Fatal(err)
	}
}

func TestBuiltinToolsStayAndTurnOn(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	// A save without the built-in tools keeps them. A save cannot add a tool.
	settings.Tools = []Tool{}
	settings, err = store.SaveSettings(settings)
	if err != nil || len(settings.Tools) != 4 || settings.Tools[0].ID != "builtin-codex" {
		t.Fatal("built-in tools did not stay", settings.Tools, err)
	}
	added := settings
	added.Tools = append(slices.Clone(settings.Tools), Tool{ID: "mine", Name: "Mine", Command: "./mine.sh", Origin: plugin.OriginBuiltin})
	if _, err = store.SaveSettings(added); err == nil || !strings.Contains(err.Error(), "cannot add a tool") {
		t.Fatal("a save added a tool", err)
	}
	if !settings.CheckTools {
		t.Fatal("a save ended the tool check")
	}
	changed := settings
	changed.Tools = slices.Clone(settings.Tools)
	changed.Tools[0].Type = "claude"
	if _, err = store.SaveSettings(changed); err == nil {
		t.Fatal("changed the type of a built-in tool")
	}
	changed.Tools[0].Type = "codex"
	changed.DefaultTool = "builtin-codex"
	if _, err = store.SaveSettings(changed); err == nil || !strings.Contains(err.Error(), "is off") {
		t.Fatal("made a tool that is off the default tool", err)
	}
	// The check turns on the installed tools once. It turns no tool off.
	settings.Tools[1].Enabled = true
	if settings, err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	checked, err := store.FinishToolCheck(func(kind string) bool { return kind == "codex" })
	if err != nil || checked.CheckTools || checked.Revision != settings.Revision {
		t.Fatal("the check did not finish", checked, err)
	}
	on := map[string]bool{}
	for _, tool := range checked.Tools {
		on[tool.ID] = tool.Enabled
	}
	if want := map[string]bool{"builtin-codex": true, "builtin-claude": true, "builtin-agy": false, "builtin-pi": false}; !maps.Equal(on, want) {
		t.Fatal("wrong tools after the check", on)
	}
	// The name, the type, and the command of a built-in tool stay. The CLI path sets the
	// program of the command.
	changed = checked
	changed.Tools = slices.Clone(checked.Tools)
	changed.Tools[0].Name, changed.Tools[0].Command, changed.Tools[0].Path = "Renamed", "codex --search", "/opt/bin/codex"
	if changed, err = store.SaveSettings(changed); err != nil || changed.Tools[0].Name != "Codex" || changed.Tools[0].Command != "/opt/bin/codex --no-alt-screen" {
		t.Fatal("a save changed the name or the command of a built-in tool", changed.Tools[0], err)
	}
	again, err := store.FinishToolCheck(func(string) bool { return true })
	if err != nil || again.Revision != changed.Revision {
		t.Fatal("a second check changed the settings", again, err)
	}
}

func TestShellTurnsOffAndIsNoDefault(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, _ := store.Settings()
	if settings.ShellOff || settings.DefaultTool != "" {
		t.Fatal("Shell is not the default of a new database", settings)
	}
	settings.ShellOff = true
	if _, err = store.SaveSettings(settings); err == nil || !strings.Contains(err.Error(), "Shell is off") {
		t.Fatal("Shell that is off stayed the default tool", err)
	}
	// The fallback skips Shell that is off, and a tool that is off.
	settings.Tools[1].Enabled = true
	if id, ok := FallbackTool(settings, ""); !ok || id != "builtin-claude" {
		t.Fatal("fallback", id, ok)
	}
	settings.DefaultTool = "builtin-claude"
	if settings, err = store.SaveSettings(settings); err != nil || !settings.ShellOff {
		t.Fatal(settings, err)
	}
	if _, ok := FallbackTool(settings, "builtin-claude"); ok {
		t.Fatal("found a fallback without a tool that is on")
	}
	settings.ShellOff = false
	if id, ok := FallbackTool(settings, "builtin-claude"); !ok || id != "" {
		t.Fatal("Shell is not the fallback", id, ok)
	}
}

func TestTitleSaveNeedsTheTestedCLIPath(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, _ := store.Settings()
	for i := range settings.Tools {
		if settings.Tools[i].Type == "claude" {
			settings.Tools[i].Path = "/opt/a/claude"
		}
	}
	if settings, err = store.SaveSettings(settings); err != nil || settings.PluginPath("claude") != "/opt/a/claude" {
		t.Fatal(settings.PluginPath("claude"), err)
	}
	if _, err = store.SetTitleTool(TitleChoice{Tool: "claude", Model: "haiku"}, settings.Choice()); !errors.Is(err, ErrTitleChanged) {
		t.Fatal("saved a title tool that was tested with another CLI path", err)
	}
	if _, err = store.SetTitleTool(TitleChoice{Tool: "claude", Model: "haiku", Path: "/opt/a/claude"}, settings.Choice()); err != nil {
		t.Fatal(err)
	}
	// A title tool without an agent type has no CLI path.
	if _, err = store.SetTitleTool(TitleChoice{Tool: "apple"}, TitleChoice{Tool: "claude", Model: "haiku"}); err != nil {
		t.Fatal(err)
	}
}

// Each tool has the delivery of the first message of a session. A built-in tool can
// take the message in its startup command or after a wait.
func TestToolFirstMessage(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range settings.Tools {
		if tool.FirstMessage != plugin.FirstArgument {
			t.Fatalf("the default of the built-in tool %s: %q", tool.Name, tool.FirstMessage)
		}
	}
	// A save without a value gives the default of the type.
	settings.Tools[0].FirstMessage, settings.Tools[1].FirstMessage = "manual", ""
	if settings, err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if got := []string{settings.Tools[0].FirstMessage, settings.Tools[1].FirstMessage}; !slices.Equal(got, []string{"manual", "argument"}) {
		t.Fatalf("the saved choices: %v", got)
	}
	if saved, err := store.Settings(); err != nil || saved.Tools[0].FirstMessage != "manual" {
		t.Fatalf("the choices after a read: %+v, %v", saved.Tools, err)
	}
	settings.Tools[0].FirstMessage = "later"
	if _, err = store.SaveSettings(settings); err == nil {
		t.Fatal("accepted an unknown choice")
	}
	// A session-only external plugin without firstMessage rejects argument.
	noFirstManifest, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"acme/nofirst","name":"NoFirst","program":"nofirst","terminal":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	added, _, err := store.AddPlugin(noFirstManifest, false, false)
	if err != nil {
		t.Fatal(err)
	}
	nfIdx := slices.IndexFunc(added.Tools, func(tool Tool) bool { return tool.Type == "acme/nofirst" })
	if nfIdx < 0 || added.Tools[nfIdx].FirstMessage != plugin.FirstManual {
		t.Fatalf("unexpected external tool without firstMessage: %+v", added.Tools)
	}
	added.Tools[nfIdx].FirstMessage = plugin.FirstArgument
	if _, err = store.SaveSettings(added); err == nil {
		t.Fatal("accepted argument firstMessage on plugin without firstMessage")
	}
}

// A manifest with terminal.env and terminal.startup keeps these fields through a save
// and a reopen. Its launch input and its model have no binding in the terminal, because
// a step types them.
func TestStartupStepsStayInTheSavedManifest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"acme/steps","name":"Steps","program":"steps",
"models":{"source":"static","items":[{"id":"fast","name":"Fast"}]},
"inputs":[{"id":"ticket","label":"Ticket"}],
"terminal":{"env":{"STEPS_MODE":"on"},"startup":[
{"expect":"Ticket ID:","send":"{input.ticket}","confirm":"Tracking ticket: {input.ticket}"},
{"expect":"> ","send":"/model {model}","confirm":"Model selected: {model}"},
{"expect":"> ","send":"{message}"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, added, err := store.AddPlugin(m, false, false); err != nil || !added {
		t.Fatal("cannot add the plugin", added, err)
	}
	store.Close()
	if store, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || len(settings.Plugins) != 1 || !reflect.DeepEqual(settings.Plugins[0], m) {
		t.Fatal("the saved manifest changed", settings.Plugins, err)
	}
	got := sqlRows(t, store.db, "SELECT json_extract(manifest, '$.terminal.env.STEPS_MODE'), json_extract(manifest, '$.terminal.startup[2].send'), json_type(manifest, '$.terminal.model'), json_type(manifest, '$.terminal.inputs') FROM external_plugins WHERE position=0")
	if !reflect.DeepEqual(got, [][]any{{"on", "{message}", nil, nil}}) {
		t.Fatal("the stored manifest lost a field", got)
	}
	// The plugin tool gives the first message to the CLI, because a step types it.
	if i := slices.IndexFunc(settings.Tools, func(tool Tool) bool { return tool.Type == "acme/steps" }); i < 0 || settings.Tools[i].FirstMessage != plugin.FirstArgument {
		t.Fatal("the tool of the plugin does not take the first message", settings.Tools)
	}
}

// SaveLatestDraft saves only after the latest draft. A save of another view between the
// read of the base and this save stores nothing.
func TestSaveLatestDraft(t *testing.T) {
	store := testStore(t)
	session, err := store.CreateSession("Draft session", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.SaveLatestDraft(session.ID, 0, []byte(`{"text":"one"}`))
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.SaveDraft(session.ID, first, []byte(`{"text":"two"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SaveLatestDraft(session.ID, first, []byte(`{"text":"three"}`)); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("a save after an older draft: %v", err)
	}
	if latest, err := store.LatestDraft(session.ID); err != nil || latest.Seq != second {
		t.Fatalf("the rejected save stored a draft: %+v, %v", latest, err)
	}
	if third, err := store.SaveLatestDraft(session.ID, second, []byte(`{"text":"three"}`)); err != nil || third <= second {
		t.Fatalf("a save after the latest draft: %d, %v", third, err)
	}
}

func TestExternalPluginsAddUpdateRemoveAndSaveIsolation(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	manifest, err := plugin.ParseManifest([]byte(`{
		"apiVersion": 3,
		"id": "acme/demo",
		"name": "Acme Demo",
		"program": "acme-demo",
		"models": {"source": "command", "command": "echo models"},
		"terminal": {"permissions": {"read-only": {"args": ["--sandbox", "read-only"]}, "auto": {"args": ["--auto"]}}, "message": {"style": "positional-after-dash"}, "model": {"args": ["--model", "{model}"]}},
		"permissions": [{"id": "read-only", "label": "Read Only"}, {"id": "auto", "label": "Auto"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}

	// New external plugin starts off by default.
	settings, added, err := store.AddPlugin(manifest, false, false)
	if err != nil || !added || len(settings.Plugins) != 1 {
		t.Fatalf("AddPlugin: added=%v err=%v plugins=%d", added, err, len(settings.Plugins))
	}
	var extTool Tool
	for _, tool := range settings.Tools {
		if tool.Type == "acme/demo" {
			extTool = tool
		}
	}
	if extTool.ID != "plugin-acme/demo" || extTool.Origin != plugin.OriginExternal || extTool.Enabled || extTool.FirstMessage != plugin.FirstArgument {
		t.Fatalf("unexpected external tool row: %+v", extTool)
	}
	// The reply of the install goes to the client, which reads the profiles as a list.
	if data, err := json.Marshal(extTool); err != nil || !strings.Contains(string(data), `"profiles":[]`) {
		t.Fatalf("the new external tool has no empty profile list: %s %v", data, err)
	}

	// Enable the plugin, add a profile, and verify SaveSettings preserves settings.Plugins
	// even when the caller passes nil/empty Plugins.
	for i := range settings.Tools {
		if settings.Tools[i].ID == extTool.ID {
			settings.Tools[i].Enabled = true
			settings.Tools[i].Path = "/opt/acme/demo"
			settings.Tools[i].Profiles = []Profile{{ID: "p1", Name: "Careful", Model: "m1", Permission: "read-only"}, {ID: "p2", Name: "Plain", Model: "m1"}}
			settings.Tools[i].DefaultProfile = "p1"
		}
	}
	settings.Appearance = "dark"
	settings.Plugins = nil
	saved, err := store.SaveSettings(settings)
	if err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if len(saved.Plugins) != 1 || saved.Plugins[0].Models == nil || saved.Plugins[0].Models.Command != "echo models" {
		t.Fatalf("SaveSettings dropped or altered settings.Plugins: %+v", saved.Plugins)
	}
	if saved.PluginPath("acme/demo") != "/opt/acme/demo" {
		t.Fatalf("lost external plugin path: %q", saved.PluginPath("acme/demo"))
	}

	// Updating manifest to remove "read-only" must fail unless resetInvalidDefaults is true.
	updatedManifest := manifest
	terminal := *manifest.Terminal
	terminal.Permissions = map[string]plugin.Binding{"auto": {Args: []string{"--auto"}}}
	updatedManifest.Permissions = []plugin.Permission{{ID: "auto", Label: "Auto"}}
	updatedManifest.Terminal = &terminal
	if _, _, err := store.AddPlugin(updatedManifest, false, false); err == nil || !strings.Contains(err.Error(), "reset-invalid-defaults") || !strings.Contains(err.Error(), `saved profiles "Careful" of`) {
		t.Fatalf("expected error on an invalidated profile, got %v", err)
	}
	updated, added, err := store.AddPlugin(updatedManifest, false, true)
	if err != nil || added {
		t.Fatalf("AddPlugin update with reset: added=%v err=%v", added, err)
	}
	for _, tool := range updated.Tools {
		// The reset clears the permission mode and keeps the profiles, their model, and the
		// default profile.
		want := []Profile{{ID: "p1", Name: "Careful", Model: "m1"}, {ID: "p2", Name: "Plain", Model: "m1"}}
		if tool.Type == "acme/demo" && (!reflect.DeepEqual(tool.Profiles, want) || tool.DefaultProfile != "p1" || tool.Path != "/opt/acme/demo" || !tool.Enabled) {
			t.Fatalf("unexpected tool after reset update: %+v", tool)
		}
	}

	// Built-in plugins cannot be removed. A title-only built-in has no tool to turn off,
	// and an unknown ID is not installed.
	for id, message := range map[plugin.ID]string{
		"codex": `built-in plugin "codex" cannot be removed; turn its tool off instead`,
		"apple": `built-in plugin "apple" cannot be removed`,
		"foo":   `plugin "foo" is not installed`,
	} {
		if _, _, _, err := store.RemovePlugin(id); err == nil || err.Error() != message {
			t.Fatalf("RemovePlugin(%q): %v, want %q", id, err, message)
		}
	}

	// Removing external plugin cleans both Plugins and Tools and falls back DefaultTool.
	updated.DefaultTool = extTool.ID
	if _, err := store.SaveSettings(updated); err != nil {
		t.Fatal(err)
	}
	afterRemove, name, titleReset, err := store.RemovePlugin("acme/demo")
	if err != nil || name != "Acme Demo" || titleReset || len(afterRemove.Plugins) != 0 || afterRemove.DefaultTool != "" {
		t.Fatalf("RemovePlugin: name=%q titleReset=%v err=%v settings=%+v", name, titleReset, err, afterRemove)
	}
	for _, tool := range afterRemove.Tools {
		if tool.Type == "acme/demo" {
			t.Fatalf("external tool row survived RemovePlugin: %+v", tool)
		}
	}
}

func TestExternalTitleOnlyAndSessionTitlePlugins(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Title-only external plugin gets no row in settings.Tools and rejects --enable.
	titleOnly, err := plugin.ParseManifest([]byte(`{
		"apiVersion": 3,
		"id": "acme/titler",
		"name": "Fast Titler",
		"program": "/usr/local/bin/fast-titler",
		"title": {"args": ["--short"]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AddPlugin(titleOnly, true, false); err == nil {
		t.Fatal("accepted --enable on title-only plugin")
	}
	settings, added, err := store.AddPlugin(titleOnly, false, false)
	if err != nil || !added {
		t.Fatalf("AddPlugin title-only: added=%v err=%v", added, err)
	}
	if slices.ContainsFunc(settings.Tools, func(tool Tool) bool { return tool.Type == "acme/titler" }) {
		t.Fatalf("title-only plugin created a row in settings.Tools: %+v", settings.Tools)
	}
	// Select it as the active title tool; TestedCommand mismatch must be rejected.
	if _, err := store.SetTitleTool(TitleChoice{Tool: "acme/titler", TestedCommand: "/wrong"}, settings.Choice()); !errors.Is(err, ErrTitleChanged) {
		t.Fatalf("expected ErrTitleChanged on mismatched TestedCommand, got %v", err)
	}
	settings, err = store.SetTitleTool(TitleChoice{Tool: "acme/titler", TestedCommand: "/usr/local/bin/fast-titler --short"}, settings.Choice())
	if err != nil || settings.TitleTool != "acme/titler" {
		t.Fatalf("SetTitleTool external title-only: %+v err=%v", settings.TitleTool, err)
	}
	// Updating to remove title capability while active requires --reset-invalid-defaults.
	sessionOnly, err := plugin.ParseManifest([]byte(`{
		"apiVersion": 3,
		"id": "acme/titler",
		"name": "Fast Titler",
		"program": "/usr/local/bin/fast-titler",
		"terminal": {}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AddPlugin(sessionOnly, false, false); err == nil {
		t.Fatal("removed active title support without resetInvalidDefaults")
	}
	// Removing the active external title plugin resets automatic titles to none.
	afterRemove, name, titleReset, err := store.RemovePlugin("acme/titler")
	if err != nil || name != "Fast Titler" || !titleReset || afterRemove.TitleTool != "none" {
		t.Fatalf("RemovePlugin active title tool: name=%q titleReset=%v titleTool=%q err=%v", name, titleReset, afterRemove.TitleTool, err)
	}
}

func TestPreparationStaysEditableWhenItsPluginIsRemoved(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	proj, err := store.CreateProject("App", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.ParseManifest([]byte(`{
		"apiVersion": 3,
		"id": "acme/guard",
		"name": "Guard",
		"program": "guard",
		"terminal": {"permissions": {"read-only": {"args": ["--sandbox", "read-only"]}}},
		"permissions": [{"id": "read-only", "label": "Read Only"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AddPlugin(manifest, true, false); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreatePreparation("Check", proj.Workspace, proj.ID, Preparation{
		ToolID: "plugin-acme/guard", ToolName: "Guard", ToolType: "acme/guard", Command: "guard", Permission: "read-only", Base: "HEAD",
	})
	if err != nil || draft.Preparation == nil || draft.Preparation.Permission != "read-only" {
		t.Fatalf("unexpected preparation: %+v err=%v", draft.Preparation, err)
	}
	// A new choice is checked against the manifest.
	invalid := *draft.Preparation
	invalid.Permission = "full-access"
	if _, err := store.SavePreparation(draft.ID, "Check", invalid); err == nil || !strings.Contains(err.Error(), "no permission mode") {
		t.Fatalf("saved a permission mode that the plugin does not have: %v", err)
	}

	// After a removal of the plugin, a save that keeps the choice passes, so the user can
	// edit the other fields. A new choice of the missing plugin fails.
	if _, _, _, err := store.RemovePlugin("acme/guard"); err != nil {
		t.Fatal(err)
	}
	edited, err := store.SavePreparation(draft.ID, "Renamed while missing", *draft.Preparation)
	if err != nil || edited.Title != "Renamed while missing" || edited.Preparation.Permission != "read-only" {
		t.Fatalf("draft not editable after plugin removal: %+v err=%v", edited, err)
	}
	changed := *edited.Preparation
	changed.Permission = ""
	if _, err := store.SavePreparation(draft.ID, "Renamed while missing", changed); err == nil || !strings.Contains(err.Error(), "is not installed; choose another tool") {
		t.Fatalf("saved a new choice of a missing plugin: %v", err)
	}
}

// A draft saves the values of the launch inputs of its plugin. A draft can save without
// a value. An input of another plugin, a value that is not safe in the command, and an
// input of Shell fail.
func TestPreparationInputs(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	proj, err := store.CreateProject("App", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manifest := func(inputs string) plugin.Manifest {
		m, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"acme/ticket","name":"Ticket","program":"ticket",` + inputs + `}`))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if _, _, err := store.AddPlugin(manifest(`"inputs":[{"id":"issue","label":"Issue"}],"terminal":{"inputs":{"issue":{"args":["--issue","{value}"]}}}`), true, false); err != nil {
		t.Fatal(err)
	}
	draft, err := store.CreatePreparation("Fix", proj.Workspace, proj.ID, Preparation{
		ToolID: "plugin-acme/ticket", ToolName: "Ticket", ToolType: "acme/ticket", Command: "ticket", Base: "HEAD",
	})
	if err != nil || draft.Preparation == nil || draft.Preparation.Inputs != nil {
		t.Fatalf("a new draft has inputs: %+v err=%v", draft.Preparation, err)
	}
	p := *draft.Preparation
	p.Inputs = map[plugin.InputID]string{"issue": "XYZABCD-123"}
	saved, err := store.SavePreparation(draft.ID, "Fix", p)
	if err != nil || !reflect.DeepEqual(saved.Preparation.Inputs, p.Inputs) {
		t.Fatalf("draft lost its input: %+v err=%v", saved.Preparation, err)
	}
	if got := sqlRows(t, store.db, "SELECT json_extract(data, '$.inputs.issue') FROM preparations WHERE session_id='"+string(draft.ID)+"'"); got[0][0] != "XYZABCD-123" {
		t.Fatal("the stored draft lost its input", got)
	}
	for name, c := range map[string]struct {
		inputs map[plugin.InputID]string
		want   string
	}{
		"unknown": {map[plugin.InputID]string{"other": "x"}, `Ticket has no input "other"`},
		"space":   {map[plugin.InputID]string{"issue": "XYZ 1"}, "Issue has at most 200"},
		"shell":   {map[plugin.InputID]string{"issue": "$(id)"}, "Issue has at most 200"},
	} {
		next := *saved.Preparation
		next.Inputs = c.inputs
		if _, err := store.SavePreparation(draft.ID, "Fix", next); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want one with %q", name, err, c.want)
		}
	}
	shell := *saved.Preparation
	shell.ToolID, shell.ToolName, shell.ToolType, shell.Command = "", "Shell", "", ""
	if _, err := store.SavePreparation(draft.ID, "Fix", shell); !errors.Is(err, ErrToolOptions) {
		t.Fatalf("saved an input for Shell: %v", err)
	}

	// After an update removes the input, a save that keeps the value passes, so the user
	// can edit the other fields. A new value fails. Start checks the inputs again.
	if _, _, err := store.AddPlugin(manifest(`"terminal":{}`), false, false); err != nil {
		t.Fatal(err)
	}
	kept, err := store.SavePreparation(draft.ID, "Renamed", *saved.Preparation)
	if err != nil || kept.Title != "Renamed" {
		t.Fatalf("draft not editable after the update: %+v err=%v", kept, err)
	}
	changed := *kept.Preparation
	changed.Inputs = map[plugin.InputID]string{"issue": "XYZABCD-124"}
	if _, err := store.SavePreparation(draft.ID, "Renamed", changed); err == nil || !strings.Contains(err.Error(), `has no input "issue"`) {
		t.Fatalf("saved a value of a removed input: %v", err)
	}
	cleared := *kept.Preparation
	cleared.Inputs = nil
	if _, err := store.SavePreparation(draft.ID, "Renamed", cleared); err != nil {
		t.Fatal(err)
	}
	if got := sqlRows(t, store.db, "SELECT json_type(data, '$.inputs') FROM preparations WHERE session_id='"+string(draft.ID)+"'"); got[0][0] != nil {
		t.Fatal("a draft without inputs stores the key", got)
	}

	// After a removal of the plugin, a save that keeps the value passes, so the user can
	// rename the draft. A reinstall then shows the value again.
	if _, _, err := store.AddPlugin(manifest(`"inputs":[{"id":"issue","label":"Issue"}],"terminal":{"inputs":{"issue":{"args":["--issue","{value}"]}}}`), false, false); err != nil {
		t.Fatal(err)
	}
	valued := *kept.Preparation
	valued.Revision = kept.Preparation.Revision + 1
	valued.Inputs = map[plugin.InputID]string{"issue": "QA-177"}
	withValue, err := store.SavePreparation(draft.ID, "Renamed", valued)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.RemovePlugin("acme/ticket"); err != nil {
		t.Fatal(err)
	}
	renamed, err := store.SavePreparation(draft.ID, "Renamed while missing", *withValue.Preparation)
	if err != nil || renamed.Title != "Renamed while missing" || renamed.Preparation.Inputs["issue"] != "QA-177" {
		t.Fatalf("a rename lost the value while the plugin is missing: %+v, %v", renamed.Preparation, err)
	}
}

func TestRunInputs(t *testing.T) {
	if got := RunInputs([]byte(`{"toolId":"plugin-acme/ticket","inputs":{"issue":"XYZABCD-123"}}`)); !reflect.DeepEqual(got, map[plugin.InputID]string{"issue": "XYZABCD-123"}) {
		t.Fatal("wrong inputs", got)
	}
	for _, start := range []string{"", `{"toolId":""}`, `not json`} {
		if got := RunInputs([]byte(start)); got != nil {
			t.Fatalf("RunInputs(%q) = %v", start, got)
		}
	}
}

func TestPluginUpdateReportsEachSettingThatItMakesInvalid(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	parse := func(body string) plugin.Manifest {
		t.Helper()
		m, err := plugin.ParseManifest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	full := parse(`{
		"apiVersion": 3,
		"id": "acme/agent",
		"name": "Acme Agent",
		"program": "acme",
		"title": {"defaultModel": "fast", "model": {"args": ["--model", "{model}"]}},
		"models": {"source": "static", "items": [{"id": "fast", "name": "Fast"}]},
		"terminal": {"permissions": {"ask": {"args": ["--ask"]}}, "model": {"args": ["--model", "{model}"]}},
		"permissions": [{"id": "ask", "label": "Ask"}]
	}`)
	settings, _, err := store.AddPlugin(full, true, false)
	if err != nil {
		t.Fatal(err)
	}
	// The tool of the plugin is on, it is the default tool, and the plugin is the title tool.
	settings.DefaultTool = "plugin-acme/agent"
	for i := range settings.Tools {
		if settings.Tools[i].ID == "plugin-acme/agent" {
			settings.Tools[i].Profiles = []Profile{{ID: "ask", Name: "Ask", Permission: "ask"}}
		}
	}
	if settings, err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if settings, err = store.SetTitleTool(TitleChoice{Tool: "acme/agent", Model: "fast"}, settings.Choice()); err != nil {
		t.Fatal(err)
	}

	// An update without the permission mode and without models names both settings.
	changed := parse(`{
		"apiVersion": 3,
		"id": "acme/agent",
		"name": "Acme Agent",
		"program": "acme",
		"title": {},
		"terminal": {}
	}`)
	_, err = store.CheckPlugin(changed)
	var invalid *InvalidDefaultsError
	if !errors.As(err, &invalid) || !strings.Contains(invalid.Reason, `saved profiles "Ask" of "Acme Agent"`) || !strings.Contains(invalid.Reason, "title model or effort") ||
		invalid.Reset != "clear their invalid choices and reset them" {
		t.Fatalf("check of the update: %v", err)
	}

	// An update without session support needs the reset, because the tool is on and it is
	// the default tool. The reset removes the tool and gives Shell the default.
	titleOnly := parse(`{"apiVersion":3,"id":"acme/agent","name":"Acme Agent","program":"acme","title":{}}`)
	if _, _, err := store.AddPlugin(titleOnly, false, false); !errors.As(err, &invalid) || !strings.Contains(invalid.Reason, "which is on, is the default tool") {
		t.Fatalf("removed the tool that is on: %v", err)
	}
	settings, _, err = store.AddPlugin(titleOnly, false, true)
	if err != nil || slices.ContainsFunc(settings.Tools, func(tool Tool) bool { return tool.ID == "plugin-acme/agent" }) || settings.DefaultTool == "plugin-acme/agent" {
		t.Fatalf("reset: %+v %v", settings, err)
	}
	// A tool that is off and has no saved settings goes without the reset.
	if _, _, err = store.AddPlugin(full, false, false); err != nil {
		t.Fatal(err)
	}
	if settings, _, err = store.AddPlugin(titleOnly, false, false); err != nil || slices.ContainsFunc(settings.Tools, func(tool Tool) bool { return tool.ID == "plugin-acme/agent" }) {
		t.Fatalf("removal of an unused tool: %v", err)
	}
}

// A plugin update or install never saves a plugin tool that breaks later saves, and it
// offers no reset that cannot work.
func TestPluginToolsStayValid(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	parse := func(body string) plugin.Manifest {
		t.Helper()
		m, err := plugin.ParseManifest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	long := strings.Repeat("n", 195)
	if _, _, err = store.AddPlugin(parse(`{"apiVersion":3,"id":"acme/first","name":"`+long+`","program":"first","terminal":{}}`), false, false); err != nil {
		t.Fatal(err)
	}
	// A name collision shortens the name, so that it stays within 200 characters.
	settings, _, err := store.AddPlugin(parse(`{"apiVersion":3,"id":"acme/long","name":"`+long+`","program":"acme","terminal":{}}`), false, false)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(settings.Tools, func(tool Tool) bool { return tool.ID == "plugin-acme/long" })
	if name := settings.Tools[index].Name; utf8.RuneCountInString(name) != 200 || !strings.HasSuffix(name, " (plugin)") {
		t.Fatalf("name %q", name)
	}
	if settings, err = store.SaveSettings(settings); err != nil {
		t.Fatalf("a save after the install: %v", err)
	}
	// An update whose startup command passes 1,000 bytes with the saved CLI path fails.
	settings.Tools[index].Path = "/" + strings.Repeat("p", 399)
	if settings, err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	presets, _ := json.Marshal([]string{strings.Repeat("a", 650)})
	wide := parse(`{"apiVersion":3,"id":"acme/long","name":"Long","program":"acme","terminal":{"args":` + string(presets) + `}}`)
	if _, err = store.CheckPlugin(wide); err == nil || !strings.Contains(err.Error(), "with its CLI path") {
		t.Fatalf("check of a long startup command: %v", err)
	}
	if _, _, err = store.AddPlugin(wide, false, true); err == nil {
		t.Fatal("saved a startup command over 1,000 bytes")
	}

	// The removal of session from the only tool that is on fails at once, also in the
	// check, because a reset cannot remove that tool.
	only := parse(`{"apiVersion":3,"id":"acme/only","name":"Acme Only","program":"only","terminal":{}}`)
	if settings, _, err = store.AddPlugin(only, true, false); err != nil {
		t.Fatal(err)
	}
	settings.ShellOff, settings.DefaultTool = true, "plugin-acme/only"
	for i := range settings.Tools {
		settings.Tools[i].Enabled = settings.Tools[i].ID == "plugin-acme/only"
	}
	if _, err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	titleOnly := parse(`{"apiVersion":3,"id":"acme/only","name":"Acme Only","program":"only","title":{}}`)
	var invalid *InvalidDefaultsError
	if _, err = store.CheckPlugin(titleOnly); err == nil || errors.As(err, &invalid) || !strings.Contains(err.Error(), "is the only tool that is on") {
		t.Fatalf("check: %v", err)
	}
}

// An update that makes the title command of the title tool too long with its saved model
// needs the reset, and the reset gives a command that fits. When the defaults of title do
// not fit either, no reset helps, so the update fails at once.
func TestPluginUpdateChecksTheTitleCommandOfTheTitleTool(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	long := strings.Repeat("m", 100)
	titler := func(prefix int) plugin.Manifest {
		t.Helper()
		m, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"acme/titler","name":"Titler","program":"titler",
			"title":{"args":["` + strings.Repeat("p", prefix) + `"],"defaultModel":"fast","model":{"args":["--model","{model}"]}},
			"models":{"source":"static","items":[{"id":"fast","name":"Fast"},{"id":"` + long + `","name":"Long"}]}}`))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	settings, _, err := store.AddPlugin(titler(100), false, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetTitleTool(TitleChoice{Tool: "acme/titler", Model: long}, settings.Choice()); err != nil {
		t.Fatal(err)
	}
	// The command with the default model fits, and the command with the saved model does not.
	wide := titler(900)
	var invalid *InvalidDefaultsError
	if _, err = store.CheckPlugin(wide); !errors.As(err, &invalid) || invalid.Reset != "reset them" {
		t.Fatalf("check: %v", err)
	}
	if settings, _, err = store.AddPlugin(wide, false, true); err != nil || settings.TitleModel != "fast" {
		t.Fatalf("reset: %+v %v", settings.Choice(), err)
	}
	if command := plugin.TitleCommand(wide, "", settings.TitleModel, settings.TitleEffort); plugin.ValidateCommand(command) != nil {
		t.Fatalf("the reset gave a command of %d bytes", len(command))
	}

	// A plugin with sessions uses the CLI path of its tool for titles too. With that path,
	// even the default model does not fit, so no reset helps.
	both := func(prefix int) plugin.Manifest {
		t.Helper()
		m, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"acme/both","name":"Both","program":"both","terminal":{"model":{"args":["--model","{model}"]}},
			"title":{"args":["` + strings.Repeat("p", prefix) + `"],"defaultModel":"fast","model":{"args":["--model","{model}"]}},
			"models":{"source":"static","items":[{"id":"fast","name":"Fast"}]}}`))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if settings, _, err = store.AddPlugin(both(100), false, false); err != nil {
		t.Fatal(err)
	}
	path := "/" + strings.Repeat("b", 399)
	for i := range settings.Tools {
		if settings.Tools[i].Type == "acme/both" {
			settings.Tools[i].Path = path
		}
	}
	if settings, err = store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetTitleTool(TitleChoice{Tool: "acme/both", Model: "fast", Path: path}, settings.Choice()); err != nil {
		t.Fatal(err)
	}
	if _, err = store.CheckPlugin(both(700)); err == nil || errors.As(err, &invalid) || !strings.Contains(err.Error(), "with its CLI path") {
		t.Fatalf("check of a command that no reset fixes: %v", err)
	}
}

func TestExecutablePluginRemovalRequiresReset(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"work/tools","name":"Tools","version":"1.0.0","executable":"bbflow-work","tools":[
 {"id":"work/one","name":"One","program":"one","terminal":{}},
 {"id":"work/two","name":"Two","program":"two","terminal":{}},
 {"id":"work/three","name":"Three","program":"three","title":{}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	before, _, err := store.AddPlugin(m, true, false)
	if err != nil {
		t.Fatal(err)
	}
	m.Tools = m.Tools[:1]
	m.Version = "1.1.0"
	_, _, err = store.AddPlugin(m, false, false)
	var invalid *InvalidDefaultsError
	if !errors.As(err, &invalid) || !strings.Contains(invalid.Reason, "Two") || !strings.Contains(invalid.Reason, "Three") {
		t.Fatal(err)
	}
	after, err := store.Settings()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("failed update changed settings", err)
	}
	updated, _, err := store.AddPlugin(m, false, true)
	if err != nil || len(updated.Tools) != len(before.Tools)-1 || len(updated.Plugins[0].Tools) != 1 {
		t.Fatal(updated, err)
	}
}

func TestPluginFirstMessageReset(t *testing.T) {
	for name, terminal := range map[string]string{
		"argument": `{"message":{"style":"positional-after-dash"}}`,
		"step":     `{"startup":[{"expect":"Type here","send":"{message}"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			m, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"work/one","name":"One","program":"one","terminal":` + terminal + `}`))
			if err != nil {
				t.Fatal(err)
			}
			saved, _, err := store.AddPlugin(m, false, false)
			if err != nil {
				t.Fatal(err)
			}
			m.Terminal = &plugin.TerminalSpec{}
			var invalid *InvalidDefaultsError
			if _, err = store.CheckPlugin(m); !errors.As(err, &invalid) || !strings.Contains(invalid.Reason, "first message") {
				t.Fatal(err)
			}
			if _, _, err = store.AddPlugin(m, false, false); !errors.As(err, &invalid) {
				t.Fatal(err)
			}
			if got, err := store.Settings(); err != nil || !reflect.DeepEqual(saved, got) {
				t.Fatal(got, err)
			}
			reset, _, err := store.AddPlugin(m, false, true)
			if err != nil || reset.Tools[len(reset.Tools)-1].FirstMessage != plugin.FirstManual {
				t.Fatal(reset, err)
			}
			if _, _, err = store.AddPlugin(m, false, false); err != nil {
				t.Fatal(err)
			}
		})
	}
}
