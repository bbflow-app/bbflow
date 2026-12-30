# Web client

The web UI is one page in a browser tab. A sidebar lists the projects and their
sessions, and the main area shows one session: its terminal, its message editor, and an
optional workspace pane.

## Page and connection

The page renders titles, errors, and recorded output as text, never as HTML. Each tab
has its own selected session. Tabs can share a session, and every tab can type and send
messages. See [Session views](terminal.md#session-views).

[`bbflow ui`](../COMMANDS.md#open-the-web-ui) and the **Open UI** menu item open the page.
The favicon and the iOS home screen icon show the [logo](../DEVELOPMENT.md#logo).

The page checks each WebSocket greeting against the `GetServerInfo` reply. A changed server
requires a reload from its current URL. A content security policy limits scripts and
network access to the origin of the page, and it blocks framing. The server serves the
terminal libraries locally. See [Browser access](../PROTOCOL.md#browser-access).

The tab cancels most calls after 12 seconds. A lost reply leaves delivery
uncertain. The tab never resends a command or input after a lost reply. The
[chat view](chat.md#chat-view) can retry a failed read. Each terminal and subscription
has its own stream and heartbeat. An upload has 12 seconds plus the time that
its data needs at 1 Mbit/s.

## Closing dialogs

An outside click closes **Usage**, image or Markdown preview, **Settings**, or the tool options
dialog. If a bbflow confirmation is open, the click dismisses only that confirmation.
It never confirms an action. For example, clicking outside **Discard changes?** keeps
the editor open with its edits. The browser controls the plugin update confirmation.

The page uses `closedby="any"` for native dismissal. Browsers that lack `closedby`
use `requestClose()` when available. The click must start and end outside the dialog.
Settings handles outside clicks itself so it can check for unsaved edits.

**Add project**, **Edit project**, **Rename session**, both reorder dialogs, and
**Unsaved message** ignore outside clicks because closing them can discard work.
Use the close or cancel button or press Escape.

## Page messages

The page has no general message banner. Each message shows next to the item that it is
about, such as the [hint below the terminal](status.md#session-toolbar). A failed action
without such a place shows an error toast. Preact renders the three newest
[error toasts](../../web/src/toasts.tsx). Each stays until the user closes it or a
newer toast takes its place.

- A start warning, such as a failed base fetch, shows in the subtitle line of the
  session until the page reloads. bbflow does not record it.
- A failed list refresh and a failed connection at page load show above the session
  list and at the top of [Home](sidebar.md#home).
- An update in progress and a server restart show in a bar at the top of the main area.
  A failed update removes the update bar and shows in the [Updates card](install-update.md#updates-card).
  After a server restart, the restart message also appears above the message editor
  for a [new terminal](continue.md#bar-of-a-new-terminal) until the page reloads. If the tool
  options dialog or phone editor is open, the message appears there.

Archive, restore, stop, and worktree removal ask for no confirmation. Project removal
asks first. A [stop from the sidebar](sidebar.md#stop-from-the-sidebar) asks first while a session
to stop is running.

## Mobile layout

A window of 700 pixels or less uses the mobile layout, also on a desktop computer. The
page then shows one part at a time. The sidebar is a drawer, and the main area under
the open drawer takes no focus and no input. A change of the width changes the layout
at once and keeps the selected session and the [shown view](workspace.md#view-switch).

### Message editor in the mobile layout

On a phone, the message editor of a session with a terminal is a pop-up. A phone is a
device whose main pointer is a finger, in the mobile layout. The **✎** button of the
[terminal keys](#terminal-keys) opens the pop-up. A mark on **✎** shows that the editor
holds text, a file, or a pending draft.

While the pop-up is open, the terminal pane below it gets no focus and sends no input.
**✕** closes the pop-up and keeps the draft. The pop-up also closes after a send that
reached the terminal, and when an action shows a terminal or leaves the session view.
In an ended session, **✎** opens the pop-up with the
[tool button](continue.md#bar-of-a-new-terminal) and **Start new terminal**.

In a Home Screen web app on a phone, the chat message editor uses a fixed radius of
48 CSS pixels for both bottom corners. The radius stays the same even on screens
with square corners. The buttons move inward without reducing the height of the
transcript. The editor uses its usual corners and button positions while the
on-screen keyboard shows.

### On-screen keyboard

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

A terminal keeps its [PTY size](terminal.md#terminal-size) while the keyboard shows, so the view
shows a part of the rows. These rules apply to the session terminal whenever its area is
smaller than the terminal, and to the [side terminal](workspace.md#side-terminal) while the
keyboard shows:

- The view shows the last rows, or the cursor row as the last shown row when the cursor
  is above them. The shown part follows the cursor after each frame and cursor movement.
- A [finger drag](terminal.md#touch-scroll-in-a-terminal) and a jump to a sent message or to a
  Search history result move the shown part. It then stays after frames and cursor
  movements.
- Typed input, a terminal key, a change of the keyboard, a new PTY size from another
  view, and **Latest output** show the cursor row again.
- When the keyboard goes away, the side terminal shows all rows and asks for the size
  that fits.

An open of a session terminal makes the keyboard go away before its first fit. See
[Size of a session view](terminal.md#size-of-a-session-view).

### Terminal keys

The on-screen keyboard of a phone has no Esc, Tab, Ctrl, or arrow keys. Thus a row of
terminal keys shows below the session terminal and the [side terminal](workspace.md#side-terminal).
The row shows when the main pointer of the device is a finger, at each window width. It
has Esc, Tab, Shift+Tab, Ctrl, the arrow keys, and Enter. A held arrow key repeats.

- A key sends the bytes of that key of a keyboard to the terminal, as user input. The
  arrow keys follow the cursor key mode of the application.
- A tap does not move the focus. **Ctrl** gives the focus to the terminal and applies to
  the next typed character: `a` to `z`, `@`, `[`, `\`, `]`, `^`, `_`, `?`, or a space.
- The keys are off while the terminal takes no input.
- The row of the session terminal ends with a separate round **✎** button. It focuses the
  [message editor](message-editor.md#message-editor) and sends no input. On touch devices the keys,
  terminal selector, and return button are at least 44 CSS pixels tall.

### Limits

- iOS zooms the page when a text field with a font smaller than 16 pixels gets the
  focus. The text fields of the mobile layout thus have 16 pixels. A phone in landscape
  orientation is usually wider than 700 pixels. It then uses the regular layout, where
  iOS zooms the page.
- The terminal keys have no Alt, function, Page Up, or Page Down key. They take the
  height of one row from each terminal on a touch device.
- On a phone, a pending draft from another view shows only as the mark on **✎**. The
  status of a start that keeps its message shows only in the pop-up.
- A pinch zoom while the keyboard shows gives the page the full window height again.
- A phone reaches the server only through [remote access](server.md#remote-access), which is off
  by default.
