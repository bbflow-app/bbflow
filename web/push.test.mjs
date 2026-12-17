import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';

test('the worker displays a push immediately and opens or focuses the target', async () => {
  const handlers = {};
  const origin = 'https://test.example.ts.net';
  const path = '/sessions/chat';
  let shown, opened, focused;
  const windows = [];
  const self = {
    location: { origin },
    addEventListener: (event, handler) => { handlers[event] = handler; },
    registration: { showNotification: async (title, options) => { shown = { title, ...options }; } },
    clients: { matchAll: async () => windows, openWindow: async url => { opened = url; } },
  };
  runInNewContext(readFileSync(new URL('./push.js', import.meta.url), 'utf8'), { self, URL });
  let work;
  const waitUntil = promise => { work = promise; };
  handlers.push({ data: { json: () => ({ body: 'Chat turn finished', path }) }, waitUntil });
  await work;
  assert.equal(shown.body, 'Chat turn finished');
  assert.equal(shown.title, 'bbflow');
  const click = async data => {
    handlers.notificationclick({ notification: { data, close() {} }, waitUntil });
    await work;
  };
  await click(shown.data);
  assert.equal(opened, origin + path);
  windows.push({ url: opened, focus() { focused = true; } });
  opened = undefined;
  await click(shown.data);
  assert.ok(focused);
  focused = false;
  windows[0].url = origin + path + '?debug_time=06';
  await click(shown.data);
  assert.ok(focused);
  assert.equal(opened, undefined);
  focused = false;
  await click('/sessions/another');
  assert.equal(focused, false);
  assert.equal(opened, origin + '/sessions/another');
  windows[0].url += '&other=1';
  await click(shown.data);
  assert.equal(focused, false);
  assert.equal(opened, origin + path);
  opened = undefined;
  await click('https://other.example.com');
  assert.equal(opened, undefined);
});
