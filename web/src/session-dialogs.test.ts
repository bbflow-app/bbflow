import { test } from 'node:test';
import assert from 'node:assert/strict';
import { onBackdropClick } from './dom.js';
import { SessionDialogs } from './session-dialogs.js';
import { mountPage, node } from './test/page.js';

const project = { id: 'orbit', name: 'Orbit', workspace: '/fixture/orbit', created: '' };

test('native dialogs allow outside clicks unless closing can discard work', () => {
  mountPage();
  // Settings handles outside clicks itself. Its editors share the Settings window.
  const dialogs = document.querySelectorAll('dialog:not(#settings-view, .tool-editor-dialog)');
  const protectedDialogs = [...dialogs].filter(dialog => dialog.getAttribute('closedby') !== 'any');
  assert.deepEqual(protectedDialogs.map(dialog => dialog.id).sort(), [
    'project-dialog', 'rename-dialog', 'reorder-dialog', 'unsaved-message-dialog',
  ]);
});

test('the fallback ignores dialog padding and drags across the edge', () => {
  mountPage();
  const dialog = node<HTMLDialogElement>('usage-dialog');
  dialog.getBoundingClientRect = () => new window.DOMRect(20, 40, 300, 200);
  dialog.showModal();
  onBackdropClick([dialog], () => dialog.close());
  const click = (start: number, end: number) => {
    dialog.dispatchEvent(new window.PointerEvent('pointerdown', { clientX: start, clientY: 50 }));
    dialog.dispatchEvent(new window.MouseEvent('click', { clientX: end, clientY: 50 }));
  };
  click(22, 22);
  click(22, 10);
  click(10, 22);
  assert.ok(dialog.open);
  click(10, 10);
  assert.ok(!dialog.open);
});

test('a failed draft keeps the unsaved message in a dialog until dismissal', () => {
  mountPage();
  const dialogs = new SessionDialogs();
  dialogs.controls(true);
  dialogs.show({ kind: 'unsaved-message', project: 'Orbit', text: 'one\ntwo' }, 'Offline');
  dialogs.controls(false);
  assert.ok(dialogs.unsaved && dialogs.hasUnsavedMessage);
  assert.match(node('unsaved-message-title').textContent, /Orbit/);
  const message = node('unsaved-message-dialog').querySelector('textarea')!;
  assert.ok(message.readOnly);
  assert.equal(message.value, 'one\ntwo');
  assert.equal(node('unsaved-message-error').textContent, 'Offline');
  node('cancel-unsaved-message').click();
  assert.ok(!dialogs.unsaved && !dialogs.hasUnsavedMessage);
});

test('Add project and Edit project keep edits through errors and reset them on open', async () => {
  mountPage();
  const dialogs = new SessionDialogs();
  const saves: string[][] = [];
  const save = (name: string, workspace: string) => saves.push([name, workspace]);
  dialogs.show({ kind: 'project', project: null, save });
  const folder = node<HTMLInputElement>('project-workspace');
  const name = node<HTMLInputElement>('project-name');
  assert.ok(folder.required && !name.required);
  assert.ok(!dialogs.unsaved);
  folder.value = ' /fixture/new ';
  name.value = 'New';
  assert.ok(dialogs.unsaved);
  node('project-submit').click();
  assert.deepEqual(saves, [['New', '/fixture/new']]);
  dialogs.controls(true);
  assert.ok(folder.disabled && name.disabled);
  dialogs.error('Cannot save');
  dialogs.controls(false);
  assert.equal(node('project-error').textContent, 'Cannot save');
  assert.equal(folder.value, ' /fixture/new ');
  assert.ok(dialogs.unsaved);
  node('cancel-project').click();
  assert.ok(!dialogs.unsaved);

  dialogs.show({ kind: 'project', project, save });
  const edit = node<HTMLInputElement>('project-name');
  assert.equal(edit.value, project.name);
  assert.ok(edit.required && node('project-error').hidden);
  const path = node<HTMLInputElement>('project-workspace');
  assert.equal(path.value, project.workspace);
  assert.ok(path.required && !dialogs.unsaved);
  path.value = ' ~/moved ';
  path.dispatchEvent(new window.Event('input', { bubbles: true }));
  await Promise.resolve();
  assert.match(node('project-form').textContent, /does not move files/);
  assert.ok(dialogs.unsaved);
  edit.value = 'Renamed';
  node('project-submit').click();
  assert.deepEqual(saves.at(-1), ['Renamed', '~/moved']);
  dialogs.controls(true);
  assert.ok(path.disabled);
  dialogs.error('Folder already in use');
  dialogs.controls(false);
  assert.equal(path.value, ' ~/moved ');
  assert.equal(edit.value, 'Renamed');
  node('cancel-project').click();
  dialogs.show({ kind: 'project', project, save });
  assert.equal(node<HTMLInputElement>('project-workspace').value, project.workspace);
  assert.ok(!dialogs.unsaved);
  assert.doesNotMatch(node('project-form').textContent, /does not move files/);
  node('cancel-project').click();

  const spaced = { ...project, workspace: '/fixture/with space ' };
  dialogs.show({ kind: 'project', project: spaced, save });
  node<HTMLInputElement>('project-name').value = 'Name only';
  node('project-submit').click();
  assert.deepEqual(saves.at(-1), ['Name only', spaced.workspace]);
});

test('Rename session can clear a title and Remove project names the project', () => {
  mountPage();
  const dialogs = new SessionDialogs();
  const saved: string[] = [];
  dialogs.show({ kind: 'rename', name: 'Review', placeholder: 'Derived title', save: name => saved.push(name) });
  const name = node<HTMLInputElement>('rename-name');
  assert.equal(name.value, 'Review');
  assert.equal(name.placeholder, 'Derived title');
  name.value = '';
  assert.ok(dialogs.unsaved);
  node('rename-submit').click();
  assert.deepEqual(saved, ['']);
  node('cancel-rename').click();
  dialogs.show({ kind: 'remove-project', project, save: () => saved.push(project.id) });
  assert.match(node('remove-project-summary').textContent, /“Orbit”/);
  node('remove-project-submit').click();
  assert.deepEqual(saved, ['', 'orbit']);
});

test('Archive family submits only the sub-sessions of the list that the user saw', () => {
  mountPage();
  const dialogs = new SessionDialogs();
  const session = { id: 'a', title: 'Parent' };
  const saved: string[][] = [];
  const save = (ids: string[]) => saved.push(ids);
  dialogs.show({ kind: 'archive', session, members: [{ id: 'b', title: '', status: 'draft' }], save });
  assert.deepEqual([...node('archive-members').children].map(item => item.textContent), ['Parent', 'Untitled draft']);
  node('archive-submit').click();
  dialogs.controls(true);
  dialogs.show({ kind: 'archive', session, members: [], save }, 'Check the list again.');
  assert.ok(node<HTMLButtonElement>('archive-submit').disabled);
  dialogs.controls(false);
  assert.equal(node('archive-error').textContent, 'Check the list again.');
  assert.equal(node('archive-members').children.length, 1);
  node('archive-submit').click();
  assert.deepEqual(saved, [['b'], []]);
});

test('Stop opens with Close focusable and keeps the dialog open during a stop request', () => {
  mountPage();
  const dialogs = new SessionDialogs();
  const text = { title: 'Stop this family?', summary: 'Group', lines: ['One', 'Two'], note: 'Three stays.', submit: 'Stop family' };
  dialogs.controls(true);
  dialogs.show({ kind: 'stop', text, save: () => dialogs.controls(true) });
  const close = node<HTMLButtonElement>('cancel-stop');
  const submit = node<HTMLButtonElement>('stop-submit');
  // happy-dom skips the browser's focus step in showModal().
  assert.ok(!close.disabled && submit.disabled);
  close.focus();
  dialogs.controls(false);
  assert.ok(document.activeElement === close);
  assert.equal(node('stop-members').children.length, 2);
  assert.equal(node('stop-note').textContent, text.note);
  assert.match(node('stop-help').textContent!, /Commands in the Shell view keep running/);
  submit.click();
  assert.ok(close.disabled && submit.disabled);
  close.click();
  assert.ok(node<HTMLDialogElement>('stop-dialog').open);
  dialogs.error('Could not stop');
  dialogs.controls(false);
  assert.equal(node('stop-error').textContent, 'Could not stop');
  assert.ok(!close.disabled && !submit.disabled);
  close.click();
  assert.ok(!node<HTMLDialogElement>('stop-dialog').open);
});

test('reordering keeps edits local until Done and discards them on Cancel', async () => {
  mountPage();
  const dialogs = new SessionDialogs();
  const order = [project, { ...project, id: 'b', name: 'B' }, { ...project, id: 'c', name: 'C' }];
  const saves: string[][] = [];
  const open = () => dialogs.show({ kind: 'reorder', group: 'projects', order, save: ids => saves.push(ids) });
  const dialog = node<HTMLDialogElement>('reorder-dialog');
  const move = async () => {
    dialog.querySelector('li')!.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'End', bubbles: true }));
    await new Promise(resolve => setTimeout(resolve, 0));
  };
  open();
  assert.ok(!dialogs.unsaved);
  await move();
  assert.ok(dialogs.unsaved);
  assert.equal(dialog.querySelector('li')!.textContent, 'B');
  dialog.querySelector('button')!.click();
  assert.ok(!dialogs.unsaved);
  assert.equal(saves.length, 0);
  open();
  assert.equal(dialog.querySelector('li')!.textContent, 'Orbit');
  await move();
  dialog.querySelector<HTMLButtonElement>('.primary')!.click();
  assert.deepEqual(saves, [['b', 'c', 'orbit']]);
  assert.equal(order[0]!.id, 'orbit');
  dialog.close();
});

test('a click focuses the project for keyboard moves and restoring the order clears the edit', async () => {
  mountPage();
  const dialogs = new SessionDialogs();
  const order = [project, { ...project, id: 'b', name: 'B' }, { ...project, id: 'c', name: 'C' }];
  dialogs.show({ kind: 'reorder', group: 'projects', order, save() {} });
  const dialog = node<HTMLDialogElement>('reorder-dialog');
  const list = dialog.querySelector('ol')!;
  const row = list.querySelectorAll('li')[1]!;
  const pointer = { pointerId: 1, isPrimary: true, button: 0, bubbles: true };
  row.dispatchEvent(new window.PointerEvent('pointerdown', pointer));
  list.dispatchEvent(new window.PointerEvent('pointerup', pointer));
  assert.ok(document.activeElement === row);
  assert.ok(!dialogs.unsaved);
  const press = async (key: string) => {
    document.activeElement!.dispatchEvent(new window.KeyboardEvent('keydown', { key, bubbles: true }));
    await new Promise(resolve => setTimeout(resolve, 0));
  };
  await press('ArrowDown');
  assert.ok(list.lastElementChild === row);
  dialogs.controls(true);
  assert.ok(dialogs.unsaved);
  dialogs.controls(false);
  await press('ArrowUp');
  assert.ok(list.children[1] === row);
  assert.ok(!dialogs.unsaved);
  assert.ok(dialog.querySelector<HTMLButtonElement>('.primary')!.disabled);
  dialog.close();
});

test('horizontal pointer movement near the edge does not start a project drag', () => {
  mountPage();
  const dialogs = new SessionDialogs();
  const order = [project, { ...project, id: 'b', name: 'B' }];
  dialogs.show({ kind: 'reorder', group: 'projects', order, save() {} });
  const dialog = node<HTMLDialogElement>('reorder-dialog');
  const list = dialog.querySelector('ol')!;
  const row = list.querySelector('li')!;
  const pointer = { pointerId: 1, isPrimary: true, button: 0, bubbles: true, clientY: list.getBoundingClientRect().bottom - 5 };
  row.dispatchEvent(new window.PointerEvent('pointerdown', pointer));
  list.dispatchEvent(new window.PointerEvent('pointermove', { ...pointer, clientX: 1 }));
  assert.ok(!row.classList.contains('lifted'));
  assert.equal(list.scrollTop, 0);
  list.dispatchEvent(new window.PointerEvent('pointerup', pointer));
  assert.ok(!dialogs.unsaved);
  dialog.close();
});
