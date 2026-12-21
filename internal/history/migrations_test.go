package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"bbflow/internal/plugin"
	"bbflow/internal/plugin/builtin"
)

func rawDatabase(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func execSQL(t *testing.T, db *sql.DB, statement string) {
	t.Helper()
	if _, err := db.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

func oldDatabase(t *testing.T, version int) (string, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "history.sqlite")
	db := rawDatabase(t, path)
	// From format 38, the fixtures include records for the split events table.
	if version >= 38 {
		data, err := os.ReadFile(fmt.Sprintf("testdata/format-%d.sql", version))
		if err != nil {
			t.Fatal(err)
		}
		execSQL(t, db, string(data))
		return path, db
	}
	for _, file := range []string{fmt.Sprintf("format-%d.sql", version), "records.sql"} {
		data, err := os.ReadFile(filepath.Join("testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		execSQL(t, db, string(data))
	}
	if version >= 4 {
		execSQL(t, db, "UPDATE sessions SET project_id='project' WHERE id='saved'")
	}
	if version >= 5 {
		execSQL(t, db, `INSERT INTO preparations VALUES('saved',7,'launched','{"toolId":"removed-tool","toolName":"Old tool","command":"old-tool --interactive","base":"main","worktree":true}');
INSERT INTO worktrees VALUES('saved','/missing/worktree','/missing/repo','main','abcdef','saved-branch','ready');`)
	}
	if version >= 6 {
		execSQL(t, db, "UPDATE sessions SET archived=1 WHERE id='saved'")
	}
	if version >= 17 {
		// From format 17, a preparation has a tool type, a model, and an effort.
		execSQL(t, db, "UPDATE preparations SET data=json_set(data,'$.toolType','custom','$.model','','$.effort','')")
	}
	if version >= 22 {
		// From format 22, a preparation has a permission mode.
		execSQL(t, db, "UPDATE preparations SET data=json_set(data,'$.permission','')")
	}
	if version >= 24 && version < 28 {
		// From format 24 to format 27, a preparation has Code Mode.
		execSQL(t, db, "UPDATE preparations SET data=json_set(data,'$.codeMode',json('false'))")
	}
	return path, db
}

func sqlRows(t *testing.T, db *sql.DB, query string) [][]any {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var result [][]any
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err = rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		result = append(result, values)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

// Keep the original column list so added columns do not hide changed old values.
func snapshotDatabase(t *testing.T, db *sql.DB) map[string][][]any {
	t.Helper()
	result := map[string][][]any{}
	for _, query := range []string{"PRAGMA user_version", "SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY name"} {
		result[query] = sqlRows(t, db, query)
	}
	for _, table := range sqlRows(t, db, "SELECT name,sql FROM sqlite_schema WHERE type='table' ORDER BY name") {
		name := table[0].(string)
		var columns []string
		for _, column := range sqlRows(t, db, "PRAGMA table_info("+name+")") {
			columns = append(columns, column[1].(string))
		}
		order := "rowid"
		if strings.Contains(table[1].(string), "WITHOUT ROWID") {
			order = "1,2" // The row log has no rowid. Its first two columns are its key.
		}
		query := "SELECT " + strings.Join(columns, ",") + " FROM " + name + " ORDER BY " + order
		result[query] = sqlRows(t, db, query)
	}
	return result
}

func assertSnapshot(t *testing.T, db *sql.DB, snapshot map[string][][]any, includeSchema bool) {
	t.Helper()
	for query, want := range snapshot {
		if !includeSchema && (query == "PRAGMA user_version" || strings.Contains(query, "FROM sqlite_schema")) {
			continue
		}
		var got [][]any
		switch {
		case !includeSchema && query == "SELECT id,revision,data FROM settings ORDER BY rowid":
			settings, err := (&Store{db: db}).Settings()
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(settings)
			if err != nil {
				t.Fatal(err)
			}
			got = [][]any{{int64(1), settings.Revision, string(data)}}
		case !includeSchema && strings.Contains(query, " FROM events ORDER BY rowid"):
			got = sqlRows(t, db, strings.Replace(query, "ORDER BY rowid", "ORDER BY seq", 1))
		case !includeSchema && strings.Contains(query, " FROM sqlite_sequence ") && len(want) > 0 && want[0][0] == "events":
			got = sqlRows(t, db, "SELECT CASE name WHEN 'event_log' THEN 'events' ELSE name END,seq FROM sqlite_sequence ORDER BY rowid")
		default:
			got = sqlRows(t, db, query)
		}
		if !includeSchema && query == "SELECT id,revision,data FROM settings ORDER BY rowid" {
			var saved map[string]any
			if err := json.Unmarshal([]byte(got[0][2].(string)), &saved); err != nil {
				t.Fatal(err)
			}
			var original map[string]any
			if err := json.Unmarshal([]byte(want[0][2].(string)), &original); err != nil {
				t.Fatal(err)
			}
			delete(saved, "revision")
			delete(original, "revision")
			if _, exists := original["appearance"]; !exists {
				original["appearance"] = "system"
			}
			if _, exists := original["titleTool"]; !exists {
				original["titleTool"] = "none"
			}
			if _, exists := original["updateCheck"]; !exists {
				original["updateCheck"] = true
			}
			if _, exists := original["port"]; !exists {
				original["port"] = float64(0)
			}
			if _, exists := original["remoteHost"]; !exists {
				original["remoteHost"], original["remoteLogin"] = "", ""
			}
			if _, exists := original["remoteOn"]; !exists {
				original["remoteOn"] = original["remoteHost"] != "" && original["remoteLogin"] != ""
			}
			for _, tool := range original["tools"].([]any) {
				delete(tool.(map[string]any), "continueCommand")
			}
			if _, exists := original["titleModel"]; !exists {
				original["titleModel"], original["titleEffort"] = map[any]string{"claude": "haiku", "codex": "gpt-6-luna", "code-puppy": "codex-gpt-6-luna"}[original["titleTool"]], ""
				if original["titleTool"] == "codex" {
					original["titleEffort"] = "low"
				}
			}
			if _, exists := original["prompts"]; !exists {
				original["prompts"] = []any{}
			}
			if _, exists := original["checkTools"]; !exists {
				original["tools"], original["checkTools"], original["shellOff"] = upgradedTools(original["tools"].([]any)), true, false
			}
			// Migration 22 gives each tool the empty permission mode, the CLI default. A tool
			// of format 32 or later has profiles in place of a permission mode.
			for _, item := range original["tools"].([]any) {
				tool := item.(map[string]any)
				_, permission := tool["permission"]
				if _, profiles := tool["profiles"]; !permission && !profiles {
					tool["permission"] = ""
				}
			}
			// Migration 23 adds an empty list of prompt groups, and puts each prompt at the
			// top level.
			if _, exists := original["promptGroups"]; !exists {
				original["promptGroups"] = []any{}
				for _, prompt := range original["prompts"].([]any) {
					prompt.(map[string]any)["group"] = ""
				}
			}
			// Migration 27 removes the built-in Code Puppy tool, resets a Code Puppy title
			// tool to none, and normalizes the names of the remaining built-in tools.
			kept := make([]any, 0, len(original["tools"].([]any)))
			customNames := map[string]bool{}
			for _, item := range original["tools"].([]any) {
				tool := item.(map[string]any)
				builtin, _ := tool["builtin"].(bool)
				if builtin && tool["type"] == "code-puppy" {
					continue
				}
				kept = append(kept, tool)
				if !builtin {
					customNames[tool["name"].(string)] = true
				}
			}
			canonical := map[string]string{"codex": "Codex", "claude": "Claude Code", "agy": "Antigravity"}
			for _, item := range kept {
				tool := item.(map[string]any)
				builtin, _ := tool["builtin"].(bool)
				name := canonical[tool["type"].(string)]
				if !builtin || name == "" {
					continue
				}
				switch {
				case !customNames[name]:
					tool["name"] = name
				case !customNames[name+" (built-in)"]:
					tool["name"] = name + " (built-in)"
				}
			}
			original["tools"] = kept
			// Migration 28 removes Code Mode from each tool, and gives each tool the first
			// message choice of its type.
			reg, err := builtin.Registry(nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range kept {
				tool := item.(map[string]any)
				delete(tool, "codeMode")
				if plug := reg.Get(plugin.ID(tool["type"].(string))); plug != nil {
					tool["firstMessage"], _ = plugin.ValidateFirstMessage(plug.Manifest(), "")
				} else {
					tool["firstMessage"] = plugin.FirstManual
				}
			}
			if original["titleTool"] == "code-puppy" {
				original["titleTool"], original["titleModel"], original["titleEffort"] = "none", "", ""
			}
			// Migration 30 adds settings.plugins and replaces builtin with origin.
			if _, exists := original["plugins"]; !exists {
				original["plugins"] = []any{}
			}
			for _, item := range kept {
				tool := item.(map[string]any)
				if b, ok := tool["builtin"].(bool); ok {
					if b {
						tool["origin"] = string(plugin.OriginBuiltin)
					} else {
						tool["origin"] = "custom"
					}
					delete(tool, "builtin")
				}
			}
			// Migration 32 replaces the default model, effort, and permission mode of each
			// tool with an empty list of profiles and no default profile.
			for _, item := range kept {
				tool := item.(map[string]any)
				if _, exists := tool["profiles"]; !exists {
					delete(tool, "model")
					delete(tool, "effort")
					delete(tool, "permission")
					tool["profiles"], tool["defaultProfile"] = []any{}, ""
				}
			}
			removeCustomTools(original)
			// Migration 35 adds the built-in Pi tool, off, after the last built-in tool. The
			// fixtures before format 35 have no tool with the ID builtin-pi.
			if !slices.ContainsFunc(original["tools"].([]any), func(tool any) bool { return tool.(map[string]any)["id"] == "builtin-pi" }) {
				original["tools"] = withPiTool(original["tools"].([]any))
			}
			if !reflect.DeepEqual(saved, original) {
				t.Fatal("migration changed existing settings", saved, original)
			}
			got[0][2] = want[0][2]
		}
		if !includeSchema && query == "SELECT session_id,revision,state,data FROM preparations ORDER BY rowid" && len(got) == len(want) {
			for i := range got {
				var saved, original map[string]any
				if err := json.Unmarshal([]byte(got[i][3].(string)), &saved); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(want[i][3].(string)), &original); err != nil {
					t.Fatal(err)
				}
				if _, exists := original["toolType"]; !exists {
					// The fixture preparations name no built-in tool, so their type is custom.
					original["toolType"], original["model"], original["effort"] = "custom", "", ""
					if id, _ := original["toolId"].(string); id == "" {
						original["toolType"] = ""
					}
				}
				if _, exists := original["permission"]; !exists {
					original["permission"] = ""
				}
				// Migration 28 removes Code Mode from each preparation.
				delete(original, "codeMode")
				if !reflect.DeepEqual(saved, original) {
					t.Fatal("migration changed an existing preparation", saved, original)
				}
				got[i][3] = want[i][3]
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("changed %s:\ngot  %#v\nwant %#v", query, got, want)
		}
	}
}

// removeCustomTools changes the settings original as migration 34 does. It removes each
// custom tool, the custom title tool, and titleCommand, and it moves a default tool that
// was removed.
func removeCustomTools(original map[string]any) {
	tools := []any{}
	ids := map[any]bool{}
	for _, item := range original["tools"].([]any) {
		if item.(map[string]any)["origin"] != "custom" {
			tools = append(tools, item)
			ids[item.(map[string]any)["id"]] = true
		}
	}
	original["tools"] = tools
	if original["defaultTool"] != "" && !ids[original["defaultTool"]] {
		original["defaultTool"] = ""
		if shellOff, _ := original["shellOff"].(bool); shellOff {
			original["shellOff"] = false
			for _, item := range tools {
				if enabled, _ := item.(map[string]any)["enabled"].(bool); enabled {
					original["defaultTool"], original["shellOff"] = item.(map[string]any)["id"], true
					break
				}
			}
		}
	}
	if original["titleTool"] == "custom" {
		original["titleTool"] = "none"
	}
	delete(original, "titleCommand")
}

// presetTools are the built-in tools of a new database, before FinishToolCheck.
func presetTools() []Tool {
	return firstMessages([]Tool{
		{ID: "builtin-codex", Name: "Codex", Command: "codex --no-alt-screen", Type: "codex", Origin: plugin.OriginBuiltin},
		{ID: "builtin-claude", Name: "Claude Code", Command: "claude", Type: "claude", Origin: plugin.OriginBuiltin},
		{ID: "builtin-agy", Name: "Antigravity", Command: "agy", Type: "agy", Origin: plugin.OriginBuiltin},
		piTool(),
	})
}

// piTool is the built-in Pi tool of migration 35, before FinishToolCheck.
func piTool() Tool {
	return Tool{ID: "builtin-pi", Name: "Pi", Command: "pi --tui-mode regular", Type: "pi", Origin: plugin.OriginBuiltin}
}

// withPiTool returns the tools with the Pi tool of migration 35 after the last built-in
// tool. Its name is the first of Pi, Pi (built-in), Pi (built-in 2), and so on, that no
// tool has without regard to case.
func withPiTool(tools []any) []any {
	names := map[string]bool{}
	at := 0
	for i, item := range tools {
		tool := item.(map[string]any)
		names[strings.ToLower(tool["name"].(string))] = true
		if tool["origin"] == string(plugin.OriginBuiltin) {
			at = i + 1
		}
	}
	name := "Pi"
	for n := 1; names[strings.ToLower(name)]; n++ {
		name = "Pi (built-in)"
		if n > 1 {
			name = fmt.Sprintf("Pi (built-in %d)", n)
		}
	}
	pi := map[string]any{
		"id": "builtin-pi", "name": name, "command": "pi --tui-mode regular", "type": "pi", "origin": string(plugin.OriginBuiltin),
		"profiles": []any{}, "defaultProfile": "", "enabled": false, "path": "", "firstMessage": string(plugin.FirstArgument),
	}
	return slices.Insert(slices.Clone(tools), at, any(pi))
}

// firstMessages gives each tool the first message choice of its type, as migration 28
// does, and the empty list of profiles of migration 32.
func firstMessages(tools []Tool) []Tool {
	reg, _ := builtin.Registry(nil)
	for i := range tools {
		tools[i].Profiles = []Profile{}
		if plug := reg.Get(plugin.ID(tools[i].Type)); plug != nil {
			tools[i].FirstMessage, _ = plugin.ValidateFirstMessage(plug.Manifest(), "")
		} else {
			tools[i].FirstMessage = plugin.FirstManual
		}
	}
	return tools
}

// upgradedTools is the tool list that migration 17 makes. The first tool whose command
// is the command of a built-in tool, with the CLI name or a path of the CLI, becomes that
// tool. Every saved tool stays on. A type without such a tool gets a built-in tool that is
// off. The built-in tools come first: the saved ones, then the new ones. The other saved
// tools follow.
func upgradedTools(tools []any) []any {
	result, others := []any{}, []any{}
	types, names := map[string]bool{}, map[string]bool{}
	args := map[string]string{"codex": "--no-alt-screen"}
	for _, tool := range tools {
		tool := tool.(map[string]any)
		command := strings.TrimLeft(tool["command"].(string), " ")
		kind := inferredType(command)
		word, rest, _ := strings.Cut(command, " ")
		rest = strings.TrimSpace(rest)
		tool["type"], tool["model"], tool["effort"], tool["path"] = kind, "", "", ""
		usable := word == kind || (len(word) <= 500 && (strings.HasPrefix(word, "/") || strings.HasPrefix(word, "~/")))
		builtin := kind != "custom" && rest == args[kind] && usable && !types[kind]
		tool["builtin"], tool["enabled"] = builtin, true
		names[tool["name"].(string)] = true
		if builtin {
			types[kind] = true
			if word != kind {
				tool["path"] = word
			}
			tool["command"] = strings.TrimSpace(word + " " + rest)
			result = append(result, tool)
		} else {
			tool["type"] = "custom"
			others = append(others, tool)
		}
	}
	for _, preset := range [][3]string{{"codex", "Codex", "codex --no-alt-screen"}, {"claude", "Claude Code", "claude"}, {"agy", "Antigravity", "agy"}, {"code-puppy", "Code Puppy", "code-puppy"}} {
		if types[preset[0]] {
			continue
		}
		name := preset[1]
		if names[name] {
			name += " (built-in)"
		}
		result = append(result, map[string]any{"id": "builtin-" + preset[0], "name": name, "command": preset[2], "type": preset[0],
			"model": "", "effort": "", "builtin": true, "enabled": false, "path": ""})
	}
	return append(result, others...)
}

// inferredType is the tool type that migration 17 gives a command. The test keeps its own
// rule, so that a change of models.Infer cannot hide a change of the migration.
func inferredType(command string) string {
	word, _, _ := strings.Cut(strings.TrimLeft(command, " "), " ")
	// A word that the shell interprets is no program name. The folder does not count.
	if word == "" || strings.Trim(word, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_./~+@-") != "" {
		return "custom"
	}
	word = word[strings.LastIndex(word, "/")+1:]
	switch word {
	case "codex", "claude", "agy", "code-puppy":
		return word
	}
	return "custom"
}

func TestMigrationsPreserveReleasedArchives(t *testing.T) {
	t.Parallel()
	for _, version := range []int{3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			path, db := oldDatabase(t, version)
			before := snapshotDatabase(t, db)
			db.Close()
			store, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			assertSnapshot(t, store.db, before, version == schemaVersion)
			if version == 45 {
				got := sqlRows(t, store.db, "SELECT message_seq FROM chat_turns WHERE run_id='finished'")
				if !reflect.DeepEqual(got, [][]any{{int64(45)}}) {
					t.Fatal("lost chat message reference", got)
				}
			}
			if got := sqlRows(t, store.db, "PRAGMA user_version"); got[0][0] != int64(schemaVersion) {
				t.Fatal("wrong version", got)
			}
			settings, err := store.Settings()
			appearance := "system"
			if version >= 8 {
				appearance = "dark"
			}
			// The fixtures from format 12 turned the release check off. Earlier upgrades turn
			// it on. Upgrades before format 14 select the automatic port. The fixtures from
			// format 14 saved a port and the Codex title tool, and the upgrade keeps them. The
			// format 17 fixture saved both values of remote access, so the upgrade turns the
			// switch of remote access on. No other upgrade turns remote access on.
			titleTool, port := "none", 0
			remoteHost, remoteLogin := "", ""
			if version >= 14 {
				titleTool, port = "codex", 50000
			}
			if version >= 17 {
				remoteHost, remoteLogin = "my-mac.example.ts.net", "user@example.com"
			}
			if err != nil || settings.Appearance != appearance || settings.TitleTool != titleTool || settings.UpdateCheck != (version < 12) || settings.Port != port || settings.RemoteHost != remoteHost || settings.RemoteLogin != remoteLogin || settings.RemoteOn != (version >= 17) || (version < 5 && !reflect.DeepEqual(settings, Settings{Appearance: "system", Base: "HEAD", Tools: presetTools(), Plugins: []plugin.Manifest{}, TitleTool: "none", CheckTools: true, UpdateCheck: true, Prompts: []Prompt{}, PromptGroups: []PromptGroup{}})) {
				t.Fatal("invalid migrated settings", settings, err)
			}
			session, err := store.Session("saved")
			if err != nil || session.Workspace != "/missing/workspace" || session.Run.Status != "exited" {
				t.Fatal("cannot read old session", session, err)
			}
			if session.Title != "Saved café" || session.AutoTitle != "" {
				t.Fatal("changed the title of an old session", session)
			}
			if version == 3 && session.ProjectID != "" {
				t.Fatal("assigned an invented project", session)
			}
			if version >= 4 && session.ProjectID != "project" {
				t.Fatal("lost project membership", session)
			}
			if session.Archived != (version >= 6) {
				t.Fatal("changed archive state", session)
			}
			if session.ParentID != "" {
				t.Fatal("assigned an invented parent", session)
			}
			if session.ForkSource != "" || session.ForkCutoff != 0 {
				t.Fatal("made an old session a fork", session)
			}
			if session.Pinned || sqlRows(t, store.db, "SELECT count(*) FROM sessions WHERE pinned_at IS NOT NULL")[0][0] != int64(0) {
				t.Fatal("pinned an old session", session)
			}
			if got := sqlRows(t, store.db, "SELECT count(*) FROM events WHERE quiet<>0"); got[0][0] != int64(0) {
				t.Fatal("marked an old event quiet", got)
			}
			if version == 5 && (session.Preparation.Command != "old-tool --interactive" || session.Worktree.Commit != "abcdef") {
				t.Fatal("lost launch metadata", session)
			}
			if version >= 5 && (session.Preparation.ToolType != "custom" || session.Preparation.Model != "" || session.Preparation.Effort != "" || session.Preparation.Permission != "") {
				t.Fatal("wrong tool type of an old preparation", session.Preparation)
			}
			if version == 16 {
				// The saved Codex and Antigravity tools become built-in tools and stay on.
				// Migration 27 removes the promoted built-in Code Puppy tool. The folder of
				// the Antigravity command becomes its CLI path. Tools with other options
				// stay tools of the user, which are custom, until migration 34 removes them.
				// The saved Claude Code tool has another option, so a new built-in tool that
				// is off gets another name. The built-in tools come first. Migration 35 adds
				// the Pi tool, off, after them.
				presets := presetTools()
				claude := presets[1]
				claude.Name = "Claude Code (built-in)"
				want := []Tool{
					{ID: "codex", Name: "Codex", Command: "codex --no-alt-screen", Type: "codex", Origin: plugin.OriginBuiltin, Enabled: true},
					{ID: "agy", Name: "Antigravity", Command: "/opt/tools/bin/agy", Type: "agy", Origin: plugin.OriginBuiltin, Enabled: true, Path: "/opt/tools/bin/agy"},
					claude,
					presets[3],
				}
				firstMessages(want)
				if !reflect.DeepEqual(settings.Tools, want) || settings.Revision != 9 || !settings.CheckTools {
					t.Fatal("wrong tool types after the upgrade", settings.Tools, settings.Revision)
				}
			}
			result, err := store.Query(context.Background(), "SELECT seq FROM events WHERE text LIKE '%café%'")
			if err != nil || len(result.Rows) != 1 || result.Rows[0][0] != int64(43) {
				t.Fatal("old evidence is not searchable", result, err)
			}
			// The deleted highest sequence must never be reused after migration.
			event, err := store.Append("saved", "finished", "output", []byte("new"), "new")
			if err != nil || event.Seq != 901 {
				t.Fatal("lost event sequence high-water mark", event, err)
			}
			after := snapshotDatabase(t, store.db)
			store.Close()
			reopened, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			assertSnapshot(t, reopened.db, after, true)
		})
	}
}

// A checkout with CRLF line endings gets the same repairs as a checkout with LF.
func TestScriptRepairsMatchCRLFScripts(t *testing.T) {
	for _, format := range []int{9, 17, 38} {
		data, err := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", format))
		if err != nil {
			t.Fatal(err)
		}
		lf := strings.ReplaceAll(string(data), "\r\n", "\n")
		repaired, err := repairScript(format, lf)
		if err != nil || repaired == lf {
			t.Fatal("no repair for LF", format, err)
		}
		crlf, err := repairScript(format, strings.ReplaceAll(lf, "\n", "\r\n"))
		if err != nil || crlf != strings.ReplaceAll(repaired, "\n", "\r\n") {
			t.Fatal("wrong repair for CRLF", format, err)
		}
	}
}

func TestMigrationFailureRollsBackEntireUpgrade(t *testing.T) {
	for _, test := range []struct {
		name, damage, message string
	}{
		{"later-script", "CREATE TABLE worktrees (original TEXT); INSERT INTO worktrees VALUES('keep')", "apply history migration 5"},
		{"archive-script", "ALTER TABLE sessions ADD COLUMN archived INTEGER", "apply history migration 6"},
		{"run-index-script", "CREATE TABLE events_start_run (original TEXT); INSERT INTO events_start_run VALUES('keep')", "apply history migration 7"},
		{"server-script", "CREATE TABLE server (original TEXT); INSERT INTO server VALUES('keep')", "apply history migration 11"},
		{"parent-script", "CREATE INDEX sessions_parent ON sessions(title)", "apply history migration 13"},
		{"pin-script", "ALTER TABLE sessions ADD COLUMN pinned_at TEXT", "apply history migration 19"},
		{"quiet-script", "ALTER TABLE events ADD COLUMN quiet INTEGER", "apply history migration 21"},
		{"pin-position", "ALTER TABLE sessions ADD COLUMN pin_position INTEGER", "apply history migration 45"},
		{"session-data", "CREATE TABLE new_session_event_data (original TEXT)", "apply history migration 46"},
		{"artifacts", "CREATE TABLE artifacts (original TEXT)", "apply history migration 44"},
		{"push-script", "CREATE TABLE push_subscriptions (original TEXT)", "apply history migration 39"},
		{"schema-validation", "ALTER TABLE events RENAME COLUMN data TO evidence", "apply history migration 38"},
		{"foreign-keys", "PRAGMA foreign_keys=OFF; UPDATE runs SET session_id='missing' WHERE id='finished'", "invalid foreign keys"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path, db := oldDatabase(t, 3)
			execSQL(t, db, test.damage)
			before := snapshotDatabase(t, db)
			db.Close()
			for range 2 {
				store, err := Open(path)
				if err == nil {
					store.Close()
					t.Fatal("accepted invalid archive")
				}
				if !strings.Contains(err.Error(), test.message) {
					t.Fatal(err)
				}
				db = rawDatabase(t, path)
				assertSnapshot(t, db, before, true)
				db.Close()
			}
		})
	}
}

func TestAppearanceUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 6)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked appearance update")
	} else if !strings.Contains(err.Error(), "apply history migration 8") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestToolSettingsUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 8)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked tool settings update")
	} else if !strings.Contains(err.Error(), "apply history migration 9") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// Migration 10 adds a column and changes the settings. A failed settings update must
// also remove the column and keep format 9.
func TestTitleUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 9)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked title settings update")
	} else if !strings.Contains(err.Error(), "apply history migration 10") {
		t.Fatal(err)
	}
	db = rawDatabase(t, path)
	assertSnapshot(t, db, before, true)
	if got := sqlRows(t, db, "SELECT count(*) FROM pragma_table_info('sessions') WHERE name='auto_title'"); got[0][0] != int64(0) {
		t.Fatal("the auto_title column survived the rollback")
	}
}

func TestUpdateCheckUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 11)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked update check settings update")
	} else if !strings.Contains(err.Error(), "apply history migration 12") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestPortSettingUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 13)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked port settings update")
	} else if !strings.Contains(err.Error(), "apply history migration 14") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestTitleCommandUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 14)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked title command settings update")
	} else if !strings.Contains(err.Error(), "apply history migration 15") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestRemoteAccessUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 15)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked remote access settings update")
	} else if !strings.Contains(err.Error(), "apply history migration 16") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestToolTypeUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 16)
	execSQL(t, db, "CREATE TRIGGER reject_preparation_update BEFORE UPDATE ON preparations BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked tool type update")
	} else if !strings.Contains(err.Error(), "apply history migration 17") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestRemoteSwitchUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 17)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked remote switch update")
	} else if !strings.Contains(err.Error(), "apply history migration 18") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestPromptsUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 19)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted blocked prompts update")
	} else if !strings.Contains(err.Error(), "apply history migration 20") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// Migration 20 adds an empty prompt list. It keeps the other settings and the revision.
func TestPromptsUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 19)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || settings.Prompts == nil || len(settings.Prompts) != 0 || settings.Revision != 9 || settings.DefaultTool != "" {
		t.Fatal("wrong prompts after the upgrade", settings, err)
	}
	if got := sqlRows(t, store.db, "SELECT count(*) FROM prompts"); got[0][0] != int64(0) {
		t.Fatal("the upgrade saved no prompt list", got)
	}
	settings.Prompts = []Prompt{{ID: "review", Name: "Review PR", Text: "Review PR #"}}
	if saved, err := store.SaveSettings(settings); err != nil || saved.Revision != 10 || len(saved.Prompts) != 1 {
		t.Fatal("cannot save a prompt after the upgrade", saved, err)
	}
}

// A blocked settings or preparation update rolls back migration 22 and keeps format 21.
func TestPermissionUpgradeRollsBack(t *testing.T) {
	for _, table := range []string{"settings", "preparations"} {
		t.Run(table, func(t *testing.T) {
			path, db := oldDatabase(t, 21)
			execSQL(t, db, "CREATE TRIGGER reject_update BEFORE UPDATE ON "+table+" BEGIN SELECT RAISE(ABORT, 'fixture'); END")
			before := snapshotDatabase(t, db)
			db.Close()
			if store, err := Open(path); err == nil {
				store.Close()
				t.Fatal("accepted a blocked permission update")
			} else if !strings.Contains(err.Error(), "apply history migration 22") {
				t.Fatal(err)
			}
			assertSnapshot(t, rawDatabase(t, path), before, true)
		})
	}
}

// Migration 22 gave each tool and each preparation the empty permission mode, the CLI
// default. Migration 32 removes the model, the effort, and the permission mode of each
// tool again. The preparation keeps its permission mode. The upgrade keeps the order of
// the tools, the other values, and the revisions. A profile can then save a permission
// mode.
func TestPermissionUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 21)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || settings.Revision != 9 || len(settings.Tools) != 4 || settings.Tools[0].ID != "builtin-codex" {
		t.Fatal("wrong tools after the upgrade", settings, err)
	}
	if got := sqlRows(t, store.db, "SELECT id,(SELECT name FROM pragma_table_info('tools') WHERE name='permission') FROM tools ORDER BY position"); len(got) != 4 || got[0][0] != "builtin-codex" {
		t.Fatal("the upgrade changed the tool list", got)
	} else {
		for _, row := range got {
			if row[1] != nil {
				t.Fatal("a tool has a permission mode", got)
			}
		}
	}
	if got := sqlRows(t, store.db, "SELECT revision, json_extract(data, '$.permission') FROM preparations"); len(got) != 1 || got[0][0] != int64(7) || got[0][1] != "" {
		t.Fatal("wrong preparation after the upgrade", got)
	}
	settings.Tools[0].Profiles = []Profile{{ID: "review", Name: "Review", Permission: "approve-for-me"}}
	if saved, err := store.SaveSettings(settings); err != nil || saved.Revision != 10 || saved.Tools[0].Profiles[0].Permission != "approve-for-me" {
		t.Fatal("cannot save a permission mode after the upgrade", saved, err)
	}
}

// A blocked settings update rolls back migration 23 and keeps format 22.
func TestPromptGroupsUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 22)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a blocked prompt group update")
	} else if !strings.Contains(err.Error(), "apply history migration 23") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// Migration 23 adds an empty list of prompt groups and puts each saved prompt at the top
// level. It keeps the order and the text of the prompts, the other values, and the
// revision. A prompt can then save a group.
func TestPromptGroupsUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 22)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	want := []Prompt{{ID: "review", Name: "Review PR", Text: "Review PR #"}, {ID: "checks", Name: "Run checks", Text: "Run make check."}}
	if err != nil || !slices.Equal(settings.Prompts, want) || settings.PromptGroups == nil || len(settings.PromptGroups) != 0 || settings.Revision != 9 {
		t.Fatal("wrong prompts after the upgrade", settings, err)
	}
	if got := sqlRows(t, store.db, "SELECT (SELECT count(*) FROM prompt_groups),count(*) FROM prompts WHERE group_id IS NULL"); got[0][0] != int64(0) || got[0][1] != int64(2) {
		t.Fatal("the upgrade saved no prompt groups", got)
	}
	settings.PromptGroups = []PromptGroup{{ID: "git", Name: "Git"}}
	settings.Prompts[1].Group = "git"
	if saved, err := store.SaveSettings(settings); err != nil || saved.Revision != 10 || saved.Prompts[1].Group != "git" || saved.PromptGroups[0].Name != "Git" {
		t.Fatal("cannot save a prompt group after the upgrade", saved, err)
	}
}

// A blocked settings or preparation update rolls back migration 24 and keeps format 23.
func TestCodeModeUpgradeRollsBack(t *testing.T) {
	for _, table := range []string{"settings", "preparations"} {
		t.Run(table, func(t *testing.T) {
			path, db := oldDatabase(t, 23)
			execSQL(t, db, "CREATE TRIGGER reject_update BEFORE UPDATE ON "+table+" BEGIN SELECT RAISE(ABORT, 'fixture'); END")
			before := snapshotDatabase(t, db)
			db.Close()
			if store, err := Open(path); err == nil {
				store.Close()
				t.Fatal("accepted a blocked Code Mode update")
			} else if !strings.Contains(err.Error(), "apply history migration 24") {
				t.Fatal(err)
			}
			assertSnapshot(t, rawDatabase(t, path), before, true)
		})
	}
}

// Migration 24 gave each tool and each preparation a Code Mode value. Migration 28
// removes it again. The upgrade from format 23 keeps the order of the tools, the other
// values, and the revisions.
func TestCodeModeUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 23)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || settings.Revision != 9 || len(settings.Tools) != 4 || settings.Tools[1].Path != "/opt/tools/bin/claude" || len(settings.PromptGroups) != 1 || settings.Prompts[1].Group != "git" {
		t.Fatal("wrong settings after the upgrade", settings, err)
	}
	if got := sqlRows(t, store.db, "SELECT id,(SELECT name FROM pragma_table_info('tools') WHERE name='codeMode') FROM tools ORDER BY position"); len(got) != 4 || got[0][0] != "builtin-codex" {
		t.Fatal("the upgrade changed the tool list", got)
	} else {
		for _, row := range got {
			if row[1] != nil {
				t.Fatal("a tool has a Code Mode value", got)
			}
		}
	}
	if got := sqlRows(t, store.db, "SELECT revision, json_type(data, '$.codeMode') FROM preparations"); len(got) != 1 || got[0][0] != int64(7) || got[0][1] != nil {
		t.Fatal("wrong preparation after the upgrade", got)
	}
	if saved, err := store.SaveSettings(settings); err != nil || saved.Revision != 10 {
		t.Fatal("cannot save the settings after the upgrade", saved, err)
	}
}

// A blocked settings or preparation update rolls back migration 28 and keeps format 27.
func TestFirstMessageUpgradeRollsBack(t *testing.T) {
	for _, table := range []string{"settings", "preparations"} {
		t.Run(table, func(t *testing.T) {
			path, db := oldDatabase(t, 27)
			execSQL(t, db, "CREATE TRIGGER reject_update BEFORE UPDATE ON "+table+" BEGIN SELECT RAISE(ABORT, 'fixture'); END")
			before := snapshotDatabase(t, db)
			db.Close()
			if store, err := Open(path); err == nil {
				store.Close()
				t.Fatal("accepted a blocked first message update")
			} else if !strings.Contains(err.Error(), "apply history migration 28") {
				t.Fatal(err)
			}
			assertSnapshot(t, rawDatabase(t, path), before, true)
		})
	}
}

// Migration 28 removes Code Mode from each tool and each preparation, also a Code Mode
// that was on. It gives each built-in tool the startup command for the first message,
// and each custom tool the message editor. It keeps the order of the tools, the other
// values, and the revisions.
func TestFirstMessageUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 27)
	execSQL(t, db, `UPDATE preparations SET data=json_set(data,'$.codeMode',json('true'))`)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || settings.Revision != 9 || settings.DefaultTool != "" || len(settings.PromptGroups) != 1 {
		t.Fatal("wrong settings after the upgrade", settings, err)
	}
	want := firstMessages([]Tool{
		{ID: "builtin-codex", Name: "Codex", Command: "codex --no-alt-screen", Type: "codex", Origin: plugin.OriginBuiltin, Enabled: true},
		{ID: "claude", Name: "Claude Code", Command: "/opt/tools/bin/claude", Type: "claude", Origin: plugin.OriginBuiltin, Enabled: true, Path: "/opt/tools/bin/claude"},
		{ID: "builtin-agy", Name: "Antigravity", Command: "agy", Type: "agy", Origin: plugin.OriginBuiltin},
		piTool(),
	})
	if !reflect.DeepEqual(settings.Tools, want) {
		t.Fatalf("wrong tools after the upgrade:\ngot  %+v\nwant %+v", settings.Tools, want)
	}
	got := sqlRows(t, store.db, "SELECT id,first_message FROM tools ORDER BY position")
	if !reflect.DeepEqual(got, [][]any{{"builtin-codex", "argument"}, {"claude", "argument"}, {"builtin-agy", "argument"}, {"builtin-pi", "argument"}}) {
		t.Fatal("wrong tool data after the upgrade", got)
	}
	if got := sqlRows(t, store.db, "SELECT revision, json_type(data, '$.codeMode'), json_extract(data, '$.toolId') FROM preparations"); !reflect.DeepEqual(got, [][]any{{int64(7), nil, "removed-tool"}}) {
		t.Fatal("wrong preparation after the upgrade", got)
	}
	// The settings save again, and a built-in tool can keep its message in the editor.
	settings.Tools[1].FirstMessage = "manual"
	if saved, err := store.SaveSettings(settings); err != nil || saved.Revision != 10 || saved.Tools[1].FirstMessage != "manual" {
		t.Fatal("cannot save the first message choice after the upgrade", saved, err)
	}
}

// A column that migration 29 adds exists, so the migration fails after its first
// statement. The upgrade rolls back and keeps format 28 without the fork source.
func TestForkUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 28)
	execSQL(t, db, "ALTER TABLE sessions ADD COLUMN fork_cutoff TEXT")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a blocked fork upgrade")
	} else if !strings.Contains(err.Error(), "apply history migration 29") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// Migration 29 adds the fork source and the fork cutoff to each session. An old session
// is not a fork. After the upgrade, a session can be forked, and the fork keeps its
// source and its cutoff when the archive opens again.
func TestForkUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 28)
	execSQL(t, db, "UPDATE sessions SET archived=0 WHERE id='saved'")
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sqlRows(t, store.db, "SELECT count(*) FROM sessions WHERE fork_source IS NOT NULL OR fork_cutoff<>0"); got[0][0] != int64(0) {
		t.Fatal("made old sessions forks", got)
	}
	latest := sqlRows(t, store.db, "SELECT max(seq) FROM events")[0][0].(int64)
	fork, err := store.CreateFork("saved", "Fork", "/missing/workspace", "project", Preparation{})
	if err != nil || fork.ForkSource != "saved" || fork.ForkCutoff != latest || latest == 0 {
		t.Fatal("cannot fork an old session after the upgrade", fork, latest, err)
	}
	store.Close()
	if store, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if stored, err := store.Session(fork.ID); err != nil || stored.ForkSource != "saved" || stored.ForkCutoff != latest {
		t.Fatal("lost the fork after a second open", stored, err)
	}
}

// A column that migration 31 needs exists, so the migration fails. The upgrade rolls back
// and keeps format 30.
func TestRecencyUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 30)
	execSQL(t, db, "ALTER TABLE runs ADD COLUMN recency_seq TEXT")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a blocked recency upgrade")
	} else if !strings.Contains(err.Error(), "apply history migration 31") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// Migration 31 gives each run without blocks the time and the sequence of its latest
// start or input that is not quiet. A run with blocks and a run without such events keep
// recency_seq 0. The events do not change.
func TestRecencyUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 30)
	execSQL(t, db, `INSERT INTO events(seq,session_id,run_id,kind,data,text,created,quiet) VALUES
    (46,'saved','finished','input',X'1B5B49','','2026-10-01T01:00:07Z',1),
    (47,'saved','finished','output',X'6F6B','ok','2026-10-01T01:00:08Z',0);
INSERT INTO runs(id,session_id,status,started) VALUES('compacted','saved','exited','2026-10-01T01:20:00Z');
INSERT INTO events(seq,session_id,run_id,kind,data,text,created) VALUES
    (48,'saved','compacted','start',CAST('{}' AS BLOB),'','2026-10-01T01:20:00Z');
INSERT INTO terminal_blocks VALUES('compacted',49,49,1,0,X'',X'');`)
	events := sqlRows(t, db, "SELECT seq,session_id,run_id,kind,data,text,created,quiet FROM events ORDER BY seq")
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if got := sqlRows(t, store.db, "SELECT seq,session_id,run_id,kind,data,text,created,quiet FROM events ORDER BY seq"); !reflect.DeepEqual(got, events) {
		t.Fatal("the upgrade changed the events")
	}
	want := [][]any{{"finished", "2026-10-01T01:00:02Z", int64(42)}, {"unfinished", "", int64(0)}, {"compacted", "", int64(0)}}
	if got := sqlRows(t, store.db, "SELECT id,recency,recency_seq FROM runs ORDER BY rowid"); !reflect.DeepEqual(got, want) {
		t.Fatal("wrong recency after the upgrade", got)
	}
}

// A name that migration 25 needs is in use, so the migration fails. The upgrade rolls
// back and keeps format 24 with its output index.
func TestRowLogUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 24)
	execSQL(t, db, "CREATE TABLE terminal_rows (evidence TEXT); INSERT INTO terminal_rows VALUES('keep')")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a table with the name of the row log")
	} else if !strings.Contains(err.Error(), "apply history migration 25") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// Migration 25 adds the empty row log and removes the output index. Each earlier run
// has no row log, so the server builds it. The events keep their bytes and their text.
func TestRowLogUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 24)
	events := sqlRows(t, db, "SELECT seq,session_id,run_id,kind,data,text,created,quiet FROM events ORDER BY seq")
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if got := sqlRows(t, store.db, "SELECT seq,session_id,run_id,kind,data,text,created,quiet FROM events ORDER BY seq"); !reflect.DeepEqual(got, events) {
		t.Fatal("the upgrade changed the events")
	}
	if got := sqlRows(t, store.db, "SELECT count(*) FROM terminal_rows"); got[0][0] != int64(0) {
		t.Fatal("the upgrade added rows", got)
	}
	if got := sqlRows(t, store.db, "SELECT count(*), sum(row_log) FROM runs"); got[0][0] == int64(0) || got[0][1] != int64(0) {
		t.Fatal("an earlier run has a row log", got)
	}
	if got := sqlRows(t, store.db, "SELECT name FROM sqlite_schema WHERE type='index' AND tbl_name='event_log' ORDER BY name"); !reflect.DeepEqual(got, [][]any{{"events_draft_session"}, {"events_run"}, {"events_session"}, {"events_start_run"}}) {
		t.Fatal("wrong indexes of the events", got)
	}
	runs, err := store.RunsWithoutRows()
	if err != nil || len(runs) == 0 {
		t.Fatal("no run waits for its row log", runs, err)
	}
	for _, run := range runs {
		if err = store.ReplaceRows(run.ID, []LoggedRow{{TerminalRow: TerminalRow{Text: "replayed"}, Seq: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	if runs, err = store.RunsWithoutRows(); err != nil || len(runs) != 0 {
		t.Fatal("a run still waits for its row log", runs, err)
	}
}

// A name that migration 26 needs is in use, so the migration fails. The upgrade rolls
// back and keeps format 25.
func TestBlocksUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 25)
	execSQL(t, db, "CREATE TABLE terminal_blocks (evidence TEXT); INSERT INTO terminal_blocks VALUES('keep')")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a table with the name of the blocks")
	} else if !strings.Contains(err.Error(), "apply history migration 26") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// Migration 26 adds the empty blocks table. Each run keeps its rows, and the server
// compacts each ended run later.
func TestBlocksUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 25)
	events := sqlRows(t, db, "SELECT seq,session_id,run_id,kind,data,text,created,quiet FROM events ORDER BY seq")
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if got := sqlRows(t, store.db, "SELECT seq,session_id,run_id,kind,data,text,created,quiet FROM events ORDER BY seq"); !reflect.DeepEqual(got, events) {
		t.Fatal("the upgrade changed the events")
	}
	if got := sqlRows(t, store.db, "SELECT count(*) FROM terminal_blocks"); got[0][0] != int64(0) {
		t.Fatal("the upgrade added blocks", got)
	}
	if got := sqlRows(t, store.db, "SELECT count(*), sum(blocks) FROM runs"); got[0][0] == int64(0) || got[0][1] != int64(0) {
		t.Fatal("an earlier run is compacted", got)
	}
	runs, err := store.RunsToCompact()
	if err != nil || len(runs) != 1 || runs[0].ID != "finished" {
		t.Fatal("wrong runs wait for compaction", runs, err)
	}
	if _, err = store.CompactRun(context.Background(), runs[0]); err != nil {
		t.Fatal(err)
	}
	// The input and the output of the fixture run move into a block. Its start stays a row.
	if got := sqlRows(t, store.db, "SELECT kind FROM events WHERE run_id='finished'"); !reflect.DeepEqual(got, [][]any{{"start"}}) {
		t.Fatal("wrong rows of a compacted run", got)
	}
}

// A blocked settings or preparation update rolls back migration 27 and keeps format 26.
func TestBuiltinToolNamesUpgradeRollsBack(t *testing.T) {
	for _, table := range []string{"settings", "preparations"} {
		t.Run(table, func(t *testing.T) {
			path, db := oldDatabase(t, 26)
			if table == "preparations" {
				execSQL(t, db, "UPDATE preparations SET data=json_set(data,'$.toolType','code-puppy') WHERE session_id='saved'")
			}
			execSQL(t, db, "CREATE TRIGGER reject_update BEFORE UPDATE ON "+table+" BEGIN SELECT RAISE(ABORT, 'fixture'); END")
			before := snapshotDatabase(t, db)
			db.Close()
			if store, err := Open(path); err == nil {
				store.Close()
				t.Fatal("accepted a blocked migration 27 update")
			} else if !strings.Contains(err.Error(), "apply history migration 27") {
				t.Fatal(err)
			}
			assertSnapshot(t, rawDatabase(t, path), before, true)
		})
	}
}

// Migration 27 removes the built-in Code Puppy tool, resets a Code Puppy title tool to
// none, converts Code Puppy preparations to custom preparations, and normalizes the
// names of the remaining built-in tools.
func TestBuiltinToolNamesUpgrade(t *testing.T) {
	t.Run("fixture", func(t *testing.T) {
		path, db := oldDatabase(t, 26)
		db.Close()
		store, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		settings, err := store.Settings()
		if err != nil || settings.Revision != 9 || len(settings.Tools) != 4 {
			t.Fatal("wrong settings after the upgrade", settings, err)
		}
		want := []Tool{
			{ID: "builtin-codex", Name: "Codex", Command: "codex --no-alt-screen", Type: "codex", Origin: plugin.OriginBuiltin, Enabled: true},
			{ID: "claude", Name: "Claude Code", Command: "/opt/tools/bin/claude", Type: "claude", Origin: plugin.OriginBuiltin, Enabled: true, Path: "/opt/tools/bin/claude"},
			{ID: "builtin-agy", Name: "Antigravity", Command: "agy", Type: "agy", Origin: plugin.OriginBuiltin},
			piTool(),
		}
		firstMessages(want)
		if !reflect.DeepEqual(settings.Tools, want) {
			t.Fatalf("wrong tools after the upgrade:\ngot  %+v\nwant %+v", settings.Tools, want)
		}
		settings.DefaultTool = "claude"
		if saved, err := store.SaveSettings(settings); err != nil || saved.Revision != 10 || saved.Tools[1].Name != "Claude Code" {
			t.Fatal("cannot save settings after the upgrade", saved, err)
		}
	})

	t.Run("conflicts", func(t *testing.T) {
		path, db := oldDatabase(t, 26)
		data, err := json.Marshal(map[string]any{
			"appearance": "system", "titleTool": "none", "titleCommand": "", "titleModel": "", "titleEffort": "",
			"updateCheck": true, "port": 0, "remoteHost": "", "remoteLogin": "", "remoteOn": false,
			"defaultTool": "claude", "worktree": false, "base": "HEAD", "checkTools": false, "shellOff": false,
			"prompts": []any{}, "promptGroups": []any{},
			"tools": []map[string]any{
				{"id": "codex", "name": "codex", "command": "codex --no-alt-screen", "type": "codex", "builtin": true, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "claude", "name": "Claude Code (built-in a1b2c3)", "command": "claude", "type": "claude", "builtin": true, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "agy", "name": "Antigravity (built-in d4e5f6)", "command": "agy", "type": "agy", "builtin": true, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "puppy", "name": "code-puppy", "command": "code-puppy", "type": "code-puppy", "builtin": true, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "custom-codex", "name": "Codex", "command": "codex --search", "type": "custom", "builtin": false, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "custom-codex-builtin", "name": "Codex (built-in)", "command": "./codex.sh", "type": "custom", "builtin": false, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "custom-codex-2", "name": "Codex (built-in 2)", "command": "./codex2.sh", "type": "custom", "builtin": false, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "custom-claude", "name": "Claude Code", "command": "claude --model opus", "type": "custom", "builtin": false, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "custom-claude-builtin", "name": "Claude Code (built-in)", "command": "./claude.sh", "type": "custom", "builtin": false, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "custom-agy", "name": "Antigravity", "command": "agy --fast", "type": "custom", "builtin": false, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "custom-agy-builtin", "name": "Antigravity (built-in)", "command": "./agy.sh", "type": "custom", "builtin": false, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "custom-agy-hex", "name": "Antigravity (built-in d4e5f6)", "command": "./agy2.sh", "type": "custom", "builtin": false, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
				{"id": "custom-puppy", "name": "My Code Puppy", "command": "code-puppy --custom", "type": "custom", "builtin": false, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE settings SET data=? WHERE id=1", string(data)); err != nil {
			t.Fatal(err)
		}
		db.Close()
		store, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		settings, err := store.Settings()
		if err != nil || settings.DefaultTool != "claude" || len(settings.Tools) != 4 {
			t.Fatal("wrong settings after the upgrade", settings, err)
		}
		// Codex collides on canonical, " (built-in)", and first numbered candidate " (built-in 2)".
		if settings.Tools[0].Name != "Codex (built-in 3)" {
			t.Fatalf("expected Codex (built-in 3), got %q", settings.Tools[0].Name)
		}
		// Claude keeps its free existing random suffix.
		if settings.Tools[1].Name != "Claude Code (built-in a1b2c3)" {
			t.Fatalf("changed a free existing random suffix: got %q", settings.Tools[1].Name)
		}
		// Antigravity had a colliding random suffix, so it gets the first free numbered suffix.
		if settings.Tools[2].Name != "Antigravity (built-in 2)" {
			t.Fatalf("expected Antigravity (built-in 2), got %q", settings.Tools[2].Name)
		}
		names := map[string]bool{}
		for _, tool := range settings.Tools {
			if names[tool.Name] {
				t.Fatalf("duplicate tool name %q in %+v", tool.Name, settings.Tools)
			}
			names[tool.Name] = true
		}
	})

	t.Run("removes-suffix-when-free", func(t *testing.T) {
		path, db := oldDatabase(t, 26)
		if _, err := db.Exec(`UPDATE settings SET data=json_set(data,'$.tools[2].name','Antigravity (built-in)') WHERE id=1`); err != nil {
			t.Fatal(err)
		}
		db.Close()
		store, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		settings, err := store.Settings()
		if err != nil || settings.Tools[2].Name != "Antigravity" {
			t.Fatalf("expected Antigravity without a suffix, got %+v, %v", settings.Tools, err)
		}
	})

	t.Run("code-puppy-defaults-title-and-draft", func(t *testing.T) {
		for _, test := range []struct {
			name         string
			shellOff     bool
			claudeOn     bool
			wantDefault  string
			wantShellOff bool
		}{
			{"fallback-to-shell", false, true, "", false},
			{"fallback-to-enabled-tool", true, true, "builtin-claude", true},
			{"fallback-turns-shell-on", true, false, "", false},
		} {
			t.Run(test.name, func(t *testing.T) {
				path, db := oldDatabase(t, 26)
				data, err := json.Marshal(map[string]any{
					"appearance": "system", "titleTool": "code-puppy", "titleCommand": "keep-custom", "titleModel": "codex-gpt-6-luna", "titleEffort": "",
					"updateCheck": true, "port": 0, "remoteHost": "", "remoteLogin": "", "remoteOn": false,
					"defaultTool": "builtin-code-puppy", "worktree": false, "base": "HEAD", "checkTools": false, "shellOff": test.shellOff,
					"prompts": []any{}, "promptGroups": []any{},
					"tools": []map[string]any{
						{"id": "builtin-codex", "name": "Codex", "command": "codex --no-alt-screen", "type": "codex", "builtin": true, "enabled": false, "model": "", "effort": "", "permission": "", "path": ""},
						{"id": "builtin-claude", "name": "claude", "command": "claude", "type": "claude", "builtin": true, "enabled": test.claudeOn, "model": "", "effort": "", "permission": "", "path": ""},
						{"id": "builtin-agy", "name": "Antigravity", "command": "agy", "type": "agy", "builtin": true, "enabled": false, "model": "", "effort": "", "permission": "", "path": ""},
						{"id": "builtin-code-puppy", "name": "code-puppy", "command": "code-puppy", "type": "code-puppy", "builtin": true, "enabled": true, "model": "", "effort": "", "permission": "", "path": ""},
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				if _, err = db.Exec("UPDATE settings SET data=? WHERE id=1", string(data)); err != nil {
					t.Fatal(err)
				}
				execSQL(t, db, `INSERT INTO sessions(id,title,workspace,created,project_id) VALUES
  ('draft-puppy','Draft puppy','/missing/workspace','2026-10-01T03:00:00Z','project'),
  ('draft-escaped','Draft escaped','/missing/workspace','2026-10-01T03:01:00Z','project');
INSERT INTO preparations VALUES
  ('draft-puppy',4,'draft','{"toolId":"builtin-code-puppy","toolName":"Code Puppy","toolType":"code-puppy","command":"  code-puppy  ","model":"codex-gpt-6-luna","effort":"","permission":"yolo","codeMode":false,"base":"HEAD","worktree":false}'),
  ('draft-escaped',5,'draft','{"toolId":"builtin-code-puppy","toolName":"Code Puppy","toolType":"code-puppy","command":"  code-puppy --arg foo\\ ","model":"","effort":"","permission":"","codeMode":false,"base":"HEAD","worktree":false}');`)
				db.Close()
				store, err := Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer store.Close()
				settings, err := store.Settings()
				if err != nil || settings.DefaultTool != test.wantDefault || settings.ShellOff != test.wantShellOff {
					t.Fatalf("wrong default fallback: %+v, %v", settings, err)
				}
				if settings.TitleTool != "none" || settings.TitleModel != "" || settings.TitleEffort != "" {
					t.Fatalf("wrong title tool after removing code-puppy: %+v", settings)
				}
				if _, err = store.SaveSettings(settings); err != nil {
					t.Fatalf("upgraded settings do not save: %v", err)
				}
				session, err := store.Session("draft-puppy")
				if err != nil || session.Preparation == nil {
					t.Fatal(session, err)
				}
				// Migration 27 makes each Code Puppy draft a custom draft, and migration 34
				// makes it a Shell draft. Both keep the revision.
				p := session.Preparation
				if p.Revision != 4 || p.ToolID != "" || p.ToolName != "Shell" || p.ToolType != "" || p.Command != "" || p.Model != "" || p.Effort != "" || p.Permission != "" {
					t.Fatalf("wrong migrated code-puppy preparation: %+v", p)
				}
				if _, err = store.SavePreparation("draft-puppy", "Draft puppy", *p); err != nil {
					t.Fatalf("migrated code-puppy draft does not save: %v", err)
				}
				escaped, err := store.Session("draft-escaped")
				if err != nil || escaped.Preparation == nil {
					t.Fatal(escaped, err)
				}
				if ep := escaped.Preparation; ep.Revision != 5 || ep.ToolType != "" || ep.Command != "" {
					t.Fatalf("wrong migrated code-puppy draft without options: %+v", ep)
				}
			})
		}
	})

	t.Run("from-format-16", func(t *testing.T) {
		path, db := oldDatabase(t, 16)
		data, err := json.Marshal(map[string]any{"appearance": "system", "titleTool": "none", "titleCommand": "", "updateCheck": true, "port": 0,
			"remoteHost": "", "remoteLogin": "", "defaultTool": "", "worktree": false, "base": "HEAD", "tools": []map[string]string{
				{"id": "my-claude", "name": "claude", "command": "claude"},
				{"id": "my-puppy", "name": "code-puppy", "command": "code-puppy"},
			}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE settings SET data=? WHERE id=1", string(data)); err != nil {
			t.Fatal(err)
		}
		// A pre-17 draft of the promoted code-puppy tool becomes a custom draft, and
		// migration 34 makes it a Shell draft.
		execSQL(t, db, `INSERT INTO sessions(id,title,workspace,created,project_id) VALUES('draft-16','Draft 16','/missing/workspace','2026-10-01T03:00:00Z','project');
INSERT INTO preparations VALUES('draft-16',2,'draft','{"toolId":"my-puppy","toolName":"code-puppy","command":"code-puppy --arg foo\\ ","base":"HEAD","worktree":false}');`)
		db.Close()
		store, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		settings, err := store.Settings()
		if err != nil || len(settings.Tools) != 4 {
			t.Fatal("wrong settings after upgrading from format 16", settings, err)
		}
		if settings.Tools[0].ID != "my-claude" || settings.Tools[0].Name != "Claude Code" || settings.Tools[0].Origin != plugin.OriginBuiltin {
			t.Fatalf("wrong Claude tool: %+v", settings.Tools[0])
		}
		draft, err := store.Session("draft-16")
		if err != nil || draft.Preparation == nil {
			t.Fatal(draft, err)
		}
		if p := draft.Preparation; p.Revision != 2 || p.ToolType != "" || p.ToolName != "Shell" || p.Command != "" {
			t.Fatalf("wrong format 16 draft: %+v", p)
		}
	})
}

// Migration 18 turns the switch of remote access on only where both values are saved,
// because only there remote access was on. It keeps the values and the revision.
func TestRemoteSwitchUpgrade(t *testing.T) {
	for _, test := range []struct {
		host, login string
		on          bool
	}{
		{"my-mac.example.ts.net", "user@example.com", true},
		{"my-mac.example.ts.net", "", false},
		{"", "user@example.com", false},
		{"", "", false},
	} {
		t.Run(fmt.Sprintf("%q %q", test.host, test.login), func(t *testing.T) {
			path, db := oldDatabase(t, 17)
			if _, err := db.Exec("UPDATE settings SET data=json_set(data,'$.remoteHost',?,'$.remoteLogin',?) WHERE id=1", test.host, test.login); err != nil {
				t.Fatal(err)
			}
			db.Close()
			store, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			settings, err := store.Settings()
			if err != nil || settings.RemoteOn != test.on || settings.RemoteAccess() != test.on || settings.RemoteHost != test.host || settings.RemoteLogin != test.login || settings.Revision != 9 {
				t.Fatal("wrong remote access after the upgrade", settings, err)
			}
		})
	}
}

func TestUnsupportedDatabasesRemainUnchanged(t *testing.T) {
	for _, test := range []struct {
		name, schema, message string
	}{
		{"prototype", "CREATE TABLE evidence (data BLOB); INSERT INTO evidence VALUES(X'0001FF'); PRAGMA user_version=2", "unsupported history format 2"},
		{"future", fmt.Sprintf("CREATE TABLE evidence (data BLOB); INSERT INTO evidence VALUES(X'0001FF'); PRAGMA user_version=%d", schemaVersion+1), "use a newer bbflow executable"},
		{"unversioned", "CREATE TABLE evidence (data BLOB); INSERT INTO evidence VALUES(X'0001FF')", "unrecognized unversioned"},
		{"view-only", "CREATE VIEW evidence AS SELECT 1", "unrecognized unversioned"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.sqlite")
			db := rawDatabase(t, path)
			execSQL(t, db, test.schema)
			before := snapshotDatabase(t, db)
			db.Close()
			store, err := Open(path)
			if err == nil {
				store.Close()
				t.Fatal("accepted unsupported database")
			}
			if !strings.Contains(err.Error(), test.message) {
				t.Fatal(err)
			}
			assertSnapshot(t, rawDatabase(t, path), before, true)
		})
	}
}

func TestConcurrentUpgrade(t *testing.T) {
	t.Parallel()
	for _, version := range []int{3, 6, 7, 8, 9, 11, 12, 17, 18, 19, 20, 21, 23, 24, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45} {
		t.Run(fmt.Sprint(version), func(t *testing.T) { concurrentUpgrade(t, version) })
	}
}

func concurrentUpgrade(t *testing.T, version int) {
	path, db := oldDatabase(t, version)
	before := snapshotDatabase(t, db)
	db.Close()
	start := make(chan struct{})
	results := make(chan error, 4)
	for range cap(results) {
		go func() {
			<-start
			store, err := Open(path)
			if err == nil {
				err = store.Close()
			}
			results <- err
		}()
	}
	close(start)
	for range cap(results) {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	db = rawDatabase(t, path)
	assertSnapshot(t, db, before, false)
	if got := sqlRows(t, db, "PRAGMA user_version"); got[0][0] != int64(schemaVersion) {
		t.Fatal("upgrade was not committed", got)
	}
}

func TestFormat6IndexUpgradeRollsBackAllIndexes(t *testing.T) {
	path, db := oldDatabase(t, 6)
	execSQL(t, db, "CREATE TABLE events_start_run (evidence TEXT); INSERT INTO events_start_run VALUES('keep')")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted conflicting index name")
	}
	db = rawDatabase(t, path)
	assertSnapshot(t, db, before, true)
	if got := sqlRows(t, db, "SELECT name FROM sqlite_schema WHERE type='index' AND name IN ('events_run','events_output_run','events_start_run')"); len(got) != 0 {
		t.Fatal("partial index migration survived", got)
	}
}

func TestCurrentFormatRequiresRunIndexesWithoutChangingData(t *testing.T) {
	path, db := oldDatabase(t, 6)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, store.db, "DROP INDEX events_run")
	before := snapshotDatabase(t, store.db)
	store.Close()
	if store, err = Open(path); err == nil {
		store.Close()
		t.Fatal("accepted current format without the required index")
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// upgradeTools upgrades a format 16 archive with the tools and returns the store.
func upgradeTools(t *testing.T, tools []map[string]string) *Store {
	t.Helper()
	path, db := oldDatabase(t, 16)
	data, err := json.Marshal(map[string]any{"appearance": "system", "titleTool": "none", "titleCommand": "", "updateCheck": true, "port": 0,
		"remoteHost": "", "remoteLogin": "", "defaultTool": "", "worktree": false, "base": "HEAD", "tools": tools})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE settings SET data=? WHERE id=1", string(data)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func TestUpgradeGivesNewBuiltinToolsFreeIDsAndNames(t *testing.T) {
	long := "/" + strings.Repeat("a", 540) + "/claude"
	store := upgradeTools(t, []map[string]string{
		{"id": "builtin-codex", "name": "Codex", "command": "codex --search"},
		{"id": "taken", "name": "Codex (built-in)", "command": "./other.sh"},
		{"id": "relative", "name": "Relative", "command": "./bin/claude"},
		{"id": "long", "name": "Long", "command": long},
	})
	settings, err := store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for _, tool := range settings.Tools {
		if ids[tool.ID] || names[tool.Name] {
			t.Fatalf("two tools share %q or %q: %+v", tool.ID, tool.Name, settings.Tools)
		}
		ids[tool.ID], names[tool.Name] = true, true
		// A relative path or a path over 500 bytes is no CLI path. Such a tool stays a
		// custom tool, and migration 34 removes it.
		if tool.ID == "relative" || tool.ID == "long" {
			t.Fatalf("adopted %q as a built-in tool: %+v", tool.ID, tool)
		}
	}
	codex := settings.Tools[0]
	if codex.Origin != plugin.OriginBuiltin || codex.Type != "codex" || codex.ID == "builtin-codex" || !strings.HasPrefix(codex.Name, "Codex (built-in ") {
		t.Fatalf("the new Codex tool did not get a free ID and name: %+v", codex)
	}
	// The upgraded settings save again.
	settings.Appearance = "dark"
	if _, err = store.SaveSettings(settings); err != nil {
		t.Fatal("the upgraded settings do not save:", err)
	}
}

// A blocked settings update rolls back migration 30 and keeps format 29.
func TestPluginsUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 29)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a blocked migration 30 update")
	} else if !strings.Contains(err.Error(), "apply history migration 30") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// Migration 30 adds settings.plugins and converts builtin to origin while preserving
// existing tool IDs, paths, and order. FinishToolCheck then turns on the installed
// built-in rows without a change of their IDs or paths, and it adds no row for the
// title-only apple.
func TestPluginsUpgradePreservesExistingBuiltins(t *testing.T) {
	path, db := oldDatabase(t, 29)
	// Simulate an upgraded pre-17 database that still has checkTools=true, a non-standard
	// Codex ID, a custom Codex CLI path, and Claude before Codex.
	execSQL(t, db, `UPDATE settings SET data=json_set(data,
		'$.checkTools', json('true'),
		'$.tools', json('[
			{"id":"custom-claude-id","name":"Claude Code","command":"/opt/a/claude","type":"claude","model":"opus","effort":"","permission":"auto","builtin":true,"enabled":true,"path":"/opt/a/claude","firstMessage":"argument"},
			{"id":"custom-codex-id","name":"Codex","command":"/opt/b/codex --no-alt-screen","type":"codex","model":"gpt-6-luna","effort":"high","permission":"read-only","builtin":true,"enabled":false,"path":"/opt/b/codex","firstMessage":"argument"},
			{"id":"builtin-agy","name":"Antigravity","command":"agy","type":"agy","model":"","effort":"","permission":"","builtin":true,"enabled":false,"path":"","firstMessage":"argument"},
			{"id":"example","name":"Example","command":"example --interactive","type":"custom","model":"","effort":"","permission":"","builtin":false,"enabled":true,"path":"","firstMessage":"manual"}
		]')) WHERE id=1`)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.FinishToolCheck(func(kind string) bool {
		return kind == string(builtin.CodexID) || kind == string(builtin.AppleID)
	})
	if err != nil {
		t.Fatal(err)
	}
	if settings.CheckTools || settings.Revision != 9 || len(settings.Tools) != 4 {
		t.Fatalf("unexpected settings after the upgrade: %+v", settings)
	}
	// Existing built-in order (claude, codex, agy) stays intact, and title-only apple is not
	// added to Tools. Migration 34 removes the custom tool, and migration 35 adds pi.
	gotOrder := []string{settings.Tools[0].ID, settings.Tools[1].ID, settings.Tools[2].ID, settings.Tools[3].ID}
	wantOrder := []string{"custom-claude-id", "custom-codex-id", "builtin-agy", "builtin-pi"}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("the upgrade changed tool IDs or order: got %v, want %v", gotOrder, wantOrder)
	}
	// Existing Codex row kept its custom ID and custom path while turning on. Migration 32
	// removes its saved defaults.
	codex := settings.Tools[1]
	if !codex.Enabled || codex.Path != "/opt/b/codex" || len(codex.Profiles) != 0 {
		t.Fatalf("the upgrade changed the codex row: %+v", codex)
	}
	// Claude stayed enabled even though installed returned false for it.
	if !settings.Tools[0].Enabled || settings.Tools[0].Path != "/opt/a/claude" {
		t.Fatalf("the upgrade turned off or changed the claude row: %+v", settings.Tools[0])
	}
}

// A blocked settings update rolls back migration 32 and keeps format 31 with the saved
// defaults of the tools.
func TestProfilesUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 31)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a blocked migration 32 update")
	} else if !strings.Contains(err.Error(), "apply history migration 32") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

// Migration 32 removes the default model, effort, and permission mode of each tool, and
// it gives each tool an empty list of profiles and no default profile. It makes no
// profile from the saved defaults. It keeps the order of the tools, their other values,
// the other settings, the preparations, and the revisions. A tool can then save
// profiles, and a new draft of a tool without a default profile adds no option.
func TestProfilesUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 31)
	execSQL(t, db, `UPDATE preparations SET data=json_set(data,'$.toolType','claude','$.model','opus','$.permission','auto')`)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || settings.Revision != 9 || settings.DefaultTool != "" || settings.TitleModel != "gpt-6-luna" || len(settings.Prompts) != 2 || len(settings.Plugins) != 0 {
		t.Fatal("wrong settings after the upgrade", settings, err)
	}
	want := firstMessages([]Tool{
		{ID: "builtin-codex", Name: "Codex", Command: "codex --no-alt-screen", Type: "codex", Origin: plugin.OriginBuiltin, Enabled: true},
		{ID: "claude", Name: "Claude Code", Command: "/opt/tools/bin/claude", Type: "claude", Origin: plugin.OriginBuiltin, Enabled: true, Path: "/opt/tools/bin/claude"},
		{ID: "builtin-agy", Name: "Antigravity", Command: "agy", Type: "agy", Origin: plugin.OriginBuiltin},
		piTool(),
	})
	if !reflect.DeepEqual(settings.Tools, want) {
		t.Fatalf("wrong tools after the upgrade:\ngot  %+v\nwant %+v", settings.Tools, want)
	}
	got := sqlRows(t, store.db, "SELECT id,default_profile_id,(SELECT count(*) FROM tool_profiles WHERE tool_id=tools.id) FROM tools ORDER BY position")
	if !reflect.DeepEqual(got, [][]any{{"builtin-codex", nil, int64(0)}, {"claude", nil, int64(0)}, {"builtin-agy", nil, int64(0)}, {"builtin-pi", nil, int64(0)}}) {
		t.Fatal("wrong tool data after the upgrade", got)
	}
	if got := sqlRows(t, store.db, "SELECT revision, json_extract(data, '$.model'), json_extract(data, '$.permission') FROM preparations"); !reflect.DeepEqual(got, [][]any{{int64(7), "opus", "auto"}}) {
		t.Fatal("wrong preparation after the upgrade", got)
	}
	settings.Tools[1].Profiles = []Profile{{ID: "daily", Name: "Daily", Model: "opus", Permission: "auto"}}
	settings.Tools[1].DefaultProfile = "daily"
	if saved, err := store.SaveSettings(settings); err != nil || saved.Revision != 10 || saved.Tools[1].Default() == nil || saved.Tools[0].Default() != nil {
		t.Fatal("cannot save a profile after the upgrade", saved, err)
	}
}

// Check the title command after the migration, a save and a reopen.
func TestTitlePromptUpgrade(t *testing.T) {
	const settingsQuery, pluginsQuery = "SELECT id,revision,data FROM settings ORDER BY rowid", "SELECT revision, json_extract(data, '$.plugins') FROM settings"
	path, db := oldDatabase(t, 32)
	execSQL(t, db, `UPDATE settings SET data=json_set(data,'$.plugins',json('[{"apiVersion":1,"id":"acme/titler","name":"Titler","program":"titler","title":{"argsPrefix":["--no-tools"]}}]')) WHERE id=1`)
	before := snapshotDatabase(t, db)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	delete(before, settingsQuery)
	delete(before, pluginsQuery)
	assertSnapshot(t, store.db, before, false)
	if got := sqlRows(t, store.db, "SELECT manifest->>'$.title.args[0]' FROM external_plugins"); got[0][0] != "--no-tools" {
		t.Fatal(got)
	}
	m, err := plugin.ParseManifest([]byte(`{"apiVersion":3,"id":"acme/titler","name":"Titler","program":"titler","title":{"args":["--no-tools"],"message":{"style":"flag-equals","flag":"--prompt"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, added, err := store.AddPlugin(m, false, false); err != nil || added {
		t.Fatal("cannot update the plugin", added, err)
	}
	store.Close()
	if store, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || len(settings.Plugins) != 1 || !reflect.DeepEqual(settings.Plugins[0].Title.Message, &plugin.MessageArgSpec{Style: plugin.MessageArgFlagEquals, Flag: "--prompt"}) {
		t.Fatal("the saved manifest lost title.prompt", settings.Plugins, err)
	}
	// A save writes the manifest in the current format, where title.prompt is title.message.
	if got := sqlRows(t, store.db, "SELECT json_extract(manifest, '$.title.message.flag') FROM external_plugins WHERE position=0"); got[0][0] != "--prompt" {
		t.Fatal("the stored manifest lost title.prompt", got)
	}
}

func TestManifestVersion3Upgrade(t *testing.T) {
	path, db := oldDatabase(t, 36)
	execSQL(t, db, `UPDATE settings SET data=json_set(json_insert(data,'$.tools[#]',json('{"id":"plugin-acme/ticket","name":"Ticket Agent","command":"ticket-agent --tui","type":"acme/ticket","origin":"external","profiles":[{"id":"careful","name":"Careful","model":"deep","effort":"high","permission":"ask"}],"defaultProfile":"careful","enabled":true,"path":"","firstMessage":"argument"}')),
'$.titleTool','acme/ticket','$.titleModel','deep','$.titleEffort','low',
'$.plugins',json('[{"apiVersion":1,"id":"acme/ticket","name":"Ticket Agent","program":"ticket-agent",
"session":{"presetArgs":["--tui"],"permissions":[{"value":"ask","label":"Ask first","args":["--approval","ask"]},{"value":"default","label":"Default"}],
"firstMessage":{"style":"positional-after-dash"},"inputs":[{"id":"issue","label":"Issue","flag":["--issue","{value}"]}],
"chat":{"args":["run","--json"],"resume":["--resume","{id}"],"handoff":["--add-dir","{folder}"]}},
"title":{"argsPrefix":["title"],"argsSuffix":["-"],"defaultModel":"deep"},
"models":{"source":"static","flag":["--model","{model}"],"items":[{"id":"deep","name":"Deep","efforts":["low","high"]}],
"effort":{"style":"separate","flag":["--effort","{effort}"],"defaultChoices":["low","high"]}},
"usage":{"command":"ticket-agent usage"}}]')) WHERE id=1`)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sqlRows(t, store.db, "SELECT manifest->>'apiVersion' FROM external_plugins"); got[0][0] != int64(2) {
		t.Fatal(got)
	}
	settings, err := store.Settings()
	if err != nil || len(settings.Plugins) != 1 {
		t.Fatal("cannot read the settings after the upgrade", settings.Plugins, err)
	}
	if _, err = settings.Registry(); err != nil {
		t.Fatal("the saved manifest is not valid after the upgrade:", err)
	}
	m := settings.Plugins[0]
	if m.APIVersion != plugin.CurrentAPIVersion || m.Terminal == nil || m.Chat == nil || m.Title == nil || m.Usage == nil || len(m.Permissions) != 2 || len(m.Inputs) != 1 {
		t.Fatalf("the saved manifest reads as %+v", m)
	}
	tool := settings.Tools[len(settings.Tools)-1]
	inputs := map[plugin.InputID]string{"issue": "XYZABCD-123"}
	terminal := plugin.WithChoices(m, plugin.ModeTerminal, tool.Command, "deep", "high", "ask", inputs)
	if want := "ticket-agent --tui --model deep --effort high --approval ask --issue XYZABCD-123"; terminal != want {
		t.Fatalf("terminal command = %q, want %q", terminal, want)
	}
	chat := plugin.WithChat(m, plugin.WithChoices(m, plugin.ModeChat, plugin.BaseCommand(m, plugin.ModeChat, tool.Path), "deep", "high", "ask", inputs), "abc", "")
	if want := terminal + " run --json --resume abc"; chat != want {
		t.Fatalf("chat command = %q, want %q", chat, want)
	}
	if got := plugin.WithMessage(m, plugin.ModeChat, chat, "'/tmp/m'"); got != chat+" -- \"$(cat '/tmp/m')\"" {
		t.Fatalf("chat message = %q", got)
	}
	if got := plugin.TitleCommand(m, tool.Path, settings.TitleModel, settings.TitleEffort); got != "ticket-agent title --model deep --effort low -" {
		t.Fatalf("title command = %q", got)
	}

	saved, err := store.SaveSettings(settings)
	if err != nil {
		t.Fatal("cannot save the settings after the upgrade:", err)
	}
	if kept := saved.Tools[len(saved.Tools)-1]; kept.ID != "plugin-acme/ticket" || !kept.Enabled || kept.Command != "ticket-agent --tui" || kept.Default() == nil || kept.Default().Permission != "ask" || saved.TitleTool != "acme/ticket" || saved.TitleModel != "deep" {
		t.Fatalf("the save changed the tool or the title tool: %+v %q %q", kept, saved.TitleTool, saved.TitleModel)
	}
	store.Close()
	if store, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	want := [][]any{{int64(3), "--tui", "--approval", "run", "title", nil}}
	if got := sqlRows(t, store.db, "SELECT json_extract(manifest,'$.apiVersion'), json_extract(manifest,'$.terminal.args[0]'), json_extract(manifest,'$.chat.permissions.ask.args[0]'), json_extract(manifest,'$.chat.argsSuffix[0]'), json_extract(manifest,'$.title.args[0]'), json_extract(manifest,'$.session') FROM external_plugins WHERE position=0"); !reflect.DeepEqual(got, want) {
		t.Fatalf("a save wrote %v, want %v", got, want)
	}
	if settings, err = store.Settings(); err != nil {
		t.Fatal(err)
	} else if _, err = settings.Registry(); err != nil {
		t.Fatal("the saved manifest is not valid after the save:", err)
	}
}

// A manifest with terminal.env and terminal.startup keeps these fields through a save
// and a reopen of a database that came from format 36. Its launch input and its model
// have no binding in the terminal, because a step types them.
func TestStartupStepsStayInTheSavedManifest(t *testing.T) {
	path, db := oldDatabase(t, 36)
	execSQL(t, db, `UPDATE settings SET data=json_set(data,'$.plugins',json('[{"apiVersion":1,"id":"acme/steps","name":"Steps","program":"steps","session":{}}]')) WHERE id=1`)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	m, err := plugin.ParseManifest([]byte(`{"apiVersion":2,"id":"acme/steps","name":"Steps","program":"steps",
"models":{"source":"static","items":[{"id":"fast","name":"Fast"}]},
"inputs":[{"id":"ticket","label":"Ticket"}],
"terminal":{"env":{"STEPS_MODE":"on"},"startup":[
{"expect":"Ticket ID:","send":"{input.ticket}","confirm":"Tracking ticket: {input.ticket}"},
{"expect":"> ","send":"/model {model}","confirm":"Model selected: {model}"},
{"expect":"> ","send":"{message}"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, added, err := store.AddPlugin(m, false, false); err != nil || added {
		t.Fatal("cannot update the plugin", added, err)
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

// Migration 34 removes each custom tool and the custom title tool. A draft of a custom
// tool becomes a Shell draft. A preparation of a start keeps its tool. The upgrade keeps
// the order of the other tools and the revisions.
func TestCustomToolsUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 33)
	execSQL(t, db, `UPDATE settings SET data=json_set(data,'$.titleTool','custom') WHERE id=1;
INSERT INTO sessions(id,title,workspace,created,project_id) VALUES
  ('draft','Draft','/missing/workspace','2026-10-01T03:00:00Z','project'),
  ('interrupted','Interrupted','/missing/workspace','2026-10-01T03:01:00Z','project'),
  ('codex','Codex','/missing/workspace','2026-10-01T03:02:00Z','project');
INSERT INTO preparations VALUES
  ('draft',3,'draft','{"toolId":"example","toolName":"Example","toolType":"custom","command":"example --interactive","model":"","effort":"","permission":"","base":"HEAD","worktree":true}'),
  ('interrupted',4,'interrupted','{"toolId":"example","toolName":"Example","toolType":"custom","command":"example --interactive","model":"","effort":"","permission":"","base":"HEAD","worktree":false}'),
  ('codex',5,'draft','{"toolId":"builtin-codex","toolName":"Codex","toolType":"codex","command":"codex --no-alt-screen","model":"","effort":"","permission":"","base":"HEAD","worktree":false}');`)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil || settings.Revision != 9 || settings.DefaultTool != "" || settings.ShellOff || settings.TitleTool != "none" || settings.TitleModel != "gpt-6-luna" {
		t.Fatal("wrong settings after the upgrade", settings, err)
	}
	if ids := []string{settings.Tools[0].ID, settings.Tools[1].ID, settings.Tools[2].ID, settings.Tools[3].ID}; len(settings.Tools) != 4 || !slices.Equal(ids, []string{"builtin-codex", "claude", "builtin-agy", "builtin-pi"}) {
		t.Fatal("wrong tools after the upgrade", settings.Tools)
	}
	if got := sqlRows(t, store.db, "SELECT (SELECT name FROM pragma_table_info('settings') WHERE name='titleCommand')"); got[0][0] != nil {
		t.Fatal("kept titleCommand", got)
	}
	want := map[string][]any{
		"draft":       {int64(3), "draft", "", "Shell", "", "", int64(1)},
		"interrupted": {int64(4), "interrupted", "example", "Example", "custom", "example --interactive", int64(0)},
		"codex":       {int64(5), "draft", "builtin-codex", "Codex", "codex", "codex --no-alt-screen", int64(0)},
		"saved":       {int64(7), "launched", "removed-tool", "Old tool", "custom", "old-tool --interactive", int64(1)},
	}
	for _, row := range sqlRows(t, store.db, "SELECT session_id, revision, state, json_extract(data, '$.toolId'), json_extract(data, '$.toolName'), json_extract(data, '$.toolType'), json_extract(data, '$.command'), json_extract(data, '$.worktree') FROM preparations") {
		if !reflect.DeepEqual(row[1:], want[row[0].(string)]) {
			t.Fatalf("wrong preparation %v after the upgrade, want %v", row, want[row[0].(string)])
		}
	}
	if saved, err := store.SaveSettings(settings); err != nil || saved.Revision != 10 {
		t.Fatal("cannot save the settings after the upgrade", saved, err)
	}
	session, err := store.Session("draft")
	if err != nil || session.Preparation == nil {
		t.Fatal(session, err)
	}
	if _, err = store.SavePreparation("draft", "Draft", *session.Preparation); err != nil {
		t.Fatal("cannot save the Shell draft after the upgrade", err)
	}
}

// When Shell is off, the default tool that was a custom tool becomes the first tool that
// is on. When no tool is on, Shell turns on and becomes the default tool.
func TestCustomToolsUpgradeMovesTheDefaultTool(t *testing.T) {
	for _, test := range []struct {
		name         string
		claudeOn     bool
		wantDefault  string
		wantShellOff bool
	}{
		{"first-tool-that-is-on", true, "claude", true},
		{"shell-turns-on", false, "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			path, db := oldDatabase(t, 33)
			execSQL(t, db, `UPDATE settings SET data=json_set(data,'$.shellOff',json('true'),'$.tools[0].enabled',json('false')) WHERE id=1`)
			if !test.claudeOn {
				execSQL(t, db, `UPDATE settings SET data=json_set(data,'$.tools[1].enabled',json('false')) WHERE id=1`)
			}
			db.Close()
			store, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			settings, err := store.Settings()
			if err != nil || settings.DefaultTool != test.wantDefault || settings.ShellOff != test.wantShellOff {
				t.Fatalf("wrong default tool: %+v, %v", settings, err)
			}
			if _, err = store.SaveSettings(settings); err != nil {
				t.Fatal("cannot save the settings after the upgrade", err)
			}
		})
	}
}

// A blocked settings or preparation update rolls back migration 34 and keeps format 33.
func TestCustomToolsUpgradeRollsBack(t *testing.T) {
	for _, table := range []string{"settings", "preparations"} {
		t.Run(table, func(t *testing.T) {
			path, db := oldDatabase(t, 33)
			execSQL(t, db, `INSERT INTO sessions(id,title,workspace,created,project_id) VALUES('draft','Draft','/missing/workspace','2026-10-01T03:00:00Z','project');
INSERT INTO preparations VALUES('draft',3,'draft','{"toolId":"example","toolName":"Example","toolType":"custom","command":"example --interactive","base":"HEAD","worktree":false}');`)
			execSQL(t, db, "CREATE TRIGGER reject_update BEFORE UPDATE ON "+table+" BEGIN SELECT RAISE(ABORT, 'fixture'); END")
			before := snapshotDatabase(t, db)
			db.Close()
			if store, err := Open(path); err == nil {
				store.Close()
				t.Fatal("accepted a blocked custom tool update")
			} else if !strings.Contains(err.Error(), "apply history migration 34") {
				t.Fatal(err)
			}
			assertSnapshot(t, rawDatabase(t, path), before, true)
		})
	}
}

// Migration 35 adds the built-in Pi tool, off, after the last built-in tool. A taken ID
// gives a random ID, and taken names give the first free numbered name. A finished tool check stays
// finished, so the tool stays off until the user turns it on.
func TestPiToolUpgrade(t *testing.T) {
	path, db := oldDatabase(t, 34)
	tools := `[
{"id":"builtin-codex","name":"Codex","command":"codex --no-alt-screen","type":"codex","origin":"builtin","enabled":true,"path":"","firstMessage":"argument","profiles":[],"defaultProfile":""},
{"id":"builtin-pi","name":"pi","command":"pi","type":"acme/pi","origin":"external","enabled":true,"path":"","firstMessage":"manual","profiles":[],"defaultProfile":""},
{"id":"plugin-acme/pi-two","name":"Pi (built-in)","command":"pi","type":"acme/pi-two","origin":"external","enabled":false,"path":"","firstMessage":"manual","profiles":[],"defaultProfile":""}]`
	plugins := `[{"apiVersion":1,"id":"acme/pi","name":"pi","program":"pi","session":{}},{"apiVersion":1,"id":"acme/pi-two","name":"Pi (built-in)","program":"pi","session":{}}]`
	execSQL(t, db, `UPDATE settings SET revision=5, data=json_set(data,'$.tools',json('`+tools+`'),'$.plugins',json('`+plugins+`'),'$.checkTools',json('false'),'$.defaultTool','') WHERE id=1`)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	settings, err := store.Settings()
	if err != nil {
		t.Fatal(err)
	}
	var ids, names []string
	for _, tool := range settings.Tools {
		ids, names = append(ids, tool.ID), append(names, tool.Name)
	}
	if !slices.Equal(names, []string{"Codex", "Pi (built-in 2)", "pi", "Pi (built-in)"}) || ids[0] != "builtin-codex" || !slices.Equal(ids[2:], []string{"builtin-pi", "plugin-acme/pi-two"}) {
		t.Fatalf("tools = %q %q", ids, names)
	}
	pi := settings.Tools[1]
	if len(pi.ID) != 32 || strings.Trim(pi.ID, "0123456789abcdef") != "" || pi.Type != "pi" || pi.Origin != plugin.OriginBuiltin || pi.Enabled ||
		pi.Command != "pi --tui-mode regular" || pi.FirstMessage != plugin.FirstArgument || pi.Path != "" || len(pi.Profiles) != 0 {
		t.Fatalf("pi tool = %+v", pi)
	}
	if settings.Revision != 5 || settings.CheckTools {
		t.Fatalf("revision %d, checkTools %v", settings.Revision, settings.CheckTools)
	}
	if settings, err = store.FinishToolCheck(func(string) bool { return true }); err != nil || settings.Tools[1].Enabled {
		t.Fatal("a finished tool check turned the Pi tool on", err)
	}
	// A save keeps the order, and the tool can turn on.
	settings.Tools[1].Enabled = true
	if saved, err := store.SaveSettings(settings); err != nil || saved.Tools[1].ID != pi.ID || !saved.Tools[1].Enabled {
		t.Fatal("cannot turn the Pi tool on", saved.Tools, err)
	}
}

// A blocked settings update rolls back migration 35 and keeps format 34.
func TestPiToolUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 34)
	execSQL(t, db, "CREATE TRIGGER reject_settings_update BEFORE UPDATE ON settings BEGIN SELECT RAISE(ABORT, 'fixture'); END")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a blocked Pi tool update")
	} else if !strings.Contains(err.Error(), "apply history migration 35") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestManifestUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 40)
	execSQL(t, db, `INSERT INTO external_plugins VALUES('work/agent',999,'{"apiVersion":1,"id":"work/agent","name":"Work","program":"work","session":{}}')`)
	execSQL(t, db, `CREATE TRIGGER reject_plugin BEFORE UPDATE ON external_plugins BEGIN SELECT RAISE(ABORT,'fixture'); END`)
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a blocked plugin migration")
	} else if !strings.Contains(err.Error(), "upgrade saved plugins") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestDiffBaseUpgradeRollsBack(t *testing.T) {
	path, db := oldDatabase(t, 42)
	execSQL(t, db, "CREATE TABLE diff_bases (evidence TEXT); INSERT INTO diff_bases VALUES('keep')")
	before := snapshotDatabase(t, db)
	db.Close()
	if store, err := Open(path); err == nil {
		store.Close()
		t.Fatal("accepted a conflicting diff_bases table")
	} else if !strings.Contains(err.Error(), "apply history migration 43") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestMissingPinPositionRejectsOpen(t *testing.T) {
	path, db := oldDatabase(t, 44)
	execSQL(t, db, "PRAGMA user_version=45")
	before := snapshotDatabase(t, db)
	db.Close()
	store, err := Open(path)
	if err == nil {
		store.Close()
		t.Fatal("accepted format 45 without pin_position")
	}
	if !strings.Contains(err.Error(), "pin_position") {
		t.Fatal(err)
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestUpgradeKeepsPinOrder(t *testing.T) {
	path, db := oldDatabase(t, 44)
	// Pin order must differ from creation order in both directions.
	execSQL(t, db, `INSERT INTO sessions(id,title,workspace,created)
		VALUES('third','Third','/missing/third','2026-10-01T02:30:00Z')`)
	execSQL(t, db, `UPDATE sessions SET archived=0, pinned_at=CASE id
		WHEN 'saved' THEN '2026-10-01T03:00:00.000000003Z'
		WHEN 'third' THEN '2026-10-01T03:00:00.000000002Z'
		ELSE '2026-10-01T03:00:00.000000001Z' END`)
	before := sqlRows(t, db, "SELECT id,pinned_at FROM sessions ORDER BY pinned_at DESC")
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if got := sqlRows(t, store.db, "SELECT id,pinned_at FROM sessions WHERE pin_position IS NOT NULL ORDER BY pin_position"); !reflect.DeepEqual(got, before) {
		t.Fatal("changed pins", got)
	}
}
