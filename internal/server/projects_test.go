package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"bbflow/internal/history"
)

func TestProjectWorkspaceResolution(t *testing.T) {
	s, _ := composerServer(t)
	t.Setenv("SHELL", "/bin/sh")
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, "repo"), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := s.addProject("", "~/repo")
	if err != nil || p.Name != "repo" {
		t.Fatalf("add project: %+v %v", p, err)
	}
	alias := filepath.Join(home, "alias")
	if err = os.Symlink(p.Workspace, alias); err != nil {
		t.Fatal(err)
	}
	if _, err = s.addProject("Alias", alias); err == nil {
		t.Fatal("accepted duplicate canonical folder")
	}
	draft, err := s.prepareProject(context.Background(), p.ID, "")
	if err != nil || draft.Workspace != p.Workspace || draft.ProjectID != p.ID {
		t.Fatalf("project preparation: %+v %v", draft, err)
	}
	for _, id := range []history.ProjectID{"", "missing"} {
		if _, err = s.prepareProject(context.Background(), id, ""); err == nil {
			t.Fatal("accepted missing project")
		}
	}
	if err = os.Remove(p.Workspace); err != nil {
		t.Fatal(err)
	}
	if _, err = s.addProject("missing", p.Workspace); err == nil {
		t.Fatal("accepted absent folder")
	}
}

func TestEditProjectFolder(t *testing.T) {
	s, _ := composerServer(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	project, err := s.addProject("Before", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.prepareProject(t.Context(), project.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.addProject("Other", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(other.Workspace, filepath.Join(home, "taken")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "relative", "~/missing", "~/taken"} {
		if err = s.editProject(project.ID, new("Rejected"), &path); err == nil {
			t.Fatalf("accepted folder %q", path)
		}
	}
	if got, err := s.store.Project(project.ID); err != nil || got != project {
		t.Fatalf("failed edit changed the project: %+v %v", got, err)
	}
	if err = os.Rename(project.Workspace, filepath.Join(home, "moved")); err != nil {
		t.Fatal(err)
	}
	// Each view edits one field. A rename still works after the old folder moves.
	if err = s.editProject(project.ID, new("After"), nil); err != nil {
		t.Fatal(err)
	}
	if err = s.editProject(project.ID, nil, new("~/moved")); err != nil {
		t.Fatal(err)
	}
	moved, err := filepath.EvalSymlinks(filepath.Join(home, "moved"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.store.Project(project.ID)
	if err != nil || got.Name != "After" || got.Workspace != moved || got.Created != project.Created {
		t.Fatalf("edited project: %+v %v", got, err)
	}
	saved, err := s.store.Session(draft.ID)
	if err != nil || saved.ProjectID != project.ID || saved.Workspace != project.Workspace {
		t.Fatalf("edit changed the existing draft: %+v %v", saved, err)
	}
	next, err := s.prepareProject(t.Context(), project.ID, "")
	if err != nil || next.Workspace != moved || next.ProjectID != project.ID {
		t.Fatalf("new draft: %+v %v", next, err)
	}
}
