ALTER TABLE projects ADD COLUMN position INTEGER NOT NULL DEFAULT 0;

WITH ordered AS (
  SELECT id, row_number() OVER (ORDER BY name COLLATE NOCASE, id) - 1 AS position
  FROM projects
)
UPDATE projects SET position = ordered.position FROM ordered WHERE projects.id = ordered.id;
