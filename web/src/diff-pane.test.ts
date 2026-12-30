import { test } from 'node:test';
import assert from 'node:assert/strict';

import { DiffPane, absolutePath, type Editor } from './diff-pane.js';
import { mountPage, node as get } from './test/page.js';
import type { Baseline, LineChange, WorkspaceChanges, ServerInfo, call } from './protocol.js';
import type { RequestFor } from './gen/api.js';

// The items of the file menu, in menu order.
const menuItems = ['diff-copy-path', 'diff-copy-relative', 'diff-reveal-line', 'diff-reveal', 'diff-open'];
const server: ServerInfo = { pid: 1, executable: '', protocol: 'test', instance: 'test', port: 1234, dataDir: '/fixture' };
const commit = '0123456789abcdef0123456789abcdef01234567';
const settle = () => new Promise(resolve => setImmediate(resolve));
const svgText = '<svg xmlns="http://www.w3.org/2000/svg"/>';

const baselines: { head: Baseline; commit: Baseline } = {
  head: { kind: 'head', label: 'Uncommitted changes', commit: 'head' },
  commit: { kind: 'commit', label: 'Commit 0123456', commit: 'parent', from: commit, to: commit },
};
const changes = (baseline: Baseline, extra: Partial<WorkspaceChanges> = {}) => ({ repository: true, baseline, commits: [{ id: commit, subject: 'Fix', files: 1 }],
  files: [{ path: 'a.txt', status: 'M', added: 1, removed: 1 }], truncated: false, ...extra });
const lines = [{ oldFrom: 0, oldTo: 1, newFrom: 0, newTo: 1 }];
const file = (baseline: Baseline) => ({ path: 'a.txt', baseline, old: { state: 'text', text: 'a\n', size: 2 }, new: { state: 'text', text: 'b\n', size: 2 }, changes: lines });
const htmlFile = (path: string, baseline: Baseline) => ({ path, baseline, old: { state: 'missing', size: 0 }, new: { state: 'text', text: '<p>Hi</p>\n', size: 10 } });

function setup() {
  mountPage();
  Object.assign(globalThis, { DOMParser: window.DOMParser });
  Object.defineProperty(get('diff-editor'), 'clientWidth', { value: 1000, configurable: true });
  type Request = RequestFor<'workspace-changes' | 'workspace-file' | 'workspace-folders' | 'workspace-open' | 'workspace-reveal'>;
  const pending: { request: Request; signal: AbortSignal | undefined; resolve(reply: unknown): void; reject(error: Error): void }[] = [];
  const send = (_server: ServerInfo, request: Request, signal?: AbortSignal) =>
    new Promise((resolve, reject) => pending.push({ request, signal, resolve, reject }));
  const shown: string[] = [], diffLines: (readonly LineChange[] | null)[] = [];
  const view = { destroy() {} };
  const editor: Editor = {
    showDiff: (_parent, path, old, now, changes) => { shown.push(`${path}: ${old}->${now}`); diffLines.push(changes); return view; },
    showFile: (_parent, path, text) => { shown.push(`${path}: ${text}`); return view; },
    showImages: (_parent, sides, layout) => { shown.push(`${layout}: ${sides.map(side => [side.label, side.format || (side.text !== undefined ? `text ${side.text}` : side.note)].filter(Boolean).join(' ')).join(', ')}`); return view; },
  };
  const pane = new DiffPane(() => server, send as typeof call, editor);
  pane.select('session');
  pane.setShown(true, 'changed');
  return { pending, shown, diffLines, pane };
}

const dot = (item: number) => get('diff-scope-menu').querySelector<HTMLButtonElement>(`.scope-dot[data-item="${item}"]`)!;
const row = (item: number) => get('diff-scope-menu').querySelector<HTMLButtonElement>(`.scope-text[data-item="${item}"]`)!;
const rows = () => [...get('diff-scope-menu').querySelectorAll('.scope-row')];
const key = (name: string) => get('diff-pane').dispatchEvent(new window.KeyboardEvent('keydown', { key: name }));
const clickFile = (path: string) => get('diff-list').querySelector<HTMLButtonElement>(`[data-file="${path}"]`)!.click();

test('only a request for Split below the width limit explains the fallback', () => {
  const { pane } = setup();
  const split = get('diff-split'), hint = get('diff-layout-hint');
  const width = (value: number) => Object.defineProperty(get('diff-editor'), 'clientWidth', { value });
  width(519);
  pane.setShown(false);
  pane.setShown(true);
  assert.ok(hint.hidden);
  split.click();
  assert.equal(split.getAttribute('aria-pressed'), 'false');
  assert.equal(hint.hidden, false);
  get('diff-unified').click();
  assert.ok(hint.hidden);
  split.click();
  width(520);
  split.click();
  assert.equal(split.getAttribute('aria-pressed'), 'true');
  assert.ok(hint.hidden);
});

test('a file reply without the selected commit reads the list again, and a failed read stops there', async () => {
  const { pending, shown, diffLines } = setup();
  assert.deepEqual(pending[0]!.request.diff, {});
  pending[0]!.resolve(changes(baselines.head));
  await settle();
  assert.deepEqual(pending[1]!.request.diff, { baseline: 'head', path: 'a.txt' });
  pending[1]!.resolve(file(baselines.head));
  await settle();
  assert.equal(shown.length, 1);
  // The diff gets the changed lines of the reply.
  assert.deepEqual(diffLines, [lines]);
  assert.equal(get('diff-scope-label').textContent, 'Uncommitted changes');

  // Select the commit. Its row closes the menu and gives the focus to the scope button.
  // The list and the file request use the commit.
  get<HTMLButtonElement>('diff-scope').click();
  assert.equal(get('diff-scope-menu').hidden, false);
  row(1).click();
  assert.equal(get('diff-scope-menu').hidden, true);
  assert.ok(document.activeElement === get<HTMLButtonElement>('diff-scope'));
  assert.deepEqual(pending[2]!.request.diff, { baseline: 'commit', from: commit, to: commit });
  assert.equal(get('diff-scope-id').textContent, '0123456');
  assert.equal(get('diff-scope-label').textContent, 'Fix');
  pending[2]!.resolve(changes(baselines.commit));
  await settle();
  assert.deepEqual(pending[3]!.request.diff, { baseline: 'commit', from: commit, to: commit, path: 'a.txt' });

  // A rebase removed the commit before the file request. The pane does not show this
  // file. It reads the list again with the default baseline, and that read fails.
  pending[3]!.resolve(file(baselines.head));
  await settle();
  assert.equal(shown.length, 1);
  assert.equal(pending[4]!.request.operation, 'workspace-changes');
  assert.deepEqual(pending[4]!.request.diff, {});
  pending[4]!.reject(new Error('connection lost'));
  for (let i = 0; i < 5; i++) await settle();
  assert.equal(pending.length, 5, 'the failed list read started another request');
  assert.equal(get('diff-status').textContent, 'Cannot read the changes: connection lost');
  assert.match(get('diff-note').textContent, /not in the history of HEAD now/);

  // A later refresh recovers with the default baseline.
  get('diff-refresh').click();
  assert.deepEqual(pending[5]!.request.diff, {});
  pending[5]!.resolve(changes(baselines.head, { commits: [] }));
  await settle();
  assert.deepEqual(pending[6]!.request.diff, { baseline: 'head', path: 'a.txt' });
  pending[6]!.resolve(file(baselines.head));
  await settle();
  assert.equal(shown.length, 2);
  assert.equal(get('diff-note').hidden, true);
  assert.equal(get('diff-scope-label').textContent, 'Uncommitted changes');
  assert.equal(get('diff-scope-id').textContent, '');
});

test('a late file reply does not change a newer menu choice', async () => {
  const { pending, shown } = setup();
  const base: Baseline = { kind: 'base', label: 'Since worktree base', commit: 'base' };
  const withBase = { base: { commit: 'base' } };
  pending[0]!.resolve(changes(base, withBase));
  await settle();
  assert.equal(get('diff-scope-label').textContent, 'All changes');
  pending[1]!.resolve(file(base));
  await settle();
  get<HTMLButtonElement>('diff-scope').click();
  row(1).click();
  pending[2]!.resolve(changes(baselines.commit, withBase));
  await settle();
  assert.deepEqual(pending[3]!.request.diff, { baseline: 'commit', from: commit, to: commit, path: 'a.txt' });

  // Select Uncommitted changes while the file request for the commit is pending. A
  // rebase removed the commit, so its reply uses the default baseline. The reply comes
  // after the new choice and does nothing.
  get<HTMLButtonElement>('diff-scope').click();
  row(0).click();
  assert.deepEqual(pending[4]!.request.diff, { baseline: 'head' });
  assert.equal(pending[3]!.signal?.aborted, true);
  pending[3]!.resolve(file(base));
  for (let i = 0; i < 3; i++) await settle();
  assert.equal(pending.length, 5);
  pending[4]!.resolve(changes(baselines.head, { ...withBase, commits: [] }));
  await settle();
  assert.equal(get('diff-scope-label').textContent, 'Uncommitted changes');
  assert.deepEqual(pending[5]!.request.diff, { baseline: 'head', path: 'a.txt' });
  pending[5]!.resolve(file(baselines.head));
  await settle();
  assert.equal(shown.length, 2);
  assert.equal(get('diff-note').hidden, true);
});

test('the line total follows the selected changes and keeps its space until the reply of a new choice', async () => {
  const { pending, pane } = setup();
  const node = get('diff-total');
  const total = () => node.textContent;
  const waiting = () => node.classList.contains('waiting');
  assert.equal(node.hidden, true);
  const files = [{ path: 'a.txt', status: 'M', added: 1200, removed: 18 }, { path: 'b.txt', status: 'A', added: 40, removed: 0 },
    { path: 'c.png', status: 'M', added: -1, removed: -1, binary: true }];
  pending[0]!.resolve(changes(baselines.head, { files }));
  await settle();
  assert.equal(node.hidden, false);
  assert.equal(total(), '+1,240−18');
  assert.equal(node.title, '');
  // The filter does not change the total.
  get<HTMLInputElement>('diff-filter').value = 'b.txt';
  get('diff-filter').dispatchEvent(new window.Event('input'));
  assert.equal(total(), '+1,240−18');
  get<HTMLInputElement>('diff-filter').value = '';
  get('diff-filter').dispatchEvent(new window.Event('input'));

  // The list still has the changes of the earlier choice. The numbers are hidden, and
  // keep their space, until the reply of the commit arrives.
  get<HTMLButtonElement>('diff-scope').click();
  row(1).click();
  const request = pending.at(-1)!;
  assert.deepEqual(request.request.diff, { baseline: 'commit', from: commit, to: commit });
  assert.equal(waiting(), true);
  assert.equal(node.hidden, false);
  request.resolve(changes(baselines.commit));
  await settle();
  assert.equal(waiting(), false);
  assert.equal(total(), '+1−1');

  // A file without a count, or a cut list, makes the total a minimum.
  get('diff-refresh').click();
  assert.equal(waiting(), false);
  pending.at(-1)!.resolve(changes(baselines.commit, { files: [...files, { path: 'big.log', status: 'A', added: -1, removed: 0, untracked: true }] }));
  await settle();
  assert.equal(total(), '≥+1,240−18');
  assert.match(node.title, /minimum/);
  get('diff-refresh').click();
  pending.at(-1)!.resolve(changes(baselines.commit, { truncated: true }));
  await settle();
  assert.equal(total(), '≥+1−1');

  // No changed files give a zero total. A folder outside Git and another session have no
  // total.
  get('diff-refresh').click();
  pending.at(-1)!.resolve(changes(baselines.commit, { files: [] }));
  await settle();
  assert.equal(total(), '+0−0');
  assert.equal(node.title, '');
  get('diff-refresh').click();
  pending.at(-1)!.resolve({ repository: false, reason: 'Not a Git repository.', baseline: baselines.head, commits: [], files: [], truncated: false });
  await settle();
  assert.equal(node.hidden, true);
  get('diff-refresh').click();
  pending.at(-1)!.resolve(changes(baselines.commit));
  await settle();
  assert.equal(node.hidden, false);
  assert.equal(total(), '+1−1');
  pane.select('other');
  assert.equal(node.hidden, true);
});

test('two dots select a range, the same dot cancels, and the keys step', async () => {
  const { pending } = setup();
  const commits = ['c', 'b', 'a'].map((letter, index) => ({ id: letter.repeat(40), subject: `Commit ${3 - index}`, files: 1 }));
  const newest = commits[0]!.id, oldest = commits[2]!.id;
  const withBase = { base: { commit: 'base', branch: 'main' }, commits };
  pending[0]!.resolve(changes(baselines.head, withBase));
  await settle();
  get<HTMLButtonElement>('diff-scope').click();
  const menu = get('diff-scope-menu');
  assert.equal(menu.querySelector('.scope-all')!.textContent, 'All changes');
  assert.equal(menu.querySelector('.scope-base .scope-label')!.textContent, 'main');
  assert.equal(menu.querySelector<HTMLButtonElement>('.scope-base')!.title, 'Since the merge base with main (base)');
  assert.equal(rows().length, 4);

  // The first dot selects its row at once. The menu stays open for the second dot.
  dot(1).click();
  assert.deepEqual(pending[2]!.request.diff, { baseline: 'commit', from: newest, to: newest });
  assert.equal(get('diff-scope-menu').hidden, false);
  assert.match(rows()[1]!.className, /pending/);
  // The same dot cancels the range and keeps the selection. One selected item has only
  // a highlighted row. Its dot does not fill.
  dot(1).click();
  assert.equal(pending.length, 3);
  assert.equal(rows()[1]!.className, 'scope-row in');

  // Two dots, in either order, select the commits between them.
  dot(3).click();
  dot(1).click();
  assert.deepEqual(pending[4]!.request.diff, { baseline: 'commit', from: oldest, to: newest });
  assert.equal(get('diff-scope-label').textContent, '3 commits, aaaaaaa to ccccccc');
  pending[4]!.resolve(changes({ kind: 'commit', label: '', commit: 'base', from: oldest, to: newest }, withBase));
  await settle();
  assert.equal(get('diff-scope-menu').hidden, false);
  assert.deepEqual(rows().map(node => node.className), ['scope-row', 'scope-row in linked', 'scope-row in linked', 'scope-row in linked']);

  // A range of every item stays a range. A merge commit can make it differ from All
  // changes.
  dot(0).click();
  dot(3).click();
  assert.deepEqual(pending.at(-1)!.request.diff, { baseline: 'commit', from: oldest });
  assert.equal(get('diff-scope-label').textContent, '3 commits and uncommitted changes');

  // ] steps from All changes to the newest item, and [ to an older item.
  get('diff-scope-menu').querySelector<HTMLButtonElement>('.scope-all')!.click();
  assert.deepEqual(pending.at(-1)!.request.diff, { baseline: 'base' });
  assert.equal(get('diff-scope-label').textContent, 'All changes');
  key(']');
  assert.deepEqual(pending.at(-1)!.request.diff, { baseline: 'head' });
  key('[');
  assert.deepEqual(pending.at(-1)!.request.diff, { baseline: 'commit', from: newest, to: newest });
  // Escape closes the menu.
  key('Escape');
  assert.equal(get('diff-scope-menu').hidden, true);
  assert.equal(get<HTMLButtonElement>('diff-scope').getAttribute('aria-expanded'), 'false');
});

test('a selection of All changes goes back to the default when the base is gone', async () => {
  const { pending } = setup();
  const base: Baseline = { kind: 'base', label: 'Since the merge base with main', commit: 'base' };
  pending[0]!.resolve(changes(baselines.head, { base: { commit: 'base', branch: 'main' } }));
  await settle();
  get<HTMLButtonElement>('diff-scope').click();
  get('diff-scope-menu').querySelector<HTMLButtonElement>('.scope-all')!.click();
  assert.deepEqual(pending[2]!.request.diff, { baseline: 'base' });
  pending[2]!.resolve(changes(base, { base: { commit: 'base', branch: 'main' } }));
  await settle();
  assert.equal(get('diff-scope-label').textContent, 'All changes');

  // The session changed to the default branch. The server uses the default baseline.
  // The pane then shows it and sends the default request.
  get('diff-refresh').click();
  assert.deepEqual(pending.at(-1)!.request.diff, { baseline: 'base' });
  pending.at(-1)!.resolve(changes(baselines.head));
  await settle();
  assert.equal(get('diff-scope-label').textContent, 'Uncommitted changes');
  get('diff-refresh').click();
  assert.deepEqual(pending.at(-1)!.request.diff, {});
});

test('the menu shows the notice of omitted commits also with an empty list', async () => {
  const { pending } = setup();
  pending[0]!.resolve(changes(baselines.head, { commits: [], moreCommits: true }));
  await settle();
  const button = get<HTMLButtonElement>('diff-scope');
  assert.equal(button.disabled, false);
  button.click();
  assert.equal(rows().length, 1);
  assert.match(get('diff-scope-menu').textContent, /Older commits are not listed\./);

  // Base remains available without any listed commits.
  get('diff-refresh').click();
  pending[2]!.resolve(changes(baselines.head, { commits: [] }));
  await settle();
  assert.equal(button.disabled, false);
  button.click();
  assert.ok(get('diff-scope-menu').querySelector('.scope-base'));
});

test('an image diff shows the image view, and Source shows the text of an SVG file', async () => {
  const { pending, shown } = setup();
  const files = [{ path: 'a.png', status: 'M', added: -1, removed: -1, binary: true }, { path: 'b.svg', status: 'A', added: 1, removed: 0 }];
  pending[0]!.resolve(changes(baselines.head, { files }));
  await settle();
  const png = { state: 'image', mediaType: 'image/png', data: 'AA==', size: 1 };
  pending[1]!.resolve({ path: 'a.png', baseline: baselines.head, old: png, new: { ...png, mediaType: 'image/gif' } });
  await settle();
  assert.deepEqual(shown, ['split: Old PNG, New GIF']);
  assert.equal(get('diff-source').hidden, true);
  // Unified puts the sides in one column.
  get('diff-unified').click();
  assert.equal(shown.at(-1), 'unified: Old PNG, New GIF');

  // An added SVG file shows its new side as an image. Source shows its text diff, and
  // the next file keeps that choice.
  clickFile('b.svg');
  pending[2]!.resolve({ path: 'b.svg', baseline: baselines.head, old: { state: 'missing', size: 0 }, new: { state: 'text', text: svgText, size: 42 } });
  await settle();
  assert.equal(shown.at(-1), 'unified: New SVG');
  assert.equal(get('diff-source').hidden, false);
  assert.equal(get('diff-source').textContent, 'View source');
  get('diff-source').click();
  assert.equal(shown.at(-1), `b.svg: ->${svgText}`);
  assert.equal(get('diff-source').textContent, 'View image');
  // View file shows the text too, until Source changes back to the image.
  get('diff-toggle').click();
  assert.equal(shown.at(-1), `b.svg: ${svgText}`);
  get('diff-source').click();
  assert.equal(shown.at(-1), 'unified: SVG');
});

test('Source shows SVG text next to a raster image, and a rename uses the old path for the old side', async () => {
  const { pending, shown } = setup();
  const files = [{ path: 'icon.svg', status: 'M', added: -1, removed: -1, binary: true }, { path: 'renamed.txt', oldPath: 'rename-me.svg', status: 'R', added: 0, removed: 0 }];
  pending[0]!.resolve(changes(baselines.head, { files }));
  await settle();
  // The SVG file became a PNG file.
  const svg = { state: 'text', text: '<svg xmlns="http://www.w3.org/2000/svg"/>', size: 42 };
  pending[1]!.resolve({ path: 'icon.svg', baseline: baselines.head, old: svg, new: { state: 'image', mediaType: 'image/png', data: 'AA==', size: 1 } });
  await settle();
  assert.equal(shown.at(-1), 'split: Old SVG, New PNG');
  get('diff-source').click();
  assert.equal(shown.at(-1), `split: Old text ${svg.text}, New PNG`);
  get('diff-source').click();

  // A rename from an SVG path to a text path shows the old image and the new text.
  clickFile('renamed.txt');
  assert.deepEqual(pending[2]!.request.diff, { baseline: 'head', path: 'renamed.txt', oldPath: 'rename-me.svg' });
  pending[2]!.resolve({ path: 'renamed.txt', baseline: baselines.head, old: svg, new: svg });
  await settle();
  assert.equal(shown.at(-1), `split: Old SVG, New text ${svg.text}`);
  assert.equal(get('diff-source').hidden, false);
});

test('Source keeps SVG text in view next to a binary side', async () => {
  const { pending, shown } = setup();
  pending[0]!.resolve(changes(baselines.head, { files: [{ path: 'icon.svg', status: 'M', added: -1, removed: -1, binary: true }] }));
  await settle();
  const svg = { state: 'text', text: svgText, size: 42 };
  pending[1]!.resolve({ path: 'icon.svg', baseline: baselines.head, old: svg, new: { state: 'binary', size: 4 } });
  await settle();
  assert.equal(shown.at(-1), 'split: Old SVG, New Binary file. bbflow does not show its content.');
  get('diff-source').click();
  assert.equal(shown.at(-1), `split: Old text ${svgText}, New Binary file. bbflow does not show its content.`);
  assert.equal(get('diff-note').hidden, true);
});

test('a remote view hides Open in browser for an HTML file', async () => {
  const { pending } = setup();
  Object.assign(globalThis, { location: new URL('https://mac.example.ts.net') });
  const report = { path: 'report.html', status: 'A', added: 1, removed: 0 };
  pending[0]!.resolve(changes(baselines.head, { files: [report] }));
  await settle();
  pending[1]!.resolve(htmlFile(report.path, baselines.head));
  await settle();
  assert.equal(get('diff-open').hidden, true);
  assert.equal(get('diff-reveal').hidden, false);
  get('diff-open').click();
  assert.equal(pending.length, 2);
});

test('Open in browser asks the server to open the selected HTML file', async () => {
  const { pending } = setup();
  const report = { path: 'reports/coverage.html', status: 'A', added: 1, removed: 0, untracked: true };
  pending[0]!.resolve(changes(baselines.head, { files: [report] }));
  await settle();
  assert.deepEqual(pending[1]!.request.diff, { baseline: 'head', path: 'reports/coverage.html' });
  // Before the file reply, the pane does not know that the file is there now.
  assert.equal(get('diff-open').hidden, true);
  pending[1]!.resolve(htmlFile('reports/coverage.html', baselines.head));
  await settle();
  const item = get('diff-open');
  const status = get('diff-menu-status');
  assert.equal(item.hidden, false);
  assert.equal(get('diff-reveal-line').hidden, false);
  assert.equal(get('diff-preview').hidden, true);

  item.click();
  assert.deepEqual(pending[2]!.request, { operation: 'workspace-open', session: 'session', diff: { path: 'reports/coverage.html' } });
  pending[2]!.resolve({ opened: true });
  await settle();
  assert.equal(status.textContent, 'Opened in browser');

  // A failure shows the reason of the server.
  item.click();
  pending[3]!.reject(new Error('the file is not in the session workspace now'));
  await settle();
  assert.equal(status.textContent, 'Cannot open the file in the browser: the file is not in the session workspace now');

  // Only the reply of the latest click shows. Show in Finder and Open in browser share
  // this rule.
  item.click();
  get('diff-reveal').click();
  pending[5]!.resolve({ revealed: true });
  await settle();
  assert.equal(status.textContent, 'Shown in Finder');
  pending[4]!.reject(new Error('late failure'));
  await settle();
  assert.equal(status.textContent, 'Shown in Finder');
});

test('Open in browser goes away when Changes selects a scope that ends at a commit', async () => {
  const { pending } = setup();
  const report = { path: 'report.html', status: 'M', added: 1, removed: 1 };
  pending[0]!.resolve(changes(baselines.head, { files: [report] }));
  await settle();
  pending[1]!.resolve(htmlFile('report.html', baselines.head));
  await settle();
  const item = get('diff-open');
  assert.equal(item.hidden, false);

  // The commit row changes the scope at once. The old file reply is still loaded, but it
  // is not the file of the new scope.
  get<HTMLButtonElement>('diff-scope').click();
  row(1).click();
  assert.equal(pending.length, 3);
  assert.equal(item.hidden, true);
  assert.equal(get('diff-reveal-line').hidden, true);
  item.click();
  assert.equal(pending.length, 3, 'a click before the file reply sent a request');

  // The file reply of the commit keeps the item away.
  pending[2]!.resolve(changes(baselines.commit, { files: [report] }));
  await settle();
  pending[3]!.resolve(htmlFile('report.html', baselines.commit));
  await settle();
  assert.equal(item.hidden, true);
});

test('a reply for an earlier file does not show for the selected file', async () => {
  const { pending } = setup();
  const files = [{ path: 'a.html', status: 'M', added: 1, removed: 1 }, { path: 'b.html', status: 'M', added: 1, removed: 1 }];
  pending[0]!.resolve(changes(baselines.head, { files }));
  await settle();
  pending[1]!.resolve(htmlFile('a.html', baselines.head));
  await settle();
  const item = get('diff-open');
  const status = get('diff-menu-status');
  item.click();
  assert.deepEqual(pending[2]!.request.diff, { path: 'a.html' });

  clickFile('b.html');
  pending[3]!.resolve(htmlFile('b.html', baselines.head));
  await settle();
  pending[2]!.reject(new Error('cannot open a.html'));
  await settle();
  assert.equal(item.hidden, false);
  assert.equal(status.textContent, '');

  item.click();
  pending[4]!.reject(new Error('cannot open b.html'));
  await settle();
  assert.equal(status.textContent, 'Cannot open the file in the browser: cannot open b.html');
  assert.equal(get('diff-menu-open').dataset.tip, 'Cannot open the file in the browser: cannot open b.html');

  // A result that shows goes away when the selection changes.
  clickFile('a.html');
  assert.equal(status.textContent, '');
  assert.equal(get('diff-menu-open').dataset.tip, 'More file actions');
});

test('a result goes away when the view selects another session', async () => {
  const { pending, pane } = setup();
  pending[0]!.resolve(changes(baselines.head));
  await settle();
  pending[1]!.resolve(file(baselines.head));
  await settle();
  get('diff-reveal').click();
  pending[2]!.reject(new Error('exit status 1'));
  await settle();
  assert.equal(get('diff-menu-status').textContent, 'Cannot show the file in Finder: exit status 1');

  // A reply that comes after the change does not show either.
  get('diff-reveal').click();
  pane.select('other');
  assert.equal(get('diff-menu-status').textContent, '');
  assert.equal(get('diff-menu-open').hidden, true);
  pending[3]!.reject(new Error('late failure'));
  await settle();
  assert.equal(get('diff-menu-status').textContent, '');
});

test('a click on a file shows the file view, and Back, Changes or Files, or another session shows the list', async () => {
  const { pending, pane } = setup();
  const reading = () => get('diff-pane').classList.contains('reading');
  const click = () => clickFile('a.txt');
  pending[0]!.resolve(changes(baselines.head));
  await settle();
  // The pane selects the first changed file itself. A narrow pane still shows the list.
  assert.equal(reading(), false);
  click();
  assert.equal(reading(), true);
  get('diff-back').click();
  assert.equal(reading(), false);
  assert.equal((document.activeElement as HTMLElement).dataset.file, 'a.txt', 'the focus goes back to the row of the file');

  click();
  // Session or Terminal hides Changes. A return to Changes shows the same file.
  pane.setShown(false);
  pane.setShown(true);
  assert.equal(reading(), true, 'a return from Session or Terminal keeps the file view');
  pane.setShown(true, 'files');
  assert.equal(reading(), false, 'another view starts with its list');
  pane.setShown(true, 'changed');
  click();
  pane.select('other');
  assert.equal(reading(), false, 'another session starts with its list');
});

// The IDs of the shown items of the file menu.
const shownItems = () => menuItems.filter(id => id !== 'diff-reveal-line' && !get(id).hidden);

test('the file menu copies the absolute and the relative path of the selected file', async () => {
  const { pending, pane } = setup();
  const copied: string[] = [];
  let failure: Error | null = null;
  Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { clipboard: { writeText: async (text: string) => {
    if (failure) throw failure;
    copied.push(text);
  } } } });
  // The menu button shows only for a selected file.
  assert.equal(get('diff-menu-open').hidden, true);
  pending[0]!.resolve(changes(baselines.head, { files: [{ path: 'docs/a.txt', status: 'M', added: 1, removed: 1 }] }));
  await settle();
  assert.equal(get('diff-menu-open').hidden, false);
  assert.equal(get('diff-copy-path').hidden, false);
  assert.equal(get('diff-copy-relative').hidden, false);

  // Without a known workspace, Copy path copies nothing and tells why.
  get('diff-copy-path').click();
  await settle();
  assert.deepEqual(copied, []);
  assert.match(get('diff-menu-status').textContent, /^Cannot copy the path: the session workspace is not known/);

  pane.workspace = session => session === 'session' ? '/Users/me/work tree/' : '';
  get('diff-copy-path').click();
  await settle();
  assert.equal(get('diff-menu-status').textContent, 'Path copied');
  get('diff-copy-relative').click();
  await settle();
  assert.equal(get('diff-menu-status').textContent, 'Relative path copied');
  assert.deepEqual(copied, ['/Users/me/work tree/docs/a.txt', 'docs/a.txt']);

  failure = new Error('clipboard blocked');
  get('diff-copy-relative').click();
  await settle();
  assert.equal(get('diff-menu-status').textContent, 'Cannot copy the path: clipboard blocked');
});

test('Show in Finder asks the server to show the current file', async () => {
  const { pending } = setup();
  const files = [
    { path: 'a.txt', status: 'M', added: 1, removed: 1 },
    { path: 'gone.txt', status: 'D', added: 0, removed: 1 },
    { path: 'link', status: 'A', added: 1, removed: 0 },
  ];
  pending[0]!.resolve(changes(baselines.head, { files }));
  await settle();
  // Before the file reply, the pane does not know that the file is there now.
  assert.deepEqual(shownItems(), ['diff-copy-path', 'diff-copy-relative']);
  pending[1]!.resolve(file(baselines.head));
  await settle();
  assert.equal(get('diff-reveal').hidden, false);
  assert.equal(get('diff-reveal-line').hidden, false);

  get('diff-reveal').click();
  assert.deepEqual(pending[2]!.request, { operation: 'workspace-reveal', session: 'session', diff: { path: 'a.txt' } });
  pending[2]!.resolve({ revealed: true });
  await settle();
  assert.equal(get('diff-menu-status').textContent, 'Shown in Finder');

  // Only the reply of the latest click shows.
  get('diff-reveal').click();
  get('diff-reveal').click();
  // The server gives the cause of a failed opener, and the page names the action.
  pending[4]!.reject(new Error('exit status 1: The file /work/a.txt does not exist.'));
  await settle();
  pending[3]!.resolve({ revealed: true });
  await settle();
  assert.equal(get('diff-menu-status').textContent, 'Cannot show the file in Finder: exit status 1: The file /work/a.txt does not exist.');

  // A deleted file and a symlink have no Show in Finder. The copy items stay.
  clickFile('gone.txt');
  pending[5]!.resolve({ path: 'gone.txt', baseline: baselines.head, old: { state: 'text', text: 'a\n', size: 2 }, new: { state: 'missing', size: 0 } });
  await settle();
  assert.equal(get('diff-reveal').hidden, true);
  assert.equal(get('diff-reveal-line').hidden, true);
  assert.equal(get('diff-copy-path').hidden, false);
  get('diff-reveal').click();
  assert.equal(pending.length, 6, 'a hidden item sent a request');
  clickFile('link');
  pending[6]!.resolve({ path: 'link', baseline: baselines.head, old: { state: 'missing', size: 0 }, new: { state: 'text', text: 'a.txt', size: 5, symlink: true } });
  await settle();
  assert.equal(get('diff-reveal').hidden, true);
});

test('Show in Finder goes away when Changes selects a scope that ends at a commit', async () => {
  const { pending } = setup();
  pending[0]!.resolve(changes(baselines.head));
  await settle();
  pending[1]!.resolve(file(baselines.head));
  await settle();
  assert.equal(get('diff-reveal').hidden, false);
  get<HTMLButtonElement>('diff-scope').click();
  row(1).click();
  assert.equal(get('diff-reveal').hidden, true);
  pending[2]!.resolve(changes(baselines.commit));
  await settle();
  pending[3]!.resolve(file(baselines.commit));
  await settle();
  assert.equal(get('diff-reveal').hidden, true);
  assert.equal(get('diff-copy-path').hidden, false);
});

test('Show in Finder stays away for a file at a commit after Changes selects Uncommitted changes', async () => {
  const { pending } = setup();
  pending[0]!.resolve(changes(baselines.head));
  await settle();
  pending[1]!.resolve(file(baselines.head));
  await settle();
  get<HTMLButtonElement>('diff-scope').click();
  row(1).click();
  pending[2]!.resolve(changes(baselines.commit));
  await settle();
  pending[3]!.resolve(file(baselines.commit));
  await settle();
  assert.equal(get('diff-reveal').hidden, true);

  // The loaded file is still the file at the commit. Before the replies of the new
  // scope, the item stays away and a click sends nothing.
  get<HTMLButtonElement>('diff-scope').click();
  row(0).click();
  assert.equal(pending.length, 5);
  assert.equal(get('diff-reveal').hidden, true);
  assert.equal(get('diff-reveal-line').hidden, true);
  get('diff-reveal').click();
  assert.equal(pending.length, 5, 'a hidden item sent a request');
  pending[4]!.resolve(changes(baselines.head));
  await settle();
  pending[5]!.resolve(file(baselines.head));
  await settle();
  assert.equal(get('diff-reveal').hidden, false);
});

test('absolutePath joins the workspace and the relative path', () => {
  assert.equal(absolutePath('/Users/me/repo', 'web/src/app.ts'), '/Users/me/repo/web/src/app.ts');
  assert.equal(absolutePath('/Users/me/repo/', 'a.txt'), '/Users/me/repo/a.txt');
  assert.equal(absolutePath('/', 'a.txt'), '/a.txt');
});

test('a folder keeps focus while its entries load and a file click updates the selected row', async () => {
  const { pending, pane } = setup();
  pane.setShown(true, 'files');
  pending[1]!.resolve(changes(baselines.head));
  pending[2]!.resolve({ folders: [{ path: '', entries: [{ name: 'src', kind: 'folder' }] }] });
  await settle();
  const list = get('diff-list');
  const folder = list.querySelector<HTMLButtonElement>('[data-folder="src"]')!;
  folder.focus();
  folder.click();
  assert.equal(folder.getAttribute('aria-expanded'), 'true');
  assert.equal(list.querySelector('.tree-note')!.textContent, 'Reading…');
  pending[3]!.resolve({ folders: [{ path: 'src', entries: [{ name: 'a.txt', kind: 'file' }] }] });
  await settle();
  assert.ok(document.activeElement === folder);
  const file = list.querySelector<HTMLButtonElement>('[data-file="src/a.txt"]')!;
  file.click();
  assert.equal(file.getAttribute('aria-current'), 'true');
  assert.equal(get('diff-path').textContent, 'src/a.txt');
  folder.click();
  assert.equal(folder.getAttribute('aria-expanded'), 'false');
  assert.ok(!file.isConnected);
});

async function openMarkdown(text: string, baseline = baselines.head) {
  const { pending, pane } = setup();
  const path = 'docs/readme.md';
  pending[0]!.resolve(changes(baseline, { files: [{ path, status: 'M', added: 1, removed: 1 }] }));
  await settle();
  pending[1]!.resolve({ ...file(baseline), path, new: { state: 'text', size: text.length, text } });
  await settle();
  get('diff-preview').click();
  return { pending, pane, body: get('preview-body') };
}

const pngSide = { state: 'image', mediaType: 'image/png', data: 'AA==', size: 1 };

test('only Markdown puts the preview body in the Tab order', async () => {
  const { pane, pending, body } = await openMarkdown('Read me');
  assert.equal(body.tabIndex, 0);
  get('preview-close').click();
  const image = pane.previewImage('chat', 'photo.png');
  pending.at(-1)!.resolve({ path: 'photo.png', new: pngSide });
  await image;
  assert.ok(!body.hasAttribute('tabindex'));
  get('preview-close').click();
  get('diff-preview').click();
  assert.equal(body.tabIndex, 0);
  assert.equal(body.textContent.trim(), 'Read me');
});

test('chat image preview reads only the current image and drops a late result after close', async () => {
  const { pane, pending, shown } = setup();
  const first = pane.previewImage('chat', 'one.png');
  assert.deepEqual(pending[1]!.request, { operation: 'workspace-file', session: 'chat', diff: { path: 'one.png' } });
  get('preview-close').click();
  const second = pane.previewImage('chat', 'two.png');
  assert.ok(pending[1]!.signal?.aborted);
  pending[2]!.resolve({ path: 'two.png', old: { state: 'missing' }, new: pngSide });
  await second;
  pending[1]!.resolve({ path: 'one.png', new: { state: 'missing' } });
  await first;
  assert.deepEqual(shown, ['unified: PNG']);
  assert.equal(get('preview-title').title, 'two.png');
  assert.equal(get('preview-body').textContent, '');
  get('preview-close').click();
});

test('image preview explains missing and oversized files and never renders disguised text', async () => {
  const { pane, pending, shown } = setup();
  for (const [side, note] of [
    [{ state: 'missing' }, /not found/],
    [{ state: 'tooLarge' }, /5 MiB/],
    [{ state: 'text', text: '<script>bad()</script>' }, /not a supported image/],
  ] as const) {
    const preview = pane.previewImage('chat', 'missing.png');
    pending.at(-1)!.resolve({ path: 'missing.png', old: pngSide, new: side });
    await preview;
    assert.match(get('preview-body').textContent!, note);
    get('preview-close').click();
  }
  assert.deepEqual(shown, []);
});

test('Markdown preview shows local images once per path and keeps other sources inert', async () => {
  const { pending, body } = await openMarkdown([
    '![A](../a%20b.png) ![B](../a%20b.png#icon)',
    '<img src="./images/b.png" alt="&lt;b&gt;" onerror="bad()" srcset="https://example.org/b.png">',
    '![x](https://example.org/a) ![x](//example.org/a) ![x](/x) ![x](../../x) ![x](%2e%2e/%2e%2e/x)',
    '<img src="data:image/png;base64,AA==">',
    '<script>alert(1)</script>',
    '`<img src="code.png">`',
    '~~~\n![code](code.png)\n~~~',
  ].join('\n\n'));
  assert.deepEqual(pending[2]!.request.diff, { path: 'a b.png' });
  pending[2]!.resolve({ new: pngSide, baseline: baselines.head });
  await settle();
  assert.deepEqual(pending[3]!.request.diff, { path: 'docs/images/b.png' });
  pending[3]!.resolve({ new: pngSide, baseline: baselines.head });
  await settle();
  assert.equal(pending.length, 4);
  assert.deepEqual([...body.querySelectorAll('img')].map(img => img.alt), ['A', 'B', '<b>']);
  for (const img of body.querySelectorAll('img')) assert.equal(img.src, 'data:image/png;base64,AA==');
  assert.ok(body.querySelector('script, [onerror], [srcset]') === null);
  assert.match(body.textContent, /Image not loaded: x \(https:/);
  body.querySelector('img')!.dispatchEvent(new window.Event('error'));
  assert.match(body.textContent, /Image not loaded: A/);
});

test('Markdown preview selects the picture for the page appearance and keeps the heading', async () => {
  const text = `<h1 onclick="bad()">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="dark.svg">
    <img src="light.svg" width="30" alt="">
  </picture>&nbsp;bbflow<!-- hidden note --></h1>`;
  const { pending, body } = await openMarkdown(text);
  assert.equal(pending[2]!.request.diff?.path, 'docs/light.svg');
  pending[2]!.resolve({ new: { state: 'text', text: svgText }, baseline: baselines.head });
  await settle();
  const heading = body.querySelector('h1')!;
  assert.equal(heading.getAttribute('align'), null);
  assert.equal(heading.textContent.trim(), 'bbflow');
  assert.equal(heading.hasAttribute('onclick'), false);
  assert.equal(heading.querySelector('img')!.getAttribute('width'), '30');
  assert.match(heading.querySelector('img')!.src, /^data:image\/svg\+xml/);
  get('preview-close').click();
  await settle();
  document.documentElement.style.colorScheme = 'dark';
  get('diff-preview').click();
  assert.equal(pending[3]!.request.diff?.path, 'docs/dark.svg');
  get('preview-close').click();
  await settle();
  assert.equal(pending[3]!.signal?.aborted, true);
  pending[3]!.resolve({ new: { state: 'text', text: svgText }, baseline: baselines.head });
  await settle();
  assert.equal(body.childElementCount, 0);
});

test('Markdown preview uses the same commit and keeps labels for unavailable images', async () => {
  const { pending, body } = await openMarkdown('![a](a.png) ![b](b.png) ![c](c.svg) ![d](d.png)', baselines.commit);
  assert.deepEqual(pending[2]!.request.diff, { baseline: 'commit', from: commit, to: commit, path: 'docs/a.png' });
  pending[2]!.resolve({ new: pngSide, baseline: baselines.head });
  await settle();
  pending[3]!.reject(new Error('missing image'));
  await settle();
  pending[4]!.resolve({ new: { state: 'text', text: svgText, symlink: true }, baseline: baselines.commit });
  await settle();
  pending[5]!.resolve({ new: pngSide, baseline: baselines.commit });
  await settle();
  assert.equal(body.querySelectorAll('.md-image').length, 3);
  assert.equal(body.querySelector('img')!.alt, 'd');
});

test('Base filters branches, validates a commit and refreshes the session default after a save', async () => {
  const { pending } = setup();
  pending[0]!.resolve(changes(baselines.head, { commits: [], files: [] }));
  await settle();
  const menu = get('diff-scope-menu');
  get('diff-scope').click();
  menu.querySelector<HTMLButtonElement>('.scope-base')!.click();
  const input = menu.querySelector('input')!;
  assert.ok(document.activeElement === input);
  assert.deepEqual(pending[1]!.request, { operation: 'workspace-bases', session: 'session' });
  pending[1]!.resolve({ selected: '', worktreeCommit: commit, truncated: false, branches: [
    { ref: 'refs/heads/main', commit }, { ref: 'refs/remotes/origin/main', commit },
  ] });
  await settle();
  assert.match(menu.textContent, /Default.*Worktree base/);
  const type = async (value: string) => {
    input.value = value;
    input.dispatchEvent(new window.Event('input', { bubbles: true }));
    await settle();
  };
  await type('deadbeef');
  input.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  assert.deepEqual(pending[2]!.request, { operation: 'workspace-base-set', session: 'session', base: 'deadbeef' });
  pending[2]!.reject(new Error('No matching commit'));
  await settle();
  assert.match(menu.textContent, /No matching commit/);
  await type('origin');
  assert.equal(menu.querySelectorAll('.base-option').length, 1);
  menu.querySelector<HTMLButtonElement>('.base-option')!.click();
  assert.deepEqual(pending[3]!.request, { operation: 'workspace-base-set', session: 'session', base: 'refs/remotes/origin/main' });
  pending[3]!.resolve({ base: 'refs/remotes/origin/main' });
  await settle();
  assert.equal(menu.hidden, true);
  assert.deepEqual(pending[4]!.request, { operation: 'workspace-changes', session: 'session', diff: {} });
  pending[4]!.resolve(changes({ kind: 'base', commit, label: '' }, { base: { commit, branch: 'origin/main' } }));
  await settle();
  assert.equal(get('diff-scope-label').textContent, 'All changes');
  get('diff-scope').click();
  assert.equal(menu.querySelector('.scope-base .scope-label')!.textContent, 'origin/main');
  assert.equal(menu.querySelector('.scope-base .scope-id')!.textContent, '0123456');
  assert.doesNotMatch(menu.textContent, /since/i);
  assert.equal(rows().some(row => row.classList.contains('in')), false);
  menu.querySelector<HTMLButtonElement>('.scope-base')!.click();
  key('Escape');
  assert.ok(menu.querySelector('.scope-base'));
  assert.ok(pending.at(-1)!.signal?.aborted);
});

test('a changed base commit between list and file reads reloads the list', async () => {
  const { pending, shown } = setup();
  const base: Baseline = { kind: 'base', label: 'Since commit', commit };
  pending[0]!.resolve(changes(base, { base: { commit, fixed: true } }));
  await settle();
  pending[1]!.resolve(file({ ...base, commit: 'other' }));
  await settle();
  assert.equal(shown.length, 0);
  assert.equal(pending[2]!.request.operation, 'workspace-changes');
});

test('typing after a branch read failure keeps the error and allows a commit ID', async () => {
  const { pending } = setup();
  pending[0]!.resolve(changes(baselines.head, { files: [] }));
  await settle();
  const menu = get('diff-scope-menu');
  get('diff-scope').click();
  menu.querySelector<HTMLButtonElement>('.scope-base')!.click();
  pending[1]!.reject(new Error('Cannot list branches'));
  await settle();
  const input = menu.querySelector('input')!;
  input.value = 'abcd';
  input.dispatchEvent(new window.Event('input', { bubbles: true }));
  await settle();
  assert.doesNotMatch(menu.textContent, /Reading branches/);
  assert.match(menu.textContent, /Cannot list branches/);
  menu.querySelector<HTMLButtonElement>('.base-option')!.click();
  assert.deepEqual(pending[2]!.request, { operation: 'workspace-base-set', session: 'session', base: 'abcd' });
});
