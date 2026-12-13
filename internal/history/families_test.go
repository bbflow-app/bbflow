package history

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// familyStore has two projects. In "Work", "Parent" has the sub-sessions "Reviewer" and
// "Docs". "Solo" and "Older" are top-level sessions. "Other" is in "Elsewhere".
type familyStore struct {
	*Store
	work, elsewhere Project
	ids             map[string]SessionID
}

func newFamilyStore(t *testing.T) *familyStore {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	f := &familyStore{Store: s, ids: map[string]SessionID{}}
	if f.work, err = s.CreateProject("Work", "/work"); err != nil {
		t.Fatal(err)
	}
	if f.elsewhere, err = s.CreateProject("Elsewhere", "/elsewhere"); err != nil {
		t.Fatal(err)
	}
	add := func(title string, project Project, parent string) {
		t.Helper()
		var session Session
		if parent == "" {
			session, err = s.CreatePreparation(title, project.Workspace, project.ID, Preparation{})
		} else {
			session, err = s.CreateSubPreparation(f.ids[parent], project.Workspace, project.ID, Preparation{})
			if err == nil {
				err = s.RenameSession(session.ID, title)
			}
		}
		if err != nil {
			t.Fatal(title, err)
		}
		f.ids[title] = session.ID
	}
	add("Older", f.work, "")
	add("Parent", f.work, "")
	add("Reviewer", f.work, "Parent")
	add("Solo", f.work, "")
	add("Docs", f.work, "Parent")
	add("Other", f.elsewhere, "")
	return f
}

// touch gives a session a recency event at a time: an input in a new run that ended.
func (f *familyStore) touch(t *testing.T, title, created string) {
	t.Helper()
	run, err := f.NewRun(f.ids[title])
	if err == nil {
		_, err = f.Append(run.SessionID, run.ID, "input", []byte("x"), "")
	}
	if err == nil {
		_, err = f.db.Exec("UPDATE runs SET status='exited',started=?,ended=?,recency=? WHERE id=?", created, created, created, run.ID)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// list returns the titles of a page. A context row has a "~" prefix. A sub-session has
// a "-" prefix.
func (f *familyStore) list(t *testing.T, filter SessionFilter) ([]string, []string) {
	t.Helper()
	page, err := f.ListSessions(filter)
	if err != nil {
		t.Fatal(err)
	}
	titles := []string{}
	for _, item := range page.Sessions {
		title := item.Title
		if item.ParentID != "" {
			if item.ParentID != f.ids[strings.TrimLeft(titles[len(titles)-1], "~-")] && !strings.HasPrefix(titles[len(titles)-1], "-") {
				t.Fatalf("sub-session %s does not follow its parent: %v", title, titles)
			}
			title = "-" + title
		}
		if item.Context {
			title = "~" + title
		}
		titles = append(titles, title)
	}
	return titles, page.More
}

func TestFamiliesListTogetherAndPageAsOne(t *testing.T) {
	f := newFamilyStore(t)
	if _, err := f.db.Exec("UPDATE sessions SET created='2026-01-01T00:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	f.touch(t, "Older", "2026-01-02T00:00:00Z")
	f.touch(t, "Solo", "2026-01-03T00:00:00Z")
	f.touch(t, "Parent", "2026-01-04T00:00:00Z")
	// The recency of a sub-session moves its family. The sub-sessions keep their
	// creation order.
	titles, more := f.list(t, SessionFilter{Groups: []string{string(f.work.ID)}})
	if want := []string{"Parent", "-Reviewer", "-Docs", "Solo", "Older"}; !reflect.DeepEqual(titles, want) || len(more) != 0 {
		t.Fatal(titles, more)
	}
	f.touch(t, "Solo", "2026-01-05T00:00:00Z")
	f.touch(t, "Docs", "2026-01-06T00:00:00Z")
	titles, _ = f.list(t, SessionFilter{Groups: []string{string(f.work.ID)}})
	if want := []string{"Parent", "-Reviewer", "-Docs", "Solo", "Older"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
	f.touch(t, "Older", "2026-01-07T00:00:00Z")
	// The limit and the offset count families, not sessions.
	titles, more = f.list(t, SessionFilter{Limit: 1, Groups: []string{string(f.work.ID)}})
	if want := []string{"Older"}; !reflect.DeepEqual(titles, want) || !reflect.DeepEqual(more, []string{string(f.work.ID)}) {
		t.Fatal(titles, more)
	}
	titles, more = f.list(t, SessionFilter{Limit: 1, Groups: []string{string(f.work.ID)}, Offset: 1})
	if want := []string{"Parent", "-Reviewer", "-Docs"}; !reflect.DeepEqual(titles, want) || !reflect.DeepEqual(more, []string{string(f.work.ID)}) {
		t.Fatal(titles, more)
	}
	titles, more = f.list(t, SessionFilter{Limit: 2, Groups: []string{string(f.work.ID)}, Offset: 1})
	if want := []string{"Parent", "-Reviewer", "-Docs", "Solo"}; !reflect.DeepEqual(titles, want) || len(more) != 0 {
		t.Fatal(titles, more)
	}
	// An included sub-session brings its whole family outside the limit.
	titles, _ = f.list(t, SessionFilter{Limit: 1, Groups: []string{string(f.work.ID)}, Include: f.ids["Reviewer"]})
	if want := []string{"Older", "Parent", "-Reviewer", "-Docs"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
	// Groups stay separate.
	titles, _ = f.list(t, SessionFilter{Groups: []string{string(f.elsewhere.ID)}})
	if want := []string{"Other"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
}

func TestFamilySearchShowsParentAsContext(t *testing.T) {
	f := newFamilyStore(t)
	// A match of a sub-session shows its parent as context.
	titles, _ := f.list(t, SessionFilter{Query: "review"})
	if want := []string{"~Parent", "-Reviewer"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
	// A match of the parent shows the whole family.
	titles, _ = f.list(t, SessionFilter{Query: "parent"})
	if want := []string{"Parent", "-Reviewer", "-Docs"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
	// Sub-session titles are not inherited. "Docs" matches only itself.
	titles, _ = f.list(t, SessionFilter{Query: "doc"})
	if want := []string{"~Parent", "-Docs"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
}

func TestFamilyArchive(t *testing.T) {
	f := newFamilyStore(t)
	// Archive of a sub-session changes only that session. The archived list shows its
	// parent as context.
	ids, err := f.SetSessionArchived(f.ids["Reviewer"], true, nil, nil)
	if err != nil || !reflect.DeepEqual(ids, []SessionID{f.ids["Reviewer"]}) {
		t.Fatal(ids, err)
	}
	// "Docs" is newer than "Solo", so its family comes first.
	titles, _ := f.list(t, SessionFilter{Groups: []string{string(f.work.ID)}})
	if want := []string{"Parent", "-Docs", "Solo", "Older"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
	titles, _ = f.list(t, SessionFilter{Archived: true})
	if want := []string{"~Parent", "-Reviewer"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
	// A search for the context parent in the archived list finds its archived sub-sessions.
	titles, _ = f.list(t, SessionFilter{Archived: true, Query: "parent"})
	if want := []string{"~Parent", "-Reviewer"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
	// A live member blocks the archive of the family.
	live := func(id SessionID) bool { return id == f.ids["Docs"] }
	if _, err = f.SetSessionArchived(f.ids["Parent"], true, live, []SessionID{f.ids["Docs"]}); err == nil || !strings.Contains(err.Error(), "every session of this family") {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE preparations SET state='creating' WHERE session_id=?", f.ids["Docs"]); err != nil {
		t.Fatal(err)
	}
	if _, err = f.SetSessionArchived(f.ids["Parent"], true, nil, []SessionID{f.ids["Docs"]}); err == nil || err == ErrFamilyChanged {
		t.Fatal("archived a family with an unfinished launch claim", err)
	}
	if _, err = f.db.Exec("UPDATE preparations SET state='draft' WHERE session_id=?", f.ids["Docs"]); err != nil {
		t.Fatal(err)
	}
	// A family archive checks the sub-sessions that the user confirmed. An archived
	// sub-session is not a member of the archive.
	for _, members := range [][]SessionID{nil, {}, {f.ids["Docs"], f.ids["Reviewer"]}, {f.ids["Reviewer"]}} {
		if _, err = f.SetSessionArchived(f.ids["Parent"], true, nil, members); err != ErrFamilyChanged {
			t.Fatal(members, err)
		}
	}
	if session, err := f.Session(f.ids["Parent"]); err != nil || session.Archived {
		t.Fatal("a rejected family archive changed the parent", session, err)
	}
	// Archive of the parent archives the family.
	ids, err = f.SetSessionArchived(f.ids["Parent"], true, nil, []SessionID{f.ids["Docs"]})
	if err != nil || !reflect.DeepEqual(ids, []SessionID{f.ids["Parent"], f.ids["Docs"]}) {
		t.Fatal(ids, err)
	}
	titles, _ = f.list(t, SessionFilter{Archived: true, Groups: []string{string(f.work.ID)}})
	if want := []string{"Parent", "-Reviewer", "-Docs"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
	// Restore of a sub-session also restores its parent.
	ids, err = f.SetSessionArchived(f.ids["Docs"], false, nil, nil)
	if err != nil || !reflect.DeepEqual(ids, []SessionID{f.ids["Docs"], f.ids["Parent"]}) {
		t.Fatal(ids, err)
	}
	titles, _ = f.list(t, SessionFilter{Archived: true})
	if want := []string{"~Parent", "-Reviewer"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
	// Restore of the parent restores all of its archived sub-sessions.
	if _, err = f.SetSessionArchived(f.ids["Parent"], true, nil, []SessionID{f.ids["Docs"]}); err != nil {
		t.Fatal(err)
	}
	ids, err = f.SetSessionArchived(f.ids["Parent"], false, nil, nil)
	if err != nil || !reflect.DeepEqual(ids, []SessionID{f.ids["Parent"], f.ids["Reviewer"], f.ids["Docs"]}) {
		t.Fatal(ids, err)
	}
}

// A sub-session draft needs a top-level parent in the same project that is not archived.
// Nothing changes the parent after the draft exists.
func TestSubSessionDraftRules(t *testing.T) {
	f := newFamilyStore(t)
	if _, err := f.SetSessionArchived(f.ids["Older"], true, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ parent, message string }{
		{"Reviewer", "cannot have sub-sessions"},
		{"Other", "same project"},
		{"Older", "restore the parent"},
		{"missing", "not found"},
		{"", "choose a parent"},
	} {
		parent, known := f.ids[test.parent]
		if !known {
			parent = SessionID(test.parent)
		}
		if _, err := f.CreateSubPreparation(parent, f.work.Workspace, f.work.ID, Preparation{}); err == nil || !strings.Contains(err.Error(), test.message) {
			t.Errorf("under %q: %v", test.parent, err)
		}
	}
	draft, err := f.CreateSubPreparation(f.ids["Parent"], f.work.Workspace, f.work.ID, Preparation{})
	if err != nil || draft.ParentID != f.ids["Parent"] || draft.ProjectID != f.work.ID {
		t.Fatal(draft, err)
	}
	// Project removal keeps the family together under Standalone.
	if err = f.RemoveProject(f.work.ID); err != nil {
		t.Fatal(err)
	}
	titles, _ := f.list(t, SessionFilter{Groups: []string{""}, Query: "parent"})
	if want := []string{"Parent", "-Reviewer", "-Docs", "-"}; !reflect.DeepEqual(titles, want) {
		t.Fatal(titles)
	}
}

// A fork is a top-level session with a source and a cutoff. The cutoff is the latest
// event of the archive at the fork, and later events do not change it.
func TestForkDraftRules(t *testing.T) {
	f := newFamilyStore(t)
	fails := func(reason string, source SessionID, want string) {
		t.Helper()
		if _, err := f.CreateFork(source, "", f.work.Workspace, f.work.ID, Preparation{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", reason, err)
		}
	}
	parent := f.ids["Parent"]
	fails("no source", "", "choose a session to fork")
	fails("a missing source", "missing", "session not found")
	fails("a source without a terminal", parent, "start this session before you fork it")
	run, err := f.NewRun(parent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Append(parent, run.ID, "output", []byte("before"), "before"); err != nil {
		t.Fatal(err)
	}
	// An event of another session also moves the cutoff, because sequences are global.
	other, err := f.Append(f.ids["Solo"], "", "draft", []byte("{}"), "")
	if err != nil {
		t.Fatal(err)
	}
	fork, err := f.CreateFork(parent, "Fork of Parent", f.work.Workspace, f.work.ID, Preparation{})
	if err != nil || fork.ForkSource != parent || fork.ForkCutoff != other.Seq || fork.ParentID != "" || fork.ProjectID != f.work.ID || fork.Title != "Fork of Parent" {
		t.Fatal(fork, err)
	}
	if _, err = f.Append(parent, run.ID, "output", []byte("after"), "after"); err != nil {
		t.Fatal(err)
	}
	stored, err := f.Session(fork.ID)
	if err != nil || stored.ForkSource != parent || stored.ForkCutoff != other.Seq || stored.Preparation == nil || stored.Preparation.State != "draft" {
		t.Fatal(stored, err)
	}
	// A sub-session can be a source. Its fork is a top-level session.
	reviewer := f.ids["Reviewer"]
	if _, err = f.NewRun(reviewer); err != nil {
		t.Fatal(err)
	}
	if sub, err := f.CreateFork(reviewer, "", f.work.Workspace, f.work.ID, Preparation{}); err != nil || sub.ParentID != "" || sub.ForkSource != reviewer {
		t.Fatal(sub, err)
	}
	// A fork that has no terminal yet cannot be a source.
	fails("a fork draft", fork.ID, "start this session before you fork it")
	solo := f.ids["Solo"]
	ended, err := f.NewRun(solo)
	if err != nil {
		t.Fatal(err)
	}
	ended.Status, ended.Ended = "stopped", Now()
	if err = f.SaveRun(ended); err != nil {
		t.Fatal(err)
	}
	if _, err = f.SetSessionArchived(solo, true, nil, nil); err != nil {
		t.Fatal(err)
	}
	fails("an archived source", solo, "restore this session before you fork it")
	// Sessions that are not forks have no source.
	if plain, err := f.Session(parent); err != nil || plain.ForkSource != "" || plain.ForkCutoff != 0 {
		t.Fatal(plain, err)
	}
}

func TestDraftsLeadEachProjectBeforePagination(t *testing.T) {
	f := newFamilyStore(t)
	// Newer runs must not push a draft onto a later page.
	f.touch(t, "Older", "2040-01-01T00:00:00Z")
	filter := SessionFilter{Groups: []string{string(f.work.ID)}, Limit: 2}
	got, more := f.list(t, filter)
	if !reflect.DeepEqual(got, []string{"Parent", "-Reviewer", "-Docs", "Solo"}) || !reflect.DeepEqual(more, filter.Groups) {
		t.Fatal(got, more)
	}
	filter.Offset = 2
	if got, more = f.list(t, filter); !reflect.DeepEqual(got, []string{"Older"}) || len(more) != 0 {
		t.Fatal(got, more)
	}
	filter = SessionFilter{Groups: []string{string(f.elsewhere.ID)}}
	if got, _ = f.list(t, filter); !reflect.DeepEqual(got, []string{"Other"}) {
		t.Fatal(got)
	}
	f.touch(t, "Parent", "2041-01-01T00:00:00Z")
	filter = SessionFilter{Groups: []string{string(f.work.ID)}}
	if got, _ = f.list(t, filter); !reflect.DeepEqual(got, []string{"Solo", "Parent", "-Reviewer", "-Docs", "Older"}) {
		t.Fatal(got)
	}
}

func TestUnpinDraftReturnsFamilyToProject(t *testing.T) {
	f := newFamilyStore(t)
	f.touch(t, "Solo", "2040-01-01T00:00:00Z")
	f.touch(t, "Older", "2041-01-01T00:00:00Z")
	filter := SessionFilter{Groups: []string{string(f.work.ID)}, Limit: 1}
	if err := f.SetSessionPinned(f.ids["Parent"], true); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.list(t, filter); !reflect.DeepEqual(got, []string{"Older"}) {
		t.Fatal(got)
	}
	if err := f.SetSessionPinned(f.ids["Parent"], false); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.list(t, filter); !reflect.DeepEqual(got, []string{"Parent", "-Reviewer", "-Docs"}) {
		t.Fatal(got)
	}
}
