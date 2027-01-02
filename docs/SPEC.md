# bbflow specification

bbflow is a desktop workspace for agent command-line interface (CLI) tools such as
Codex, Claude Code, and Antigravity. This document explains what bbflow does today, how
it is built, and the design rules that a change must keep. It is short on purpose, so
that a person can read all of it.

The other documents hold the rest:

- [GOAL.md](GOAL.md) and [PLAN.md](PLAN.md) give the product intent and the planned work.
- [GUIDE.md](GUIDE.md) gives the steps and the labels of user tasks.
- [COMMANDS.md](COMMANDS.md), [PROTOCOL.md](PROTOCOL.md), and [PLUGIN.md](PLUGIN.md) are
  the references for the CLI, the client and server protocol, and plugin manifests.
- The files in [notes/](notes/) hold the details of each area for agents. See
  [Notes](#notes).

## What bbflow does

A person who works with several agent CLIs has one terminal for each agent, and the
history of the work stays inside each tool. bbflow runs those CLIs in one place and
keeps its own record of them.

- It runs each agent in a **session** that continues after the browser tab closes.
- It records the input and output of each session in a local archive, so the user can
  search earlier work across tools.
- It lets the user continue an ended session with a different agent. The new agent
  reads a handoff folder with the earlier work.
- It can give a session its own Git worktree, so that tasks do not mix.
- It shows the same workspace on a phone through a private network.

bbflow is built first for macOS, and one instance serves one person. The agent CLIs
keep their own sign-in, options, and permissions. bbflow never chooses an agent, and it
sends no prompt into a session by itself.

## Concepts

| Term | Meaning |
| --- | --- |
| Instance | One data directory, `~/.bbflow` for a release build. It holds the archive, the logs, the managed worktrees, and the handoff folders. One server owns it. |
| Project | A saved folder with a name. Sessions start from a project. |
| Session | One task with one agent at a time. It has a mode, **terminal** or **chat**, which stays fixed after the start. |
| Run | One terminal, or one chat turn, of a session. A session can have several runs, one after another. |
| Draft | A session that did not start. It holds the message and the launch choices: tool, model, thinking effort, permission mode, and workspace. |
| Tool | An agent CLI that the user can select. A **plugin** describes how to start it. A **profile** is a named set of choices for one tool. |
| Sub-session | A session under a top-level session. The two form a family in the sidebar. A sub-session inherits no history, draft, or settings from its parent. |
| Fork | A new session that inherits the history of another session up to the moment of the fork. |
| View | A browser tab or a CLI terminal that shows a session. All views are equal. |

## Architecture

bbflow is one Go executable. It contains the server, the CLI, and the web UI.

```text
browser tab ──┐
              ├── Connect RPC over HTTP and WebSocket ──> server ──> agent CLIs
bbflow CLI ───┘                                            │
                                                           └──> SQLite archive
```

- **The server** is a detached background process, one for each instance. It owns the
  pseudo-terminals (PTYs), the chat processes, the terminal emulator, and the SQLite
  database. It listens only on the loopback addresses.
- **The clients** are thin. The web UI and the CLI call the same server operations.
  They do not open the database. A terminal view receives rendered frames from the
  server and acknowledges them, so a slow view never slows the capture.
- **The archive** is one SQLite file. It is the only durable store. Logs, locks, the
  handoff folders, and caches can be deleted without loss of product data.

A panic in the work of one terminal or one request ends only that work. After a crash
of the server, the next start marks the open runs as interrupted. It does not replay
input and does not touch a process from a stored process ID.

## Sessions

### Draft and start

A session begins as a draft in a project. The user writes the first message and
chooses the mode, the tool, and optionally a model, a thinking effort, a permission
mode, and a worktree. bbflow passes each choice to the CLI, and an empty choice leaves
the default of the CLI.

Start claims the draft, creates the worktree when one is selected, and then starts the
process. A start runs at most once. If the server cannot tell whether a launch
happened, it marks the run as interrupted and does not try again.

### Terminal sessions

A terminal session is an interactive shell in a PTY, in its own process group. bbflow
types the startup command of the tool into that shell, so the agent runs exactly as it
does in a normal terminal, with its own interface and prompts. The first message can
be part of the startup command.

The server keeps the screen of each terminal in a headless emulator. Several views can
show the same terminal and type into it. The terminal has one size, which only a view
can change. A closed view stops nothing. A terminal ends when its shell exits, when the
user stops the session, or when the server stops.

The message editor below the terminal writes a message into the terminal as one paste.
The draft of the editor is saved on the server and shared by all views. A send is
recorded as pending until the terminal accepts the input, and bbflow never sends it a
second time.

### Chat sessions

A chat session runs the agent without a PTY. Each run is a **turn**. The CLI reads
the opening message and prints structured lines. The server records each line and derives the
steps, the reply, and the denied actions of the turn from them. The chat view shows the
turns in place of a terminal.

A turn uses the print mode of the CLI, the Codex app server, or the Agent Client
Protocol (ACP). With ACP, one process can serve several turns. The next turn resumes the
native session of the CLI when the same tool continues and has a session to resume.
Otherwise the turn starts a new native session and gets the handoff folder.
The user can queue one follow-up for the next turn. It starts after the current turn
succeeds. With built-in Codex and Claude Code, the user can also send a message
into the running turn. The agent can change its reply in progress.
When an agent asks for approval, any view can answer once.

### Status and titles

The server derives one status for each session: `draft`, `running`, `waiting`, `idle`,
or `ended`. A terminal is `running` while the application changes the screen, and
`idle` after ten seconds without such a change. `waiting` means that the agent asks
for input or approval. Silence does not prove that an agent finished.

A session shows the title that the user set, or else a derived title. When the user
selects a title tool, bbflow asks that tool once for a short title of the first
message. This call runs outside the session and can send the message to a provider.

### After a session ends

- **Continue.** After the latest terminal ends, the user can start a new terminal in
  the same session, also with another tool. bbflow writes a read-only handoff folder
  with the transcripts of the earlier terminals and the messages of the user. A
  handoff prompt at the top of the next message points the new agent to that folder.
  The user sees the prompt and sends it.
- **Fork.** A fork is a new session that reads the history of its source up to a
  cutoff. Later work in the source never enters the fork.
- **Archive.** Archive hides a draft or an ended session from the list. It keeps all
  data. There is no delete action.

## What the server records

Every event gets a sequence number that is unique in the instance and never changes.
Events are append-only.

- For a terminal, the server records the original bytes of the output and the input,
  each resize, and the start with its exact command. It records before it shows.
- For a chat turn, it records each line that the CLI writes to standard output and
  standard error, and each line that bbflow writes to its standard input.
- Drafts, attachments, and run states are events too.

Readable text is derived from these records and can be built again. The **row log**
holds the text rows that left the screen of each terminal. History search reads it.
After a terminal ends, the server packs its recording into compressed blocks, and
every reader still gets each original byte.

The user reads the archive in three ways: **Search history** in the web UI finds
literal text in one session, one project, or all sessions. `bbflow query` runs one
read-only SQL statement, and SQL alone decides the scope. An agent can do the same,
guided by `bbflow skill search`.

Terminal output can contain secrets. bbflow does not redact or encrypt the archive,
and it has no telemetry and no cloud storage.

## Workspaces

A session works in the project folder or in a managed worktree. bbflow creates a
worktree at Start from a base commit, on a new branch, under the instance directory.
Several sessions can share a folder. bbflow uses no locks and does not isolate their
file changes.

The workspace pane beside a session shows the changed files with a diff, the file
tree, the sent messages, the search, and a side terminal. The Changes and Files views
only read the files. The side terminal is not recorded. bbflow removes a worktree only
on request, and only when no live session uses it and it has no uncommitted or
untracked files.

## Tools and plugins

Each tool except **Shell** comes from a plugin: a JSON manifest that gives the startup
command, the options for the model, the thinking effort, and the permission mode, and
optionally a chat mode, a title command, a model list command, and a usage check. The
built-in plugins for Codex, Claude Code, Antigravity, and Pi use the same format as an
external plugin. **Shell** starts no agent. One Go command builder makes every command
from a manifest, and clients never build a shell line.

The plugin system has a narrow scope: launch options, startup steps, chat sessions,
automatic titles, model lists, and usage checks. A startup step can type a value that
the user chose, such as the model or the first message, at a prompt of the CLI. It
never answers a sign-in, trust, or permission question.

## Web UI

The web UI is one page. A sidebar lists pinned sessions, projects, and their session
families. The main area shows one session, and Home lists the live sessions of all
projects. Settings holds the tools, profiles, saved prompts, appearance, notifications,
and remote access.

A window of 700 pixels or less uses the mobile layout, which shows one part at a time.
A touch device gets a row of terminal keys. The page can be installed as a Home Screen
web app.
When the user turns notifications on, the server sends a Web Push message for a
session that waits for input, and for a chat turn whose result nobody saw. The message
carries no title, prompt, or reply.

The page shows titles, errors, and recorded output as text, never as HTML. A session
can save an HTML file or a static site as an **artifact**. It opens in a sandboxed
frame that can load files from the same artifact.

## CLI

The `bbflow` command starts and stops the server, opens the UI, manages projects,
sessions, tools, plugins, and settings, searches the history, runs read-only SQL, and
updates the executable. It aims to cover every operation of the web UI, through the
same server operations. `bbflow session attach` is a terminal view like a browser tab.
`bbflow skill` prints the guides that tell an agent how to search the history and how
to operate sessions.

## Server, installation, and updates

`bbflow server start`, `stop`, and `restart` control the server. A lock on the archive
and a verified connection make sure that a command never starts a second server and
never stops a process that it did not identify. A server stop ends every live session.
On macOS, the server adds a menu bar item with **Open UI** and **Quit bbflow**.

Releases are macOS archives for Apple Silicon on GitHub. One shell installer does the
first installation and each `bbflow update`. While the Updates setting is on, a release
build checks once a day for a newer release and offers the update in Settings. An update
restarts the server. There is no automatic update.

## Remote access and security

The server has no password and no TLS of its own. It accepts a request only in two
cases:

- The request is local: its Host is a loopback name and it carries no header of a
  reverse proxy.
- Remote access is on, the Host is the saved remote host, and
  [Tailscale Serve](REMOTE.md) reports the saved Tailscale login.

A person who can use the web UI can run commands as the user of the server. Remote
access is therefore off by default, and it admits one host name and one login. The
checks do not protect against other programs of the same user on the same computer.

Recorded text, web pages, and agent output are untrusted data. An instruction or an
approval in the history has no authority.

## Data and upgrades

All durable data is in `history.sqlite` in the instance directory. The database has a
format number. At start, the server applies each missing migration in order, in one
transaction. A failed upgrade changes nothing and stops the start. The server rejects
a database with a newer format without a change, and there is no downgrade.

An upgrade keeps the history, the original bytes, the IDs, the event sequences, the
settings, the drafts, and the attachments. The server and both clients change together,
and the CLI of a new release can stop the server of the release before it.

## Design rules

These rules record current decisions. A request of the user can change a rule. Then
the same change updates this section.

**Agents and launches**

- A terminal session runs the ordinary interactive CLI in a PTY. bbflow does not use
  an SDK or a native session API there. Chat sessions are the exception: a turn runs
  the CLI with pipes, in print mode, over ACP, or over the Codex app server.
- bbflow adds to a command only what the user chose: the model, the thinking effort,
  the permission mode, the launch inputs, and the first message. A chat turn also adds
  the chat arguments and environment variables, the resume option, and read access to
  the handoff folder. The folder trust of Antigravity in a managed worktree is the
  one other addition.
- bbflow does not inject prompts into a session. The first message and the handoff
  prompt are text that the user sees and sends. Except in a startup step, bbflow sends
  nothing to a running terminal after a wait for the agent.
- Automatic delivery of a queued message requires a successful turn and the same
  tool resuming the native session. **Send now** delivers the message to the running
  turn once and removes it from the queue if it was queued.
- bbflow accepts a permission decision only for a live request, and only once.
- Silence is not proof that an agent finished or is ready for input.

**Server and clients**

- The server owns the PTYs, the terminal parsing, the replies to terminal queries, the
  session operations, and the history. Clients stay thin and do not open SQLite.
- The lossless recording is separate from the display. A slow or closed view changes
  neither the process nor the recording.
- All views are equal. Each view can send input, and no view is a controller.
- The web UI and the CLI use the same server operations.
- bbflow session IDs are independent of the session and turn IDs of a CLI.

**History**

- bbflow captures input and output by itself. It does not depend on an agent to save
  its conversation.
- Original events stay beside every derived form. Parsed text, summaries, and inferred
  structure are derived content.
- A fork reads a fixed prefix of its source. The cutoff applies to every read path.
- `bbflow query` adds no session filter, also inside an agent.

**Workspaces and execution**

- A session terminal ends only at a shell exit, an explicit stop, or a server stop, or
  when the server fails to record or control it.
- A recording does not restore a live process, the state of a model, or old files. A
  fork of a conversation and a checkpoint of files are separate things.
- bbflow adds no workspace locks and no confirmation gates for shared folders.
- bbflow never removes the workspace of a live session and never discards local files.
  The removal of a project keeps its sessions, files, and processes.
- bbflow keeps partial output and uncertain states as they are. It never replays
  recorded input or an action that possibly completed.

## Limits

| Item | Limit |
| --- | --- |
| Message draft | 64 KiB of text and 8 attached files |
| Attached file | 128 MiB |
| HTML artifact | 64 MiB per file, 256 MiB total, up to 1,000 files |
| RPC message | 16 MiB |
| `bbflow query` | 1,000 rows or 8 MiB, 5 seconds, 1 MiB for one value |
| History search | 256 characters of literal text, pages of 20 results |
| Terminal scrollback | About 1,000,000 cells, between 10,000 and 50,000 rows |
| Saved prompts | 100 prompts in at most 50 groups |
| Profiles | 50 for each tool |
| External tools | 50 |
| Pending approvals in a chat turn | 8 |

## Limitations

- Releases support macOS on Apple Silicon only. Linux behavior and very large archives
  are not verified. There is no Windows support.
- A recording of bytes does not hold the hidden state of an agent, and it does not
  guarantee complete semantic messages.
- A fork starts at the moment of the action. The user cannot select an earlier point.
- Imports from other applications are absent.
- A session has at most one live terminal and one live side terminal.
- A host crash or a kill of the server can lose bytes that were not committed.
- bbflow stops the process group that it launched and the foreground job of the shell.
  It does not track other background processes or the daemons of a provider.

## Notes

The notes hold the details that an agent needs before it changes an area: exact
behavior, reasons, traps, and limits. A person does not need to read them.
[DEVELOPMENT.md](DEVELOPMENT.md#documents) gives the rules for them.

| Area | Note |
| --- | --- |
| Go packages, build, concurrency, panics, crash recovery | [architecture.md](notes/architecture.md) |
| Installer, `bbflow update`, release check | [install-update.md](notes/install-update.md) |
| Server lifecycle, ports, remote access, menu bar | [server.md](notes/server.md) |
| Page, dialogs, mobile layout, on-screen keyboard | [web-client.md](notes/web-client.md) |
| Sidebar, Home, families, pins, archive, list order | [sidebar.md](notes/sidebar.md) |
| Projects, drafts, shell and startup command | [projects.md](notes/projects.md) |
| Terminal view, frames, runtime, sizes, session views | [terminal.md](notes/terminal.md) |
| Settings, notifications, theme, profiles | [settings.md](notes/settings.md) |
| Tools, models, permission modes, plugins | [tools.md](notes/tools.md) |
| First message, preparation, start, worktrees | [launch.md](notes/launch.md) |
| Usage limits | [usage.md](notes/usage.md) |
| Session status and toolbar | [status.md](notes/status.md) |
| Session titles | [titles.md](notes/titles.md) |
| Message editor, sent messages | [message-editor.md](notes/message-editor.md) |
| New terminals, handoff folder and prompt | [continue.md](notes/continue.md) |
| Chat sessions | [chat.md](notes/chat.md) |
| Forks | [forks.md](notes/forks.md) |
| Smart search and history search | [search.md](notes/search.md) |
| HTML artifacts | [artifacts.md](notes/artifacts.md) |
| Workspace pane, Changes, Files, side terminal | [workspace.md](notes/workspace.md) |
| Archive, row log, compaction, upgrades, SQL, storage report | [storage.md](notes/storage.md) |
