# Workspace pane

The workspace pane is to the right of the page. It shows one of five views: **Search**,
**Messages**, **Changes**, **Files**, or **Shell**. See
[History search](search.md#history-search), [sent messages](message-editor.md#sent-messages),
[Changes pane](#changes-pane), and [side terminal](#side-terminal). A session can show
each view, except a [chat session](chat.md#chat-view), which has no **Messages**. Home and a
draft can show only Search. An ended session keeps the pane while its
workspace exists.

## Pane width

The user sets the width of the pane. A change of the pane width does not resize the
session terminal, which scrolls instead. See [Terminal size](terminal.md#terminal-size). A new
terminal starts with the size of its view. When the main area is narrower than
1187 pixels, the open pane takes the place of the page.

## View switch

In such a narrow main area, a session shows a view switch for the session and for each
view of the pane except Search. A chat calls its session button **Chat** and omits
**Messages**. Both switches share the title row from 760 pixels and sit below it at
smaller widths. Below 380 pixels, **Messages** reads **Sent**. The on-screen keyboard
hides the switch. Using the keyboard to select **Terminal** or **Chat** returns focus
to the last focused control in that session view if it still accepts focus.

A hidden session terminal stays connected and keeps its PTY size.
When a session opens while a view of its pane shows, its hidden terminal uses
its last shown size in the browser tab. Without that size, it uses the last shown size
of another session terminal, or else 80 columns and 24 rows. A terminal that starts
hidden starts with that size, and a join keeps the PTY size.

## Pane state

Each session has its own open state and view of the pane in the browser tab. Home
and drafts share one state. A jump from Search to another session gives that
session the Search view. A change of the window width keeps the shown view. The width
belongs to the browser tab. Other browser tabs keep their own state, and a reload resets
it.

## Changes pane

The Changes and Files views of the [workspace pane](#workspace-pane) show the files of
the session workspace. Both views leave the files, the Git index, and the branches
unchanged. The server saves the choice of diff base in SQLite. [PROTOCOL.md](../PROTOCOL.md#workspace-changes) has their operations.

Preact renders the [scope menu, file lists, and line counts](../../web/src/diff-pane.tsx)
and the [image view](../../web/src/image-view.tsx). CodeMirror renders text files and
their diffs.

**Changes** lists the changed files with their line counts and a line total, and it
shows each file as a diff. A scope menu selects the changes: all changes since the
session base, the uncommitted changes, one commit, or a range of commits. **Files**
shows the workspace folder as a tree, with the current content of each file. The tree
marks the entries that Git ignores. Both views show images, give a preview of Markdown
files, and have a [file menu](#file-menu).

Below 520 CSS pixels of editor width, **Changes** uses **Unified**. Selecting **Split**
at that width shows a hint. When the editor has enough room, it switches to **Split**
and clears the hint. A layout change keeps the selected file and restores the vertical
scroll offset of a text diff as far as the new layout allows.

Outside a Git repository, or without a Git executable on the server, only **Files**
works. The pane reads its lists when it opens, on **Refresh**, on a change of the view,
and when the window gets focus. It does not watch files.

### Scopes

**All changes** compares the session base with the current files. It is the default
scope when the session has a base. Each session can save a base in `diff_bases`.
All views of the session read that choice on refresh. Changing the base returns
the view to the default scope. It never changes the worktree creation record.

- A branch uses the merge base of `HEAD` and the local or remote-tracking branch.
  The server reads local refs on each refresh. It does not update them. A rebase or merge
  can move the base even when the saved branch name stays the same.
- A commit ID fixes the base at that commit. **Worktree base** selects the commit
  that bbflow recorded at creation.
- **Default** clears the saved choice. A ready managed worktree follows its launch
  branch. A tag, a commit ID, or a revision expression such as `@{u}` or `@{-1}`
  keeps the creation commit.
  For a launch from `HEAD` or `@`, bbflow uses the default branch only if the merge base
  is the creation commit or a descendant of it. This keeps earlier work on a
  feature branch out of the diff.
- The default branch is the target of `origin/HEAD`, or else `main`. Other sessions
  use its merge base with `HEAD` by default. They have no default base if the
  branch or merge base is missing, or if the merge base is `HEAD`.
- If a branch disappears or loses its common history with `HEAD`, a managed
  worktree uses the creation commit when available. Other sessions have no base.
  The view warns when a saved choice is unavailable and keeps it for later refreshes.
  If the creation commit is also unavailable, the view can still show uncommitted
  changes and let the user choose another base.

The commit list follows the first parent from `HEAD`, up to 30 commits, and stops at the
base. Without a base, it lists the latest commits of `HEAD`. It omits the last commit of
a shallow clone, because its parent is missing, and it keeps a root commit. When a
rebase or a reset removes a selected commit, or the session loses its base, the next
refresh uses the default changes.

| Choice | Old side | New side |
| --- | --- | --- |
| **All changes** | The session base. | The current files. |
| **Uncommitted changes** | `HEAD`, or the empty tree in a repository without commits. | The current files. |
| One commit | Its first parent, or the empty tree for a root commit. | Its own tree. |
| A range | The first parent of the oldest selected commit. | The newest selected commit, or the current files when the range has **Uncommitted changes**. |

A diff that ends at a commit has no untracked files. The labels do not claim that one
session made the changes, because other sessions and tools can share a workspace.

### Images and Markdown preview

PNG, JPEG, GIF, WebP, and SVG files show as images. The server reads the raster format
from the first bytes of the file, not from its extension. Images show only in `img`
elements, from `data:` URLs, where an SVG file cannot run scripts or load other files.
The page policy also allows images only from the page and from `data:` URLs. An SVG
file shows as an image only when it is well-formed XML with the root element `svg` in
the SVG namespace. The browser parses it into a detached document, which runs no
scripts and loads no files.

The Markdown preview uses markdown-it to render CommonMark, GitHub tables,
strikethrough, and task lists in `.md` and `.markdown` files. It disables task list
checkboxes. Only `http:`, `https:`, and `mailto:` links open, in a new tab. Other links
show as text. `javascript:`, `vbscript:`, `file:`, and most `data:` links stay Markdown
source text. A deleted file, a binary file, a symlink, and a file above 1 MiB have no
preview.

The preview reads Markdown images from paths relative to the Markdown file, within
the workspace. A preview at a commit reads images from that commit. Remote images
and unavailable files show a label with the source and alternative text.

The preview also recognizes a standalone `img` or `picture`, optionally inside an
`h1` with plain text. It keeps a numeric image width and skips comments in the heading.
For a `picture`, it selects a single path from a `source` that matches the light or
dark appearance when the preview opens. Otherwise it uses the `img` source.
The preview shows other HTML as text.

### File menu

The file menu copies the absolute or the relative path of the selected file. For a
current file in the workspace, **Show in Finder** shows the file in Finder. For a
current HTML file on a local connection, **Open in browser** opens it in the default browser, also above
1 MiB. A deleted file, a symlink, and a diff that ends at a commit do not have these two
items. The ⋯ button of the file header shows the result of an item as its tooltip.

The server rejects a path through a symlink. On macOS, it runs `open -R` for
`workspace-reveal`, so Finder selects the file and does not open it. For
`workspace-open`, it runs `open -a` with the application that opens `https` links, so an
editor that owns HTML files does not open the file. The browser loads the file as a
`file:` page, with its relative and external files. A `file:` page has an opaque origin,
so the server rejects its RPCs. Thus a report cannot control bbflow.

### File list in a narrow pane

A view of Changes or Files that is narrower than 560 pixels shows the file list and the
file view one at a time. This applies next to the session and in the
[mobile layout](web-client.md#mobile-layout).

### Server rules

The server finds the workspace and reads the files with these rules:

- The server resolves the workspace and the baseline commit from the session ID. It
  never accepts a workspace path from the client. A session in a subfolder of a
  repository sees only its own folder, with paths relative to it.
- The server reads current files through `os.Root`. It refuses `..`, absolute paths, and
  symlinks that leave the workspace. Special files are not opened.
- A symlink shows its target text on both sides, as in Git, and is not followed. A
  folder list has a symlink as one entry. The server does not list a path that is a
  symlink or that goes through a symlink.

The server runs Git with these rules:

- Git runs with `GIT_OPTIONAL_LOCKS=0`, so it does not take `index.lock` from a live
  agent. It also runs with literal pathspecs, `core.fsmonitor=false`, `--no-ext-diff`,
  `--no-textconv`, and a 10-second timeout.
- The server sets `GIT_NO_LAZY_FETCH=1` when Git resolves revisions or checks object
  types. In a partial clone, Git can still fetch missing blobs to show changes.
- A client disconnect cancels the Git work. The scan of untracked files stops at the
  file limit. Clean filters from the repository configuration, such as Git LFS, still
  run when Git compares work files.
- Git messages use the C locale. Only the "not a git repository" message of Git marks a
  folder outside Git. Other failures, such as a `safe.directory` refusal, show their
  error.
- The ignore marks come from `git check-ignore` in each listed folder, so a submodule
  and a nested repository use their own ignore rules. The command does not support
  literal pathspecs, so the server sends each name with a `./` prefix through standard
  input. When the command fails, the tree has no ignore marks and shows the error.

Git finds the changed lines on the server, and the browser then finds the changed text
inside each block. The server finds the changed lines with these rules:

- When both sides of a file are text, the server runs
  `git diff -U0 --inter-hunk-context=0` with the commits and paths of the line counts.
  Thus the file attributes apply, such as an `eol` setting. The server reads only the
  hunk headers while Git writes its output, so the size of the patch has no limit.
- The changed lines must fit the two sides of the reply. The blocks must follow each
  other, and the lines between them must be equal. Only the CR of a CRLF line end does
  not count.
- When the changed lines do not fit, the server writes copies of the two sides to a
  temporary folder and compares them with `git diff --no-index`. This happens when a
  file changes between the reads. It also happens when Git compares other sides, for
  example after `git rm --cached` or a change of the file type. The file attributes do
  not apply to the copies, so their changed lines can differ from the line counts.
- Both comparisons use the Git configuration of the workspace, such as
  `diff.algorithm`. When a comparison fails, the file shows the error.

### Limits

| Item | Limit | Above the limit |
| --- | --- | --- |
| Text side of a file | 1 MiB | A note shows instead of its content. |
| Image side of a file | 5 MiB | A note shows instead of its content. |
| Changed list | 5,000 files | The list shows a note. The line total is a minimum. |
| Filter list of **Files** | 20,000 paths | The list shows a note. |
| Entries in one reply of folder lists | 20,000 | The folder shows a note and an arbitrary part of its entries. |
| Folders in one request | 200 | A refresh closes the open folders above this number. |
| Reads for the line counts of untracked files, for each list | 32 MiB | Later untracked files show no count. The line total is a minimum. |
| Commits in the commit list | 30 | The menu says that older commits are not listed. |
| Blocks of changed lines in one file | 10,000 | The server joins the blocks with the shortest gaps, and the first ones of equal gaps, until 10,000 blocks remain. A joined block includes the unchanged lines between its parts. |
| Block for marks of changed text | 4,000 characters on each side | The whole block is marked as changed text. |
| Time for marks of changed text, for each file | 0.5 seconds | Each later block is marked as changed text as a whole. |

- A side with a NUL byte in its first 8000 bytes, or with invalid UTF-8, is binary. A
  binary side with the signature of a PNG, JPEG, GIF, or WebP file is an image. Text
  stays text, so an SVG file has the limit of a text side. Other image formats, such as
  AVIF, HEIC, TIFF, BMP, and ICO, show as binary files.
- The clients use binary Protobuf for images. The size limit also lets two image
  sides fit in one 16 MiB message when ProtoJSON encodes the bytes as base64.
- An untracked file above 1 MiB has no line count, so the line total is a minimum. Such
  a file counts as binary instead when its first 512 bytes are binary data with one of
  these image signatures.
- The line total is also a minimum for an untracked path that is not a regular file. The
  same applies to a path that is deleted from the index and also untracked.
- In a Git LFS repository, a committed side has the pointer text. The diff then shows
  that text in place of the old image.
- Git detects a rename only between tracked files with similar content. An untracked new
  file and its deleted original show as two changes.
- The unified layout shows all lines of a removed block at once. A deleted file of
  1 MiB can make the page wait for some seconds.
- The filter of **Files** does not find ignored files.

**Show in Finder** and **Open in browser** have these limits:

- They need the browser and the server on the same computer. Only macOS has these two
  openers now. On other systems, a click shows an error.
- **Open in browser** uses the default browser, which can differ from the browser of the
  bbflow tab. Browsers can block module scripts and `fetch()` in a `file:` page.
- bbflow does not confine the browser to the session workspace. A `file:` page can load
  any local file that the browser can read, for example as a style sheet or an image. By
  default, a script in a `file:` page cannot read another local file.
- The server checks the path, and then the browser reads the path again. A process that
  changes the path between these steps can make the browser show another file, also a
  file outside the workspace.

## Side terminal

The side terminal is a shell for ad hoc commands in the session workspace. It is the
**Shell** view of the [workspace pane](#workspace-pane). Drafts have no side terminal. An
ended session has one while its workspace exists. See
[PROTOCOL.md](../PROTOCOL.md#side-terminals) for its operations.

- The server does not record the side terminal. SQLite has no events, run, or screen of
  it. Search history, the handoff folder, and `bbflow query` cannot read it.
- The side terminal does not change the session status, the view count, or the session
  order.
- Each session has at most one live side terminal, and all views of the session share
  it. The message editor sends only to the session terminal.
- Only a click of the user starts a shell, with `$SHELL -i` in the session workspace. A
  click joins the live side terminal when the session has one. A reconnection and a
  return to the session join the shell, but they never start one.
- Each shell has an ID. A view rejoins and stops only the shell that it showed. It does
  not join or stop a newer shell that another view started after that shell ended.
- A hidden view leaves the shell running and the browser tab connected. The hidden
  terminal keeps its PTY size.
  **Stop shell** ends the shell and its foreground job for every view.
- Stop session ends only the session terminal. Archive and a server stop end the side
  terminal. A managed worktree cannot be removed while a side terminal uses it.

### Limits

- The side terminal keeps its screen only in server memory.
- Its output is lost when it ends, and no history can read it.
