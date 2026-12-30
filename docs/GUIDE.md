# bbflow user guide

This guide tells you how to use the bbflow web UI, from the first start to a handoff
between agents. See [README.md](../README.md) for installation. See
[COMMANDS.md](COMMANDS.md) for each `bbflow` command. See [SPEC.md](SPEC.md) for the
design and the limits.

## Start the server

```sh
bbflow server start
bbflow ui
```

- `bbflow server start` starts a background server. The server continues after the
  terminal closes.
- On macOS, the server adds a menu bar icon with **Open UI** and **Quit bbflow**. Quit
  bbflow stops the server and its sessions.
- `bbflow ui` opens the home page in the default browser.

Each session uses the environment of the server. After you change PATH or the
environment, restart the server from a shell that has the new values.

## Add your tools

A tool is an agent command-line interface (CLI) that bbflow can start, such as Codex or
Claude Code.

1. Install the CLI of the agent. bbflow finds a CLI on the PATH of the server.
2. Sign in to the agent in a terminal, as you do without bbflow.
3. In bbflow, click **Settings** at the bottom of the sidebar, then **Tools & profiles**.
4. Select the agent in the list. On a phone, scroll or use **Jump to tool**.
   bbflow has built-in session tools for **Codex**, **Claude Code**, **Antigravity**,
   and **Pi**. At its first start, bbflow turns on the tools
   whose CLI it finds. After an upgrade, a new built-in tool starts off. **Apple**
   (`/usr/bin/fm`) is in the **Title only** group, because it makes only
   [automatic titles](#set-up-automatic-titles).
5. To use an agent, turn its switch on. To hide an agent that you do not have, turn
   its switch off. A tool that is off is not a choice for new sessions. **NOT
   FOUND** tells that bbflow cannot find the CLI.
6. To start new sessions with the agent, open **General**. Under **New sessions**,
   select the agent in **Default tool**. Set **Default session mode** to **Terminal** or
   **Chat**. If no enabled tool supports chat, new drafts use **Terminal**.
7. Optional: to choose a model, a thinking effort, or permissions for the agent, [make
   a profile](#make-a-profile).

bbflow keeps the name and the command of a built-in or plugin tool. If **NOT FOUND**
shows for a CLI that you have, click **Edit** and enter its full path in **CLI path**,
for example `/opt/homebrew/bin/codex`. bbflow uses this path to check for the CLI and
start sessions. It also uses the path for each model list, usage check, and automatic
title command that the plugin provides.

For a command with other options, such as `codex --search`, [add a CLI
plugin](#add-a-cli-plugin) with these options in `terminal.args`. To run a
command one time, start a session with **Shell** and type the command in its terminal.

For plugin tools that declare models, thinking effort, or permission modes, bbflow adds
those options at the end of the command. bbflow gets dynamic model lists from the CLI,
for example with `agy models`. If the list does not have a model, select **Other…** and
type its name. bbflow reads a list again after 10 minutes. To read it sooner, click
**Refresh list** below **Model** in the profile editor of Settings.

**Permissions** chooses how the agent asks before it acts. The choices are the modes of
each CLI, for example **Approve for me** of Codex or **Accept edits** of Claude Code.
The command after `$` in the profile editor shows the options that bbflow adds.
bbflow adds only these options. The CLI decides what each mode does. The help of each
CLI says that **Full Access**, **Bypass Permissions**, and **Skip permissions** skip its
approval or confirmation prompts. Pi has no approval prompts. Its **Read only** mode
limits Pi to `read`, `grep`, `find`, and `ls`. It turns off extensions and MCP.

To start each new Codex session in **Approve for me**, make a Codex profile with
**Approve for me** in **Permissions**, and select it in **Default profile**. The help of
Codex says that this mode routes approval requests through an automatic review. The
`/permissions` menu of Codex describes it as "Only ask for actions detected as
potentially unsafe." See [Permission modes](notes/tools.md#permission-modes) for the options
of each mode.

**First message of a session** chooses what **Start terminal** does with the message that
you wrote in the editor. **Pass in the startup command** gives the message to the agent
when it starts. **Keep in the message editor** starts the agent without the message, and
you click **Send** when the agent is ready. See [Message at the
start](notes/launch.md#message-at-the-start) for the command and the limits.

A plugin can type the message at a prompt of its CLI. Its first choice is then
**Send at the prompt of the CLI**. After **Start terminal**, the message stays in the
editor until the CLI shows that prompt. A line above the message editor tells that the
message waits. When you type in the terminal before that, bbflow does not send the
message, and the line tells the cause. Click **Send** then.

In a worktree, bbflow also tells Antigravity to trust the session folder for that
session. Thus Antigravity does not ask about each new worktree. It does this also when
you did not trust the project folder in Antigravity. Antigravity can then read, edit,
and run the files of the worktree without a question. Use a worktree with Antigravity
only for a repository whose files you trust. See
[Tool types and models](notes/tools.md#tool-types-and-models).

Pi asks **Trust project folder?** when the folder has project files of Pi, such as
`.pi/settings.json`, or when the folder or a parent folder has `.agents/skills`. A
managed worktree is a new folder, so Pi can ask in each new worktree. bbflow does not
answer for Pi. **Trust parent folder** in Pi trusts the worktree folder of the instance,
and with it each later worktree of every project.

**Shell** is a built-in tool too. It starts the shell without a command. Turn it off if
you do not want it in the menus of new sessions.

### Make a profile

A profile is a named choice of a model, a thinking effort, and permissions for one tool,
for example **Daily** for Claude Code with opus, **High**, and **Auto**. In a draft,
click **Next** and choose a profile in the tool panel to apply all three choices.

1. Click **Settings**, then **Tools & profiles**. Select the tool.
2. Click **＋ Add profile**.
3. Enter a name. Select the **Model**, the **Thinking effort**, and the **Permissions**.
   **CLI default** adds no option, so the CLI uses its own configuration. The command
   after `$` shows the options that bbflow adds.
4. Click **Add profile**.
5. Optional: to start new sessions of the tool with this profile, select it in
   **Default profile**.

To edit a profile, click its name. Click **⋯** beside a profile to choose **Move up**,
**Move down**, or **Remove**. Confirm a removal with **Remove profile**. Drafts and
sessions keep their own choices. A tool without a default profile starts with
**CLI default**, the configuration of its CLI. See [Profiles](notes/settings.md#profiles) for
the rules and limits.

### Add a CLI plugin

A CLI plugin adds another agent CLI, with the same support as a built-in tool: sessions,
automatic titles, models, permissions, the first message, and the usage check. A plugin
can also declare fields that each start needs, such as an issue key. For a CLI that
asks for such a value after it starts, the plugin can type the value at that prompt. A
plugin can supply a JSON manifest as a file or through an executable. See
[PLUGIN.md](PLUGIN.md) for the fields, the commands that bbflow builds, and an example.

Use the CLI to add a tool. Install only plugins from sources you trust. Review the
commands in the manifest, then run these commands with the path to your file.

```sh
bbflow plugin validate ./plugin.json
bbflow plugin add --enable ./plugin.json
```

Omit `--enable` for a title-only plugin or to leave a new tool off. Open
**Settings**, then **Tools & profiles** to see the plugin.

An [executable plugin](PLUGIN.md#executable-plugins) can add several tools.
Each session tool has its own switch and profiles. The **PLUGIN** badge marks
tools from external plugins. A tool that makes only titles appears under
**Title only** and in the **Automatic titles** list in **General**.

To update a manifest, run `bbflow plugin add ./plugin.json` with the same plugin ID.
To remove a plugin, run `bbflow plugin remove namespace/name` with its ID.
This removes all its tools and their settings. The executable stays on disk.

See [Manage plugins](COMMANDS.md#manage-plugins) for the CLI options.

### Set up automatic titles

bbflow can give each session a title after your first sent message. A title tool makes
the title. A title that you set has priority. A title tool of an agent CLI, such as
Claude, Codex, or Pi, needs that CLI on the PATH of the server, and you must be signed
in to it.

1. Click **Settings**.
2. Open **General**. Under **New sessions**, select a tool in **Automatic titles**.
3. Read the note below the list. It tells where the tool sends your message. The note
   shows before bbflow runs the tool.
4. For a tool with a model choice, such as Claude or Codex, select the **Model** and the
   **Thinking effort**.
5. Click **Save and test**, and wait for the result. bbflow saves the title tool only
   after the tool makes a title from a sample message. The test can take up to 90
   seconds.

**Cancel** shows the saved title tool again. **Test** tries the saved title tool again.
When the tool fails, sessions keep their current titles.
**None** turns automatic titles off. See [Session titles](notes/titles.md#session-titles) for
the rules. To make titles with another command, [add a CLI plugin](#add-a-cli-plugin)
with `title`.

## Add a project

A project is a folder that you save in the sidebar. A new session of a project starts
in that folder. If you select **Use worktree**, the session starts in a new worktree of
that folder.

1. Click **⋯** beside **Projects** in the sidebar and choose **New project**.
2. Enter the path of an existing folder in **Folder**. Leave the name empty to use the
   folder name. If another project already uses that name, enter a unique name.
3. Click **Add project**.

A new instance has no projects. Add one before your first session.

## Organize projects

Click a folder or its name to hide or show its sessions. The project of the selected
session stays highlighted when you collapse it. A pencil in a square marks a draft.

Click **⋯** beside **Projects** and choose **Collapse all** to hide all project
sessions. **Pinned** stays open. Choose **Expand all** to show the sessions again.

To change the order, choose **Reorder projects** in the same menu. Drag a handle
to a new position or focus a project and press ↑ or ↓. Click **Done** to save the
order for all views. **Cancel** discards your changes.

## Change or remove a project

Click the ⋯ button beside a project. Then click one of these items:

- **Edit** lets you change **Project name**, **Folder**, or both. Enter the path of an
  existing folder and click **Save**. New drafts use that folder. Existing sessions
  and drafts keep their paths. If you moved the folder, those paths may no longer work.
- **Copy folder path** copies the folder of the project.
- **Text search** opens [Search history](#search-the-history) for this project.
- **Smart search** opens a chat draft with a [Search prompt](#ask-an-agent-to-search).
- **Remove project** asks first. The sessions of the project move to **Standalone**.
  bbflow keeps their history, running processes, and files. It does not delete the
  folder.

See [Project menu](notes/projects.md#project-menu) for the rules.

## Start a session

<img src="images/draft.png" alt="A Desk Agent chat draft for Tide Web. The Issue field requires a value before you can start the chat.">

1. In the sidebar, click **＋** next to the project. The editor opens in a new
   draft at the top of that project.
2. Type your first message. Use **＋** to attach files, insert a saved prompt,
   [search history with an agent](#ask-an-agent-to-search) or
   [ask an agent to operate bbflow](#ask-an-agent-to-operate-bbflow).
   bbflow saves the draft as you type. You can leave a plain terminal draft empty.
3. Click **Next** or press Command+Enter or Ctrl+Enter to see the session options.
   Click the one-line **Message** preview to edit the message or change attachments.
   Your session options stay in place.
4. Choose **Terminal** or **Chat**, then select a tool. This choice applies only
   to this draft. Chat lists only tools that support it. If you skipped the message,
   click **Add a message** above **Start chat** to enter text or attach a file.
   See [Work in a chat](#work-in-a-chat).
5. Check the profile, model, thinking effort, and permissions. The options appear
   beside the tools. On a phone, scroll down past the tools to see the options.
   Expand **Command preview** to read the command.
   A tool starts with its default profile. To edit profiles, click **Manage…**.
   Close **Settings** to return to the draft.
6. To use separate files, select **Use worktree**. You can set the starting branch
   or commit in **from** and a new branch name in **branch**. To name the session,
   edit its name in the toolbar.
7. Fill in any required fields in the tool panel. For example, enter `QA-123` in
   **Issue**. bbflow records these values. Do not enter secrets. Changing tools
   replaces the fields and clears their values. Click **Enter Issue** to focus an
   empty **Issue** field. The start shortcut takes you to the first missing item.
8. Click **Start terminal** on the left or **Start chat** on the right. Only the button
   for the selected mode becomes available. Command+Enter or Ctrl+Enter starts that mode.

If bbflow cannot open a new draft after you start typing, click **Copy message**
to keep your text. Closing the dialog discards it.

Click **Show more** under a project to see older drafts and sessions.
Sub-sessions stay under their parent.

Check the note above **Start terminal** or beside **Start new terminal**. If the message
stays in the editor, click **Send** when the agent is ready. If bbflow waits for a
CLI prompt, it sends the message when that prompt appears. Other tools get the
message in the startup command. See **First message of a session** in
[Add your tools](#add-your-tools).

For an Antigravity terminal in a managed worktree, the note also explains that
Antigravity trusts that folder for this session. Answer any CLI prompts yourself.

## Work in a session

- Type in the terminal. As an alternative, write a message in the editor below the
  terminal and click **Send**.
- On a phone or a tablet, a row of keys shows below the terminal: **Esc**, **Tab**,
  **⇧Tab**, **Ctrl**, the arrow keys, and **⏎**. Use them to answer a list of choices
  of an agent. Hold an arrow key to repeat it. Tap **Ctrl**, then type a character,
  for example `c` for Ctrl+C.
- On a phone, the message editor is a pop-up. Tap **✎** at the end of the row of keys
  to open it. **Send** closes it, and **✕** closes it and keeps the draft. A dot on
  **✎** shows that the editor holds a draft.
- To attach files, click **＋** in the message editor, then **Attach files…**. You can
  also paste or drop files in the editor. The editor shows upload progress beside
  each file name. Click **×** beside the progress bar to cancel that file.
  The editor continues with the next file. Wait for **Saving…** to finish before
  you send the message.
- To change the diff base, open the scope menu in **Changes** and click **Base**.
  Search for a branch and select it, or enter a unique commit ID and press Enter.
  The session keeps this choice. Click **Refresh** after a rebase to update a
  branch comparison. **Worktree base** selects the original commit of a managed
  worktree. **Default** restores the [automatic choice](notes/workspace.md#scopes).
- In **Changes**, select **Split** for a side-by-side diff. If the view stays on
  **Unified**, widen the pane or narrow its file list. The layout switches automatically.
- Click **Show shell** in the toolbar, or **Shell** in a narrow window, to open a
  shell in the session workspace. bbflow does not record this shell. Search history and
  the handoff folder cannot read it.
- The terminal keeps the size that it started with. A change of the window, a pane, or
  the device does not resize it, and the terminal area scrolls instead. To give the
  terminal the size of the area that you see, click **Fit to this view** in the
  **More actions** (⋯) menu. The agent then draws its screen again.
- To reference a session without switching views, point to it in the sidebar and click
  its ⋯ button. Click **Copy session ID** or **Copy workspace path**. Both items are also
  in the **More actions** (⋯) menu of the toolbar. The ⋯ button shows **Session ID
  copied** or **Workspace path copied** for a short time.
- Close the tab when you want. The session and its recording continue in the server.
- Each project lists drafts and started sessions together, newest first. A draft
  keeps its creation time when you edit it. Starting a terminal or sending input
  moves the session up. Agent output and stopping a session do not move it.
  See [Session list order](notes/sidebar.md#session-list-order).
- Follow the line from a parent to find its sub-sessions. Point to a session icon
  to see its status.
- An amber exclamation mark means **Needs approval** in chat or **Needs input**
  in a terminal. Open the session to review the prompt. Terminal detection can
  miss a prompt or mistake output for one. See [Waiting for input](notes/status.md#waiting-for-input).
- To end the session, click **Stop session** in the **More actions** (⋯) menu.
- To end a session or a sub-session from the sidebar, point to it and click its ⋯
  button. Click **Stop session**.
- To end a top-level session and its sub-sessions together, click **Stop family** in the
  ⋯ menu of the top-level session. This item shows while a sub-session can stop.
- Confirm if a session is starting, a chat turn is in progress, or a terminal has
  recent output or a detected prompt. A family stop skips any member still creating its worktree.
  Terminals with no recent output can stop without a dialog.

### Go to a sent message

bbflow finds the messages that **Send** and **Start terminal** sent in the terminal
output. The bar above the
terminal names the message that you read.

- Click **Earlier message** or **Later message** in the bar to go from message to
  message. In the terminal, press Command+Up or Command+Down. On other systems, press
  Ctrl+Shift+Up or Ctrl+Shift+Down.
- Click **Show messages** in the toolbar, or **Messages** in a narrow window, to see
  the list of the messages. The list has only the messages from the message editor. It
  does not include text that you type directly in the terminal. Click **Show in terminal** on a
  message to scroll the terminal to it. The response follows the message.
- The marks in the scroll bar of the terminal show where each message is.
- Click **Latest output** in the bar to go back to the end of the terminal.

A session with several terminals has a heading for each terminal in the list. The
heading of the terminal that you see has the label **Shown**.

- To go to a message of another terminal, click **Show in terminal 1** on the message.
  The number names the terminal of the message.
- **History** marks an earlier terminal. Its saved final screen is read-only.
  You can edit the draft there. Return to the latest terminal to send it.
- To return, click **Back to live terminal** below the terminal. When the latest
  terminal has ended, the button is **Back to latest terminal**.

On a small screen, **Sent** opens **Messages**. Text typed directly in the terminal is not in the list. See
[Sent messages in the terminal](notes/message-editor.md#sent-messages-in-the-terminal) for the rules
and limits.

### Ask an agent to operate bbflow

1. In a draft, chat or terminal, click **＋** in the message editor and choose **Operation prompt**.
2. Click **Operation prompt** to read it. Click **×** to remove it.
   The agent can look up past work with this prompt alone. To choose the
   search scope in the editor, add a [Search prompt](#ask-an-agent-to-search).
3. Describe the task. For example, ask the agent to create a sub-session draft
   with a review request. Say whether to start the other agent.
4. Send the message, or choose **Queue** during a chat turn.
   In a draft, click **Next**, check the tool, workspace and permissions, then start the session.
   Starting another agent can use your account and change files.

The [operation guide](COMMANDS.md#agent-guide) explains the available commands.
The agent needs permission to run them and reach the local server.

### Use a saved prompt

A saved prompt is text that you use often, for example
`Use the review-loop skill as the reviewer for PR #`. Every session shows the same
saved prompts.

1. Click **Settings**, then **Prompts**. Select **Top level** or a group.
   Click **＋ Add prompt**.
2. Enter a name and the text. Click **Add prompt**.
3. In a session, put the cursor in the message editor where the text goes.
4. Click **＋**, then click the name of the prompt.
5. Complete the message, for example with the PR number. Click **Send**.

The prompt goes in at the cursor, or in place of the selected text. Text that is
already in the editor stays. bbflow does not send the prompt until you click **Send**.
Click **＋**, then **Manage prompts…** to open **Prompts**. Click a name to edit
a prompt or rename a group. Click **⋯** to change the order or remove an item. See
[Saved prompts](notes/message-editor.md#saved-prompts) for the rules and limits.

### Group your saved prompts

Groups keep a long list of saved prompts short in the **＋** menu. The menu shows the
prompts without a group first, then one item for each group.

1. Click **Settings**, then **Prompts**. Click **＋ Add group**.
2. Enter a name, for example `Reviews`. Click **Add group**.
3. Click **＋ Add prompt**. The editor selects the group.
4. To move a prompt, click its name, select the new **Group**, and click **Save**.

To use a prompt of a group, click **＋**, then point to the group. Its prompts show at
the right of the menu. Click a prompt. On a phone, tap the group. Its prompts then
replace the menu, and **‹** with the name of the group goes back.

To keep the prompts, select **Top level** or another group and click **Move prompts
and remove group**. To delete them with the group, select the removal option and
click **Remove group and prompts**. An empty group has only **Remove group**.

### Pin a session

You can pin a top-level draft or session. The sidebar lists **Pinned** above the
projects. A draft stays pinned when you start it.

1. In the sidebar, point to the session and click its ⋯ button. On a touch screen, the
   button always shows.
2. Click **Pin**.

The session and its sub-sessions move to the top of **Pinned**. Each pinned session
shows its project or workspace below its title.

With two or more pins, click **⋯** beside **Pinned** and choose **Reorder pinned sessions**.
Drag a handle or use the arrow keys. Click **Done** to save the order across devices.
Sub-sessions move with their parent.

To return a session to its project, click **Unpin** in the session menu. **Pin** and **Unpin** are also in the
**More actions** (⋯) menu of the toolbar. Archive removes the pin. See
[Pinned sessions](notes/sidebar.md#pinned-sessions) for the rules and limits.

## Work in a chat

A chat shows each message that you sent, the work of the agent, and its reply. It has
no terminal. Codex, Claude Code, Antigravity, and Pi have chat.

1. Write the next message in the message editor. If the text overflows, click
   **Expand message** to review it. **Collapse message** returns to the conversation.
   Click **Send** when the message is ready.
2. Read the progress messages as the agent works. They stay visible after the
   turn ends. At the end of the chat, the timer and **Stop** float above the editor.
   When you scroll up, **Stop** moves into the editor. On narrow screens,
   scroll back to the end to see the timer again.
   During a Codex turn, look below the latest output for retries, automatic
   approval reviews and the time since the last update during a pause.
3. Click a group such as **3 tool calls · Read, Edit, Bash** to see the calls and
   thoughts between messages. Running calls stay visible when you close the group.
   The time of a call appears in bold after 5 seconds.
4. After the turn ends, the count below the reply shows tokens for that turn.
   Click the count or the usage icon to open **Details**. **Turn tokens** includes
   cached input. **Thread tokens** shows the total through that turn when available.
   If bbflow cannot determine the turn count for Codex, it shows only the icon
   below the reply. The panel also shows the tool, model, thinking effort,
   permissions, time, and cost when available. **Thread cost** shows the total
   that Claude Code reports through that turn. A cost can differ from your bill.

While the agent works, the editor shows the current tool and its choices.
After the turn ends, click the tool name beside **＋** to change the next turn.
The **Next turn** dialog uses the same tool panel as a draft.
The editor shows your choices as you make them. Click **Done**, press Esc, or click
outside the dialog to return to your message. All three keep your choices.

With the same tool, the agent continues its own conversation. If you close the
dialog with a different tool selected, bbflow adds **Handoff prompt** above your
message so the new agent can read the earlier work. To send without it, click its **×**.

**Message saved** applies to the text, attachments, and handoff prompt. The tool
choice belongs to this tab. After a reload, check the tool beside **＋**. If it can
resume the chat and the message has a handoff prompt, click **Choose tool** for a
handoff or **Remove prompt** to resume. Both actions keep your text and files.
Click **Send** when ready.

A line above the message of a turn names a new tool, for example **Codex · new session
with the handoff prompt**.

Review each permission request in Codex, Claude Code or an ACP chat such as Antigravity.
Expand **Tool request** to inspect the full request when the agent provides arguments.
Select **Allow once** or **Deny**. You can answer in any tab. Only the first answer counts.
For additional Codex permissions, **Allow for this turn** grants the listed access
until the turn ends. **Deny** grants no access.

When Claude Code asks to exit **Plan** mode, **Allow once** lets it start work
for the rest of the turn. Later actions can still require approval.
Choose **Deny** to stay in **Plan** mode.

In Codex, **Ask for approval** allows workspace writes. **Read Only** can ask
you to approve a specific change. Check the command or file changes before you decide.
When Codex resumes, **CLI default** can keep the previous permissions, including
**Full Access**. Choose **Read Only** to limit the next turn.

For a blocked action, see **Denied actions**.
To change the next turn, click **Change permissions** and select **Permissions**.
Check what the agent already did before you send another message.

After the first turn, type `/` in an empty editor to see available commands.
ACP agents supply their commands. Claude Code can offer `/context` and `/usage`.
Select a command or use the arrow keys and Tab. Add arguments if needed, then click **Send**.

Use **＋** to attach an image to a message. See [Turn process](notes/chat.md#turn-process)
for supported files and limits.

When the agent reports a plan, follow its progress under **Plan**.
Open a tool call to see its output and any recorded edits. Expand **Arguments**
to inspect the input. Codex can report changed paths without a patch.

To view an interactive page on your phone, ask the agent to create a
[bbflow artifact](notes/artifacts.md#html-artifacts) and include its link in the reply.
Connect through [Tailscale](REMOTE.md) and tap the link. Reload the page after
the agent updates it. In the Home Screen web app, tap **Back to bbflow** to
return to the home page.

Chat shows Markdown images from the session workspace in progress messages and
replies. Click an image or an image link to open the preview. Click the image
in the preview to change its size. Press Escape or click **Close preview** to
return to the chat.

On a local connection, click an HTML file link in a reply to open the file in
your default browser. The file must be in the session workspace. See the
[file menu limits](notes/workspace.md#file-menu).

To see when you sent a message, hover over it or tap it with a finger or pen.
Click **Copy message** beside the time to copy the full message.
To hide the controls, scroll, tap the message again, or tap outside it.
If you use a keyboard, press Tab to reach **Copy message** and Tab again to move on.
You can leave long messages collapsed. The copy omits attachments and the
prompts that bbflow shows separately.

To copy a command or a block of text from an agent reply, click **Copy block** in
the top right corner of the block. A check mark confirms the copy.

While **Starting** appears, the editor keeps your message. You can click **Stop**.
If bbflow cannot confirm delivery, check the chat and file changes before sending again.

Once the message appears in the chat and the editor unlocks, write a follow-up or
attach a file. Click **Queue** or press Command+Enter or Ctrl+Enter. You can queue
one message. Click **Unqueue** to return it to the editor with its files.

With built-in Codex and Claude Code, click **Send now** on a queued message to add
information to the running turn. The agent can finish its current action before
it reads the message. You can then queue another follow-up.

After a successful turn, bbflow sends the queued message with the same tool and
options, even if you close the page. If the turn fails, the server restarts, or the
agent cannot resume the conversation, check the draft and click **Send** yourself.

To interrupt the agent, click **Stop**. The turn shows **Stopped**.
The editor keeps your draft. If you queued a message, you can edit it and click
**Send** when ready.
Changes the agent already made to files stay. If a turn ends without a result,
check the output and file changes before you retry.

Click **Expand** below a long message you sent to read the full text.
Click **Collapse** to return to the preview.

When the chat is longer than the pane, use the buttons on the right edge above the
editor. In a narrow or short pane, click **Message navigation** to show the buttons.
Scroll, click outside the buttons, or press Escape to close them in this layout.

- Click **Earlier message** to return to the message above the reply you are reading.
  Click again to go to the previous message.
- Click **Later message** to move forward or **Latest output** to go to the end.
- With the chat in focus, press Command+Up or Command+Down to step between messages.
  On other systems, press Ctrl+Shift+Up or Ctrl+Shift+Down.

**Earlier message** loads older turns as needed. You can also click **Earlier turns**
at the top.

A chat has no **Messages** view, because the chat shows your messages. **Changes**,
**Files**, and **Shell** work as in a terminal session. When one of these views
fills the page, click **Chat** to return to the conversation. In search, a result of a chat
has **Show in chat**, which scrolls the chat to the turn of the result. See
[Chat sessions](notes/chat.md#chat-sessions) for the rules and the limits.

### Turn on chat notifications

The same switch covers unread chat replies and requests for input in chats and terminals.

On an iPhone or iPad, use iOS or iPadOS 16.4 or later. Open the
[remote HTTPS address](REMOTE.md) in Safari. Tap **Share**, then **Add to Home Screen**.
Turn on **Open as Web App** if Safari offers it. Open bbflow from the Home Screen.

1. Open **Settings**.
2. Turn on **Chat notifications** and allow notifications when the browser asks.
3. Click **Test** to send a notification to this device immediately. Check the device
   for the notification. If it does not appear, check notification permissions and Focus.

Click a notification to open its session. Connect Tailscale first on a remote device.
To stop notifications, turn off **Chat notifications** at the same address in the same
browser profile or Home Screen app. Use only one local address to avoid duplicate
notifications. If the server changes ports, turn on notifications at the new address.
See [Chat notifications](notes/settings.md#chat-notifications) for the delay and delivery limits.

## See the live sessions on Home

Click the bbflow name in the sidebar to open Home.

- Home lists live sessions across all projects. Click a row to open its session.
- A row shows the project, the tool, and the latest message that you sent.
- **Unsent message** marks a session whose message editor holds a message that you did
  not send.
- **Active chats and recent output** includes sessions that are starting, chat turns in
  progress, and terminals with output in the last 10 seconds. A chat stays here even
  while the agent produces no output.
- **No recent output** means the terminal had no output in that time. The tool can
  still work. **Live** in the selector means the terminal still runs.
- **Last used** measures time since the terminal started or last received your input.
  It does not measure time since the last output.

See [Home](notes/sidebar.md#home) for the rules.

## Check your usage limits

The plan of an agent has usage limits, such as a 5-hour limit and a weekly limit. To
see how much of each limit is left, do these steps:

1. Click **Usage** at the bottom of the sidebar, next to **Settings**.
2. Read the section of each agent. Each limit shows the part that is left and when it
   resets. For Codex, **Manual resets** shows how many resets you have left and
   when they expire, if Codex provides those details.
3. To ask the agents again, click **Check now**.

bbflow shows each plugin tool that is on and has a usage check, such as Codex, Claude
Code, and Antigravity. Pi has no usage check. bbflow hides **Usage** when none of them
is on. It asks each CLI for the limits of your account. Checking sends no prompt, so it
does not use your limits. A limit with less than 20% left is amber, and an empty limit
is red. If a section shows an error, sign in to the agent in a terminal, or set its
**CLI path** in Settings. See [Usage limits](notes/usage.md#usage-limits) for the rules.

Claude Code also reports limits during chat. **As of** shows when bbflow received
each reading. **Last known** means the reading is older or the latest check could
not confirm it. At reset, the 5-hour and weekly account limits show **Unavailable**
until Claude reports them again. Model limits disappear at reset. In terminal
sessions, use **Check now** to refresh the limits.

## Continue with a different agent

Use this procedure after a terminal session ends, for example when an agent reaches a
usage limit. In a chat, see [Work in a chat](#work-in-a-chat). To find an agent with usage left, first [check your usage
limits](#check-your-usage-limits).

While the terminal runs, the message editor shows its tool beside **＋**. When the
latest terminal ends, you can change the tool. The editor shows **Handoff prompt**
at the top.

1. On a phone, tap **✎** to open the message editor.
2. Click the tool name beside **＋** and choose a tool in **New terminal**.
   You can also choose a profile or change **Model**, **Thinking effort**,
   and **Permissions**.
3. Check any required fields, such as **Issue**. For the same tool, bbflow fills in
   the values from the latest terminal. Click **Done**, press Esc, or click outside the
   dialog. The editor keeps your choices.
4. Optional: below **Handoff prompt**, type your next request.
5. Click **Start new terminal**.

bbflow writes a read-only handoff folder with the earlier terminals and messages. Then
it starts the tool. A tool that takes a first message, such as Codex, gets the prompt
and your request when it starts. To change this, see **First message of a session** in
[Add your tools](#add-your-tools). For another tool and for Shell, the message stays in
the editor. Wait until the agent is ready, then click **Send**.

To read the prompt, click **Handoff prompt**. To start without it, click its **×**. To
add it again, click **＋** in the message editor, then **Handoff prompt**.

The prompt gives the new agent a record of the earlier work. It does not restore the
internal state of the earlier agent.

## Fork a session

A fork is a new session that starts with the history of another session. Use it to
continue with a different agent while the first session stays as it is, or to try
another approach in a different folder. The first session can be live.

1. In the sidebar, point to the session and click its ⋯ button. As an alternative, click
   the **More actions** (⋯) button in the toolbar of the session.
2. Click **Fork session**. bbflow opens a draft with the name **Fork of** and the title
   of the session.
3. Click **Next** and select the mode and tool, as in a new session.
4. Under **Workspace**, select where the fork works:
   - **Source workspace** uses the folder of the first session. Both sessions then
     change the same files.
   - **New worktree** makes a new checkout. It has only committed files, so commit the
     changes of the first session that the fork needs.
5. Optional: below **Handoff prompt** in the message editor, type your next request.
6. Click **Start terminal**. bbflow writes a read-only handoff folder with the terminals
   and the messages of the first session up to the fork. Then it starts the tool.

A plugin tool that takes a first message, such as Codex, gets the prompt when it starts.
To change this, see **First message of a session** in [Add your tools](#add-your-tools).
With **Keep in the message editor**, and for Shell, the prompt stays in the message
editor. Wait until the agent is ready, then click **Send**.

The draft gets **Handoff prompt** at the top of the message editor. To start without
the prompt, click its **×**.

The fork has the history of the first session only up to the time of step 2. Later work
of the first session is not part of the fork. The prompt gives the new agent a record of
the earlier work. It does not copy the internal state of the first agent. See
[Session forks](notes/forks.md#session-forks) for the rules and the limits.

## Search the history

Click **Search history** in the toolbar or press Command+Shift+F on macOS.
On other systems, press Ctrl+Shift+F. **Search this chat**
finds recorded replies and tool activity. **Search recorded output** also covers terminal
output when the scope includes terminal sessions. bbflow does not record the **Shell** view.

1. Enter the text, and select where to search: **This session**, the project, or **All
   sessions**.
2. Click **Show in chat** to highlight the matching turn. For a terminal result, click
   **Show in terminal**. The terminal scrolls to the row, and the list
   stays. A result of another terminal or session opens that terminal first.
3. To see the next result, click its **Show in terminal**. In the search field, press
   Down to go to the first result. Press Up and Down to move between the results.

If the terminal no longer shows the row, the result shows the recorded rows around it.

In a narrow window, the list takes the place of the session. **Show in terminal** shows
the session. To return to the list, click the search icon.

The search stays while you change sessions. **This session** follows the session that
you select.

After the update that adds this search, bbflow reads the earlier terminals one time.
The status line tells you while some of them are not ready.

`bbflow query` reads the history with read-only SQL. An agent can run `bbflow skill search` to
learn these queries. See [COMMANDS.md](COMMANDS.md).

### Ask an agent to search

1. Click **＋** in the message editor and choose **Search prompt**. This selects
   **Chat** in a draft. An existing chat or terminal keeps its mode.
   To open a new chat draft with the prompt, click **⋯** beside a project and choose **Smart search**.
2. Check the project beside **Search prompt**. Choose **All projects** to include
   other projects and standalone sessions. The agent may read private history in that scope.
3. Click **Search prompt** to read the instructions. Click **×** to remove them
   without losing your question or files.
4. Write your question and send the message, or choose **Queue** during a chat turn.
   In a draft, click **Next**, check the chat tool and click **Start chat**.

The agent needs permission to run the [search command](COMMANDS.md#search-history)
and reach the local server. See [Smart search](notes/search.md#smart-search) for limits.

## Use bbflow from another device

Remote access from another device, such as a phone, is off by default. It works through
Tailscale Serve. See [Remote access with Tailscale Serve](REMOTE.md) for the setup.

## Update bbflow

A dot on **Settings** at the bottom of the sidebar tells you that a new version of
bbflow is available. A red dot tells you that an update failed. To update from the web
UI, do these steps:

1. Click **Settings**. Settings opens at **Updates**.
2. Optional: to ask GitHub for the latest release now, click **Check now**.
3. Click the button that the card shows. The dialog names the live sessions that the
   restart stops.
   - **Update…** is for a new version that bbflow must download.
   - **Restart…** is for a version that the executable already has. Another instance
     of bbflow can install it.
4. Click **Update and restart**, or **Restart**.

While **Check for updates daily** is on, the server asks GitHub for the
latest release at its start and once a day. **Check now** asks at once, also when the
setting is off. bbflow updates only after you confirm.

**Check now** also checks plugins that provide updates. Each plugin has one row
for all its tools. Click **Update…** in that row and confirm the version. A
plugin update leaves the server and live sessions running. If a plugin needs
another API version, the card shows a warning and keeps the installed version.

Before you update bbflow, read any plugin compatibility warning. You can still
update bbflow. If the release lacks compatibility information, check with the
plugin author.

An update downloads and verifies the new version while the server continues. Then it
replaces the executable and restarts the server. A restart only restarts the server.
The restart ends the live sessions. Their recorded history stays. Open tabs normally reload
when the new server starts, unless they have unsaved edits.

When you upgrade from a version before the switch to Connect RPC, reload each
old tab manually once. Copy any unsaved text and note unsaved settings before
reloading. If the address changed, run `bbflow ui` to open the new address.

If the dot is red, the card shows the version of the failed update and the reason. If
the card also shows **Update…** or **Restart…**, you can try again. If it shows neither
button, bbflow knows no newer version now. To check again, click **Check now**.

To find the instance directory, read the path below the version in the **Updates** card.

See [Update from the web UI](notes/install-update.md#update-from-the-web-ui) for the rules, and
[Update bbflow](COMMANDS.md#update-bbflow) for the `bbflow update` command.

## Tips

- **Keep more output for the handoff.** Run agents in the normal screen. A program that
  uses the alternate screen leaves only its last screen in the handoff transcript. For
  Codex, use `codex --no-alt-screen`. For Claude Code, keep the fullscreen renderer off.
  A long session can still exceed the scrollback of its terminal. The handoff transcript
  then omits the oldest rows. The original recording keeps them. See the limits of
  [Continue in a new terminal](notes/continue.md#continue-in-a-new-terminal).
- **Resize the panes.** Drag the edge of the sidebar, of the workspace pane, or of the
  file list. When an edge has the focus, press Left or Right to resize. Double-click
  the edge of the sidebar or of the file list to reset its width.
- **Share a tool set.** To share a tool set with a team, write a setup script with
  `bbflow plugin add` and `bbflow settings set`. See
  [Manage plugins](COMMANDS.md#manage-plugins).

## Your data

See [Privacy](../README.md#privacy) in the README for what bbflow records and sends.

- The installed release keeps all durable bbflow data in `~/.bbflow/history.sqlite`.
  Workspace files and agent credentials stay outside this database.
- The server listens only on loopback, `127.0.0.1` and `::1`, and uses no
  authentication token. It does not protect the data from other processes that run as
  you.
- Backup and restore are not available. A copy of `history.sqlite` alone can miss
  committed data while the server runs.
- The server upgrades the database automatically when it starts. See
  [database upgrades](notes/storage.md#database-upgrades).
- After a terminal ends, the server compresses its recording and keeps every byte. The
  first start after the upgrade compresses the earlier terminals, so it can take up to
  about one minute. See [compacted terminals](notes/storage.md#compacted-terminals).

See [Data handling](notes/storage.md#data-handling) for the exact rules.
