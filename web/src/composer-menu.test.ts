import { transport, ConnectionError } from './protocol.js';
import { mountPage, node } from './test/page.js';
import type { Prompt, PromptGroup } from './protocol.js';
import { test, type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { ComposerMenu, summary } from './composer-menu.js';
import { VERSION } from './protocol.js';

const server = { pid: 1, executable: '', protocol: VERSION, instance: 'fixture', dataDir: '/fixture', port: 1234 };
const settle = async () => { for (let turn = 0; turn < 4; turn++) await new Promise(resolve => setTimeout(resolve, 2)); };


type Reply = Prompt[] | { prompts: Prompt[]; promptGroups: PromptGroup[] };

function buttons(parent: Element) {
  return [...parent.querySelectorAll<HTMLButtonElement>(':scope > button')];
}

async function fixture(t: TestContext, replies: Reply[], room = false) {
  mountPage();
  const nodes = {
    'composer-menu': node('composer-menu'), 'composer-attach': node<HTMLButtonElement>('composer-attach'),
    'composer-menu-actions': node('composer-menu-actions'), 'composer-prompts': node('composer-prompts'),
    'composer-prompts-label': node('composer-prompts-label'), 'composer-prompts-note': node('composer-prompts-note'),
    'composer-prompts-manage': node('composer-prompts-manage'), 'composer-flyout': node('composer-flyout'),
  };
  nodes['composer-attach'].disabled = false;
  Object.defineProperty(document.documentElement, 'clientWidth', { value: room ? 1200 : 500 });
  nodes['composer-menu'].getBoundingClientRect = () => new window.DOMRect(0, 100, 400, 300);
  t.mock.method(transport, 'unary', async () => {
    const entry = replies.shift();
    if (!entry) throw new ConnectionError('database is locked', false, true);
    return Array.isArray(entry) ? { prompts: entry, promptGroups: [] } : entry;
  });
  const host = { blocked: undefined as string | undefined, inserted: [] as string[], problems: [] as string[], managed: 0 };
  const menu = new ComposerMenu({
    server: () => server,
    blocked: () => host.blocked,
    insert: text => { host.inserted.push(text); return host.blocked; },
    problem: text => host.problems.push(text),
    manage: () => { host.managed++; },
  });
  // open clicks ＋ when the menu is closed, and close clicks it when the menu is open.
  const toggle = () => node('composer-menu-open').click();
  const items = (parent: 'composer-prompts' | 'composer-flyout' = 'composer-prompts') =>
    buttons(nodes[parent]).map(item => item.children.length ? [...item.children].map(part => part.textContent) : item.textContent);
  const key = (key: string) => !nodes['composer-menu'].dispatchEvent(new window.KeyboardEvent('keydown', { key, cancelable: true }));
  const point = (item: HTMLElement) => item.dispatchEvent(new window.PointerEvent('pointerover', { pointerType: 'mouse', bubbles: true }));
  const leave = () => nodes['composer-menu'].dispatchEvent(new window.PointerEvent('pointerleave'));
  return { nodes, menu, host, toggle, items, key, point, leave };
}

const review = { id: 'p1', name: 'Review PR', text: 'Use the review-loop skill as the reviewer for PR #', group: '' };
const summarize = { id: 'p2', name: 'Summarize the branch', text: 'Summarize the changes on this branch against main.\n\nList the risks.', group: '' };

test('the menu shows the saved prompts of the latest read, and an item inserts the whole text', async t => {
  const { nodes, host, toggle, items } = await fixture(t, [[review], [review, summarize]]);
  toggle();
  assert.equal(nodes['composer-prompts-note'].textContent, 'Loading the saved prompts…');
  await settle();
  assert.deepEqual(items(), [['Review PR', review.text]]);
  assert.ok(nodes['composer-prompts-note'].hidden);
  toggle();
  // Another view added a prompt. The next open shows the last read at once, then the new one.
  toggle();
  assert.deepEqual(items(), [['Review PR', review.text]]);
  await settle();
  assert.deepEqual(items(), [['Review PR', review.text], ['Summarize the branch', 'Summarize the changes on this branch against main.\nList the risks.']]);
  buttons(nodes['composer-prompts'])[1]!.click();
  assert.deepEqual(host.inserted, [summarize.text]);
  nodes['composer-prompts-manage'].click();
  assert.equal(host.managed, 1);
});

test('the items wait while text cannot go into the editor, and the note tells why', async t => {
  const { nodes, host, menu, toggle, items } = await fixture(t, [[review], []]);
  host.blocked = 'A send may have reached the terminal. Check the terminal and unlock the draft first.';
  toggle();
  await settle();
  assert.deepEqual(items(), [['Review PR', review.text]]);
  assert.ok(buttons(nodes['composer-prompts'])[0]!.disabled);
  assert.equal(nodes['composer-prompts-note'].textContent, host.blocked);
  // An insert that the editor refuses at the click shows the problem in the editor.
  host.blocked = undefined;
  menu.update();
  host.blocked = 'A send may have reached the terminal. Check the terminal and unlock the draft first.';
  buttons(nodes['composer-prompts'])[0]!.click();
  assert.deepEqual(host.problems, [host.blocked]);
  host.blocked = undefined;
  toggle();
  await settle();
  assert.deepEqual(items(), []);
  assert.equal(nodes['composer-prompts-note'].textContent, 'No saved prompts yet.');
});

test('a failed first read tells that the prompts are not available, and a later failure keeps the list', async t => {
  const { nodes, toggle, items } = await fixture(t, []);
  toggle();
  await settle();
  assert.match(nodes['composer-prompts-note'].textContent, /Cannot read the saved prompts/);
  toggle();
  const second = await fixture(t, [[review]]);
  second.toggle();
  await settle();
  second.toggle();
  second.toggle();
  await settle();
  assert.deepEqual(second.items(), [['Review PR', review.text]]);
  assert.ok(second.nodes['composer-prompts-note'].hidden);
  assert.deepEqual(items(), []);
});

test('an open menu follows the lock of the draft, also with an empty list', async t => {
  const { nodes, menu, host, toggle } = await fixture(t, [[review, summarize], []]);
  toggle();
  await settle();
  const prompts = buttons(nodes['composer-prompts']);
  prompts[1]!.focus();
  // Another view sends the draft. The editor reports its controls, and the items go off.
  host.blocked = 'A send may have reached the terminal. Check the terminal and unlock the draft first.';
  menu.update();
  assert.ok(prompts.every(item => item.disabled));
  assert.equal(nodes['composer-prompts-note'].textContent, host.blocked);
  assert.ok(!nodes['composer-prompts-note'].hidden);
  assert.ok(document.activeElement === nodes['composer-prompts-manage'], 'the focus stays in the menu');
  // The user unlocks the draft. The items come back on, and the note goes.
  host.blocked = undefined;
  menu.update();
  assert.ok(prompts.every(item => !item.disabled));
  assert.ok(nodes['composer-prompts-note'].hidden);
  // Without prompts, the note tells why Attach files is off, then that no prompt is saved.
  toggle();
  toggle();
  await settle();
  host.blocked = 'Wait for the current action to finish.';
  menu.update();
  assert.equal(nodes['composer-prompts-note'].textContent, 'Wait for the current action to finish.');
  host.blocked = undefined;
  menu.update();
  assert.equal(nodes['composer-prompts-note'].textContent, 'No saved prompts yet.');
});

test('the lock keeps the focus in the menu when it turns off Attach files', async t => {
  const { nodes, menu, host, toggle } = await fixture(t, [[review]]);
  toggle();
  await settle();
  // The menu opens with the focus on Attach files, its first item.
  nodes['composer-attach'].focus();
  // A send from another view locks the draft. The editor turns off Attach files first,
  // then it reports its controls.
  nodes['composer-attach'].disabled = true;
  host.blocked = 'A send may have reached the terminal. Check the terminal and unlock the draft first.';
  menu.update();
  assert.ok(document.activeElement === nodes['composer-prompts-manage'], 'Escape still reaches the menu');
  // The host turns off Handoff prompt during an action. Its controls keep the focus too.
  const handoff = document.createElement('button');
  nodes['composer-menu'].append(handoff);
  handoff.focus();
  handoff.disabled = true;
  menu.controls();
  assert.ok(document.activeElement === nodes['composer-prompts-manage']);
  // A focus outside the menu stays where it is.
  const editor = document.createElement('button');
  document.body.append(editor);
  editor.focus();
  editor.disabled = true;
  menu.update();
  assert.ok(document.activeElement === editor);
});

test('a read keeps the focus on the same prompt after another view changed the order', async t => {
  const { nodes, toggle } = await fixture(t, [[review, summarize], [summarize, review], [summarize]]);
  toggle();
  await settle();
  toggle();
  // The menu opens with the last read. The user moves to Review PR before the reply.
  toggle();
  buttons(nodes['composer-prompts'])[0]!.focus();
  assert.equal((document.activeElement as HTMLElement).dataset.promptId, 'p1');
  await settle();
  assert.deepEqual(buttons(nodes['composer-prompts']).map(item => item.dataset.promptId), ['p2', 'p1']);
  assert.equal((document.activeElement as HTMLElement).dataset.promptId, 'p1', 'Enter still inserts Review PR');
  toggle();
  // Another view removed the focused prompt. Manage prompts gets the focus.
  toggle();
  buttons(nodes['composer-prompts'])[1]!.focus();
  await settle();
  assert.ok(document.activeElement === nodes['composer-prompts-manage']);
});

test('prompt previews keep line breaks and end at the limit', () => {
  assert.equal(summary('  one\n\ntwo  ', 20), 'one\ntwo');
  assert.equal(summary('abcdefghij', 10), 'abcdefghij');
  assert.equal(summary('abcde fghijk', 10), 'abcde fgh…');
  assert.equal(summary('abcd   efghijk', 6), 'abcd…');
});

// Settings with a prompt at the top level and two groups. A group without prompts does
// not show in the menu.
const git = { id: 'g', name: 'Git and PRs' };
const tests = { id: 't', name: 'Tests' };
const empty = { id: 'e', name: 'Empty' };
const commit = { id: 'c', name: 'Commit', text: 'Commit the work with a clear message.', group: 'g' };
const race = { id: 'r', name: 'Race', text: 'Run the race detector on the tests.', group: 't' };
const pr = { id: 'd', name: 'Write the PR description', text: 'Describe why, what, and how.', group: 'g' };
const grouped = { prompts: [review, commit, race, pr], promptGroups: [git, empty, tests] };

test('the menu shows the prompts without a group, then one item for each group with prompts', async t => {
  const { nodes, toggle, items } = await fixture(t, [grouped]);
  toggle();
  await settle();
  assert.deepEqual(items(), [['Review PR', review.text], ['Git and PRs', '›'], ['Tests', '›']]);
  assert.ok(!nodes['composer-prompts-label'].hidden);
  assert.equal(buttons(nodes['composer-prompts'])[1]!.getAttribute('aria-haspopup'), 'menu');
});

test('without room for a flyout, a group replaces the items, and Back or Escape returns to the group', async t => {
  const { nodes, host, toggle, items, key } = await fixture(t, [grouped]);
  toggle();
  await settle();
  buttons(nodes['composer-prompts'])[1]!.click();
  assert.deepEqual(items(), ['‹ Git and PRs', ['Commit', commit.text], ['Write the PR description', pr.text]]);
  assert.ok(nodes['composer-menu-actions'].hidden && nodes['composer-prompts-label'].hidden);
  assert.ok(nodes['composer-flyout'].hidden);
  assert.equal((document.activeElement as HTMLElement).dataset.promptId, 'c', 'the first prompt of the group has the focus');
  (document.activeElement as HTMLElement).click();
  assert.deepEqual(host.inserted, [commit.text]);
  toggle();
  buttons(nodes['composer-prompts'])[1]!.click();
  // Back returns to the items of the menu, with the focus on the group.
  buttons(nodes['composer-prompts'])[0]!.click();
  assert.equal(items().length, 3);
  assert.ok(!nodes['composer-menu-actions'].hidden);
  assert.equal((document.activeElement as HTMLElement).dataset.groupId, 'g');
  // The Right key opens the group. Left and Escape return.
  assert.ok(key('ArrowRight'));
  assert.equal((document.activeElement as HTMLElement).dataset.promptId, 'c');
  assert.ok(key('Escape'));
  assert.equal((document.activeElement as HTMLElement).dataset.groupId, 'g');
  assert.ok(!key('Escape'), 'a second Escape reaches the action menu, which closes the menu');
});

test('with room, a group opens a flyout at the right, and Left or Escape closes it', async t => {
  const { nodes, host, toggle, items, key } = await fixture(t, [grouped], true);
  toggle();
  await settle();
  const row = buttons(nodes['composer-prompts'])[2]!;
  // A click opens the flyout and keeps the focus on the group.
  row.focus();
  row.dispatchEvent(new window.MouseEvent('click', { detail: 1, bubbles: true }));
  assert.ok(!nodes['composer-flyout'].hidden);
  assert.deepEqual(items('composer-flyout'), [['Race', race.text]]);
  assert.equal(nodes['composer-flyout'].getAttribute('aria-label'), 'Tests');
  assert.equal(row.getAttribute('aria-expanded'), 'true');
  assert.ok(document.activeElement === row);
  assert.equal(items().length, 3, 'the items of the menu stay');
  // Down closes the flyout and moves to the next item. Right opens a group with the
  // focus on its first prompt.
  buttons(nodes['composer-prompts'])[1]!.focus();
  assert.ok(key('ArrowRight'));
  assert.deepEqual(items('composer-flyout'), [['Commit', commit.text], ['Write the PR description', pr.text]]);
  assert.equal((document.activeElement as HTMLElement).dataset.promptId, 'c');
  assert.ok(key('ArrowDown'));
  assert.equal((document.activeElement as HTMLElement).dataset.promptId, 'd');
  assert.ok(key('ArrowDown'));
  assert.equal((document.activeElement as HTMLElement).dataset.promptId, 'c', 'Down stays in the flyout');
  assert.ok(key('ArrowLeft'));
  assert.ok(nodes['composer-flyout'].hidden);
  assert.equal((document.activeElement as HTMLElement).dataset.groupId, 'g');
  assert.ok(key('ArrowRight'));
  assert.ok(key('Escape'));
  assert.ok(nodes['composer-flyout'].hidden);
  assert.equal((document.activeElement as HTMLElement).dataset.groupId, 'g');
  // A prompt of the flyout goes in at the cursor.
  key('ArrowRight');
  buttons(nodes['composer-flyout'])[1]!.click();
  assert.deepEqual(host.inserted, [pr.text]);
});

test('a pointer on any item without a group closes the flyout, and a pointer that leaves cancels an open', async t => {
  const { nodes, toggle, point, leave } = await fixture(t, [grouped], true);
  toggle();
  await settle();
  const wait = (ms: number) => new Promise(resolve => setTimeout(resolve, ms));
  point(buttons(nodes['composer-prompts'])[1]!);
  await wait(120);
  assert.ok(!nodes['composer-flyout'].hidden);
  // A pointer in the flyout keeps it open.
  point(buttons(nodes['composer-flyout'])[0]!);
  await wait(260);
  assert.ok(!nodes['composer-flyout'].hidden);
  // Manage prompts is outside the list of prompts, and it closes the flyout too.
  point(nodes['composer-prompts-manage']);
  await wait(260);
  assert.ok(nodes['composer-flyout'].hidden);
  // A pointer that passes over a group and leaves the menu opens nothing.
  point(buttons(nodes['composer-prompts'])[2]!);
  leave();
  await wait(120);
  assert.ok(nodes['composer-flyout'].hidden);
  // A pending open does nothing after the menu closes.
  point(buttons(nodes['composer-prompts'])[2]!);
  toggle();
  await wait(120);
  assert.ok(nodes['composer-flyout'].hidden);
});
