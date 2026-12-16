package main

import (
	"encoding/json"
	"strings"
	"testing"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func TestHistorySearchEarlierTerminalsWhileLatestKeepsRunning(t *testing.T) {
	directory := t.TempDir()
	startTestServer(t, directory)
	t.Setenv("BBFLOW_DIR", directory)
	target := client.Target{Dir: directory}
	start := shellStartRequest(t, t.TempDir(), "History search fixture", protocol.Size{Cols: 80, Rows: 24})
	first := openSessionView(t, start)
	waitFor(t, func() bool { return strings.Contains(first.text(), "BBFLOW_SHELL_PROMPT> ") })
	if _, err := first.Write([]byte("printf '\\146\\151\\156\\144\\040%s\\n' oldest\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(first.text(), "find oldest") })
	sid := history.SessionID(start.GetSessionStart().Session)
	stopTestSession(t, sid)
	session := bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(sid)})).Session
	second := openSessionView(t, &pb.Control{Body: &pb.Control_SessionContinue{SessionContinue: &pb.Continue{Session: string(sid), LatestRun: string(session.Run.ID), Size: protocol.WireSize(protocol.Size{Cols: 80, Rows: 24})}}})
	waitFor(t, func() bool { return strings.Contains(second.text(), "BBFLOW_SHELL_PROMPT> ") })
	if _, err := second.Write([]byte("printf '\\146\\151\\156\\144\\040%s\\n' newest\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(second.text(), "find newest") })
	filter := history.SearchFilter{Query: "find ", Session: sid, Limit: 1}
	var firstPage, secondPage history.SearchPage
	firstPage = bridge.FromSearchPage(testRPC(t, target, rpc.WorkspaceServiceClient.HistorySearch, &pb.HistorySearchRequest{Search: bridge.ToSearchFilter(filter)}))
	if len(firstPage.Matches) != 1 || !firstPage.More || firstPage.Matches[0].Terminal != 1 || !strings.Contains(firstPage.Matches[0].Context.After, "oldest") {
		t.Fatal(firstPage)
	}
	// The second terminal is live. Its match is on the screen, outside the row log.
	filter.Cursor = firstPage.Cursor
	secondPage = bridge.FromSearchPage(testRPC(t, target, rpc.WorkspaceServiceClient.HistorySearch, &pb.HistorySearchRequest{Search: bridge.ToSearchFilter(filter)}))
	if len(secondPage.Matches) != 1 || secondPage.More || secondPage.Matches[0].Terminal != 2 || !strings.Contains(secondPage.Matches[0].Context.After, "newest") || secondPage.Preparing {
		t.Fatal(secondPage)
	}
	context := bridge.FromSearchContext(testRPC(t, target, rpc.WorkspaceServiceClient.HistoryContext, &pb.HistoryContextRequest{Context: bridge.ToRowContext(history.ContextRequest{Anchor: firstPage.Matches[0].Anchor, Before: history.ContextRows, After: history.ContextRows})}))
	if !strings.Contains(context.Match+context.After, "find oldest") || strings.Contains(context.After, "find newest") {
		t.Fatal(context)
	}
	context = bridge.FromSearchContext(testRPC(t, target, rpc.WorkspaceServiceClient.HistoryContext, &pb.HistoryContextRequest{Context: bridge.ToRowContext(history.ContextRequest{Anchor: secondPage.Matches[0].Anchor, Before: 2, After: 2})}))
	if !strings.Contains(context.Match+context.After, "find newest") {
		t.Fatal(context)
	}
	if _, err := second.Write([]byte("printf 'STILL_%s\\n' running\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(second.text(), "STILL_running") })
	stopTestSession(t, sid)
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionArchive, &pb.SessionArchiveRequest{Session: string(sid), Archived: true})
	if output, err := testCommand("server", "restart").CombinedOutput(); err != nil {
		t.Fatalf("restart: %s %v", output, err)
	}
	filter = history.SearchFilter{Query: "find ", Scope: "all"}
	reopened := bridge.FromSearchPage(testRPC(t, target, rpc.WorkspaceServiceClient.HistorySearch, &pb.HistorySearchRequest{Search: bridge.ToSearchFilter(filter)}))
	if len(reopened.Matches) != 2 || reopened.Matches[0].Terminal != 1 || reopened.Matches[1].Terminal != 2 || reopened.Preparing {
		t.Fatal(reopened)
	}
	// The row log of the second terminal has the rows of its screen and of its history.
	if after := reopened.Matches[1].Context.After; !strings.Contains(after, "newest") || !strings.Contains(after, "STILL_running") {
		t.Fatal(reopened.Matches[1])
	}
}

func TestHistoryCommandUsage(t *testing.T) {
	t.Setenv("BBFLOW_DIR", t.TempDir())
	for _, args := range [][]string{{"--help"}, {"history"}, {"history", "--help"}, {"history", "search", "--help"}} {
		output, err := testCommand(args...).CombinedOutput()
		if err != nil || !strings.Contains(string(output), "history search (--project ID | --all)") {
			t.Fatalf("%v: %s %v", args, output, err)
		}
	}
	for _, args := range [][]string{{"history", "list"}, {"history", "read", "1"}} {
		output, err := testCommand(args...).CombinedOutput()
		if err == nil || !strings.Contains(string(output), "unknown history command") {
			t.Fatalf("%v: %s %v", args, output, err)
		}
	}
}

func TestHistorySearchCommand(t *testing.T) {
	directory := t.TempDir()
	startTestServer(t, directory)
	t.Setenv("BBFLOW_DIR", directory)
	target := client.Target{Dir: directory}
	project := testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Name: "Orbit", Workspace: t.TempDir()})
	other := testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Name: "Tide", Workspace: t.TempDir()})
	view := openSessionView(t, projectStartRequest(t, history.ProjectID(project.Id), "Review", protocol.Size{Rows: 32, Cols: 80}))
	waitFor(t, func() bool { return strings.Contains(view.text(), "BBFLOW_SHELL_PROMPT> ") })
	if _, err := view.Write([]byte("i=0; while [ $i -lt 21 ]; do i=$((i+1)); printf 'find%s-%s\\n' me $i; done\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(view.text(), "findme-21") })
	read := func(args ...string) history.SearchPage {
		t.Helper()
		output, err := testCommand(append([]string{"history", "search"}, args...)...).CombinedOutput()
		var page history.SearchPage
		if err != nil || json.Unmarshal(output, &page) != nil {
			t.Fatalf("search: %s %v", output, err)
		}
		return page
	}
	for _, id := range []string{"Orbit", "missing"} {
		output, err := testCommand("history", "search", "--project", id, "findme").CombinedOutput()
		if err == nil || !strings.Contains(string(output), "project not found") {
			t.Fatalf("unknown project %q: %s %v", id, output, err)
		}
	}
	if page := read("--project", other.Id, "findme"); page.Matches == nil || len(page.Matches) != 0 {
		t.Fatal(page)
	}
	page := read("--project", project.Id, "--", "findme")
	if !page.More || len(page.Matches) != 20 || page.Cursor == nil {
		t.Fatal(page)
	}
	cursor, err := json.Marshal(page.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	last := read("--project", project.Id, "--cursor", string(cursor), "--", "findme")
	if last.More || len(last.Matches) != 1 || !strings.Contains(last.Matches[0].Context.After, "-21") {
		t.Fatal(last)
	}
	if page := read("--all", "findme-21"); len(page.Matches) != 1 {
		t.Fatal(page)
	}
	for _, args := range [][]string{{"term"}, {"--project", project.Id, "--all", "term"}, {"--all", "--cursor", "bad", "term"}} {
		if err := testCommand(append([]string{"history", "search"}, args...)...).Run(); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
