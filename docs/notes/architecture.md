# Architecture, build, and recovery

## Architecture and build

bbflow is one self-contained Go executable. A detached server owns the pseudo-terminals
(PTYs) and SQLite. The browser UI and the CLI are clients of that server. The
executable embeds the web UI, so the deployed binary needs no other files.

- Clients use [Connect RPC](../PROTOCOL.md#transport) with Protobuf over HTTP.
  Terminals, subscriptions, and uploads use bidirectional streams over WebSocket.
  The [build](../DEVELOPMENT.md#connect-rpc) generates field assignments between Go
  models and Protobuf messages. It also generates typed calls and model readers
  for the browser. The browser rejects integers outside the safe JavaScript range.
  HTTP also serves the web UI and the [artifact viewer](../PROTOCOL.md#artifact-viewer).
- The server owns the terminal screens in a headless emulator, independently of client
  connections.
- Database access stays inside the history package. Ordinary client commands do not
  open the live database. Embedded SQL migrations upgrade older formats at server
  startup. See [database upgrades](storage.md#database-upgrades).

### Go core

Clients and the server use `connectrpc.com/connect/v2` and
`google.golang.org/protobuf`. Connect uses `github.com/coder/websocket` for
bidirectional streams. Only tests use `github.com/gorilla/websocket`.

The core uses `github.com/creack/pty`, `golang.org/x/sys`, `golang.org/x/term`,
and the pure Go SQLite driver
`github.com/ncruces/go-sqlite3`. The server uses `github.com/SherClockHolmes/webpush-go`
to encrypt [chat notifications](settings.md#chat-notifications) and sign Web Push requests.
Deployment builds use no CGO. The headless emulator is
the pinned pure-Go `github.com/eugenioenko/xterm-go`. This fork of
`github.com/gitpod-io/xterm-go` fixes a panic when a narrower size reflows more rows
than the scrollback holds. The reflow drops the oldest rows. On macOS,
`github.com/gogpu/systray` shows the menu bar through Go FFI, without CGO.

These IDs and states have a named Go type. The compiler rejects one of these types in
the place of another. Their values in SQLite and in JSON are plain strings.

| Type | Value |
| --- | --- |
| `history.SessionID`, `history.RunID`, `history.ProjectID` | The ID of a session, a run, or a project. |
| `history.ArtifactID` | The ID of an [HTML artifact](artifacts.md#html-artifacts). |
| `history.ProfileID` | The ID of a profile of a tool. |
| `history.RunStatus` | The stored status of a run. |
| `history.PreparationState`, `history.WorktreeState` | The stored state of a draft and its launch, or of a managed worktree. |
| `history.EventKind` | The kind of an event. |
| `protocol.SessionStatus` | The status of a session that the UI shows. |
| `protocol.UpdateState` | The state of an update offer. |
| `plugin.ID`, `plugin.Origin` | The identifier (`codex`, `namespace/name`) and origin (`builtin`, `external`) of a CLI plugin or tool. |
| `plugin.ModelSource`, `plugin.EffortStyle`, `plugin.MessageArgStyle` | The model list source, the thinking effort style, and the style of the `message` argument of a mode of a CLI plugin. |
| `plugin.Mode` | A [mode](../PLUGIN.md#modes) of a CLI plugin: `terminal`, `chat`, or `title`. |
| `plugin.InputID` | The ID of a [launch input](../PLUGIN.md#launch-inputs) of a CLI plugin. |
| `history.ChatStepKind`, `history.NativeSessionID` | The kind of a step of a [chat turn](chat.md#chat-sessions) and the native session ID from the CLI. The `protocol` package aliases both types. |
| `plugin.StepKind` | What a [startup step](../PLUGIN.md#startup-steps) of a CLI plugin types. |
| `protocol.StartupState` | The state of the startup steps of a terminal. |
| `plugin.ChatProtocol` | The manifest uses an empty value for print mode, `codex` for the Codex app server or `acp` for ACP. |
| `server.waitID` | ID of one continuous wait for input. |
| `protocol.ChatPermissionID` | ID of a pending chat permission request. |
| `server.codexReviewID` | ID of an automatic approval review in Codex. |
| `runtime.codexRequestID` | ID of a request that bbflow sends to Codex. |
| `runtime.pipeRequestID` | Request ID from Claude Code or Codex. |
| `runtime.CodexTurnID`, `runtime.CodexItemID` | Native Codex turn and item IDs. |
| `protocol.ChatOptionID` | ID of an ACP configuration option. |
| `history.ChatProtocol` | New turns store `print` or `acp`. For older turns, the upgrade can also store `pty` or leave `chat_turns.protocol` NULL if the protocol is unknown. |

### Build

esbuild bundles `web/src` and its npm dependencies into `internal/webui/dist`, which Go
embeds and Git ignores. The dependencies include Preact, xterm.js, CodeMirror 6 with
`@codemirror/merge` and a fixed set of language modes, and markdown-it. The executable
also embeds `/assets/licenses.txt`. It holds the licenses of bbflow, Go, and the npm
runtime packages, and the license and notice files of the Go modules that `go.mod`
requires. It includes the Apache-2.0 text that the notice of goffi refers to.

The build names each JavaScript and CSS bundle with the first 128 bits of the SHA-256
hash of its uncompressed bytes. It writes the names into the HTML and embeds a gzip
copy of each bundle. See [Client configuration](../PROTOCOL.md#client-configuration)
for the cache rules.

`cmd/bbflow-demo`, the tool of the demo-instance project skill, restarts only an
instance that it seeded. Releases do not include it. See
[DEVELOPMENT.md](../DEVELOPMENT.md) for the build, check, and release commands.

## Commands

The CLI opens the UI, manages the server, projects, and sessions, and edits tools,
plugins, and settings. It also runs read-only SQL queries, prints a storage report and
the agent guide, and updates the executable. The CLI resolves project names to stable
IDs through the same server API as the web UI. [COMMANDS.md](../COMMANDS.md) describes
each command, its options, its output, and its effects.

The CLI uses the server's draft, launch, chat, and fork operations. A terminal
view requests the current screen, acknowledges rendered frames, and sends keyboard
input. The server keeps the PTY and scrollback. A CLI send targets one run and one
draft revision. The server checks the revision and uses the live paste mode.
The CLI clears only the pending revision that the PTY acknowledged.

## Concurrency and recovery

Sessions can share a workspace, and bbflow uses no workspace locks. One server owns each
data directory. A panic in the work of one terminal or one job ends only that work.
After a crash, the next start marks the open runs as interrupted. It never replays input
and never stops a process from a stored PID.

### Shared workspaces

Workspace paths are canonicalized without a lock. Sessions can use the same workspace,
symlink aliases, or parent and child directories. Each session has its own PTY, run
state, history, and stop. bbflow does not serialize writers or isolate file changes.

### SQLite access

`event_log` allocates a sequence for each event. The same transaction adds its bytes
to `terminal_io`, `chat_io` or `session_event_data`. The `events` view joins them for
archive queries. Compaction removes the terminal headers and their payloads together.
The upgrade copies the unpacked recordings and needs temporary space for both copies.
It preserves older event references even when the archive has no matching run.
For a new event, the writer accepts an empty or unknown run ID. It rejects a known
run ID if the run belongs to another session.

`settings` holds one revision and the scalar preferences. A full read includes the
ordered tools, profiles, prompt groups, prompts and external manifests in one transaction.
A save checks the revision before it updates preferences and replaces changed lists.
The first tool check changes `check_tools` and enables installed tools without advancing
the revision.
SQL that read `settings.data` must use the columns and tables listed in `bbflow skill search`.

- SQLite uses WAL, full synchronization, and a busy timeout. Concurrent opens serialize
  schema creation and upgrades. A switch of the journal mode retries for up to five
  seconds, because SQLite can skip its busy handler during that lock upgrade.
- The server owns the live connection, and a history read does not reset active
  state. An exclusive archive lock prevents two servers from owning one data directory,
  also on different ports.
- Each status change of a run saves its `runs` row and its `run` event in one
  transaction, so a reader never sees an ended run without the event of its end.
- Terminal events, quiet flags, and row log updates go through one writer. Writes that
  wait during a commit share the next transaction. A failed write undoes only its own
  changes, and each caller gets its result after the commit.

### Panics

A panic in one goroutine ends a Go process, and the end of the server stops each live
terminal. Thus the server contains a panic where it occurs:

| Place of the panic | Result |
| --- | --- |
| An RPC | The call gets an internal error. Other RPCs continue. |
| A write of the history writer | The write gets an error. The other writes of its transaction and later writes continue. |
| The emulator | The view starts again blank. See [Emulator panic](terminal.md#emulator-panic). |
| The start, the capture, or the control of a session terminal | The terminal ends. Its process groups get SIGKILL, and its run gets the status `failed`. |
| A step at the end of a session terminal, such as the saved screen or the row log | The terminal leaves the live sessions. Its views get the exit message with an error. |
| A side terminal | The side terminal ends. |
| The reader of a view | The view closes. |
| The start of a session from a draft, before its terminal | The start statuses stop, and the connection closes. |
| A release check | The check fails. The state shows the internal error and no check in progress. The check job continues. |
| An update | The update fails. The offer is available again, with the internal error as the failure. |
| Another background job: the replay of row logs, the compaction, or a title request | The job ends. |

- After a panic in the start or the control of a terminal, the server also sends
  SIGKILL to the foreground process group of the PTY. It closes the PTY and waits for
  its reader and the process before it records the run, so no event comes later.
- A terminal that panics before the emulator gets its start event sends an exit message
  without `status` and `run`.
- A panic while the server publishes an event can come after the emulator gave rows and
  before the row log has them. The server then marks the row log as not complete, and
  the end of the terminal builds the log from the recorded events.
- The server writes the task, the panic, and its stack to `server.log`. The error for a
  view or a run names the task and `server.log`, not the cause.
- `internal/guard` has `Run`, which calls a function, and `Go`, which starts a
  goroutine. Each goroutine that bbflow starts in the server process uses `guard.Go`.
  `make check` rejects a `go` statement in `internal/server` and `internal/runtime`.
- Code that holds a mutex while it calls the emulator, the store, or Git unlocks it in a
  deferred call. A section that only reads or writes fields can unlock without one.

#### Limits of panic containment

- Containment does not repair data. The data of the goroutine stays as the panic left
  it.
- A background job that ends after a panic does not start again before the next server
  start.
- A concurrent write to a map, a stack overflow, and memory exhaustion still end the
  server.
- The CLI commands and the menu process do not contain panics.

### Crash recovery

After a server SIGKILL or a host crash, the next start marks the saved `starting` and
`running` runs as `interrupted` and appends a notice, in one transaction. A repeated
start adds nothing. An interrupted run had no recorded exit, which does not prove that
its processes stopped. Interrupted history does not block new sessions, and there is no
manual recovery step. bbflow does not track the processes of a crashed server. It never
treats a stored PID as authority to kill or revive a process, and it never replays
input. A stop of a session without a process of this server does nothing.
