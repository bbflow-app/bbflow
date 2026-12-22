# Projects and launches

A project is a saved folder with a name. Each session starts from a project, in an
interactive shell of the server. See [terminal.md](terminal.md) for the rules of the terminal view.

## Projects

`project-add` saves an existing canonical directory and a name, by default the folder
basename. The folder does not need to be a Git repository. Each project has a unique
name and canonical path. One project folder can contain another. Project IDs are
independent of names and paths. See [Projects](../PROTOCOL.md#projects).

An edit saves the changed name and folder together. A new folder follows the same
rules as a folder at creation. A name change alone works even if the folder is missing.
The project keeps its ID. New project drafts use the new folder. Existing sessions and
drafts keep their workspace paths, and running processes continue. An edit does not
move files or change [managed worktrees](launch.md#managed-worktrees).

SQLite holds the authoritative project metadata. The files stay outside the database.

## Project menu

**Edit** changes the name or folder. **Copy folder path** copies the project path.
**Text search** opens [Search history](search.md#history-search) with the scope of the project.
[Smart search](search.md#smart-search) opens a chat draft for the project.
**Remove project** asks first. Pinned, Standalone, and Archived have no project menu.

A removal keeps the current view. It sets the `project_id` of the sessions of the
project to NULL, so they show under Standalone, and a pinned family stays in Pinned.
Removal preserves recorded workspace paths, runs, recordings, drafts, and files.

## Drafts and launch options

Preact renders the [draft mode and workspace controls](../../web/src/preparation.tsx).
Drafts and the tool options dialog share a [tool panel](../../web/src/tool-cards.tsx).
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
An external tool shows its [manifest icon](../PLUGIN.md#manifest-reference) if present.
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
See [Message at the start](launch.md#message-at-the-start). Launch settings and message drafts
save separately. **Start chat** keeps the draft and its message in place while the
button shows **Starting…**. The [chat session](chat.md#chat-sessions) replaces the draft
when the server confirms the start.

## Shell and startup command

The server starts its `$SHELL` with `-i` for each session terminal, or `/bin/sh` when
`$SHELL` is unset. `$SHELL` must be an absolute path or a name on the PATH of the
server, and a relative path with a folder fails. The terminal gets the environment of
the server start, with `TERM=xterm-256color`. Requests cannot override the shell or the
environment. The shell reads its normal startup files. After an agent exits, the shell
stays.

A selected tool supplies an optional startup command, which bbflow submits through the
shell. For a plugin tool, the launch adds the options of the chosen model, effort,
[permission mode](tools.md#permission-modes), and [launch inputs](../PLUGIN.md#launch-inputs). See
[Startup command](../PLUGIN.md#startup-command). In a managed worktree, an Antigravity
launch also adds an option that trusts the workspace. See
[Tool types and models](tools.md#tool-types-and-models).

A start can also add the [first message](launch.md#message-at-the-start) of the user. A plugin
with [startup steps](../PLUGIN.md#startup-steps) types values of the start at prompts of
its CLI: launch inputs, the model, and the first message. bbflow adds no prompts of its
own. A [chat turn](chat.md#turn-process) also adds the chat options of its plugin.

A workspace path is absolute, `~`, or `~/path`. The server expands `~` with its `HOME`
from startup. It does not support other relative paths, `~user`, or environment
variables. The directory must exist. History stores its canonical absolute path, and
several sessions can share it.
