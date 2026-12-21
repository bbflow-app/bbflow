# Sidebar, Home, and the session list

## Sidebar

Preact renders the [session list](../../web/src/session-list.tsx) and its row menus.
An open menu keeps its row while the status watch updates the available actions.
Preact also renders the [project and session forms](../../web/src/session-dialogs.tsx)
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
**Done** saves the order in [one transaction](../PROTOCOL.md#projects).
**Cancel** and Escape discard the changes.

The user can resize and hide the sidebar. A reload resets both. On macOS, Command-B hides or shows the sidebar, and Ctrl+B stays
available to terminal programs.

The sidebar keeps the resize area clear of the session scrollbar.
When the scrollbar takes no layout space, rows can extend past the right edge of the footer.
An overlay scrollbar can cover part of a row.

The sidebar footer keeps **Archived**, **Usage**, and **Settings** in
one row below the scrolling list. Each button has an icon above its label. The visible
buttons share the width equally, even when **Usage** is hidden. See the
[Usage dialog](usage.md#usage-dialog) and the [dot on Settings](install-update.md#dot-on-settings).

### Refresh and selection

- Each project and **Standalone** show the first 5
  [session families](#session-families). **Show more** lists the visible and total family counts
  and adds up to 5 more families to that group. It disappears when all
  families are visible, including any extra family shown for the selection.
  **Pinned** shows every pinned family.
- A [`session-list`](../PROTOCOL.md#session-list) reply holds at most 100 families, plus
  the family of the selected session. Thus one request reads 5 families of 20 groups.
  The later families of a group come in windows of at most 100 families. The family of
  the selected session stays in its group, even when it is older than the shown ones.
- The list refreshes every 5 seconds while it is visible. It also refreshes when the
  status watch reports the start or the end of a terminal, or a title change. Each
  refresh reads the most recent sessions again. A change of [recency](#recency) can thus
  move a session into or out of the shown part of a group.
- A session has the URL `/sessions/<id>`, and Settings has `/settings`. A reload
  reopens the page of the URL. Without a selected session, [Home](#home) opens at `/`.

### Open of a session

An open shows a session in the view. It is an [action](message-editor.md#editor-during-an-action), so the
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

### Stop from the sidebar

The row menu has **Stop session** while a terminal or chat turn is live.
The row menu of a top-level session has **Stop family** while a sub-session can stop.
**Stop family** stops each live terminal and chat turn in the family, including the
top-level session. bbflow keeps the history. Commands in the **Shell** view keep
running. See [Session stop](../PROTOCOL.md#session-stop).

- Each item first reads the session or the family from the server. A family stop
  includes only the members that are live at that time.
- A dialog asks first when a session to stop is `running` or `waiting`, or when a member of the
  family creates its worktree. That member does not stop. When each session to stop is
  idle, the stop runs at once. The dialog uses the same status labels as the sidebar.
- The dialog opens with focus on the close button. The button stays disabled while
  the stop request runs.
- An idle session can still work or wait for an answer. A stop from the sidebar ends it
  without a dialog. See [Session status](status.md#session-status).

## Home

Preact renders the group headings and row contents in
[Home](../../web/src/home.tsx). Home keeps the same button and restores keyboard focus
when a row moves between groups. It keeps the previous list height during the move
so that Safari keeps the scroll position.

Home is the page at `/`. It lists live sessions across all projects. When no projects
exist, Home offers **＋ Project**.

- The groups follow the [session status](status.md#session-status) from the status watch. A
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

### Limits of Home

- Home has no actions for a row. It does not show drafts, ended sessions, or usage
  limits.
- A message or a draft from another view shows on Home at the next status change of its
  session, or when Home opens again.
- A live session outside the sidebar list shows no **Last used** time. Without the status watch,
  Home lists only the live sessions of the sidebar list.
- When a read of row data fails, the row keeps its earlier data without an error.

## Session families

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

### New sub-session

**New sub-session** creates a sub-session draft in the project of the parent. On a
sub-session, it adds a draft to the same parent. A session without a saved project
cannot get a sub-session. See [New sessions](../PROTOCOL.md#new-sessions). In a Git
project, the Settings worktree default selects **New worktree**. Otherwise the draft
selects **Parent workspace**.

- **Parent workspace** starts the sub-session in the current workspace of the parent,
  so both sessions change the same files. It needs a parent whose first terminal
  started. The sub-session gets no worktree record.
- **New worktree** creates a managed worktree from the project folder. The default base
  is the current branch of the managed worktree of the parent, or its commit when that
  checkout is detached. Without a parent worktree, the default is the default Git base.
  bbflow does not copy uncommitted changes of the parent.

## Pinned sessions

A pin keeps a top-level session and its sub-sessions in **Pinned**, above the project
groups. A pinned family appears only there. A new pin comes first and keeps the
other pins in their saved order. Each view reads that order on its next list refresh.

With two or more pins, the **Pinned** menu offers **Reorder pinned sessions**.
It lists one row per family and uses the same controls as [Reorder projects](#sidebar).
**Done** saves the positions together. If the set of pins has changed, the save fails
and keeps the current list intact.

- Recency does not change the order of **Pinned**. An unpin returns the family to
  its [usual position](#session-list-order) in its project or **Standalone**.
- Archived ignores pins. See [Session pins](../PROTOCOL.md#session-pins).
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

## Archive

**Archive** hides a draft or an ended session from the normal list. **Archived** shows
archived sessions by project. **Restore** returns a session to
its project, or to Standalone after the removal of that project, and launches nothing.
Archive keeps all recorded data. There is no permanent delete action.

### Archive action

- **Archive** is in the More actions menu and in the row menu of each draft and ended
  session. The ⋯ button of a row opens its row menu, so one click never archives a
  session.
- While a row menu is open, a list refresh keeps the buttons of the list.
- Archive of the selected session first saves its launch choices and its message
  editor. Then Home opens.

### Archive rules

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
[Session archive](../PROTOCOL.md#session-archive).

Other views keep their selection and see archive changes at their next list refresh.
Read-only SQL includes archived data unless a query filters it.

## Session list order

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
does not change. See [Session list](../PROTOCOL.md#session-list) for the summaries.

### Recency

- A recency event is the `start` event of a terminal, or an `input` event that is not
  [quiet](#quiet-events), such as typed input, a message, or the startup command of a
  draft. Output, other events, drafts, views, resizes, renames, and the
  [side terminal](workspace.md#side-terminal) do not change the recency.
- The recency of a terminal is the time and the sequence of its latest recency event,
  in `runs.recency` and `runs.recency_seq`. The writer saves them in the transaction of
  the event, and [compaction](storage.md#compaction) keeps them.
- The recency of a session is the latest recency of its terminals. A terminal without a
  known recency gives its start time. A session without terminals gives its creation
  time.
- The upgrade from format 30 reads the recency of each terminal without blocks from its
  events. The server reads the other terminals from their blocks in the background
  after the start. Until then, such a terminal gives its start time.

### Quiet events

The server sets the derived `events.quiet` flag only on a focus or mouse report of a
view, and on output that is not [application output](status.md#activity-detection). Such output
changes nothing on the screen, leaves the screen as it was after a burst, or comes in
the 300 milliseconds after a view action. The server records output before it compares
the screen, so a `bbflow query` read can see `quiet` 0 for up to 2 seconds.

A flag that fails to save at the end of a burst saves with the next output or burst. A
failed save during new output stops the terminal, as a failed record does. A flag that
is not saved when the terminal ends stays 0. Events from before format 21 are not quiet.

### Limits

- The end of the reply of an agent does not move its session. The
  [status](status.md#session-status) shows whether the terminal is `running`, `waiting` or `idle`.
- A turn that an agent starts without input, such as after a background task, does not
  move its session.
