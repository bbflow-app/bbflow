import { test } from 'node:test';
import assert from 'node:assert/strict';
import { chatImagePath, previewable, renderMarkdown } from './dist/markdown.js';

test('raw HTML shows as text', () => {
  const html = renderMarkdown('<script>alert(1)</script>\n\nText <img src=x onerror="alert(1)"> <b onclick="x()">bold</b>\n');
  assert.doesNotMatch(html, /<script|<img|<b /);
  assert.match(html, /&lt;script&gt;alert\(1\)&lt;\/script&gt;/);
  assert.match(html, /&lt;img src=x onerror=&quot;alert\(1\)&quot;&gt;/);
});

test('only http, https, and mailto links open, in a new tab', () => {
  const html = renderMarkdown('[a](https://example.com/a) [b](http://example.com) [c](mailto:me@example.com)\n');
  assert.equal(html.match(/<a href="[^"]+" target="_blank" rel="noopener noreferrer">/g)?.length, 3);
});

test('other links show as text with their target in the title', () => {
  for (const href of ['SPEC.md', '../docs/GOAL.md', '#goal', '//example.com', 'ftp://example.com', 'ssh://host']) {
    const html = renderMarkdown(`[link](${href})\n`);
    assert.doesNotMatch(html, /<a\b/, href);
    assert.match(html, /<span class="md-link" title="[^"]*">link<\/span>/, href);
  }
});

test('chat only offers local HTML paths within the workspace', () => {
  for (const href of ['../out.html', '%2e%2e/out.html', '/work2/out.html', '/work/../out.html', '//host/out.html',
    'ftp://host/out.html', 'x%3Ay.html', 'a%5Cb.html', 'x%00.html', 'x%FF.html', 'a.md', 'q?file=a.html', '#a.html']) {
    assert.doesNotMatch(renderMarkdown(`[file](${href})`, '/work'), /<button|<a\b/, href);
  }
  assert.doesNotMatch(renderMarkdown('[report](a.html)'), /<button/);
  assert.match(renderMarkdown('[report](/work/a%22b.html)', '/work'), /data-html-path="a&quot;b.html"/);
});

test('workspace image links work locally and remotely without loading files', () => {
  for (const ext of ['png', 'JPG', 'jpeg', 'webp', 'gif', 'svg']) {
    for (const local of [true, false]) {
      const html = renderMarkdown(`[Photo](./pics/test.${ext})`, '/work', local);
      assert.ok(html.includes(`data-image-path="pics/test.${ext}"`));
      assert.doesNotMatch(html, /<img|<aside|data-html-path/);
    }
  }
  for (const href of ['../a.png', '%2E%2E/a.png', '/work2/a.png', 'a.png?b', 'a.png#b', '//host/a.png', 'a.bmp']) {
    assert.doesNotMatch(renderMarkdown(`[Photo](${href})`, '/work'), /<button|<a\b/);
  }
  assert.doesNotMatch(renderMarkdown('[Photo](a.png)'), /<button/);
  assert.match(renderMarkdown('[Photo](https://example.com/a.png)', '/work'), /<a href=/);
});

test('chat artifact links stay on the current server', () => {
  const path = '/artifacts/' + 'ab'.repeat(16);
  assert.ok(renderMarkdown(`[Orbit](${path})`).includes(`<a href="${path}" target="_blank" rel="noopener noreferrer">Orbit</a>`));
  for (const href of [path + '/x', path + '?x', '/' + path, '/artifacts/invalid', '/settings']) {
    assert.doesNotMatch(renderMarkdown(`[link](${href})`), /<a\b/);
  }
});

test('script links stay Markdown source text', () => {
  for (const href of ['javascript:alert(1)', 'JaVaScRiPt:alert(1)', 'data:text/html,x', 'vbscript:x', 'file:///etc/passwd']) {
    const html = renderMarkdown(`[link](${href})\n`);
    assert.doesNotMatch(html, /<a\b|<span/, href);
    assert.match(html, /<p>\[link\]\(/, href);
  }
});

test('chat leaves image sources inert until a workspace image is visible', () => {
  const html = renderMarkdown('![Flow <chart>](images/flow.png) ![](https://example.com/x.png)\n');
  assert.doesNotMatch(html, /<img/);
  assert.match(html, /data-src="images\/flow.png" data-alt="Flow &lt;chart&gt;"/);
  assert.match(html, /Image not loaded: https:\/\/example\.com\/x\.png<\/span>/);
  assert.equal(chatImagePath('./images/flow.png', '/work'), 'images/flow.png');
  assert.equal(chatImagePath('/work/a%20b.JPG', '/work'), 'a b.JPG');
  for (const source of ['https://example.com/x.png', '//host/x.png', 'data:image/png;base64,AA==', 'file:///work/x.png',
    '/work2/x.png', '%2e%2e/x.png', '../x.png', 'x.png#x', 'x.png?a', 'x.html']) {
    assert.equal(chatImagePath(source, '/work'), '', source);
  }
});

test('GitHub tables, strikethrough, and task lists render', () => {
  const html = renderMarkdown('| A | B |\n|---|---|\n| 1 | ~~2~~ |\n\n- [x] done\n- [ ] open\n- [y] plain\n');
  assert.match(html, /<table>[\s\S]*<td><s>2<\/s><\/td>/);
  assert.match(html, /<li class="task-item"><input type="checkbox" disabled checked> done<\/li>/);
  assert.match(html, /<li class="task-item"><input type="checkbox" disabled> open<\/li>/);
  assert.match(html, /<li>\[y\] plain<\/li>/);
});

test('an escaped or entity checkbox marker stays text', () => {
  const html = renderMarkdown('- \\[x] Escaped\n- &#91;x] Entity\n- [x\\] Late escape\n');
  assert.doesNotMatch(html, /<input|task-item/);
  assert.match(html, /<li>\[x\] Escaped<\/li>/);
  assert.match(html, /<li>\[x\] Entity<\/li>/);
  assert.match(html, /<li>\[x\] Late escape<\/li>/);
});

test('fenced code of a supported language gets syntax color classes', () => {
  const html = renderMarkdown('```Go title\nfunc main() { s := "<b>&amp;" } // <i>\n```\n');
  assert.match(html, /^<pre><code class="language-Go"><span class="hl-keyword">func<\/span> /);
  assert.match(html, /<span class="hl-string">&quot;&lt;b&gt;&amp;amp;&quot;<\/span>/);
  assert.match(html, /<span class="hl-comment">\/\/ &lt;i&gt;<\/span>\n<\/code><\/pre>\n$/);
  assert.doesNotMatch(html, /<b>|<i>/);
});

test('fenced code of another language stays plain escaped text', () => {
  assert.equal(renderMarkdown('```\n<i>x</i>\n```\n'), '<pre><code>&lt;i&gt;x&lt;/i&gt;\n</code></pre>\n');
  assert.equal(renderMarkdown('```nope\nfunc x\n```\n'), '<pre><code class="language-nope">func x\n</code></pre>\n');
  const html = renderMarkdown('```go"><script>\nfunc x\n```\n');
  assert.equal(html, '<pre><code class="language-go&quot;&gt;&lt;script&gt;">func x\n</code></pre>\n');
});

test('a checkbox prefix outside a list item stays text', () => {
  assert.equal(renderMarkdown('[ ] not a task\n'), '<p>[ ] not a task</p>\n');
});

const side = (state, extra = {}) => ({ state, size: 1, ...(state === 'text' ? { text: '# A' } : {}), ...extra });
const file = (path, current, old = side('text')) => ({ path, baseline: { kind: 'head' }, old, new: current });

test('preview is available for the current text of Markdown files only', () => {
  assert.equal(previewable(file('docs/PLAN.md', side('text'))), true);
  assert.equal(previewable(file('README.MARKDOWN', side('text'), side('missing'))), true);
  assert.equal(previewable(file('notes.txt', side('text'))), false);
  assert.equal(previewable(file('gone.md', side('missing'))), false);
  assert.equal(previewable(file('big.md', side('tooLarge'))), false);
  assert.equal(previewable(file('data.md', side('binary'))), false);
  assert.equal(previewable(file('link.md', side('text', { symlink: true }))), false);
});
