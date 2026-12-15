import { readFileSync } from 'node:fs';
import { afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { Window } from 'happy-dom';
import { mountToolPanels } from '../tool-cards.js';

const page = readFileSync(new URL('../../index.html', import.meta.url), 'utf8');
let mounted: Window | undefined;

export function mountPage() {
  if (mounted) void mounted.happyDOM.close();
  const browser = new Window({ url: 'http://localhost:1234' });
  mounted = browser;
  const { document } = browser;
  document.body.innerHTML = page.split('<body>')[1]!.split('</body>')[0]!;
  // happy-dom provides option elements but no Option constructor.
  function Option(text: string, value: string) {
    const option = document.createElement('option');
    option.textContent = text;
    option.value = value;
    return option;
  }
  Object.assign(globalThis, { window: browser, document, Option, ResizeObserver: browser.ResizeObserver, location: browser.location, getComputedStyle: browser.getComputedStyle.bind(browser) });
  for (const name of ['Node', 'Element', 'HTMLElement', 'HTMLOListElement', 'HTMLFormElement', 'HTMLInputElement', 'HTMLSelectElement', 'HTMLOptionElement', 'HTMLButtonElement', 'HTMLDialogElement', 'HTMLTextAreaElement'] as const) {
    Object.assign(globalThis, { [name]: browser[name] });
  }
  mountToolPanels();
}

afterEach(async () => {
  await mounted?.happyDOM.close();
  mounted = undefined;
});

export function node<T extends HTMLElement = HTMLElement>(id: string): T {
  const element = document.getElementById(id);
  assert.ok(element, `Missing ${id}`);
  return element as T;
}
