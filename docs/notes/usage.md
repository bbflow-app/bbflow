# Usage limits

**Usage** in the sidebar opens a dialog with the usage limits of the agent tools. For
each limit of the plan of the account, the dialog shows the part that is left and the
reset time. The server asks each agent CLI. A check sends no prompt and no history.

## Usage dialog

Preact renders the contents of the native HTML dialog from TSX components in
[`usage.tsx`](../../web/src/usage.tsx). The page restores focus when the dialog closes.

The dialog has a section for each plugin tool that is on and whose plugin declares
`usage`. The built-in tools with a check are Codex, Claude Code, and Antigravity.
**Usage** is hidden without such a tool. A read or a save of the settings in the tab
shows or hides **Usage** again, unless the reply has an older settings revision. If the
read at page load fails, **Usage** stays hidden until a reload or until Settings opens.

The dialog sends one `tool-usage` request for each tool, all at the same time. An answer
after the close changes nothing. A failed check shows its error, with the report of an
earlier check when the server has one.

## Checks of each CLI

The server runs the `usage.command` of the manifest with the [program](tools.md#tool-program) of
the plugin tool. See [Commands that bbflow runs](../PLUGIN.md#commands-that-bbflow-runs).

| Type | Command | Output |
| --- | --- | --- |
| Codex | `codex app-server`, format `codex-usage`. Standard input gets the JSON-RPC requests `initialize`, `initialized`, and `account/rateLimits/read`. | The plan, the used percent, length and reset time of each window, and any manual reset count and expiration times. |
| Claude Code | `claude -p /usage --no-session-persistence`, format `claude-usage` | Text. bbflow reads the lines that start with `Current session` and `Current week`. |
| Antigravity | `agy -p /usage --output-format json`, format `agy-usage` | JSON: the model groups, and the remaining part and the reset time of each limit. |
| External plugin | `usage.command` | See [Output formats](../PLUGIN.md#output-formats). |

- Codex exits at the end of its input without the answer of a pending request. Thus
  standard input stays open until the reply line arrives. If the process still runs 2
  seconds after bbflow closes standard input, bbflow stops its process group and uses
  the reply. A process that ends with an error fails the check, also after its reply.
  A stopped check also stops the process group.
- The dialog shows **Manual resets** when Codex reports `rateLimitResetCredits.availableCount`,
  including zero. It shows the expiration times of available resets in local time.
  Codex can omit some or all dates. The check never uses a reset.
- An output without any limit is an error.
- Claude Code prints its reset times without a year. bbflow uses the first such time
  after one day ago. A time without a date is today, or tomorrow when it is more than an
  hour ago.
- A limit line of Claude Code can show the elapsed part of its window before the reset
  time, such as `day 2 of 7`. bbflow does not read this part.
- A line of Claude Code that starts with `Current ` in another format is an error. Thus
  a change of the output cannot hide a limit or show a guessed number.
- A check fails after 20 seconds. The browser waits 25 seconds for the reply.

## Cache of the server

- The server keeps the last check of each type in memory, not in SQLite, because a check
  is not history. A server restart forgets it.
- A request without `refresh` gets the last check when it is less than 1 minute old.
  Otherwise it runs a new check. A failed check counts as a check. It keeps the last
  report, and the reply has the report, its time, and the error.
- One check of a type runs at a time. A request that waits for the check of another
  request gets the result of that check.
- A change of the program forgets the last check of the plugin. A change of any plugin
  forgets the last check of each plugin.
- A disconnect stops the command and saves nothing.
- `tool-usage` rejects a plugin without a check, an unknown plugin, and a plugin whose
  tool is off.

## Limits

- The checks were verified with Codex 0.177.3, Claude Code 2.1.345, and agy 1.5.25.
  `codex app-server` is an experimental interface of Codex. The output of
  `claude -p /usage` is text for people. A changed output shows as an error.
- Pi 1.8.0 has no command that reports the limits of a plan, so the Pi tool has no
  check.
- For Codex usage windows, bbflow reads only the default limit, `rateLimits`.
- An account without plan limits, such as a login with an API key, shows the error of
  the CLI.
- A change of the tools in another tab, or by `bbflow tool enable` or
  `bbflow tool disable`, does not show or hide **Usage** until a reload, or until
  Settings or the dialog opens.
- A check uses the installation, authentication, and account of the user. The CLI sends
  its own request to its provider. bbflow adds no history, message, or file to it.
- When Claude Code cannot read its limits, it can show the last values that it read in
  the past 60 minutes. The dialog then shows them with the time of the bbflow check.
