# Chat sessions

A session is a terminal session or a chat session. A chat session runs the agent CLI
without a PTY. Each run is a turn. A turn uses print mode with
structured output, the Codex app server or the Agent Client Protocol (ACP). The server records the lines of the CLI, and it derives the steps and the reply
of each turn from them. The chat view shows the turns in place of a terminal. Only a
plugin with [`chat`](../PLUGIN.md#chat-sessions) offers chat. This mode is the exception
to the interactive CLI rule of the [design rules](../SPEC.md#design-rules).

## Session mode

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
- [`chat-start`](../PROTOCOL.md#chat-start-and-chat-send) starts a chat draft, and
  `chat-send` starts each later turn. The terminal requests reject a chat, and the chat
  requests reject a terminal session.
- The server rejects a chat start or a chat turn with a tool without chat, and a chat
  turn without a message.

## Turn process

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
  [Chat sessions](../PLUGIN.md#chat-sessions) for the command forms.
- Claude Code reads messages and permission decisions from standard input.
  The built-in chat requests session state events. Claude can finish a task during
  another reply and send both results before it reports `idle`. It can also report
  `idle` while a task runs. The server keeps standard input open for **Send now**
  until Claude reports a result and goes idle with no active background tasks.
  The task list comes from `background_tasks_changed` and excludes ambient tasks.
  The server skips the idle check for a CLI without state events.
  Once Claude reports `running`, a queued command ID or a result with message IDs,
  the result must include the latest user message ID. On resume Claude can report
  a stopped task's result without IDs and go idle before it queues the opening
  message. An error ends the wait.
  If the shell closes the input during the first write and exits with a nonzero
  status, the turn shows the shell error and exit status. The draft stays pending.
  Other print mode tools take the [message at the start](launch.md#message-at-the-start)
  in the command and read standard input from the null device.
- Codex and the built-in print mode chats accept PNG, JPEG, GIF and WebP attachments by MIME type.
  Pi also accepts `text/*`. Each message has a 10 MiB budget for native attachments.
  Other files, empty files and files that exceed the budget or command limit keep
  their quoted paths in the message. The original attachments stay in SQLite.
- The archive records the message as a sent message. In the print mode, the draft
  becomes pending before the process starts. It clears after the server writes the
  message to Claude Code or starts another print mode tool. In Codex and ACP
  turns, it becomes pending before the write of the prompt, and it clears after that
  write. A turn that fails before its prompt leaves the draft as it was, so the
  user can send it again. A failed write of the prompt leaves the draft pending. See
  [Message at the start](launch.md#message-at-the-start).
- The start event has `chat` (`print` or `acp`) and the `command` of the process, with
  the choices of the turn, as for a new terminal. See [Request rules](continue.md#request-rules).
- In print mode a stop sends SIGHUP to the process group and SIGKILL after two
  seconds. The end of the process also ends the rest of its group.
- A chat turn has no [startup steps](../PLUGIN.md#startup-steps), because it has no prompt
  where a step can type.

## Turn recording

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
- The events stay rows. [Compaction](storage.md#compacted-terminals) does not move them.

## Codex turns

Each turn runs `codex app-server --stdio` over local pipes. The server records
`print` for a single-process turn. The recorded `initialize` request identifies
the Codex protocol. The parser also reads earlier `codex exec` recordings.

- After initialization, bbflow sends `thread/start` or `thread/resume` with the
  workspace and any selected model, sandbox, approval policy and reviewer.
  A different thread ID on resume or a mismatch in explicit permissions stops
  the turn before the message goes out.
- `turn/start` carries the thread ID, message, image paths and any selected effort.
  `turn/steer` carries that thread ID, the expected turn ID and the new input.
  The parser follows the returned turn ID and thread ID. It reads steps, partial
  text, token counts, [approvals](#approvals-in-a-chat) and the turn result.
- Stop requests `turn/interrupt` for an active turn. The server waits up to two
  seconds for the result. It closes the input on completion or stop and ends
  the process group if the app server does not exit within five seconds.

## ACP turns

In a turn of a plugin with the `acp` protocol, the command starts the ACP server of the
CLI, such as `agy acp`. It has the fixed arguments of `chat`, the `args` of the
permission mode when its binding has them, and the `args` of the launch inputs. The
bbflow server is the ACP client. See [ACP chat](../PLUGIN.md#acp-chat) for the way that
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
  with the [handoff folder](continue.md#handoff-folder). The server never resends a prompt on reconnect.
- An ACP turn gets no trust option of a managed worktree. `agy acp` has no
  `--settings` option, and it does not ask about folder trust.

## Next turn

After a turn ends, the message editor shows the tool for the next turn beside **＋**.
It uses the selection rules of the [tool options dialog](continue.md#bar-of-a-new-terminal).
The editor shows the permission mode on narrow screens and more choices when space
allows. The button of the message editor is **Send**.

The tool button opens the [tool panel](projects.md#drafts-and-launch-options) in a centered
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
  [handoff folder](continue.md#handoff-folder), and the turn gets the handoff options of the
  plugin, which give the CLI read access to the folder. The command has the path of the
  folder as one quoted shell word. The first turn of the draft of a fork gets them too.
  A turn with the same tool that has no ID to resume starts a new native session in the
  same way.
- A turn that resumes writes no handoff folder, and its start event has no `handoff`.
- `session-handoff` names in `resume` the tool whose next turn resumes. No tool
  resumes when the tool of the latest turns is off or has no chat now.
- A tool change in the dialog leaves the shared message alone until the dialog
  closes. If the final tool differs from the opening tool and cannot resume, the
  view adds the [handoff block](continue.md#handoff-block) with an exact revision check.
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
  earlier terminal.
- When no turn can resume, the server offers the block after a turn, also when the user
  already wrote the next message. The block goes above that text. After a draft that
  had the block, the server offers it no more, so a removal stays.
- The handoff folder stores each turn as `terminals/<number>-<run-id>.md`: a Markdown
  transcript of the steps and the reply, derived from the recorded lines.

## Chat turns

[`chat-turns`](../PROTOCOL.md#chat-turns) returns the turns of a session. The recorded
lines stay the original record, and a turn is derived content.

- The server creates a `chat_turns` row with the run and its launch choices. It links
  the opening draft in the transaction that records the send attempt. A failed Codex or ACP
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
- A step can show thinking, agent text, a user follow-up, or a tool call and its result.
  The reply is the result of the CLI. The server cuts long text.
- Claude Code and Pi can send text before a message ends. A live read shows the
  partial text once. The complete message replaces it. A stop preserves unfinished text.
- The server uses recorded patches from Claude Code and Pi, and previews the contents
  of writes when available. It never reads current files to reconstruct old edits.
  Codex reports file actions and paths. MCP calls can include arguments and results.
  A plan update replaces the earlier list. Pi can update a tool before it ends.
- Token counts come from the CLI. bbflow adds the usage of each Claude Code result
  in the turn. Pi adds the usage of the assistant messages. Codex reports
  cumulative thread usage. Input includes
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
  `slash_commands` list in its initialization event. Selection only edits the draft.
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
- The end of a turn writes its text to the [row log](storage.md#row-log): the lines of its steps,
  its reply, its problem, and its denials. Each row has the last event of the turn. A
  server start builds the rows of a turn whose log is not complete. The row log
  and handoff transcript omit usage metadata.

## Approvals in a chat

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
answers or the user stops it. See [Waiting for input](status.md#waiting-for-input).
`bbflow session send` can start a turn that asks for permission. The CLI cannot answer it.

| Type | Source of a denial |
| --- | --- |
| Claude Code | `permission_denials` of the result. |
| Codex | A declined request or an empty permission grant. For earlier `exec` turns, the parser uses approval errors on standard error. |
| ACP, such as Antigravity | A `reject_once` response to `session/request_permission`. |
| Pi | None. Pi has no approvals. Its **Read only** permission limits the tools. |

A stream-json turn of Antigravity from before ACP shows a tool error with
`denied permission`, or else `denied_actions` of the result.

## Chat view

The chat view replaces the terminal of a chat session. It shows each turn with its
message, its steps, its reply, and its denials. It has no terminal, no terminal
selector, no message bar, and no terminal keys. The [workspace pane](workspace.md#workspace-pane)
has no **Messages** view, because the chat shows the messages.

Preact renders the [chat transcript](../../web/src/chat.tsx). It keys each turn by its
run ID and each step by its position in the full turn. A refresh keeps the text
selection in an unchanged reply. **Earlier turns** keeps the first turn of the
previous page in place.

Markdown images and image links in progress messages and replies can use paths
relative to the session workspace or absolute paths within it. HTML file links
use the same paths in replies only. The path must name a file without a query
or fragment.

- While a message streams, chat shows the image description. Once the text is
  complete, visible images load from the current workspace.
  This avoids a new file read on every change to the text. Chat retries a temporary
  connection failure. It keeps the label for unavailable files and external URLs.
  It never fetches external images.
- A link to a PNG, JPEG, GIF, WebP, or SVG file opens the current file in the
  preview dialog. Local and remote views use the [image view](workspace.md#images-and-markdown-preview)
  of **Files**, independent of the selected file and commit.
- On a local connection, a link to an HTML file uses [Open in browser](workspace.md#file-menu).
  Remote views show HTML paths as text and suggest asking for an
  [HTML artifact](artifacts.md#html-artifacts) once per reply.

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
  The [message bar](message-editor.md#message-bar) shortcuts also work in the chat and its navigation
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
  **Messages** view. See [Sent messages](message-editor.md#sent-messages).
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
  starts with that prompt. The view recognizes the current handoff prompt of the
  session. A message that starts with another wording shows that text as written.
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
  [`chat-turns`](../PROTOCOL.md#chat-turns). **Earlier turns** at the top reads the turns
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
- In [History search](search.md#history-search), the heading of a result of a chat names its
  turn. **Show in chat** opens the chat and scrolls it to that turn, also when the view
  must read earlier turns first.
- Between turns, the session is `ended`. A chat hides the toolbar status.
  The [status watch](../PROTOCOL.md#session-status) and the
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
  [`session-stop`](../PROTOCOL.md#session-stop) with the run ID, without a confirmation.
  A late stop cannot end a later turn. The view reads the [handoff offer](#next-turn)
  after a stop. A stopped turn and a stopped terminal show a neutral **Stopped**
  label. Other turns without a result keep the recorded output and prompt the user
  to check that output and any file changes before retrying.
- **Queue** and the send shortcut save and queue one draft with text or files for the
  running turn. The editor shows the queued message in place of an editable draft.
  Only screen readers announce **Queued**.
  The shortcut does nothing with an empty editor or a queued message. **Unqueue**
  restores the draft for editing. Each transition saves a revision for all views.
- **Send now** sends that revision to the running built-in Codex or Claude Code
  process. Codex must acknowledge `turn/steer` for the expected turn ID. Claude Code
  takes another stream JSON user message. Its receipt confirms the pipe write.
  The pending draft and its receipt carry the run ID. A `User` step links the
  pending revision to its place among the agent steps. The opening message keeps
  its own link. A definite rejection returns the draft to the editor and leaves
  the attempt out of the chat timeline. The archive keeps the attempt. An uncertain
  send stays pending for review. Neither case starts another turn automatically.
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
  [delivery rules](launch.md#message-at-the-start). A newer draft always stays.
- **Stop session** also ends a running turn.
- The stop ends the CLI as described in [Turn process](#turn-process). A tool call that
  the stop cut off does not continue, and its changes to files stay.
- The [side terminal](workspace.md#side-terminal) and the Changes and Files views work as in a
  terminal session.

## Limits of chat sessions

- The view polls once a second during a turn. A refresh can include partial text.
- [History search](search.md#history-search) finds the text of a turn only after the turn ends.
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
- Codex CLI 0.177.3 with Luna and Claude Code 2.1.355 with Haiku each took two
  **Send now** messages while a shell command ran. After a page reload, both
  finished that command and resumed for the queued message.
- Antigravity 1.5.30 with Gemini 4 Hydrogen at low effort continued two prompts in
  one process. A separate turn wrote a file after a one-time approval in the browser.
  The view showed the diff, commands, model options and token counts.
- The ACP chat was verified with Antigravity 1.5.29: its session modes, the model and
  the effort as config options, **Skip permissions** as an option of `agy acp`, a tool
  call, and the resume of a session. Other versions can change these.
