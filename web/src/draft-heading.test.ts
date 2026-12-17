import assert from 'node:assert/strict';
import { test } from 'node:test';
import { h, render } from 'preact';
import { DraftHeading } from './draft-heading.js';
import { replacePath, sessionURL } from './route.js';
import { mountPage, node } from './test/page.js';

test('debug_time fixes the harbor hour across navigation and clock changes', async t => {
  mountPage();
  const heading = node('draft-heading');
  const noon = new Date(2026, 0, 15, 12);
  t.mock.timers.enable({ apis: ['Date'], now: noon });
  for (let hour = 0; hour < 24; hour++) {
    const time = String(hour).padStart(2, '0');
    window.history.replaceState(null, '', '/?debug_time=' + time + '&other=1');
    replacePath(sessionURL('draft'));
    assert.equal(location.search, '?debug_time=' + time);
    render(h(DraftHeading, {}), heading);
    const preview = heading.innerHTML;
    t.mock.timers.setTime(new Date(2026, 0, 16, 13).getTime());
    window.dispatchEvent(new window.Event('focus'));
    await Promise.resolve();
    assert.equal(heading.innerHTML, preview);
    render(null, heading);

    window.history.replaceState(null, '', '/');
    t.mock.timers.setTime(new Date(2026, 0, 15, hour).getTime());
    render(h(DraftHeading, {}), heading);
    assert.equal(heading.innerHTML, preview);
    render(null, heading);
    t.mock.timers.setTime(noon.getTime());
  }
});

test('the harbor ignores invalid debug_time values', t => {
  mountPage();
  const heading = node('draft-heading');
  t.mock.timers.enable({ apis: ['Date'], now: new Date(2026, 0, 15, 12) });
  render(h(DraftHeading, {}), heading);
  const noon = heading.innerHTML;
  render(null, heading);
  for (const time of ['', '6', '24', '06:30', 'abc']) {
    window.history.replaceState(null, '', '/?debug_time=' + time);
    render(h(DraftHeading, {}), heading);
    assert.equal(heading.innerHTML, noon);
    render(null, heading);
    replacePath(sessionURL('draft'));
    assert.equal(location.search, '');
  }
});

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
