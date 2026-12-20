-- Frozen format 45 schema and synthetic records.
PRAGMA user_version=45;
CREATE TABLE artifacts (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id),
  html BLOB NOT NULL
) STRICT;
CREATE TABLE diff_bases (
  session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
  base TEXT NOT NULL
) STRICT;
CREATE TABLE chat_denials (
  run_id TEXT NOT NULL REFERENCES chat_turns(run_id),
  position INTEGER NOT NULL,
  text TEXT NOT NULL,
  step_position INTEGER,
  FOREIGN KEY (run_id,step_position) REFERENCES chat_steps(run_id,position),
  PRIMARY KEY (run_id,position)
) STRICT;
CREATE TABLE chat_io (
  seq INTEGER PRIMARY KEY REFERENCES event_log(seq) ON DELETE CASCADE,
  data BLOB NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  quiet INTEGER NOT NULL DEFAULT 0 CHECK (quiet IN (0,1))
) STRICT;
CREATE TABLE chat_steps (
  run_id TEXT NOT NULL REFERENCES chat_turns(run_id),
  position INTEGER NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('thinking','text','tool')),
  text TEXT NOT NULL,
  name TEXT NOT NULL,
  input TEXT NOT NULL,
  output TEXT NOT NULL,
  started TEXT NOT NULL,
  ended TEXT NOT NULL,
  duration_ms INTEGER NOT NULL,
  done INTEGER NOT NULL CHECK (done IN (0,1)),
  error INTEGER NOT NULL CHECK (error IN (0,1)),
  PRIMARY KEY (run_id,position)
) STRICT;
CREATE TABLE chat_turns (
  run_id TEXT PRIMARY KEY REFERENCES runs(id),
  protocol TEXT CHECK (protocol IN ('print','acp','pty')),
  tool_id TEXT,
  tool_name TEXT,
  model TEXT,
  effort TEXT,
  permission TEXT,
  message_seq INTEGER UNIQUE REFERENCES session_event_data(seq),
  -- Older turns infer the message from neighboring runs when the server reads them.
  message_source TEXT NOT NULL CHECK (message_source IN ('legacy','recorded')),
  -- Only the fields below and the ordered children come from parsing.
  parsed_through_seq INTEGER,
  parser_version INTEGER,
  native_session_id TEXT,
  has_result INTEGER CHECK (has_result IN (0,1)),
  reply TEXT,
  reply_error INTEGER CHECK (reply_error IN (0,1)),
  problem TEXT,
  duration_ms INTEGER
) STRICT;
CREATE TABLE event_log (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL REFERENCES sessions(id),
  -- A session event has an empty run ID. Earlier formats also allow unknown IDs.
  run_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  created TEXT NOT NULL
) STRICT;
CREATE TABLE external_plugins (
  id TEXT PRIMARY KEY,
  position INTEGER NOT NULL UNIQUE,
  manifest TEXT NOT NULL CHECK (json_valid(manifest) AND json_extract(manifest,'$.id') IS id)
) STRICT;
CREATE TABLE preparations (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id), revision INTEGER NOT NULL,
    state TEXT NOT NULL, data TEXT NOT NULL
);
CREATE TABLE projects (
    id TEXT PRIMARY KEY, name TEXT NOT NULL, workspace TEXT NOT NULL UNIQUE, created TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE prompt_groups (
  id TEXT PRIMARY KEY,
  position INTEGER NOT NULL UNIQUE,
  name TEXT NOT NULL
) STRICT;
CREATE TABLE prompts (
  id TEXT PRIMARY KEY,
  position INTEGER NOT NULL UNIQUE,
  group_id TEXT REFERENCES prompt_groups(id),
  name TEXT NOT NULL,
  text TEXT NOT NULL
) STRICT;
CREATE TABLE runs (
    id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id),
    status TEXT NOT NULL, started TEXT NOT NULL, ended TEXT NOT NULL DEFAULT '',
    pid INTEGER NOT NULL DEFAULT 0, detail TEXT NOT NULL DEFAULT '',
    row_log INTEGER NOT NULL DEFAULT 0,
    blocks INTEGER NOT NULL DEFAULT 0,
    recency TEXT NOT NULL DEFAULT '',
    recency_seq INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE "search_rows" (
    run_id TEXT NOT NULL REFERENCES runs(id), row INTEGER NOT NULL,
    wrapped INTEGER NOT NULL DEFAULT 0 CHECK(wrapped IN (0,1)),
    text TEXT NOT NULL, seq INTEGER NOT NULL,
    PRIMARY KEY (run_id, row)
) WITHOUT ROWID;
CREATE TABLE server (id INTEGER PRIMARY KEY CHECK(id=1), port INTEGER NOT NULL CHECK(port BETWEEN 0 AND 65535));
CREATE TABLE session_event_data (
  seq INTEGER PRIMARY KEY REFERENCES event_log(seq) ON DELETE CASCADE,
  data BLOB NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  quiet INTEGER NOT NULL DEFAULT 0 CHECK (quiet IN (0,1))
) STRICT;
CREATE TABLE push_keys (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  private_key TEXT NOT NULL,
  public_key TEXT NOT NULL
) STRICT;

CREATE TABLE push_subscriptions (
  endpoint TEXT PRIMARY KEY,
  auth TEXT NOT NULL,
  p256dh TEXT NOT NULL,
  host TEXT NOT NULL,
  login TEXT NOT NULL
) STRICT;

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
, mode TEXT NOT NULL DEFAULT 'terminal'
  CHECK (mode IN ('terminal','chat')), pin_position INTEGER
    CHECK(pin_position IS NULL OR pinned_at IS NOT NULL));
CREATE TABLE settings (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  revision INTEGER NOT NULL,
  appearance TEXT NOT NULL,
  default_tool_id TEXT REFERENCES tools(id) DEFERRABLE INITIALLY DEFERRED,
  shell_enabled INTEGER NOT NULL CHECK (shell_enabled IN (0,1)),
  default_mode TEXT NOT NULL CHECK (default_mode IN ('terminal','chat')),
  use_worktree INTEGER NOT NULL CHECK (use_worktree IN (0,1)),
  git_base TEXT NOT NULL,
  title_plugin_id TEXT,
  title_model TEXT NOT NULL,
  title_effort TEXT NOT NULL,
  check_tools INTEGER NOT NULL CHECK (check_tools IN (0,1)),
  check_updates INTEGER NOT NULL CHECK (check_updates IN (0,1)),
  port INTEGER NOT NULL,
  remote_enabled INTEGER NOT NULL CHECK (remote_enabled IN (0,1)),
  remote_host TEXT NOT NULL,
  remote_login TEXT NOT NULL
) STRICT;
CREATE TABLE terminal_blocks (
    run_id TEXT NOT NULL REFERENCES runs(id), first_seq INTEGER NOT NULL,
    last_seq INTEGER NOT NULL, events INTEGER NOT NULL, bytes INTEGER NOT NULL,
    meta BLOB NOT NULL, data BLOB NOT NULL,
    UNIQUE (run_id, first_seq)
);
CREATE TABLE terminal_io (
  seq INTEGER PRIMARY KEY REFERENCES event_log(seq) ON DELETE CASCADE,
  data BLOB NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  quiet INTEGER NOT NULL DEFAULT 0 CHECK (quiet IN (0,1))
) STRICT;
CREATE TABLE tool_profiles (
  tool_id TEXT NOT NULL REFERENCES tools(id),
  id TEXT NOT NULL,
  position INTEGER NOT NULL,
  name TEXT NOT NULL,
  model TEXT NOT NULL,
  effort TEXT NOT NULL,
  permission TEXT NOT NULL,
  PRIMARY KEY (tool_id,id),
  UNIQUE (tool_id,position)
) STRICT;
CREATE TABLE tools (
  id TEXT PRIMARY KEY,
  position INTEGER NOT NULL UNIQUE,
  plugin_id TEXT NOT NULL,
  origin TEXT NOT NULL,
  name TEXT NOT NULL,
  enabled INTEGER NOT NULL CHECK (enabled IN (0,1)),
  path TEXT NOT NULL,
  command TEXT NOT NULL,
  first_message TEXT NOT NULL,
  default_profile_id TEXT,
  FOREIGN KEY (id,default_profile_id) REFERENCES tool_profiles(tool_id,id)
    DEFERRABLE INITIALLY DEFERRED
) STRICT;
CREATE TABLE worktrees (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id), path TEXT NOT NULL UNIQUE,
    repository TEXT NOT NULL, base TEXT NOT NULL, commit_id TEXT NOT NULL,
    branch TEXT NOT NULL, state TEXT NOT NULL
);
CREATE INDEX sessions_project ON sessions(project_id);
CREATE INDEX sessions_parent ON sessions(parent_id);
CREATE INDEX runs_session ON runs(session_id);
CREATE INDEX events_run ON event_log(run_id,seq);
CREATE INDEX events_session ON event_log(session_id,seq);
CREATE INDEX events_draft_session ON event_log(session_id,seq) WHERE kind='draft';
CREATE INDEX events_start_run ON event_log(run_id,seq) WHERE kind='start';
CREATE VIEW events AS
  SELECT l.seq, l.session_id, l.run_id, l.kind,
         coalesce(c.data,t.data,s.data) AS data,
         coalesce(c.text,t.text,s.text,'') AS text, l.created, coalesce(c.quiet,t.quiet,s.quiet,0) AS quiet
  FROM event_log l
  LEFT JOIN chat_io c ON c.seq=l.seq
  LEFT JOIN terminal_io t ON t.seq=l.seq
  LEFT JOIN session_event_data s ON s.seq=l.seq;
CREATE VIEW terminal_rows AS SELECT run_id,row,wrapped,text,seq FROM search_rows;

BEGIN;
PRAGMA defer_foreign_keys=ON;
INSERT INTO "event_log" VALUES(7,'saved','finished','start','2026-10-01T01:00:01Z');
INSERT INTO "event_log" VALUES(42,'saved','finished','input','2026-10-01T01:00:02Z');
INSERT INTO "event_log" VALUES(43,'saved','finished','output','2026-10-01T01:00:03Z');
INSERT INTO "event_log" VALUES(44,'saved','','attachment','2026-10-01T01:00:04Z');
INSERT INTO "event_log" VALUES(45,'saved','','draft','2026-10-01T01:00:05Z');
INSERT INTO "preparations" VALUES('saved',7,'launched','{"toolId":"removed-tool","toolName":"Old tool","command":"old-tool --interactive","base":"main","worktree":true,"toolType":"custom","model":"","effort":"","permission":""}');
INSERT INTO "projects" VALUES('project','Saved project','/missing/workspace','2026-10-01T00:00:00Z',0);
INSERT INTO "prompt_groups" VALUES('git',0,'Git');
INSERT INTO "prompts" VALUES('review',0,NULL,'Review PR','Review PR #');
INSERT INTO "prompts" VALUES('checks',1,'git','Run checks','Run make check.');
INSERT INTO "runs" VALUES('finished','saved','exited','2026-10-01T01:00:01Z','2026-10-01T01:10:00Z',123,'exit status 7',0,0,'',0);
INSERT INTO "runs" VALUES('unfinished','active','running','2026-10-01T02:00:01Z','',456,'',0,0,'',0);
INSERT INTO "server" VALUES(1,43117);
INSERT INTO "session_event_data" VALUES(7,X'7B22636F6D6D616E64223A5B222F62696E2F7368222C222D69225D2C22776F726B7370616365223A222F6D697373696E672F776F726B7370616365222C22636F6C73223A38302C22726F7773223A32347D','',0);
INSERT INTO "session_event_data" VALUES(44,X'0001FF0D0A','{"name":"example.bin","mediaType":"application/octet-stream","size":5}',0);
INSERT INTO "session_event_data" VALUES(45,X'7B2274657874223A224B6565702074686973206472616674222C226174746163686D656E7473223A5B34345D2C2270656E64696E67223A747275657D','',0);
INSERT INTO "sessions" VALUES('saved','Saved café','/missing/workspace','2026-10-01T01:00:00Z','project',1,'',NULL,NULL,NULL,0,'terminal',NULL);
INSERT INTO "sessions" VALUES('active','Interrupted work','/missing/other','2026-10-01T02:00:00Z',NULL,0,'',NULL,NULL,NULL,0,'terminal',NULL);
INSERT INTO "settings" VALUES(1,9,'dark',NULL,1,'terminal',1,'main','codex','gpt-6-luna','low',0,0,50000,1,'my-mac.example.ts.net','user@example.com');
DELETE FROM "sqlite_sequence";
INSERT INTO "sqlite_sequence" VALUES('event_log',900);
INSERT INTO "terminal_io" VALUES(42,X'68656C6C6F0D0300','',0);
INSERT INTO "terminal_io" VALUES(43,X'1B5B33326D636166C3A91B5B306D0D0A','café',0);
INSERT INTO "tools" VALUES('builtin-codex',0,'codex','builtin','Codex',1,'','codex --no-alt-screen','argument',NULL);
INSERT INTO "tools" VALUES('claude',1,'claude','builtin','Claude Code',1,'/opt/tools/bin/claude','/opt/tools/bin/claude','argument',NULL);
INSERT INTO "tools" VALUES('builtin-agy',2,'agy','builtin','Antigravity',0,'','agy','argument',NULL);
INSERT INTO "tools" VALUES('builtin-pi',3,'pi','builtin','Pi',0,'','pi --tui-mode regular','argument',NULL);
INSERT INTO "worktrees" VALUES('saved','/missing/worktree','/missing/repo','main','abcdef','saved-branch','ready');
INSERT INTO chat_turns(run_id,message_seq,message_source) VALUES('finished',45,'recorded');
COMMIT;

CREATE UNIQUE INDEX projects_name ON projects(name COLLATE NOCASE);
