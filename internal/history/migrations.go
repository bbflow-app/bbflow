package history

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strings"
)

const (
	// Format 3 shipped in v0.0.1 and is the oldest schema in repository history.
	oldestSchemaVersion = 3
	schemaVersion       = 44
)

// Keep released scripts unchanged. For each schema or durable data format change, add
// the next numbered script. Increase schemaVersion.
//
//go:embed migrations/*.sql
var migrations embed.FS

// subqueryRepairs wrap the JSON subqueries of released scripts in json(...). Since SQLite
// 3.54.1, a subquery value loses its JSON type, so the unchanged scripts would store an
// array as a string. Keep the released files unchanged.
var subqueryRepairs = []struct {
	format   int
	from, to string
}{
	{9, "json_set(data, '$.tools', (\n    SELECT json_group_array(", "json_set(data, '$.tools', json((\n    SELECT json_group_array("},
	{9, "AS tool\n))\nWHERE id = 1", "AS tool\n)))\nWHERE id = 1"},
	{17, "json_set(data, '$.tools', (\n  SELECT json_group_array(json(tool)) FROM (", "json_set(data, '$.tools', json((\n  SELECT json_group_array(json(tool)) FROM ("},
	{17, "FROM json_each(data, '$.tools') ORDER BY key))) WHERE id=1;", "FROM json_each(data, '$.tools') ORDER BY key)))) WHERE id=1;"},
	{17, "  '$.tools', (\n    SELECT json_group_array(json(tool)) FROM (", "  '$.tools', json((\n    SELECT json_group_array(json(tool)) FROM ("},
	{17, "ORDER BY tier, position)),\n", "ORDER BY tier, position))),\n"},
}

// migrationScript returns the script of a format with its subquery repairs.
func migrationScript(format int) (string, error) {
	data, err := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", format))
	if err != nil {
		return "", fmt.Errorf("read history migration %d: %w", format, err)
	}
	return repairScript(format, string(data))
}

// repairScript applies the subquery repairs of a format. A checkout can have CRLF line
// endings, so the repairs use the line ending of the script.
func repairScript(format int, script string) (string, error) {
	lineEnd := "\n"
	if strings.Contains(script, "\r\n") {
		lineEnd = "\r\n"
	}
	for _, repair := range subqueryRepairs {
		if repair.format != format {
			continue
		}
		from := strings.ReplaceAll(repair.from, "\n", lineEnd)
		if strings.Count(script, from) != 1 {
			return "", fmt.Errorf("read history migration %d: the script does not contain the text of a subquery repair exactly once", format)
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
	for ; next <= schemaVersion; next++ {
		script, err := migrationScript(next)
		if err != nil {
			return err
		}
		if _, err = conn.ExecContext(ctx, script); err != nil {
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
	if version == 0 {
		// A new database selects Use worktree for new drafts. The released migrations keep
		// the earlier default, so an upgrade keeps the saved choice of the user.
		if _, err = conn.ExecContext(ctx, "UPDATE settings SET use_worktree=1 WHERE id=1 AND revision=0"); err != nil {
			return fmt.Errorf("set new history defaults: %w", err)
		}
	}
	if err = checkSchema(ctx, conn); err != nil {
		return fmt.Errorf("validate history schema (upgrade rolled back): %w", err)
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
