import { transport, ConnectionError } from './protocol.js';
import { mountPage, node } from './test/page.js';
import type { RequestFor } from './gen/api.js';
import type { ServerMessage, Draft, ComposerState, Attachment } from './protocol.js';
import { test, type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { Composer, extraHeight, handoffRest, withHandoff } from './composer.js';
import { operationPrompt, searchPrompt } from './context-prompts.js';
import { VERSION } from './protocol.js';

const server = { pid: 1, executable: '', protocol: VERSION, instance: 'fixture', dataDir: '/fixture', port: 1234 };
const settle = async () => { for (let turn = 0; turn < 4; turn++) await new Promise(resolve => setTimeout(resolve, 2)); };

type Host = Partial<ConstructorParameters<typeof Composer>[0]>;
type Nodes = Awaited<ReturnType<typeof fixture>>['nodes'];

function submit(nodes: Nodes): Promise<void> {
  return nodes['composer-submit'].onclick!.call(nodes['composer-submit'], new window.PointerEvent('click'));
}

function paste(nodes: Nodes, files: File[]) {
  const data = new window.DataTransfer();
  for (const file of files) data.items.add(file);
  return !nodes.composer.dispatchEvent(new window.ClipboardEvent('paste', { clipboardData: data, cancelable: true }));
}

// The fixture saves each draft with the next revision. writeInput simulates the
// terminal connection. The caller can delay a save, fail it, or push another edit.
async function fixture(t: TestContext, writeInput: () => Promise<void>, host: Host = {}) {
  mountPage();
  const nodes = {
    composer: node('composer'),
    'composer-attach': node<HTMLButtonElement>('composer-attach'),
    'composer-files': node('composer-files'),
    'composer-help': node('composer-help'),
    'composer-review': node<HTMLButtonElement>('composer-review'),
    'composer-status': node('composer-status'),
    'composer-send-now': node<HTMLButtonElement>('composer-send-now'),
    'composer-submit': node<HTMLButtonElement>('composer-submit'),
    'composer-submit-label': node('composer-submit-label'),
    'composer-text': node<HTMLTextAreaElement>('composer-text'),
  };
  let revision = 0;
  const saved: Draft[] = [], sockets: Socket[] = [];
  const steers: RequestFor<'chat-steer'>[] = [];
  const queue: RequestFor<'chat-queue'>[] = [];
  let newer: ComposerState | undefined;
  let files: Attachment[] = [];
  let rejection: ComposerState | null = null; // The reply to the next save, when the server rejects it.
  let failure = ''; // The error of the next save, when it fails.
  let gate: (() => void)[] | null = null; // The saves that wait for release, when the test delays them.
  let uploadsHeld = false; // True when the server does not reply to an upload.
  type Upload = { signal: AbortSignal; progress(received: number): void; resolve(result: Attachment): void };
  const uploads: Upload[] = [];
  class Socket {
    operation = '';
    onmessage!: (message: ServerMessage) => void;
    onclose!: () => void;
    readyState = 1;
    bufferedAmount = 0;
    constructor() { sockets.push(this); queueMicrotask(() => this.onmessage({ type: 'server', server })); }
    reply(message: ServerMessage) { queueMicrotask(() => { if (this.readyState === 1) this.onmessage(message); }); }
    send({ request }: { request?: { operation: string; session: string } }) {
      if (!request) return;
      this.operation = request.operation;
      const empty = { revision, text: '', attachments: [], pending: false };
      this.reply({ type: 'draft', session: request.session, composer: { draft: empty, attachments: [] } });
    }
    close() { this.readyState = 3; }
    // The connection ends without a close from this page.
    drop() { this.readyState = 3; this.onclose(); }
  }
  t.mock.method(transport, 'upload', (_: unknown, _session: string, file: File, signal: AbortSignal, progress: Upload['progress']) =>
    new Promise<Attachment>((resolve, reject) => {
      uploads.push({ signal, progress, resolve });
      signal.addEventListener('abort', () => reject(new DOMException('The upload was aborted.', 'AbortError')));
      if (!uploadsHeld) resolve({ id: uploads.length, name: file.name, mediaType: file.type, size: file.size, path: `/fixture/${file.name}` });
    }));
  t.mock.method(transport, 'unary', (_: unknown, request: RequestFor<'composer-draft' | 'chat-queue' | 'chat-steer'>) => new Promise<unknown>((resolve, reject) => {
      const save = () => {
        if (failure) {
          reject(new ConnectionError(failure, false, true));
          failure = '';
          return;
        }
        if (rejection) {
          resolve({ ...rejection, rejected: true });
          revision = rejection.draft.revision;
          rejection = null;
          return;
        }
        if (request.operation === 'chat-steer') {
          steers.push(request);
          resolve({ draft: { revision: ++revision, text: '', attachments: [], pending: false }, attachments: [] });
          return;
        }
        if (request.operation === 'chat-queue') {
          queue.push(request);
          const draft = { ...saved.at(-1)!, revision: ++revision };
          resolve({ draft, attachments: [], queued: request.queued });
          return;
        }
        if (newer) {
          if (!request.draft) {
            resolve(newer);
            revision = newer.draft.revision;
            files = newer.attachments;
            newer = undefined;
            return;
          }
          if (request.latest) {
            reject(new ConnectionError('the draft has a later revision', false, true));
            return;
          }
        }
        const draft = { ...request.draft!, revision: ++revision };
        saved.push(draft);
        resolve({ draft, attachments: files });
      };
      if (gate) gate.push(save);
      else save();
  }));
  const originalView = transport.View;
  Object.assign(transport, { View: Socket });
  t.after(() => { transport.View = originalView; });
  let reports = 0;
  const writes: string[] = [];
  const peer = { active: true, writeInput: (_data: Uint8Array, id = '') => { writes.push(id); return writeInput(); } };
  const composer = new Composer({ server: () => server, peer: () => peer, bracketed: () => true, action: work => work(), sent: () => { reports++; }, ...host });
  await composer.select('one');
  t.after(() => composer.select(''));
  composer.controls(false, true);
  const send = async (text: string) => {
    nodes['composer-text'].value = text;
    nodes['composer-text'].dispatchEvent(new window.Event('input'));
    await submit(nodes);
    await settle();
  };
  const watch = () => [...sockets].reverse().find(socket => socket.operation === 'composer-watch')!;
  // advance adds draft revisions that another view saved.
  return { composer, nodes, saved, writes, send, watch, queue, steers, reports: () => reports, advance: (count: number) => { revision += count; },
    changeBeforeSave: (state: ComposerState) => { newer = state; },
    reject: (state: ComposerState) => { rejection = state; }, fail: (text: string) => { failure = text; },
    uploads, holdUploads: () => { uploadsHeld = true; },
    // delay holds each save until release. release sends the replies of the held saves.
    delay: () => { gate = []; },
    release: () => { const held = gate ?? []; gate = null; for (const save of held) save(); } };
}

test('the extra height of the editor counts lines of text, attached files, and lines of the action row', () => {
  const lowest = { text: 21, line: 21, files: 0, gap: 6, row: 30.5, controls: 30.5 };
  assert.equal(extraHeight(lowest), 0);
  assert.equal(extraHeight({ ...lowest, text: 63 }), 42);
  assert.equal(extraHeight({ ...lowest, files: 28 }), 34);
  // A status of two lines or the higher button of a pending draft, then an action row
  // that wraps.
  assert.equal(extraHeight({ ...lowest, row: 33 }), 2.5);
  assert.equal(extraHeight({ ...lowest, row: 69 }), 38.5);
  assert.equal(extraHeight({ ...lowest, text: 42, files: 28, row: 33 }), 57.5);
  // A hidden editor has no height.
  assert.equal(extraHeight({ text: 0, line: 21, files: 0, gap: 6, row: 0, controls: 0 }), 0);
});

test('a send with a receipt reports one sent message after the draft is clear', async t => {
  const { nodes, saved, writes, send, reports } = await fixture(t, () => Promise.resolve());
  await send('Run the tests.');
  assert.deepEqual(saved.map(draft => [draft.text, draft.pending]), [['Run the tests.', false], ['Run the tests.', true], ['', false]]);
  assert.deepEqual(writes, ['draft-2'], 'the input ID names the pending revision');
  assert.equal(reports(), 1);
  assert.equal(nodes['composer-text'].value, '');
  assert.equal(nodes['composer-review'].hidden, true);
});

test('a send with a lost receipt keeps the pending draft and still reports the message', async t => {
  const { nodes, saved, send, reports } = await fixture(t, () => Promise.reject(new Error('Input delivery was not confirmed.')));
  await send('Run the tests.');
  // The archive has the pending revision. The list then shows the message as not confirmed.
  assert.deepEqual(saved.map(draft => [draft.text, draft.pending]), [['Run the tests.', false], ['Run the tests.', true]]);
  assert.equal(reports(), 1);
  assert.equal(nodes['composer-text'].value, 'Run the tests.');
  assert.equal(nodes['composer-review'].hidden, false, 'the user must check the terminal and unlock the draft');
  assert.equal(nodes['composer-status'].textContent, 'Input delivery was not confirmed.');
});

test('a message that the editor rejects before the pending save reports nothing', async t => {
  const { saved, writes, send, reports } = await fixture(t, () => Promise.resolve());
  await send('one\x07two');
  assert.deepEqual(saved.map(draft => draft.pending), [false]);
  assert.deepEqual(writes, []);
  assert.equal(reports(), 0);
});

// The draft of a send from another view: a clear draft with a newer revision.
const pushed = (revision: number, text = ''): Extract<ServerMessage, { type: 'draft' }> => ({ type: 'draft', session: 'one', composer: { draft: { revision, text, attachments: [], pending: false }, attachments: [] } });

test('expanding a long chat message keeps the text and selection', async t => {
  const { nodes, composer } = await fixture(t, () => Promise.resolve());
  node('session-view').classList.add('chat-mode');
  const text = nodes['composer-text'], button = node<HTMLButtonElement>('chat-expand');
  Object.defineProperty(text, 'clientHeight', { value: 72 });
  Object.defineProperty(text, 'scrollHeight', { get: () => text.value.length * 2 });
  text.value = 'Long message. '.repeat(10);
  text.dispatchEvent(new window.Event('input'));
  text.setSelectionRange(3, 9);
  assert.ok(!button.hidden);
  for (const open of [true, false]) {
    button.click();
    assert.equal(button.getAttribute('aria-expanded'), String(open));
    assert.equal(nodes.composer.classList.contains('expanded'), open);
    assert.deepEqual([text.selectionStart, text.selectionEnd], [3, 9]);
    assert.equal(text.value, 'Long message. '.repeat(10));
  }
  text.value = 'Short';
  text.dispatchEvent(new window.Event('input'));
  assert.ok(button.hidden);
  await composer.flush();
});

test('without field-sizing the draft measures wrapped text on load, edit and deletion', async t => {
  const { composer, nodes } = await fixture(t, () => Promise.resolve());
  node('draft-editor').append(nodes.composer);
  Object.defineProperty(window, 'CSS', { configurable: true, value: { supports: () => false } });
  const text = nodes['composer-text'];
  const height = () => text.style.getPropertyValue('--draft-text-height');
  let measured = 140;
  Object.defineProperty(text, 'scrollHeight', { get: () => {
    assert.equal(height(), '', 'measure without the previous height');
    return measured;
  } });
  await composer.select('two', pushed(3, 'Saved message').composer);
  assert.equal(height(), '140px');
  for (const size of [210, 105]) {
    measured = size;
    text.value = size === 210 ? 'A longer message that wraps.' : 'Short';
    text.dispatchEvent(new window.Event('input'));
    assert.equal(height(), `${size}px`);
  }
  await composer.flush();
});

test('a draft opens with its saved text and accepts only newer updates from the watch', async t => {
  const { composer, nodes, watch } = await fixture(t, () => Promise.resolve());
  const text = nodes['composer-text'];
  await composer.select('two', pushed(3, 'Saved message').composer);
  assert.equal(text.value, 'Saved message');
  await settle();
  assert.equal(text.value, 'Saved message');
  await composer.select('three', pushed(4, 'Canceled open').composer, () => false);
  assert.equal(composer.holds('two'), true);
  watch().reply({ ...pushed(5, 'Later edit'), session: 'two' });
  await settle();
  assert.equal(text.value, 'Later edit');
});

test('the draft keeps the first chat message until the start request finishes', async t => {
  let finish!: () => void;
  const { composer, nodes, watch } = await fixture(t, () => Promise.resolve(), {
    draft: () => ({ ready: true, delivery: 'argument', label: 'Start chat', target: 'the session', chat: 'start' }),
    start: () => new Promise<void>(resolve => { finish = resolve; }),
  });
  composer.controls(false, false);
  watch().reply(pushed(1, 'First message'));
  await settle();
  const started = submit(nodes);
  await settle();
  watch().reply(pushed(2));
  await settle();
  assert.equal(nodes['composer-text'].value, 'First message');
  assert.equal(nodes['composer-submit-label'].textContent, 'Starting…');
  assert.equal(nodes['composer-submit'].disabled, true);
  finish();
  await started;
  assert.equal(nodes['composer-text'].value, '');
  assert.equal(nodes['composer-submit-label'].textContent, 'Start chat');
});

test('a newer draft from a connected watch reports a possible send from another view', async t => {
  const { nodes, watch, reports } = await fixture(t, () => Promise.resolve());
  // The server keeps only the latest draft for a slow view. After a send from another
  // view, this view can get only the clear draft, without the pending draft before it.
  watch().reply(pushed(7));
  await settle();
  assert.equal(reports(), 1);
  // A draft that this view already has reports nothing.
  watch().reply(pushed(7));
  await settle();
  assert.equal(reports(), 1);
  // This view has an edit that is not saved yet. It keeps the edit and still reports.
  nodes['composer-text'].value = 'my edit';
  nodes['composer-text'].dispatchEvent(new window.Event('input'));
  watch().reply(pushed(9, 'their next draft'));
  await settle();
  assert.equal(reports(), 2);
  assert.equal(nodes['composer-text'].value, 'my edit');
  // Wait for the save of the edit, so that the test ends with no open request.
  await new Promise(resolve => setTimeout(resolve, 450));
  await settle();
});

test('a draft watch that connects again reports a newer draft, and no report without one', async t => {
  const { watch, reports, advance } = await fixture(t, () => Promise.resolve());
  const first = watch();
  first.drop();
  await new Promise(resolve => setTimeout(resolve, 650));
  await settle();
  assert.notEqual(watch(), first, 'the watch connected again');
  assert.equal(reports(), 0, 'the draft has the same revision, so no view sent a message');
  // Another view sent a message while this watch was offline.
  const second = watch();
  second.drop();
  advance(2);
  await new Promise(resolve => setTimeout(resolve, 1200));
  await settle();
  assert.notEqual(watch(), second);
  assert.equal(reports(), 1);
});

test('a save that the server rejects reports the send from another view', async t => {
  const { nodes, watch, reports, reject } = await fixture(t, () => Promise.resolve());
  // Another view sent a message. The server rejects the save of this view and returns
  // the latest draft, which is clear.
  reject({ draft: { revision: 3, text: '', attachments: [], pending: false }, attachments: [] });
  nodes['composer-text'].value = 'my edit';
  nodes['composer-text'].dispatchEvent(new window.Event('input'));
  await new Promise(resolve => setTimeout(resolve, 450));
  await settle();
  assert.equal(nodes['composer-status'].textContent, 'A message was sent from another view. Your last edit here was not saved.');
  assert.equal(nodes['composer-text'].value, '');
  assert.equal(reports(), 1);
  // The watch gives the same draft. This view has it, so it reports nothing more.
  watch().reply(pushed(3));
  await settle();
  assert.equal(reports(), 1);
});

// type enters text, as the keyboard does, and puts the cursor or selection at start to end.
function type(nodes: Nodes, text: string, start = text.length, end = start) {
  nodes['composer-text'].value = text;
  nodes['composer-text'].setSelectionRange(start, end);
  nodes['composer-text'].dispatchEvent(new window.Event('input'));
}

test('a prompt goes in at the cursor or in place of the selection, and the draft keeps its other text', async t => {
  const { composer, nodes, saved } = await fixture(t, () => Promise.resolve());
  // happy-dom computes the end from the full value instead of the inserted text.
  const field = nodes['composer-text'];
  const replace = field.setRangeText.bind(field);
  field.setRangeText = (text: string, start: number = 0, end: number = 0, selection: SelectionMode = 'preserve') => {
    replace(text, start, end, selection);
    if (selection === 'end') field.setSelectionRange(start + text.length, start + text.length);
  };
  type(nodes, 'Review PR  now', 10);
  assert.equal(composer.insert('#108'), undefined);
  assert.equal(nodes['composer-text'].value, 'Review PR #108 now');
  assert.equal(nodes['composer-text'].selectionStart, 14, 'the cursor goes after the text');
  nodes['composer-text'].setSelectionRange(0, 6);
  assert.equal(composer.insert('Check'), undefined);
  assert.equal(nodes['composer-text'].value, 'Check PR #108 now');
  await composer.flush();
  assert.equal(saved.at(-1)!.text, 'Check PR #108 now');
  assert.equal(saved.at(-1)!.pending, false);
});

test('the browser command inserts the text when it can, so that the edit keeps its undo', async t => {
  const { composer, nodes, saved } = await fixture(t, () => Promise.resolve());
  const commands: string[] = [];
  document.execCommand = (command, _ui, text = '') => {
    commands.push(command);
    const editor = nodes['composer-text'];
    editor.setRangeText(text, editor.selectionStart, editor.selectionEnd);
    editor.dispatchEvent(new window.Event('input'));
    return true;
  };
  type(nodes, 'Handoff:\n', 9);
  assert.equal(composer.insert('Continue the work.'), undefined);
  assert.deepEqual(commands, ['insertText']);
  await composer.flush();
  assert.equal(saved.at(-1)!.text, 'Handoff:\nContinue the work.');
});

test('the browser command runs only when the editor has the focus', async t => {
  const { composer, nodes, saved } = await fixture(t, () => Promise.resolve());
  const commands: string[] = [];
  document.execCommand = command => { commands.push(command); return true; };
  // A modal dialog keeps the focus, so the focus of the editor does not move.
  const dialog = node('settings-open');
  nodes['composer-text'].focus = () => { dialog.focus(); };
  type(nodes, 'before AFTER', 7, 12);
  assert.equal(composer.insert('handoff'), undefined);
  assert.deepEqual(commands, [], 'the command would write to the dialog');
  assert.equal(nodes['composer-text'].value, 'before handoff');
  await composer.flush();
  assert.equal(saved.at(-1)!.text, 'before handoff');
});

test('no prompt goes in while a send may have reached the terminal', async t => {
  const { composer, nodes, send } = await fixture(t, () => Promise.reject(new Error('Input delivery was not confirmed.')));
  await send('Run the tests.');
  assert.match(composer.insertBlocked() ?? '', /unlock the draft/);
  assert.match(composer.insert('more') ?? '', /unlock the draft/);
  assert.equal(nodes['composer-text'].value, 'Run the tests.');
  // I checked the terminal unlocks the draft. Then a prompt goes in after the text.
  nodes['composer-review'].click();
  assert.equal(composer.insertBlocked(), undefined);
  nodes['composer-text'].setSelectionRange(14, 14);
  assert.equal(composer.insert(' Then push.'), undefined);
  assert.equal(nodes['composer-text'].value, 'Run the tests. Then push.');
  await composer.flush();
});

test('the text stays on while an action of the view runs, and Send and the files wait', async t => {
  const { composer, nodes, saved } = await fixture(t, () => Promise.resolve());
  const text = nodes['composer-text'];
  text.value = 'Write during the start.';
  text.dispatchEvent(new window.Event('input'));
  assert.equal(nodes['composer-submit'].disabled, false);
  // An action starts, such as a session start. The terminal is not attached yet.
  composer.controls(true, false);
  assert.equal(text.disabled, false);
  assert.equal(nodes['composer-submit'].disabled, true);
  assert.equal(nodes['composer-attach'].disabled, true);
  // A typed edit and a prompt go in, and they save as a draft.
  text.value += ' More.';
  text.dispatchEvent(new window.Event('input'));
  assert.equal(composer.insertBlocked(), undefined);
  text.setSelectionRange(text.value.length, text.value.length);
  assert.equal(composer.insert(' Then push.'), undefined);
  await composer.flush();
  assert.equal(saved.at(-1)!.text, 'Write during the start. More. Then push.');
  // A pasted file does not start a second action. A note tells why.
  const kept = paste(nodes, [new window.File(['a'], 'screen.png')]);
  assert.equal(kept, true);
  assert.equal(nodes['composer-status'].textContent, 'Wait for the current action to finish.');
  // The action ends with an attached terminal.
  composer.controls(false, true);
  assert.equal(nodes['composer-submit'].disabled, false);
  assert.equal(nodes['composer-attach'].disabled, false);
});

test('the editor holds the draft of its session while its draft watch is connected', async t => {
  const { composer, nodes, watch } = await fixture(t, () => Promise.resolve());
  assert.equal(composer.holds('one'), true);
  assert.equal(composer.holds('two'), false);
  assert.equal(composer.holds(''), false);
  // A view that opens another terminal of the session asks first, and then loads nothing.
  // So the text and the focus stay.
  nodes['composer-text'].focus();
  assert.equal(composer.focused, true);
  // After a lost watch, the next open loads the draft again.
  const first = watch();
  first.drop();
  await settle();
  assert.equal(composer.holds('one'), false);
  await new Promise(resolve => setTimeout(resolve, 650));
  await settle();
  assert.notEqual(watch(), first, 'the watch connected again');
  assert.equal(composer.holds('one'), true);
  await composer.select('');
  assert.equal(composer.holds('one'), false);
});

test('the text is off from the start of a send, so a later edit is not part of the message', async t => {
  const { composer, nodes, saved, writes, delay, release } = await fixture(t, () => Promise.resolve());
  const text = nodes['composer-text'];
  text.value = 'First message.';
  text.dispatchEvent(new window.Event('input'));
  // The first save of the send waits. The user cannot write the next message into it.
  delay();
  const sent = submit(nodes);
  await settle();
  assert.equal(text.disabled, true);
  assert.match(composer.insertBlocked() ?? '', /Wait for the current action/);
  assert.match(composer.insert(' Next draft.') ?? '', /Wait for the current action/);
  assert.equal(text.value, 'First message.');
  release();
  await sent;
  await settle();
  assert.equal(saved.find(draft => draft.pending)!.text, 'First message.');
  assert.equal(writes.length, 1);
  assert.equal(text.value, '');
  assert.equal(text.disabled, false);
  assert.equal(composer.insertBlocked(), undefined);
});

test('a send whose first save fails turns the text on again, with its draft', async t => {
  const { composer, nodes, saved, writes, delay, release, fail } = await fixture(t, () => Promise.resolve());
  const text = nodes['composer-text'];
  text.value = 'First message.';
  text.dispatchEvent(new window.Event('input'));
  delay();
  fail('The archive is not available.');
  const sent = submit(nodes);
  await settle();
  assert.equal(text.disabled, true);
  release();
  await sent;
  await settle();
  assert.equal(writes.length, 0);
  assert.equal(text.disabled, false);
  assert.equal(text.value, 'First message.');
  assert.equal(composer.insertBlocked(), undefined);
  assert.match(nodes['composer-status'].textContent, /The archive is not available/);
  // The next save has the draft.
  await composer.flush();
  assert.equal(saved.at(-1)!.text, 'First message.');
  assert.equal(saved.at(-1)!.pending, false);
});

test('the editor rejects an oversized file before uploading any file in the selection', async t => {
  const { nodes, uploads } = await fixture(t, () => Promise.resolve());
  const large = new window.File([], 'recording.mov');
  Object.defineProperty(large, 'size', { value: 128 * 1024 * 1024 + 1 });
  paste(nodes, [new window.File(['abc'], 'photo.jpg'), large]);
  await settle();
  assert.equal(uploads.length, 0);
  assert.match(nodes['composer-status'].textContent!, /128 MiB/);
  assert.equal(nodes['composer-attach'].disabled, false);
});

test('the remove button of a new file is off until its upload ends', async t => {
  const { nodes, saved, delay, release } = await fixture(t, () => Promise.resolve());
  // The save of the attachment reference waits, so the upload still runs.
  delay();
  const file = new window.File(['abc'], 'screen.png', { type: 'image/png' });
  paste(nodes, [file]);
  for (let turn = 0; turn < 5; turn++) await settle();
  const remove = () => nodes['composer-files'].querySelectorAll('button');
  assert.equal(remove().length, 1, 'the file shows before its reference is saved');
  assert.equal(nodes['composer-attach'].disabled, true);
  assert.equal(remove()[0]!.disabled, true);
  release();
  for (let turn = 0; turn < 5; turn++) await settle();
  assert.deepEqual(saved.at(-1)!.attachments, [1]);
  assert.equal(nodes['composer-attach'].disabled, false);
  assert.equal(remove()[0]!.disabled, false);
});

test('an upload is not an action of the page, and the open of another session stops it', async t => {
  let actions = 0;
  const { composer, nodes, uploads, holdUploads } = await fixture(t, () => Promise.resolve(), { action: work => { actions++; return work(); } });
  holdUploads();
  const text = nodes['composer-text'];
  text.value = 'Look at this photo.';
  text.dispatchEvent(new window.Event('input'));
  assert.equal(nodes['composer-submit'].disabled, false);
  const file = new window.File(['abc'], 'photo.jpg', { type: 'image/jpeg' });
  paste(nodes, [file]);
  for (let turn = 0; turn < 5; turn++) await settle();
  // Only the editor waits for the upload. The text stays on.
  assert.equal(actions, 0);
  assert.equal(uploads.length, 1);
  const progress = () => nodes['composer-files'].querySelector('progress');
  assert.equal(progress()?.getAttribute('aria-label'), 'Uploading photo.jpg');
  assert.equal(progress()?.value, 0);
  uploads[0]!.progress(1);
  assert.equal(progress()?.value, 33);
  assert.match(nodes['composer-files'].textContent!, /33%/);
  assert.equal(nodes['composer-submit'].disabled, true);
  assert.equal(nodes['composer-attach'].disabled, true);
  assert.equal(text.disabled, false);
  // A second file waits for the end of the upload.
  paste(nodes, [file]);
  assert.equal(nodes['composer-status'].textContent, 'Wait for the current action to finish.');
  assert.equal(uploads.length, 1);
  // A save during the upload keeps the upload status.
  text.value = 'Look at this photo. It is from today.';
  text.dispatchEvent(new window.Event('input'));
  await composer.flush();
  assert.equal(progress()?.value, 33);
  uploads[0]!.progress(3);
  assert.match(nodes['composer-files'].textContent!, /Saving…/);
  assert.equal(nodes['composer-files'].querySelector('button')!.disabled, true);
  assert.equal(nodes['composer-submit'].disabled, true);
  uploads[0]!.resolve({ id: 1, name: 'photo.jpg', mediaType: file.type, size: file.size, path: '/fixture/photo.jpg' });
  for (let turn = 0; turn < 5; turn++) await settle();
  await composer.flush();
  assert.equal(nodes['composer-status'].textContent, 'Draft saved');
  assert.equal(nodes['composer-attach'].disabled, false);
  paste(nodes, [file]);
  for (let turn = 0; turn < 5; turn++) await settle();
  assert.equal(uploads.length, 2);
  await composer.select('two');
  await settle();
  uploads[1]!.progress(2);
  assert.ok(progress() === null);
  assert.equal(uploads[1]!.signal.aborted, true, 'the open of another session stops the upload');
  assert.equal(nodes['composer-attach'].disabled, false);
  assert.doesNotMatch(nodes['composer-status'].textContent, /canceled/i);
});

test('canceling a file preserves edits and other attachments and continues the selection', async t => {
  const { composer, nodes, saved, uploads, holdUploads } = await fixture(t, () => Promise.resolve());
  holdUploads();
  const files = nodes['composer-files'];
  const revealed: string[] = [];
  t.mock.method(window.HTMLElement.prototype, 'scrollIntoView', function (this: HTMLElement) {
    if (this.classList.contains('uploading')) revealed.push(this.title);
  });
  paste(nodes, ['first', 'second', 'third'].map(name => new window.File(['abc'], name)));
  await settle();
  assert.deepEqual(revealed, ['first']);
  uploads[0]!.resolve({ id: 1, name: 'first', mediaType: '', size: 3, path: '/fixture/first' });
  await settle();
  uploads[1]!.progress(1);
  assert.deepEqual(revealed, ['first', 'second'], 'progress updates preserve manual scrolling');
  const text = nodes['composer-text'];
  text.value = 'Keep this edit';
  text.dispatchEvent(new window.Event('input'));
  await composer.flush();
  const cancel = files.querySelector('button[aria-label="Cancel upload of second"]') as HTMLButtonElement;
  assert.equal(cancel.disabled, false);
  assert.equal(files.querySelector('button')!.disabled, true, 'the previous attachment stays locked');
  cancel.click();
  await settle();
  assert.equal(uploads[1]!.signal.aborted, true);
  assert.equal(uploads.length, 3);
  assert.deepEqual(revealed, ['first', 'second', 'third']);
  uploads[1]!.progress(2);
  assert.equal(files.querySelector('progress')?.value, 0, 'ignore late progress from the canceled file');
  assert.doesNotMatch(files.textContent!, /second/);
  uploads[2]!.resolve({ id: 3, name: 'third', mediaType: '', size: 3, path: '/fixture/third' });
  await settle();
  assert.equal(text.value, 'Keep this edit');
  assert.equal(saved.at(-1)!.text, text.value);
  assert.deepEqual(saved.at(-1)!.attachments, [1, 3]);
  assert.equal(nodes['composer-submit'].disabled, false);
});

test('canceling the last upload restores the controls without a draft change or an error', async t => {
  const { nodes, uploads, saved, holdUploads } = await fixture(t, () => Promise.resolve());
  holdUploads();
  paste(nodes, [new window.File(['abc'], 'recording.mov')]);
  await settle();
  nodes['composer-files'].querySelector('button')!.click();
  await settle();
  assert.equal(uploads[0]!.signal.aborted, true);
  assert.equal(nodes['composer-files'].textContent, '');
  assert.equal(nodes['composer-status'].textContent, 'Draft saved');
  assert.equal(nodes['composer-attach'].disabled, false);
  assert.equal(saved.length, 0);
});

test('the open of another session during a save between two files stops the upload', async t => {
  const { composer, nodes, uploads, delay, release } = await fixture(t, () => Promise.resolve());
  const file = (name: string) => new window.File(['abc'], name, { type: 'image/jpeg' });
  delay();
  paste(nodes, [file('a.jpg'), file('b.jpg')]);
  for (let turn = 0; turn < 5; turn++) await settle();
  // The save of the first file waits, so the second file has not started.
  assert.equal(uploads.length, 1);
  const selected = composer.select('two');
  release();
  await selected;
  for (let turn = 0; turn < 5; turn++) await settle();
  assert.equal(uploads.length, 1, 'the second file does not start');
  assert.equal(nodes['composer-status'].textContent, 'Draft saved');
  assert.equal(nodes['composer-attach'].disabled, false);
});

// draftHost is the draft form of a session that did not start. starts gets the draft
// revision of each start, or zero for a start without a message. The form closes at the
// start, as the app does.
function draftHost(delivery: 'argument' | 'manual') {
  const starts: number[] = [];
  const form = { open: true };
  return { starts, form, host: {
    draft: () => form.open ? { ready: true, delivery, label: 'Start terminal', target: 'the session' } : null,
    start: async (message: number) => { starts.push(message); form.open = false; },
  } };
}

test('Next opens draft options without starting a session or sending the message', async t => {
  const { starts, host } = draftHost('argument');
  let writing = true;
  const { composer, nodes, writes } = await fixture(t, () => Promise.resolve(), {
    ...host,
    draft: () => writing
      ? { label: 'Next', ready: true, target: 'session options', delivery: 'manual', next: () => { writing = false; } }
      : host.draft(),
  });
  composer.controls(false, false);
  assert.equal(nodes['composer-submit-label'].textContent, 'Next');
  assert.equal(nodes['composer-submit'].disabled, false);
  await submit(nodes);
  composer.controls();
  assert.equal(nodes['composer-submit-label'].textContent, 'Start terminal');
  assert.deepEqual([starts, writes], [[], []]);
});

test('on a draft, the button and the shortcut start the session, also without a message', async t => {
  const { starts, form, host } = draftHost('argument');
  const { composer, nodes, saved } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  assert.equal(nodes['composer-submit-label'].textContent, 'Start terminal');
  assert.equal(nodes['composer-submit'].disabled, false);
  // A screen reader hears what the shortcut does on a draft.
  assert.equal(nodes['composer-help'].textContent, 'Enter adds a line. Command+Enter or Ctrl+Enter starts the session.');
  await submit(nodes);
  assert.deepEqual([starts, saved.length], [[0], 0]);
  form.open = false;
  composer.controls(false, true);
  assert.equal(nodes['composer-submit-label'].textContent, 'Send');
  assert.equal(nodes['composer-help'].textContent, 'Enter adds a line. Command+Enter or Ctrl+Enter sends the message.');
});

test('a start passes the saved revision of the message, and the text is off from the click', async t => {
  const { starts, host } = draftHost('argument');
  const { composer, nodes, saved, watch, advance, delay, release, reports } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  const text = nodes['composer-text'];
  text.value = 'Original text';
  text.dispatchEvent(new window.Event('input'));
  // The save of the start waits. Another view saves its draft in that time.
  delay();
  const started = submit(nodes);
  await settle();
  assert.equal(text.disabled, true);
  assert.match(composer.insertBlocked() ?? '', /Wait for the current action/);
  advance(9);
  watch().reply(pushed(9, 'Second tab text'));
  await settle();
  // The draft of the other view does not replace the message of this start.
  assert.equal(text.value, 'Original text');
  release();
  await started;
  await settle();
  assert.equal(saved.at(-1)!.text, 'Original text');
  assert.deepEqual(starts, [saved.at(-1)!.revision]);
  assert.equal(text.disabled, false);
  assert.equal(reports() > 0, true);
});

test('a send from another view during the save of a start stops the start', async t => {
  const { starts, host } = draftHost('argument');
  const { composer, nodes, reject } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  const text = nodes['composer-text'];
  text.value = 'Original text';
  text.dispatchEvent(new window.Event('input'));
  // Another view sent a message. The server rejects the save of this start and returns
  // the pending draft of that send.
  reject({ draft: { revision: 5, text: 'Their message', attachments: [], pending: true }, attachments: [] });
  await submit(nodes);
  await settle();
  assert.deepEqual(starts, []);
  assert.equal(text.value, 'Their message');
  assert.equal(nodes['composer-status'].textContent, 'A message was sent from another view. Your last edit here was not saved.');
});

test('a start keeps the message in the editor for a tool that takes none in its command', async t => {
  const { starts, host } = draftHost('manual');
  const { composer, nodes, saved, writes } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  const text = nodes['composer-text'];
  text.value = 'Later message';
  text.dispatchEvent(new window.Event('input'));
  await submit(nodes);
  await settle();
  // The start names no message, and nothing goes to the terminal.
  assert.deepEqual([starts, writes], [[0], []]);
  assert.deepEqual([saved.at(-1)!.text, saved.at(-1)!.pending], ['Later message', false]);
  assert.equal(text.value, 'Later message');
  assert.equal(text.disabled, false);
  assert.equal(nodes['composer-status'].textContent, 'Draft saved');
});

test('an earlier terminal keeps draft edits but has no send action', async t => {
  let earlier = true;
  const { composer, nodes } = await fixture(t, async () => {}, { earlierTerminal: () => earlier });
  const text = nodes['composer-text'], send = nodes['composer-submit'];
  text.value = 'Next steps';
  text.dispatchEvent(new window.Event('input'));
  composer.controls(false, false);
  assert.ok(send.hidden && send.disabled && !text.disabled);
  assert.match(node('composer-help').textContent, /latest terminal/);
  earlier = false;
  composer.controls(false, true);
  assert.ok(!send.hidden && !send.disabled);
  assert.equal(text.value, 'Next steps');
  await composer.flush();
});

test('startup steps that stop leave the message of the start as the saved draft', async t => {
  const { starts, host } = draftHost('argument');
  const { composer, nodes, saved } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  const text = nodes['composer-text'];
  text.value = 'Message for a step';
  text.dispatchEvent(new window.Event('input'));
  await submit(nodes);
  await settle();
  // The draft stays until a step types the message at the prompt of the CLI.
  assert.deepEqual(starts, [saved.at(-1)!.revision]);
  assert.equal(nodes['composer-status'].textContent, 'Starting the session with this message…');
  composer.startupStopped();
  assert.equal(nodes['composer-status'].textContent, 'Draft saved');
  assert.deepEqual([text.disabled, text.value], [false, 'Message for a step']);
  // A later status of the editor stays.
  text.value = 'Edited';
  text.dispatchEvent(new window.Event('input'));
  composer.startupStopped();
  assert.equal(nodes['composer-status'].textContent, 'Saving draft…');
});

test('a start with a message that fails turns the text on again, with its saved draft', async t => {
  const starts: number[] = [];
  let failure: Error | null = null;
  // The draft form stays open, because the start fails. The app shows the error there.
  const host: Host = {
    draft: () => ({ ready: true, delivery: 'argument' as const, label: 'Start terminal', target: 'the session' }),
    start: async (message: number) => { starts.push(message); if (failure) throw failure; },
  };
  const { composer, nodes, saved, reports } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  const text = nodes['composer-text'];
  text.value = 'Message with a problem';
  text.dispatchEvent(new window.Event('input'));
  await submit(nodes);
  await settle();
  assert.deepEqual(starts, [saved.at(-1)!.revision]);
  assert.equal(nodes['composer-status'].textContent, 'Draft saved');
  assert.deepEqual([text.disabled, text.value, reports()], [false, 'Message with a problem', 0]);
  // The start can also fail before its request, for example when the form cannot save.
  failure = new Error('This draft cannot start now.');
  await assert.rejects(submit(nodes), /cannot start now/);
  await settle();
  assert.equal(nodes['composer-status'].textContent, 'Draft saved');
  assert.deepEqual([text.disabled, text.value, reports()], [false, 'Message with a problem', 0]);
});

test('a search prompt keeps the question, survives a reload and changes scope without sending', async t => {
  const { composer, nodes, saved, writes } = await fixture(t, async () => {}, { projectName: () => 'Orbit API' });
  const files = nodes['composer-files'];
  await composer.select('one', pushed(1, 'Why?').composer, undefined, 'ab12');
  assert.equal(composer.addSearch(), undefined);
  await composer.flush();
  const project = saved.at(-1)!;
  assert.match(project.text, /Search scope: project ab12\./);
  assert.equal(project.text, `${searchPrompt(server, 'one', 'ab12')}\n\nWhy?`);
  assert.equal(nodes['composer-text'].value, 'Why?');
  files.querySelector('button')!.click();
  assert.equal(files.querySelector('p')!.textContent, searchPrompt(server, 'one', 'ab12'));
  const scope = files.querySelector('select')!;
  assert.equal(scope.selectedOptions[0]!.textContent, 'Orbit API');
  scope.value = '';
  scope.dispatchEvent(new window.Event('change'));
  await composer.flush();
  assert.match(saved.at(-1)!.text, /all projects and standalone sessions/);
  await composer.select('one', { draft: saved.at(-1)!, attachments: [] }, undefined, 'ab12');
  assert.equal(files.querySelector('select')!.value, '');
  assert.equal(nodes['composer-text'].value, 'Why?');
  files.querySelector<HTMLButtonElement>('[aria-label="Remove the search prompt"]')!.click();
  await composer.flush();
  assert.equal(saved.at(-1)!.text, 'Why?');
  assert.deepEqual(writes, []);
});

test('operation and search keep the task and scope when added, reloaded or removed', async t => {
  const { composer, nodes, saved, writes } = await fixture(t, async () => {});
  await composer.select('one', pushed(1, 'Review.').composer, undefined, 'ab12');
  assert.equal(composer.addOperation(), undefined);
  assert.equal(composer.addSearch(), undefined);
  await composer.flush();
  const operation = operationPrompt(server, 'one');
  const search = searchPrompt(server, 'one', 'ab12');
  assert.match(operation, /'bbflow' --dir '\/fixture' skill operation/);
  assert.match(operation, /'bbflow' --dir '\/fixture' skill search/);
  assert.match(search, /'bbflow' --dir '\/fixture' skill search/);
  assert.match(search, /Exclude this session \(one\)/);
  const text = `${search}\n\n${operation}\n\nReview.`;
  assert.equal(saved.at(-1)!.text, text);
  await composer.select('one', pushed(6, text).composer, undefined, 'ab12');
  assert.ok(composer.hasOperation && composer.hasSearch);
  const files = nodes['composer-files'];
  files.querySelector<HTMLButtonElement>('[aria-label="Remove the search prompt"]')!.click();
  await composer.flush();
  assert.equal(saved.at(-1)!.text, `${operation}\n\nReview.`);
  files.querySelector('button')!.click();
  assert.equal(files.querySelector('p')!.textContent, operation);
  files.querySelector<HTMLButtonElement>('[aria-label="Remove the operation prompt"]')!.click();
  await composer.flush();
  assert.equal(saved.at(-1)!.text, 'Review.');
  assert.deepEqual(writes, []);
  await composer.select('two', pushed(10, text).composer, undefined, 'ab12');
  assert.equal(nodes['composer-text'].value, text);
  assert.ok(!composer.hasOperation && !composer.hasSearch);
  type(nodes, 'x'.repeat(65535));
  assert.match(composer.addOperation() ?? '', /64 KiB/);
});

test('a removed project stays out of the available scopes without widening the saved search', async t => {
  const { composer, nodes, saved } = await fixture(t, async () => {});
  const text = searchPrompt(server, 'one', 'ab12') + '\n\nWhy?';
  await composer.select('one', pushed(1, text).composer, undefined, '');
  const scope = nodes['composer-files'].querySelector('select')!;
  assert.equal(scope.value, 'ab12');
  assert.ok(scope.selectedOptions[0]!.disabled);
  assert.equal(saved.length, 0);
  scope.value = '';
  scope.dispatchEvent(new window.Event('change'));
  await composer.flush();
  assert.equal(saved.at(-1)?.text, searchPrompt(server, 'one', '') + '\n\nWhy?');
});

test('an open draft follows project changes without widening a saved search', async t => {
  let name = 'Orbit';
  const { composer, nodes, saved } = await fixture(t, async () => {}, { projectName: () => name });
  await composer.select('one', pushed(1, 'Why?').composer, undefined, 'ab12');
  composer.addSearch();
  await composer.flush();
  const scope = () => nodes['composer-files'].querySelector('select')!;
  assert.equal(scope().selectedOptions[0]!.textContent, name);
  name = 'Tide';
  composer.setProject('ab12');
  assert.equal(scope().selectedOptions[0]!.textContent, name);
  composer.setProject('');
  assert.equal(scope().selectedOptions[0]!.textContent, 'Removed project');
  assert.ok(scope().selectedOptions[0]!.disabled);
  await composer.flush();
  assert.equal(saved.length, 1);
  assert.equal(saved[0]!.text, searchPrompt(server, 'one', 'ab12') + '\n\nWhy?');
  composer.removePrompt('Search');
  assert.equal(composer.addSearch(), undefined);
  assert.equal(scope().options.length, 1);
  await composer.flush();
  assert.equal(saved.at(-1)?.text, searchPrompt(server, 'one', '') + '\n\nWhy?');
});

test('a terminal keeps unsent prompts across a reload and clears them after sending', async t => {
  const { composer, nodes, saved, writes } = await fixture(t, async () => {});
  composer.setProject('ab12');
  assert.equal(composer.addOperation(), undefined);
  assert.equal(composer.addSearch(), undefined);
  assert.ok(nodes['composer-submit'].disabled);
  type(nodes, 'Review.');
  await composer.flush();
  const text = [searchPrompt(server, 'one', 'ab12'), operationPrompt(server, 'one'), 'Review.'].join('\n\n');
  assert.equal(saved.at(-1)!.text, text);
  assert.deepEqual(writes, []);
  await composer.select('one', { draft: saved.at(-1)!, attachments: [] }, undefined, 'ab12');
  assert.ok(composer.hasSearch && composer.hasOperation);
  assert.equal(nodes['composer-text'].value, 'Review.');
  assert.equal(nodes['composer-files'].querySelector('select')!.value, 'ab12');
  await submit(nodes);
  assert.equal(writes.length, 1);
  assert.equal(saved.at(-2)!.text, text);
  assert.ok(!composer.hasSearch && !composer.hasOperation);
  assert.equal(nodes['composer-text'].value, '');
});

test('an operation prompt alone cannot start a terminal', async t => {
  const { composer, nodes } = await fixture(t, async () => {}, {
    draft: () => ({ ready: true, delivery: 'argument', label: 'Start terminal', target: 'the session' }),
  });
  await composer.select('one', pushed(1).composer, undefined, '');
  assert.equal(composer.addOperation(), undefined);
  assert.ok(nodes['composer-submit'].disabled);
  type(nodes, 'Start a review.');
  assert.ok(!nodes['composer-submit'].disabled);
});

test('the search prompt needs a question or file to start a chat', async t => {
  const { composer, nodes, saved } = await fixture(t, async () => {}, {
    draft: () => ({ ready: true, delivery: 'argument', label: 'Start chat', target: 'the session', chat: 'start' }),
  });
  await composer.select('one', pushed(1).composer, undefined, '');
  assert.equal(composer.addSearch(), undefined);
  await composer.flush();
  assert.match(saved.at(-1)!.text, /all projects and standalone sessions/);
  assert.equal(nodes['composer-files'].querySelectorAll('option').length, 1);
  assert.ok(nodes['composer-submit'].disabled);
  type(nodes, 'What did we decide?');
  assert.equal(nodes['composer-submit'].disabled, false);
});

test('search and handoff prompts share a draft and keep the size limit', async t => {
  const { composer, nodes, saved } = await fixture(t, async () => {});
  await composer.select('one', pushed(1, 'x'.repeat(65535)).composer, undefined, 'ab12');
  assert.match(composer.addSearch() ?? '', /64 KiB/);
  type(nodes, 'Why?');
  composer.handoff('one', handoff);
  composer.addHandoff();
  composer.addSearch();
  await composer.flush();
  const text = `${handoff}\n\n${searchPrompt(server, 'one', 'ab12')}\n\nWhy?`;
  assert.equal(saved.at(-1)!.text, text);
  await composer.select('one', pushed(6, text).composer, undefined, 'ab12');
  composer.handoff('one', handoff);
  assert.ok(composer.hasSearch && composer.hasHandoff);
  assert.equal(nodes['composer-text'].value, 'Why?');
  composer.removePrompt('Handoff');
  await composer.flush();
  assert.equal(saved.at(-1)!.text, `${searchPrompt(server, 'one', 'ab12')}\n\nWhy?`);
  await composer.saveChatHandoff();
  assert.equal(saved.at(-1)!.text, text);
  nodes['composer-files'].querySelector<HTMLButtonElement>('[aria-label="Remove the search prompt"]')!.click();
  await composer.flush();
  assert.equal(saved.at(-1)!.text, withHandoff(handoff, 'Why?'));
  composer.pushed(pushed(20, 'Changed ' + text).composer);
  assert.ok(!composer.hasSearch);
  assert.equal(nodes['composer-text'].value, 'Changed ' + text);
});

const handoff = 'Continue the work of bbflow session one.';

test('the handoff prompt is the start of the draft text, and a blank line comes before the rest', () => {
  assert.equal(withHandoff(handoff, ''), handoff);
  assert.equal(withHandoff(handoff, 'Run the tests.'), `${handoff}\n\nRun the tests.`);
  assert.equal(handoffRest(handoff, handoff), '');
  assert.equal(handoffRest(`${handoff}\n\nRun the tests.`, handoff), 'Run the tests.');
  assert.equal(handoffRest(`${handoff} More.`, handoff), undefined, 'a changed prompt is plain text');
  assert.equal(handoffRest(`Before\n\n${handoff}`, handoff), undefined);
  assert.equal(handoffRest(handoff, ''), undefined);
});

test('the handoff block goes at the top of the message, and the editor keeps its text', async t => {
  const { composer, nodes, saved } = await fixture(t, () => Promise.resolve());
  type(nodes, 'Run the tests.');
  assert.match(composer.addHandoff() ?? '', /not available/);
  composer.handoff('one', handoff);
  assert.equal(composer.addHandoff(), undefined);
  assert.equal(nodes['composer-text'].value, 'Run the tests.');
  assert.equal(nodes['composer-files'].children.length, 1);
  // A second add changes nothing.
  assert.equal(composer.addHandoff(), undefined);
  type(nodes, 'Run the tests first.');
  await composer.flush();
  assert.equal(saved.at(-1)!.text, `${handoff}\n\nRun the tests first.`);
  // The label shows the text of the prompt below the block, and a second click hides it.
  nodes['composer-files'].querySelector('button')!.click();
  assert.equal(nodes['composer-files'].children[1]!.textContent, handoff);
  nodes['composer-files'].querySelector('button')!.click();
  assert.equal(nodes['composer-files'].children.length, 1);
  // The remove button of the block removes only the prompt.
  nodes['composer-files'].querySelectorAll('button')[1]!.click();
  assert.equal(nodes['composer-files'].children.length, 0);
  await composer.flush();
  assert.equal(saved.at(-1)!.text, 'Run the tests first.');
});

test('removing a shared handoff keeps the request and attachment without sending', async t => {
  const { composer, nodes, saved } = await fixture(t, () => Promise.reject(new Error('sent')), {
    draft: () => ({ ready: true, delivery: 'argument', label: 'Send', target: 'the next turn', chat: 'continue' }),
  });
  composer.handoff('one', handoff);
  const next = pushed(3, withHandoff(handoff, 'Check the tides.')).composer;
  next.draft.attachments = [9];
  next.attachments = [{ id: 9, name: 'tides.txt', mediaType: 'text/plain', path: '/w/tides.txt', size: 5 }];
  composer.pushed(next);
  assert.equal(nodes['composer-status'].textContent, 'Message saved');
  composer.removePrompt('Handoff');
  await composer.flush();
  assert.equal(composer.hasHandoff, false);
  assert.equal(nodes['composer-text'].value, 'Check the tides.');
  assert.equal(saved.at(-1)!.text, 'Check the tides.');
  assert.deepEqual(saved.at(-1)!.attachments, [9]);
  assert.ok(saved.every(draft => !draft.pending));
});

test('a tool change adds only the prompt to a newer message before the watch catches up', async t => {
  const { composer, nodes, saved, changeBeforeSave } = await fixture(t, () => Promise.resolve());
  composer.handoff('one', handoff);
  composer.pushed(pushed(1, 'Old text').composer);
  const newer = pushed(2, 'New text').composer;
  newer.draft.attachments = [17];
  newer.attachments = [{ id: 17, name: 'tides.txt', path: '/fixture/tides.txt', size: 9, mediaType: 'text/plain' }];
  changeBeforeSave(newer);
  await composer.saveChatHandoff();
  await composer.saveChatHandoff();
  assert.deepEqual(saved, [{ ...newer.draft, revision: 3, text: withHandoff(handoff, 'New text') }]);
  assert.equal(nodes['composer-text'].value, 'New text');
  assert.match(nodes['composer-files'].textContent!, /tides.txt/);
});

test('edits during a handoff save keep the prompt and the latest text', async t => {
  const { composer, nodes, saved, delay, release, advance } = await fixture(t, () => Promise.resolve());
  advance(1);
  composer.handoff('one', handoff);
  composer.pushed(pushed(1, 'Old text').composer);
  delay();
  const adding = composer.saveChatHandoff();
  await settle();
  assert.equal(nodes['composer-status'].textContent, 'Saving draft…');
  const text = nodes['composer-text'];
  text.value = 'Old text and more';
  text.dispatchEvent(new window.Event('input'));
  release();
  await adding;
  await composer.flush();
  assert.equal(composer.hasHandoff, true);
  assert.equal(text.value, 'Old text and more');
  assert.deepEqual(saved.map(draft => draft.text), [
    withHandoff(handoff, 'Old text'), withHandoff(handoff, 'Old text and more'),
  ]);
});

test('a tool change cannot replace a pending message in another view', async t => {
  const { composer, saved, changeBeforeSave } = await fixture(t, () => Promise.resolve());
  composer.handoff('one', handoff);
  const pending = pushed(2, 'Sending').composer;
  pending.draft.pending = true;
  changeBeforeSave(pending);
  await assert.rejects(composer.saveChatHandoff(), /Check the terminal/);
  assert.deepEqual(saved, []);
  assert.equal(composer.hasHandoff, false);
});

test('a draft that starts with the handoff prompt shows the block, also when the prompt loads later', async t => {
  const { composer, nodes, watch, advance } = await fixture(t, () => Promise.resolve());
  advance(4);
  watch().reply(pushed(4, `${handoff}\n\nFrom another view.`));
  await settle();
  assert.equal(nodes['composer-text'].value, `${handoff}\n\nFrom another view.`);
  composer.handoff('one', handoff);
  assert.equal(nodes['composer-text'].value, 'From another view.');
  assert.equal(nodes['composer-files'].children.length, 1);
  // The prompt of another session changes nothing.
  composer.handoff('two', 'Other prompt.');
  assert.equal(nodes['composer-text'].value, 'From another view.');
});

test('a send with the handoff block sends the prompt first, then the block goes away', async t => {
  const { composer, nodes, saved, send } = await fixture(t, () => Promise.resolve());
  composer.handoff('one', handoff);
  composer.addHandoff();
  // The block alone is a message.
  assert.equal(nodes['composer-submit'].disabled, false);
  await send('Run the tests.');
  assert.deepEqual(saved.filter(draft => draft.pending).map(draft => draft.text), [`${handoff}\n\nRun the tests.`]);
  assert.equal(nodes['composer-files'].children.length, 0);
  assert.equal(nodes['composer-text'].value, '');
  assert.equal(saved.at(-1)!.text, '');
  // The next message has no prompt.
  await send('Push.');
  assert.deepEqual(saved.filter(draft => draft.pending).map(draft => draft.text), [`${handoff}\n\nRun the tests.`, 'Push.']);
});

test('a start passes the handoff block in the message', async t => {
  const { starts, host } = draftHost('argument');
  const { composer, nodes, saved } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  composer.handoff('one', handoff);
  composer.addHandoff();
  await submit(nodes);
  await settle();
  assert.equal(saved.at(-1)!.text, handoff);
  assert.deepEqual(starts, [saved.at(-1)!.revision]);
});

test('in an ended session, the button, its tooltip, and the help name the new terminal', async t => {
  const starts: number[] = [];
  const host: Host = {
    draft: () => ({ ready: true, delivery: 'argument' as const, label: 'Start new terminal', target: 'a new terminal' }),
    start: async (message: number) => { starts.push(message); },
  };
  const { composer, nodes } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  assert.equal(nodes['composer-submit-label'].textContent, 'Start new terminal');
  assert.equal(nodes['composer-submit'].title, 'Start a new terminal (⌘Enter or Ctrl+Enter)');
  assert.equal(nodes['composer-help'].textContent, 'Enter adds a line. Command+Enter or Ctrl+Enter starts a new terminal.');
});

test('a chat starts only with a message', async t => {
  const starts: number[] = [];
  const host: Host = {
    draft: () => ({ ready: true, delivery: 'argument' as const, label: 'Send', target: 'the next turn', chat: 'continue' as const }),
    start: async (message: number) => { starts.push(message); },
  };
  const { composer, nodes } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  assert.equal(nodes['composer-submit'].disabled, true);
  composer.startDraft();
  await settle();
  assert.deepEqual(starts, []);
  type(nodes, 'next request');
  composer.controls(false, false);
  assert.equal(nodes['composer-submit'].disabled, false);
  await composer.flush();
});

test('startup keeps the first message read-only and blocks clicks, shortcuts, inserts and uploads', async t => {
  let confirmed = false;
  const { composer, nodes, queue, uploads, saved } = await fixture(t, () => Promise.resolve(), {
    turn: revision => confirmed && revision > 2 ? 'turn-1' : '',
  });
  composer.pushed(pushed(1, 'First message').composer);
  const editor = nodes['composer-text'];
  assert.equal(editor.readOnly, true);
  assert.equal(nodes['composer-submit'].disabled, true);
  assert.equal(nodes['composer-attach'].disabled, true);
  assert.match(composer.insert('extra')!, /Wait/);
  paste(nodes, [new window.File(['note'], 'note.txt')]);
  await submit(nodes);
  for (const key of ['metaKey', 'ctrlKey']) {
    editor.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', [key]: true }));
  }
  confirmed = true;
  composer.controls();
  assert.equal(editor.readOnly, true);
  assert.equal(editor.value, 'First message');
  assert.deepEqual([queue, uploads, saved], [[], [], []]);
  composer.pushed(pushed(3).composer);
  assert.equal(editor.readOnly, false);
  assert.equal(nodes['composer-submit-label'].textContent, 'Queue');
  assert.equal(nodes['composer-submit'].disabled, true);
});

test('an uncertain chat write stays locked for review after startup', async t => {
  let run: string | undefined = '';
  const { composer, nodes, queue, saved } = await fixture(t, () => Promise.resolve(), {
    turn: () => run,
    draft: () => ({ ready: true, delivery: 'argument', label: 'Send', target: 'the next turn', chat: 'continue' }),
  });
  const pending = pushed(2, 'First message').composer;
  pending.draft.pending = true;
  composer.pushed(pending);
  assert.equal(nodes['composer-review'].hidden, true);
  run = undefined;
  composer.controls();
  assert.equal(nodes['composer-review'].hidden, false);
  assert.match(nodes['composer-status'].textContent!, /Check the chat/);
  assert.equal(nodes['composer-submit'].disabled, true);
  assert.equal(nodes['composer-text'].disabled, true);
  await submit(nodes);
  assert.deepEqual([queue, saved], [[], []]);
});

const working: Host = {
  turn: () => 'turn-1',
  draft: () => ({ ready: true, delivery: 'argument', label: 'Send', target: 'the next turn', chat: 'continue' }),
};

test('a chat follow-up preserves its prompts while queued and locks edits', async t => {
  const { composer, nodes, saved } = await fixture(t, async () => {}, working);
  assert.equal(composer.addSearch(), undefined);
  assert.ok(nodes['composer-submit'].disabled);
  type(nodes, 'Why?');
  await submit(nodes);
  assert.equal(saved[0]!.text, searchPrompt(server, 'one', '') + '\n\nWhy?');
  assert.ok(composer.hasSearch);
  assert.ok(nodes['composer-files'].querySelector('select')!.disabled);
  assert.equal(composer.addOperation(), 'Choose Unqueue first.');
  await submit(nodes);
  assert.equal(composer.addOperation(), undefined);
  await composer.flush();
  assert.equal(saved.at(-1)!.text, [searchPrompt(server, 'one', ''), operationPrompt(server, 'one'), 'Why?'].join('\n\n'));
});

test('Queue saves and locks one message. Unqueue restores the draft for editing', async t => {
  const { composer, nodes, saved, queue } = await fixture(t, () => Promise.resolve(), working);
  const button = nodes['composer-submit'];
  const label = nodes['composer-submit-label'];
  assert.equal(label.textContent, 'Queue');
  assert.equal(button.disabled, true);
  type(nodes, 'Review the tests');
  composer.expand(true);
  assert.equal(button.disabled, false);
  await submit(nodes);
  assert.deepEqual(queue, [{ operation: 'chat-queue', session: 'one', run: 'turn-1', revision: saved[0]!.revision, queued: true }]);
  assert.equal(nodes.composer.classList.contains('expanded'), false);
  assert.equal(nodes['composer-status'].textContent, 'Queued');
  assert.equal(nodes['composer-status'].classList.contains('sr-only'), true);
  assert.equal(label.textContent, 'Unqueue');
  assert.equal(nodes['composer-send-now'].hidden, true);
  assert.equal(nodes['composer-text'].readOnly, true);
  assert.equal(nodes['composer-attach'].disabled, true);
  assert.equal(composer.insert('other'), 'Choose Unqueue first.');
  await submit(nodes);
  assert.equal(queue[1]!.queued, false);
  assert.equal(queue[1]!.revision, saved[0]!.revision + 1);
  assert.equal(nodes['composer-status'].textContent, 'Message saved');
  assert.equal(nodes['composer-status'].classList.contains('sr-only'), false);
  assert.equal(label.textContent, 'Queue');
  assert.equal(nodes['composer-text'].readOnly, false);
  assert.equal(nodes['composer-text'].value, 'Review the tests');
  assert.equal(nodes['composer-attach'].disabled, false);
});

test('Send now targets only the queued revision and ignores the second click of a double-click', async t => {
  const { nodes, queue, steers, saved } = await fixture(t, () => Promise.resolve(), { ...working, canSteer: () => true });
  const button = nodes['composer-send-now'];
  assert.equal(button.hidden, true);
  type(nodes, 'One more thing');
  const pointer = new window.PointerEvent('click', { detail: 1 });
  await nodes['composer-submit'].onclick!.call(nodes['composer-submit'], pointer);
  assert.equal(button.hidden, false);
  await button.onclick!.call(button, new window.PointerEvent('click', { detail: 2 }));
  assert.equal(steers.length, 0);
  await button.onclick!.call(button, new window.PointerEvent('click'));
  assert.deepEqual(steers, [{ operation: 'chat-steer', session: 'one', run: 'turn-1', revision: saved[0]!.revision + 1 }]);
  assert.equal(queue.length, 1);
  assert.equal(button.hidden, true);
  assert.equal(nodes['composer-text'].value, '');
  assert.equal(nodes['composer-submit-label'].textContent, 'Queue');
});

test('the shortcut queues a draft and ignores an empty editor and a queued message', async t => {
  const { nodes, queue } = await fixture(t, () => Promise.resolve(), working);
  const shortcut = () => nodes['composer-text'].dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', metaKey: true, cancelable: true }));
  shortcut();
  assert.equal(queue.length, 0);
  type(nodes, 'Check the result');
  shortcut();
  await settle();
  shortcut();
  await settle();
  assert.deepEqual(queue.map(request => request.queued), [true]);
});

test('a slow draft save keeps the turn from the click and locks edits', async t => {
  let run = 'one';
  const { composer, nodes, delay, release, queue } = await fixture(t, () => Promise.resolve(), { turn: () => run });
  type(nodes, 'Check the result');
  delay();
  const click = submit(nodes);
  await settle();
  assert.equal(nodes['composer-text'].disabled, true);
  assert.equal(composer.insertBlocked(), 'Wait for the current action to finish.');
  run = 'two';
  release();
  await click;
  assert.equal(queue[0]!.run, 'one');
});

test('a queued message with uncertain delivery stays locked for review', async t => {
  const { composer, nodes } = await fixture(t, () => Promise.resolve(), working);
  composer.pushed({ ...pushed(3, 'Review').composer, queued: true });
  const next = pushed(4, 'Review').composer;
  next.draft.pending = true;
  composer.pushed(next);
  assert.match(nodes['composer-status'].textContent!, /Check the chat/);
  assert.equal(nodes['composer-text'].disabled, true);
  assert.equal(nodes['composer-submit'].disabled, true);
});

test('another view can queue and stop without losing the draft', async t => {
  let run: string | undefined = 'one';
  const { composer, nodes, watch } = await fixture(t, () => Promise.resolve(), { ...working, turn: () => run });
  const message = pushed(3, 'Review the tests');
  message.composer.queued = true;
  watch().reply(message);
  await settle();
  assert.equal(nodes['composer-text'].readOnly, true);
  run = undefined;
  composer.controls();
  assert.equal(nodes['composer-submit'].disabled, true);
  watch().reply(pushed(21, 'Review the tests'));
  await settle();
  assert.equal(nodes['composer-status'].textContent, 'Message saved');
  assert.equal(nodes['composer-text'].value, 'Review the tests');
  assert.equal(nodes['composer-text'].readOnly, false);
  assert.equal(nodes['composer-submit-label'].textContent, 'Send');
  assert.equal(nodes['composer-submit'].disabled, false);
});

test('a rejected save cannot queue the message that replaced it', async t => {
  const { nodes, reject, queue } = await fixture(t, () => Promise.resolve(), working);
  type(nodes, 'Check the result');
  reject({ ...pushed(4, 'Their message').composer, queued: true });
  await submit(nodes);
  assert.equal(queue.length, 0);
  assert.equal(nodes['composer-text'].value, 'Their message');
  assert.equal(nodes['composer-text'].readOnly, true);
  assert.match(nodes['composer-status'].textContent!, /Another view queued/);
  assert.equal(nodes['composer-status'].classList.contains('sr-only'), false);
});

test('a start waits until the view applied the handoff offer, also for two reads', async t => {
  const starts: number[] = [];
  const host: Host = {
    draft: () => ({ ready: true, delivery: 'argument' as const, label: 'Start new terminal', target: 'a new terminal' }),
    start: async (message: number) => { starts.push(message); },
  };
  const { composer, nodes, watch, advance } = await fixture(t, () => Promise.resolve(), host);
  composer.controls(false, false);
  composer.holdStart(true);
  composer.holdStart(true);
  assert.equal(nodes['composer-submit'].disabled, true);
  await submit(nodes);
  assert.deepEqual(starts, [], 'a held start sends nothing');
  composer.holdStart(false);
  assert.equal(nodes['composer-submit'].disabled, true, 'the second read still holds');
  // The reply of the server brings the draft with the prompt.
  composer.handoff('one', handoff);
  advance(3);
  composer.pushed(pushed(3, handoff).composer);
  composer.holdStart(false);
  assert.equal(nodes['composer-submit'].disabled, false);
  assert.equal(nodes['composer-files'].children.length, 1);
  await submit(nodes);
  await settle();
  assert.equal(starts.length, 1);
  void watch;
});

test('the handoff prompt does not go into a message that it would make too long', async t => {
  const { composer, nodes, saved } = await fixture(t, () => Promise.resolve());
  composer.handoff('one', handoff);
  type(nodes, 'x'.repeat(64 * 1024 - handoff.length - 1));
  assert.match(composer.addHandoff() ?? '', /does not fit/);
  assert.equal(nodes['composer-files'].children.length, 0);
  await composer.flush();
  assert.equal(saved.at(-1)!.text.startsWith(handoff), false);
  type(nodes, 'short');
  assert.equal(composer.addHandoff(), undefined);
  await composer.flush();
  assert.equal(saved.at(-1)!.text, `${handoff}\n\nshort`);
});

test('Tab completes an advertised command without sending the draft', async t => {
  const { composer, nodes, writes } = await fixture(t, () => Promise.resolve());
  const text = nodes['composer-text'];
  composer.commands([{ name: 'review', description: 'Review files', hint: 'path' }]);
  text.focus();
  text.value = '/re';
  text.dispatchEvent(new window.Event('input'));
  text.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Tab' }));
  assert.equal(text.value, '/review ');
  assert.deepEqual(writes, []);
  composer.commands([]);
  assert.ok(document.querySelector('.chat-commands button') === null);
});
