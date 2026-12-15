import { test } from 'node:test';
import assert from 'node:assert/strict';
import { showToolChoices } from './continue.js';
import { ModelPicker } from './model-choice.js';
import { setPlugins } from './plugins.js';
import { ToolCards, showToolBadge, toolDetail } from './tool-cards.js';
import { mountPage, node } from './test/page.js';
import type { Tool, Profile, PluginDescriptor } from './protocol.js';

const plugins: PluginDescriptor[] = [
  { inputs: [], id: 'claude', name: 'Claude Code', origin: 'builtin', program: 'claude', hasSession: true, models: { source: 'static', effort: { defaultChoices: [], style: 'separate' } }, permissions: [{ value: 'auto', label: 'Auto' }] },
  { inputs: [], permissions: [], id: 'demo/agent', name: 'Demo agent', origin: 'external', program: 'demo', hasSession: true },
];
const tool = (id: string, type: string, name: string, profiles: Profile[] = [], defaultProfile = ''): Tool => ({ id, type, name, command: type, origin: 'builtin', profiles, defaultProfile, enabled: true, path: '', firstMessage: 'argument' });
const claude = tool('builtin-claude', 'claude', 'Claude Code', [{ id: 'daily', name: 'Daily', model: 'opus', effort: 'high', permission: 'auto' }], 'daily');
const demo = tool('plugin-demo/agent', 'demo/agent', 'Demo agent');
const none = { model: '', effort: '', permission: '' };

test('built-in badges use decorative icons and external badges keep their initial and color', () => {
  mountPage();
  const root = node('continue-badge');
  for (const type of ['', 'codex', 'claude', 'agy', 'pi']) {
    showToolBadge(root, type, type);
    const icon = root.querySelector('img.tool-badge');
    assert.equal(icon?.getAttribute('src'), `/assets/tool-icons/${type || 'shell'}.svg`);
    assert.equal(icon?.getAttribute('alt'), '');
  }
  showToolBadge(root, 'Codex', 'demo/codex');
  const initial = root.querySelector<HTMLElement>('span.tool-badge');
  assert.equal(initial?.textContent, 'C');
  assert.ok(initial.style.backgroundColor);
  const chat = node('chat-badge');
  showToolBadge(chat, 'Example', 'demo/codex');
  assert.equal(chat.textContent, 'E');
  assert.equal(chat.querySelector<HTMLElement>('.tool-badge')?.style.backgroundColor, initial.style.backgroundColor);
});

test('a plugin badge uses its embedded icon', () => {
  mountPage();
  const icon = 'data:image/png;base64,iVBORw0KGgo=';
  const agent = plugins.find(plugin => plugin.id === 'demo/agent');
  assert.ok(agent);
  setPlugins([{ ...agent, icon }], 1);
  const root = node('continue-badge');
  showToolBadge(root, 'Agent', 'demo/agent');
  assert.equal(root.querySelector('img.tool-badge')?.getAttribute('src'), icon);
  setPlugins(plugins, 2);
});

test('the editor locks the running terminal tool and offers Shell for a new terminal', () => {
  mountPage();
  const button = node<HTMLButtonElement>('chat-choices');
  const codex = tool('builtin-codex', 'codex', 'Codex');
  setPlugins([{ id: 'codex', name: 'Codex', origin: 'builtin', program: 'codex', hasSession: true,
    inputs: [], permissions: [{ value: 'ask', label: 'Ask' }] }]);
  const run = { run: 'run-1', tool: 'Codex', choices: { ...none, permission: 'ask' } };
  showToolChoices(button, codex, {}, run, false);
  assert.equal(button.hidden, false);
  assert.equal(button.disabled, true);
  assert.equal(node('chat-tool').textContent, 'Codex');
  assert.equal(node('chat-profile').textContent, 'Ask');
  assert.equal(node('chat-permission').textContent, 'Ask');
  showToolChoices(button, undefined, {}, none, false);
  assert.equal(button.disabled, false);
  assert.equal(node('chat-tool').textContent, 'Shell');
  assert.equal(node('chat-profile').textContent, '');
  assert.equal(node('chat-permission').textContent, '');
  assert.equal(node('chat-badge').querySelector('img')?.getAttribute('src'), '/assets/tool-icons/shell.svg');
  setPlugins(plugins);
});

test('a card shows the choices of the selected tool and the default profile of another', () => {
  setPlugins(plugins, 1);
  assert.equal(toolDetail(claude, true, { model: 'sonnet', effort: '', permission: 'auto' }), 'sonnet · Auto');
  assert.equal(toolDetail(claude, false, none), 'Daily');
  assert.equal(toolDetail({ ...claude, defaultProfile: '' }, false, none), 'CLI default');
  assert.equal(toolDetail(demo, true, none), '');
  assert.equal(toolDetail(undefined, true, none), '');
});

test('a live model labels only its selected card and stays out of launch choices', () => {
  mountPage();
  setPlugins(plugins);
  const picker = new ModelPicker('continue', { server: () => null, changed() {} });
  picker.set(demo.type, '', '');
  const cards = new ToolCards(node('continue-tool-cards'), () => {});
  const show = (id: string) => {
    cards.show([{ id: demo.id, type: demo.type, name: demo.name, tool: demo }], id, picker.cardChoices);
    return node('continue-tool-cards').querySelector('small')?.textContent;
  };
  assert.equal(show(demo.id), undefined);
  picker.setAgent({ tool: demo.id, run: '1', requests: [], commands: [], options: [
    { id: 'id', name: 'Current model', category: 'model', current: 'm1',
      values: [{ value: 'm1', name: 'First' }, { value: 'm2', name: 'Second' }] },
  ] });
  assert.equal(show(demo.id), 'First');
  const select = node<HTMLSelectElement>('continue-option-0');
  assert.equal(select.labels?.[0]?.textContent, 'Current model');
  select.value = 'm2';
  select.dispatchEvent(new window.Event('change'));
  assert.equal(show(demo.id), 'Second');
  assert.deepEqual(picker.options, none);
  assert.equal(show(claude.id), undefined);
  picker.setAgent(undefined);
  assert.equal(show(demo.id), undefined);
  assert.deepEqual(picker.config, {});
  assert.equal(document.getElementById('continue-option-0'), null);
});

test('cancel restores launch choices and applies live changes only to the same ACP run', () => {
  mountPage();
  setPlugins(plugins);
  const picker = new ModelPicker('continue', { server: () => null, changed() {} });
  picker.set(demo.type, '', '', '');
  const agent = { tool: demo.id, run: '1', requests: [], commands: [], options: [
    { id: 'tone', name: 'Tone', category: '', current: 'a', values: [{ value: 'a', name: 'A' }, { value: 'b', name: 'B' }] },
  ] };
  picker.setAgent(agent);
  const option = node<HTMLSelectElement>('continue-option-0');
  option.value = 'b';
  option.dispatchEvent(new window.Event('change'));
  const restore = picker.restorePoint();
  picker.setAgent(undefined);
  picker.set('claude', 'opus', 'high', 'auto');
  picker.setAgent(agent);
  restore();
  assert.deepEqual(picker.options, none);
  assert.deepEqual(picker.config, { tone: 'b' });
  assert.equal(node<HTMLSelectElement>('continue-option-0').value, 'b');
  const old = picker.restorePoint();
  picker.setAgent({ ...agent, run: '2' });
  old();
  assert.deepEqual(picker.config, {});
});

test('one click on a card picks its tool, and a refresh with the same content keeps the cards', () => {
  setPlugins(plugins, 2);
  mountPage();
  const root = node('launch-tool-cards'), picked: string[] = [];
  const cards = new ToolCards(root, id => picked.push(id));
  const choices = [{ id: 'builtin-claude', name: 'Claude Code', type: 'claude', tool: claude }, { id: '', name: 'Shell', type: '' }, { id: 'gone', name: 'Old (saved command)', type: 'old', disabled: true }];
  cards.show(choices, 'builtin-claude', { model: 'opus', effort: 'high', permission: 'auto' });
  const [first, shell, gone] = root.querySelectorAll('button');
  assert.ok(first && shell && gone);
  assert.deepEqual([...root.children].map(card => card.getAttribute('aria-pressed')), ['true', 'false', 'false']);
  assert.equal(shell.querySelector('img')?.getAttribute('src'), '/assets/tool-icons/shell.svg');
  assert.equal(gone.querySelector('.tool-badge')?.textContent, 'O');
  assert.equal(gone.disabled, true);
  // The selected card stays selected. Another card selects its tool.
  first.click();
  shell.click();
  assert.deepEqual(picked, ['']);
  cards.show(choices, 'builtin-claude', { model: 'opus', effort: 'high', permission: 'auto' });
  assert.ok(root.children[0] === first);
  // A blocked view turns each card off.
  cards.show(choices, 'builtin-claude', { model: 'opus', effort: 'high', permission: 'auto' }, true);
  assert.ok([...root.querySelectorAll('button')].every(card => card.disabled));
});
