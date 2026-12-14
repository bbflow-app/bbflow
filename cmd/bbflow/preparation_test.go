package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func preparationConfig(p history.Preparation) protocol.PreparationConfig {
	return protocol.PreparationConfig{Revision: p.Revision, ToolID: p.ToolID, Worktree: p.Worktree, Base: p.Base, Branch: p.Branch}
}

func projectStartRequest(t *testing.T, project history.ProjectID, title string, size protocol.Size) *pb.Control {
	t.Helper()
	target := testTarget(t)
	data, err := client.Call(target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(project)})
	if err != nil {
		t.Fatal(err)
	}
	session := bridge.FromSessionDetail(data).Session
	if title != session.Title {
		config := preparationConfig(*session.Preparation)
		data, err = client.Call(target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(session.ID), Name: title, Preparation: bridge.ToPreparationConfig(config)})
		if err != nil {
			t.Fatal(err)
		}
		session = bridge.FromSessionDetail(data).Session
	}
	return &pb.Control{Body: &pb.Control_SessionStart{SessionStart: &pb.Start{Session: string(session.ID), Revision: session.Preparation.Revision, Size: protocol.WireSize(size)}}}
}

func shellStartRequest(t *testing.T, workspace, title string, size protocol.Size) *pb.Control {
	t.Helper()
	if strings.HasPrefix(workspace, "~/") {
		workspace = filepath.Join(os.Getenv("HOME"), workspace[2:])
	}
	canonical, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	target := testTarget(t)
	data, err := client.Call(target, rpc.WorkspaceServiceClient.ProjectList, &pb.ProjectListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	projects := projectRows(data)
	for _, project := range projects {
		if project.Workspace == canonical {
			return projectStartRequest(t, project.ID, title, size)
		}
	}
	addedProject, err := client.Call(target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	project := bridge.FromProject(addedProject)
	return projectStartRequest(t, project.ID, title, size)
}

func TestPreparedStartupCommandRunsOnceAndKeepsDraft(t *testing.T) {
	for _, shell := range []string{"/bin/sh", "/bin/bash", "/bin/zsh"} {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			if _, err := os.Stat(shell); err != nil {
				t.Skip("shell unavailable")
			}
			t.Setenv("SHELL", shell)
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("ZDOTDIR", home)
			directory, workspace := t.TempDir(), t.TempDir()
			startTestServer(t, directory)
			target := client.Target{Dir: directory}
			// The startup program of the Fixture tool appends x to the marker. A later CLI
			// path appends y.
			marker := filepath.Join(workspace, "count")
			bin := t.TempDir()
			program, later := filepath.Join(bin, "fixture"), filepath.Join(bin, "later")
			for path, letter := range map[string]string{program: "x", later: "y"} {
				script := fmt.Sprintf("#!/bin/sh\nprintf %s >> '%s'\nprintf 'STARTUP_%%s\\n' done\n", letter, marker)
				if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			added := bridge.FromPluginAddResult(testRPC(t, target, rpc.WorkspaceServiceClient.PluginAdd, &pb.PluginAddRequest{Enable: true, Plugin: json.RawMessage(`{"apiVersion":3,"id":"test/fixture","name":"Fixture","program":"` + program + `","terminal":{}}`)}))
			settings := added.Settings
			for _, tool := range settings.Tools {
				if tool.Type == "test/fixture" {
					settings.DefaultTool = tool.ID
				}
			}
			settings = bridge.FromSettings(testRPC(t, target, rpc.WorkspaceServiceClient.SettingsSave, &pb.SettingsSaveRequest{Settings: bridge.ToSettings(settings)}))
			var session history.Session
			project := bridge.FromProject(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Workspace: workspace}))
			session = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(project.ID)})).Session
			testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(session.ID), Draft: &pb.Draft{Text: "unsent draft"}})
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("preparing executed startup command")
			}
			p := session.Preparation
			stale := preparationConfig(*p)
			// A draft keeps the command of its start, also after the CLI path changes.
			for i := range settings.Tools {
				if settings.Tools[i].Type == "test/fixture" {
					settings.Tools[i].Path = later
				}
			}
			testRPC(t, target, rpc.WorkspaceServiceClient.SettingsSave, &pb.SettingsSaveRequest{Settings: bridge.ToSettings(settings)})
			view := openSessionView(t, &pb.Control{Body: &pb.Control_SessionStart{SessionStart: &pb.Start{Session: string(session.ID), Revision: p.Revision, Size: protocol.WireSize(protocol.Size{Rows: 24, Cols: 80})}}})
			waitFor(t, func() bool { data, _ := os.ReadFile(marker); return string(data) == "x" })
			waitFor(t, func() bool { return strings.Contains(view.text(), "STARTUP_done") })
			if _, err := client.Call(target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(session.ID), Preparation: bridge.ToPreparationConfig(stale), Name: "changed"}); err == nil {
				t.Fatal("edited launched command")
			}
			duplicate := openSessionView(t, &pb.Control{Body: &pb.Control_SessionStart{SessionStart: &pb.Start{Session: string(session.ID), Revision: p.Revision, Size: protocol.WireSize(protocol.Size{Rows: 24, Cols: 80})}}})
			if message := <-duplicate.done; message.Type != "error" {
				t.Fatal("duplicate start succeeded", message)
			}
			view.Close()
			resumed := resumeView(t, session.ID)
			waitFor(t, func() bool { return strings.Contains(resumed.text(), "STARTUP_done") })
			if _, err := resumed.Write([]byte("printf 'SHELL_%s\\n' alive\r")); err != nil {
				t.Fatal(err)
			}
			waitFor(t, func() bool { return strings.Contains(resumed.text(), "SHELL_alive") })
			data, err := os.ReadFile(marker)
			if err != nil || string(data) != "x" {
				t.Fatal("command replayed", string(data), err)
			}
			composer := bridge.FromComposer(testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(session.ID)}))
			if composer.Draft.Text != "unsent draft" || composer.Draft.Pending {
				t.Fatal("startup submitted editor draft", composer)
			}
			testRPC(t, target, rpc.WorkspaceServiceClient.SessionStop, &pb.SessionStopRequest{Session: string(session.ID)})
			query := queryResult(t, testRPC(t, target, rpc.WorkspaceServiceClient.Query, &pb.QueryRequest{Sql: fmt.Sprintf("SELECT count(*) FROM %s WHERE kind='input'", recording(session.ID))}))
			if query.Rows[0][0] != float64(2) {
				t.Fatal("unexpected terminal input", query)
			}
		})
	}
}

func TestProjectDraftSurvivesRestartAndBecomesSession(t *testing.T) {
	directory := t.TempDir()
	startTestServer(t, directory)
	t.Setenv("BBFLOW_DIR", directory)
	target := client.Target{Dir: directory}
	var first, second history.Project
	first = bridge.FromProject(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Name: "First", Workspace: t.TempDir()}))
	second = bridge.FromProject(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Name: "Second", Workspace: t.TempDir()}))
	var original, other history.Session
	original = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(first.ID)})).Session
	other = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(second.ID)})).Session
	if original.ID == other.ID {
		t.Fatal("projects share a draft")
	}
	file := uploadFile(t, directory, original.ID, "note.txt", []byte("project attachment"))
	testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(original.ID), Draft: &pb.Draft{Text: "unsent project message", Attachments: []int64{file.ID}}})
	config := preparationConfig(*original.Preparation)
	original = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(original.ID), Name: "Saved project draft", Preparation: bridge.ToPreparationConfig(config)})).Session
	if sessions := sessionInfos(t, 100); len(sessions) != 2 {
		t.Fatal("unstarted drafts missing from session list", sessions)
	}
	if output, err := testCommand("server", "restart").CombinedOutput(); err != nil {
		t.Fatalf("restart: %s %v", output, err)
	}
	restored := bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(original.ID)})).Session
	if restored.ID != original.ID || restored.Title != original.Title || !reflect.DeepEqual(restored.Preparation, original.Preparation) {
		t.Fatal("lost draft settings", restored)
	}
	composer := bridge.FromComposer(testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(restored.ID)}))
	if composer.Draft.Text != "unsent project message" || len(composer.Attachments) != 1 || composer.Attachments[0].ID != file.ID {
		t.Fatal("lost project composition", composer)
	}
	view := openSessionView(t, &pb.Control{Body: &pb.Control_SessionStart{SessionStart: &pb.Start{Session: string(restored.ID), Revision: restored.Preparation.Revision, Size: protocol.WireSize(protocol.Size{Rows: 24, Cols: 80})}}})
	waitFor(t, func() bool { return strings.Contains(view.text(), "BBFLOW_SHELL_PROMPT> ") })
	next := bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(first.ID)})).Session
	if next.ID == original.ID || next.Title != "" || next.Run != nil {
		t.Fatal("project did not get a fresh draft", next)
	}
	composer = bridge.FromComposer(testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(next.ID)}))
	if composer.Draft.Text != "" || len(composer.Attachments) != 0 {
		t.Fatal("new project draft inherited session message", composer)
	}
	composer = bridge.FromComposer(testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(original.ID)}))
	if composer.Draft.Text != "unsent project message" {
		t.Fatal("start consumed draft", composer)
	}
	restored = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(other.ID)})).Session
	if restored.ID != other.ID {
		t.Fatal("another project's draft changed")
	}
	if sessions := sessionInfos(t, 100); len(sessions) != 3 {
		t.Fatal("wrong started sessions", sessions)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.ProjectRemove, &pb.ProjectRemoveRequest{Project: string(first.ID)})
	restored = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(next.ID)})).Session
	if restored.ProjectID != "" || restored.Workspace != first.Workspace {
		t.Fatal("project removal lost draft", restored)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionStop, &pb.SessionStopRequest{Session: string(original.ID)})
}
