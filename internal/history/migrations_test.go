package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"bbflow/internal/plugin"
)

func rawDatabase(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func execSQL(t *testing.T, db *sql.DB, statement string) {
	t.Helper()
	if _, err := db.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

// previousDatabase makes a database of the format before the current one. The
// migrations make its schema, and testdata/records.sql gives its records.
func previousDatabase(t *testing.T) (string, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "history.sqlite")
	db := rawDatabase(t, path)
	if err := migrateTo(db, schemaVersion-1); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join("testdata", "records.sql"))
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, db, string(data))
	return path, db
}

func sqlRows(t *testing.T, db *sql.DB, query string) [][]any {
	t.Helper()
	rows, err := db.Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var result [][]any
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err = rows.Scan(pointers...); err != nil {
			t.Fatal(err)
		}
		result = append(result, values)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

// Keep the original column list so added columns do not hide changed old values.
func snapshotDatabase(t *testing.T, db *sql.DB) map[string][][]any {
	t.Helper()
	result := map[string][][]any{}
	for _, query := range []string{"PRAGMA user_version", "SELECT type,name,tbl_name,sql FROM sqlite_schema ORDER BY name"} {
		result[query] = sqlRows(t, db, query)
	}
	for _, table := range sqlRows(t, db, "SELECT name,sql FROM sqlite_schema WHERE type='table' ORDER BY name") {
		name := table[0].(string)
		var columns []string
		for _, column := range sqlRows(t, db, "PRAGMA table_info("+name+")") {
			columns = append(columns, column[1].(string))
		}
		order := "rowid"
		if strings.Contains(table[1].(string), "WITHOUT ROWID") {
			order = "1,2" // The row log has no rowid. Its first two columns are its key.
		}
		query := "SELECT " + strings.Join(columns, ",") + " FROM " + name + " ORDER BY " + order
		result[query] = sqlRows(t, db, query)
	}
	return result
}

// assertSnapshot compares the rows of each table with the snapshot. With schema, it
// also compares the format and the schema.
func assertSnapshot(t *testing.T, db *sql.DB, snapshot map[string][][]any, schema bool) {
	t.Helper()
	for query, want := range snapshot {
		if !schema && (query == "PRAGMA user_version" || strings.Contains(query, "FROM sqlite_schema")) {
			continue
		}
		if got := sqlRows(t, db, query); !reflect.DeepEqual(got, want) {
			t.Fatalf("changed %s:\ngot  %#v\nwant %#v", query, got, want)
		}
	}
}

// The upgrade from the previous format keeps each record. The part about migration 47
// is for the newest migration only: replace it when you add a migration.
func TestUpgradeFromPreviousFormat(t *testing.T) {
	path, db := previousDatabase(t)
	before := snapshotDatabase(t, db)
	db.Close()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sqlRows(t, store.db, "PRAGMA user_version"); got[0][0] != int64(schemaVersion) {
		t.Fatal("wrong version", got)
	}

	// Migration 47 converts the saved manifest of apiVersion 2 and removes terminal_rows.
	const plugins = "SELECT id,position,manifest FROM external_plugins ORDER BY rowid"
	var old, converted map[string]any
	got := sqlRows(t, store.db, plugins)
	if len(got) != 1 || json.Unmarshal([]byte(before[plugins][0][2].(string)), &old) != nil || json.Unmarshal([]byte(got[0][2].(string)), &converted) != nil {
		t.Fatal("cannot read the saved manifest", got)
	}
	old["apiVersion"] = float64(plugin.CurrentAPIVersion)
	if !reflect.DeepEqual(converted, old) {
		t.Fatalf("the manifest changed:\ngot  %v\nwant %v", converted, old)
	}
	settings, err := store.Settings()
	if err != nil || len(settings.Plugins) != 1 || plugin.ValidateManifest(settings.Plugins[0], plugin.OriginExternal) != nil || settings.Plugins[0].Terminal == nil {
		t.Fatal("the converted manifest is not valid", settings.Plugins, err)
	}
	if got := sqlRows(t, store.db, "SELECT count(*) FROM sqlite_schema WHERE name='terminal_rows'"); got[0][0] != int64(0) {
		t.Fatal("kept the terminal_rows view")
	}
	delete(before, plugins)

	assertSnapshot(t, store.db, before, false)
	session, err := store.Session("saved")
	if err != nil || session.Title != "Saved café" || session.ProjectID != "project" || !session.Archived || session.Run.Status != RunExited {
		t.Fatal("cannot read the saved session", session, err)
	}
	result, err := store.Query(context.Background(), "SELECT seq FROM events WHERE text LIKE '%café%'")
	if err != nil || len(result.Rows) != 1 || result.Rows[0][0] != int64(43) {
		t.Fatal("old evidence is not searchable", result, err)
	}
	// The deleted highest sequence must never be reused after an upgrade.
	event, err := store.Append("saved", "finished", "output", []byte("new"), "new")
	if err != nil || event.Seq != 901 {
		t.Fatal("lost event sequence high-water mark", event, err)
	}
	after := snapshotDatabase(t, store.db)
	store.Close()
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	assertSnapshot(t, reopened.db, after, true)
}

// A checkout with CRLF line endings gets the same repairs as a checkout with LF.
func TestScriptRepairsMatchCRLFScripts(t *testing.T) {
	for _, format := range []int{9, 17, 38} {
		data, err := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", format))
		if err != nil {
			t.Fatal(err)
		}
		lf := strings.ReplaceAll(string(data), "\r\n", "\n")
		repaired, err := repairScript(format, lf)
		if err != nil || repaired == lf {
			t.Fatal("no repair for LF", format, err)
		}
		crlf, err := repairScript(format, strings.ReplaceAll(lf, "\n", "\r\n"))
		if err != nil || crlf != strings.ReplaceAll(repaired, "\n", "\r\n") {
			t.Fatal("wrong repair for CRLF", format, err)
		}
	}
}

// A failed upgrade changes nothing, also when the failure comes after the scripts.
func TestFailedUpgradeChangesNothing(t *testing.T) {
	for _, test := range []struct {
		name, damage, message string
		previous              bool
	}{
		// Migration 4 runs, then the script of migration 5 fails.
		{"script", "CREATE TABLE worktrees (original TEXT); INSERT INTO worktrees VALUES('keep')", "apply history migration 5", false},
		{"schema-validation", "ALTER TABLE server RENAME COLUMN port TO original", "validate history schema", true},
		{"foreign-keys", "PRAGMA foreign_keys=OFF; UPDATE runs SET session_id='missing' WHERE id='finished'", "invalid foreign keys", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var path string
			var db *sql.DB
			if test.previous {
				path, db = previousDatabase(t)
			} else {
				path = filepath.Join(t.TempDir(), "history.sqlite")
				db = rawDatabase(t, path)
				if err := migrateTo(db, oldestSchemaVersion); err != nil {
					t.Fatal(err)
				}
			}
			execSQL(t, db, test.damage)
			before := snapshotDatabase(t, db)
			db.Close()
			for range 2 {
				store, err := Open(path)
				if err == nil {
					store.Close()
					t.Fatal("accepted invalid archive")
				}
				if !strings.Contains(err.Error(), test.message) {
					t.Fatal(err)
				}
				db = rawDatabase(t, path)
				assertSnapshot(t, db, before, true)
				db.Close()
			}
		})
	}
}

func TestUnsupportedDatabasesRemainUnchanged(t *testing.T) {
	for _, test := range []struct {
		name, schema, message string
	}{
		{"prototype", "CREATE TABLE evidence (data BLOB); INSERT INTO evidence VALUES(X'0001FF'); PRAGMA user_version=2", "unsupported history format 2"},
		{"future", fmt.Sprintf("CREATE TABLE evidence (data BLOB); INSERT INTO evidence VALUES(X'0001FF'); PRAGMA user_version=%d", schemaVersion+1), "use a newer bbflow executable"},
		{"unversioned", "CREATE TABLE evidence (data BLOB); INSERT INTO evidence VALUES(X'0001FF')", "unrecognized unversioned"},
		{"view-only", "CREATE VIEW evidence AS SELECT 1", "unrecognized unversioned"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "history.sqlite")
			db := rawDatabase(t, path)
			execSQL(t, db, test.schema)
			before := snapshotDatabase(t, db)
			db.Close()
			store, err := Open(path)
			if err == nil {
				store.Close()
				t.Fatal("accepted unsupported database")
			}
			if !strings.Contains(err.Error(), test.message) {
				t.Fatal(err)
			}
			assertSnapshot(t, rawDatabase(t, path), before, true)
		})
	}
}

// Several openers give the same database as one opener.
func TestConcurrentUpgrade(t *testing.T) {
	t.Parallel()
	single, db := previousDatabase(t)
	db.Close()
	store, err := Open(single)
	if err != nil {
		t.Fatal(err)
	}
	want := snapshotDatabase(t, store.db)
	store.Close()

	path, db := previousDatabase(t)
	db.Close()
	start := make(chan struct{})
	results := make(chan error, 4)
	for range cap(results) {
		go func() {
			<-start
			store, err := Open(path)
			if err == nil {
				err = store.Close()
			}
			results <- err
		}()
	}
	close(start)
	for range cap(results) {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	assertSnapshot(t, rawDatabase(t, path), want, true)
}

func TestCurrentFormatRequiresRunIndexesWithoutChangingData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	execSQL(t, store.db, "DROP INDEX events_run")
	before := snapshotDatabase(t, store.db)
	store.Close()
	if store, err = Open(path); err == nil {
		store.Close()
		t.Fatal("accepted current format without the required index")
	}
	assertSnapshot(t, rawDatabase(t, path), before, true)
}
