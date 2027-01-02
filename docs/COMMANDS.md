# bbflow command reference

This document covers the `bbflow` commands, their options, and what they change. The
CLI connects to a separate local server. Commands may change during early development.

From a local checkout, use the path to your executable, such as `./bin/bbflow`. Replace
uppercase placeholders such as `SESSION_ID` with your own values. Brackets in a usage
line mark an optional argument. Each command section ends with an **Impact** paragraph
that tells what the command changes. See [README.md](../README.md) for installation and
[DEVELOPMENT.md](DEVELOPMENT.md) for local builds.

## Command summary

| Command | Use it to | Impact |
| --- | --- | --- |
| [`bbflow`, `bbflow help`, `bbflow --help`, `bbflow -h`](#help) | Show available commands. | Displays help only. |
| [`bbflow --version`](#executable-version) | Show the executable version. | Prints a release version or `dev`. Does not contact a server. |
| [`bbflow server start`](#start-the-server) | Start the local server in the background. | Creates the data directory and log. Adds the macOS menu. The server continues after the terminal closes. |
| [`bbflow ui`](#open-the-web-ui) | Open the web UI home page in the default browser. | Verifies the selected running server, then opens its home URL. Starts no server or agent. |
| [`bbflow server stop`](#stop-the-server) | Stop the local server. | Stops its active agents and saves their partial history. |
| [`bbflow server restart`](#restart-the-server) | Replace the server with the invoked executable. | Stops active agents, then starts a new server and its macOS menu. |
| [`bbflow [--dir DIR] update [--yes]`](#update-bbflow) | Install the latest release and restart the server with it. | Asks first when a server runs. Replaces the invoked executable, then stops the server, which ends its sessions, and starts the new version. |
| [`bbflow project list`](#list-projects) | List projects. | Reads the saved projects. |
| [`bbflow project show`](#show-a-project) | Show a project. | Reads one project from the list. |
| [`bbflow project add`](#add-a-project) | Add a project. | Saves a project. |
| [`bbflow project edit`](#edit-a-project) | Change a project name, folder, or both. | Updates the project and keeps existing workspaces. |
| [`bbflow project remove`](#remove-a-project) | Remove a project. | Removes the project. |
| [`bbflow session list`](#list-sessions) | List sessions. | Reads the project list and session summaries. |
| [`bbflow session show`](#show-a-session) | Show a session. | Reads the session without joining its terminal. |
| [`bbflow session create`](#create-a-session-draft) | Prepare a session or sub-session. | Saves a draft. |
| [`bbflow session configure`](#configure-a-session-draft) | Edit a draft. | Saves launch settings or a message. |
| [`bbflow session start`](#start-a-session) | Start a session. | Can save a draft, create a worktree, and start a terminal or chat turn. |
| [`bbflow session fork`](#fork-a-session) | Fork a session. | Saves a new session and starts it unless you use `--draft`. |
| [`bbflow session continue`](#continue-a-session) | Continue an ended terminal session. | Starts another terminal. |
| [`bbflow session send`](#send-a-message) | Submit a message. | Writes to a live terminal, sends to a chat turn or queues a follow-up. |
| [`bbflow session attach`](#attach-to-a-terminal) | Join a live terminal. | Shares input and can resize the terminal. |
| [`bbflow session rename`](#rename-a-session) | Rename a session. | Changes the user title. |
| [`bbflow session pin`](#pin-a-session) | Pin a session. | Pins the family. |
| [`bbflow session unpin`](#unpin-a-session) | Unpin a session. | Returns the family to its project or to Standalone. |
| [`bbflow session archive`](#archive-a-session) | Archive a session. | Hides the selected sessions from the default list, removes their pins, and stops their side terminals. |
| [`bbflow session restore`](#restore-a-session) | Restore a session. | Returns the sessions to the default list. |
| [`bbflow session stop`](#stop-a-session) | Stop a session. | Stops the terminal, chat turn or idle ACP agent of each selected session. |
| [`bbflow history search`](#search-history) | Find literal text in a project or all sessions. | Reads history and returns a page of JSON results. |
| [`bbflow artifact create`](#create-an-artifact) | Save a static site or HTML file. | Adds a copy to the session archive. |
| [`bbflow artifact update`](#update-an-artifact) | Replace an artifact. | Keeps its ID and replaces its contents. |
| [`bbflow query SQL`](#query-sqlite) | Read sessions, events, and run details with SQL. | Reads the archive. SQL selects the scope. Returns JSON. |
| [`bbflow storage [--redact]`](#storage-report) | See which projects, sessions, and event kinds use the most space. | Reads the archive. Prints a Markdown report. |
| [`bbflow tool list\|enable\|disable`](#manage-tools) | Show tools, or turn them on and off from a script. | Changes saved settings. Starts no session. |
| [`bbflow plugin list\|add\|remove\|validate`](#manage-plugins) | List, install, update, remove, or validate CLI plugins. | `add` and `remove` change saved settings without a server restart. `validate` checks a file offline. |
| [`bbflow settings get\|set`](#manage-settings) | Show or change appearance, session defaults, the update check, the server port, and remote access. | Changes saved settings. Starts no session. |
| [`bbflow title-tool list\|show\|set\|test`](#title-tool) | Show, select, or test the tool for automatic session titles. | `set` and `test` run the tool once with a sample message. `set` saves the tool only after the test passes. |
| [`bbflow skill`](#agent-guide) | Show an agent the capabilities of bbflow. | Prints the overview locally. |
| [`bbflow skill search`](#agent-guide) | Explain history search and read-only SQL. | Prints the search guide locally. |
| [`bbflow skill operation`](#agent-guide) | Explain session operations and delegation. | Prints the operation guide locally. |

`tool`, `plugin`, `settings`, and `title-tool`
change the same saved settings as the Settings page.

## Instance directory

Each instance has one directory with its database, its log, and the connection
information of its server. A command selects the instance in this order:

1. The global `--dir DIR` option, before the command.
2. `BBFLOW_DIR`, if it is not empty.
3. The default of the build: `~/.bbflow` for a release build, and `~/.bbflow-dev` for a
   development build.

A move of the executable or of the current directory does not change the default.
Relative paths resolve from the current directory, and paths with symbolic links
resolve to the same instance. `--dir` does not change the working directory of an
agent. Put command options after the subcommand and before its positional arguments:

```sh
bbflow --dir ~/bbflow-experiment server start
bbflow --dir ~/bbflow-experiment query "SELECT id,title FROM sessions"
```

### Server port

Each server listens on a port at `127.0.0.1` and `::1`. To keep one address for
bookmarks, set `port` with [settings set](#manage-settings) or in Settings. The default,
`0`, selects an automatic port. At each start, the server tries the port from Settings,
then the port that it saved at its last start, so open browser tabs keep their address.
When other programs hold both ports, the server takes a free port from the operating
system, saves it, and writes a message to `server.log`.

Clients read the port from `server.json`. Before a command, they verify the directory
and the instance ID of the server on the same TCP connection. There is no
authentication token. The `ui`, `project`, `session`, `query`, `storage`, `tool`,
`plugin` (except `validate`), `settings`, and `title-tool` commands need a running
server and do not start one.

### Files

| Path | Purpose |
| --- | --- |
| `history.sqlite` | All durable bbflow data. SQLite also manages `-wal` and `-shm` files. |
| `server.json` | Disposable connection information: port, instance ID, PID, directory, executable, protocol. The server replaces it atomically at start and removes it at a clean stop. |
| `server.log` | Diagnostic server output. |
| `update.log` | Output of the installer and the updater of each update. |
| `server.lock`, `server-control.lock` | Process ownership and lifecycle coordination. A lock file can remain after a stop. It does not mean that a server runs. |

### Variables in a session

bbflow sets `BBFLOW_SESSION` and `BBFLOW_DIR` in each terminal that it starts, so
`bbflow` commands there connect to the owning instance. SQL does not use
`BBFLOW_SESSION` by itself. To read only the current session, name it in the SQL:

```sh
bbflow query "SELECT seq,kind,created FROM events WHERE session_id='$BBFLOW_SESSION' ORDER BY seq LIMIT 100"
```

## Help

```sh
bbflow --help
bbflow server start --help
```

`bbflow` without arguments, `bbflow help`, and `bbflow -h` show the top-level help.
Each command and subcommand also accepts `--help`.

**Impact:** prints help. It does not start an agent or open the database.

## Executable version

```sh
bbflow --version
```

The command prints `bbflow X.Y.Z` for a release build, or `bbflow dev`. It reports the
invoked executable, not a running server, and it does not check for updates.

**Impact:** prints text only. It does not contact a server or open an instance
directory.

## Start the server

```text
bbflow [--dir DIR] server start
```

The command starts a detached background process from the invoked executable. It waits
up to two minutes for the server to accept requests, which includes automatic database
upgrades. Then it prints the web UI URL, the process ID (PID), the instance directory,
and the log path. The server continues after the terminal closes. A repeated start
reports the running server and does not replace it. The command does not open a
browser, and it starts no shell or agent. A second server cannot own the same
directory. If the start fails, read the printed log.

On macOS, each new server also starts a menu bar companion from the same executable.
The menu has **Open UI** and **Quit bbflow**, which stops the server and its sessions.
If the menu fails, the server continues and writes the error to `server.log`. A restart
of the server restores the menu. See [macOS menu bar](notes/server.md#macos-menu-bar).

**Impact:** creates or opens the database, and appends server output to `server.log`.
It creates private data and lock files as needed. Before it serves requests, it
upgrades a supported older database format in one transaction. A failure rolls the
upgrade back and stops the start. Then it compacts the ended terminals that wait, for
at most one minute, and returns free pages of the file to the system. See
[database upgrades](notes/storage.md#database-upgrades) and
[compacted terminals](notes/storage.md#compacted-terminals).

## Open the web UI

```text
bbflow [--dir DIR] ui
```

The command verifies the server of the instance, then opens `http://localhost:PORT/`
in the default browser with `open` on macOS or `xdg-open` on Linux. It accepts no
positional arguments. When the browser does not open, the error includes the URL.

**Impact:** opens the browser. A missing or unverified server is an error before the
browser opens. The command starts no server or agent and changes no history.

## Stop the server

```text
bbflow [--dir DIR] server stop
```

The command asks the server of the instance to stop, and waits until the server
releases its database. When no server runs, the command removes a stale `server.json`
and succeeds. When a process owns the directory but its `server.json` is missing,
invalid, or points elsewhere, the command fails and stops nothing. The stop uses the
protocol version of the verified server, so it works across a protocol change.

**Impact:** stops all agents of that server, records their final output and status,
and closes the database. Connected browser views show the end. After the grace period,
the server ends agents that have not exited. The command never kills a process based
only on a stored PID. When the stop cannot be confirmed, the command returns an error.
On macOS, the menu companion closes too.

## Restart the server

```text
bbflow [--dir DIR] server restart
```

The command completes a stop, then starts a server from the invoked executable. Use it
after you replace the executable. When no server runs, it starts one. When the stop
fails, it starts no new server.

**Impact:** ends all active agents and keeps their history. The new server opens the
same database, applies pending database upgrades, and gets a new instance ID. It tries
the port of Settings first, then the earlier port. It does not resume agents or replay
input. The start of the new server can fail after the stop; then check the reported
error and log.

## Update bbflow

```text
bbflow [--dir DIR] update [--yes]
```

The command reads the latest macOS release. When the invoked executable is current or
newer, it changes nothing. A development build cannot update.

Before updating from v0.0.60 or earlier, use the old executable to run
`bbflow server stop`. If the update already replaced the executable and left the
old server running, choose **Quit bbflow** in the old server's macOS menu.
If the menu is unavailable, run `server stop` with a separate copy of the old
executable. Use the same instance directory. Then run `bbflow server start` with
the new executable. Stopping the server ends its active sessions.

When a server runs, the command checks its installed plugins against the release metadata.
It prints any compatibility warning before confirmation. It shows both versions, says that the
server stops and its sessions end, and asks `Continue? [y/N]`. Only `y` or `yes`
continues. Without a terminal on standard input, the command refuses unless you give
`--yes`. After the confirmation, it does these steps:

1. Download the release while the server continues.
2. Verify the checksum and the version of the executable.
3. Replace the executable with an atomic rename.
4. Start the new executable as an updater in its own session, so it continues when the
   server stop closes the terminal.
5. Stop the server, and wait until it releases its database.
6. Start the new version in the same instance directory, with the macOS menu.

The command shows the updater output, confirms that the new server answers, and prints
the two versions and the `bbflow ui` command. The updater also writes its output to
`update.log`. Ctrl+C stops only the display. When the new server keeps the port, open
browser tabs reconnect. After a port change, open the UI again with `bbflow ui` or the
**Open UI** menu item.

- When no server runs, the command only replaces the executable.
- Updates of one executable run one at a time.
- When another command changed the executable during the question, the update stops
  and changes nothing.
- The new server gets the environment of the command, without `GITHUB_TOKEN`.
- The executable must have the name `bbflow`. A symbolic link to it works. You need
  write access to its directory.
- `--dir` and `BBFLOW_DIR` select the instance to restart, not the executable to
  update. `BBFLOW_INSTALL_DIR` does not select it either.
- In a bbflow session, the server stop ends your terminal. The update continues, and
  `update.log` has its output.

The web UI can start the same update from Settings. See
[Update from the web UI](notes/install-update.md#update-from-the-web-ui).

**Impact:** contacts GitHub and replaces the executable. When a server runs, it stops
that server after the confirmation, which ends its sessions and saves their partial
history. A failure before the rename changes nothing. A failure after the rename leaves
the new executable; then run `bbflow --dir DIR server start`. Other instances of the
same executable keep the earlier version until they restart.

## List projects

```sh
bbflow [--dir DIR] project list [--json]
```

The list follows the sidebar order. The CLI cannot change that order.
In the sidebar, open the **Projects** menu and choose [Reorder projects](GUIDE.md#organize-projects).

Each line gives the project name and folder, separated by a tab. Use `--json` for an
array of project records. A path with control characters appears as a quoted string.
Project commands take the unique name of a saved project.
They ignore case for ASCII letters.

**Impact:** Reads the saved projects.

## Show a project

```sh
bbflow [--dir DIR] project show NAME
```

Print the project as JSON with its ID, name, folder (`workspace`), and creation time.

**Impact:** Reads one project from the list.

## Add a project

```sh
bbflow [--dir DIR] project add NAME PATH
bbflow project add backend ~/github/my-api
```

Give a unique name and an existing folder. The CLI resolves relative paths from the
current directory. Use `.` for that directory. See [Projects](PROTOCOL.md#projects)
for name and path rules.

**Impact:** Saves a project. Leaves the folder and its files unchanged.

## Edit a project

```sh
bbflow [--dir DIR] project edit [--name NEW_NAME] [--folder PATH] NAME
bbflow project edit --folder ~/github/my-api backend
bbflow project edit --name api --folder ./services/api backend
```

Give the current project name last. Supply at least one option. Use `--name` alone
to rename a project even if the old folder is missing. Use the new name in later
commands. The folder follows the same rules as [adding a project](#add-a-project).

**Impact:** Saves both changes together and keeps any omitted field. The project ID
stays the same. New project drafts use the updated folder. Existing drafts, sessions,
and worktrees keep their paths. The command moves no files and stops no processes.

## Remove a project

```sh
bbflow [--dir DIR] project remove [--yes] NAME
```

The command asks for confirmation. Use `--yes` to skip the question or to run without
a terminal.

**Impact:** Removes the project. Its sessions become standalone. Their history, files,
and running processes stay in place.

## List sessions

```sh
bbflow [--dir DIR] session list [--project NAME] [--archived] [--json]
```

Each line gives the full session ID, project name, status, and title, separated by tabs.
A standalone session has an empty project name. Use the ID as `SESSION` in the other
commands. A title can be empty. See [Session status](PROTOCOL.md#session-status) for
the meaning of each status. An idle agent can still be working.

The default list includes drafts. Pinned sessions come first in their saved order.
Use the [Pinned menu](GUIDE.md#pin-a-session) to change that order.
Use `--project` to select one
project, including its pinned sessions. Use `--archived` to list only archived sessions.
Use `--json` for an array of session summaries with the project name in `project`.
The CLI reads all pages. Changes during the read can move a session past a page boundary.

**Impact:** Reads the project list and session summaries.

## Show a session

```sh
bbflow [--dir DIR] session show SESSION
```

Print the session as JSON, including the project name, status, and any saved launch
settings, latest run, and managed worktree. This also works for drafts and archived sessions.
The optional `canSteer` field is true when the current chat tool supports
[`send --now`](#send-a-message) during the turn.

**Impact:** Reads the session without joining its terminal.

## Session options

Put flags before positional arguments. The commands below print the full session ID
on success, except for `attach`. They write notices to standard error.

| Group | Options | Effect |
| --- | --- | --- |
| Draft | `--name TITLE`, `--mode terminal\|chat` | Set the title and session mode for this draft only. |
| Draft | `--worktree`, `--worktree=false`, `--base REF`, `--branch NAME` | Choose a new Git worktree or use the existing folder. A nonempty base or branch selects a worktree. |
| Launch | `--tool NAME`, `--profile NAME` | Select an enabled tool and a profile by exact name. Use `Shell` for a shell. Switching tools resets the launch inputs and applies the new tool's defaults. |
| Launch | `--model MODEL`, `--effort LEVEL`, `--permission MODE` | Override individual profile choices. An empty value clears a choice. |
| Launch | `--input KEY=VALUE` | Set a plugin launch input. Repeat for different keys. |
| Message | `--message TEXT`, `--attach FILE` | Save text, files, or both. Use `-` for text from standard input. Repeat `--attach` for each file. |
| Message | `--handoff` | Print the available handoff prompt to standard error and include it before the text. |

Omitted options keep the saved settings. See [Preparation](notes/launch.md#preparation) for
new draft defaults. A command can save settings or upload a file before a later step
fails. Check the session ID in the error before creating another draft.

A new message needs an empty editor. Use `--send-draft` where listed to submit the
saved text and attachments instead. Review the editor first. A pending send blocks
another send. The CLI never retries a launch or a message automatically.
See [Drafts and file references](PROTOCOL.md#drafts-and-file-references) for limits.

## Create a session draft

```sh
bbflow [--dir DIR] session create (--project NAME | --parent SESSION) [OPTIONS]
```

Use a project name for a top-level session or a parent ID for a sub-session.
Accepts draft, launch, and message [options](#session-options).

**Impact:** Saves a new draft. Starts no process.

## Configure a session draft

```sh
bbflow [--dir DIR] session configure OPTIONS SESSION
```

Set one or more draft, launch, or message [options](#session-options) on an
unarchived draft. Use `session show` to inspect the saved launch settings.

**Impact:** Saves the changes without starting the session.

## Start a session

```sh
bbflow [--dir DIR] session start [OPTIONS] (--project NAME | --parent SESSION)
bbflow [--dir DIR] session start [OPTIONS] [--send-draft] SESSION
```

Create and start a draft or start an existing draft. Accepts draft, launch, and
message [options](#session-options). A chat requires a message. A terminal start
with a message requires a tool that accepts it at startup.
See [First message](PROTOCOL.md#first-message).

The command returns when the server accepts the launch. The session stays running.
A terminal starts at the size of the output terminal, or 80 columns by 24 rows when
the command cannot read the size. The CLI limits the size to 20–512 columns and
5–256 rows. The ID does not confirm agent readiness or message delivery.

**Impact:** Can save a draft, create a worktree, and start a terminal or chat turn.
A failure can leave a draft or a run. After a lost reply, check `session list` and
`session show` before you act.

## Fork a session

```sh
bbflow [--dir DIR] session fork [--draft] [OPTIONS] SESSION
```

Create a top-level session in the source project. Accepts draft, launch, and
message [options](#session-options). Use `--draft` to review the fork before launch.
The fork inherits history up to the fork point. It does not copy historical files
or the agent's live state.

**Impact:** Saves a new session with a fixed history cutoff. By default, starts it
and creates any requested worktree. The source can keep running.

## Continue a session

```sh
bbflow [--dir DIR] session continue [OPTIONS] [--send-draft] SESSION
```

Start another terminal in an ended session. Accepts launch and message
[options](#session-options). Defaults to the latest run's tool, choices, and inputs.
Choose `--tool` if the archive lacks the tool ID. Use `session send` for chats.

**Impact:** Starts a new process in the same workspace and keeps the session ID.
The earlier process stays ended. Only an explicit message or saved draft can
supply a first message.

## Send a message

```sh
bbflow [--dir DIR] session send [--now|--queue] [OPTIONS] SESSION [TEXT]
bbflow [--dir DIR] session send [--now|--queue] [OPTIONS] --send-draft SESSION
```

Give text as an argument in place of `--message`. Use `-` for standard input.
Other message [options](#session-options) apply. After a chat turn ends, use
`send` without either flag to start another turn. You can include launch options.
A Codex, Claude Code or ACP turn can wait for [approval in the web UI](notes/chat.md#approvals-in-a-chat).

During a chat turn, choose one flag. Both keep the launch settings and exclude
`--handoff`.

- `--now` sends an update to the running built-in Codex or Claude Code turn.
  It never starts a new turn. Use `--now --send-draft` to send a saved or
  queued message now.
- `--queue` saves one follow-up for the next turn. It starts only after a
  successful turn when the same tool can resume its native session. A stop or
  failure leaves the message in the editor.

**Impact:** A successful chat command confirms that the server accepted the new turn,
sent the update or queued the message. Check the chat for the agent's response.
In a live terminal, plain `send` sends the message and Enter to the current prompt.
**A shell can execute the message.** Check the prompt before sending. Multiple lines
and tabs require bracketed paste. A receipt confirms a PTY write. It cannot confirm
that an agent read the message or finished the task.

## Attach to a terminal

```sh
bbflow [--dir DIR] session attach [--fit] SESSION
```

Join a live terminal from an interactive terminal. The view shows the current
screen and accepts keyboard input. Use the browser for scrollback and mouse input.
Press Ctrl+] to detach. Ctrl+C goes to the shared terminal.

By default, resizing the window keeps the shared terminal size. If the window
becomes too small or another view makes the terminal too large, the CLI detaches
with an error. Enlarge the window or attach again with `--fit`.

**Impact:** All views share the process and can send input. With `--fit`, the CLI
resizes the shared terminal when it joins and when the window size changes.
Detaching leaves the session running.

## Rename a session

```sh
bbflow [--dir DIR] session rename SESSION TITLE
```

Use an empty title (`""`) to show the automatic title again.

**Impact:** Changes the user title. Keeps the session ID.

## Pin a session

```sh
bbflow [--dir DIR] session pin SESSION
```

Choose a top-level session outside the archive. See [Session pins](PROTOCOL.md#session-pins).

**Impact:** Pins the family.

## Unpin a session

```sh
bbflow [--dir DIR] session unpin SESSION
```

Give the ID of the top-level session.

**Impact:** Returns the family to its project or to Standalone.

## Archive a session

```sh
bbflow [--dir DIR] session archive [--yes] SESSION
```

Choose a draft or an ended session. A top-level session includes its unarchived
sub-sessions. The command lists those IDs and asks first when there are any.
Use `--yes` to skip the question. A sub-session can enter the archive on its own.

**Impact:** Hides the selected sessions from the default list, removes their pins,
and stops their side terminals. Keeps files and history.

## Restore a session

```sh
bbflow [--dir DIR] session restore SESSION
```

A top-level session includes its archived sub-sessions. Restoring a sub-session also
restores its parent.

**Impact:** Returns the sessions to the default list. Starts no process and restores no pin.

## Stop a session

```sh
bbflow [--dir DIR] session stop [--family] [--yes] SESSION
```

Use `--family` with a top-level session to include its sub-sessions. The command asks
first unless you pass `--yes`. It reports when nothing stopped.
See [Session stop](PROTOCOL.md#session-stop) for limits.

**Impact:** Stops the terminal, chat turn or idle ACP agent of each selected session. Side
terminals continue. The server keeps partial output and history.

## Search history

```text
bbflow [--dir DIR] history search (--project ID | --all) [--cursor JSON] TEXT
```

Use the ID from [`bbflow project show NAME`](#show-a-project), or pass `--all` to
include every project and standalone session. An unknown ID returns an error.
Quote the text as one argument. Use
`--` before text that starts with a dash.

The command uses [history search](notes/search.md#history-search) with case matching off.
It returns a JSON page of up to 20 matches with session and run IDs, dates and
context. If `more` is true, repeat the same search with `--cursor` and the `cursor`
object as one quoted JSON argument. `incomplete` means the scan hit a limit.
`preparing` means some recordings are still waiting for the server to process them.

**Impact:** Reads recorded history and live terminal rows. Starts no server or agent
and changes no session.

## Create an artifact

```sh
bbflow [--dir DIR] artifact create FILE.html|DIR
```

Run the command in a bbflow session. It uses `BBFLOW_SESSION` for the session ID.
Pass a regular `.html` or `.htm` file, or a folder with `index.html` at its root.
For example, `bbflow artifact create ./dist` uploads the whole build folder.
Use relative paths for scripts, styles, images, data and links between pages.
Check the folder for private files before you upload it.

Each file can be up to 64 MiB. A site can hold up to 1,000 files and 256 MiB
in total. The entry page must be nonempty UTF-8 HTML without null bytes.
Pass the actual file or folder. The CLI rejects a symbolic link as the input
and rejects hidden entries, symbolic links and special files inside a folder.
For a file name that starts with a dash, use `bbflow artifact create -- -report.html`.
Use a [self-contained site](notes/artifacts.md#html-artifacts). The command prints its URL.
With remote access on, it uses the configured HTTPS host. Otherwise it uses localhost.

**Impact:** Saves a private copy in the selected instance. The source files stay
unchanged. Removing the workspace keeps the copy.

## Update an artifact

```sh
bbflow [--dir DIR] artifact update ID FILE.html|DIR
```

Use the last part of the URL as ID. Run this in the session that created the page.
The same [file rules](#create-an-artifact) apply. The command prints the URL
for the current server address. Reload an open page to see the update.

**Impact:** Replaces the entire site, including its assets, in one transaction.
The archive keeps only the latest copy. The command leaves the source files unchanged.

## Query SQLite

```text
bbflow [--dir DIR] query SQL
```

Pass one quoted SQL query. SQL chooses the sessions and records to read. There is no
implicit session filter, also inside an agent. The query goes through the server, so
you need no SQLite program. It cannot read the [push credential tables](../cmd/bbflow/skill-search.md#other-tables).

```sh
bbflow query "SELECT id,title,workspace FROM sessions ORDER BY created DESC LIMIT 10"
bbflow query "SELECT run_id,row,text FROM search_rows WHERE text LIKE '%earlier decision%' ORDER BY seq LIMIT 20"
bbflow query "SELECT seq,kind,text FROM terminal_events('RUN_ID') WHERE seq>0 ORDER BY seq LIMIT 100"
bbflow query "SELECT name,sql FROM sqlite_schema WHERE type='table' ORDER BY name"
```

[`bbflow skill search`](#agent-guide) prints the tables, event kinds and more
examples. An ended terminal keeps its recording
only in compressed blocks, so read a recording with the `terminal_events(run_id)`
function. Archived sessions are in the results unless the SQL filters
`sessions.archived`.

The result is one JSON object with column names and row arrays:

```json
{"columns":["seq","text"],"rows":[[42,"example output"]],"truncated":false}
```

SQLite NULL becomes `null`, and a BLOB becomes base64 text. The server accepts only
read queries: `SELECT`, `WITH ... SELECT`, and `VALUES`, with an optional final
semicolon and comments. It rejects writes, schema changes, PRAGMAs, transactions,
attached databases, and multiple statements.

| Item | Limit | Above the limit |
| --- | --- | --- |
| Time of one query | 5 seconds | Error. |
| Rows in a result | 1,000 | `truncated: true`. |
| JSON size of a result | 8 MiB | `truncated: true`. |
| SQL text | 64 KiB | Error. |
| Columns in a result | 128 | Error. |
| One SQLite value or row | 1 MiB | Error. |
| SQLite query heap | 64 MiB | Error. |

For the next page of events, use `WHERE seq>LAST_SEQ ORDER BY seq` with a `LIMIT`. A
`LIKE` on `events.text` checks each output chunk alone, so it can miss a phrase that
spans two chunks.

**Impact:** uses a separate read-only connection. It does not change history, start or
stop agents, or block the recording. A missing server is an error.

## Storage report

```text
bbflow [--dir DIR] storage [--redact]
```

The command prints a Markdown report of the space that the database uses: totals,
bytes by column, event kinds, projects, the largest sessions, and growth by day. Event
counts and column bytes are exact. The sizes of each kind, project, session, and day
are estimates. See [Storage report](notes/storage.md#storage-report) for the method.

```sh
bbflow storage --redact > storage-report.md
```

The report shows project names, session titles, tool names, and the first 8 characters
of session IDs. It never shows terminal content or workspace paths. `--redact` replaces
project names and session titles with short IDs. The command prints a progress note to
standard error and the report to standard output. The server reads every event once,
so a large database can take some seconds. The read stops after 10 minutes. A reply
above the 16 MiB protocol limit gives an error and no report.

**Impact:** uses a separate read-only connection. It does not change history or block
the recording. A missing server is an error.

## Manage tools

```text
bbflow [--dir DIR] tool list
bbflow [--dir DIR] tool enable NAME
bbflow [--dir DIR] tool disable NAME
```

Use these commands to prepare tools from a setup script. Start the server first:

```sh
bbflow server start
bbflow tool enable 'Claude Code'
bbflow settings set default-tool 'Claude Code'
```

Each instance has a [built-in tool](notes/tools.md#built-in-tools) for Codex, Claude Code,
Antigravity, and Pi, and a plugin tool for each external [CLI plugin](PLUGIN.md) with
sessions. A title-only plugin, such as Apple, has no tool. To add a tool, such as
`codex --search`, install a CLI plugin with [`bbflow plugin add`](#manage-plugins).

- `tool list` prints one tool on each line, in the saved order: the name, the startup
  command, and `on` or `off`, divided by tabs. Use `settings get` for the tool IDs.
- `tool enable` and `tool disable` turn a tool on or off. A tool that is off is not a
  choice for new drafts and terminals. When `disable` turns off the default tool, Shell
  becomes the default tool, or the first other tool that is on when Shell is off. The
  command prints the new default tool.

Names match exactly after bbflow removes leading and trailing spaces. Put `--` before a
name that starts with `-`. Use `settings set shell` for the built-in Shell, and a
profile in Settings for a model, an effort, or permissions.

**Impact:** saves the change with a new settings revision. When another client saves
settings at the same time, the command applies its change again to the latest
settings. It starts no session and changes no drafts or sessions.

## Manage plugins

```text
bbflow [--dir DIR] plugin list
bbflow [--dir DIR] plugin add [--enable] [--reset-invalid-defaults] FILE
bbflow [--dir DIR] plugin remove ID
bbflow plugin validate [--test-commands] FILE
```

These commands list the built-in plugins, and install, update, remove, or check
external [CLI plugins](PLUGIN.md) while the server runs. See
[Add a CLI plugin](GUIDE.md#add-a-cli-plugin).

To install the [Code Puppy example](PLUGIN.md#code-puppy), run these commands
from the repository root with the server running.

```sh
bbflow plugin validate examples/code-puppy.json
bbflow plugin add --enable examples/code-puppy.json
```

- `list` prints each plugin on one line: ID, name, origin (`builtin` or `external`),
  capabilities (`session`, `title`, or `session,title`), program, and `on`, `off`, or
  `—` for a title-only plugin, divided by tabs.
- `add FILE` sends one JSON manifest of at most 128 KiB to the server, which installs
  or updates the plugin. `--enable` turns on the plugin tool of a new or updated plugin
  with sessions. A new plugin tool is off without it. `--reset-invalid-defaults` lets
  an update reset the saved settings that it makes invalid; without it, such an update
  fails and names them.
- `remove ID` removes the external plugin with the ID `namespace/name`. For example,
  `bbflow plugin remove community/code-puppy` removes Code Puppy. A built-in plugin
  cannot be removed.
- `validate FILE` checks a manifest without a server. It prints each error of the
  manifest, not only the first one: each unknown field with its place, then each rule
  that the manifest breaks. JSON that is not valid, or a value of the wrong type, gives
  one error, because the check cannot read the other fields then. `--test-commands`
  also runs its `models.command` and `usage.command`, and prints their normalized
  results.
- `add` reports only the first error of a manifest.

`add` and `validate` accept manifest versions 2 and 3. Use `-` for `FILE` to read
standard input. For example, `bbflow-work manifest | bbflow plugin add --enable -`
registers all tools of an [executable plugin](PLUGIN.md#executable-plugins).
`list` prints a line per tool with `plugin=ID` in its capabilities. Use that ID to
remove the whole plugin. The command leaves its executable on disk.
`validate --test-commands` checks model lists and usage for each tool.

See
[Plugin install, update, and removal](notes/tools.md#plugin-install-update-and-removal)
for the effects on saved settings.

**Impact:** `add` and `remove` change the saved plugins and tools and notify open
browser tabs. They start no session and do not restart the server. `list` only reads.
`validate` contacts no server, but `--test-commands` runs commands of the file on this
computer.

## Manage settings

```text
bbflow [--dir DIR] settings get [KEY]
bbflow [--dir DIR] settings set KEY VALUE
```

```sh
bbflow settings set appearance dark
bbflow settings set remote-host my-mac.example.ts.net
bbflow settings get default-tool
```

`settings get` prints the saved settings as JSON, with the field names of the
protocol, such as `defaultTool` for `default-tool` and `remoteOn` for `remote`. `shell`
is the opposite of `shellOff`. `settings get KEY` prints one value in the form that
`settings set` accepts. `settings set` changes one value and prints the saved value,
which the server can normalize.

| Key | Value |
| --- | --- |
| `appearance` | `system`, `light`, or `dark`. |
| `default-mode` | `terminal` or `chat` for new drafts. In JSON, `chat` is true for Chat and absent for Terminal. See [Session mode](notes/chat.md#session-mode). |
| `default-tool` | The name of a tool. `""` selects the built-in Shell. When two tools have the name, rename one in Settings. |
| `worktree` | `true` or `false`. `true` selects **Use worktree** for new drafts in Git folders. A new installation starts with `true`. |
| `base` | The default starting branch or commit. `""` selects `HEAD`. |
| `shell` | `true` or `false`. `false` turns off the built-in Shell. When Shell is the default tool, the first tool that is on becomes the default tool. |
| `update-check` | `true` or `false`. `true` lets the server check bbflow and executable plugins at its start and once a day. `false` stops only the daily check, and **Check now** in Settings still checks. A new installation and an upgrade start with `true`. See [Release check](notes/install-update.md#release-check). |
| `port` | A port from 1024 to 65535, or `0` for an automatic port. The server uses it from its next start. The save fails when another program holds the port, or when browsers refuse it, such as 6000. |
| `remote` | `true` or `false`. The switch of remote access. `false` keeps the host and the login. A new installation starts with `false`. |
| `remote-host` | The host name of this computer in Tailscale Serve, with an optional port. `""` removes it. |
| `remote-login` | The Tailscale login that can use remote access. `""` removes it. |

Remote access is on only while `remote` is `true` and `remote-host` and `remote-login`
are both set. After a save of one of these keys, the command prints the status of
remote access. A change applies at once and closes the open remote connections. While
remote access is on, each device where that Tailscale user is signed in can run
commands on this computer as you. See [Remote access](notes/server.md#remote-access) and
[REMOTE.md](REMOTE.md).

The title tool is not a settings key; use [`title-tool`](#title-tool).

**Impact:** the same as [`tool enable`](#manage-tools). A rejected value changes
nothing. A `port` change does not move the running server.

## Title tool

```text
bbflow [--dir DIR] title-tool list
bbflow [--dir DIR] title-tool show
bbflow [--dir DIR] title-tool set TOOL [--model MODEL] [--effort EFFORT]
bbflow [--dir DIR] title-tool test
```

```sh
bbflow title-tool set claude --model sonnet --effort low
bbflow title-tool set none
```

The title tool makes automatic session titles. `TOOL` is `none`, `codex`, `claude`,
`pi`, `apple`, or the ID of an installed external plugin that declares `title`. `apple`
is a built-in title-only plugin that uses the on-device model of macOS 27. `none` turns
automatic titles off and is the default. For another title command, install a
title-only CLI plugin. See [Title command](PLUGIN.md#title-command).

- `list` prints the ID and the exact command of each title tool.
- `show` prints the saved tool and its command, with the model and effort when the tool
  supports models.
- `set TOOL` runs the tool once with a fixed sample message, then saves it. Before the
  test, the command writes the tool and its command to standard error. When the test
  fails, or when another change of the title tool, a CLI path, or a plugin saves during
  the test, the command changes nothing and exits with code `1`. `set none` saves
  without a test.
- `--model` and `--effort` select the model and effort of a tool that supports models.
  Without them, `set` uses the defaults that `list` shows. An empty value adds no
  option. See [Title models](notes/titles.md#title-models).
- `test` runs the saved tool once and saves nothing. Use it after a sign-out or a CLI
  update.

A test can take up to 90 seconds. Ctrl+C cancels it, and nothing saves. Claude, Codex,
and Pi send the sample message to their provider with your sign-in. Apple keeps it on
the Mac. The test runs in the server environment, so the CLI must be on the PATH of
the server.

**Impact:** `set` saves the tool with a new settings revision after a passed test.
`list`, `show`, and `test` change nothing. No command starts a session or changes the
titles of existing sessions.

## Agent guide

```sh
bbflow skill
bbflow skill search
bbflow skill operation
```

The executable includes three Markdown guides for agents. Each guide matches
the installed version.

- `bbflow skill` prints the [overview](../cmd/bbflow/skill.md), including the
  session variables and when to use each guide.
- `bbflow skill search` prints the [search guide](../cmd/bbflow/skill-search.md).
  It covers literal search, SQL scope, tables, event kinds, examples and limits.
- `bbflow skill operation` prints the [operation guide](../cmd/bbflow/skill-operation.md).
  It covers session inspection, sub-sessions, workspaces, starts and follow-ups.

The top-level help points to the overview. A handoff folder points to the
search guide. The [message editor](notes/message-editor.md#add-to-message-menu) lets the user
include a short prompt that names a guide.

**Impact:** Each command prints text only. It reads no history, contacts no
server and starts no agent.

## Exit codes

A successful command exits with code `0`. An error prints a message to standard error
and exits with code `1`.
