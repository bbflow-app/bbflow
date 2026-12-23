# Message editor

Preact renders the [prompt blocks and attachments](../../web/src/composer.tsx) and the
[saved prompt menu](../../web/src/composer-menu.tsx). The editor keeps the native
text area for selection, undo, and keyboard input.

The message editor below the terminal writes a message to the session terminal as one
input. On a draft, it starts the session. See
[Drafts and launch options](projects.md#drafts-and-launch-options). Each session has one saved draft,
and all views of the session show it. Direct terminal input remains available.

## Layout and size

A higher editor does not resize the session terminal. See
[Terminal size](terminal.md#terminal-size). The terminal area then shows a part of the rows, with
the rules of the [on-screen keyboard](web-client.md#on-screen-keyboard). **Fit to this view** counts
the editor at its lowest height: two lines of text, no prompt blocks,
no attached files, and one row of buttons. In the inline terminal editor, prompt
blocks and files scroll when they exceed a quarter of the visible viewport height.
On a tablet, the terminal keys keep their space above the inline editor.
The page scrolls if the editor and keys cannot fit above the on-screen keyboard.
The [mobile layout](web-client.md#mobile-layout) uses the
same rules, with a [pop-up editor](web-client.md#message-editor-in-the-mobile-layout) on a phone.

## Add to message menu

**＋** opens a menu that attaches files, puts a [saved prompt](#saved-prompts) into the
draft, and adds the [handoff block](continue.md#handoff-block). The menu also offers
[Search prompt](search.md#smart-search) and **Operation prompt** in drafts, chats and terminals.
**Handoff prompt** shows only when
the [handoff prompt](continue.md#handoff-prompt) is available. A saved prompt goes in at the
cursor, or in place of the selected text, or else at the end. The insert saves as a
draft and sends nothing. While a send may have reached the terminal, the menu attaches
no file and inserts no saved prompt, and **Handoff prompt** tells why it adds nothing.

Each [context prompt](../../web/src/context-prompts.ts) can appear once per message.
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
[agent guides](../COMMANDS.md#agent-guide) for session operations and history search.
It asks the agent to keep searches and SQL queries within the requested scope.
It includes the current session ID, server executable and instance directory.
Adding it grants no permission, runs no command and starts no agent.

## Saved prompts

Saved prompts are global. They are part of the settings in SQLite, so every session,
view, and device shows the same list. Each prompt is in one group, or at the top level
of the ＋ menu, which hides a group without prompts. The **Prompts** category of
[Settings](settings.md#settings-page) manages them. See
[Use a saved prompt](../GUIDE.md#use-a-saved-prompt) for the steps.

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

## Limits of saved prompts

- At most 100 prompts and 50 groups can be saved. A group cannot hold another group.
- A prompt name or a group name has 1 to 200 characters without control characters.
  Prompt names are unique in all groups, and group names are unique, without regard to
  letter case.
- The text of a prompt has at most 16 KiB and at least one character that is not a
  space. It can have tabs and new lines, but no other control characters.
- The group of a prompt must be a saved group, or empty for the top level. The server
  rejects a save that breaks a limit and saves nothing.

## Send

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

## Draft save and sync

The editor saves the draft 400 milliseconds after an editing pause and before a session
switch. Each save is an immutable `draft` event in SQLite. Its event sequence is the
revision. Only a send attempt and receipt for **Send now** carry the running turn's
ID. Drafts never appear in terminal frames. The server pushes saved drafts to every
view of the session. For **Send now**, it holds the update until the send ends.
A view without unsaved edits
applies a newer draft. A view with unsaved edits keeps them. Its next save wins
unless another view sent or [queued](chat.md#chat-sessions) the message.

The server rejects edits to a queued message. An older view never replaces a pending
draft. The server does not store a save from an
older revision when that revision or a later one is pending. That view then shows the
latest draft and reports that its last edit was not saved. A view applies a pushed
pending draft at once, even over unsaved edits. A send stops when a draft from the
server replaces its draft.

The draft watch reconnects after a transport failure and loads the latest draft again.
A changed server identity stops it until the page reloads. See
[Drafts and file references](../PROTOCOL.md#drafts-and-file-references).

## Editor during an action

An action is an operation that the view waits for, such as a start, a new terminal, a
reconnect, or a send. The buttons of the view are off during an action. See
[Open of a session](sidebar.md#open-of-a-session) for the session rows. The text of the editor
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

## Pending draft and receipt

Before it writes the input, the editor saves the draft with `pending: true`. The input
ID requests an `input-ack` after the server records the input and writes it to the PTY.
The browser clears the draft only after a successful receipt. The receipt does not
confirm that the application accepted the message. A lost receipt, a failed write, or a
reload during the send keeps the pending draft, and bbflow never sends it again.

The user must check the terminal and unlock the draft before editing and sending it
again. See [Input receipts](../PROTOCOL.md#input-receipts).

## Sent messages

Preact renders the [Messages list](../../web/src/sent-history.tsx). Each message uses
its revision as a key so it keeps its expanded text when an older page loads.

The **Messages** view of the [workspace pane](workspace.md#workspace-pane) lists the sent messages
of the session, also a [message at the start](launch.md#message-at-the-start), but not direct
terminal input. `composer-sent` derives them from the pending draft revisions. A
message is confirmed when the editor got an input receipt and then cleared the draft.
Otherwise it is **Not confirmed**, for example after a lost receipt or an unlocked
draft.

A message belongs to the terminal that ran at its send time. **Show in terminal**
scrolls that terminal to the message. See
[Sent messages in the terminal](#sent-messages-in-the-terminal). **Copy** copies the
text of a message, without the attachments. The list never changes the draft or sends
input.

## Attachments

The editor accepts files from the file selection, a drop, or the clipboard. An
[upload](../PROTOCOL.md#uploads) copies the original bytes of a file into an `attachment`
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
[Tool types and models](tools.md#tool-types-and-models).

## Limits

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

## Sent messages in the terminal

The view finds each sent message in the text of the session terminal. A bar above the
terminal names the message that the view reads. Buttons, keys, and the **Messages**
view scroll the terminal to a message. Only the browser derives the positions. The
server, the protocol, and the archive have no position data.

### Search of the terminal rows

Preact renders the [search results](../../web/src/history-search.tsx), including
the highlighted matches and recorded rows. A query change cancels pending reads.

The view searches the screen and the scrollback rows that it keeps for the text that
Send wrote for each message, without regard to spaces and line breaks. A view of an
[earlier terminal](continue.md#earlier-terminals) searches only the messages that were sent while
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

### Message bar

The message bar names the message that the view reads: the last found message at or
above the top row of the view. It shows for each session terminal, so the terminal
keeps its height when the first message is sent. Its buttons step to the earlier or the
later message, and to the latest output. Each found message has a mark in its first
row and in the scroll bar.

While the terminal has the keyboard focus, Command+Up and Command+Down, or
Ctrl+Shift+Up and Ctrl+Shift+Down, step between the messages. The view does not send
these keys to the terminal.

### Jump to another terminal

**Show in terminal** in the **Messages** view can open another terminal of the session
at a message. The view first reads the [terminal list](continue.md#terminal-list) again. The
request names the run of the terminal, so a newer terminal cannot take its place. A
view that names the latest terminal by its run joins its live process.

The view waits for the first frame and for the sent messages of that terminal. When it
does not find the message, or a read fails, it shows the terminal without a jump and
reports an error. A newer click, a step, a move in the shown terminal, or a change of
the session or of the shown terminal stops an older click. The bar buttons and the step
keys stay in the shown terminal, because an earlier terminal turns off input and
**Send**.

### Limits

- A position is derived from the terminal text. A message that the application shows in
  another form can have no position, or a position on a row with the same text.
- A response that repeats a message on a row of its own after a prompt character, such
  as a quote with `>`, takes the position, because that row is below the message.
- Text typed directly in the terminal has no position. A message has no position after
  its rows leave the [scrollback](terminal.md#terminal-scrollback) of the view, or beyond the
  limits of the kept and the read messages.
- A message on an alternate screen has a position only while that screen shows it.
- A full frame, for example after a change of the terminal width, scrolls the view to
  the latest output.
- The **Messages** view takes the terminal of a message from the times of the send and
  of the terminals. A jump can open a terminal that does not show the message.
