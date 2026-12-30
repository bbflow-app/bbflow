import { test, type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { callTime, ChatPages, ChatView, queueRun, workingTime, workText } from './chat.js';
import { operationPrompt, searchPrompt } from './context-prompts.js';
import { showToolChoices } from './continue.js';
import type { RequestFor } from './gen/api.js';
import { ConnectionError, retryLimit, transport, type ChatStep, type ChatTurn, type ChatTurns, type SentMessage, type ServerInfo } from './protocol.js';
import { mountPage, node } from './test/page.js';

const at = (seconds: number) => new Date(Date.UTC(2026, 11, 10, 10) + seconds * 1000).toISOString();
test('the timer shows only elapsed time and falls back to Working without a start time', () => {
  for (const [elapsed, label] of [[-1, '0s'], [32.9, '32s'], [60, '1m 0s'], [84, '1m 24s'], [4325, '1h 12m']] as const) {
    assert.equal(workingTime(at(0), Date.parse(at(0)) + elapsed * 1000), label);
  }
  assert.equal(workingTime('', Date.parse(at(0))), 'Working');
});

const call = (start: number, end?: number): ChatStep => ({
  kind: 'tool', name: 'Bash', input: 'make race', done: end !== undefined, started: at(start),
  ...(end !== undefined && { ended: at(end) }),
});
const chatTurn = (fields: Partial<ChatTurn> = {}): ChatTurn => ({
  number: 1, run: 'run-1', status: 'exited', started: at(0), ended: at(9), tool: 'Codex', toolId: 'codex',
  toolType: 'codex', steps: [], denials: [], reply: 'Done.', result: true, durationMs: 9000, ...fields,
});
test('the editor shows the running tool read-only and enables choices for the next turn', () => {
  mountPage();
  const button = node<HTMLButtonElement>('chat-choices');
  const choices = { model: 'example', effort: 'high', permission: 'ask' };
  const running = chatTurn({ status: 'running', ended: '', choices });
  showToolChoices(button, undefined, {}, running, true);
  assert.equal(button.hidden, false);
  assert.equal(button.disabled, true);
  assert.equal(node('chat-tool').textContent, 'Codex');
  assert.equal(node('chat-profile').textContent, 'example · High · ask');
  assert.equal(node('chat-permission').textContent, 'ask');
  showToolChoices(button, undefined, {}, { model: '', effort: '', permission: '' }, true);
  assert.equal(button.disabled, false);
  assert.equal(node('chat-tool').textContent, 'No tool');
  assert.equal(node('chat-profile').textContent, '');
  assert.equal(node('chat-permission').textContent, '');
});

const turn = (number: number) => chatTurn({ number, run: `run-${number}` });
const page = (numbers: number[], more: boolean): ChatTurns => ({ turns: numbers.map(turn), more, through: numbers.at(-1) ?? 0 });
const numbers = (pages: ChatPages) => pages.turns.map(item => item.number);

test('a refresh keeps the earlier turns that the view read, without a gap', () => {
  const pages = new ChatPages();
  pages.latest(page([3, 4], true));
  pages.earlier(page([1, 2], false), 3);
  assert.deepEqual([numbers(pages), pages.more], [[1, 2, 3, 4], false]);
  // A new turn moves the latest page.
  pages.latest(page([4, 5], true));
  assert.deepEqual([numbers(pages), pages.more], [[1, 2, 3, 4, 5], false]);
  // After many new turns, the list starts again with the latest page.
  pages.latest(page([9, 10], true));
  assert.deepEqual([numbers(pages), pages.more], [[9, 10], true]);
});

test('an earlier page that does not reach the first turn is out of date', () => {
  const pages = new ChatPages();
  pages.latest(page([3, 4], true));
  pages.earlier(page([1, 2], false), 3);
  // A second read of the same page.
  pages.earlier(page([1, 2], false), 3);
  assert.deepEqual(numbers(pages), [1, 2, 3, 4]);
  // A page that ends before another turn.
  pages.latest(page([7, 8], true));
  pages.earlier(page([1, 2], false), 3);
  assert.deepEqual([numbers(pages), pages.more], [[7, 8], true]);
});

test('a tool call shows its time, and a long call stands out', () => {
  assert.deepEqual(callTime(call(0, 0.42), 0), { text: '0.4 s', long: false });
  assert.deepEqual(callTime(call(0, 0.04), 0), { text: '<0.1 s', long: false });
  assert.deepEqual(callTime(call(0, 7.4), 0), { text: '7.4 s', long: true });
  assert.deepEqual(callTime(call(0, 14.6), 0), { text: '15 s', long: true });
  assert.deepEqual(callTime(call(0, 125), 0), { text: '2 min 5 s', long: true });
  // The seconds round before the split into minutes.
  assert.deepEqual(callTime(call(0, 119.8), 0), { text: '2 min 0 s', long: true });
  // A running call counts whole seconds to now.
  assert.deepEqual(callTime(call(10), Date.parse(at(16.8))), { text: '6 s', long: true });
  // A call without times, such as a call that was done in its first line, has no time.
  assert.equal(callTime({ kind: 'tool', name: 'file_change', done: true }, 0), null);
  // A duration that the CLI reported wins over the time between the lines, which can
  // include a wait for an earlier call.
  assert.deepEqual(callTime({ ...call(0, 6.1), durationMs: 3022 }, 0), { text: '3.0 s', long: false });
});

test('a group counts calls, lists each tool once and measures overlapping calls once', () => {
  assert.equal(workText([call(1, 7), call(2, 3), { ...call(3, 4), name: 'Read' }]), '3 tool calls · Bash, Read · 6.0 s');
  assert.equal(workText([call(1)]), '1 tool call · Bash');
  assert.equal(workText([call(1, 2), { kind: 'tool', name: 'Edit', done: true }]), '2 tool calls · Bash, Edit');
  assert.equal(workText([]), 'Thinking');
});

const prompt = 'Read the handoff.';
const message: SentMessage = {
  revision: 1, created: at(0), text: `${prompt}\n\nRun the tests`, confirmed: false,
  attachments: [{ id: 1, name: 'log.txt', mediaType: 'text/plain', path: '/log.txt', size: 1 }],
};

test('only a receipt and a newer draft enable the queue', () => {
  const sent = chatTurn({ message: { ...message, confirmed: true } });
  assert.equal(queueRun(undefined, 2), '');
  assert.equal(queueRun(chatTurn(), 2), '');
  assert.equal(queueRun(chatTurn({ message }), 2), '');
  assert.equal(queueRun(sent, 1), '');
  assert.equal(queueRun(sent, 2), sent.run);
});

test('a receipt can follow the last CLI event without advancing the poll sequence', async t => {
  const live = chatTurn({ ended: '', message });
  const { requests, view } = fixture(t, { turns: [live], through: 7, more: false },
    { turns: [{ ...live, message: { ...message, confirmed: true } }], through: 7, more: false });
  await view.refresh();
  await view.refresh();
  assert.deepEqual(requests.map(r => r.since), [undefined, 6]);
  assert.equal(view.current?.message?.confirmed, true);
});

function fixture(t: TestContext, ...pages: (ChatTurns | Error)[]) {
  mountPage();
  // happy-dom does not report intersections.
  const visible = new Map<Element, () => void>();
  window.IntersectionObserver = class extends window.IntersectionObserver {
    constructor(callback: IntersectionObserverCallback) {
      super(callback);
      this.observe = target => visible.set(target, () => {
        callback([Object.assign(new window.IntersectionObserverEntry(), { target, isIntersecting: true })], this);
      });
    }
    unobserve(target: Element) { visible.delete(target); }
  };
  const root = node('chat-view');
  const server: ServerInfo = { pid: 1, executable: '', protocol: 'test', instance: 'test', port: 1234, dataDir: '/fixture' };
  const requests: RequestFor<'chat-turns'>[] = [];
  t.mock.method(transport, 'unary', async (_server: ServerInfo, request: RequestFor<'chat-turns'>) => {
    requests.push(request);
    const page = pages.shift();
    if (page instanceof Error) throw page;
    assert.ok(page);
    return page;
  });
  const change = t.mock.fn();
  const openError = t.mock.fn();
  const previewImage = t.mock.fn();
  const view = new ChatView(root, {
    workspace: () => '/work', openError, previewImage,
    server: () => server, running() {}, change, changeable: () => true, handoffPrompt: () => prompt,
    permission: (_, value) => value === 'read-only' ? 'Read Only' : undefined,
  });
  t.after(() => view.hide());
  view.show('chat');
  return { view, root, requests, change, openError, previewImage, visible };
}

test('chat previews workspace image links only on click and passes the session and decoded path', async t => {
  const reply = '[**First**](./tmp/one.png) · [Second](tmp/two.png) · [Third](/work/tmp/three%203.PNG)';
  const { root, view, previewImage, requests } = fixture(t, { turns: [chatTurn({ reply })], through: 1, more: false });
  await view.refresh();
  assert.equal(previewImage.mock.callCount(), 0);
  const links = root.querySelectorAll<HTMLButtonElement>('.chat-reply button');
  links[0]!.querySelector('strong')!.click();
  links[1]!.click();
  links[2]!.click();
  assert.deepEqual(previewImage.mock.calls.map(call => call.arguments), [
    ['chat', 'tmp/one.png'], ['chat', 'tmp/two.png'], ['chat', 'tmp/three 3.PNG'],
  ]);
  assert.equal(requests.length, 1);
});

test('visible Markdown images in progress and replies load from the workspace and open the preview', async t => {
  const steps: ChatStep[] = [{ kind: 'text', text: '![Chart](./docs/chart.jpg)' }];
  const reply = '![Map](/work/a%20b.png) ![External](https://example.org/map.png) ![Outside](../x.png)';
  const { root, view, visible, previewImage, requests } = fixture(t, { turns: [chatTurn({ steps, reply })], through: 1, more: false });
  transcript(t, root, 300, 300, () => 300 + 120 * root.querySelectorAll('img').length);
  await view.refresh();
  assert.equal(requests.length, 1);
  const read = t.mock.method(transport, 'unary', async () => ({ new: { state: 'image', mediaType: 'image/png', data: 'AA==' } }));
  for (const label of root.querySelectorAll('.chat-reply .md-image')) visible.get(label)!();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(read.mock.callCount(), 1);
  const img = root.querySelector<HTMLImageElement>('.chat-reply img')!;
  assert.equal(img.src, 'data:image/png;base64,AA==');
  assert.equal(img.alt, 'Map');
  assert.equal(root.scrollTop, 120);
  root.scrollTop = 0;
  assert.ok(!root.querySelector('.chat-progress img'));
  visible.get(root.querySelector('.chat-progress .md-image')!)!();
  await new Promise(resolve => setImmediate(resolve));
  view.redraw();
  assert.equal(root.scrollTop, 0);
  assert.ok(root.querySelector('.chat-reply img') === img);
  assert.deepEqual(read.mock.calls.map(c => c.arguments[1]), [
    { operation: 'workspace-file', session: 'chat', diff: { path: 'a b.png' } },
    { operation: 'workspace-file', session: 'chat', diff: { path: 'docs/chart.jpg' } },
  ]);
  img.click();
  root.querySelector<HTMLImageElement>('.chat-progress img')!.click();
  assert.deepEqual(previewImage.mock.calls.map(c => c.arguments), [['chat', 'a b.png'], ['chat', 'docs/chart.jpg']]);
});

test('inline SVGs keep a width for a viewBox and scale the width of tall plots', async t => {
  const reply = '![Icon](icon.svg) ![Plot](plot.svg)';
  const { root, view, visible } = fixture(t, { turns: [chatTurn({ reply })], through: 1, more: false });
  await view.refresh();
  Object.assign(globalThis, { DOMParser: window.DOMParser });
  t.mock.method(transport, 'unary', async (_server: ServerInfo, req: RequestFor<'workspace-file'>) => {
    const size = req.diff?.path === 'icon.svg' ? 'viewBox="0 0 96 96"' : 'width="768" height="576"';
    return { new: { state: 'text', text: `<svg xmlns="http://www.w3.org/2000/svg" ${size}/>` } };
  });
  t.mock.method(window.HTMLImageElement.prototype, 'decode', async function (this: HTMLImageElement) {
    const icon = this.alt === 'Icon';
    Object.defineProperties(this, { naturalWidth: { value: icon ? 150 : 768 }, naturalHeight: { value: icon ? 150 : 576 } });
  });
  for (const label of root.querySelectorAll('.md-image')) visible.get(label)!();
  await new Promise(resolve => setImmediate(resolve));
  const images = [...root.querySelectorAll<HTMLImageElement>('.chat-image img')];
  assert.deepEqual(images.map(img => img.getAttribute('width')), ['150', '427']);
  for (const img of images) assert.match(img.src, /^data:image\/svg\+xml;/);
});

test('streaming text waits for a stable message before reading its images', async t => {
  const text = '![Map](map.png)';
  const live = (name: string, suffix: string) => chatTurn({ ended: '', result: false, reply: '',
    steps: [{ kind: 'text', name, text: text + suffix }, { kind: 'text', name: 'Usage', text: '10 tokens' }] });
  const { root, view, visible } = fixture(t, ...[
    live('Partial', ''), live('Partial', ' part'), live('', ' part two'), chatTurn({ reply: text + ' part two' }),
  ].map((entry, i) => ({ turns: [entry], through: i + 1, more: false })));
  for (let i = 0; i < 3; i++) {
    await view.refresh();
    assert.match(root.textContent, /Map/);
    assert.ok(!root.querySelector('.md-image, img'));
  }
  await view.refresh();
  const read = t.mock.method(transport, 'unary', async () => ({ new: { state: 'image', mediaType: 'image/png', data: 'AA==' } }));
  visible.get(root.querySelector('.md-image')!)!();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(read.mock.callCount(), 1);
  assert.ok(root.querySelector('.chat-reply img'));
});

test('a Codex message can keep streaming before a follow-up', async t => {
  const pages = ['One', 'One two', 'One two three'].map((text, i) => ({
    turns: [chatTurn({ ended: '', result: false, reply: '', steps: [
      { kind: 'text', name: i === 2 ? '' : 'Partial', text: '![Map](map.png) ' + text },
      { kind: 'text', name: 'User', message },
    ] })], through: i + 1, more: false,
  }));
  const { root, view } = fixture(t, ...pages);
  for (const text of ['Map One', 'Map One two']) {
    await view.refresh();
    assert.equal(root.querySelector('.chat-progress')?.textContent.trim(), text);
    assert.ok(!root.querySelector('.md-image'));
  }
  await view.refresh();
  assert.ok(root.querySelector('.chat-progress .md-image[data-src="map.png"]'));
});

test('a progress image retries a temporary disconnect and keeps its surrounding link', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const steps: ChatStep[] = [{ kind: 'text', text: '[![Tiny](tiny.png)](chart.png) [Chart](chart.png) [Report](report.html)' }, call(1)];
  const { root, view, visible, previewImage } = fixture(t, { turns: [chatTurn({ steps })], through: 1, more: false });
  await view.refresh();
  const read = t.mock.method(transport, 'unary', async () => ({ new: { state: 'image', mediaType: 'image/png', data: 'AA==' } }));
  read.mock.mockImplementationOnce(async () => { throw new ConnectionError('offline', true); });
  const label = root.querySelector('.md-image')!;
  visible.get(label)!();
  await new Promise(resolve => setImmediate(resolve));
  view.redraw();
  assert.ok(!visible.has(label));
  t.mock.timers.tick(retryLimit);
  visible.get(label)!();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(read.mock.callCount(), 2);
  assert.equal(root.querySelectorAll('.chat-progress button').length, 2);
  root.querySelector<HTMLImageElement>('.chat-progress img')!.click();
  assert.deepEqual(previewImage.mock.calls[0]!.arguments, ['chat', 'chart.png']);
});

test('missing files and symlinks keep their labels and a late image cannot update a hidden chat', async t => {
  const reply = '![Gone](gone.png) ![Link](link.png) ![Late](late.png)';
  const { root, view, visible } = fixture(t, { turns: [chatTurn({ reply })], through: 1, more: false });
  await view.refresh();
  const image = { state: 'image', mediaType: 'image/png', data: 'AA==' };
  let finish!: () => void;
  const late = new Promise<void>(resolve => { finish = resolve; });
  const read = t.mock.method(transport, 'unary', async (_server: ServerInfo, req: RequestFor<'workspace-file'>) => {
    if (req.diff?.path === 'gone.png') throw new Error('missing');
    if (req.diff?.path === 'link.png') return { new: { ...image, symlink: true } };
    await late;
    return { new: image };
  });
  for (const label of root.querySelectorAll('.md-image')) visible.get(label)!();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(read.mock.callCount(), 3);
  assert.match(root.textContent, /Image not loaded: Gone/);
  assert.match(root.textContent, /Image not loaded: Link/);
  view.hide();
  finish();
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(root.querySelectorAll('.md-image').length, 3);
  assert.ok(!root.querySelector('img'));
});

test('only a click on a workspace HTML link asks the server to open it', async t => {
  const reply = '[**Report**](./reports/one%20page.html) [Copy](/private/tmp/copy.html)\n\n| File |\n|---|\n| [Next](/work/next.HTM) |';
  const { root, view, openError } = fixture(t, { turns: [chatTurn({ reply })], through: 1, more: false });
  await view.refresh();
  const links = root.querySelectorAll<HTMLButtonElement>('.chat-reply button');
  assert.equal(links.length, 2);
  assert.ok(root.querySelector('.chat-reply aside') === null);
  assert.equal(root.querySelector('.md-link')?.textContent, 'Copy');
  const send = t.mock.method(transport, 'unary', async () => { throw new Error('missing file'); });
  links[0]!.querySelector('strong')!.click();
  assert.deepEqual(send.mock.calls[0]!.arguments[1], { operation: 'workspace-open', session: 'chat', diff: { path: 'reports/one page.html' } });
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(openError.mock.calls[0]!.arguments, ['reports/one page.html', 'missing file']);
  links[1]!.click();
  assert.deepEqual(send.mock.calls[1]!.arguments[1], { operation: 'workspace-open', session: 'chat', diff: { path: 'next.HTM' } });
});

test('a remote chat previews images, keeps HTML paths as text and opens web links', async t => {
  const reply = '[Report](report.html) [Copy](/work/copy.htm) [Web](https://example.com/report.html) [Photo](./my%20photo.png)';
  const { root, view, previewImage } = fixture(t, { turns: [chatTurn({ reply })], through: 1, more: false });
  Object.assign(globalThis, { location: new URL('https://mac.example.ts.net') });
  await view.refresh();
  assert.deepEqual([...root.querySelectorAll('.md-link')].map(link => link.textContent), ['Report', 'Copy']);
  const buttons = root.querySelectorAll<HTMLButtonElement>('.chat-reply button');
  assert.equal(buttons.length, 1);
  buttons[0]!.click();
  assert.deepEqual(previewImage.mock.calls[0]!.arguments, ['chat', 'my photo.png']);
  assert.equal(root.querySelectorAll('.chat-reply aside').length, 1);
  assert.match(root.querySelector('.chat-reply .chat-file-note')!.textContent!, /HTML artifact/);
  assert.equal(root.querySelector('a')?.textContent, 'Web');
});

test('Send now shows the message between agent steps in the same turn', async t => {
  const { root } = fixture(t, { through: 1, more: false, turns: [chatTurn({ message, steps: [
    { kind: 'text', text: 'Before.' },
    { kind: 'text', name: 'User', message: { ...message, revision: 3, text: 'Include <all> tests', confirmed: true } },
    { kind: 'text', text: 'After.' },
  ] })] });
  await Promise.resolve();
  assert.equal(root.querySelectorAll('.chat-turn').length, 1);
  const users = root.querySelectorAll('.chat-user');
  assert.equal(users.length, 2);
  assert.equal(users[1]!.querySelector('.chat-text')?.textContent, 'Include <all> tests');
  assert.equal(users[1]!.querySelector('.chat-file')?.textContent, 'log.txt');
  assert.equal(users[1]!.querySelector('.unconfirmed'), null);
  assert.match(root.textContent!, /Before\..*Include <all> tests.*After\./s);
});

test('a completed turn without a reply after the follow-up shows no extra reply', async t => {
  const { root } = fixture(t, { through: 1, more: false, turns: [chatTurn({ reply: '', steps: [
    { kind: 'text', text: 'Already done' },
    { kind: 'text', name: 'User', message },
  ] })] });
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-progress + .chat-user .unconfirmed'));
  assert.equal(root.querySelector('.chat-reply, .chat-incomplete'), null);
});

test('each chat turn folds exact search and operation prompts', async t => {
  const instance = { pid: 1, executable: '', protocol: 'test', instance: 'test', port: 1234, dataDir: '/fixture' };
  const text = `${searchPrompt(instance, 'chat', 'ab12')}\n\n${operationPrompt(instance, 'chat')}\n\nWhy?`;
  const { root } = fixture(t, { through: 2, more: false, turns: [
    chatTurn({ message: { ...message, text: `${prompt}\n\n${text}` } }),
    chatTurn({ ...turn(2), message: { ...message, text } }),
  ] });
  await Promise.resolve();
  const [first, second] = root.querySelectorAll('.chat-user');
  assert.deepEqual([...first!.querySelectorAll('summary')].map(item => item.textContent), ['Handoff prompt', 'Search prompt', 'Operation prompt']);
  assert.equal(first!.querySelector('.chat-text')?.textContent, 'Why?');
  assert.deepEqual([...second!.querySelectorAll('summary')].map(item => item.textContent), ['Search prompt', 'Operation prompt']);
  assert.equal(second!.querySelector('.chat-text')?.textContent, 'Why?');
});

test('Chat shows the receipt, handoff, attachments and tool changes, and keeps user text literal', async t => {
  const claude = chatTurn({ tool: 'Claude Code', toolId: 'claude', toolType: 'claude' });
  const { root } = fixture(t, { through: 1, more: false, turns: [
    claude, chatTurn({ ...turn(2), message, reply: '**Done** <img src="bad">' }),
    chatTurn({ ...turn(3), message: { ...message, text: '<b>Next</b>', confirmed: true } }),
    { ...claude, number: 4, run: 'run-4' },
  ] });
  await Promise.resolve();
  const [first, second] = root.querySelectorAll('.chat-user');
  assert.ok(first && second);
  assert.equal(first.querySelector('.unconfirmed')?.textContent, 'Not confirmed');
  assert.match(first.querySelector<HTMLElement>('.unconfirmed')!.title, /receipt/);
  assert.deepEqual([...first.querySelectorAll('.chat-bubble > :not([hidden])')].map(item => item.textContent),
    ['Not confirmed', 'Handoff prompt' + prompt, 'Run the tests', 'log.txt']);
  assert.ok(second.querySelector('.unconfirmed') === null);
  assert.equal(second.querySelector('.chat-text')?.textContent, '<b>Next</b>');
  assert.equal(root.querySelector('.chat-reply strong')?.textContent, 'Done');
  assert.equal(root.querySelectorAll('b').length, 0);
  assert.deepEqual([...root.querySelectorAll('img')].map(image => image.getAttribute('src')), [
    '/assets/tool-icons/codex.svg', '/assets/tool-icons/claude.svg',
  ]);
  const switches = [...root.querySelectorAll('.chat-switch > span')];
  assert.deepEqual(switches.map(label => [...label.children].map(item => item.textContent)), [
    ['', 'Codex', '· new session with the handoff prompt'], ['', 'Claude Code', '· new session'],
  ]);
});

test('Chat previews 8 lines of a sent message when at least 4 more lines wrap below them', async t => {
  const turns = [11, 12].map((lines, i) => ({
    ...turn(i + 1), message: { ...message, text: `${prompt}\n\n${lines} wrapped lines` },
  }));
  const entry = { through: 2, more: false, turns };
  const { root, view } = fixture(t, entry, entry);
  // happy-dom has no layout. Give each line the fallback height of 20 pixels.
  Object.defineProperty(window.HTMLDivElement.prototype, 'scrollHeight', {
    configurable: true, get() { return this.classList.contains('chat-text') ? parseInt(this.textContent) * 20 : 0; },
  });
  t.after(() => { Reflect.deleteProperty(window.HTMLDivElement.prototype, 'scrollHeight'); });
  await view.refresh();
  const [short, long] = root.querySelectorAll<HTMLElement>('.chat-user');
  assert.ok(short && long);
  assert.equal(short.querySelector<HTMLButtonElement>('.chat-fold')!.hidden, true);
  assert.ok(short.querySelector('.folded') === null);
  const text = long.querySelector<HTMLElement>('.chat-text')!;
  const button = long.querySelector<HTMLButtonElement>('.chat-fold')!;
  assert.equal(button.hidden, false);
  assert.equal(button.textContent, 'Expand');
  assert.equal(button.getAttribute('aria-expanded'), 'false');
  assert.equal(text.style.maxHeight, '8lh');
  assert.equal(text.textContent, '12 wrapped lines');
  assert.equal(long.querySelector('.chat-file')?.textContent, 'log.txt');
  button.click();
  await view.refresh();
  assert.ok(long.querySelector('.chat-fold') === button);
  assert.equal(button.textContent, 'Collapse');
  assert.equal(button.getAttribute('aria-expanded'), 'true');
  assert.equal(text.style.maxHeight, '');
  button.click();
  await Promise.resolve();
  assert.equal(text.style.maxHeight, '8lh');
  assert.equal(button.textContent, 'Expand');
});

test('Chat keeps the preview while hidden and measures messages first shown after a pane switch', async t => {
  const { root, view } = fixture(t, { through: 1, more: false, turns: [chatTurn({ message })] });
  const Observer = globalThis.ResizeObserver;
  let resize!: () => void;
  globalThis.ResizeObserver = class extends Observer {
    constructor(callback: ResizeObserverCallback) {
      super(callback);
      resize = () => callback([], this);
    }
  };
  t.after(() => { globalThis.ResizeObserver = Observer; });
  await view.refresh();
  const text = root.querySelector<HTMLElement>('.chat-text')!;
  const button = root.querySelector<HTMLButtonElement>('.chat-fold')!;
  assert.equal(button.hidden, true);
  let height = 240;
  Object.defineProperty(text, 'scrollHeight', { get: () => height });
  resize();
  assert.equal(text.style.maxHeight, '8lh');
  height = 0;
  resize();
  assert.equal(text.style.maxHeight, '8lh');
  assert.equal(button.hidden, false);
  height = 220;
  resize();
  assert.equal(text.style.maxHeight, '');
  assert.equal(button.hidden, true);
});

test('each sent message and tool switch recognize the handoff prompt', async t => {
  const claude = chatTurn({ tool: 'Claude Code', toolId: 'claude', toolType: 'claude' });
  const first = { ...message, text: `${prompt}\n\nFirst request`, confirmed: true };
  const { root } = fixture(t, { through: 3, more: false, turns: [
    claude, chatTurn({ ...turn(2), message: first }), { ...claude, number: 3, run: 'run-3', message },
  ] });
  await Promise.resolve();
  assert.deepEqual([...root.querySelectorAll('.chat-handoff div')].map(el => el.textContent), [prompt, prompt]);
  assert.deepEqual([...root.querySelectorAll('.chat-handoff + div')].map(el => el.textContent), ['First request', 'Run the tests']);
  assert.deepEqual([...root.querySelectorAll('.chat-switch strong + span')].map(el => el.textContent),
    ['· new session with the handoff prompt', '· new session with the handoff prompt']);
});

test('touch reveals one message at a time and leaves scrolling, selection and controls alone', async t => {
  const { root, view } = fixture(t, { through: 2, more: false, turns: [
    chatTurn({ message }), chatTurn({ ...turn(2), message }),
  ] });
  await view.refresh();
  const [first, second] = root.querySelectorAll('.chat-user');
  const text = first!.querySelector('.chat-text')!;
  const bubble = first!.querySelector('.chat-bubble')!;
  const touch = (el: Element, type: string, clientY = 0) =>
    el.dispatchEvent(new window.PointerEvent(type, { bubbles: true, pointerType: 'touch', isPrimary: true, clientY }));
  const tap = (el: Element) => {
    touch(el, 'pointerdown');
    touch(el, 'pointerup');
  };
  const revealed = () => root.querySelector('[data-revealed]');
  touch(text, 'pointerdown');
  assert.ok(bubble.hasAttribute('data-pressed'));
  touch(text, 'pointermove', 30);
  assert.ok(!bubble.hasAttribute('data-pressed'));
  touch(text, 'pointerup');
  assert.ok(revealed() === null);
  touch(text, 'pointerdown');
  touch(text, 'pointercancel');
  touch(text, 'pointerup');
  assert.ok(revealed() === null);
  tap(first!.querySelector('summary')!);
  tap(first!.querySelector('.chat-fold')!);
  assert.ok(revealed() === null);
  tap(text);
  assert.ok(revealed() === first);
  tap(first!.querySelector('.chat-copy')!);
  assert.ok(revealed() === first);
  tap(text);
  assert.ok(revealed() === null);
  tap(text);
  const next = second!.querySelector('.chat-text')!;
  root.scrollTop = 100;
  touch(next, 'pointerdown');
  const scroll = (top: number) => {
    root.scrollTop = top;
    root.dispatchEvent(new window.Event('scroll'));
  };
  scroll(99);
  touch(next, 'pointerup');
  scroll(97);
  assert.ok(revealed() === second);
  tap(second!.querySelector('.chat-copy')!);
  scroll(94);
  assert.ok(revealed() === second);
  scroll(89);
  assert.ok(revealed() === null);
  tap(text);
  tap(document.body);
  assert.ok(revealed() === null);
  window.getSelection()!.selectAllChildren(text);
  tap(text);
  assert.ok(revealed() === null);
});

test('message controls float above a message at the bottom and stay open under the pointer', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { root, view } = fixture(t, { through: 1, more: false, turns: [chatTurn({ message })] });
  await view.refresh();
  const user = root.querySelector<HTMLElement>('.chat-user')!;
  const controls = user.querySelector<HTMLElement>('.chat-sent')!;
  const move = (target: Element) => target.dispatchEvent(new window.PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }));
  root.getBoundingClientRect = () => new window.DOMRect(0, 20, 390, 500);
  user.getBoundingClientRect = () => new window.DOMRect(50, 460, 300, 48);
  Object.defineProperty(controls, 'offsetHeight', { value: 44 });
  move(user);
  t.mock.timers.tick(100);
  move(root);
  t.mock.timers.tick(200);
  assert.ok(!user.hasAttribute('data-revealed'));
  move(user);
  t.mock.timers.tick(149);
  move(user.querySelector('.chat-text')!);
  assert.ok(!user.hasAttribute('data-revealed'));
  t.mock.timers.tick(1);
  assert.equal(controls.style.getPropertyValue('--sent-top'), '-50px');
  move(root);
  t.mock.timers.tick(199);
  assert.ok(user.hasAttribute('data-revealed'));
  move(controls.querySelector('button')!);
  t.mock.timers.tick(200);
  assert.ok(user.hasAttribute('data-revealed'));
  move(root);
  t.mock.timers.tick(200);
  assert.ok(!user.hasAttribute('data-revealed'));
  user.getBoundingClientRect = () => new window.DOMRect(50, 20, 300, 48);
  move(user);
  t.mock.timers.tick(150);
  assert.equal(controls.style.getPropertyValue('--sent-top'), '54px');
  root.dispatchEvent(new window.Event('scroll'));
  move(user);
  root.dispatchEvent(new window.Event('scroll'));
  t.mock.timers.tick(200);
  assert.ok(!user.hasAttribute('data-revealed'));
});

test('a pen tap keeps Copy message clear of the navigation tab', async t => {
  const { root, view } = fixture(t, { through: 1, more: false, turns: [chatTurn({ message })] });
  await view.refresh();
  const user = root.querySelector<HTMLElement>('.chat-user')!;
  const controls = user.querySelector<HTMLElement>('.chat-sent')!;
  const bubble = user.querySelector('.chat-bubble')!;
  root.getBoundingClientRect = () => new window.DOMRect(0, 0, 390, 600);
  user.getBoundingClientRect = () => new window.DOMRect(74, 437, 300, 48);
  node('chat-nav').getBoundingClientRect = () => new window.DOMRect(345, 490, 45, 46);
  Object.defineProperty(controls, 'offsetHeight', { value: 44 });
  const pen = (type: string) =>
    bubble.dispatchEvent(new window.PointerEvent(type, { bubbles: true, pointerType: 'pen', isPrimary: true }));
  pen('pointerdown');
  pen('pointerup');
  assert.ok(user.hasAttribute('data-revealed'));
  assert.equal(controls.style.right, '35px');
  const copy = controls.querySelector('button')!;
  copy.focus();
  pen('pointerdown');
  copy.blur();
  pen('pointerup');
  assert.ok(!user.hasAttribute('data-revealed'));
});

test('open controls follow the viewport, navigation size and Stop button', async t => {
  const { root, view } = fixture(t, page([], false), { through: 1, more: false, turns: [chatTurn({ message })] });
  await view.refresh();
  const Observer = globalThis.ResizeObserver;
  let resize!: () => void;
  globalThis.ResizeObserver = class extends Observer {
    constructor(private callback: ResizeObserverCallback) { super(callback); }
    override observe(target: Element) {
      if (target.id === 'chat-working') resize = () => this.callback([], this);
    }
  };
  t.after(() => { globalThis.ResizeObserver = Observer; });
  view.show('next');
  await view.refresh();
  const user = root.querySelector<HTMLElement>('.chat-user')!;
  const controls = user.querySelector<HTMLElement>('.chat-sent')!;
  const nav = node('chat-nav');
  Object.defineProperties(controls, { offsetHeight: { value: 44 }, offsetWidth: { value: 150 } });
  root.getBoundingClientRect = () => new window.DOMRect(12, 0, 308, 400);
  user.getBoundingClientRect = () => new window.DOMRect(104, 130, 200, 48);
  nav.getBoundingClientRect = () => new window.DOMRect(275, 310, 45, 46);
  controls.querySelector('button')!.focus();
  assert.equal(controls.style.right, '');
  root.getBoundingClientRect = () => new window.DOMRect(12, 0, 308, 232);
  nav.getBoundingClientRect = () => new window.DOMRect(275, 186, 45, 46);
  resize();
  assert.equal(controls.style.right, '35px');
  nav.getBoundingClientRect = () => new window.DOMRect(143, 186, 177, 46);
  resize();
  assert.equal(controls.style.right, '');
  assert.equal(controls.style.getPropertyValue('--sent-top'), '-50px');
  nav.getBoundingClientRect = () => new window.DOMRect(275, 186, 45, 46);
  resize();
  assert.equal(controls.style.getPropertyValue('--sent-top'), '54px');
  node('chat-working').getBoundingClientRect = () => new window.DOMRect(80, 184, 140, 46);
  resize();
  assert.equal(controls.style.getPropertyValue('--sent-top'), '-50px');
});

test('keyboard focus keeps Copy message visible and repositions it after scrolling', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { root, view } = fixture(t, { through: 1, more: false, turns: [chatTurn({ message })] });
  await view.refresh();
  const user = root.querySelector<HTMLElement>('.chat-user')!;
  const controls = user.querySelector<HTMLElement>('.chat-sent')!;
  const button = controls.querySelector('button')!;
  root.getBoundingClientRect = () => new window.DOMRect(0, 0, 390, 500);
  user.getBoundingClientRect = () => new window.DOMRect(50, 600 - root.scrollTop, 300, 48);
  Object.defineProperty(controls, 'offsetHeight', { value: 32 });
  button.focus();
  assert.equal(controls.style.getPropertyValue('--sent-top'), '-38px');
  root.scrollTop = 400;
  root.dispatchEvent(new window.Event('scroll'));
  root.dispatchEvent(new window.PointerEvent('pointermove', { pointerType: 'mouse' }));
  t.mock.timers.tick(300);
  assert.ok(user.hasAttribute('data-revealed'));
  assert.equal(controls.style.getPropertyValue('--sent-top'), '54px');
  button.blur();
  assert.ok(!user.hasAttribute('data-revealed'));
});

test('moving focus from an earlier copy button keeps the next message open', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { root, view } = fixture(t, { through: 2, more: false, turns: [
    chatTurn({ message }), chatTurn({ ...turn(2), message }),
  ] });
  await view.refresh();
  const [first, second] = root.querySelectorAll<HTMLButtonElement>('.chat-sent button');
  first!.focus();
  const next = second!.closest('.chat-user')!;
  next.dispatchEvent(new window.PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }));
  t.mock.timers.tick(150);
  first!.blur();
  assert.ok(next.hasAttribute('data-revealed'));
});

test('chat shows the age of each message and updates it without polling the server', async t => {
  t.mock.timers.enable({ apis: ['Date', 'setInterval'], now: Date.parse(at(30)) });
  const turns = [-3 * 86400, -3600, 0].map((seconds, i) => chatTurn({
    ...turn(i + 1), message: { ...message, created: at(seconds), text: i ? 'Review' : '' },
  }));
  const { root, view, requests } = fixture(t, { through: 3, more: false, turns });
  await view.refresh();
  const times = () => [...root.querySelectorAll('.chat-sent time')].map(time => time.textContent);
  assert.deepEqual(times(), ['3 days ago', '1 hour ago', 'just now']);
  t.mock.timers.tick(30000);
  assert.equal(times().at(-1), '1 minute ago');
  assert.equal(requests.length, 1);
  view.hide();
  t.mock.timers.tick(60000);
  assert.equal(times().at(-1), '1 minute ago');
});

test('Copy message preserves the full body and skips prompts and attachments', async t => {
  const body = '  first  \n\n\tsecond\n' + 'another line\n'.repeat(12);
  const { root } = fixture(t, { through: 2, more: false, turns: [
    chatTurn({ message: { ...message, text: `${prompt}\n\n${body}` } }),
    chatTurn({ ...turn(2), message: { ...message, text: '' } }),
  ] });
  await Promise.resolve();
  const buttons = root.querySelectorAll<HTMLButtonElement>('button[aria-label="Copy message"]');
  assert.equal(buttons.length, 1);
  const button = buttons[0]!;
  assert.ok(button.previousElementSibling === root.querySelector('.chat-sent time'));
  const write = t.mock.method(window.navigator.clipboard, 'writeText', async () => {});
  button.click();
  await Promise.resolve();
  assert.deepEqual(write.mock.calls[0]!.arguments, [body]);
  assert.equal(button.dataset.tip, 'Copied');
  write.mock.mockImplementation(async () => { throw new Error('blocked'); });
  button.click();
  await Promise.resolve();
  assert.equal(button.dataset.tip, 'Cannot copy message');
  assert.ok(!button.classList.contains('copied'));
});

test('Copy block copies only the chosen block and reports clipboard failures', async t => {
  const reply = [
    'Run `example`.', '', '```sh', 'echo "<ok>" && pwd', '```', '',
    '```', '  first  ', '', '\tsecond', '', '```', '', '    indented',
  ].join('\n');
  const entry = chatTurn({ reply, steps: [
    { kind: 'text', text: 'Checking the command.\n\n    example' }, { ...call(1, 2), output: 'tool output' },
  ] });
  const page = { turns: [entry], through: 1, more: false };
  const { root, view } = fixture(t, page, page);
  await Promise.resolve();
  const buttons = () => [...root.querySelectorAll<HTMLButtonElement>('button[aria-label="Copy block"]')];
  const blocks = buttons();
  assert.equal(blocks.length, 3);
  assert.ok(root.querySelector('.chat-progress pre code'));
  assert.ok(root.querySelector('.chat-progress .chat-copy') === null);
  assert.ok(root.querySelector('.chat-reply pre code span'));
  const copied: string[] = [];
  t.mock.method(window.navigator.clipboard, 'writeText', async (text: string) => {
    if (copied.length === 3) throw new Error('blocked');
    copied.push(text);
  });
  for (const button of blocks) {
    button.click();
    await Promise.resolve();
    assert.equal(button.dataset.tip, 'Copied');
  }
  assert.deepEqual(copied, ['echo "<ok>" && pwd', '  first  \n\n\tsecond\n', 'indented']);
  await view.refresh();
  assert.equal(buttons().length, 3);
  assert.ok(buttons()[0] === blocks[0]);
  blocks[0]!.click();
  await Promise.resolve();
  assert.equal(blocks[0]!.dataset.tip, 'Cannot copy block');
  assert.ok(!blocks[0]!.classList.contains('copied'));
});

test('Details shows known choices and closes on Escape or a click outside', async t => {
  const entry = chatTurn({ choices: { model: 'gpt-5.3-codex', effort: '', permission: 'read-only' } });
  const { root, view } = fixture(t, { turns: [entry], through: 1, more: false }, { turns: [entry, turn(2)], through: 1, more: false });
  await Promise.resolve();
  const button = root.querySelector<HTMLButtonElement>('.chat-info')!;
  const list = root.querySelector<HTMLElement>('.chat-details')!;
  assert.equal(button.getAttribute('aria-expanded'), 'false');
  assert.equal(button.hasAttribute('data-tip'), false);
  assert.ok(list.hidden);
  assert.deepEqual([...list.children].map(item => item.textContent), ['Tool', 'Codex', 'Model', 'gpt-5.3-codex', 'Permissions', 'Read Only', 'Time', '9 s']);
  button.click();
  await view.refresh();
  list.click();
  assert.equal(button.getAttribute('aria-expanded'), 'true');
  assert.ok(!list.hidden);
  document.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape' }));
  assert.ok(list.hidden);
  button.click();
  root.click();
  assert.ok(list.hidden);
});

test('Details fits above or below the button without scrolling the transcript', async t => {
  const { root } = fixture(t, page([1], false));
  await Promise.resolve();
  const button = root.querySelector<HTMLButtonElement>('.chat-info')!;
  const panel = root.querySelector<HTMLElement>('.chat-details')!;
  t.mock.method(root, 'getBoundingClientRect', () => ({ top: 100, bottom: 500 }));
  Object.defineProperty(panel, 'scrollHeight', { value: 260 });
  const scroll = t.mock.method(panel, 'scrollIntoView', () => {});
  for (const [top, above, height] of [[130, false, 338], [435, true, 327], [275, false, 193]] as const) {
    button.getBoundingClientRect = () => ({ top, bottom: top + 24 } as DOMRect);
    button.click();
    assert.equal(panel.classList.contains('above'), above);
    assert.equal(panel.style.maxHeight, height + 'px');
    button.click();
  }
  assert.equal(scroll.mock.callCount(), 0);
});

test('Codex activity changes across empty refreshes and clears after recovery', async t => {
  let now = 29;
  t.mock.method(Date, 'now', () => Date.parse(at(now)));
  const live = chatTurn({ ended: '', result: false, status: 'running', lastUpdate: at(0), retry: 'Reconnecting... 1/5 · <b>At capacity</b>' });
  const approval = { tool: live.toolId, run: live.run, options: [], commands: [],
    requests: [{ id: 'request', title: 'Allow?', input: '{}', allow: true }] };
  const { root, view } = fixture(t,
    { turns: [live], through: 1, more: false },
    { turns: [], through: 1, more: true },
    { turns: [], through: 1, more: true, agent: approval },
    { turns: [chatTurn({ ended: '', result: false, steps: [call(30)], reviewing: true })], through: 2, more: false },
    { turns: [chatTurn({ ended: '', result: false, lastUpdate: at(204) })], through: 3, more: false },
    { turns: [chatTurn()], through: 4, more: false });
  await view.refresh();
  const activity = () => root.querySelector('.chat-activity');
  assert.equal(activity()?.textContent, live.retry);
  assert.ok(!activity()?.querySelector('b'));
  now = 204;
  await view.refresh();
  assert.equal(activity()?.querySelector('[role=timer]')?.textContent, 'No update from Codex for 3 min 24 s');
  assert.equal(activity()?.querySelector('[role=status]')?.textContent, live.retry);
  await view.refresh();
  assert.ok(!activity()?.querySelector('[role=timer]'));
  await view.refresh();
  assert.equal(activity()?.textContent, 'Codex is reviewing an action for approval');
  assert.ok(root.querySelector('.chat-step-tool:not([hidden])'));
  await view.refresh();
  assert.ok(activity() === null);
  await view.refresh();
  assert.ok(activity() === null);
  assert.equal(root.querySelector('.chat-reply')?.textContent?.trim(), 'Done.');
});

test('progress stays visible between independent groups and uses the reply Markdown rules', async t => {
  const steps: ChatStep[] = [
    { kind: 'text', text: 'I will check `main`.' }, call(1, 2), { kind: 'thinking', text: 'Check again.' }, call(2, 4),
    { kind: 'text', text: '[PR #237](https://example.org/237) is **open**. <script>bad</script> ![img](https://example.org/img)' },
    call(5), call(6),
  ];
  const live = chatTurn({ ended: '', result: false, steps });
  const done = chatTurn({ steps: [...steps.slice(0, -2), call(5, 7), call(6, 8), { kind: 'text', name: 'Usage', text: '40 tokens' }] });
  const { root, view } = fixture(t, ...[live, done].map(entry => ({ turns: [entry], through: 1, more: false })));
  await Promise.resolve();
  const groups = root.querySelectorAll<HTMLButtonElement>('.chat-work > button');
  assert.deepEqual([...groups].map(item => item.textContent), ['2 tool calls · Bash · 3.0 s', '2 tool calls · Bash']);
  assert.ok(root.querySelector('.chat-meta, .chat-reply, script, img') === null);
  assert.equal(root.querySelector('.chat-progress code')?.textContent, 'main');
  const link = root.querySelector('.chat-progress a')!;
  assert.equal(link.getAttribute('href'), 'https://example.org/237');
  assert.equal(link.getAttribute('rel'), 'noopener noreferrer');
  assert.equal(root.querySelector('.chat-progress strong')?.textContent, 'open');
  assert.equal(root.querySelectorAll('.chat-step:not([hidden])').length, 2);
  groups[0]!.click();
  await Promise.resolve();
  assert.equal(root.querySelectorAll('.chat-step:not([hidden])').length, 5);
  assert.equal(groups[1]!.getAttribute('aria-expanded'), 'false');
  await view.refresh();
  assert.ok(root.querySelector('.chat-progress a') === link);
  assert.equal(groups[0]!.getAttribute('aria-expanded'), 'true');
  assert.equal(root.querySelectorAll('.chat-step:not([hidden])').length, 3);
  assert.deepEqual([...root.querySelector('article')!.children].map(node => node.classList[0]),
    ['chat-progress', 'chat-work', 'chat-progress', 'chat-work', 'chat-reply', 'chat-meta']);
  const info = root.querySelector<HTMLButtonElement>('.chat-info')!;
  assert.equal(info.firstElementChild?.localName, 'svg');
  assert.equal(info.textContent, '40');
  assert.equal(info.getAttribute('aria-description'), '40 turn tokens');
  assert.equal(info.getAttribute('aria-label'), 'Details');
  info.click();
  assert.equal(info.getAttribute('aria-expanded'), 'true');
});

test('the last agent message appears once when a result repeats it after other steps', async t => {
  const text = 'I will run the tests now.';
  const steps: ChatStep[] = [{ kind: 'text', text }, call(1, 2), { kind: 'thinking', text: 'Check.' },
    { kind: 'text', name: 'Plan', text: 'Run tests' }, { kind: 'text', name: 'Usage', text: '20 tokens' }];
  const live = chatTurn({ ended: '', result: false, reply: '', steps });
  const done = chatTurn({ reply: text, steps });
  const { root, view } = fixture(t, ...[live, done].map(entry => ({ turns: [entry], through: 1, more: false })));
  await Promise.resolve();
  assert.equal(root.querySelector('.chat-progress p')?.textContent, text);
  assert.ok(root.querySelector('.chat-reply') === null);
  await view.refresh();
  assert.equal(root.querySelectorAll('.chat-progress').length, 0);
  assert.equal(root.querySelector('.chat-work + .chat-plan + .chat-reply p')?.textContent, text);
});

test('an earlier progress message can match the reply when the latest message differs', async t => {
  const entry = chatTurn({ steps: [{ kind: 'text', text: 'Done.' }, call(1, 2), { kind: 'text', text: 'Checking.' }] });
  const { root } = fixture(t, { turns: [entry], through: 1, more: false });
  await Promise.resolve();
  assert.deepEqual([...root.querySelectorAll('.chat-progress p')].map(el => el.textContent), ['Done.', 'Checking.']);
});

test('thinking alone starts closed and Details includes the duration even without calls', async t => {
  const turns = [chatTurn({ steps: [{ kind: 'thinking', text: 'Check.' }] }),
    { ...turn(2), durationMs: 240 }, { ...turn(3), durationMs: 500 }, { ...turn(4), durationMs: 59600 }];
  const { root } = fixture(t, { turns, through: 4, more: false });
  await Promise.resolve();
  assert.equal(root.querySelector('.chat-work > button')?.textContent, 'Thinking');
  assert.ok(root.querySelector('.chat-step-thinking[hidden]'));
  assert.deepEqual([...root.querySelectorAll('.chat-details dd:last-child')].map(el => el.textContent),
    ['9 s', '0 s', '1 s', '1 min 0 s']);
});

test('a poll updates the running time and keeps earlier replies and open groups when the first step drops off', async t => {
  let now = Date.parse(at(13));
  t.mock.method(Date, 'now', () => now);
  const first = chatTurn({ message });
  const steps = [call(1, 2), { ...call(4, 6), output: 'Test output' }, call(10)];
  const live = chatTurn({ ...turn(2), ended: '', result: false, steps });
  const next = { ...live, omitted: 1, steps: steps.slice(1) };
  const ended = { ...next, ended: at(17), result: true, steps: [steps[1]!, call(10, 17)] };
  const { view, root } = fixture(t, ...[live, next, ended].map(entry => ({ turns: [{ ...first }, entry], through: 1, more: false })));
  await Promise.resolve();
  const reply = root.querySelector('.chat-reply p')!;
  const handoff = root.querySelector<HTMLDetailsElement>('.chat-handoff')!;
  const work = root.querySelector<HTMLButtonElement>('.chat-work > button')!;
  const output = root.querySelectorAll<HTMLDetailsElement>('details.chat-step')[1]!;
  const time = root.querySelector('.chat-time-running')!;
  assert.equal(time.textContent, '3 s');
  assert.ok(!time.classList.contains('chat-time-long'));
  assert.equal(work.getAttribute('aria-expanded'), 'false');
  work.click();
  await Promise.resolve();
  assert.equal(work.getAttribute('aria-expanded'), 'true');
  handoff.open = true;
  output.open = true;

  const selection = window.getSelection()!;
  selection.selectAllChildren(reply);
  now = Date.parse(at(16));
  await view.refresh();
  assert.equal(selection.toString(), 'Done.');
  assert.equal(time.textContent, '6 s');
  assert.ok(time.classList.contains('chat-time-long'));
  assert.equal(work.getAttribute('aria-expanded'), 'true');
  assert.equal(root.querySelector('.chat-omitted')?.textContent, '1 earlier step is not shown.');
  work.click();
  await Promise.resolve();
  assert.equal(root.querySelectorAll('.chat-step:not([hidden])').length, 1);
  work.click();
  await view.refresh();
  assert.ok(root.querySelector('.chat-reply p') === reply);
  assert.ok(root.querySelector('.chat-handoff') === handoff && handoff.open);
  assert.ok(root.querySelector('.chat-work > button') === work);
  assert.equal(work.getAttribute('aria-expanded'), 'true');
  assert.ok(root.querySelector('details.chat-step') === output && output.open);
  assert.equal(output.querySelector('pre')?.textContent, 'Test output');
  assert.equal(root.querySelectorAll('details.chat-step')[1]?.hasAttribute('open'), false);
  assert.ok(root.querySelector('.chat-time-running') === null);
});

test('a failed or incomplete turn keeps the output and gives a next step', async t => {
  const turns = ['failed', 'interrupted', 'exited'].map((status, index) => ({
    ...turn(index + 1), result: false, status, problem: 'Partial output',
  }));
  const { root } = fixture(t, { turns: [...turns, turn(4)], through: 4, more: false });
  await Promise.resolve();
  assert.equal(root.querySelectorAll('.chat-output').length, 3);
  assert.equal(root.querySelectorAll('.chat-end').length, 3);
  assert.match(root.querySelector('.chat-failed')!.textContent!, /Turn failed.*file changes/);
  assert.match(root.querySelector('.chat-incomplete')!.textContent!, /interrupted/);
  assert.match(root.querySelectorAll('.chat-incomplete')[1]!.textContent!, /No result recorded/);
  assert.ok(root.querySelector('.chat-stopped') === null);
});

test('a stopped call disappears from the closed group, and only the latest denial offers Change permissions', async t => {
  const live = chatTurn({ ended: '', result: false, steps: [call(1)] });
  const stopped = { ...live, status: 'stopped', ended: at(2), denials: ['Write'] };
  const last = { ...turn(2), denials: ['Read'], replyError: true };
  const { root, view, change } = fixture(t, { turns: [live], through: 1, more: false }, { turns: [stopped, last], through: 1, more: false });
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-step:not([hidden]) .chat-time-running'));
  await view.refresh();
  assert.ok(root.querySelector('.chat-step:not([hidden]), .chat-time-running') === null);
  assert.equal(root.querySelector('.chat-stopped')?.textContent, 'Stopped');
  assert.ok(root.querySelector('.chat-stopped + .chat-meta:last-child'));
  assert.ok(root.querySelector('.chat-reply-error + .chat-denied + .chat-meta:last-child'));
  const buttons = root.querySelectorAll<HTMLButtonElement>('.chat-denied button');
  assert.equal(buttons.length, 1);
  assert.equal(buttons[0]?.closest('article')?.dataset.turn, last.run);
  buttons[0]!.click();
  assert.equal(change.mock.callCount(), 1);
});

test('a reply without a token count ends with just the usage icon', async t => {
  const { root } = fixture(t, { turns: [chatTurn({ message, durationMs: 32 })], through: 1, more: false });
  await Promise.resolve();
  const button = root.querySelector<HTMLButtonElement>('.chat-user + .chat-reply + .chat-meta:last-child .chat-info')!;
  assert.equal(button.textContent, '');
  assert.equal(button.getAttribute('aria-label'), 'Details');
  assert.equal(button.hasAttribute('aria-description'), false);
  assert.ok(button.querySelector('svg'));
  button.click();
  assert.equal(root.querySelector<HTMLElement>('.chat-details')!.hidden, false);
});

// Clamp scrollTop as a browser does when the view follows the end.
function transcript(t: TestContext, root: HTMLElement, height: number, turnHeight = 300,
  contentHeight = () => root.querySelectorAll('article').length * turnHeight): void {
  let top = 0;
  Object.defineProperties(root, {
    clientHeight: { value: height, configurable: true },
    scrollHeight: { get: contentHeight },
    scrollTop: {
      configurable: true,
      get: () => top,
      set: (value: number) => { top = Math.max(0, Math.min(value, root.scrollHeight - root.clientHeight)); },
    },
  });
  const rect = window.HTMLElement.prototype.getBoundingClientRect;
  t.mock.method(window.HTMLElement.prototype, 'getBoundingClientRect', function (this: HTMLElement) {
    if (this.tagName !== 'ARTICLE') return rect.call(this);
    const index = [...root.querySelectorAll('article')].indexOf(this);
    return new window.DOMRect(0, index * turnHeight - root.scrollTop, 400, turnHeight);
  });
}

test('wide chat navigation stays visible until the pane needs the tab again', async t => {
  const { root, view } = fixture(t, page([1, 2, 3], false), page([1, 2, 3], false), page([1, 2, 3], false));
  transcript(t, root, 400);
  const nav = node('chat-nav'), toggle = node('chat-nav-toggle'), steps = node('chat-nav-steps');
  const latest = node<HTMLButtonElement>('chat-latest');
  nav.style.setProperty('--fixed-nav', '1');
  await Promise.resolve();
  assert.equal(toggle.hidden, true);
  assert.equal(steps.hidden, false);
  assert.equal(latest.disabled, true);
  root.scrollTop = 100;
  root.dispatchEvent(new window.Event('scroll'));
  assert.equal(latest.disabled, false);
  root.click();
  document.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape' }));
  assert.equal(steps.hidden, false);
  latest.click();
  assert.equal(root.scrollTop, 500);
  assert.equal(latest.disabled, true);

  nav.style.removeProperty('--fixed-nav');
  await view.refresh();
  assert.equal(toggle.hidden, false);
  assert.equal(steps.hidden, true);
  toggle.click();
  assert.equal(steps.hidden, false);
  nav.style.setProperty('--fixed-nav', '1');
  await view.refresh();
  assert.equal(toggle.hidden, true);
  assert.equal(steps.hidden, false);
});

test('compact chat navigation stays open for jumps and closes on manual scroll, an outside click or Escape', async t => {
  const { root, view } = fixture(t, page([1, 2, 3], false));
  transcript(t, root, 200);
  const toggle = node('chat-nav-toggle'), steps = node('chat-nav-steps');
  const previous = node<HTMLButtonElement>('chat-previous');
  await Promise.resolve();
  assert.equal(node('chat-nav').hidden, false);
  assert.equal(root.classList.contains('reading-history'), false);
  assert.equal(steps.hidden, true);
  toggle.click();
  assert.equal(toggle.getAttribute('aria-expanded'), 'true');
  assert.equal(node<HTMLButtonElement>('chat-latest').disabled, true);
  previous.click();
  assert.equal(root.scrollTop, 600);
  assert.equal(root.classList.contains('reading-history'), true);
  root.dispatchEvent(new window.Event('scroll'));
  assert.equal(steps.hidden, false);
  previous.click();
  assert.equal(root.scrollTop, 300);
  previous.click();
  assert.equal(root.scrollTop, 0);
  assert.equal(previous.disabled, true);
  node('chat-next').click();
  assert.equal(root.scrollTop, 300);
  node('chat-latest').click();
  assert.equal(root.scrollTop, 700);
  assert.equal(root.classList.contains('reading-history'), false);
  root.scrollTop = 100;
  root.dispatchEvent(new window.Event('scroll'));
  assert.equal(root.classList.contains('reading-history'), true);
  assert.equal(steps.hidden, true);
  toggle.click();
  root.click();
  assert.equal(steps.hidden, true);
  toggle.click();
  document.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape' }));
  assert.equal(toggle.getAttribute('aria-expanded'), 'false');
  view.hide();
  assert.equal(root.classList.contains('reading-history'), false);
  assert.equal(node('chat-nav').hidden, true);
});

test('a jump rounded to a physical pixel still lets the next step reach the previous message', async t => {
  const { root } = fixture(t, page([1, 2, 3], false));
  transcript(t, root, 200, 300.625);
  await Promise.resolve();
  // One physical pixel is two CSS pixels at half scale.
  let top = 700;
  Object.defineProperty(root, 'scrollTop', {
    get: () => top,
    set: (value: number) => { top = Math.round(value / 2) * 2; },
  });
  node('chat-nav-toggle').click();
  const previous = node<HTMLButtonElement>('chat-previous');
  previous.click();
  assert.equal(root.querySelector('article:last-of-type')!.getBoundingClientRect().top, -0.75);
  previous.click();
  assert.equal(root.scrollTop, 300);
  previous.click();
  assert.equal(root.scrollTop, 0);
  assert.equal(previous.disabled, true);
});

test('following a growing reply keeps navigation open and steps back to its own message', async t => {
  const live = (through: number): ChatTurns => ({
    turns: [turn(1), chatTurn({ ...turn(2), ended: '', result: false, steps: Array.from({ length: through },
      (_, i) => ({ kind: 'text', text: `Step ${i}` })) })],
    through, more: false,
  });
  const { root, view } = fixture(t, live(1), live(10), live(10));
  transcript(t, root, 250, 300, () => 300 + root.querySelectorAll('.chat-progress').length * 100);
  await Promise.resolve();
  root.scrollTop = 0;
  root.dispatchEvent(new window.Event('scroll'));
  node('chat-nav-toggle').click();
  // The short second turn cannot reach the top yet.
  node('chat-next').click();
  assert.equal(root.scrollTop, 150);
  for (const size of [250, 150]) {
    Object.defineProperty(root, 'clientHeight', { value: size });
    await view.refresh();
    assert.equal(root.scrollTop, 1300 - size);
    root.dispatchEvent(new window.Event('scroll'));
    assert.equal(node('chat-nav-steps').hidden, false);
    assert.equal(node<HTMLButtonElement>('chat-latest').disabled, true);
  }
  node('chat-previous').click();
  assert.equal(root.scrollTop, 300);
  node('chat-previous').click();
  assert.equal(root.scrollTop, 0);
});

test('chat shortcuts keep the jump target near the end and leave the editor and other panes alone', async t => {
  const { root } = fixture(t, page([1, 2, 3, 4], false));
  transcript(t, root, 250, 100);
  await Promise.resolve();
  const key = (target: HTMLElement, down: boolean) => !target.dispatchEvent(new window.KeyboardEvent('keydown', {
    bubbles: true, cancelable: true, key: down ? 'ArrowDown' : 'ArrowUp', metaKey: !down, ctrlKey: down, shiftKey: down,
  }));
  assert.equal(key(node('composer-text'), false), false);
  assert.equal(key(node('workspace-pane'), true), false);
  assert.equal(key(root, false), true);
  assert.equal(root.scrollTop, 100);
  assert.equal(key(root, true), true);
  assert.equal(root.scrollTop, 150);
  key(root, true);
  key(root, false);
  assert.equal(root.scrollTop, 150);
  key(root, false);
  assert.equal(root.scrollTop, 100);
});

test('the first step past the loaded chat reads earlier turns and lands on the preceding turn', async t => {
  const { root, requests } = fixture(t, page([3], true), page([1, 2], false));
  transcript(t, root, 200);
  await Promise.resolve();
  node('chat-nav-toggle').click();
  node('chat-previous').click();
  node('chat-previous').click();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(requests[1]?.run, 'run-3');
  assert.equal(root.scrollTop, 300);
  assert.equal(node('chat-nav-steps').hidden, false);
});

test('a newer jump cancels a step waiting for earlier chat turns', async t => {
  const { root } = fixture(t, page([3], true), page([1, 2], false));
  transcript(t, root, 200);
  await Promise.resolve();
  node('chat-nav-toggle').click();
  node('chat-previous').click();
  node('chat-previous').click();
  node('chat-latest').click();
  await new Promise(resolve => setTimeout(resolve, 0));
  assert.equal(root.querySelectorAll('article').length, 3);
  assert.equal(root.scrollTop, 700);
});

test('the tab stays hidden while the chat fits and appears after a new reply', async t => {
  const { root, view } = fixture(t, page([1], false), page([2], false));
  transcript(t, root, 400);
  await Promise.resolve();
  assert.equal(node('chat-nav').hidden, true);
  await view.refresh();
  assert.equal(node('chat-nav').hidden, false);
});

test('a shorter chat keeps the latest reply visible unless the reader scrolled up', async t => {
  const { root, view } = fixture(t, page([1, 2], false), page([1, 2], false), page([1, 2], false));
  let height = 600;
  Object.defineProperty(root, 'clientHeight', { get: () => height });
  Object.defineProperty(root, 'scrollHeight', { get: () => Math.max(500, height) });
  await Promise.resolve();
  root.scrollTop = 0;
  height = 240;
  await view.refresh();
  assert.equal(root.scrollTop, 500);
  root.scrollTop = 95;
  height = 160;
  await view.refresh();
  assert.equal(root.scrollTop, 95);
});

test('Chat follows the end, holds the visible turn on Earlier turns and leaves a reader above the end in place', async t => {
  const { root, view, requests } = fixture(t, page([3, 4], true), page([1, 2], false), page([4, 5], true), page([5, 6], true));
  const height = () => root.querySelectorAll('article').length * 150;
  Object.defineProperty(root, 'scrollHeight', { get: height });
  await Promise.resolve();
  assert.equal(root.scrollTop, 300);
  root.scrollTop = 10;
  const anchor = root.querySelector('article')!;
  anchor.getBoundingClientRect = () => new window.DOMRect(0, height() - 300 - root.scrollTop, 450, 150);
  root.querySelector<HTMLButtonElement>('.chat-earlier')!.click();
  await Promise.resolve();
  assert.equal(requests[1]?.run, 'run-3');
  assert.ok(root.querySelector('.chat-earlier') === null);
  assert.ok(root.querySelector('[data-turn="run-3"]') === anchor);
  assert.equal(anchor.getBoundingClientRect().top, -10);
  await view.refresh();
  assert.equal(root.scrollTop, 310);
  root.scrollTop = height();
  await view.refresh();
  assert.equal(root.scrollTop, height());
});

test('Show in chat reads earlier pages and scrolls to the requested turn', async t => {
  const { root, view, requests } = fixture(t, page([4], true), page([4], true), page([2, 3], true), page([1], false));
  await Promise.resolve();
  const reached: string[] = [];
  t.mock.method(window.HTMLElement.prototype, 'scrollIntoView', function (this: HTMLElement) {
    reached.push(this.dataset.turn!);
  });
  await view.reveal('chat', 'run-1');
  assert.deepEqual(requests.map(request => request.run), [undefined, undefined, 'run-4', 'run-2']);
  assert.deepEqual(reached, ['run-1']);
  assert.ok(root.querySelector('[data-turn="run-1"].search-target'));
  await view.reveal('chat', 'run-3');
  assert.equal(root.querySelectorAll('.search-target').length, 1);
  assert.ok(root.querySelector('[data-turn="run-3"].search-target'));
  assert.equal(root.querySelectorAll('article').length, 4);
});

test('a failed refresh keeps the transcript and another session clears the choices', async t => {
  const entry = { turns: [chatTurn({ steps: [call(1, 2)] })], through: 1, more: false };
  const { root, view } = fixture(t, entry, new Error('offline'), entry, entry);
  await Promise.resolve();
  root.querySelector<HTMLButtonElement>('.chat-work > button')!.click();
  await view.refresh();
  assert.equal(root.querySelector('.chat-problem')?.textContent, 'Cannot read the chat. offline');
  assert.ok(root.querySelector('.chat-work > button[aria-expanded=true]'));
  assert.equal(root.querySelector('.chat-reply')?.textContent?.trim(), 'Done.');
  await view.refresh();
  assert.ok(root.querySelector('.chat-problem') === null);
  assert.ok(root.querySelector('.chat-work > button[aria-expanded=true]'));
  view.show('other');
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-work > button[aria-expanded=true]') === null);
});

test('a slow read serves all refreshes and a status change queues one follow-up', async t => {
  const { root, view, requests } = fixture(t, page([1], false), page([2], true));
  const pending = view.refresh();
  assert.equal(view.refresh(), pending);
  view.changed();
  view.changed();
  assert.equal(requests.length, 1);
  await pending;
  view.redraw();
  assert.deepEqual(requests.map(r => r.since), [undefined, 1]);
  assert.equal(root.querySelectorAll('article').length, 2);
});

test('an empty poll keeps the live turn and a timeout retries from the same sequence', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const live = { ...turn(2), ended: '', result: false, steps: [call(1)] };
  const { root, requests } = fixture(t, { turns: [turn(1), live], more: false, through: 8 },
    { turns: [], more: true, through: 8 }, new ConnectionError('timeout', true), { ...page([2], true), through: 9 });
  await Promise.resolve();
  const first = root.querySelector('article');
  t.mock.timers.tick(1000);
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-time-running'));
  assert.ok(root.querySelector('.chat-earlier') === null);
  t.mock.timers.tick(1000);
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-problem'));
  assert.ok(root.querySelector('article') === first);
  t.mock.timers.tick(retryLimit);
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-time-running, .chat-problem') === null);
  assert.equal(root.querySelectorAll('article').length, 2);
  t.mock.timers.tick(retryLimit);
  assert.deepEqual(requests.map(r => r.since), [undefined, 8, 8, 8]);
});

test('a new session cancels the old read and resets the sequence', async t => {
  const { root, requests, view } = fixture(t, page([1], false), page([2], true), page([3], true));
  await Promise.resolve();
  const pending = view.refresh();
  view.show('other');
  await pending;
  assert.deepEqual(requests.map(r => [r.session, r.since]), [['chat', undefined], ['chat', 1], ['other', undefined]]);
  assert.deepEqual([...root.querySelectorAll('article')].map(el => el.dataset.turn), ['run-3']);
});

test('a page that skips the end of a running turn leaves it for Earlier turns', () => {
  const pages = new ChatPages();
  pages.latest({ turns: [turn(1), { ...turn(2), ended: '' }], through: 2, more: false });
  pages.latest(page([3], true));
  assert.deepEqual([numbers(pages), pages.more], [[3], true]);
  pages.earlier(page([1, 2], false), 3);
  assert.deepEqual([numbers(pages), pages.through], [[1, 2, 3], 3]);
});

test('a failed earlier read keeps the latest turns and can retry from the same run', async t => {
  const { root, requests, view } = fixture(t, page([2], true), new Error('offline'), page([1], false), page([3], true));
  await Promise.resolve();
  const earlier = root.querySelector<HTMLButtonElement>('.chat-earlier')!;
  earlier.click();
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-problem'));
  assert.ok(root.querySelector('[data-turn="run-2"]'));
  await Promise.resolve();
  earlier.click();
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-problem') === null);
  await view.refresh();
  assert.equal(root.querySelectorAll('article').length, 3);
  assert.deepEqual(requests.map(r => r.run ?? r.since), [undefined, 'run-2', 'run-2', 2]);
});

test('a chat acknowledges a visible result once when its window gains focus', async t => {
  const { root, requests, view } = fixture(t, page([1], false));
  await view.refresh();
  const reply = root.querySelector('.chat-reply')!;
  t.mock.method(root, 'getBoundingClientRect', () => ({ top: 0, bottom: 300 }));
  let top = 400;
  t.mock.method(reply, 'getBoundingClientRect', () => ({ top, bottom: top + 60, width: 100 }));
  t.mock.method(document, 'hasFocus', () => true);
  const viewed: RequestFor[] = [];
  t.mock.method(transport, 'unary', async (_server: ServerInfo, request: RequestFor) => { viewed.push(request); });
  window.dispatchEvent(new window.Event('focus'));
  assert.equal(requests.length, 1);
  assert.equal(viewed.length, 0);
  top = 80;
  window.dispatchEvent(new window.Event('focus'));
  window.dispatchEvent(new window.Event('focus'));
  assert.deepEqual(viewed, [{ operation: 'chat-viewed', session: 'chat', run: 'run-1' }]);
});

test('only live requests have permission controls, including on an empty refresh', async t => {
  const live = chatTurn({ ended: '', result: false, steps: [
    { kind: 'text', name: 'Plan', text: '▶ Read' },
    { kind: 'tool', name: 'edit', output: '[diff file] line 1\n- old\n+ new', done: true },
    { kind: 'text', name: 'Usage', text: '40 tokens' },
  ] });
  const agent = { tool: live.toolId, run: live.run, options: [], commands: [],
    requests: [
      { id: 'current', title: 'Edit file', input: '{"rawInput":"<script>"}', allow: true },
      { id: 'other', title: 'Bash', input: '{"subtype":"can_use_tool","input":{"command":"pwd"}}', allow: true },
      { id: 'access', title: 'Additional permissions', input: '{"method":"item/permissions/requestApproval","params":{"permissions":{"network":{"enabled":true}}}}', allow: true, forTurn: true },
      { id: 'patch', title: 'File changes', input: JSON.stringify({ method: 'item/fileChange/requestApproval', params: {
        changes: [{ path: '/x', kind: { type: 'add' }, diff: 'hello\nworld' }], threadId: 'private',
      } }), allow: true },
    ] };
  const { view, root } = fixture(t, { turns: [live], more: false, through: 4 },
    { turns: [], more: true, through: 4, agent }, { turns: [], more: true, through: 4 });
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-permission') === null);
  await view.refresh();
  assert.match(root.querySelector('.chat-plan')!.textContent!, /Read/);
  assert.ok(root.querySelector('.chat-meta') === null);
  assert.match(root.querySelector('.chat-added')!.textContent!, /new/);
  assert.ok(root.querySelector('.chat-permission script') === null);
  assert.equal(root.querySelector('.chat-permission pre')!.textContent, '<script>');
  assert.equal(root.querySelector('.chat-permission .primary')!.textContent, 'Allow once');
  const bash = root.querySelectorAll('.chat-permission')[1]!;
  assert.deepEqual(JSON.parse(bash.querySelector('pre')!.textContent!), { command: 'pwd' });
  assert.match(bash.querySelector('details')!.textContent!, /can_use_tool/);
  const requests = root.querySelectorAll('.chat-permission');
  assert.equal(requests[2]!.querySelector('.primary')!.textContent, 'Allow for this turn');
  assert.match(requests[2]!.querySelector('pre')!.textContent!, /network/);
  assert.equal(requests[3]!.querySelector('pre')!.textContent, 'add /x\nhello\nworld');
  await view.refresh();
  assert.ok(root.querySelector('.chat-permission') === null);
});

test('interrupted text stays before a follow-up and tool while running and after Stop', async t => {
  const live = chatTurn({ status: 'running', ended: '', result: false, reply: '', steps: [
    { kind: 'text', name: 'Partial', text: 'Tides rise' },
    { kind: 'text', name: 'User', message: { ...message, text: 'Run a command', confirmed: true } },
    call(1),
    { kind: 'text', name: 'Usage', text: '10 tokens' },
  ] });
  const stopped = { ...live, status: 'stopped', ended: at(2) };
  const { root, view } = fixture(t, { turns: [live], through: 1, more: false }, { turns: [stopped], through: 2, more: false });
  await Promise.resolve();
  const checkOrder = () => {
    assert.equal(root.querySelector('.chat-progress')?.textContent?.trim(), 'Tides rise');
    assert.ok(root.querySelector('.chat-progress + .chat-user + .chat-work'));
    assert.equal(root.querySelector('.chat-reply'), null);
  };
  checkOrder();
  assert.ok(root.querySelector('.chat-time-running'));
  await view.refresh();
  checkOrder();
  assert.ok(root.querySelector('.chat-work + .chat-stopped'));
});

test('a final reply replaces partial text and exposes the token breakdown and tool arguments', async t => {
  const partial = chatTurn({ ended: '', result: false, reply: '', steps: [
    { kind: 'text', name: 'Partial', text: '**First** <script>bad</script>' },
  ] });
  const done = chatTurn({ reply: '**First** and last.', steps: [
    { ...call(1, 2), text: '{"path":"<script>bad</script>"}', output: '[diff file]\n@@ -1 +1 @@\n-red\n+blue' },
    { kind: 'text', name: 'Usage', text: '15 tokens', output: '10 input · 5 output' },
  ] });
  const { root, view } = fixture(t, { turns: [partial], more: false, through: 1 }, { turns: [done], more: false, through: 2 });
  await Promise.resolve();
  assert.equal(root.querySelector('.chat-reply strong')?.textContent, 'First');
  assert.ok(root.querySelector('.chat-time-running, script') === null);
  await view.refresh();
  assert.equal(root.querySelectorAll('.chat-reply').length, 1);
  assert.match(root.querySelector('.chat-reply')!.textContent!, /First and last/);
  assert.ok(root.querySelector('script') === null);
  assert.match(root.querySelector('.chat-args')!.textContent!, /<script>/);
  assert.equal(root.querySelector('.chat-removed')?.textContent?.trim(), '-red');
  assert.equal(root.querySelector('.chat-added')?.textContent?.trim(), '+blue');
  assert.equal(root.querySelector('.chat-info')?.textContent, '15');
  assert.deepEqual([...root.querySelectorAll('.chat-details dd')].map(el => el.textContent),
    ['Codex', '9 s', '15', '10', '5']);
});

test('the summary shows only the count and Details keeps exact usage for print and ACP turns', async t => {
  const cases = [
    ['12.4k', '12.4k turn tokens', '12400 tokens · 24000000 thread tokens', '12000 input · 400 output · 100 cache read · 30 reasoning',
      ['Turn tokens', '12,400', 'Input', '12,000', 'Output', '400', 'Cache read', '100', 'Reasoning', '30', 'Thread tokens', '24,000,000']],
    ['', null, '12400 thread tokens', '12000 input · 400 output · 100 cache read · 30 reasoning',
      ['Thread tokens', '12,400', 'Input', '12,000', 'Output', '400', 'Cache read', '100', 'Reasoning', '30']],
    ['99', '99 turn tokens', '99 tokens · $0.001 estimated', '79 input · 20 output',
      ['Turn tokens', '99', 'Input', '79', 'Output', '20', 'Cost', '$0.001 estimated']],
    ['1.2k', '1.2k turn tokens', '1234 tokens (1200 input, 34 output) · 3000 of 10000 context tokens', '',
      ['Turn tokens', '1,234', 'Input', '1,200', 'Output', '34', 'Context tokens', '3,000 of 10,000']],
    ['3k', '3k context tokens', '3000 of 10000 context tokens', '', ['Context tokens', '3,000 of 10,000']],
    ['1', '1 turn token', '1 tokens', '', ['Turn tokens', '1']],
  ] as const;
  const turns = cases.map(([, , text, output], i) => chatTurn({ ...turn(i + 1), durationMs: 0,
    steps: [{ kind: 'text', name: 'Usage', text, output }] }));
  const { root } = fixture(t, { turns, through: turns.length, more: false });
  await Promise.resolve();
  assert.ok(root.querySelector('.chat-work, .chat-progress') === null);
  const buttons = root.querySelectorAll<HTMLButtonElement>('.chat-info');
  assert.equal(buttons.length, cases.length);
  for (const [i, button] of buttons.entries()) {
    const [count, description, , , fields] = cases[i]!;
    assert.equal(button.textContent, count);
    assert.equal(button.getAttribute('aria-description'), description);
    assert.equal(button.getAttribute('aria-label'), 'Details');
    button.click();
    const visible = root.querySelectorAll('.chat-details:not([hidden])');
    assert.equal(visible.length, 1);
    assert.deepEqual([...visible[0]!.children].map(el => el.textContent), ['Tool', 'Codex', ...fields]);
  }
});

test('Claude Code and wrappers show thread cost with or without a thread count', async t => {
  const turns = ['', ' · 23450 thread tokens'].map((suffix, i) => chatTurn({
    ...turn(i + 1), durationMs: 0,
    ...(i ? { tool: 'Wrapper', toolType: 'demo/wrapper', toolId: 'plugin-wrapper' }
      : { tool: 'Claude Code', toolType: 'claude', toolId: 'builtin-claude' }),
    steps: [{ kind: 'text', name: 'Usage', text: '1450 tokens · thread cost $0.012 reported' + suffix,
      output: '1400 input · 50 output · 120 cache write' }],
  }));
  const { root } = fixture(t, { turns, through: 2, more: false });
  await Promise.resolve();
  const details = root.querySelectorAll('.chat-details');
  assert.equal(details.length, 2);
  for (const [i, panel] of details.entries()) {
    assert.deepEqual([...panel.children].map(el => el.textContent), [
      'Tool', i ? 'Wrapper' : 'Claude Code', 'Turn tokens', '1,450', 'Input', '1,400', 'Output', '50', 'Cache write', '120',
      ...(i ? ['Thread tokens', '23,450'] : []), 'Thread cost', '$0.012 reported',
    ]);
    assert.deepEqual([...panel.querySelectorAll('.chat-total')].map(el => el.textContent),
      ['Turn tokens', i ? 'Thread tokens' : 'Thread cost']);
  }
});
