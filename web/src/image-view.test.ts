import { test } from 'node:test';
import assert from 'node:assert/strict';
import { showImages } from './image-view.js';
import { mountPage, node } from './test/page.js';

const side = { label: 'Old', alt: 'logo.png', format: 'PNG', url: 'data:image/png;base64,AA==', size: 1, note: '' };

test('both images zoom together, a load error affects one side, and destroy removes the view', async () => {
  mountPage();
  const root = node('diff-editor');
  const view = showImages(root, [side, { ...side, label: 'New' }], 'split');
  const buttons = root.querySelectorAll('button');
  assert.equal(buttons.length, 2);
  buttons[0]!.click();
  await Promise.resolve();
  assert.ok(root.querySelector('.image-view.split.actual'));
  assert.deepEqual([...buttons].map(button => button.getAttribute('aria-pressed')), ['true', 'true']);
  const [old, current] = root.querySelectorAll('img');
  Object.defineProperties(current!, { naturalWidth: { value: 42 }, naturalHeight: { value: 12 } });
  current!.dispatchEvent(new window.Event('load'));
  old!.dispatchEvent(new window.Event('error'));
  await Promise.resolve();
  assert.match(root.textContent, /42 × 12/);
  assert.match(root.textContent, /cannot show this image/);
  assert.ok(root.querySelector('img') === current);
  buttons[1]!.click();
  await Promise.resolve();
  assert.equal(buttons[1]!.getAttribute('aria-pressed'), 'false');
  view.destroy();
  assert.equal(root.childElementCount, 0);
});

test('the text side of an image diff shows SVG source as text', () => {
  mountPage();
  const root = node('diff-editor');
  const text = '<svg onload="example()"></svg>';
  showImages(root, [{ ...side, url: '', text }], 'unified');
  assert.equal(root.querySelector('pre')?.textContent, text);
  assert.equal(root.querySelector('svg'), null);
});
