-- Frozen format 37 schema. Migration 037 changes no tables or data.
-- Keep independent of the migration scripts. Synthetic data only.
CREATE TABLE projects (
    id TEXT PRIMARY KEY, name TEXT NOT NULL, workspace TEXT NOT NULL UNIQUE, created TEXT NOT NULL
);
CREATE TABLE sessions (
    id TEXT PRIMARY KEY, title TEXT NOT NULL,
    workspace TEXT NOT NULL, created TEXT NOT NULL,
    project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
    archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1)),
    auto_title TEXT NOT NULL DEFAULT '',
    parent_id TEXT REFERENCES sessions(id),
    pinned_at TEXT CHECK(pinned_at IS NULL OR (parent_id IS NULL AND archived=0)),
    fork_source TEXT REFERENCES sessions(id),
    fork_cutoff INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE runs (
    id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id),
    status TEXT NOT NULL, started TEXT NOT NULL, ended TEXT NOT NULL DEFAULT '',
    pid INTEGER NOT NULL DEFAULT 0, detail TEXT NOT NULL DEFAULT '',
    row_log INTEGER NOT NULL DEFAULT 0,
    blocks INTEGER NOT NULL DEFAULT 0,
    recency TEXT NOT NULL DEFAULT '',
    recency_seq INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE settings (id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL, data TEXT NOT NULL);
INSERT INTO settings VALUES(1,0,'{"plugins":[],"defaultTool":"","worktree":false,"base":"HEAD","tools":[{"id":"builtin-codex","name":"Codex","command":"codex --no-alt-screen","type":"codex","origin":"builtin","enabled":false,"path":"","firstMessage":"argument","profiles":[],"defaultProfile":""},{"id":"builtin-claude","name":"Claude Code","command":"claude","type":"claude","origin":"builtin","enabled":false,"path":"","firstMessage":"argument","profiles":[],"defaultProfile":""},{"id":"builtin-agy","name":"Antigravity","command":"agy","type":"agy","origin":"builtin","enabled":false,"path":"","firstMessage":"argument","profiles":[],"defaultProfile":""},{"id":"builtin-pi","name":"Pi","command":"pi --tui-mode regular","type":"pi","origin":"builtin","profiles":[],"defaultProfile":"","enabled":false,"path":"","firstMessage":"argument"}],"appearance":"system","titleTool":"none","updateCheck":true,"port":0,"remoteHost":"","remoteLogin":"","checkTools":true,"shellOff":false,"titleModel":"","titleEffort":"","remoteOn":false,"prompts":[],"promptGroups":[]}');
CREATE TABLE preparations (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id), revision INTEGER NOT NULL,
    state TEXT NOT NULL, data TEXT NOT NULL
);
CREATE TABLE worktrees (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id), path TEXT NOT NULL UNIQUE,
    repository TEXT NOT NULL, base TEXT NOT NULL, commit_id TEXT NOT NULL,
    branch TEXT NOT NULL, state TEXT NOT NULL
);
CREATE TABLE events (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL REFERENCES sessions(id), run_id TEXT NOT NULL,
    kind TEXT NOT NULL, data BLOB NOT NULL,
    text TEXT NOT NULL DEFAULT '', created TEXT NOT NULL,
    quiet INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX sessions_project ON sessions(project_id);
CREATE INDEX sessions_parent ON sessions(parent_id);
CREATE INDEX events_session ON events(session_id,seq);
CREATE INDEX events_run ON events(run_id,seq);
CREATE INDEX events_start_run ON events(run_id,seq) WHERE kind='start';
CREATE TABLE terminal_rows (
    run_id TEXT NOT NULL REFERENCES runs(id), row INTEGER NOT NULL,
    wrapped INTEGER NOT NULL DEFAULT 0 CHECK(wrapped IN (0,1)),
    text TEXT NOT NULL, seq INTEGER NOT NULL,
    PRIMARY KEY (run_id, row)
) WITHOUT ROWID;
CREATE TABLE terminal_blocks (
    run_id TEXT NOT NULL REFERENCES runs(id), first_seq INTEGER NOT NULL,
    last_seq INTEGER NOT NULL, events INTEGER NOT NULL, bytes INTEGER NOT NULL,
    meta BLOB NOT NULL, data BLOB NOT NULL,
    UNIQUE (run_id, first_seq)
);
CREATE TABLE server (id INTEGER PRIMARY KEY CHECK(id=1), port INTEGER NOT NULL CHECK(port BETWEEN 0 AND 65535));
INSERT INTO server VALUES(1,0);
PRAGMA user_version=37;
INSERT INTO projects VALUES ('project','Saved project','/missing/workspace','2026-10-01T00:00:00Z');
UPDATE server SET port=43117 WHERE id=1;
UPDATE settings SET revision=9,data='{
  "plugins":[],"appearance":"dark","titleTool":"codex","titleModel":"gpt-6-luna","titleEffort":"low","updateCheck":false,"port":50000,
  "remoteHost":"my-mac.example.ts.net","remoteLogin":"user@example.com","defaultTool":"","worktree":true,"base":"main","checkTools":false,"shellOff":false,"remoteOn":true,
  "prompts":[{"id":"review","name":"Review PR","text":"Review PR #","group":""},{"id":"checks","name":"Run checks","text":"Run make check.","group":"git"}],
  "promptGroups":[{"id":"git","name":"Git"}],
  "tools":[
    {"id":"builtin-codex","name":"Codex","command":"codex --no-alt-screen","type":"codex","origin":"builtin","enabled":true,"path":"","firstMessage":"argument","profiles":[],"defaultProfile":""},
    {"id":"claude","name":"Claude Code","command":"/opt/tools/bin/claude","type":"claude","origin":"builtin","enabled":true,"path":"/opt/tools/bin/claude","firstMessage":"argument","profiles":[],"defaultProfile":""},
    {"id":"builtin-agy","name":"Antigravity","command":"agy","type":"agy","origin":"builtin","enabled":false,"path":"","firstMessage":"argument","profiles":[],"defaultProfile":""},
    {"id":"builtin-pi","name":"Pi","command":"pi --tui-mode regular","type":"pi","origin":"builtin","profiles":[],"defaultProfile":"","enabled":false,"path":"","firstMessage":"argument"}
  ]
}' WHERE id=1;
