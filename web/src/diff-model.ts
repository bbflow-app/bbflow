import type { Base, Baseline, ChangedFile, Commit, DiffRequest, FileSide, FolderEntry, WorkspaceFile, WorkspaceFolder, WorkspaceFolders } from './protocol.js';

export type DiffLayout = 'split' | 'unified';
export type FileScope = 'changed' | 'files';

// One row of the file list. An unchanged file has no change.
export interface FileEntry { path: string; change?: ChangedFile }

// The changes that the scope menu selects. 'all' is the base baseline. A range selects
// the menu items from newer to older. Item 0 is the uncommitted changes. Item k is the
// commit at index k - 1 of the commit list, which is newest first.
export type Scope = 'all' | { newer: number; older: number };

// The scope of a baseline or a request. A commit that is not in the list gives null.
export function scopeOf(kind: string | undefined, from: string | undefined, to: string | undefined, commits: Commit[]): Scope | null {
  if (kind === 'base') return 'all';
  if (kind !== 'commit') return { newer: 0, older: 0 };
  const item = (id: string | undefined) => commits.findIndex(commit => commit.id === id) + 1;
  const older = item(from), newer = to ? item(to) : 0;
  return older > 0 && (newer > 0 || !to) && newer <= older ? { newer, older } : null;
}

// The request for a scope.
export function scopeRequest(scope: Scope, commits: Commit[]): DiffRequest {
  if (scope === 'all') return { baseline: 'base' };
  const from = commits[scope.older - 1], to = commits[scope.newer - 1];
  if (!from) return { baseline: 'head' };
  return to ? { baseline: 'commit', from: from.id, to: to.id } : { baseline: 'commit', from: from.id };
}

// The request for the baseline of a reply.
export function baselineRequest(baseline: Baseline): DiffRequest {
  if (baseline.kind === 'commit') return { baseline: 'commit', from: baseline.from ?? '', ...(baseline.to ? { to: baseline.to } : {}) };
  return { baseline: baseline.kind === 'base' ? 'base' : 'head' };
}

// A reply uses another baseline when the server did not find a requested commit or the
// base. The server then used its default baseline.
export function baselineMoved(request: DiffRequest, reply: Baseline): boolean {
  if (!request.baseline) return false;
  if (reply.kind !== request.baseline) return true;
  return request.baseline === 'commit' && (reply.from !== request.from || (reply.to ?? '') !== (request.to ?? ''));
}

// The scope from the anchor item to an item, in either order.
export function scopeRange(anchor: number, item: number): Scope {
  return { newer: Math.min(anchor, item), older: Math.max(anchor, item) };
}

// The scope after a step to the older or the newer item. A range, or all changes, goes
// to its end in that direction. There is no step past the first or the last item.
export function stepScope(scope: Scope, older: boolean, items: number): Scope | null {
  const range = scope === 'all' ? { newer: 0, older: items - 1 } : scope;
  let item = older ? range.older : range.newer;
  if (scope !== 'all' && range.newer === range.older) item += older ? 1 : -1;
  return item >= 0 && item < items ? { newer: item, older: item } : null;
}

// The button text of a scope. One commit shows its subject. scopeId gives its ID.
export function scopeLabel(scope: Scope, commits: Commit[]): string {
  if (scope === 'all') return 'All changes';
  if (scope.older === 0) return 'Uncommitted changes';
  if (scope.newer === scope.older) return commits[scope.older - 1]?.subject ?? '';
  const count = scope.older - Math.max(scope.newer, 1) + 1;
  const commitsText = `${count} ${count === 1 ? 'commit' : 'commits'}`;
  return scope.newer === 0 ? `${commitsText} and uncommitted changes` : `${commitsText}, ${shortId(commits[scope.older - 1]?.id ?? '')} to ${shortId(commits[scope.newer - 1]?.id ?? '')}`;
}

// The short ID of the commit of a one-commit scope, or an empty text.
export function scopeId(scope: Scope, commits: Commit[]): string {
  return scope !== 'all' && scope.older > 0 && scope.newer === scope.older ? shortId(commits[scope.older - 1]?.id ?? '') : '';
}

export function shortId(id: string): string { return id.slice(0, 7); }

// The text that names the base.
export function baseText(base: Base): string {
  if (base.fixed) return `Since commit ${shortId(base.commit)}`;
  return base.branch ? `Since the merge base with ${base.branch} (${shortId(base.commit)})` : `Since the worktree base (${shortId(base.commit)})`;
}

// Below this width of the editor area, the split layout is too narrow to read.
export const splitMinWidth = 520;

export function effectiveLayout(preferred: DiffLayout, width: number): DiffLayout {
  return preferred === 'split' && width < splitMinWidth ? 'unified' : preferred;
}

// Changed lists only changed files. Files lists every workspace path that Git knows and
// marks changed files. It is the result of the filter in Files. Deleted files stay in
// it, because they are changes.
export function fileEntries(changes: ChangedFile[], paths: string[], scope: FileScope, query: string): FileEntry[] {
  const byPath = new Map(changes.map(change => [change.path, change]));
  let entries: FileEntry[];
  if (scope === 'changed') {
    entries = changes.map(change => ({ path: change.path, change }));
  } else {
    const all = new Set([...paths, ...byPath.keys()]);
    entries = [...all].map(path => {
      const change = byPath.get(path);
      return change ? { path, change } : { path };
    });
  }
  entries.sort((a, b) => a.path < b.path ? -1 : a.path > b.path ? 1 : 0);
  const needle = query.trim().toLowerCase();
  return needle ? entries.filter(entry => entry.path.toLowerCase().includes(needle)) : entries;
}

// One row of the Files tree. A note row has a text about its folder as the name.
export interface TreeRow {
  path: string;
  name: string;
  depth: number;
  kind: FolderEntry['kind'] | 'note';
  ignored: boolean;
  expanded: boolean;
  change: ChangedFile | undefined;
  changed: boolean; // A folder with a changed file below it.
}

// List the rows of the Files tree in display order. The key of the workspace folder is
// an empty path. An open folder shows its entries, or a note until its list arrives. A
// folder in failed has no list and no request in progress.
export function treeRows(folders: ReadonlyMap<string, WorkspaceFolder>, expanded: ReadonlySet<string>, changes: ChangedFile[], failed: ReadonlySet<string> = new Set()): TreeRow[] {
  const byPath = new Map(changes.map(change => [change.path, change]));
  // A deleted file is not in a folder list. The mark on its folder shows the change.
  const changedFolders = new Set<string>();
  for (const { path } of changes) {
    for (let slash = path.indexOf('/'); slash > 0; slash = path.indexOf('/', slash + 1)) changedFolders.add(path.slice(0, slash));
  }
  const rows: TreeRow[] = [];
  const add = (parent: string, depth: number): void => {
    const note = (name: string): void => {
      rows.push({ path: parent, name, depth, kind: 'note', ignored: false, expanded: false, change: undefined, changed: false });
    };
    const folder = folders.get(parent);
    if (!folder) return note(failed.has(parent) ? 'Cannot read this folder. Click Refresh to try again.' : 'Reading…');
    if (folder.missing) return note('This folder is not available now.');
    for (const entry of folder.entries) {
      const path = parent ? `${parent}/${entry.name}` : entry.name;
      const open = entry.kind === 'folder' && expanded.has(path);
      rows.push({ path, name: entry.name, depth, kind: entry.kind, ignored: !!entry.ignored, expanded: open, change: byPath.get(path), changed: changedFolders.has(path) });
      if (open) add(path, depth + 1);
    }
    if (folder.truncated) note('This folder has more entries. bbflow limits the number of entries that it lists.');
    else if (folder.entries.length === 0) note('Empty folder');
  };
  add('', 0);
  return rows;
}

// The folders of one list request: the workspace folder, then the open folders in path
// order. A parent comes before its folders, so a limit keeps the parents.
export function openFolders(expanded: ReadonlySet<string>, limit: number): string[] {
  return ['', ...[...expanded].sort()].slice(0, limit);
}

// FolderTree holds the open folders of the Files tree and their lists. Each request
// takes a token for its folders. Only the latest request of an open folder applies its
// reply. Thus an earlier reply cannot replace newer entries or close a reopened folder.
export class FolderTree {
  private readonly folders = new Map<string, WorkspaceFolder>();
  private readonly expanded = new Set<string>();
  private readonly reads = new Map<string, object>();
  // The workspace folder when its latest request failed before it had a list. It cannot
  // close, so it shows a note in place of "Reading…".
  private readonly failed = new Set<string>();

  clear(): void {
    this.folders.clear();
    this.expanded.clear();
    this.reads.clear();
    this.failed.clear();
  }

  isOpen(path: string): boolean { return this.expanded.has(path); }
  open(path: string): void { this.expanded.add(path); }

  // Close a folder and the folders below it. Their requests become obsolete, and a
  // refresh does not list them.
  close(path: string): void {
    for (const open of [...this.expanded]) {
      if (open !== path && !open.startsWith(`${path}/`)) continue;
      this.expanded.delete(open);
      this.folders.delete(open);
      this.reads.delete(open);
    }
  }

  // The folders of a refresh request. One request has a folder limit. Close the open
  // folders above it.
  refreshPaths(limit: number): string[] {
    const paths = openFolders(this.expanded, limit);
    const listed = new Set(paths);
    for (const path of [...this.expanded]) if (!listed.has(path)) this.close(path);
    return paths;
  }

  // Start a request for these folders. Earlier requests for them become obsolete.
  request(paths: string[]): object {
    const token = {};
    for (const path of paths) {
      this.reads.set(path, token);
      this.failed.delete(path);
    }
    return token;
  }

  // Report that the request of this token is the latest request for the folder.
  current(path: string, token: object): boolean { return this.reads.get(path) === token; }

  // Apply the reply of a request. Skip a folder that a later request reads or that the
  // user closed. Return the folders that need a request of their own.
  //
  // The folders of one reply share the entry limit. A truncated folder in a reply for
  // more than one folder can thus have fewer entries than its own reply has. Keep its
  // shown entries until its own reply arrives. A refresh closes a folder that is gone.
  // The reply for one opened folder keeps it, with a note.
  apply(reply: WorkspaceFolders, token: object, refresh: boolean): string[] {
    const alone: string[] = [];
    for (const folder of reply.folders) {
      if (!this.current(folder.path, token)) continue;
      if (folder.truncated && reply.folders.length > 1) alone.push(folder.path);
      else if (folder.missing && folder.path && refresh) this.close(folder.path);
      else this.folders.set(folder.path, folder);
    }
    return alone;
  }

  // The open folders of this request that have no list. They show "Reading…". After a
  // failed request, each of them needs a request of its own.
  unread(token: object): string[] {
    return [...this.expanded].filter(path => this.current(path, token) && !this.folders.has(path)).sort();
  }

  // Record the failure of the latest request for one folder. A folder with a list stays
  // open with its shown entries. A folder without a list has nothing to show, so it
  // closes. The workspace folder cannot close. It shows that its read failed.
  fail(path: string): void {
    if (this.folders.has(path)) return;
    if (path) this.close(path);
    else this.failed.add(path);
  }

  rows(changes: ChangedFile[]): TreeRow[] { return treeRows(this.folders, this.expanded, changes, this.failed); }
}

export function statusTitle(change: ChangedFile): string {
  if (change.untracked) return change.status === 'M' ? 'Modified, not tracked by Git' : 'Added, not tracked by Git';
  switch (change.status) {
    case 'A': return 'Added';
    case 'D': return 'Deleted';
    case 'R': return `Renamed from ${change.oldPath ?? ''}`;
    case 'T': return 'Type changed';
    default: return 'Modified';
  }
}

// A line count with a comma for thousands, as in 1,240.
export function lineCount(count: number): string {
  return count.toLocaleString('en-US');
}

// Counts are -1 when the server does not know them, for example for a binary file.
export function countText(change: ChangedFile): { added: string; removed: string } {
  if (change.binary) return { added: 'binary', removed: '' };
  return {
    added: change.added >= 0 ? `+${lineCount(change.added)}` : '',
    removed: change.removed > 0 ? `−${lineCount(change.removed)}` : '',
  };
}

// The sum of the line counts of the listed files. A binary file has no lines. The sum
// is a minimum when a text file has no count or when the list is incomplete.
export interface LineTotal { added: number; removed: number; minimum: boolean }

export function lineTotal(files: ChangedFile[], truncated: boolean): LineTotal {
  const total = { added: 0, removed: 0, minimum: truncated };
  for (const file of files) {
    if (file.binary) continue;
    if (file.added < 0 || file.removed < 0) total.minimum = true;
    total.added += Math.max(file.added, 0);
    total.removed += Math.max(file.removed, 0);
  }
  return total;
}

// Explain a side that has no text to show. Return an empty string for text.
export function sideNote(side: FileSide): string {
  switch (side.state) {
    case 'binary': return 'Binary file. bbflow does not show its content.';
    case 'tooLarge': return 'This file is too large to show. The limit is 1 MiB for text and 5 MiB for PNG, JPEG, GIF, and WebP images.';
    case 'other': return 'This path is a folder, a submodule, or a special file.';
    default: return '';
  }
}

// The formats of the image sides that the server sends.
const imageFormats = new Map([['image/png', 'PNG'], ['image/jpeg', 'JPEG'], ['image/gif', 'GIF'], ['image/webp', 'WebP']]);

export function isSVG(path: string): boolean {
  const name = path.slice(path.lastIndexOf('/') + 1).toLowerCase();
  return name.length > 4 && name.endsWith('.svg');
}

const svgNamespace = 'http://www.w3.org/2000/svg';
const svgRoots = new WeakMap<FileSide, boolean>();

// Report that text is a well-formed XML document with an svg root element in the SVG
// namespace. The XML parser of the browser reads it, as for an img element. The parsed
// document stays detached, so it runs no scripts and loads no files. Without DOMParser,
// as in Node, no text is SVG.
export function svgRoot(text: string): boolean {
  if (typeof DOMParser === 'undefined') return false;
  const document = new DOMParser().parseFromString(text, 'image/svg+xml');
  const root = document.documentElement;
  return root?.localName === 'svg' && root.namespaceURI === svgNamespace && document.getElementsByTagNameNS('*', 'parsererror').length === 0;
}

// SVG text has an svg root element. Other text of an SVG path, such as the pointer text
// of Git LFS, is not an image. Each side keeps its result, so that a render parses its
// text one time.
function svgText(path: string, side: FileSide): boolean {
  if (side.state !== 'text' || side.symlink || !isSVG(path)) return false;
  let root = svgRoots.get(side);
  if (root === undefined) {
    root = svgRoot(side.text ?? '');
    svgRoots.set(side, root);
  }
  return root;
}

// The image of a side, or null. The server sends a raster image as base64. An SVG file
// is text, and svg selects its image in place of its text. A symlink is never an image.
export function sideImage(path: string, side: FileSide, svg: boolean): { url: string; format: string } | null {
  const format = imageFormats.get(side.mediaType ?? '');
  if (side.state === 'image' && format && side.data) return { url: `data:${side.mediaType};base64,${side.data}`, format };
  if (svg && svgText(path, side)) {
    return { url: `data:image/svg+xml;charset=utf-8,${encodeURIComponent(side.text ?? '')}`, format: 'SVG' };
  }
  return null;
}

// One side of the image view. A text side without an image shows its text in place of
// the image. Another side without an image shows a note.
export interface ImageSide { label: string; alt: string; url: string; format: string; size: number; note: string; text?: string }

// The shown sides of a file with their paths. The file view shows the new side. A diff
// shows the old and the new side. The old side of a rename uses its old path.
function shownSides(file: WorkspaceFile, diff: boolean, oldPath: string): [string, string, FileSide][] {
  return diff ? [['Old', oldPath, file.old], ['New', file.path, file.new]] : [['', file.path, file.new]];
}

// The sides of the image view, or null when the file shows as text or with a note. The
// view shows a file with an image on a shown side. It also shows SVG text next to a side
// without text, so that Source keeps the SVG text in view. A missing side is not shown.
export function imageSides(file: WorkspaceFile, diff: boolean, svg: boolean, oldPath = file.path): ImageSide[] | null {
  const shown = shownSides(file, diff, oldPath).filter(([, , side]) => side.state !== 'missing');
  const sides = shown.map(([label, path, side]): ImageSide => {
    const image = sideImage(path, side, svg);
    const name = path.slice(path.lastIndexOf('/') + 1);
    const alt = label ? `${label} ${name}` : name;
    if (image) return { label, alt, url: image.url, format: image.format, size: side.size, note: '' };
    const blank = { label, alt, url: '', format: '', size: side.size };
    if (side.state === 'text') return { ...blank, note: side.symlink ? 'Symbolic link. The text is the link target.' : '', text: side.text ?? '' };
    return { ...blank, note: sideNote(side) || 'This version is not an image.' };
  });
  const svgBesideBinary = shown.some(([, path, side]) => svgText(path, side)) && sides.some(side => side.text === undefined && !side.url);
  return sides.some(side => side.url) || svgBesideBinary ? sides : null;
}

// Report that a shown side is SVG text, which can show as an image or as text.
export function hasSVG(file: WorkspaceFile, diff: boolean, oldPath = file.path): boolean {
  return shownSides(file, diff, oldPath).some(([, path, side]) => svgText(path, side));
}

// The format, the pixel size, and the file size of an image. A pixel size of 0 is not
// known. An SVG file has no pixel size.
export function imageDetails(side: ImageSide, width = 0, height = 0): string {
  const pixels = side.format !== 'SVG' && width > 0 && height > 0 ? `${width} × ${height}` : '';
  return [side.format, pixels, sizeText(side.size)].filter(Boolean).join(' · ');
}

export function sizeText(bytes: number): string {
  if (bytes < 1024) return `${bytes} ${bytes === 1 ? 'byte' : 'bytes'}`;
  const [value, unit] = bytes < 1024 * 1024 ? [bytes / 1024, 'KiB'] : [bytes / (1024 * 1024), 'MiB'];
  return `${value < 10 ? value.toFixed(1) : Math.round(value)} ${unit}`;
}

// Open in browser opens the current file of an HTML file. The server rejects a path
// through a symbolic link, so the button is not shown for a symbolic link. A file above
// the size limit can open, because the browser reads the file and not the reply.
export function openable(file: WorkspaceFile): boolean {
  return languageName(file.path) === 'html' && !file.baseline.to && !file.new.symlink &&
    (file.new.state === 'text' || file.new.state === 'binary' || file.new.state === 'tooLarge');
}

export type Language = 'javascript' | 'jsx' | 'typescript' | 'tsx' | 'go' | 'python' | 'json' | 'markdown' | 'css' | 'html' | 'yaml' | 'rust' | 'scala' | 'shell' | '';

const extensions: Record<string, Language> = {
  js: 'javascript', mjs: 'javascript', cjs: 'javascript', jsx: 'jsx', ts: 'typescript', mts: 'typescript',
  cts: 'typescript', tsx: 'tsx', go: 'go', py: 'python', json: 'json', md: 'markdown', markdown: 'markdown',
  css: 'css', html: 'html', htm: 'html', yaml: 'yaml', yml: 'yaml', rs: 'rust', scala: 'scala', sc: 'scala',
  sbt: 'scala', sh: 'shell', bash: 'shell', zsh: 'shell',
};

export function languageName(path: string): Language {
  const name = path.slice(path.lastIndexOf('/') + 1).toLowerCase();
  if (['.bashrc', '.zshrc', '.profile'].includes(name)) return 'shell';
  const dot = name.lastIndexOf('.');
  return dot > 0 ? extensions[name.slice(dot + 1)] ?? '' : '';
}

// These full names are not file extensions, but Markdown authors often use them.
const fenceNames: Record<string, Language> = {
  javascript: 'javascript', typescript: 'typescript', golang: 'go', python: 'python', rust: 'rust', shell: 'shell',
};

// The first word of the info string of a fenced code block names its language, as in
// "```go" or "```ts title=app.ts".
export function fenceLanguage(info: string): Language {
  const word = info.trim().split(/\s/, 1)[0]?.toLowerCase() ?? '';
  if (Object.hasOwn(fenceNames, word)) return fenceNames[word] ?? '';
  return Object.hasOwn(extensions, word) ? extensions[word] ?? '' : '';
}

// Each request takes a new number. A reply for an older number is late. A late reply
// must not replace a newer view.
export class Generation {
  private value = 0;
  next(): number { return ++this.value; }
  current(value: number): boolean { return value === this.value; }
}
