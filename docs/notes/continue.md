# Continue in a new terminal

A session can have several terminals, one after another, and each is a run with its own
PTY, emulator, saved screen, and recording. After the latest terminal of an unarchived
session ends, the [tool button](#bar-of-a-new-terminal) in the message editor becomes
available, and **Send** becomes **Start new terminal**. The start
writes a read-only handoff folder with the earlier terminals and messages, then starts
the tool in the same session and workspace. The [handoff block](#handoff-block) puts the
handoff prompt at the top of the message, and the user sends it. bbflow sends no prompt
by itself.

## Bar of a new terminal

The bar of a new terminal is the row of controls at the bottom of the message editor.
The tool button sits beside **＋**. It shows the permission mode on narrow screens
and more choices when space allows.

- While the terminal runs, the tool button shows the recorded choices and stays
  read-only. A view of an earlier terminal hides the tool button.
- After the latest terminal of an unarchived session ends (`exited`, `stopped`,
  `failed`, or `interrupted`), the tool button opens the tool options dialog.
  A [chat session](chat.md#next-turn) uses the same dialog. For a terminal, the dialog
  offers the tools and options of a terminal [draft](launch.md#preparation) except the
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
  [message at the start](launch.md#message-at-the-start) does. A tool without a first message,
  and Shell, keep the message in the editor, and the user sends it when the agent is
  ready.

## Request rules

`session-continue` carries the latest run ID that the view saw. The server holds the
launch lock. [PROTOCOL.md](../PROTOCOL.md#session-continue) lists the conditions in which
the server rejects the request. A rejected request writes no files and starts no
process.

- The server rejects the request when that run is no longer the latest run, for example
  because another view continued first. It also rejects it while a terminal of the
  session is live.
- A managed worktree must be `ready`, and the workspace must exist. bbflow does not
  create a replacement worktree.
- A `message` must follow the rules of a [message at the start](launch.md#message-at-the-start).

An accepted request writes the [handoff folder](#handoff-folder), then starts
`$SHELL -i` in the recorded workspace of the session. The session keeps its ID, title,
project, worktree, message draft, and history. The new run gets the same
`BBFLOW_SESSION`, and its start event records the model, the effort, and the permission
mode (`choices`) and the previous run (`continues`).

bbflow records and submits the startup command of the selected tool once. It adds the
options of the selected model, effort, and permission mode, and in a managed worktree
the trust option of Antigravity. See [Tool types and models](tools.md#tool-types-and-models).
Shell starts without a command.

## Handoff folder

The handoff folder is `<instance>/handoff/<session-id>/`. It is a derived cache with
private permissions and read-only files. For each new terminal, bbflow rebuilds the
whole folder from SQLite in a staging folder, then renames it. No terminal is live
during this change. The folder of a [fork](forks.md#handoff-folder-of-a-fork) also has the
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
  [chat turn](chat.md#next-turn) has a Markdown file in its place.

## Handoff prompt

The handoff prompt names the session ID and the README path. It explains that the
new agent starts without the earlier state. It treats the files as a record of earlier
work and asks the agent to check the current files and summarize where the work stopped.
Then the agent
continues with a request that follows the prompt, or waits for the next message.

**Handoff prompt** in the [＋ menu](message-editor.md#add-to-message-menu) adds the
[handoff block](#handoff-block). The item shows when the prompt is available: the
handoff folder has its README, the latest terminal ended, or the session is the draft
of a [fork](forks.md#handoff-prompt-of-a-fork). The next start writes the folder.

## Handoff block

The handoff block shows the handoff prompt at the top of the message. The user types the
next request below it, and one send or start sends both. bbflow sends nothing by itself.

- The block is the start of the saved draft text: the prompt, a blank line, and the text
  of the editor. Thus all views show it, and a send, a
  [message at the start](launch.md#message-at-the-start), and the sent messages have the whole
  text.
- A view shows the block when the draft text starts with the handoff prompt of the
  session. The editor holds only the text after the prompt, so the user cannot change
  the prompt. A view that has not read the prompt shows the whole text in the editor.
- A view adds the block by itself when the server offers it: after the latest terminal
  ended, until the draft changes, and in the draft of a fork without a saved draft.
  Thus a removed block does not come back. The rest of the draft and its files stay.
- The server saves the block only for the draft revision that the view shows, so an edit
  in another view after that revision wins. See
  [composer-handoff](../PROTOCOL.md#composer-handoff).
- **Start new terminal** and **Start terminal** wait until the view read the offer and
  applied it. Thus a start does not go out without the offered prompt.
- A prompt that would make the message longer than 64 KiB does not go in, and the
  editor tells why. No block goes in while a send is pending.
- The remove button of the block removes the prompt from the draft, and **Handoff
  prompt** in the ＋ menu adds it again. A send clears the draft after its receipt, so
  the next message has no prompt.

## Limits

- A handoff transcript has only the scrollback rows that its terminal keeps. See
  [Terminal scrollback](terminal.md#terminal-scrollback) for the row limit of each width.
- A transcript keeps only the last screen of a program that uses the alternate screen,
  such as Codex CLI without `--no-alt-screen`.
- The server rebuilds the folder while it holds the launch lock. A large interrupted
  recording can delay other launches during this rebuild.
- The prompt gives the new agent a record of earlier work. It does not restore the
  internal state of the earlier agent.
- The handoff block with a request is a message of more than one line. **Send** refuses
  it in a terminal without bracketed paste, such as the Demo agent. See [Send](message-editor.md#send). A
  start that passes the message in the startup command has no such limit.

## Earlier terminals

A session with more than one terminal shows a terminal selector. An earlier terminal
shows its saved final screen, as an [ended session](terminal.md#display-of-an-ended-session) does.
This view is read-only. It leaves the live process, its capture, and its views active.
Only views of the live terminal can change its size. A reload and the session link open
the latest terminal.

### Terminal selector

Preact renders the [terminal selector](../../web/src/terminal-picker.tsx). It names
the shown terminal, lists the terminals in start order, and steps to the earlier
or later terminal. It marks an earlier terminal as **History** and **Read-only**.
The editor keeps the session draft and hides **Send** in that view.
A session with one terminal shows no selector.
**Show in terminal** in the **Messages** view can also open an earlier terminal.
See [Jump to another terminal](message-editor.md#jump-to-another-terminal).

### Terminal list

The view reads the list of terminals with `session-terminals`. The
[tool options dialog](#bar-of-a-new-terminal) takes the tool ID, the `choices`, and
the `inputs` of the latest terminal from it. See
[PROTOCOL.md](../PROTOCOL.md#session-terminals) for its fields, also for the runs of
earlier bbflow versions. The view reads the list when it opens a session, when the
selector opens, and when a terminal starts or ends. `status-watch` reports a start or an
end in another view. The five-second refresh of the session list also finds a terminal
that started and ended between two status messages. A failed read keeps the list.

Until a new terminal has a run record, the list ends with a `starting` terminal, and the
view reads the list again every five seconds. When another view starts a newer
terminal, a view of the saved screen of the latest terminal keeps that terminal. It
then shows it as an earlier terminal, so that the selector and the message marks match
the screen.

### Limits

- The UI shows only one earlier terminal at a time, as its saved final screen.
- The terminal list reads every start event of the session, so a long session makes the
  list slower to load.
