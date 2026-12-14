import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

const read = (path) => readFile(new URL(path, import.meta.url), 'utf8');
const attribute = (tag, name) => tag.match(new RegExp(`\\s${name}="([^"]*)"`))?.[1];
const pathByClass = (svg, name) => svg.match(new RegExp(`<path\\b[^>]*class="${name}"[^>]*>`))?.[0] ?? '';

const shapes = (svg) => {
  const letter = pathByClass(svg, 'letter');
  const prompt = pathByClass(svg, 'prompt');
  return {
    viewBox: attribute(svg, 'viewBox'),
    letter: { d: attribute(letter, 'd'), rule: attribute(letter, 'fill-rule') },
    prompt: {
      d: attribute(prompt, 'd'),
      fill: attribute(prompt, 'fill'),
      width: attribute(prompt, 'stroke-width'),
      cap: attribute(prompt, 'stroke-linecap'),
      join: attribute(prompt, 'stroke-linejoin'),
    },
  };
};

const lightColors = (svg) => ({
  letter: attribute(pathByClass(svg, 'letter'), 'fill'),
  prompt: attribute(pathByClass(svg, 'prompt'), 'stroke'),
});

// The style element holds only the dark-appearance colors.
const darkColors = (svg) => {
  const style = svg.match(/<style>([\s\S]*?)<\/style>/)?.[1] ?? '';
  assert.match(style, /^\s*@media \(prefers-color-scheme: dark\) \{/);
  return {
    letter: style.match(/\.letter \{ fill: (#[0-9a-f]{6}) \}/)?.[1],
    prompt: style.match(/\.prompt \{ stroke: (#[0-9a-f]{6}) \}/)?.[1],
  };
};

test('the logo draws the b> monogram with light and dark colors', async () => {
  const logo = await read('src/bbflow.svg');
  const parsed = shapes(logo);
  assert.equal(parsed.viewBox, '0 0 32 32');
  assert.equal(parsed.letter.rule, 'evenodd');
  assert.ok(parsed.letter.d);
  assert.equal(parsed.prompt.fill, 'none');
  assert.equal(parsed.prompt.width, '4');
  assert.equal(parsed.prompt.cap, 'round');
  assert.equal(parsed.prompt.join, 'round');
  assert.ok(parsed.prompt.d);
  assert.ok(!logo.includes('currentColor'));
  assert.match(lightColors(logo).letter ?? '', /^#[0-9a-f]{6}$/);
  assert.match(lightColors(logo).prompt ?? '', /^#[0-9a-f]{6}$/);
  assert.match(darkColors(logo).letter ?? '', /^#[0-9a-f]{6}$/);
  assert.match(darkColors(logo).prompt ?? '', /^#[0-9a-f]{6}$/);
});

// GitHub shows the README logo with <img> and selects a <picture> source from its own
// theme, so the README uses fixed-color copies of the light and dark logo.
test('the README logos fit the title line and keep the shape and colors of the main logo', async () => {
  const logo = await read('src/bbflow.svg');
  const heading = (await read('../README.md')).match(/<h1\b[^>]*>[\s\S]*?<\/h1>/)?.[0] ?? '';
  const image = heading.match(/<img\b[^>]*>/)?.[0] ?? '';
  assert.equal(attribute(image, 'width'), '30');
  assert.equal(attribute(image, 'align'), 'top');
  for (const [name, colors] of [['light', lightColors(logo)], ['dark', darkColors(logo)]]) {
    const copy = await read(`../docs/images/bbflow-${name}.svg`);
    const root = copy.match(/<svg\b[^>]*>/)?.[0] ?? '';
    assert.equal(attribute(root, 'width'), '30');
    assert.equal(attribute(root, 'height'), '40');
    assert.ok(!copy.includes('<style>'), `docs/images/bbflow-${name}.svg should have fixed colors`);
    assert.deepEqual(shapes(copy), shapes(logo), `docs/images/bbflow-${name}.svg shape`);
    assert.deepEqual(lightColors(copy), colors, `docs/images/bbflow-${name}.svg colors`);
  }
});
