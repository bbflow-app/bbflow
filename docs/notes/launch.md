# First message, preparation, start, and worktrees

## Message at the start

A start can give the message of the message editor to the agent as its first message.
A plugin tool whose plugin takes a first message saves this choice as `firstMessage`.
With `argument`, the default, the start gives the message to the agent. With `manual`
(**Keep in the message editor**), the message stays in the editor for the user to send.
Shell and other plugins always keep the message in the editor. The choice applies also
to a tool that is off, which an earlier draft can keep. A chat turn always passes its
message, so the choice does not apply to chat sessions.

The manifest of the plugin decides how the agent gets the message:

| Manifest | Label of `argument` | Delivery |
| --- | --- | --- |
| `terminal.message` | **Pass in the startup command** | The start adds the message to the command as the prompt argument of the agent. |
| A startup step with `{message}` | **Send at the prompt of the CLI** | The step types the message when the CLI shows the prompt of the step. See [Message of a startup step](#message-of-a-startup-step). |

Without such a step, bbflow never sends the message by itself after the start. A start
with an empty editor sends nothing. **Start new terminal** in an ended session follows
the same rules. See [Bar of a new terminal](continue.md#bar-of-a-new-terminal).

For a nonempty editor, both terminal start controls indicate when the message
stays in the editor or waits for a CLI prompt. They also indicate the
[Antigravity trust option](tools.md#tool-types-and-models) for a managed worktree.
The note follows the choices in the form. It does not establish delivery or trust.

A message in the startup command has these rules:

- The server writes the message to `start-message/SESSION.txt` in the instance
  directory, where `SESSION` is the session ID. Only the user can read the file. The
  message is the text of the editor, then the path of each attached file in single
  quotes on its own line, as for **Send**.
- The command ends with `-- "$(cat 'FILE')"` for the style `positional-after-dash`
  (Codex, Claude Code, and Pi), or with `FLAG="$(cat 'FILE')"` for `flag-equals`
  (Antigravity with `--prompt-interactive`, or an external plugin). Thus the command
  stays one short line, and the message is not in the history of the shell.
- The shell gives the contents to the agent as one argument, without a second parse.
  Thus quotes, `$`, backticks, and line breaks stay as they are. `--` keeps a message
  that starts with `-` from the options. Antigravity has no `--`, so `=` attaches the
  message to its option.
- The server removes the file when the terminal ends, and all message files at its
  start.

The archive records a start with a message in its command as a send of the message
editor:

- The start names the draft revision that the view shows. The server starts the session
  only when that revision is the latest draft, has text or a file, is not pending, and
  has no terminal control character that [Send](message-editor.md#send) refuses. A failed check keeps
  the draft.
- The editor is off from the click, as during a send. A draft that another view saves
  then does not replace the message. A send from another view stops the start.
- After the terminal starts and before the command goes to the PTY, the server saves the
  draft as pending. After the PTY accepts the command, the server saves the clear draft.
  The message is then a confirmed entry of the [sent messages](message-editor.md#sent-messages), and the
  [first message](titles.md#first-message) for an automatic title. A failed write leaves the
  draft pending, because the delivery is not known.
- A later draft of another view stays. The pending revision directly follows it. The
  server saves the clear draft only directly after the pending revision, and the later
  draft again only directly after the clear draft. When a view unlocks the pending draft
  and saves its own draft first, the message is **Not confirmed**. See [First
  message](../PROTOCOL.md#first-message).

## Message of a startup step

A [startup step](../PLUGIN.md#startup-steps) with `{message}` types the first message at a
prompt of the CLI, some time after the start. The start checks the draft revision as
for a message in the startup command. The draft stays in the editor until the step
runs, and the editor stays on.

- The step sends only the revision that the start named. A later draft of a view stops
  the steps, and that draft stays.
- The archive records the send as [Send](message-editor.md#send) does. The server saves the draft as
  pending before it writes the input. It saves the clear draft after the PTY accepts
  the input. The message is then a confirmed entry of the
  [sent messages](message-editor.md#sent-messages), and the [first message](titles.md#first-message) for an
  automatic title.
- A failed write leaves the draft pending, because the delivery is not known.
- The server never sends the message a second time, also after a stop of the steps or
  a server restart.
- A view that shows the terminal while the steps run shows that the message waits, and
  the cause of a stop. See [Startup steps](../PROTOCOL.md#startup-steps) for the views
  that join later.

## Limits of the message at the start

- These limits apply to a message in the startup command. A message of a startup step
  has the limits of [Send](message-editor.md#send) and the
  [limits of startup steps](../PLUGIN.md#limits-of-startup-steps).
- The shell of the session must accept `"$(command)"`, as sh, bash, zsh, and fish 3.4
  do. In another shell, the agent gets no message, but the message is in the sent
  messages. For such a shell, select **Keep in the message editor**.
- The shell removes the line breaks at the end of the message.
- A draft has at most 64 KiB of text. macOS allows 1 MiB for all arguments and the
  environment of a program. Linux allows 128 KiB for one argument.
- The agent reads the message as typed input, so a message that starts with `/` is a
  command of the agent. The agent shows its own startup questions first.
- Antigravity 1.5.24 refuses a message that is exactly one of its options, such as
  `--version`, and starts no session.
- Pi 1.8.0 reads an argument that starts with `@` as a file to include, also after
  `--`. When no such file exists, Pi exits.
- A program that lists the processes with their arguments, such as `ps`, can show the
  message while the agent runs. To avoid this, select **Keep in the message editor**.
- The prompt arguments come from the help of Claude Code 2.1.336, Codex 0.172.0,
  Antigravity 1.5.24, and Pi 1.8.0. A later version can change them. bbflow cannot
  detect that a CLI ignored or rejected the message.
- After a server that stopped without a normal end, a message file stays until the next
  server start.
- A side terminal takes no message.

## Preparation

The server copies the defaults, including the [session mode](chat.md#session-mode), when
it creates a preparation. Non-Git folders do not
enable the worktree default. The preparation keeps its project, its workspace, and its
tool name and command, also after a later change or removal of the tool. Only Settings
edits a startup command. A newly selected tool gives its current name, type, and
command, and the view selects the choices of its default profile. See
[Preparation](../PROTOCOL.md#preparation) for the save rules.

- A draft keeps a choice that its plugin no longer accepts, and it shows that choice so
  that the user can change it. While the plugin is missing or has no sessions, or the
  preview of the command fails, the draft shows the reason, and Start is off. The
  [tool options dialog](continue.md#bar-of-a-new-terminal) has the same rule.
- A project can have multiple drafts. Its **＋** button always creates a new one. Each draft
  keeps its own name, tool snapshot, worktree choices, message, and attachments across
  views and server restarts. A sub-session draft has its own workspace choices. See
  [Session families](sidebar.md#session-families).
- Launch settings use optimistic revisions, separately from message revisions. A
  conflict keeps the local edits and reports an error. Message drafts sync between
  views. See [Message editor](message-editor.md#message-editor). Unsent edits warn before unload.

## Start

Start claims the saved revision before it creates files or a process. Duplicate starts
and edits to a claimed preparation fail. Reopening or reconnecting never resubmits the
startup command. A failed preflight check keeps the preparation editable. The server
preserves an uncertain checkout or launch and marks it interrupted. It does not retry
it, also after a server restart.

Start creates an interactive shell and records the configured command as input before
it writes the command once to the PTY. The shell remains after an ordinary command
exits. Shell startup files that read or discard standard input can affect queued input.
bbflow does not detect prompt readiness or retry this input.

After the command, the server runs the [startup steps](../PLUGIN.md#startup-steps) of the
plugin, when its manifest has them. A step waits for output that the manifest names,
then types one value of the start. The server records each typed line as input before
the write, and it never writes a line again.

## Managed worktrees

The server uses the installed Git executable to detect repositories, including linked
worktrees and repository subfolders. A worktree needs an existing commit. bbflow rejects
repositories and bases that contain submodules.

## Base and fetch

The chosen base, HEAD by default, resolves to a commit at Start. HEAD, local branches,
tags, commit IDs, and expressions such as `origin/main~1` resolve locally. For a
remote-tracking branch, such as `origin/main`, Start first fetches only that branch, so
that the checkout starts from the current remote commit. The fetch updates only that
tracking ref. Other tracking refs, local branches, tags, and `FETCH_HEAD` do not change.

- The `remote.<name>.fetch` refspecs select the remote branch that a tracking ref
  copies, also for a tracking ref that does not exist yet. The most specific destination
  wins, and a negative refspec excludes a branch. bbflow adds no refspec, so a
  single-branch clone fails early for another branch. To map a branch, add a refspec,
  for example with `git remote set-branches --add origin feature`.
- When no refspec maps to an existing tracking ref, or two remotes map it equally,
  bbflow does not fetch. The launch then uses the local ref and shows a start warning.
- The fetch runs before the launch lock, so a slow remote does not delay other
  launches. It stops after 15 seconds, or at a server stop, with Git and its transport
  helpers, such as `ssh`. Until the session message, the starting view gets a `running`
  status every 5 seconds, so that the browser keeps waiting.
- Git runs without a terminal, with `GIT_ASKPASS=false` and `SSH_ASKPASS_REQUIRE=never`,
  so it shows no credential prompts. Credential helpers and SSH agents still work. A
  remote that needs a typed password or passphrase fails.
- When the fetch fails and a local copy of the branch exists, the launch uses that copy.
  The starting view then shows a start warning with the Git error and the commit of the
  worktree. bbflow does not record this warning. See [Page messages](web-client.md#page-messages).
  Without a local copy, Start fails, and the preparation stays editable.

## Checkout

bbflow creates a fresh branch and a checkout under
`<instance>/worktrees/YYYYMMDD-HHMMSS-XXXXXXXX`, with the UTC time and a random suffix.
The user names the branch, or bbflow generates `bbflow/TIMESTAMP-SUFFIX`. A project in a
repository subfolder launches in the same subfolder of the checkout. A missing or
escaping subfolder fails the launch, and bbflow keeps the checkout for inspection and
explicit cleanup.

SQLite records the checkout path, the repository, the requested base, the resolved
commit, the creation branch, and the lifecycle state. Sessions keep their actual launch
paths. The [session toolbar](status.md#session-toolbar) shows the creation branch.

Only committed files are checked out. bbflow does not copy uncommitted changes,
untracked or ignored files, dependencies, or local environment files. Worktree files
stay outside SQLite. Git worktrees share the repository metadata. They give independent
working files, but they are not a security sandbox.

## Worktree removal

Closing views, stopping sessions, and removing projects keep worktrees. **Remove
worktree** refuses a workspace of a live bbflow session, or one that overlaps it. It
also refuses a detached HEAD, a replaced repository, and modified, untracked, or ignored
files. It uses Git removal without force, and it keeps the branch and all session
history. bbflow does not coordinate external processes and edits outside bbflow. Git
manages its locks and linked-worktree metadata. Missing or moved repositories cause
explicit errors.
