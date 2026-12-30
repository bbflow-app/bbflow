# bbflow CLI plugins

A CLI plugin tells bbflow how to start an agent command-line interface (CLI) and how to
use its options. This file describes the problem that plugins solve, what a plugin can
declare, the manifest format, the commands that bbflow builds and runs from a manifest,
and how an executable plugin supplies several tools.

If you ship one executable for several tools, start with
[Executable plugins](#executable-plugins). For an existing plugin, see
[Publish a plugin update](#publish-a-plugin-update).

Other documents cover the rest of the plugin system:

- The note [CLI plugins](notes/tools.md#cli-plugins) has the server rules: the built-in
  manifests, the storage, and the effects of an install, an update, and a removal.
- [Add a CLI plugin](GUIDE.md#add-a-cli-plugin) shows how to install a plugin and find its tools.
- [Manage plugins](COMMANDS.md#manage-plugins) has the `bbflow plugin` command.

## The problem

bbflow runs each agent through its ordinary interactive CLI in a terminal. It does not
use a software development kit (SDK), an app server, or a structured output mode. A
[chat session](#chat-sessions) is the one exception. It runs the print mode of the CLI
with structured output, the Agent Client Protocol (ACP), or the Codex app server.
See the [design rules](SPEC.md#design-rules).

Each CLI spells the same choices in its own way. For example, Codex takes a thinking
effort as `-c model_reasoning_effort=EFFORT`, Claude Code as `--effort EFFORT`, and
Antigravity as a part of the model ID. The permission modes, the first message, the
headless prompt of a title, the model list, and the usage check differ too. Some CLIs
also need a value for each start, such as the issue key of a ticket, and some ask for
it at a prompt after they start. One CLI can also take a choice in two ways:
Antigravity takes the model of a terminal as `--model`, and the model of a chat turn
over ACP. Without a plugin, each CLI needs code in bbflow.

A plugin solves this with data. Its manifest declares the options of the CLI. bbflow
builds each command from the manifest and the choices of the user. The built-in tools
use the same format, so a new CLI needs no change to bbflow.

A plugin is also the only way to add a tool or a title tool. A variant of a CLI with
other options, such as `codex --search`, is a plugin with `terminal.args`. Another
title command is a title-only plugin with `program` and `title.args`. A command
that needs shell syntax, such as a pipe, needs a wrapper script as `program`. To run a
command one time, type it in a Shell session.

## Principles

- A manifest is data. bbflow formats each argument, so that a choice of the user never
  becomes shell syntax.
- A manifest has two parts. The choices are what the user selects. The modes are the
  commands that bbflow builds. Each mode tells how each choice reaches the CLI in its
  command, and no mode reads the arguments of another mode.
- bbflow adds to a command only what the user chose: a model, an effort, a permission
  mode, the values of the launch inputs, and the first message. A chat turn also gets
  the chat options of the plugin. A [startup step](#startup-steps) types only such a
  value, at a prompt that the manifest names.
- A plugin runs no code in the server. Its model list and usage commands run as
  separate processes, with a time limit and an output limit. Its CLI can be a wrapper
  script.
- The plugin system stays small. It covers launch options, launch inputs, startup
  steps, chat sessions, automatic titles, model lists, and usage checks. See
  [Tools and plugins](SPEC.md#tools-and-plugins).
- Only the built-in `agy` plugin gets the folder trust option of a managed worktree.
  Only the built-in print mode plugins get [native attachments](#chat-sessions).
  External print mode plugins receive quoted paths.

## What a plugin can declare

Each tool has sessions, automatic titles, or both.

| Capability | Manifest field | Effect in bbflow |
| --- | --- | --- |
| Sessions | `terminal` | A plugin tool in **Tools & profiles** with a CLI path. |
| Model and thinking effort | `models`, with `model` and `effort` in each mode | The **Model** and **Thinking effort** menus, and the model of the title tool. |
| Permission modes | `permissions`, with `permissions` in `terminal` and `chat` | The **Permissions** menu. |
| First message | `terminal.message` | The start passes the message of the draft in the startup command. |
| Launch inputs | `inputs`, with `inputs` in `terminal` and `chat` | A required field in the draft and in the tool options dialog. |
| Startup steps | `terminal.startup` | bbflow types a launch input, the model, or the first message at a prompt of the CLI. |
| Environment variables | `env` in each mode | The command of the mode sets fixed variables for the CLI. |
| Chat sessions | `chat` | The tool is a choice of the **Chat** mode of a draft. |
| Codex chat | `chat.protocol` | Each turn runs a Codex app server over standard input and output. |
| Chat over ACP | `chat.protocol` | A chat turn talks to the ACP server of the CLI. |
| Automatic titles | `title` | A choice in **Automatic titles**. |
| Usage check | `usage` | The tool in the **Usage** dialog. |

A profile holds a choice of the model, the effort, and the permission mode. See
[Profiles](notes/settings.md#profiles).

## Manifest reference

An external manifest is one JSON object of at most 128 KiB, with no unknown fields. An
[executable plugin](#executable-plugins) declares a list of tools. A single tool can
use these fields directly. Each tool needs `terminal`, `title`, or both.

| Field | Rule |
| --- | --- |
| `apiVersion` | `3`. bbflow reads no other version. |
| `id` | `<namespace>/<name>`. The namespace has 1 to 32 characters and the name 1 to 60, of `a` to `z`, `0` to `9`, and `-`. Each starts with a letter or a digit. So `plugin-<id>` fits the 100-byte tool ID limit. The namespaces `bbflow` and `builtin` are reserved. |
| `name` | A display name of 1 to 200 characters, without control characters, and without a space at the start or the end. The other names of a manifest have the same rule. |
| `icon` | Optional square PNG data URL starting with `data:image/png;base64,`. The decoded file can have at most 16 KiB and each side at most 128 pixels. |
| `program` | The default program: a name on the PATH, or a path that starts with `/` or `~/`. It follows the [CLI path](notes/tools.md#tool-program) rules. |
| `models` | Optional `{ source, items, command, format, efforts }`: the model list, for sessions and automatic titles. `source` is `static` or `command`. A `static` list needs `items`, a list of `{ id, name, efforts, default }` with the fields of the [model list format](#output-formats). Unlike a list command, each item needs a `name`, and a second item with the same `id` is an error. A `command` list needs `command`, and it can name the output `format` of the command. `efforts` lists the thinking efforts that the CLI accepts with any model. It needs `effort` in the modes. A repeated effort in an item or in `efforts` is an error. |
| `permissions` | Optional list of `{ id, label }`: the permission modes, with `terminal` only. `id` is a lowercase ASCII slug of 1 to 50 bytes, unique in the list. `label` follows the rules of `name`. |
| `inputs` | Optional list of at most 8 [launch inputs](#launch-inputs), `{ id, label }`, with `terminal` only. `id` has the rules of a permission `id` and is unique in the list. `label` follows the rules of `name`. |
| `terminal` | Optional [mode](#modes) with `startup`. It gives the plugin sessions and a plugin tool in the `tools` table. Its command is the [startup command](#startup-command) of an interactive terminal. `startup` is a list of at most 8 [startup steps](#startup-steps). |
| `chat` | Optional [mode](#modes) with `protocol`, `resume`, and `handoff`, with `terminal` only. It gives the plugin [chat sessions](#chat-sessions). |
| `title` | Optional [mode](#modes) without `permissions` and `inputs`, and with `name`, `defaultModel`, and `defaultEffort`. It gives the plugin automatic titles. `name` is the name of the plugin in **Automatic titles**. `defaultModel` and `defaultEffort` need `models`. See [Title command](#title-command). |
| `usage` | Optional `{ command, format }`, with `terminal` only. `command` prints the usage report, and `format` can name its output format. |

### Modes

A mode describes one command of the plugin: the startup command of a terminal, the
command of a chat turn, or the title command. A mode has these fields, and each one is
optional:

| Field | Rule |
| --- | --- |
| `env` | An object of [environment variables](#environment-variables) that the command sets for the CLI. A variable name has 1 to 100 letters, digits, and `_`, and it does not start with a digit. A value has the rules of a token. |
| `args` | An argument list that follows the program, before the arguments of the choices. |
| `model` | A binding whose `args` have `{model}` once. |
| `effort` | `{ style, args }`. `style` is `separate`, with `args` that have `{effort}` once, or `model-suffix`, without `args`, which adds `-<effort>` to the model ID. |
| `permissions` | An object with one binding for each `id` of `permissions`. The `args` of a binding are the options of that permission mode, and they can be empty. Not in `title`. |
| `inputs` | An object with one binding for each `id` of `inputs`. The `args` of a binding have `{value}` once. Not in `title`. |
| `argsSuffix` | An argument list that follows the arguments of the choices. |
| `message` | `{ style, flag }`. It tells how the command gets its message as its last argument. `style` is `positional-after-dash`, without `flag`, or `flag-equals`, with a `flag` such as `--prompt-interactive`. |

A binding is `{ args }`. Its argument list delivers one choice to the CLI. In a chat
with the `acp` protocol, the binding of a permission mode can be `{ mode }` instead:
the ID of the ACP session mode that the turn sets.

- Each mode delivers each choice of the manifest, so that a choice of the user works in
  each mode. A choice has one way to the CLI in each mode. That way is a binding, with
  two exceptions:
  - In `terminal`, a [startup step](#startup-steps) can type a launch input, the model,
    or the first message. Then the terminal has no binding for that choice.
  - In a chat with `acp` or `codex`, the turn passes the model, the effort, and the
    message over the protocol. Then the chat has no `model`, `effort`, or `message`.
- A mode binds no choice that the manifest does not have.
- A plugin has thinking efforts when a mode has `effort`. Then each mode needs
  `effort`, except a chat with `acp` or `codex`. Each `effort` has the same style,
  because the views offer one list of efforts for a tool in each mode.
- With the `model-suffix` style, an effort needs a model in each mode, also in a chat
  with the `acp` protocol. Thus a profile, a draft, and the next turn accept the same
  choices in a terminal and in a chat.
- The message of `terminal` is the first message of a draft or of a new terminal.
  Without `terminal.message` and without a `{message}` step, the tool takes no first
  message at its start. See [Chat sessions](#chat-sessions) for the message of a turn.
  The message of `title` is
  the title request. Use `title.message` for a CLI that reads a headless prompt only
  from an argument.
- An argument list is a list of tokens. A token is valid UTF-8 without control
  characters, single quotes (`'`), or backslashes (`\`).
- `models.command`, `usage.command`, the startup command, and the title command are each
  one line of at most 1,000 bytes. The limit also applies after bbflow adds the CLI
  path, the model, and the effort. A title tool with a model that makes its command
  longer fails in the preview, in the test, and in each run.
- A model name has at most 200 letters, digits, and the characters `. _ : / @ + -`, and
  it starts with a letter or a digit. An effort name is one lowercase word.

The built-in manifests are examples of the format:
[codex.json](../internal/plugin/builtin/codex.json),
[claude.json](../internal/plugin/builtin/claude.json),
[agy.json](../internal/plugin/builtin/agy.json),
[pi.json](../internal/plugin/builtin/pi.json), and
[apple.json](../internal/plugin/builtin/apple.json).

## Commands that bbflow builds

bbflow replaces `{model}`, `{effort}`, and `{value}` in the tokens of the manifest. It
puts single quotes around a token with whitespace, a shell metacharacter, `~`, or a
leading `=`. Tokens cannot have `'` or `\`. Thus sh, bash, zsh, and fish read the same
arguments. An empty choice adds no option.

The command of each mode starts with these parts, in this order:

1. The [environment variables](#environment-variables) of the mode, as `NAME=value`
   words.
2. The program: the CLI path of the tool, or `program`.
3. The `args` of the mode.
4. The arguments of the chosen model and effort: the `args` of `model`, then the `args`
   of `effort`. With the `model-suffix` style, the effort is a part of the model ID
   instead.
5. The `args` of the binding of the chosen permission mode.
6. The `args` of the binding of each [launch input](#launch-inputs), in the order of
   `inputs`.
7. The `argsSuffix` of the mode.

A choice without a binding adds nothing to the command.

### Startup command

The startup command of a session is the command of `terminal`. After parts 1 to 7, it
has these parts:

1. Only for the built-in `agy` plugin in a managed worktree: the trust option. See
   [Tool types and models](notes/tools.md#tool-types-and-models).
2. Only with a first message: `FLAG="$(cat FILE)"` or `-- "$(cat FILE)"`, with the style
   of `terminal.message`. FILE is a private file with the message. See [Message at the
   start](notes/launch.md#message-at-the-start).

bbflow types this command into the shell of the session. The command preview of a
draft shows parts 1 to 7 before the start. For a chat draft, it shows these parts of
the command of `chat`. The start event records the whole command. A
[chat turn](#chat-sessions) adds other parts. After the command, the
[startup steps](#startup-steps) of the plugin type their values.

### Title command

The title command is the command of `title`. It has no permission mode and no launch
inputs, so parts 5 and 6 are empty. After part 7, it has this part:

1. Only with `title.message`: `FLAG="$(cat)"` or `-- "$(cat)"`, so that the CLI gets the
   request as an argument.

The program is the CLI path of the tool for a plugin with sessions, or `program` for a
title-only plugin. bbflow sends the request on standard input. It reads the title from a
line of standard output that starts with the word `bbflow-title`. See
[Session titles](notes/titles.md#session-titles) for the request and the time limit.

### Environment variables

The `env` of a mode sets environment variables for each command of that mode. Each
value is fixed in the manifest.

- The command starts with a `NAME=value` word for each variable, in the order of the
  names. sh, bash, zsh, and fish 3.1 or later set such a variable only for that command.
- The `env` of one mode does not apply to another mode. The model list and usage
  commands get none of them.
- The variables are in the command preview, in the recording, and in the start event,
  as the other options are. A variable is not for a secret.

## Commands that bbflow runs

For a single-tool manifest, bbflow runs `models.command` and `usage.command` with
`/bin/sh -c`, even when `$SHELL` names another shell. For an
[executable plugin](#executable-plugins), bbflow calls `model-list` and `usage` directly.
Both forms run in an empty temporary folder with the server environment.
bbflow adds these variables to model list and usage commands.

| Variable | Value |
| --- | --- |
| `BBFLOW_PLUGIN_API` | `3`, the `apiVersion` that this bbflow reads. |
| `BBFLOW_PLUGIN_ID` | The tool ID. |
| `BBFLOW_PROGRAM` | The [program](notes/tools.md#tool-program) of the plugin, with a leading `~/` expanded. |
| `BBFLOW_NOW` | Only usage commands receive the time of the check in UTC RFC 3339 format. |

A model list command has 30 seconds and 4 MiB of output. A usage command has 20 seconds
and 1 MiB. A command that ends with an error fails, also after it printed a valid
output. `bbflow plugin validate --test-commands` runs both commands of a manifest file.

### Output formats

Without `format`, `models.command` prints a model list as JSON, `{ models, efforts }`:

- `models` is a list of at least one `{ id, name, efforts, default }`. `id` is a model
  name. `name` is the display name, and it defaults to `id`. `efforts` lists the efforts
  of the model. `default` is the effort of the CLI without an effort option, and it is
  one of `efforts`. A second model with the same `id` is ignored.
- `efforts` lists the efforts of any model. Without it, the server uses
  `models.efforts`.

Without `format`, `usage.command` prints a usage report as JSON,
`{ plan, groups: [{ name, windows: [{ label, model, used, resets }] }] }`. `used` is a
required finite percentage from 0 to 100, and bbflow rounds it to one decimal. A missing
`used`, `null`, or a value outside that range is an error. `resets` is an optional time
in RFC 3339 format.

A `format` names the output of a built-in CLI, and the server reads it. The built-in
manifests use these formats, and an external manifest can use them too:

| `format` | Field | Output |
| --- | --- | --- |
| `codex-models` | `models` | `codex debug models`. See [Model lists](notes/tools.md#model-lists). |
| `claude-models` | `models` | The stream-json output of `claude -p` for an `initialize` control request. See [Model lists](notes/tools.md#model-lists). |
| `agy-models` | `models` | `agy models`. See [Model lists](notes/tools.md#model-lists). |
| `pi-models` | `models` | `pi --list-models`. See [Model lists](notes/tools.md#model-lists). |
| `codex-usage` | `usage` | A JSON-RPC session with `codex app-server`. See [Checks of each CLI](notes/usage.md#checks-of-each-cli). |
| `claude-usage` | `usage` | Text from `claude -p /usage --no-session-persistence`. |
| `claude-usage-json` | `usage` | Structured report from `claude -p /usage --no-session-persistence --output-format stream-json --verbose`. See [Checks of each CLI](notes/usage.md#checks-of-each-cli). |
| `agy-usage` | `usage` | `agy -p /usage --output-format json`. See [Checks of each CLI](notes/usage.md#checks-of-each-cli). |

## Launch inputs

A plugin can declare launch inputs in `inputs`, such as the issue that its CLI works
on. A launch input is a text value that each start of the plugin tool needs. The draft
and the tool options dialog show a field for each input of the selected tool. See
[Manifest reference](#manifest-reference) for the manifest rules.

- Each input is required. **Start terminal**, **Start chat**, and **Start new terminal** stay off until
  each field has a value. The server checks this again at `session-start`,
  `session-continue`, `chat-start`, and `chat-send`, so a client cannot skip it. A draft
  saves without a value.
- A value has the rules of a model name, so the shell reads it without quotes. The view
  removes the spaces at the ends of a value. An empty value is the same as no value.
- The command of a mode has the `args` of the binding of each input with `{value}`
  replaced. See [Commands that bbflow builds](#commands-that-bbflow-builds). The command
  preview shows the command with the values that the form has.
- An input without a binding in `terminal` is not in the startup command. A
  [startup step](#startup-steps) types its value at a prompt of the CLI. In the
  terminal, each input has a binding or a step, not both. A chat has no steps, so it
  needs a binding for each input.
- A draft saves its values in its preparation. While the plugin is missing, a save of
  another field keeps the values, and a later install shows them again.
- A plugin update can remove an input. The draft keeps the value until its next save,
  and a start before that save fails.
- The start event records the values in `inputs`. The tool options dialog fills
  them in. See [Continue in a new terminal](notes/continue.md#continue-in-a-new-terminal). A new
  draft, a sub-session, and a fork start with empty fields.
- Shell has no inputs. A profile holds no input values. The title,
  model list, and usage commands get no input values.

### Limits of launch inputs

- A plugin has at most 8 inputs. A manifest cannot declare an optional input.
- bbflow checks only the form of a value. The CLI checks whether the value exists, and
  it shows its error in the terminal.
- A value cannot have a space, a quote, or another shell character. A CLI that needs
  such a value needs a wrapper.
- A value is in the command or in the typed input of a startup step. It is also in the
  recording and in the start event. An input is not for a secret.

## Startup steps

Some CLIs ask for a value after they start. For example, a CLI asks for an issue key,
or it takes its model only as a command at its prompt. A plugin declares startup steps
in `terminal.startup` for such a CLI. bbflow then types the values in the terminal, as
the user would. The built-in plugins have no steps.

A step is `{ expect, send, confirm }`:

| Field | Rule |
| --- | --- |
| `expect` | A pattern. The step waits until the output of the terminal matches it. |
| `send` | One line with one placeholder. It has at most 200 bytes, no control character, and no other brace. bbflow types the line, then a carriage return. |
| `confirm` | A pattern. After the line, the step waits until new output matches it. It can have the placeholder of `send`, which then matches the typed value as literal text. |

The placeholder of `send` selects what the step types:

| Placeholder | Typed value | Rules |
| --- | --- | --- |
| `{input.ID}` | The value of the [launch input](#launch-inputs) `ID`. | `terminal.inputs` has no binding of the input. The step needs `confirm`. |
| `{model}` | The chosen model. With the `model-suffix` style of `terminal.effort`, the model and its effort. | The terminal has no `model`. The step needs `confirm`. |
| `{message}` | The first message of the user. | `send` is only `{message}`. The step is the last step, and it has no `confirm`. The terminal has no `message`. |

- A pattern is a regular expression of the Go `regexp` package (RE2 syntax) of at most
  500 bytes. It must not match empty text. The limit applies to the pattern of the
  manifest, before bbflow puts a value in place of its placeholder.
- Each placeholder is in at most one step.
- The steps belong to the terminal. A chat turn and a title command have no prompt, so
  `chat` and `title` deliver the same choices with their own bindings.
- A step always types a value that the user chose for this start. A manifest cannot
  declare a step with fixed text only. Thus a step cannot answer a sign-in, trust, or
  permission question of the CLI.

### How the steps run

- The steps run one time for each new process of the plugin tool in a terminal: after
  **Start terminal** and after **Start new terminal**. A reconnect, a reopened view, and
  a server restart never run them again.
- The steps run in the order of the manifest. bbflow leaves out a step without a value:
  the `{model}` step when the user chose no model, and the `{message}` step when the
  start has no message. See [Message at the start](notes/launch.md#message-at-the-start).
- A pattern reads the text of the terminal output without its control sequences. In
  this text, each carriage return is a line feed. The pattern of a `confirm` reads only
  output that comes after bbflow started to type the line. The pattern of an `expect`
  reads the output after the match of the pattern before it.
- bbflow types a line only while a program other than the shell is the foreground job
  of the terminal. Thus a value for the CLI does not go to the shell as a command.
- bbflow writes the carriage return of each line alone, after a pause, as
  [Send](notes/message-editor.md#send) does.
- The `{message}` step sends the message as [Send](notes/message-editor.md#send) does, with the paths of
  the attached files. It uses bracketed paste when the CLI turned it on.
- A stop ends all steps. bbflow then types nothing more, and it never runs a step
  again. The table gives the causes of a stop.
- After a stop, the terminal continues, and the user types the remaining values. A
  message that the step did not send stays in the message editor as a draft.
- A view that shows the terminal while the steps run shows the cause of a stop. See
  [Startup steps](PROTOCOL.md#startup-steps) for the views that join later.

| Cause of a stop | Detail |
| --- | --- |
| A wait takes too long. | The output does not match `expect` or `confirm` in 60 seconds. For example, the CLI refused the value, or it asks another question first. |
| A view sends input. | Typed keys, a paste, a send of the message editor, or Ctrl+C. A focus report, a mouse report, and a size change do not stop the steps. |
| The shell has the terminal. | The CLI ended after a step typed a line, or it did not start before the end of the wait of the first step. |
| The CLI left the terminal during a line. | The CLI ended after bbflow typed the text of a line and before its Enter. bbflow writes no Enter. |
| The message cannot go out. | The draft changed after the start, or the message has a line break or a tab and the CLI did not turn on bracketed paste. |

This `terminal` asks for an issue, then selects the model, then sends the first
message. The manifest also has `inputs` with `issue`, and `models`:

```json
{
  "startup": [
    {"expect": "Issue key \\(required\\):", "send": "{input.issue}", "confirm": "Tracking issue {input.issue}\\s"},
    {"expect": "> Type a message", "send": "/model {model}", "confirm": "Model: {model}\\s"},
    {"expect": "> Type a message", "send": "{message}"}
  ]
}
```

### Limits of startup steps

- A pattern reads text, not the screen. A CLI that moves the cursor in place of a space
  gives text without that space. Use `\s*` between words for such a CLI.
- A wait keeps the last 16 KiB of the output text. A pattern cannot match text that is
  longer.
- The terminal shows each typed line. Thus `confirm` must match text that only the CLI
  prints after it accepted the value.
- bbflow cannot check that matched text is a prompt of the CLI. When the CLI prints the
  text of `expect` in other output, the step types its line then.
- The first `expect` also reads the prompt of the shell and the echo of the startup
  command. A match while the shell has the terminal does not count, and the first step
  waits for later output.
- The text of a prompt can change with the version of the CLI. The wait then ends after
  60 seconds, and the user types the values.
- bbflow checks the foreground job before the text of a line and again before its
  Enter. When another job has the terminal at the second check, bbflow writes no Enter,
  and the steps stop. The shell can then show the text without running it.
- A check of the foreground job and the write after it are two operations. A CLI that
  ends between them leaves that write to the shell.
- A written message is not proof that the CLI accepted it. A failed write of the
  message leaves the draft pending. See
  [Pending draft and receipt](notes/message-editor.md#pending-draft-and-receipt).
- The command preview does not show the lines that the steps type. The recording has
  them as input.
- A step cannot type the thinking effort alone or the permission mode.

## Chat sessions

A plugin with `chat` has [chat sessions](notes/chat.md#chat-sessions). Each turn runs
without a terminal. Built-in Codex and Claude Code can accept more messages during
the turn. A chat turn talks to the CLI in one of three ways:

- Without `protocol`, the turn runs the print mode of the CLI. The CLI prints its steps
  and its result as JSON events, and bbflow reads them.
- With `"protocol": "codex"`, bbflow starts a [Codex app server](#codex-chat) for each turn.
- With `"protocol": "acp"`, the bbflow server opens or reuses a connection to the ACP
  server of the CLI. See [ACP chat](#acp-chat).

See [Turn process](notes/chat.md#turn-process) for the shell, the environment, and the
standard input of a turn. `chat` is a [mode](#modes) with these other fields:

| Field | Rule |
| --- | --- |
| `protocol` | Optional. Use `acp` for [ACP](#acp-chat) or `codex` for [Codex](#codex-chat). Omit it for the print mode. |
| `resume` | Print mode only, and required there. An argument list with `{id}` once. It continues the native session of the earlier turns, and `{id}` is the native session ID that they printed. |
| `handoff` | Print mode only, and optional. An argument list with the token `{folder}` once, as a whole token. It gives a turn without `resume` read access to the handoff folder. bbflow puts the path of the folder in place of the token as one quoted shell word. |

- A chat has its own arguments and bindings. They can differ from those of `terminal`.
- A chat in the print mode needs `args` or `argsSuffix`. They make the CLI print its
  events as JSON lines, in one of the formats of the built-in plugins below. The server
  reads only these formats.
- A print mode manifest needs `message`. The built-in Claude Code tool replaces this
  argument with a stream on standard input.
- Each token of `resume` and `handoff` follows the rules of the other argument lists.

The command of a turn in the print mode has these parts, in this order:

1. Parts 1 to 7 of the command of `chat`. See
   [Commands that bbflow builds](#commands-that-bbflow-builds). The program is the CLI
   path of the tool at the time of the turn.
2. `resume` for a turn that continues the native session. Otherwise, `handoff` when the
   turn has a handoff folder.
3. The message, with the style of `chat.message`, except for the built-in Claude Code tool.

For that tool, bbflow adds `--input-format stream-json --permission-prompt-tool stdio`
before the resume or handoff options. It sends one user message and any permission
decisions on standard input.

The built-in plugins have these values:

| Plugin | Output | `args` | `argsSuffix` | `resume` | `handoff` | `message` |
| --- | --- | --- | --- | --- | --- | --- |
| `claude` | The events of `--output-format stream-json` | None | `-p --output-format stream-json --verbose --include-partial-messages` | `--resume {id}` | `--add-dir {folder}` | `positional-after-dash` |
| `codex` | Codex app server | `app-server --stdio` | None | None | None | None |
| `pi` | The events of `--mode json` | `--tui-mode regular` | `-p --mode json` | `--session {id}` | None | `positional-after-dash` |
| `agy` | ACP | `acp` | None | None | None | None |

For [supported attachments](notes/chat.md#turn-process), the built-in plugins use these
forms on the first turn and on resume.

- Codex receives each image as a `localImage` input with its path.
- Pi adds one `@PATH` argument per file before the message.
- Claude Code receives text and base64 image blocks in the user message.

### Codex chat

Use `"protocol": "codex"` and the arguments that start the Codex app server
over standard input and output. Omit `model`, `effort`, `message`, `resume` and
`handoff`. Bind each supported permission ID to `{}`. The IDs are `ask`,
`read-only`, `approve-for-me` and `full-access`. See [Codex turns](notes/chat.md#codex-turns).

### ACP chat

An ACP chat needs `"protocol": "acp"` and the arguments that start the ACP server of
the CLI on its standard input and output, such as `"args": ["acp"]`. The bbflow server
starts the command of `chat` on the first turn. See [ACP turns](notes/chat.md#acp-turns)
for connection reuse and attachment limits. The client sends these choices over ACP.

| Choice | Way to the CLI |
| --- | --- |
| Model | The session config option of the category `model`. The model ID of the model list is its value. |
| Thinking effort | The session config option of the category `thought_level`. The effort is its value. |
| Permission mode | A binding with `mode`: the session config option of the category `mode`, or else the session mode, with that value. A binding with `args`: these arguments of the command. A binding with neither changes nothing. |
| Launch input | The `args` of its binding in the command. |
| Handoff folder | An additional directory of `session/new`, when the agent declares `sessionCapabilities.additionalDirectories`. |
| Resume | `session/resume`, or else `session/load`. The next turn resumes only when the agent declares one of them. |
| Message | Text and supported attachment blocks in `session/prompt`. |
| Other agent options | The agent advertises select and Boolean options at runtime. bbflow sends changes by ID with `session/set_config_option`. |

- An ACP chat has no `model`, `effort`, `message`, `resume`, or `handoff`, because the
  turn passes them over ACP.
- A binding of a permission mode has `args` or `mode`, not both.
- A choice that the agent does not offer fails the turn before the prompt, and the turn
  shows the values that the agent offers.
- The arguments of a permission mode and of a launch input must be options that the ACP
  server of the CLI accepts. `args` come before these options, and `argsSuffix` after
  them.

The built-in `agy` plugin runs `agy acp`. **Accept edits**, **Auto**, and **Plan** are
session modes of its ACP server. **Skip permissions** is the option
`--dangerously-skip-permissions` of the command, because the ACP server has no such
mode:

```json
{
  "protocol": "acp",
  "args": ["acp"],
  "permissions": {
    "accept-edits": {"mode": "accept-edits"},
    "auto": {"mode": "auto"},
    "plan": {"mode": "plan"},
    "skip-permissions": {"args": ["--dangerously-skip-permissions"]}
  }
}
```

## Code Puppy

The [Code Puppy manifest](../examples/code-puppy.json) supports terminals, ACP chat
and automatic titles. Make sure the server can find `code-puppy` on its PATH.
Run `code-puppy` once to finish setup and choose a model. The example uses that
model because `--model` also changes the default for future Code Puppy sessions.

Check approvals before you start. Code Puppy 0.0.969 can run commands and edit files
without asking. To require approval, run `/set yolo_mode false` in Code Puppy before
you start the ACP process. In this version, `--acp --yolo false` can still report
`auto`. The ACP approval setting is read-only.

[Install the manifest](COMMANDS.md#manage-plugins). To use Code Puppy for
[automatic titles](COMMANDS.md#title-tool), run `bbflow title-tool set community/code-puppy`.
This tests the command with a sample message and saves the choice if the test passes.

Try both modes with the name of an existing project in place of `My project`.

```sh
bbflow session start --project "My project" --mode terminal --tool "Code Puppy" --message "Explain this project"
bbflow session start --project "My project" --mode chat --tool "Code Puppy" --message "/help"
```

- **Terminal** runs `code-puppy`. With a first message, bbflow passes it after `--`
  and Code Puppy stays interactive. Code Puppy can strip quotes and collapse line
  breaks. A message such as `!pwd` runs a shell command directly.
- **Chat** runs `code-puppy --acp`. Code Puppy answers `/help` without a model
  call. Automatic titles can still make a separate call.
- **Automatic titles** run `code-puppy --no-tools --prompt="$(cat)"`. Code Puppy
  sends the request to its model and saves it in its own history. The request is
  visible in the process arguments. In 0.0.969, `--no-tools` still exposes
  `read_tool_result`, which reads saved tool output.

Code Puppy 0.0.969 with `agent-client-protocol` 0.11.1 advertises `session/resume`
but returns `Method not found`. Reconnecting needs the
[`session/load` fallback](notes/chat.md#acp-turns) in bbflow.

## Example

This manifest describes a sample CLI, `ticket-agent`. It has two models with their
efforts, two permission modes, the first message, and a required **Issue** field:

```json
{
  "apiVersion": 3,
  "id": "acme/ticket",
  "name": "Ticket Agent",
  "program": "ticket-agent",
  "models": {
    "source": "static",
    "items": [
      {"id": "ticket-fast", "name": "Fast", "efforts": ["low", "medium"], "default": "low"},
      {"id": "ticket-deep", "name": "Deep", "efforts": ["low", "medium", "high"], "default": "medium"}
    ],
    "efforts": ["low", "medium", "high"]
  },
  "permissions": [
    {"id": "ask", "label": "Ask first"},
    {"id": "auto", "label": "Auto"}
  ],
  "inputs": [{"id": "issue", "label": "Issue"}],
  "terminal": {
    "model": {"args": ["--model", "{model}"]},
    "effort": {"style": "separate", "args": ["--effort", "{effort}"]},
    "permissions": {
      "ask": {"args": ["--approval", "ask"]},
      "auto": {"args": ["--approval", "auto"]}
    },
    "inputs": {"issue": {"args": ["--issue", "{value}"]}},
    "message": {"style": "positional-after-dash"}
  }
}
```

A profile with **Deep**, **Medium**, and **Auto**, the issue `XYZABCD-123`, and a
message give this startup command:

```sh
ticket-agent --model ticket-deep --effort medium --approval auto --issue XYZABCD-123 -- "$(cat FILE)"
```

A second sample CLI, `desk-agent`, takes no options for the issue, the model, or the
first message. It asks for the issue at a prompt, and it takes the model and the
message at its own prompt. It also has an ACP server, which takes the issue as an
option. Thus its terminal has startup steps, and its chat has the `acp` protocol:

```json
{
  "apiVersion": 3,
  "id": "acme/desk",
  "name": "Desk Agent",
  "program": "desk-agent",
  "models": {"source": "static", "items": [{"id": "desk-1", "name": "Desk 1"}]},
  "permissions": [{"id": "auto", "label": "Auto"}],
  "inputs": [{"id": "issue", "label": "Issue"}],
  "terminal": {
    "env": {"DESK_COLOR": "1"},
    "permissions": {"auto": {"args": ["--auto"]}},
    "startup": [
      {"expect": "Issue key:", "send": "{input.issue}", "confirm": "Tracking {input.issue}\\s"},
      {"expect": "> ", "send": "/model {model}", "confirm": "Model: {model}\\s"},
      {"expect": "> ", "send": "{message}"}
    ]
  },
  "chat": {
    "protocol": "acp",
    "args": ["acp"],
    "permissions": {"auto": {"mode": "auto"}},
    "inputs": {"issue": {"args": ["--issue", "{value}"]}}
  }
}
```

A terminal starts with `DESK_COLOR=1 desk-agent --auto`, and the steps type the issue,
`/model desk-1`, and the message. A chat turn runs `desk-agent acp --issue XYZABCD-123`,
and it passes the model, the mode `auto`, and the message over ACP.

`ticket-agent`, `desk-agent`, and `XYZABCD-123` are sample names. To try a manifest, run
`bbflow plugin validate FILE`, which prints each error of the manifest. Then run
`bbflow plugin add FILE`.

## Executable plugins

Use one executable when several tools share an installer and a release cycle.
The plugin owns one version and one update check. Each tool has its own ID,
launch options, profiles and icon.

### Write the manifest

Implement `bbflow-work manifest` first. Print one JSON object to standard output.
This example registers three tools. They all start the same binary with different
subcommands, so you can ship just one file.

```json
{
  "apiVersion": 3,
  "id": "work/tools",
  "name": "Work Tools",
  "version": "1.4.0",
  "executable": "bbflow-work",
  "update": true,
  "tools": [
    {
      "id": "work/agent",
      "name": "Work Agent",
      "program": "bbflow-work",
      "models": { "source": "plugin" },
      "terminal": { "args": ["agent"], "model": { "args": ["--model", "{model}"] } },
      "usage": true
    },
    { "id": "work/review", "name": "Review", "program": "bbflow-work", "terminal": { "args": ["review"] } },
    { "id": "work/docs", "name": "Docs", "program": "bbflow-work", "terminal": { "args": ["docs"] } }
  ]
}
```

- The top level needs `apiVersion`, `id`, `name`, `version`, `executable` and a nonempty
  `tools` list. Only `update` is optional. It defaults to false.
- Use three decimal integers for `version`, with no leading zeros. Each must fit an
  unsigned 32-bit integer. bbflow compares them in order.
- `executable` names the plugin on the server PATH or gives its [CLI path](notes/tools.md#tool-program).
  Set each tool's `program` to the CLI that runs sessions and titles. If you manage
  three existing CLIs, use their program names and omit the example subcommands.
- Each tool uses the [manifest fields](#manifest-reference) except `apiVersion`.
  Keep the plugin ID and tool IDs stable across releases. Use `name` to rename a tool.
  Each tool ID must be unique. Another plugin cannot own the same ID.
- To supply a logo, embed a PNG in the tool's `icon` field. See the
  [size and format limits](#manifest-reference). bbflow reads the image from the
  saved manifest. It never calls a `logo` command or reads a separate image file.
  Omit `icon` to show the first character of the tool name.
- A tool can omit `models`, use a static list, or set `models.source` to `plugin`.
  It can set `usage` to true. These commands use the [JSON output formats](#output-formats).
  Omit `command` and `format`. bbflow runs the executable directly with separate arguments.

### Implement the commands

Route `model-list` and `usage` by the full tool ID. Route `manifest` and `update`
once per plugin. Commands that bbflow runs directly must work without a terminal
or a project folder. Write diagnostics to standard error. Exit with a nonzero
status on failure, even if you already printed JSON.

| Example command | When bbflow runs it | Standard output |
| --- | --- | --- |
| `bbflow-work model-list work/agent` | The tool uses `models.source: "plugin"` and needs a list. | A model list. |
| `bbflow-work usage work/agent` | The tool declares `usage: true` and bbflow checks usage. | A usage report. |
| `bbflow-work update --check` | The plugin declares `update: true` and bbflow checks for updates. | [Metadata for the latest plugin release](#publish-a-plugin-update). |
| `bbflow-work update --version 1.5.0` | The user confirms this version in Settings. | bbflow checks the exit status. |
| `bbflow-work manifest` | The update exits successfully. | The new manifest with the same plugin ID and executable and the confirmed version. |

For example, `bbflow-work model-list work/agent` can print the following list.
Choosing Fast starts `bbflow-work agent --model fast`.

```json
{"models":[{"id":"fast","name":"Fast"},{"id":"deep","name":"Deep"}]}
```

`bbflow-work usage work/agent` can report that the user has used 35 percent of
the daily allowance.

```json
{"groups":[{"windows":[{"label":"Daily","used":35}]}]}
```

### Test and register the plugin

Install the executable where the bbflow server can find it. Run these commands
in order. The first checks the manifest offline. The second also runs the model
list and usage commands. Neither tests the updater.

```sh
bbflow-work manifest | bbflow plugin validate -
bbflow-work manifest | bbflow plugin validate --test-commands -
```

With the server running, register the plugin and inspect its tools. Your installer
can run the first command. Omit `--enable` to leave new tools off.

```sh
bbflow-work manifest | bbflow plugin add --enable -
bbflow plugin list
```

Expect three rows with `plugin=work/tools`. Run `bbflow plugin remove work/tools`
to remove the entire registration and its settings. Your installer owns the file
on disk. See [Manage plugins](COMMANDS.md#manage-plugins).

### Publish a plugin update

Keep `update` off until the executable supports both update commands. The
installed executable must be able to describe a newer release before anyone
downloads it. You choose where to publish the plugin and how to fetch it.

Suppose users have version `1.4.0` and you publish `1.5.0`. The installed
`bbflow-work update --check` should print the following JSON if the new
manifest uses API 3.

```json
{"version":"1.5.0","apiVersion":3}
```

1. Report the **new release's** manifest API, even when it differs from the
   installed plugin's API. If the installed release is current, return its version
   and API. Leave the installation unchanged. The check has 15 seconds and 4 KiB
   of output.
2. After confirmation, bbflow runs `bbflow-work update --version 1.5.0`. Fetch,
   verify and install exactly that version within five minutes. If another
   release appears during the update, keep the confirmed target. Fail if you
   cannot install it. Keep the executable at the same path.
3. Exit successfully only when the new executable is ready. Leave registration
   to bbflow. It runs `bbflow-work manifest` with a 15-second limit and checks
   the plugin ID, executable and version before saving all tools together.

Test an upgrade from the previous release with saved profiles. If the update
would remove a tool or reset a saved choice, plan a manual manifest update.
See [Plugin install, update, and removal](notes/tools.md#plugin-install-update-and-removal).
If registration fails after you replace the executable, bbflow keeps the old
settings. Provide a way to restore the previous executable or register a corrected
manifest.

### Check compatibility with a bbflow release

The `release.json` asset of a bbflow release lists the manifest APIs it reads.
For example, a bbflow release could publish this file.

```json
{"version":"0.2.0","pluginApiVersions":[3]}
```

Here `version` identifies **bbflow**. In `update --check`, `version` identifies
**your plugin**. The two release numbers are independent. Your plugin only
needs to report its own release and the one API its manifest uses.

In this example, the bbflow release accepts the plugin's API 3 manifest.
If your next plugin release needs API 4, report `"apiVersion":4` even to older
bbflow installations. bbflow can then warn users before running your updater.
When both updates are available, it can compare both future releases.
See [Release check](notes/install-update.md#release-check) for the schedule and how bbflow
handles missing metadata.

## Limits

- A plugin runs its commands as the user, with the environment of the server and full
  access to the computer. bbflow does not sandbox them. Install a plugin only from a
  source that you trust. Check a manifest with `bbflow plugin validate`.
- bbflow cannot check that the title command of a plugin turns off the tools of its CLI
  or its file access.
- `usage` and `chat` need `terminal`, because bbflow checks the usage and starts a chat
  only of a plugin tool that is on.
- Each mode delivers each choice. A manifest cannot offer a permission mode or a launch
  input in one mode only.
- A manifest declares only fixed environment variables, and no settings of its own. A
  CLI that needs a variable from a choice of the user needs a wrapper.
- External plugins need `acp` or `codex` for [permission requests](notes/chat.md#approvals-in-a-chat).
- The first message and `title.message` need a shell that accepts `"$(command)"`. See
  [Limits of the message at the start](notes/launch.md#limits-of-the-message-at-the-start).
- An older database upgrade can expand a saved manifest beyond 128 KiB. The tool
  still works. Use a smaller manifest to edit it or install an update.
