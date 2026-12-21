import { test } from 'node:test';
import assert from 'node:assert/strict';
import { HomeRows, HomeView, elapsedText, homeGroups, homeText, lastMessage, listedSession, longestIncreasing, placeLine, since, unlisted, unsent } from './home.js';

import { mountPage, node } from './test/page.js';
import type { HomeReads, HomeGroups } from './home.js';
import type { SessionInfo } from './protocol.js';
import { create } from '@bufbuild/protobuf';
import { PreparationSchema, WorktreeSchema } from './gen/bbflow/v1/model_pb.js';
import { readPreparation, readWorktree } from './gen/api.js';

const preparation = readPreparation(create(PreparationSchema, { toolName: 'Codex' }));
const session = (id: string, extra: Partial<SessionInfo> = {}): SessionInfo => ({ id, projectId: 'repo', parentId: '', title: id, autoTitle: '', workspace: '/work/repo', updated: '', status: 'ended', archived: false, pinned: false, viewers: 0, ...extra });
const ids = (groups: HomeGroups) => ({ running: groups.running.map(item => item.id), idle: groups.idle.map(item => item.id) });

test('Home lists live sessions by their pushed status', () => {
  const listed = [
    session('draft', { status: 'draft' }),
    session('ended'),
    session('listed-running', { status: 'running' }),
    session('listed-idle', { status: 'idle' }),
    session('pushed-idle', { status: 'running' }),
    session('pushed-running', { status: 'idle' }),
  ];
  const groups = homeGroups(listed, [], { 'pushed-idle': 'idle', 'pushed-running': 'running' });
  assert.deepEqual(ids(groups), { running: ['listed-running', 'pushed-running'], idle: ['listed-idle', 'pushed-idle'] });
});

test('Home keeps a waiting session in the running group with its own status', () => {
  const groups = homeGroups([session('a', { status: 'idle' })], [], { a: 'waiting' });
  assert.deepEqual(ids(groups), { running: ['a'], idle: [] });
  assert.equal(groups.running[0]?.status, 'waiting');
});

test('a session outside the list shows only while the status watch names it', () => {
  const listed = [session('a', { status: 'idle' })];
  const extra = [session('old', { status: 'idle' }), session('gone', { status: 'running' }), session('a', { status: 'running' })];
  assert.deepEqual(unlisted(listed, { a: 'idle', old: 'running' }), ['old']);
  assert.deepEqual(ids(homeGroups(listed, extra, { a: 'idle', old: 'running' })), { running: ['old'], idle: ['a'] });
});

test('active chats and recent output sort by title, and No recent output shows the latest recency first', () => {
  const listed = [
    session('r2', { status: 'running', title: 'beta', updated: '2026-11-26T10:00:00Z' }),
    session('r1', { status: 'running', title: 'Alpha', updated: '2026-11-26T09:00:00Z' }),
    session('r3', { status: 'running', title: '', autoTitle: 'alpha' }),
    session('i-old', { status: 'idle', updated: '2026-11-26T08:00:00Z' }),
    session('i-none', { status: 'idle' }),
    session('i-new', { status: 'idle', updated: '2026-11-26T09:30:00Z' }),
  ];
  assert.deepEqual(ids(homeGroups(listed, [], {})), { running: ['r1', 'r3', 'r2'], idle: ['i-new', 'i-old', 'i-none'] });
  // The server omits trailing zeros of a fraction, so the order follows the times, not
  // the texts.
  const fractions = [
    session('whole', { status: 'idle', updated: '2026-11-26T10:00:00Z' }),
    session('tenths', { status: 'idle', updated: '2026-11-26T10:00:00.12Z' }),
    session('latest', { status: 'idle', updated: '2026-11-26T10:00:00.123456789Z' }),
    session('none', { status: 'idle' }),
  ];
  assert.deepEqual(ids(homeGroups(fractions, [], {})).idle, ['latest', 'tenths', 'whole', 'none']);
});

test('a saved draft is an unsent message unless it is empty or pending', () => {
  assert.equal(unsent({ text: 'Run the tests.', attachments: [], pending: false }), true);
  assert.equal(unsent({ text: '', attachments: [4], pending: false }), true);
  assert.equal(unsent({ text: ' \n', attachments: [], pending: false }), false);
  assert.equal(unsent({ text: 'Run the tests.', attachments: [], pending: true }), false);
});

test('the latest sent message is the first of the page', () => {
  const message = (text: string, files: number[] = []) => ({ revision: 1, created: '2026-11-26T10:00:00Z', text, attachments: files.map(id => ({ id, name: '', path: '', size: 0, mediaType: '' })), confirmed: true });
  assert.equal(lastMessage({ messages: [], more: false }), undefined);
  assert.deepEqual(lastMessage({ messages: [message('  Newest\nline 2 '), message('Older')], more: false }), { text: 'Newest\nline 2', created: '2026-11-26T10:00:00Z' });
  assert.equal(lastMessage({ messages: [message('', [1])], more: false })?.text, '1 attachment');
  assert.equal(lastMessage({ messages: [message('', [1, 2])], more: false })?.text, '2 attachments');
  assert.equal(lastMessage({ messages: [message('')], more: false }), undefined);
});

test('a time span shows in one unit', () => {
  const minute = 60000;
  assert.equal(elapsedText(-5000), '<1 min');
  assert.equal(elapsedText(59999), '<1 min');
  assert.equal(elapsedText(minute), '1 min');
  assert.equal(elapsedText(59 * minute), '59 min');
  assert.equal(elapsedText(60 * minute), '1 h');
  assert.equal(elapsedText(23 * 60 * minute + 59 * minute), '23 h');
  assert.equal(elapsedText(49 * 60 * minute), '2 d');
  const now = Date.parse('2026-11-26T10:12:30Z');
  assert.equal(since('2026-11-26T10:00:00Z', now), '12 min');
  assert.equal(since('', now), '');
  assert.equal(since('not a time', now), '');
});

test('the place line names the project, the tool, the worktree, and the parent', () => {
  const projects = [{ id: 'repo', name: 'Orbit API', created: '', workspace: '/work/repo' }];
  const parent = session('parent', { title: 'Refactor orbit' });
  assert.equal(placeLine(session('a', { preparation }), projects, undefined), 'Orbit API · Codex');
  assert.equal(placeLine(session('a', { preparation }), projects, undefined, 'Claude Code'), 'Orbit API · Claude Code', 'the tool of the latest terminal comes first');
  assert.equal(placeLine(session('a', { preparation, worktree: readWorktree(create(WorktreeSchema, { path: '/w' })), parentId: 'parent' }), projects, parent, 'Codex'), 'Orbit API · Codex · worktree · ↳ Refactor orbit');
  assert.equal(placeLine(session('a', { projectId: '' }), projects, undefined), '/work/repo', 'a session without a saved project shows its workspace');
  assert.equal(placeLine(session('a'), projects, session('parent', { title: '' })), 'Orbit API · ↳ Untitled session');
});

test('Home has a text only without a project and without a live session', () => {
  assert.equal(homeText(0, 0), 'No projects yet.');
  assert.equal(homeText(0, 1), '', 'a session of a removed project stays live');
  assert.equal(homeText(2, 0), '');
});

test('the saved data of a session becomes a list row without an update time', () => {
  const row = listedSession({ archived: false, pinned: true, id: 's', projectId: 'repo', title: 'Title', workspace: '/w', status: 'idle', run: { id: 'r', status: 'running' } });
  assert.deepEqual(row, { archived: false, pinned: true, parentId: '', projectId: 'repo', id: 's', title: 'Title', autoTitle: '', workspace: '/w', updated: '', status: 'idle', viewers: 0, runStatus: 'running' });
});

// The reads of HomeRows, with a log of the requests. answer gives the replies of the
// oldest read of a row that has no reply yet, or fails that read.
function fixture() {
  const log: string[] = [];
  type Kind = keyof HomeReads;
  type Reply<K extends Kind> = Awaited<ReturnType<HomeReads[K]>>;
  type Pending<K extends Kind> = { kind: K; id: string; resolve(result: Reply<K>): void; reject(error: Error): void };
  const waiting: Pending<Kind>[] = [];
  let changes = 0, available = true;
  const setAvailable = (value: boolean) => { available = value; };
  const ask = <K extends Kind>(kind: K, id: string) => new Promise<Reply<K>>((resolve, reject) => {
    log.push(`${kind}:${id}`);
    waiting.push({ kind, id, resolve, reject } as Pending<K>);
  });
  const reads: HomeReads = { session: id => ask('session', id), sent: id => ask('sent', id), draft: id => ask('draft', id), terminals: id => ask('terminals', id) };
  const rows = new HomeRows(() => available ? reads : null, () => { changes += 1; });
  const take = <K extends Kind>(kind: K, id: string) => {
    const index = waiting.findIndex(item => item.kind === kind && item.id === id);
    assert.ok(index >= 0, `Missing ${kind} read for ${id}`);
    return waiting.splice(index, 1)[0] as Pending<K>;
  };
  const settled = () => new Promise<void>(resolve => setImmediate(resolve));
  const answer = async (id: string, { tools = ['Codex', 'Claude Code'], text = 'Run the tests.', draft = '', fail = false } = {}) => {
    const sent = take('sent', id), saved = take('draft', id);
    const terminals = waiting.some(item => item.kind === 'terminals' && item.id === id) ? take('terminals', id) : undefined;
    if (fail) sent.reject(new Error('The read failed.'));
    else sent.resolve({ messages: text ? [{ revision: 1, created: '2026-11-26T10:00:00Z', text, attachments: [], confirmed: true }] : [], more: false });
    saved.resolve({ draft: { revision: 2, text: draft, attachments: [], pending: false }, attachments: [] });
    terminals?.resolve(tools.map((tool, index) => ({ number: index + 1, run: `r${index}`, tool, inputs: {}, status: 'running', started: '', ended: '' })));
    await settled();
  };
  return { rows, reads, log, waiting, answer, take, settled, changes: () => changes, setAvailable };
}
const launched = (id: string, status: string) => session(id, { status, preparation });

test('the first read of a row gives the tool of the latest terminal, the latest message, and the draft', async () => {
  const { rows, log, answer, changes } = fixture();
  rows.update([launched('a', 'idle')], { a: 'idle' });
  rows.load();
  assert.deepEqual(log, ['sent:a', 'draft:a', 'terminals:a']);
  assert.equal(rows.detail('a'), undefined, 'the row shows the tool of the launch until the reply');
  await answer('a', { draft: 'Also check the logs.' });
  assert.deepEqual(rows.detail('a'), { tool: 'Claude Code', unsent: true, last: { text: 'Run the tests.', created: '2026-11-26T10:00:00Z' } });
  assert.equal(changes(), 1);
  rows.load();
  assert.equal(log.length, 3, 'a row reads again only after a status change');
});

test('a status change reads the message and the draft again, and the terminals only until a reply gives them', async () => {
  const { rows, log, answer } = fixture();
  rows.update([launched('a', 'idle')], { a: 'idle' });
  rows.load();
  await answer('a');
  rows.update([launched('a', 'idle')], { a: 'running' });
  rows.load();
  assert.deepEqual(log.slice(3), ['sent:a', 'draft:a']);
  await answer('a', { text: 'Fix the test.' });
  assert.deepEqual(rows.detail('a'), { tool: 'Claude Code', unsent: false, last: { text: 'Fix the test.', created: '2026-11-26T10:00:00Z' } });
});

test('a row reads its terminals again when a newer read replaces the first reply', async () => {
  const { rows, log, answer } = fixture();
  rows.update([launched('a', 'idle')], { a: 'idle' });
  rows.load();
  rows.update([launched('a', 'idle')], { a: 'running' });
  rows.load();
  assert.deepEqual(log, ['sent:a', 'draft:a', 'terminals:a', 'sent:a', 'draft:a', 'terminals:a']);
  await answer('a', { text: 'The reply of the first read.' });
  assert.equal(rows.detail('a'), undefined, 'the reply of the replaced read does not show');
  await answer('a');
  assert.equal(rows.detail('a')?.tool, 'Claude Code');
  rows.update([launched('a', 'idle')], { a: 'idle' });
  rows.load();
  assert.deepEqual(log.slice(6), ['sent:a', 'draft:a'], 'the tool is known now');
});

test('a row reads its terminals again after a failed first read', async () => {
  const { rows, log, answer } = fixture();
  rows.update([launched('a', 'idle')], { a: 'idle' });
  rows.load();
  await answer('a', { fail: true });
  assert.equal(rows.detail('a'), undefined);
  rows.load();
  assert.equal(log.length, 3, 'a failed read waits for the next status change');
  rows.update([launched('a', 'idle')], { a: 'running' });
  rows.load();
  assert.deepEqual(log.slice(3), ['sent:a', 'draft:a', 'terminals:a']);
  await answer('a');
  assert.equal(rows.detail('a')?.tool, 'Claude Code');
});

test('a row keeps its data when a later read fails', async () => {
  const { rows, answer } = fixture();
  rows.update([launched('a', 'idle')], { a: 'idle' });
  rows.load();
  await answer('a');
  rows.update([launched('a', 'idle')], { a: 'running' });
  rows.load();
  await answer('a', { fail: true });
  assert.equal(rows.detail('a')?.last?.text, 'Run the tests.');
});

test('Home reads each row again when it opens, and the rows keep their data until the replies', async () => {
  const { rows, log, answer } = fixture();
  rows.update([launched('a', 'idle')], { a: 'idle' });
  rows.load();
  await answer('a');
  rows.reopen();
  rows.load();
  assert.deepEqual(log.slice(3), ['sent:a', 'draft:a', 'terminals:a']);
  assert.equal(rows.detail('a')?.tool, 'Claude Code');
  await answer('a', { tools: ['Codex', 'Claude Code', 'Codex'] });
  assert.equal(rows.detail('a')?.tool, 'Codex');
});

test('a session that ends leaves Home, and a new terminal reads its data again', async () => {
  const { rows, log, answer } = fixture();
  rows.update([launched('a', 'idle')], { a: 'idle' });
  rows.load();
  await answer('a');
  rows.update([launched('a', 'ended')], {});
  rows.load();
  assert.equal(rows.detail('a'), undefined);
  assert.deepEqual(rows.groups(), { running: [], idle: [] });
  rows.update([launched('a', 'ended')], { a: 'running' });
  rows.load();
  assert.deepEqual(log.slice(3), ['sent:a', 'draft:a', 'terminals:a']);
});

test('Home reads a live session outside the list, and then the data of its row', async () => {
  const { rows, log, answer, take, settled } = fixture();
  rows.update([], { x: 'idle' });
  rows.load();
  rows.load();
  assert.deepEqual(log, ['session:x'], 'one read asks for the session');
  take('session', 'x').reject(new Error('The read failed.'));
  await settled();
  rows.load();
  assert.deepEqual(log, ['session:x', 'session:x'], 'the next load asks again after a failed read');
  take('session', 'x').resolve({ archived: false, pinned: false, id: 'x', projectId: 'repo', parentId: 'p', title: 'Older session', workspace: '/w', status: 'idle' });
  await settled();
  assert.deepEqual(rows.groups().idle.map(item => item.id), ['x']);
  assert.equal(rows.session('x')?.parentId, 'p');
  assert.deepEqual(log.slice(2), ['sent:x', 'draft:x', 'terminals:x', 'session:p'], 'the row data, then the top-level session');
  await answer('x');
  assert.equal(rows.detail('x')?.tool, 'Claude Code');
  rows.update([], {});
  rows.load();
  assert.deepEqual(rows.groups(), { running: [], idle: [] });
  assert.equal(rows.session('x'), undefined);
});

test('a live session that leaves the list keeps its row, without the update time', async () => {
  const { rows, log, take, settled } = fixture();
  const older = session('b', { status: 'idle', title: 'Older', updated: '2026-11-26T09:00:00Z', viewers: 1 });
  rows.update([launched('a', 'idle'), older, session('c', { status: 'idle' })], { a: 'idle', b: 'idle' });
  rows.load();
  rows.update([launched('a', 'idle')], { a: 'idle', b: 'idle' });
  assert.deepEqual(rows.groups().idle.map(item => [item.id, item.title, item.updated, item.viewers]), [['a', 'a', '', 0], ['b', 'Older', '', 0]], 'the row shows before a read replies, and a session without a live terminal does not');
  rows.load();
  assert.deepEqual(log.slice(9), ['session:b'], 'the row keeps its data, and Home reads the session');
  take('session', 'b').resolve({ archived: false, pinned: false, id: 'b', projectId: 'repo', title: 'Renamed', workspace: '/w', status: 'idle' });
  await settled();
  assert.deepEqual(rows.groups().idle.map(item => item.title), ['a', 'Renamed']);
  rows.update([], { b: 'idle' });
  assert.deepEqual(rows.groups().idle.map(item => item.id), ['b'], 'a session that ended does not stay');
});

test('Home reads nothing while the server is not known', () => {
  const { rows, log, setAvailable } = fixture();
  setAvailable(false);
  rows.update([launched('a', 'idle')], { a: 'idle', x: 'running' });
  rows.load();
  assert.deepEqual(log, []);
  assert.deepEqual(rows.groups().idle.map(item => item.id), ['a']);
});

test('a reply that arrives while the reads are not available starts no read', async () => {
  const { rows, log, take, settled, setAvailable } = fixture();
  rows.update([], { x: 'idle' });
  rows.load();
  setAvailable(false);
  take('session', 'x').resolve({ archived: false, pinned: false, id: 'x', projectId: 'repo', title: 'Older session', workspace: '/w', status: 'idle' });
  await settled();
  assert.deepEqual(log, ['session:x'], 'the row of the session reads nothing');
  setAvailable(true);
  rows.reopen();
  rows.load();
  assert.deepEqual(log.slice(1), ['session:x', 'sent:x', 'draft:x', 'terminals:x']);
});

test('Home reads the top-level session of a row when no list holds it', async () => {
  const { rows, log, answer, take, settled, changes } = fixture();
  const parent = { archived: false, pinned: false, id: 'p', projectId: 'repo', title: 'Refactor orbit', workspace: '/w', status: 'ended' };
  rows.update([session('c', { status: 'idle', parentId: 'p' })], { c: 'idle' });
  rows.load();
  rows.load();
  assert.deepEqual(log, ['sent:c', 'draft:c', 'terminals:c', 'session:p'], 'one read asks for the top-level session');
  assert.equal(rows.session('p'), undefined);
  take('session', 'p').resolve(parent);
  await settled();
  assert.equal(rows.session('p')?.title, 'Refactor orbit');
  assert.equal(changes(), 1);
  assert.deepEqual(rows.groups().idle.map(item => item.id), ['c'], 'the ended session is not a row');
  await answer('c');
  rows.update([session('p'), session('c', { status: 'idle', parentId: 'p' })], { c: 'idle' });
  rows.load();
  assert.equal(log.length, 4, 'a listed top-level session needs no read');
  rows.update([session('c', { status: 'idle', parentId: 'live' })], { c: 'idle', live: 'running' });
  rows.load();
  assert.deepEqual(log.slice(4), ['session:live'], 'a live top-level session comes with the sessions outside the list');
  rows.update([], {});
  rows.load();
  assert.equal(rows.session('p'), undefined, 'Home forgets the top-level session of a row that left');
});

test('the longest run of increasing positions tells which rows need no move', () => {
  const run = (positions: number[]) => [...longestIncreasing(positions)].sort((a, b) => a - b);
  assert.deepEqual(run([]), []);
  assert.deepEqual(run([0, 1, 2]), [0, 1, 2]);
  assert.deepEqual(run([1, 2, 3, 0]), [0, 1, 2], 'the first row moved to the end');
  assert.deepEqual(run([3, 0, 1, 2]), [1, 2, 3], 'the last row moved to the start');
  assert.deepEqual(run([-1, 0, -1, 1]), [1, 3], 'a new row is not part of the run');
  assert.deepEqual(run([-1, -1]), []);
  assert.deepEqual(run([2, 1, 0]).length, 1);
});

function page() {
  mountPage();
  const { reads, log, take, settled } = fixture();
  let available = true;
  const opened: string[] = [];
  const view = new HomeView({ reads: () => available ? reads : null, open: item => opened.push(item.id), addProject() {} });
  const $ = (id: string) => node<HTMLButtonElement>(id);
  const rows = () => [...$('home-groups').querySelectorAll<HTMLButtonElement>('.home-row')];
  return { view, $, log, take, settled, opened, rows, noServer: () => { available = false; } };
}

function visible(element: HTMLElement): string {
  if (element.hidden) return '';
  return [...element.childNodes].map(child => child instanceof HTMLElement ? visible(child) : child.textContent?.trim()).filter(Boolean).join(' | ');
}

const repo = [{ id: 'repo', name: 'Orbit API', created: '', workspace: '/work/repo' }];

test('Home shows the live sessions of a removed project and offers to add a project', () => {
  const { view, $, rows, noServer } = page();
  noServer();
  view.update([], [session('a', { status: 'idle', projectId: '' })], { a: 'idle' });
  assert.equal($('home-groups').hidden, false);
  assert.equal($('home-text').hidden, true);
  assert.equal($('home-add-project').hidden, false);
  assert.deepEqual(rows().map(row => visible(row)), ['a | /work/repo']);
  view.update([], [session('a')], {});
  assert.equal($('home-groups').hidden, true, 'without a project and a live session, the text replaces the groups');
  assert.equal($('home-text').textContent, 'No projects yet.');
  assert.equal($('home-text').hidden, false);
  assert.equal($('home-add-project').hidden, false);
  view.update(repo, [session('a')], {});
  assert.equal($('home-groups').hidden, false);
  assert.equal(visible($('home-groups')), 'Active chats and recent output | 0 | No recent output | 0', 'a group without a session shows only its heading');
  assert.equal($('home-text').hidden, true);
  assert.equal($('home-add-project').hidden, true);
});

test('Home distinguishes a chat turn from recent terminal output in the same group', () => {
  const { view, $, rows, noServer } = page();
  noServer();
  const chat = session('chat', { preparation: { ...preparation, chat: true } });
  view.update(repo, [chat, session('terminal')], { chat: 'running', terminal: 'running' });
  assert.match($('home-running').textContent!, /Active chats and recent output 2/);
  assert.match($('home-running').title, /Chat turns in progress/);
  assert.equal(rows()[0]!.querySelector('.status-icon')?.getAttribute('title'), 'Chat turn in progress');
  assert.match(rows()[1]!.querySelector('.status-icon')!.getAttribute('title')!, /10 seconds/);
});

test('Home labels the time since last use separately from the status of the session', () => {
  const { view, $, rows, noServer } = page();
  noServer();
  view.update(repo, [session('a', { status: 'idle', updated: new Date().toISOString() })], { a: 'idle' });
  assert.equal(rows()[0]!.querySelector('.home-time')?.textContent, 'Last used <1 min ago');
  assert.match($('home-idle').title, /10 seconds/);
});

test('a hidden Home starts no read when a reply arrives', async () => {
  const { view, log, take, settled } = page();
  view.update(repo, [], { x: 'idle' });
  assert.deepEqual(log, ['session:x']);
  view.show(false);
  take('session', 'x').resolve({ archived: false, pinned: false, id: 'x', projectId: 'repo', title: 'Older session', workspace: '/w', status: 'idle' });
  await settled();
  assert.deepEqual(log, ['session:x']);
  view.show(true);
  assert.deepEqual(log.slice(1), ['session:x', 'sent:x', 'draft:x', 'terminals:x']);
});

test('the buttons of Home are off while an action runs, also on new rows', () => {
  const { view, $, rows, opened, noServer } = page();
  noServer();
  view.update(repo, [session('a', { status: 'idle' })], { a: 'idle' });
  rows()[0]!.click();
  assert.deepEqual(opened, ['a']);
  view.controls(true);
  assert.deepEqual([$('home-add-project').disabled, rows()[0]!.disabled], [true, true]);
  view.update(repo, [session('a', { status: 'idle' }), session('b', { status: 'running' })], { a: 'idle', b: 'running' });
  assert.deepEqual(rows().map(row => row.disabled), [true, true]);
  view.controls(false);
  assert.deepEqual([$('home-add-project').disabled, ...rows().map(row => row.disabled)], [false, false, false]);
});

test('the session rows of Home stay on during an open of a session view, also new rows', () => {
  const { view, $, rows, noServer } = page();
  noServer();
  view.update(repo, [session('a', { status: 'idle' })], { a: 'idle' });
  view.controls(true, false);
  assert.deepEqual([$('home-add-project').disabled, rows()[0]!.disabled], [true, false]);
  view.update(repo, [session('a', { status: 'idle' }), session('b', { status: 'running' })], { a: 'idle', b: 'running' });
  assert.deepEqual(rows().map(row => row.disabled), [false, false]);
});

test('Home keeps the button of each row when the rows change', async () => {
  const { view, $, rows, opened, take, settled } = page();
  const list = (...items: [string, string][]) => items.map(([id, status]) => session(id, { status }));
  view.update(repo, list(['a', 'idle'], ['b', 'idle'], ['c', 'idle']), { a: 'idle', b: 'idle', c: 'idle' });
  const sameButtons = (actual: HTMLButtonElement[], expected: HTMLButtonElement[]) =>
    actual.length === expected.length && actual.every((button, i) => button === expected[i]);
  const [a, b, c] = rows();
  assert.ok(a && b && c);
  b.focus();
  assert.equal(visible($('home-groups')), 'Active chats and recent output | 0 | No recent output | 3 | a | Orbit API | b | Orbit API | c | Orbit API');
  view.update(repo, list(['a', 'idle'], ['b', 'idle'], ['c', 'idle']), { a: 'idle', b: 'running', c: 'idle' });
  assert.ok(document.activeElement === b);
  assert.ok(sameButtons(rows(), [b, a, c]), 'a status change moves the button to the other group');
  assert.equal(visible($('home-groups')), 'Active chats and recent output | 1 | b | Orbit API | No recent output | 2 | a | Orbit API | c | Orbit API');
  assert.deepEqual([b.children[0]!.className, a.children[0]!.className], ['status-icon running', 'status-icon idle']);
  // The status change replaced the first read of the row. Its reply shows nothing.
  for (const text of ['The reply of the first read.', 'Run the tests.']) {
    take('sent', 'b').resolve({ messages: [{ revision: 1, created: '', text, attachments: [], confirmed: true }], more: false });
    take('draft', 'b').resolve({ draft: { revision: 2, text: 'A saved draft.', attachments: [], pending: false }, attachments: [] });
    take('terminals', 'b').resolve([]);
  }
  await settled();
  assert.ok(sameButtons(rows(), [b, a, c]));
  assert.equal(visible(b), 'b | Orbit API | Run the tests. | Unsent message', 'new data of a row shows in its button');
  view.update(repo, list(['a0', 'idle'], ['b', 'idle'], ['c', 'idle']), { a0: 'idle', b: 'idle', c: 'idle' });
  assert.deepEqual(rows().map(row => row.dataset.session), ['a0', 'b', 'c']);
  assert.ok(sameButtons(rows().slice(1), [b, c]), 'a session that ends removes only its button, and a new session adds one');
  assert.ok(a.parentNode === null);
  b.click();
  assert.deepEqual(opened, ['b']);
  // One row moves to the end, and one moves to the start. The other rows stay.
  const item = (id: string, updated: string) => session(id, { status: 'idle', updated });
  const statuses = { a0: 'idle', b: 'idle', c: 'idle' };
  view.update(repo, [item('a0', '2026-11-26T10:03:00Z'), item('b', '2026-11-26T10:02:00Z'), item('c', '2026-11-26T10:01:00Z')], statuses);
  for (const [times, order] of [[['', '2026-11-26T10:02:00Z', '2026-11-26T10:01:00Z'], ['b', 'c', 'a0']], [['', '2026-11-26T10:02:00Z', '2026-11-26T10:04:00Z'], ['c', 'b', 'a0']]] as const) {
    const observer = new window.MutationObserver(() => {});
    observer.observe(node('home-groups'), { childList: true, subtree: true });
    view.update(repo, [item('a0', times[0]), item('b', times[1]), item('c', times[2])], statuses);
    assert.deepEqual(rows().map(row => row.dataset.session), order);
    const added = observer.takeRecords().flatMap(record => [...record.addedNodes]);
    observer.disconnect();
    assert.equal(added.filter(child => child instanceof HTMLButtonElement).length, 1, 'only one button moves');
  }
});

test('a scrolled Home reserves the list height until the moved row reaches its group', () => {
  const { view, $, noServer } = page();
  noServer();
  const list = [session('a', { status: 'idle' }), session('b', { status: 'idle' })];
  view.update(repo, list, { a: 'idle', b: 'idle' });
  $('home').scrollTop = 50;
  const groups = $('home-groups');
  // The fixture has no layout. Record which group holds the row at each height read.
  const reserved = new Set<string>();
  Object.defineProperty(groups, 'offsetHeight', { get() {
    if (groups.style.minHeight === '200px') {
      reserved.add($('home-running').nextElementSibling?.querySelector('[data-session="a"]') ? 'running' : 'idle');
    }
    return 200;
  } });
  view.update(repo, list, { a: 'running', b: 'idle' });
  assert.deepEqual([...reserved], ['idle', 'running']);
  assert.equal(groups.style.minHeight, '');
});

test('Home shows why the page cannot read the session list, also before the first list', () => {
  const { view, $ } = page();
  view.problem('Cannot connect to the bbflow server.');
  assert.equal($('home-problem').textContent, 'Cannot connect to the bbflow server.');
  assert.equal($('home-problem').hidden, false);
  assert.equal($('home-groups').children.length, 0, 'Home shows no groups before the first list');
  view.update(repo, [session('a', { status: 'idle' })], { a: 'idle' });
  assert.equal($('home').classList.contains('stale'), true, 'the rows can be out of date');
  view.problem('');
  assert.equal($('home-problem').hidden, true);
  assert.equal($('home').classList.contains('stale'), false);
});
