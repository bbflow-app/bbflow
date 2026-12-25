CREATE TABLE artifact_files (
  artifact_id TEXT NOT NULL REFERENCES artifacts(id),
  path TEXT NOT NULL,
  data BLOB NOT NULL,
  PRIMARY KEY (artifact_id, path)
) STRICT;

INSERT INTO artifact_files SELECT id, 'index.html', html FROM artifacts;
ALTER TABLE artifacts DROP COLUMN html;
ALTER TABLE artifacts ADD COLUMN revision INTEGER NOT NULL DEFAULT 1;
