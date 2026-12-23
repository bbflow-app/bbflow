import { test, type TestContext } from 'node:test';
import { Window, type HTMLButtonElement } from 'happy-dom';
import { create } from '@bufbuild/protobuf';
import { SettingsSchema } from './gen/bbflow/v1/model_pb.js';
import { readSettings, type RequestFor } from './gen/api.js';
import { transport, type ServerInfo, type Tool, type ToolUsage } from './protocol.js';
import assert from 'node:assert/strict';
import { setPlugins } from './plugins.js';
import { checkedText, left, level, resetText, untilText, UsageDialog, usageTools, windowName } from './usage.js';

function tool(type: string, name: string, origin: Tool['origin'] = 'builtin', enabled = true): Tool {
  return {
    id: `${origin === 'external' ? 'plugin' : 'builtin'}-${type}`, name, command: type, type, origin, enabled,
    profiles: [], defaultProfile: '', path: '', firstMessage: 'manual',
  };
}

test('only enabled plugin tools whose plugin declares usage get a check', () => {
  setPlugins([
    { id: 'codex', name: 'Codex', permissions: [], inputs: [], origin: 'builtin', program: 'codex', hasSession: true, hasUsage: true },
    { id: 'claude', name: 'Claude Code', permissions: [], inputs: [], origin: 'builtin', program: 'claude', hasSession: true, hasUsage: true },
    { id: 'agy', name: 'Antigravity', permissions: [], inputs: [], origin: 'builtin', program: 'agy', hasSession: true, hasUsage: true },
    { id: 'apple', name: 'Apple Foundation Models', permissions: [], inputs: [], origin: 'builtin', program: '/usr/bin/fm', hasSession: false, hasTitle: true },
    { id: 'acme/metered', name: 'Acme Metered', permissions: [], inputs: [], origin: 'external', program: 'acme-m', hasSession: true, hasUsage: true },
    { id: 'acme/minimal', name: 'Acme Minimal', permissions: [], inputs: [], origin: 'external', program: 'acme-min', hasSession: true },
  ]);
  const tools = [
    tool('codex', 'Codex'), tool('claude', 'Claude Code'), tool('agy', 'Antigravity', 'builtin', false),
    tool('apple', 'Apple Foundation Models'),
    tool('acme/metered', 'Acme Metered', 'external'),
    tool('acme/minimal', 'Acme Minimal', 'external'),
    tool('', 'Shell'),
  ];
  assert.deepEqual(usageTools(tools).map(item => item.name), ['Acme Metered', 'Claude Code', 'Codex']);
  assert.deepEqual(usageTools([...tools, tool('agy', 'Antigravity')]).map(item => item.type), ['acme/metered', 'agy', 'claude', 'codex']);
});

test('a limit shows the part that is left, and its level', () => {
  assert.equal(left({ label: '5-hour', used: 38 }), 62);
  assert.equal(left({ label: '5-hour', used: 80.6 }), 19);
  assert.equal(left({ label: '5-hour', used: 120 }), 0);
  assert.equal(level({ label: '5-hour', used: 80 }), 'ok');
  assert.equal(level({ label: '5-hour', used: 81 }), 'low');
  assert.equal(level({ label: '5-hour', used: 99.6 }), 'empty');
  assert.equal(windowName({ label: 'Weekly', used: 0 }), 'Weekly');
  assert.equal(windowName({ label: 'Weekly', model: 'Fable', used: 0 }), 'Weekly (Fable)');
});

test('a reset tells its time and the time until it', () => {
  assert.equal(untilText(48 * 60000), 'in 48 min');
  assert.equal(untilText((3 * 60 + 52) * 60000), 'in 3 h 52 min');
  assert.equal(untilText(5 * 3600000), 'in 5 h');
  assert.equal(untilText((5 * 24 + 14) * 3600000), 'in 5 d 14 h');
  assert.equal(untilText(2 * 86400000), 'in 2 d');
  assert.equal(untilText(-60000), 'in 0 min');
  const now = new Date(2026, 10, 25, 2, 36);
  // The time zone of the computer sets the local times. A space before AM can be a narrow
  // no-break space.
  assert.match(resetText(new Date(2026, 10, 25, 6, 32).toISOString(), now, 'en-US'), /^Resets 6:32\s?AM · in 3 h 56 min$/);
  assert.match(resetText(new Date(2026, 10, 27, 9, 0).toISOString(), now, 'en-US'), /^Resets Fri 9:00\s?AM · in 2 d 6 h$/);
  assert.match(resetText(new Date(2026, 11, 9, 9, 0).toISOString(), now, 'en-US'), /^Resets Dec 9, 9:00\s?AM · in 14 d 6 h$/);
  assert.equal(resetText(undefined, now), '');
  assert.equal(resetText('soon', now), '');
  assert.match(checkedText(new Date(2026, 10, 25, 10, 41).toISOString(), 'en-US'), /^10:41\s?AM$/);
  assert.equal(checkedText(''), '');
});

const a = tool('acme/a', 'A', 'external');
const b = tool('acme/b', 'B', 'external');
const settings = (...tools: Tool[]) => ({ ...readSettings(create(SettingsSchema)), tools });

function fixture(t: TestContext, tools = [a, b]) {
  const window = new Window();
  const { document, HTMLDialogElement } = window;
  Object.assign(globalThis, { document, HTMLDialogElement });
  t.after(() => {
    Reflect.deleteProperty(globalThis, 'document');
    Reflect.deleteProperty(globalThis, 'HTMLDialogElement');
    window.close();
  });
  const dialog = document.createElement('dialog');
  dialog.id = 'usage-dialog';
  document.body.append(dialog);
  setPlugins(tools.map(tool => ({
    id: tool.type, name: tool.name, origin: tool.origin, program: tool.command, inputs: [], permissions: [], hasUsage: true,
  })));
  const calls: { request: RequestFor<'tool-usage'>, resolve(report: ToolUsage): void, reject(error: Error): void }[] = [];
  const server: ServerInfo = { instance: 'usage-test', protocol: '', pid: 1, dataDir: '', port: 1, executable: '' };
  t.mock.method(transport, 'unary', (_server: ServerInfo, request: RequestFor<'settings-get' | 'tool-usage'>) => {
    if (request.operation === 'settings-get') return Promise.resolve(settings(...tools));
    return new Promise<ToolUsage>((resolve, reject) => calls.push({ request, resolve, reject }));
  });
  const usage = new UsageDialog({ server: () => server, settings() {} });
  const check = () => document.querySelector<HTMLButtonElement>('#usage-check')!;
  return { dialog, usage, calls, check };
}

test('a plugin change replaces the checks of an open dialog and ignores earlier replies', async t => {
  const { dialog, usage, calls, check } = fixture(t);
  usage.update(settings(a));
  assert.equal(calls.length, 0);
  await usage.open();
  assert.deepEqual(calls.map(call => call.request.toolType), ['acme/a', 'acme/b']);
  usage.update(settings(b));
  assert.deepEqual(calls.map(call => call.request.toolType), ['acme/a', 'acme/b', 'acme/b']);
  calls[0]!.resolve({ type: a.type, plan: 'old a', groups: [] });
  calls[1]!.resolve({ type: b.type, plan: 'old b', groups: [] });
  await Promise.resolve();
  assert.ok(dialog.querySelector('.usage-plan') === null);
  assert.deepEqual([...dialog.querySelectorAll('h3')].map(node => node.textContent), ['B']);
  assert.equal(check().disabled, true);
  calls[2]!.resolve({ type: b.type, plan: 'new', groups: [] });
  await Promise.resolve();
  assert.equal(dialog.querySelector('.usage-plan')?.textContent, 'NEW');
  check().click();
  assert.deepEqual(calls.slice(3).map(call => call.request), [{ operation: 'tool-usage', toolType: b.type, refresh: true }]);
  usage.update(settings());
  assert.equal(check().disabled, true);
  assert.equal(dialog.querySelector('.form-help')?.textContent, 'No tool with a usage check is on.');
});

test('checks finish independently and show earlier values with a warning', async t => {
  const { dialog, usage, calls, check } = fixture(t);
  await usage.open();
  assert.equal(dialog.open, true);
  assert.equal(check().textContent, 'Checking…');
  assert.deepEqual(calls.map(call => call.request.refresh), [false, false]);
  calls[1]!.resolve({
    type: b.type, checked: '2026-10-25T10:41:00Z', error: 'Offline',
    groups: [{ windows: [{ label: 'Weekly', model: 'Example', used: 85 }] }],
  });
  await Promise.resolve();
  assert.equal(check().disabled, true);
  assert.equal(dialog.querySelectorAll('[aria-busy="true"]').length, 1);
  const meter = dialog.querySelector('.usage-window.low [role="meter"]');
  assert.equal(meter?.getAttribute('aria-label'), 'Weekly (Example) limit left');
  assert.equal(meter?.getAttribute('aria-valuenow'), '15');
  assert.match(dialog.querySelector('.form-warning')!.textContent, /These values are from .*Offline/);
  calls[0]!.reject(new Error('Failed <b>check</b>'));
  await Promise.resolve();
  assert.equal(dialog.querySelector('.form-error')?.textContent, 'Failed <b>check</b>');
  assert.equal(check().disabled, false);
  assert.equal(check().textContent, 'Check now');
  check().click();
  assert.equal(check().disabled, true);
  assert.ok(dialog.querySelector('[role="meter"]') === meter);
});

test('manual resets show the reported count and known dates and disappear without a count', async t => {
  const { dialog, usage, calls, check } = fixture(t);
  await usage.open();
  const expiry = '2026-12-25T17:15:00Z';
  const report = { type: a.type, groups: [{ windows: [{ label: 'Weekly', used: 20 }] }] };
  calls[0]!.resolve({ ...report, resetCredits: { availableCount: 3, expirations: [expiry] } });
  calls[1]!.resolve({ type: b.type, groups: [] });
  await Promise.resolve();
  assert.match(dialog.textContent, /Manual resets/);
  assert.equal(dialog.querySelector('time')?.dateTime, expiry);
  assert.equal(dialog.querySelector('time')?.textContent,
    `Expires ${new Date(expiry).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}`);
  assert.deepEqual([...dialog.querySelectorAll('.usage-left')].map(e => e.textContent), ['80% left', '3 left']);
  check().click();
  calls[2]!.resolve({ ...report, resetCredits: { availableCount: 0, expirations: [] } });
  calls[3]!.resolve({ type: b.type, groups: [] });
  await Promise.resolve();
  assert.ok(dialog.querySelector('time') === null);
  assert.equal(dialog.querySelector('.usage-expirations + .usage-left')?.textContent, '0 left');
  check().click();
  calls[4]!.resolve(report);
  await Promise.resolve();
  assert.doesNotMatch(dialog.textContent, /Manual resets/);
});

test('closing Usage ignores late replies and reopening starts fresh checks', async t => {
  const { dialog, usage, calls } = fixture(t);
  await usage.open();
  dialog.querySelector<HTMLButtonElement>('#usage-close')!.click();
  assert.equal(dialog.open, false);
  calls[0]!.resolve({ type: a.type, plan: 'old', groups: [] });
  await Promise.resolve();
  assert.ok(dialog.querySelector('.usage-plan') === null);
  await usage.open();
  calls[1]!.reject(new Error('Old failure'));
  await Promise.resolve();
  assert.ok(dialog.querySelector('.form-error') === null);
  assert.equal(calls.length, 4);
  dialog.querySelector<HTMLButtonElement>('#usage-done')!.click();
  assert.equal(dialog.open, false);
});

test('Claude distinguishes zero usage, last known readings, missing limits and expired windows', async t => {
  const { dialog, usage, calls, check } = fixture(t, [tool('claude', 'Claude Code')]);
  await usage.open();
  const now = Date.now();
  const observed = new Date(now - 5 * 60000).toISOString();
  const resets = new Date(now + 3600000).toISOString();
  const current = new Date(now).toISOString();
  calls[0]!.resolve({ type: 'claude', checked: current, groups: [{ windows: [
    { label: '5-hour', used: 97, observed, resets },
    { label: 'Weekly', used: 0, observed: current, resets },
  ] }] });
  await Promise.resolve();
  assert.match(dialog.textContent, /3% leftLast known .*Resets/);
  assert.match(dialog.textContent, /100% leftAs of /);
  assert.doesNotMatch(dialog.textContent, /Checked/);
  check().click();
  calls[1]!.resolve({ type: 'claude', error: 'Offline', groups: [{ windows: [
    { label: '5-hour', used: 100, observed, resets },
    { label: 'Weekly', used: 0, observed, resets: new Date(now - 1000).toISOString() },
  ] }] });
  await Promise.resolve();
  assert.equal(dialog.querySelectorAll('[role="meter"]').length, 1);
  assert.match(dialog.textContent, /0% leftLast known .*WeeklyUnavailableOffline/);
  check().click();
  calls[2]!.resolve({ type: 'claude', groups: [], error: 'No current plan limits' });
  await Promise.resolve();
  assert.equal(dialog.querySelectorAll('.usage-unavailable').length, 2);
  assert.equal(dialog.querySelectorAll('[role="meter"]').length, 0);
  assert.doesNotMatch(dialog.textContent, /100% left/);
});
