-- Keep the first project with each name. Assign one suffix at a time so that
-- existing names and earlier assignments both reserve their spelling.
CREATE INDEX project_names_old ON projects(name COLLATE NOCASE);
CREATE TEMP TABLE duplicate_projects (id TEXT PRIMARY KEY, name TEXT NOT NULL);
CREATE TEMP TRIGGER rename_duplicate AFTER INSERT ON duplicate_projects
BEGIN
  UPDATE projects SET name=(
    WITH RECURSIVE suffix(n) AS (VALUES(2) UNION ALL SELECT n+1 FROM suffix),
    candidates(name) AS (
      SELECT substr(NEW.name,1,200-length(' ('||n||')'))||' ('||n||')' FROM suffix
    )
    SELECT name FROM candidates c
    WHERE NOT EXISTS (SELECT 1 FROM projects p WHERE p.name=c.name COLLATE NOCASE)
    LIMIT 1
  ) WHERE id=NEW.id;
END;

INSERT INTO duplicate_projects
  SELECT id,name FROM (
    SELECT id,name,rowid AS position,
      row_number() OVER (PARTITION BY name COLLATE NOCASE ORDER BY rowid) AS occurrence
    FROM projects
  ) WHERE occurrence>1 ORDER BY position;
DROP TABLE duplicate_projects;
DROP INDEX project_names_old;
CREATE UNIQUE INDEX projects_name ON projects(name COLLATE NOCASE);
