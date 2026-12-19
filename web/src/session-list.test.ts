import { test } from 'node:test';
import assert from 'node:assert/strict';
import { create } from '@bufbuild/protobuf';
import { PreparationSchema } from './gen/bbflow/v1/model_pb.js';
import { readPreparation } from './gen/api.js';
import { mountPage, node } from './test/page.js';
import { RowMenus } from './row-menu.js';
import { mergeSessions } from './projects.js';
import { SessionList } from './session-list.js';
import type { SessionInfo } from './protocol.js';

function fixture() {
  mountPage();
  const root = node('sessions');
  const project = { id: 'p', name: 'Example', workspace: '/project', created: '' };
  const parent: SessionInfo = { id: 'a', projectId: 'p', parentId: '', title: 'Parent', autoTitle: '', workspace: '/project',
    archived: false, pinned: true, viewers: 0, updated: '', status: 'ended' };
  const child = { ...parent, id: 'b', parentId: 'a', title: 'Child', pinned: false };
  const state = { projects: [project], sessions: [parent, child], archived: false, query: '', selected: 'b', selectedProject: 'p',
    collapsed: new Set<string>(), expanded: new Set<string>(), more: new Set<string>(), totals: { p: 125 } };
  const statuses = new Map<string, string>();
  const menus = new RowMenus(() => list.update(state), node('row-menu-status'));
  const actions: string[] = [];
  const list = new SessionList(root, {
    otherList: () => actions.push('switch'),
    menus, step: 5, status: session => statuses.get(session.id) ?? session.status,
    open: session => actions.push(session.id), pin: (_, keyboard) => actions.push(keyboard ? 'key' : 'pointer'),
    copyID() {}, copyPath() {}, addChild() {}, fork() {}, archive() {}, stop() {}, toggle(id) { actions.push(id); },
    expand() {}, loadMore(id) { actions.push(id); },
    add: project => actions.push(project.id), editProject() {}, copyFolder() {}, removeProject() {},
    searchProject: project => actions.push('text:' + project.id),
    smartSearch: project => actions.push('smart:' + project.id),
    newProject: () => actions.push('new'), reorderProjects: () => actions.push('reorder'),
    collapseAll: ids => { state.collapsed = new Set(ids); },
  });
  const render = () => list.update(state);
  render();
  const button = (key: string) => root.querySelector<HTMLButtonElement>(`[data-focus="${key}"]`)!;
  return { root, button, render, statuses, state, actions };
}

test('project headings, pinned sessions and sub-sessions use the same three-dot button', () => {
  const { button } = fixture();
  for (const key of ['projects-menu', 'project-menu:p', 'menu:a', 'menu:b']) {
    const trigger = button(key);
    assert.ok(trigger.classList.contains('row-menu-button'));
    assert.equal(trigger.querySelectorAll('svg[aria-hidden="true"] circle').length, 3);
  }
});

test('the sidebar keeps the open menu and updates stop actions until the menu closes', () => {
  const { root, button, render, statuses, state, actions } = fixture();
  const trigger = button('menu:a');
  trigger.click();
  const menu = root.querySelector<HTMLElement>('.open .row-menu')!;
  const items = () => [...menu.querySelectorAll('button:not([hidden])')].map(button => button.textContent);
  assert.ok(!items().includes('Stop family'));
  statuses.set('b', 'running');
  state.query = 'no matches';
  render();
  assert.ok(button('menu:a') === trigger);
  assert.equal(menu.hidden, false);
  assert.equal(trigger.getAttribute('aria-expanded'), 'true');
  assert.ok(items().includes('Stop family'));
  assert.equal(document.activeElement?.textContent, 'Unpin');
  menu.querySelector('button')!.click();
  assert.deepEqual(actions, ['key']);
  assert.equal(root.querySelector('p')?.textContent, 'No matching projects or sessions.');
});

test('an empty filter result offers the other list with the same query', () => {
  const { root, state, render, actions } = fixture();
  const other = () => root.querySelector<HTMLButtonElement>('.other-list');
  state.query = 'child';
  render();
  assert.equal(other(), null);
  state.query = 'missing';
  render();
  assert.equal(other()?.textContent, 'Filter archived sessions');
  other()!.click();
  assert.deepEqual(actions, ['switch']);
  state.archived = true;
  render();
  assert.equal(state.query, 'missing');
  assert.equal(other()?.textContent, 'Filter unarchived sessions');
  state.sessions = [];
  state.query = ' ';
  render();
  assert.equal(other(), null);
});

test('a child match keeps the parent as context and opens the selected child', () => {
  const { root, button, render, state, actions } = fixture();
  state.query = 'child';
  render();
  assert.equal(root.querySelector('.context-tag')?.textContent, 'Parent of a match');
  assert.ok(!button('menu:a'));
  assert.equal(button('session:b').getAttribute('aria-current'), 'true');
  button('session:b').click();
  assert.deepEqual(actions, ['b']);
});

test('drafts stay with their projects before and after launch and leave pinned families intact', () => {
  const { state, render, button, root } = fixture();
  const draft = { ...state.sessions[0]!, id: 'd', status: 'draft', pinned: false,
    preparation: readPreparation(create(PreparationSchema, { toolName: 'Desk Agent' })) };
  state.sessions.push(draft);
  state.collapsed.add('p');
  render();
  assert.deepEqual([...root.querySelectorAll('section > h2')].map(h => h.textContent), ['Pinned 1']);
  assert.equal(button('session:a').closest('.project-group'), null);
  assert.equal(button('session:a').querySelector('small')?.textContent, 'Example');
  assert.ok(button('session:d').closest('#project-sessions-p'));
  assert.equal(button('add:p').getAttribute('aria-label'), 'New draft in Example');
  assert.ok(button('session:b').closest('section[aria-label="Pinned"]'));
  assert.equal(root.querySelectorAll('[data-focus="session:d"]').length, 1);
  for (const chat of [false, true]) {
    draft.preparation.chat = chat;
    render();
    const row = button('session:d');
    assert.ok(row.querySelector('.status-icon.draft'));
    assert.ok(row.querySelector('.status-icon.draft svg'));
    assert.equal(row.querySelector('small'), null);
  }
  draft.status = 'running';
  render();
  assert.ok(button('session:d').querySelector('.status-icon.running'));
  assert.ok(button('session:d').closest('#project-sessions-p'));
  assert.equal(root.querySelector('section[aria-label="Drafts"]'), null);
});

test('a top-level draft has Pin or Unpin and its children follow it', () => {
  const { state, render, button, root } = fixture();
  const parent = state.sessions[0]!;
  parent.status = state.sessions[1]!.status = 'draft';
  for (const pinned of [false, true]) {
    parent.pinned = pinned;
    render();
    const group = pinned ? 'section[aria-label="Pinned"]' : '#project-sessions-p';
    for (const id of ['a', 'b']) {
      assert.ok(button('session:' + id).closest(group));
      assert.ok(button('session:' + id).querySelector('.status-icon.draft'));
      button('menu:' + id).click();
      const items = [...root.querySelectorAll('.open .row-menu button:not([hidden])')].map(b => b.textContent);
      assert.equal(items.includes('Pin'), id === 'a' && !pinned);
      assert.equal(items.includes('Unpin'), id === 'a' && pinned);
      button('menu:' + id).click();
    }
  }
  parent.status = 'running';
  render();
  assert.ok(button('session:a').closest('section[aria-label="Pinned"]'));
});

test('each project creates drafts from its own heading, even when empty or collapsed', () => {
  const { state, root, render, button, actions } = fixture();
  state.projects.push({ id: 'q', name: 'Second', workspace: '/other', created: '' });
  state.sessions.push({ ...state.sessions[0]!, id: 'solo', pinned: false, projectId: '' });
  state.collapsed.add('q');
  render();
  assert.equal(root.querySelectorAll('.project-add').length, 2);
  button('add:q').click();
  button('add:p').click();
  assert.deepEqual(actions, ['q', 'p']);
  state.archived = true;
  render();
  assert.equal(root.querySelector('.project-add'), null);
});

test('both search actions use the project of the open menu', () => {
  const { root, button, actions } = fixture();
  for (const label of ['Text search', 'Smart search']) {
    button('project-menu:p').click();
    const items = root.querySelectorAll<HTMLButtonElement>('.open .row-menu button');
    [...items].find(item => item.textContent === label)!.click();
  }
  assert.deepEqual(actions, ['text:p', 'smart:p']);
});

test('Projects keeps the selected folder visible when collapsed and leaves pins alone', () => {
  const { state, root, render, button, actions } = fixture();
  const items = () => {
    button('projects-menu').click();
    return [...root.querySelectorAll<HTMLButtonElement>('.projects-bar .row-menu button')];
  };
  const start = items();
  assert.ok(start[2]!.disabled);
  start[0]!.click();
  state.projects.push({ id: 'q', name: 'Another', workspace: '/other', created: '' });
  render();
  assert.ok(button('toggle:p').closest('.current-project'));
  items()[1]!.click();
  render();
  assert.equal(button('toggle:p').getAttribute('aria-expanded'), 'false');
  assert.equal(button('toggle:p').textContent, 'Example');
  assert.ok(button('toggle:p').querySelector('svg'));
  assert.ok(button('toggle:p').closest('.current-project'));
  assert.equal(button('toggle:q').closest('.current-project'), null);
  assert.equal(button('toggle:q').getAttribute('aria-expanded'), 'false');
  assert.equal(button('session:b').closest('[hidden]'), null);
  const closed = items();
  assert.equal(closed[1]!.textContent, 'Expand all');
  closed[1]!.click();
  render();
  assert.equal(button('toggle:q').getAttribute('aria-expanded'), 'true');
  state.query = 'Example';
  render();
  const filtered = items();
  assert.ok(filtered[1]!.disabled);
  filtered[2]!.click();
  assert.deepEqual(actions, ['new', 'reorder']);
});

test('Show more counts families and a collapsed folder hides its selected child', () => {
  const { state, render, button } = fixture();
  state.sessions[0]!.pinned = false;
  state.more.add('p');
  render();
  assert.equal(button('more:p').querySelector('span')?.textContent, '1 of 125');
  state.collapsed.add('p');
  render();
  assert.ok(button('session:b').closest('[hidden]'));
  assert.ok(button('toggle:p').closest('.current-project'));
  assert.equal(button('toggle:p').textContent, 'Example');
  assert.equal(button('toggle:p').title, '/project');
});

test('Show more hides when the selected family completes the first or next page', () => {
  const { state, render, button } = fixture();
  const rows = Array.from({ length: 11 }, (_, i) => ({ ...state.sessions[0]!, id: String(i), pinned: false }));
  state.selected = '10';
  const sessions = [...rows.slice(0, 5), rows[10]!];
  const recent = { sessions, more: ['p'], totals: { p: 6 } };
  const show = (next: boolean) => {
    const page = { ...recent, sessions: rows.slice(5, 10) };
    const merged = mergeSessions(state.projects, recent, next ? [{ group: 'p', offset: 5, page }] : [], 5);
    state.sessions = merged.sessions;
    state.more = new Set(merged.more);
    state.totals.p = recent.totals.p;
    render();
  };
  show(false);
  assert.ok(!button('more:p'));
  recent.totals.p = 11;
  show(false);
  assert.equal(button('more:p').querySelector('span')?.textContent, '6 of 11');
  show(true);
  assert.ok(!button('more:p'));
  assert.ok(button('session:10'));
});

test('filtering keeps the active project and preserves open and closed folders', () => {
  const { state, render, button, actions } = fixture();
  state.sessions = [{ ...state.sessions[0]!, pinned: false, title: 'Another session' }];
  for (const closed of [false, true]) {
    if (closed) state.collapsed.add('p');
    state.query = 'Another';
    render();
    const toggle = button('toggle:p');
    assert.ok(!button('session:b') && button('session:a'));
    assert.ok(toggle.closest('.current-project'));
    assert.equal(toggle.getAttribute('aria-expanded'), 'true');
    assert.ok(toggle.disabled && toggle.hasAttribute('data-disabled'));
    toggle.click();
    assert.deepEqual(actions, []);
    state.query = '';
    render();
    assert.ok(!toggle.disabled && !toggle.hasAttribute('data-disabled'));
    assert.equal(toggle.getAttribute('aria-expanded'), String(!closed));
  }
});
