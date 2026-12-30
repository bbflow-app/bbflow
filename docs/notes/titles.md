# Session titles

A session shows the title that the user set, or else a derived title. bbflow can also
make an automatic title from the first message, with a title tool that the user
selects. The title tool runs once for each session, outside the session terminal. See
[Set up automatic titles](../GUIDE.md#set-up-automatic-titles) for the steps.

## Title fields

`sessions.title` holds the title that the user set, and it is empty without one.
`sessions.auto_title` holds a derived title. The UI shows the user title, or else the
derived title. Each launch writes the tool name and the
workspace basename to the derived title, also under a user title. A rename to an empty
title removes the user title, and neither field ever changes the other.

A session that started before the upgrade to format 10 never gets an automatic title,
even after the user clears its title. See [Database upgrades](storage.md#database-upgrades).

## Title tool setting

The title tool is None or a plugin with titles: Claude, Codex, Pi, Apple, or an external
plugin with `title`. None is the default, and it turns automatic titles off. The
`settings` table stores `title_plugin_id`, `title_model` and `title_effort` for a plugin
with `models`. The manifest of the plugin gives the command, and another command needs
a title-only external plugin. See [Title command](../PLUGIN.md#title-command) and
[`bbflow title-tool`](../COMMANDS.md#title-tool).

A tool other than None saves only after it passes a test with a fixed sample message. A
passed test saves nothing when another change of the title tool, its model and effort,
the [CLI path](tools.md#tool-program), or the title command saved during the test. See
[Title tool change](../PROTOCOL.md#title-tool-change). The test runs in the server
environment, as the title runs of sessions do. It holds no lock, so other settings can
save while it runs.

`plugin-remove`, and `plugin-add` with `resetInvalidDefaults`, can reset the title tool
or its model and effort. See
[Plugin install, update, and removal](tools.md#plugin-install-update-and-removal).

## Title controls in Settings

**Automatic titles** in Settings selects the title tool. A tool other than None runs
only after **Save and test**, so its note shows first. The note tells what the tool
needs, where the message goes, and what bbflow cannot check. Settings also shows the
exact command from the server. **Test** runs the saved tool with the sample message and
saves nothing. The browser waits 100 seconds for a test, longer than the 90-second
server limit.

## Title models

A title tool of a plugin with `models`, such as Claude, Codex, and Pi, has a model and a
thinking effort from the lists of [Tool types and models](tools.md#tool-types-and-models). A
change of them saves only after a passed test. Apple has no model choice.

- The defaults come from `title` of the manifest: Haiku for Claude, and Luna with low
  effort for Codex. Pi has no default model, so its command uses the default of Pi.
- An empty model or effort adds no option, so the CLI uses its own default. The Codex
  title command ignores `config.toml`, so this is the default of Codex.

## Built-in commands

The server owns the command of each built-in title tool, and users cannot edit it. The
manifests of the built-in plugins hold these commands. Each command gives the model
only the request text:

- Claude ignores its settings files, with their hooks and plugins. It has no built-in
  tools and no MCP servers, and its `@` file references stay in the working folder.
- Codex skips `config.toml`, with its hooks, MCP servers, and default effort, but keeps
  the sign-in. A read-only sandbox and disabled features remove the tools that read
  files or run code. Codex saves no session.
- Pi uses no tools, extensions, skills, prompt templates, `AGENTS.md` files, MCP
  servers, or project files of the folder, and it saves no session.
- Apple runs `/usr/bin/fm` with the on-device model, so the request stays on the Mac.
  The full path keeps the message from another program named `fm` on the PATH of the
  server.

The empty temporary folder alone is not a file access limit, because an absolute path or
`~` reaches other folders.

## First message

The title command runs once, after the terminal accepts the first send with text from
the message editor. After the PTY accepts the input, the server reads the pending draft
revision that the input ID `draft-REVISION` names. The input ID comes from the browser,
so the accepted bytes must be exactly the input that the editor writes for that
revision. See [Send](message-editor.md#send). Thus only text that reached the terminal goes to the title
tool. A [message at the start](launch.md#message-at-the-start) is also the first message.

- The first verified send with text records a `title` event, on the PTY receipt and in
  input order. Its data holds the draft revision, the selected title tool, and
  `requested`.
- The event is recorded also when the send starts no request, because the tool is None
  or the session has a user title. Thus a later send never becomes the first message.
- One statement checks that the session has no `title` event and inserts it. Thus each
  session gets at most one title request, even after a server restart, a lost receipt,
  or an unlocked draft.
- The command runs later, in a job. A failed request does not run again.

## Command run

The server runs the command with `$SHELL -c`, or `/bin/sh -c` when `$SHELL` is unset. It
uses the server environment and no interactive startup files. The command runs in a new
empty temporary folder, so agent CLIs do not read project files. It is not a session
terminal, and the archive records no events for it.

Standard input holds a fixed instruction and the message text. The text never enters
the command line that bbflow writes. The server removes terminal escape sequences from
the text and cuts it at 2,000 bytes. It replaces each `/` with `∕` (U+2215) and each `~`
with `∼` (U+223C), so no path, home reference, or link names a file. Then it replaces
each `bbflow-title` in the message with `bbflow title`. No line of the request starts
with the marker, so a CLI that prints the request back cannot supply a title that way.
The request starts with plain text, so a CLI does not treat it as a `!` or `/` command.

The instruction asks for one line that starts with `bbflow-title` and a colon. The
server reads up to 64 KiB of standard output. It takes the last line that starts with
the marker, after Markdown marks and spaces. The separator can be an ASCII colon
(`:`), a full-width colon (`：`), or whitespace. Both colons allow spaces on either side.
The server rejects output without such a line, even a single line of text, because
agent CLIs can print status lines and errors with exit status 0.

From the title, it removes escape sequences, control characters,
`Title:` labels, Markdown marks, quotes, and a final period. It changes `∕` and `∼`
back, and it keeps at most 200 characters.

## Failures of a title command

The server stops the command process group after 90 seconds or at server stop. A
nonzero exit, a timeout, or empty output keeps the current title. The server writes the
error and the first 4 KiB of standard error to `server.log`. Server stop waits for
title commands before the archive closes. A title command that runs at a server crash
or restart is lost, and the server does not run it again.

After each title change, the status watch sends a new title revision, and each view
reads the session list again.

## Data that leaves bbflow

Claude and Codex send the first message to their provider. Pi sends it to the provider
of its model. They use the installation and authentication of the user. Claude can save
each call in its own history. Codex and Pi save none.

Apple keeps the message on the Mac. `fm respond` saves a transcript only with
`--save-transcript`, and the command does not use it. The title command of an external
plugin gets the same first message. Its manifest decides where the message goes.

## Limits

- A passed test does not prevent later failures, for example after a sign-out or a CLI
  update. These failures go only to `server.log`.
- bbflow cannot check that the title command of an external plugin turns off the tools
  of its CLI or its access to files. With `title.message`, the request is in the
  arguments of the CLI process, where other programs on the Mac can read it.
- The first message can tell the model which title to give. Thus a message can choose
  its own title.
- Antigravity has no title tool. bbflow has not verified options that turn off its
  tools for one request.
- Apple needs `/usr/bin/fm` of macOS 27, on a Mac with Apple silicon and Apple
  Intelligence. `fm` runs only after an administrator accepts its terms with
  `sudo /usr/bin/fm license`, also again after a macOS update changes the terms. Until
  then, it ends with exit status 69. Coding text can still trigger its safety
  guardrails.
