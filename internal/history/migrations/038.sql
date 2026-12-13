ALTER TABLE settings RENAME TO old_settings;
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

-- The reader supports two manifest versions. Bundled manifests live in the executable.
CREATE TABLE external_plugins (
  id TEXT PRIMARY KEY,
  position INTEGER NOT NULL UNIQUE,
  manifest TEXT NOT NULL CHECK (json_valid(manifest) AND json_extract(manifest,'$.id') IS id)
) STRICT;

-- JSON array indexes preserve the order, including prompts across groups.
INSERT INTO tools
  SELECT value->>'id',key,coalesce(value->>'type',''),coalesce(value->>'origin',''),
    value->>'name',coalesce(value->>'enabled',0),coalesce(value->>'path',''),
    coalesce(value->>'command',''),coalesce(value->>'firstMessage',''),
    nullif(value->>'defaultProfile','')
  FROM old_settings,json_each(data,'$.tools');

INSERT INTO tool_profiles
  SELECT t.value->>'id',p.value->>'id',p.key,p.value->>'name',
    coalesce(p.value->>'model',''),coalesce(p.value->>'effort',''),
    coalesce(p.value->>'permission','')
  FROM old_settings,json_each(data,'$.tools') t,json_each(t.value,'$.profiles') p;

INSERT INTO prompt_groups
  SELECT value->>'id',key,value->>'name'
  FROM old_settings,json_each(data,'$.promptGroups');
INSERT INTO prompts
  SELECT value->>'id',key,nullif(value->>'group',''),value->>'name',value->>'text'
  FROM old_settings,json_each(data,'$.prompts');
INSERT INTO external_plugins
  SELECT value->>'id',key,value FROM old_settings,json_each(data,'$.plugins');

-- NULL selects Shell for launches and turns automatic titles off.
INSERT INTO settings
  SELECT id,revision,coalesce(data->>'appearance',''),nullif(data->>'defaultTool',''),
    NOT coalesce(data->>'shellOff',0),CASE WHEN data->>'chat' THEN 'chat' ELSE 'terminal' END,
    coalesce(data->>'worktree',0),coalesce(data->>'base',''),
    nullif(nullif(data->>'titleTool','none'),''),coalesce(data->>'titleModel',''),
    coalesce(data->>'titleEffort',''),coalesce(data->>'checkTools',0),
    coalesce(data->>'updateCheck',0),coalesce(data->>'port',0),coalesce(data->>'remoteOn',0),
    coalesce(data->>'remoteHost',''),coalesce(data->>'remoteLogin','')
  FROM old_settings;
DROP TABLE old_settings;

ALTER TABLE events RENAME TO old_events;
DROP INDEX events_session;
DROP INDEX events_run;
DROP INDEX events_start_run;
ALTER TABLE sessions ADD COLUMN mode TEXT NOT NULL DEFAULT 'terminal'
  CHECK (mode IN ('terminal','chat'));
CREATE INDEX runs_session ON runs(session_id);

-- One global allocator and one place to enforce event order.
CREATE TABLE event_log (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL REFERENCES sessions(id),
  -- A session event has an empty run ID. Earlier formats also allow unknown IDs.
  run_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  created TEXT NOT NULL
) STRICT;
CREATE INDEX events_run ON event_log(run_id,seq);
CREATE INDEX events_session ON event_log(session_id,seq);
CREATE INDEX events_draft_session ON event_log(session_id,seq) WHERE kind='draft';
CREATE INDEX events_start_run ON event_log(run_id,seq) WHERE kind='start';

-- One payload per unpacked event. Insert it with its header in one transaction.
CREATE TABLE session_event_data (
  seq INTEGER PRIMARY KEY REFERENCES event_log(seq) ON DELETE CASCADE,
  data BLOB NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  quiet INTEGER NOT NULL DEFAULT 0 CHECK (quiet IN (0,1))
) STRICT;
CREATE TABLE terminal_io (
  seq INTEGER PRIMARY KEY REFERENCES event_log(seq) ON DELETE CASCADE,
  data BLOB NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  quiet INTEGER NOT NULL DEFAULT 0 CHECK (quiet IN (0,1))
) STRICT;
CREATE TABLE chat_io (
  seq INTEGER PRIMARY KEY REFERENCES event_log(seq) ON DELETE CASCADE,
  data BLOB NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  quiet INTEGER NOT NULL DEFAULT 0 CHECK (quiet IN (0,1))
) STRICT;

-- A read interface for existing archive SELECT statements.
CREATE VIEW events AS
  SELECT l.seq, l.session_id, l.run_id, l.kind,
         coalesce(c.data,t.data,s.data) AS data,
         coalesce(c.text,t.text,s.text,'') AS text, l.created, coalesce(c.quiet,t.quiet,s.quiet,0) AS quiet
  FROM event_log l
  LEFT JOIN chat_io c ON c.seq=l.seq
  LEFT JOIN terminal_io t ON t.seq=l.seq
  LEFT JOIN session_event_data s ON s.seq=l.seq;

-- Launch facts belong to the run. A tool can disappear from Settings later.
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
CREATE TABLE chat_denials (
  run_id TEXT NOT NULL REFERENCES chat_turns(run_id),
  position INTEGER NOT NULL,
  text TEXT NOT NULL,
  step_position INTEGER,
  FOREIGN KEY (run_id,step_position) REFERENCES chat_steps(run_id,position),
  PRIMARY KEY (run_id,position)
) STRICT;
ALTER TABLE terminal_rows RENAME TO search_rows;
CREATE VIEW terminal_rows AS SELECT run_id,row,wrapped,text,seq FROM search_rows;

INSERT INTO event_log SELECT seq,session_id,run_id,kind,created FROM old_events ORDER BY seq;
INSERT INTO terminal_io SELECT seq,CAST(data AS BLOB),text,quiet FROM old_events
  WHERE kind IN ('input','output','resize','terminal-response','terminal-screen');
INSERT INTO chat_io SELECT seq,CAST(data AS BLOB),text,quiet FROM old_events
  WHERE kind IN ('stdin','stdout','stderr');
INSERT INTO session_event_data SELECT seq,CAST(data AS BLOB),text,quiet FROM old_events
  WHERE kind NOT IN ('input','output','resize','terminal-response','terminal-screen','stdin','stdout','stderr');

-- Deleted events and packed recordings still reserve their sequences.
DELETE FROM sqlite_sequence WHERE name='event_log';
INSERT INTO sqlite_sequence(name,seq)
  SELECT 'event_log',max(n) FROM (
    SELECT seq AS n FROM sqlite_sequence WHERE name='old_events'
    UNION ALL SELECT max(last_seq) FROM terminal_blocks
    UNION ALL SELECT max(seq) FROM event_log
  ) HAVING max(n) IS NOT NULL;
DROP TABLE old_events;

UPDATE sessions SET mode='chat' WHERE id IN
  (SELECT session_id FROM preparations WHERE data->>'chat');
UPDATE preparations SET data=json_remove(data,'$.chat') WHERE json_type(data,'$.chat') IS NOT NULL;

-- A run may have failed before its start. Only the first run can use the preparation.
WITH starts AS MATERIALIZED (
  SELECT r.id, CASE WHEN r.rowid=(SELECT min(rowid) FROM runs WHERE session_id=r.session_id)
    THEN p.data END AS prep,
    (SELECT CAST(d.data AS TEXT) FROM event_log e INDEXED BY events_start_run JOIN session_event_data d USING(seq)
      WHERE e.run_id=r.id AND e.session_id=r.session_id AND e.kind='start'
      ORDER BY seq LIMIT 1) AS raw
  FROM runs r JOIN sessions s ON s.id=r.session_id
  LEFT JOIN preparations p ON p.session_id=r.session_id WHERE s.mode='chat'
), launches AS (
  SELECT id,prep,CASE WHEN json_valid(raw) THEN raw END AS launch FROM starts
)
INSERT INTO chat_turns(run_id,protocol,tool_id,tool_name,model,effort,permission,message_source)
  SELECT id,CASE WHEN launch->>'chat' IN ('print','acp') THEN launch->>'chat'
                 WHEN launch IS NOT NULL THEN 'pty' END,
    coalesce(launch->>'toolId',prep->>'toolId'),
    coalesce(nullif(launch->>'tool',''),prep->>'toolName'),
    coalesce(launch->>'$.choices.model',prep->>'model'),
    coalesce(launch->>'$.choices.effort',prep->>'effort'),
    coalesce(launch->>'$.choices.permission',prep->>'permission'),'legacy'
  FROM launches;
