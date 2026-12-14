package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"bbflow/internal/history"
	"bbflow/internal/plugin"
	"bbflow/internal/protocol"
)

func TestProjectDraftsAreIndependentAndCommandsComeFromSettings(t *testing.T) {
	s, _ := composerServer(t)
	project, err := s.addProject("Draft project", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, other := installTool(t, s.store, "Other", "echo", "other")
	settings, agent := installTool(t, s.store, "Agent", "echo", "configured")
	settings.DefaultTool = agent
	settings, err = s.store.SaveSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	ids := make(chan history.SessionID, 8)
	for range 8 {
		wg.Go(func() {
			draft, err := s.prepareProject(context.Background(), project.ID, "")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- draft.ID
		})
	}
	wg.Wait()
	close(ids)
	var id history.SessionID
	seen := map[history.SessionID]bool{}
	for got := range ids {
		if seen[got] {
			t.Fatal("concurrent creates reused a draft")
		}
		seen[got] = true
		id = got
	}
	if id == "" {
		t.Fatal("no project draft")
	}
	setToolPath(settings, agent, "/bin/echo")
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	// A client cannot replace the command or the owning project/workspace.
	var request protocol.Configure
	if err = json.Unmarshal([]byte(`{"name":"Keep my draft","preparation":{"revision":1,"toolId":"`+agent+`","command":"echo injected","toolName":"Injected"},"workspace":"/other","project":"other"}`), &request); err != nil {
		t.Fatal(err)
	}
	request.Session = id
	saved, err := s.savePreparation(&request)
	if err != nil || saved.Preparation.Command != "echo configured" || saved.Preparation.ToolName != "Agent" || saved.ProjectID != project.ID || saved.Workspace != project.Workspace {
		t.Fatalf("client rewrote snapshot: %+v %v", saved, err)
	}
	for _, tool := range []string{other, ""} {
		request.Preparation.Revision = saved.Preparation.Revision
		request.Preparation.ToolID = tool
		saved, err = s.savePreparation(&request)
		if err != nil {
			t.Fatal(err)
		}
		want := "echo other"
		if tool == "" {
			want = ""
		}
		if saved.Preparation.Command != want {
			t.Fatal(saved.Preparation)
		}
	}
	request.Preparation.Revision = saved.Preparation.Revision
	request.Preparation.ToolID = "missing"
	if _, err = s.savePreparation(&request); err == nil {
		t.Fatal("accepted absent tool")
	}
	reopened, err := s.store.Session(id)
	if err != nil || reopened.ID != id || reopened.Title != "Keep my draft" || reopened.Preparation.Command != "" {
		t.Fatalf("reopening overwrote draft: %+v %v", reopened, err)
	}
	projects, err := s.store.Projects()
	if err != nil || len(projects) != 1 || projects[0].ID != project.ID {
		t.Fatal(projects, err)
	}
	listed, err := s.store.ListSessions(history.SessionFilter{Limit: 100})
	recent := listed.Sessions
	if err != nil || len(recent) != 9 { // Eight project drafts and the composer fixture.
		t.Fatal("drafts missing from session list", recent, err)
	}
	for _, item := range recent {
		if seen[item.ID] && (item.Preparation == nil || item.Preparation.State != "draft" || item.Run != nil) {
			t.Fatal("draft was launched", item)
		}
	}
}

// installTool installs an external plugin with sessions, turns its tool on, and returns
// the settings and the ID of the tool. The startup command of the tool is program with
// args.
func installTool(t *testing.T, store *history.Store, name, program string, args ...string) (history.Settings, string) {
	t.Helper()
	session := map[string]any{}
	if len(args) > 0 {
		session["args"] = args
	}
	data, err := json.Marshal(map[string]any{"apiVersion": 3, "id": "test/" + strings.ReplaceAll(strings.ToLower(name), " ", "-"), "name": name, "program": program, "terminal": session})
	if err != nil {
		t.Fatal(err)
	}
	m, err := plugin.ParseManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	settings, _, err := store.AddPlugin(m, true, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range settings.Tools {
		if tool.Type == string(m.ID) {
			return settings, tool.ID
		}
	}
	t.Fatal("the plugin has no tool", m.ID)
	return settings, ""
}

// setToolPath sets the CLI path of the tool with the ID id. A save then changes its
// command.
func setToolPath(settings history.Settings, id, path string) {
	for i := range settings.Tools {
		if settings.Tools[i].ID == id {
			settings.Tools[i].Path = path
		}
	}
}

func fixtureRepository(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()
	for _, args := range [][]string{{"init", "-b", "main"}, {"config", "user.name", "Fixture"}, {"config", "user.email", "fixture@example.invalid"}} {
		if _, err := git(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "tracked.txt"), []byte("committed"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "fixture"}} {
		if _, err := git(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestPreparedSessionDefaultsAndWorktreeLifecycle(t *testing.T) {
	s, _ := composerServer(t)
	t.Setenv("SHELL", "/bin/sh")
	ctx := context.Background()
	repo := fixtureRepository(t)
	source := filepath.Join(repo, "sub")
	settings, fixture := installTool(t, s.store, "Fixture model", "echo", "hello")
	settings.DefaultTool, settings.Worktree, settings.Base = fixture, true, "HEAD"
	settings, err := s.store.SaveSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	project, err := s.addProject("Repository", source)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if session.Run != nil || !session.Preparation.Worktree || session.Preparation.Command != "echo hello" {
		t.Fatalf("preparation: %+v", session)
	}
	if _, err = os.Stat(filepath.Join(s.info.DataDir, "worktrees")); !os.IsNotExist(err) {
		t.Fatal("created checkout before start", err)
	}
	_, err = s.composer(session.ID, &protocol.Draft{Text: "unsent message"})
	if err != nil {
		t.Fatal(err)
	}
	setToolPath(settings, fixture, "/bin/echo")
	if _, err = s.store.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(source, "tracked.txt"), []byte("local changes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(source, "untracked.txt"), []byte("local file"), 0600); err != nil {
		t.Fatal(err)
	}
	// A user title does not stop the launch from recording the derived title.
	if session, err = s.store.SavePreparation(session.ID, "Named by user", *session.Preparation); err != nil {
		t.Fatal(err)
	}
	launched, run, err := s.launchPrepared(ctx, session.ID, session.Preparation.Revision, 0, protocol.Size{Rows: 24, Cols: 80}, false)
	if err != nil {
		t.Fatal(err)
	}
	if stored, err := s.store.Session(session.ID); err != nil || stored.Title != "Named by user" || stored.AutoTitle != "Fixture model · sub" || run.Title != "Named by user" {
		t.Fatalf("launch titles: %+v, run title %q, %v", stored, run.Title, err)
	}
	w := launched.Worktree
	if w == nil || !regexp.MustCompile(`/worktrees/\d{8}-\d{6}-[a-f0-9]{8}$`).MatchString(w.Path) || run.Workspace != filepath.Join(w.Path, "sub") || run.Command != "echo hello" {
		t.Fatalf("launch: %+v %+v", launched, run)
	}
	data, err := os.ReadFile(filepath.Join(run.Workspace, "tracked.txt"))
	if err != nil || string(data) != "committed" {
		t.Fatal(string(data), err)
	}
	if _, err = os.Stat(filepath.Join(run.Workspace, "untracked.txt")); !os.IsNotExist(err) {
		t.Fatal("copied uncommitted file")
	}
	if _, _, err = s.launchPrepared(ctx, session.ID, session.Preparation.Revision, 0, run.Size, false); err == nil {
		t.Fatal("started twice")
	}
	state, err := s.composer(session.ID, nil)
	if err != nil || state.Draft.Text != "unsent message" {
		t.Fatal(state, err)
	}
	dirty := filepath.Join(w.Path, "untracked")
	if err = os.WriteFile(dirty, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.removeWorktree(ctx, session.ID); err == nil {
		t.Fatal("removed dirty checkout")
	}
	if err = os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	if _, err = git(ctx, w.Path, "config", "core.excludesFile", filepath.Join(repo, "ignored-patterns")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(repo, "ignored-patterns"), []byte("ignored\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(w.Path, "ignored"), []byte("keep ignored"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.removeWorktree(ctx, session.ID); err == nil {
		t.Fatal("removed ignored file")
	}
	if err = os.Remove(filepath.Join(w.Path, "ignored")); err != nil {
		t.Fatal(err)
	}
	s.sessions = map[history.SessionID]*runningSession{session.ID: {id: session.ID}}
	if err = s.removeWorktree(ctx, session.ID); err == nil {
		t.Fatal("removed active workspace")
	}
	delete(s.sessions, session.ID)
	if _, err = git(ctx, w.Path, "checkout", "--detach"); err != nil {
		t.Fatal(err)
	}
	if err = s.removeWorktree(ctx, session.ID); err == nil {
		t.Fatal("removed detached checkout")
	}
	if _, err = git(ctx, w.Path, "checkout", w.Branch); err != nil {
		t.Fatal(err)
	}
	if err = s.store.RemoveProject(project.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.removeWorktree(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = git(ctx, repo, "rev-parse", "--verify", w.Branch); err != nil {
		t.Fatal("removed branch", err)
	}
	persisted, err := s.store.Session(session.ID)
	if err != nil || persisted.Worktree.State != "removed" || persisted.ProjectID != "" {
		t.Fatal(persisted, err)
	}
}

func TestPreparationConflictsAndInterruptedCreation(t *testing.T) {
	s, _ := composerServer(t)
	ctx := context.Background()
	project, err := s.addProject("Draft", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	original := *session.Preparation
	changed := protocol.PreparationConfig{Revision: original.Revision, Base: "HEAD"}
	request := &protocol.Configure{Session: session.ID, Preparation: &changed, Name: "Saved name"}
	saved, err := s.savePreparation(request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.savePreparation(request); err == nil {
		t.Fatal("overwrote concurrent edit")
	}
	if _, _, err = s.launchPrepared(ctx, session.ID, original.Revision, 0, protocol.Size{Rows: 24, Cols: 80}, false); err == nil {
		t.Fatal("launched stale config")
	}
	if err = s.store.SetPreparationState(session.ID, saved.Preparation.Revision, "draft", "creating"); err != nil {
		t.Fatal(err)
	}
	if err = s.store.MarkInterrupted(); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.store.Session(session.ID)
	if err != nil || recovered.Preparation.State != "interrupted" {
		t.Fatal(recovered, err)
	}
	if _, _, err = s.launchPrepared(ctx, session.ID, saved.Preparation.Revision, 0, protocol.Size{Rows: 24, Cols: 80}, false); err == nil {
		t.Fatal("replayed uncertain launch")
	}
}

func TestGitCapabilityLinkedCheckoutAndInvalidBase(t *testing.T) {
	s, _ := composerServer(t)
	t.Setenv("SHELL", "/bin/sh")
	ctx := context.Background()
	repo := fixtureRepository(t)
	project, err := s.addProject("Git", repo)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.prepareProject(ctx, project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	p := *session.Preparation
	p.Worktree = true
	p.Base = "--not-a-ref"
	session, err = s.store.SavePreparation(session.ID, session.Title, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.launchPrepared(ctx, session.ID, session.Preparation.Revision, 0, protocol.Size{Rows: 24, Cols: 80}, false); err == nil {
		t.Fatal("accepted invalid base")
	}
	current, err := s.store.Session(session.ID)
	if err != nil || current.Preparation.State != "draft" {
		t.Fatal(current, err)
	}
	p = *current.Preparation
	p.Base = "HEAD"
	session, err = s.store.SavePreparation(session.ID, session.Title, p)
	if err != nil {
		t.Fatal(err)
	}
	launched, _, err := s.launchPrepared(ctx, session.ID, session.Preparation.Revision, 0, protocol.Size{Rows: 24, Cols: 80}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !inspectRepository(ctx, launched.Worktree.Path).Available {
		t.Fatal("linked checkout not detected")
	}
	if inspectRepository(ctx, t.TempDir()).Available {
		t.Fatal("non-Git folder accepted")
	}
	if err = s.removeWorktree(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(launched.Worktree.Branch, "bbflow/") {
		t.Fatal(launched.Worktree)
	}
}
