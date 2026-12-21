# Client/server protocol

The browser and the CLI use the Connect service `bbflow.v1.WorkspaceService`.
The [Protobuf definitions](#source-files) give the fields and types of each RPC.
See [COMMANDS.md](COMMANDS.md) for user commands and [SPEC.md](SPEC.md) for storage
and runtime behavior.

## Transport

The CLI reads the port from `<instance>/server.json` and connects to
`http://127.0.0.1:PORT`. The browser uses the page origin. See
[port selection](SPEC.md#port-selection) and [browser access](#browser-access).

- A unary RPC uses HTTP POST at `/bbflow.v1.WorkspaceService/METHOD`.
  The clients use binary Protobuf. Connect also accepts ProtoJSON.
- Connect carries bidirectional RPCs over WebSocket at `/bbflow.v1.WorkspaceService/METHOD`.
  Each terminal or subscription uses `View`. Each file uses [`Upload`](#uploads).
- Messages have a 16 MiB limit.
  Protobuf carries input and frame data as bytes.
  ProtoJSON uses base64 for bytes and decimal strings for 64-bit integers.
  The server replaces invalid UTF-8 in outgoing text with U+FFFD. This leaves
  the archived data and the bytes of terminal frames unchanged.
- HTTP also serves the embedded web UI and the [artifact viewer](#artifact-viewer).

## Connections and requests

### Greeting

The CLI calls `GetServerInfo` on the TCP connection that will carry the unary
operation. The reported `dataDir` must match the canonical selected directory.
The `protocol`, `instance`, `pid`, and `port` must match `server.json`.
The CLI rejects redirects and never opens another connection for the verified call.

`GetServerInfo` needs no identity headers. All other unary requests carry
`Bbflow-Protocol: bbflow/90` and `Bbflow-Instance` with the verified instance ID.
A missing or mismatched header returns HTTP 409 with Connect code `aborted`
before dispatch. A browser uses the instance ID from [client configuration](#client-configuration).

A `View` sends a `server` event first. The client verifies its `ServerInfo` before it
sends the opening `Control`. That control selects one operation and supplies `protocol`
and `instance` within five seconds. The server checks both before it opens the view.

### Health check and shutdown

A health check verifies the identity and closes the connection. A stop verifies it
again and calls `Stop` with the expected `instance`. Require `stopping` to be true.
Wait for the archive lock before starting a replacement. Never kill a stored PID.
The menu companion verifies the original identity even if `server.json` changes.

The CLI can identify and stop a server that uses a different protocol version.
For protocols 69 through 87, it reads the greeting from `GET /client-config`
on the same connection. The CLI sends the verified server protocol for `Stop`.
Other operations require the current protocol.

Servers before protocol 69 lack the Connect `Stop` RPC. Use the previous executable
to stop them before upgrading. If the new executable is already installed,
follow the [recovery steps](COMMANDS.md#update-bbflow).

### Request

For example, read projects with the instance ID from a verified server. This example
uses the Connect JSON encoding.

```sh
curl --fail-with-body "http://127.0.0.1:$PORT/bbflow.v1.WorkspaceService/ProjectList" \
  -H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' \
  -H 'Bbflow-Protocol: bbflow/90' -H "Bbflow-Instance: $INSTANCE" --data '{}'
```

### Replies and retries

Each unary call has its own response, deadline, and cancellation. A failed RPC
returns a Connect error. A terminal can also report an error in a view event.
Canceling a read stops its work. A command that has started can finish after a
disconnect. The client never resends a command or input after a lost reply.
Read `session-list` before creating another draft. Check `session-config` and
reattach after an uncertain start.

## Operations

The tables use the operation names of the application. A unary RPC capitalizes each
word and drops the hyphens. For example, `project-list` calls `ProjectList`.
A `View` stream selects the lower camel case field of `Control.body`, such as
`sessionStart` or `statusWatch`. Event names follow the same rule in `Event.body`.
The lists of `project-list` and `session-terminals` use the fields `projects` and
`terminals`. Each row of `query` holds a JSON array in bytes to preserve SQL types,
nulls, and 64-bit integers.

### Server operations

| Operation | Purpose |
| --- | --- |
| `get-server-info` | Return `ServerInfo` for the [greeting](#greeting). The request has no fields. |
| `stop` | Stop the server. Send the `instance` of the verified greeting. The reply has `stopping`, and then the server shuts down. |
| `update-check` | Start a [release check](SPEC.md#release-check) at once, also while the daily check setting is off. The reply has `checking`. A running check answers the request. The status watch sends the result. The server rejects a check if neither bbflow nor any plugin supports it. |
| `update-start` | Install the [release offer](#release-check-state) that the user confirmed. Send its `available` version as `version`, and its `revision`. The reply has `updating`. The server installs the release in the background and then restarts, which ends all live sessions. With `pluginId`, the server updates just that plugin without a restart. It rejects another version, an earlier revision, and a second update. |
| `query` | Run the read-only SQL of `sql`. The reply has `columns`, `rows`, and `truncated`. |
| `storage-report` | Read the [storage report](SPEC.md#storage-report): database facts, `total`, `columns`, session counts, and the `kinds`, `days`, `projects`, and `sessions` lists. `sessions` has only the largest sessions. The other lists have one entry for each kind, day, or project. Each usage has `compacted`, the part in the blocks of compacted terminals. Above 16 MiB, the reply is an `error`. Closing the connection cancels the read. |
| `status-watch` | Stream the [session status](#session-status) of each live terminal and the [release check state](#release-check-state). |

### Project operations

| Operation | Purpose |
| --- | --- |
| `project-list` | List the projects in the saved sidebar order. |
| `project-add` | Add a project for a `workspace`, with an optional `name`. See [Projects](#projects). |
| `project-edit` | Update the `name` or `workspace` of a `project`, or both. See [Projects](#projects). |
| `project-reorder` | Send all project IDs in `projects` in the new order. The reply has `edited`. |
| `project-remove` | Remove a project. Its sessions become standalone. |
| `workspace-inspect` | Read the Git availability, root, `HEAD`, and branch of a `workspace`, or the reason. |

### Session operations

| Operation | Purpose |
| --- | --- |
| `project-draft` | Create a new draft with the saved defaults, in a `project` or in the family of a `parent` session. It starts no process. See [New sessions](#new-sessions). |
| `session-fork` | Create the draft of a [fork](#forks) of a session, with the saved defaults. It starts no process and writes no files. |
| `session-config` | Read a session with its derived [`status`](#session-status), or save its `preparation` and `name`. See [Preparation](#preparation). |
| `session-start` | Start a terminal draft with its preparation `revision`, and then stream its terminal. A launch is claimed once. With `message`, the startup command or a startup step passes that draft revision as the [first message](#first-message). While the server fetches the base and creates the worktree, a `status` of `running` comes every 5 seconds before `session`. |
| `session-resume` | Join the live terminal, or read the recorded history. With `run`, join only that run or read its recorded history. For a live view, `screenOnly: true` omits scrollback, mouse tracking, and focus reports from the rendered frames. See [Ended sessions](#ended-sessions). It rejects a chat session, which has no terminal. |
| `session-stop` | Stop a terminal, chat turn or idle ACP agent. See [Session stop](#session-stop). |
| `session-rename` | Set the user title. An empty `name` removes it. |
| `session-list` | List sessions by group and by family. See [Session list](#session-list). |
| `session-archive` | Archive or restore a family. See [Session archive](#session-archive). |
| `session-pin` | Pin or unpin a top-level session. See [Session pins](#session-pins). |
| `session-reorder-pins` | Send all pinned top-level session IDs in `sessions` in the new order. The reply has `edited`. |
| `worktree-remove` | Remove the managed worktree of a session. It keeps the branch and the history. See [Managed worktrees](#managed-worktrees). |
| `session-terminals` | List the terminals of a session in start order. See [session-terminals](#session-terminals). |
| `artifact-create` | Save the `html` bytes for `session` and return the viewer `url`. |
| `artifact-update` | Replace the `html` bytes for `id` in the same `session` and return the viewer `url`. |
| `chat-start` | Start a chat draft with its preparation `revision` and the first turn. See [chat-start and chat-send](#chat-start-and-chat-send). |
| `chat-permission` | Answer a live request. See [chat-permission](#chat-permission). |
| `chat-send` | Start the next turn of an ended chat. See [chat-start and chat-send](#chat-start-and-chat-send). |
| `input-viewed` | Send `session` and the `wait` ID from [status-watch](#status-watch) when the web view shows the prompt. A matching wait returns `viewed: true` and cancels its pending alert. |
| `chat-viewed` | Report the visible result of `run` in `session`. The server cancels a pending [chat notification](SPEC.md#chat-notifications) for that turn and returns `viewed`. |
| `chat-queue` | Queue or unqueue the current draft for a running chat turn. See [chat-queue](#chat-queue). |
| `chat-turns` | List the turns of a chat session in start order, with their derived steps and replies. See [chat-turns](#chat-turns). |
| `session-handoff` | Read the handoff `folder`, `prompt`, `alternatePrompt`, `available`, `offer`, and `resume` of a session. It writes no files and starts no process. See [Handoff folder](#handoff-folder). |
| `session-continue` | Write the handoff folder, start one new terminal in an ended terminal session, and stream it. See [session-continue](#session-continue). |

### History operations

| Operation | Purpose |
| --- | --- |
| `history-search` | Find literal text in the rows that the terminals showed. See [Recorded-output search](#recorded-output-search). |
| `history-context` | Read the rows around a match. |

### Workspace operations

| Operation | Purpose |
| --- | --- |
| `workspace-bases` | List branches and the saved diff base of a session. |
| `workspace-base-set` | Save or clear the diff base of a session. |
| `workspace-changes` | List the changed files and the commits of the session workspace. See [Workspace changes](#workspace-changes). |
| `workspace-files` | List the paths of the session workspace. |
| `workspace-folders` | List the entries of folders of the session workspace. |
| `workspace-file` | Read both sides of one file. |
| `workspace-open` | Open an HTML file of the session workspace in the default browser. |
| `workspace-reveal` | Show an entry of the session workspace in Finder. |

### Message editor operations

| Operation | Purpose |
| --- | --- |
| `upload` | Stream one file for a session and return its `Attachment`. See [Uploads](#uploads). |
| `composer-draft` | Read or save the draft of a session. See [Drafts and file references](#drafts-and-file-references). |
| `composer-watch` | Stream the latest draft, and then each newer saved draft. |
| `composer-handoff` | Put the offered handoff prompt at the top of the draft revision that the view shows, and return the latest draft. See [composer-handoff](#composer-handoff). |
| `composer-sent` | List the messages that the message editor sent, newest first, at most 20 in a reply. |

### Settings and title operations

| Operation | Purpose |
| --- | --- |
| `push-key` | Get the VAPID `publicKey` for this instance. The first request creates the key pair. |
| `push-status` | Return `enabled` for the browser subscription at `endpoint`. |
| `push-subscribe` | Save the browser's HTTPS `endpoint` and its base64url keys `auth` and `p256dh`. Return `enabled`. |
| `push-unsubscribe` | Remove the subscription at `endpoint` and return `enabled` as false. |
| `push-test` | Send a test to the active subscription at `endpoint` immediately. Return `accepted` when the push service accepts the request. |
| `settings-get` | Read the saved settings and their revision. See [Settings and prepared launches](#settings-and-prepared-launches). |
| `settings-save` | Save the settings with the current revision. It keeps the saved `titleTool`, `titleModel`, `titleEffort`, and `plugins`. |
| `plugin-list` | List the descriptors of all active built-in and external plugins. See [Plugins and command preview](#plugins-and-command-preview). |
| `plugin-check` | Check a manifest as `plugin-add` does. It saves nothing. |
| `plugin-add` | Install or update an external plugin without a server restart. |
| `plugin-remove` | Remove an external plugin and its plugin tool. |
| `tool-preview` | Build the exact startup, chat, or title command with the command builder of the server. |
| `tool-check` | Report in `installed` the plugin IDs whose [program](SPEC.md#tool-program) the server finds, such as `{"codex": true}`. It finds only the CLI. |
| `tool-models` | Read the model list of an active plugin. See [Model lists and usage limits](#model-lists-and-usage-limits). |
| `tool-usage` | Read the last usage check of an active plugin. |
| `title-tools` | List the title tools of the built-in and installed external plugins, and the `sample` message of a title test. The `command` of a tool has the default model and the [program](SPEC.md#tool-program) of its plugin. |
| `title-test` | Run a title tool once with the sample message. It saves nothing. |
| `title-tool-set` | Test and save a title tool. See [Title tool change](#title-tool-change). |

### Side terminal operations

| Operation | Purpose |
| --- | --- |
| `side-terminal-open` | Join the live [side terminal](#side-terminals) of a session, or start a shell when there is none. Then stream it. |
| `side-terminal-resume` | Join the live side terminal. Without one, or when the live shell has another ID than `shell`, the reply is `session` without `active`, and then `history-end`. It starts no process. |
| `side-terminal-stop` | Stop the live side terminal. `stopped` is false when there is none, or when the live shell has another ID than `shell`. |

## Sessions and projects

A session belongs to a project, or it is standalone. A new session is first a draft.
`project-draft` creates it, `session-config` configures it, and `session-start` starts
it. Clients supply no shell settings or environment.

A terminal `size` has 2–512 columns and 1–256 rows. Show `title`, the title that the
user set, or else `autoTitle`. See [session titles](SPEC.md#session-titles).

### Projects

A project has a stable ID, a unique canonical workspace path, and a unique name.
The server trims the name and accepts 1–200 characters without control characters.
Name comparisons ignore case for ASCII letters. `workspace` accepts
only an absolute path, `~`, or `~/path`, with the `HOME` of the server, and it must name
an existing folder.

`project-edit` saves the supplied fields together and keeps omitted fields. It checks
the folder only when the request includes `workspace`. Existing sessions and drafts
keep their `projectId` and `workspace`.

`project-reorder` saves the order in one transaction. Each saved project ID must
appear exactly once. The server rejects missing, unknown, or repeated IDs.

Removing a project keeps its sessions, drafts, running processes, and saved `workspace`
paths. Only their `projectId` becomes empty.

### New sessions

- A project draft uses the workspace of its project. An unknown project fails before the
  draft exists, and a missing folder fails the creation or the launch.
- With `parent`, `project-draft` makes a sub-session draft of the top-level session of
  that family, in its project. The parent of a sub-session does not change.
- The request fails for a missing session, a family without a saved project, and an
  archived parent.
- A sub-session draft without a worktree starts in the current workspace of its parent,
  and its start fails until the first terminal of the parent started.

### Forks

`session-fork` makes the draft of a fork of a session, its source, as a top-level
session in the project of the source. Its `forkSource` is the ID of the source. Its
`forkCutoff` is the sequence of the latest archive event at the request, and the fork
inherits the events of the source up to it. Neither value changes. Other sessions have
an empty `forkSource` and the `forkCutoff` 0. See
[Session forks](SPEC.md#session-forks).

The request fails, and creates no draft, for a missing session, a session without a
terminal, an archived session, and a session without a saved project. Each request
creates a new draft, so do not send it again only because a reply was lost. A draft
without a worktree starts in the current workspace of the source, and its start fails
when that folder no longer exists. `session-start` of the draft writes the
[handoff folder](#handoff-folder) before the process starts. The start event of the run
records `handoff`, without `continues`.

### Session list

A family consists of a top-level session and its sub-sessions. It counts once in
one group. Outside Archived, the server places a family in the first group that
applies to its top-level session.

- A pinned session, including a draft, belongs to **Pinned** (key `pinned`).
- A session with a saved project belongs to that project (keyed by project ID).
- Other sessions belong to **Standalone** (key `""`).

Archived uses only the project and Standalone groups.

A `session-list` request has these fields:

| Field | Rules |
| --- | --- |
| `groups` | The group keys. Required. |
| `limit` | The number of families for each group. The default is 10. `limit` times the number of groups is at most 100. |
| `offset` | The number of first families of the group to skip. The default is 0. It needs exactly one group. |
| `session` | A session whose family a reply without `offset` includes outside its group limit, when the session belongs to the collection and a listed group. Not allowed with `offset`. |
| `archived` | The archive collection. The default is false. The archive collection ignores pins. |

The reply follows these rules:

- The server selects the requested collection, orders the families, and applies the
  group limits. The reply includes drafts.
- A reply holds at most 100 families, or 101 with an included family. A client reads
  more groups or more families in more requests.
- `totals` maps each group in the reply to its family count before pagination.
- `more` lists the keys of groups with more families after the listed ones.
- `sessions` keeps the order of all listed families together. Each family lists its
  top-level session first, then all its sub-sessions in the collection in creation order.
  When the top-level session belongs to the other collection, it has `context: true`.
- Separate replies can see a different recency. Thus a client that joins windows must
  drop repeated families.
- A result above the 16 MiB message limit is an `error`.

### Session order

`session-list` orders families by [recency](SPEC.md#recency), newest first.
The latest member in the collection sets the recency of the family.
The Pinned group uses its saved order. The server applies this
order before pagination. The `updated` field carries the recency of each session.
For a draft, it holds the creation time. See
[session list order](SPEC.md#session-list-order) for equal times.

### Session archive

`session-archive` changes only the visibility. It keeps all records and files, and the
run and preparation state. It shares the launch lock with `session-start`, and it
rejects live sessions and unfinished launch claims.

Archive of a top-level session also archives its sub-sessions. It fails with no change
unless `members` lists exactly the sub-sessions that are not archived. A sub-session has
none, and a missing or empty list confirms none. Archive removes the pin of each
archived session.

Restore of a top-level session also restores its archived sub-sessions, and restore of a
sub-session also restores its archived parent. Restore starts no process and pins no
session again. An archived draft stays editable, but `session-start` rejects it until it
is restored. Direct reads, composer operations, and read-only SQL can still read
archived data.

### Session stop

The optional `run` limits the stop to that run of `session`. If it already ended,
the server leaves any idle ACP agent or later run alone and returns `stopped: false`.
Do not combine `run` with `members`.

Without `members`, the request selects `session`. With `members`, it selects only
the sessions in `members.ids`. An empty list selects none. The session must be a
top-level session, and each member must be that session or one of its sub-sessions.
Otherwise the request fails and nothing stops.

Without `run`, the server also closes idle ACP connections in the selected sessions.
`stopped` is true when the request ended at least one terminal, chat turn or idle ACP
agent. The server waits up to 10 seconds for the running turns and terminals to end.
On timeout the request fails. Any processes that ended stay ended.
A stop leaves [side terminals](#side-terminals) running.

### Session pins

With `pinned: true`, `session-pin` accepts a top-level draft or started session.
It rejects a new pin on a sub-session or an archived session. A new pin puts the
family first in the Pinned group. Starting a draft or pinning it again keeps the
original pin time and position. An unpin of a session without a pin changes nothing.

`session-reorder-pins` saves the order in one transaction. Each currently pinned
top-level session ID must appear exactly once. The server rejects any other ID.
If the set of pins changes, refresh the list before trying again.

At most 20 sessions have a pin, and a further pin fails with no change. Thus a
`session-list` request with the group `pinned` and `limit` 20 lists the whole group. The
server does not notify other views. See [Pinned sessions](SPEC.md#pinned-sessions).

## Recorded-output search

`history-search` finds literal text in the rows that the terminals showed, and
`history-context` reads the rows around one match. Both read the
[row log](SPEC.md#row-log) and the screen of each live terminal, through a separate
read-only SQLite connection. They change no schema, events, or live terminal state. See
[History search](SPEC.md#history-search) for the matching, the pages, and the limits.

Render the returned text as plain text. It can contain markup and historical
instructions, and it is derived output, not an exact transcript.

### Search

- `scope` is `session` (the default), `project`, or `all`. The session and project
  scopes need their ID. An unknown project ID returns an error. All scopes include archived sessions.
- The query is literal text of 1–256 Unicode characters. Case-insensitive matching uses
  simple Unicode folding. SQL patterns and regular expressions have no special meaning.
- Results follow the terminals in start order, and the rows of each terminal from the
  oldest row. A line is a row and the wrapped rows that continue it. A line gives at
  most one match, at its first occurrence. A match never crosses a line break, a run, or
  a session.
- Each match has two rows on each side. The `row` of its anchor is the row where the
  match starts, in the row log of its run. `offset` counts Unicode characters within
  that row.
- `chat` is true for a match in a turn of a chat session. `terminal` is then the
  number of the turn.
- `created` is the time of the output event that moved the row out of the screen. A row
  that a live screen still shows has the time of the search. `tool` uses the fallback of
  the terminal selector for an older first terminal, and it is empty for other missing
  names.
- `preparing` is true when the scope has a terminal without a complete row log, other
  than a live terminal. Search does not read the rows of such a terminal, also when its
  log has a part of them. Tell the user, and do not present the count as final.

### Pages

- The default `limit` is 20, with a range of 1–50. When `more` is true, send the
  `cursor` back as it came, with the same query, scope, and case setting. A changed
  query or scope starts a new search.
- The `run` of a cursor is the position of a terminal in start order, and its `row` is
  the next row to scan in that terminal. `matched` is true when `row` continues a line
  that already gave its result.
- A page does not move the results of the earlier pages. A row that arrives after a page
  is in a later page only when it is after the cursor.
- `incomplete` means that a scan limit stopped the page before completion: the deadline
  of five seconds, or 32 MiB of row text. The reply has the results so far, and a cursor
  only after progress. Never present an incomplete page as the final count. A full
  result page can set `more` without `incomplete` when another match exists.
- If the deadline stops a request without cursor progress, `incomplete` is true and
  `more` is false. Keep the attempted cursor for an explicit retry.

### Context

A `history-context` request has the returned `anchor`, and `before` and `after` row
counts from 0 to 240. It reads only the session and the run of the anchor, with a
five-second deadline. `before` has the rows above the row of the match, then the text of
that row before the match. `after` has the text after the match, then the rows below. A
line break separates two rows, but not the wrapped rows of one line.

The request fails when the anchor no longer has its `text`, for example after an erase
of the history, a resize, or a change of a live row. A context failure must keep the
search results and their snippets. Canceling the RPC cancels the server
read. Invalid requests and storage errors stay errors.

## Workspace changes

These operations serve the [Changes pane](SPEC.md#changes-pane). Each operation reads
the workspace of one session. The server finds the workspace and the managed worktree
from `session`, and a request cannot name a workspace path. No operation changes files.
A client disconnect cancels the Git work.

### Diff base

`workspace-bases` takes `session`. It returns `selected` (the saved base or an empty
string), `worktreeCommit` (empty outside a managed worktree), and `branches`.
Each branch has a full `ref` and its tip `commit`. The server omits symbolic refs.
It sets `truncated` when Git lists more than 1 MiB of refs.

`workspace-base-set` takes `session` and `base`. Pass a full branch ref under
`refs/heads/` or `refs/remotes/`, a unique commit ID of at least four hexadecimal
digits, or an empty string for the default. The reply returns the saved `base`,
with a full ID for a commit. An invalid choice leaves the previous value intact.

### The diff object

| Field | Rules |
| --- | --- |
| `baseline` | An empty value selects `base` when it is available, and `head` otherwise. Without a base, `base` also selects `head`. The reply names the baseline that it used. |
| `from` | The full ID of a commit of the `commits` list. The `commit` baseline compares the first parent of this commit, or the empty tree for a root commit, with the new side. |
| `to` | The full ID of a listed commit that is not older than `from`. Only the `commit` baseline accepts it. The new side is then the tree of this commit, without untracked files. |
| `path` | A clean path relative to the session workspace. `.`, `..`, absolute paths, and empty paths fail. |
| `folders` | At most 200 paths, with the rules of `path`. An empty folder path names the workspace folder. |

When `from` or `to` is not in the list now, for example after a rebase, the server uses
the default baseline. A `workspace-file` reply then names the default baseline, also
when the base left the list. Read the changes again before you show such a file.

### Replies

- `base` and `commits` of `workspace-changes` follow the
  [session base and the commit list](SPEC.md#scopes) of the Changes pane.
  `base.branch` names the branch of a merge base. `base.fixed` marks a custom commit.
  Without either field, `base.commit` is the worktree creation commit.
  `baseWarning` explains an unavailable choice.
  `moreCommits` is true when older commits are not in the list. For a `commit`
  baseline, `baseline` also has `from`, an optional `to`, and `commit`, the first parent
  of `from`.
- A `workspace-file` reply can name the default baseline when `from`, `to`, or the base
  left the list after the `workspace-changes` reply. Read the changes again before you
  show such a file.
- `status` is the Git status letter: `A`, `M`, `D`, `R`, or `T`. A rename also has
  `oldPath`. An untracked file has `untracked`, with `A`, or with `M` when the baseline
  has the path. `added` and `removed` are -1 when they are unknown. An untracked nested
  repository is one path without a final slash. For a folder that Git does not manage,
  `repository` is false, `reason` explains it, and `files` is empty.
- `workspace-files` returns the sorted paths that Git tracks or does not ignore, at most
  20,000.
- A text or binary side of `workspace-file` holds at most 1 MiB. Binary data in the PNG,
  JPEG, GIF, or WebP format is an `image` side of at most 5 MiB, with the `mediaType`
  `image/png`, `image/jpeg`, `image/gif`, or `image/webp`. The server reads the format
  from the first bytes, not from the file extension. A symlink is never an image, and
  SVG is text.
- `hasChanges` distinguishes an empty list of changes from a missing comparison.
  `changes` comes from `git diff` with the commits and paths of the line counts, except
  in the cases of [Server rules](SPEC.md#server-rules). Git ends a line only at `\n`.
  Equal text has an empty list. When Git cannot compare the sides, the operation fails.
  A reply has at most 10,000 blocks. Above that, the server joins the blocks with the
  shortest gaps, so that the reply fits in one message.
- `workspace-file` also works for a folder that Git does not manage, and on a server
  without a Git executable. Then `new` is the current file.

### workspace-folders

`workspace-folders` needs no Git repository. It returns one list for each requested
folder, in request order, with folders first, then names in order without case, and
without `.git`. Git finds the repository from each listed folder to mark the `ignored`
entries. When Git cannot check a folder, `ignoreError` has the first error, and no entry
has a mark. Without a repository or a Git executable, there are no marks and no error.

`missing` marks a path that the server cannot list as a folder now, such as a file, a
symlink, or a path through a symlink. One reply holds at most 20,000 entries in all
folders, in request order. `truncated` marks a folder with more entries, and its entries
are then an arbitrary part of the folder. Request such a folder alone before you replace
its shown entries.

### workspace-open and workspace-reveal

`workspace-open` accepts only [local requests](#host-and-origin).
It opens a current HTML file of the session workspace in the default
browser of the server user, the application that opens `https` URLs, with `open -a`.
`workspace-reveal` selects a current file or folder in Finder with `open -R`, without
opening it. Each works only on macOS, and it waits up to 10 seconds. See
[File menu](SPEC.md#file-menu).

`diff.path` has the rules of `path`, and no part of it can be a symlink. For
`workspace-open`, it must name a regular file with the extension `.html` or `.htm`, in
any case. A bad path, a missing file, or a failed opener gives an error. The error of a
failed opener gives only the cause, so that a client can name the action. The browser
loads the file as a `file:` page, and the server rejects RPCs from
its opaque origin.

## Settings and prepared launches

Settings hold the defaults and the tools of an instance. A preparation is the saved
launch configuration of one session. A save of either needs its current revision. These
operations do not install or authenticate tools.

### Settings

The server owns `origin`, `plugins`, and `checkTools`. `checkTools` is true
until the server runs its first tool check. In `settings-save`, `chat` sets the mode of
new drafts. True selects Chat. False or an omitted value selects Terminal. See
[Session mode](SPEC.md#session-mode). `plugin-add`, `plugin-remove` and a successful
plugin update change `plugins`. Only tools with sessions get rows in `tools`.
See [Limits of CLI plugins](SPEC.md#limits-of-cli-plugins).

`settings-save` keeps `plugins` and restores omitted tool rows, with the built-in plugin
rows before the external ones. It cannot remove a row or change its type, name, or
command. It fails for a tool that is not a saved plugin tool, and for a value that
breaks a rule of these sections of SPEC.md:

| Values | Rules |
| --- | --- |
| `defaultTool`, `shellOff`, and the tools | [Tool types and models](SPEC.md#tool-types-and-models). `defaultTool` names a tool that is on. Its empty value is Shell, which `shellOff` turns off. A save that removes the default tool must select another default. |
| `profiles` and `defaultProfile` | [Profiles](SPEC.md#profiles). `defaultProfile` is a profile of its tool. |
| `firstMessage` | [Message at the start](SPEC.md#message-at-the-start). `argument` fails for a tool without startup first-message support. An omitted value saves `argument` for a plugin that declares `firstMessage`, and `manual` for other plugins. |
| `port` | [Port selection](SPEC.md#port-selection). The port is from 1024 to 65535, or 0 for the automatic port. A save of a new port fails when another program holds it at `127.0.0.1` or `::1`, and for a bad port of the Fetch Standard, which browsers refuse to open, such as 6000. A saved port does not move the running server. |
| `remoteOn`, `remoteHost`, and `remoteLogin` | [Remote access](SPEC.md#remote-access). `remoteHost` is a DNS name with at least two labels and an optional port, and the server saves it in lower case. `remoteLogin` has at most 254 printable ASCII characters, without spaces. The server does not change `remoteOn` when a save changes a value. A change closes the [remote connections](#remote-host). |
| `prompts` and `promptGroups` | [Saved prompts](SPEC.md#saved-prompts) and their [limits](SPEC.md#limits-of-saved-prompts). A save replaces each whole list, and an omitted list removes all of its items. In the top level and in each group, the prompts have the order of `prompts`. A prompt of a group that is not in `promptGroups` fails. The server removes the spaces around each name. A save with a list that breaks a limit fails and saves nothing. |

`appearance` is `system`, `light`, or `dark`, and an empty or omitted value saves
`system`. The client gives each new profile, prompt, and prompt group its ID.
`session-config` and `session-continue` reject Shell that is off as a new choice.

### Plugins and command preview

`plugin-list` returns the plugins `revision` and a descriptor of each active plugin.
An executable plugin has one descriptor per tool. The `pluginId` identifies the
owner of the manifest. The optional `icon` holds the PNG data URL.
These descriptor fields need a note:

| Field | Meaning |
| --- | --- |
| `id` | `codex`, `claude`, `agy`, `pi`, `apple`, or `namespace/name`. |
| `program` | The default CLI executable name or path. |
| `chatApprovals` | The chat supports live approval requests. |
| `hasSession` | The plugin has interactive sessions and a row in the `tools` table. |
| `hasTitle` | The plugin makes automatic session titles, and it is in `title-tools`. |
| `titleUsesPath` | The plugin has sessions and titles, so its CLI path override also applies to its title command. It is false for a title-only plugin, such as `apple`. |
| `titleInArguments` | The title command passes the request in its arguments, because the manifest has `title.message`. |
| `inputs` | The [launch inputs](PLUGIN.md#launch-inputs), in the order of the manifest. |
| `firstMessage` | The plugin takes the first draft message at a start: in its startup command, or with a startup step. |
| `startupSteps` | The plugin has [startup steps](PLUGIN.md#startup-steps). |
| `messageStep` | A startup step types the first message, so the message is not in the startup command. |
| `chat` | The plugin has [chat sessions](PLUGIN.md#chat-sessions). |
| `hasUsage` | The plugin supports `tool-usage`. |

The `plugin` field of `plugin-check` and `plugin-add` holds the JSON bytes of a manifest. The server
parses it with the rules of a manifest file of `bbflow plugin add`. An unknown field,
trailing data, and a manifest above 128 KiB are errors. See
[Manifest reference](PLUGIN.md#manifest-reference). The manifest has `apiVersion` 2 or 3. Settings returns
version 3, including `tools`, `executable`, `version` and `update` for an executable
plugin. The preview returns each tool descriptor in `tools` for an executable plugin.
It lists the commands for each tool and the optional `updates`
command for the plugin.

- `plugin-check` runs the checks of `plugin-add` without `resetInvalidDefaults`, and it
  saves nothing and runs no command of the manifest. Its `session` and `title` commands
  use the CLI path that an update keeps. Its `reset` names each saved setting that the
  update makes invalid and what the reset does. `plugin-add` then needs
  `resetInvalidDefaults`.
- `plugin-add` rejects `enable` for a title-only plugin. `plugin-remove` rejects a
  built-in or unknown plugin, and its `titleReset` is true when the removal turned
  automatic titles off. Both increment `pluginsRevision` and notify the `status-watch`
  streams. See
  [Plugin install, update, and removal](SPEC.md#plugin-install-update-and-removal).

`tool-preview` returns a validation error in the `error` field of its `result`. With
`titleTool`, it builds the exact title command for `titleTool`, `model`, and `effort`.
It uses the saved CLI path of a plugin with sessions and titles, and `manifest.program`
for a title-only plugin. With `toolType`, it builds the startup command for Settings
(`path`), a draft snapshot (`base`), or a new terminal in an ended session. With `chat`
and a tool with a chat mode, it builds the command of a chat turn in place of the
startup command. That command has the saved CLI path of the tool, and it ignores `base`
and `path`. It has no resume option, no handoff option, and no message. A preview adds
the arguments of the inputs that have a value, and a missing value is no error here. A
title-only plugin gives an error.

### Model lists and usage limits

`tool-models` runs the model source of an active plugin with its
[program](SPEC.md#tool-program). See [Model lists](SPEC.md#model-lists) for the sources
and the cache, which `refresh` skips. A failed command, an empty type, an unknown
plugin, and a plugin without `models` return an error. A disconnect stops a running
command. For `agy`, `efforts` is empty, and a model ID has no effort, such as
`gemini-4-neon`. The launch adds the effort to the ID.

`tool-usage` runs the [usage check](SPEC.md#checks-of-each-cli) of an active plugin with
the [program](SPEC.md#tool-program) of its plugin tool, which must be on. See
[Cache of the server](SPEC.md#cache-of-the-server) for the reuse of a check, which
`refresh` skips. A failed check is a `result` with `error`, not an `error` message. An
`error` message rejects a type without a check, a plugin tool that is off, and a request
that cannot read the settings. A disconnect stops a running check.

In a usage reply, `plan` is absent when the CLI does not tell it. `groups` is empty
without a report. `used` is a percent from 0 to 100, with at most one decimal.
The reply includes `resetCredits` when Codex reports a count, including zero.
`availableCount` gives the total number of available manual resets.
`expirations` lists known expiration times in RFC 3339 format, earliest first.

### Title tool change

`title-tool-set` changes the title tool with these rules. See
[Title models](SPEC.md#title-models).

- For a tool other than `none`, it first runs the same test as `title-test`. A failed
  test saves nothing, and its error names the tool that is saved after the test.
- A passed test saves only when these values did not change during the test: the title
  tool, model, and effort, the session CLI path (if any), and the resolved plugin title
  command. Otherwise the request fails without a change.
- `none` saves without a test, with an empty `title`. An empty `titleTool` is an error.
- A built-in or installed external title plugin that declares `models` takes
  `titleModel`, and `titleEffort` when it declares `effort`. An empty value adds no
  option. A disconnect during the test stops it and saves nothing.

### Preparation

A `session-config` save sends the current preparation revision. The project,
workspace path, `toolName`, `toolType`, `command`, and `state` are not writable.
A session that started before SQLite format 34 can keep the `toolType` `custom`. Message drafts
and attachments keep the same session ID before and after the launch. See
[Plugin commands and Start](SPEC.md#plugin-commands-and-start).

- A change of `toolId` copies the name, type, and command of the selected tool from
  Settings. An empty ID selects Shell and clears the command. Keeping the same tool
  keeps the existing snapshot, including a removed preset, and Start uses it as it is.
- The save takes `model`, `effort`, and `permission` from the request, also for a new
  `toolId`, and an omitted value is empty. Thus the client sends the choices of the
  default profile of a newly selected tool.
- `chat` is true for a [chat session](SPEC.md#chat-sessions), and omitted for a
  terminal session. A start fails for a chat with a tool without chat.
  A mode change applies only to this draft.
- `inputs` maps the ID of each [launch input](PLUGIN.md#launch-inputs) to its value. A
  save drops empty values, and an omitted `inputs` clears the values. It rejects an ID
  that the plugin does not declare, an unsafe value, and an input for Shell.
- A save rejects a model, an effort, or a permission mode that the plugin does not
  accept. A save that keeps the tool, its choices, and its `inputs` passes, also when
  the plugin is missing or no longer accepts a choice. Thus a client sends the saved
  `inputs` back in a save of another field.
- Start checks the plugin, the choices, and the inputs again. It rejects a draft whose
  plugin is missing, has no sessions, or does not accept a choice, and a draft without a
  value for each input. The draft stays editable.

The states are `draft`, `creating`, `launched`, and `interrupted`. Only `draft` accepts
configuration changes or a start. A stale start fails before any effect. A failed
preflight returns to `draft` only when no checkout could have been created. An uncertain
launch stays `interrupted` after a restart, and it must not be retried automatically.

After a lost start reply, read `session-config` or `session-list`, and use
`session-resume` to join the process or read the history. Never repeat startup input.

### First message

With `message`, `session-start` gives that draft revision of the message editor to the
agent as its first message. The revision must be the latest draft, with text or a file,
not pending, and without a terminal control character. The plugin of the tool must take
a first message, with the saved `firstMessage` `argument`. A rejected `message` keeps
the draft, and the session does not start. Without `message`, the start sends nothing.

For a plugin with `terminal.message`, the message is in the startup command. The
start saves the draft as pending, and then the clear draft after the PTY accepts the
command. `composer-watch` pushes both drafts, and `composer-sent` lists the message as a
confirmed send of that terminal. See
[Send](SPEC.md#send) for the characters that fail, and
[Message at the start](SPEC.md#message-at-the-start) for a draft that another view
saves during the start.

For a plugin with a `{message}` step, the draft stays as it is after the start. The step
saves the pending draft and the clear draft when it types the message. See
[Startup steps](#startup-steps).

### Managed worktrees

A managed worktree has the state `creating`, `ready`, `failed`, or `removed`. The server
can use the local tracking ref of a remote-tracking base, because the fetch failed or no
fetch refspec maps to it. Then the `session` message has a `notice` with the reason and
the commit of the worktree record. `worktree-remove` rejects active bbflow workspaces
and modified, untracked, or ignored files. See
[SPEC.md](SPEC.md#session-preparation-settings-and-worktrees).

## New terminals in ended sessions

### session-continue

`session-continue` starts a new run in an ended session. The session keeps its ID,
workspace, worktree, message draft, and history. Send the ID of the latest run from
`session-config` as `latestRun`. The server holds the launch lock. It rejects the
request when a terminal is live, when `latestRun` is not the latest run, or when that
run has not ended. It also rejects an archived session, a session without a run, a
managed worktree that is not `ready`, a missing workspace, and an unknown tool.

- `model`, `effort`, `permission`, and `inputs` follow the rules of a draft and of its
  start. Shell takes none of them, and it submits no startup command. The web UI sends
  the choices and the input values of the latest terminal when it used the same tool,
  and otherwise the choices of the default profile of the tool. See
  [Continue in a new terminal](SPEC.md#continue-in-a-new-terminal).
- `message` names a draft revision. The startup command or a startup step passes it to
  the agent, with the rules of the `message` of `session-start`. See
  [First message](#first-message).
- A rejected request writes no files and starts no process. A repeated request with the
  same `latestRun` fails after the first request started a terminal. After a lost reply,
  read `session-config`, and join a new latest run with `session-resume`. Do not send
  `session-continue` again only because a reply was lost.
- The start event of the run records `tool`, `toolId` (empty for Shell), `choices`
  (`model`, `effort`, and `permission`), `inputs` (for a tool with inputs), `continues`
  (the previous run ID), and `handoff` (the folder). The start event of the first run of
  a draft records `choices` too.
- The server rejects a [chat session](SPEC.md#chat-sessions). `chat-send` starts the
  next turn of a chat.

### Handoff folder

Before the process starts, the server rebuilds the
[handoff folder](SPEC.md#handoff-folder) `<instance>/handoff/<session-id>/` from SQLite,
with the earlier terminals and messages. The folder of a fork also has the history that
the fork inherits, up to the cutoff. The server writes it at the start of the draft, at
each `session-continue` of the fork, and at each `chat-send` of the fork that does not
resume the native session. `session-handoff` returns the folder and its
prompt without side effects. For the draft of a fork, the prompt names the source and
the fork.

- For a chat outside a fork, `prompt` uses the wording of the current draft, or the
  current chat wording if the draft has no prompt. `alternatePrompt` gives the other
  wording so a view can recognize both in sent messages. Other sessions omit it.
- `available` is true when the folder has its `README.md`, when the latest terminal of
  an unarchived session ended, and for the draft of a fork. The next start writes the
  folder, except a chat turn that resumes.
- `offer` is true when the latest terminal ended and the draft has no revision after its
  end, and while the draft of a fork has no saved draft. A client then puts the prompt
  at the top of the message by itself. See [Handoff block](SPEC.md#handoff-block). After
  a chat turn, `offer` is false when a turn can resume. Otherwise it is true until a
  draft after the end of the turn starts with the prompt, also when the draft has other
  text. See [Next turn](SPEC.md#next-turn).
- `resume` is the tool ID whose next chat turn resumes the native session of the chat.
  It is absent outside a chat and when no turn can resume. A turn that resumes writes no
  folder. The user must remove the prompt or choose another tool before sending.

### session-terminals

`session-terminals` lists every run of a session as one terminal, in start order. It
starts no process and writes no files. `tool`, `toolId`, `choices`, and `inputs` come
from the start event of the run.

- Start events from bbflow 0.0.4 and earlier have no tool, so the first run uses the
  tool of the preparation.
- Start events from bbflow 0.0.23 and earlier have no tool ID. The first run then has
  the tool ID of the preparation. A later run has no `toolId`, because its tool is
  unknown.
- Start events from bbflow 0.0.37 and earlier have no choices. The first run then has
  the choices of the preparation. A later run has no `choices`.
- Until its process starts, a new terminal is the last entry, a `starting` terminal with
  an empty `run`.

### chat-start and chat-send

A turn of a [chat session](SPEC.md#chat-sessions) has no terminal and no stream. The
request starts the turn and replies when the process starts or the server reuses it.
A view reads the turn with `chat-turns`. The [status watch](#status-watch) shows
that the session runs.
`session-stop` ends the turn.

- `chat-start` has the fields of `session-start` without `size`. It starts a chat draft,
  and it rejects a terminal draft. `message` is required. While the server fetches the
  base and creates the worktree, no reply comes, so a client waits longer for this
  reply. The reply is the session with its `status` and its new `run`, and `notice`
  when the start used a local commit after a failed fetch.
- `chat-send` has the fields of `session-continue` without `size`. Its optional `config`
  maps ACP option IDs to selected strings or the strings `true` and `false`.
  The server checks each value against the agent before sending the message.
  The request starts the next turn of an ended chat. It rejects a terminal session.
  `message` is required. The
  server takes the mode from the session, so the request has no mode field. It rejects
  a tool without chat. A turn that resumes the native session of the same tool writes no
  handoff folder and records no `handoff`. The reply is the session with its `status`
  and its new `run`.
- The rules of `message` are the rules of the [first message](#first-message). In the
  print mode, the draft becomes pending before the CLI starts. The server clears it
  after writing the message to Claude Code or starting another print mode tool.
  In Codex and ACP turns, it becomes pending before the server writes `turn/start`
  or `session/prompt`. The write clears the draft. Setup failures leave it intact.
- A rejected request writes no files and starts no process. After a lost reply, read
  `session-config`. Do not send the request again only because a reply was lost.
- When the process of the turn cannot start, the reply is the error, and the session
  has a new turn with the status `failed`. After such a `chat-start`, the session is
  started, not a draft.

### chat-queue

Send `session`, the running chat `run`, the latest draft `revision`, and `queued`.
Use `true` to queue a nonempty draft and `false` to unqueue it. The server rejects
a stale run or revision, a pending send, and a request that repeats the current state.
The reply and `composer-watch` carry the new composer revision. The optional `queued`
flag on the composer is true while the live turn holds the message. See
[Chat sessions](SPEC.md#chat-sessions) for delivery and recovery.

### chat-permission

Send `session`, `run`, the live `request` ID from `agent.requests`, and `allow`.
The server returns `answered: true` after writing the decision. It rejects a stale
ID or an approval the agent did not offer. Never retry a lost answer automatically.

### chat-turns

`chat-turns` lists turns of a [chat session](SPEC.md#chat-sessions) in start order.
Each run is one turn. The server derives turns from the recorded lines of their runs.
A read can rebuild missing or stale derived rows in SQLite. It starts no process.
A disconnect cancels the read.

- A latest page can include `agent`, even when `turns` is empty. Replace the live state
  on every refresh. An absent field clears it. The snapshot identifies the `tool` and
  `run`. It lists `commands` with input hints, `options` with current and available
  values, and pending `requests` with the tool call JSON. The `allow` flag enables
  approval. With `forTurn`, approval grants the listed permissions for the current
  turn. Otherwise approval authorizes one tool call. The effects of that call
  can persist, as when Claude Code [exits plan mode](SPEC.md#approvals-in-a-chat).
  Codex and Claude Code omit the
  snapshot when no request remains. Earlier pages carry no live state.
- The reply has `turns`, a list of `ChatTurn` objects. A session that is not a chat has
  no turns.
- `more` is true when turns precede the first turn on the page, even if the client
  already has them. On an empty refresh page, `more` is true if the chat has any turns.
- Without `run`, the reply has the latest turns. `through` gives the last event sequence
  of the latest run, or zero if it has no events.
- To refresh, pass `through` from the last read without `run` for this session as `since`.
  A positive `since` limits the page to runs with later events and a new run without
  events. An empty page leaves the view unchanged.
- A refresh page can omit changed turns that did not fit. Replace the view from the
  first turn on the page onward. Keep earlier turns only if the client has the
  immediately preceding turn and it has ended. Otherwise, drop the earlier turns and
  use `run` to read them again as needed.
- With `run`, the reply has the turns before that run and `through` is zero.
  The server rejects an unknown run, a negative `since`, or a nonzero `since` with `run`.
- The server takes the newest turns in range that fit in 256 KiB of JSON. It always
  includes the newest turn in range, up to 1 MiB. To fit a turn, the server cuts its
  reply, keeps its first 100 denials with a last entry such as `12 more`, and leaves
  out its earliest steps.

| Field | Meaning |
| --- | --- |
| `number`, `run`, `status`, `started`, `ended` | The number from 1, the run ID, the run status, and the times of the run. `ended` is empty while the turn runs. |
| `tool`, `toolId`, `choices` | The tool and the choices of the turn, with the rules of `session-terminals`. |
| `toolType` | The plugin ID of the tool, which gives the labels of the choices. It is absent when the settings no longer have the tool, except for the first turn. |
| `message` | The sent message of the turn, as in `composer-sent`, or absent. |
| `native` | The native session ID that the CLI printed, or absent. |
| `retry`, `reviewing` | Live Codex turns only. `retry` gives the current retry message and any details. `reviewing` is true while an automatic approval review is open. |
| `lastUpdate` | For a live Codex turn without a running tool, the recording time of the latest notification for the turn. Before the first notification, it gives the time of the initial handshake. |
| `commands` | Print mode commands for the next message, with `name`, `description` and `hint`. Only the latest turn can supply them. |
| `steps` | The steps of the turn. Each `ChatStep` has a `kind` (`thinking`, `text`, or `tool`). A text step has `text`. A text step can have `name` set to `Partial`, `Plan`, `Usage`, `image` or `audio`. A usage breakdown can appear in `output`. A media preview carries its MIME type in `input` and base64 data in `output`. A tool step has `name`, a short `input` and optional arguments in `text`. It can have partial `output` before the final `output`, `done` and `error`. `started` and `ended` are the times when the server recorded the line that started the call and the line that ended it. A call that is done in its first line has neither, and a running call has no `ended`. `durationMs` is the duration that the CLI reported for the call, when it reported one. |
| `reply`, `result`, `replyError` | The reply of the CLI. `result` is true when the CLI printed its result. `replyError` is true when the result is an error. |
| `denials` | Actions the CLI denied or the user rejected. |
| `durationMs` | The duration of the turn, when it is known. |
| `problem` | For a turn that ended without a result: the output lines that are not events, such as the standard error of the CLI, and the run detail, such as an exit status or an error of an ACP turn. A stopped turn has no run detail. |
| `omitted` | The number of the earliest steps that the reply leaves out, or absent. |

## Side terminals

A [side terminal](SPEC.md#side-terminal) is a shell in the workspace of a session. The
server starts it with the `$SHELL -i`, the environment, `BBFLOW_SESSION`, and
`BBFLOW_DIR` of a session terminal, without a startup command. A session has at most one
live side terminal. The server records nothing of it in SQLite. It has no session
`status`, view count, handoff, or history search, and it does not change the session
order.

- Its stream uses the `frame`, `frame-ack`, `input`, `input-ack`, `resize`, `signal`,
  and `ping` messages of a session terminal, without `status` messages. It also takes
  the size of each view that joins it. Its PTY size is independent of the session
  terminal.
- `exit` has the exit `code` and an optional `error`, without `status` or `run`.
- The `session` message of a live side terminal has a `shell` ID. Each new shell gets a
  new ID.
- `side-terminal-open` needs a session that started a terminal. It rejects drafts,
  archived sessions, and a missing workspace. It holds the launch lock, so two views
  that open at the same time join one shell.
- A lost view rejoins with `side-terminal-resume` and the `shell` ID that it showed. Do
  not send `side-terminal-open` again only because a connection was lost, because it can
  start a new shell after the earlier shell ended.
- Send the `shell` ID with `side-terminal-stop` too. Then a view of an ended shell
  cannot join or stop a shell that another view started later.
- Closing a view or a session stop leaves the shell running. The shell ends when it
  exits, on `side-terminal-stop`, when the session is archived, and when the server
  stops. `side-terminal-stop` sends SIGHUP to the shell and its foreground job.
- `worktree-remove` rejects a managed worktree while a side terminal uses it.

## Session status

Each session has one derived `status`. Session summaries and the session replies of
`project-draft`, `session-fork`, and `session-config` have it. The stored status of a
run and the state of a preparation keep their values.

| `status` | Meaning |
| --- | --- |
| `draft` | The session did not start. |
| `running` | A live terminal had application output in the last 10 seconds, or a chat turn runs. Worktree creation and process start also show as `running`. |
| `waiting` | A live session [needs input](SPEC.md#waiting-for-input). This overrides `running` and `idle`. |
| `idle` | A live terminal had no application output in the last 10 seconds. |
| `ended` | No terminal is live. The latest run `exited`, `stopped`, `failed`, or was `interrupted`, or the launch made no process. |

The server derives `running` and `idle` from the times of application output, in memory,
also without views. See [activity detection](SPEC.md#activity-detection). `idle` means
only that there was no recent application output. The application can be complete, can
wait for an answer, or can work without a change on the screen. Thus do not send input
automatically because of this status. The `status` of a `session-terminals` entry, of an
ended `session` message, and of an `exit` message is the stored run status instead.

### status-watch

- `status-watch` keeps one stream open for all sessions. The server reads the statuses
  from memory five times each second. It sends a `statuses` message first, and the
  complete message again after each change.
- `waits` maps each waiting session ID to the ID of its current wait.
  A new wait gets a new ID even in the same run. Only `chat-permission` can answer
  a chat permission request. It requires the separate live request ID.
- `statuses` maps each live terminal session ID to `running`, `waiting` or `idle`.
  It maps a live chat session ID to `running` or `waiting`. It is absent when
  no terminal is live and no turn runs. The watch can miss a turn that ends within 200
  milliseconds. Read `session-list` for the other
  sessions.
- `revision` counts the session title changes, and `pluginsRevision` counts the plugin
  additions, updates, and removals, since the server started. The server also sends the
  message after each such change. A client then reads `session-list` or `plugin-list`
  again and clears the affected model caches.
- The client sends `ping` at least every 30 seconds and gets `pong`. Closing the stream
  only removes the watch.

### Release check state

Each `statuses` message has a `release` object with the state of the
[release check](SPEC.md#release-check). The server sends the message again when the
state changes. The fields follow these rules:

| Field | Rules |
| --- | --- |
| `canUpdate` | bbflow can update itself. A plugin can update independently. |
| `plugins` | Each plugin with updates reports `id`, `name`, `version` and optional `available`, `revision`, `updating`, `error` and `warning`. Only an offer with a revision can start. |
| `checking` | `update-check` sets it before its reply. |
| `checks` | The number of checks that ended since the server started. |
| `checked` | Absent before the first check. A check that ends during an update applies only if the update fails. |
| `error` | A successful check removes it. |
| `offer` | Absent when the server runs the newest release. A failed check keeps it. A check that finds another release or another action gives it a new `revision`. Its optional `warning` describes plugin compatibility. Its `installed` means that the update only restarts the server. Its `state` is `updating` while the server installs the release and restarts. |
| `failed` | Why the last update failed. A check that changes or removes the offer keeps it. The next `update-start` removes it. |

The daily check setting does not hide the offer. For the reload rules after a restart,
including the upgrade to Connect, see [Reconnection](#reconnection).

The executable can change after the check, so that it no longer agrees with the
confirmed offer. Then `update-start` changes nothing, and `failed` gives the reason. The
server checks again at once and sends the new offer with a new revision. Ask the user
again before you send `update-start` for it. A confirmation of the earlier revision, for
example from another view, fails.

## Terminal streams

A terminal stream carries the display of one terminal to one view, and the input of that
view to the terminal. The server renders frames, and the client acknowledges each frame.

### Start of a stream

After a session request, the server sends `session` with the session ID. For a live
process, it has `active: true`. For an ended session, it has the `status` of the shown
run instead. A live view then gets a `status` message with the
[session status](#session-status), and another after each change. An ended session
sends no `status` message. It sends one full `frame`, and `history-end` after the
acknowledgment. See [Ended sessions](#ended-sessions). A live stream gets `exit` when
its process ends.

All views share one process and emulator, and every view can send `input` and `signal`.
There is no controller role.

### Terminal size

A session terminal starts with the `size` of the request that starts it. Each `resize`
from any view resizes the PTY. A join, `input`, and `signal` do not resize it. A web
client sends `resize` for a session terminal only when the user chooses
[Fit to this view](SPEC.md#terminal-size). Each view gets its frames at the PTY size. A
view with another size shows the terminal at that size, and its terminal area scrolls.

Closing the socket removes the view, but the PTY keeps its size, and no process stops.
Any view can end the work for everyone with `session-stop`. An input receipt always goes
to the view that sent the input.

A report is `input` with `report: true` that holds only focus reports or mouse reports,
while a frame of the view has that mode on. Set `report` only for a report that the
terminal of the view made, not for a paste or a message with the same bytes. The server
does not write a mouse report outside the terminal, except for the end of a gesture. The
record of a report has the bytes that the PTY gets. Other input, also marked input that
is not a report, is written and recorded without change. See
[reports of a view](SPEC.md#reports-of-a-view).

### Stream messages

| Direction | Type | Contents and effect |
| --- | --- | --- |
| Client → server | `input` | Input bytes in `data`, recorded before PTY delivery. An optional `id` requests a receipt. An optional `report: true` marks a focus report or a mouse report of the view. |
| Client → server | `submit` | Latest nonpending draft revision. After the first frame acknowledgment, the server formats the message for the live terminal, saves a pending revision, and queues the input. The receipt names the pending revision. Side terminals reject this control. |
| Client → server | `resize` | A new PTY `size`. The server resizes the PTY. |
| Client → server | `signal` | Numeric `signal`. The server accepts only SIGINT. |
| Client → server | `frame-ack` | `revision` of the frame that finished rendering |
| Client → server | `ping` | Keep the attachment alive |
| Server → client | `pong` | Reply to `ping` |
| Server → client | `frame` | Rendered ANSI bytes in `data`, `size`, `revision`, and optional `full` |
| Server → client | `status` | The session `status` of a live process: `running`, `waiting` or `idle` |
| Server → client | `startup` | The state of the [startup steps](#startup-steps) of the terminal in `status`, and an optional `notice` |
| Server → client | `input-ack` | Matching `id`. An optional `error` indicates uncertain delivery. A message editor send uses the `id` `draft-REVISION`, with its pending draft revision. A receipt without `error` for such an `id` can start the [automatic title](SPEC.md#session-titles), when the accepted bytes are exactly the editor input for that revision. |
| Server → client | `exit` | Exit `code`, the recorded run `status` (`exited`, `stopped`, or `failed`), the `run` ID, and optional `error`. `status` and `run` are absent when the terminal failed before its run started. Each view gets the same message. Follows the final frame acknowledgment. |
| Server → client | `history-end` | End of a read-only ended-session view |
| Server → client | `error` | Error description in `error` |

### Startup steps

A terminal of a plugin with [startup steps](PLUGIN.md#startup-steps) sends `startup`
messages. `status` has the state of the steps:

| `status` | Meaning | `notice` |
| --- | --- | --- |
| `waiting` | The steps wait for the CLI. | With a `{message}` step, a sentence that tells that the message waits. |
| `done` | Each step typed its value. | Empty. |
| `stopped` | The steps stopped before the last step, and they do not run again. | The cause, and whether the message was sent. |

- A view gets the latest state at its status check, so it can miss a state that ended
  before the check. A view gets `waiting` when it joins the terminal while the steps
  wait. It gets `done` or `stopped` only when it joined before that change.
- Input of a view stops the steps before the input goes to the PTY. A focus report, a
  mouse report, and a `resize` do not stop them. A `signal` stops them.
- The steps record each typed line as input before the write, as `input` does.
- A `{message}` step sends the draft revision that `message` of `session-start` or
  `session-continue` named. It stops when the latest draft has another revision. See
  [Message of a startup step](SPEC.md#message-of-a-startup-step).

### Frames

The server answers terminal queries, also without views, and records the replies as
`terminal-response` events before PTY delivery. A reconstruction from history discards
the replies. A client must not create replies from old recordings. The terminal and the
message editor of a browser view share one input stream.

A frame has the PTY size, and it never changes the size or the wrapping of the shared
emulator. A view keeps the newest scrollback rows that fit in 8 MiB of rendered data. A
frame holds at most 11 MiB of rendered data. The clients use binary Protobuf.
The frame also fits the 16 MiB message limit when ProtoJSON encodes the bytes
as base64. A full frame always holds the visible screen and omits the oldest
scrollback rows that do not fit.

The first frame is always full. It has the normal-buffer scrollback rows that the view
keeps, and the visible screen, also an active alternate screen. A full frame has the
rendered cell styles, the cursor position, and the supported input modes. Its row limit
depends on its width. See [terminal scrollback](SPEC.md#terminal-scrollback). Later
frames have only the changed rows, the scrollback additions, the changed input modes,
and the cursor position.

Before it parses a full frame, it resets
its view, sets the row limit of the frame width, and applies the frame dimensions. A
resize, a history clear, an incompatible baseline, or an update above the frame limit
produces another full frame. The display uses positioned rows. It does not reproduce
application scroll regions, source escape sequences, hyperlinks, clipboard requests, or
native process state.

### Acknowledgments and timeouts

Each view has its own baseline and at most one outstanding frame. After you render a
frame, acknowledge its revision. The server computes the next frame from the latest
state against that baseline. Intermediate redraws combine into one update. They do not
form an output queue or interrupt capture.

Frames are limited to 20 per second. Revisions increase within an attachment. A new
attachment starts with a full frame and a fresh baseline. The server rejects stale,
duplicate, or out-of-order acknowledgments. It accepts controls only after the first
frame acknowledgment.

Control receipts use a separate bounded queue. Clients must acknowledge frames within 30
seconds. Idle readers must send a message within 30 seconds. Clients send `ping` every
five seconds, detect missing server activity after about 20 seconds, and retry transport
failures with delays from 0.5 to 5 seconds. A stalled transport may be closed, but its
process and capture continue.

The browser limits outstanding terminal controls to 1 MiB, including an
allowance for encoding. It sends an extra `ping` after each 64 KiB batch.
Each `pong` releases the matching batch in order. A pong only confirms receipt
by the server. A submission still needs its own PTY write receipt.

### Reconnection

A protocol or identity mismatch requires explicit recovery. A complete greeting with the
same `dataDir` and `port` and another `instance` shows a replacement server. The
`dataDir` is a claim of the server, not an authentication of the program that owns the
port. During shutdown, the server gives connections up to five seconds to receive
completion, and then it closes them. See
[Reconnection after a server restart](SPEC.md#reconnection-after-a-server-restart) for
the browser.

### Ended sessions

- An ended session sends one full frame of its latest run, with the recorded dimensions
  and styles. It waits for the acknowledgment, and then it sends `history-end`. See
  [Display of an ended session](SPEC.md#display-of-an-ended-session).
- A request with `run` gets the same reply for that run, also while a later run is live,
  with the `status` of that run in `session`. The view then never joins the live
  process. Without `run`, or with the ID of the live run, the view joins the live
  process. A `run` of another session or an unknown run fails before any frame.
- Normal completion stores a derived final view in a versioned `terminal-screen` SQLite
  event. Without it, the server emulates the original recording in bounded pages.
- Opening history never starts a process or sends recorded input.

### Input receipts

An input `id` is an opaque correlation value of up to 80 bytes. A receipt without an
error means that the input was recorded and written to the PTY. It does not mean that
the application accepted or completed a message. For an input with the `id`
`draft-REVISION`, the server writes the last carriage return alone after a pause, and
the receipt comes after both writes. See [Send](SPEC.md#send).

The server does not write each mouse [report](#terminal-size) to the PTY. For such a
report, a receipt without an error means that the server completed the input.

A failure, a missing receipt, or a closed connection leaves the delivery uncertain. IDs
do not prevent duplicate input. Never resend input automatically. A reconnection uses
`session-resume` for a known ID and never repeats `session-start`.

## Drafts and file references

The message editor saves one draft for each session. No operation of this section sends
terminal input, and the server never replays draft text or uploaded files as input. See
[Pending draft and receipt](SPEC.md#pending-draft-and-receipt).

### composer-draft

The `revision` of a draft is an event sequence, and it starts at zero. Omit `draft` to
read the latest saved state. To save, send the whole draft with the revision that the
view last loaded or saved. The reply has the new revision. A negative revision or a
revision above the current revision fails.

With `latest: true`, a save requires the current revision. An older revision fails
without changing the draft. Use this check to clear a pending revision after a
successful `submit` receipt. Keep an uncertain send pending.

By default, the latest save wins even when it uses an older revision. The archive
keeps the earlier revisions. The server rejects edits to a queued message. It also
rejects an older revision when that revision or a later one is pending.
In both cases the reply has the latest draft and `rejected: true`.

### composer-handoff

`composer-handoff` puts the handoff prompt, a blank line, and the text at the start of
the draft, as a new draft revision that `composer-watch` pushes. It saves nothing and
returns the latest draft when `session-handoff` does not offer the prompt, when
`revision` is not the latest draft revision, when the draft is pending or queued, or when the text
starts with the prompt already. Thus a later edit or a removal of the prompt wins. A
prompt that makes the text longer than 64 KiB fails with an error, and the draft stays.

### composer-watch

`composer-watch` keeps one stream open for one session. The server first sends a `draft`
message with `session` and the latest state in `composer`. Then it sends a `draft`
message after each newer save. A slow view can skip intermediate revisions, but it never
gets an older revision after a newer one. The client sends `ping` at least every 30
seconds and gets `pong`. Closing the stream only removes the watch.

### Limits and attachments

Draft text is at most 64 KiB of UTF-8, with at most 8 distinct attachments from that
session. An upload is at most 128 MiB, and its name must be a single base name without
control characters. The attachment `path` points to a private copy in the attachment
cache of the instance. See [Attachments](SPEC.md#attachments). An upload does not add
itself to a draft: add the returned ID with `composer-draft`. Uploads are not retried
automatically, and unused uploads stay in the archive.

### Uploads

The bidirectional `Upload` RPC carries one file in binary Protobuf messages.

1. The server sends `server`. The client verifies its `ServerInfo` before sending
   `start` with `protocol`, `instance`, `session`, `name`, `mediaType`, and `size` in bytes.
   The server allows five seconds for this message. The name can have up to 255
   bytes. The media type can be empty and has a limit of 200 bytes.
2. The server validates the request and sends `received: 0`. The client sends
   `data` in 1 MiB chunks. Only the last chunk can be smaller. The server replies
   with the total bytes received after each chunk. The client checks this count
   before reading the next chunk. The server allows 30 seconds per message.
3. When `received` equals `size`, the client ends its request stream. An empty file
   needs no chunks. The server saves the file and returns `attachment`. The client
   waits for the stream to end successfully.

The server discards partial transfers. After the request stream ends with the
declared size, cancellation can leave an unused attachment.

### Pending drafts and sent messages

The browser saves `pending: true` before it sends input, and it clears the draft only
after a successful receipt. A kept pending draft needs an explicit review by the user
before reuse. The server keeps the submitted input bytes, and it does not implement a
provider message or image protocol.

`composer-sent` lists the sends of the message editor, one for each pending draft
revision, and not direct terminal input. To read older messages, send the `revision` of
the oldest message that you have. `confirmed` is true only when the next draft revision
is empty and not pending, which the browser saves only after an input receipt.

## Artifact viewer

`GET /artifacts/{id}` returns a [sandboxed page](SPEC.md#html-artifacts) or
HTTP 404 for an unknown ID. The [browser access](#browser-access) rules apply.
The URL uses the remote HTTPS host when remote access is on and the local HTTP
address otherwise. Both addresses use the same path. The ID has 32 lowercase
hexadecimal digits. The write operations accept bytes, never a server file path.

## Browser access

Each HTTP request, including a WebSocket upgrade, must be local, or it must pass the
checks of the [remote host](#remote-host) while remote access is on.
RPCs also check the Origin header.
These checks stop other web sites. They do not authenticate local programs.

### Host and Origin

A request is local only when both of these conditions are true:

- Its HTTP Host is `127.0.0.1:PORT` or `localhost:PORT`.
- It has none of the headers of a reverse proxy: `Forwarded`, `X-Forwarded-For`,
  `X-Forwarded-Host`, `X-Forwarded-Proto`, `Tailscale-User-Login`, and
  `Tailscale-Funnel-Request`.

Each other request, on each HTTP route and on the WebSocket upgrade, must pass the
checks of the [remote host](#remote-host). A reverse proxy keeps the Host that its
client sent, and a client can send a loopback Host. Thus the Host alone does not make a
request local.

A local RPC can omit Origin. When present, the only allowed value is
`http://` followed by the exact Host. The CLI omits Origin. Browsers send it
automatically. A different port, a foreign site, and an opaque origin such as a
`file:` page fail this check.

The embedded UI is served from the same local origin at `/`. A separate UI development
server would need an explicit change of the origin policy, or a same-origin proxy. There
is no authentication token or TLS.

### Remote host

[Remote access](SPEC.md#remote-access) admits the requests that a reverse proxy on the
computer of the server forwards to the loopback port. The supported proxy is Tailscale
Serve. The server answers a request that is not [local](#host-and-origin) only when all
of these conditions are true:

- The Host is exactly `remoteHost`, with the same port or no port.
- `remoteOn` is true.
- The request has exactly one `Tailscale-User-Login` header. Its value is `remoteLogin`,
  compared without letter case. An empty `remoteLogin` admits no request.

Each other request gets status 403. The body is `invalid host`, `remote access is off`,
or `remote access needs the Tailscale login of Settings`, for the first check that
failed. A remote RPC also needs exactly one Origin header, with
`https://` and the Host of the same request. An HTTP origin of the same host, another
port, and a missing Origin get status 403.

- The proxy must keep the Host of the browser request. It must remove the headers of the
  local request rule and the `Tailscale-User-Login` headers that the client sent. Then
  it must set `X-Forwarded-Host` or another such header, and its own
  `Tailscale-User-Login`, on each request. Tailscale Serve does all of this. A TCP
  forwarder, such as `tailscale serve --tcp`, does not, so it must never forward to the
  port of the server. See [REMOTE.md](REMOTE.md).
- For `View` and `Upload`, a browser uses `wss://HOST` on an HTTPS page and
  `ws://HOST` on an HTTP page. A remote page must use HTTPS.
- The `connect-src` of the content security policy names only `wss://HOST` for a remote
  page, and the two loopback addresses for a local page.
- The stream greetings and `GetServerInfo` reply are the same as for a local request. They name
  the loopback port of the server, not the remote host.
- A change of `remoteOn`, `remoteHost`, or `remoteLogin` is in effect before the reply
  of its `settings-save`. Before that reply, it closes each other open connection of a
  remote request. The save itself can still send its reply.
- The server applies the saved values in the order of the settings revisions. A save
  with an earlier revision does not replace the values of a later one.

### Client configuration

The embedded UI calls `GetServerInfo` at startup. It checks the protocol,
directory, instance ID, and port of each WebSocket greeting against that reply.
After an `aborted` or `failed_precondition` error, it calls `GetServerInfo` again
to check for a replacement. The UI requires a reload when the identity changes.
The UI serves static assets under `/assets/` and two files at the root.
`GET /manifest.webmanifest` returns the web app manifest for standalone installation.
`GET /push.js` returns the service worker for [chat notifications](SPEC.md#chat-notifications).

A UI that the instance serves uses its own local origin. A client that connects to an
endpoint that it found elsewhere must also verify the expected instance identity.

All HTTP routes enforce the Host check. Responses disable MIME sniffing, embedding in
frames, and external script loading. The UI uses text nodes for metadata and notices.

The server sends `Cache-Control: no-store` by default, including for bundle errors.
For JavaScript and CSS bundles with a content hash in the file name, responses with
status 200, 206, or 304 carry
`Cache-Control: private, max-age=31536000, immutable` and `Vary: Accept-Encoding`.
It serves the gzip copy when the client accepts gzip. Each page load gets the current
bundle URLs from the HTML.

## Protocol versions

Database compatibility is separate from the client protocol version. After a protocol
change, rebuild the executable, start the new server, and reload the browser. The list
starts at protocol 15.

- 15: Several drafts in a project, archive and restore, and paged search.
  SQLite format 6.
- 16: Removes the controller role. Adds `composer-watch` and the latest-save rule of
  drafts.
- 17: Adds `composer-sent`.
- 18: Adds `session-handoff` and `session-continue`, so a session can have several runs.
- 19: Adds `session-terminals` and the `run` field of `session-resume`.
- 20: Adds `history-search` and `history-context`. SQLite format 7.
- 21: Adds `workspace-changes`, `workspace-files`, and `workspace-file`.
- 22: Adds the derived `status` of a session.
- 23: Adds `workspace-folders`. `workspace-file` also works without Git.
- 24: Adds `side-terminal-open`, `side-terminal-resume`, and `side-terminal-stop`.
- 25: Removes `continueCommand` from tools. SQLite format 9.
- 26: Changes `session-list` to `groups`, a `limit` for each group, `session`, and
  `more`.
- 27: Adds automatic titles, `title-tools`, and `title-test`. SQLite format 10.
- 28: Adds the `commit` baseline of the workspace operations.
- 29: Adds `storage-report`.
- 30: Adds `update-start` and the `updateCheck` setting. SQLite format 12.
- 31: Adds session families and the `parent` of `project-draft`. SQLite format 13.
- 32: Adds the `port` setting. SQLite format 14.
- 33: Makes the `base` of `workspace-changes` an object, and adds `to` and commit
  `files`.
- 34: Adds the `image` side of `workspace-file`.
- 35: Adds `workspace-open`.
- 36: Adds `title-tool-set` and the `titleCommand` setting. SQLite format 15.
- 37: Adds `workspace-reveal`.
- 38: Adds `remoteHost`, `remoteLogin`, and the remote host checks. SQLite format 16.
- 39: Adds the `report` field of `input`.
- 40: Adds tool types, models, efforts, `tool-models`, and `tool-check`.
  SQLite format 17.
- 41: Adds the `remoteOn` setting. SQLite format 18.
- 42: Adds `session-pin` and the `pinned` group. SQLite format 19.
- 43: Adds the `prompts` setting. SQLite format 20.
- 44: Adds `tool-usage`.
- 45: Adds `model` and `effort` to `session-continue`, and `toolId` to
  `session-terminals`.
- 46: Adds `update-check`. The `release` object of `statuses` replaces `update`.
- 47: Adds `members` to `session-stop`.
- 48: Adds the `permission` mode. SQLite format 22.
- 49: Adds `promptGroups`. SQLite format 23.
- 50: Adds `codeMode`. SQLite format 24.
- 51: Search reads the row log, with row anchors and cursors. SQLite format 25.
- 52: Adds the shared connection.
- 53: Adds `compacted` storage usage and the `terminal_events` function.
  SQLite format 26.
- 54: Removes built-in Code Puppy support. SQLite format 27.
- 55: Adds the start `message` and `firstMessage`, and removes `codeMode`.
  SQLite format 28.
- 56: Adds `session-fork`. SQLite format 29.
- 57: Adds the plugin operations, `tool-preview`, and tool `origin`. SQLite format 30.
- 58: Removes the size owner. Each `resize` from any view resizes the PTY.
- 59: Adds `changes` to the `workspace-file` reply.
- 60: Replaces the model choices of each tool with `profiles`. SQLite format 32.
- 61: Adds `titleInArguments` to plugin descriptors. SQLite format 33.
- 62: Adds the launch `inputs`.
- 63: Removes custom tools and the custom title tool. SQLite format 34.
- 64: Adds `message` to `session-continue`, `choices` to start events and
  `session-terminals`, `offer` to `session-handoff`, and `composer-handoff`.
  `available` is also true after the latest terminal ended.
- 65: Adds chat sessions: `chat-turns`, `chat` in preparations, in `session-config`, in
  the settings, and in plugin descriptors, `resume` in `session-handoff`, and `chat` in
  the matches of `history-search`. SQLite format 36.
- 66: Removes `composer-attach` and raises the file limit to 32 MiB.
- 67: Adds `started`, `ended`, and `durationMs` to the tool steps of `chat-turns`.
- 68: The `plugins` of the settings have manifests of `apiVersion` 2, with `terminal`
  and `chat` in place of `session`. `plugin-check` and `plugin-add` take a manifest of
  version 1 or 2. Adds `chat` to `tool-preview`. Adds the `startup` stream message, and
  `startupSteps` and `messageStep` to plugin descriptors. Adds `chat-start` and
  `chat-send`. A chat turn runs without a terminal, and `session-start`,
  `session-continue`, and `session-resume` reject a chat. SQLite format 37.
- 69: Uses Connect RPC and Protobuf for unary calls and bidirectional views.
  SQLite format 37 stays the same.
- 70: Adds `since` and `through` to `chat-turns` for incremental reads.
- 71: Adds `chat-viewed`, `push-key`, `push-status`, `push-subscribe`, `push-unsubscribe`
  and `push-test` for chat notifications.
- 72: Adds `chat-queue`, `queued` on the composer, and optional `run` on `session-stop`.
- 73: Replaces `project-rename` with `project-edit` to change a project name or folder.
- 74: Requires unique project names for project lookup by name. Adds `latest` to
  `composer-draft`, `screenOnly` to `session-resume`, and the `submit` terminal control.
  SQLite format 40.
- 75: Adds the `acp` plugin flag, `chat-permission`, live ACP state and print mode commands in `chat-turns`, and `config` in `chat-send`.
- 76: Adds executable plugins, tool icons, plugin release checks, compatibility warnings
  and `pluginId` in `update-start`. Settings returns version 3 manifests. Uses SQLite format 41.
- 77: Adds `project-move`. The project list follows the saved order. Uses SQLite format 42.
- 78: Adds `alternatePrompt` to `session-handoff` for earlier chat messages.
- 79: Adds `workspace-bases`, `workspace-base-set`, `base.fixed`, and `baseWarning`.
  Uses SQLite format 43.
- 80: Adds `keepDefaultMode` to `session-config`.
- 81: Adds `artifact-create`, `artifact-update`, and the [artifact viewer](#artifact-viewer). SQLite format 44.
- 82: Adds the `waiting` session status, `waits` in `status-watch` and `input-viewed`.
- 83: Replaces `project-move` with `project-reorder` and adds `totals` to `session-list`.
- 84: Replaces the `acp` plugin flag with `chatApprovals`, renames the live snapshot to `agent` and adds `forTurn` to approval requests.
- 85: Adds optional `resetCredits` to the `tool-usage` reply for Codex.
- 86: Removes `query` from `session-list`.
- 87: Adds `session-reorder-pins`. SQLite format 45.
- 88: Adds `GetServerInfo` and streams files over `Upload` in 1 MiB chunks.
  Raises the file limit to 128 MiB. SQLite format 46.
- 89: Makes `chat` writable in `settings-save`. `session-config` no longer changes the
  default session mode and drops `keepDefaultMode`.
- 90: Adds optional `lastUpdate`, `retry` and `reviewing` to live Codex turns in `chat-turns`.

## Source files

- [service.proto](../proto/bbflow/v1/service.proto) defines RPCs and requests.
  [model.proto](../proto/bbflow/v1/model.proto) defines the shared data.
  [view.proto](../proto/bbflow/v1/view.proto) defines controls and events.
- `internal/server/rpc.go` mounts the service and selects the view.
  `internal/server/api.go` implements unary calls. `internal/protocol/view.go`
  serializes writes and manages deadlines for the typed streams.
- `internal/client` and `web/src/protocol.ts` use the generated clients.
  See [code generation](DEVELOPMENT.md#connect-rpc).
