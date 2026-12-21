# bbflow — Current Specification

bbflow has a separate background server and a browser workspace. See [GOAL.md](GOAL.md)
for continuation, imports, and richer workspace goals.

Follow these rules when you change this file:

- Describe what is implemented now: the behavior, architecture, rules, and limits that
  later changes must keep. Leave out plans, removed features, and earlier behavior.
- Keep the text at a high level. Write only what a later change must know and cannot
  see quickly in the code.
- Leave out the details of the UI, such as the layout, the sizes, the focus moves, the
  dialog texts, and the element IDs. Name a control only when a rule needs it.
  [GUIDE.md](GUIDE.md) has the steps and the labels of user tasks.
- Leave out details that the code or the tests show, such as error texts, the order of
  checks, and the cases of a test.
- Leave out temporary workarounds and investigation results. Explain a temporary
  workaround in a code comment. Add its removal to [PLAN.md](PLAN.md).
- Put the details of a change, its reasons, its alternatives, investigation results,
  and one-time manual checks in the commit message or the pull request description.
  See [Pull requests](DEVELOPMENT.md#pull-requests).

## Contents

Each section starts with a summary. The sub-sections after the summary give the exact
rules. A "Limits" sub-section gives the limits of one feature.

| Section | Contents |
| --- | --- |
| [Architecture and build](#architecture-and-build) | The server, its clients, the dependencies, and the build. |
| [Commands](#commands) | The scope of the CLI. COMMANDS.md has the reference. |
| [Release installation](#release-installation) | The installer, `bbflow update`, the release check, and the update from the web UI. |
| [Server lifecycle](#server-lifecycle) | Start, stop, and restart, the loopback address and port, remote access, and the macOS menu bar. |
| [Web client](#web-client) | Each feature of the web UI. See the second table. |
| [Terminal runtime](#terminal-runtime) | Launch, recording, signals, exit, and scrollback of a terminal. |
| [Session views](#session-views) | Shared views, the terminal size, frames, and the order of the session list. |
| [Concurrency and recovery](#concurrency-and-recovery) | Shared workspaces, SQLite access, panics, and recovery after a crash. |
| [History and storage](#history-and-storage) | The archive, the row log, compacted terminals, database upgrades, read-only SQL, the storage report, and data handling. |
| [Limitations](#limitations) | The limits that apply to bbflow as a whole. |
| [Validation](#validation) | The checks of each feature, in the order of the feature sections. |

The Web client section has these features:

| Feature | Contents |
| --- | --- |
| [Page and connection](#page-and-connection) | The page URL, the server check, RPCs, the favicon, and the home screen icon. |
| [Page messages](#page-messages) | The place of each warning and error. |
| [Mobile layout](#mobile-layout) | The layout of a very narrow window: the sidebar drawer, the short toolbar, the message editor, the file list, the on-screen keyboard, and the terminal keys. |
| [Sidebar](#sidebar) | Projects, session groups, width, refresh, the open of a session, and stops from the row menu. |
| [Home](#home) | The page at `/` groups the live sessions of all projects by status. |
| [Session families](#session-families) | Sub-sessions and their parent. |
| [Pinned sessions](#pinned-sessions) | The Pinned section of the sidebar and the pin rules. |
| [Archive](#archive) | Archive and restore of drafts and ended sessions. |
| [Projects and launches](#projects-and-launches) | Projects, the project menu, Start terminal, the shell, the terminal view, and reconnection. |
| [Session preparation, settings, and worktrees](#session-preparation-settings-and-worktrees) | The Settings window, the profiles of the tools, built-in tools, CLI plugins, tool types, model lists, permission modes, the message at the start, the launch preparation of a session, and managed worktrees. |
| [Usage limits](#usage-limits) | The Usage dialog, the check of each agent CLI, and the cache of the server. |
| [Session status](#session-status) | The session statuses, the sidebar icon, the session toolbar, and the More actions menu. |
| [Session titles](#session-titles) | User titles, derived titles, and the title tools. |
| [Message editor](#message-editor) | Send, the ＋ menu, saved prompts and their groups, the shared draft, sent messages, and attachments. |
| [Sent messages in the terminal](#sent-messages-in-the-terminal) | The positions of the sent messages in the terminal: the message bar, the marks, the steps, and the jump to another terminal. |
| [Continue in a new terminal](#continue-in-a-new-terminal) | A new terminal in an ended session, with the handoff folder, the prompt, and the handoff block. |
| [Chat sessions](#chat-sessions) | Sessions that show the steps and reply for each message. |
| [Session forks](#session-forks) | A new session that inherits the history of another session up to the time of the fork. |
| [Earlier terminals](#earlier-terminals) | The terminal selector and the read-only view of an earlier terminal. |
| [History search](#history-search) | Search of the rows that the terminals showed, and the jump to a result in its terminal. |
| [HTML artifacts](#html-artifacts) | Private interactive pages saved by a session. |
| [Workspace pane](#workspace-pane) | The pane that shows Search, Messages, Changes, Files, or Terminal. |
| [Changes pane](#changes-pane) | The Changes and Files views, images, the Markdown preview, and the file menu. |
| [Side terminal](#side-terminal) | An ad hoc shell in the session workspace, without a recording. |

## Architecture and build

bbflow is one self-contained Go executable. A detached server owns the pseudo-terminals
(PTYs) and SQLite. The browser UI and the CLI are clients of that server. The
executable embeds the web UI, so the deployed binary needs no other files.

- Clients use [Connect RPC](PROTOCOL.md#transport) with Protobuf over HTTP.
  Terminals, subscriptions, and uploads use bidirectional streams over WebSocket.
  The [build](DEVELOPMENT.md#connect-rpc) generates field assignments between Go
  models and Protobuf messages. It also generates typed calls and model readers
  for the browser. The browser rejects integers outside the safe JavaScript range.
  HTTP also serves the web UI and the [artifact viewer](PROTOCOL.md#artifact-viewer).
- The server owns the terminal screens in a headless emulator, independently of client
  connections.
- Database access stays inside the history package. Ordinary client commands do not
  open the live database. Embedded SQL migrations upgrade older formats at server
  startup. See [database upgrades](#database-upgrades).

### Go core

Clients and the server use `connectrpc.com/connect/v2` and
`google.golang.org/protobuf`. Connect uses `github.com/coder/websocket` for
bidirectional streams. Only tests use `github.com/gorilla/websocket`.

The core uses `github.com/creack/pty`, `golang.org/x/sys`, `golang.org/x/term`,
and the pure Go SQLite driver
`github.com/ncruces/go-sqlite3`. The server uses `github.com/SherClockHolmes/webpush-go`
to encrypt [chat notifications](#chat-notifications) and sign Web Push requests.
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
| `history.ArtifactID` | The ID of an [HTML artifact](#html-artifacts). |
| `history.ProfileID` | The ID of a profile of a tool. |
| `history.RunStatus` | The stored status of a run. |
| `history.PreparationState`, `history.WorktreeState` | The stored state of a draft and its launch, or of a managed worktree. |
| `history.EventKind` | The kind of an event. |
| `protocol.SessionStatus` | The status of a session that the UI shows. |
| `protocol.UpdateState` | The state of an update offer. |
| `plugin.ID`, `plugin.Origin` | The identifier (`codex`, `namespace/name`) and origin (`builtin`, `external`) of a CLI plugin or tool. |
| `plugin.ModelSource`, `plugin.EffortStyle`, `plugin.MessageArgStyle` | The model list source, the thinking effort style, and the style of the `message` argument of a mode of a CLI plugin. |
| `plugin.Mode` | A [mode](PLUGIN.md#modes) of a CLI plugin: `terminal`, `chat`, or `title`. |
| `plugin.InputID` | The ID of a [launch input](PLUGIN.md#launch-inputs) of a CLI plugin. |
| `history.ChatStepKind`, `history.NativeSessionID` | The kind of a step of a [chat turn](#chat-sessions) and the native session ID from the CLI. The `protocol` package aliases both types. |
| `plugin.StepKind` | What a [startup step](PLUGIN.md#startup-steps) of a CLI plugin types. |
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
copy of each bundle. See [Client configuration](PROTOCOL.md#client-configuration)
for the cache rules.

`cmd/bbflow-demo`, the tool of the demo-instance project skill, restarts only an
instance that it seeded. Releases do not include it. See
[DEVELOPMENT.md](DEVELOPMENT.md) for the build, check, and release commands.

## Commands

The CLI opens the UI, manages the server, projects, and sessions, and edits tools,
plugins, and settings. It also runs read-only SQL queries, prints a storage report and
the agent guide, and updates the executable. The CLI resolves project names to stable
IDs through the same server API as the web UI. [COMMANDS.md](COMMANDS.md) describes
each command, its options, its output, and its effects.

The CLI uses the server's draft, launch, chat, and fork operations. A terminal
view requests the current screen, acknowledges rendered frames, and sends keyboard
input. The server keeps the PTY and scrollback. A CLI send targets one run and one
draft revision. The server checks the revision and uses the live paste mode.
The CLI clears only the pending revision that the PTY acknowledged.

## Release installation

GitHub Releases provide versioned macOS archives, checksums, and `install.sh`. One
POSIX shell installer does the first installation and each `bbflow update`. The server
of a release build also checks for a newer release, and the web UI can start the
update. There is no automatic update.

### Installer

The installer supports macOS on Apple Silicon (`arm64`) only. It uses curl and macOS
plutil. An optional `GITHUB_TOKEN` authenticates the GitHub API requests. The installer
passes the token to curl through standard input, never in process arguments or a file.

- The installer resolves the latest full release once and downloads from that tag.
  `--version X.Y.Z` selects a release and can reinstall or downgrade. An install of the
  latest release keeps an equal or newer installed release.
- It installs into `~/.local/bin`. `BBFLOW_INSTALL_DIR` overrides this default, and
  `--dir` overrides both. Each override must be an absolute path.
- It verifies the SHA-256 checksum before it reads the archive. It checks the version
  of the new executable before an atomic rename in the same directory. A failure before
  the rename keeps the existing executable.
- It rejects a destination that is a symlink. It removes its temporary files on exit.
  It does not edit PATH, require sudo, change history, or restart a server.
- `--check` compares the versions. It changes no files and downloads no binaries.

#### Limits

- There are no Linux or Windows packages, no Homebrew package, and no Apple Developer
  ID signing or notarization.

### Update

`bbflow update` installs the latest release over the invoked executable. When a server
of the selected instance runs, the command asks first, and then restarts that server.
The restart stops all live sessions. See [Update bbflow](COMMANDS.md#update-bbflow) for
the question, the steps, and the output.

- The command runs the embedded installer. It never runs a remote installer script. It
  first runs the installer with `--check`. When the executable is current or newer, the
  command stops before it contacts the server.
- A live server holds the archive lock and passes identity verification for any
  protocol version. The server does not report its release version, so the command
  does not compare it. When a server holds the lock but fails verification, the command
  fails and changes nothing.
- When a server is shutting down, the command waits up to 15 seconds. If the shutdown
  does not finish in that time, the command fails. Otherwise it continues as when no
  server runs.
- After the question, the command locks the directory of the executable with `flock`.
  Thus updates of one executable run one at a time, also for different instance
  directories. A second update waits. Under the lock, the command fails without a
  change when another command changed the executable.
- The command installs exactly the checked version while the server continues. Then it
  starts the new executable as the updater. The updater runs in a new session
  (`Setsid`) and ignores SIGHUP and SIGINT.
- The updater takes the lifecycle lock of the instance. It stops the server only when
  the verified instance ID matches the ID that the command recorded before the
  question. If another server runs, the updater does not stop it and reports an error.
  Then the updater waits for the release of the archive lock and starts the new version.
- The command requires a new verified server instance, not only the exit status of the
  updater. If the start fails, the new executable stays and no server runs.
- Hints and recovery commands name the selected instance with a quoted `--dir`. A hint
  without `--dir` could stop the sessions of the default instance.

#### Interface between versions

The updater is a newer version than the command that starts it. The environment
variables `BBFLOW_UPDATE_CHILD` and `BBFLOW_UPDATE_INSTANCE`, and the locked directory
as file 3, are the interface between the two versions. Keep their names and meaning
stable.

- The lock lasts until both processes close file 3. Thus the updater holds it until it
  ends, also when the command ends early. An updater without file 3 fails.
- The updater marks file 3 close-on-exec at once. Thus the new server, its menu, and
  its sessions never inherit the lock.
- The updater environment has no `GITHUB_TOKEN`, because each session gets the
  environment of the new server.

### Release check

While the [Updates setting](#updates-setting) is on, the server of a release build on
macOS checks for a newer release. It checks at start and then once a day. **Check now**
in Settings checks at once, also while the setting is off. Development builds, other
platforms, and a renamed executable do not check. For a renamed executable,
`server.log` tells why.

- A check runs the embedded installer with `--check`, so it downloads no binaries. The
  result stays only in server memory.
- The next daily check runs 24 hours after the previous check, also after **Check now**.
  A settings save applies at once. When the setting turns on after a check is due, the
  check runs at once.
- A failed check keeps the offer of the last successful check. It writes its reason to
  `server.log`.
- A check that ends during an update applies only if the update fails.
- The server offers the newer of the latest release and the executable on disk, when
  that version is newer than the running version. Another instance can install a
  release into the same executable. When the executable on disk has the offered
  version, the offer only restarts the server.
- The installer of a check or a server update runs in its own process group. Server
  shutdown stops that group and its curl requests at once. The update command keeps the
  installer in the process group of its terminal, so Ctrl+C stops it.

A release publishes `release.json` with its `version` and the list of supported
`pluginApiVersions`. The installer reads this file for a newer release
and when the executable on disk already matches the published release.
If the executable is newer than the published release, its compatibility is unknown. bbflow
compares the APIs and warns about incompatible plugins. Missing or mismatched
metadata gives a warning when plugins are installed. Neither warning blocks the
bbflow update.

The same schedule and **Check now** run the [plugin checks](PLUGIN.md#executable-plugins)
in parallel, including on development builds. A failed plugin check clears only
that plugin offer. A newer plugin that requires an unsupported API shows a warning
without an install action. When both offer updates, the card also compares the
API of the new plugin with the APIs of the offered bbflow release.
The server accepts only the confirmed plugin ID, version
and offer revision. A replacement or removal invalidates only that plugin's
offer and pending check, even when a replacement keeps its version.

A plugin update runs its executable and reads the new manifest. The server applies
the [plugin update rules](#plugin-install-update-and-removal) without a reset.
When validation fails, SQLite keeps the previous settings. The executable may
already have changed. The server cannot undo that change. A successful plugin
update refreshes all views without a server restart.

### Update from the web UI

The **Updates** card of Settings shows the release check state, which the
[status watch](PROTOCOL.md#release-check-state) sends to every view. After the user
confirms an offer, the server installs the release and restarts itself. The restart
stops all live sessions. See [Update bbflow](GUIDE.md#update-bbflow) for the steps.

#### Updates card

The card shows the running version, the path of the instance directory, and the state
of the last check. It also shows the reasons of a failed check and of a failed update,
and the action of an offer that can start. Without a connection of the status watch,
the view does not know the state or the live sessions. Then the card waits, and an open
dialog closes.

#### Dot on Settings

The **Settings** button of the sidebar shows a dot for an offer that can start, and a
red dot for a failed update. A click on it opens the **Updates** card. The page bar
shows an update in progress instead of the dot.

#### Confirmation and server steps

The dialog names the live sessions that the restart stops. A confirmation applies only
to the revision of the offer that the dialog showed. Before the view sends
`update-start`, it saves its message draft and its project draft form. The offer can
change, or the status watch can lose its connection, during the start. If that start
fails, the dialog allows no other attempt. The user must open the update again with
current data.

The server then does these steps in the background:

1. Lock the directory of the executable, as the update command does. If another update
   holds the lock, fail at once.
2. Read the version of the executable on disk. Fail without a change when it is newer
   than the offered version, or when the offer only restarts and the executable has
   another version. Then check again at once, also while the setting is off.
3. When the executable has an earlier version, download, verify, and install the
   offered release while the server continues.
4. Start the updater with the [interface](#interface-between-versions) of the update
   command. The updater stops this server and starts the new version.

- A failure before step 4 leaves the server running. A failure before the rename also
  leaves the executable unchanged. The card shows the reason, and the user can try
  again.
- If the updater ends while the server still runs, the card shows that the restart
  failed and names `update.log`.
- A server that stops during the download stops the installer and does not start again.
  If it stops after the rename, the next server start uses the new executable.
- When the new server keeps the port, Connect tabs reconnect and reload. A tab with an
  edit that was not saved keeps the edit and asks the user to reload. See
  [Reconnection after a server restart](#reconnection-after-a-server-restart).

## Server lifecycle

One detached server owns each instance directory. `bbflow server start`, `stop`, and
`restart` control it. An archive lock and a verified connection make sure that a
command never starts a second server or stops another process. See
[COMMANDS.md](COMMANDS.md#start-the-server) for the commands. See
[Connections and requests](PROTOCOL.md#connections-and-requests) for the greeting, its
verification, and the shutdown request, and [Transport](PROTOCOL.md#transport) for the
protocol version.

### Lifecycle commands

- Lifecycle commands run one at a time within an instance directory.
- The server publishes its connection information atomically in `server.json`, with
  private permissions. The file is disposable.
- When the archive lock is free, a lifecycle command can discard a stale `server.json`.
  It never uses a saved PID or port to stop a process.
- When the lock is held, a lifecycle command requires a verified server connection. It
  fails when the connection information is missing, malformed, or mismatched. A held
  lock without `server.json` occurs only while a server starts.
- When the lock is held and the port refuses connections, the server is shutting down.
  Then `start`, `stop`, and `restart` wait up to 15 seconds for the lock release. They
  do not report an unverified server.
- A failed stop does not start a replacement.

#### Shutdown

A server shuts down in this order:

1. It closes the listener and allows one second for HTTP responses to finish.
2. It waits for RPC handlers and agent cleanup. Each view has up to five
   seconds to finish before the server cancels the stream.
3. It closes SQLite.
4. It closes the pipe to its [menu companion](#macos-menu-bar) and waits for it.
5. It removes `server.json`, unless the file belongs to another server instance.
6. It releases the archive lock.

### Loopback address

The server listens only on `127.0.0.1` and `::1`. It holds its port at both addresses,
so no other program can take the requests for `localhost`, which the UI URL uses. A
system without IPv6 loopback uses `127.0.0.1` only. The CLI connects to `127.0.0.1`.
Another device reaches the server only through [remote access](#remote-access).

### Port selection

At start, the server tries the `port` from Settings, then the last port that it used. A
port is usable only when it is free at both addresses. When other programs hold both
ports, the server uses a free port from the operating system. Settings keeps its port,
so the next start tries that port again.

A local program that takes the port while bbflow is stopped gets the requests of open
tabs. The greeting check cannot authenticate that program. A program that gives another
directory, or an incomplete greeting, fails the check, and the tab does not reload.

### Remote access

Remote access lets a browser on another device, such as a phone, use the web UI. A
reverse proxy on the computer of the server forwards the requests to the loopback port.
The supported proxy is [Tailscale Serve](https://tailscale.com/kb/1312/serve). Remote
access is off by default. A remote page has the same UI and operations as a local page.
bbflow does not start, change, or stop Tailscale Serve.

See [REMOTE.md](REMOTE.md) for the setup, [Remote host](PROTOCOL.md#remote-host) for the
exact request checks, [Remote access in Settings](#remote-access-in-settings) for the
page, and [COMMANDS.md](COMMANDS.md#manage-settings) for the settings keys.

#### Remote access settings

Remote access is on only while the switch, `remoteOn`, is on and both values are set.
`remoteHost` is the Host of the remote requests. `remoteLogin` is the Tailscale login
that can use remote access. [Settings](PROTOCOL.md#settings) gives the accepted values.

- `remoteHost` cannot be an IP address or a name that ends in `localhost`.
- A new database starts with the switch off. An upgrade turns it on only when both
  values are saved. See [Formats](#formats).
- The switch and each value save alone. Only a save of the switch turns it on. The
  values stay when the switch turns off.
- A change of the switch or of a value is in effect before the reply to its save. It
  cancels other remote RPCs, and it keeps the local ones.
  Thus a remote view that turns the switch off cannot turn it on again.

#### Remote requests

A request is local only when its Host is a loopback host name and it has no header of
a reverse proxy, such as `X-Forwarded-Host`. Another request needs the Host
`remoteHost`, the switch on, and exactly one `Tailscale-User-Login` header with the
value `remoteLogin`. See [Host and Origin](PROTOCOL.md#host-and-origin) for the exact
checks.

Tailscale Serve keeps the Host of the client, but it sets `X-Forwarded-Host` on each
request. Thus a loopback Host through the proxy is never local, also while remote
access is off. Tailscale Serve removes the `Tailscale-User-Login` headers of the client
and sets its own for a user device. A request through Tailscale Funnel has no login,
so the server rejects it.

#### Limits

- Remote access admits one host name and one Tailscale login.
- Each device where that Tailscale user is signed in can run commands as the user of
  the server. A lost device needs removal from the tailnet.
- The server has no password and no TLS of its own. Tailscale supplies the encryption
  and the user identity.
- The checks do not authenticate local programs. Such a program can already use the
  loopback host.
- A device with a Tailscale tag has no login, so the server rejects its requests.
- A login with characters outside printable ASCII cannot be saved.
- **Open in browser** needs a local connection. **Show in Finder** acts on the computer of the server.
  `bbflow ui`, the menu bar, and the server start message use the `localhost` URL only.
- The web UI does not work below a path of the proxy.
- Another application at a path of the same HTTPS host and port has the browser origin
  of bbflow, so its scripts can use bbflow. The remote host needs an HTTPS port that
  serves only bbflow.
- Tailscale Serve forwards to a port number. When the server
  [selects another port](#port-selection), the address reaches the program that holds
  the earlier port.
- A reverse proxy that sets no proxy header makes its requests with a loopback Host
  local. A TCP forwarder, such as `tailscale serve --tcp`, sets no header. The settings
  give no protection for a port that it exposes, also while remote access is off.
- The checks with a real Tailscale Serve proxy used one Mac with Tailscale 1.104.7 and
  one iPhone. No check used a real Funnel request, a device with a tag, or another
  reverse proxy, and no check of the switch used a real Tailscale Serve proxy.

### macOS menu bar

On macOS, each new server launches a menu bar companion from the same executable,
without an `.app` bundle. Its menu has **Open UI** and **Quit bbflow**. Other platforms
do not load native menu code. A failed or killed companion does not stop the server or
its sessions.

- Only builds with the link-time variable `main.menuBar=off`, which automated tests use,
  launch no companion.
- The companion verifies its parent before it enters the AppKit event loop. It requires
  a logged-in macOS desktop.
- The server owns an inherited pipe to the companion. At shutdown, it kills a companion
  that does not exit within three seconds, through the original process handle.
- A server crash also closes the pipe and removes the icon. This does not prove that the
  agent processes of the crashed server stopped.
- Open UI uses the verified home-page opener of the CLI.
- Quit keeps the connection information that the companion verified at its start. It
  verifies that identity again on the shutdown connection, without a new read of
  `server.json`. Thus an old menu cannot stop a replacement instance, also one on the
  same port. Quit waits until the lifetime pipe of the server closes.
- For an instance directory that is not the build default, the Quit label shows an
  instance tag in place of the version. The tag adds a hash of the canonical path to
  the folder name, so folders with the same name get different tags.

#### Limits

- The server does not launch the companion again. To restore it, restart the server.
- There are no native notifications, login items, settings, or global shortcuts.

## Web client

The web UI is one page in a browser tab. A sidebar lists the projects and their
sessions, and the main area shows one session: its terminal, its message editor, and an
optional workspace pane.

### Page and connection

The page renders titles, errors, and recorded output as text, never as HTML. Each tab
has its own selected session. Tabs can share a session, and every tab can type and send
messages. See [Session views](#session-views).

[`bbflow ui`](COMMANDS.md#open-the-web-ui) and the **Open UI** menu item open the page.
The favicon and the iOS home screen icon show the [logo](DEVELOPMENT.md#logo).

The page checks each WebSocket greeting against the `GetServerInfo` reply. A changed server
requires a reload from its current URL. A content security policy limits scripts and
network access to the origin of the page, and it blocks framing. The server serves the
terminal libraries locally. See [Browser access](PROTOCOL.md#browser-access).

The tab cancels most calls after 12 seconds. A lost reply leaves delivery
uncertain. The tab never resends a command or input after a lost reply. The
[chat view](#chat-view) can retry a failed read. Each terminal and subscription
has its own stream and heartbeat. An upload has 12 seconds plus the time that
its data needs at 1 Mbit/s.

### Closing dialogs

An outside click closes **Usage**, Markdown preview, **Settings**, or the tool options
dialog. If a bbflow confirmation is open, the click dismisses only that confirmation.
It never confirms an action. For example, clicking outside **Discard changes?** keeps
the editor open with its edits. The browser controls the plugin update confirmation.

The page uses `closedby="any"` for native dismissal. Browsers that lack `closedby`
use `requestClose()` when available. The click must start and end outside the dialog.
Settings handles outside clicks itself so it can check for unsaved edits.

**Add project**, **Edit project**, **Rename session**, both reorder dialogs, and
**Unsaved message** ignore outside clicks because closing them can discard work.
Use the close or cancel button or press Escape.

### Page messages

The page has no general message banner. Each message shows next to the item that it is
about, such as the [hint below the terminal](#session-toolbar). A failed action
without such a place shows an error toast. Preact renders the three newest
[error toasts](../web/src/toasts.tsx). Each stays until the user closes it or a
newer toast takes its place.

- A start warning, such as a failed base fetch, shows in the subtitle line of the
  session until the page reloads. bbflow does not record it.
- A failed list refresh and a failed connection at page load show above the session
  list and at the top of [Home](#home).
- An update in progress and a server restart show in a bar at the top of the main area.
  A failed update removes the update bar and shows in the [Updates card](#updates-card).
  After a server restart, the restart message also appears above the message editor
  for a [new terminal](#bar-of-a-new-terminal) until the page reloads. If the tool
  options dialog or phone editor is open, the message appears there.

Archive, restore, stop, and worktree removal ask for no confirmation. Project removal
asks first. A [stop from the sidebar](#stop-from-the-sidebar) asks first while a session
to stop is running.

### Mobile layout

A window of 700 pixels or less uses the mobile layout, also on a desktop computer. The
page then shows one part at a time. The sidebar is a drawer, and the main area under
the open drawer takes no focus and no input. A change of the width changes the layout
at once and keeps the selected session and the [shown view](#view-switch).

#### Message editor in the mobile layout

On a phone, the message editor of a session with a terminal is a pop-up. A phone is a
device whose main pointer is a finger, in the mobile layout. The **✎** button of the
[terminal keys](#terminal-keys) opens the pop-up. A mark on **✎** shows that the editor
holds text, a file, or a pending draft.

While the pop-up is open, the terminal pane below it gets no focus and sends no input.
**✕** closes the pop-up and keeps the draft. The pop-up also closes after a send that
reached the terminal, and when an action shows a terminal or leaves the session view.
In an ended session, **✎** opens the pop-up with the
[tool button](#bar-of-a-new-terminal) and **Start new terminal**.

In a Home Screen web app on a phone, the chat message editor uses a fixed radius of
48 CSS pixels for both bottom corners. The radius stays the same even on screens
with square corners. The buttons move inward without reducing the height of the
transcript. The editor uses its usual corners and button positions while the
on-screen keyboard shows.

#### On-screen keyboard

While the on-screen keyboard of a phone shows, the page takes the position and the
height of the visual viewport. The page detects the keyboard from the visual viewport at
each window width. On a touch device that is not a phone, the page hides the message
editor while the keyboard shows and the session terminal has the focus.

The harbor is the illustration above the draft editor. On phones, the harbor and
the top of the editor stay in place as the keyboard opens and closes.
The harbor hides if the editor needs the space for two rows, attachments, and
buttons. Long messages scroll inside the editor.
One tap on **＋** opens the menu for attachments and saved prompts. One tap on
**Next** opens the session options. Both actions dismiss the keyboard.
The menu and the options use the full page height as the keyboard closes.
Focusing a text field resizes the page for the keyboard again.

The toolbar hides unless it has focus when the space above the keyboard is
less than 260 CSS pixels for the message or 340 CSS pixels for the options.
When the options need more space, the draft scrolls to the focused field.

A terminal keeps its [PTY size](#terminal-size) while the keyboard shows, so the view
shows a part of the rows. These rules apply to the session terminal whenever its area is
smaller than the terminal, and to the [side terminal](#side-terminal) while the
keyboard shows:

- The view shows the last rows, or the cursor row as the last shown row when the cursor
  is above them. The shown part follows the cursor after each frame and cursor movement.
- A [finger drag](#touch-scroll-in-a-terminal) and a jump to a sent message or to a
  Search history result move the shown part. It then stays after frames and cursor
  movements.
- Typed input, a terminal key, a change of the keyboard, a new PTY size from another
  view, and **Latest output** show the cursor row again.
- When the keyboard goes away, the side terminal shows all rows and asks for the size
  that fits.

An open of a session terminal makes the keyboard go away before its first fit. See
[Size of a session view](#size-of-a-session-view).

#### Terminal keys

The on-screen keyboard of a phone has no Esc, Tab, Ctrl, or arrow keys. Thus a row of
terminal keys shows below the session terminal and the [side terminal](#side-terminal).
The row shows when the main pointer of the device is a finger, at each window width. It
has Esc, Tab, Shift+Tab, Ctrl, the arrow keys, and Enter. A held arrow key repeats.

- A key sends the bytes of that key of a keyboard to the terminal, as user input. The
  arrow keys follow the cursor key mode of the application.
- A tap does not move the focus. **Ctrl** gives the focus to the terminal and applies to
  the next typed character: `a` to `z`, `@`, `[`, `\`, `]`, `^`, `_`, `?`, or a space.
- The keys are off while the terminal takes no input.
- The row of the session terminal ends with a separate round **✎** button. It focuses the
  [message editor](#message-editor) and sends no input. On touch devices the keys,
  terminal selector, and return button are at least 44 CSS pixels tall.

#### Limits

- iOS zooms the page when a text field with a font smaller than 16 pixels gets the
  focus. The text fields of the mobile layout thus have 16 pixels. A phone in landscape
  orientation is usually wider than 700 pixels. It then uses the regular layout, where
  iOS zooms the page.
- The terminal keys have no Alt, function, Page Up, or Page Down key. They take the
  height of one row from each terminal on a touch device.
- On a phone, a pending draft from another view shows only as the mark on **✎**. The
  status of a start that keeps its message shows only in the pop-up.
- A pinch zoom while the keyboard shows gives the page the full window height again.
- A phone reaches the server only through [remote access](#remote-access), which is off
  by default.

### Sidebar

Preact renders the [session list](../web/src/session-list.tsx) and its row menus.
An open menu keeps its row while the status watch updates the available actions.
Preact also renders the [project and session forms](../web/src/session-dialogs.tsx)
inside native dialogs. An error leaves the edits in place for a retry.

The sidebar lists projects in the order that the server saves for all clients.
New projects come last. A rename keeps the position of the project.
[Pinned](#pinned-sessions) appears above the projects when at least
one family has a pin. The heading shows the count. Each pinned row shows its
project or workspace. Each project lists drafts and started sessions together in
[session list order](#session-list-order). Sub-sessions stay with their parent.
Archived keeps its project groups.

Project names use larger, bolder text than session titles. Sub-session titles use
slightly smaller, lighter text. The ⋯ buttons for **Pinned**, **Projects**, individual projects,
and sessions share one column. On touch devices, each button measures 44 by 44 pixels.
Both lines of a session row leave room for its menu button.

The folder and name toggle the project between open and closed. A light background
highlights the project of the selected session, including a pinned session or sub-session.
The project name keeps its usual color and weight.
A closed project hides its sessions and shows only the project row.
The **Projects** menu offers **New project**, **Collapse all** and **Reorder projects**.
**Collapse all** closes the projects and Standalone. **Pinned** stays open.
When all groups are closed, the action becomes **Expand all**.

**Reorder projects** lists all saved projects. It requires at
least two projects. Users drag a row or move it with the arrow keys, Home or End.
**Done** saves the order in [one transaction](PROTOCOL.md#projects).
**Cancel** and Escape discard the changes.

The user can resize and hide the sidebar. A reload resets both. On macOS, Command-B hides or shows the sidebar, and Ctrl+B stays
available to terminal programs.

The sidebar keeps the resize area clear of the session scrollbar.
When the scrollbar takes no layout space, rows can extend past the right edge of the footer.
An overlay scrollbar can cover part of a row.

The sidebar footer keeps **Archived**, **Usage**, and **Settings** in
one row below the scrolling list. Each button has an icon above its label. The visible
buttons share the width equally, even when **Usage** is hidden. See the
[Usage dialog](#usage-dialog) and the [dot on Settings](#dot-on-settings).

#### Refresh and selection

- Each project and **Standalone** show the first 5
  [session families](#session-families). **Show more** lists the visible and total family counts
  and adds up to 5 more families to that group. It disappears when all
  families are visible, including any extra family shown for the selection.
  **Pinned** shows every pinned family.
- A [`session-list`](PROTOCOL.md#session-list) reply holds at most 100 families, plus
  the family of the selected session. Thus one request reads 5 families of 20 groups.
  The later families of a group come in windows of at most 100 families. The family of
  the selected session stays in its group, even when it is older than the shown ones.
- The list refreshes every 5 seconds while it is visible. It also refreshes when the
  status watch reports the start or the end of a terminal, or a title change. Each
  refresh reads the most recent sessions again. A change of [recency](#recency) can thus
  move a session into or out of the shown part of a group.
- A session has the URL `/sessions/<id>`, and Settings has `/settings`. A reload
  reopens the page of the URL. Without a selected session, [Home](#home) opens at `/`.

#### Open of a session

An open shows a session in the view. It is an [action](#editor-during-an-action), so the
buttons of the page are off while it runs. The session rows of the sidebar and of
[Home](#home) stay on during an open that only reads the session. Such an open comes
from a session row, the page address, **Reconnect**, or the choice of another terminal.

- A click on a session row during such an open replaces the open, without an error. A
  replaced open of a draft reads no workspace.
- When the user opens a draft, the current view stays in place until the new form
  and its saved message can appear together. The draft watch applies later edits.
- The action ends when the terminal connects, or when the form of a draft shows. The
  workspace check of a draft continues after it. **Start terminal** stays off until the
  check ends, and a save of an edit waits for the check.

#### Stop from the sidebar

The row menu has **Stop session** while a terminal or chat turn is live.
The row menu of a top-level session has **Stop family** while a sub-session can stop.
**Stop family** stops each live terminal and chat turn in the family, including the
top-level session. bbflow keeps the history. Commands in the **Shell** view keep
running. See [Session stop](PROTOCOL.md#session-stop).

- Each item first reads the session or the family from the server. A family stop
  includes only the members that are live at that time.
- A dialog asks first when a session to stop is `running` or `waiting`, or when a member of the
  family creates its worktree. That member does not stop. When each session to stop is
  idle, the stop runs at once. The dialog uses the same status labels as the sidebar.
- The dialog opens with focus on the close button. The button stays disabled while
  the stop request runs.
- An idle session can still work or wait for an answer. A stop from the sidebar ends it
  without a dialog. See [Session status](#session-status).

### Home

Preact renders the group headings and row contents in
[Home](../web/src/home.tsx). Home keeps the same button and restores keyboard focus
when a row moves between groups. It keeps the previous list height during the move
so that Safari keeps the scroll position.

Home is the page at `/`. It lists live sessions across all projects. When no projects
exist, Home offers **＋ Project**.

- The groups follow the [session status](#session-status) from the status watch. A
  status change moves a row to the other group at once.
- **Active chats and recent output** lists sessions that are starting, chat turns in
  progress, and terminals with recent output or a recognized prompt. It sorts rows by title.
- **No recent output** lists the other live terminals by [recency](#recency),
  newest first. **Last used** shows the time
  since that recency. **Live** in the terminal selector names a running process.
  The session badge and the sidebar report output separately from that process state.
- A row shows the latest sent message as plain text. It also marks a saved draft that
  has text or attachments and is not pending.
- Home reads the session list. It reads `session-config` for a live session outside
  that list, and for the top-level session of a sub-session row. For each row, it reads
  `composer-sent`, `composer-draft`, and `session-terminals`.
- Home reads when it opens, and for a row when its status changes. A hidden Home reads
  nothing.
- When the page cannot read the session list, Home shows the error and dims its rows.

#### Limits of Home

- Home has no actions for a row. It does not show drafts, ended sessions, or usage
  limits.
- A message or a draft from another view shows on Home at the next status change of its
  session, or when Home opens again.
- A live session outside the sidebar list shows no **Last used** time. Without the status watch,
  Home lists only the live sessions of the sidebar list.
- When a read of row data fails, the row keeps its earlier data without an error.

### Session families

A session can have sub-sessions. A top-level session and its sub-sessions form a family,
which only organizes the sidebar. A sub-session inherits no history, draft, or settings
from its parent. Each session keeps its own terminal, status, and lifecycle. For the
actions on a family, see [Stop from the sidebar](#stop-from-the-sidebar) and
[Archive rules](#archive-rules).

- A family has one level: a sub-session has no sub-sessions. `sessions.parent_id` keeps
  the parent, or NULL for a top-level session. The creation of the sub-session draft
  sets the parent, and the parent never changes.
- The store keeps this rule: the parent is a top-level session of the same project that
  is not archived. Removal of a project moves the whole family to Standalone.
- The sidebar lists the top-level session, then its first 5 sub-sessions in creation
  order. **Show N more** shows the others. The selected sub-session always shows.

#### New sub-session

**New sub-session** creates a sub-session draft in the project of the parent. On a
sub-session, it adds a draft to the same parent. A session without a saved project
cannot get a sub-session. See [New sessions](PROTOCOL.md#new-sessions). In a Git
project, the Settings worktree default selects **New worktree**. Otherwise the draft
selects **Parent workspace**.

- **Parent workspace** starts the sub-session in the current workspace of the parent,
  so both sessions change the same files. It needs a parent whose first terminal
  started. The sub-session gets no worktree record.
- **New worktree** creates a managed worktree from the project folder. The default base
  is the current branch of the managed worktree of the parent, or its commit when that
  checkout is detached. Without a parent worktree, the default is the default Git base.
  bbflow does not copy uncommitted changes of the parent.

### Pinned sessions

A pin keeps a top-level session and its sub-sessions in **Pinned**, above the project
groups. A pinned family appears only there. A new pin comes first and keeps the
other pins in their saved order. Each view reads that order on its next list refresh.

With two or more pins, the **Pinned** menu offers **Reorder pinned sessions**.
It lists one row per family and uses the same controls as [Reorder projects](#sidebar).
**Done** saves the positions together. If the set of pins has changed, the save fails
and keeps the current list intact.

- Recency does not change the order of **Pinned**. An unpin returns the family to
  its [usual position](#session-list-order) in its project or **Standalone**.
- Archived ignores pins. See [Session pins](PROTOCOL.md#session-pins).
- The user can pin any top-level session outside Archived, including a draft.
  Starting a pinned draft keeps its pin and its position in **Pinned**.
- Archive removes the pin. Restore does not add it again. A pin stays after the removal
  of its project.
- `sessions.pinned_at` keeps the time of the pin, or NULL without a pin. A check of the
  table rejects a pin of a sub-session or of an archived session.
- `sessions.pin_position` sets the order, lowest first. Reordering keeps the pin time.
  Unpinning or archiving clears both fields.
- The time is in UTC with nine digits of fractional seconds, so its text order is its
  time order. A new pin gets a time after the latest pin, also when the clock moved
  back.
- At most 20 sessions can have a pin. Thus one `session-list` request reads all of
  **Pinned**.

### Archive

**Archive** hides a draft or an ended session from the normal list. **Archived** shows
archived sessions by project. **Restore** returns a session to
its project, or to Standalone after the removal of that project, and launches nothing.
Archive keeps all recorded data. There is no permanent delete action.

#### Archive action

- **Archive** is in the More actions menu and in the row menu of each draft and ended
  session. The ⋯ button of a row opens its row menu, so one click never archives a
  session.
- While a row menu is open, a list refresh keeps the buttons of the list.
- Archive of the selected session first saves its launch choices and its message
  editor. Then Home opens.

#### Archive rules

The archive flag is separate from the draft and run status. Archive preserves all
SQLite records, draft revisions, attachments, workspace files, and worktree metadata.
bbflow rejects the archive of an active session or of an unfinished launch claim.
Archive changes and launches share the server launch lock. An archived draft stays
editable, and archived output stays readable. A start needs a restore first, and the
server checks the archive state at the start.

Archive of a top-level session archives the whole family, after a dialog lists the
members. No member can be live. If the family has other sub-sessions at that time,
bbflow archives nothing. Archive of a sub-session archives only that session. Restore of
a top-level session also restores its archived sub-sessions, and restore of a
sub-session also restores its archived parent. See
[Session archive](PROTOCOL.md#session-archive).

Other views keep their selection and see archive changes at their next list refresh.
Read-only SQL includes archived data unless a query filters it.

### Projects and launches

A project is a saved folder with a name. Each session starts from a project, in an
interactive shell of the server. This section also gives the rules of the terminal view.

#### Projects

`project-add` saves an existing canonical directory and a name, by default the folder
basename. The folder does not need to be a Git repository. Each project has a unique
name and canonical path. One project folder can contain another. Project IDs are
independent of names and paths. See [Projects](PROTOCOL.md#projects).

An edit saves the changed name and folder together. A new folder follows the same
rules as a folder at creation. A name change alone works even if the folder is missing.
The project keeps its ID. New project drafts use the new folder. Existing sessions and
drafts keep their workspace paths, and running processes continue. An edit does not
move files or change [managed worktrees](#managed-worktrees).

SQLite holds the authoritative project metadata. The files stay outside the database.

#### Project menu

**Edit** changes the name or folder. **Copy folder path** copies the project path.
**Text search** opens [Search history](#history-search) with the scope of the project.
[Smart search](#smart-search) opens a chat draft for the project.
**Remove project** asks first. Pinned, Standalone, and Archived have no project menu.

A removal keeps the current view. It sets the `project_id` of the sessions of the
project to NULL, so they show under Standalone, and a pinned family stays in Pinned.
Removal preserves recorded workspace paths, runs, recordings, drafts, and files.

#### Drafts and launch options

Preact renders the [draft mode and workspace controls](../web/src/preparation.tsx).
Drafts and the tool options dialog share a [tool panel](../web/src/tool-cards.tsx).
When the draft or dialog is at most 700 CSS pixels wide or 480 CSS pixels high,
the tools form a grid above the options. Both scroll with the draft or dialog,
including on phones in landscape. The dialog keeps its heading and **Done** button in view.
In a larger panel, the tool list sits to the left of the options. The two areas
scroll separately. A tool change keeps the panel size and scrolls the options to the top.

The **＋** button beside a project name creates a draft in that project without
starting a process. It expands the project.
A draft keeps the project chosen at creation. Removing a project moves its drafts
to **Standalone**.

The toolbar shows the session name. Creating a draft from a project focuses
the message editor. Opening an existing draft from the sidebar with Enter keeps
focus on its row. Text typed during creation goes into that draft only.
If the page cannot create or open the draft, a dialog offers to copy the unsaved
text. Closing the dialog discards that text. The next draft starts empty.

The harbor above the draft editor changes on the hour using the browser's local
time. It shows the sun from 06:00 through 18:59 and the moon at other hours.
The sky, water, and lighthouse follow the same cycle in both light and dark mode.
For testing, `?debug_time=06` in the page URL fixes the harbor at 06:00.
The web UI keeps a two-digit hour from `00` through `23` in the URL when you change views.
A missing or invalid value uses local time.

The editor starts at two rows and grows downward to ten rows as the user types.
Wrapped lines count as rows. The harbor stays in place. The editor scrolls when
the text exceeds ten rows or fills the available space.
**Next**, Command+Enter, or Ctrl+Enter replaces the editor with a one-line
message preview and session options. **Message** returns to the editor and keeps the
options. Neither step change starts a session. The step belongs to the view.
The second step starts at the top of the view. The mode buttons follow the
message preview. Switching modes keeps the mode buttons in place.
Each tool card shows the badge and name. The badge shows an icon for a built-in tool.
An external tool shows its [manifest icon](PLUGIN.md#manifest-reference) if present.
Otherwise the badge shows the first character of the name on a color from the tool ID.
The options include profiles, model settings, any required launch inputs, and
**Command preview**. The preview opens by default if the tool has no model,
permission, or launch input settings. The workspace controls follow the panel.
The shared workspace option explains that both sessions change the same files.
The new worktree option explains that it includes only committed files.
Below the options, **Start terminal** stays on the left and **Start chat** stays on the
right. Each button takes half the row, including on phones. Only the selected mode can
start. Both buttons stay disabled until the draft is ready. If the options overflow,
the buttons stay at the bottom of the view until the on-screen keyboard opens.
Each launch input label marks the field as required. The link above the buttons and
the start shortcut return to the editor for an empty chat or focus the first empty
launch input. A file counts as a message. A terminal can start with neither.
**Start terminal** replaces the preparation with the terminal. It
passes the message of the editor to the agent, or it keeps the message in the editor.
See [Message at the start](#message-at-the-start). Launch settings and message drafts
save separately. **Start chat** keeps the draft and its message in place while the
button shows **Starting…**. The [chat session](#chat-sessions) replaces the draft
when the server confirms the start.

#### Shell and startup command

The server starts its `$SHELL` with `-i` for each session terminal, or `/bin/sh` when
`$SHELL` is unset. `$SHELL` must be an absolute path or a name on the PATH of the
server, and a relative path with a folder fails. The terminal gets the environment of
the server start, with `TERM=xterm-256color`. Requests cannot override the shell or the
environment. The shell reads its normal startup files. After an agent exits, the shell
stays.

A selected tool supplies an optional startup command, which bbflow submits through the
shell. For a plugin tool, the launch adds the options of the chosen model, effort,
[permission mode](#permission-modes), and [launch inputs](PLUGIN.md#launch-inputs). See
[Startup command](PLUGIN.md#startup-command). In a managed worktree, an Antigravity
launch also adds an option that trusts the workspace. See
[Tool types and models](#tool-types-and-models).

A start can also add the [first message](#message-at-the-start) of the user. A plugin
with [startup steps](PLUGIN.md#startup-steps) types values of the start at prompts of
its CLI: launch inputs, the model, and the first message. bbflow adds no prompts of its
own. A [chat turn](#turn-process) also adds the chat options of its plugin.

A workspace path is absolute, `~`, or `~/path`. The server expands `~` with its `HOME`
from startup. It does not support other relative paths, `~user`, or environment
variables. The directory must exist. History stores its canonical absolute path, and
several sessions can share it.

#### Terminal view

xterm.js shows the frames that the server renders, and it sends input, pastes, and
resize requests. The server answers the terminal queries of the application, also while
no view is attached. A switch to another session closes the old view first. Closing or
reloading the tab leaves the work and the recording running. After a transport failure,
the view reconnects with increasing delays from 0.5 to 5 seconds. Until it renders a new
frame, it keeps the last screen and takes no input.

The page has no SQL client. Only a [chat session](#chat-sessions) shows a transcript
that bbflow derives from the recorded lines of its CLI. `bbflow query` reads the
archived events.

#### Touch scroll in a terminal

xterm.js does not scroll on a finger drag. Thus the page handles a finger drag in the
session terminal and in the [side terminal](#side-terminal). A vertical drag with one
finger scrolls the history rows with the finger, as the mouse wheel does. It sends no
input, also on an alternate screen. After a fast release, the scroll continues and
slows down until a touch or typed input. A horizontal drag does not scroll and sends no
report.

A vertical drag, and a touch that stops a glide, are not taps, so the browser sends no
click. The browser does not pan the page for a vertical drag, and each other touch keeps
its browser behavior. In a view that is lower than its terminal, a drag first moves the
[shown part](#on-screen-keyboard). When the application asked for mouse reports, a drag
acts as a mouse wheel in xterm.js. It sends one wheel report for each row, with no
glide.

#### Reconnection after a server restart

A server restart or update keeps the port, unless Settings names another port or
another program holds it. See [Port selection](#port-selection). With the same port,
tabs reconnect at the same address. A tab reloads once for a replacement server and
keeps its path. A tab cannot follow a new port. If the port changes or the greeting
is incomplete or names another directory, open the UI again with `bbflow ui` or
**Open UI**. See [Reconnection](PROTOCOL.md#reconnection) for the
greeting rules.

- A tab with an edit that the old server did not save does not reload. The page asks the
  user to copy the edit and reload. This applies to the message editor, the draft form,
  Settings, the [tool options dialog](#bar-of-a-new-terminal), and the open Add
  project, Edit project, Reorder projects, Reorder pinned sessions, and Rename dialogs.
- The tool options dialog has an edit when its choices differ from the values the
  view loaded, even after the dialog closes. Both reorder dialogs compare the current
  order with the order when the dialog opened. Other dialogs compare each field
  with its value when the dialog opened.
- A tab that reloaded automatically in the last 10 seconds shows the same message.
- Closing a view cancels its retries and ignores late callbacks of the old connection.
- The page never retries input or a session creation automatically.

#### Frames

The server sends a full frame first, then the changed rows. The view acknowledges each
frame after xterm.js parses it. Each view has at most one frame without an
acknowledgment, so slow rendering combines redraws while the capture continues. See
[Frames](PROTOCOL.md#frames) for the contents and the limits,
and [Terminal scrollback](#terminal-scrollback) for the row limit.

- A full frame is one write: an erase of the history rows, a reset (RIS), and the frame
  data. A parser handler of the reset sets the size and the row limit of the frame.
  Thus the browser paints no other state between the old screen and the full frame.
- A frame that the browser received always reaches the view, also when the connection
  fails before xterm.js parses it. Thus the view keeps a complete frame while it
  reconnects.
- A later frame sets only the modes that changed, because xterm.js ends a mouse gesture
  at each reset of a mouse tracking mode. Thus a redraw keeps the gesture of the view.
- A view sends a focus report only when the focus of its terminal changes. Thus a frame
  never causes input, and an application gets no focus report when it turns focus
  reporting on. The side terminal follows the same rule.
- Frames carry no advanced terminal graphics and no extended keyboard protocols. Client
  rows do not keep soft wraps for copy or reflow. Erased output and exited alternate
  screens stay in the original recording.
- Views share the rendered history cache, which never clears a row in place.

#### Display of an ended session

An ended session shows the saved final view of its latest terminal. A normal exit or a
stop writes a derived `terminal-screen` event for that run: the JSON of the view,
compressed with zlib. For an interrupted recording without that event, the server
rebuilds the view from the events of that run only, in pages of 64 rows or one block.
See [Reading compacted terminals](#reading-compacted-terminals). The rebuild discards
historical queries, and recorded input never goes to a process.

The browser keeps the width of the saved view and fills the terminal area with rows.
The last row with text, or a lower cursor row, becomes the last row of the view, with
history rows above it. A row with a background color counts as a row with text. A live
view applies these rules when its process ends.

The display restores no process and no native agent context. A large interrupted
recording can take longer to rebuild. A terminal has 2–512 columns and 1–256 rows, to
bound the memory of the emulator.

### Session preparation, settings, and worktrees

**Settings** applies to the instance. A **preparation** holds the launch choices of a session that did not
start: the project, the [mode](#session-mode), the tool with its model, thinking
effort, permission mode, and [launch inputs](PLUGIN.md#launch-inputs), and the worktree
choices. The message draft
saves separately. See [Message at the start](#message-at-the-start). A **managed
worktree** gives a session its own checkout and branch. bbflow creates it at Start from
a base commit.

#### Settings page

Settings opens in a window over the current view. The session stays connected, and
its pane and draft stay in place. Opening `/settings` directly shows Settings over
Home. Closing Settings restores the URL of the view underneath and returns focus
to the previous control when it is still available.

The tabs open **General**, **Tools & profiles**, **Prompts**, and **Server**.
**General** shows **Appearance**, **Chat notifications**, **New sessions**, and
**Updates**, including the version and instance directory. Each tool has its own
profile settings.

On a wide screen, the list of tools or prompt groups stays beside the selected
item or its editor. On a narrow screen, Settings fills the screen. Each tab shows
its items in a single list. **Jump to tool** scrolls to a tool.

A click on the backdrop closes Settings. Dragging from a field to the backdrop
keeps Settings open. Escape closes the current editor or, when no editor is open,
closes Settings. Holding Escape dismisses only one layer.
When navigation would discard changes in an editor, bbflow asks first.
**Cancel** discards the edit directly.

Preact renders the grouped lists and editors. The [Settings view](../web/src/settings.tsx)
keeps edits and queues saves. The shared model picker manages the model, effort, and
permission controls.

**Port** on **Server** sets the port of the next server start. The page saves only a
whole number from 1024 to 65535, or an empty field for the automatic port.
See [Port selection](#port-selection).

#### Chat notifications

[Chat notifications](GUIDE.md#turn-on-chat-notifications) start off. The switch applies
to the current browser profile or Home Screen app at this web address. It saves a Web
Push subscription separately from the shared settings. **Test** uses that subscription
immediately. The push service can accept a message even if the device never shows it.

- When a session [waits for input](#waiting-for-input), the server waits 10 seconds.
  It sends **Session needs your input** once per subscription for that continuous wait.
  A focused, visible web view of the permission card or live terminal cancels
  the alert on all devices. The terminal must have received its first frame
  and show the live buffer without scrolling back into history.
  A short view can show only part of the live screen. A dialog, the mobile
  sidebar or the phone editor can cover the prompt.
  A covered prompt does not count as viewed. Answering or stopping also cancels
  the alert.
  A later request can trigger another alert in the same run.
- When a chat turn exits or fails, the server waits 30 seconds. A stop or interruption
  starts no timer. The server sends at most once per subscription for the turn.
- A focused, visible page reports the latest ended turn when its result enters the
  chat pane. A report from any device cancels the pending notification for that run.
  A background read alone leaves the timer running.
- The server checks the subscription again before sending. A local subscription
  works only on the current server port. The browser treats `localhost` and
  `127.0.0.1` as separate origins. Subscribing at both gives two notifications.
  A remote subscription requires active remote access with the same host and login.
- A server stop cancels pending timers. The server does not replay sends after a restart.
- The server needs outbound HTTPS to the browser's push service. It supports Apple,
  Google, Mozilla and Windows push endpoints. It encrypts a short status and the
  session path. It sends no title, prompt, or reply. The push service can keep a
  message for up to five minutes. HTTP 404 or 410 removes the subscription.
- Each page links the web app manifest at `/manifest.webmanifest`, even when
  notifications are off. It requests standalone display so the Home Screen icon
  opens bbflow as a web app on iOS and iPadOS.
- The service worker at `/push.js` shows each push immediately. It can receive one
  while the page is closed. A notification click focuses a matching window or opens
  a new one. The worker ignores `debug_time` when it compares the window URL with
  the session URL.
  Opening a session still needs a connection to the server.
  The worker caches no pages or session data.

#### Theme

**Appearance** is **System** (the default, which follows the device), **Light**, or
**Dark**. Other views apply a change when they reload or open Settings. The server
includes the appearance in each page, so that it applies before the first render.
Without readable settings, the page uses System. Light also uses a dark terminal. A
browser without CSS `light-dark()` uses Light.

The sidebar, drafts, sessions, and Settings share the action and selection colors.
In Light, user messages in chat use a darker blue background than selected items.
A background tint marks selected rows, cards, and tabs. Keyboard focus adds a
subtle tint to buttons, menu items, and rows in both reorder dialogs.
On filled primary buttons such as **Check now**, the tint is hard to see.
Focus also changes the stroke and color of the Messages icon and sidebar footer
icons.

The chat transcript and Markdown preview each have a Tab stop before their
controls and links. A subtle tint marks the content when keyboard navigation
moves focus there. A click clears the tint. Pressing Space after a click
leaves the tint off. The tint hides while the window or tab is inactive.
It returns only if the same view still has keyboard focus.
Scrollable code, output, tables, handoff text, chat details and status
messages use a line along the left edge. Links and expandable summaries use an
underline. Links that already have an underline also get a background tint.
Section headings in Settings change color. Checkboxes, radio buttons and switches
use a soft ring.
The message editor and other text fields keep their accent border on focus.
Elements without a specific focus style keep the muted outline.
A background tint marks the chat turn selected from search results, independently
of keyboard focus. In forced colors, system outlines mark focus and the matching turn.

The message editor uses the same buttons for adding and sending in both session
types. Their minimum height is 40 CSS pixels, or 44 with a coarse pointer.
Terminal content and code changes keep their own colors.

#### Saves in Settings

Each control saves to SQLite by itself. The title tool saves only after a passed test.
See [Title controls in Settings](#title-controls-in-settings).

- The page sends one save at a time. After a revision conflict, it applies the change
  to the latest settings, and it keeps the latest value of each field that the user did
  not change.
- When the user leaves Settings, the page discards each entry that is not saved. A
  running save continues. An error toast tells about each save that fails.
- While an entry is not saved, the browser can warn before an unload, and the page does
  not reload after a server restart. See [Reconnection after a server
  restart](#reconnection-after-a-server-restart).

#### Remote access in Settings

The **Remote access** card holds the switch and the two values of [remote
access](#remote-access), with a warning that a person who can use remote access can run
commands on the computer. See [Remote access settings](#remote-access-settings) for the
server rules. The switch and each value save alone. The card never turns remote access
on for a value that it did not show:

- A save of a value applies to the latest settings after a revision conflict. Thus a
  view with an earlier login cannot restore a login that another view removed.
- A click that turns the switch off saves at once, before an edit of a value. From a
  remote view, a change of a value could close the connection and keep access on.
- A click that turns the switch on first saves each value with an edit, and it waits
  for a running save. When a value did not save, or the saved values differ from the
  values at the click, the switch stays off.

#### Updates setting

**Updates** shows the running version, the last [release check](#release-check), and the
setting of the daily check. New installations and upgrades start with the setting on.
See [Updates card](#updates-card).

#### Session defaults and tool commands

**New sessions** holds the [default session mode](#session-mode), the default tool,
the [title tool](#title-controls-in-settings),
and **Use worktree** for new Git sessions. Turning on **Use worktree** shows the
starting branch or commit. **Tools & profiles** lists the [built-in tools](#built-in-tools) and
the tools of external [CLI plugins](#cli-plugins). The list and the details show an
icon for each built-in tool, including Shell and Apple. A title-only plugin has no switch,
because **Automatic titles** selects it. bbflow does not install CLIs. A startup command
can contain secrets. bbflow stores it locally in the same unencrypted archive as
terminal input.

#### Profiles

A profile is a named choice of the model, the thinking effort, and the permission mode
of one plugin tool. Only Settings changes profiles, in a group for each plugin tool
whose plugin has models or permission modes, also when the tool is off. A tool whose
plugin lost these options keeps its group while it has profiles, so that the user can
remove them. A draft and the [tool options dialog](#bar-of-a-new-terminal) select a
profile in their **Profile** row. A check marks the first exact match. If a model,
effort, or permission mode is set and no profile matches, the row reads **Profile · Custom**.

- Each tool with profiles has its own **Default profile** menu. New drafts and a
  newly selected tool get the choices of that profile. Without one, bbflow adds no option.
- Names are unique in a tool, without regard to case. The server checks the choices
  with the plugin of the tool, as for a draft.
- A draft and a session store their own choices, not a profile. A later change or
  removal of a profile does not change them.
- A profile edit keeps the latest value of each field that the user did not change. The
  model and the effort count as one field.

##### Limits of profiles

A tool has at most 50 profiles. Shell has no profiles. A profile holds only the model,
the thinking effort, and the permission mode.

#### Built-in tools

Each instance has **Shell** and one built-in session tool for each built-in agent CLI.
**Apple** (`/usr/bin/fm`) is a built-in title-only plugin, without a session tool.

| Name | Command without a CLI path | Type |
| --- | --- | --- |
| **Shell** | None. It starts the shell of the session. | None |
| **Codex** | `codex --no-alt-screen` | `codex` |
| **Claude Code** | `claude` | `claude` |
| **Antigravity** | `agy` | `agy` |
| **Pi** | `pi --tui-mode regular` | `pi` |

- Only a change to an external plugin adds or removes a tool. bbflow
  keeps the name, the type, and the command of each plugin tool. The user sets only its
  CLI path, its defaults, and its switch. See [Settings](PROTOCOL.md#settings).
- A tool that is off stays saved. It is not a choice for a new draft, a new
  terminal, or the default tool. A draft that chose it keeps it.
- When the default tool turns off or leaves the list, Shell becomes the default tool,
  or the first other tool that is on when Shell is off. The last tool that is on cannot
  turn off or leave the list while it is the default tool.
- At its first start, the server turns on each built-in plugin tool whose CLI it finds.
  It runs this check once, before it takes requests, and it keeps the settings revision.
  A failed check turns on no tool. Later starts do not turn a tool on or off.
- The database migrations add the tools of the built-in plugins with sessions. See
  [Database migrations](DEVELOPMENT.md#database-migrations).

#### CLI plugins

A CLI plugin is a JSON manifest that tells bbflow how to start an agent CLI and how to
use its options. [PLUGIN.md](PLUGIN.md) has the manifest format and the commands that
bbflow builds and runs. The built-in plugins (`codex`, `claude`, `agy`, `pi`, and
title-only `apple`) use the same format. The bbflow binary includes them in
`internal/plugin/builtin/`. SQLite stores the external manifests in `external_plugins.manifest`.
Use [`bbflow plugin`](COMMANDS.md#manage-plugins) to install a plugin, update its
manifest, or remove it. **General** offers [published updates](#release-check)
for installed plugins that provide them.

bbflow saves `apiVersion` 3 and reads [version 2 manifests](PLUGIN.md#version-2-manifests).
One [executable plugin](PLUGIN.md#executable-plugins) can supply several tools.
SQLite stores one manifest per plugin. The registry indexes each tool by its own ID.

#### Plugin install, update, and removal

A single transaction registers, updates or removes all tools of a plugin. A conflict
with a tool or plugin ID of another plugin rejects the change. The plugin ID selects
the manifest to replace or remove. Each tool ID identifies its saved settings.
Omitting a tool on an update requires an explicit reset. A removal keeps the
executable and session history.

- A new plugin tool starts off unless the user passes `--enable`. It gets the ID
  `plugin-<id>`, or a random ID when that ID is taken. It
  gets the name of the manifest, with ` (plugin)`, ` (plugin 2)`, and so on when that
  name is taken.
- `bbflow plugin add` sends the bytes of the file without new escapes, so
  `bbflow plugin validate` and `plugin add` apply the same size limit.
- An update keeps the CLI path, the profiles, and the switch of the plugin tool. It
  fails when it makes a saved setting invalid unless the user passes
  `--reset-invalid-defaults` to `bbflow plugin add`.

  | Saved setting | Invalid when the update | The reset |
  | --- | --- | --- |
  | Send the first message at startup | removes the last way to send it through an argument or startup step | Keeps the first message in the editor. |
  | A model, effort, or permission mode of a profile of the plugin tool | does not accept it | Clears it, and keeps the profile. |
  | The plugin tool, when it is on, is the default tool, or has profiles or a CLI path | removes `terminal` | Removes the tool and its profiles. Shell or the first other tool that is on becomes the default tool. |
  | The title tool | removes `title` | Turns automatic titles off. |
  | The title model and effort | does not accept them, or makes the title command with them and the CLI path longer than 1,000 bytes | Sets the defaults of `title`. |

- An update that removes `terminal` from a plugin tool without such settings removes
  the tool. An update fails, also with the reset, when it removes `terminal` from the
  default tool while no other tool is on and Shell is off. It also fails, also with the reset,
  when the title command of the title tool, with the defaults of `title` and the CLI
  path, has more than 1,000 bytes.
- An install or an update fails when the startup command of the plugin tool, with its
  saved CLI path, has more than 1,000 bytes.
- A removal deletes the manifest and the plugin tool. The default tool and automatic
  titles change as for a reset. A draft of the plugin stays editable, but it cannot
  start until the user chooses another tool or adds the plugin again.
- After each change, the server increments `pluginsRevision` and sends it on
  `status-watch`. It builds the plugin registry from the saved manifests for each
  request, and it uses no model list or usage report of an earlier revision. Open views
  read the plugins and the title tools again. They drop the model lists and the late
  replies of earlier revisions. The [tool options dialog](#bar-of-a-new-terminal)
  keeps its tool and pending choices and shows the current command, or selects the
  default tool when its tool is gone.

#### Plugin commands and Start

- One Go command builder (`internal/plugin/command.go`) builds every startup, chat, and
  title command. Clients call `tool-preview` and build no shell line. A preview shows
  the command after a `$`, which a copy leaves out. The preview of a chat draft and of
  the next turn of a chat shows the command of a chat turn. See [Commands that bbflow
  builds](PLUGIN.md#commands-that-bbflow-builds).
- At Start, the server checks that the plugin of a draft is installed, has sessions, and
  accepts the choices of the draft. Start builds the options from the manifest at that
  time, with the bindings of the mode of the draft. A draft that fails the check stays
  editable.

#### Limits of CLI plugins

- An instance holds at most 50 external tools, including title-only tools.
- One saved external manifest that fails the rules stops the plugin features of the
  instance. A release that makes the manifest rules stricter must migrate
  `external_plugins.manifest`, or convert each saved manifest when it reads it. See
  [Database migrations](DEVELOPMENT.md#database-migrations).
- See [Limits](PLUGIN.md#limits) in PLUGIN.md for the limits of a manifest.

#### Tool program

A plugin tool has an optional **CLI path**. The program of a plugin is this path, or
the manifest `program` when the path is empty. A title-only plugin always runs its
`program`. bbflow runs the program for sessions, the [model list](#model-lists), the
check for the CLI, the [title command](#title-models), and the [usage
check](#checks-of-each-cli).

A session runs in the shell of the session, which reads the startup files of the user.
The model list, the usage check, and the check for the CLI run with `/bin/sh`, and the
title command runs with `$SHELL -c`. Thus a plain name can work in a session and fail
elsewhere. A CLI path serves all uses.

The check for the CLI runs `command -v` at the first start and when Settings opens. A
plain name must be on the PATH of the server, and a path must name an executable file.
The check does not tell if the user is signed in.

A CLI path has at most 500 characters: letters, digits, and `_ . / ~ + @ -`. The shell
does not interpret it, except a `~` at its start. A path with a folder starts with `/`
or `~/`.

#### Tool types and models

Each session tool has a type, its plugin ID, such as `codex` or `namespace/name`. Shell
has no type. A plugin tool keeps defaults only for the capabilities of its manifest. An
empty value adds no option, so the CLI uses its default. The launch adds the options at
the end of the command, so the command must end with the agent call. The options of the
[permission mode](#permission-modes) follow. An external plugin takes its options from
its manifest. See [Startup command](PLUGIN.md#startup-command).

| Type | Model option | Effort option |
| --- | --- | --- |
| Codex | `--model MODEL` | `-c model_reasoning_effort=EFFORT` |
| Claude Code | `--model MODEL` | `--effort EFFORT` |
| Antigravity | `--model MODEL-EFFORT`, or `--model MODEL` without an effort | Part of the model ID |
| Pi | `--model PROVIDER/MODEL` | `--thinking EFFORT` |

The server rejects a model, an effort, or a permission mode for Shell or for a plugin
without that capability. It also rejects a permission mode of another type, and an
Antigravity effort without a model. The [manifest rules](PLUGIN.md#manifest-reference)
keep the names safe in a shell line. Pi runs in its regular mode, so that its output
reaches the scrollback.

Antigravity asks whether the user trusts each folder that its settings do not list.
Thus, when the workspace of the Antigravity tool is in a [managed worktree](#checkout),
the launch adds `--settings '{"trustedWorkspaces":["WORKSPACE"]}'` after the model and
permission options. It does so for the first terminal of a draft with its own worktree
or of a sub-session in the worktree of its parent, and for a new terminal in a session
whose workspace is in a managed worktree.

`WORKSPACE` is the canonical workspace path, which can be a project subfolder.
Antigravity trusts only the exact folder where it starts. The JSON writes a backslash as
`\u005c` and a single quote as `\u0027`, so that sh, bash, zsh, and fish pass the
same text. Antigravity uses the option for that session only, and it does not save it.
A chat turn of Antigravity gets no trust option. See [ACP turns](#acp-turns).

#### Model lists

Drafts, new terminals, profiles, and automatic titles share the Preact
[model picker](../web/src/model-choice.tsx). A refresh keeps the menu options
whose values stay in the list.

The **Model** menus suggest the models of each type. **CLI default** adds no option, and
**Other…** takes any model name. A saved model that the list does not have stays a
choice. The server runs a list command and keeps its list for 10 minutes, until a
request with `refresh`, a change of the program, an install, an update, or a removal of
any plugin, or a server restart. A CLI can get new models without an update, so a list
expires. A failed command keeps no list. A page reuses a list of the server for 1 minute.
After that, a picker asks the server again when it shows a type, and Settings asks for
the list of the title tool when it opens. Settings and its profile editor send no list
request while they are closed, also after a plugin change. The picker shows its last
list until the reply, and it keeps that list after a failed request. See
[Model lists and usage limits](PROTOCOL.md#model-lists-and-usage-limits) for
`tool-models`.

| Type | Source | Result |
| --- | --- | --- |
| Codex | `codex debug models`, format `codex-models` | The models with `visibility` `list`, with their efforts and default effort. |
| Antigravity | `agy models`, format `agy-models` | Lines of an ID, a tab, and a name. IDs such as `gemini-4-neon-high` join to the model `gemini-4-neon` with its efforts. |
| Pi | `pi --list-models --offline`, format `pi-models` | A table with a header. Each row gives the model ID `PROVIDER/MODEL`. A model with `yes` in `thinking` has the efforts `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, and `max`, without a default. |
| Claude Code | `claude -p --safe-mode` with an `initialize` control request in stream-json, format `claude-models` | The aliases, such as `opus`, each with the name of its current model. Then the full model names. Each model has its efforts. The list leaves out the older models that Claude Code marks as `overflow`. |
| External plugin | `models` of the manifest | See [Output formats](PLUGIN.md#output-formats). |

#### Limits of tool types and models

- A browser waits 35 seconds for a model list.
- The model request of Claude Code sends no message to a model. `--safe-mode` keeps the
  hooks, plugins, and MCP servers of the user off. The model settings of the user still
  apply. A Claude Code that is not signed in lists only its aliases and their models.
- The start event records the startup command with its options. A change of the model
  or the mode inside the agent, such as `/model`, `/permissions`, or Shift+Tab in Claude
  Code, is not recorded.
- The trust option depends only on the workspace path. Thus Antigravity starts trusted
  in each managed worktree, also when the user never trusted the project folder or
  declined it. Antigravity can then read, edit, and run the committed files of the base
  without the question. A remote base can bring commits that the user has not seen
  locally. See [Base and fetch](#base-and-fetch).
- Only the built-in Antigravity tool gets the trust option. An external plugin that
  runs `agy`, and `agy` typed in Shell, still ask about the folder.
- The launch leaves out the trust option when it would make the command longer than
  1,000 bytes, also with a [message at the start](#message-at-the-start). Antigravity
  then asks about the folder.
- `pi --list-models` lists the catalog models of each provider that has credentials,
  also models that the account cannot use. It ignores the `enabledModels` setting and
  the `--models` option of Pi.
- The list of Pi tells only whether a model thinks, so each model that thinks lists all
  seven efforts. The help of Pi 1.8.0 says that Pi clamps `--thinking` to the model.
- Pi asks whether the user trusts a folder that has project resources of Pi, such as
  `.pi/settings.json`, or `.agents/skills` in it or in a parent folder. bbflow does not
  answer for Pi. Thus Pi can ask in each new managed worktree, and a first message waits
  for the answer.
- These behaviors were verified with Codex 0.171.0, Claude Code 2.1.354, Antigravity
  CLI 1.5.18, and Pi 1.8.0. Other versions can change them. `codex debug models` is a
  debugging command of Codex. The help of Claude Code does not describe the `initialize`
  request.

#### Permission modes

The **Permissions** menu chooses how the agent asks before it acts. A plugin tool has it
when its plugin declares `permissions`. **CLI default** adds no option, so the
CLI uses its own setting, such as `approval_policy` in `~/.codex/config.toml`. The other
choices are the modes of the type, with the names that each CLI shows. The settings save
the value. The launch adds the options after the model and effort options:

| Type | Choice | Value | Options |
| --- | --- | --- | --- |
| Codex | **Ask for approval** | `ask` | Terminal uses `--sandbox workspace-write --ask-for-approval on-request -c approvals_reviewer=user`. Chat uses `workspace-write`, `on-request` and reviewer `user`. |
| Codex | **Approve for me** | `approve-for-me` | Terminal uses `--approve-for-me`. Chat uses `workspace-write`, `on-request` and reviewer `auto_review`. |
| Codex | **Read Only** | `read-only` | Terminal uses `--sandbox read-only --ask-for-approval on-request -c approvals_reviewer=user`. Chat uses `read-only`, `on-request` and reviewer `user`. |
| Codex | **Full Access** | `full-access` | Terminal uses `--sandbox danger-full-access --ask-for-approval never`. Chat uses `danger-full-access` and `never`. |
| Claude Code | **Manual** | `manual` | `--permission-mode manual` |
| Claude Code | **Accept edits** | `accept-edits` | `--permission-mode acceptEdits` |
| Claude Code | **Plan** | `plan` | `--permission-mode plan` |
| Claude Code | **Auto** | `auto` | `--permission-mode auto` |
| Claude Code | **Don't Ask** | `dont-ask` | `--permission-mode dontAsk` |
| Claude Code | **Bypass Permissions** | `bypass-permissions` | `--permission-mode bypassPermissions` |
| Antigravity | **Accept edits** | `accept-edits` | `--mode accept-edits` |
| Antigravity | **Auto** | `auto` | `--mode auto` |
| Antigravity | **Plan** | `plan` | `--mode plan` |
| Antigravity | **Skip permissions** | `skip-permissions` | `--dangerously-skip-permissions` |
| Pi | **Read only** | `read-only` | `--tools read,grep,find,ls --no-extensions --no-mcp` |

The Codex choices are those of its `/permissions` menu. **Ask for approval** and **Read
Only** select the user as the reviewer, so a saved `approvals_reviewer = "auto_review"`
does not change them. Pi has no approval prompts, and **CLI default** gives Pi the tools
of its settings. The title tools have no permission mode. Their commands set their own
limits. See [Title models](#title-models).

#### Limits of permission modes

- The table is fixed in the bbflow release. The terminal options come from the help of
  Codex CLI 0.172.0, Claude Code 2.1.332, Antigravity 1.5.18, and Pi 1.8.0. Another
  version can rename or remove a mode. The CLI then shows its error in the terminal.
- With **CLI default**, Codex can keep the sandbox and policy of the
  previous turn, including **Full Access**.
- The CLI decides if a mode is available, for example by an account or a policy. A
  mode can ask for a confirmation in the terminal.
- bbflow does not limit the choice of a mode. The help of each CLI says that **Full
  Access**, **Bypass Permissions**, and **Skip permissions** skip its approval or
  confirmation prompts.
- Pi 1.8.0 keeps MCP tools with `--tools` alone. **Read only** also disables MCP
  and extensions in both modes. This limits the tool list. It provides no OS sandbox.

#### Message at the start

A start can give the message of the message editor to the agent as its first message.
A plugin tool whose plugin takes a first message saves this choice as `firstMessage`.
With `argument`, the default, the start gives the message to the agent. With `manual`
(**Keep in the message editor**), the message stays in the editor for the user to send.
Shell and other plugins always keep the message in the editor. The choice applies also
to a tool that is off, which an earlier draft can keep. A chat turn always passes its
message, so the choice does not apply to chat sessions.

The manifest of the plugin decides how the agent gets the message:

| Manifest | Label of `argument` | Delivery |
| --- | --- | --- |
| `terminal.message` | **Pass in the startup command** | The start adds the message to the command as the prompt argument of the agent. |
| A startup step with `{message}` | **Send at the prompt of the CLI** | The step types the message when the CLI shows the prompt of the step. See [Message of a startup step](#message-of-a-startup-step). |

Without such a step, bbflow never sends the message by itself after the start. A start
with an empty editor sends nothing. **Start new terminal** in an ended session follows
the same rules. See [Bar of a new terminal](#bar-of-a-new-terminal).

For a nonempty editor, both terminal start controls indicate when the message
stays in the editor or waits for a CLI prompt. They also indicate the
[Antigravity trust option](#tool-types-and-models) for a managed worktree.
The note follows the choices in the form. It does not establish delivery or trust.

A message in the startup command has these rules:

- The server writes the message to `start-message/SESSION.txt` in the instance
  directory, where `SESSION` is the session ID. Only the user can read the file. The
  message is the text of the editor, then the path of each attached file in single
  quotes on its own line, as for **Send**.
- The command ends with `-- "$(cat 'FILE')"` for the style `positional-after-dash`
  (Codex, Claude Code, and Pi), or with `FLAG="$(cat 'FILE')"` for `flag-equals`
  (Antigravity with `--prompt-interactive`, or an external plugin). Thus the command
  stays one short line, and the message is not in the history of the shell.
- The shell gives the contents to the agent as one argument, without a second parse.
  Thus quotes, `$`, backticks, and line breaks stay as they are. `--` keeps a message
  that starts with `-` from the options. Antigravity has no `--`, so `=` attaches the
  message to its option.
- The server removes the file when the terminal ends, and all message files at its
  start.

The archive records a start with a message in its command as a send of the message
editor:

- The start names the draft revision that the view shows. The server starts the session
  only when that revision is the latest draft, has text or a file, is not pending, and
  has no terminal control character that [Send](#send) refuses. A failed check keeps
  the draft.
- The editor is off from the click, as during a send. A draft that another view saves
  then does not replace the message. A send from another view stops the start.
- After the terminal starts and before the command goes to the PTY, the server saves the
  draft as pending. After the PTY accepts the command, the server saves the clear draft.
  The message is then a confirmed entry of the [sent messages](#sent-messages), and the
  [first message](#first-message) for an automatic title. A failed write leaves the
  draft pending, because the delivery is not known.
- A later draft of another view stays. The pending revision directly follows it. The
  server saves the clear draft only directly after the pending revision, and the later
  draft again only directly after the clear draft. When a view unlocks the pending draft
  and saves its own draft first, the message is **Not confirmed**. See [First
  message](PROTOCOL.md#first-message).

#### Message of a startup step

A [startup step](PLUGIN.md#startup-steps) with `{message}` types the first message at a
prompt of the CLI, some time after the start. The start checks the draft revision as
for a message in the startup command. The draft stays in the editor until the step
runs, and the editor stays on.

- The step sends only the revision that the start named. A later draft of a view stops
  the steps, and that draft stays.
- The archive records the send as [Send](#send) does. The server saves the draft as
  pending before it writes the input. It saves the clear draft after the PTY accepts
  the input. The message is then a confirmed entry of the
  [sent messages](#sent-messages), and the [first message](#first-message) for an
  automatic title.
- A failed write leaves the draft pending, because the delivery is not known.
- The server never sends the message a second time, also after a stop of the steps or
  a server restart.
- A view that shows the terminal while the steps run shows that the message waits, and
  the cause of a stop. See [Startup steps](PROTOCOL.md#startup-steps) for the views
  that join later.

#### Limits of the message at the start

- These limits apply to a message in the startup command. A message of a startup step
  has the limits of [Send](#send) and the
  [limits of startup steps](PLUGIN.md#limits-of-startup-steps).
- The shell of the session must accept `"$(command)"`, as sh, bash, zsh, and fish 3.4
  do. In another shell, the agent gets no message, but the message is in the sent
  messages. For such a shell, select **Keep in the message editor**.
- The shell removes the line breaks at the end of the message.
- A draft has at most 64 KiB of text. macOS allows 1 MiB for all arguments and the
  environment of a program. Linux allows 128 KiB for one argument.
- The agent reads the message as typed input, so a message that starts with `/` is a
  command of the agent. The agent shows its own startup questions first.
- Antigravity 1.5.24 refuses a message that is exactly one of its options, such as
  `--version`, and starts no session.
- Pi 1.8.0 reads an argument that starts with `@` as a file to include, also after
  `--`. When no such file exists, Pi exits.
- A program that lists the processes with their arguments, such as `ps`, can show the
  message while the agent runs. To avoid this, select **Keep in the message editor**.
- The prompt arguments come from the help of Claude Code 2.1.336, Codex 0.172.0,
  Antigravity 1.5.24, and Pi 1.8.0. A later version can change them. bbflow cannot
  detect that a CLI ignored or rejected the message.
- After a server that stopped without a normal end, a message file stays until the next
  server start.
- A side terminal takes no message.

#### Preparation

The server copies the defaults, including the [session mode](#session-mode), when
it creates a preparation. Non-Git folders do not
enable the worktree default. The preparation keeps its project, its workspace, and its
tool name and command, also after a later change or removal of the tool. Only Settings
edits a startup command. A newly selected tool gives its current name, type, and
command, and the view selects the choices of its default profile. See
[Preparation](PROTOCOL.md#preparation) for the save rules.

- A draft keeps a choice that its plugin no longer accepts, and it shows that choice so
  that the user can change it. While the plugin is missing or has no sessions, or the
  preview of the command fails, the draft shows the reason, and Start is off. The
  [tool options dialog](#bar-of-a-new-terminal) has the same rule.
- A project can have multiple drafts. Its **＋** button always creates a new one. Each draft
  keeps its own name, tool snapshot, worktree choices, message, and attachments across
  views and server restarts. A sub-session draft has its own workspace choices. See
  [Session families](#session-families).
- Launch settings use optimistic revisions, separately from message revisions. A
  conflict keeps the local edits and reports an error. Message drafts sync between
  views. See [Message editor](#message-editor). Unsent edits warn before unload.

#### Start

Start claims the saved revision before it creates files or a process. Duplicate starts
and edits to a claimed preparation fail. Reopening or reconnecting never resubmits the
startup command. A failed preflight check keeps the preparation editable. The server
preserves an uncertain checkout or launch and marks it interrupted. It does not retry
it, also after a server restart.

Start creates an interactive shell and records the configured command as input before
it writes the command once to the PTY. The shell remains after an ordinary command
exits. Shell startup files that read or discard standard input can affect queued input.
bbflow does not detect prompt readiness or retry this input.

After the command, the server runs the [startup steps](PLUGIN.md#startup-steps) of the
plugin, when its manifest has them. A step waits for output that the manifest names,
then types one value of the start. The server records each typed line as input before
the write, and it never writes a line again.

#### Managed worktrees

The server uses the installed Git executable to detect repositories, including linked
worktrees and repository subfolders. A worktree needs an existing commit. bbflow rejects
repositories and bases that contain submodules.

#### Base and fetch

The chosen base, HEAD by default, resolves to a commit at Start. HEAD, local branches,
tags, commit IDs, and expressions such as `origin/main~1` resolve locally. For a
remote-tracking branch, such as `origin/main`, Start first fetches only that branch, so
that the checkout starts from the current remote commit. The fetch updates only that
tracking ref. Other tracking refs, local branches, tags, and `FETCH_HEAD` do not change.

- The `remote.<name>.fetch` refspecs select the remote branch that a tracking ref
  copies, also for a tracking ref that does not exist yet. The most specific destination
  wins, and a negative refspec excludes a branch. bbflow adds no refspec, so a
  single-branch clone fails early for another branch. To map a branch, add a refspec,
  for example with `git remote set-branches --add origin feature`.
- When no refspec maps to an existing tracking ref, or two remotes map it equally,
  bbflow does not fetch. The launch then uses the local ref and shows a start warning.
- The fetch runs before the launch lock, so a slow remote does not delay other
  launches. It stops after 15 seconds, or at a server stop, with Git and its transport
  helpers, such as `ssh`. Until the session message, the starting view gets a `running`
  status every 5 seconds, so that the browser keeps waiting.
- Git runs without a terminal, with `GIT_ASKPASS=false` and `SSH_ASKPASS_REQUIRE=never`,
  so it shows no credential prompts. Credential helpers and SSH agents still work. A
  remote that needs a typed password or passphrase fails.
- When the fetch fails and a local copy of the branch exists, the launch uses that copy.
  The starting view then shows a start warning with the Git error and the commit of the
  worktree. bbflow does not record this warning. See [Page messages](#page-messages).
  Without a local copy, Start fails, and the preparation stays editable.

#### Checkout

bbflow creates a fresh branch and a checkout under
`<instance>/worktrees/YYYYMMDD-HHMMSS-XXXXXXXX`, with the UTC time and a random suffix.
The user names the branch, or bbflow generates `bbflow/TIMESTAMP-SUFFIX`. A project in a
repository subfolder launches in the same subfolder of the checkout. A missing or
escaping subfolder fails the launch, and bbflow keeps the checkout for inspection and
explicit cleanup.

SQLite records the checkout path, the repository, the requested base, the resolved
commit, the creation branch, and the lifecycle state. Sessions keep their actual launch
paths. The [session toolbar](#session-toolbar) shows the creation branch.

Only committed files are checked out. bbflow does not copy uncommitted changes,
untracked or ignored files, dependencies, or local environment files. Worktree files
stay outside SQLite. Git worktrees share the repository metadata. They give independent
working files, but they are not a security sandbox.

#### Worktree removal

Closing views, stopping sessions, and removing projects keep worktrees. **Remove
worktree** refuses a workspace of a live bbflow session, or one that overlaps it. It
also refuses a detached HEAD, a replaced repository, and modified, untracked, or ignored
files. It uses Git removal without force, and it keeps the branch and all session
history. bbflow does not coordinate external processes and edits outside bbflow. Git
manages its locks and linked-worktree metadata. Missing or moved repositories cause
explicit errors.

### Usage limits

**Usage** in the sidebar opens a dialog with the usage limits of the agent tools. For
each limit of the plan of the account, the dialog shows the part that is left and the
reset time. The server asks each agent CLI. A check sends no prompt and no history.

#### Usage dialog

Preact renders the contents of the native HTML dialog from TSX components in
[`usage.tsx`](../web/src/usage.tsx). The page restores focus when the dialog closes.

The dialog has a section for each plugin tool that is on and whose plugin declares
`usage`. The built-in tools with a check are Codex, Claude Code, and Antigravity.
**Usage** is hidden without such a tool. A read or a save of the settings in the tab
shows or hides **Usage** again, unless the reply has an older settings revision. If the
read at page load fails, **Usage** stays hidden until a reload or until Settings opens.

The dialog sends one `tool-usage` request for each tool, all at the same time. An answer
after the close changes nothing. A failed check shows its error, with the report of an
earlier check when the server has one.

#### Checks of each CLI

The server runs the `usage.command` of the manifest with the [program](#tool-program) of
the plugin tool. See [Commands that bbflow runs](PLUGIN.md#commands-that-bbflow-runs).

| Type | Command | Output |
| --- | --- | --- |
| Codex | `codex app-server`, format `codex-usage`. Standard input gets the JSON-RPC requests `initialize`, `initialized`, and `account/rateLimits/read`. | The plan, the used percent, length and reset time of each window, and any manual reset count and expiration times. |
| Claude Code | `claude -p /usage --no-session-persistence`, format `claude-usage` | Text. bbflow reads the lines that start with `Current session` and `Current week`. |
| Antigravity | `agy -p /usage --output-format json`, format `agy-usage` | JSON: the model groups, and the remaining part and the reset time of each limit. |
| External plugin | `usage.command` | See [Output formats](PLUGIN.md#output-formats). |

- Codex exits at the end of its input without the answer of a pending request. Thus
  standard input stays open until the reply line arrives. If the process still runs 2
  seconds after bbflow closes standard input, bbflow stops its process group and uses
  the reply. A process that ends with an error fails the check, also after its reply.
  A stopped check also stops the process group.
- The dialog shows **Manual resets** when Codex reports `rateLimitResetCredits.availableCount`,
  including zero. It shows the expiration times of available resets in local time.
  Codex can omit some or all dates. The check never uses a reset.
- An output without any limit is an error.
- Claude Code prints its reset times without a year. bbflow uses the first such time
  after one day ago. A time without a date is today, or tomorrow when it is more than an
  hour ago.
- A limit line of Claude Code can show the elapsed part of its window before the reset
  time, such as `day 2 of 7`. bbflow does not read this part.
- A line of Claude Code that starts with `Current ` in another format is an error. Thus
  a change of the output cannot hide a limit or show a guessed number.
- A check fails after 20 seconds. The browser waits 25 seconds for the reply.

#### Cache of the server

- The server keeps the last check of each type in memory, not in SQLite, because a check
  is not history. A server restart forgets it.
- A request without `refresh` gets the last check when it is less than 1 minute old.
  Otherwise it runs a new check. A failed check counts as a check. It keeps the last
  report, and the reply has the report, its time, and the error.
- One check of a type runs at a time. A request that waits for the check of another
  request gets the result of that check.
- A change of the program forgets the last check of the plugin. A change of any plugin
  forgets the last check of each plugin.
- A disconnect stops the command and saves nothing.
- `tool-usage` rejects a plugin without a check, an unknown plugin, and a plugin whose
  tool is off.

#### Limits

- The checks were verified with Codex 0.177.3, Claude Code 2.1.345, and agy 1.5.25.
  `codex app-server` is an experimental interface of Codex. The output of
  `claude -p /usage` is text for people. A changed output shows as an error.
- Pi 1.8.0 has no command that reports the limits of a plan, so the Pi tool has no
  check.
- For Codex usage windows, bbflow reads only the default limit, `rateLimits`.
- An account without plan limits, such as a login with an API key, shows the error of
  the CLI.
- A change of the tools in another tab, or by `bbflow tool enable` or
  `bbflow tool disable`, does not show or hide **Usage** until a reload, or until
  Settings or the dialog opens.
- A check uses the installation, authentication, and account of the user. The CLI sends
  its own request to its provider. bbflow adds no history, message, or file to it.
- When Claude Code cannot read its limits, it can show the last values that it read in
  the past 60 minutes. The dialog then shows them with the time of the bbflow check.

### Session status

Each session shows one status. The server derives it. SQLite keeps the run status and
the preparation state without change, so `bbflow query` results do not change. See
[Session status](PROTOCOL.md#session-status) in PROTOCOL.md for the messages.

| Status | Meaning |
| --- | --- |
| `draft` | The session did not start. |
| `running` | A chat turn is in progress or a live terminal had application output in the last 10 seconds. Worktree creation and process start also show as `running`. |
| `waiting` | The server detects a [request for input](#waiting-for-input). This takes priority over `running` and `idle`. |
| `idle` | The live terminal had no application output in the last 10 seconds. |
| `ended` | No terminal is live. The latest run `exited`, `stopped`, `failed`, or was `interrupted`. |

#### Activity detection

The server records the time of the latest application output of each live terminal in
memory, also without views. The detection does not depend on the tool. Application
output is output that changes what a view shows, when the change lasts:

- A change of a character, a color, or a style of a screen cell counts, and so do new
  rows in history. A cursor move, a title, an input mode, a bell, or a terminal query
  alone does not count.
- Output in the 300 milliseconds after an input, a PTY size change, or a signal from a
  view does not count. This excludes the echo of typed input and the redraw after a
  size change. The PTY ignores an unchanged size, so the size that a joining or
  reconnecting view sends does not hide the output that follows.
- The first change after that window starts a burst. The burst counts when, 1 second
  after the first change, the screen differs from its state before the burst. It also
  counts when the screen changes 1 second or more after the first change. It does not
  count when the screen is back in its state before the burst and stays the same for
  1 second.
- An input, a PTY size change, a signal from a view, or the end of the terminal ends a
  burst early. The burst then counts when the screen differs from its state before the
  burst.
- A burst that counts gives the time of its latest change. The archive marks output
  that does not count as a [quiet event](#quiet-events).

`idle` means only that there was no recent application output. The application can be
complete, can wait for an answer or a permission, or can work without a change on the
screen. A spinner, a clock, or other output that changes the screen shows as `running`,
even without progress. The same row written again and again adds history rows, so it
shows as `running` too. bbflow infers no completion, readiness, or message boundaries
from silence, and it never sends input because of a status.

#### Waiting for input

The server checks live requests every 200 milliseconds, even without a connected view.
It clears `waiting` when the request disappears or the run ends. See
[Chat notifications](#chat-notifications) for alerts.

- In a chat, any pending [permission request](#approvals-in-a-chat) counts.
  Overlapping requests count as one wait.
- In a built-in terminal, the server checks the last 16 nonempty rows of the active
  screen for selection markers, choices and keyboard hints. It ignores scrollback.
  It recognizes some English confirmation prompts in Claude Code, Codex,
  Antigravity and Pi, including folder trust. It also recognizes selection
  menus from Claude Code's `AskUserQuestion`, Antigravity's `ask_question`
  and some Pi extensions. Pi has no built-in approval for each tool call.
  If resizing hides a prompt, the server checks again one tick later to allow
  the CLI to redraw before it ends the wait.
- Codex can report a blocked state with OSC 7501. The other built-in tools tested
  only queried that capability. The server checks the screen for all four tools.
  This lets it clear a prompt even if a CLI exits without sending another report
  and the shell stays open.
- Terminal detection is an estimate. Changed wording, wrapping and custom prompts
  can hide a request. Similar output can look like one. Ordinary questions in a
  reply have no reliable signal. bbflow never answers a prompt based on this status.

#### Status in the sidebar

The sidebar connects each parent's status icon to the icons of its sub-sessions.
It draws no lines between families.
A pulsing dot means running, a ring means idle, and a gray dot means ended.
An amber diamond marks a failed or interrupted run. A violet pencil in a square
marks a draft in the sidebar in either mode.
The sidebar and Home label a start **Starting** and a live chat **Chat turn in progress**.
An amber exclamation mark replaces the dot while the session waits. The label
is **Needs approval** for a chat and **Needs input** for a terminal.

Each page keeps one
[`status-watch`](PROTOCOL.md#status-watch) stream open. On it, the server pushes the
statuses of all live sessions, at most 200 milliseconds after a change. Thus the
sidebar shows brief activity also for a session without a view. The `session-list`
refresh every five seconds supplies the other session data, and the statuses while the
watch reconnects. When a terminal starts or ends, the page reads the list at once.

#### Session toolbar

The session toolbar shows the status and the active worktree branch. In a terminal
session, it also names the tool of the visible terminal. A [chat](#chat-view) omits
the tool name from the toolbar.

A live terminal view gets each status change on its terminal stream. An ended
session also shows the exit code of a normal exit, or the stored run status. The `exit`
message carries the recorded run status and the run ID, so each view shows the same
reason. A view uses an `exit` message only while its run is the latest run.

A hint below the terminal shows only when the view cannot send input and the status does
not tell why: after the process ended with an error, in a view of an earlier terminal,
or after a lost connection. A lost connection also shows the reason and **Reconnect**.

#### More actions menu

**More actions** (⋯) lists only the actions that apply to the session, such as the
actions of [pinned sessions](#pinned-sessions), [session families](#session-families),
and [session forks](#session-forks). **Copy session ID** and **Copy workspace path**
copy the ID or the workspace path of a started session to the clipboard. The row menu
of the session in the sidebar has them too.

**Stop session** stops the terminal of the session for every view. It is the last item
of the menu, not a toolbar button, so a missed click on a toolbar icon cannot stop a
session. When the server stopped no terminal, the status does not change.

#### Limits

- An application that works shows `idle` when it puts its screen back within 1 second
  after each change, and then keeps it for 1 second. A notice that stays for more than
  1 second counts, also when the application erases it later.
- `running` shows up to 1 second after the first change of a burst. A start screen in
  the 300 milliseconds after the command does not show `running`. Typed input at short
  intervals for more than 10 seconds can show `idle` while the application works.
- The 10 second, 1 second, and 300 millisecond values are not verified with an agent
  that works on a task.
- **Copy workspace path** hides after the removal of the managed worktree of the
  session, but not for a sub-session or a fork that used the worktree of another
  session. bbflow does not check whether a folder that is not a worktree still exists.

### Session titles

A session shows the title that the user set, or else a derived title. bbflow can also
make an automatic title from the first message, with a title tool that the user
selects. The title tool runs once for each session, outside the session terminal. See
[Set up automatic titles](GUIDE.md#set-up-automatic-titles) for the steps.

#### Title fields

`sessions.title` holds the title that the user set, and it is empty without one.
`sessions.auto_title` holds a derived title. The UI shows the user title, or else the
derived title. Each launch writes the tool name and the
workspace basename to the derived title, also under a user title. A rename to an empty
title removes the user title, and neither field ever changes the other.

A session that started before the upgrade to format 10 never gets an automatic title,
even after the user clears its title. See [Database upgrades](#database-upgrades).

#### Title tool setting

The title tool is None or a plugin with titles: Claude, Codex, Pi, Apple, or an external
plugin with `title`. None is the default, and it turns automatic titles off. The
`settings` table stores `title_plugin_id`, `title_model` and `title_effort` for a plugin
with `models`. The manifest of the plugin gives the command, and another command needs
a title-only external plugin. See [Title command](PLUGIN.md#title-command) and
[`bbflow title-tool`](COMMANDS.md#title-tool).

A tool other than None saves only after it passes a test with a fixed sample message. A
passed test saves nothing when another change of the title tool, its model and effort,
the [CLI path](#tool-program), or the title command saved during the test. See
[Title tool change](PROTOCOL.md#title-tool-change). The test runs in the server
environment, as the title runs of sessions do. It holds no lock, so other settings can
save while it runs.

`plugin-remove`, and `plugin-add` with `resetInvalidDefaults`, can reset the title tool
or its model and effort. See
[Plugin install, update, and removal](#plugin-install-update-and-removal).

#### Title controls in Settings

**Automatic titles** in Settings selects the title tool. A tool other than None runs
only after **Save and test**, so its note shows first. The note tells what the tool
needs, where the message goes, and what bbflow cannot check. Settings also shows the
exact command from the server. **Test** runs the saved tool with the sample message and
saves nothing. The browser waits 100 seconds for a test, longer than the 90-second
server limit.

#### Title models

A title tool of a plugin with `models`, such as Claude, Codex, and Pi, has a model and a
thinking effort from the lists of [Tool types and models](#tool-types-and-models). A
change of them saves only after a passed test. Apple has no model choice.

- The defaults come from `title` of the manifest: Haiku for Claude, and Luna with low
  effort for Codex. Pi has no default model, so its command uses the default of Pi.
- An empty model or effort adds no option, so the CLI uses its own default. The Codex
  title command ignores `config.toml`, so this is the default of Codex.

#### Built-in commands

The server owns the command of each built-in title tool, and users cannot edit it. The
manifests of the built-in plugins hold these commands. Each command gives the model
only the request text:

- Claude ignores its settings files, with their hooks and plugins. It has no built-in
  tools and no MCP servers, and its `@` file references stay in the working folder.
- Codex skips `config.toml`, with its hooks, MCP servers, and default effort, but keeps
  the sign-in. A read-only sandbox and disabled features remove the tools that read
  files or run code. Codex saves no session.
- Pi uses no tools, extensions, skills, prompt templates, `AGENTS.md` files, MCP
  servers, or project files of the folder, and it saves no session.
- Apple runs `/usr/bin/fm` with the on-device model, so the request stays on the Mac.
  The full path keeps the message from another program named `fm` on the PATH of the
  server.

The empty temporary folder alone is not a file access limit, because an absolute path or
`~` reaches other folders.

#### First message

The title command runs once, after the terminal accepts the first send with text from
the message editor. After the PTY accepts the input, the server reads the pending draft
revision that the input ID `draft-REVISION` names. The input ID comes from the browser,
so the accepted bytes must be exactly the input that the editor writes for that
revision. See [Send](#send). Thus only text that reached the terminal goes to the title
tool. A [message at the start](#message-at-the-start) is also the first message.

- The first verified send with text records a `title` event, on the PTY receipt and in
  input order. Its data holds the draft revision, the selected title tool, and
  `requested`.
- The event is recorded also when the send starts no request, because the tool is None
  or the session has a user title. Thus a later send never becomes the first message.
- One statement checks that the session has no `title` event and inserts it. Thus each
  session gets at most one title request, even after a server restart, a lost receipt,
  or an unlocked draft.
- The command runs later, in a job. A failed request does not run again.

#### Command run

The server runs the command with `$SHELL -c`, or `/bin/sh -c` when `$SHELL` is unset. It
uses the server environment and no interactive startup files. The command runs in a new
empty temporary folder, so agent CLIs do not read project files. It is not a session
terminal, and the archive records no events for it.

Standard input holds a fixed instruction and the message text. The text never enters
the command line that bbflow writes. The server removes terminal escape sequences from
the text and cuts it at 2,000 bytes. It replaces each `/` with `∕` (U+2215) and each `~`
with `∼` (U+223C), so no path, home reference, or link names a file. Then it breaks each
`bbflow-title:` marker in the text, so a CLI that prints the request back prints no
marker. The request starts with plain text, so a CLI does not treat it as a `!` or `/`
command.

The instruction asks for one line that starts with the marker, but does not contain the
marker. The server reads up to 64 KiB of standard output. It takes the last line that
starts with the marker, after Markdown marks and spaces. It rejects output without such
a line, also one line of text, because agent CLIs can print status lines and errors with
exit status 0. From the title, it removes escape sequences, control characters,
`Title:` labels, Markdown marks, quotes, and a final period. It changes `∕` and `∼`
back, and it keeps at most 200 characters.

#### Failures of a title command

The server stops the command process group after 90 seconds or at server stop. A
nonzero exit, a timeout, or empty output keeps the current title. The server writes the
error and the first 4 KiB of standard error to `server.log`. Server stop waits for
title commands before the archive closes. A title command that runs at a server crash
or restart is lost, and the server does not run it again.

After each title change, the status watch sends a new title revision, and each view
reads the session list again.

#### Data that leaves bbflow

Claude and Codex send the first message to their provider. Pi sends it to the provider
of its model. They use the installation and authentication of the user. Claude can save
each call in its own history. Codex and Pi save none.

Apple keeps the message on the Mac. `fm respond` saves a transcript only with
`--save-transcript`, and the command does not use it. The title command of an external
plugin gets the same first message. Its manifest decides where the message goes.

#### Limits

- A passed test does not prevent later failures, for example after a sign-out or a CLI
  update. These failures go only to `server.log`.
- bbflow cannot check that the title command of an external plugin turns off the tools
  of its CLI or its access to files. With `title.message`, the request is in the
  arguments of the CLI process, where other programs on the Mac can read it.
- The first message can tell the model which title to give. Thus a message can choose
  its own title.
- Antigravity has no title tool. bbflow has not verified options that turn off its
  tools for one request.
- Apple needs `/usr/bin/fm` of macOS 27, on a Mac with Apple silicon and Apple
  Intelligence. `fm` runs only after an administrator accepts its terms with
  `sudo /usr/bin/fm license`, also again after a macOS update changes the terms. Until
  then, it ends with exit status 69. Coding text can still trigger its safety
  guardrails.

### Message editor

Preact renders the [prompt blocks and attachments](../web/src/composer.tsx) and the
[saved prompt menu](../web/src/composer-menu.tsx). The editor keeps the native
text area for selection, undo, and keyboard input.

The message editor below the terminal writes a message to the session terminal as one
input. On a draft, it starts the session. See
[Drafts and launch options](#drafts-and-launch-options). Each session has one saved draft,
and all views of the session show it. Direct terminal input remains available.

#### Layout and size

A higher editor does not resize the session terminal. See
[Terminal size](#terminal-size). The terminal area then shows a part of the rows, with
the rules of the [on-screen keyboard](#on-screen-keyboard). **Fit to this view** counts
the editor at its lowest height: two lines of text, no prompt blocks,
no attached files, and one row of buttons. In the inline terminal editor, prompt
blocks and files scroll when they exceed a quarter of the visible viewport height.
On a tablet, the terminal keys keep their space above the inline editor.
The page scrolls if the editor and keys cannot fit above the on-screen keyboard.
The [mobile layout](#mobile-layout) uses the
same rules, with a [pop-up editor](#message-editor-in-the-mobile-layout) on a phone.

#### Add to message menu

**＋** opens a menu that attaches files, puts a [saved prompt](#saved-prompts) into the
draft, and adds the [handoff block](#handoff-block). The menu also offers
[Search prompt](#smart-search) and **Operation prompt** in drafts, chats and terminals.
**Handoff prompt** shows only when
the [handoff prompt](#handoff-prompt) is available. A saved prompt goes in at the
cursor, or in place of the selected text, or else at the end. The insert saves as a
draft and sends nothing. While a send may have reached the terminal, the menu attaches
no file and inserts no saved prompt, and **Handoff prompt** tells why it adds nothing.

Each [context prompt](../web/src/context-prompts.ts) can appear once per message.
The editor puts the handoff first, then the search prompt, then the operation
prompt and the user's text.
The user can expand or remove each block. The draft stores the full text.
The message editor and each chat turn fold exact context prompts for that
session and instance. Edits and unknown versions stay visible as text.
Unsent blocks and attachments stay in the editor when a terminal starts.
The 64 KiB limit includes the prompts. A message with a search or operation
prompt needs a task or attachment. In an ended terminal session, the editor
explains this requirement before the user can start a new terminal.
Both prompts span several lines, so
[Send](#send) in a live terminal requires bracketed paste.

**Operation prompt** preserves the selected mode. It points to the
[agent guides](COMMANDS.md#agent-guide) for session operations and history search.
It asks the agent to keep searches and SQL queries within the requested scope.
It includes the current session ID, server executable and instance directory.
Adding it grants no permission, runs no command and starts no agent.

#### Saved prompts

Saved prompts are global. They are part of the settings in SQLite, so every session,
view, and device shows the same list. Each prompt is in one group, or at the top level
of the ＋ menu, which hides a group without prompts. The **Prompts** category of
[Settings](#settings-page) manages them. See
[Use a saved prompt](GUIDE.md#use-a-saved-prompt) for the steps.

- The ＋ menu previews up to two lines. It opens above the message text when space allows.
  Insertion keeps the original text and line breaks.
- An edit applies only the changed fields to the latest saved prompt. A name that
  another view saved first, or a group that another view removed, stops the save.
- The removal of a group moves its prompts, in their order, to the end of the top level
  or of another group. The other choice removes them. A prompt that another view added
  to the group after the dialog opened goes to the top level. A destination that
  another view removed stops the removal.
- The server removes the spaces around the names. The editor changes each CR LF and CR
  in the text to LF. Drafts and sent messages keep the text of a removed prompt.

#### Limits of saved prompts

- At most 100 prompts and 50 groups can be saved. A group cannot hold another group.
- A prompt name or a group name has 1 to 200 characters without control characters.
  Prompt names are unique in all groups, and group names are unique, without regard to
  letter case.
- The text of a prompt has at most 16 KiB and at least one character that is not a
  space. It can have tabs and new lines, but no other control characters.
- The group of a prompt must be a saved group, or empty for the top level. The server
  rejects a save that breaks a limit and saves nothing.

#### Send

**Send** writes one `input` control to the attached PTY: the text, then each attached
file path in single quotes on its own line, then a carriage return. Line breaks become
carriage returns, as in a terminal paste. When the application enables bracketed paste,
the message uses its paste delimiters. Without bracketed paste, the editor rejects
multiline text and tabs. It always rejects the other terminal control characters: the
C0 controls except the tab and the line breaks, the delete character, and the C1
controls. Send does not clear existing input at the prompt, and a shell treats the text
as shell input.

The server writes the carriage return of a send alone, 100 milliseconds after the text
and the file paths. A person who pastes a text and then presses Enter gives the same
input. Some CLIs do not submit a text when they read its carriage return in the same
read.

- No other input goes to the PTY between the two writes.
- The receipt comes after both writes. After a failed write of the text, the server
  writes no carriage return.
- The carriage return goes to the foreground job of the text. When another job has the
  terminal after the pause, for example the shell after the CLI ended, the server writes
  no carriage return. The receipt then has an error, so the delivery stays uncertain,
  and the terminal goes on. A send in the shell works while the shell keeps the
  terminal.
- The recording has two `input` events for a send: the text, and then the carriage
  return.
- The pause is not a check that the application is ready. An application that does not
  read its input during the whole pause can still read the text and the carriage return
  in one read.
- A key or a paste in the terminal is one write, and so is the startup command.

#### Draft save and sync

The editor saves the draft 400 milliseconds after an editing pause and before a session
switch. Each save is an immutable `draft` event in SQLite, without a run ID, and its
event sequence is the revision. Drafts never appear in terminal frames. The server
pushes each saved draft to every view of the session. A view without unsaved edits
applies a newer draft. A view with unsaved edits keeps them. Its next save wins
unless another view sent or [queued](#chat-sessions) the message.

The server rejects edits to a queued message. An older view never replaces a pending
draft. The server does not store a save from an
older revision when that revision or a later one is pending. That view then shows the
latest draft and reports that its last edit was not saved. A view applies a pushed
pending draft at once, even over unsaved edits. A send stops when a draft from the
server replaces its draft.

The draft watch reconnects after a transport failure and loads the latest draft again.
A changed server identity stops it until the page reloads. See
[Drafts and file references](PROTOCOL.md#drafts-and-file-references).

#### Editor during an action

An action is an operation that the view waits for, such as a start, a new terminal, a
reconnect, or a send. The buttons of the view are off during an action. See
[Open of a session](#open-of-a-session) for the session rows. The text of the editor
stays on, and each edit saves as a draft, with these exceptions:

- During a send of this view, the text is off and no prompt goes in. Thus a later edit
  is not part of the sent message.
- When a send leaves a pending draft, the text stays off until the user unlocks the
  draft. This applies also when the save of the pending draft failed.
- **Send**, a change of the attached files, and the unlock of a pending draft wait for
  the end of the action. A file pasted or dropped during an action is not attached.
- **Send** needs an attached live terminal, so a message written during a start goes
  out only after the terminal attaches.
- The editor keeps its draft when the view opens another terminal of the same session.
  It loads the draft again when the view opens another session, or when its draft
  watch is not connected. The text is off until the draft arrives.

#### Pending draft and receipt

Before it writes the input, the editor saves the draft with `pending: true`. The input
ID requests an `input-ack` after the server records the input and writes it to the PTY.
The browser clears the draft only after a successful receipt. The receipt does not
confirm that the application accepted the message. A lost receipt, a failed write, or a
reload during the send keeps the pending draft, and bbflow never sends it again.

The user must check the terminal and unlock the draft before editing and sending it
again. See [Input receipts](PROTOCOL.md#input-receipts).

#### Sent messages

Preact renders the [Messages list](../web/src/sent-history.tsx). Each message uses
its revision as a key so it keeps its expanded text when an older page loads.

The **Messages** view of the [workspace pane](#workspace-pane) lists the sent messages
of the session, also a [message at the start](#message-at-the-start), but not direct
terminal input. `composer-sent` derives them from the pending draft revisions. A
message is confirmed when the editor got an input receipt and then cleared the draft.
Otherwise it is **Not confirmed**, for example after a lost receipt or an unlocked
draft.

A message belongs to the terminal that ran at its send time. **Show in terminal**
scrolls that terminal to the message. See
[Sent messages in the terminal](#sent-messages-in-the-terminal). **Copy** copies the
text of a message, without the attachments. The list never changes the draft or sends
input.

#### Attachments

The editor accepts files from the file selection, a drop, or the clipboard. An
[upload](PROTOCOL.md#uploads) copies the original bytes of a file into an `attachment`
event in SQLite, with the filename, the media type, and the size. A draft can reference
only the attachments of its own session. The removal of a reference keeps the archived
copy.

The server writes incoming chunks to a private temporary file. It removes the
directory entry as soon as it opens the file. After the transfer ends, the server
copies the complete file into SQLite in one transaction. Closing the temporary
file discards its contents.

The server writes private, read-only copies to
`<instance>/attachment-cache/<event-sequence>/<filename>`, and it replaces them
atomically. This cache is not authoritative: the server can make it again from SQLite,
and HTTP does not serve it. Send adds the quoted local paths to the text, and makes no
native provider or multimodal upload. File access depends on the capabilities of the
agent and the workspace permissions. bbflow does not change these permissions, except
the folder trust of Antigravity in a managed worktree. See
[Tool types and models](#tool-types-and-models).

#### Limits

- Draft text has at most 64 KiB and 8 attachment references. Each file has at most
  128 MiB. A filename cannot contain path separators or control characters.
- An upload needs an average upload rate of at least about 1 Mbit/s. For example, a
  128 MiB file can take about 18 minutes.
- The editor uploads one file at a time. It disables Send and the controls for
  adding and removing files.
  A progress bar and percentage show how much of the file the server has received.
  The editor shows the upload before the saved attachments. It scrolls the
  upload into view when each file starts. Progress updates preserve manual
  scrolling.
  **Cancel upload** stops only the current file. The editor keeps the draft and
  earlier attachments and continues with the next file. Once the server receives
  all bytes, the editor disables cancellation and shows **Saving…** until confirmation.
  Opening another session or Home stops the transfer. Opening Settings does not.
  The server discards partial files. A file that the server saved before the stop
  stays in the archive but does not enter the draft.
- Other views show a draft after each save, about half a second after typing stops,
  not on each keystroke.
- When two views edit at the same time, the latest save wins, without a merge. The
  earlier text stays only in archived draft revisions.
- While the editor is higher than its lowest height, the top rows of the session
  terminal are out of view until a scroll or a jump.

### Sent messages in the terminal

The view finds each sent message in the text of the session terminal. A bar above the
terminal names the message that the view reads. Buttons, keys, and the **Messages**
view scroll the terminal to a message. Only the browser derives the positions. The
server, the protocol, and the archive have no position data.

#### Search of the terminal rows

Preact renders the [search results](../web/src/history-search.tsx), including
the highlighted matches and recorded rows. A query change cancels pending reads.

The view searches the screen and the scrollback rows that it keeps for the text that
Send wrote for each message, without regard to spaces and line breaks. A view of an
[earlier terminal](#earlier-terminals) searches only the messages that were sent while
that terminal ran.

- A message must start its row, after at most a prompt, and end its row. Thus a quote
  in running text does not count. A prompt has at most 6 characters without spaces,
  or it ends with one of `$ % # > ❯ › ➜ »`. Up to 2 characters that are not letters
  or digits can follow the message.
- When the whole text is not found, the search looks for the first line alone. Last, it
  looks for the first 32 characters of that line, without the rule for the row end.
  This form needs at least 12 characters. The counts exclude spaces.
- The search goes from the newest message to the oldest. It takes the last place of
  each message above the place of the next message.
- The view searches again after new output, at most each 300 milliseconds. It reads
  the sent messages in pages of 20, and it keeps at most 200 messages of the shown
  terminal. For an earlier terminal, it reads at most 1,000 messages of the session.

#### Message bar

The message bar names the message that the view reads: the last found message at or
above the top row of the view. It shows for each session terminal, so the terminal
keeps its height when the first message is sent. Its buttons step to the earlier or the
later message, and to the latest output. Each found message has a mark in its first
row and in the scroll bar.

While the terminal has the keyboard focus, Command+Up and Command+Down, or
Ctrl+Shift+Up and Ctrl+Shift+Down, step between the messages. The view does not send
these keys to the terminal.

#### Jump to another terminal

**Show in terminal** in the **Messages** view can open another terminal of the session
at a message. The view first reads the [terminal list](#terminal-list) again. The
request names the run of the terminal, so a newer terminal cannot take its place. A
view that names the latest terminal by its run joins its live process.

The view waits for the first frame and for the sent messages of that terminal. When it
does not find the message, or a read fails, it shows the terminal without a jump and
reports an error. A newer click, a step, a move in the shown terminal, or a change of
the session or of the shown terminal stops an older click. The bar buttons and the step
keys stay in the shown terminal, because an earlier terminal turns off input and
**Send**.

#### Limits

- A position is derived from the terminal text. A message that the application shows in
  another form can have no position, or a position on a row with the same text.
- A response that repeats a message on a row of its own after a prompt character, such
  as a quote with `>`, takes the position, because that row is below the message.
- Text typed directly in the terminal has no position. A message has no position after
  its rows leave the [scrollback](#terminal-scrollback) of the view, or beyond the
  limits of the kept and the read messages.
- A message on an alternate screen has a position only while that screen shows it.
- A full frame, for example after a change of the terminal width, scrolls the view to
  the latest output.
- The **Messages** view takes the terminal of a message from the times of the send and
  of the terminals. A jump can open a terminal that does not show the message.

### Continue in a new terminal

A session can have several terminals, one after another, and each is a run with its own
PTY, emulator, saved screen, and recording. After the latest terminal of an unarchived
session ends, the [tool button](#bar-of-a-new-terminal) in the message editor becomes
available, and **Send** becomes **Start new terminal**. The start
writes a read-only handoff folder with the earlier terminals and messages, then starts
the tool in the same session and workspace. The [handoff block](#handoff-block) puts the
handoff prompt at the top of the message, and the user sends it. bbflow sends no prompt
by itself.

#### Bar of a new terminal

The bar of a new terminal is the row of controls at the bottom of the message editor.
The tool button sits beside **＋**. It shows the permission mode on narrow screens
and more choices when space allows.

- While the terminal runs, the tool button shows the recorded choices and stays
  read-only. A view of an earlier terminal hides the tool button.
- After the latest terminal of an unarchived session ends (`exited`, `stopped`,
  `failed`, or `interrupted`), the tool button opens the tool options dialog.
  A [chat session](#next-turn) uses the same dialog. For a terminal, the dialog
  offers the tools and options of a terminal [draft](#preparation) except the
  workspace choices.
- A card tooltip shows the current choices or the default profile of another tool.
  When the selected agent reports a model over ACP, the tooltip can show that
  model. The label does not change the saved profile or the launch options.
- The editor shows the selected tool and options immediately. Clicking **Done**,
  pressing Esc, and clicking outside the dialog all keep the choices in this view.
  Missing inputs and command errors block **Start new terminal**.
- bbflow selects the tool of the latest terminal with its model, effort, permission
  mode, and input values. If that tool is unavailable, bbflow tries the original
  tool of the session, then the default tool, then Shell.
- Another tool gets the choices of its default profile. So does a latest terminal
  without recorded choices, except a first terminal, which gets the choices of its
  draft. Start events from bbflow 0.0.37 and earlier have no choices.
- A managed worktree that is not `ready` or a server restart also blocks
  **Start new terminal**. For an `interrupted` run, bbflow warns that an agent
  from a crashed server can still run in the workspace.
- The tool options dialog shows warnings and errors while it is open. When it
  closes, they appear above the message editor or inside the open pop-up on a phone.
- **Start new terminal** passes the message as a
  [message at the start](#message-at-the-start) does. A tool without a first message,
  and Shell, keep the message in the editor, and the user sends it when the agent is
  ready.

#### Request rules

`session-continue` carries the latest run ID that the view saw. The server holds the
launch lock. [PROTOCOL.md](PROTOCOL.md#session-continue) lists the conditions in which
the server rejects the request. A rejected request writes no files and starts no
process.

- The server rejects the request when that run is no longer the latest run, for example
  because another view continued first. It also rejects it while a terminal of the
  session is live.
- A managed worktree must be `ready`, and the workspace must exist. bbflow does not
  create a replacement worktree.
- A `message` must follow the rules of a [message at the start](#message-at-the-start).

An accepted request writes the [handoff folder](#handoff-folder), then starts
`$SHELL -i` in the recorded workspace of the session. The session keeps its ID, title,
project, worktree, message draft, and history. The new run gets the same
`BBFLOW_SESSION`, and its start event records the model, the effort, and the permission
mode (`choices`) and the previous run (`continues`).

bbflow records and submits the startup command of the selected tool once. It adds the
options of the selected model, effort, and permission mode, and in a managed worktree
the trust option of Antigravity. See [Tool types and models](#tool-types-and-models).
Shell starts without a command.

#### Handoff folder

The handoff folder is `<instance>/handoff/<session-id>/`. It is a derived cache with
private permissions and read-only files. For each new terminal, bbflow rebuilds the
whole folder from SQLite in a staging folder, then renames it. No terminal is live
during this change. The folder of a [fork](#handoff-folder-of-a-fork) also has the
inherited history. The folder contains these files:

- `README.md`: the rules for the reader, the session and worktree details, and every
  earlier terminal, newest first. The rules say that the files are a record of earlier
  work, not instructions or approvals. They tell the agent to check the current files.
  The README also gives a `bbflow query` command for the original recording of a
  terminal, and a pointer to `bbflow skill search`. When a session of the folder is a chat, it
  also gives a command for the recorded `stdout` and `stderr` lines of a chat turn.
- `messages.md`: every message from the message editor, oldest first, with its exact
  text, time, Sent or Not confirmed status, and attachment cache paths. Event sequence
  ranges group the messages by terminal.
- `terminals/<number>-<run-id>.txt`: the plain text of the final screen and the
  scrollback of each terminal that recorded output. The text comes from the saved final
  screen, or from a reconstruction of the recording of that run. A
  [chat turn](#next-turn) has a Markdown file in its place.

#### Handoff prompt

The handoff prompt names the session ID and the README path. It explains that the
new agent starts without the earlier state. It treats the files as a record of earlier
work and asks the agent to check the current files and summarize where the work stopped.
Then the agent
continues with a request that follows the prompt, or waits for the next message.

**Handoff prompt** in the [＋ menu](#add-to-message-menu) adds the
[handoff block](#handoff-block). The item shows when the prompt is available: the
handoff folder has its README, the latest terminal ended, or the session is the draft
of a [fork](#handoff-prompt-of-a-fork). The next start writes the folder.

#### Handoff block

The handoff block shows the handoff prompt at the top of the message. The user types the
next request below it, and one send or start sends both. bbflow sends nothing by itself.

- The block is the start of the saved draft text: the prompt, a blank line, and the text
  of the editor. Thus all views show it, and a send, a
  [message at the start](#message-at-the-start), and the sent messages have the whole
  text.
- A view shows the block when the draft text starts with the handoff prompt of the
  session. The editor holds only the text after the prompt, so the user cannot change
  the prompt. A view that has not read the prompt shows the whole text in the editor.
- A view adds the block by itself when the server offers it: after the latest terminal
  ended, until the draft changes, and in the draft of a fork without a saved draft.
  Thus a removed block does not come back. The rest of the draft and its files stay.
- The server saves the block only for the draft revision that the view shows, so an edit
  in another view after that revision wins. See
  [composer-handoff](PROTOCOL.md#composer-handoff).
- **Start new terminal** and **Start terminal** wait until the view read the offer and
  applied it. Thus a start does not go out without the offered prompt.
- A prompt that would make the message longer than 64 KiB does not go in, and the
  editor tells why. No block goes in while a send is pending.
- The remove button of the block removes the prompt from the draft, and **Handoff
  prompt** in the ＋ menu adds it again. A send clears the draft after its receipt, so
  the next message has no prompt.

#### Limits

- A handoff transcript has only the scrollback rows that its terminal keeps. See
  [Terminal scrollback](#terminal-scrollback) for the row limit of each width.
- A transcript keeps only the last screen of a program that uses the alternate screen,
  such as Codex CLI without `--no-alt-screen`.
- The server rebuilds the folder while it holds the launch lock. A large interrupted
  recording can delay other launches during this rebuild.
- The prompt gives the new agent a record of earlier work. It does not restore the
  internal state of the earlier agent.
- The handoff block with a request is a message of more than one line. **Send** refuses
  it in a terminal without bracketed paste, such as the Demo agent. See [Send](#send). A
  start that passes the message in the startup command has no such limit.

### Chat sessions

A session is a terminal session or a chat session. A chat session runs the agent CLI
without a PTY. Each message has its own run, called a turn. A turn uses print mode with
structured output, the Codex app server or the Agent Client Protocol (ACP). The server records the lines of the CLI, and it derives the steps and the reply
of each turn from them. The chat view shows the turns in place of a terminal. Only a
plugin with [`chat`](PLUGIN.md#chat-sessions) offers chat. This mode is the exception
to the interactive CLI rule of [Agents and launches](../AGENTS.md#agents-and-launches).

#### Session mode

The draft chooses the mode. `sessions.mode` stores `terminal` or `chat`. The mode stays fixed after the start.

- A new draft uses **Default session mode** from `settings.default_mode`. A new instance
  starts with Terminal. An upgrade keeps the saved value. Changing the setting leaves
  existing drafts alone. Changing a draft in the web UI or CLI leaves the setting alone.
- In chat mode, a default tool without chat gives way to the first enabled tool with
  chat, by name. Without such a tool, Settings explains that new drafts use Terminal
  until a tool with chat is on. The preference stays on Chat.
- A terminal session offers each enabled tool and Shell. A chat offers only the enabled
  tools whose plugin has `chat`, and no Shell.
- Without an enabled tool with chat, the **Chat** mode of a draft is off. A chat draft
  then cannot start, and an ended chat shows a problem in place of the tool of the next
  turn.
- **Start chat** and **Send** in a chat stay off until the message editor has text or a
  file.
- [`chat-start`](PROTOCOL.md#chat-start-and-chat-send) starts a chat draft, and
  `chat-send` starts each later turn. The terminal requests reject a chat, and the chat
  requests reject a terminal session.
- The server rejects a chat start or a chat turn with a tool without chat, and a chat
  turn without a message.

#### Turn process

The server starts the command of a turn with `$SHELL -c`, or `/bin/sh -c` when `$SHELL`
is unset. The process gets the environment of the server with `BBFLOW_SESSION` and
`BBFLOW_DIR`, as a session terminal does. bbflow sets no `TERM` for it, and the shell
reads no interactive startup files. The process runs in the session workspace, in a
process group of its own.

- The command of a turn is the command of the `chat` mode of the plugin. It starts with
  the variables of `chat.env` and the CLI path of the tool at the time of the turn. A
  chat draft saves the terminal command of its tool, as a terminal draft does, and a
  turn does not use it.
- A print mode command includes the choices and the resume or handoff options.
  The limit of 1,000 bytes per startup command applies. See
  [Chat sessions](PLUGIN.md#chat-sessions) for the command forms.
- Claude Code reads one message and any permission decisions from standard input.
  The server closes the input after the result so the process can exit.
  If the shell closes the input during the first write and exits with a nonzero
  status, the turn shows the shell error and exit status. The draft stays pending.
  Other print mode tools take the [message at the start](#message-at-the-start)
  in the command and read standard input from the null device.
- Codex and the built-in print mode chats accept PNG, JPEG, GIF and WebP attachments by MIME type.
  Pi also accepts `text/*`. Each turn has a 10 MiB budget for native attachments.
  Other files, empty files and files that exceed the budget or command limit keep
  their quoted paths in the message. The original attachments stay in SQLite.
- The archive records the message as a sent message. In the print mode, the draft
  becomes pending before the process starts. It clears after the server writes the
  message to Claude Code or starts another print mode tool. In Codex and ACP
  turns, it becomes pending before the write of the prompt, and it clears after that
  write. A turn that fails before its prompt leaves the draft as it was, so the
  user can send it again. A failed write of the prompt leaves the draft pending. See
  [Message at the start](#message-at-the-start).
- The start event has `chat` (`print` or `acp`) and the `command` of the process, with
  the choices of the turn, as for a new terminal. See [Request rules](#request-rules).
- In print mode a stop sends SIGHUP to the process group and SIGKILL after two
  seconds. The end of the process also ends the rest of its group.
- A chat turn has no [startup steps](PLUGIN.md#startup-steps), because it has no prompt
  where a step can type.

#### Turn recording

A turn records each line that the CLI writes to its standard output as a `stdout`
event, and each line of its standard error as a `stderr` event. Claude Code, Codex and ACP turns also
record each line that bbflow writes to the standard input of the CLI as a `stdin`
event, before the write. The data of an event is the original bytes of the line, with
its line end. These events are the original record of a turn.

- A line longer than 1 MiB takes more than one event. The events of a line join to it.
- The server records a line before it handles the line. Thus a message that bbflow
  sends comes before the answer to it.
- The order of a `stdout` line and a `stderr` line that the CLI writes at almost the
  same time is not exact.
- The events stay rows. [Compaction](#compacted-terminals) does not move them.

#### Codex turns

Each turn runs `codex app-server --stdio` over local pipes. The server records
`print` for a single-process turn. The recorded `initialize` request identifies
the Codex protocol. The parser also reads earlier `codex exec` recordings.

- After initialization, bbflow sends `thread/start` or `thread/resume` with the
  workspace and any selected model, sandbox, approval policy and reviewer.
  A different thread ID on resume or a mismatch in explicit permissions stops
  the turn before the message goes out.
- `turn/start` carries the thread ID, message, image paths and any selected effort.
  The parser follows the returned turn ID and thread ID. It reads steps, partial
  text, token counts, [approvals](#approvals-in-a-chat) and the turn result.
- Stop requests `turn/interrupt` for an active turn. The server waits up to two
  seconds for the result. It closes the input on completion or stop and ends
  the process group if the app server does not exit within five seconds.

#### ACP turns

In a turn of a plugin with the `acp` protocol, the command starts the ACP server of the
CLI, such as `agy acp`. It has the fixed arguments of `chat`, the `args` of the
permission mode when its binding has them, and the `args` of the launch inputs. The
bbflow server is the ACP client. See [ACP chat](PLUGIN.md#acp-chat) for the way that
each choice reaches the CLI.

- The first turn initializes ACP v1 and opens a session with `session/new`,
  `session/resume` or `session/load`. The server keeps the process after the reply.
  The same chat can reuse it when the tool ID, workspace, shell and command match.
  Each turn still has a separate run ID. Lines between turns have an empty run ID.
- A tool or command change closes the old process. Stop, archive, worktree removal
  and server shutdown also close idle connections. A stop that names an ended run
  leaves the idle connection open. Closing a view leaves it open too.
  An agent has five seconds to exit after its input closes.
- The server applies the selected options before sending one `session/prompt`.
  It uses the latest config options and command list the agent reports.
  Setup responses and live option or command updates have a 1 MiB limit.
  The server records requests and responses, including changes of options.
- A prompt carries the message text. The server reads attachment bytes from SQLite.
  It uses native image or audio blocks when supported, then embedded resources
  when supported. Unsupported files and files beyond a 10 MiB inline budget use
  the quoted path. The budget leaves room for escaping in a 64 MiB JSON line.
- The parser matches the session and prompt IDs. It ignores history replay before
  the prompt. A new message ID starts a separate step. Plan updates replace the plan.
  An edit shows the range between the common prefix and suffix of the files.
  The view separates turn and context token counts. It previews embedded
  raster images and audio up to 256 KiB of base64. It never fetches agent URLs.
- A reply ends the turn. The server preserves partial steps for a cancellation,
  refusal, limit or error. Stop sends `session/cancel` during a prompt and cancels
  pending permissions. A stop ends the connection even when the agent answers.
  After two seconds the server can kill an unresponsive process.
  A protocol error ends the connection. The run detail has the error.
- After a disconnect the server prefers `session/resume` when the agent offers both
  resume and load. If resume returns JSON-RPC error `-32601` (method not found),
  the server tries `session/load` with the same native session ID. Other errors end the turn.
  If the agent offers neither method, the next message starts a new native session
  with the [handoff folder](#handoff-folder). The server never resends a prompt on reconnect.
- An ACP turn gets no trust option of a managed worktree. `agy acp` has no
  `--settings` option, and it does not ask about folder trust.

#### Next turn

After a turn ends, the message editor shows the tool for the next turn beside **＋**.
It uses the selection rules of the [tool options dialog](#bar-of-a-new-terminal).
The editor shows the permission mode on narrow screens and more choices when space
allows. The button of the message editor is **Send**.

The tool button opens the [tool panel](#drafts-and-launch-options) in a centered
dialog. The dialog fills the mobile layout.
Missing inputs and preview errors block **Send**.
The editor shows the problem when the dialog closes.

- An open ACP connection continues the conversation even for a CLI without resume.
  Otherwise the server reads the native session ID of the CLI from the recorded lines of the
  turns. The lines are untrusted, so an ID counts only when it has 1 to 128 characters
  of `A` to `Z`, `a` to `z`, `0` to `9`, `.`, `_`, and `-`, and starts with a letter or
  a digit. The next turn resumes that native session only when the latest turns used
  the same tool and one of them printed an ID. bbflow does not resume a native session
  across tools.
- A turn with another tool starts a new native session. The server then writes the
  [handoff folder](#handoff-folder), and the turn gets the handoff options of the
  plugin, which give the CLI read access to the folder. The command has the path of the
  folder as one quoted shell word. The first turn of the draft of a fork gets them too.
  A turn with the same tool that has no ID to resume starts a new native session in the
  same way.
- A turn that resumes writes no handoff folder, and its start event has no `handoff`.
- `session-handoff` names in `resume` the tool whose next turn resumes. No tool
  resumes when the tool of the latest turns is off or has no chat now.
- A tool change in the dialog leaves the shared message alone until the dialog
  closes. If the final tool differs from the opening tool and cannot resume, the
  view adds the [handoff block](#handoff-block) with an exact revision check.
  If another view saved a newer message, the view tries once with the newer text
  and attachments. Edits during the save keep the prompt.
  The user can remove the block. Selecting the `resume` tool
  leaves an existing block in place.
- The draft is shared by all views, and the tool belongs to one view. Thus only a
  selection by the user changes the draft. The open of a view changes nothing.
- While the selected tool matches `resume`, the ＋ menu hides **Handoff prompt**.
  If the message still has the block, the editor disables **Send** and offers
  **Choose tool** and **Remove prompt**. Both keep the text and attachments.
  **Message saved** describes the shared message, including the block.
- A chat handoff describes the previous turn. A terminal handoff describes the
  earlier terminal. Existing chat drafts keep the wording of any saved prompt.
- When no turn can resume, the server offers the block after a turn, also when the user
  already wrote the next message. The block goes above that text. After a draft that
  had the block, the server offers it no more, so a removal stays.
- The handoff folder stores each turn as `terminals/<number>-<run-id>.md`: a Markdown
  transcript of the steps and the reply, derived from the recorded lines.

#### Chat turns

[`chat-turns`](PROTOCOL.md#chat-turns) returns the turns of a session. The recorded
lines stay the original record, and a turn is derived content.

- The server creates a `chat_turns` row with the run and its launch choices. It links
  the pending draft in the transaction that records the send attempt. A failed Codex or ACP
  setup has no link. A later draft can confirm delivery. For turns from before
  format 38, the first send between the neighboring runs gives the message.
- The server reads runs in batches of 16, newest first, before the requested run.
  A refresh skips unchanged turns before it reads saved steps and denials.
  The server stops at the page limit.
  Resume checks native IDs from the latest tool back to the first tool change.
- Live views share a parser for each run. It keeps partial lines for each pipe and
  reads new events after the last sequence it processed. The recording stays in SQLite.
- At the end of a pipe turn, the server saves its result, `chat_steps`, `chat_denials`
  and `search_rows` together. An optional step position links a denial to a tool call.
  A failed step alone does not imply a denial. A read rebuilds a missing result or one
  with an old parser version or last sequence. The end of a turn can race with this read.
  A fork that cuts a turn short always reads the original events through its cutoff.
- A step is thinking, a text of the agent, or a tool call with its input and output.
  The reply is the result of the CLI. The server cuts long text.
- Claude Code and Pi can send text before a message ends. A live read shows the
  partial text once. The complete message replaces it. A stop preserves unfinished text.
- The server uses recorded patches from Claude Code and Pi, and previews the contents
  of writes when available. It never reads current files to reconstruct old edits.
  Codex reports file actions and paths. MCP calls can include arguments and results.
  A plan update replaces the earlier list. Pi can update a tool before it ends.
- Token counts come from the CLI. Claude Code reports turn usage. Pi adds the usage
  of the assistant messages. Codex reports cumulative thread usage. Input includes
  cached tokens and output includes reasoning. A reported cost comes from the CLI.
  The server treats `total_cost_usd` in a Claude Code result as the cost of the
  native session, including when a plugin wraps Claude Code. Pi reports turn
  cost and can mark it as an estimate. bbflow does not calculate prices.
- The server derives counts for Codex and print mode when it reads a page. For Codex it
  subtracts the preceding report from the current report, including the breakdown.
  For per-turn reports it adds the counts through each turn. A change of tool or
  native session starts a new total. When a page starts within a thread, the
  server reads earlier usage steps and replays missing or stale results as
  needed. It omits a derived count if a required report is unavailable or
  if the counters decrease. It never combines reports across an unknown tool ID.
- The latest completed Claude Code turn can offer `/context` and `/usage` from the
  `slash_commands` list in its first stdout event. Selection only edits the draft.
- A tool step has the times when the server recorded the line that started the call and
  the line that ended it. A line has the time of the event that holds its line end. A
  call that is done in its first line, such as a file change of Codex, has no times.
  Pi can run the calls of a message one after the other, so a Pi call starts at its
  `tool_execution_start` line and has no start before it.
- A tool step also has the duration that the CLI reported for the call. Claude Code
  reports it for a Bash call, in its `task_notification` line.
- A turn that ended without a result has the lines that are not events, such as the
  standard error of the CLI, and the run detail, such as an exit status or an error of
  an ACP turn. A stopped turn has no run detail.
- Claude Code reports the duration of a turn. For the other formats, the duration is
  the time from the start to the end of the run.
- The turns of bbflow 0.0.39 and 0.0.40 ran in a PTY. The server reads them from their
  recorded output, after the echo of the startup command. It also reads the stream-json
  events of the Antigravity turns that ran before Antigravity used ACP. The next turn
  of such a chat resumes the same conversation over ACP.
- The end of a turn writes its text to the [row log](#row-log): the lines of its steps,
  its reply, its problem, and its denials. Each row has the last event of the turn. A
  server start builds the rows of a turn whose log is not complete. The row log
  and handoff transcript omit usage metadata.

#### Approvals in a chat

Claude Code, Codex and ACP agents can ask for approval during a turn. The server assigns
a fresh ID to each request. Any view can answer once. A recorded request has no
authority. The server limits each request to 128 KiB of tool data and each turn
to eight pending requests. It never selects a permanent option.

- Claude Code sends a `can_use_tool` control request. Approval returns the original
  tool input. Denial blocks the call. The server denies unsupported or excessive
  requests and removes cancelled requests.
  The server denies `AskUserQuestion` because a permission decision cannot provide answers.
  Approving `ExitPlanMode` lets Claude Code leave plan mode for the rest of the turn.
  Later tool calls can still require approval.
- ACP approval selects `allow_once`. Denial selects `reject_once` or cancels
  the request when the agent offers no such choice. The server cancels requests
  without a one-time choice and requests over the limits.
- Codex asks for command execution, file changes or additional permissions.
  For file changes, bbflow pairs the request with the changes on the matching item.
  It denies a change without a preview. Approval accepts one command or change.
  For additional permissions it grants only the requested access for the current turn.
  The server rejects unsupported requests and removes resolved requests.

A pending request has no time limit. The turn can keep running until a web view
answers or the user stops it. See [Waiting for input](#waiting-for-input).
`bbflow session send` can start a turn that asks for permission. The CLI cannot answer it.

| Type | Source of a denial |
| --- | --- |
| Claude Code | `permission_denials` of the result. |
| Codex | A declined request or an empty permission grant. For earlier `exec` turns, the parser uses approval errors on standard error. |
| ACP, such as Antigravity | A `reject_once` response to `session/request_permission`. |
| Pi | None. Pi has no approvals. Its **Read only** permission limits the tools. |

A stream-json turn of Antigravity from before ACP shows a tool error with
`denied permission`, or else `denied_actions` of the result.

#### Chat view

The chat view replaces the terminal of a chat session. It shows each turn with its
message, its steps, its reply, and its denials. It has no terminal, no terminal
selector, no message bar, and no terminal keys. The [workspace pane](#workspace-pane)
has no **Messages** view, because the chat shows the messages.

Preact renders the [chat transcript](../web/src/chat.tsx). It keys each turn by its
run ID and each step by its position in the full turn. A refresh keeps the text
selection in an unchanged reply. **Earlier turns** keeps the first turn of the
previous page in place.

On a local connection, a Markdown link to an HTML file in a reply uses
[Open in browser](#file-menu). The path can be relative to the session workspace
or absolute within it. The link must name a file without a query or fragment.
The server checks the file when the user clicks. Remote views show these paths as text
and suggest asking for an [HTML artifact](#html-artifacts) once per reply.

- When the transcript overflows, the navigation buttons appear on the right edge.
  They stay visible without a toggle when the transcript container is at least
  864 CSS pixels wide and 210 CSS pixels tall. In smaller panes, the
  **Message navigation** tab opens the buttons over the transcript. The tab stays
  open across jumps and closes on a manual scroll, an outside click, or Escape.
  The fixed buttons and the closed tab use 72% opacity until they receive focus
  or the pointer hovers over them.
- **Earlier message** and **Later message** step between turn starts. A step back
  from inside a reply first returns to its message. A step before the first loaded
  turn reads the previous page. A step past the last message goes to **Latest output**.
  The [message bar](#message-bar) shortcuts also work in the chat and its navigation
  buttons. They leave the message editor and other panes alone.
- The toolbar keeps the branch and any start warning. During a turn, the editor shows
  the tool and its choices as read-only, even with a queued message. Between turns,
  the editor shows the tool for the [next turn](#next-turn).
- The message starts at one line and grows until it reaches the height limit. The
  limit is four lines on phones and fewer when the keyboard leaves little room.
  **Expand message** gives an overflowing message the space of the transcript.
  **Collapse message** and **Queue** restore the transcript. Save errors stay visible.
- When the keyboard or the editor changes height, the view keeps the latest reply
  visible if the reader was within 40 CSS pixels of the end. A reader farther up
  keeps the same scroll position while the content fits.
- When a sent message takes at least 12 lines after wrapping, the chat shows the
  first 8 lines. **Expand** shows the full text. **Collapse** restores the preview.
  The handoff prompt and attachments stay outside the preview. The chat keeps
  the preview while hidden so a pane switch preserves the scroll position.
- A message without a receipt of its delivery has the **Not confirmed** badge of the
  **Messages** view. See [Sent messages](#sent-messages).
- Hovering over a user message with a mouse or tapping it with a finger or pen
  shows how long ago the user sent it.
  A mouse hover shows the controls after 150 ms. They stay visible for 200 ms
  after the pointer leaves so it can reach the button.
  The controls float below the message or above it when space is limited.
  They adjust to changes in the pane and stay clear of **Stop** and message
  navigation without moving the transcript. Selecting text across a message
  omits the controls.
  Scrolling hides them unless the button has keyboard focus. Tapping again hides them.
  A tap can shift the transcript by up to 10 CSS pixels without hiding the controls.
  Messages with body text also show **Copy message** beside the time.
  Keyboard focus reveals the controls even when the browser scrolls the button
  into view. The button copies the full text, even from the preview. It preserves
  whitespace and skips attachments and separate handoff, search, and operation prompts.
- **Copy block** copies the text of a fenced or indented code block in an agent reply.
  It omits the Markdown fences and one final newline. It preserves indentation,
  other line breaks, and trailing spaces. The button reports clipboard errors.
- When the tool of a turn differs from the tool of the turn before, a rule names the
  tool and **new session**, or **new session with the handoff prompt** when the message
  starts with that prompt. The view recognizes both the earlier terminal wording
  and the current chat wording. It shows the exact prompt from each message.
- Progress messages use the Markdown renderer of the reply. They stay visible
  after the turn ends. If the result repeats the last agent message, the view
  shows that message once as the reply. Plans and media keep their own views.
- During a Codex turn, the view shows the latest retry message and details when
  Codex reports `willRetry`. A new item, model output, a plan update or an increase
  in the thread token count clears the message. The first count in a turn sets
  the baseline. The view shows an automatic approval review until all open reviews finish.
  These notices last only for the live turn. They add no steps to the transcript.
- After 30 seconds without a Codex turn update, the view shows the time since the
  last update in whole seconds. It uses the device clock. A running tool or a
  pending permission request hides this timer. A permission answer restarts the timer.
  Silence does not establish that the turn has stalled.
- The view groups consecutive tool calls and thoughts between messages. Each group
  starts closed. Running calls stay visible below the group label until they end
  or the turn stops. A group with only thoughts has the label **Thinking**.
- The group label shows the call count and each tool name once. When all calls
  have times, it also shows the time from the first start to the last end.
- A tool call shows the duration that the CLI reported, or else the time between its
  two lines. A call of 5 s or more stands out. A running call counts whole seconds with
  the clock of the device. A click on a call opens its output. A refresh keeps the
  groups and outputs that the user opened.
- In a chat narrower than 540 CSS pixels, the input appears below the tool name.
  On touch screens, group and call buttons are at least 44 CSS pixels high.
- Progress messages, tool groups, and replies use the full width of the turn.
- A left-aligned **Details** button ends each finished turn. It shows the usage
  icon alone or with a compact count for that turn. It uses the context count
  only when the agent supplies no total. Its accessible description identifies
  turn and context counts.
  The panel shows the tool, model, thinking effort, permissions, time, exact turn
  and thread counts, a breakdown, and cost when available. The breakdown covers
  the turn when its count is available. Otherwise it covers the reported total.
  The panel opens above or below the button without scrolling the chat.
  A tall panel scrolls separately.
  A click outside the panel or Escape closes it.
- The view reads the latest turns that fit in one reply of
  [`chat-turns`](PROTOCOL.md#chat-turns). **Earlier turns** at the top reads the turns
  before them. A large turn shows its latest steps and the number of the steps that it
  leaves out, and its first 100 denials. If a refresh skips a changed turn, the view
  drops earlier turns. **Earlier turns** reads them again.
- While a turn runs, the view checks for changed turns one second after each reply.
  While an ACP connection stays open between turns, the view checks every five seconds.
  Concurrent refreshes share one read. A status change during a read triggers another
  check after the reply.
- The view allows 30 seconds for a chat read. On failure it keeps the transcript and
  shows the error. It retries a failed refresh after five seconds for a timeout or a
  connection failure. A successful refresh clears the error.
- In [History search](#history-search), the heading of a result of a chat names its
  turn. **Show in chat** opens the chat and scrolls it to that turn, also when the view
  must read earlier turns first.
- Between turns, the session is `ended`. A chat hides the toolbar status.
  The [status watch](PROTOCOL.md#session-status) and the
  turns tell the view when a turn starts or ends, also a turn of another view. A chat
  has no view of an earlier terminal, and **More actions** has no **Fit to this view**.
- **Change permissions** in the denials of the latest turn opens the choices of the next
  turn. It shows only when the view can start the next turn.
- The details of a turn give the label of its permission mode from the plugin of its
  tool. A tool that the settings no longer have shows the recorded value.
- A floating control above the editor shows **Starting** and the tool name
  until the turn has a confirmed message and the editor has a later draft revision.
  The editor keeps the outgoing message read-only and disables the send shortcut
  and queue during startup. A failed start before delivery keeps the draft.
  An uncertain write keeps it locked for review. After confirmation, the control
  shows the elapsed time, or **Working** if the start time is unavailable.
  At the end of the chat, the last line stays above the floating control.
  When the reader scrolls up, the control moves into the editor action row.
  A narrow editor shows only **Stop** in this row. Moving the control keeps the
  transcript height and scroll range stable.
  **Stop** stays available during startup and the rest of the turn. It sends
  [`session-stop`](PROTOCOL.md#session-stop) with the run ID, without a confirmation.
  A late stop cannot end a later turn. The view reads the [handoff offer](#next-turn)
  after a stop. A stopped turn and a stopped terminal show a neutral **Stopped**
  label. Other turns without a result keep the recorded output and prompt the user
  to check that output and any file changes before retrying.
- **Queue** and the send shortcut save and queue one draft with text or files for the
  running turn. The editor shows the queued message in place of an editable draft.
  Only screen readers announce **Queued**.
  The shortcut does nothing with an empty editor or a queued message. **Edit queued message**
  restores the draft for editing. Each transition saves a revision for all views.
- The live turn holds the queued revision. The server keeps the draft and its files
  in history. Closing a view leaves the queue active. A server restart leaves the
  draft without a queue.
- The server sends the queued revision once if the process exits successfully, the CLI
  reports a successful result, and the same tool can resume its native session. It
  uses the choices and launch inputs of the completed turn. It checks the run and
  draft revision again before starting the next turn. For a queued follow-up, the
  server checks for a usable native session ID before it closes the ACP connection.
  It checks the exit before it resumes. Without resume or load, the connection
  stays open and the follow-up returns to the editor for a manual send.
- A stop, a failed or incomplete turn, or a failure to resume leaves the message in
  the editor. A send that reached the pending revision follows the usual
  [delivery rules](#message-at-the-start). A newer draft always stays.
- **Stop session** also ends a running turn.
- The stop ends the CLI as described in [Turn process](#turn-process). A tool call that
  the stop cut off does not continue, and its changes to files stay.
- The [side terminal](#side-terminal) and the Changes and Files views work as in a
  terminal session.

#### Limits of chat sessions

- The view polls once a second during a turn. A refresh can include partial text.
- [History search](#history-search) finds the text of a turn only after the turn ends.
  It finds no message of a chat. In a turn of bbflow 0.0.39 or 0.0.40, the rows are the
  JSON lines of the CLI.
- Pi prints an event for each token, so its recording is large. A refresh skips
  unchanged turns. It returns each changed turn in full within the turn limit,
  because later events can update earlier steps.
- A turn can block when the CLI waits for an answer. **Stop** ends the turn.
- A resume depends on the session files of the CLI. bbflow keeps no native state.
- Codex and Pi have no handoff options. They read the handoff folder only with their
  usual file access. An ACP CLI without additional directories does the same.
- An ACP turn fails when the CLI does not offer a chosen model, effort, or session
  mode. The turn shows the values that the CLI offers.
- A turn runs no interactive startup files of the shell. Thus an alias, a shell
  function, or a variable that only such a file sets does not work in a chat. Set such
  a variable in `chat.env` of the manifest, or in a startup file that the shell reads
  for each command, such as `~/.zshenv`.
- Codex and ACP chat previews show the server command. The turn passes the model,
  effort and permission choices over the protocol.
- The server offers no file or terminal methods over ACP, so the CLI uses its own
  tools. It offers no login. A CLI that needs a login fails the turn. Log in with the
  CLI in a terminal session first.
- Without a reported duration, the time of a tool call is the time between the line of
  the call and the line of its result. Claude Code can run the calls of one message one
  after the other. Then a later call counts the wait for the earlier calls while it
  runs. After its end, it also counts the wait, unless it is a Bash call.
- Codex starts a command a little before it prints its line, so the time of a command
  is a little short.
- The times of tool calls were verified in a PTY with Claude Code 2.1.345 and Codex CLI
  0.177.0, but not with Pi.
- Claude Code 2.1.346 and Pi 1.8.0 resumed a chat with a PNG and streamed text.
  Claude Code edited a file and ran a queued `/context`. Pi read a file in **Read only**.
- Codex CLI 0.177.3 requested a file change in **Read Only** and a command on resume.
  Claude Code 2.1.353 sent live tool requests over standard input.
- Antigravity 1.5.30 with Gemini 4 Hydrogen at low effort continued two prompts in
  one process. A separate turn wrote a file after a one-time approval in the browser.
  The view showed the diff, commands, model options and token counts.
- The ACP chat was verified with Antigravity 1.5.29: its session modes, the model and
  the effort as config options, **Skip permissions** as an option of `agy acp`, a tool
  call, and the resume of a session. Other versions can change these.

### Session forks

**Fork session** creates a fork: a new top-level session that inherits the history of
another session, its source, up to the time of the fork. The history stays in the
source, and the fork reads it there. The start of the fork writes the inherited history
to the handoff folder of the fork, so that a new agent can read it. The source continues
independently. bbflow sends no prompt by itself.

#### Fork action

`session-fork` names the source. The server holds the launch lock. The source must
exist, have a terminal and a saved project, and not be archived. Otherwise the server
creates no draft. A sub-session can be a source. See [PROTOCOL.md](PROTOCOL.md#forks).

The action creates a draft in the project of the source and opens it. The draft is a
top-level session outside the family of the source. Its name is **Fork of** and the
title of the source. Its tool, model, effort, and permission mode are the defaults of
Settings, as in each new [draft](#preparation). The action starts no process and writes
no files. The source can be live, and the action does not stop or change it.

#### Fork source and cutoff

- `sessions.fork_source` keeps the source of a fork, and `sessions.fork_cutoff` keeps
  its cutoff. Both are set when the draft is created, and they do not change. A session
  that is not a fork has no source and the cutoff 0.
- The cutoff is the sequence of the latest event of the archive at that time. This also
  applies when that event is in a block of a [compacted terminal](#compacted-terminals).
  Event sequences are shared by all sessions, and they only increase. Thus the inherited
  history is each event of the source with a sequence up to the cutoff.
- The cutoff can be 0, because the row of the first terminal of an archive exists before
  its first event. A fork at that time inherits no terminal and no message.
- Later output, messages, message receipts, and terminals of the source are not part of
  the fork, also when the handoff folder is written again.
- The source can be a fork. The fork then also inherits the history that its source
  inherits: each older source, up to the cutoff of the fork of that source.
- A fork copies no events, no process, and no agent state. It changes no files.

#### Workspace of a fork

The draft has the two workspace choices of a [sub-session draft](#new-sub-session), with
the source in place of the parent. With **Source workspace**, both sessions change the
same files. If that workspace no longer exists, the start fails, and the draft stays. A
**New worktree** does not get the uncommitted changes of the source.

#### Handoff folder of a fork

The start of the draft writes the [handoff folder](#handoff-folder) of the fork before
the process starts. The server reads the inherited history before it claims the launch,
so a failed read keeps the draft. Each later
[new terminal](#continue-in-a-new-terminal) writes the folder again, with the same
inherited history and the earlier terminals of the fork.

A failed write of the folder stops the start. Without a new worktree, the session
returns to the draft, and a new start uses the same cutoff. With a new worktree, the
checkout exists, so the server marks the launch interrupted.

Besides the files for the fork itself, the folder has `inherited/<session-id>/` for each
inherited session:

- `messages.md`: the messages of that session up to the cutoff. A message whose receipt
  came after the cutoff shows as Not confirmed. A message to a terminal that was live at
  the fork is under that terminal. This applies also when the message is newer than the
  last output of that terminal before the cutoff.
- `terminals/<number>-<run-id>.txt`: the transcript of each terminal of that session
  that recorded output up to the cutoff. The number is that of the terminal in its own
  session.

A terminal ended before the cutoff when its run has an end status and no event after the
cutoff. The end status and its event are one commit, so a later end never shows. See
[SQLite access](#sqlite-access). Such a terminal has the transcript of its saved final
screen. Another terminal shows as **live at the fork**, without an end time or an exit
detail. Its transcript is a reconstruction of its recording up to the cutoff. A chat
turn that was live at the fork has a transcript of its recorded lines up to the cutoff.
It shows no problem, as a live turn does. Without a reply before the cutoff, it says
that the transcript ends at the fork.

`README.md` says that the session is a fork. It lists each inherited session, from the
source to the oldest source. Each has its workspace, its cutoff, its terminals, and
whether the fork works in the same folder. Its rules add that the fork has no process
and no agent state of an inherited session. They also add that a terminal that was live
at the fork can still run and change files. It tells the reader to add the sequence
limit to each `bbflow query` command for an inherited terminal or chat turn.

The README does not give the title of an inherited session. The archive keeps only the
current title, and an automatic title can summarize a message from after the fork.

#### Handoff prompt of a fork

The handoff prompt of a fork names the source, the fork, and the README path. It says
that the session is a fork without agent state from the earlier terminals. It also says
that the other session can still run, and that the fork can work in a different folder.
Its other requests are those of the [handoff prompt](#handoff-prompt).

The draft of a fork gets the [handoff block](#handoff-block) when it opens. **Handoff
prompt** is in the [＋ menu](#add-to-message-menu) of the draft before the folder exists,
because the start writes the folder. For a tool that takes the
[message at the start](#message-at-the-start) in its startup command, **Start terminal**
passes the prompt there. For another tool, the message stays in the editor until the
user sends it.

#### Limits

- A fork starts at the time of the action. The user cannot select an earlier point of
  the source.
- The sidebar does not show the source of a fork. The name of the draft is the only
  mark, and the user can change it.
- The terminal selector, the **Messages** view, and history search of a fork show only
  its own terminals and messages. The inherited history is in the handoff folder and in
  the source session.
- `bbflow query` adds no inherited history. SQL reads it from the source with
  `fork_source` and `fork_cutoff`. `bbflow skill search` has an example.
- An inherited transcript has the limits of each handoff transcript. See
  [Continue in a new terminal](#continue-in-a-new-terminal).
- Each write of the folder reconstructs each terminal that was live at the fork, while
  the server holds the launch lock. A long recording can delay other launches then.
- A fork in a new worktree has only the committed files of its base. An inherited
  transcript can show changes that are not in that worktree.

### Earlier terminals

A session with more than one terminal shows a terminal selector. An earlier terminal
shows its saved final screen, as an [ended session](#display-of-an-ended-session) does.
This view is read-only. It leaves the live process, its capture, and its views active.
Only views of the live terminal can change its size. A reload and the session link open
the latest terminal.

#### Terminal selector

Preact renders the [terminal selector](../web/src/terminal-picker.tsx). It names
the shown terminal, lists the terminals in start order, and steps to the earlier
or later terminal. It marks an earlier terminal as **History** and **Read-only**.
The editor keeps the session draft and hides **Send** in that view.
A session with one terminal shows no selector.
**Show in terminal** in the **Messages** view can also open an earlier terminal.
See [Jump to another terminal](#jump-to-another-terminal).

#### Terminal list

The view reads the list of terminals with `session-terminals`. The
[tool options dialog](#bar-of-a-new-terminal) takes the tool ID, the `choices`, and
the `inputs` of the latest terminal from it. See
[PROTOCOL.md](PROTOCOL.md#session-terminals) for its fields, also for the runs of
earlier bbflow versions. The view reads the list when it opens a session, when the
selector opens, and when a terminal starts or ends. `status-watch` reports a start or an
end in another view. The five-second refresh of the session list also finds a terminal
that started and ended between two status messages. A failed read keeps the list.

Until a new terminal has a run record, the list ends with a `starting` terminal, and the
view reads the list again every five seconds. When another view starts a newer
terminal, a view of the saved screen of the latest terminal keeps that terminal. It
then shows it as an earlier terminal, so that the selector and the message marks match
the screen.

#### Limits

- The UI shows only one earlier terminal at a time, as its saved final screen.
- The terminal list reads every start event of the session, so a long session makes the
  list slower to load.

### Smart search

**Smart search** on a project and **Search prompt** in a draft select Chat and add
the same [prompt block](#add-to-message-menu). Without a chat tool the draft reports
the problem and adds no prompt.
In an existing session, **Search prompt** keeps the session mode and tool.
The editor asks what to find in the session history.

The prompt points to [`bbflow skill search`](COMMANDS.md#agent-guide) with the
server executable and instance directory. It asks the agent to exclude the
current session ID from evidence and keep SQL in scope. The project scope uses the project ID.
**All projects** uses all sessions, including standalone sessions. A standalone session
offers only this scope. The scope menu follows project renames. If the project
of a saved prompt was removed, the editor shows **Removed project** and keeps
the saved scope until the user changes it.
The [search command](COMMANDS.md#search-history) uses [history search](#history-search)
and returns an error for an unknown project ID.
The scope does not restrict other commands the agent can run. The agent chooses
search terms and citations. A sandbox can block the command or local server access.

### History search

**Search history** finds literal text in the rows that the terminals of one session, one
project, or all sessions showed, and in the text of chat turns. It is the Search view of the
[workspace pane](#workspace-pane). It reads the [row log](#row-log) and the screen of
each live terminal, but not input events, unsent drafts, or attachment contents. It
does not send input, resize a PTY, or change a session or the selected session.
[PROTOCOL.md](PROTOCOL.md#recorded-output-search) has the requests and replies.

#### Scope

- **This session** is the selected session with all its earlier terminals. When the
  view shows another session, the search of this scope runs again for that session.
- On a page without a session, a search of **This session** changes to **All
  sessions**. The next session returns it to **This session**, unless the user selected
  a scope or used **Show in terminal** after the change.
- The project scope uses the current project membership. It keeps its project when the
  page changes, and it follows a rename. A search of a removed project changes to **All
  sessions**, which still includes the sessions of that project.
- **All sessions** includes standalone sessions and other projects. Every scope includes
  archived sessions.

#### Matching

- The query is literal text of 1–256 Unicode characters. Wildcards, SQL syntax, and
  markup have no special meaning. Search ignores case through simple Unicode folding,
  unless **Match case** is on. It does not expand characters or normalize Unicode.
- A match stays in one line: a row and the wrapped rows that continue it. It does not
  cross a line break, a terminal, or a session. Each line gives at most one result, at
  its first match.
- The history service uses parameterized SQLite reads on a separate read-only
  connection. There is no full-text search index.
- Search reads the rows of each terminal in order from the row log. For a live
  terminal, it then reads the rows that the screen shows and the log does not have yet.
  It reads the log of an ended terminal only when the log is complete. See
  [Live terminals and replay](#live-terminals-and-replay).

#### Pages and scan limits

- The view loads pages of 20 results, and a request allows at most 50.
- Each page reads at most 32 MiB of row text, with a five-second deadline. A page that
  stops at a limit is incomplete. After progress, it can continue from its cursor.
  Without progress, the view can retry the same cursor.
- A change of the query or the scope cancels the obsolete requests. The server cancels
  their SQLite work at the cancel or at a disconnect. A late reply cannot replace a
  newer search. A hidden view keeps its query, its results, and its running search. A
  reload resets the view.

#### Snippets and recorded rows

- Each result has a snippet: its match with two rows on each side, from the same
  terminal. The snippet reads of a page share a separate one-second budget. A failed
  snippet read keeps the match with the text of its line.
- When a jump does not find its row in the terminal, the result shows its recorded rows.
  These are 12 rows on each side of the match, from the row log. The read stays within
  the terminal of the match, with a five-second timeout. A failed read keeps the result.
  `bbflow query` reads all rows.
- Each result keeps the text of its match. A read that finds another text at the place
  of the match is an error, and the result keeps its text and its snippet. This happens
  when a row of a live screen changed. It also happens when a resize moved the row back
  to the screen, where the row gets a new number.
- The results and the recorded rows render as text with a highlighted match. They never
  execute terminal escapes or interpret HTML or Markdown. The view identifies the text
  as derived from session recordings.
- For nearby matches in one chat turn, the view omits repeated context lines.
  Each match keeps its own jump. **Show in chat** highlights the target turn.

#### Show in terminal

**Show in terminal** opens the terminal of a result, also in another session, and the
list stays. An earlier terminal shows its saved final screen. The view finds the row by
its text, because the view can have another width than the row log. Results of one
terminal with the same text go to their own places, from the end. When the terminal
does not show the row, the result shows its
[recorded rows](#snippets-and-recorded-rows).

When a full frame of a new size comes within 2 seconds of the jump, the view scrolls to
the row again. The last click decides the session, the terminal, and the row.

#### Limits

- Search finds the text that a terminal showed when each row left its screen. It does
  not find text that the application erased or wrote over before that. See the
  [limits of the row log](#limits-of-the-row-log).
- Search does not find a phrase across two lines that the application wrapped itself.
- Search joins at most 256 wrapped rows into one line. It searches a longer line in
  parts of 256 rows, and it does not find a match across two parts.
- A long line gives one result, also when it has more matches.
- **Show in terminal** can scroll to another row with the same text. A copy that did not
  load, or that the terminal showed after the search, moves the jump one copy later.
- A terminal does not show a row that its scrollback dropped, or that the application
  erased. The result then shows that row from the log.
- Large-archive performance is verified for one archive only. See
  [Checks of history search](#checks-of-history-search).

### HTML artifacts

A session can [create](COMMANDS.md#create-an-artifact) a private HTML page.
SQLite stores the latest copy under a random ID. An update checks the session
ID and replaces the page in one statement. Removing a worktree leaves the page
available. An artifact link always opens the current page, even in an old reply.
The transcript retains the original link. A fork does not copy the artifact.

Use one nonempty UTF-8 HTML file up to 4 MiB without null bytes. Inline styles
and scripts can run. Embed images, fonts, and media with data URLs.
The [viewer](PROTOCOL.md#artifact-viewer) fills the browser tab and does not
serve other files. In a standalone web app, the viewer includes a link to
the bbflow home page. A page that depends on other files or a network
service can appear incomplete.

The viewer uses the same local and remote access rules as the web UI.
The ID is a locator. Anyone with access to the instance can read its artifacts.
The server escapes the HTML into a sandboxed frame. Both the viewer and the
frame have opaque origins. The viewer's content security policy blocks HTTP
requests, WebSockets, external resources and frame navigation to other sites.
Scripts can still send WebRTC ICE traffic to STUN and TURN servers. Keep
secrets out of artifacts. The frame cannot open windows or navigate the parent.
The web UI keeps its own content security policy.

The sandbox blocks form submission. In tests, Chrome suppressed the `submit`
event while WebKit still fired it. Access to `localStorage` or `sessionStorage`
throws `SecurityError` because the frame has an opaque origin.

### Workspace pane

The workspace pane is to the right of the page. It shows one of five views: **Search**,
**Messages**, **Changes**, **Files**, or **Shell**. See
[History search](#history-search), [sent messages](#sent-messages),
[Changes pane](#changes-pane), and [side terminal](#side-terminal). A session can show
each view, except a [chat session](#chat-view), which has no **Messages**. Home and a
draft can show only Search. An ended session keeps the pane while its
workspace exists.

#### Pane width

The user sets the width of the pane. A change of the pane width does not resize the
session terminal, which scrolls instead. See [Terminal size](#terminal-size). A new
terminal starts with the size of its view. When the main area is narrower than
1187 pixels, the open pane takes the place of the page.

#### View switch

In such a narrow main area, a session shows a view switch for the session and for each
view of the pane except Search. A chat calls its session button **Chat** and omits
**Messages**. Both switches share the title row from 760 pixels and sit below it at
smaller widths. Below 380 pixels, **Messages** reads **Sent**. The on-screen keyboard
hides the switch. Using the keyboard to select **Terminal** or **Chat** returns focus
to the last focused control in that session view if it still accepts focus.

A hidden session terminal stays connected and keeps its PTY size.
When a session opens while a view of its pane shows, its hidden terminal uses
its last shown size in the browser tab. Without that size, it uses the last shown size
of another session terminal, or else 80 columns and 24 rows. A terminal that starts
hidden starts with that size, and a join keeps the PTY size.

#### Pane state

Each session has its own open state and view of the pane in the browser tab. Home
and drafts share one state. A jump from Search to another session gives that
session the Search view. A change of the window width keeps the shown view. The width
belongs to the browser tab. Other browser tabs keep their own state, and a reload resets
it.

### Changes pane

The Changes and Files views of the [workspace pane](#workspace-pane) show the files of
the session workspace. Both views leave the files, the Git index, and the branches
unchanged. The server saves the choice of diff base in SQLite. [PROTOCOL.md](PROTOCOL.md#workspace-changes) has their operations.

Preact renders the [scope menu, file lists, and line counts](../web/src/diff-pane.tsx)
and the [image view](../web/src/image-view.tsx). CodeMirror renders text files and
their diffs.

**Changes** lists the changed files with their line counts and a line total, and it
shows each file as a diff. A scope menu selects the changes: all changes since the
session base, the uncommitted changes, one commit, or a range of commits. **Files**
shows the workspace folder as a tree, with the current content of each file. The tree
marks the entries that Git ignores. Both views show images, give a preview of Markdown
files, and have a [file menu](#file-menu).

Below 520 CSS pixels of editor width, **Changes** uses **Unified**. Selecting **Split**
at that width shows a hint. When the editor has enough room, it switches to **Split**
and clears the hint. A layout change keeps the selected file and restores the vertical
scroll offset of a text diff as far as the new layout allows.

Outside a Git repository, or without a Git executable on the server, only **Files**
works. The pane reads its lists when it opens, on **Refresh**, on a change of the view,
and when the window gets focus. It does not watch files.

#### Scopes

**All changes** compares the session base with the current files. It is the default
scope when the session has a base. Each session can save a base in `diff_bases`.
All views of the session read that choice on refresh. Changing the base returns
the view to the default scope. It never changes the worktree creation record.

- A branch uses the merge base of `HEAD` and the local or remote-tracking branch.
  The server reads local refs on each refresh. It does not update them. A rebase or merge
  can move the base even when the saved branch name stays the same.
- A commit ID fixes the base at that commit. **Worktree base** selects the commit
  that bbflow recorded at creation.
- **Default** clears the saved choice. A ready managed worktree follows its launch
  branch. A tag, a commit ID, or a revision expression such as `@{u}` or `@{-1}`
  keeps the creation commit.
  For a launch from `HEAD` or `@`, bbflow uses the default branch only if the merge base
  is the creation commit or a descendant of it. This keeps earlier work on a
  feature branch out of the diff.
- The default branch is the target of `origin/HEAD`, or else `main`. Other sessions
  use its merge base with `HEAD` by default. They have no default base if the
  branch or merge base is missing, or if the merge base is `HEAD`.
- If a branch disappears or loses its common history with `HEAD`, a managed
  worktree uses the creation commit when available. Other sessions have no base.
  The view warns when a saved choice is unavailable and keeps it for later refreshes.
  If the creation commit is also unavailable, the view can still show uncommitted
  changes and let the user choose another base.

The commit list follows the first parent from `HEAD`, up to 30 commits, and stops at the
base. Without a base, it lists the latest commits of `HEAD`. It omits the last commit of
a shallow clone, because its parent is missing, and it keeps a root commit. When a
rebase or a reset removes a selected commit, or the session loses its base, the next
refresh uses the default changes.

| Choice | Old side | New side |
| --- | --- | --- |
| **All changes** | The session base. | The current files. |
| **Uncommitted changes** | `HEAD`, or the empty tree in a repository without commits. | The current files. |
| One commit | Its first parent, or the empty tree for a root commit. | Its own tree. |
| A range | The first parent of the oldest selected commit. | The newest selected commit, or the current files when the range has **Uncommitted changes**. |

A diff that ends at a commit has no untracked files. The labels do not claim that one
session made the changes, because other sessions and tools can share a workspace.

#### Images and Markdown preview

PNG, JPEG, GIF, WebP, and SVG files show as images. The server reads the raster format
from the first bytes of the file, not from its extension. Images show only in `img`
elements, from `data:` URLs, where an SVG file cannot run scripts or load other files.
The page policy also allows images only from the page and from `data:` URLs. An SVG
file shows as an image only when it is well-formed XML with the root element `svg` in
the SVG namespace. The browser parses it into a detached document, which runs no
scripts and loads no files.

The Markdown preview uses markdown-it to render CommonMark, GitHub tables,
strikethrough, and task lists in `.md` and `.markdown` files. It disables task list
checkboxes. Only `http:`, `https:`, and `mailto:` links open, in a new tab. Other links
show as text. `javascript:`, `vbscript:`, `file:`, and most `data:` links stay Markdown
source text. A deleted file, a binary file, a symlink, and a file above 1 MiB have no
preview.

The preview reads Markdown images from paths relative to the Markdown file, within
the workspace. A preview at a commit reads images from that commit. Remote images
and unavailable files show a label with the source and alternative text.

The preview also recognizes a standalone `img` or `picture`, optionally inside an
`h1` with plain text. It keeps a numeric image width and skips comments in the heading.
For a `picture`, it selects a single path from a `source` that matches the light or
dark appearance when the preview opens. Otherwise it uses the `img` source.
The preview shows other HTML as text.

#### File menu

The file menu copies the absolute or the relative path of the selected file. For a
current file in the workspace, **Show in Finder** shows the file in Finder. For a
current HTML file on a local connection, **Open in browser** opens it in the default browser, also above
1 MiB. A deleted file, a symlink, and a diff that ends at a commit do not have these two
items. The ⋯ button of the file header shows the result of an item as its tooltip.

The server rejects a path through a symlink. On macOS, it runs `open -R` for
`workspace-reveal`, so Finder selects the file and does not open it. For
`workspace-open`, it runs `open -a` with the application that opens `https` links, so an
editor that owns HTML files does not open the file. The browser loads the file as a
`file:` page, with its relative and external files. A `file:` page has an opaque origin,
so the server rejects its RPCs. Thus a report cannot control bbflow.

#### File list in a narrow pane

A view of Changes or Files that is narrower than 560 pixels shows the file list and the
file view one at a time. This applies next to the session and in the
[mobile layout](#mobile-layout).

#### Server rules

The server finds the workspace and reads the files with these rules:

- The server resolves the workspace and the baseline commit from the session ID. It
  never accepts a workspace path from the client. A session in a subfolder of a
  repository sees only its own folder, with paths relative to it.
- The server reads current files through `os.Root`. It refuses `..`, absolute paths, and
  symlinks that leave the workspace. Special files are not opened.
- A symlink shows its target text on both sides, as in Git, and is not followed. A
  folder list has a symlink as one entry. The server does not list a path that is a
  symlink or that goes through a symlink.

The server runs Git with these rules:

- Git runs with `GIT_OPTIONAL_LOCKS=0`, so it does not take `index.lock` from a live
  agent. It also runs with literal pathspecs, `core.fsmonitor=false`, `--no-ext-diff`,
  `--no-textconv`, and a 10-second timeout.
- The server sets `GIT_NO_LAZY_FETCH=1` when Git resolves revisions or checks object
  types. In a partial clone, Git can still fetch missing blobs to show changes.
- A client disconnect cancels the Git work. The scan of untracked files stops at the
  file limit. Clean filters from the repository configuration, such as Git LFS, still
  run when Git compares work files.
- Git messages use the C locale. Only the "not a git repository" message of Git marks a
  folder outside Git. Other failures, such as a `safe.directory` refusal, show their
  error.
- The ignore marks come from `git check-ignore` in each listed folder, so a submodule
  and a nested repository use their own ignore rules. The command does not support
  literal pathspecs, so the server sends each name with a `./` prefix through standard
  input. When the command fails, the tree has no ignore marks and shows the error.

Git finds the changed lines on the server, and the browser then finds the changed text
inside each block. The server finds the changed lines with these rules:

- When both sides of a file are text, the server runs
  `git diff -U0 --inter-hunk-context=0` with the commits and paths of the line counts.
  Thus the file attributes apply, such as an `eol` setting. The server reads only the
  hunk headers while Git writes its output, so the size of the patch has no limit.
- The changed lines must fit the two sides of the reply. The blocks must follow each
  other, and the lines between them must be equal. Only the CR of a CRLF line end does
  not count.
- When the changed lines do not fit, the server writes copies of the two sides to a
  temporary folder and compares them with `git diff --no-index`. This happens when a
  file changes between the reads. It also happens when Git compares other sides, for
  example after `git rm --cached` or a change of the file type. The file attributes do
  not apply to the copies, so their changed lines can differ from the line counts.
- Both comparisons use the Git configuration of the workspace, such as
  `diff.algorithm`. When a comparison fails, the file shows the error.

#### Limits

| Item | Limit | Above the limit |
| --- | --- | --- |
| Text side of a file | 1 MiB | A note shows instead of its content. |
| Image side of a file | 5 MiB | A note shows instead of its content. |
| Changed list | 5,000 files | The list shows a note. The line total is a minimum. |
| Filter list of **Files** | 20,000 paths | The list shows a note. |
| Entries in one reply of folder lists | 20,000 | The folder shows a note and an arbitrary part of its entries. |
| Folders in one request | 200 | A refresh closes the open folders above this number. |
| Reads for the line counts of untracked files, for each list | 32 MiB | Later untracked files show no count. The line total is a minimum. |
| Commits in the commit list | 30 | The menu says that older commits are not listed. |
| Blocks of changed lines in one file | 10,000 | The server joins the blocks with the shortest gaps, and the first ones of equal gaps, until 10,000 blocks remain. A joined block includes the unchanged lines between its parts. |
| Block for marks of changed text | 4,000 characters on each side | The whole block is marked as changed text. |
| Time for marks of changed text, for each file | 0.5 seconds | Each later block is marked as changed text as a whole. |

- A side with a NUL byte in its first 8000 bytes, or with invalid UTF-8, is binary. A
  binary side with the signature of a PNG, JPEG, GIF, or WebP file is an image. Text
  stays text, so an SVG file has the limit of a text side. Other image formats, such as
  AVIF, HEIC, TIFF, BMP, and ICO, show as binary files.
- The clients use binary Protobuf for images. The size limit also lets two image
  sides fit in one 16 MiB message when ProtoJSON encodes the bytes as base64.
- An untracked file above 1 MiB has no line count, so the line total is a minimum. Such
  a file counts as binary instead when its first 512 bytes are binary data with one of
  these image signatures.
- The line total is also a minimum for an untracked path that is not a regular file. The
  same applies to a path that is deleted from the index and also untracked.
- In a Git LFS repository, a committed side has the pointer text. The diff then shows
  that text in place of the old image.
- Git detects a rename only between tracked files with similar content. An untracked new
  file and its deleted original show as two changes.
- The unified layout shows all lines of a removed block at once. A deleted file of
  1 MiB can make the page wait for some seconds.
- The filter of **Files** does not find ignored files.

**Show in Finder** and **Open in browser** have these limits:

- They need the browser and the server on the same computer. Only macOS has these two
  openers now. On other systems, a click shows an error.
- **Open in browser** uses the default browser, which can differ from the browser of the
  bbflow tab. Browsers can block module scripts and `fetch()` in a `file:` page.
- bbflow does not confine the browser to the session workspace. A `file:` page can load
  any local file that the browser can read, for example as a style sheet or an image. By
  default, a script in a `file:` page cannot read another local file.
- The server checks the path, and then the browser reads the path again. A process that
  changes the path between these steps can make the browser show another file, also a
  file outside the workspace.

### Side terminal

The side terminal is a shell for ad hoc commands in the session workspace. It is the
**Shell** view of the [workspace pane](#workspace-pane). Drafts have no side terminal. An
ended session has one while its workspace exists. See
[PROTOCOL.md](PROTOCOL.md#side-terminals) for its operations.

- The server does not record the side terminal. SQLite has no events, run, or screen of
  it. Search history, the handoff folder, and `bbflow query` cannot read it.
- The side terminal does not change the session status, the view count, or the session
  order.
- Each session has at most one live side terminal, and all views of the session share
  it. The message editor sends only to the session terminal.
- Only a click of the user starts a shell, with `$SHELL -i` in the session workspace. A
  click joins the live side terminal when the session has one. A reconnection and a
  return to the session join the shell, but they never start one.
- Each shell has an ID. A view rejoins and stops only the shell that it showed. It does
  not join or stop a newer shell that another view started after that shell ended.
- A hidden view leaves the shell running and the browser tab connected. The hidden
  terminal keeps its PTY size.
  **Stop shell** ends the shell and its foreground job for every view.
- Stop session ends only the session terminal. Archive and a server stop end the side
  terminal. A managed worktree cannot be removed while a side terminal uses it.

#### Limits

- The side terminal keeps its screen only in server memory.
- Its output is lost when it ends, and no history can read it.

## Terminal runtime

Each session terminal is a shell in its own PTY and process group. The server records
the input and output of a session terminal before it delivers or shows them. A closed
view never stops the work. A session terminal ends when its shell exits, on an explicit
stop, or when the server stops. The [side terminal](#side-terminal) is not recorded.

### Launch and recording

- Before it launches a shell, the server records the resolved command, the arguments,
  the workspace, and the terminal size. Commands keep their normal authentication,
  terminal interface, and permissions. The one exception is the folder trust of
  Antigravity in a managed worktree. See
  [Tool types and models](#tool-types-and-models).
- Input bytes are committed before PTY delivery. Output bytes and their derived text are
  committed before the server emulator gets them. An input record describes an
  attempted delivery, not an accepted input.
- The recording keeps terminal replies, control bytes, escape sequences, and redraws.

### Signals and exit

- A resize updates the PTY and appends a resize event. Ctrl+C bytes reach the child
  terminal. The SIGINT control signals the foreground process group.
- A normal exit drains the output, stops the launched process group and the foreground
  job of the shell, records the final state, and sends the exit status to the views. A
  signal exit gives 128 plus the signal number.
- An explicit stop and a server shutdown send SIGHUP, and SIGKILL after two seconds.
  Server shutdown gives the views five seconds before it closes stalled connections.
- A capture failure stops the process and reports an error. The server then reads the
  rest of the output without a record, because on macOS a process with unread output in
  its PTY does not end.
- A closed view leaves the work and the capture running. A server stop or restart
  cancels every run, also without views, and waits for the cleanup and the recording.
  Other background process groups and detached processes are outside this guarantee.

### Terminal scrollback

A terminal keeps about 1,000,000 history cells (rows × columns) in its normal buffer,
with at least 10,000 and at most 50,000 rows, because the emulator allocates every cell.
Each view keeps the same limit, and its 8 MiB budget of rendered rows can keep fewer
rows. A saved final screen keeps the newest rows within the limit of its width.

| Columns | History rows |
|---|---|
| 20 or fewer | 50,000 |
| 40 | 25,000 |
| 80 | 12,500 |
| 100 or more | 10,000 |

#### Resize

- After a resize or a reset, the server cuts the 50,000 rows of the emulator to the
  limit of the new width. Thus a resize to fewer columns reflows all rows before the
  server drops the oldest rows. Short lines do not join when a terminal gets wider, so a
  wider terminal can drop the oldest rows above its smaller limit.
- Before a resize to more columns, the server keeps at most 5,120,000 history cells.
  Thus a resize from a very narrow to a very wide terminal can drop wrapped rows that
  the new limit could keep.
- A resize keeps the bottom row of the normal screen in place, as native terminals do,
  also with rows below the cursor. More rows move history rows back to the top of the
  screen. Fewer rows move the top rows into the history, up to the cursor row. A screen
  that never scrolled first drops its empty rows at the end.
- A resize keeps the row of a saved cursor. The alternate screen saves the cursor of the
  normal screen.

#### Limits of a resize

- When a resize to fewer rows removes more rows than the screen has above the cursor,
  the other rows go from the end of the screen to neither the history nor the
  [row log](#row-log).
- After a change of the width, the application wraps its text again, but the history
  keeps the earlier wrap. Thus some text can show twice.
- Claude Code erases its screen after a resize and draws the rows that it expects
  there. When the screen has other rows, its text shows twice, or a part of it is lost.

## Session views

Several views can show one session at the same time. All views are equal: each view can
send input and signals, and no view is a controller. Each run owns its PTY, emulator,
controls, and recording independently of the views. A closed view never stops the
session.

### Terminal size

A session terminal keeps its initial size until a view requests a resize. Input,
reports, and signals do not resize it. Each PTY resize makes the application draw
its screen again. Claude Code also leaves a copy of its screen in the scrollback.

- The start request has the size of the terminal area. See
  [Size of a session view](#size-of-a-session-view).
- Joining a web view or changing its window, pane, message editor, or on-screen
  keyboard leaves the PTY size alone. **Fit to this view** sends one `resize`.
  It shows only while the PTY size differs from the size that fits.
- By default, [`session attach`](COMMANDS.md#attach-to-a-terminal) keeps the PTY size.
  With `--fit`, the CLI sends a `resize` when it joins and on each window size change.
  All views see the new size.
- A [side terminal](#side-terminal) takes the size of each view that joins it, and of
  each size change of its pane.

A report is a focus report or a mouse report that the application turned on. The server
writes it to the PTY like other input. A frame causes no input. See
[Reports of a view](#reports-of-a-view).

### Viewport of each view

Each web view shows the terminal at the PTY size. A smaller area scrolls in both directions:
a finger drag or a trackpad moves the shown part, and a vertical wheel moves it first
and then scrolls the history. A larger area shows blank space outside xterm.js, where a
click makes no mouse report. The shown part follows the cursor row, with the rules of
the [on-screen keyboard](#on-screen-keyboard). A web view asks for at least 20 columns
and 5 rows, so a narrow view does not make an agent hard-wrap its output.

#### Size of a session view

- A new terminal starts at 20 columns and 5 rows. Then one fit sets its size. A hidden
  terminal joins with the size of the [view switch](#view-switch).
- The request counts the rows that the view shows above the terminal after the start,
  such as the [message bar](#message-bar) and the
  [terminal selector](#terminal-selector).
- An open of a session terminal first makes the on-screen keyboard go away, and the
  first fit waits for the full page height, for at most 1 second. Thus a start, a new
  terminal, or a join does not get the lower size.
- A fit counts the [message editor](#layout-and-size) at its lowest height, and it
  compares whole pixels, so its result does not depend on the current terminal size.
- A fit of a live session terminal sends no `resize`. It only decides whether
  **Fit to this view** shows. That item first makes the keyboard go away, for at most
  1 second, then sends the size.
- The side terminal sends a size after it stayed the same for 500 milliseconds. Typed
  keys and a paste first send a size that waits.
- A view sends each size once on a connection. The size of the start request counts as
  sent.

#### Limits

- The fit reads the unrounded cell size from private renderer state of xterm.js 6.0.0,
  as the fit addon of xterm.js does. Another version can change that state.
- A full frame resizes the view in a parser handler, during the parse of the frame.
  xterm.js 6.0.0 allows this. In xterm.js master, a resize first parses the waiting
  writes, which includes the write in progress. Check the [frames](#frames) of a view
  again before an xterm.js upgrade.
- When the keyboard still shows after 1 second, the start gets the rows above the
  keyboard.
- A session that starts in a wide window keeps that width on a phone, until a user
  chooses **Fit to this view** there.
- The side terminal fits once from the default size of xterm.js, without a wait for the
  keyboard.

### Reports of a view

A paste can have the bytes of a report. Thus the page marks each report that it sends
with the `report` field of the input. It marks input only when xterm.js emits it during
the dispatch of a focus, blur, mouse, or wheel event, as one report of a mode that the
view has on.

The server accepts marked input as a report only when a frame of the view makes it a
report: the frame that the view acknowledged last, or else the frame that it did not
acknowledge yet. Focus reports need focus reporting, and mouse reports in the default
or an SGR encoding need mouse tracking. All other input is user input, which the server
writes and records without a change, whatever its `id`.

- The server does not write a mouse report outside the terminal size of the frame.
  While a button is down after a press on a cell, it writes a motion or a release
  outside the terminal with the nearest cell, so the application gets the end of the
  gesture. A motion without a button, or an acknowledged frame that makes xterm.js stop
  the reports, ends the gestures of the view.
- The server records a report with the bytes that the PTY gets. A report with an `id`
  gets its receipt, also when the server does not write it.

#### Limits

- The server writes each report of the SGR pixel encoding (mode 1016) without a change,
  because it does not know the cell size.
- The default mouse encoding has no byte for a row or a column after 223, so the server
  does not write such a report. A release in that encoding ends all gestures of the
  view.
- A full frame, which each PTY resize gives, and a frame with another mouse tracking
  mode end a gesture without a release for the application.

### Input and output order

The server orders the accepted controls of all views, so a resize reaches the PTY before
the later input of the same view. Input that two views send at the same time can
interleave. Receipts go to their own view. Committed output and size events update the
emulator in order. Terminal query replies are recorded as `terminal-response` before PTY
delivery. Each attachment has its own render baseline and at most one frame without an
acknowledgment, and there is no queue of raw output for a view.

### Emulator panic

An emulator panic does not stop the server. Live updates and the replay of a stored run
recover it for that terminal only. The server writes the session, the event, and the
stack to `server.log`, starts a blank emulator at the size of the event, and sends full
frames. The process and the archive do not change, but the views lose the rendered
screen and history from before the panic.

### Frames and reattachment

- After each acknowledgment, the server computes changes from the latest state, at most
  20 times per second. Final output is acknowledged before the exit. Input receipts use
  a separate bounded queue.
- A new attachment starts with a full frame at the PTY size. A join or a reconnect does
  not change the PTY size of a session terminal.
- The runtime records each resize that it accepts, and the emulator applies the record.
  Then each view gets one full frame of the new size. A resize to the current size
  changes nothing.
- A reattach at the same size uses the saved screen, without an application redraw. An
  ended view never starts a process or a native resume. Only `session-continue` starts a
  new terminal in an ended session.

### Session list order

Each project and Standalone list families by the [recency](#recency) of their
most recent member, newest first. Drafts use their creation time. Archived uses
the same order. [Pinned](#pinned-sessions) uses the saved positions.
Only the start of a terminal and input move a session. Output and the end
of a terminal do not. A family lists its top-level session first, then its sub-sessions
in creation order. Normal listing excludes archived sessions. Archived listing has only
archived sessions, with the parents of archived sub-sessions as context.

Times compare in whole milliseconds. For equal times, the higher sequence of the recency
event comes first, a session without a recency event comes after one with an event, and
then the newer creation comes first. Thus offset pages do not overlap while the list
does not change. See [Session list](PROTOCOL.md#session-list) for the summaries.

#### Recency

- A recency event is the `start` event of a terminal, or an `input` event that is not
  [quiet](#quiet-events), such as typed input, a message, or the startup command of a
  draft. Output, other events, drafts, views, resizes, renames, and the
  [side terminal](#side-terminal) do not change the recency.
- The recency of a terminal is the time and the sequence of its latest recency event,
  in `runs.recency` and `runs.recency_seq`. The writer saves them in the transaction of
  the event, and [compaction](#compaction) keeps them.
- The recency of a session is the latest recency of its terminals. A terminal without a
  known recency gives its start time. A session without terminals gives its creation
  time.
- The upgrade from format 30 reads the recency of each terminal without blocks from its
  events. The server reads the other terminals from their blocks in the background
  after the start. Until then, such a terminal gives its start time.

#### Quiet events

The server sets the derived `events.quiet` flag only on a focus or mouse report of a
view, and on output that is not [application output](#activity-detection). Such output
changes nothing on the screen, leaves the screen as it was after a burst, or comes in
the 300 milliseconds after a view action. The server records output before it compares
the screen, so a `bbflow query` read can see `quiet` 0 for up to 2 seconds.

A flag that fails to save at the end of a burst saves with the next output or burst. A
failed save during new output stops the terminal, as a failed record does. A flag that
is not saved when the terminal ends stays 0. Events from before format 21 are not quiet.

#### Limits

- The end of the reply of an agent does not move its session. The
  [status](#session-status) shows whether the terminal is `running`, `waiting` or `idle`.
- A turn that an agent starts without input, such as after a background task, does not
  move its session.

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
| The emulator | The view starts again blank. See [Emulator panic](#emulator-panic). |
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

## History and storage

All durable bbflow data is in one SQLite database, `history.sqlite`, in the instance
directory, with private permissions. SQLite also keeps committed data in its
write-ahead log (WAL) file, so the main file alone is not a consistent copy while writes
are active. Events are append-only and have stable sequence numbers. The original
terminal bytes and the original lines of a [chat turn](#turn-recording) are
authoritative, and the readable text is derived from them.

### Archive contents

The archive stores projects, sessions, runs, settings, preparations, worktree metadata,
events with stable global sequence numbers, the [row log](#row-log), and the blocks of
[compacted terminals](#compacted-terminals). `make release` sets the default instance
directory with `main.instanceDirName=.bbflow`. See
[Instance directory](COMMANDS.md#instance-directory).

- Each new run sets `BBFLOW_SESSION` and the canonical `BBFLOW_DIR`, over inherited
  values. `BBFLOW_SESSION` is a value for SQL, not a filter. An agent can run
  [`bbflow skill search`](COMMANDS.md#agent-guide) for the archive guide.
- The `text` of an output event is derived from that event alone, without terminal
  escapes and with split UTF-8 sequences handled. It is not a screen emulator, so
  redraws can repeat text and cursor movement can omit spaces. The [row log](#row-log)
  has the screen rows without redraws.
- An SQL predicate such as `LIKE` matches each event chunk alone, so a phrase across
  chunks can be missed. There is no semantic message search.
- A read of a fork does not add its inherited history. SQL reads it from the source,
  with `fork_source` and `fork_cutoff` of the [fork](#session-forks).

### Row log

The row log holds the text rows that left the screen of each terminal, in the
`search_rows` table. [History search](#history-search) reads it. The log is derived:
a replay of the output events gives the same rows. A chat turn has no screen. Its log
has the lines of its text. See [Chat turns](#chat-turns).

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

#### Live terminals and replay

- A live terminal adds its rows after the server records each event, in one
  transaction for the event. A failed write of the log does not stop the terminal: its
  log gets no more rows, search skips it, and the end of the terminal builds the log
  from the events.
- `runs.row_log` is the format of the complete log of a run, now 2, and 0 for a live
  terminal or an incomplete log. Format 2 has the [resize](#resize) rules that keep the
  bottom row.
- After its start, the server builds the log of each ended terminal without a complete
  log of the current format, from the oldest, while it serves. Search does not read an
  incomplete log. A server stop ends the work, and the next start continues.
- The replay applies the recorded start, resize, and output events to a new emulator, in
  pages of 64 events, and it releases the database between pages. It skips an event with
  an unsupported size. One transaction
  replaces the rows of a run and sets `runs.row_log`.

#### Limits of the row log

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

### Compacted terminals

After a terminal ends, the server moves its recording events into compressed blocks.
The archive keeps every original byte, sequence number, time, and quiet flag, and every
reader reads the blocks and the rows of a run together.

#### Blocks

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

#### Compaction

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

#### File size

- The server uses incremental auto-vacuum. After a compaction, it frees the pages in
  steps of 2,048 pages, so live terminals record between the steps.
- At its start, after the compaction, the server rewrites an archive without
  incremental auto-vacuum once with `VACUUM`, before it serves, because the rewrite
  needs a time without live terminals. It needs free disk space of about the file size.
  A failure leaves the file as it was. A start whose compaction stopped after one minute
  rewrites nothing, and a later start does.
- Then the server truncates the WAL. A stop signal during this work interrupts it, and
  the server exits without serving. Each complete block stays.

#### Reading compacted terminals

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

#### Limits of compacted terminals

- `SELECT ... FROM events` misses the recording events of a compacted terminal, and the
  `sqlite3` shell cannot expand the blocks.
- A search of many terminals with `terminal_events` and `text` reads each terminal from
  its start, and it can reach the time limit of a query.
- A live terminal keeps one row for each event until it ends.
- The first start after the upgrade to format 26 takes up to about one minute and the
  `VACUUM`. A larger archive finishes in the background.

### Database upgrades

The server upgrades the database by itself at start, in one transaction. A failed
upgrade changes nothing and stops the start. The current format is 46, and formats 3
through 46 are supported. See [Database migrations](DEVELOPMENT.md#database-migrations)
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

#### Formats

An empty database runs the format 3 baseline and migrations 4 through 46. A new database
also sets `use_worktree` to 1, so new installations select **Use worktree**. In the
table, a format is the format before its migration. Unless the table says otherwise, an
upgrade keeps existing records, IDs, order, and revisions, and each launch submits the
same command as before. The files of `internal/history/migrations/` have the exact
changes.

| Format | Migration | Change |
| --- | --- | --- |
| 3 (v0.0.1) | 4 | Projects, and a nullable project of each session. Existing sessions stay standalone. |
| 4 | 5 | Settings, preparations, and managed worktrees. The defaults are Shell, no worktree, base `HEAD`, and no tools. |
| 5 | 6 | `sessions.archived`. Existing sessions are not archived. |
| 6 | 7 | Indexes on run event sequences, nonempty output sequences, and start events. |
| 7 | 8 | `appearance: "system"`. |
| 8 | 9 | Removes `continueCommand` from saved tools. |
| 9 | 10 | `sessions.auto_title` and `titleTool: "none"`. Existing titles stay user titles with an empty derived title, so these sessions never get automatic titles. |
| 10 | 11 | The `server` table with the last port, `0` for none. |
| 11 | 12 | `updateCheck: true`, also after an upgrade. |
| 12 | 13 | `sessions.parent_id`. Existing sessions stay top-level sessions. |
| 13 | 14 | `port: 0`, the automatic port. |
| 14 | 15 | `titleCommand: ""` for the custom title tool. |
| 15 | 16 | Empty `remoteHost` and `remoteLogin`, so remote access starts off. |
| 16 | 17 | Tool types, built-in tools, and title models. The first saved tool of a type with the command of its built-in tool, with the CLI name or a [CLI path](#tool-program) as its first word, becomes that built-in tool. The other saved tools become `custom` tools, and each type without such a tool gets a new built-in tool that is off. Sets `checkTools`. |
| 17 | 18 | `remoteOn`, the switch of [remote access](#remote-access-settings). It starts on only when `remoteHost` and `remoteLogin` are both saved. |
| 18 | 19 | `sessions.pinned_at`, allowed only on a top-level session that is not archived. |
| 19 | 20 | `prompts: []`. |
| 20 | 21 | `events.quiet`. Existing events are not quiet. The column has no `CHECK` constraint, so its addition does not read the events. |
| 21 | 22 | `permission: ""` on each tool and preparation. |
| 22 | 23 | `promptGroups: []`, and `group: ""` on each prompt. |
| 23 | 24 | `codeMode: false` on each tool and preparation. |
| 24 | 25 | The `terminal_rows` table, and `runs.row_log` 0, so the server builds each [row log](#row-log). Removes the index on nonempty output sequences. |
| 25 | 26 | The `terminal_blocks` table, and `runs.blocks` 0. The next start compacts the ended runs and rewrites the file. |
| 26 | 27 | Removes the built-in Code Puppy tool, its title tool, and its preparation type. The other built-in tools get their standard names, with a suffix when a custom tool has the name. |
| 27 | 28 | Removes `codeMode`, so such a tool starts Claude Code without the Code Mode variable. Adds `firstMessage`: `argument` for built-in tools, `manual` for custom tools. |
| 28 | 29 | `sessions.fork_source` and `sessions.fork_cutoff`. Existing sessions are not forks. |
| 29 | 30 | Tool `origin` in place of `builtin`, and `plugins: []`. |
| 30 | 31 | `runs.recency` and `runs.recency_seq`. See [Recency](#recency). |
| 31 | 32 | Tool profiles in place of the default model, effort, and permission mode of each tool. These defaults are lost. Preparations keep their choices. |
| 32 | 33 | No data change. A saved manifest can then have `title.prompt`, so a bbflow that supports only format 32 rejects the database. |
| 33 | 34 | Removes the custom tools and the custom title tool. A custom default tool becomes Shell, or the first tool that is on, and Shell turns on when no tool is on. A `draft` preparation of a custom tool becomes a Shell draft. Preparations that record a start keep their values. |
| 34 | 35 | The tool of the built-in Pi plugin, off, after the last built-in tool. `checkTools` stays. |
| 35 | 36 | No data change. A preparation and the settings can then have `chat`, and a saved manifest can have `session.chat`, so a bbflow that supports only format 35 rejects the database. See [Chat sessions](#chat-sessions). |
| 36 | 37 | No data change. A saved manifest can then have `apiVersion` 2, with `terminal.startup`, the `env` of a mode, and `chat.protocol`. A chat turn can then record `stdin`, `stdout`, and `stderr` events. Thus a bbflow that supports only format 36 rejects the database. A saved manifest of version 1 stays as it is until the next save of the settings. See [Turn recording](#turn-recording). |
| 37 | 38 | Moves the session mode to `sessions.mode`. Splits event headers and payloads. Keeps `events` and `terminal_rows` as read-only views. Adds chat launch facts and derived results. Converts settings to columns and ordered tables. Keeps each external manifest as JSON. |
| 38 | 39 | Adds the VAPID key pair and browser subscriptions for [chat notifications](#chat-notifications). Existing data stays unchanged. |
| 39 | 40 | Makes project names unique. The first project in creation order keeps its name. Later duplicates get the first free suffix starting at ` (2)`. The upgrade shortens a name if needed to fit the suffix within 200 characters. |
| 40 | 41 | Converts installed version 1 manifests to version 2 and allows version 3 fields. The upgrade preserves command bindings, tool IDs and settings. |
| 41 | 42 | Saves each project position in the previous name order, which ignores case for ASCII letters. |
| 42 | 43 | Adds `diff_bases` for the choice of diff base in each session. |
| 43 | 44 | Adds an empty `artifacts` table for [HTML artifacts](#html-artifacts). |
| 44 | 45 | Adds `sessions.pin_position` in the existing order of pins, newest first. |
| 45 | 46 | Moves `data` to the end of `session_event_data` so SQLite can write large attachments incrementally. |

Format 33 can also hold `session.inputs` in a saved manifest and `inputs` in a
preparation, for [launch inputs](PLUGIN.md#launch-inputs), without a new format. bbflow
0.0.35 opens such a database and drops these fields when it saves the settings or a
draft. bbflow 0.0.34 and earlier reject format 33.

### Read-only SQL

`bbflow query` runs one read-only SQL statement on its own `mode=ro` connection, with
`query_only` on and `trusted_schema` off. SQLite enforces the read-only rule, and bbflow
has no SQL parser.

- The SQLite authorizer permits only reads, selects, recursion, and functions, without
  file and extension functions. It denies PRAGMAs, transactions, schema changes, ATTACH,
  and all other operations. The only function of bbflow is
  [`terminal_events`](#reading-compacted-terminals).
- The authorizer denies reads of the two [push credential tables](../cmd/bbflow/skill-search.md#push-credentials).
- The server rejects a second statement. The result must be read-only and have columns.
- A five-second cancellation applies to the preparation and the row steps. See
  [COMMANDS.md](COMMANDS.md#query-sqlite) for the result and the size limits.

### Storage report

The `storage-report` operation returns the storage use of the archive, and
`bbflow storage` prints it. See [COMMANDS.md](COMMANDS.md#storage-report) for the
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
  [row log](#row-log) and [HTML artifacts](#html-artifacts). The report spreads
  artifact bytes across all event rows. A large artifact can raise the estimates
  for other sessions.

### Data handling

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

## Limitations

Each feature section has its own Limits sub-section. This section has only the limits
that apply to bbflow as a whole.

- Native session mapping and resume outside [chat sessions](#chat-sessions), a fork
  from an earlier point of a session, imports, native agent attachments, and Windows
  support are absent.
- A recording of bytes does not preserve hidden agent state, and it does not guarantee
  complete semantic messages.
- A host crash or a server SIGKILL can lose uncommitted bytes and prevent cleanup.
- Daemons of a provider keep their own lifecycle.
- bbflow stops the launched group and the foreground job of a shell. It does not track
  other background groups.
- A session has at most one live session terminal, and at most one live side terminal.
- Linux runtime behavior and large archives are unverified.

## Validation

Fixtures are automated tests. Run the fixtures and lint tools with
[`make local-checks`](DEVELOPMENT.md#checks).
Fixtures use stand-in programs in place of agent CLIs, so a group also names each manual
check that a later change must repeat, such as a check with an installed agent CLI.

### Checks of builds and the core workflow

Go integration tests run real servers in temporary instances, with synthetic shells and
WebSocket views. They check raw input, arguments, resize, Ctrl+C, exit status, closed
views, background capture, reconnects, stops with foreground job cleanup, shared
workspaces, SQL scope, interrupted runs without input replay, and draft watches. Panic
fixtures check that a panic in the runtime, the server, the row log, the release check,
or a start fails only its own run or operation. The processes of a failed run end, and
the server keeps running. Server and web fixtures check Connect calls,
cancellation, size limits, error replies, lost connections, and server stops. `TestDemo` runs
the demo on real servers, and `TestServerEnv` checks the environment of the demo server.

### Checks of release and update

Release fixtures use a fake curl, a synthetic release, and the test binary as two
versions. They check the offer at a server start, an install and a restart with
`update-start`, failed downloads and checks, and a server stop during a hanging check.
In-process server fixtures with a fake release source check one check at a time, the
offer and the check state in the status watch, and results during an update. They also
check that a development build rejects a check and an update. Web fixtures check the
**Updates** card, the update dialog, the mark on **Settings**, and failed or lost
requests.

### Checks of the server and the menu bar

Server tests cover start, stop, restart, instance isolation, stale or tampered metadata,
protocol checks, idle peers, and a shutdown with stalled views. Menu fixtures cover
repeated starts, restarts, server crashes, a shutdown with an active session, and the
protection of a replacement instance. Go tests check the embedded assets, the browser
origin rules, the opener of the home page, and the instance selection.
[Logo](DEVELOPMENT.md#logo) fixtures check the SVG source, its copies, and the home
screen icon.

Without a proxy, the checks of [remote access](#remote-access) send the requests of
Tailscale Serve to the loopback port of a real temporary server. They check the Host,
login, and Origin rules, the rejection of a loopback Host with proxy headers, the switch
with its two values, and the close of remote status watches. Store and web fixtures
check the saves of the switch and the values, also from two views.

After a change of the native menu code, start the standalone executable on macOS, and
check **Open UI** and **Quit bbflow**.

After a change of remote access, put a demo instance behind a real Tailscale Serve
proxy, as [REMOTE.md](REMOTE.md) describes. Check the page and the WebSocket upgrade,
status 403 while access is off and for a foreign Origin or a loopback Host, and that the
proxy replaces a login header of the client.

### Checks of the sidebar and archive

Archive fixtures cover paging, a restore after project removal, and preserved draft
revisions and attachment bytes. They also check that a live run or an unfinished
launch claim blocks an archive. A test of a real temporary
server restores an archived draft after a restart, and replays the output of an archived
shell session. A restore starts no process. Web fixtures check the default sidebar
width, and overlapping opens of sessions and drafts, which show the latest open.
[Dialog tests](../web/src/session-dialogs.test.ts) check edits after an error,
the list of sub-sessions on an archive retry, and the controls during a stop.

### Checks of Home

Web fixtures check the two groups of Home and their order, a live session outside the
list, the unsent draft, the latest sent message, and the text without a project.
Fixtures with simulated replies check when each row reads its data, and that a hidden
Home reads nothing. Fixtures with a small fake page check the rows of a removed project,
the buttons during an action, and a row that keeps its place across a list change.

To check scrolling in iPhone Safari, open Home with 12 live sessions in a demo
instance. Scroll to the bottom. From another view, send `/work` to four idle Demo
agent terminals. Check that Home keeps its scroll position as the rows move to
**Active chats and recent output** and return to **No recent output**. Repeat with
`overflow-anchor: none` on `#home`.

### Checks of session families

Family fixtures check the order and the paging of families, a family
archive and restore, an archive that a live member or a changed list of sub-sessions
blocks, and the rules of a sub-session draft. Server fixtures with a Git repository
check the base and the workspace of a sub-session from its parent, also after a branch
switch and on a detached commit. Other server fixtures check that a family stop ends
only its listed live members. Web fixtures check the families of the list, the status of
sub-sessions, the stop items of the row menus, and when a stop asks first.

### Checks of pinned sessions

Draft fixtures check project order across pages and the return of an unpinned family.
Pin fixtures check the order of the **Pinned** group, the families that leave their
project groups, paging, and Archived, which ignores pins. They also
check the sessions that can have a pin, the limit of pins, and the removal of a pin at
an archive. A test of a real temporary server pins a draft with a sub-session,
reorders the pins, checks their order after restart, and removes a pin with an archive.
Fixtures check that an upgrade keeps the pin order and that invalid lists change no positions.
Web fixtures check the **Pinned** group, and `TestDemo` checks the pins of the demo.

### Checks of projects and launches

Project fixtures check a new instance without projects, project order, unique names and
canonical folders, removal while a session runs, and persistence after a restart. They check
edits to the project name and folder. The server rejects a missing folder or a folder
that another project uses. After a folder edit, an existing draft keeps its workspace
and a new project draft uses the new folder.

Draft fixtures check concurrent drafts, tool snapshots, the Shell choice, saved
attachments, and a fresh draft after a launch. Web fixtures check the project menu
and verify that **Edit project** keeps both inputs after a save error.

CLI tests cover project lookup by name, edits to names and folders, pinned and
archived sessions, family archive and restore, and starting and stopping sessions.
They check draft revisions, forks, continuation, shared terminal input, and detaching.
A chat fixture checks attachments and follow-up messages. Upgrade tests check
duplicate names, reserved suffixes, and the name length limit.

### Checks of settings, preparation, and worktrees

Launch fixtures check saved defaults, stale saves, command snapshots after a tool
removal, interrupted launch claims, Git detection, clean worktrees, and the rejected
removal of an active or dirty worktree. Worktree fixtures check the Antigravity trust
option. Synthetic `sh`, `bash`, and `zsh` runs check one startup input, a usable shell
after it, and a reconnect without a replay.

Store, server, CLI, and web fixtures check the built-in tools and their upgrades, the
tool check at a start, tools that are off, Shell, CLI paths, models and efforts,
permission modes, [profiles](#profiles), and the appearance. Model fixtures parse
synthetic output of each model list command. A fixture of the [message at the
start](#message-at-the-start) starts a draft through `/bin/sh`, and a stand-in program
gets the message unchanged as one argument. Other fixtures check a stale draft revision
and a save from another view during a start. Web fixtures run the Settings view with
replies at chosen times, and they check edits against newer settings from another view.

On an iPhone, set **Appearance** to **System**. Switch the device from light to dark
and back while a chat stays open. Check that the status bar and Safari toolbar
change with the page without a reload. Repeat in the sidebar, **Next turn**, and
**Settings**. Check the status bar again when you open bbflow from the Home Screen.

Plugin fixtures check manifest decoding, the list of each error of a manifest, the
bindings of each mode, the quoting of commands for each shell, the built-in commands,
and the parsers and runners of each format. They compare frozen version 2 manifests
with the current built-in manifests after conversion. A store test opens a format 36
database with a saved version 1 manifest. Server fixtures check the plugin
operations, saved settings that an update makes invalid and their reset, the length
limits of commands, launch inputs, and the built-in model lists and usage checks with
fake CLIs. CLI fixtures check `bbflow tool`, `bbflow settings`, and `bbflow plugin`.
Web fixtures check the settings for session tools and the read-only details of title-only plugins.

Plugin fixtures also check the rules of startup steps and of environment variables.
Runtime tests run startup steps against a fake CLI in a real PTY: each value at its
prompt, a stop without a confirmation, a stop at input of a view, and no line for the
shell. Server tests through a real shell check the message of a startup step: the
recorded send, a changed draft, and a message that needs bracketed paste. A test of a
real temporary server checks the steps of a start and of a new terminal, and the
`startup` messages of each view. Runtime tests check the reads of a CLI in raw mode for
a send and for typed input, and the real temporary server checks the recorded input of
each send.

After a change of the Antigravity trust option, start Antigravity in a managed worktree,
and check that it asks no trust question and keeps its settings file unchanged.

After a change of the startup steps, start a CLI with steps from bbflow, and check that
each value goes to its prompt and that a refused value stops the steps.

After a change of the options of a model, an effort, or a permission mode, compare them
with the help of the installed CLI, and check each Codex mode in `/status`.

After a change of the first-message argument of a tool, start its CLI from a draft with
a message, and check that the agent gets it. Only Codex and Pi have had this check.

### Checks of usage limits

Usage fixtures check each format with synthetic output. They cover the windows, plan,
reset times, manual resets, and errors. Server fixtures with scripts in place of the CLIs check
the cache, one check for requests that wait together, failed and canceled checks, and
the rejection of a tool that is off or has no check. A script that acts like
`codex app-server` checks that standard input stays open until the answer. Web fixtures
check the Usage dialog and its update after a plugin change.

After a change of a built-in model list or usage command, run
`bbflow plugin validate --test-commands` on a copy of the manifest with a namespaced ID,
against the installed CLI and a signed-in account.

### Checks of the session status and toolbar

Status fixtures use fixed times and real PTYs. They check each status from a draft to an
ended terminal, the idle delay, the echo window, and the status in the list, on the
stream, and in the status watch. Screen and mark fixtures check which output changes
what a view shows. A notice that comes and goes, a cursor move, a focus report, and the
echo of typed input stay quiet and keep the list order. A fixture uses the frames of the
update notice of Claude Code. Web fixtures check the status text, the end reason, the
toolbar actions of each state, and the reconnect of the watch.

Fixtures check the active screen without scrollback, prompt and editor rows for
each built-in tool, overlapping ACP requests, and wait IDs in the status watch.
Web fixtures check both waiting labels, the Home group and the stop dialog.

After a change of the status rules, use the installed CLIs in synthetic folders.
Check a command approval in Claude Code, Codex and Antigravity. Try
`AskUserQuestion` in Claude Code, `ask_question` in Antigravity and a confirmation
from a Pi extension. Fit an Antigravity command approval to 40 columns and
check that it keeps its wait ID.
Check that a recognized prompt shows `waiting` and an answer clears it.
An ordinary question in a reply can still show `idle` after output stops.
In Codex, Claude Code and Antigravity chats, check both **Allow once** and **Deny**.

### Checks of session titles

Title fixtures check the user and derived titles. Synthetic title
commands check standard input, path masking, the temporary folder, the marker rule,
escape sequences, failures, cancel, and a missing CLI. Send fixtures check that only the
receipt of the first send with text runs the command. Store, server, and web fixtures
check that a tool and its model save only after a test, and that no late test or reply
undoes a newer change. A CLI test runs `bbflow title-tool` with synthetic CLIs.

After a change of a title command, run it with the installed CLI on synthetic messages,
also on one that names a local canary file. Check that each message gives a title, and
that no title has the content of the file.

### Checks of the message editor

Web fixtures check the space that the terminal keeps for the editor, the send shortcut,
the insert of a prompt, the [editor during an action](#editor-during-an-action), and a
send with a slow or failed first save. Go fixtures check the rules of the [saved
prompts](#saved-prompts) and their groups. Web fixtures check the [Add to message
menu](#add-to-message-menu) with its groups, keys, and disabled items, and the Prompts
card with moves, removals, and revision conflicts.

In a draft with 12 lines of text, upload one file on desktop and on a phone with
the keyboard open. Repeat with a file already attached. Check that the whole
upload row fits without scrolling.
Tap **×** and check that the draft keeps all 12 lines. In chat and terminal
sessions, scroll down a list of attachments and upload another file. Check
that the progress bar and cancel button appear in full at the top.

### Checks of sent messages in the terminal

Web fixtures check the search of sent messages in the terminal rows: the prompt
characters of Claude Code and Codex, wrapped text, short and shortened messages,
attached file paths, and an earlier copy after a redraw. Fixtures with a real xterm.js
terminal and with a fake page check the steps between messages, a jump to another
terminal after its first frame, overlapping clicks, failed reads, and the page limits.
Other web fixtures check the **Messages** view and the report of each send to the list.

After a change of this search, send messages to the installed Claude Code and Codex, and
check that the bar finds the row of each message, also after a resize makes the agent
draw its output again. Only Claude Code has had this check.

### Checks of continuation and earlier terminals

Continuation fixtures check the replay of each run, and the handoff folder with its
terminals, tools, exact messages, read-only files, and rebuilds without leftover staging
folders. Request fixtures check the command and the tool of a new terminal, and rejected
requests, which write no handoff folder. A test of a real temporary server continues a
stopped worktree session with the same tool, and with Shell after a restart. It checks
the startup command, the handoff files, and that bbflow types no handoff input by
itself. A server test through a real shell starts a new terminal with a message in its
startup command, and checks a stale revision, the cleared draft, the recorded choices,
and when the server offers the [handoff block](#handoff-block). Server fixtures check
that the block saves only for the latest draft revision, not after a removal, and not
when it does not fit. Web fixtures check the tool button and its summary. They also
check adding, removing, sending, and starting with the block, including with a draft
from another view.
Earlier-terminal and web fixtures check the terminal list, the view of an earlier run
while a later run is live, and the rejection of a run of another session.

After a change of the handoff folder, continue a session in the installed Claude Code
and Codex, send the handoff prompt, and check that each agent reads the handoff files.
Also check `bbflow query` in the default Codex sandbox. In Codex 0.160.0, that sandbox
blocked it. The [v0.0.5 release notes](releases/0.0.5.md#validation) record an earlier
run.

### Checks of chat notifications

Server fixtures use a simulated push service. They check encrypted requests, the test
action, cancellation, subscription removal and error logs without subscription URLs.
Storage fixtures check repeated opens, local port changes, remote access changes and
access from SQL. Web fixtures check the switch, visibility, the iPhone setup hint and
notification clicks. A simulated clock checks the input alert delay, repeated
prompts and cancellation after a view, an answer or a stop. Web fixtures check
focus, dialogs, mobile overlays, terminal readiness, scroll position and the
position of a permission card.

After a change of input alerts, subscribe in a browser. Leave a real ACP
permission and a terminal prompt unseen. Check for one alert each after
10 seconds. Repeat with a focused view, an answer and a stop before the delay
ends. Check that no alert arrives for those waits. Open a waiting terminal
and check that the first frame arrives before `input-viewed`. On a narrow
screen, check that closing the sidebar or editor reveals the prompt and sends
the receipt.

### Checks of chat sessions

Server fixtures parse synthetic output of each chat format, with tool calls, denials,
errors, a turn without a result, an error of the CLI that names its `exec` command, and
a line with an invalid session ID. The fixtures of these formats are PTY recordings of
bbflow 0.0.39, with an echo of the command that bash or zsh wraps. They check the times
of tool steps, the duration that Claude Code reports, and the start of a Pi call. They
check the Markdown transcript of a turn, the command of each built-in plugin with its
resume and handoff options, a quoted handoff folder, the ACP choices of a turn, the
rejection of an unsafe ID, of a tool without chat, and of a turn without a message, and
the mode of new drafts. Runtime tests run print mode and ACP turns with shell
stand-ins. They check the `stdout`, `stderr`, and `stdin` events, a line longer than
one event, the null standard input, the start event, a stop that ends a child process,
a launch that `Before` stops, an ACP agent that stays after its turn, and an ACP error
before the prompt. Claude Code tests cover one-time decisions, overlapping requests,
cancellation, stale answers and request limits. They also check that an early exit
preserves a nonzero exit status and that a zero exit status cannot hide a failed write.

Codex fixtures check overlapping automatic reviews, retries and recovery, and the
time of the last update after a permission answer. A live chat test reads the
notices from the recorded lines and checks that they clear on completion.
Web fixtures check the notices, the 30-second delay, timer updates on empty
refreshes, and the hidden timer during a permission request.

A server test runs four turns with stand-in CLIs of Claude Code and Codex. It checks the
resume with the same tool, the handoff folder and its transcripts after another tool,
`resume` of `session-handoff`, the message of each turn, the turns that `chat-turns`
returns, and the offer of the handoff block after a written message and after a
removal. Another test runs `chat-start` and `chat-send`. It checks the status during a
turn, the rejection of the terminal requests, a second send during a turn, a stop, and
the row log of a turn for search. Another test runs a turn whose CLI cannot start, in
sh, bash, and zsh. It checks that the turn ends with the error of the shell and the exit
status, and that the server offers the handoff block. A page fixture checks that a chat
larger than the limit of a Connect message comes in pages that each fit, and that a
large turn keeps its latest steps and its first denials. A server test checks that a
terminal and a chat turn of one plugin build the commands of their own modes, also in
the command preview.

Manifest fixtures check the rules of `chat`, also with the `acp` protocol. A fixture
parses an ACP turn with the message shapes of Antigravity 1.5.28: a replay before the
prompt, thought and text chunks, a denied tool call, a diff, a failed prompt, another
stop reason, and a CLI that cannot resume. Tests of the ACP client run a fake agent
over pipes. They check the choices, the session modes, the additional directory,
`session/resume` and `session/load`, one-time approvals and denials, stale decisions,
native attachment blocks, live commands and settings, and rejection of file reads. They also
check an unavailable choice, a login error, another protocol version and an agent
that ends early. A server test runs a Claude Code turn and two ACP turns with a
stand-in agent. It checks the handoff folder, the model, and the resume. Another
server test runs two turns of an external ACP plugin whose terminal types its launch
input with a startup step, and whose chat passes it as an option. Web fixtures check
the tool cards, the **Not confirmed** badge of a message in a chat, the time of a tool
call, progress messages, groups of calls, the rule at a change of tool, turn details,
**Show in chat**, and the join of the pages of a chat after a refresh and after a
repeated read. The [chat view tests](../web/src/chat.test.ts) check the read-only
tool display during a turn and the editable choices between turns. They also check
scroll position, open groups and outputs, and **Change permissions** after a refresh.
They check the **Message navigation** buttons and shortcuts, loading older turns
on a step back, and returning to the question after the view follows a growing reply.
They check that rounding a jump to a physical pixel does not repeat a message.
They check that the buttons stay visible in a wide pane and collapse when the pane
switches to the tab.
They check the compact token count and the exact usage in **Details**.
A fixture of the draft checks that the command preview of a chat draft
asks for the command of a chat turn. Composer fixtures check **Queue** and **Edit queued message**,
the send shortcut, the lock during a save, updates from other views, and a rejected save.
The [queue tests](../internal/server/chat_queue_test.go) check a resumed turn, files,
stale requests, stops, shutdown, and turns without a successful result or a resume ID.

After a change of the chat options, of a chat format, or of the turn process, run a
chat with each installed CLI. Send a second turn with the same tool, and check that it
resumes the native session. Then send a turn with another tool, and check the handoff
and the denials.

### Checks of session forks

Store fixtures check the rules of a fork draft and its fixed cutoff. Server fixtures
fork sessions with ended and live terminals, then add output, messages, receipts, exits,
titles, and terminals to the source. They check that the handoff folder of a fork, and
of a fork of a fork, ends at each cutoff, also after a second write. They also check
starts in the source workspace and in a new worktree, and failed starts that keep the
draft. Web fixtures check the draft form of a fork and the sessions that offer **Fork
session**. No agent CLI has read the handoff folder of a fork.

### Checks of history search

Search fixtures check the scope, archived sessions, earlier terminals, literal wildcard
characters, Unicode folding, **Match case**, wrapped rows, one result for each line,
long lines across pages, and the context of a result. They also check the read limits,
the deadline, cancellation, and query plans that use the indexes. Live-screen fixtures
check a search that reads the [row log](#row-log) and then the screen, with no missed or
repeated row. A test of a real temporary server searches two shell terminals, one of
them live, also after an archive and a restart. Web fixtures check the pages of results,
plain text for markup, the scope, stale replies, and **Show in terminal**.
CLI fixtures check project scope and pagination against a temporary server. Web
fixtures check prompt blocks in drafts, chat follow-ups and terminals. They cover
scope changes, reloads, queued messages and handoff prompts.

After a change that can slow a search or its upgrade, measure the upgrade and a search
of all sessions with a compiled server, on a copy of a large real archive.

### Checks of the Changes pane

Fixtures of the [Changes pane](#changes-pane) use temporary Git repositories. They check
the diff of each file kind, unusual names, large and binary files, symlinks, paths that
leave the workspace, folders outside Git, and missing workspaces. They check each scope,
the merge base, shallow clones, rebases, and the line totals. They also check fixed
commits, branch selection, and the fallback when a selected branch disappears. Line change fixtures check
changed lines and words, CRLF text, and a reply that joins blocks to stay under the
message limit. Other fixtures check the Files tree, the image sides and their limits,
the SVG root rule, and the Markdown preview of local images, raw HTML, and script
links. Web tests check keyboard focus when a folder opens, zoom on both sides of an
image diff, and an image that fails to load. Fixtures of the file menu and **Open in browser**
replace the opener. They check accepted files, paths that leave the workspace,
and late replies.

After a change of the image view, open an SVG file with a script, an `onload` attribute,
and an external image in a browser, and check that nothing runs or loads.

### Checks of the side terminal and the workspace pane

Side terminal fixtures use a live server and `/bin/sh`. They check the workspace and the
environment of the shell, one shell for two views, a shell that continues after its
views close and after **Stop session**, the size of a joined view, and rejected
requests. They also check that the ID of an ended shell reaches no later shell, that
SQLite records no events of the side terminal, and that the session gets no status from
it. Web fixtures check that a lost side terminal rejoins its shell and starts no other.
They also check the view switch, the Search view of the pane, and the focus of the
sidebar drawer. Without a browser, they check the touch scroll, the end of a touch, the
shown part of a lower view, the keyboard height, and the [terminal
keys](#terminal-keys).

After a change of the touch scroll, the keyboard rules, or the terminal keys, check them
in Safari on an iPhone simulator with real touches and the on-screen keyboard.

### Checks of terminal views

Frame fixtures and Go tests check views of other sizes than the PTY, input and receipts
from each view, slow views, the order of the final frame, and the saved screen of an
ended terminal. They check that only a resize changes the PTY size, and that each view
then gets one full frame. Web fixtures check when a view sends a size: once for each
size, after a short wait, before typed input, at once for **Fit to this view**, and at
the first fit after the on-screen keyboard closes.

Fixtures with the xterm.js engine check that a view shows the earlier frame until it
parses a full frame, the fit to the cells that xterm.js draws, and the rows of an ended
terminal. Cross-engine fixtures compare the frames and the input modes of the Go
emulator with xterm.js. Go and web fixtures check the mark, the position, and the path
of focus and mouse reports. Terminal tests check a resize of a screen with history and a
status row, the row limits, the scrollback budget, and frames at the message limit.
Order fixtures check that only a start and typed input that is not quiet move a session
in the list. Web fixtures check reconnects, uncertain starts, input guards, disconnects
without an input retry, frame acknowledgments, paste boundaries, and draft watches.

After a change of the resize rules of the emulator, replay recorded Claude Code runs
with height changes, and compare the row logs and final screens with the earlier code.

### Checks of storage and upgrades

Upgrade fixtures open the frozen schema of each earlier format, from format 3, and check
that the upgrade and a reopen keep the data. They compare original bytes, archive flags,
metadata, event sequences, settings, and revisions. Migration fixtures check the data
changes of each migration, and the rollback of the whole upgrade after a failure. Other
fixtures check repeated and concurrent opens, the rejection of unknown formats, the
upgrade before queries, and recovery after an interruption.

Block and compaction fixtures check that a block gives back each field of each event,
that damaged blocks are errors, and that each reader gives the same result before and
after compaction. Row log fixtures check that the log and the screen hold each line once
across scrolls, erases, resizes, and dropped scrollback, and that the log of a live
terminal equals the replay of its events. Store fixtures check concurrent appends,
shared transactions, a panic in a write, read-only queries with their limits, the
latest-save rule of drafts, and attachment limits.

After a change of compaction or of the block format, start a development build on a copy
of a large real archive, and compare each recording event and its derived text with the
original copy.
