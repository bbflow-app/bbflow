import { mountPage, node } from './dist/test/page.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { effortChoices, fitEffort, forgetModelLists, modelChoices, ModelPicker, otherModel, permissionChoices, profileSummary } from './dist/model-choice.js';
import { applyPluginsRevision, setPlugins } from './dist/plugins.js';

const codexPlugin = {
  id: 'codex', name: 'Codex', origin: 'builtin', program: 'codex', hasSession: true,
  models: { source: 'command', effort: { style: 'separate', defaultChoices: ['low', 'medium', 'high', 'xhigh', 'max'] } },
  permissions: [
    { value: 'ask', label: 'Ask for approval' },
    { value: 'approve-for-me', label: 'Approve for me' },
    { value: 'read-only', label: 'Read Only' },
    { value: 'full-access', label: 'Full Access' },
  ],
  firstMessage: true, hasUsage: true, hasTitle: true, titleUsesPath: true,
};
const claudePlugin = {
  id: 'claude', name: 'Claude Code', origin: 'builtin', program: 'claude', hasSession: true,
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
};
const agyPlugin = {
  id: 'agy', name: 'Antigravity', origin: 'builtin', program: 'agy', hasSession: true,
  models: { source: 'command', effort: { style: 'model-suffix' } },
  permissions: [
    { value: 'accept-edits', label: 'Accept edits' },
    { value: 'auto', label: 'Auto' },
    { value: 'plan', label: 'Plan' },
    { value: 'skip-permissions', label: 'Skip permissions' },
  ],
  firstMessage: true, hasUsage: true,
};
const applePlugin = {
  id: 'apple', name: 'Apple Foundation Models', origin: 'builtin', program: '/usr/bin/fm',
  hasSession: false, hasTitle: true, titleUsesPath: false,
};
const minimalExternal = {
  id: 'acme/minimal', name: 'Acme Minimal', origin: 'external', program: 'acme-min', hasSession: true,
};
const permsOnlyExternal = {
  id: 'acme/perms', name: 'Acme Perms', origin: 'external', program: 'acme-perms', hasSession: true,
  permissions: [{ value: 'safe', label: 'Safe' }],
};
const dynamicExternal = {
  id: 'acme/dyn', name: 'Acme Dyn', origin: 'external', program: 'acme-dyn', hasSession: true,
  models: { source: 'command' },
};

const codex = { type: 'codex', source: 'codex debug models', loaded: 'now', efforts: ['low', 'medium', 'high', 'xhigh', 'max'], models: [
  { id: 'gpt-6-luna', name: 'gpt-6-luna', efforts: ['low', 'medium', 'high'], default: 'medium' },
  { id: 'gpt-6-sol', name: 'gpt-6-sol', efforts: ['low', 'ultra'] },
] };
const agy = { type: 'agy', source: 'agy models', loaded: 'now', efforts: [], models: [
  { id: 'gemini-4-neon', name: 'Gemini 4 Neon', efforts: ['low', 'high'] },
  { id: 'gemini-pro-orchestrator-neon', name: 'Orchestrator (Neon)', efforts: [] },
] };

test('the Permissions menu lists the modes of a plugin after the CLI default', () => {
  assert.deepEqual(permissionChoices(codexPlugin).map(choice => choice.label), ['CLI default', 'Ask for approval', 'Approve for me', 'Read Only', 'Full Access']);
  assert.deepEqual(permissionChoices(claudePlugin).map(choice => choice.value), ['', 'manual', 'accept-edits', 'plan', 'auto', 'dont-ask', 'bypass-permissions']);
  assert.deepEqual(permissionChoices(agyPlugin).map(choice => choice.value), ['', 'accept-edits', 'auto', 'plan', 'skip-permissions']);
  assert.deepEqual(permissionChoices(undefined).map(choice => choice.value), ['']);
  // A saved mode that the list does not have stays a choice.
  assert.deepEqual(permissionChoices(codexPlugin, 'later-mode').map(choice => choice.value), ['', 'ask', 'approve-for-me', 'read-only', 'full-access', 'later-mode']);
});

test('the model menu keeps a saved model that the list does not have', () => {
  assert.deepEqual(modelChoices(codex, 'gpt-7').map(choice => choice.value), ['', 'gpt-6-luna', 'gpt-6-sol', 'gpt-7', otherModel]);
  assert.deepEqual(modelChoices(null, '').map(choice => choice.value), ['', otherModel]);
});

test('Codex lists the efforts of the chosen model, with its default', () => {
  const luna = effortChoices(codexPlugin, codex, 'gpt-6-luna', '', false);
  assert.deepEqual(luna.choices.map(choice => choice.label), ['Model default (Medium)', 'Low', 'Medium', 'High']);
  const any = effortChoices(codexPlugin, codex, '', '', false);
  assert.deepEqual(any.choices.map(choice => choice.value), ['', 'low', 'medium', 'high', 'xhigh', 'max']);
  assert.equal(fitEffort(codexPlugin, codex, 'gpt-6-luna', 'ultra'), '');
  assert.equal(fitEffort(codexPlugin, codex, 'gpt-6-sol', 'ultra'), 'ultra');
});

test('Antigravity needs an effort for a model with efforts, and no effort for others', () => {
  assert.equal(fitEffort(agyPlugin, agy, 'gemini-4-neon', ''), 'low');
  assert.equal(fitEffort(agyPlugin, agy, 'gemini-4-neon', 'high'), 'high');
  assert.equal(fitEffort(agyPlugin, agy, 'gemini-pro-orchestrator-neon', 'high'), '');
  assert.deepEqual(effortChoices(agyPlugin, agy, 'gemini-4-neon', 'low', false).choices.map(choice => choice.value), ['low', 'high']);
  assert.equal(effortChoices(agyPlugin, agy, 'gemini-pro-orchestrator-neon', '', false).show, false);
  assert.equal(effortChoices(agyPlugin, agy, '', '', false).show, false);
  assert.equal(effortChoices(agyPlugin, agy, 'typed-model-high', '', true).show, false);
  // A saved effort without a model, or for a model without efforts, stays a choice after
  // the CLI default, so that the user can clear it.
  for (const model of ['', 'gemini-pro-orchestrator-neon']) {
    const saved = effortChoices(agyPlugin, agy, model, 'high', false);
    assert.ok(saved.show);
    assert.deepEqual(saved.choices.map(choice => choice.value), ['', 'high']);
  }
});

test('Claude Code has the CLI default first, and plugins without efforts show only a saved effort', () => {
  assert.deepEqual(effortChoices(claudePlugin, null, 'opus', 'high', false).choices.map(choice => choice.value), ['', 'low', 'medium', 'high', 'xhigh', 'max']);
  assert.equal(effortChoices(dynamicExternal, null, 'm1', '', false).show, false);
  assert.equal(effortChoices(applePlugin, null, '', '', false).show, false);
  // A saved effort that the plugin no longer has stays a choice after the CLI default.
  const saved = effortChoices(dynamicExternal, null, 'm1', 'high', false);
  assert.ok(saved.show);
  assert.deepEqual(saved.choices.map(choice => choice.value), ['', 'high']);
});

test('a model without the efforts key has no efforts, for both effort styles', () => {
  const noKey = (type, effort) => ({ type, source: 'list', models: [{ id: 'm1', name: 'M1' }], efforts: effort ? ['low', 'high'] : [], loaded: '' });
  // A model-suffix plugin offers no effort for the model, and a model change drops the
  // effort. A saved effort stays a choice after the CLI default, so the user can clear it.
  assert.deepEqual(effortChoices(agyPlugin, noKey('agy'), 'm1', '', false), { show: false, choices: [], note: 'This model has no effort levels.' });
  assert.deepEqual(effortChoices(agyPlugin, noKey('agy'), 'm1', 'high', false).choices.map(choice => choice.value), ['', 'high']);
  assert.equal(fitEffort(agyPlugin, noKey('agy'), 'm1', 'high'), '');
  // A separate plugin offers the model default and keeps a chosen effort.
  assert.deepEqual(effortChoices(codexPlugin, noKey('codex', true), 'm1', '', false).choices.map(choice => choice.value), ['']);
  assert.equal(fitEffort(codexPlugin, noKey('codex', true), 'm1', 'high'), 'high');
});

test('a static list offers the efforts of the chosen model when it has them', () => {
  const plugin = { id: 'acme/static', name: 'Acme Static', origin: 'external', program: 'acme', hasSession: true,
    models: { source: 'static', effort: { style: 'separate', defaultChoices: ['low', 'medium', 'high'] } } };
  const list = { type: 'acme/static', source: '', loaded: '', efforts: ['low', 'medium', 'high'],
    models: [{ id: 'small', name: 'Small', efforts: ['low'] }, { id: 'any', name: 'Any', efforts: [] }] };
  assert.deepEqual(effortChoices(plugin, list, 'small', '', false).choices.map(choice => choice.value), ['', 'low']);
  // The effort menu and fitEffort agree: an effort that the model does not have goes.
  assert.equal(fitEffort(plugin, list, 'small', 'high'), '');
  assert.deepEqual(effortChoices(plugin, list, 'any', '', false).choices.map(choice => choice.value), ['', 'low', 'medium', 'high']);
});

test('a profile summary names the model, the effort, and the permission mode', () => {
  assert.equal(profileSummary(codexPlugin, { model: 'gpt-6-luna', effort: 'xhigh', permission: codexPlugin.permissions[0].value }), `gpt-6-luna · XHigh · ${codexPlugin.permissions[0].label}`);
  assert.equal(profileSummary(codexPlugin, { model: '', effort: '', permission: '' }), 'CLI defaults');
});

test('ModelPicker hides controls per capability and refreshes open pickers on pluginsRevision update', async t => {
  mountPage();
  forgetModelLists();
  const server = { protocol: 'test', instance: 'inst-1', dataDir: '/d', port: 1 };
  setPlugins([applePlugin, minimalExternal, permsOnlyExternal, dynamicExternal], 1);

  const calls = [];
  let resolveSlowV1;
  let latest = 'fresh-v2';
  const send = (_srv, req) => {
    calls.push(req);
    if (req.operation === 'tool-models' && calls.filter(c => c.operation === 'tool-models').length === 1) {
      return new Promise(r => { resolveSlowV1 = r; });
    }
    if (req.operation === 'tool-models') {
      return Promise.resolve({ type: 'acme/dyn', source: 'v2', loaded: 'now', efforts: [], models: [{ id: latest, name: latest, efforts: [] }] });
    }
    if (req.operation === 'plugin-list') {
      return Promise.resolve({ revision: 2, plugins: [applePlugin, minimalExternal, permsOnlyExternal, dynamicExternal] });
    }
    return Promise.resolve({});
  };

  const picker = new ModelPicker('launch', { server: () => server, changed() {}, send });
  const fields = node('launch-models');
  const model = node('launch-model'), effort = node('launch-effort'), permission = node('launch-permission');
  const modelField = model.parentElement, effortField = effort.parentElement, permField = permission.parentElement;

  // Minimal plugin (and Apple): hides all fields and never calls tool-models.
  picker.set('acme/minimal', '', '', '');
  assert.equal(fields.hidden, true);
  picker.set('apple', '', '', '');
  assert.equal(fields.hidden, true);
  assert.equal(calls.length, 0);

  // Permissions-only external plugin: shows only Permissions, hides Model and Effort, never calls tool-models.
  picker.set('acme/perms', '', '', '');
  assert.equal(fields.hidden, false);
  assert.equal(modelField.hidden, true);
  assert.equal(effortField.hidden, true);
  assert.equal(permField.hidden, false);
  assert.equal(calls.length, 0);

  // Saved choices that the plugin no longer has stay in the options, and their controls
  // show, so that the user can see them and choose CLI default.
  picker.set('acme/minimal', 'm1', 'high', 'read-only');
  assert.deepEqual(picker.options, { model: 'm1', effort: 'high', permission: 'read-only' });
  assert.equal(fields.hidden, false);
  assert.equal(modelField.hidden, false);
  assert.equal(effortField.hidden, false);
  assert.equal(permField.hidden, false);
  assert.deepEqual([...effort.children].map(choice => choice.value), ['', 'high']);
  assert.equal(calls.length, 0);
  permission.value = '';
  permission.dispatchEvent(new window.Event('change'));
  assert.equal(permField.hidden, true);

  // Dynamic external plugin with an in-flight tool-models request when pluginsRevision advances:
  picker.set('acme/dyn', '', '', '');
  assert.equal(fields.hidden, false);
  assert.equal(modelField.hidden, false);
  assert.equal(effortField.hidden, true);
  assert.equal(permField.hidden, true);
  assert.equal(calls.filter(c => c.operation === 'tool-models').length, 1);

  // Plugin catalog updates while v1 is still in flight.
  await applyPluginsRevision(server, 2, send);
  // Stale v1 resolves AFTER the revision bump — must be ignored!
  resolveSlowV1({ type: 'acme/dyn', source: 'v1', loaded: 'old', efforts: [], models: [{ id: 'stale-v1', name: 'Stale V1', efforts: [] }] });
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  const values = [...model.children].map(o => o.value);
  assert.ok(values.includes('fresh-v2'), `expected fresh-v2 in ${JSON.stringify(values)}`);
  assert.ok(!values.includes('stale-v1'), `stale-v1 leaked into picker: ${JSON.stringify(values)}`);

  // A show of the type reuses the list of the page for 1 minute. After that it asks the
  // server again. The menu keeps its list, with no loading state, until the reply.
  latest = 'newer-v3';
  const asked = calls.filter(c => c.operation === 'tool-models').length;
  picker.set('acme/dyn', '', '', '');
  assert.equal(calls.filter(c => c.operation === 'tool-models').length, asked);
  const now = Date.now();
  t.mock.method(Date, 'now', () => now + 60_000);
  picker.set('acme/dyn', '', '', '');
  assert.equal(calls.filter(c => c.operation === 'tool-models').length, asked + 1);
  assert.ok([...model.children].some(o => o.value === 'fresh-v2'));
  assert.equal(node('launch-model-help').textContent, '');
  await new Promise(r => setImmediate(r));
  const newer = [...model.children].map(o => o.value);
  assert.ok(newer.includes('newer-v3') && !newer.includes('fresh-v2'), JSON.stringify(newer));

  // A render with the same choices keeps the options, so that an open menu stays where
  // the user scrolled it. A model that leaves the list loses its option.
  const shown = model.children[1];
  picker.disabled = false;
  assert.equal(model.children[1], shown);
  picker.set('acme/minimal', 'm1', '', '');
  assert.notEqual(model.children[1], shown);
});
