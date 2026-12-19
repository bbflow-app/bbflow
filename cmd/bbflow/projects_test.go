package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func TestProjectsLaunchAndRemovalThroughServer(t *testing.T) {
	directory := t.TempDir()
	startTestServer(t, directory)
	t.Setenv("BBFLOW_DIR", directory)
	target := client.Target{Dir: directory}
	projects := projectRows(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectList, &pb.ProjectListRequest{}))
	if len(projects) != 0 {
		t.Fatalf("new instance has projects: %+v", projects)
	}
	var kept, custom history.Project
	kept = bridge.FromProject(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Name: "Kept", Workspace: t.TempDir()}))
	custom = bridge.FromProject(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Name: "Custom", Workspace: t.TempDir()}))
	testRPC(t, target, rpc.WorkspaceServiceClient.ProjectReorder, &pb.ProjectReorderRequest{Projects: []string{string(custom.ID), string(kept.ID)}})
	projects = projectRows(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectList, &pb.ProjectListRequest{}))
	if len(projects) != 2 || projects[0].ID != custom.ID || projects[1].ID != kept.ID {
		t.Fatalf("projects after move: %+v", projects)
	}
	var views []*sessionView
	var customID history.SessionID
	for _, project := range []history.Project{kept, custom} {
		view := openSessionView(t, projectStartRequest(t, project.ID, project.Name, protocol.Size{Rows: 24, Cols: 80}))
		views = append(views, view)
		waitFor(t, func() bool { return strings.Contains(view.text(), "BBFLOW_SHELL_PROMPT> ") })
		var info protocol.SessionInfo
		for _, session := range sessionInfos(t, 100) {
			if session.ProjectID == project.ID {
				info = session
			}
		}
		if info.ID == "" || info.Workspace != project.Workspace {
			t.Fatalf("wrong project session: %+v", info)
		}
		if project.ID == custom.ID {
			customID = info.ID
		}
		count := queryResult(t, testRPC(t, target, rpc.WorkspaceServiceClient.Query, &pb.QueryRequest{Sql: fmt.Sprintf("SELECT count(*) FROM %s WHERE kind='input'", recording(info.ID))}))
		if count.Rows[0][0] != float64(0) {
			t.Fatal("project launch injected terminal input")
		}
		command := "printf 'WORKSPACE=%s\\n' \"$PWD\"\r"
		if _, err := view.Write([]byte(command)); err != nil {
			t.Fatal(err)
		}
		waitFor(t, func() bool {
			result := queryResult(t, testRPC(t, target, rpc.WorkspaceServiceClient.Query, &pb.QueryRequest{Sql: fmt.Sprintf("SELECT text FROM %s WHERE kind='output' ORDER BY seq", recording(info.ID))}))
			var text strings.Builder
			for _, row := range result.Rows {
				text.WriteString(row[0].(string))
			}
			return strings.Contains(text.String(), "WORKSPACE="+project.Workspace)
		})
	}
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.ProjectEdit, &pb.ProjectEditRequest{
		Project: string(custom.ID), Name: new("Renamed"), Workspace: &folder,
	})
	updated := testRPC(t, target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(custom.ID)})
	if updated.Workspace != folder {
		t.Fatalf("new draft workspace = %q, want %q", updated.Workspace, folder)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionRename, &pb.SessionRenameRequest{Session: string(customID), Name: "Keep working"})
	testRPC(t, target, rpc.WorkspaceServiceClient.ProjectRemove, &pb.ProjectRemoveRequest{Project: string(custom.ID)})
	found := false
	for _, info := range sessionInfos(t, 100) {
		if info.ID == customID {
			found = true
			if info.ProjectID != "" || info.Status == "ended" || info.Workspace != custom.Workspace || info.Title != "Keep working" {
				t.Fatalf("project removal changed runtime: %+v", info)
			}
		}
	}
	if !found {
		t.Fatal("project removal deleted its session")
	}
	if _, err := views[1].Write([]byte("printf 'still-%s\\n' working\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(views[1].text(), "still-working") })
	// Session creation for the removed project must fail without leaving a new record.
	if _, err := client.Call(target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(custom.ID)}); err == nil {
		t.Fatal("removed project prepared a draft")
	}
	replacement := bridge.FromProject(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Workspace: custom.Workspace}))
	if replacement.Name != filepath.Base(custom.Workspace) {
		t.Fatal("folder basename was not the default name")
	}
	if output, err := testCommand("server", "restart").CombinedOutput(); err != nil {
		t.Fatalf("restart: %s %v", output, err)
	}
	projects = projectRows(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectList, &pb.ProjectListRequest{}))
	if len(projects) != 2 || projects[0].ID == projects[1].ID ||
		(projects[0].ID != kept.ID && projects[0].ID != replacement.ID) ||
		(projects[1].ID != kept.ID && projects[1].ID != replacement.ID) {
		t.Fatalf("projects lost across restart: %+v", projects)
	}
}
