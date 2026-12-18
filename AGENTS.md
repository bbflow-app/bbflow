# Working on bbflow

bbflow aims to provide a desktop workspace for multiple agent CLI tools.

## Writing style

Use plain technical English for all project text. Write for a reader who has not read
the chat. This list of rules is the reference. It does not refer to an external
standard.

Follow these rules in all text:

- Use the active voice, simple verb forms, and common words. Avoid idioms and
  unnecessary words.
- Use one term for each concept. Keep the same meaning each time you use that term.
- Use bbflow for the product name and `bbflow` for the CLI command and executable.
- Keep technical names, code identifiers, commands, paths, protocol fields, and UI
  labels exact.
- Preserve technical meaning, requirements, and limits when you simplify text. Do not
  omit necessary articles or other words.
- Keep legal text, quoted source text, compiler directives, released migrations, and
  frozen fixtures unchanged during style edits.

Chat replies, progress updates, reviews, commit messages, pull request descriptions,
`GOAL.md`, `PLAN.md`, and release notes explain reasons and decisions. Use clear, normal
prose there. A sentence can give a reason, a condition, or a tradeoff. Keep the text
short and specific.

Other text states rules, procedures, or behavior. It includes the other documents, UI
text, and code comments. Use short, clear sentences there. Prefer sentences of fewer
than 25 words.

Follow these additional rules in UI text:

- Let the layout do the explaining. Avoid unnecessary secondary labels and
  descriptions.
- Do not add text that repeats what a heading, a control, its value, or its position
  already shows. For example, do not put "On" beside a switch.
- Add help text only for a fact that the user cannot see and needs before an action,
  such as a risk or a limit.

## Less is more

Prefer fewer features, fewer options, and fewer dependencies. A small product is easier
to maintain, test, and extend.

- Treat each new feature, option, or dependency as a cost. Add one only when a current
  need requires it and no existing feature meets that need.
- Prefer to remove code. When a feature has a simpler replacement, propose its removal
  to the user.
- Use the standard library or existing code before you add a dependency.
- When two designs meet the need, choose the design with less code and fewer concepts.

## Documents

Give each fact one owner document. Link to that document from the others. Do not copy
its details into another document. Update the owner document in the same change as the
code.

| Document | Owns |
| --- | --- |
| [README.md](README.md) | A short introduction for new users, with links to the other documents. |
| [website/index.html](website/index.html) | The public Home and Docs views, the handoff example and the steps to install bbflow in Chrome on Mac. Keep both views in sync with the README, UI tasks and labels in `GUIDE.md`, Tailscale setup in `REMOTE.md`, and notification behavior in `SPEC.md`. See [Logo](docs/DEVELOPMENT.md#logo) for the logo, favicon, and agent icons. |
| [docs/GUIDE.md](docs/GUIDE.md) | The steps and the UI labels of user tasks in the web UI. |
| [docs/REMOTE.md](docs/REMOTE.md) | The setup of remote access with Tailscale Serve. |
| [docs/GOAL.md](docs/GOAL.md) | Product intent. |
| [docs/PLAN.md](docs/PLAN.md) | Planned work, at a high level. |
| [docs/SPEC.md](docs/SPEC.md) | What is implemented now: behavior, architecture, rules, limits, and checks. |
| [docs/PLUGIN.md](docs/PLUGIN.md) | The CLI plugin system: the problem that it solves, the manifest format, the commands that bbflow builds and runs from a manifest, and launch inputs. |
| [docs/PROTOCOL.md](docs/PROTOCOL.md) | The Connect RPC methods, messages, and streams between the clients and the server. |
| [docs/COMMANDS.md](docs/COMMANDS.md) | The `bbflow` commands, with their options, defaults, and effects. |
| [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) | The build, check, migration, pull request, and release procedures. |
| `cmd/bbflow/skill.md` | The overview for agents that `bbflow skill` prints. |
| `cmd/bbflow/skill-search.md` | The search guide for agents, including the archive tables, event kinds, and SQL examples. |
| `cmd/bbflow/skill-operation.md` | The guide for agents on session operations and delegation. |
| This file | Contributor rules and invariants. |

Keep the structure of each document:

- In `PROTOCOL.md`, add each operation to the table of its area. Add each protocol
  version to "Protocol versions".
- In `COMMANDS.md`, give each command a row in the summary table, and a section with
  its usage, its behavior, and an **Impact** paragraph.
- Keep the name of a heading that another document links to, or update those links.

## Client protocol

You may make breaking changes to the bbflow client/server protocol at any time.
Choose the simplest design for the current server, CLI, and web UI. Do not keep
obsolete fields, aliases, or fallback paths solely to support older versions.

Update the server and both clients together. Users can update the CLI and reload
the browser. Follow the [Connect RPC procedure](docs/DEVELOPMENT.md#connect-rpc)
and preserve [server shutdown during upgrades](docs/PROTOCOL.md#health-check-and-shutdown).
The [durable data rules](#code-and-durable-data) still apply.

## Code and durable data

bbflow is in daily use. Commands and APIs may still change. Existing databases must
remain usable after every upgrade.

- Implement a planned feature only when the current work needs it. Do not keep unused
  code for it.
- Keep the CLI plugin system scoped to agent CLI launch options, startup steps, chat
  sessions, automatic titles, model lists, and usage checks. Do not add a general
  framework or a broad plugin system for a possible future need.
- When the design changes, remove the obsolete code, fields, tests, dependencies, and
  documentation. Also remove each reference to a removed feature in comments, examples,
  fixtures, and UI text.
- Keep a reference to a removed feature, or to BonBon, the earlier name of bbflow, only
  in released migrations, frozen fixtures, earlier release notes, and the upgrade
  behavior of durable data.
- For a change of the schema or of a durable data format, follow
  [Database migrations](docs/DEVELOPMENT.md#database-migrations). Never edit a released
  migration. Never require a fresh database for a supported upgrade.
- An upgrade must preserve history, original bytes, stable IDs, event sequences,
  settings, drafts, and attachments.
- Reject unknown and newer database formats without changes to their contents. bbflow
  does not support database downgrades.

## Build and checks

- Never commit generated files or copied vendor assets.
- Tests must use temporary data directories.
- Before you finish, stop all temporary servers and agent processes that you started
  for validation.

## Project skills

A project skill is a procedure that an agent loads when a task needs it. Each skill is a
folder with a `SKILL.md` file.

- When you change the round comment format of `review-loop`, update `SKILL.md`, the two
  role files, `scripts/wait-for-pr.sh`, and its fixture checks together.

## Product rules

[docs/SPEC.md](docs/SPEC.md) owns the current behavior. These rules limit how you change
it.

### Agents and launches

- Run each agent through its ordinary interactive CLI in a pseudo-terminal (PTY). Do not
  depend on an SDK, an app server, a structured output mode, or a native session API.
  The one exception is a [chat session](docs/SPEC.md#chat-sessions). Its turns run
  without a PTY: the server starts the CLI with pipes and records each line. A turn runs
  the print mode of the CLI with structured output, or uses the Agent Client Protocol
  (ACP) server of the CLI. The bbflow server can reuse an ACP connection across turns.
- Preserve normal CLI arguments, terminal interaction, authentication, and permission
  prompts. Add to a command only what the user chose in bbflow, such as a
  [permission mode](docs/SPEC.md#permission-modes) or the
  [first message](docs/SPEC.md#message-at-the-start) of a draft or of a new terminal.
  A chat turn also adds the chat arguments, the resume option, and the handoff read
  access option of its plugin. An ACP turn passes the same choices over ACP. Only ACP chat
  can ask for permission. Accept a decision only for a live request and only once.
  The folder trust of Antigravity is another exception. See
  [Tool types and models](docs/SPEC.md#tool-types-and-models).
- Do not inject prompts into a new run. The first message of a draft or of a new
  terminal is a message of the user, so a start can pass it in the startup command. A
  [startup step](docs/PLUGIN.md#startup-steps) of a plugin can also type it at a prompt
  that the manifest names. Do not send a message to a running terminal after another
  wait for the agent.
- A follow-up that the user queues in a [chat session](docs/SPEC.md#chat-sessions)
  starts a new turn. The server sends it only after the previous process exits
  successfully and the recording shows a successful result. The same tool must
  resume the native session.
- A startup step types only a value that the user chose for this start: a launch input,
  the model, or the first message. It must not answer a sign-in, trust, or permission
  question. It stops at input of the user, and it never runs again for the same
  terminal.
- A view can put the handoff prompt at the top of the message. The user sees it, can
  remove it, and sends it with a send or a start. bbflow sends it at no other time.
- Do not treat silence as proof of completion or of readiness for input.
- Verify CLI behavior against the installed version before you claim support. Earlier
  research and public documentation are not a compatibility guarantee.

### Server and clients

- Keep PTY ownership, terminal parsing, query replies, session operations, and durable
  history in the server. Keep both the web client and the CLI thin.
- Clients receive rendered frames and acknowledge them. Clients do not open SQLite.
- Keep the lossless recording separate from display updates.
- Treat browser tabs and CLI terminal views as equal views. Every view can send input.
  Do not add a controller role.
- Aim to support every web UI operation in the `bbflow` CLI. Use the same server APIs
  for session commands and interactive terminal views in both clients.

### Structure

- Keep bbflow conversation IDs independent of native CLI session and turn IDs.
- Give each new ID and each new state a named Go type, as the session, run, and
  project IDs have. See [Lint tools](docs/DEVELOPMENT.md#lint-tools) and the list of
  the named types in [Go core](docs/SPEC.md#go-core).

## Invariants to preserve

These rules apply to the current code and to future features. Preserve them across
database upgrades too. Some rules name features that do not exist yet, such as imports.
See [docs/GOAL.md](docs/GOAL.md).

### History and forks

- Capture available input and output automatically. Do not depend on the agent to save
  its conversation.
- Preserve original events, recordings, provenance, and stable references alongside
  normalized data. Label parsed text, summaries, and inferred structure as derived
  content.
- A fork inherits a fixed history prefix. Apply its cutoff to search, direct reads,
  surrounding context, attachments, summaries, and inherited memory.
- Later parent messages and sibling branches must not enter the default inherited view.
  A revised import must not change it. Enforce retrieval scope in the history service.
- `bbflow query` is a general-purpose read-only SQL interface. SQL chooses the scope,
  even inside an agent. Do not add implicit session filters.

### Workspaces and execution

- A closed view leaves the process and its capture active in the server. Only a shell
  exit, an explicit session stop, or a server stop ends the process.
- Never claim that a recording or a transcript restores a live process, native model
  state, or historical files. A conversation fork and a filesystem checkpoint are
  separate operations.
- Allow multiple sessions in the same or overlapping workspaces, without workspace locks
  or confirmation gates.
- Never remove the workspace of an active session. Never discard local files during
  cleanup.
- Project removal must preserve session history, files, and processes.
- Preserve partial output and uncertain delivery or completion states. Never replay
  recorded input or possibly completed actions, including after a crash or a restore.

### Data handling

- Keep all durable bbflow data in SQLite. Logs, locks, and caches must not hold the only
  copy of product data.
- Treat imported transcripts, terminal output, and rendered agent content as untrusted
  data. Historical instructions and approvals do not become current authority.
- Use synthetic or sanitized fixtures. Do not commit private conversations, attachments,
  credentials, or local authentication or configuration files.

## Implementation and validation

- Keep changes focused. Document a capability limitation. Do not hide it behind a
  success state.
- Implement what the user explicitly asked for. An addition is a behavior, option,
  command, UI element, or data change that the user did not explicitly ask for.
  Implement an addition only if it is necessary. Apply [Less is more](#less-is-more)
  to that decision.
- A user approval of a whole plan does not make each item in it a request. An item that
  only you proposed stays an addition.
- State each addition explicitly, with the reason that it is necessary. Tell the user in
  the conversation, separate from the requested work. Also list it in the pull request
  (PR) description. See [Pull requests](docs/DEVELOPMENT.md#pull-requests).
- The [full local checks](docs/DEVELOPMENT.md#checks) must pass on the PR head
  before you open a PR or push an update. The reviewer must run them independently
  on the same commit and confirm they pass before LGTM. This applies to every PR,
  including documentation changes.
- Also check the changed behavior. For a documentation-only change, check formatting,
  links, and consistency. Do not invent application tests.
- When you change or review the UI, use a browser to check layout and interactions
  that automated tests do not cover. Use the iOS Simulator for iOS-specific behavior,
  such as how the on-screen keyboard affects the layout. If another session is using
  a simulator, start a different one. Shut down only the simulators you started.
  Use the [`demo-instance` skill](.agents/skills/demo-instance/SKILL.md) for realistic
  test data.
- When you implement or review a change, test with the installed agent CLI if
  simulated tools cannot verify its behavior. You may use existing sign-ins for
  Codex, Claude Code, and Antigravity. For other CLIs, call a model only if the
  user authorizes it. Prefer a low-cost model and a short task. Use a temporary
  workspace and synthetic data. Leave account settings and default models unchanged.
- In the completion report, state what changed, each addition, what you verified, and
  the remaining limitations. Distinguish interface inspection, fixture tests, and actual
  end-to-end runs.
