# Session status

Each session shows one status. The server derives it. SQLite keeps the run status and
the preparation state without change, so `bbflow query` results do not change. See
[Session status](../PROTOCOL.md#session-status) in PROTOCOL.md for the messages.

| Status | Meaning |
| --- | --- |
| `draft` | The session did not start. |
| `running` | A chat turn is in progress or a live terminal had application output in the last 10 seconds. Worktree creation and process start also show as `running`. |
| `waiting` | The server detects a [request for input](#waiting-for-input). This takes priority over `running` and `idle`. |
| `idle` | The live terminal had no application output in the last 10 seconds. |
| `ended` | No terminal is live. The latest run `exited`, `stopped`, `failed`, or was `interrupted`. |

## Activity detection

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
  that does not count as a [quiet event](sidebar.md#quiet-events).

`idle` means only that there was no recent application output. The application can be
complete, can wait for an answer or a permission, or can work without a change on the
screen. A spinner, a clock, or other output that changes the screen shows as `running`,
even without progress. The same row written again and again adds history rows, so it
shows as `running` too. bbflow infers no completion, readiness, or message boundaries
from silence, and it never sends input because of a status.

## Waiting for input

The server checks live requests every 200 milliseconds, even without a connected view.
It clears `waiting` when the request disappears or the run ends. See
[Chat notifications](settings.md#chat-notifications) for alerts.

- In a chat, any pending [permission request](chat.md#approvals-in-a-chat) counts.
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

## Status in the sidebar

The sidebar connects each parent's status icon to the icons of its sub-sessions.
It draws no lines between families.
A pulsing dot means running, a ring means idle, and a gray dot means ended.
An amber diamond marks a failed or interrupted run. A violet pencil in a square
marks a draft in the sidebar in either mode.
The sidebar and Home label a start **Starting** and a live chat **Chat turn in progress**.
An amber exclamation mark replaces the dot while the session waits. The label
is **Needs approval** for a chat and **Needs input** for a terminal.

Each page keeps one
[`status-watch`](../PROTOCOL.md#status-watch) stream open. On it, the server pushes the
statuses of all live sessions, at most 200 milliseconds after a change. Thus the
sidebar shows brief activity also for a session without a view. The `session-list`
refresh every five seconds supplies the other session data, and the statuses while the
watch reconnects. When a terminal starts or ends, the page reads the list at once.

## Session toolbar

The session toolbar shows the status and the active worktree branch. In a terminal
session, it also names the tool of the visible terminal. A [chat](chat.md#chat-view) omits
the tool name from the toolbar.

A live terminal view gets each status change on its terminal stream. An ended
session also shows the exit code of a normal exit, or the stored run status. The `exit`
message carries the recorded run status and the run ID, so each view shows the same
reason. A view uses an `exit` message only while its run is the latest run.

A hint below the terminal shows only when the view cannot send input and the status does
not tell why: after the process ended with an error, in a view of an earlier terminal,
or after a lost connection. A lost connection also shows the reason and **Reconnect**.

## More actions menu

**More actions** (⋯) lists only the actions that apply to the session, such as the
actions of [pinned sessions](sidebar.md#pinned-sessions), [session families](sidebar.md#session-families),
and [session forks](forks.md#session-forks). **Copy session ID** and **Copy workspace path**
copy the ID or the workspace path of a started session to the clipboard. The row menu
of the session in the sidebar has them too.

**Stop session** stops the terminal of the session for every view. It is the last item
of the menu, not a toolbar button, so a missed click on a toolbar icon cannot stop a
session. When the server stopped no terminal, the status does not change.

## Limits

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
