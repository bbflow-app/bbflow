# Tools, models, permission modes, and plugins

## Built-in tools

Each instance has **Shell** and one built-in session tool for each built-in agent CLI.
**Apple** (`/usr/bin/fm`) is a built-in title-only plugin, without a session tool.

| Name | Command without a CLI path | Type |
| --- | --- | --- |
| **Shell** | None. It starts the shell of the session. | None |
| **Codex** | `codex --no-alt-screen` | `codex` |
| **Claude Code** | `claude` | `claude` |
| **Antigravity** | `agy` | `agy` |
| **Pi** | `pi --tui-mode regular` | `pi` |

- Only a change to an external plugin adds or removes a tool. bbflow
  keeps the name, the type, and the command of each plugin tool. The user sets only its
  CLI path, its defaults, and its switch. See [Settings](../PROTOCOL.md#settings).
- A tool that is off stays saved. It is not a choice for a new draft, a new
  terminal, or the default tool. A draft that chose it keeps it.
- When the default tool turns off or leaves the list, Shell becomes the default tool,
  or the first other tool that is on when Shell is off. The last tool that is on cannot
  turn off or leave the list while it is the default tool.
- At its first start, the server turns on each built-in plugin tool whose CLI it finds.
  It runs this check once, before it takes requests, and it keeps the settings revision.
  A failed check turns on no tool. Later starts do not turn a tool on or off.
- The database migrations add the tools of the built-in plugins with sessions. See
  [Database migrations](../DEVELOPMENT.md#database-migrations).

## CLI plugins

A CLI plugin is a JSON manifest that tells bbflow how to start an agent CLI and how to
use its options. [PLUGIN.md](../PLUGIN.md) has the manifest format and the commands that
bbflow builds and runs. The built-in plugins (`codex`, `claude`, `agy`, `pi`, and
title-only `apple`) use the same format. The bbflow binary includes them in
`internal/plugin/builtin/`. SQLite stores the external manifests in `external_plugins.manifest`.
Use [`bbflow plugin`](../COMMANDS.md#manage-plugins) to install a plugin, update its
manifest, or remove it. **General** offers [published updates](install-update.md#release-check)
for installed plugins that provide them.

bbflow reads and saves `apiVersion` 3.
One [executable plugin](../PLUGIN.md#executable-plugins) can supply several tools.
SQLite stores one manifest per plugin. The registry indexes each tool by its own ID.

## Plugin install, update, and removal

A single transaction registers, updates or removes all tools of a plugin. A conflict
with a tool or plugin ID of another plugin rejects the change. The plugin ID selects
the manifest to replace or remove. Each tool ID identifies its saved settings.
Omitting a tool on an update requires an explicit reset. A removal keeps the
executable and session history.

- A new plugin tool starts off unless the user passes `--enable`. It gets the ID
  `plugin-<id>`, or a random ID when that ID is taken. It
  gets the name of the manifest, with ` (plugin)`, ` (plugin 2)`, and so on when that
  name is taken.
- `bbflow plugin add` sends the bytes of the file without new escapes, so
  `bbflow plugin validate` and `plugin add` apply the same size limit.
- An update keeps the CLI path, the profiles, and the switch of the plugin tool. It
  fails when it makes a saved setting invalid unless the user passes
  `--reset-invalid-defaults` to `bbflow plugin add`.

  | Saved setting | Invalid when the update | The reset |
  | --- | --- | --- |
  | Send the first message at startup | removes the last way to send it through an argument or startup step | Keeps the first message in the editor. |
  | A model, effort, or permission mode of a profile of the plugin tool | does not accept it | Clears it, and keeps the profile. |
  | The plugin tool, when it is on, is the default tool, or has profiles or a CLI path | removes `terminal` | Removes the tool and its profiles. Shell or the first other tool that is on becomes the default tool. |
  | The title tool | removes `title` | Turns automatic titles off. |
  | The title model and effort | does not accept them, or makes the title command with them and the CLI path longer than 1,000 bytes | Sets the defaults of `title`. |

- An update that removes `terminal` from a plugin tool without such settings removes
  the tool. An update fails, also with the reset, when it removes `terminal` from the
  default tool while no other tool is on and Shell is off. It also fails, also with the reset,
  when the title command of the title tool, with the defaults of `title` and the CLI
  path, has more than 1,000 bytes.
- An install or an update fails when the startup command of the plugin tool, with its
  saved CLI path, has more than 1,000 bytes.
- A removal deletes the manifest and the plugin tool. The default tool and automatic
  titles change as for a reset. A draft of the plugin stays editable, but it cannot
  start until the user chooses another tool or adds the plugin again.
- After each change, the server increments `pluginsRevision` and sends it on
  `status-watch`. It builds the plugin registry from the saved manifests for each
  request, and it uses no model list or usage report of an earlier revision. Open views
  read the plugins and the title tools again. They drop the model lists and the late
  replies of earlier revisions. The [tool options dialog](continue.md#bar-of-a-new-terminal)
  keeps its tool and pending choices and shows the current command, or selects the
  default tool when its tool is gone.

## Plugin commands and Start

- One Go command builder (`internal/plugin/command.go`) builds every startup, chat, and
  title command. Clients call `tool-preview` and build no shell line. A preview shows
  the command after a `$`, which a copy leaves out. The preview of a chat draft and of
  the next turn of a chat shows the command of a chat turn. See [Commands that bbflow
  builds](../PLUGIN.md#commands-that-bbflow-builds).
- At Start, the server checks that the plugin of a draft is installed, has sessions, and
  accepts the choices of the draft. Start builds the options from the manifest at that
  time, with the bindings of the mode of the draft. A draft that fails the check stays
  editable.

## Limits of CLI plugins

- An instance holds at most 50 external tools, including title-only tools.
- One saved external manifest that fails the rules stops the plugin features of the
  instance. A release that makes the manifest rules stricter must migrate
  `external_plugins.manifest`. See
  [Database migrations](../DEVELOPMENT.md#database-migrations).
- See [Limits](../PLUGIN.md#limits) in PLUGIN.md for the limits of a manifest.

## Tool program

A plugin tool has an optional **CLI path**. The program of a plugin is this path, or
the manifest `program` when the path is empty. A title-only plugin always runs its
`program`. bbflow runs the program for sessions, the [model list](#model-lists), the
check for the CLI, the [title command](titles.md#title-models), and the [usage
check](usage.md#checks-of-each-cli).

A session runs in the shell of the session, which reads the startup files of the user.
The model list, the usage check, and the check for the CLI run with `/bin/sh`, and the
title command runs with `$SHELL -c`. Thus a plain name can work in a session and fail
elsewhere. A CLI path serves all uses.

The check for the CLI runs `command -v` at the first start and when Settings opens. A
plain name must be on the PATH of the server, and a path must name an executable file.
The check does not tell if the user is signed in.

A CLI path has at most 500 characters: letters, digits, and `_ . / ~ + @ -`. The shell
does not interpret it, except a `~` at its start. A path with a folder starts with `/`
or `~/`.

## Tool types and models

Each session tool has a type, its plugin ID, such as `codex` or `namespace/name`. Shell
has no type. A plugin tool keeps defaults only for the capabilities of its manifest. An
empty value adds no option, so the CLI uses its default. The launch adds the options at
the end of the command, so the command must end with the agent call. The options of the
[permission mode](#permission-modes) follow. An external plugin takes its options from
its manifest. See [Startup command](../PLUGIN.md#startup-command).

| Type | Model option | Effort option |
| --- | --- | --- |
| Codex | `--model MODEL` | `-c model_reasoning_effort=EFFORT` |
| Claude Code | `--model MODEL` | `--effort EFFORT` |
| Antigravity | `--model MODEL-EFFORT`, or `--model MODEL` without an effort | Part of the model ID |
| Pi | `--model PROVIDER/MODEL` | `--thinking EFFORT` |

The server rejects a model, an effort, or a permission mode for Shell or for a plugin
without that capability. It also rejects a permission mode of another type, and an
Antigravity effort without a model. The [manifest rules](../PLUGIN.md#manifest-reference)
keep the names safe in a shell line. Pi runs in its regular mode, so that its output
reaches the scrollback.

Antigravity asks whether the user trusts each folder that its settings do not list.
Thus, when the workspace of the Antigravity tool is in a [managed worktree](launch.md#checkout),
the launch adds `--settings '{"trustedWorkspaces":["WORKSPACE"]}'` after the model and
permission options. It does so for the first terminal of a draft with its own worktree
or of a sub-session in the worktree of its parent, and for a new terminal in a session
whose workspace is in a managed worktree.

`WORKSPACE` is the canonical workspace path, which can be a project subfolder.
Antigravity trusts only the exact folder where it starts. The JSON writes a backslash as
`\u005c` and a single quote as `\u0027`, so that sh, bash, zsh, and fish pass the
same text. Antigravity uses the option for that session only, and it does not save it.
A chat turn of Antigravity gets no trust option. See [ACP turns](chat.md#acp-turns).

## Model lists

Drafts, new terminals, profiles, and automatic titles share the Preact
[model picker](../../web/src/model-choice.tsx). A refresh keeps the menu options
whose values stay in the list.

The **Model** menus suggest the models of each type. **CLI default** adds no option, and
**Other…** takes any model name. A saved model that the list does not have stays a
choice. The server runs a list command and keeps its list for 10 minutes, until a
request with `refresh`, a change of the program, an install, an update, or a removal of
any plugin, or a server restart. A CLI can get new models without an update, so a list
expires. A failed command keeps no list. A page reuses a list of the server for 1 minute.
After that, a picker asks the server again when it shows a type, and Settings asks for
the list of the title tool when it opens. Settings and its profile editor send no list
request while they are closed, also after a plugin change. The picker shows its last
list until the reply, and it keeps that list after a failed request. See
[Model lists and usage limits](../PROTOCOL.md#model-lists-and-usage-limits) for
`tool-models`.

| Type | Source | Result |
| --- | --- | --- |
| Codex | `codex debug models`, format `codex-models` | The models with `visibility` `list`, with their efforts and default effort. |
| Antigravity | `agy models`, format `agy-models` | Lines of an ID, a tab, and a name. IDs such as `gemini-4-neon-high` join to the model `gemini-4-neon` with its efforts. |
| Pi | `pi --list-models --offline`, format `pi-models` | A table with a header. Each row gives the model ID `PROVIDER/MODEL`. A model with `yes` in `thinking` has the efforts `off`, `minimal`, `low`, `medium`, `high`, `xhigh`, and `max`, without a default. |
| Claude Code | `claude -p --safe-mode` with an `initialize` control request in stream-json, format `claude-models` | The aliases, such as `opus`, each with the name of its current model. Then the full model names. Each model has its efforts. The list leaves out the older models that Claude Code marks as `overflow`. |
| External plugin | `models` of the manifest | See [Output formats](../PLUGIN.md#output-formats). |

## Limits of tool types and models

- A browser waits 35 seconds for a model list.
- The model request of Claude Code sends no message to a model. `--safe-mode` keeps the
  hooks, plugins, and MCP servers of the user off. The model settings of the user still
  apply. A Claude Code that is not signed in lists only its aliases and their models.
- The start event records the startup command with its options. A change of the model
  or the mode inside the agent, such as `/model`, `/permissions`, or Shift+Tab in Claude
  Code, is not recorded.
- The trust option depends only on the workspace path. Thus Antigravity starts trusted
  in each managed worktree, also when the user never trusted the project folder or
  declined it. Antigravity can then read, edit, and run the committed files of the base
  without the question. A remote base can bring commits that the user has not seen
  locally. See [Base and fetch](launch.md#base-and-fetch).
- Only the built-in Antigravity tool gets the trust option. An external plugin that
  runs `agy`, and `agy` typed in Shell, still ask about the folder.
- The launch leaves out the trust option when it would make the command longer than
  1,000 bytes, also with a [message at the start](launch.md#message-at-the-start). Antigravity
  then asks about the folder.
- `pi --list-models` lists the catalog models of each provider that has credentials,
  also models that the account cannot use. It ignores the `enabledModels` setting and
  the `--models` option of Pi.
- The list of Pi tells only whether a model thinks, so each model that thinks lists all
  seven efforts. The help of Pi 1.8.0 says that Pi clamps `--thinking` to the model.
- Pi asks whether the user trusts a folder that has project resources of Pi, such as
  `.pi/settings.json`, or `.agents/skills` in it or in a parent folder. bbflow does not
  answer for Pi. Thus Pi can ask in each new managed worktree, and a first message waits
  for the answer.
- These behaviors were verified with Codex 0.171.0, Claude Code 2.1.354, Antigravity
  CLI 1.5.18, and Pi 1.8.0. Other versions can change them. `codex debug models` is a
  debugging command of Codex. The help of Claude Code does not describe the `initialize`
  request.

## Permission modes

The **Permissions** menu chooses how the agent asks before it acts. A plugin tool has it
when its plugin declares `permissions`. **CLI default** adds no option, so the
CLI uses its own setting, such as `approval_policy` in `~/.codex/config.toml`. The other
choices are the modes of the type, with the names that each CLI shows. The settings save
the value. The launch adds the options after the model and effort options:

| Type | Choice | Value | Options |
| --- | --- | --- | --- |
| Codex | **Ask for approval** | `ask` | Terminal uses `--sandbox workspace-write --ask-for-approval on-request -c approvals_reviewer=user`. Chat uses `workspace-write`, `on-request` and reviewer `user`. |
| Codex | **Approve for me** | `approve-for-me` | Terminal uses `--approve-for-me`. Chat uses `workspace-write`, `on-request` and reviewer `auto_review`. |
| Codex | **Read Only** | `read-only` | Terminal uses `--sandbox read-only --ask-for-approval on-request -c approvals_reviewer=user`. Chat uses `read-only`, `on-request` and reviewer `user`. |
| Codex | **Full Access** | `full-access` | Terminal uses `--sandbox danger-full-access --ask-for-approval never`. Chat uses `danger-full-access` and `never`. |
| Claude Code | **Manual** | `manual` | `--permission-mode manual` |
| Claude Code | **Accept edits** | `accept-edits` | `--permission-mode acceptEdits` |
| Claude Code | **Plan** | `plan` | `--permission-mode plan` |
| Claude Code | **Auto** | `auto` | `--permission-mode auto` |
| Claude Code | **Don't Ask** | `dont-ask` | `--permission-mode dontAsk` |
| Claude Code | **Bypass Permissions** | `bypass-permissions` | `--permission-mode bypassPermissions` |
| Antigravity | **Accept edits** | `accept-edits` | `--mode accept-edits` |
| Antigravity | **Auto** | `auto` | `--mode auto` |
| Antigravity | **Plan** | `plan` | `--mode plan` |
| Antigravity | **Skip permissions** | `skip-permissions` | `--dangerously-skip-permissions` |
| Pi | **Read only** | `read-only` | `--tools read,grep,find,ls --no-extensions --no-mcp` |

The Codex choices are those of its `/permissions` menu. **Ask for approval** and **Read
Only** select the user as the reviewer, so a saved `approvals_reviewer = "auto_review"`
does not change them. Pi has no approval prompts, and **CLI default** gives Pi the tools
of its settings. The title tools have no permission mode. Their commands set their own
limits. See [Title models](titles.md#title-models).

## Limits of permission modes

- The table is fixed in the bbflow release. The terminal options come from the help of
  Codex CLI 0.172.0, Claude Code 2.1.332, Antigravity 1.5.18, and Pi 1.8.0. Another
  version can rename or remove a mode. The CLI then shows its error in the terminal.
- With **CLI default**, Codex can keep the sandbox and policy of the
  previous turn, including **Full Access**.
- The CLI decides if a mode is available, for example by an account or a policy. A
  mode can ask for a confirmation in the terminal.
- bbflow does not limit the choice of a mode. The help of each CLI says that **Full
  Access**, **Bypass Permissions**, and **Skip permissions** skip its approval or
  confirmation prompts.
- Pi 1.8.0 keeps MCP tools with `--tools` alone. **Read only** also disables MCP
  and extensions in both modes. This limits the tool list. It provides no OS sandbox.
