# Terminals and session views

## Terminal view

xterm.js shows the frames that the server renders, and it sends input, pastes, and
resize requests. The server answers the terminal queries of the application, also while
no view is attached. A switch to another session closes the old view first. Closing or
reloading the tab leaves the work and the recording running. After a transport failure,
the view reconnects with increasing delays from 0.5 to 5 seconds. Until it renders a new
frame, it keeps the last screen and takes no input.

The page has no SQL client. Only a [chat session](chat.md#chat-sessions) shows a transcript
that bbflow derives from the recorded lines of its CLI. `bbflow query` reads the
archived events.

## Touch scroll in a terminal

xterm.js does not scroll on a finger drag. Thus the page handles a finger drag in the
session terminal and in the [side terminal](workspace.md#side-terminal). A vertical drag with one
finger scrolls the history rows with the finger, as the mouse wheel does. It sends no
input, also on an alternate screen. After a fast release, the scroll continues and
slows down until a touch or typed input. A horizontal drag does not scroll and sends no
report.

A vertical drag, and a touch that stops a glide, are not taps, so the browser sends no
click. The browser does not pan the page for a vertical drag, and each other touch keeps
its browser behavior. In a view that is lower than its terminal, a drag first moves the
[shown part](web-client.md#on-screen-keyboard). When the application asked for mouse reports, a drag
acts as a mouse wheel in xterm.js. It sends one wheel report for each row, with no
glide.

## Reconnection after a server restart

A server restart or update keeps the port, unless Settings names another port or
another program holds it. See [Port selection](server.md#port-selection). With the same port,
tabs reconnect at the same address. A tab reloads once for a replacement server and
keeps its path. A tab cannot follow a new port. If the port changes or the greeting
is incomplete or names another directory, open the UI again with `bbflow ui` or
**Open UI**. See [Reconnection](../PROTOCOL.md#reconnection) for the
greeting rules.

- A tab with an edit that the old server did not save does not reload. The page asks the
  user to copy the edit and reload. This applies to the message editor, the draft form,
  Settings, the [tool options dialog](continue.md#bar-of-a-new-terminal), and the open Add
  project, Edit project, Reorder projects, Reorder pinned sessions, and Rename dialogs.
- The tool options dialog has an edit when its choices differ from the values the
  view loaded, even after the dialog closes. Both reorder dialogs compare the current
  order with the order when the dialog opened. Other dialogs compare each field
  with its value when the dialog opened.
- A tab that reloaded automatically in the last 10 seconds shows the same message.
- Closing a view cancels its retries and ignores late callbacks of the old connection.
- The page never retries input or a session creation automatically.

## Frames

The server sends a full frame first, then the changed rows. The view acknowledges each
frame after xterm.js parses it. Each view has at most one frame without an
acknowledgment, so slow rendering combines redraws while the capture continues. See
[Frames](../PROTOCOL.md#frames) for the contents and the limits,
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

## Display of an ended session

An ended session shows the saved final view of its latest terminal. A normal exit or a
stop writes a derived `terminal-screen` event for that run: the JSON of the view,
compressed with zlib. For an interrupted recording without that event, the server
rebuilds the view from the events of that run only, in pages of 64 rows or one block.
See [Reading compacted terminals](storage.md#reading-compacted-terminals). The rebuild discards
historical queries, and recorded input never goes to a process.

The browser keeps the width of the saved view and fills the terminal area with rows.
The last row with text, or a lower cursor row, becomes the last row of the view, with
history rows above it. A row with a background color counts as a row with text. A live
view applies these rules when its process ends.

The display restores no process and no native agent context. A large interrupted
recording can take longer to rebuild. A terminal has 2–512 columns and 1–256 rows, to
bound the memory of the emulator.

## Terminal runtime

Each session terminal is a shell in its own PTY and process group. The server records
the input and output of a session terminal before it delivers or shows them. A closed
view never stops the work. A session terminal ends when its shell exits, on an explicit
stop, or when the server stops. The [side terminal](workspace.md#side-terminal) is not recorded.

### Launch and recording

- Before it launches a shell, the server records the resolved command, the arguments,
  the workspace, and the terminal size. Commands keep their normal authentication,
  terminal interface, and permissions. The one exception is the folder trust of
  Antigravity in a managed worktree. See
  [Tool types and models](tools.md#tool-types-and-models).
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
  [row log](storage.md#row-log).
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
- By default, [`session attach`](../COMMANDS.md#attach-to-a-terminal) keeps the PTY size.
  With `--fit`, the CLI sends a `resize` when it joins and on each window size change.
  All views see the new size.
- A [side terminal](workspace.md#side-terminal) takes the size of each view that joins it, and of
  each size change of its pane.

A report is a focus report or a mouse report that the application turned on. The server
writes it to the PTY like other input. A frame causes no input. See
[Reports of a view](#reports-of-a-view).

### Viewport of each view

Each web view shows the terminal at the PTY size. A smaller area scrolls in both directions:
a finger drag or a trackpad moves the shown part, and a vertical wheel moves it first
and then scrolls the history. A larger area shows blank space outside xterm.js, where a
click makes no mouse report. The shown part follows the cursor row, with the rules of
the [on-screen keyboard](web-client.md#on-screen-keyboard). A web view asks for at least 20 columns
and 5 rows, so a narrow view does not make an agent hard-wrap its output.

#### Size of a session view

- A new terminal starts at 20 columns and 5 rows. Then one fit sets its size. A hidden
  terminal joins with the size of the [view switch](workspace.md#view-switch).
- The request counts the rows that the view shows above the terminal after the start,
  such as the [message bar](message-editor.md#message-bar) and the
  [terminal selector](continue.md#terminal-selector).
- An open of a session terminal first makes the on-screen keyboard go away, and the
  first fit waits for the full page height, for at most 1 second. Thus a start, a new
  terminal, or a join does not get the lower size.
- A fit counts the [message editor](message-editor.md#layout-and-size) at its lowest height, and it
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
