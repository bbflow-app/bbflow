# Search

## Smart search

**Smart search** on a project and **Search prompt** in a draft select Chat and add
the same [prompt block](message-editor.md#add-to-message-menu). Without a chat tool the draft reports
the problem and adds no prompt.
In an existing session, **Search prompt** keeps the session mode and tool.
The editor asks what to find in the session history.

The prompt points to [`bbflow skill search`](../COMMANDS.md#agent-guide) with the
server executable and instance directory. It asks the agent to exclude the
current session ID from evidence and keep SQL in scope. The project scope uses the project ID.
**All projects** uses all sessions, including standalone sessions. A standalone session
offers only this scope. The scope menu follows project renames. If the project
of a saved prompt was removed, the editor shows **Removed project** and keeps
the saved scope until the user changes it.
The [search command](../COMMANDS.md#search-history) uses [history search](#history-search)
and returns an error for an unknown project ID.
The scope does not restrict other commands the agent can run. The agent chooses
search terms and citations. A sandbox can block the command or local server access.

## History search

**Search history** finds literal text in the rows that the terminals of one session, one
project, or all sessions showed, and in the text of chat turns. It is the Search view of the
[workspace pane](workspace.md#workspace-pane). It reads the [row log](storage.md#row-log) and the screen of
each live terminal, but not input events, unsent drafts, or attachment contents. It
does not send input, resize a PTY, or change a session or the selected session.
[PROTOCOL.md](../PROTOCOL.md#recorded-output-search) has the requests and replies.

### Scope

- **This session** is the selected session with all its earlier terminals. When the
  view shows another session, the search of this scope runs again for that session.
- On a page without a session, a search of **This session** changes to **All
  sessions**. The next session returns it to **This session**, unless the user selected
  a scope or used **Show in terminal** after the change.
- The project scope uses the current project membership. It keeps its project when the
  page changes, and it follows a rename. A search of a removed project changes to **All
  sessions**, which still includes the sessions of that project.
- **All sessions** includes standalone sessions and other projects. Every scope includes
  archived sessions.

### Matching

- The query is literal text of 1–256 Unicode characters. Wildcards, SQL syntax, and
  markup have no special meaning. Search ignores case through simple Unicode folding,
  unless **Match case** is on. It does not expand characters or normalize Unicode.
- A match stays in one line: a row and the wrapped rows that continue it. It does not
  cross a line break, a terminal, or a session. Each line gives at most one result, at
  its first match.
- The history service uses parameterized SQLite reads on a separate read-only
  connection. There is no full-text search index.
- Search reads the rows of each terminal in order from the row log. For a live
  terminal, it then reads the rows that the screen shows and the log does not have yet.
  It reads the log of an ended terminal only when the log is complete. See
  [Live terminals and replay](storage.md#live-terminals-and-replay).

### Pages and scan limits

- The view loads pages of 20 results, and a request allows at most 50.
- Each page reads at most 32 MiB of row text, with a five-second deadline. A page that
  stops at a limit is incomplete. After progress, it can continue from its cursor.
  Without progress, the view can retry the same cursor.
- A change of the query or the scope cancels the obsolete requests. The server cancels
  their SQLite work at the cancel or at a disconnect. A late reply cannot replace a
  newer search. A hidden view keeps its query, its results, and its running search. A
  reload resets the view.

### Snippets and recorded rows

- Each result has a snippet: its match with two rows on each side, from the same
  terminal. The snippet reads of a page share a separate one-second budget. A failed
  snippet read keeps the match with the text of its line.
- When a jump does not find its row in the terminal, the result shows its recorded rows.
  These are 12 rows on each side of the match, from the row log. The read stays within
  the terminal of the match, with a five-second timeout. A failed read keeps the result.
  `bbflow query` reads all rows.
- Each result keeps the text of its match. A read that finds another text at the place
  of the match is an error, and the result keeps its text and its snippet. This happens
  when a row of a live screen changed. It also happens when a resize moved the row back
  to the screen, where the row gets a new number.
- The results and the recorded rows render as text with a highlighted match. They never
  execute terminal escapes or interpret HTML or Markdown. The view identifies the text
  as derived from session recordings.
- For nearby matches in one chat turn, the view omits repeated context lines.
  Each match keeps its own jump. **Show in chat** highlights the target turn.

### Show in terminal

**Show in terminal** opens the terminal of a result, also in another session, and the
list stays. An earlier terminal shows its saved final screen. The view finds the row by
its text, because the view can have another width than the row log. Results of one
terminal with the same text go to their own places, from the end. When the terminal
does not show the row, the result shows its
[recorded rows](#snippets-and-recorded-rows).

When a full frame of a new size comes within 2 seconds of the jump, the view scrolls to
the row again. The last click decides the session, the terminal, and the row.

### Limits

- Search finds the text that a terminal showed when each row left its screen. It does
  not find text that the application erased or wrote over before that. See the
  [limits of the row log](storage.md#limits-of-the-row-log).
- Search does not find a phrase across two lines that the application wrapped itself.
- Search joins at most 256 wrapped rows into one line. It searches a longer line in
  parts of 256 rows, and it does not find a match across two parts.
- A long line gives one result, also when it has more matches.
- **Show in terminal** can scroll to another row with the same text. A copy that did not
  load, or that the terminal showed after the search, moves the jump one copy later.
- A terminal does not show a row that its scrollback dropped, or that the application
  erased. The result then shows that row from the log.
- Large-archive performance is verified for one archive only.
