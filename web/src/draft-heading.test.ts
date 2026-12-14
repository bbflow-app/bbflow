import assert from 'node:assert/strict';
import { test } from 'node:test';
import { h, render } from 'preact';
import { DraftHeading } from './draft-heading.js';
import { mountPage, node } from './test/page.js';

test('the harbor follows local hours and catches up when the tab returns', async t => {
  mountPage();
  const heading = node('draft-heading');
  const lamp = () => Number(heading.querySelector('[fill="url(#lamp)"]')!.getAttribute('opacity'));
  const start = new Date(2026, 0, 15, 18, 59, 59, 900);
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: start });
  t.mock.method(window, 'setTimeout', setTimeout);
  t.mock.method(window, 'clearTimeout', clearTimeout);
  render(h(DraftHeading, {}), heading);
  const sunset = heading.innerHTML;
  t.mock.timers.tick(99);
  await Promise.resolve();
  assert.equal(heading.innerHTML, sunset);
  t.mock.timers.tick(1);
  await Promise.resolve();
  assert.notEqual(heading.innerHTML, sunset);
  assert.ok(lamp() > .5);

  t.mock.timers.setTime(new Date(2026, 0, 16, 12).getTime());
  document.dispatchEvent(new window.Event('visibilitychange'));
  await Promise.resolve();
  assert.equal(lamp(), 0);
  const noon = heading.innerHTML;
  t.mock.timers.tick(3600000);
  await Promise.resolve();
  assert.notEqual(heading.innerHTML, noon);
  render(null, heading);
});
