package history

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3/driver"
)

const (
	// Format 3 shipped in v0.0.1 and is the oldest schema in repository history.
	oldestSchemaVersion = 3
	schemaVersion       = 47
)

// Keep released scripts unchanged. For each schema or durable data format change, add
// the next numbered script. Increase schemaVersion.
//
//go:embed migrations/*.sql
var migrations embed.FS

// The first repairs wrap the JSON subqueries of released scripts in json(...). Since SQLite
// 3.54.1, a subquery value loses its JSON type, so the unchanged scripts would store an
// array as a string. Keep the released files unchanged.
var scriptRepairs = []struct {
	format   int
	from, to string
}{
	{9, "json_set(data, '$.tools', (\n    SELECT json_group_array(", "json_set(data, '$.tools', json((\n    SELECT json_group_array("},
	{9, "AS tool\n))\nWHERE id = 1", "AS tool\n)))\nWHERE id = 1"},
	{17, "json_set(data, '$.tools', (\n  SELECT json_group_array(json(tool)) FROM (", "json_set(data, '$.tools', json((\n  SELECT json_group_array(json(tool)) FROM ("},
	{17, "FROM json_each(data, '$.tools') ORDER BY key))) WHERE id=1;", "FROM json_each(data, '$.tools') ORDER BY key)))) WHERE id=1;"},
	{17, "  '$.tools', (\n    SELECT json_group_array(json(tool)) FROM (", "  '$.tools', json((\n    SELECT json_group_array(json(tool)) FROM ("},
	{17, "ORDER BY tier, position)),\n", "ORDER BY tier, position))),\n"},
	// Keep the old attachment rows until format 46 can stream their bytes.
	// The intermediate chat migration only reads start events.
	{38, "text,quiet FROM old_events\n  WHERE kind NOT IN", "text,quiet FROM old_events\n  WHERE kind <> 'attachment' AND kind NOT IN"},
	{38, "DROP TABLE old_events;", ""},
}

// migrationScript returns the script of a format with its repairs.
func migrationScript(format int) (string, error) {
	data, err := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", format))
	if err != nil {
		return "", fmt.Errorf("read history migration %d: %w", format, err)
	}
	return repairScript(format, string(data))
}

// repairScript applies the repairs of a format. A checkout can have CRLF line
// endings, so the repairs use the line ending of the script.
func repairScript(format int, script string) (string, error) {
	lineEnd := "\n"
	if strings.Contains(script, "\r\n") {
		lineEnd = "\r\n"
	}
	for _, repair := range scriptRepairs {
		if repair.format != format {
			continue
		}
		from := strings.ReplaceAll(repair.from, "\n", lineEnd)
		if strings.Count(script, from) != 1 {
			return "", fmt.Errorf("read history migration %d: the script does not contain the text of a repair exactly once", format)
		}
		script = strings.Replace(script, from, strings.ReplaceAll(repair.to, "\n", lineEnd), 1)
	}
	return script, nil
}

func initialize(db *sql.DB) error {
	if err := migrate(db); err != nil {
		return err
	}
	return enableWAL(db)
}

func migrate(db *sql.DB) error {
	return migrateTo(db, schemaVersion)
}

// migrateTo applies the migrations up to the target format. Only a test gives an
// earlier target: it makes a database of the previous format.
func migrateTo(db *sql.DB, target int) error {
	ctx := context.Background()
	// Pin the transaction and connection settings to the same connection.
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Serialize version reads, new database creation, and upgrades. A second opener sees
	// the committed version and skips completed migrations.
	if _, err = conn.ExecContext(ctx, "PRAGMA busy_timeout=5000; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON; BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin history migration: %w", err)
	}
	defer conn.ExecContext(ctx, "ROLLBACK")
	var version int
	if err = conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion {
		return fmt.Errorf("history format %d is newer than this build supports (%d); use a newer bbflow executable; database was not changed", version, schemaVersion)
	}
	if version != 0 && version < oldestSchemaVersion {
		return fmt.Errorf("unsupported history format %d; supported formats are %d through %d; database was not changed", version, oldestSchemaVersion, schemaVersion)
	}
	if version == 0 {
		var objects int
		if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*'").Scan(&objects); err != nil {
			return err
		}
		if objects != 0 {
			return errors.New("unrecognized unversioned history database; database was not changed")
		}
	}
	next := version + 1
	if version == 0 {
		next = oldestSchemaVersion
	}
	for ; next <= target; next++ {
		script, err := migrationScript(next)
		if err != nil {
			return err
		}
		if next == 46 {
			script, err = migrateSessionData(ctx, conn, script, version < 38)
		}
		if err == nil {
			_, err = conn.ExecContext(ctx, script)
		}
		if err != nil {
			return fmt.Errorf("apply history migration %d (upgrade rolled back): %w", next, err)
		}
		if next == 41 {
			if err = migrateManifests(ctx, conn); err != nil {
				return fmt.Errorf("upgrade saved plugins (upgrade rolled back): %w", err)
			}
		}
		if _, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", next)); err != nil {
			return fmt.Errorf("record history migration %d: %w", next, err)
		}
	}
	if version == 0 && target == schemaVersion {
		// A new database selects Use worktree for new drafts. The released migrations keep
		// the earlier default, so an upgrade keeps the saved choice of the user.
		if _, err = conn.ExecContext(ctx, "UPDATE settings SET use_worktree=1 WHERE id=1 AND revision=0"); err != nil {
			return fmt.Errorf("set new history defaults: %w", err)
		}
	}
	if target == schemaVersion {
		if err = checkSchema(ctx, conn); err != nil {
			return fmt.Errorf("validate history schema (upgrade rolled back): %w", err)
		}
	}
	if version != schemaVersion {
		// Check references before committing any schema or version changes.
		rows, err := conn.QueryContext(ctx, "PRAGMA foreign_key_check")
		if err != nil {
			return err
		}
		invalid := rows.Next()
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if invalid {
			return errors.New("history migration found invalid foreign keys; upgrade rolled back")
		}
	}
	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("commit history migration: %w", err)
	}
	return nil
}

// SQLite can run out of memory when one statement copies several large files
// in WAL mode. Stream each large blob before the migration drops the source.
func migrateSessionData(ctx context.Context, conn *sql.Conn, script string, fromOldEvents bool) (string, error) {
	setup, finish, ok := strings.Cut(script, "-- Copy large blobs here.")
	if !ok {
		return "", errors.New("missing blob copy step")
	}
	if _, err := conn.ExecContext(ctx, setup); err != nil {
		return "", err
	}
	source := "session_event_data"
	if fromOldEvents {
		source = "old_events"
		if _, err := conn.ExecContext(ctx, "INSERT INTO temp.large_session_blobs SELECT seq FROM old_events WHERE kind='attachment'"); err != nil {
			return "", err
		}
		finish += "\nDROP TABLE old_events;"
	}
	rows, err := conn.QueryContext(ctx, "SELECT seq FROM temp.large_session_blobs")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var seq int64
		if err := rows.Scan(&seq); err != nil {
			return "", err
		}
		if _, err := conn.ExecContext(ctx, `INSERT INTO new_session_event_data
			SELECT seq,text,quiet,zeroblob(octet_length(data)) FROM `+source+` WHERE seq=?`, seq); err != nil {
			return "", err
		}
		err := conn.Raw(func(raw any) error {
			db := raw.(driver.Conn).Raw()
			src, err := db.OpenBlob("main", source, "data", seq, false)
			if err != nil {
				return err
			}
			defer src.Close()
			dst, err := db.OpenBlob("main", "new_session_event_data", "data", seq, true)
			if err != nil {
				return err
			}
			_, err = src.WriteTo(dst)
			return errors.Join(err, dst.Close())
		})
		if err != nil {
			return "", err
		}
	}
	return finish, rows.Err()
}
