# Session forks

**Fork session** creates a fork: a new top-level session that inherits the history of
another session, its source, up to the time of the fork. The history stays in the
source, and the fork reads it there. The start of the fork writes the inherited history
to the handoff folder of the fork, so that a new agent can read it. The source continues
independently. bbflow sends no prompt by itself.

## Fork action

`session-fork` names the source. The server holds the launch lock. The source must
exist, have a terminal and a saved project, and not be archived. Otherwise the server
creates no draft. A sub-session can be a source. See [PROTOCOL.md](../PROTOCOL.md#forks).

The action creates a draft in the project of the source and opens it. The draft is a
top-level session outside the family of the source. Its name is **Fork of** and the
title of the source. Its tool, model, effort, and permission mode are the defaults of
Settings, as in each new [draft](launch.md#preparation). The action starts no process and writes
no files. The source can be live, and the action does not stop or change it.

## Fork source and cutoff

- `sessions.fork_source` keeps the source of a fork, and `sessions.fork_cutoff` keeps
  its cutoff. Both are set when the draft is created, and they do not change. A session
  that is not a fork has no source and the cutoff 0.
- The cutoff is the sequence of the latest event of the archive at that time. This also
  applies when that event is in a block of a [compacted terminal](storage.md#compacted-terminals).
  Event sequences are shared by all sessions, and they only increase. Thus the inherited
  history is each event of the source with a sequence up to the cutoff.
- The cutoff can be 0, because the row of the first terminal of an archive exists before
  its first event. A fork at that time inherits no terminal and no message.
- Later output, messages, message receipts, and terminals of the source are not part of
  the fork, also when the handoff folder is written again.
- The source can be a fork. The fork then also inherits the history that its source
  inherits: each older source, up to the cutoff of the fork of that source.
- A fork copies no events, no process, and no agent state. It changes no files.

## Workspace of a fork

The draft has the two workspace choices of a [sub-session draft](sidebar.md#new-sub-session), with
the source in place of the parent. With **Source workspace**, both sessions change the
same files. If that workspace no longer exists, the start fails, and the draft stays. A
**New worktree** does not get the uncommitted changes of the source.

## Handoff folder of a fork

The start of the draft writes the [handoff folder](continue.md#handoff-folder) of the fork before
the process starts. The server reads the inherited history before it claims the launch,
so a failed read keeps the draft. Each later
[new terminal](continue.md#continue-in-a-new-terminal) writes the folder again, with the same
inherited history and the earlier terminals of the fork.

A failed write of the folder stops the start. Without a new worktree, the session
returns to the draft, and a new start uses the same cutoff. With a new worktree, the
checkout exists, so the server marks the launch interrupted.

Besides the files for the fork itself, the folder has `inherited/<session-id>/` for each
inherited session:

- `messages.md`: the messages of that session up to the cutoff. A message whose receipt
  came after the cutoff shows as Not confirmed. A message to a terminal that was live at
  the fork is under that terminal. This applies also when the message is newer than the
  last output of that terminal before the cutoff.
- `terminals/<number>-<run-id>.txt`: the transcript of each terminal of that session
  that recorded output up to the cutoff. The number is that of the terminal in its own
  session.

A terminal ended before the cutoff when its run has an end status and no event after the
cutoff. The end status and its event are one commit, so a later end never shows. See
[SQLite access](architecture.md#sqlite-access). Such a terminal has the transcript of its saved final
screen. Another terminal shows as **live at the fork**, without an end time or an exit
detail. Its transcript is a reconstruction of its recording up to the cutoff. A chat
turn that was live at the fork has a transcript of its recorded lines up to the cutoff.
It shows no problem, as a live turn does. Without a reply before the cutoff, it says
that the transcript ends at the fork.

`README.md` says that the session is a fork. It lists each inherited session, from the
source to the oldest source. Each has its workspace, its cutoff, its terminals, and
whether the fork works in the same folder. Its rules add that the fork has no process
and no agent state of an inherited session. They also add that a terminal that was live
at the fork can still run and change files. It tells the reader to add the sequence
limit to each `bbflow query` command for an inherited terminal or chat turn.

The README does not give the title of an inherited session. The archive keeps only the
current title, and an automatic title can summarize a message from after the fork.

## Handoff prompt of a fork

The handoff prompt of a fork names the source, the fork, and the README path. It says
that the session is a fork without agent state from the earlier terminals. It also says
that the other session can still run, and that the fork can work in a different folder.
Its other requests are those of the [handoff prompt](continue.md#handoff-prompt).

The draft of a fork gets the [handoff block](continue.md#handoff-block) when it opens. **Handoff
prompt** is in the [＋ menu](message-editor.md#add-to-message-menu) of the draft before the folder exists,
because the start writes the folder. For a tool that takes the
[message at the start](launch.md#message-at-the-start) in its startup command, **Start terminal**
passes the prompt there. For another tool, the message stays in the editor until the
user sends it.

## Limits

- A fork starts at the time of the action. The user cannot select an earlier point of
  the source.
- The sidebar does not show the source of a fork. The name of the draft is the only
  mark, and the user can change it.
- The terminal selector, the **Messages** view, and history search of a fork show only
  its own terminals and messages. The inherited history is in the handoff folder and in
  the source session.
- `bbflow query` adds no inherited history. SQL reads it from the source with
  `fork_source` and `fork_cutoff`. `bbflow skill search` has an example.
- An inherited transcript has the limits of each handoff transcript. See
  [Continue in a new terminal](continue.md#continue-in-a-new-terminal).
- Each write of the folder reconstructs each terminal that was live at the fork, while
  the server holds the launch lock. A long recording can delay other launches then.
- A fork in a new worktree has only the committed files of its base. An inherited
  transcript can show changes that are not in that worktree.
