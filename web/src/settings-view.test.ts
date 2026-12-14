import { mountPage, node } from './test/page.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { SettingsView } from './settings.js';
import { forgetModelLists } from './model-choice.js';
import { allPlugins, applyPluginsRevision, setPlugins } from './plugins.js';
import { ConnectionError } from './protocol.js';

import { create } from '@bufbuild/protobuf';
import { ManifestSchema, SettingsSchema } from './gen/bbflow/v1/model_pb.js';
import { readManifest, readSettings, type Operation, type RequestFor, type Replies } from './gen/api.js';
import type { call, PluginDescriptor, Profile, ServerInfo, Settings, TitleTool, Tool, ToolPreviewRequest } from './protocol.js';

const fixturePlugins: PluginDescriptor[] = [
  {
    inputs: [], id: 'codex', name: 'Codex', origin: 'builtin' as const, program: 'codex', hasSession: true,
    models: { source: 'command', effort: { style: 'separate', defaultChoices: ['low', 'medium', 'high', 'xhigh', 'max'] } },
    permissions: [
      { value: 'ask', label: 'Ask for approval' },
      { value: 'approve-for-me', label: 'Approve for me' },
      { value: 'read-only', label: 'Read Only' },
      { value: 'full-access', label: 'Full Access' },
    ],
    firstMessage: true, hasUsage: true, hasTitle: true, titleUsesPath: true,
  },
  {
    inputs: [], id: 'claude', name: 'Claude Code', origin: 'builtin' as const, program: 'claude', hasSession: true,
    models: { source: 'static', effort: { style: 'separate', defaultChoices: ['low', 'medium', 'high', 'xhigh', 'max'] } },
    permissions: [
      { value: 'manual', label: 'Manual' },
      { value: 'accept-edits', label: 'Accept edits' },
      { value: 'plan', label: 'Plan' },
      { value: 'auto', label: 'Auto' },
      { value: 'dont-ask', label: "Don't Ask" },
      { value: 'bypass-permissions', label: 'Bypass Permissions' },
    ],
    firstMessage: true, hasUsage: true, hasTitle: true, titleUsesPath: true,
  },
  {
    inputs: [], id: 'agy', name: 'Antigravity', origin: 'builtin' as const, program: 'agy', hasSession: true,
    models: { source: 'command', effort: { defaultChoices: [], style: 'model-suffix' } },
    permissions: [
      { value: 'accept-edits', label: 'Accept edits' },
      { value: 'auto', label: 'Auto' },
      { value: 'plan', label: 'Plan' },
      { value: 'skip-permissions', label: 'Skip permissions' },
    ],
    firstMessage: true, hasUsage: true,
  },
  {
    permissions: [], inputs: [], id: 'apple', name: 'Apple Foundation Models', origin: 'builtin' as const, program: '/usr/bin/fm',
    hasSession: false, hasTitle: true, titleUsesPath: false,
  },
  {
    inputs: [], id: 'acme/demo', name: 'Acme Demo', origin: 'external' as const, program: 'acme-demo', hasSession: true,
    models: { source: 'command' },
    permissions: [{ value: 'safe', label: 'Safe' }],
    firstMessage: true,
  },
  { inputs: [], permissions: [], id: 'acme/local', name: 'Acme Local', origin: 'external' as const, program: '/opt/acme/local', hasSession: true },
  { inputs: [], permissions: [], id: 'acme/steps', name: 'Acme Steps', origin: 'external' as const, program: 'acme-steps', hasSession: true, firstMessage: true, startupSteps: true, messageStep: true },
];

function previewReply(req: ToolPreviewRequest) {
  if (req.titleTool === 'codex' && req.model === 'rejected') return { command: 'codex exec', error: 'Codex has no model "rejected"' };
  if (req.titleTool === 'codex') {
    const parts = ['codex exec'];
    if (req.model) parts.push(`--model ${req.model}`);
    if (req.effort) parts.push(`-c model_reasoning_effort=${req.effort}`);
    parts.push('-');
    return { command: parts.join(' ') };
  }
  const plugin = fixturePlugins.find(p => p.id === req.toolType);
  const prog = req.path || plugin?.program || req.toolType;
  const parts = [req.base || (req.toolType === 'codex' ? `${prog} --no-alt-screen` : prog)];
  if (req.model) parts.push(`--model ${req.model}`);
  if (req.effort) parts.push(req.toolType === 'codex' ? `-c model_reasoning_effort=${req.effort}` : `--effort ${req.effort}`);
  if (req.permission === 'approve-for-me') parts.push('--approve-for-me');
  if (req.permission === 'safe') parts.push('--safe');
  return { command: parts.join(' ') };
}

const control = (id: string) => node<HTMLButtonElement | HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>(id);
const field = (id: string) => node<HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement>(id);
const button = (id: string) => node<HTMLButtonElement>(id);
const change = (id: string) => node(id).dispatchEvent(new window.Event('change', { bubbles: true }));
const submit = (id: string) => node(id).dispatchEvent(new window.Event('submit', { bubbles: true, cancelable: true }));
const press = (id: string, key: string) => node(id).dispatchEvent(new window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
const options = (id: string) => Array.from(node<HTMLSelectElement>(id).options);
const shownNotes = () => Array.from(node('title-notes').children).filter(note => !note.hasAttribute('hidden')).map(note => note.id);
const current = (view: SettingsView) => view['saves'].saved!;
const updateSettings = (view: SettingsView, settings: Settings) => view['saves'].update(settings);

const agent = { id: 'a', name: 'Agent', command: 'agent', type: 'agent', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' as const };
const other = { id: 'b', name: 'Other', command: 'other', type: 'other', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' as const };
const saved: Settings = { ...readSettings(create(SettingsSchema)), revision: 4, appearance: 'system', defaultTool: '', worktree: false, base: 'HEAD', tools: [agent, other],
  titleTool: 'none', titleModel: '', titleEffort: '', updateCheck: true, port: 0, remoteOn: false, remoteHost: '', remoteLogin: '',
  prompts: [{ id: 'p1', name: 'Review PR', text: 'Review PR #', group: '' }, { id: 'p2', name: 'Run checks', text: 'Run make test.', group: '' }], promptGroups: [] };
const server: ServerInfo = { pid: 1, executable: '', protocol: 'test', instance: 'test', port: 50000, dataDir: '/fixture' };
const tick = () => new Promise<void>(resolve => setImmediate(resolve));

// setup opens the Settings view with the saved settings. Each server call waits in
// pending until the fixture sends its reply with reply or fail.
async function setup(titleTools: TitleTool[] = [{ id: 'codex', name: 'Codex', command: 'codex exec' }]) {
  // Each test starts without the model lists or plugin cache of an earlier test.
  forgetModelLists();
  setPlugins([], -1);
  mountPage();
  const pending: { request: RequestFor, resolve(value: unknown): void, reject(error: Error): void }[] = [];
  const plugins = { revision: 1, plugins: fixturePlugins, preview: previewReply };
  const send = (async (_target: ServerInfo, request: RequestFor) => {
    if (request.operation === 'plugin-list') return { revision: plugins.revision, plugins: structuredClone(plugins.plugins) };
    if (request.operation === 'tool-preview') return plugins.preview(request);
    return new Promise((resolve, reject) => pending.push({ request, resolve, reject }));
  }) as typeof call;
  const take = (operation: Operation) => {
    const index = pending.findIndex(call => call.request.operation === operation);
    assert.ok(index >= 0, `no ${operation} request waits`);
    return pending.splice(index, 1)[0]!;
  };
  // A save returns the sent settings with the next revision unless the test supplies a reply.
  async function reply<K extends Operation>(operation: K, result?: Replies[K]): Promise<RequestFor<K>> {
    const call = take(operation);
    const request = call.request;
    if (request.operation === 'settings-save' && !result) {
      call.resolve({ ...request.settings, revision: request.settings.revision + 1 });
    } else {
      assert.ok(result);
      call.resolve(result);
    }
    await tick();
    return request as RequestFor<K>;
  }
  const fail = async (operation: Operation, message: string) => {
    take(operation).reject(new Error(message));
    await tick();
  };
  const toasts: string[][] = [];
  const savedTools: Tool[][] = [], savedPlugins: string[][] = [];
  const view = new SettingsView(() => server, () => {}, (title, detail) => toasts.push([title, detail]),
    settings => { savedTools.push(settings.tools); savedPlugins.push(allPlugins().map(plugin => plugin.id)); }, send);
  const opening = view.open();
  await tick();
  await reply('title-tools', { tools: titleTools, sample: 'Sample' });
  await reply('settings-get', structuredClone(saved));
  await opening;
  await reply('tool-check', { installed: {} });
  // type enters text in a field, as the keyboard does.
  const type = (id: string, text: string) => {
    field(id).value = text;
    field(id).dispatchEvent(new window.Event('input', { bubbles: true }));
  };
  // reopen opens Settings again after a close.
  const reopen = async () => {
    const opened = view.open();
    await tick();
    if (pending.some(call => call.request.operation === 'settings-get')) await reply('settings-get', structuredClone(current(view)));
    await opened;
    if (pending.some(call => call.request.operation === 'tool-check')) await reply('tool-check', { installed: {} });
  };
  return { pending, view, toasts, savedTools, savedPlugins, reply, fail, type, reopen, plugins };
}

// editPath opens the editor of a tool and enters a CLI path.
function editPath(type: (id: string, text: string) => void, id: string, path: string) {
  button(`tool-edit-${id}`).click();
  type('tool-path', path);
}

test('a tool save that fails after Done shows a toast that names the action', async () => {
  const { view, toasts, fail, type, reopen } = await setup();
  editPath(type, 'a', '/opt/agent');
  assert.equal(node('settings-status').textContent, 'Not saved: Edit of Agent');
  submit('tool-editor');
  await tick();
  // The user clicks Done before the reply. The close discards the editor.
  view.close();
  await fail('settings-save', 'database is locked');
  assert.deepEqual(toasts, [['The edit of “Agent” did not save.', 'database is locked']]);
  assert.ok(node('tool-editor-error').hidden, 'the error went to the hidden editor');
  assert.ok(!node<HTMLDialogElement>('tool-editor-dialog').open);
  assert.ok(!view.unsaved);
  assert.ok(node('tool-error').hidden);

  // A reply after the user opened Settings again also goes to a toast. The row has no
  // entry of that save any more.
  await reopen();
  editPath(type, 'a', '/opt/agent');
  submit('tool-editor');
  await tick();
  view.close();
  await reopen();
  await fail('settings-save', 'database is locked');
  assert.equal(toasts.length, 2);
  assert.ok(node('tool-editor-error').hidden);
});

test('a tool save that fails in Settings shows its error in the editor', async () => {
  const { toasts, fail, type } = await setup();
  editPath(type, 'a', '/opt/agent');
  submit('tool-editor');
  await tick();
  await fail('settings-save', 'database is locked');
  assert.deepEqual(toasts, []);
  assert.ok(!node('tool-editor-error').hidden);
  assert.equal(node('tool-editor-error').textContent, 'database is locked');
  // An error keeps the entered values and the editor.
  assert.equal(field('tool-path').value, '/opt/agent');
  assert.ok(node<HTMLDialogElement>('tool-editor-dialog').open);
});

test('Add tool opens the manifest editor in a dialog, and Edit opens the editor of a tool', async () => {
  const { type } = await setup();
  node('tool-add').click();
  // Add tool opens the manifest editor as a dialog. Add tool waits while the dialog is open.
  assert.ok(node<HTMLDialogElement>('tool-editor-dialog').open);
  assert.equal(node('tool-editor-title').textContent, 'Add tool');
  assert.ok(node('tool-editor').hidden && !node('plugin-editor').hidden);
  assert.ok(control('tool-add').disabled, 'Add tool waits while the editor is open');
  type('plugin-json', '{');
  assert.equal(node('settings-status').textContent, 'Not saved: New plugin');

  // Escape closes the dialog like Cancel.
  const prevented = !node('tool-editor-dialog').dispatchEvent(new window.Event('cancel', { cancelable: true }));
  assert.ok(prevented && !node<HTMLDialogElement>('tool-editor-dialog').open);
  assert.equal(node('settings-status').textContent, '');
  assert.ok(!control('tool-add').disabled);

  // An edit opens the editor of the tool with its saved values.
  button('tool-edit-a').click();
  assert.equal(node('tool-editor-title').textContent, 'Edit of Agent');
  assert.ok(!node('tool-editor').hidden && node('plugin-editor').hidden);
});

test('a corrected port that saves after Done gives no toast', async () => {
  const { view, toasts, reply, type } = await setup();
  type('settings-port', '80');
  submit('settings-port-form');
  assert.ok(!node('settings-port-error').hidden);
  // The new text hides the error of the earlier text.
  type('settings-port', '45050');
  assert.ok(node('settings-port-error').hidden);
  // The click on Done takes focus from the field, and the field saves.
  change('settings-port');
  await tick();
  view.close();
  const request = await reply('settings-save');
  assert.equal(request.settings.port, 45050);
  assert.deepEqual(toasts, []);
  assert.equal(field('settings-port').value, '45050');
  assert.ok(!view.unsaved);
});

test('a port that the server rejects gives one toast, before or after Done', async () => {
  const { view, toasts, fail, type, reopen } = await setup();
  const rejection = 'web browsers do not open port 6000; choose another port';
  // The reply comes between the blur and the click on Done.
  type('settings-port', '6000');
  change('settings-port');
  await tick();
  await fail('settings-save', rejection);
  assert.ok(!node('settings-port-error').hidden);
  view.close();
  assert.deepEqual(toasts, [['The port did not save.', rejection]]);
  assert.equal(field('settings-port').value, '');
  assert.ok(!view.unsaved);

  // The reply comes after the click on Done.
  await reopen();
  type('settings-port', '6000');
  change('settings-port');
  await tick();
  view.close();
  assert.equal(toasts.length, 1);
  await fail('settings-save', rejection);
  assert.deepEqual(toasts[1], ['The port did not save.', rejection]);
  assert.equal(toasts.length, 2);
  assert.ok(!view.unsaved);

  // Text that is not a port gets the range message.
  await reopen();
  type('settings-port', '80');
  change('settings-port');
  view.close();
  assert.match(toasts[2]![1]!, /^Enter a port from 1024 to 65535/);
  assert.equal(toasts.length, 3);
});

test('a default that the server rejects does not stay after Escape or Done', async () => {
  const { view, toasts, reply, fail, type, reopen } = await setup();
  type('settings-base', 'bad');
  submit('settings-form');
  await tick();
  await fail('settings-save', 'invalid default Git base');
  assert.equal(node('settings-status').textContent, 'Not saved: Starting branch or commit');
  press('settings-base', 'Escape');
  assert.equal(field('settings-base').value, 'HEAD');
  assert.equal(node('settings-status').textContent, '');
  assert.ok(node('settings-error').hidden);

  // The reply comes after the click on Done.
  type('settings-base', 'bad');
  change('settings-base');
  await tick();
  view.close();
  await fail('settings-save', 'invalid default Git base');
  assert.deepEqual(toasts, [['A setting did not save.', 'invalid default Git base']]);
  assert.ok(!view.unsaved);

  // The rejected value does not join a later save.
  await reopen();
  assert.equal(field('settings-base').value, 'HEAD');
  field('settings-appearance').value = 'dark';
  change('settings-appearance');
  await tick();
  const request = await reply('settings-save');
  assert.equal(request.settings.base, 'HEAD');
  assert.equal(request.settings.appearance, 'dark');
});

test('a title tool change that fails after Done leaves no entry', async () => {
  const { view, toasts, reply, fail } = await setup();
  field('title-tool').value = 'codex';
  change('title-tool');
  assert.equal(node('settings-status').textContent, 'Not saved: Automatic titles');
  node('title-model-save').click();
  await tick();
  view.close();
  await fail('title-tool-set', 'Codex is not signed in.');
  await reply('settings-get', structuredClone(saved));
  assert.deepEqual(toasts, [['Automatic titles did not save.', 'Codex is not signed in.']]);
  assert.equal(field('title-tool').value, 'none');
  assert.ok(!view.unsaved);
});

const switchState = () => [node('settings-remote-switch').getAttribute('aria-checked'), node('settings-remote-switch').textContent];

test('each remote access field saves on Enter or blur, and the switch saves at once', async () => {
  const { pending, view, toasts, reply, type } = await setup();
  assert.equal(node('settings-remote-status').textContent, '');
  type('settings-remote-host', ' My-Mac.Example.ts.net ');
  assert.equal(node('settings-status').textContent, 'Not saved: Tailscale host name');
  assert.equal(pending.length, 0);
  // The host name saves alone when the field loses focus. The fields take input during
  // the save.
  change('settings-remote-host');
  await tick();
  assert.ok(!control('settings-remote-host').disabled && !control('settings-remote-login').disabled);
  const sent = (pending[0]!.request as RequestFor<'settings-save'>).settings;
  assert.deepEqual([sent.remoteHost, sent.remoteLogin, sent.remoteOn], ['My-Mac.Example.ts.net', '', false]);
  // The server saves the host name in lower case.
  await reply('settings-save', { ...sent, remoteHost: 'my-mac.example.ts.net', revision: sent.revision + 1 });
  assert.equal(field('settings-remote-host').value, 'my-mac.example.ts.net');
  // Enter saves the login. The blur after it sends no second save.
  type('settings-remote-login', 'user@example.com');
  assert.equal(node('settings-status').textContent, 'Not saved: Tailscale login');
  press('settings-remote-login', 'Enter');
  change('settings-remote-login');
  await tick();
  assert.equal(pending.length, 1);
  const login = await reply('settings-save');
  assert.deepEqual([login.settings.remoteHost, login.settings.remoteLogin], ['my-mac.example.ts.net', 'user@example.com']);
  // The saves do not turn the switch on.
  assert.equal(node('settings-remote-status').textContent, '');
  assert.deepEqual(switchState(), ['false', '']);
  assert.equal(node('settings-status').textContent, '');
  assert.ok(!view.unsaved);

  // The switch saves at once, with the saved values.
  node('settings-remote-switch').click();
  await tick();
  assert.ok(control('settings-remote-switch').disabled);
  const switched = (pending[0]!.request as RequestFor<'settings-save'>).settings;
  assert.deepEqual([switched.remoteOn, switched.remoteHost, switched.remoteLogin], [true, 'my-mac.example.ts.net', 'user@example.com']);
  await reply('settings-save');
  assert.deepEqual(switchState(), ['true', '']);
  assert.equal(node('settings-remote-status').textContent, '');
  assert.ok(!control('settings-remote-switch').disabled);

  // An empty login stops remote access, and the switch stays on.
  type('settings-remote-login', '');
  change('settings-remote-login');
  await tick();
  await reply('settings-save');
  assert.equal(node('settings-remote-status').textContent, 'The switch is on, but remote access needs both the host name and the login.');

  // The switch turns off and keeps the host name.
  node('settings-remote-switch').click();
  await tick();
  const off = await reply('settings-save');
  assert.deepEqual([off.settings.remoteOn, off.settings.remoteHost], [false, 'my-mac.example.ts.net']);
  assert.equal(node('settings-remote-status').textContent, '');
  assert.equal(field('settings-remote-host').value, 'my-mac.example.ts.net');
  assert.deepEqual(toasts, []);
});

test('the remote switch does not turn on for values that another view saved', async () => {
  const { pending, view, toasts, reply, fail, type } = await setup();
  const host = 'my-mac.example.ts.net', login = 'user@example.com';
  for (const [id, text] of [['settings-remote-host', host], ['settings-remote-login', login]] as const) {
    type(id, text);
    change(id);
    await tick();
    await reply('settings-save');
  }
  // Another view saves another login. This view still shows the first login.
  const latest = { ...current(view), remoteLogin: 'other@example.com', revision: current(view).revision + 1 };
  node('settings-remote-switch').click();
  await tick();
  pending.shift()!.reject(new ConnectionError('settings changed', false, true));
  await tick();
  await reply('settings-get', structuredClone(latest));
  // No save goes out. The field shows the new login, and the error names it.
  assert.equal(pending.length, 0);
  assert.equal(node('settings-remote-error').textContent, 'Another view changed remote access. The saved host name is my-mac.example.ts.net, and the saved login is other@example.com. Turn the switch on again to use them.');
  assert.ok(!node('settings-remote-error').hidden);
  assert.equal(field('settings-remote-login').value, 'other@example.com');
  assert.equal(node('settings-remote-status').textContent, '');
  assert.ok(!view.unsaved);
  // A second click turns remote access on for the new login.
  node('settings-remote-switch').click();
  await tick();
  assert.ok(node('settings-remote-error').hidden);
  const sent = await reply('settings-save');
  assert.deepEqual([sent.settings.remoteOn, sent.settings.remoteLogin], [true, 'other@example.com']);
  assert.equal(node('settings-remote-status').textContent, '');

  // A failed switch after Done gives a toast.
  node('settings-remote-switch').click();
  await tick();
  view.close();
  await fail('settings-save', 'database is locked');
  assert.deepEqual(toasts, [['Remote access did not save.', 'database is locked']]);
  assert.ok(node('settings-remote-error').hidden);
});

test('a remote access field saves alone, so it keeps a login that another view removed', async () => {
  const { pending, view, reply, type } = await setup();
  const host = 'my-mac.example.ts.net', login = 'user@example.com';
  for (const [id, text] of [['settings-remote-host', host], ['settings-remote-login', login]] as const) {
    type(id, text);
    change(id);
    await tick();
    await reply('settings-save');
  }
  // Another view removes the login. This view then saves an edit of the host only.
  const latest = { ...current(view), remoteLogin: '', revision: current(view).revision + 1 };
  type('settings-remote-host', 'other.example.ts.net');
  change('settings-remote-host');
  await tick();
  pending.shift()!.reject(new ConnectionError('settings changed', false, true));
  await tick();
  await reply('settings-get', structuredClone(latest));
  await tick();
  // The save goes out again from the latest settings. The removed login stays removed.
  const sent = (await reply('settings-save')).settings;
  assert.deepEqual([sent.revision, sent.remoteHost, sent.remoteLogin], [latest.revision, 'other.example.ts.net', '']);
  assert.deepEqual([field('settings-remote-host').value, field('settings-remote-login').value], ['other.example.ts.net', '']);
  assert.ok(node('settings-remote-host-error').hidden);
  assert.ok(!view.unsaved);
});

test('a rejected remote access value keeps its text, Esc restores the saved value, and Done discards it', async () => {
  const { view, toasts, fail, type, reopen } = await setup();
  const rejection = 'remote host must be a DNS name such as my-mac.example.ts.net, with an optional port';
  type('settings-remote-host', 'localhost');
  change('settings-remote-host');
  await tick();
  await fail('settings-save', rejection);
  assert.ok(!node('settings-remote-host-error').hidden);
  assert.equal(node('settings-remote-host-error').textContent, rejection);
  assert.equal(field('settings-remote-host').value, 'localhost');
  assert.equal(node('settings-status').textContent, 'Not saved: Tailscale host name');
  assert.ok(view.unsaved);
  // The new text hides the error of the earlier text.
  type('settings-remote-host', 'localhos');
  assert.ok(node('settings-remote-host-error').hidden);
  // Esc restores the saved value.
  press('settings-remote-host', 'Escape');
  assert.equal(field('settings-remote-host').value, '');
  assert.ok(!view.unsaved);

  // The click on Done can save the field and get the rejection before the click ends.
  // The toast repeats the error, and the close discards the text.
  type('settings-remote-host', 'localhost');
  change('settings-remote-host');
  await tick();
  await fail('settings-save', rejection);
  view.close();
  assert.deepEqual(toasts, [['Remote access did not save.', rejection]]);
  assert.equal(field('settings-remote-host').value, '');
  assert.ok(node('settings-remote-host-error').hidden);
  assert.ok(!view.unsaved);

  // The reply comes after the click on Done.
  await reopen();
  type('settings-remote-host', 'localhost');
  change('settings-remote-host');
  await tick();
  view.close();
  await fail('settings-save', rejection);
  assert.deepEqual(toasts, [['Remote access did not save.', rejection], ['Remote access did not save.', rejection]]);
  assert.equal(field('settings-remote-host').value, '');
  assert.ok(!view.unsaved);
});

test('an edit during a running save of a remote field makes the next blur save again', async () => {
  const { pending, view, reply, fail, type } = await setup();
  const rejection = 'remote host must be a DNS name such as my-mac.example.ts.net, with an optional port';
  type('settings-remote-host', 'My-Mac.Example.ts.net');
  press('settings-remote-host', 'Enter');
  await tick();
  // The user adds a space during the save and leaves the field. The trimmed text is the
  // same, but the input came after the save started, so the blur saves again.
  type('settings-remote-host', 'My-Mac.Example.ts.net ');
  change('settings-remote-host');
  const first = (pending[0]!.request as RequestFor<'settings-save'>).settings;
  await reply('settings-save', { ...first, remoteHost: 'my-mac.example.ts.net', revision: first.revision + 1 });
  // The second save runs, and the edit stays until it ends.
  assert.equal(node('settings-status').textContent, 'Saving…');
  assert.ok(view.unsaved);
  const second = (pending[0]!.request as RequestFor<'settings-save'>).settings;
  assert.equal(second.remoteHost, 'My-Mac.Example.ts.net');
  await reply('settings-save', { ...second, remoteHost: 'my-mac.example.ts.net', revision: second.revision + 1 });
  assert.equal(field('settings-remote-host').value, 'my-mac.example.ts.net');
  assert.equal(node('settings-status').textContent, '');
  assert.ok(!view.unsaved);

  // A rejected value shows its error after the same steps.
  type('settings-remote-host', 'localhost');
  press('settings-remote-host', 'Enter');
  await tick();
  type('settings-remote-host', 'localhost ');
  change('settings-remote-host');
  await fail('settings-save', rejection);
  // The first reply is not current, so it shows no error.
  assert.ok(node('settings-remote-host-error').hidden);
  await fail('settings-save', rejection);
  assert.equal(node('settings-remote-host-error').textContent, rejection);
  assert.ok(!node('settings-remote-host-error').hidden);
  assert.ok(view.unsaved);
});

test('turning the switch on first saves a field that still has focus', async () => {
  const { pending, reply, type } = await setup();
  type('settings-remote-host', 'my-mac.example.ts.net');
  change('settings-remote-host');
  await tick();
  await reply('settings-save');
  // In Safari, a click on a button leaves the focus in the field, so the field gets no
  // blur before the click.
  type('settings-remote-login', 'user@example.com');
  node('settings-remote-switch').click();
  await tick();
  assert.equal(pending.length, 1);
  const control = (id: string) => node<HTMLButtonElement | HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement>(id);
const field = await reply('settings-save');
  assert.deepEqual([field.settings.remoteLogin, field.settings.remoteOn], ['user@example.com', false]);
  await tick();
  const switched = await reply('settings-save');
  assert.deepEqual([switched.settings.remoteOn, switched.settings.remoteHost, switched.settings.remoteLogin], [true, 'my-mac.example.ts.net', 'user@example.com']);
  assert.equal(node('settings-remote-status').textContent, '');
  assert.ok(!control('settings-remote-switch').disabled);
});

test('the switch stays off while a remote field keeps an edit that did not save', async () => {
  const { pending, view, reply, fail, type } = await setup();
  const rejection = 'Tailscale login must be at most 254 printable ASCII characters, without spaces';
  for (const [id, text] of [['settings-remote-host', 'my-mac.example.ts.net'], ['settings-remote-login', 'old@example.com']] as const) {
    type(id, text);
    change(id);
    await tick();
    await reply('settings-save');
  }
  // The click saves the invalid login first. The server rejects it, so no save of the
  // switch goes out for the old login, and the error of the field stays.
  type('settings-remote-login', 'new @example.com');
  node('settings-remote-switch').click();
  await tick();
  await fail('settings-save', rejection);
  await tick();
  assert.equal(pending.length, 0);
  assert.equal(node('settings-remote-login-error').textContent, rejection);
  assert.ok(!node('settings-remote-login-error').hidden);
  // The error of the field tells why the switch stays off, so the switch shows none.
  assert.ok(node('settings-remote-error').hidden);
  assert.deepEqual(switchState(), ['false', '']);
  assert.equal(field('settings-remote-login').value, 'new @example.com');
  assert.ok(!control('settings-remote-switch').disabled);
  // A second click after the rejection tries the field again. It still does not turn
  // remote access on.
  node('settings-remote-switch').click();
  await tick();
  await fail('settings-save', rejection);
  await tick();
  assert.equal(pending.length, 0);
  assert.equal(node('settings-remote-login-error').textContent, rejection);
  assert.ok(!node('settings-remote-login-error').hidden);
  assert.ok(view.unsaved);
  // Esc restores the saved login. Then the switch turns remote access on for it.
  press('settings-remote-login', 'Escape');
  node('settings-remote-switch').click();
  await tick();
  const switched = await reply('settings-save');
  assert.deepEqual([switched.settings.remoteOn, switched.settings.remoteLogin], [true, 'old@example.com']);
  assert.ok(node('settings-remote-error').hidden && node('settings-remote-login-error').hidden);
  assert.ok(!view.unsaved);
});

test('the switch does not turn on for a login that a field save took from another view', async () => {
  const { pending, view, reply, type } = await setup();
  for (const [id, text] of [['settings-remote-host', 'my-mac.example.ts.net'], ['settings-remote-login', 'user@example.com']] as const) {
    type(id, text);
    change(id);
    await tick();
    await reply('settings-save');
  }
  // The user edits the host and clicks On. The press keeps the focus in the field, so
  // the click saves the host first. That save meets a login from another view.
  type('settings-remote-host', 'other.example.ts.net');
  node('settings-remote-switch').click();
  await tick();
  const latest = { ...current(view), remoteLogin: 'second@example.com', revision: current(view).revision + 1 };
  pending.shift()!.reject(new ConnectionError('settings changed', false, true));
  await tick();
  await reply('settings-get', structuredClone(latest));
  await tick();
  const sent = await reply('settings-save');
  assert.deepEqual([sent.settings.remoteHost, sent.settings.remoteLogin, sent.settings.remoteOn], ['other.example.ts.net', 'second@example.com', false]);
  await tick();
  // The card showed another login at the click, so no save of the switch goes out.
  assert.equal(pending.length, 0);
  assert.equal(node('settings-remote-error').textContent, 'Another view changed remote access. The saved host name is other.example.ts.net, and the saved login is second@example.com. Turn the switch on again to use them.');
  assert.equal(field('settings-remote-login').value, 'second@example.com');
  assert.deepEqual(switchState(), ['false', '']);
  // A second click turns remote access on for the login in view.
  node('settings-remote-switch').click();
  await tick();
  const switched = await reply('settings-save');
  assert.deepEqual([switched.settings.remoteOn, switched.settings.remoteLogin], [true, 'second@example.com']);
  assert.ok(node('settings-remote-error').hidden);
});

test('a click that turns the switch off saves before the edit of a field', async () => {
  const { pending, reply, type } = await setup();
  for (const [id, text] of [['settings-remote-host', 'my-mac.example.ts.net'], ['settings-remote-login', 'user@example.com']] as const) {
    type(id, text);
    change(id);
    await tick();
    await reply('settings-save');
  }
  node('settings-remote-switch').click();
  await tick();
  await reply('settings-save');
  assert.deepEqual(switchState(), ['true', '']);
  // The user edits the login and presses the switch. The press keeps the focus in the
  // field, so the field gets no blur before the click, and Off is the first save.
  type('settings-remote-login', 'new@example.com');
  const mousedown = new window.MouseEvent('mousedown', { cancelable: true });
  node('settings-remote-switch').dispatchEvent(mousedown);
  assert.ok(mousedown.defaultPrevented);
  node('settings-remote-switch').click();
  await tick();
  assert.equal(pending.length, 1);
  const off = await reply('settings-save');
  assert.deepEqual([off.settings.remoteOn, off.settings.remoteLogin], [false, 'user@example.com']);
  assert.deepEqual(switchState(), ['false', '']);
  // The field saves when it loses focus later.
  change('settings-remote-login');
  await tick();
  const login = await reply('settings-save');
  assert.deepEqual([login.settings.remoteOn, login.settings.remoteLogin], [false, 'new@example.com']);
});

test('a save of one remote field keeps the error of the other field', async () => {
  const { view, toasts, reply, fail, type } = await setup();
  const rejection = 'remote host must be a DNS name such as my-mac.example.ts.net, with an optional port';
  type('settings-remote-host', 'localhost');
  change('settings-remote-host');
  type('settings-remote-login', 'user@example.com');
  change('settings-remote-login');
  await tick();
  await fail('settings-save', rejection);
  await reply('settings-save');
  // The login saved. The rejected host keeps its text and its error.
  assert.equal(node('settings-remote-host-error').textContent, rejection);
  assert.ok(!node('settings-remote-host-error').hidden);
  assert.ok(node('settings-remote-login-error').hidden);
  assert.equal(field('settings-remote-login').value, 'user@example.com');
  assert.equal(node('settings-status').textContent, 'Not saved: Tailscale host name');
  // Done discards the host text, and the toast repeats its error.
  view.close();
  assert.deepEqual(toasts, [['Remote access did not save.', rejection]]);
  assert.equal(field('settings-remote-host').value, '');
  assert.ok(node('settings-remote-host-error').hidden);
});

test('each tool has a switch, a built-in tool has no Remove, and turning off the default tool selects Shell', async () => {
  const builtin = { id: 'builtin-codex', name: 'Codex', command: 'codex', type: 'codex', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' as const };
  const { reply, view, savedTools } = await setup();
  // The read of the open gives the saved tools to the sidebar.
  assert.deepEqual(savedTools, [saved.tools]);
  updateSettings(view, { ...current(view), revision: 9, tools: [builtin, agent], defaultTool: 'builtin-codex' });
  assert.deepEqual(savedTools.at(-1)!, [builtin, agent]);
  assert.equal(document.getElementById('tool-remove-builtin-codex'), null);
  // One table has the plugin tools and Shell, sorted by name, then the title-only plugins
  // below the name of their group.
  assert.match(node('settings-tools').textContent, /^Agent.*Codex.*Shell.*Title only.*Apple Foundation Models/);
  // The menu has the tools by name, without a line.
  assert.deepEqual(options('settings-tool').map(child => child.value), ['a', 'builtin-codex', '']);
  assert.equal(button('tool-switch-a').getAttribute('aria-checked'), 'true');
  const toggle = button('tool-switch-builtin-codex');
  assert.equal(toggle.getAttribute('aria-checked'), 'true');
  // The check of the open found no CLI, so a built-in tool tells that its CLI is missing.
  assert.match(node('settings-tools').textContent, /CodexDEFAULTNOT FOUND/);
  toggle.click();
  await tick();
  const request = await reply('settings-save');
  assert.equal(request.settings.tools[0]!.enabled, false);
  assert.equal(request.settings.defaultTool, '');
  // The sidebar gets the tools of the reply, so Usage hides without Codex.
  assert.deepEqual(savedTools.at(-1)!, request.settings.tools);
  assert.equal(savedTools.at(-1)![0]!.enabled, false);
  // A tool that is off is not a choice for the default tool.
  assert.deepEqual(options('settings-tool').map(option => option.value), ['a', '']);
  // Another tool turns off the same way and stays saved.
  button('tool-switch-a').click();
  await tick();
  const off = await reply('settings-save');
  assert.deepEqual(off.settings.tools.map(tool => tool.enabled), [false, false]);
  assert.deepEqual(options('settings-tool').map(option => option.value), ['']);
});

test('a title tool without a model choice shows its note and waits for Save and test', async () => {
  const codex = { id: 'codex', name: 'Codex', command: 'codex exec -', type: 'codex', model: 'gpt-6-luna', effort: 'low' };
  const apple = { id: 'apple', name: 'Apple', origin: 'builtin' as const, command: '/usr/bin/fm respond' };
  const { pending } = await setup([codex, apple]);
  // A model of another tool stays out of the save.
  field('title-tool').value = 'codex';
  change('title-tool');
  await tick();
  field('title-tool').value = 'apple';
  change('title-tool');
  await tick();
  assert.ok(!pending.some(call => call.request.operation === 'title-tool-set'));
  assert.ok(!node('title-note-apple').hidden);
  assert.ok(!node('title-model-save').hidden);
  assert.ok(node('title-models').hidden);
  assert.equal(node('title-tool-command').textContent, apple.command);
  assert.equal(node('settings-status').textContent, 'Not saved: Automatic titles');
  node('title-model-save').click();
  await tick();
  const set = pending.find(call => call.request.operation === 'title-tool-set');
  assert.ok(set?.request.operation === 'title-tool-set');
  assert.deepEqual(set.request.settings, { titleTool: 'apple', titleModel: '', titleEffort: '' });
});

test('the Pi title tool shows its note', async () => {
  const codex = { id: 'codex', name: 'Codex', origin: 'builtin' as const, command: 'codex exec -', type: 'codex' };
  const pi = { id: 'pi', name: 'Pi', origin: 'builtin' as const, command: 'pi -p --no-session --no-tools', type: 'pi' };
  await setup([codex, pi]);
  field('title-tool').value = 'pi';
  change('title-tool');
  await tick();
  assert.deepEqual(shownNotes(), ['title-note-pi']);
  assert.match(node('title-note-pi').textContent, /Pi .*provider of its model/);
});

test('a title model that the preview rejects shows the error and cannot save', async () => {
  const codex = { id: 'codex', name: 'Codex', command: 'codex exec --model gpt-6-luna -c model_reasoning_effort=low -', type: 'codex',
    model: 'gpt-6-luna', effort: 'low' };
  const { reply } = await setup([codex]);
  field('title-tool').value = 'codex';
  change('title-tool');
  await reply('tool-models', {
    type: 'codex', source: 'codex debug models', loaded: 'now', efforts: [],
    models: ['gpt-6-luna', 'gpt-6-sol', 'rejected'].map(id => ({ id, name: id, efforts: [] })),
  });
  field('title-model').value = 'rejected';
  change('title-model');
  await tick();
  assert.equal(node('title-preview-error').textContent, 'Codex has no model "rejected"');
  assert.ok(!node('title-preview-error').hidden);
  assert.ok(control('title-model-save').disabled);
  // Another model hides the error, and Save and test works again.
  field('title-model').value = 'gpt-6-sol';
  change('title-model');
  await tick();
  assert.ok(node('title-preview-error').hidden);
  assert.ok(!control('title-model-save').disabled);
});

test('a title tool of an agent CLI waits for Save and test, with its default model', async () => {
  const codex = { id: 'codex', name: 'Codex', command: 'codex exec --model gpt-6-luna -c model_reasoning_effort=low -', type: 'codex',
    model: 'gpt-6-luna', effort: 'low' };
  const { pending, reply, view } = await setup([codex]);
  field('title-tool').value = 'codex';
  change('title-tool');
  await reply('tool-models', {
    type: 'codex', source: 'codex debug models', loaded: 'now', efforts: [],
    models: ['gpt-6-luna', 'gpt-6-sol', 'rejected'].map(id => ({ id, name: id, efforts: [] })),
  });
  // The selection saves nothing. It shows the default model and Save and test.
  assert.ok(!pending.some(call => call.request.operation === 'title-tool-set'));
  assert.ok(!node('title-models').hidden);
  assert.ok(!node('title-model-save').hidden);
  assert.ok(node('title-test').hidden);
  assert.equal(node('title-tool-command').textContent, codex.command);
  assert.equal(node('settings-status').textContent, 'Not saved: Automatic titles');

  // A failed test keeps the selection and the model, so another model can be tried.
  field('title-model').value = 'gpt-6-sol';
  change('title-model');
  node('title-model-save').click();
  await tick();
  pending.find(call => call.request.operation === 'title-tool-set')!.reject(new Error('model not found'));
  pending.splice(pending.findIndex(call => call.request.operation === 'title-tool-set'), 1);
  await tick();
  await reply('settings-get', structuredClone(current(view)));
  assert.equal(field('title-tool').value, 'codex');
  assert.ok(!node('title-models').hidden);
  assert.equal(field('title-model').value, 'gpt-6-sol');
  assert.match(node('title-test-outcome').textContent, /model not found/);
  assert.ok(!node('title-test-result').hidden);

  // Another model saves after its test passes.
  field('title-model').value = 'gpt-6-luna';
  change('title-model');
  node('title-model-save').click();
  await tick();
  const set = await reply('title-tool-set', { settings: { ...current(view), revision: 5, titleTool: 'codex', titleModel: 'gpt-6-luna', titleEffort: 'low' }, title: 'Fix login' });
  assert.deepEqual(set.settings, { titleTool: 'codex', titleModel: 'gpt-6-luna', titleEffort: 'low' });
  assert.equal(node('settings-status').textContent, '');
  assert.ok(node('title-model-save').hidden);

  // A model change of the saved tool waits for Save and test too. Test runs only the
  // saved model.
  field('title-model').value = 'gpt-6-sol';
  change('title-model');
  await tick();
  assert.equal(node('settings-status').textContent, 'Not saved: Title model');
  assert.ok(!node('title-model-save').hidden);
  assert.ok(control('title-test').disabled);
  assert.equal(node('title-tool-command').textContent, 'codex exec --model gpt-6-sol -c model_reasoning_effort=low -');
  node('title-model-save').click();
  await tick();
  const saved = await reply('title-tool-set', { settings: { ...current(view), revision: 6, titleModel: 'gpt-6-sol' }, title: 'Fix login' });
  assert.equal(saved.settings.titleModel, 'gpt-6-sol');
  assert.equal(node('settings-status').textContent, '');
});

test('a built-in tool shows its CLI path, and its save keeps its profiles', async () => {
  const review = { id: 'review', name: 'Review', model: '', effort: '', permission: 'approve-for-me' };
  const builtin = { id: 'builtin-codex', name: 'Codex', command: 'codex --no-alt-screen', type: 'codex', origin: 'builtin' as const, profiles: [review], defaultProfile: 'review', enabled: true, path: '', firstMessage: 'manual' as const };
  const { pending, reply, view, type } = await setup();
  updateSettings(view, { ...current(view), revision: 9, tools: [builtin, agent] });
  button('tool-edit-builtin-codex').click();
  // bbflow keeps the name, the type, and the command.
  assert.equal(node<HTMLInputElement>('tool-path').placeholder, 'codex');
  type('tool-path', ' /opt/homebrew/bin/codex ');
  assert.equal(node('settings-status').textContent, 'Not saved: Edit of Codex');
  // Sessions run the path, with the fixed arguments of Codex and the option of the
  // default profile (after debounce).
  await new Promise(resolve => setTimeout(resolve, 180));
  assert.equal(node('tool-preview').textContent, '/opt/homebrew/bin/codex --no-alt-screen --approve-for-me');
  submit('tool-editor');
  await tick();
  const request = await reply('settings-save');
  assert.equal(request.settings.tools[0]!.path, '/opt/homebrew/bin/codex');
  assert.equal(request.settings.tools[0]!.name, 'Codex');
  // The profiles have their own card. A save of the tool keeps them.
  assert.deepEqual(request.settings.tools[0]!.profiles, [review]);
  assert.equal(request.settings.tools[0]!.defaultProfile, 'review');
  // The page then asks again for the CLI check and the title commands.
  assert.ok(pending.some(call => call.request.operation === 'tool-check'));
  assert.ok(pending.some(call => call.request.operation === 'title-tools'));
});

test('the editor of a plugin tool tells what an empty CLI path runs, including an absolute program and external plugins', async () => {
  // New sessions of Claude Code start with its default profile, so the preview has its
  // choices.
  const daily = { id: 'daily', name: 'Daily', model: 'opus', effort: 'high', permission: '' };
  const claude = { id: 'builtin-claude', name: 'Claude Code', command: 'claude', type: 'claude', origin: 'builtin' as const, profiles: [daily], defaultProfile: 'daily', enabled: true, path: '', firstMessage: 'argument' as const };
  const codex = { id: 'builtin-codex', name: 'Codex', command: 'codex --no-alt-screen', type: 'codex', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'argument' as const };
  const agy = { id: 'builtin-agy', name: 'Antigravity', command: 'agy', type: 'agy', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'argument' as const };
  const local = { id: 'plugin-acme/local', name: 'Acme Local', command: '/opt/acme/local', type: 'acme/local', origin: 'external' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' as const };
  const ext = { id: 'plugin-acme/demo', name: 'Acme Demo', command: 'acme-demo', type: 'acme/demo', origin: 'external' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'argument' as const };
  const { view } = await setup();
  updateSettings(view, { ...current(view), revision: 9, tools: [codex, claude, agy, local, ext, agent] });
  assert.match(node('settings-tools').textContent, /Acme DemoPLUGIN.*acme\/demo/);
  button('tool-edit-builtin-codex').click();
  assert.equal(node('tool-path-help').textContent, 'When empty, bbflow runs codex from the PATH of the server.');
  node('tool-cancel').click();
  button('tool-edit-builtin-agy').click();
  assert.equal(node('tool-path-help').textContent, 'When empty, bbflow runs agy from the PATH of the server.');
  node('tool-cancel').click();
  button('tool-edit-builtin-claude').click();
  await tick();
  assert.equal(node('tool-path-help').textContent, 'When empty, bbflow runs claude from the PATH of the server.');
  assert.equal(node('tool-preview').textContent, 'claude --model opus --effort high');
  node('tool-cancel').click();
  button('tool-edit-plugin-acme/local').click();
  await tick();
  assert.equal(node('tool-path-help').textContent, 'When empty, bbflow runs /opt/acme/local.');
  assert.equal(node('tool-preview').textContent, '/opt/acme/local');
  assert.ok(node('tool-first-message-field').hidden);
  node('tool-cancel').click();
  // External plugin with '/' in its ID opens safely and previews through tool-preview.
  button('tool-edit-plugin-acme/demo').click();
  await tick();
  assert.equal(node('tool-preview').textContent, 'acme-demo');
  assert.ok(!node('tool-first-message-field').hidden);
});

test('the editor of a built-in tool has the choice of the first message', async () => {
  const claude = { id: 'builtin-claude', name: 'Claude Code', command: 'claude', type: 'claude', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'argument' as const };
  const { reply, view } = await setup();
  updateSettings(view, { ...current(view), revision: 9, tools: [claude, agent] });
  // A tool without a plugin that takes a first message has no choice.
  button('tool-edit-a').click();
  assert.ok(node('tool-first-message-field').hidden);
  node('tool-cancel').click();
  button('tool-edit-builtin-claude').click();
  const choice = field('tool-first-message');
  assert.ok(!node('tool-first-message-field').hidden);
  assert.equal(choice.value, 'argument');
  assert.equal(node('tool-first-message-start').textContent, 'Pass in the startup command');
  assert.equal(node('settings-status').textContent.includes('Edit of Claude Code'), false);
  choice.value = 'manual';
  change(choice.id);
  assert.equal(node('settings-status').textContent, 'Not saved: Edit of Claude Code');
  submit('tool-editor');
  await tick();
  const request = await reply('settings-save');
  assert.deepEqual(request.settings.tools.map(tool => tool.firstMessage), ['manual', agent.firstMessage]);
});

test('the first message choice of a plugin with a message step names the prompt of the CLI', async () => {
  const steps = { id: 'plugin-acme/steps', name: 'Acme Steps', command: 'acme-steps', type: 'acme/steps', origin: 'external' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'argument' as const };
  const { view } = await setup();
  updateSettings(view, { ...current(view), revision: 9, tools: [steps, agent] });
  button('tool-edit-plugin-acme/steps').click();
  assert.ok(!node('tool-first-message-field').hidden);
  assert.equal(node('tool-first-message-start').textContent, 'Send at the prompt of the CLI');
  assert.equal(field('tool-first-message').value, 'argument');
});

test('Shell has a switch in the built-in tools, and turning it off removes it from Default tool', async () => {
  const { reply, view } = await setup();
  updateSettings(view, { ...current(view), revision: 9, defaultTool: '' });
  const toggle = button('tool-switch-shell');
  assert.equal(toggle.getAttribute('aria-checked'), 'true');
  assert.equal(document.getElementById('tool-edit-'), null, 'Shell has nothing to edit');
  assert.deepEqual(options('settings-tool').map(option => option.value), ['a', 'b', '']);
  toggle.click();
  await tick();
  const request = await reply('settings-save');
  assert.equal(request.settings.shellOff, true);
  assert.equal(request.settings.defaultTool, 'a');
  assert.deepEqual(options('settings-tool').map(option => option.value), ['a', 'b']);
  assert.equal(button('tool-switch-shell').getAttribute('aria-checked'), 'false');
});

test('Refresh list in one picker reaches the other pickers of the same type', async () => {
  const codex = { id: 'codex', name: 'Codex', command: 'codex exec -', type: 'codex', model: '', effort: '' };
  const builtin = { id: 'builtin-codex', name: 'Codex', command: 'codex --no-alt-screen', type: 'codex', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' as const };
  const { pending, reply, view } = await setup([codex]);
  updateSettings(view, { ...current(view), revision: 9, tools: [builtin, agent] });
  const list = (id: string) => ({ type: 'codex', source: 'codex debug models', loaded: 'now', efforts: [], models: [{ id, name: id, efforts: [] }] });
  const models = (id: string) => options(id).map(option => option.value);
  field('title-tool').value = 'codex';
  change('title-tool');
  await reply('tool-models', list('model-a'));
  assert.ok(models('title-model').includes('model-a'));
  // The user chooses model A in the title picker, which stays in view.
  field('title-model').value = 'model-a';
  change('title-model');
  // The profile editor refreshes the list of the same type.
  button('profile-add-builtin-codex').click();
  await tick();
  assert.ok(!pending.some(call => call.request.operation === 'tool-models'), 'the editor reads the shared list');
  node('profile-model-refresh').click();
  const refresh = await reply('tool-models', list('model-b'));
  assert.equal(refresh.refresh, true);
  assert.ok(models('profile-model').includes('model-b'));
  node('profile-cancel').click();
  // The visible title picker shows the refreshed list at once, and keeps the chosen
  // model, which the new list does not have.
  assert.ok(models('title-model').includes('model-b'));
  assert.equal(field('title-model').value, 'model-a');
  assert.ok(!pending.some(call => call.request.operation === 'tool-models'));
});

test('an unsaved title model goes after a close, and a newer model from another view is no edit', async () => {
  const codex = { id: 'codex', name: 'Codex', command: 'codex exec --model gpt-6-luna -', type: 'codex', model: 'gpt-6-luna', effort: '' };
  const { reply, fail, toasts, view } = await setup([codex]);
  updateSettings(view, { ...current(view), revision: 9, titleTool: 'codex', titleModel: 'gpt-6-luna', titleEffort: '' });
  assert.equal(field('title-model').value, 'gpt-6-luna');
  // Another view saves model B. This view has no edit, so it shows B.
  updateSettings(view, { ...current(view), revision: 10, titleModel: 'gpt-6-sol' });
  assert.equal(field('title-model').value, 'gpt-6-sol');
  assert.equal(node('settings-status').textContent, '');
  assert.ok(!view.unsaved);
  // A model edit fails its test after the user left Settings. The edit goes, so it does
  // not block a reload, and the controls show the saved model again.
  field('title-model').value = 'gpt-6-luna';
  change('title-model');
  assert.equal(node('settings-status').textContent, 'Not saved: Title model');
  node('title-model-save').click();
  await tick();
  view.close();
  await fail('title-tool-set', 'model not found');
  await reply('settings-get', structuredClone(current(view)));
  assert.deepEqual(toasts.at(-1)!, ['Automatic titles did not save.', 'model not found']);
  assert.ok(!view.unsaved, 'the failed edit stayed after Settings closed');
  assert.equal(field('title-model').value, 'gpt-6-sol');
});

test('of two refreshes that overlap, the later one reaches every picker', async () => {
  const codex = { id: 'codex', name: 'Codex', command: 'codex exec -', type: 'codex', model: '', effort: '' };
  const builtin = { id: 'builtin-codex', name: 'Codex', command: 'codex --no-alt-screen', type: 'codex', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' as const };
  const { reply, view } = await setup([codex]);
  updateSettings(view, { ...current(view), revision: 9, tools: [builtin, agent] });
  const list = (id: string) => ({ type: 'codex', source: 'codex debug models', loaded: 'now', efforts: [], models: [{ id, name: id, efforts: [] }] });
  const models = (id: string) => options(id).map(option => option.value);
  field('title-tool').value = 'codex';
  change('title-tool');
  await reply('tool-models', list('model-a'));
  // The profile editor starts a refresh, and the title picker starts a later one.
  button('profile-add-builtin-codex').click();
  await tick();
  node('profile-model-refresh').click();
  node('profile-cancel').click();
  node('title-model-refresh').click();
  await tick();
  // The replies come in the order of the requests.
  await reply('tool-models', list('model-b'));
  await reply('tool-models', list('model-c'));
  assert.ok(models('title-model').includes('model-c'));
  assert.ok(!models('title-model').includes('model-b'));
  // The profile editor reads the current list when it opens again.
  button('profile-add-builtin-codex').click();
  await tick();
  assert.ok(models('profile-model').includes('model-c'));
});

// modelSetup opens Settings with the built-in Codex tool. The title picker shows Codex
// with list A.
async function modelSetup(titleTool = 'none') {
  const codex = { id: 'codex', name: 'Codex', command: 'codex exec -', type: 'codex', model: '', effort: '' };
  const builtin = { id: 'builtin-codex', name: 'Codex', command: 'codex --no-alt-screen', type: 'codex', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' as const };
  const fixture = await setup([codex]);
  const { view, reply } = fixture;
  updateSettings(view, { ...current(view), revision: 9, tools: [builtin, agent], titleTool });
  if (titleTool === 'none') {
    field('title-tool').value = 'codex';
    change('title-tool');
  }
  const list = (id: string) => ({ type: 'codex', source: 'codex debug models', loaded: 'now', efforts: [], models: [{ id, name: id, efforts: [] }] });
  await reply('tool-models', list('model-a'));
  const models = (id: string) => options(id).map(option => option.value);
  const asked = () => fixture.pending.filter(call => call.request.operation === 'tool-models').length;
  const openEditor = async () => {
    button('profile-add-builtin-codex').click();
    await tick();
  };
  return { ...fixture, list, models, asked, openEditor };
}

test('a refresh reaches the other pickers when its picker shows again before the reply', async () => {
  const { reply, list, models, asked, openEditor } = await modelSetup();
  await openEditor();
  node('profile-model-refresh').click();
  node('profile-cancel').click();
  await openEditor();
  assert.equal(asked(), 1);
  await reply('tool-models', list('model-b'));
  assert.ok(models('profile-model').includes('model-b'));
  assert.ok(models('title-model').includes('model-b'));
});

test('a picker asks again after a minute, keeps the last list after a failure, and clears the error after a list', async t => {
  const { reply, fail, list, models, asked, openEditor } = await modelSetup();
  await openEditor();
  assert.equal(asked(), 0);
  node('profile-cancel').click();
  const now = Date.now();
  t.mock.method(Date, 'now', () => now + 60_000);
  // The old list stays in the menu, with no loading state, while the picker asks again.
  await openEditor();
  assert.equal(asked(), 1);
  assert.ok(models('profile-model').includes('model-a'));
  assert.equal(node('profile-model-help').textContent, '');
  await fail('tool-models', 'offline');
  assert.ok(models('profile-model').includes('model-a'));
  assert.match(node('profile-model-help').textContent, /^offline/);
  // The next show keeps list A without the error, and it asks again.
  node('profile-cancel').click();
  await openEditor();
  assert.ok(models('profile-model').includes('model-a'));
  assert.equal(node('profile-model-help').textContent, '');
  await reply('tool-models', list('model-b'));
  assert.ok(models('profile-model').includes('model-b'));
  assert.equal(node('profile-model-help').textContent, '');
  // A list from another picker also clears an error.
  t.mock.method(Date, 'now', () => now + 120_000);
  node('profile-cancel').click();
  await openEditor();
  await fail('tool-models', 'offline');
  assert.match(node('profile-model-help').textContent, /^offline/);
  node('profile-cancel').click();
  node('title-model-refresh').click();
  await reply('tool-models', list('model-c'));
  await openEditor();
  assert.equal(asked(), 0);
  assert.ok(models('profile-model').includes('model-c'));
  assert.equal(node('profile-model-help').textContent, '');
});

test('Settings asks for the list of the saved title tool when it opens after a minute, and not while closed', async t => {
  const { reply, view, reopen, list, models, asked } = await modelSetup('codex');
  view.close();
  view.close();
  await reopen();
  assert.equal(asked(), 0);
  view.close();
  const now = Date.now();
  t.mock.method(Date, 'now', () => now + 11 * 60_000);
  view.close();
  assert.equal(asked(), 0);
  await reopen();
  assert.equal(asked(), 1);
  await reply('tool-models', list('model-b'));
  assert.ok(models('title-model').includes('model-b'));
});

test('Settings reads or joins a request that started while it was closed', async t => {
  const { view, reopen, reply, list, models, asked, openEditor } = await modelSetup('codex');
  const now = Date.now();
  t.mock.method(Date, 'now', () => now + 11 * 60_000);
  // The reply comes while Settings is closed.
  await openEditor();
  assert.equal(asked(), 1);
  node('profile-cancel').click();
  view.close();
  await reply('tool-models', list('model-b'));
  await reopen();
  assert.equal(asked(), 0);
  assert.ok(models('title-model').includes('model-b'));
  // The reply comes after Settings opens again.
  t.mock.method(Date, 'now', () => now + 22 * 60_000);
  await openEditor();
  assert.equal(asked(), 1);
  node('profile-cancel').click();
  view.close();
  await reopen();
  assert.equal(asked(), 1);
  await reply('tool-models', list('model-c'));
  assert.ok(models('title-model').includes('model-c'));
});

test('a reply from before a CLI path change does not return to the menus', async t => {
  const { view, pending, reply, type, reopen, list, models, asked, openEditor } = await modelSetup('codex');
  view.close();
  const now = Date.now();
  t.mock.method(Date, 'now', () => now + 11 * 60_000);
  // The visible title picker asks again. The user saves a new CLI path before the reply.
  await reopen();
  assert.equal(asked(), 1);
  button('tool-edit-builtin-codex').click();
  type('tool-path', '/opt/new/codex');
  submit('tool-editor');
  await tick();
  await reply('settings-save');
  for (const operation of ['title-tools', 'tool-check'] as const) {
    const titles = { tools: [{ id: 'codex', name: 'Codex', command: 'codex exec -', type: 'codex', model: '', effort: '' }], sample: 'Sample' };
    if (pending.some(call => call.request.operation === operation)) await reply(operation, operation === 'tool-check' ? { installed: {} } : titles);
  }
  // The reply for the earlier program comes. The picker asks for the list of the new
  // program instead.
  await reply('tool-models', list('model-old'));
  assert.ok(!models('title-model').includes('model-old'));
  assert.equal(asked(), 1);
  await reply('tool-models', list('model-new'));
  assert.ok(models('title-model').includes('model-new'));
  // The profile editor has the new list.
  await openEditor();
  assert.equal(asked(), 0);
  assert.ok(!models('profile-model').includes('model-old'));
  assert.ok(models('profile-model').includes('model-new'));
});

test('closed Settings asks for no list at a new plugin revision, and asks when it opens', async () => {
  const { view, reopen, asked, openEditor } = await modelSetup('codex');
  await openEditor();
  node('profile-cancel').click();
  view.close();
  await applyPluginsRevision(server, 50, (async () => ({ revision: 50, plugins: allPlugins() })) as typeof call);
  assert.equal(asked(), 0);
  assert.equal(node('title-model-help').textContent, '');
  assert.equal(node('profile-model-help').textContent, '');
  // The pickers of earlier tests stay in the module, and they share its lists. Drop their
  // requests.
  forgetModelLists();
  await reopen();
  assert.equal(asked(), 1);
});

test('a picker keeps the last list when it joins a request that fails, and after two failed requests', async t => {
  const { view, reopen, fail, models, asked, openEditor } = await modelSetup('codex');
  view.close();
  const now = Date.now();
  t.mock.method(Date, 'now', () => now + 11 * 60_000);
  // The profile editor joins the request of the title picker, and keeps list A.
  await reopen();
  assert.equal(asked(), 1);
  await openEditor();
  assert.equal(asked(), 1);
  assert.ok(models('profile-model').includes('model-a'));
  assert.equal(node('profile-model-help').textContent, '');
  await fail('tool-models', 'offline');
  assert.ok(models('profile-model').includes('model-a'));
  assert.ok(models('title-model').includes('model-a'));
  assert.match(node('profile-model-help').textContent, /^offline/);
  // A refresh during a request, and two failures.
  node('profile-cancel').click();
  view.close();
  await reopen();
  await openEditor();
  node('profile-model-refresh').click();
  assert.equal(asked(), 2);
  await fail('tool-models', 'offline');
  await fail('tool-models', 'offline');
  node('profile-cancel').click();
  await openEditor();
  assert.ok(models('profile-model').includes('model-a'));
  assert.ok(models('title-model').includes('model-a'));
});

// The rows of the Prompts card, as name and text, in the blocks of the top level and of
// each group.
const promptRows = () => Array.from(node('settings-prompt-groups').querySelectorAll('.prompt-row'), row =>
  [row.querySelector('.prompt-row-name')!.textContent, row.querySelector('.prompt-row-text')!.textContent]);

const promptBlocks = () => Array.from(node('settings-prompt-groups').children, block =>
  [block.querySelector('h4')!.textContent, ...Array.from(block.querySelectorAll('.prompt-row-name'), name => name.textContent)]);

test('Add prompt saves a new prompt at the end, and an edit saves only the changed field', async () => {
  const { view, pending, reply, type } = await setup();
  assert.deepEqual(promptRows(), [['Review PR', 'Review PR #'], ['Run checks', 'Run make test.']]);
  button('prompt-add-top-level').click();
  assert.ok(node<HTMLDialogElement>('prompt-editor-dialog').open);
  assert.equal(node('prompt-editor-title').textContent, 'New prompt');
  assert.equal(field('prompt-group').value, '');
  assert.equal(document.activeElement, node('prompt-name'));
  // An empty entry does not save, and a name that differs only in case is taken.
  submit('prompt-editor');
  assert.equal(node('prompt-editor-error').textContent, 'Enter a name.');
  type('prompt-name', ' review pr ');
  type('prompt-text', 'Other text');
  assert.equal(node('settings-status').textContent, 'Not saved: New prompt');
  submit('prompt-editor');
  assert.match(node('prompt-editor-error').textContent, /Another prompt has this name/);
  assert.equal(document.activeElement, node('prompt-name'));
  type('prompt-name', ' Summarize ');
  type('prompt-text', 'Summarize the branch.\r\nList the risks.');
  submit('prompt-editor');
  await tick();
  const added = await reply('settings-save');
  assert.deepEqual(added.settings.prompts.map(prompt => [prompt.name, prompt.text]),
    [['Review PR', 'Review PR #'], ['Run checks', 'Run make test.'], ['Summarize', 'Summarize the branch.\nList the risks.']]);
  assert.ok(added.settings.prompts[2]!.id);
  assert.ok(!node<HTMLDialogElement>('prompt-editor-dialog').open);
  assert.equal(node('settings-status').textContent, '');
  assert.equal(document.activeElement?.id, `prompt-edit-${added.settings.prompts[2]!.id}`);

  // Another view renames the first prompt while this view edits its text. The save
  // keeps the new name, because this edit changed only the text.
  button('prompt-edit-p1').click();
  assert.equal(node('prompt-editor-title').textContent, 'Edit of Review PR');
  assert.equal(field('prompt-name').value, 'Review PR');
  type('prompt-text', 'Review pull request #');
  assert.equal(node('settings-status').textContent, 'Not saved: Edit of Review PR');
  submit('prompt-editor');
  await tick();
  const renamed = structuredClone(current(view));
  renamed.revision += 1;
  renamed.prompts[0]!.name = 'Review';
  // The first save fails with a revision conflict. The view reads the latest settings
  // and applies the edit again.
  const index = pending.findIndex(call => call.request.operation === 'settings-save');
  pending.splice(index, 1)[0]!.reject(new ConnectionError('settings changed', false, true));
  await tick();
  await reply('settings-get', renamed);
  const edited = await reply('settings-save');
  assert.deepEqual(edited.settings.prompts[0]!, { id: 'p1', name: 'Review', text: 'Review pull request #', group: '' });
});

test('a prompt moves, a removal asks first, and a failure after Done gives a toast', async () => {
  const { view, toasts, reply, fail, reopen } = await setup();
  assert.ok(button('prompt-move-up-p1').disabled);
  assert.ok(button('prompt-move-down-p2').disabled);
  button('prompt-move-down-p1').click();
  await tick();
  assert.deepEqual((await reply('settings-save')).settings.prompts.map(prompt => prompt.id), ['p2', 'p1']);
  assert.deepEqual(promptRows(), [['Run checks', 'Run make test.'], ['Review PR', 'Review PR #']]);

  button('prompt-remove-p2').click();
  assert.ok(node<HTMLDialogElement>('prompt-remove-dialog').open);
  assert.match(node('prompt-remove-summary').textContent, /“Run checks” leaves the ＋ menu of every session/);
  submit('prompt-remove-form');
  await tick();
  assert.ok(!node<HTMLDialogElement>('prompt-remove-dialog').open);
  assert.deepEqual((await reply('settings-save')).settings.prompts.map(prompt => prompt.id), ['p1']);

  // The user clicks Done before the reply of a removal. The error goes to a toast.
  button('prompt-remove-p1').click();
  submit('prompt-remove-form');
  await tick();
  view.close();
  await fail('settings-save', 'database is locked');
  assert.deepEqual(toasts, [['The removal of “Review PR” did not save.', 'database is locked']]);
  assert.ok(node('prompt-error').hidden);

  // Done discards an open editor, and the last prompt goes.
  await reopen();
  button('prompt-edit-p1').click();
  assert.ok(node<HTMLDialogElement>('prompt-editor-dialog').open);
  view.close();
  assert.ok(!node<HTMLDialogElement>('prompt-editor-dialog').open);
  assert.ok(!view.unsaved);
  await reopen();
  button('prompt-remove-p1').click();
  submit('prompt-remove-form');
  await tick();
  await reply('settings-save');
  assert.deepEqual(promptRows(), []);
  assert.deepEqual(Array.from(node('settings-prompt-groups').children[0]!.children).map(child => child.className), ['prompt-group-head', 'prompt-add-row']);
});

test('a group gets its own block, and its Add prompt adds a prompt to the end of the group', async () => {
  const { reply, type } = await setup();
  node('prompt-group-add').click();
  assert.ok(node<HTMLDialogElement>('prompt-group-dialog').open);
  assert.equal(node('prompt-group-title').textContent, 'New group');
  submit('prompt-group-form');
  assert.equal(node('prompt-group-error').textContent, 'Enter a name.');
  type('prompt-group-name', ' Tests ');
  assert.equal(node('settings-status').textContent, 'Not saved: New group');
  submit('prompt-group-form');
  await tick();
  const added = await reply('settings-save');
  const group = added.settings.promptGroups[0]!;
  assert.equal(group.name, 'Tests');
  assert.ok(!node<HTMLDialogElement>('prompt-group-dialog').open);
  assert.deepEqual(promptBlocks(), [['Top level', 'Review PR', 'Run checks'], ['Tests']]);
  // An empty block has only its Add prompt.
  assert.deepEqual(Array.from(node('settings-prompt-groups').children[1]!.children).map(child => child.className), ['prompt-group-head', 'prompt-add-row']);
  // The new group has no prompts, so the focus goes to its Add prompt. Its first and
  // only group cannot move.
  assert.equal(document.activeElement?.id, `prompt-add-group-${group.id}`);
  assert.ok(button(`prompt-group-move-up-${group.id}`).disabled);
  assert.ok(button(`prompt-group-move-down-${group.id}`).disabled);

  (document.activeElement as HTMLElement).click();
  assert.equal(field('prompt-group').value, group.id);
  assert.deepEqual(options('prompt-group').map(option => option.text), ['None (top level)', 'Tests', 'New group…']);
  type('prompt-name', 'Race');
  type('prompt-text', 'Run go test -race ./...');
  submit('prompt-editor');
  await tick();
  const prompt = (await reply('settings-save')).settings.prompts[2]!;
  assert.deepEqual({ ...prompt, id: '' }, { id: '', name: 'Race', text: 'Run go test -race ./...', group: group.id });
  assert.deepEqual(promptBlocks(), [['Top level', 'Review PR', 'Run checks'], ['Tests', 'Race']]);

  // An edit moves Run checks to the group, at its end. Its ↑ then moves it above Race.
  button('prompt-edit-p2').click();
  field('prompt-group').value = group.id;
  change('prompt-group');
  assert.equal(node('settings-status').textContent, 'Not saved: Edit of Run checks');
  submit('prompt-editor');
  await tick();
  await reply('settings-save');
  assert.deepEqual(promptBlocks(), [['Top level', 'Review PR'], ['Tests', 'Race', 'Run checks']]);
  assert.ok(button('prompt-move-up-p1').disabled && button('prompt-move-down-p1').disabled);
  button('prompt-move-up-p2').click();
  await tick();
  await reply('settings-save');
  assert.deepEqual(promptBlocks(), [['Top level', 'Review PR'], ['Tests', 'Run checks', 'Race']]);
});

test('the prompt editor can add a group, and a rename keeps the prompts of the group', async () => {
  const { reply, type } = await setup();
  button('prompt-edit-p1').click();
  field('prompt-group').value = '\u0000new';
  change('prompt-group');
  assert.ok(!node('prompt-new-group-field').hidden);
  assert.equal(document.activeElement, node('prompt-new-group'));
  // The new group needs a name.
  submit('prompt-editor');
  assert.equal(node('prompt-editor-error').textContent, 'Enter a name.');
  assert.equal(document.activeElement, node('prompt-new-group'));
  type('prompt-new-group', 'Reviews');
  submit('prompt-editor');
  await tick();
  const saved = (await reply('settings-save')).settings;
  const group = saved.promptGroups[0]!;
  assert.equal(group.name, 'Reviews');
  assert.equal(saved.prompts.find(prompt => prompt.id === 'p1')!.group, group.id);
  assert.deepEqual(promptBlocks(), [['Top level', 'Run checks'], ['Reviews', 'Review PR']]);

  button(`prompt-group-rename-${group.id}`).click();
  assert.equal(node('prompt-group-title').textContent, 'Rename of Reviews');
  assert.equal(field('prompt-group-name').value, 'Reviews');
  type('prompt-group-name', 'Code review');
  assert.equal(node('settings-status').textContent, 'Not saved: Rename of Reviews');
  submit('prompt-group-form');
  await tick();
  const renamed = (await reply('settings-save')).settings;
  assert.deepEqual(renamed.promptGroups, [{ id: group.id, name: 'Code review' }]);
  assert.deepEqual(renamed.prompts, saved.prompts);
  assert.equal(document.activeElement?.id, `prompt-group-rename-${group.id}`);
});

test('a group removal keeps the prompts first, and the other choice names and removes them', async () => {
  const groups = [{ id: 'g', name: 'Git' }, { id: 't', name: 'Tests' }];
  const prompts = [
    { id: 'p1', name: 'Review PR', text: 'Review PR #', group: '' },
    { id: 'c', name: 'Commit', text: 'Commit.', group: 'g' },
    { id: 'b', name: 'Rebase', text: 'Rebase.', group: 'g' },
    { id: 'r', name: 'Race', text: 'Race.', group: 't' },
  ];
  const { view, reply } = await setup();
  updateSettings(view, { ...current(view), revision: current(view).revision + 1, prompts, promptGroups: groups });
  assert.deepEqual(promptBlocks(), [['Top level', 'Review PR'], ['Git', 'Commit', 'Rebase'], ['Tests', 'Race']]);

  button('prompt-group-remove-g').click();
  assert.ok(node<HTMLDialogElement>('prompt-group-remove-dialog').open);
  assert.equal(node('prompt-group-remove-title').textContent, 'Remove “Git”?');
  assert.ok(node<HTMLInputElement>('prompt-group-keep').checked && !node<HTMLInputElement>('prompt-group-drop').checked);
  assert.equal(document.activeElement, node('prompt-group-keep'));
  assert.equal(node('prompt-group-keep-text').textContent, 'Move its 2 prompts to');
  assert.deepEqual(options('prompt-group-destination').map(option => option.text), ['Top level', 'Tests']);
  assert.equal(node('prompt-group-drop-names').textContent, 'Commit, Rebase');
  assert.equal(node('prompt-group-remove-submit').className, 'primary');
  // A choice of a destination selects Keep. The prompts go to the end of Tests.
  node<HTMLInputElement>('prompt-group-drop').checked = true;
  node<HTMLInputElement>('prompt-group-keep').checked = false;
  change('prompt-group-drop');
  assert.match(node('prompt-group-remove-submit').className, /danger-action/);
  // A focus on the list selects the move too, because a choice of the selected place
  // has no change event.
  node('prompt-group-destination').dispatchEvent(new window.Event('focus'));
  assert.ok(node<HTMLInputElement>('prompt-group-keep').checked && !node<HTMLInputElement>('prompt-group-drop').checked);
  assert.equal(node('prompt-group-remove-submit').className, 'primary');
  node<HTMLInputElement>('prompt-group-drop').checked = true;
  node<HTMLInputElement>('prompt-group-keep').checked = false;
  change('prompt-group-drop');
  field('prompt-group-destination').value = 't';
  change('prompt-group-destination');
  assert.ok(node<HTMLInputElement>('prompt-group-keep').checked);
  assert.equal(node('prompt-group-remove-submit').className, 'primary');
  submit('prompt-group-remove-form');
  await tick();
  const kept = (await reply('settings-save')).settings;
  assert.deepEqual(kept.promptGroups, [{ id: 't', name: 'Tests' }]);
  assert.deepEqual(kept.prompts.map(prompt => `${prompt.id}:${prompt.group}`), ['p1:', 'r:t', 'c:t', 'b:t']);

  // The other choice removes the listed prompts with the group.
  button('prompt-group-remove-t').click();
  node<HTMLInputElement>('prompt-group-keep').checked = false;
  node<HTMLInputElement>('prompt-group-drop').checked = true;
  change('prompt-group-drop');
  assert.equal(node('prompt-group-drop-names').textContent, 'Race, Commit, Rebase');
  submit('prompt-group-remove-form');
  await tick();
  const dropped = (await reply('settings-save')).settings;
  assert.deepEqual(dropped.promptGroups, []);
  assert.deepEqual(dropped.prompts.map(prompt => prompt.id), ['p1']);
});

test('refreshPlugins updates the Automatic titles dropdown when external title plugins change', async () => {
  const { view, reply } = await setup([
    { id: 'codex', name: 'Codex', origin: 'builtin' as const, command: 'codex exec' },
    { id: 'apple', name: 'Apple', origin: 'builtin' as const, command: '/usr/bin/fm respond' },
  ]);
  assert.deepEqual(options('title-tool').map(option => option.value), ['none', 'codex', 'apple']);

  const refresh = view.refreshPlugins();
  await tick();
  await reply('settings-get', { ...saved, revision: 5 });
  await reply('title-tools', {
    tools: [
      { id: 'codex', name: 'Codex', origin: 'builtin' as const, command: 'codex exec' },
      { id: 'apple', name: 'Apple', origin: 'builtin' as const, command: '/usr/bin/fm respond' },
      { id: 'acme/titler', name: 'Fast Titler', origin: 'external' as const, command: '/usr/local/bin/titler' },
    ],
    sample: 'Sample',
  });
  await reply('tool-check', { installed: { codex: true, apple: false, 'acme/titler': true } });
  await refresh;
  assert.deepEqual(options('title-tool').map(option => option.value), ['none', 'codex', 'apple', 'acme/titler']);
  // An external plugin shows its ID, and a missing CLI says so.
  assert.deepEqual(options('title-tool').map(option => option.text), ['None', 'Codex', 'Apple (not found)', 'Fast Titler (acme/titler)']);
});

test('the note of an external title plugin tells when the plugin gets the message in its arguments', async () => {
  const { view } = await setup([{ id: 'acme/titler', name: 'Fast Titler', origin: 'external' as const, command: 'titler --prompt="$(cat)"' }]);
  const titler = { inputs: [], permissions: [], id: 'acme/titler', name: 'Acme Titler', origin: 'external' as const, program: 'titler', hasTitle: true };
  setPlugins([...fixturePlugins, { ...titler, titleInArguments: true }], 2);
  updateSettings(view, { ...current(view), revision: 9, titleTool: 'acme/titler' });
  assert.deepEqual(shownNotes(), ['title-note-external']);
  assert.ok(!node('title-note-arguments').hidden);
  setPlugins([...fixturePlugins, titler], 3);
  updateSettings(view, { ...current(view), revision: 10 });
  assert.deepEqual(shownNotes(), ['title-note-external']);
  assert.ok(node('title-note-arguments').hidden);
});

test('the categories show one pane each, and Manage prompts opens Prompts', async () => {
  const { view } = await setup();
  const panes = () => ['general', 'sessions', 'prompts', 'server'].filter(name => !node(`settings-pane-${name}`).hidden);
  // General is the first category, and it shows first.
  assert.deepEqual(panes(), ['general']);
  node('settings-scroll').scrollTop = 300;
  node('settings-cat-server').click();
  assert.deepEqual(panes(), ['server']);
  assert.equal(node('settings-cat-server').getAttribute('aria-current'), 'page');
  assert.equal(node('settings-cat-general').getAttribute('aria-current'), 'false');
  assert.equal(node('settings-scroll').scrollTop, 0);
  // The ＋ menu of the message editor opens the Prompts card.
  view.revealPrompts();
  assert.deepEqual(panes(), ['prompts']);
  assert.equal(document.activeElement, node('settings-prompts-title'));
  // A close keeps the category for the next open.
  view.close();
  assert.deepEqual(panes(), ['prompts']);
});

test('the rows mark the default tool and the title tool, and their quick actions select them', async () => {
  const codexTitle = { id: 'codex', name: 'Codex', origin: 'builtin' as const, command: 'codex exec --model gpt-6-luna -c model_reasoning_effort=low -', type: 'codex', model: 'gpt-6-luna', effort: 'low' };
  const appleTitle = { id: 'apple', name: 'Apple', origin: 'builtin' as const, command: '/usr/bin/fm respond' };
  const codex = { id: 'builtin-codex', name: 'Codex', command: 'codex --no-alt-screen', type: 'codex', origin: 'builtin' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'argument' as const };
  const { pending, reply, view } = await setup([codexTitle, appleTitle]);
  updateSettings(view, { ...current(view), revision: 9, tools: [codex, agent], defaultTool: '', titleTool: 'apple' });
  const rows = node('settings-tools').textContent;
  assert.match(rows, /ShellDEFAULT/);
  // Apple makes only titles. Its row has no switch, and its name is the name of the
  // title tool.
  assert.match(rows, /Title only—AppleTITLESNOT FOUND\/usr\/bin\/fm/);
  assert.equal(document.getElementById('tool-switch-title-apple'), null);
  // Set default shows for each tool that is on and is not the default tool.
  assert.equal(document.getElementById('tool-default-shell'), null);
  assert.equal(button('tool-default-a').className, 'quick');
  button('tool-default-a').click();
  await tick();
  const request = await reply('settings-save');
  assert.equal(request.settings.defaultTool, 'a');
  assert.match(node('settings-tools').textContent, /AgentDEFAULT/);
  assert.ok(document.getElementById('tool-default-shell'));

  // The panel of Apple shows its command and its note.
  assert.ok(!node('title-panel').hidden);
  assert.deepEqual(shownNotes(), ['title-note-apple']);
  // Use for titles selects Codex as the list does. Codex waits for Save and test.
  assert.equal(document.getElementById('tool-titles-title-apple'), null, 'Apple is the title tool');
  button('tool-titles-builtin-codex').click();
  await tick();
  assert.equal(field('title-tool').value, 'codex');
  assert.ok(!pending.some(call => call.request.operation === 'title-tool-set'));
  assert.ok(!node('title-model-save').hidden);
  assert.equal(document.activeElement, node('title-model-save'));
  assert.equal(node('settings-status').textContent, 'Not saved: Automatic titles');
  assert.deepEqual(shownNotes(), ['title-note-codex']);
  // Cancel shows the saved title tool again.
  assert.ok(!node('title-cancel').hidden);
  node('title-cancel').click();
  assert.equal(field('title-tool').value, 'apple');
  assert.ok(node('title-model-save').hidden && node('title-cancel').hidden);
  assert.equal(node('settings-status').textContent, '');

  // A selection of the saved tool after another tool shows it again, with nothing to
  // save.
  field('title-tool').value = 'codex';
  change('title-tool');
  field('title-tool').value = 'apple';
  change('title-tool');
  assert.equal(node('settings-status').textContent, '');
  assert.ok(node('title-cancel').hidden && !node('title-test').hidden);
  // None hides the panel.
  field('title-tool').value = 'none';
  change('title-tool');
  await tick();
  await reply('title-tool-set', { settings: { ...current(view), revision: current(view).revision + 1, titleTool: 'none' }, title: '' });
  assert.ok(node('title-panel').hidden);
});

test('opening a manifest file preserves newer edits in the plugin editor', async () => {
  const { pending, type } = await setup();
  node('tool-add').click();
  const files = new window.DataTransfer();
  files.items.add(new window.File(['{"id":"example/file"}'], 'plugin.json'));
  node<HTMLInputElement>('plugin-file').files = files.files;
  change('plugin-file');
  type('plugin-json', '{"id":"example/typed"}');
  await tick();
  assert.equal(field('plugin-json').value, '{"id":"example/typed"}');
  assert.ok(!pending.some(call => call.request.operation === 'plugin-check'));
  node('plugin-cancel').click();
});

test('Add tool installs a CLI plugin after the server checks its manifest', async t => {
  const { pending, reply, type, view, plugins, savedPlugins } = await setup();
  node('tool-add').click();
  assert.ok(node('tool-editor').hidden && !node('plugin-editor').hidden);
  assert.equal(document.activeElement, node('plugin-json'));
  assert.ok(control('plugin-submit').disabled);
  t.mock.timers.enable({ apis: ['setTimeout'] });
  // Text that is not JSON gives an error, and no request.
  type('plugin-json', '{"apiVersion": 2,');
  t.mock.timers.tick(300);
  assert.match(node('plugin-editor-error').textContent, /^The manifest is not valid JSON: /);
  // The check waits for a pause in the typing.
  const manifest = readManifest(create(ManifestSchema, { apiVersion: 2, id: 'acme/agent', name: 'Acme Agent', program: 'acme', models: { source: 'command', command: 'acme models' }, terminal: { args: ['chat'], model: { args: ['--model', '{model}'] } } }));
  const manifestText = '  ' + JSON.stringify(manifest, null, 2) + '\n';
  type('plugin-json', manifestText);
  assert.ok(node('plugin-editor-error').hidden);
  t.mock.timers.tick(299);
  assert.ok(!pending.some(call => call.request.operation === 'plugin-check'));
  t.mock.timers.tick(1);
  t.mock.timers.reset();
  assert.equal(node('settings-status').textContent, 'Not saved: New plugin');
  // The list names startup steps, because such a plugin types in the terminal.
  const descriptor: PluginDescriptor = { inputs: [], permissions: [], id: 'acme/agent', name: 'Acme Agent', origin: 'external' as const, program: 'acme', hasSession: true, models: { source: 'command' }, startupSteps: true };
  const check = await reply('plugin-check', { plugin: descriptor, session: 'acme chat', models: 'acme models' });
  assert.equal(check.plugin, manifestText);
  assert.equal(node('plugin-preview').textContent, 'PluginAcme Agent (acme/agent)SupportsSessions, models, startup stepsSession commandacme chatModel list commandacme models');
  assert.ok(!node('plugin-preview').hidden);
  assert.ok(!node('plugin-enable-field').hidden && node<HTMLInputElement>('plugin-enable').checked);
  assert.ok(node('plugin-reset-field').hidden);
  assert.equal(node('plugin-submit').textContent, 'Install plugin');
  assert.ok(!control('plugin-submit').disabled);

  // Install sends the checked manifest. The new tool is on.
  submit('plugin-editor');
  await tick();
  assert.equal(node('settings-status').textContent, 'Saving…');
  assert.ok(control('plugin-json').disabled && control('plugin-submit').disabled);
  const tool = { id: 'plugin-acme/agent', name: 'Acme Agent', command: 'acme chat', type: 'acme/agent', origin: 'external' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' as const };
  plugins.revision = 2;
  plugins.plugins = [...fixturePlugins, descriptor];
  const add = await reply('plugin-add', { settings: { ...current(view), revision: 5, tools: [...current(view).tools, tool], plugins: [manifest] }, added: true, pluginsRevision: 2 });
  assert.deepEqual({ ...add, protocol: undefined }, { operation: 'plugin-add', plugin: manifestText, enable: true, resetInvalidDefaults: false, protocol: undefined });
  // The views of the saved settings, such as the Usage button, see the new plugin.
  assert.ok(savedPlugins.at(-1)!.includes('acme/agent'));
  await reply('title-tools', { tools: [], sample: 'Sample' });
  await tick();
  assert.ok(!node<HTMLDialogElement>('tool-editor-dialog').open);
  assert.match(node('settings-tools').textContent, /Acme AgentPLUGIN.*acme\/agent/);
  assert.equal(document.activeElement, document.getElementById('tool-edit-plugin-acme/agent'));
  assert.equal(node('settings-status').textContent, '');
  await reply('tool-check', { installed: { 'acme/agent': true } });
  assert.doesNotMatch(node('settings-tools').textContent, /Acme AgentPLUGINNOT FOUND/);
});

test('the editor sends plain tool bindings and previews each tool separately', async t => {
  const { reply, type } = await setup();
  const bindings = {
    permissions: { ask: { args: ['--ask'] } },
    inputs: { issue: { args: ['--issue', '{value}'] } },
  };
  const manifest = readManifest(create(ManifestSchema, {
    apiVersion: 3, id: 'work/tools', name: 'Work', version: '1.0.0', executable: 'work',
    tools: [{
      id: 'work/agent', name: 'Agent', program: 'work',
      permissions: [{ id: 'ask', label: 'Ask' }], inputs: [{ id: 'issue', label: 'Issue' }],
      terminal: bindings,
    }, { id: 'work/title', name: 'Title', program: 'work', title: { args: ['title'] } }],
  }));
  node('tool-add').click();
  t.mock.timers.enable({ apis: ['setTimeout'] });
  type('plugin-json', JSON.stringify(manifest, null, 2));
  t.mock.timers.tick(300);
  t.mock.timers.reset();
  const base: PluginDescriptor = { id: 'work/tools', name: 'Work', origin: 'external', program: '', inputs: [], permissions: [] };
  const check = await reply('plugin-check', { plugin: { ...base, hasSession: true, hasTitle: true }, tools: [
    { ...base, id: 'work/agent', name: 'Agent', hasSession: true, inputs: manifest.tools![0]!.inputs, permissions: [{ value: 'ask', label: 'Ask' }] },
    { ...base, id: 'work/title', name: 'Title', hasTitle: true },
  ] });
  const terminal = JSON.parse(check.plugin).tools[0].terminal;
  assert.deepEqual(terminal.inputs, bindings.inputs);
  assert.deepEqual(terminal.permissions, bindings.permissions);
  assert.doesNotMatch(check.plugin, /\$typeName/);
  const rows = node('plugin-preview').querySelectorAll('dd div');
  assert.deepEqual([...rows].map(row => row.textContent), ['Agent · Sessions, permissions, launch inputs', 'Title · Automatic titles']);
  node('plugin-cancel').click();
});

test('the manifest of an installed plugin updates, and an update that makes a profile invalid waits for a reset', async t => {
  const manifest = readManifest(create(ManifestSchema, { apiVersion: 2, id: 'acme/demo', name: 'Acme Demo', program: 'acme-demo', permissions: [{ id: 'safe', label: 'Safe' }], terminal: { permissions: { safe: { args: ['--safe'] } } } }));
  const careful = { id: 'careful', name: 'Careful', model: '', effort: '', permission: 'safe' };
  const tool = { id: 'plugin-acme/demo', name: 'Acme Demo', command: 'acme-demo', type: 'acme/demo', origin: 'external' as const, profiles: [careful], defaultProfile: 'careful', enabled: true, path: '', firstMessage: 'manual' as const };
  const { reply, type, view } = await setup();
  updateSettings(view, { ...current(view), revision: 9, tools: [tool, agent], plugins: [manifest] });
  // Edit of an external plugin tool can open its manifest or remove the plugin.
  button('tool-edit-plugin-acme/demo').click();
  assert.ok(!node('tool-plugin-actions').hidden);
  node('tool-manifest').click();
  assert.equal(node('tool-editor-title').textContent, 'Manifest of Acme Demo');
  assert.ok(node('tool-editor').hidden && !node('plugin-editor').hidden);
  assert.equal(field('plugin-json').value, JSON.stringify(manifest, null, 2));
  assert.equal(node('settings-status').textContent, '');
  await reply('plugin-check', { plugin: fixturePlugins[4]!, update: true, session: 'acme-demo' });
  assert.equal(node('plugin-submit').textContent, 'Update plugin');
  // An update keeps the switch of the tool.
  assert.ok(node('plugin-enable-field').hidden);

  const update = readManifest(create(ManifestSchema, { apiVersion: 2, id: 'acme/demo', name: 'Acme Demo', program: 'acme-demo', terminal: {} }));
  t.mock.timers.enable({ apis: ['setTimeout'] });
  type('plugin-json', JSON.stringify(update));
  assert.equal(node('settings-status').textContent, 'Not saved: Manifest of Acme Demo');
  t.mock.timers.tick(300);
  t.mock.timers.reset();
  await reply('plugin-check', { plugin: { ...fixturePlugins[4]!, permissions: [] }, update: true, session: 'acme-demo',
    reset: 'updated manifest invalidates the saved profiles "Careful" of "Acme Demo"; reset invalid defaults to clear their invalid choices' });
  assert.equal(node('plugin-reset-reason').textContent, 'Updated manifest invalidates the saved profiles "Careful" of "Acme Demo"; reset invalid defaults to clear their invalid choices.');
  assert.ok(!node('plugin-reset-field').hidden);
  assert.ok(control('plugin-submit').disabled, 'the update waits for Reset invalid defaults');
  node<HTMLInputElement>('plugin-reset').checked = true;
  change('plugin-reset');
  assert.ok(!control('plugin-submit').disabled);
  // An edit that gives another reason clears the selection, so a reset applies only to
  // the reasons that the user read.
  const reason = 'updated manifest invalidates the saved profiles "Careful" of "Acme Demo"; reset invalid defaults to clear their invalid choices';
  const check = async (text: string, reset: string) => {
    t.mock.timers.enable({ apis: ['setTimeout'] });
    type('plugin-json', text);
    t.mock.timers.tick(300);
    t.mock.timers.reset();
    await reply('plugin-check', { plugin: { ...fixturePlugins[4]!, permissions: [] }, update: true, session: 'acme-demo', reset });
  };
  await check(JSON.stringify({ ...update, title: {} }), `${reason.split(';')[0]}; updated manifest removes title support; reset invalid defaults to clear their invalid choices and reset automatic titles to none`);
  assert.equal(node<HTMLInputElement>('plugin-reset').checked, false);
  assert.ok(control('plugin-submit').disabled);
  await check(JSON.stringify(update), reason);
  assert.equal(node<HTMLInputElement>('plugin-reset').checked, false);
  node<HTMLInputElement>('plugin-reset').checked = true;
  change('plugin-reset');
  assert.ok(!control('plugin-submit').disabled);
  submit('plugin-editor');
  await tick();
  const add = await reply('plugin-add', { settings: { ...current(view), revision: 10, tools: [{ ...tool, profiles: [{ ...careful, permission: '' }] }, agent], plugins: [update] }, added: false, pluginsRevision: 2 });
  assert.equal(add.plugin, JSON.stringify(update));
  assert.equal(add.enable, false);
  assert.equal(add.resetInvalidDefaults, true);
});

test('Remove of a plugin asks first, and it names the default tool and the title tool that change', async () => {
  const titler = readManifest(create(ManifestSchema, { apiVersion: 2, id: 'acme/titler', name: 'Acme Titler', program: 'titler', title: {} }));
  const demo = readManifest(create(ManifestSchema, { apiVersion: 2, id: 'acme/demo', name: 'Acme Demo', program: 'acme-demo', terminal: {} }));
  const tool = { id: 'plugin-acme/demo', name: 'Acme Demo', command: 'acme-demo', type: 'acme/demo', origin: 'external' as const, profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' as const };
  const { pending, reply, view, plugins } = await setup([{ id: 'acme/titler', name: 'Fast Titler', origin: 'external' as const, command: 'titler' }]);
  const titlerPlugin = { inputs: [], permissions: [], id: 'acme/titler', name: 'Acme Titler', origin: 'external' as const, program: 'titler', hasTitle: true };
  setPlugins([...fixturePlugins, titlerPlugin], 2);
  updateSettings(view, { ...current(view), revision: 9, tools: [tool, agent], plugins: [demo, titler], defaultTool: 'plugin-acme/demo', titleTool: 'acme/titler' });
  // An external plugin that makes only titles has Edit, for its manifest, and Remove.
  assert.match(node('settings-tools').textContent, /Title only—Apple Foundation Models.*—Fast TitlerPLUGINTITLESNOT FOUNDacme\/titlertitlerEditRemove$/);
  button('tool-remove-title-acme/titler').click();
  assert.ok(node<HTMLDialogElement>('tool-remove-dialog').open);
  assert.equal(node('tool-remove-summary').textContent, 'bbflow removes the plugin “Acme Titler” (acme/titler) and its settings. A removal has no undo.');
  assert.ok(node('tool-remove-default').hidden);
  assert.equal(node('tool-remove-titles').textContent, '“Fast Titler” makes the automatic titles. After the removal, automatic titles are off.');
  assert.ok(!node('tool-remove-titles').hidden);
  node('cancel-tool-remove').click();

  // The removal of the default tool names the next default tool.
  button('tool-remove-plugin-acme/demo').click();
  assert.match(node('tool-remove-summary').textContent, /A draft that uses it cannot start until you choose another tool or add the plugin again\./);
  assert.equal(node('tool-remove-default').textContent, '“Acme Demo” is the default tool. After the removal, Shell is the default tool.');
  assert.ok(node('tool-remove-titles').hidden);
  submit('tool-remove-form');
  await tick();
  assert.ok(!node<HTMLDialogElement>('tool-remove-dialog').open);
  plugins.revision = 3;
  plugins.plugins = [...fixturePlugins.filter(plugin => plugin.id !== 'acme/demo'), titlerPlugin];
  const removal = await reply('plugin-remove', { settings: { ...current(view), revision: 10, tools: [agent], plugins: [titler], defaultTool: '' }, name: 'Acme Demo', pluginsRevision: 3 });
  assert.equal(removal.pluginId, 'acme/demo');
  await reply('title-tools', { tools: [{ id: 'acme/titler', name: 'Fast Titler', origin: 'external' as const, command: 'titler' }], sample: 'Sample' });
  assert.doesNotMatch(node('settings-tools').textContent, /Acme Demo/);
  assert.ok(pending.some(call => call.request.operation === 'tool-check'));
});

// The groups of the Profiles card, as the name of the tool, the default profile, and the
// name and the choices of each profile.
const profileGroups = () => Array.from(node('settings-profile-groups').children, group =>
  [group.querySelector('h4')!.textContent, group.querySelector('select')!.value,
    ...Array.from(group.querySelectorAll('.prompt-row'), row =>
      `${row.querySelector('.prompt-row-name')!.textContent}: ${row.querySelector('.prompt-row-text')!.textContent}`)]);

test('the Profiles card has a group for each tool with options, and it adds, edits, moves, and removes profiles', async () => {
  const daily = { id: 'daily', name: 'Daily', model: 'opus', effort: 'high', permission: 'auto' };
  const tool = (id: string, name: string, type: string, origin: Tool['origin'], profiles: Profile[] = [], defaultProfile = ''): Tool => ({ id, name, command: type, type, origin, profiles, defaultProfile, enabled: true, path: '', firstMessage: 'manual' as const });
  const codex = tool('builtin-codex', 'Codex', 'codex', 'builtin');
  const claude = tool('builtin-claude', 'Claude Code', 'claude', 'builtin', [daily], 'daily');
  const tools = [codex, claude, tool('builtin-agy', 'Antigravity', 'agy', 'builtin'), tool('plugin-acme/demo', 'Acme Demo', 'acme/demo', 'external'),
    tool('plugin-acme/local', 'Acme Local', 'acme/local', 'external'), agent];
  const { view, reply, type, reopen } = await setup();
  updateSettings(view, { ...current(view), revision: 9, tools });
  // A tool without models and permission modes has no group. The
  // groups have the order of the names.
  assert.deepEqual(profileGroups(), [['Acme Demo', ''], ['Antigravity', ''], ['Claude Code', 'daily', 'Daily: opus · High · Auto'], ['Codex', '']]);

  // Add profile of Codex opens the editor with the CLI defaults and the command.
  button('profile-add-builtin-codex').click();
  await tick();
  assert.ok(node<HTMLDialogElement>('profile-editor-dialog').open);
  assert.equal(node('profile-editor-title').textContent, 'New profile for Codex');
  assert.equal(node('profile-submit').textContent, 'Add profile');
  assert.equal(node('profile-command').textContent, 'codex --no-alt-screen');
  submit('profile-editor');
  assert.equal(node('profile-editor-error').textContent, 'Enter a name.');
  // The names of two tools can be the same.
  type('profile-name', ' daily ');
  field('profile-permission').value = 'approve-for-me';
  change('profile-permission');
  await tick();
  assert.equal(node('profile-command').textContent, 'codex --no-alt-screen --approve-for-me');
  assert.equal(node('settings-status').textContent, 'Not saved: New profile for Codex');
  submit('profile-editor');
  await tick();
  let request = await reply('settings-save');
  const added = request.settings.tools[0]!.profiles[0]!;
  assert.deepEqual({ ...added, id: '' }, { id: '', name: 'daily', model: '', effort: '', permission: 'approve-for-me' });
  assert.ok(added.id && !node<HTMLDialogElement>('profile-editor-dialog').open);
  assert.equal(node('settings-status').textContent, '');
  // The other tools keep their profiles.
  assert.deepEqual(request.settings.tools[1]!.profiles, [daily]);

  // A name that differs only in case is taken in the same tool.
  button('profile-add-builtin-claude').click();
  type('profile-name', 'DAILY');
  submit('profile-editor');
  assert.match(node('profile-editor-error').textContent, /another profile with this name/);
  type('profile-name', 'Plan first');
  field('profile-permission').value = 'plan';
  change('profile-permission');
  submit('profile-editor');
  await tick();
  request = await reply('settings-save');
  assert.deepEqual(request.settings.tools[1]!.profiles.map(profile => profile.name), ['Daily', 'Plan first']);
  const plan = request.settings.tools[1]!.profiles[1]!;

  // Edit saves a changed choice. The default profile select saves the default.
  button(`profile-edit-builtin-claude-daily`).click();
  assert.equal(node('profile-editor-title').textContent, 'Edit of Daily');
  assert.equal(field('profile-name').value, 'Daily');
  field('profile-effort').value = 'max';
  change('profile-effort');
  assert.equal(node('settings-status').textContent, 'Not saved: Edit of Daily');
  submit('profile-editor');
  await tick();
  request = await reply('settings-save');
  assert.deepEqual(request.settings.tools[1]!.profiles[0]!, { ...daily, effort: 'max' });
  const select = node<HTMLSelectElement>('profile-default-builtin-claude');
  select.value = plan.id;
  change(select.id);
  await tick();
  request = await reply('settings-save');
  assert.equal(request.settings.tools[1]!.defaultProfile, plan.id);

  // ↑ moves a profile. Remove asks first and names the fallback of the default profile.
  button(`profile-move-up-builtin-claude-${plan.id}`).click();
  await tick();
  request = await reply('settings-save');
  assert.deepEqual(request.settings.tools[1]!.profiles.map(profile => profile.name), ['Plan first', 'Daily']);
  button(`profile-remove-builtin-claude-${plan.id}`).click();
  assert.ok(node<HTMLDialogElement>('profile-remove-dialog').open);
  assert.equal(node('profile-remove-summary').textContent, '“Plan first” leaves the Profile row of Claude Code. Drafts and terminals keep their choices. New Claude Code sessions then start with the CLI defaults. A removal has no undo.');
  submit('profile-remove-form');
  await tick();
  request = await reply('settings-save');
  assert.deepEqual(request.settings.tools[1]!.profiles.map(profile => profile.name), ['Daily']);
  assert.equal(request.settings.tools[1]!.defaultProfile, '');
  assert.deepEqual(profileGroups()[2], ['Claude Code', '', 'Daily: opus · Max · Auto']);

  // Manage… of a draft opens the Sessions category at the group of the tool.
  view.revealProfiles('builtin-codex');
  assert.equal(node('settings-cat-sessions').getAttribute('aria-current'), 'page');
  assert.match(button('profile-group-builtin-codex').className, /focus/);
  // A later visit that does not come from Manage… has no highlight.
  view.close();
  await reopen();
  assert.doesNotMatch(button('profile-group-builtin-codex').className, /focus/);
});

test('an open profile editor shows the command again after a plugin update', async () => {
  const safe = { id: 'safe', name: 'Safe mode', model: '', effort: '', permission: 'safe' };
  const demo = { id: 'plugin-acme/demo', name: 'Acme Demo', command: 'acme-demo', type: 'acme/demo', origin: 'external' as const, profiles: [safe], defaultProfile: '', enabled: true, path: '', firstMessage: 'argument' as const };
  const { view, plugins } = await setup();
  updateSettings(view, { ...current(view), revision: 9, tools: [demo, agent] });
  button('profile-edit-plugin-acme/demo-safe').click();
  await tick();
  assert.equal(node('profile-command').textContent, 'acme-demo --safe');
  // The update removes the permission modes of Acme Demo, so the server rejects Safe.
  plugins.preview = () => ({ command: 'acme-demo', error: 'Acme Demo has no permission mode "safe"' });
  const updated = fixturePlugins.map(plugin => plugin.id === 'acme/demo' ? { ...plugin, permissions: [] } : plugin);
  await applyPluginsRevision(server, 50, (async () => ({ revision: 50, plugins: updated })) as typeof call);
  await tick();
  assert.ok(node<HTMLDialogElement>('profile-editor-dialog').open);
  assert.equal(node('profile-command').textContent, 'acme-demo');
  assert.equal(node('profile-editor-error').textContent, 'Acme Demo has no permission mode "safe"');
  assert.ok(!node('profile-editor-error').hidden);
});

test('a tool keeps its profiles in the card after an update of its plugin removed its options', async () => {
  // A reset of the update cleared the permission mode of Ask first, and its plugin has no
  // models and no permission modes now.
  const ask = { id: 'ask', name: 'Ask first', model: '', effort: '', permission: '' };
  const local = { id: 'plugin-acme/local', name: 'Acme Local', command: '/opt/acme/local', type: 'acme/local', origin: 'external' as const, profiles: [ask], defaultProfile: 'ask', enabled: true, path: '', firstMessage: 'manual' as const };
  const { view, reply } = await setup();
  updateSettings(view, { ...current(view), revision: 9, tools: [local, agent] });
  assert.deepEqual(profileGroups(), [['Acme Local', 'ask', 'Ask first: CLI defaults']]);
  // The group has no Add profile, because the plugin has no options.
  assert.ok(!document.getElementById('profile-add-plugin-acme/local'));
  const select = node<HTMLSelectElement>('profile-default-plugin-acme/local');
  select.value = '';
  change(select.id);
  await tick();
  let request = await reply('settings-save');
  assert.equal(request.settings.tools[0]!.defaultProfile, '');
  button('profile-remove-plugin-acme/local-ask').click();
  submit('profile-remove-form');
  await tick();
  request = await reply('settings-save');
  assert.deepEqual(request.settings.tools[0]!.profiles, []);
  // Without profiles, the group goes.
  assert.deepEqual(profileGroups(), []);
});

test('Settings shows the categories, session defaults, tools and profiles in order', async () => {
  await setup();
  const ids = (selector: string) => Array.from(document.querySelectorAll(selector), item => item.id);
  assert.deepEqual(ids('.settings-rail button'), ['settings-cat-general', 'settings-cat-sessions', 'settings-cat-prompts', 'settings-cat-server']);
  assert.equal(node('settings-cat-general').getAttribute('aria-current'), 'page');
  assert.deepEqual(ids('#settings-pane-sessions :is(#settings-tool, #settings-tools, #settings-profiles)'),
    ['settings-tool', 'settings-tools', 'settings-profiles']);
  assert.deepEqual(Array.from(document.querySelectorAll('.tool-table th[scope="col"]'), th => th.textContent),
    ['On', 'Name', 'Command', 'Actions']);
  assert.equal(node('tool-add').textContent, '＋ Add tool');
  assert.ok(button('title-test').hidden && button('title-test').disabled);
  node('tool-add').click();
  assert.ok(node('tool-editor-dialog').matches('dialog.tool-editor-dialog[aria-labelledby="tool-editor-title"]'));
  assert.ok(node('tool-editor').matches('form.tool-editor[hidden]'));
  assert.ok(node('plugin-editor').matches('form.tool-editor[novalidate]'));
  assert.ok(button('plugin-submit').disabled);
  assert.equal(button('plugin-submit').textContent, 'Install plugin');
  assert.equal(document.querySelector('#tool-tabs, #tool-models'), null);
  assert.doesNotMatch(node('tool-editor-dialog').textContent, /Custom|Default model|Default thinking effort|Default permissions/);
  for (const id of ['tool-remove-dialog', 'profile-editor-dialog', 'profile-remove-dialog']) assert.ok(node(id) instanceof HTMLDialogElement);
});

test('the Port field passes all digits to validation', async () => {
  const { type, pending } = await setup();
  assert.ok(!field('settings-port').hasAttribute('maxlength'));
  type('settings-port', '123456');
  change('settings-port');
  assert.equal(field('settings-port').value, '123456');
  assert.equal(node('settings-port-error').hidden, false);
  assert.equal(pending.length, 0);
});

test('Settings keeps the prompt dialogs and the order of the composer menu', async () => {
  await setup();
  assert.ok(node('settings-prompt-groups').classList.contains('prompt-groups'));
  assert.equal(button('prompt-group-add').textContent, '＋ Add group');
  node('prompt-add-top-level').click();
  assert.ok(node('prompt-group') instanceof HTMLSelectElement);
  for (const id of ['prompt-group-dialog', 'prompt-editor-dialog', 'prompt-remove-dialog']) assert.ok(node(id) instanceof HTMLDialogElement);
  assert.ok(node('prompt-editor').matches('form.tool-editor[novalidate]'));
  // The server counts code points. A maxlength would count UTF-16 code units.
  assert.ok(!field('prompt-name').hasAttribute('maxlength'));
  const ids = ['composer-attach', 'handoff-open', 'composer-prompts', 'composer-prompts-note', 'composer-prompts-manage', 'composer-flyout'];
  assert.deepEqual(Array.from(node('composer-menu').querySelectorAll(ids.map(id => '#' + id).join(',')), item => item.id), ids);
  assert.doesNotMatch(node('composer-menu').textContent, /＋ Attach files|Put in message editor/);
});

test('a save in General preserves an unfinished branch and the focused tool button', async () => {
  const { type, reply } = await setup();
  type('settings-base', 'feature/wip');
  field('settings-appearance').value = 'light';
  change('settings-appearance');
  const toggle = button('tool-switch-a');
  toggle.focus();
  await tick();
  const request = await reply('settings-save');
  assert.equal(request.settings.appearance, 'light');
  assert.equal(request.settings.base, 'HEAD');
  assert.equal(field('settings-base').value, 'feature/wip');
  assert.equal(document.activeElement, toggle);
  assert.equal(button('tool-switch-a'), toggle);
});
