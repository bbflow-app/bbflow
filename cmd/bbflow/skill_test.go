package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func TestSkillCommandPrintsGuideWithoutInstance(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "absent")
	for _, guide := range []struct {
		args    []string
		text    string
		heading string
	}{
		{[]string{"skill"}, skillText, "# bbflow guide for agents"},
		{[]string{"skill", "search"}, searchSkill, "# Search bbflow history"},
		{[]string{"skill", "operation"}, operationSkill, "# Operate bbflow sessions"},
	} {
		output, err := testCommand(append([]string{"--dir", directory}, guide.args...)...).Output()
		if err != nil || string(output) != guide.text || !strings.HasPrefix(guide.text, guide.heading+"\n") {
			t.Fatalf("%v: %s %v", guide.args, output, err)
		}
	}
	for _, tc := range []struct {
		args []string
		want string
		ok   bool
	}{
		{[]string{"skill", "--help"}, "Usage: bbflow skill", true},
		{[]string{"--help"}, "bbflow skill", true},
		{[]string{"skill", "extra"}, "usage: bbflow skill", false},
		{[]string{"skill", "search", "operation"}, "usage: bbflow skill", false},
	} {
		output, err := testCommand(append([]string{"--dir", directory}, tc.args...)...).CombinedOutput()
		if (err == nil) != tc.ok || !strings.Contains(string(output), tc.want) {
			t.Fatalf("%v: %s %v", tc.args, output, err)
		}
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("skill accessed the instance", err)
	}
}

// The guide must name every table, view and column of the current schema, and no others.
// This test fails after a migration until the guide is updated.
func TestSkillTablesMatchSchema(t *testing.T) {
	store := archive(t, t.TempDir())
	tables, err := store.Query(context.Background(), "SELECT name FROM sqlite_schema WHERE type IN ('table','view') AND name NOT GLOB 'sqlite_*' ORDER BY name")
	if err != nil || len(tables.Rows) == 0 {
		t.Fatal(tables, err)
	}
	documented := make(map[string][]string)
	table := ""
	heading := regexp.MustCompile("^### `([a-z0-9_]+)`$")
	row := regexp.MustCompile("^\\| `([a-z0-9_]+)` \\|")
	for _, line := range strings.Split(searchSkill, "\n") {
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "Event kinds") {
			table = ""
			if match := heading.FindStringSubmatch(line); match != nil {
				table = match[1]
				documented[table] = []string{}
			}
		} else if match := row.FindStringSubmatch(line); match != nil && table != "" {
			documented[table] = append(documented[table], match[1])
		}
	}
	// The guide documents the columns of the compatibility view once.
	if _, ok := documented["terminal_rows"]; ok {
		documented["terminal_rows"] = documented["search_rows"]
	}
	// Read the schema directly. Archive queries cannot read push credentials.
	db, err := sql.Open("sqlite3", store.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, values := range tables.Rows {
		name := values[0].(string)
		rows, err := db.Query("SELECT * FROM " + name + " LIMIT 0")
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(documented[name], ",") != strings.Join(columns, ",") {
			t.Errorf("table %s: guide has %v, schema has %v", name, documented[name], columns)
		}
		delete(documented, name)
	}
	if len(documented) != 0 {
		t.Errorf("guide has tables that the schema does not have: %v", documented)
	}
}

// Each example runs through a shell, the same as an agent runs it.
func TestSkillExamplesRun(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	startTestServer(t, directory)
	store := archive(t, directory)
	session, err := store.CreateSession("skill", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	other, _ := store.CreateSession("other", t.TempDir(), "")
	store.Append(session.ID, "run", "start", []byte(`{"tool":"Codex"}`), "")
	store.Append(session.ID, "run", "output", []byte("\x1b[1mfixture\x1b[0m"), "fixture")
	store.Append(session.ID, "", "draft", []byte(`{"text":"not sent","attachments":[],"pending":false}`), "")
	store.Append(session.ID, "", "draft", []byte(`{"text":"sent message","attachments":[],"pending":true}`), "")
	store.Append(other.ID, "", "draft", []byte(`{"text":"other session","attachments":[],"pending":true}`), "")

	bin := t.TempDir()
	executable, _ := os.Executable()
	if err := os.Symlink(executable, filepath.Join(bin, "bbflow")); err != nil {
		t.Fatal(err)
	}
	examples := regexp.MustCompile("(?m)^```sh\n(bbflow query .+)\n```$").FindAllStringSubmatch(searchSkill, -1)
	if len(examples) < 8 {
		t.Fatalf("found %d examples", len(examples))
	}
	results := make(map[string]history.QueryResult)
	for _, example := range examples {
		command := exec.Command("/bin/sh", "-c", example[1])
		command.Env = append(os.Environ(), "BBFLOW_TEST_CLI=1", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"BBFLOW_DIR="+directory, "BBFLOW_SESSION="+string(session.ID))
		output, err := command.Output()
		var result history.QueryResult
		if err != nil || json.Unmarshal(output, &result) != nil || len(result.Columns) == 0 {
			t.Fatalf("%s: %s %v", example[1], output, err)
		}
		if strings.Contains(example[1], "AS message") {
			results["message"] = result
		}
		if strings.Contains(example[1], "AS start") {
			results["start"] = result
		}
	}
	if rows := results["message"].Rows; len(rows) != 1 || rows[0][2] != "sent message" {
		t.Fatalf("messages: %+v", rows)
	}
	if rows := results["start"].Rows; len(rows) != 1 || rows[0][2] != `{"tool":"Codex"}` {
		t.Fatalf("start: %+v", rows)
	}
}

// Run the documented commands with a local fixture in place of the agent.
func TestSkillOperationExamples(t *testing.T) {
	target := chatCLIFixture(t)
	parent, err := testCommand("session", "start", "--project", "Repo", "--mode", "chat", "--tool", "Claude Code", "--message", "Parent").Output()
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(parent))
	examples := regexp.MustCompile("(?m)^```sh\nbbflow (session .+)\n```$").FindAllStringSubmatch(operationSkill, -1)
	if len(examples) != 4 {
		t.Fatalf("found %d session examples", len(examples))
	}
	run := func(index int, child string) string {
		t.Helper()
		cmd := exec.Command("/bin/sh", "-c", `exec "$1" `+strings.ReplaceAll(examples[index][1], "CHILD_ID", child), "example", os.Args[0])
		cmd.Env = append(os.Environ(), "BBFLOW_TEST_CLI=1", "BBFLOW_SESSION="+id)
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", examples[index][1], err)
		}
		return strings.TrimSpace(string(out))
	}
	child := run(0, "")
	draft, err := readSession(target, child)
	if err != nil || string(draft.ParentID) != id || draft.Status != protocol.StatusDraft {
		t.Fatal(draft, err)
	}
	state := testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: child})
	if !strings.HasPrefix(state.Draft.Text, "Review the tests") || state.Draft.Pending {
		t.Fatal(state.Draft)
	}
	if started := run(1, child); started != child {
		t.Fatal(started)
	}
	other := run(2, "")
	if other == child {
		t.Fatal("expected a second child")
	}
	check := func(session string, count int) {
		waitFor(t, func() bool {
			detail, err := readSession(target, session)
			if err != nil || string(detail.ParentID) != id || detail.Status != protocol.StatusEnded {
				return false
			}
			page := testRPC(t, target, rpc.WorkspaceServiceClient.ChatTurns, &pb.ChatTurnsRequest{Session: session})
			return len(page.Turns) == count && page.Turns[count-1].GetReply() == "Fixture reply"
		})
	}
	check(child, 1)
	check(other, 1)
	run(3, child)
	check(child, 2)
}
