// Command screenshots captures the screenshots of docs/images/ from a new demo instance,
// or checks that they are up to date. See "Screenshots" in docs/DEVELOPMENT.md.
//
// Usage: node scripts/screenshots.mjs [--check] [--bin DIR]
//
// It needs bbflow and bbflow-demo in DIR, and Google Chrome. The default DIR is bin/, with
// the executables of make build. It calls no model and uses no network.

import { execFileSync, spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { constants, tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';
import { crc32, deflateSync, inflateSync } from 'node:zlib';

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const chromePath = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
// The keywords of the PNG text chunks.
const keywords = { view: 'bbflow view', chrome: 'bbflow chrome' };
const scale = 2;

// Each scene opens a session of the demo, prepares its view, and captures it. The demo
// seed adds the sessions. See .agents/skills/demo-instance/SKILL.md.
const scenes = [
  { file: 'session.png', width: 1200, height: 836, session: 'Explain the period formula', prepare: prepareSession },
  { file: 'draft.png', width: 1200, height: 1000, session: 'Review the tide chart', prepare: prepareDraft },
];

async function openOptions(page) {
  await page.waitFor('the message editor', () => document.querySelector('#composer-submit-label').textContent === 'Next'
    && !document.querySelector('#composer-submit').disabled);
  await page.click('#composer-submit');
  await page.waitFor('session options', () => !document.querySelector('#draft-settings').hidden);
}

// prepareSession starts the session from its draft, sends one message, and writes a
// second message that it does not send. The Answer agent replies with a fixed answer.
async function prepareSession(page) {
  await openOptions(page);
  await page.waitFor('the Start terminal button', () => !document.querySelector('#composer-submit').disabled);
  await page.click('#composer-submit');
  await page.waitFor('the prompt of the Answer agent', () => document.querySelector('#terminal .xterm-rows')?.innerText.includes('demo>'));
  await page.type('#composer-text', 'Explain how Period computes the orbit period. List its parameters and edge cases.');
  await page.click('#composer-submit');
  // The status shows No recent output 10 seconds after the last output.
  await page.waitFor('the answer and the No recent output status', () =>
    /overflows float64 when cubed\.\s+demo>\s*$/.test(document.querySelector('#terminal .xterm-rows').innerText) &&
    document.querySelector('#status').textContent === 'No recent output', 40000);
  await page.type('#composer-text', 'Add input validation to Period, with a test for a negative axis.');
  await page.waitFor('the saved draft', () => document.querySelector('#composer-status').textContent === 'Draft saved');
}

// The simulated agent requires an issue. Leave the draft ready for input.
async function prepareDraft(page) {
  await openOptions(page);
  await page.waitFor('the Desk Agent draft', () => document.querySelector('#launch-input-issue')
    && document.querySelector('#draft-editor').hidden && document.querySelector('#draft-back span')?.textContent
    && document.querySelector('#composer-submit').disabled
    && document.querySelector('#launch-command').textContent.includes('--chat'));
  // Keep the temporary directory out of the image and the view record.
  await page.run(path => {
    const command = document.querySelector('#launch-command');
    command.textContent = command.textContent.replace(path, '/tmp/bbflow-demo');
  }, dir);
}

// viewRecord runs in the page. It describes what a capture shows: the elements, their
// text, the state of the controls, and the styles that do not depend on the fonts of the
// computer. It has no sizes or positions, because those depend on the fonts. It has the
// values as Chrome writes them, so it depends on the version of Chrome.
function viewRecord() {
  // An inherited property shows when it differs from the parent.
  const inherited = ['color', 'fill', 'stroke', 'stroke-width', 'font-family', 'font-size', 'font-style', 'font-weight',
    'line-height', 'letter-spacing', 'text-align', 'text-transform', 'white-space', 'visibility'];
  // The terminal sets these properties from the size of its font.
  const measured = ['line-height', 'letter-spacing'];
  // join gives one value for equal parts, as a CSS shorthand does.
  const join = (values) => (values.every((value) => value === values[0]) ? values[0] : values.join(' '));
  const sides = ['top', 'right', 'bottom', 'left'];
  const parts = (names) => (style) => join(names.map((name) => style.getPropertyValue(name)));
  const border = (style) => join(sides.map((side) => (style.getPropertyValue(`border-${side}-style`) === 'none' ? 'none'
    : ['width', 'style', 'color'].map((part) => style.getPropertyValue(`border-${side}-${part}`)).join(' '))));
  // Another property shows when it differs from its initial value.
  const own = [
    ['position', 'static'], ['background-color', 'rgba(0, 0, 0, 0)'], ['background-image', 'none'], ['box-shadow', 'none'], ['opacity', '1'],
    ['border', 'none', border],
    ['border-radius', '0px', parts(['top-left', 'top-right', 'bottom-right', 'bottom-left'].map((corner) => `border-${corner}-radius`))],
    ['outline', 'none', (style) => (style.outlineStyle === 'none' ? 'none' : `${style.outlineWidth} ${style.outlineStyle} ${style.outlineColor}`)],
    ['padding', '0px', parts(sides.map((side) => `padding-${side}`))],
    ['min-width', 'auto'], ['max-width', 'none'], ['min-height', 'auto'], ['max-height', 'none'],
    ['flex-direction', 'row'], ['flex-wrap', 'nowrap'], ['justify-content', 'normal'], ['align-items', 'normal'],
    ['gap', 'normal', parts(['row-gap', 'column-gap'])], ['overflow', 'visible', parts(['overflow-x', 'overflow-y'])],
    ['text-overflow', 'clip'], ['text-decoration-line', 'none'],
  ];
  const attributes = ['role', 'type', 'placeholder', 'disabled', 'aria-label', 'aria-pressed', 'aria-selected', 'aria-expanded', 'aria-current', 'aria-checked',
    'viewBox', 'd', 'cx', 'cy', 'r', 'rx', 'ry', 'x', 'y', 'x1', 'y1', 'x2', 'y2', 'points', 'transform'];
  // The capture does not show these elements: text for screen readers and the helpers of
  // the terminal.
  const skipped = '.sr-only, .xterm-accessibility, .xterm-helpers, script, style, template';
  const lines = [];
  const visit = (element, depth, parent) => {
    if (element.matches(skipped)) return;
    const style = getComputedStyle(element);
    if (style.display === 'contents') {
      for (const child of element.children) visit(child, depth, style);
      return;
    }
    if (element.getClientRects().length === 0) return;
    const line = [element.localName + (element.id ? `#${element.id}` : '') + [...element.classList].map((name) => `.${name}`).join('')];
    for (const name of attributes) {
      if (element.hasAttribute(name)) line.push(`${name}=${JSON.stringify(element.getAttribute(name))}`);
    }
    if (element.localName === 'select') line.push(`selected=${JSON.stringify(element.selectedOptions[0]?.textContent ?? '')}`);
    else if (element.type === 'checkbox' || element.type === 'radio') line.push(`checked=${element.checked}`);
    else if (element.localName === 'textarea' || element.localName === 'input') line.push(`value=${JSON.stringify(element.value)}`);
    const styles = [`display: ${style.display}`];
    const terminal = element.closest('.xterm') !== null;
    for (const name of inherited) {
      const value = style.getPropertyValue(name);
      if ((!parent || value !== parent.getPropertyValue(name)) && !(terminal && measured.includes(name))) styles.push(`${name}: ${value}`);
    }
    for (const [name, initial, read = (value) => value.getPropertyValue(name)] of own) {
      const value = read(style);
      if (value !== initial) styles.push(`${name}: ${value}`);
    }
    for (const pseudo of ['::before', '::after']) {
      const box = getComputedStyle(element, pseudo);
      if (box.content !== 'none' && box.content !== 'normal') styles.push(`${pseudo}: ${box.content} ${box.backgroundColor}`);
    }
    line.push(`{${styles.join('; ')}}`);
    const text = [...element.childNodes].filter((node) => node.nodeType === Node.TEXT_NODE).map((node) => node.textContent).join('');
    if (text.trim()) line.push(JSON.stringify(text.replace(/\s+/g, ' ').trim()));
    lines.push('  '.repeat(depth) + line.join(' '));
    let children = [...element.children];
    if (element.classList.contains('xterm-rows')) {
      // The number of rows depends on the height of the font. Leave out the empty rows at
      // the end.
      children = children.slice(0, children.findLastIndex((row) => row.textContent.trim()) + 1);
    }
    for (const child of children) visit(child, depth + 1, style);
  };
  visit(document.documentElement, 0, null);
  // The IDs of projects and sessions differ in each demo.
  return lines.join('\n').replace(/\b[0-9a-f]{32}\b/g, '<id>') + '\n';
}

// --- PNG text chunk ---

function chunk(type, data) {
  const head = Buffer.alloc(8);
  head.writeUInt32BE(data.length, 0);
  head.write(type, 4, 'latin1');
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(Buffer.concat([head.subarray(4), data])));
  return Buffer.concat([head, data, crc]);
}

// withTexts adds texts to a PNG image as compressed iTXt chunks before IEND. texts maps
// each keyword to its text.
function withTexts(png, texts) {
  const end = png.length - 12;
  if (png.toString('latin1', end + 4, end + 8) !== 'IEND') throw new Error('the PNG image does not end with IEND');
  // Keyword, compression flag and method, an empty language tag, an empty translated
  // keyword, and the text.
  const chunks = Object.entries(texts).map(([keyword, text]) =>
    chunk('iTXt', Buffer.concat([Buffer.from(`${keyword}\0\x01\x00\0\0`, 'latin1'), deflateSync(text)])));
  return Buffer.concat([png.subarray(0, end), ...chunks, png.subarray(end)]);
}

// readText returns the text of a keyword in a PNG image, or undefined.
function readText(png, keyword) {
  for (let offset = 8; offset + 12 <= png.length;) {
    const length = png.readUInt32BE(offset);
    const data = png.subarray(offset + 8, offset + 8 + length);
    if (png.toString('latin1', offset + 4, offset + 8) === 'iTXt' && data.toString('latin1', 0, keyword.length + 1) === `${keyword}\0`) {
      return inflateSync(data.subarray(keyword.length + 5)).toString();
    }
    offset += 12 + length;
  }
  return undefined;
}

// --- Chrome ---

// openPage opens a tab of Chrome. It returns the functions that drive the tab through
// the DevTools protocol.
async function openPage(port) {
  const target = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: 'PUT' })).json();
  const socket = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    socket.addEventListener('open', resolve, { once: true });
    socket.addEventListener('error', () => reject(new Error('cannot connect to Chrome')), { once: true });
  });
  let last = 0;
  let closed;
  const waiting = new Map();
  socket.addEventListener('message', (event) => {
    const message = JSON.parse(event.data);
    const reply = waiting.get(message.id);
    if (!reply) return;
    waiting.delete(message.id);
    if (message.error) reply.reject(new Error(`${reply.method}: ${message.error.message}`));
    else reply.resolve(message.result);
  });
  // When Chrome exits, each call fails.
  socket.addEventListener('close', () => {
    closed = new Error('Chrome closed the connection');
    for (const reply of waiting.values()) reply.reject(closed);
    waiting.clear();
  });
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    if (closed) throw closed;
    last++;
    waiting.set(last, { method, resolve, reject });
    socket.send(JSON.stringify({ id: last, method, params }));
  });
  // run calls a function in the page and returns its result.
  const run = async (fn, ...args) => {
    const { result, exceptionDetails } = await send('Runtime.evaluate', {
      expression: `(${fn})(...${JSON.stringify(args)})`, returnByValue: true, awaitPromise: true,
    });
    if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
    return result.value;
  };
  const page = {
    send, run,
    close: () => socket.close(),
    async waitFor(description, fn, timeout = 20000) {
      for (const start = Date.now(); Date.now() - start < timeout; await sleep(200)) {
        if (await run(fn).catch((error) => {
          if (closed) throw error;
          return false;
        })) return;
      }
      throw new Error(`timed out while waiting for ${description}`);
    },
    click: (selector) => run((s) => document.querySelector(s).click(), selector),
    async type(selector, text) {
      await run((s) => document.querySelector(s).focus(), selector);
      await send('Input.insertText', { text });
    },
  };
  await send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: 'dark' }] });
  // Headless Chrome draws scroll bars in each scroll area.
  await send('Emulation.setScrollbarsHidden', { hidden: true });
  return page;
}

let chrome;
let chromeFailure;

// startChrome starts headless Chrome with a new profile.
function startChrome(profile) {
  chrome = spawn(chromePath, ['--headless', '--remote-debugging-port=0', `--user-data-dir=${profile}`,
    '--no-first-run', '--no-default-browser-check', 'about:blank'], { stdio: 'ignore' });
  chrome.on('error', (error) => {
    chromeFailure = error;
  });
}

// devToolsPort waits until Chrome is ready, and returns its DevTools port.
async function devToolsPort(profile) {
  for (let i = 0; i < 100; i++) {
    await sleep(100);
    if (chromeFailure) throw new Error(`cannot start Google Chrome at ${chromePath}: ${chromeFailure.message}`);
    try {
      return readFileSync(join(profile, 'DevToolsActivePort'), 'utf8').split('\n')[0];
    } catch {
      // Chrome writes the file when it is ready.
    }
  }
  throw new Error(`Google Chrome at ${chromePath} did not start`);
}

// capture opens the view of a scene. It returns its PNG image and its view record.
async function capture(page, scene, url) {
  await page.send('Emulation.setDeviceMetricsOverride', { width: scene.width, height: scene.height, deviceScaleFactor: scale, mobile: false });
  await page.send('Page.navigate', { url });
  await page.waitFor('the page', () => document.readyState === 'complete');
  await scene.prepare(page);
  await page.run(() => document.activeElement?.blur());
  // Wait until two records one second apart agree, and the record after the capture
  // agrees too.
  let record = await page.run(viewRecord);
  for (let i = 0; i < 20; i++) {
    await sleep(1000);
    const next = await page.run(viewRecord);
    if (next !== record) {
      record = next;
      continue;
    }
    const { data } = await page.send('Page.captureScreenshot', { format: 'png' });
    if (await page.run(viewRecord) === record) {
      return { image: Buffer.from(data, 'base64'), record: `${scene.file} ${scene.width}x${scene.height}, scale ${scale}, dark\n${record}` };
    }
  }
  throw new Error(`the view of ${scene.file} did not stop its changes`);
}

// --- Main ---

let options;
try {
  options = parseArgs({ options: { check: { type: 'boolean', default: false }, bin: { type: 'string', default: join(root, 'bin') } } }).values;
} catch {
  console.error('Usage: node scripts/screenshots.mjs [--check] [--bin DIR]');
  process.exit(2);
}
const { check, bin } = options;

const work = realpathSync(mkdtempSync(join(tmpdir(), 'bbflow-screenshots-')));
const dir = join(work, 'demo');
// /bin/sh keeps the terminal independent of the shell settings of the user.
const env = { ...process.env, SHELL: '/bin/sh' };
delete env.ENV;
const demo = (...args) => execFileSync(join(bin, 'bbflow-demo'), ['--dir', dir, ...args], { env, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] });
let cleaning;
let stopped = false;

// cleanUp stops Chrome and the server with its sessions, and removes the temporary folder.
// It does this one time.
function cleanUp() {
  cleaning ??= (async () => {
    if (chrome?.pid !== undefined && chrome.exitCode === null && chrome.signalCode === null) {
      const exited = new Promise((resolve) => chrome.once('exit', () => resolve(true)));
      for (const signal of ['SIGTERM', 'SIGKILL']) {
        chrome.kill(signal);
        if (await Promise.race([exited, sleep(5000)])) break;
      }
    }
    try {
      execFileSync(join(bin, 'bbflow'), ['--dir', dir, 'server', 'stop'], { stdio: 'ignore' });
    } catch {
      // No server runs.
    }
    rmSync(work, { recursive: true, force: true, maxRetries: 5 });
  })();
  return cleaning;
}
// stop cleans up and exits with status. It does this one time.
async function stop(reason, status) {
  if (stopped) return;
  stopped = true;
  console.error(`screenshots: ${reason}`);
  await cleanUp();
  process.exit(status);
}
for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
  process.on(signal, () => stop(`stopped by ${signal}`, 128 + constants.signals[signal]));
}
// The script also stops when its output closes or its parent process exits, as after a
// timeout of go test.
for (const stream of [process.stdout, process.stderr]) {
  stream.on('error', () => stop('cannot write the output', 1));
}
const parent = process.ppid;
setInterval(() => {
  if (process.ppid !== parent) stop('the parent process exited', 1);
}, 1000).unref();

let failed = false;
try {
  // Chrome starts while the demo starts and seeds.
  startChrome(join(work, 'chrome'));
  demo('start');
  const urls = new Map([...demo('seed').matchAll(/^ {2}\S+ +(.+?) +(http:\S+)$/gm)].map((match) => [match[1], match[2]]));
  const port = await devToolsPort(join(work, 'chrome'));
  const version = (await (await fetch(`http://127.0.0.1:${port}/json/version`)).json()).Browser;
  const page = await openPage(port);
  for (const scene of scenes) {
    const url = urls.get(scene.session);
    if (!url) throw new Error(`the demo has no session ${scene.session}`);
    const path = join(root, 'docs', 'images', scene.file);
    let image, record;
    try {
      ({ image, record } = await capture(page, scene, url));
    } catch (error) {
      throw new Error(`${scene.file}: ${error.message}`);
    }
    if (!check) {
      writeFileSync(path, withTexts(image, { [keywords.view]: record, [keywords.chrome]: version }));
      console.log(`Wrote docs/images/${scene.file}.`);
      continue;
    }
    let committed, committedVersion;
    try {
      const png = readFileSync(path);
      committed = readText(png, keywords.view);
      committedVersion = readText(png, keywords.chrome);
    } catch {
      // The image is missing.
    }
    if (committed === record) {
      console.log(`docs/images/${scene.file} is up to date.`);
      continue;
    }
    failed = true;
    if (committed === undefined) {
      console.error(`docs/images/${scene.file} has no view record.`);
    } else {
      const before = join(work, `${scene.file}.committed.txt`);
      const after = join(work, `${scene.file}.current.txt`);
      writeFileSync(before, committed);
      writeFileSync(after, record);
      console.error(`docs/images/${scene.file} is out of date. The view changed:`);
      console.error(spawnSync('diff', ['-u', before, after], { encoding: 'utf8' }).stdout);
      console.error(`The committed image is from ${committedVersion ?? 'an unknown version of Chrome'}. This check used ${version}.`);
    }
  }
  page.close();
  if (failed) console.error('Run make screenshots. Then look at the new images, and commit them.');
} catch (error) {
  if (!stopped) console.error(`screenshots: ${error.message}`);
  failed = true;
} finally {
  await cleanUp();
}
process.exit(failed ? 1 : 0);
