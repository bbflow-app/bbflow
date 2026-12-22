# bbflow plans

This file lists planned work at a high level. [SPEC.md](SPEC.md) describes implemented
behavior and lists the [design rules](SPEC.md#design-rules) that a plan must keep or
change on purpose. [GOAL.md](GOAL.md) describes the intent of the project.

Follow these rules when you change this file:

- Give the purpose, the scope, and the open decisions of each plan. Leave out
  implementation steps, detailed designs, and check lists, because the detailed
  research happens when the implementation starts.
- In each implementation commit, remove the completed work. For a partially completed
  item, describe only the remaining work.

## Overview

| Plan | Status |
| --- | --- |
| [Fork from an earlier point](#fork-from-an-earlier-point) | Future possibility |
| [Compaction of long-running terminals](#compaction-of-long-running-terminals) | Future possibility |
| [Cloud backup](#cloud-backup) | Planned |
| [Upgrade to xterm.js 6.1.0](#upgrade-to-xtermjs-610) | Planned |
| [Turn ends in the session order](#turn-ends-in-the-session-order) | Planned |
| [Code Mode of Claude Code](#code-mode-of-claude-code) | Planned |

## Fork from an earlier point

Status: future possibility. A user can [fork a session](notes/forks.md#session-forks) at the
current time. Let the user also select an earlier point of a session and continue from
that point in a new session. For example, a user could fork after an early design
discussion to try another approach, without carrying the later implementation
discussion into the fork.

- The fork inherits history only up to the selected point. Later messages of the source
  session, and of other forks, never enter it.
- History search and a session-aware retrieval tool read the inherited history of a
  fork, up to its cutoff. Today only the handoff folder and SQL read it.
- A fork starts a new agent or uses a verified native agent capability. It never
  replays recorded input.

How the user selects the point is still open. Terminal events are chunks, so they do
not reliably identify message or turn boundaries. Whether the sidebar shows the source
of a fork is also open.

## Compaction of long-running terminals

Status: future possibility. Compact the older output of a terminal that stays live for
days. Today the server [compacts a terminal](notes/storage.md#compacted-terminals) only after it
ends, so a live terminal keeps one row for each event.

- Compaction stays lossless, as for an ended terminal.
- Recent output stays rows while the server can still set its quiet flag.
- The replay and `terminal_events` read the blocks and the rows of a live terminal.

When a live terminal compacts, by age or by size, is still open.

## Cloud backup

Status: planned. Replicate the SQLite database of an instance to cloud storage, and let
the user recover that database on a new installation. A local export or backup-file
workflow is outside this plan.

- The backup holds the SQLite database, which contains all durable bbflow data.
  Workspace files, provider-managed credentials, running processes, logs, and caches
  are outside the backup.
- Cloud replication stays off until the user turns it on.
- Recording continues when cloud access fails.
- Recovery starts no agents and replays no recorded input.
- Development and production replicas stay separate.

The candidate is [Litestream](https://litestream.io/), or a similar SQLite replication
tool, running as a separate process. No tool has been selected or tested yet.

Still open: the replication tool, the cloud backend, credentials, retention, and which
process owns replication.

## Upgrade to xterm.js 6.1.0

Status: planned. Upgrade xterm.js from 6.0.0 to 6.1.0 when 6.1.0 is a stable release.
In December 2026, the latest stable release is 6.0.0, and 6.1.0 is a beta.

The DOM renderer of 6.0.0 measures characters in whole pixels. It then draws each
character slightly too wide, and a wide row clips its last character. At 268 columns, a
row clips half of its last character. `web/src/terminal-width.ts` corrects the
measurement through private renderer state. xterm.js 6.1.0 measures characters with a
canvas ([xterm.js pull request 5549](https://github.com/xtermjs/xterm.js/pull/5549)).
In a check, 6.1.0-beta.340 drew full rows to their last cell without the correction.

- The upgrade removes `web/src/terminal-width.ts` and its fixture.
- The canvas measurement made emoji rows too narrow in 6.1.0-beta.65
  ([xterm.js issue 5893](https://github.com/xtermjs/xterm.js/issues/5893)). The issue
  was open in December 2026.
- The fit and the frames of a view depend on private state and behavior of 6.0.0. See
  the limits of [Viewport of each view](notes/terminal.md#viewport-of-each-view).

Still open: whether the upgrade waits for a fix of issue 5893.

## Turn ends in the session order

Status: planned. Move a session up in the sidebar when its agent ends a turn. Today
only the start of a terminal and input give the [recency](notes/sidebar.md#recency) of a
session. The terminal output cannot show the end of a turn, so the agent CLI must
report it. The hooks of the agent CLIs can report it.

- Claude Code 2.1.337, Codex 0.174.0, and Antigravity 1.5.25 run a `Stop` hook at the
  end of a turn. Code Puppy 0.0.969 runs no hooks.
- A hook has no terminal, so it reports to the server.
- A tool without a hook keeps the current order.
- A hook adds no prompt and does not change the conversation.

Still open:

- How the user turns the hooks on for each tool. The [design rules](SPEC.md#design-rules)
  allow a launch to add only what the user chose, and the plugin system has a
  [narrow scope](SPEC.md#tools-and-plugins).
- Codex asks the user to trust a new hook once. Antigravity takes no hooks for one
  launch, so bbflow would change its global hook file.
- Whether a permission prompt also moves a session up.
- Whether the archive keeps the final reply text that a hook receives.

## Code Mode of Claude Code

Status: planned. Let the user start Claude Code in its experimental Code Mode from a
draft, a profile, or a new terminal in an ended session, without a change to the
settings of Claude Code. Claude Code turns Code Mode on only through the environment
variable `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE`. It has no command option for it.

- bbflow had this choice for the built-in Claude Code tool in v0.0.28, and removed it
  in v0.0.31. This plan brings it back as a manifest feature, so that it is not a rule
  of one built-in tool.
- A choice from a fixed list in the manifest, as a permission mode is, adds an
  environment value before the program, such as `NAME=1 claude`. The command shows the
  value, and the start event records it.
- The title, model list, and usage commands do not get the value, because Code Mode is
  only for interactive sessions.

Still open:

- The form of the manifest field, and whether profiles hold the choice.
- Whether the choice also has **Off**. A `0` in any source keeps Code Mode off, so
  **Off** is reliable. **On** loses to a `0` in the settings of the user, and bbflow
  cannot see that.
