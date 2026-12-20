-- SQLite can reserve a zero-filled blob without allocating the entire value
-- when no other column follows it. Keep the keys that chat_turns references.
CREATE TEMP TABLE turn_messages AS
  SELECT run_id, message_seq FROM chat_turns WHERE message_seq IS NOT NULL;
UPDATE chat_turns SET message_seq=NULL WHERE message_seq IS NOT NULL;

CREATE TABLE new_session_event_data (
  seq INTEGER PRIMARY KEY REFERENCES event_log(seq) ON DELETE CASCADE,
  text TEXT NOT NULL DEFAULT '',
  quiet INTEGER NOT NULL DEFAULT 0 CHECK (quiet IN (0,1)),
  data BLOB NOT NULL
) STRICT;
CREATE TEMP TABLE large_session_blobs AS
  SELECT seq FROM session_event_data WHERE length(data)>1048576;
INSERT INTO new_session_event_data
  SELECT seq,text,quiet,data FROM session_event_data
  WHERE seq NOT IN (SELECT seq FROM large_session_blobs);

-- Copy large blobs here.
DROP TABLE temp.large_session_blobs;

DROP VIEW events;
DROP TABLE session_event_data;
ALTER TABLE new_session_event_data RENAME TO session_event_data;
UPDATE chat_turns SET message_seq=m.message_seq FROM turn_messages m WHERE chat_turns.run_id=m.run_id;
DROP TABLE temp.turn_messages;

CREATE VIEW events AS
  SELECT l.seq, l.session_id, l.run_id, l.kind,
         coalesce(c.data,t.data,s.data) AS data,
         coalesce(c.text,t.text,s.text,'') AS text, l.created, coalesce(c.quiet,t.quiet,s.quiet,0) AS quiet
  FROM event_log l
  LEFT JOIN chat_io c ON c.seq=l.seq
  LEFT JOIN terminal_io t ON t.seq=l.seq
  LEFT JOIN session_event_data s ON s.seq=l.seq;
