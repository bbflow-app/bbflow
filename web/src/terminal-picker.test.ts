import { test } from 'node:test';
import assert from 'node:assert/strict';
import { TerminalPicker } from './terminal-picker.js';
import { mountPage, node } from './test/page.js';

const terminal = (number: number, status: string) => ({
  number, status, run: `run-${number}`, inputs: {}, tool: 'Demo', started: '2026-12-12T01:00:00Z', ended: '',
});

test('the terminal list keeps keyboard focus when a refresh adds a terminal', () => {
  mountPage();
  const selected: string[] = [];
  const picker = new TerminalPicker({ select: run => selected.push(run), refresh() {} });
  picker.update([terminal(1, 'failed'), terminal(2, 'running')]);
  const menu = node('terminal-menu'), list = node('terminal-list');
  menu.click();
  const [first, second] = list.querySelectorAll('button');
  assert.ok(first && second && document.activeElement === second);
  assert.equal(first.querySelector('.warning')?.textContent, 'failed');
  second.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true }));
  picker.update([terminal(1, 'failed'), terminal(2, 'exited'), terminal(3, 'running')]);
  assert.ok(document.activeElement === first);
  assert.equal(second.getAttribute('aria-current'), 'false');
  assert.equal(list.querySelector('[aria-current="true"] .terminal-number')?.textContent, '3');
  first.click();
  assert.ok(list.hidden);
  assert.deepEqual(selected, ['run-1']);
  picker.show('run-1');
  menu.click();
  list.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  assert.ok(list.hidden && document.activeElement === menu);
  node('terminal-latest').click();
  assert.deepEqual(selected, ['run-1', '']);
});

test('the selector reserves space before the list arrives and steps only to available terminals', () => {
  mountPage();
  const selected: string[] = [];
  const picker = new TerminalPicker({ select: run => selected.push(run), refresh() {} });
  const box = node('terminal-picker');
  assert.ok(box.hidden);
  picker.reserve(terminal(2, 'starting'));
  assert.ok(!box.hidden);
  assert.match(node('terminal-label').textContent, /Terminal 2 of 2/);
  picker.update([terminal(1, 'exited'), terminal(2, 'running')]);
  const previous = node<HTMLButtonElement>('terminal-previous');
  const next = node<HTMLButtonElement>('terminal-next');
  assert.ok(!previous.disabled && next.disabled);
  previous.click();
  picker.show('run-1');
  assert.ok(previous.disabled && !next.disabled);
  next.click();
  assert.deepEqual(selected, ['run-1', '']);
  picker.controls(true);
  assert.ok(next.disabled && node<HTMLButtonElement>('terminal-menu').disabled);
  picker.update([terminal(1, 'exited')]);
  assert.ok(box.hidden && node('terminal-list').hidden);
});
