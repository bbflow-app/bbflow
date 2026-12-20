package main

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"bbflow/internal/client"
	pb "bbflow/internal/gen/bbflow/v1"
	rpc "bbflow/internal/gen/bbflow/v1/bbflowv1connect"
	"bbflow/internal/gen/bridge"
	"bbflow/internal/history"
	"bbflow/internal/protocol"
)

func TestIndependentDraftsArchiveAndRestoreAcrossRestart(t *testing.T) {
	directory := t.TempDir()
	startTestServer(t, directory)
	t.Setenv("BBFLOW_DIR", directory)
	target := client.Target{Dir: directory}
	project := bridge.FromProject(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Workspace: t.TempDir()}))
	var first, second history.Session
	for _, draft := range []*history.Session{&first, &second} {
		*draft = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(project.ID)})).Session
	}
	if first.ID == second.ID {
		t.Fatal("plus reused another draft")
	}
	config := preparationConfig(*first.Preparation)
	config.Branch = "unfinished branch name"
	first = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(first.ID), Name: "First draft", Preparation: bridge.ToPreparationConfig(config)})).Session
	file := uploadFile(t, directory, first.ID, "note.txt", []byte("durable attachment"))
	testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(first.ID), Draft: &pb.Draft{Text: "first unsent message", Attachments: []int64{file.ID}}})
	testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(second.ID), Draft: &pb.Draft{Text: "second unsent message"}})
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionArchive, &pb.SessionArchiveRequest{Session: string(first.ID), Archived: true})
	if sessions := sessionInfos(t, 100); len(sessions) != 1 || sessions[0].ID != second.ID || sessions[0].Status != "draft" {
		t.Fatal("archiving affected another draft", sessions)
	}
	blocked := openSessionView(t, &pb.Control{Body: &pb.Control_SessionStart{SessionStart: &pb.Start{Session: string(first.ID), Revision: first.Preparation.Revision, Size: protocol.WireSize(protocol.Size{Rows: 24, Cols: 80})}}})
	if message := <-blocked.done; message.Type != "error" || !strings.Contains(message.Error, "restore") {
		t.Fatal("started archived draft", message)
	}
	if output, err := testCommand("server", "restart").CombinedOutput(); err != nil {
		t.Fatalf("restart: %s %v", output, err)
	}
	page := bridge.FromSessionPage(testRPC(t, target, rpc.WorkspaceServiceClient.SessionList, &pb.SessionListRequest{Archived: true, Groups: sessionGroups(t, testTarget(t))}))
	if found := page.Sessions; len(found) != 1 || found[0].ID != first.ID || !found[0].Archived || found[0].Status != "draft" {
		t.Fatal("archived draft missing after restart", page)
	}
	restored := bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(first.ID)})).Session
	if !restored.Archived || restored.Title != first.Title || restored.Run != nil || !reflect.DeepEqual(restored.Preparation, first.Preparation) {
		t.Fatal("lost archived preparation", restored)
	}
	composer := bridge.FromComposer(testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(first.ID)}))
	if composer.Draft.Text != "first unsent message" || len(composer.Attachments) != 1 || composer.Attachments[0].ID != file.ID {
		t.Fatal("lost archived message", composer)
	}
	if data, err := os.ReadFile(composer.Attachments[0].Path); err != nil || string(data) != "durable attachment" {
		t.Fatal("lost attachment bytes", string(data), err)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionArchive, &pb.SessionArchiveRequest{Session: string(first.ID), Archived: false})
	restored = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(first.ID)})).Session
	if restored.Archived || restored.Run != nil {
		t.Fatal("restore launched a process", restored)
	}
	view := openSessionView(t, &pb.Control{Body: &pb.Control_SessionStart{SessionStart: &pb.Start{Session: string(first.ID), Revision: first.Preparation.Revision, Size: protocol.WireSize(protocol.Size{Rows: 24, Cols: 80})}}})
	waitFor(t, func() bool { return strings.Contains(view.text(), "BBFLOW_SHELL_PROMPT> ") })
	if _, err := client.Call(target, rpc.WorkspaceServiceClient.SessionArchive, &pb.SessionArchiveRequest{Session: string(first.ID), Archived: true}); err == nil {
		t.Fatal("archived active session")
	}
	if _, err := view.Write([]byte("printf 'ARCHIVE_%s\\n' evidence\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(view.text(), "ARCHIVE_evidence") })
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionStop, &pb.SessionStopRequest{Session: string(first.ID)})
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionArchive, &pb.SessionArchiveRequest{Session: string(first.ID), Archived: true})
	replay := resumeView(t, first.ID)
	waitFor(t, func() bool { return strings.Contains(replay.text(), "ARCHIVE_evidence") })
	composer = bridge.FromComposer(testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(first.ID)}))
	if composer.Draft.Text != "first unsent message" {
		t.Fatal("launch or archive consumed message", composer)
	}
	composer = bridge.FromComposer(testRPC(t, target, rpc.WorkspaceServiceClient.ComposerDraft, &pb.ComposerDraftRequest{Session: string(second.ID)}))
	if composer.Draft.Text != "second unsent message" {
		t.Fatal("independent message changed", composer)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionArchive, &pb.SessionArchiveRequest{Session: string(first.ID), Archived: false})
	restored = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(first.ID)})).Session
	if restored.Run == nil || restored.Run.Status != "stopped" {
		t.Fatal("restore changed finished status", restored)
	}
}

// A pin moves a family to the Pinned group of every view and stays after a restart.
// Archive removes the pin.
func TestPinnedSessionsListInTheirOwnGroupAcrossRestart(t *testing.T) {
	directory := t.TempDir()
	startTestServer(t, directory)
	t.Setenv("BBFLOW_DIR", directory)
	target := client.Target{Dir: directory}
	list := func(group string) []history.SessionID {
		t.Helper()
		page := bridge.FromSessionPage(testRPC(t, target, rpc.WorkspaceServiceClient.SessionList, &pb.SessionListRequest{Limit: history.MaxPinned, Groups: []string{group}}))
		ids := []history.SessionID{}
		for _, session := range page.Sessions {
			if session.Pinned != (group == history.PinnedGroup && session.ParentID == "") {
				t.Fatal("wrong pin in a summary", session)
			}
			ids = append(ids, session.ID)
		}
		return ids
	}
	project := bridge.FromProject(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectAdd, &pb.ProjectAddRequest{Workspace: t.TempDir()}))
	var first, second, child history.Session
	first = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(project.ID)})).Session
	second = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Project: string(project.ID)})).Session
	child = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.ProjectDraft, &pb.ProjectDraftRequest{Parent: string(first.ID)})).Session
	if _, err := client.Call(target, rpc.WorkspaceServiceClient.SessionPin, &pb.SessionPinRequest{Session: string(child.ID), Pinned: true}); err == nil || !strings.Contains(err.Error(), "top-level session") {
		t.Fatal("pinned a sub-session", err)
	}
	reply := testRPC(t, target, rpc.WorkspaceServiceClient.SessionPin, &pb.SessionPinRequest{Session: string(first.ID), Pinned: true})
	if !reply.Pinned {
		t.Fatal("wrong reply", reply)
	}
	if got := list(history.PinnedGroup); !slices.Equal(got, []history.SessionID{first.ID, child.ID}) {
		t.Fatal("wrong Pinned group", got)
	}
	if got := list(string(project.ID)); !slices.Equal(got, []history.SessionID{second.ID}) {
		t.Fatal("project should contain only the unpinned draft", got)
	}
	view := openSessionView(t, &pb.Control{Body: &pb.Control_SessionStart{SessionStart: &pb.Start{Session: string(first.ID), Revision: first.Preparation.Revision, Size: protocol.WireSize(protocol.Size{Rows: 24, Cols: 80})}}})
	waitFor(t, func() bool { return strings.Contains(view.text(), "BBFLOW_SHELL_PROMPT> ") })
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionStop, &pb.SessionStopRequest{Session: string(first.ID)})
	if got := list(history.PinnedGroup); !slices.Equal(got, []history.SessionID{first.ID, child.ID}) {
		t.Fatal("starting a pinned draft moved its family", got)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionPin, &pb.SessionPinRequest{Session: string(second.ID), Pinned: true})
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionReorderPins, &pb.SessionReorderPinsRequest{Sessions: []string{string(first.ID), string(second.ID)}})
	if output, err := testCommand("server", "restart").CombinedOutput(); err != nil {
		t.Fatalf("restart: %s %v", output, err)
	}
	if got := list(history.PinnedGroup); !slices.Equal(got, []history.SessionID{first.ID, child.ID, second.ID}) {
		t.Fatal("lost pin order after restart", got)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionPin, &pb.SessionPinRequest{Session: string(second.ID)})
	detail := bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(first.ID)})).Session
	if !detail.Pinned {
		t.Fatal("lost the pin after a restart", detail)
	}
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionArchive, &pb.SessionArchiveRequest{Session: string(first.ID), Archived: true, Members: []string{string(child.ID)}})
	testRPC(t, target, rpc.WorkspaceServiceClient.SessionArchive, &pb.SessionArchiveRequest{Session: string(first.ID), Archived: false})
	detail = bridge.FromSessionDetail(testRPC(t, target, rpc.WorkspaceServiceClient.SessionConfig, &pb.SessionConfigRequest{Session: string(first.ID)})).Session
	if detail.Pinned || len(list(history.PinnedGroup)) != 0 {
		t.Fatal("kept the pin of an archived session", detail)
	}
}
