import { transport, ConnectionError } from './protocol.js';
import { mountPage, node } from './test/page.js';
import { create } from '@bufbuild/protobuf';
import { PreparationSchema, SettingsSchema } from './gen/bbflow/v1/model_pb.js';
import { readPreparation, readSettings, type PreparationConfig, type RequestFor } from './gen/api.js';
import type { PluginDescriptor, Tool, Profile, PreparedSession, ToolPreviewRequest, ToolPreview, Preparation } from './protocol.js';
import { test, type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { applyPluginsRevision, setPlugins } from './plugins.js';
import { PreparationEditor } from './preparation.js';
import { followKeyboard } from './keyboard.js';
import { permissionChoices, permissionHelp } from './model-choice.js';
import { VERSION } from './protocol.js';

const defaultPlugins: PluginDescriptor[] = [
  { inputs: [], id: 'codex', name: 'Codex', origin: 'builtin', program: 'codex', hasSession: true, models: { source: 'command', effort: { defaultChoices: ['low', 'medium', 'high'], style: 'separate' } }, permissions: [{ value: 'read-only', label: 'Read Only' }], firstMessage: true, hasUsage: true, hasTitle: true, titleUsesPath: true },
  { inputs: [], id: 'claude', name: 'Claude Code', origin: 'builtin', program: 'claude', hasSession: true, models: { source: 'command', effort: { defaultChoices: ['low', 'medium', 'high'], style: 'separate' } }, permissions: [{ value: 'plan', label: 'Plan' }], firstMessage: true, hasUsage: true, hasTitle: true, titleUsesPath: true },
  { inputs: [], id: 'agy', name: 'Antigravity', origin: 'builtin', program: 'agy', hasSession: true, models: { source: 'command', effort: { defaultChoices: ['low', 'medium', 'high'], style: 'model-suffix' } }, permissions: [{ value: 'plan', label: 'Plan' }], firstMessage: true, hasUsage: true },
  { inputs: [], permissions: [], id: 'apple', name: 'Apple Foundation Models', origin: 'builtin', program: '/usr/bin/fm', hasSession: false, hasTitle: true, titleUsesPath: false },
  { inputs: [], permissions: [], id: 'acme/local', name: 'Acme Local', origin: 'external', program: '/opt/acme/local', hasSession: true },
];

let ports = 1234;
const settle = async () => { for (let turn = 0; turn < 4; turn++) await new Promise(resolve => setTimeout(resolve, 2)); };
const draft = (id: string, title: string): PreparedSession & { preparation: Preparation } => ({
  id, title, workspace: '/w', projectId: 'repo', status: 'draft', archived: false, pinned: false,
  preparation: { ...readPreparation(create(PreparationSchema)), revision: 1 },
});

// The server holds each settings and parent read until the test releases it.
function fixture(t: TestContext) {
  setPlugins([], -1);
  const server = { pid: 1, executable: '', protocol: VERSION, instance: `fixture-${ports}`, dataDir: '/fixture', port: ports++ };
  mountPage();
  const reads: (() => void)[] = [], checks: (() => void)[] = [];
  const messages: (() => void)[] = [];
  const parents: { reply(): void; fail(): void }[] = [];
  const inspections: string[] = [], saves: string[] = [], previews: ToolPreviewRequest[] = [], prepared: PreparationConfig[] = [];
  // The replies about the workspace wait when the test sets checks. tools are the tools
  // of Settings. saved holds the fields of the tool that a reply to a save adds, as the
  // server does.
  const hold: {
    checks: boolean; git?: boolean; tools: Tool[]; plugins: PluginDescriptor[]; preview(request: ToolPreviewRequest): ToolPreview; saved: Partial<Preparation>;
  } = { checks: false, tools: [], plugins: defaultPlugins, preview: req => ({ command: req.base || '' }), saved: {} };
  let revision = 1;
  const refresh = (plugins: PluginDescriptor[]) => {
    hold.plugins = plugins;
    return applyPluginsRevision(server, ++revision);
  };
  t.mock.method(transport, 'unary', (_: unknown, request: RequestFor) => new Promise<unknown>((resolve, reject) => {
      if (request.operation === 'plugin-list') resolve({ revision, plugins: hold.plugins });
      if (request.operation === 'tool-preview') { previews.push(request); resolve(hold.preview(request)); }
      if (request.operation === 'tool-models') resolve({ type: request.toolType, source: '', loaded: '', efforts: [], models: [] });
      if (request.operation === 'settings-get') reads.push(() => resolve({ revision: 1, tools: hold.tools, shellOff: false }));
      if (request.operation === 'composer-draft') messages.push(() => resolve({
        draft: { revision: 1, text: request.session, attachments: [], pending: false }, attachments: [],
      }));
      if (request.operation === 'session-config' && request.preparation) {
        saves.push(request.name ?? '');
        prepared.push(request.preparation);
        resolve({ id: request.session, title: request.name, workspace: '/w', projectId: 'repo', preparation: { ...hold.saved, ...request.preparation, revision: request.preparation.revision + 1 } });
      } else if (request.operation === 'session-config') {
        parents.push({ reply: () => resolve({ id: request.session, workspace: '/parent', run: { id: 'run', status: 'running' } }), fail: () => reject(new ConnectionError('no parent', false, true)) });
      }
      if (request.operation === 'workspace-inspect') {
        inspections.push(request.workspace);
        const check = () => resolve(hold.git ? { available: true, branch: 'main', head: '01234567' }
          : { available: false, reason: 'Not a Git folder.' });
        if (hold.checks) checks.push(check); else check();
      }
  }));
  const managed: string[] = [];
  const controls = { ready: false };
  const editor = new PreparationEditor({ server: () => server, changed() {}, start() {},
    controls: () => {
      controls.ready = editor.canStart;
      editor.showSummary('Review the tide chart.\nCheck the labels.', 1);
    }, manage: id => managed.push(id) });
  const nodes = {
    'launch-command': node('launch-command'),
    'launch-effort': node<HTMLSelectElement>('launch-effort'),
    'launch-error': node('launch-error'),
    'launch-form': node<HTMLFormElement>('launch-form'),
    'launch-inputs': node('launch-inputs'),
    'launch-models': node('launch-models'),
    'launch-name': node<HTMLInputElement>('launch-name'),
    'launch-parent-path': node('launch-parent-path'),
    'launch-permission': node<HTMLSelectElement>('launch-permission'),
    'launch-place-help': node('launch-place-help'),
    'launch-place-parent-label': node('launch-place-parent-label'),
    'launch-place-title': node('launch-place-title'),
    'launch-profile-chips': node('launch-profile-chips'),
    'launch-profiles': node('launch-profiles'),
    'launch-tool': node<HTMLSelectElement>('launch-tool'),
    'launch-worktree-option': node('launch-worktree-option'),
  };
  node('preparation').hidden = true;
  return { editor, controls, refresh, reads, messages, parents, inspections, checks, saves, previews, prepared, hold, managed, name: nodes['launch-name'], error: nodes['launch-error'], command: nodes['launch-command'],
    placeTitle: nodes['launch-place-title'], parentPath: nodes['launch-parent-path'], placeLabel: nodes['launch-place-parent-label'],
    placeHelp: nodes['launch-place-help'], worktreeOption: nodes['launch-worktree-option'], form: nodes['launch-form'], nodes };
}

test('the draft restores the message before the first paint after focus on iOS', async t => {
  const { editor, reads } = fixture(t);
  const opened = editor.open(draft('a', 'Draft'));
  await settle();
  reads.shift()!();
  await opened;
  const message = node<HTMLTextAreaElement>('composer-text');
  message.disabled = false;
  message.value = 'Review this change';
  message.setSelectionRange(7, 11);
  t.mock.method(window.CSS, 'supports', () => true);
  const frame = t.mock.method(window, 'requestAnimationFrame', (_callback: FrameRequestCallback) => 1);
  message.focus();
  assert.ok(message.style.transform);
  frame.mock.calls[0]!.arguments[0](0);
  assert.equal(message.style.transform, '');
  assert.deepEqual([message.selectionStart, message.selectionEnd], [7, 11]);
  assert.ok(document.activeElement === message);
});

test('＋ and Next keep the draft keyboard open until click and dismissal resets only the page offset', async t => {
  const { editor, reads, name } = fixture(t);
  const opened = editor.open(draft('a', 'Draft'));
  await settle();
  reads.shift()!();
  await opened;
  const message = node<HTMLTextAreaElement>('composer-text');
  message.disabled = false;
  const view = Object.assign(new window.EventTarget(), { height: 384, pageTop: 186, scale: 1 });
  Object.defineProperty(window, 'visualViewport', { value: view });
  Object.defineProperty(window, 'scrollY', { value: view.pageTop });
  Object.defineProperty(document.documentElement, 'clientHeight', { value: 714 });
  const scroll = t.mock.method(window, 'scrollTo', () => {});
  followKeyboard();
  message.scrollTop = 42;
  message.focus();
  const press = (id: string, button = 0) => node(id).dispatchEvent(new window.MouseEvent('mousedown', { button, cancelable: true }));
  for (const id of ['composer-menu-open', 'composer-submit']) {
    assert.equal(press(id), false);
    assert.equal(press(id, 2), true);
  }
  assert.equal(editor.writing, true);
  name.focus();
  assert.equal(press('composer-submit'), true);
  assert.equal(press('composer-menu-open'), true);
  await Promise.resolve();
  assert.equal(scroll.mock.callCount(), 0);
  message.focus();
  message.blur();
  message.focus();
  await Promise.resolve();
  assert.equal(scroll.mock.callCount(), 0);
  message.blur();
  await Promise.resolve();
  assert.deepEqual(scroll.mock.calls[0]?.arguments, [0, 0]);
  assert.equal(message.scrollTop, 42);

  // Safari still reports the keyboard height and the caret offset on Next.
  message.focus();
  editor.next();
  assert.ok(document.activeElement === node('draft-settings'));
  assert.deepEqual(scroll.mock.calls[1]?.arguments, [0, 0]);
  assert.equal(message.scrollTop, 42);
  node('draft-back').querySelector('button')!.click();
  view.height = 714;
  view.dispatchEvent(new window.Event('resize'));
  message.focus();
  assert.equal(press('composer-submit'), true);
  assert.equal(press('composer-menu-open'), true);
  message.blur();
  await Promise.resolve();
  assert.equal(scroll.mock.callCount(), 2);
});

test('switching drafts keeps the old form and message together until both reads finish', async t => {
  const { editor, reads, messages, name } = fixture(t);
  let text = '';
  const open = (id: string) => editor.open(draft(id, 'Draft ' + id), {
    holds: () => false,
    select: async (_, state) => { text = state!.draft.text; },
  });
  const first = open('a');
  await settle();
  reads.shift()!();
  messages.shift()!();
  await first;
  const second = open('b');
  await settle();
  reads.shift()!();
  await settle();
  assert.deepEqual([name.value, text], ['Draft a', 'a']);
  const third = open('c');
  await settle();
  messages.shift()!();
  await second;
  messages.shift()!();
  await settle();
  assert.deepEqual([name.value, text], ['Draft a', 'a']);
  reads.shift()!();
  await third;
  assert.deepEqual([name.value, text], ['Draft c', 'c']);
});

test('an open of a draft shows the draft', async t => {
  const { editor, reads, name } = fixture(t);
  const opened = editor.open(draft('a', 'First draft'));
  await settle();
  reads.shift()!();
  await opened;
  assert.equal(editor.visible, true);
  assert.equal(name.value, 'First draft');
});

test('a draft keeps its branch and base across a worktree toggle and saves both fields', async t => {
  const { editor, reads, hold, prepared } = fixture(t);
  hold.git = true;
  const opened = editor.open(draft('a', 'New worktree'));
  await settle();
  reads.shift()!();
  await opened;
  await settle();
  const worktree = node<HTMLInputElement>('launch-worktree');
  worktree.click();
  const base = node<HTMLInputElement>('launch-base');
  const branch = node<HTMLInputElement>('launch-branch');
  base.value = 'main';
  base.dispatchEvent(new window.Event('input', { bubbles: true }));
  branch.value = 'feature/demo';
  branch.dispatchEvent(new window.Event('input', { bubbles: true }));
  worktree.click();
  assert.ok(node('worktree-options').hidden);
  worktree.click();
  assert.ok(!node('worktree-options').hidden);
  assert.equal(branch.value, 'feature/demo');
  await editor.flush();
  assert.equal(prepared.at(-1)?.worktree, true);
  assert.equal(prepared.at(-1)?.branch, 'feature/demo');
  assert.equal(prepared.at(-1)?.base, 'main');
});

test('leaving launch options restores Unqueue immediately before Send now', async t => {
  const { editor, reads } = fixture(t);
  const opened = editor.open(draft('a', 'First draft'));
  await settle();
  reads.shift()!();
  await opened;
  const order = () => [...node('composer-actions').children].map(child => child.id);
  const initial = order();
  editor.next();
  assert.equal(node('composer-submit').parentElement?.id, 'draft-buttons');
  await editor.close();
  assert.equal(node('composer-submit').nextElementSibling?.id, 'composer-send-now');
  assert.deepEqual(order(), initial);
});

test('a close during an open keeps the draft editor hidden', async t => {
  const { editor, reads } = fixture(t);
  const opened = editor.open(draft('a', 'First draft'));
  await settle();
  // Another view opens before the settings arrive. It closes the editor.
  await editor.close();
  reads.shift()!();
  await opened;
  assert.equal(editor.visible, false);
});

test('a later open shows its draft, also when the earlier settings arrive last', async t => {
  const { editor, reads, name } = fixture(t);
  const first = editor.open(draft('a', 'First draft'));
  await settle();
  const second = editor.open(draft('b', 'Second draft'));
  await settle();
  reads.pop()!();
  await second;
  reads.pop()!();
  await first;
  assert.equal(editor.visible, true);
  assert.equal(name.value, 'Second draft');
});

test('a stopped open leaves the form of the earlier draft and reads no workspace', async t => {
  const { editor, reads, inspections, name } = fixture(t);
  const first = editor.open(draft('a', 'First draft'));
  await settle();
  reads.shift()!();
  await first;
  assert.deepEqual(inspections, ['/w']);
  const second = editor.open(draft('b', 'Second draft'));
  await settle();
  // The view leaves before the settings of the second draft arrive.
  editor.stopOpen();
  reads.shift()!();
  await second;
  assert.equal(editor.visible, true);
  assert.equal(name.value, 'First draft');
  assert.deepEqual(inspections, ['/w']);
});

test('a stopped open of a new form shows no form', async t => {
  const { editor, reads, inspections } = fixture(t);
  const opened = editor.open(draft('a', 'First draft'));
  await settle();
  editor.stopOpen();
  reads.shift()!();
  await opened;
  assert.equal(editor.visible, false);
  assert.deepEqual(inspections, []);
});

test('the open of a sub-session draft reads its parent before it changes the form', async t => {
  const { editor, reads, parents, name, placeTitle, parentPath } = fixture(t);
  const first = editor.open(draft('a', 'First draft'));
  await settle();
  reads.shift()!();
  await first;
  const sub = { ...draft('b', 'Sub draft'), parentId: 'p' };
  // The parent read fails. The form of the first draft stays complete.
  const failed = assert.rejects(editor.open(sub), /no parent/);
  await settle();
  reads.shift()!();
  await settle();
  assert.deepEqual([name.value, name.hidden, placeTitle.hidden], ['First draft', false, true]);
  parents.shift()!.fail();
  await failed;
  assert.deepEqual([name.value, name.hidden, placeTitle.hidden], ['First draft', false, true]);
  // With both replies, the form shows the sub-session draft and the workspace of its parent.
  const opened = editor.open(sub);
  await settle();
  reads.shift()!();
  parents.shift()!.reply();
  await opened;
  assert.deepEqual([name.value, placeTitle.hidden, parentPath.textContent], ['Sub draft', false, '/parent']);
});

test('the draft of a fork has the workspace choices, with the workspace of its source', async t => {
  const { editor, reads, parents, name, placeTitle, parentPath, placeLabel, placeHelp, worktreeOption } = fixture(t);
  // The form reads the source of the fork, as it reads the parent of a sub-session.
  const opened = editor.open({ ...draft('f', 'Fork of a session'), forkSource: 's' });
  await settle();
  reads.shift()!();
  parents.shift()!.reply();
  await opened;
  assert.deepEqual([name.value, placeTitle.hidden, worktreeOption.hidden, parentPath.textContent], ['Fork of a session', false, true, '/parent']);
  assert.deepEqual([placeLabel.textContent, placeHelp.textContent], ['Source workspace', 'Both sessions change the same files.']);
  assert.ok(placeHelp.closest('label')!.contains(placeLabel));
  assert.match(node('launch-place-worktree').closest('label')!.textContent!, /Only committed files/);
  assert.doesNotMatch(node('launch-repository').textContent!, /committed files/);
  // The source has a terminal, so the draft can start in its workspace after the check.
  await settle();
  assert.equal(editor.canStart, true);
  // A sub-session draft after it shows the parent label again.
  const sub = editor.open({ ...draft('b', 'Sub draft'), parentId: 'p' });
  await settle();
  reads.shift()!();
  parents.shift()!.reply();
  await sub;
  assert.deepEqual([placeLabel.textContent, placeHelp.textContent], ['Parent workspace', 'Both sessions change the same files.']);
  // A draft that is neither has the worktree checkbox.
  const plain = editor.open(draft('a', 'First draft'));
  await settle();
  reads.shift()!();
  await plain;
  assert.deepEqual([placeTitle.hidden, worktreeOption.hidden], [true, false]);
});

test('the open ends when the form shows, and Start terminal waits for the workspace check', async t => {
  const { editor, reads, checks, hold } = fixture(t);
  hold.checks = true;
  const opened = editor.open(draft('a', 'First draft'));
  await settle();
  reads.shift()!();
  await opened;
  assert.equal(editor.visible, true);
  assert.equal(editor.canStart, false);
  // The view leaves a draft without an edit during the check.
  await editor.flush();
  checks.shift()!();
  await settle();
  assert.deepEqual([editor.canStart, editor.startLabel], [true, 'Start terminal']);
});

test('a save of an edit waits for the workspace check', async t => {
  const { editor, reads, checks, saves, hold, name } = fixture(t);
  hold.checks = true;
  const opened = editor.open(draft('a', 'First draft'));
  await settle();
  reads.shift()!();
  await opened;
  name.value = 'Renamed draft';
  name.dispatchEvent(new window.Event('input'));
  const flushed = editor.flush();
  await settle();
  assert.deepEqual(saves, []);
  checks.shift()!();
  await flushed;
  assert.deepEqual(saves, ['Renamed draft']);
  assert.equal(editor.unsaved, false);
});

test('the form hides when the view selects another session, and stays for its own session', async t => {
  const { editor, reads } = fixture(t);
  const opened = editor.open(draft('a', 'First draft'));
  await settle();
  reads.shift()!();
  await opened;
  editor.showOnly('a');
  assert.equal(editor.visible, true);
  editor.showOnly('b');
  assert.equal(editor.visible, false);
  // The open of the other draft fails. No form shows for the selected session.
  const { preparation: _, ...withoutPreparation } = draft('b', 'Second draft');
  await editor.open(withoutPreparation);
  assert.equal(editor.visible, false);
});

test('the start follows the first message choice of the tool, also for a tool that is off', async t => {
  const { editor, reads, hold } = fixture(t);
  const tool = (id: string, type: string, firstMessage: Tool['firstMessage'], enabled = true): Tool => ({ id, name: id, command: id, type, origin: type.includes('/') ? 'external' : 'builtin', profiles: [], defaultProfile: '', enabled, path: '', firstMessage });
  hold.tools = [tool('builtin-codex', 'codex', 'argument'), tool('builtin-claude', 'claude', 'manual', false), tool('plugin-acme/local', 'acme/local', 'manual')];
  const open = async (toolId: string, toolType: string) => {
    const session = draft('a', 'First draft');
    Object.assign(session.preparation, { toolId, toolType });
    const opened = editor.open(session);
    await settle();
    reads.shift()!();
    await opened;
    return editor.delivery;
  };
  assert.equal(await open('builtin-codex', 'codex'), 'argument');
  // The draft keeps a tool that was turned off. Its choice in Settings still applies.
  assert.equal(await open('builtin-claude', 'claude'), 'manual');
  assert.equal(await open('plugin-acme/local', 'acme/local'), 'manual');
  // A tool that Settings removed has the default of its plugin. A plugin without the first
  // message and Shell stay manual.
  assert.equal(await open('removed', 'claude'), 'argument');
  assert.equal(await open('removed', 'acme/local'), 'manual');
  assert.equal(await open('', ''), 'manual');
});

test('a draft with a missing plugin cannot start, and the preview keeps the reason of a failed start', async t => {
  const { editor, refresh, reads, hold, error, previews, prepared, name, nodes } = fixture(t);
  hold.plugins = [
    ...defaultPlugins,
    { inputs: [], permissions: [], id: 'acme/guard', name: 'Acme Guard', origin: 'external', program: 'guard', hasSession: true },
    { inputs: [], permissions: [], id: 'acme/titler', name: 'Acme Titler', origin: 'external', program: 'titler', hasSession: false, hasTitle: true },
  ];
  // 1. Missing plugin disables Start and shows an error while keeping the draft open.
  const missing = draft('m', 'Missing plugin draft');
  Object.assign(missing.preparation, { toolId: 'plugin-acme/gone', toolName: 'Gone', toolType: 'acme/gone', command: 'gone', permission: 'plan', inputs: { issue: 'QA-177' } });
  let opened = editor.open(missing);
  await settle();
  reads.shift()!();
  await opened;
  await settle();
  assert.equal(editor.visible, true);
  assert.equal(editor.canStart, false);
  assert.match(error.textContent, /not installed/);
  // A save of another field keeps the choices and the input values of the missing
  // plugin, so the server keeps the draft. The reply of the save has the snapshot of the
  // tool, as the server sends it.
  hold.saved = { toolType: 'acme/gone', toolName: 'Gone', command: 'gone' };
  name.value = 'Renamed draft';
  name.dispatchEvent(new window.Event('input'));
  await editor.flush();
  assert.equal(prepared.at(-1)!.permission, 'plan');
  assert.deepEqual(prepared.at(-1)!.inputs, { issue: 'QA-177' });
  // The plugin comes back while the draft is open. Its Issue field shows the saved value,
  // and the preview sends it.
  const back: PluginDescriptor[] = [...hold.plugins, { id: 'acme/gone', name: 'Gone', origin: 'external', program: 'gone', hasSession: true, permissions: [{ value: 'plan', label: 'Plan' }], inputs: [{ id: 'issue', label: 'Issue' }] }];
  await refresh(back);
  await settle();
  assert.equal(nodes['launch-inputs'].querySelector('input')!.value, 'QA-177');
  assert.deepEqual(previews.at(-1)!.inputs, { issue: 'QA-177' });

  // 2. The app shows the reason of a failed start after it opens the draft again. The reply
  // of the preview of the open does not hide it.
  hold.preview = () => ({ command: 'guard' });
  const guarded = draft('g', 'Guard draft');
  Object.assign(guarded.preparation, { toolId: 'plugin-acme/guard', toolName: 'Acme Guard', toolType: 'acme/guard', command: 'guard', permission: 'read-only' });
  opened = editor.open(guarded);
  await settle();
  reads.shift()!();
  await opened;
  editor.showError(new Error('the launch options of this draft are no longer valid'));
  await settle();
  assert.equal(error.hidden, false);
  assert.match(error.textContent, /no longer valid/);
  assert.equal(editor.canStart, true);
  // A preview problem replaces the error, and it hides again when the preview passes.
  hold.preview = () => ({ command: 'guard', error: 'guard: invalid model' });
  name.dispatchEvent(new window.Event('input'));
  await settle();
  assert.equal(error.textContent, 'guard: invalid model');
  assert.equal(editor.canStart, false);
  hold.preview = () => ({ command: 'guard' });
  name.dispatchEvent(new window.Event('input'));
  await settle();
  assert.equal(error.hidden, true);
  assert.equal(editor.canStart, true);
  // The plugin has no permission modes now. The preview and a save of another field keep
  // the saved mode. The Permissions menu shows it, so that the user can see it.
  hold.saved = { toolType: 'acme/guard', toolName: 'Acme Guard', command: 'guard' };
  const permission = nodes['launch-permission'];
  assert.equal(previews.at(-1)!.permission, 'read-only');
  assert.equal(nodes['launch-models'].hidden, false);
  assert.deepEqual([...permission.options].map(choice => choice.value), ['', 'read-only']);
  assert.equal(permission.value, 'read-only');
  name.value = 'Guard draft again';
  name.dispatchEvent(new window.Event('input'));
  await editor.flush();
  assert.equal(prepared.at(-1)!.permission, 'read-only');
  // The server rejects the mode, so Start is off. CLI default clears the mode, and the
  // menu hides.
  hold.preview = request => request.permission ? { command: 'guard', error: 'Acme Guard has no permission modes.' } : { command: 'guard' };
  name.dispatchEvent(new window.Event('input'));
  await settle();
  assert.equal(editor.canStart, false);
  assert.equal(error.textContent, 'Acme Guard has no permission modes.');
  permission.value = '';
  permission.dispatchEvent(new window.Event('change'));
  await settle();
  assert.equal(editor.canStart, true);
  assert.equal(nodes['launch-models'].hidden, true);
  await editor.flush();
  assert.equal(prepared.at(-1)!.permission, '');

  // 3. A plugin that an update made title-only cannot start a session.
  const titleOnly = draft('t', 'Title-only draft');
  Object.assign(titleOnly.preparation, { toolId: 'plugin-acme/titler', toolName: 'Acme Titler', toolType: 'acme/titler', command: 'titler' });
  opened = editor.open(titleOnly);
  await settle();
  reads.shift()!();
  await opened;
  await settle();
  assert.equal(editor.canStart, false);
  assert.match(error.textContent, /does not support interactive sessions/);
});

// The chips of the Profile row, with the selected chip marked by *, then Manage….
type Nodes = ReturnType<typeof fixture>['nodes'];
const profileChips = (nodes: Nodes) => [...nodes['launch-profile-chips'].querySelectorAll('button')];
const profileRow = (nodes: Nodes) => nodes['launch-profiles'].hidden ? null
  : profileChips(nodes).map(chip => (chip.getAttribute('aria-pressed') === 'true' ? '*' : '') + chip.textContent);

test('the Profile row shows the profiles of the tool, applies one, and follows the menus', async t => {
  const { editor, reads, hold, prepared, managed, nodes } = fixture(t);
  const daily = { id: 'daily', name: 'Daily', model: 'opus', effort: 'high', permission: 'plan' };
  const quick = { id: 'quick', name: 'Quick fix', model: 'sonnet', effort: 'low', permission: '' };
  const tool = (id: string, type: string, profiles: Profile[] = [], defaultProfile = ''): Tool => ({ id, name: id, command: id, type, origin: type.includes('/') ? 'external' : 'builtin', profiles, defaultProfile, enabled: true, path: '', firstMessage: 'manual' });
  hold.tools = [tool('builtin-claude', 'claude', [daily, quick], 'daily'), tool('builtin-codex', 'codex'), tool('plugin-acme/local', 'acme/local')];
  const session = draft('a', 'First draft');
  Object.assign(session.preparation, { toolId: 'builtin-claude', toolType: 'claude', toolName: 'Claude Code', command: 'claude', model: 'opus', effort: 'high', permission: 'plan' });
  const opened = editor.open(session);
  await settle();
  reads.shift()!();
  await opened;
  const label = node('launch-profiles-label');
  assert.equal(label.textContent, 'Profile');
  // The draft has the choices of Daily, so Daily is selected.
  assert.deepEqual(profileRow(nodes), ['*Daily', 'Quick fix', 'Manage…']);
  // A profile applies its choices to the menus, and the draft saves them.
  profileChips(nodes)[1]!.click();
  assert.deepEqual(profileRow(nodes), ['Daily', '*Quick fix', 'Manage…']);
  await editor.flush();
  assert.deepEqual([prepared.at(-1)!.model, prepared.at(-1)!.effort, prepared.at(-1)!.permission], ['sonnet', 'low', '']);
  // A refresh with the same content keeps the chips. A new render keeps the focus on the
  // chip of the same profile.
  const chips = profileChips(nodes);
  editor.controls(false);
  assert.ok(profileChips(nodes)[1] === chips[1]);
  chips[1]!.focus();
  // A change in a menu that matches no profile selects no chip.
  nodes['launch-effort'].value = 'medium';
  nodes['launch-effort'].dispatchEvent(new window.Event('change'));
  assert.deepEqual(profileRow(nodes), ['Daily', 'Quick fix', 'Manage…']);
  assert.equal(label.textContent, 'Profile · Custom');
  assert.ok(profileChips(nodes)[1] === chips[1]);
  assert.ok(document.activeElement === chips[1]);
  // Manage… opens the profiles of the tool in Settings.
  profileChips(nodes).at(-1)!.click();
  assert.deepEqual(managed, ['builtin-claude']);
  // A profile change in Settings refreshes the chips and keeps the draft choices.
  const renamed = tool('builtin-claude', 'claude', [{ ...daily, name: 'Regular' }, quick], 'daily');
  editor.refreshTools({ ...readSettings(create(SettingsSchema)), tools: [renamed, ...hold.tools.slice(1)] });
  assert.deepEqual(profileRow(nodes), ['Regular', 'Quick fix', 'Manage…']);
  assert.equal(nodes['launch-effort'].value, 'medium');
  // A tool without profiles still has the row, with Manage… only. A tool change brings
  // the choices of its default profile, or no choices without a default profile.
  nodes['launch-tool'].value = 'builtin-codex';
  nodes['launch-tool'].dispatchEvent(new window.Event('change'));
  assert.deepEqual(profileRow(nodes), ['Manage…']);
  assert.equal(label.textContent, 'Profile');
  await editor.flush();
  assert.deepEqual([prepared.at(-1)!.toolId, prepared.at(-1)!.model, prepared.at(-1)!.effort, prepared.at(-1)!.permission], ['builtin-codex', '', '', '']);
  nodes['launch-tool'].value = 'builtin-claude';
  nodes['launch-tool'].dispatchEvent(new window.Event('change'));
  assert.deepEqual(profileRow(nodes), ['*Regular', 'Quick fix', 'Manage…']);
  await editor.flush();
  assert.deepEqual([prepared.at(-1)!.model, prepared.at(-1)!.effort, prepared.at(-1)!.permission], ['opus', 'high', 'plan']);
  // A plugin without models and permission modes and Shell have no row.
  for (const id of ['plugin-acme/local', '']) {
    nodes['launch-tool'].value = id;
    nodes['launch-tool'].dispatchEvent(new window.Event('change'));
    assert.equal(profileRow(nodes), null, id);
  }
  // The chips wait while the draft cannot change, as the other fields do.
  nodes['launch-tool'].value = 'builtin-claude';
  nodes['launch-tool'].dispatchEvent(new window.Event('change'));
  editor.controls(true);
  assert.ok(profileChips(nodes).every(chip => chip.disabled));
});

test('a search draft changes a terminal-only choice to an available chat tool', async t => {
  const { editor, reads, hold, prepared } = fixture(t);
  hold.plugins = [...defaultPlugins, { inputs: [], permissions: [], id: 'acme/talk', name: 'Talk', origin: 'external', program: 'talk', hasSession: true, chat: true }];
  const opened = editor.open(draft('a', 'Search'));
  await settle();
  reads.shift()!();
  await opened;
  assert.equal(editor.chatAvailable, false);
  hold.tools = [{ id: 'plugin-acme/talk', name: 'Talk', command: 'talk', type: 'acme/talk', origin: 'external', profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' }];
  const next = editor.open(draft('b', 'Search'));
  await settle();
  reads.shift()!();
  await next;
  assert.equal(editor.chatAvailable, true);
  editor.selectChat();
  assert.ok(editor.writing && editor.chatOn);
  await editor.flush();
  assert.ok(prepared.at(-1)?.chat);
  assert.equal(prepared.at(-1)?.toolId, 'plugin-acme/talk');
  node('launch-mode-terminal').click();
  await editor.flush();
  assert.equal(prepared.at(-1)?.chat, false);
});

test('the command preview of a chat draft asks for the command of a chat turn', async t => {
  const { editor, reads, hold, previews } = fixture(t);
  hold.plugins = [...defaultPlugins, { inputs: [], permissions: [], id: 'acme/talk', name: 'Talk', origin: 'external', program: 'talk', hasSession: true, chat: true }];
  hold.tools = [{ id: 'plugin-acme/talk', name: 'Talk', command: 'talk --tui', type: 'acme/talk', origin: 'external', profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' }];
  for (const [id, chat] of [['a', true], ['b', false]] as const) {
    const session = draft(id, 'Talk');
    Object.assign(session.preparation, { toolId: 'plugin-acme/talk', toolType: 'acme/talk', toolName: 'Talk', command: 'talk --tui', chat });
    const opened = editor.open(session);
    await settle();
    reads.shift()!();
    await opened;
    await settle();
    assert.equal(editor.chatOn, chat);
    assert.ok(node('composer-submit').querySelector('svg') === null);
    editor.next();
    assert.equal(node('draft-note').hidden, chat);
    editor.showSummary('  ', 0);
    assert.ok(node('draft-note').hidden);
    const fix = node<HTMLButtonElement>('draft-fix');
    assert.equal(fix.hidden, !chat);
    editor.showSummary('Operation prompt', 0, true);
    assert.equal(fix.hidden, false);
    assert.equal(fix.textContent, 'Add a message');
    editor.showSummary('', 0);
    if (chat) {
      assert.match(node('draft-back').textContent!, /Add a message to start chat/);
      node('launch-form').dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', ctrlKey: true }));
      assert.ok(editor.writing);
      editor.next();
      editor.showSummary('', 1);
      assert.ok(fix.hidden);
    }
    const selectedIcon = node('launch-mode').querySelector('[aria-pressed="true"] svg');
    assert.ok(selectedIcon);
    assert.equal(node('composer-submit').querySelector('svg')?.outerHTML, selectedIcon.outerHTML);
    const other = node<HTMLButtonElement>('other-start');
    assert.equal(other.disabled, true);
    assert.equal(other.textContent, chat ? 'Start terminal' : 'Start chat');
    assert.ok(node('draft-buttons').children[chat ? 1 : 0] === node('composer-submit'));
    node(chat ? 'launch-mode-terminal' : 'launch-mode-chat').click();
    assert.ok(node('draft-buttons').children[chat ? 0 : 1] === node('composer-submit'));
    assert.equal(other.textContent, chat ? 'Start chat' : 'Start terminal');
    node(chat ? 'launch-mode-chat' : 'launch-mode-terminal').click();
    await editor.flush();
    assert.ok(node('launch-tool-cards').querySelector('small') === null);
    assert.equal(node('launch-tool-cards').querySelector('[aria-pressed="true"] strong')?.textContent, 'Talk');
    assert.equal(previews.at(-1)!.toolType, 'acme/talk');
    assert.equal(previews.at(-1)!.chat, chat ? true : undefined);
  }
});

test('a draft of a plugin with inputs starts only with a value in each field, and saves the values', async t => {
  const { editor, controls, reads, hold, prepared, previews, nodes } = fixture(t);
  hold.plugins = [...defaultPlugins, { permissions: [], id: 'acme/ticket', name: 'Ticket', origin: 'external', program: 'ticket', hasSession: true, inputs: [{ id: 'issue', label: 'Issue' }] }];
  hold.tools = [{ id: 'plugin-acme/ticket', name: 'Ticket', command: 'ticket', type: 'acme/ticket', origin: 'external', profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' }];
  const session = draft('a', 'Fix');
  Object.assign(session.preparation, { toolId: 'plugin-acme/ticket', toolType: 'acme/ticket', toolName: 'Ticket', command: 'ticket' });
  const opened = editor.open(session);
  await settle();
  reads.shift()!();
  await opened;
  await settle();
  assert.equal(editor.writing, true);
  assert.equal(node('draft-settings').hidden, true);
  assert.ok(node('composer').contains(node('composer-submit')));
  editor.next();
  assert.equal(editor.writing, false);
  assert.equal(node('draft-settings').hidden, false);
  assert.equal(node('draft-editor').hidden, true);
  assert.equal(node('draft-back').querySelector('span')!.textContent, 'Review the tide chart. Check the labels.');
  assert.equal(node('draft-back').querySelector('small')!.textContent, '1 file');
  assert.ok(node('composer-status').parentElement === node('draft-info'));
  assert.ok(node('launch-options').contains(nodes['launch-inputs']));
  assert.ok(node('launch-panel').nextElementSibling === node('launch-workspace'));
  const box = nodes['launch-inputs'];
  const field = () => box.querySelector('input')!;
  assert.equal(box.hidden, false);
  assert.ok(node('composer-submit').parentElement === node('draft-buttons'));
  assert.ok(node('composer-submit').querySelector('.mode-icon'));
  field().value = 'not valid';
  field().dispatchEvent(new window.Event('input', { bubbles: true }));
  assert.equal(editor.canStart, false);
  field().value = '';
  assert.equal(box.querySelector('label')!.textContent, 'Issue Required');
  assert.deepEqual([field().value, field().required, field().placeholder], ['', true, '']);
  field().dispatchEvent(new window.Event('input', { bubbles: true }));
  const fix = node<HTMLButtonElement>('draft-fix');
  assert.equal(fix.textContent, 'Enter Issue');
  fix.click();
  assert.ok(document.activeElement === field());
  assert.equal(editor.canStart, false);
  // The save and the preview send the value without the spaces at its ends.
  field().value = ' XYZABCD-123 ';
  field().dispatchEvent(new window.Event('input', { bubbles: true }));
  assert.equal(editor.canStart, true);
  await editor.flush();
  assert.ok(fix.hidden);
  assert.deepEqual(prepared.at(-1)!.inputs, { issue: 'XYZABCD-123' });
  assert.deepEqual(previews.at(-1)!.inputs, { issue: 'XYZABCD-123' });
  node('draft-back').querySelector('button')!.click();
  assert.equal(editor.writing, true);
  assert.equal(node('draft-editor').hidden, false);
  assert.ok(node('composer-submit').querySelector('.mode-icon') === null);
  assert.ok(node('composer').contains(node('composer-status')));
  assert.ok(node('composer').contains(node('composer-submit')));
  await assert.rejects(editor.starting(), /cannot start/);
  editor.next();
  assert.equal(field().value, ' XYZABCD-123 ');
  assert.ok(node('composer-submit').parentElement === node('draft-buttons'));
  // The field waits while the draft cannot change, as the other fields do.
  editor.controls(true);
  assert.equal(field().disabled, true);
  editor.controls(false);
  assert.equal(field().disabled, false);
  // Shell has no input. A return to the plugin brings an empty field.
  nodes['launch-tool'].value = '';
  nodes['launch-tool'].dispatchEvent(new window.Event('change'));
  assert.equal(box.hidden, true);
  assert.ok(node('composer-submit').parentElement === node('draft-buttons'));
  assert.equal(node('draft-editor').hidden, true);
  // The placeholder of Shell is marked, so that the style puts no $ before it.
  assert.equal(nodes['launch-command'].textContent, '(no startup command)');
  assert.equal(nodes['launch-command'].classList.contains('no-command'), true);
  assert.equal(editor.canStart, true);
  await editor.flush();
  assert.deepEqual(prepared.at(-1)!.inputs, {});
  assert.equal(controls.ready, true);
  nodes['launch-tool'].value = 'plugin-acme/ticket';
  nodes['launch-tool'].dispatchEvent(new window.Event('change'));
  assert.equal(controls.ready, false);
  assert.equal(field().value, '');
  assert.equal(editor.canStart, false);
  assert.equal(nodes['launch-command'].classList.contains('no-command'), false);
});

test('with the plugin installed, a save drops the value of an input that an update removed', async t => {
  const { editor, reads, hold, prepared, previews, name, nodes } = fixture(t);
  // The update removed the input env. The draft still has its value.
  hold.plugins = [...defaultPlugins, { permissions: [], id: 'acme/ticket', name: 'Ticket', origin: 'external', program: 'ticket', hasSession: true, inputs: [{ id: 'issue', label: 'Issue' }] }];
  hold.tools = [{ id: 'plugin-acme/ticket', name: 'Ticket', command: 'ticket', type: 'acme/ticket', origin: 'external', profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' }];
  hold.saved = { toolType: 'acme/ticket', toolName: 'Ticket', command: 'ticket' };
  const session = draft('a', 'Fix');
  Object.assign(session.preparation, { toolId: 'plugin-acme/ticket', toolType: 'acme/ticket', toolName: 'Ticket', command: 'ticket', inputs: { issue: 'QA-177', env: 'prod' } });
  const opened = editor.open(session);
  await settle();
  reads.shift()!();
  await opened;
  await settle();
  assert.equal(nodes['launch-inputs'].children.length, 1);
  assert.deepEqual(previews.at(-1)!.inputs, { issue: 'QA-177' });
  // A save of another field sends the same values as the preview, so the server drops env.
  name.value = 'Renamed';
  name.dispatchEvent(new window.Event('input'));
  await editor.flush();
  assert.deepEqual(prepared.at(-1)!.inputs, { issue: 'QA-177' });
});

test('after a save dropped a removed input, a save while the plugin is missing sends the saved values', async t => {
  const { editor, refresh, reads, hold, prepared, name, nodes } = fixture(t);
  const ticket: PluginDescriptor = { permissions: [], id: 'acme/ticket', name: 'Ticket', origin: 'external', program: 'ticket', hasSession: true, inputs: [{ id: 'issue', label: 'Issue' }] };
  hold.plugins = [...defaultPlugins, ticket];
  hold.tools = [{ id: 'plugin-acme/ticket', name: 'Ticket', command: 'ticket', type: 'acme/ticket', origin: 'external', profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' }];
  hold.saved = { toolType: 'acme/ticket', toolName: 'Ticket', command: 'ticket' };
  const session = draft('a', 'Fix');
  Object.assign(session.preparation, { toolId: 'plugin-acme/ticket', toolType: 'acme/ticket', toolName: 'Ticket', command: 'ticket', inputs: { issue: 'QA-177', env: 'prod' } });
  const opened = editor.open(session);
  await settle();
  reads.shift()!();
  await opened;
  await settle();
  // 1. An update removed env. A rename drops it, as the server does.
  name.value = 'Renamed';
  name.dispatchEvent(new window.Event('input'));
  await editor.flush();
  assert.deepEqual(prepared.at(-1)!.inputs, { issue: 'QA-177' });
  // 2. The plugin goes away. A rename sends the values that the server saved, so that the
  // server takes its path for an unchanged save.
  await refresh(defaultPlugins);
  await settle();
  assert.equal(nodes['launch-inputs'].hidden, true);
  name.value = 'Renamed again';
  name.dispatchEvent(new window.Event('input'));
  await editor.flush();
  assert.deepEqual(prepared.at(-1)!.inputs, { issue: 'QA-177' });
  // 3. The plugin comes back. The field shows the saved value.
  await refresh([...defaultPlugins, ticket]);
  await settle();
  assert.equal(nodes['launch-inputs'].querySelector('input')!.value, 'QA-177');
});

test('a draft shows its saved input values when it opens', async t => {
  const { editor, reads, hold, nodes } = fixture(t);
  hold.plugins = [...defaultPlugins, { permissions: [], id: 'acme/ticket', name: 'Ticket', origin: 'external', program: 'ticket', hasSession: true, inputs: [{ id: 'issue', label: 'Issue' }] }];
  hold.tools = [{ id: 'plugin-acme/ticket', name: 'Ticket', command: 'ticket', type: 'acme/ticket', origin: 'external', profiles: [], defaultProfile: '', enabled: true, path: '', firstMessage: 'manual' }];
  const session = draft('a', 'Fix');
  Object.assign(session.preparation, { toolId: 'plugin-acme/ticket', toolType: 'acme/ticket', toolName: 'Ticket', command: 'ticket', inputs: { issue: 'XYZABCD-7' } });
  const opened = editor.open(session);
  await settle();
  reads.shift()!();
  await opened;
  await settle();
  assert.equal(nodes['launch-inputs'].querySelector('input')!.value, 'XYZABCD-7');
  assert.equal(editor.canStart, true);
});

test('a draft keeps the Profile row of its tool after the tool turned off', async t => {
  const { editor, reads, hold, prepared, nodes } = fixture(t);
  const daily = { id: 'daily', name: 'Daily', model: 'opus', effort: 'high', permission: 'plan' };
  const quick = { id: 'quick', name: 'Quick fix', model: 'sonnet', effort: 'low', permission: '' };
  hold.tools = [{ id: 'builtin-claude', name: 'Claude Code', command: 'claude', type: 'claude', origin: 'builtin', profiles: [daily, quick], defaultProfile: 'daily', enabled: false, path: '', firstMessage: 'manual' }];
  const session = draft('a', 'First draft');
  Object.assign(session.preparation, { toolId: 'builtin-claude', toolType: 'claude', toolName: 'Claude Code', command: 'claude', model: 'opus', effort: 'high', permission: 'plan' });
  const opened = editor.open(session);
  await settle();
  reads.shift()!();
  await opened;
  assert.deepEqual(profileRow(nodes), ['*Daily', 'Quick fix', 'Manage…']);
  profileChips(nodes)[1]!.click();
  await editor.flush();
  assert.deepEqual([prepared.at(-1)!.toolId, prepared.at(-1)!.model, prepared.at(-1)!.effort, prepared.at(-1)!.permission], ['builtin-claude', 'sonnet', 'low', '']);
});

test('Claude Code chat can ask for approval', () => {
  for (const mode of ['', 'manual', 'accept-edits', 'auto', 'plan']) {
    assert.equal(permissionHelp('claude', mode, false), '');
    assert.equal(permissionHelp('claude', mode, true), '');
  }
});

test('Codex chat supports approvals and warns on resume with CLI default', () => {
  const tool = { ...defaultPlugins[0]!, permissions: [{ value: 'ask', label: 'Ask for approval' }] };
  assert.equal(permissionChoices(tool, 'ask')[1]?.label, 'Ask for approval');
  assert.equal(permissionHelp('codex', 'ask', false), '');
  assert.equal(permissionHelp('codex', 'read-only', false), '');
  assert.equal(permissionHelp('codex', '', false), '');
  assert.match(permissionHelp('codex', '', true), /Full Access/);
  assert.match(permissionHelp('pi', 'read-only', false), /MCP/);
});
