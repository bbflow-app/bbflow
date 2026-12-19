package history

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A session moves up only for a recency event of one of its runs: a start, or an input
// that is not quiet. Output, run status changes, view events, quiet input, drafts, and a
// rename do not move it. A run without a recency event uses its start time, and a session
// without runs uses its creation time.
func TestSessionOrderFollowsRecencyEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if store != nil {
			store.Close()
		}
	})
	older, err := store.CreateSession("older", "/tmp", "")
	if err != nil {
		t.Fatal(err)
	}
	newer, err := store.CreateSession("newer", "/tmp", "")
	if err != nil {
		t.Fatal(err)
	}
	// Fixed times for the creation of the sessions and the start of the runs, before the
	// times of the events. Thus no two of them share a millisecond.
	const olderCreated, newerCreated = "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z"
	const olderStarted, newerStarted = "2026-01-03T00:00:00Z", "2026-01-04T00:00:00Z"
	for id, created := range map[SessionID]string{older.ID: olderCreated, newer.ID: newerCreated} {
		if _, err = store.db.Exec("UPDATE sessions SET created=? WHERE id=?", created, id); err != nil {
			t.Fatal(err)
		}
	}
	newRun := func(id SessionID, started string) *Run {
		t.Helper()
		run, err := store.NewRun(id)
		if err == nil {
			_, err = store.db.Exec("UPDATE runs SET started=? WHERE id=?", started, run.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	record := func(add func(sid SessionID, rid RunID, kind EventKind, data []byte, text string) (Event, error), run *Run, kind EventKind) Event {
		t.Helper()
		event, err := add(run.SessionID, run.ID, kind, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return event
	}
	first := func(reason string, id SessionID, updated string) {
		t.Helper()
		listed, err := store.ListSessions(SessionFilter{Limit: 2})
		items := listed.Sessions
		if err != nil || len(items) != 2 || items[0].ID != id || items[0].Updated != updated {
			t.Fatalf("%s: list = %+v, %v; want %s first at %s", reason, items, err, id, updated)
		}
	}
	if _, err = store.Append(older.ID, "", "draft", nil, ""); err != nil {
		t.Fatal(err)
	}
	first("a draft", newer.ID, newerCreated)
	olderRun := newRun(older.ID, olderStarted)
	first("a run without a recency event", older.ID, olderStarted)
	newerRun := newRun(newer.ID, newerStarted)
	first("a later run without a recency event", newer.ID, newerStarted)
	start := record(store.Append, olderRun, "start")
	first("a start", older.ID, start.Created)
	for _, kind := range []EventKind{"output", "resize", "terminal-response", "terminal-screen", "notice", "run"} {
		record(store.Append, newerRun, kind)
		first("a "+string(kind)+" event", older.ID, start.Created)
	}
	record(store.AppendQuiet, newerRun, "input")
	first("a quiet input", older.ID, start.Created)
	newerRun.Status, newerRun.Ended = RunExited, Now()
	if err = store.SaveRun(newerRun); err != nil {
		t.Fatal(err)
	}
	first("the end of a run", older.ID, start.Created)
	input := record(store.Append, newerRun, "input")
	first("an input", newer.ID, input.Created)
	record(store.Append, olderRun, "output")
	if err = store.RenameSession(older.ID, "renamed"); err != nil {
		t.Fatal(err)
	}
	first("output and a rename", newer.ID, input.Created)
	// For equal times, the higher sequence of the recency event comes first.
	if _, err = store.db.Exec("UPDATE runs SET recency=?", start.Created); err != nil {
		t.Fatal(err)
	}
	first("equal times", newer.ID, start.Created)
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	if store, err = Open(path); err != nil {
		t.Fatal(err)
	}
	first("a second open", newer.ID, start.Created)
}

// The latest recency of all runs of a session gives its position and its update time.
func TestSessionRecencyUsesTheLatestRun(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	session, err := store.CreateSession("session", "/tmp", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateSession("other", "/tmp", "")
	if err != nil {
		t.Fatal(err)
	}
	firstRun, err := store.NewRun(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Append(session.ID, firstRun.ID, "start", nil, ""); err != nil {
		t.Fatal(err)
	}
	otherRun, err := store.NewRun(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Append(other.ID, otherRun.ID, "start", nil, ""); err != nil {
		t.Fatal(err)
	}
	secondRun, err := store.NewRun(session.ID)
	if err != nil {
		t.Fatal(err)
	}
	input, err := store.Append(session.ID, secondRun.ID, "input", []byte("x"), "")
	if err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListSessions(SessionFilter{Limit: 2})
	if err != nil || len(listed.Sessions) != 2 || listed.Sessions[0].ID != session.ID || listed.Sessions[0].Updated != input.Created {
		t.Fatalf("list = %+v, %v; want %s first at %s", listed.Sessions, err, session.ID, input.Created)
	}
}

// Sessions with equal times keep their creation order, newest first. Session IDs are
// random, so they cannot give a stable order.
func TestEqualSessionTimesUseCreationOrder(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var ids []SessionID
	for i := range 20 {
		session, err := store.CreateSession(fmt.Sprintf("Session %d", i), "/tmp", "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, session.ID)
	}
	if _, err = store.db.Exec("UPDATE sessions SET created='2026-01-01T00:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListSessions(SessionFilter{Limit: 100})
	items := listed.Sessions
	if err != nil || len(items) != len(ids) {
		t.Fatal(items, err)
	}
	for i, item := range items {
		if want := ids[len(ids)-1-i]; item.ID != want {
			t.Fatalf("position %d = %s; want %s", i, item.ID, want)
		}
	}
}

// Each saved project is one group. Sessions without a saved project, also after their
// project is removed, form the Standalone group "".
func TestSessionGroupLimits(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	kept, err := store.CreateProject("Kept", "/kept")
	if err != nil {
		t.Fatal(err)
	}
	removed, err := store.CreateProject("Removed", "/removed")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[ProjectID][]SessionID{} // Session IDs by group, newest first.
	for i := range 3 {
		for _, project := range []ProjectID{kept.ID, removed.ID, ""} {
			session, err := store.CreateSession(fmt.Sprintf("Session %d", i), "/tmp", project)
			if err != nil {
				t.Fatal(err)
			}
			group := project
			if group == removed.ID {
				group = ""
			}
			ids[group] = append([]SessionID{session.ID}, ids[group]...)
		}
	}
	if err = store.RemoveProject(removed.ID); err != nil {
		t.Fatal(err)
	}
	// listed returns the session IDs of a page by group, and the keys of the groups
	// that have more sessions.
	listed := func(filter SessionFilter) (map[ProjectID][]SessionID, []string) {
		t.Helper()
		page, err := store.ListSessions(filter)
		if err != nil {
			t.Fatal(err)
		}
		groups := map[ProjectID][]SessionID{}
		for _, session := range page.Sessions {
			groups[session.ProjectID] = append(groups[session.ProjectID], session.ID)
		}
		return groups, page.More
	}
	got, more := listed(SessionFilter{Limit: 2})
	if !slices.Equal(got[kept.ID], ids[kept.ID][:2]) || len(got[""]) != 2 || !slices.Equal(more, []string{"", string(kept.ID)}) {
		t.Fatal("group limit", got, more)
	}
	standalone := ""
	got, more = listed(SessionFilter{Limit: 3, Groups: []string{standalone}, Offset: 2})
	if len(got[kept.ID]) != 0 || !slices.Equal(got[""], ids[""][2:5]) || !slices.Equal(more, []string{""}) {
		t.Fatal("standalone window", got, more)
	}
	got, more = listed(SessionFilter{Limit: 3, Groups: []string{string(kept.ID)}, Offset: 1})
	if !slices.Equal(got[kept.ID], ids[kept.ID][1:]) || len(got[""]) != 0 || len(more) != 0 {
		t.Fatal("last project window", got, more)
	}
	oldest := ids[kept.ID][2]
	got, more = listed(SessionFilter{Limit: 1, Include: oldest})
	if !slices.Equal(got[kept.ID], []SessionID{ids[kept.ID][0], oldest}) || !slices.Equal(more, []string{"", string(kept.ID)}) {
		t.Fatal("included session", got, more)
	}
	// A batch of groups includes the session only when its group is in the batch.
	if got, _ = listed(SessionFilter{Limit: 1, Groups: []string{string(kept.ID)}, Include: oldest}); !slices.Equal(got[kept.ID], []SessionID{ids[kept.ID][0], oldest}) || len(got[""]) != 0 {
		t.Fatal("included session in its batch", got)
	}
	if got, _ = listed(SessionFilter{Limit: 1, Groups: []string{""}, Include: oldest}); len(got[kept.ID]) != 0 || len(got[""]) != 1 {
		t.Fatal("included session outside its batch", got)
	}
	if got, _ = listed(SessionFilter{Limit: 1, Include: oldest, Archived: true}); len(got[kept.ID]) != 0 {
		t.Fatal("included session outside the archive filter", got)
	}
}

// Each reply holds at most MaxSessionLimit sessions. Windows of one group reach each of
// its sessions once.
func TestSessionGroupWindows(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "history.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const count = 1005
	var want []SessionID
	for i := range count {
		session, err := store.CreateSession(fmt.Sprintf("Session %d", i), "/tmp", "")
		if err != nil {
			t.Fatal(err)
		}
		want = append([]SessionID{session.ID}, want...)
	}
	standalone := ""
	var got []SessionID
	for offset := 0; ; offset += MaxSessionLimit {
		page, err := store.ListSessions(SessionFilter{Limit: MaxSessionLimit, Groups: []string{standalone}, Offset: offset})
		if err != nil || len(page.Sessions) > MaxSessionLimit || page.Totals[standalone] != count {
			t.Fatal(offset, len(page.Sessions), page.Totals, err)
		}
		for _, session := range page.Sessions {
			got = append(got, session.ID)
		}
		if len(page.More) == 0 {
			break
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("windows listed %d sessions; want %d in order", len(got), len(want))
	}
}

func TestSessionTitlesKeepUserAndDerivedValues(t *testing.T) {
	store := testStore(t)
	session, err := store.CreateSession("", "/missing/workspace", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetLaunchWorkspace(session.ID, "Shell · workspace", session.Workspace); err != nil {
		t.Fatal(err)
	}
	if err = store.SetAutoTitle(session.ID, "Fix login redirect"); err != nil {
		t.Fatal(err)
	}
	if err = store.SetAutoTitle("missing", "Other"); err == nil {
		t.Fatal("set a title of a missing session")
	}
	if err = store.RenameSession(session.ID, "  My name  "); err != nil {
		t.Fatal(err)
	}
	got, err := store.Session(session.ID)
	if err != nil || got.Title != "My name" || got.AutoTitle != "Fix login redirect" || got.DisplayTitle() != "My name" {
		t.Fatalf("session: %+v, %v", got, err)
	}
	// Search matches both titles.
	for _, query := range []string{"my name", "LOGIN"} {
		page, err := store.ListSessions(SessionFilter{Query: query})
		if err != nil || len(page.Sessions) != 1 || page.Sessions[0].AutoTitle != "Fix login redirect" {
			t.Fatalf("search %q: %+v, %v", query, page, err)
		}
	}
	if err = store.RenameSession(session.ID, ""); err != nil {
		t.Fatal(err)
	}
	if got, err = store.Session(session.ID); err != nil || got.DisplayTitle() != "Fix login redirect" {
		t.Fatalf("cleared session: %+v, %v", got, err)
	}
}

// Only SetTitleTool changes the title tool. A settings save keeps it, and its revision
// check rejects a save from before a title tool change.
func TestTitleToolSettings(t *testing.T) {
	store := testStore(t)
	settings, err := store.Settings()
	if err != nil || settings.TitleTool != "none" {
		t.Fatalf("default title tool: %+v, %v", settings, err)
	}
	// choose saves a title tool from the current choice.
	choose := func(tool string) (Settings, error) {
		t.Helper()
		current, err := store.Settings()
		if err != nil {
			t.Fatal(err)
		}
		return store.SetTitleTool(TitleChoice{Tool: tool}, current.Choice())
	}
	reg, err := settings.Registry()
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range TitleToolsFor(reg) {
		saved, err := choose(tool)
		if err != nil || saved.TitleTool != tool || saved.Revision != settings.Revision+1 {
			t.Fatalf("set %s: %+v, %v", tool, saved, err)
		}
		settings = saved
	}
	for _, tool := range []string{"", "claude -p", "custom"} {
		if _, err = choose(tool); err == nil || !strings.Contains(err.Error(), "none, codex, claude, pi, apple") || strings.Contains(err.Error(), "custom") {
			t.Fatalf("set %q: %v", tool, err)
		}
	}
	if after, err := store.Settings(); err != nil || after.Revision != settings.Revision {
		t.Fatalf("a rejected title tool saved settings: %+v, %v", after, err)
	}

	// A change from an earlier title choice saves nothing, so a test that ends late does
	// not undo a later change. A change of another setting does not block it.
	earlier := settings.Choice()
	if _, err = choose("codex"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SetTitleTool(TitleChoice{Tool: "claude"}, earlier); !errors.Is(err, ErrTitleChanged) {
		t.Fatalf("a change from an earlier choice: %v", err)
	}
	from := TitleChoice{Tool: "codex"}
	current, _ := store.Settings()
	current.Appearance = "light"
	if _, err = store.SaveSettings(current); err != nil {
		t.Fatal(err)
	}
	if settings, err = store.SetTitleTool(TitleChoice{Tool: "none"}, from); err != nil || settings.TitleTool != "none" || settings.Appearance != "light" {
		t.Fatalf("a change after another setting saved: %+v, %v", settings, err)
	}

	// A settings save does not change the title tool, also with another value.
	settings.TitleTool = "claude"
	settings.Appearance = "dark"
	if settings, err = store.SaveSettings(settings); err != nil || settings.TitleTool != "none" || settings.Appearance != "dark" {
		t.Fatalf("a settings save changed the title tool: %+v, %v", settings, err)
	}
	stale := settings
	if _, err = choose("codex"); err != nil {
		t.Fatal(err)
	}
	stale.Appearance = "light"
	if _, err = store.SaveSettings(stale); err == nil || !strings.Contains(err.Error(), "settings changed") {
		t.Fatalf("a save from before the title tool change: %v", err)
	}
	if saved, err := store.Settings(); err != nil || saved.TitleTool != "codex" || saved.Appearance != "dark" {
		t.Fatalf("settings after the stale save: %+v, %v", saved, err)
	}
}

// A new terminal selects the tool of the latest terminal by its recorded ID. Start
// events from bbflow 0.0.23 and earlier have no tool ID.
func TestRunToolIDReadsTheStartEvent(t *testing.T) {
	preparation := &Preparation{ToolID: "codex", ToolName: "Codex"}
	text := func(id *string) string {
		if id == nil {
			return "unknown"
		}
		return "[" + *id + "]"
	}
	for _, c := range []struct {
		start string
		first bool
		want  string
	}{
		{`{"tool":"Claude Code","toolId":"claude"}`, false, "[claude]"},
		{`{"tool":"Shell","toolId":""}`, false, "[]"},
		{`{"tool":"Shell","toolId":""}`, true, "[]"},
		// An older first run uses its preparation, and an older later run is unknown.
		{`{"tool":"Codex"}`, true, "[codex]"},
		{`{"tool":"Codex"}`, false, "unknown"},
		{``, false, "unknown"},
	} {
		if got := text(RunToolID([]byte(c.start), c.first, preparation)); got != c.want {
			t.Errorf("RunToolID(%s, first %v) = %s; want %s", c.start, c.first, got, c.want)
		}
	}
	if got := text(RunToolID([]byte(`{"tool":"Codex"}`), true, nil)); got != "unknown" {
		t.Errorf("a first run without a preparation has tool ID %s", got)
	}
}

func TestRunChoicesReadsTheStartEvent(t *testing.T) {
	preparation := &Preparation{ToolID: "claude", Model: "opus", Effort: "high", Permission: "plan"}
	text := func(c *Choices) string {
		if c == nil {
			return "unknown"
		}
		return "[" + c.Model + " " + c.Effort + " " + c.Permission + "]"
	}
	for _, c := range []struct {
		start string
		first bool
		want  string
	}{
		// Recorded choices win, also empty ones and on a first run.
		{`{"toolId":"claude","choices":{"model":"sonnet","effort":"low","permission":""}}`, true, "[sonnet low ]"},
		{`{"toolId":"claude","choices":{"model":"","effort":"","permission":""}}`, false, "[  ]"},
		// An older first run uses its preparation, and an older later run is unknown.
		{`{"toolId":"claude"}`, true, "[opus high plan]"},
		{`{"toolId":"claude"}`, false, "unknown"},
		{``, false, "unknown"},
	} {
		if got := text(RunChoices([]byte(c.start), c.first, preparation)); got != c.want {
			t.Errorf("RunChoices(%s, first %v) = %s; want %s", c.start, c.first, got, c.want)
		}
	}
	if got := text(RunChoices([]byte(`{"toolId":"claude"}`), true, nil)); got != "unknown" {
		t.Errorf("a first run without a preparation has choices %s", got)
	}
}
