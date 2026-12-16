import { test, mock } from 'node:test';
import assert from 'node:assert/strict';
import { RowMenus } from './row-menu.js';

import { render as mount } from 'preact';
import { mountPage, node } from './test/page.js';

function setup() {
  mountPage();
  const status = node('row-menu-status');
  const menus = new RowMenus(() => {}, status);
  const look = { className: 'project-action', text: '⋯' };
  const actions = [
    { label: 'Edit', run() {} },
    { label: 'Copy folder path', run() {} },
    { label: 'Text search', divider: true, run() {} },
    { label: 'Smart search', run() {} },
    { label: 'Move up', divider: true, disabled: true, run() {} },
    { label: 'Move down', run() {} },
    { label: 'Remove project', danger: true, divider: true, run() {} },
  ];
  const render = () => {
    const root = node('sessions');
    mount(null, root);
    mount([menus.render('Orbit API', 'project-menu:p1', actions, look), menus.render('Tide Web', 'project-menu:p2', actions, look)], root);
    const row = (box: Element) => ({
      box, button: box.querySelector('button')!, items: [...box.querySelectorAll<HTMLButtonElement>('[role=menuitem]')],
    });
    return { menu: row(root.children[0]!), other: row(root.children[1]!) };
  };
  return { menus, status, render };
}

test('the project menu groups search actions, moves and removal', () => {
  const { render } = setup();
  const { menu } = render();
  assert.equal(menu.button.className, 'project-action');
  assert.equal(menu.button.textContent, '⋯');
  assert.equal(menu.button.title, 'Actions for Orbit API');
  const list = menu.box.children[1]!;
  assert.deepEqual([...list.children].map(child => child.getAttribute('role') === 'separator' ? '---' : child.textContent),
    ['Edit', 'Copy folder path', '---', 'Text search', 'Smart search', '---', 'Move up', 'Move down', '---', 'Remove project']);
  assert.deepEqual(menu.items.map(item => item.className), ['', '', '', '', '', '', 'danger']);
});

test('a confirmation shows on the button of its key and stays after a list refresh', () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    const { menus, status, render } = setup();
    render();
    menus.confirm('project-menu:p1', 'Folder path copied');
    // A refresh replaced the buttons before the copy ended. The new button shows it.
    const { menu, other } = render();
    assert.equal(menu.button.dataset.tip, 'Folder path copied');
    assert.equal(menu.button.classList.contains('tip-open'), true);
    assert.equal(other.button.dataset.tip, undefined);
    assert.equal(status.textContent, 'Folder path copied');
    mock.timers.tick(1800);
    assert.equal(menu.button.dataset.tip, undefined);
    assert.equal(menu.button.classList.contains('tip-open'), false);
    assert.equal(status.textContent, '');
    // After the confirmation ends, a refresh shows no tooltip.
    assert.equal(render().menu.button.dataset.tip, undefined);
  } finally { mock.timers.reset(); }
});

test('a confirmation marks the button that shows now', () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    const { menus, render } = setup();
    const { menu } = render();
    menus.confirm('project-menu:p1', 'Folder path copied');
    assert.equal(menu.button.dataset.tip, 'Folder path copied');
    // A second confirmation replaces the first one.
    menus.confirm('project-menu:p2', 'Folder path copied');
    assert.equal(menu.button.dataset.tip, undefined);
  } finally { mock.timers.reset(); }
});

test('a press on an item keeps the menu open when the focus moves to the sidebar', () => {
  const { menus, render } = setup();
  const { menu } = render();
  const sidebar = document.createElement('aside');
  document.body.append(sidebar);
  sidebar.append(menu.box);
  menu.button.click();
  assert.equal(menus.open, true);
  // WebKit does not focus a pressed button. The focus goes to the sidebar, which holds
  // the menu, and the click on the item follows.
  menu.box.dispatchEvent(new window.FocusEvent('focusout', { relatedTarget: sidebar, bubbles: true }));
  assert.equal(menus.open, true);
  // A move of the focus to a control outside the menu closes it.
  menu.box.dispatchEvent(new window.FocusEvent('focusout', { relatedTarget: document.createElement('button'), bubbles: true }));
  assert.equal(menus.open, false);
});

test('a confirmation near the bottom of the session list opens upward and clears when done', () => {
  mock.timers.enable({ apis: ['setTimeout'] });
  try {
    const { menus, render } = setup();
    node('sessions').getBoundingClientRect = () => new window.DOMRect(0, 0, 20, 200);
    const { menu } = render();
    menu.button.getBoundingClientRect = () => new window.DOMRect(0, 170, 20, 24);
    menus.confirm('project-menu:p1', 'Session ID copied');
    assert.equal(menu.button.dataset.tip, 'Session ID copied');
    assert.equal(menu.button.classList.contains('tip-open'), true);
    assert.equal(menu.button.classList.contains('tip-up'), true);
    // A list refresh keeps the upward confirmation on the new button.
    const refreshed = render().menu;
    assert.equal(refreshed.button.classList.contains('tip-open'), true);
    assert.equal(refreshed.button.classList.contains('tip-up'), true);
    mock.timers.tick(1800);
    assert.equal(refreshed.button.classList.contains('tip-open'), false);
    assert.equal(refreshed.button.classList.contains('tip-up'), false);
  } finally { mock.timers.reset(); }
});
