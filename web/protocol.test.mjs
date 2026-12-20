import { create, fromBinary, toBinary } from '@bufbuild/protobuf';
import { ControlSchema } from './dist/gen/bbflow/v1/view_pb.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { call, getServerInfo, Peer, VERSION, responseLimit, modelListLimit, titleTestLimit, transport } from './dist/protocol.js';
import { composeInput, sendShortcut } from './dist/composer.js';

class Socket {
  readyState = 1;
  bufferedAmount = 0;
  sent = [];
  send(text) { this.sent.push(text); }
  close() { this.readyState = 3; }
  receive(message) { this.onmessage(message); }
}
const server = { protocol: VERSION, instance: 'instance', dataDir: '/test', port: 1234 };
const request = { operation: 'session-resume', session: 'one', size: { rows: 24, cols: 80 } };

test('UTF-8, binary control bytes, and large paste round-trip without loss', () => {
  const bytes = new Uint8Array([...new TextEncoder().encode('你好\r\u001b[200~paste\u001b[201~'), 0, 255, 3]);
  const roundTrip = data => {
    const control = create(ControlSchema, { body: { case: 'input', value: { data } } });
    return fromBinary(ControlSchema, toBinary(ControlSchema, control)).body.value.data;
  };
  assert.deepEqual(roundTrip(bytes), bytes);
  const large = new Uint8Array(100000).fill(255);
  assert.deepEqual(roundTrip(large), large);
});

test('verify identity before sending any request', () => {
  for (const field of ['protocol', 'instance', 'dataDir', 'port']) {
    let error;
    const peer = new Peer(server, request, { error: e => { error = e; } }, Socket, 'localhost:1234');
    peer.socket.receive({ type: 'server', server: { ...server, [field]: 'wrong' } });
    assert.equal(peer.socket.sent.length, 0);
    assert.match(error.message, field === 'instance' ? /bbflow restarted/ : /server changed/);
    assert.equal(peer.socket.readyState, 3);
  }
});

test('every active view can send input and leaves by closing its connection', () => {
  const peer = new Peer(server, request, {}, Socket, 'localhost:1234');
  peer.socket.receive({ type: 'server', server });
  assert.equal(peer.send({ type: 'input', data: Uint8Array.of(120) }), false);
  peer.socket.receive({ type: 'session', session: 'one', active: true });
  assert.equal(peer.send({ type: 'input', data: Uint8Array.of(120) }), true);
  assert.equal(peer.send({ type: 'signal', signal: 2 }), true);
  assert.equal(peer.send({ type: 'resize', size: { rows: 24, cols: 80 } }), true);
  const sent = peer.socket.sent.length;
  peer.close();
  assert.equal(peer.send({ type: 'input', data: Uint8Array.of(121) }), false);
  assert.equal(peer.socket.sent.length, sent);
  assert.equal(peer.socket.readyState, 3);
});

test('lost connection reports uncertain delivery without sending again', () => {
  const errors = [];
  const peer = new Peer(server, request, { error: e => errors.push(e) }, Socket, 'localhost:1234');
  peer.socket.receive({ type: 'server', server });
  peer.socket.receive({ type: 'session', active: true });
  peer.send({ type: 'input', data: Uint8Array.of(120) });
  peer.socket.onclose();
  assert.equal(errors.length, 1);
  assert.match(errors[0].message, /Input was not resent/);
  assert.equal(peer.socket.sent.length, 2);
  assert.equal(peer.active, false);
  assert.equal(errors[0].fromServer, false);
});

test('an error reply from the server is marked apart from a transport failure', () => {
  const errors = [];
  const peer = new Peer(server, request, { error: e => errors.push(e) }, Socket, 'localhost:1234');
  peer.socket.receive({ type: 'server', server });
  peer.socket.receive({ type: 'error', error: 'invalid value' });
  assert.equal(errors[0].message, 'invalid value');
  assert.equal(errors[0].fromServer, true);
  assert.equal(errors[0].retryable, false);
});

test('ended-session replay remains read-only and closes without a loss warning', () => {
  const errors = [];
  const peer = new Peer(server, request, { error: e => errors.push(e) }, Socket, 'localhost:1234');
  peer.socket.receive({ type: 'server', server });
  peer.socket.receive({ type: 'session', session: 'one', status: 'exited' });
  assert.equal(peer.send({ type: 'input', data: Uint8Array.of(120) }), false);
  peer.socket.receive({ type: 'history-end' });
  peer.socket.onclose();
  assert.deepEqual(errors, []);
});

test('slow network detaches without queueing more input', () => {
  let error;
  const messages = [];
  const peer = new Peer(server, request, { error: e => { error = e; }, message: m => messages.push(m) }, Socket, 'localhost:1234');
  peer.socket.receive({ type: 'server', server });
  peer.socket.receive({ type: 'session', active: true });
  peer.socket.bufferedAmount = 2 * 1024 * 1024;
  assert.equal(peer.send({ type: 'input', data: Uint8Array.of(120) }), false);
  assert.match(error.message, /Some input may have been delivered/);
  assert.equal(peer.socket.sent.length, 1);
  assert.equal(peer.socket.readyState, 3);
  peer.socket.receive({ type: 'frame', revision: 1, full: true, size: { cols: 80, rows: 24 }, data: Uint8Array.of(120) });
  assert.equal(messages.length, 1); // Drop events queued after failure or closure.
});

test('composer preserves multiline Unicode as one paste followed by Enter', () => {
  assert.equal(composeInput('fix café\r\nsecond\tline', [], true), '\x1b[200~fix café\rsecond\tline\x1b[201~\r');
  assert.equal(composeInput('single line', [], false), 'single line\r');
  assert.throws(() => composeInput('first\nsecond', [], false), /bracketed paste/);
  assert.throws(() => composeInput('tab\there', [], false), /bracketed paste/);
  assert.throws(() => composeInput('escape\x1b[201~bad', [], true), /control characters/);
  assert.throws(() => composeInput('', [], true), /Write a message/);
  assert.throws(() => composeInput('é'.repeat(33000), [], true), /64 KiB/);
});

test('composer references files with quoted paths, preserving shell metacharacters', () => {
  const files = [{ path: "/cache/a'b $(echo hello).txt" }];
  assert.equal(composeInput('Read this', files, true), "\x1b[200~Read this\r\r'/cache/a'\\''b $(echo hello).txt'\x1b[201~\r");
  assert.throws(() => composeInput('Read this', files, false), /bracketed paste/);
  assert.throws(() => composeInput('', [{ path: '/cache/unsafe\x1bpath' }], true), /control characters/);
});

test('Command-Enter or Ctrl+Enter sends, and plain Enter adds a line', () => {
  const key = (options) => ({ key: 'Enter', metaKey: false, ctrlKey: false, altKey: false, shiftKey: false, isComposing: false, ...options });
  assert.equal(sendShortcut(key({ metaKey: true })), true);
  assert.equal(sendShortcut(key({ ctrlKey: true })), true);
  assert.equal(sendShortcut(key({})), false, 'plain Enter');
  assert.equal(sendShortcut(key({ metaKey: true, shiftKey: true })), false, 'Shift');
  assert.equal(sendShortcut(key({ ctrlKey: true, altKey: true })), false, 'Alt');
  assert.equal(sendShortcut(key({ metaKey: true, isComposing: true })), false, 'input method composition');
  assert.equal(sendShortcut(key({ key: 'a', metaKey: true })), false, 'another key');
});

test('input receipt is correlated and disconnect or exit never retries a submission', async () => {
  for (const outcome of ['receipt', 'error-receipt', 'disconnect', 'exit', 'close']) {
    const peer = new Peer(server, request, {}, Socket, 'localhost:1234');
    peer.socket.receive({ type: 'server', server });
    peer.socket.receive({ type: 'session', active: true });
    let settled = false;
    const sent = peer.writeInput(Uint8Array.of(120), 'receipt-1').then(() => { settled = true; });
    const failed = outcome === 'receipt' ? null : assert.rejects(sent, /delivery|write failed/);
    peer.socket.receive({ type: 'input-ack', id: 'other-receipt' });
    await Promise.resolve();
    assert.equal(settled, false);
    await assert.rejects(peer.writeInput(Uint8Array.of(121), 'receipt-2'), /already in progress/);
    if (outcome === 'receipt') {
      peer.socket.receive({ type: 'input-ack', id: 'receipt-1' });
      await sent;
    } else if (outcome === 'error-receipt') {
      peer.socket.receive({ type: 'input-ack', id: 'receipt-1', error: 'write failed' });
    } else if (outcome === 'disconnect') peer.socket.onclose();
    else if (outcome === 'exit') peer.socket.receive({ type: 'exit' });
    else peer.close();
    if (failed) await failed;
    assert.equal(peer.socket.sent.length, 2);
    assert.deepEqual(peer.socket.sent[1], { type: 'input', id: 'receipt-1', data: Uint8Array.of(120) });
    peer.close();
  }
});

test('read-only history acknowledges rendered frames without allowing input', () => {
  const peer = new Peer(server, request, {}, Socket, 'localhost:1234');
  peer.acknowledgeFrame(1);
  assert.equal(peer.socket.sent.length, 0);
  peer.socket.receive({ type: 'server', server });
  peer.socket.receive({ type: 'session', session: 'one', status: 'stopped' });
  peer.socket.receive({ type: 'frame', revision: 1, full: true, size: { cols: 80, rows: 24 } });
  assert.equal(peer.send({ type: 'input', data: Uint8Array.of(120) }), false);
  peer.acknowledgeFrame(1);
  assert.deepEqual(peer.socket.sent.at(-1), { type: 'frame-ack', revision: 1 });
  peer.socket.receive({ type: 'history-end' });
  peer.acknowledgeFrame(1);
  assert.equal(peer.socket.sent.length, 2);
  peer.close();
});

test('running statuses keep a slow session start open until its session message', t => {
  t.mock.timers.enable({ apis: ['setTimeout', 'setInterval', 'Date'] });
  const errors = [];
  const messages = [];
  const start = { operation: 'session-start', session: 'one', revision: 1, size: { rows: 24, cols: 80 } };
  const peer = new Peer(server, start, { error: e => errors.push(e), message: m => messages.push(m.type) }, Socket, 'localhost:1234');
  peer.socket.receive({ type: 'server', server });
  // The server fetches the base and creates the worktree for 30 seconds.
  for (let elapsed = 0; elapsed < 30000; elapsed += 5000) {
    t.mock.timers.tick(5000);
    peer.socket.receive({ type: 'status', status: 'running' });
  }
  assert.equal(errors.length, 0);
  peer.socket.receive({ type: 'session', session: 'one', active: true, notice: 'Could not fetch origin/main.' });
  assert.equal(peer.active, true);
  assert.deepEqual(messages.at(-1), 'session');
  // Without statuses, the same start times out.
  const silent = new Peer(server, start, { error: e => errors.push(e) }, Socket, 'localhost:1234');
  silent.socket.receive({ type: 'server', server });
  t.mock.timers.tick(13000);
  assert.equal(errors.length, 1);
  assert.match(errors[0].message, /timed out/);
});

test('the browser waits for a model list and a title test longer than for other requests', () => {
  // The server stops a list command after 30 seconds and a title test after 90 seconds.
  assert.equal(responseLimit({ operation: 'tool-models', toolType: 'codex' }), modelListLimit);
  assert.ok(modelListLimit > 30000);
  assert.equal(responseLimit({ operation: 'title-test', settings: { titleTool: 'codex' } }), titleTestLimit);
  assert.equal(responseLimit({ operation: 'chat-turns' }), 30000);
  assert.equal(responseLimit({ operation: 'settings-get' }), 12000);
});

function rpcFetch(t, reply) {
  globalThis.location = { origin: 'http://localhost:1234' };
  t.after(() => { delete globalThis.location; });
  t.mock.method(globalThis, 'fetch', reply);
}

test('GetServerInfo needs no identity headers', async t => {
  const { getServerInfo: greeting } = (await import('./dist/gen/bbflow/v1/service_pb.js')).WorkspaceService.method;
  const info = { ...server, pid: 2, executable: '/fixture/bbflow' };
  rpcFetch(t, async (url, init) => {
    assert.equal(url, location.origin + '/bbflow.v1.WorkspaceService/GetServerInfo');
    assert.equal(init.method, 'POST');
    assert.equal(init.redirect, 'error');
    assert.equal(init.headers.has('Bbflow-Protocol'), false);
    assert.equal(init.headers.has('Bbflow-Instance'), false);
    return new Response(toBinary(greeting.output, create(greeting.output, info)), { headers: { 'Content-Type': 'application/proto' } });
  });
  assert.deepEqual(await getServerInfo(), info);
});

async function uploadSocket(t, greeting = server) {
  const { upload } = (await import('./dist/gen/bbflow/v1/service_pb.js')).WorkspaceService.method;
  const old = globalThis.WebSocket;
  globalThis.location = { origin: 'https://fixture.test' };
  t.after(() => { globalThis.WebSocket = old; delete globalThis.location; });
  const opened = Promise.withResolvers();
  globalThis.WebSocket = class extends EventTarget {
    requests = [];
    constructor(url, [protocol]) {
      super();
      this.protocol = protocol;
      this.url = url;
      queueMicrotask(() => this.dispatchEvent(new Event('open')));
    }
    reply(data) { this.dispatchEvent(new MessageEvent('message', { data })); }
    body(field, value) {
      const msg = create(upload.output, { body: { case: field, value } });
      this.reply(Uint8Array.of(66, ...toBinary(upload.output, msg)).buffer);
    }
    send(data) {
      if (data === 'M[]') {
        this.reply(data);
        this.body('server', greeting);
        opened.resolve(this);
      } else {
        this.requests.push(data === 'C' ? 'end' : fromBinary(upload.input, data.subarray(1)).body);
      }
    }
    close() { this.closed = true; this.dispatchEvent(new Event('close')); }
  };
  return { opened: opened.promise };
}

const tick = () => new Promise(resolve => setImmediate(resolve));

test('Upload waits for each acknowledgement before reading the next slice', async t => {
  const chunk = 1024 * 1024;
  const file = new File([new Uint8Array(chunk).fill(255), new Uint8Array([0, 128, 13])], 'raw #1.mov', { type: 'video/quicktime' });
  const slice = t.mock.method(file, 'slice');
  const { opened } = await uploadSocket(t);
  const progress = [];
  const sent = transport.upload(server, 'one', file, new AbortController().signal, n => progress.push(n));
  const ws = await opened;
  await tick();
  assert.equal(new URL(ws.url).pathname, '/bbflow.v1.WorkspaceService/Upload');
  assert.equal(ws.requests[0].case, 'start');
  const start = ws.requests[0].value;
  assert.deepEqual([start.instance, start.protocol, start.session, start.name, start.mediaType, start.size],
    [server.instance, VERSION, 'one', file.name, file.type, file.size]);
  assert.equal(slice.mock.callCount(), 0);
  ws.body('received', 0);
  await tick();
  assert.equal(slice.mock.callCount(), 1);
  assert.equal(ws.requests[1].value.length, chunk);
  assert.equal(ws.requests[1].value[chunk-1], 255);
  ws.body('received', chunk);
  await tick();
  assert.equal(slice.mock.callCount(), 2);
  assert.deepEqual(ws.requests[2].value, new Uint8Array([0, 128, 13]));
  ws.body('received', file.size);
  await tick();
  assert.equal(ws.requests[3], 'end');
  assert.deepEqual(progress, [0, chunk, file.size]);
  ws.body('attachment', { id: 7n, name: file.name, size: file.size });
  ws.reply('S{}');
  assert.equal((await sent).id, 7);
});

test('a replacement receives no upload data', async t => {
  const { opened } = await uploadSocket(t, { ...server, instance: 'replacement' });
  await assert.rejects(transport.upload(server, 'one', new File(['abc'], 'file'), new AbortController().signal, () => {}), /bbflow restarted/);
  assert.deepEqual((await opened).requests, []);
});

test('aborting an upload closes the socket and stops further reads', async t => {
  const { opened } = await uploadSocket(t);
  const controller = new AbortController();
  const sent = transport.upload(server, 'one', new File(['abc'], 'file'), controller.signal, () => {});
  const ws = await opened;
  await tick();
  controller.abort();
  await assert.rejects(sent, { name: 'AbortError' });
  assert.equal(ws.closed, true);
  assert.equal(ws.requests.length, 1);
});

test('a failed upload reports the server error', async t => {
  const { opened } = await uploadSocket(t);
  const sent = transport.upload(server, 'one', new File(['abc'], 'file'), new AbortController().signal, () => {});
  const ws = await opened;
  await tick();
  ws.reply('S{"error":{"code":"invalid_argument","message":"invalid file name"}}');
  await assert.rejects(sent, { message: 'invalid file name', fromServer: true });
});

test('the browser allows an upload rate of 1 Mbit/s', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const { opened } = await uploadSocket(t);
  const file = new File([new Uint8Array(125000)], 'sample.bin');
  const sent = transport.upload(server, 'one', file, new AbortController().signal, () => {});
  const ws = await opened;
  await tick();
  t.mock.timers.tick(12999);
  assert.ok(!ws.closed);
  t.mock.timers.tick(1);
  await assert.rejects(sent, { message: 'Server response timed out.' });
});

test('unary RPCs use protobuf, instance headers and independent cancellation', async t => {
  const { WorkspaceService } = await import('./dist/gen/bbflow/v1/service_pb.js');
  const { sessionStop } = WorkspaceService.method;
  const requests = [];
  globalThis.location = { origin: 'http://localhost:1234' };
  t.after(() => { delete globalThis.location; });
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(url, location.origin + '/bbflow.v1.WorkspaceService/SessionStop');
    assert.equal(init.headers.get('Bbflow-Protocol'), VERSION);
    assert.equal(init.headers.get('Bbflow-Instance'), server.instance);
    const request = fromBinary(sessionStop.input, init.body);
    requests.push(request);
    if (request.session === 'slow') return new Promise((_, reject) => {
      init.signal.addEventListener('abort', () => reject(init.signal.reason));
    });
    return new Response(toBinary(sessionStop.output, create(sessionStop.output, { stopped: true })), {
      headers: { 'Content-Type': 'application/proto' },
    });
  });
  const controller = new AbortController();
  const slow = call(server, { operation: 'session-stop', session: 'slow' }, controller.signal);
  assert.deepEqual(await call(server, { operation: 'session-stop', session: 'fast', members: [] }), { stopped: true });
  controller.abort();
  await assert.rejects(slow, { name: 'AbortError' });
  assert.equal(requests.length, 2);
  assert.equal(requests[0].members, undefined);
  assert.deepEqual(requests[1].members.ids, []);
});

test('a Connect view verifies its greeting and cancels the same request iterator', async t => {
  const { EventSchema } = await import('./dist/gen/bbflow/v1/view_pb.js');
  const original = globalThis.WebSocket;
  t.after(() => { globalThis.WebSocket = original; });
  const opening = Promise.withResolvers();
  const closed = Promise.withResolvers();
  globalThis.WebSocket = class extends EventTarget {
    constructor(url, [protocol]) {
      super();
      this.protocol = protocol;
      assert.equal(url, 'wss://fixture.test/bbflow.v1.WorkspaceService/View');
      queueMicrotask(() => this.dispatchEvent(new Event('open')));
    }
    send(data) {
      if (typeof data === 'string') {
        assert.equal(data, 'M[]');
        this.dispatchEvent(new MessageEvent('message', { data }));
        const event = create(EventSchema, { body: { case: 'server', value: server } });
        const frame = Uint8Array.of(66, ...toBinary(EventSchema, event));
        this.dispatchEvent(new MessageEvent('message', { data: frame.buffer }));
      } else {
        opening.resolve(fromBinary(ControlSchema, data.subarray(1)));
      }
    }
    close() { this.dispatchEvent(new Event('close')); }
  };
  const peer = new Peer(server, request, { error: opening.reject, close: closed.resolve }, undefined, 'https://fixture.test');
  t.after(() => peer.close());
  const control = await opening.promise;
  assert.equal(control.protocol, VERSION);
  assert.equal(control.instance, server.instance);
  assert.equal(control.body.case, 'sessionResume');
  assert.equal(control.body.value.session, request.session);
  peer.close();
  await closed.promise;
});

test('model readers preserve empty changes and validate revisions and usage', async () => {
  const { readWorkspaceFile, readDraft, readUsageWindow, readChatStep } = await import('./dist/gen/api.js');
  const { WorkspaceFileSchema, DraftSchema, UsageWindowSchema, ChatStepSchema } = await import('./dist/gen/bbflow/v1/model_pb.js');
  const file = create(WorkspaceFileSchema, { baseline: {}, old: { state: 'missing' }, new: { state: 'text' } });
  assert.equal(readWorkspaceFile(file).changes, null);
  file.hasChanges = true;
  assert.deepEqual(readWorkspaceFile(file).changes, []);
  assert.equal(readDraft(create(DraftSchema, { revision: 9007199254740991n })).revision, Number.MAX_SAFE_INTEGER);
  assert.throws(() => readDraft(create(DraftSchema, { revision: 9007199254740992n })), /unsafe integer/);
  assert.equal(readUsageWindow(create(UsageWindowSchema, { used: 0 })).used, 0);
  assert.throws(() => readUsageWindow(create(UsageWindowSchema)), /Missing field/);
  assert.throws(() => readChatStep(create(ChatStepSchema, { kind: 'unknown' })), /Invalid value/);
});

test('Connect sends the original editor bytes on plugin check and install', async t => {
  const { WorkspaceService } = await import('./dist/gen/bbflow/v1/service_pb.js');
  const text = '  { "apiVersion": 2.0, "name": "示例" }\n';
  globalThis.location = { origin: 'http://localhost:1234' };
  t.after(() => { delete globalThis.location; });
  const seen = [];
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    const check = url.endsWith('/PluginCheck');
    const method = check ? WorkspaceService.method.pluginCheck : WorkspaceService.method.pluginAdd;
    const input = fromBinary(method.input, init.body);
    seen.push([method.name, new TextDecoder().decode(input.plugin)]);
    const response = check ? { plugin: { origin: 'external' } } : { settings: {} };
    return new Response(toBinary(method.output, create(method.output, response)), {
      headers: { 'Content-Type': 'application/proto' },
    });
  });
  await call(server, { operation: 'plugin-check', plugin: text });
  await call(server, { operation: 'plugin-add', plugin: text });
  assert.deepEqual(seen, [['PluginCheck', text], ['PluginAdd', text]]);
});

test('a stalled WebSocket bounds input across ticks until the matching pong', async t => {
  const { EventSchema } = await import('./dist/gen/bbflow/v1/view_pb.js');
  const original = globalThis.WebSocket;
  t.after(() => { globalThis.WebSocket = original; });
  const ready = Promise.withResolvers();
  let socket, error;
  globalThis.WebSocket = class extends EventTarget {
    bufferedAmount = 0;
    pings = 0;
    constructor(_url, [protocol]) {
      super();
      socket = this;
      this.protocol = protocol;
      queueMicrotask(() => this.dispatchEvent(new Event('open')));
    }
    receive(kind, value) {
      const data = Uint8Array.of(66, ...toBinary(EventSchema, create(EventSchema, { body: { case: kind, value } })));
      this.dispatchEvent(new MessageEvent('message', { data: data.buffer }));
    }
    send(data) {
      if (typeof data === 'string') {
        this.dispatchEvent(new MessageEvent('message', { data }));
        this.receive('server', server);
        return;
      }
      const { body } = fromBinary(ControlSchema, data.subarray(1));
      if (body.case === 'sessionResume') this.receive('session', { active: true, session: 'one' });
      if (body.case === 'ping') this.pings++;
      this.bufferedAmount += data.byteLength;
    }
    close() { this.dispatchEvent(new Event('close')); }
  };
  const peer = new Peer(server, request, {
    message: m => { if (m.type === 'session') ready.resolve(); },
    error: e => { error = e; ready.reject(e); },
  }, undefined, 'https://fixture.test');
  t.after(() => peer.close());
  await ready.promise;
  const tick = () => new Promise(resolve => setImmediate(resolve));
  const input = { type: 'input', data: new Uint8Array(16384) };
  for (let i = 0; i < 4; i++) assert.ok(peer.send(input));
  await tick();
  assert.equal(socket.pings, 1);
  socket.bufferedAmount = 0;
  assert.ok(peer.send(input));
  socket.receive('pong', {});
  await tick();
  assert.ok(peer.socket.bufferedAmount >= input.data.length);
  assert.ok(peer.socket.bufferedAmount < 2 * input.data.length);
  for (let i = 0; i < 128 && peer.send(input); i++) await tick();
  assert.match(error.message, /too slow/);
  assert.ok(socket.bufferedAmount <= 1024 * 1024);
  assert.equal(peer.send(input), false);
});
