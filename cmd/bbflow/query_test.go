package main

import (
	"encoding/json"
	"strings"
	"testing"

	"bbflow/internal/history"
)

func TestQueryCLISelectsExplicitScopeAndRejectsWrites(t *testing.T) {
	directory := t.TempDir()
	startTestServer(t, directory)
	t.Setenv("BBFLOW_DIR", directory)
	store := archive(t, directory)
	first, _ := store.CreateSession("first", t.TempDir(), "")
	store.CreateSession("second", t.TempDir(), "")
	t.Setenv("BBFLOW_SESSION", string(first.ID))
	output, err := testCommand("query", "SELECT title FROM sessions ORDER BY title").CombinedOutput()
	var result history.QueryResult
	if err != nil || json.Unmarshal(output, &result) != nil || len(result.Rows) != 2 {
		t.Fatalf("query: %s %v", output, err)
	}
	if output, err = testCommand("query", "DELETE FROM sessions").CombinedOutput(); err == nil || !strings.Contains(string(output), "read-only query") {
		t.Fatalf("accepted write: %s %v", output, err)
	}
}
