# History and storage

All durable bbflow data is in one SQLite database, `history.sqlite`, in the instance
directory, with private permissions. SQLite also keeps committed data in its
write-ahead log (WAL) file, so the main file alone is not a consistent copy while writes
are active. Events are append-only and have stable sequence numbers. The original
terminal bytes and the original lines of a [chat turn](chat.md#turn-recording) are
authoritative, and the readable text is derived from them.

## Archive contents

The archive stores projects, sessions, runs, settings, preparations, worktree metadata,
events with stable global sequence numbers, the [row log](#row-log), and the blocks of
[compacted terminals](#compacted-terminals). `make release` sets the default instance
directory with `main.instanceDirName=.bbflow`. See
[Instance directory](../COMMANDS.md#instance-directory).

- Each new run sets `BBFLOW_SESSION` and the canonical `BBFLOW_DIR`, over inherited
  values. `BBFLOW_SESSION` is a value for SQL, not a filter. An agent can run
  [`bbflow skill search`](../COMMANDS.md#agent-guide) for the archive guide.
- The `text` of an output event is derived from that event alone, without terminal
  escapes and with split UTF-8 sequences handled. It is not a screen emulator, so
  redraws can repeat text and cursor movement can omit spaces. The [row log](#row-log)
  has the screen rows without redraws.
- An SQL predicate such as `LIKE` matches each event chunk alone, so a phrase across
  chunks can be missed. There is no semantic message search.
- A read of a fork does not add its inherited history. SQL reads it from the source,
  with `fork_source` and `fork_cutoff` of the [fork](forks.md#session-forks).

## Row log

The row log holds the text rows that left the screen of each terminal, in the
`search_rows` table. [History search](search.md#history-search) reads it. The log is derived:
a replay of the output events gives the same rows. A chat turn has no screen. Its log
has the lines of its text. See [Chat turns](chat.md#chat-turns).

- A row enters the log when it moves from the screen of the server emulator into the
  scrollback of the normal buffer. A row that the application draws again while the
  screen shows it, such as a status line, gets only its last text. The end of a
  terminal adds the rows of its screen, without the empty rows at the end.
- A row is plain text, without styles and trailing spaces. A row that continues a
  wrapped line has the `wrapped` flag, and the row before it keeps its spaces, so the
  rows of a line join to its text. The log keeps a row after the scrollback drops it.
- Each row has a number in its run, never used twice, and the `seq` of the output event
  that moved it out of the screen. A row from the end of a terminal has the last start,
  resize, or output event of the run.
- An erase of the scrollback (`CSI 3 J`) or a reset (`ESC c`) removes the earlier rows
  of the run, and the numbers continue. Thus the log keeps one copy of output that Codex
  and Antigravity print again. An erase of the screen alone, or in the alternate screen,
  keeps the log.
- A resize adds no text twice and drops no text. After a split of the top line, the log
  can get a row with only the end of a terminal row. When a resize moves rows back to
  the screen, the log removes their lines, and the rows enter again with new numbers. A
  line whose start the scrollback dropped keeps its rows.

### Live terminals and replay

- A live terminal adds its rows after the server records each event, in one
  transaction for the event. A failed write of the log does not stop the terminal: its
  log gets no more rows, search skips it, and the end of the terminal builds the log
  from the events.
- `runs.row_log` is the format of the complete log of a run, now 2, and 0 for a live
  terminal or an incomplete log. Format 2 has the [resize](terminal.md#resize) rules that keep the
  bottom row.
- After its start, the server builds the log of each ended terminal without a complete
  log of the current format, from the oldest, while it serves. Search does not read an
  incomplete log. A server stop ends the work, and the next start continues.
- The replay applies the recorded start, resize, and output events to a new emulator, in
  pages of 64 events, and it releases the database between pages. It skips an event with
  an unsupported size. One transaction
  replaces the rows of a run and sets `runs.row_log`.

### Limits of the row log

- The log has no text that an application erased or wrote over before the row left the
  screen, and no row of the alternate screen, except the rows that it shows at the end.
- A command that erases the scrollback, such as some versions of `clear`, also removes
  the earlier rows of that terminal from the log.
- A row has the PTY width of the time that it left the screen.
- A row of a line whose start the scrollback dropped keeps its earlier text when a
  resize moves it back. A resize at the scrollback limit can skip rows, and one event
  that scrolls more rows than the scrollback keeps loses the dropped rows.
- `bbflow query` reads the output with
  [`terminal_events`](#reading-compacted-terminals), not the row log.

## Compacted terminals

After a terminal ends, the server moves its recording events into compressed blocks.
The archive keeps every original byte, sequence number, time, and quiet flag, and every
reader reads the blocks and the rows of a run together.

### Blocks

- A block of `terminal_blocks` has consecutive `output`, `input`, `resize`, and
  `terminal-response` events of one run, up to 256 KiB of data or 4,096 events. Other
  events, such as `start`, `run`, `notice`, drafts, and attachments, stay rows.
- `meta` holds the kind, the quiet flag, the sequence, the time in Unix nanoseconds, and
  the data length of each event, as differences from the event before. `data` holds the
  data bytes. Both are compressed with zlib. `first_seq`, `last_seq`, `events`, and
  `bytes` (before compression) describe the block.
- The `text` of an output event is not stored. A reader derives it again from the bytes
  of the run, with the rules of the record time.
- `runs.blocks` is the format of the blocks of a run, now 1, and 0 for a live terminal
  or an ended terminal that waits.

### Compaction

- The server compacts a run after its terminal leaves the server, after its last quiet
  flags and its saved screen. Thus a compaction leaves each run of a session that still
  has a terminal in the server.
- Before it serves, a server start compacts the ended runs that wait, for at most one
  minute, because `bbflow server start` waits two minutes. The server compacts the other
  runs in the background.
- An event that a block cannot give back exactly stays a row: more than 64 KiB of data,
  a time that does not give back the same RFC 3339 text, or another session than its
  run.
- Each block moves in one transaction, which reads the stored block again, compares each
  event with its row, and checks that it removed one row for each event. A failure rolls
  back that block, and a later compaction tries again. A server stop ends the work
  between blocks.
- The last transaction of a run compresses each saved screen that an earlier version
  stored as plain JSON. Then it sets `runs.blocks`.

### File size

- The server uses incremental auto-vacuum. After a compaction, it frees the pages in
  steps of 2,048 pages, so live terminals record between the steps.
- At its start, after the compaction, the server rewrites an archive without
  incremental auto-vacuum once with `VACUUM`, before it serves, because the rewrite
  needs a time without live terminals. It needs free disk space of about the file size.
  A failure leaves the file as it was. A start whose compaction stopped after one minute
  rewrites nothing, and a later start does.
- Then the server truncates the WAL. A stop signal during this work interrupts it, and
  the server exits without serving. Each complete block stays.

### Reading compacted terminals

- The replay of a terminal reads its rows and its blocks in sequence order, in pages of
  64 rows or one block. The ended terminal display, the row log, and the handoff
  transcripts use it. The terminal list and search results read event times from the
  rows and the `meta` of the blocks.
- `bbflow query` has the table function `terminal_events(run_id)`, with `seq`, `kind`,
  `created`, `quiet`, `data`, and `text` of the recording events of one run. A number
  constraint on `seq` skips blocks. A constraint with another value reads the whole run.
  A read of `text` reads the output of the run from its start, because the text of an
  event depends on the output before it.
- A row above the 1 MiB value limit fails only a read of its `data`. The function exists
  only on the connections of `bbflow query`, not in a view or a trigger.

### Limits of compacted terminals

- `SELECT ... FROM events` misses the recording events of a compacted terminal, and the
  `sqlite3` shell cannot expand the blocks.
- A search of many terminals with `terminal_events` and `text` reads each terminal from
  its start, and it can reach the time limit of a query.
- A live terminal keeps one row for each event until it ends.
- The first start after the upgrade to format 26 takes up to about one minute and the
  `VACUUM`. A larger archive finishes in the background.

## Database upgrades

The server upgrades the database by itself at start, in one transaction. A failed
upgrade changes nothing and stops the start. The server upgrades a database of format 3
or later, one migration at a time. `schemaVersion` in `internal/history/migrations.go`
is the current format. See [Database migrations](../DEVELOPMENT.md#database-migrations)
for the procedure of a new migration.

- The server opens the archive after it takes the exclusive instance lock, before
  interruption recovery and before it serves. A pinned connection uses
  `BEGIN IMMEDIATE` to serialize the version read and all pending migrations. The
  migrations are embedded in each binary.
- `PRAGMA user_version` holds the last applied format. The scripts and the version
  change commit as one transaction after column, index, and foreign-key checks. Any
  failure rolls back the whole upgrade, stops the start, and names the migration. WAL is
  enabled after the commit.
- SQLite 3.54.1 and later remove the JSON type from a subquery value. Thus the runner
  wraps the `json_group_array` subqueries of migrations 9 and 17 in `json(...)` when it
  loads them. The embedded files stay as released.
- The upgrade to format 46 rewrites `session_event_data`, including all attachments.
  Allow time for the copy and free disk space for the new table and the write-ahead
  log. On a Mac with 2 GiB of attachments, startup took about 14 seconds and used
  about 4 GiB of extra space at peak. Larger archives and slower disks can take longer.
  When the upgrade includes format 38, the runner defers its attachment copy until
  format 46 so it can stream the bytes. The released script stays unchanged.
- The upgrade preserves IDs, timestamps, event sequences, the highest allocated
  sequence, original blobs, text, drafts, and attachments. It starts no agents and
  replays no input. Repeated or concurrent opens see the committed version and skip
  completed steps.
- Formats 1 and 2, a nonempty database without a version, and newer formats are
  rejected without a change. A newer format asks for a newer executable. There is no
  downgrade, external migration command, or automatic backup.

## Read-only SQL

`bbflow query` runs one read-only SQL statement on its own `mode=ro` connection, with
`query_only` on and `trusted_schema` off. SQLite enforces the read-only rule, and bbflow
has no SQL parser.

- The SQLite authorizer permits only reads, selects, recursion, and functions, without
  file and extension functions. It denies PRAGMAs, transactions, schema changes, ATTACH,
  and all other operations. The only function of bbflow is
  [`terminal_events`](#reading-compacted-terminals).
- The authorizer denies reads of the two [push credential tables](../../cmd/bbflow/skill-search.md#other-tables).
- The server rejects a second statement. The result must be read-only and have columns.
- A five-second cancellation applies to the preparation and the row steps. See
  [COMMANDS.md](../COMMANDS.md#query-sqlite) for the result and the size limits.

## Storage report

The `storage-report` operation returns the storage use of the archive, and
`bbflow storage` prints it. See [COMMANDS.md](../COMMANDS.md#storage-report) for the
sections.

- The report uses its own `mode=ro` connection and one read transaction, so all numbers
  come from one snapshot. It does not block capture, but a long read can keep the WAL
  from a full checkpoint. The read stops after 10 minutes, or when the client closes.
- One plain table scan reads every event row once, with the byte lengths of `data` and
  `text` from the record headers, and Go adds up the rows. Thus SQLite copies no
  payloads, and a value above the 1 MiB limit does not stop the report. A `GROUP BY`
  would copy the payloads. Only start events return their data, for the tool names.
- A start event from bbflow 0.0.4 or earlier has no tool, so the first terminal uses the
  tool of the session preparation.
- The reply has the 10 largest sessions, and the 5 largest sessions of each of the 3
  largest projects, with counts of the other sessions. The lists of projects, UTC days,
  and event kinds have no limit. A reply above the 16 MiB protocol limit is the error
  `the result exceeds 16 MiB`.
- Event counts and column bytes are exact, also for compacted terminals, which count
  their data bytes before compression. SQLite has no `dbstat` table here and no pages
  per session. Thus a size of a session, project, kind, or day is an estimate: the data
  and text bytes of its rows, a share of the compressed blocks in the ratio of the data
  bytes, and the average overhead of an event row. The overhead includes the
  [row log](#row-log) and [HTML artifacts](artifacts.md#html-artifacts). The report spreads
  artifact bytes across all event rows. A large artifact can raise the estimates
  for other sessions.

## Data handling

Terminal input and output and launch arguments can include secrets. bbflow does not
redact or encrypt them, and the archive is not isolated from other processes of the same
OS user. bbflow has no telemetry and no cloud storage.

All durable bbflow data is in `history.sqlite`: the metadata of sessions and runs, the
original terminal input and output, command and resize events, interruption notices,
draft revisions, attachments, derived text, and the row log. A reopen of SQLite reads it
all, without transcript sidecar files or memory caches. A copy of the main database
file alone is not consistent while writes are active, because the WAL can hold
committed data. `server.json` holds only disposable connection information, the server
log is diagnostic, and lock files hold no history. Workspace files, provider
credentials, and process memory are outside this store. There is no backup, restore,
export, or cloud replication.
