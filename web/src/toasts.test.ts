import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ErrorToasts } from './toasts.js';
import { mountPage, node } from './test/page.js';

test('error toasts show plain text, keep the newest three and close independently', () => {
  mountPage();
  const toasts = new ErrorToasts();
  const root = node('toasts');
  toasts.show('Oldest', 'one');
  toasts.show('Second', '<img>');
  const close = root.querySelectorAll('button')[1]!;
  close.focus();
  toasts.show('Third', 'three');
  toasts.show('Third', 'three');
  assert.equal(root.querySelectorAll('[role="alert"]').length, 3);
  assert.equal(root.querySelector('img'), null);
  assert.equal(root.querySelector('.toast-text')?.textContent, 'Second<img>');
  assert.ok(document.activeElement === close);
  close.click();
  assert.equal(root.children.length, 2);
  assert.ok(!root.textContent.includes('Second'));
});
