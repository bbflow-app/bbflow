package history

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectsPersistAndRemovalPreservesSessionHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	project, err := s.CreateProject(" bbflow ", "/work/bbflow")
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.CreateSession("Review", project.Workspace, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.NewRun(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	projects, err := s.Projects()
	if err != nil || len(projects) != 1 || projects[0].ID != project.ID || projects[0].Name != "bbflow" {
		t.Fatalf("projects after reopen: %+v %v", projects, err)
	}
	if err = s.EditProject(project.ID, new("Renamed"), new("/moved/bbflow")); err != nil {
		t.Fatal(err)
	}
	if err = s.RenameSession(session.ID, "Investigate"); err != nil {
		t.Fatal(err)
	}
	before, err := s.Session(session.ID)
	if err != nil || before.ProjectID != project.ID || before.Workspace != project.Workspace || before.Title != "Investigate" {
		t.Fatalf("renamed session: %+v %v", before, err)
	}
	if err = s.RemoveProject(project.ID); err != nil {
		t.Fatal(err)
	}
	after, err := s.Session(session.ID)
	if err != nil || after.ProjectID != "" || after.Workspace != before.Workspace || after.Run.ID != run.ID {
		t.Fatalf("lost session on removal: %+v %v", after, err)
	}
	result, err := s.Query(context.Background(), "SELECT project_id FROM sessions")
	if err != nil || len(result.Rows) != 1 || result.Rows[0][0] != nil {
		t.Fatalf("not detached in SQL: %+v %v", result, err)
	}
	if _, err = s.CreateSession("Stale project", project.Workspace, project.ID); err == nil {
		t.Fatal("accepted a removed project")
	}
}

func TestProjectOrderAndValidation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	projects, err := s.Projects()
	if err != nil || len(projects) != 0 {
		t.Fatalf("new archive has projects: %+v %v", projects, err)
	}
	beta, err := s.CreateProject("Beta", "/work/beta")
	if err != nil {
		t.Fatal(err)
	}
	alpha, err := s.CreateProject("alpha", "/work/alpha")
	if err != nil {
		t.Fatal(err)
	}
	projects, err = s.Projects()
	if err != nil || len(projects) != 2 || projects[0].ID != beta.ID || projects[1].ID != alpha.ID {
		t.Fatalf("new project did not come last: %+v %v", projects, err)
	}
	for _, name := range []string{"", " \t ", "two\nlines"} {
		if _, err = s.CreateProject(name, "/work"); err == nil {
			t.Fatalf("accepted name %q", name)
		}
	}
	if _, err = s.CreateProject("Duplicate", "/work/beta"); err == nil {
		t.Fatal("accepted duplicate workspace")
	}
	if err = s.EditProject("missing", new("Other"), nil); err == nil {
		t.Fatal("edited nonexistent project")
	}
	if err = s.RemoveProject("missing"); err == nil {
		t.Fatal("removed nonexistent project")
	}
}

func TestProjectMoves(t *testing.T) {
	path, db := oldDatabase(t, 41)
	execSQL(t, db, `INSERT INTO projects VALUES
	 ('z','Zulu','/z','2026-10-02'), ('a','alpha','/a','2026-10-03'),
	 ('b','Beta','/b','2026-10-04');`)
	db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check := func(store *Store, want ...ProjectID) {
		t.Helper()
		list, err := store.Projects()
		if err != nil || len(list) != len(want) {
			t.Fatal(list, err)
		}
		for i, id := range want {
			if list[i].ID != id {
				t.Fatalf("projects = %+v, want %v", list, want)
			}
		}
	}
	check(s, "a", "b", "project", "z")
	for _, ids := range [][]ProjectID{{"z", "a", "b"}, {"z", "a", "b", "b"}, {"z", "a", "b", "missing"}} {
		if s.ReorderProjects(ids) == nil {
			t.Fatal("accepted an invalid order", ids)
		}
		check(s, "a", "b", "project", "z")
	}
	if err := s.ReorderProjects([]ProjectID{"z", "project", "b", "a"}); err != nil {
		t.Fatal(err)
	}
	check(s, "z", "project", "b", "a")
	if err := s.ReorderProjects([]ProjectID{"a", "project", "b", "z"}); err != nil {
		t.Fatal(err)
	}
	check(s, "a", "project", "b", "z")
	if err := s.RemoveProject("b"); err != nil {
		t.Fatal(err)
	}
	if err := s.ReorderProjects([]ProjectID{"a", "z", "project"}); err != nil {
		t.Fatal(err)
	}
	if err := s.EditProject("project", new("A"), nil); err != nil {
		t.Fatal(err)
	}
	added, err := s.CreateProject("B", "/new")
	if err != nil {
		t.Fatal(err)
	}
	check(s, "a", "z", "project", added.ID)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	check(reopened, "a", "z", "project", added.ID)
}

func TestProjectPositionUpgradeRollback(t *testing.T) {
	path, db := oldDatabase(t, 41)
	execSQL(t, db, `CREATE TRIGGER fail_update BEFORE UPDATE ON projects BEGIN SELECT RAISE(ABORT,'stop'); END;`)
	before := snapshotDatabase(t, db)
	db.Close()
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("expected the position update to fail")
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}

func TestUniqueProjectNames(t *testing.T) {
	s := testStore(t)
	a, err := s.CreateProject("Backend", "/a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateProject(" backend ", "/b"); err == nil || !strings.Contains(err.Error(), "name already exists") {
		t.Fatal(err)
	}
	b, err := s.CreateProject("Web", "/b")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.EditProject(b.ID, new("BACKEND"), nil); err == nil || !strings.Contains(err.Error(), "name already exists") {
		t.Fatal(err)
	}
	if err = s.EditProject(a.ID, new("backend"), nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Project(b.ID); err != nil || got.Name != "Web" {
		t.Fatal(got, err)
	}
}

func TestProjectNameUpgrade(t *testing.T) {
	for _, version := range []int{37, 38, 39} {
		path, db := oldDatabase(t, version)
		execSQL(t, db, `INSERT INTO projects VALUES
		  ('b','saved PROJECT','/b','2026-10-02'),
		  ('c','Saved project (2)','/c','2026-10-03'),
		  ('d','Saved project','/d','2026-10-04');
		  UPDATE sessions SET project_id='b' WHERE id='active';`)
		long := strings.Repeat("界", 200)
		if _, err := db.Exec("INSERT INTO projects VALUES ('e',?,'/e','e'),('f',?,'/f','f')", long, long); err != nil {
			t.Fatal(err)
		}
		db.Close()
		for range 2 {
			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			for id, want := range map[ProjectID]string{
				"project": "Saved project",
				"b":       "saved PROJECT (3)",
				"c":       "Saved project (2)",
				"d":       "Saved project (4)",
				"e":       long,
				"f":       strings.Repeat("界", 196) + " (2)",
			} {
				if p, err := s.Project(id); err != nil || p.Name != want {
					t.Fatal(id, p, err)
				}
			}
			if session, err := s.Session("active"); err != nil || session.ProjectID != "b" {
				t.Fatal(session, err)
			}
			s.Close()
		}
	}
}

func TestProjectNameUpgradeRollback(t *testing.T) {
	path, db := oldDatabase(t, 39)
	execSQL(t, db, `INSERT INTO projects VALUES ('b','Saved project','/b','2026-10-02');
	CREATE INDEX projects_name ON projects(created);`)
	before := snapshotDatabase(t, db)
	db.Close()
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("expected a failed index creation")
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}
