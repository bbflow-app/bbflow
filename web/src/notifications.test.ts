import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mountPage, node } from './test/page.js';
import { inputVisible, NotificationSettings } from './notifications.js';
import type { RequestFor } from './gen/api.js';
import type { call, ServerInfo } from './protocol.js';

const server: ServerInfo = { pid: 1, executable: '', protocol: 'test', instance: 'test', port: 1234, dataDir: '/fixture' };
const tick = () => new Promise(resolve => setTimeout(resolve, 0));

function setup() {
  mountPage();
  const settings = new NotificationSettings();
  const card = node('settings-notifications');
  const toggle = () => card.querySelector<HTMLButtonElement>('[role=switch]')!;
  const button = () => card.querySelector<HTMLButtonElement>('button:not([role])')!;
  const requests: RequestFor[] = [];
  let enabled = false, subscribed = false, rejectTest = false;
  const endpoint = 'https://web.push.apple.com/synthetic';
  const subscription = {
    endpoint, toJSON: () => ({ keys: { auth: 'auth', p256dh: 'key' } }),
    async unsubscribe() { subscribed = false; },
  };
  const pushManager = {
    async getSubscription() { return subscribed ? subscription : null; },
    async subscribe(options: PushSubscriptionOptionsInit) {
      assert.deepEqual(options, { userVisibleOnly: true, applicationServerKey: 'public' });
      subscribed = true;
      return subscription;
    },
  };
  const serviceWorker = { async register(path: string) { assert.equal(path, '/push.js'); }, ready: Promise.resolve({ pushManager }) };
  Object.defineProperty(window.navigator, 'serviceWorker', { value: serviceWorker });
  for (const [key, value] of Object.entries({ PushManager: class {}, Notification: { permission: 'default' }, isSecureContext: true })) {
    Object.defineProperty(window, key, { value, configurable: true });
  }
  const send = (async (_: ServerInfo, request: RequestFor) => {
    requests.push(request);
    switch (request.operation) {
      case 'push-key': return { publicKey: 'public' };
      case 'push-test':
        if (rejectTest) throw new Error('Push failed.');
        return { accepted: true };
      case 'push-status': return { enabled };
      case 'push-subscribe': enabled = true; return { enabled };
      case 'push-unsubscribe': enabled = false; return { enabled };
      default: throw new Error('Unexpected RPC');
    }
  }) as typeof call;
  return { card, toggle, button, requests, endpoint, subscribed: () => subscribed, expire: () => { enabled = false; }, open: () => settings.open(server, send), fail: () => { rejectTest = true; } };
}

test('chat notifications start off, persist, test this device immediately and turn off', async () => {
  const { open, card, toggle, button, requests, endpoint, fail } = setup();
  await open();
  assert.equal(toggle().getAttribute('aria-checked'), 'false');
  assert.ok(button().disabled);
  toggle().click();
  await tick();
  assert.deepEqual(requests.at(-1), { operation: 'push-subscribe', endpoint, auth: 'auth', p256dh: 'key' });
  await open();
  assert.equal(toggle().getAttribute('aria-checked'), 'true');
  assert.equal(button().textContent, 'Test');
  button().click();
  assert.deepEqual(requests.at(-1), { operation: 'push-test', endpoint });
  await tick();
  assert.match(card.textContent!, /accepted/);
  fail();
  button().click();
  await tick();
  assert.match(card.textContent!, /Push failed/);
  assert.doesNotMatch(card.textContent!, /accepted/);
  toggle().click();
  await tick();
  assert.deepEqual(requests.at(-1), { operation: 'push-unsubscribe', endpoint });
  assert.ok(button().disabled);
  assert.equal(toggle().getAttribute('aria-checked'), 'false');
});

test('Safari on iPhone explains how to install the web app before enabling push', async () => {
  const { open, toggle, button, card, requests } = setup();
  Object.defineProperty(window.navigator, 'userAgent', { value: 'iPhone' });
  await open();
  assert.match(card.textContent!, /Add to Home Screen/);
  assert.ok(toggle().disabled && button().disabled);
  assert.deepEqual(requests, []);
});

test('an expired subscription does not leave the switch on or reuse the old endpoint', async () => {
  const { open, toggle, button, expire, subscribed } = setup();
  await open();
  toggle().click();
  await tick();
  assert.ok(subscribed());
  expire();
  await open();
  assert.equal(toggle().getAttribute('aria-checked'), 'false');
  assert.ok(button().disabled);
  assert.ok(!subscribed());
});

test('only a visible prompt in a focused view counts as viewed', () => {
  mountPage();
  document.hasFocus = () => true;
  const view = { live: true, ready: true, buffer: { viewportY: 10, baseY: 10 } };
  assert.equal(inputVisible(view), false);
  Object.defineProperty(node('terminal'), 'offsetWidth', { value: 400 });
  assert.equal(inputVisible(view), true);
  assert.equal(inputVisible({ ...view, live: false }), false);
  assert.equal(inputVisible({ ...view, ready: false }), false);
  assert.equal(inputVisible({ ...view, buffer: undefined }), false);
  node('terminal-pane').setAttribute('inert', '');
  assert.equal(inputVisible(view), false);
  node('terminal-pane').removeAttribute('inert');
  const root = node('terminal');
  // A short view can show the prompt above the blank rows of a taller terminal.
  Object.defineProperties(root, { scrollHeight: { value: 791 }, clientHeight: { value: 249 } });
  root.scrollTop = 8;
  assert.equal(inputVisible(view), true);
  view.buffer.viewportY = 9;
  assert.equal(inputVisible(view), false);

  const chat = node('chat-view');
  chat.getBoundingClientRect = () => new window.DOMRect(0, 30, 400, 100);
  assert.equal(inputVisible('chat'), false);
  const card = document.createElement('div');
  card.className = 'chat-permission';
  chat.append(card);
  card.getBoundingClientRect = () => new window.DOMRect(0, 130, 300, 60);
  assert.equal(inputVisible('chat'), false);
  card.getBoundingClientRect = () => new window.DOMRect(0, 100, 300, 60);
  assert.equal(inputVisible('chat'), true);
  const main = chat.closest('main')!;
  main.setAttribute('inert', '');
  assert.equal(inputVisible('chat'), false);
  main.removeAttribute('inert');
  assert.equal(inputVisible('chat'), true);
  const dialog = document.createElement('dialog');
  document.body.append(dialog);
  dialog.open = true;
  assert.equal(inputVisible('chat'), false);
  dialog.remove();
  document.hasFocus = () => false;
  assert.equal(inputVisible('chat'), false);
  document.hasFocus = () => true;
  Object.defineProperty(document, 'hidden', { value: true });
  assert.equal(inputVisible('chat'), false);
});
