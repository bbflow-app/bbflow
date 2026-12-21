# Session preparation, settings, and worktrees

**Settings** applies to the instance. A **preparation** holds the launch choices of a session that did not
start: the project, the [mode](chat.md#session-mode), the tool with its model, thinking
effort, permission mode, and [launch inputs](../PLUGIN.md#launch-inputs), and the worktree
choices. The message draft
saves separately. See [Message at the start](launch.md#message-at-the-start). A **managed
worktree** gives a session its own checkout and branch. bbflow creates it at Start from
a base commit.

## Settings page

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

Preact renders the grouped lists and editors. The [Settings view](../../web/src/settings.tsx)
keeps edits and queues saves. The shared model picker manages the model, effort, and
permission controls.

**Port** on **Server** sets the port of the next server start. The page saves only a
whole number from 1024 to 65535, or an empty field for the automatic port.
See [Port selection](server.md#port-selection).

## Chat notifications

[Chat notifications](../GUIDE.md#turn-on-chat-notifications) start off. The switch applies
to the current browser profile or Home Screen app at this web address. It saves a Web
Push subscription separately from the shared settings. **Test** uses that subscription
immediately. The push service can accept a message even if the device never shows it.

- When a session [waits for input](status.md#waiting-for-input), the server waits 10 seconds.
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

## Theme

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

## Saves in Settings

Each control saves to SQLite by itself. The title tool saves only after a passed test.
See [Title controls in Settings](titles.md#title-controls-in-settings).

- The page sends one save at a time. After a revision conflict, it applies the change
  to the latest settings, and it keeps the latest value of each field that the user did
  not change.
- When the user leaves Settings, the page discards each entry that is not saved. A
  running save continues. An error toast tells about each save that fails.
- While an entry is not saved, the browser can warn before an unload, and the page does
  not reload after a server restart. See [Reconnection after a server
  restart](terminal.md#reconnection-after-a-server-restart).

## Remote access in Settings

The **Remote access** card holds the switch and the two values of [remote
access](server.md#remote-access), with a warning that a person who can use remote access can run
commands on the computer. See [Remote access settings](server.md#remote-access-settings) for the
server rules. The switch and each value save alone. The card never turns remote access
on for a value that it did not show:

- A save of a value applies to the latest settings after a revision conflict. Thus a
  view with an earlier login cannot restore a login that another view removed.
- A click that turns the switch off saves at once, before an edit of a value. From a
  remote view, a change of a value could close the connection and keep access on.
- A click that turns the switch on first saves each value with an edit, and it waits
  for a running save. When a value did not save, or the saved values differ from the
  values at the click, the switch stays off.

## Updates setting

**Updates** shows the running version, the last [release check](install-update.md#release-check), and the
setting of the daily check. New installations and upgrades start with the setting on.
See [Updates card](install-update.md#updates-card).

## Session defaults and tool commands

**New sessions** holds the [default session mode](chat.md#session-mode), the default tool,
the [title tool](titles.md#title-controls-in-settings),
and **Use worktree** for new Git sessions. Turning on **Use worktree** shows the
starting branch or commit. **Tools & profiles** lists the [built-in tools](tools.md#built-in-tools) and
the tools of external [CLI plugins](tools.md#cli-plugins). The list and the details show an
icon for each built-in tool, including Shell and Apple. A title-only plugin has no switch,
because **Automatic titles** selects it. bbflow does not install CLIs. A startup command
can contain secrets. bbflow stores it locally in the same unencrypted archive as
terminal input.

## Profiles

A profile is a named choice of the model, the thinking effort, and the permission mode
of one plugin tool. Only Settings changes profiles, in a group for each plugin tool
whose plugin has models or permission modes, also when the tool is off. A tool whose
plugin lost these options keeps its group while it has profiles, so that the user can
remove them. A draft and the [tool options dialog](continue.md#bar-of-a-new-terminal) select a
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

### Limits of profiles

A tool has at most 50 profiles. Shell has no profiles. A profile holds only the model,
the thinking effort, and the permission mode.
