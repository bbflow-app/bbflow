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
  assert.equal(attribute(logo, 'viewBox'), '0 0 32 32');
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

test('the README heading names the image and keeps the bbflow link target', async () => {
  const heading = (await read('../README.md')).match(/<h1\b[^>]*>[\s\S]*?<\/h1>/)?.[0] ?? '';
  assert.equal(attribute(heading, 'id'), 'bbflow');
  assert.equal(heading.replace(/<[^>]*>/g, '').trim(), '');
  const source = heading.match(/<source\b[^>]*>/)?.[0] ?? '';
  assert.equal(attribute(source, 'media'), '(prefers-color-scheme: dark)');
  assert.equal(attribute(source, 'srcset'), 'docs/images/bbflow-dark.svg');
  const image = heading.match(/<img\b[^>]*>/)?.[0] ?? '';
  assert.equal(attribute(image, 'src'), 'docs/images/bbflow-light.svg');
  assert.equal(attribute(image, 'alt'), 'bbflow');
});

test('both README images use the same lettering and the main logo in the matching colors', async () => {
  const logo = await read('src/bbflow.svg');
  const light = await read('../docs/images/bbflow-light.svg');
  const lettering = attribute(pathByClass(light, 'wordmark'), 'd');
  assert.ok(lettering);
  for (const [name, colors] of [['light', lightColors(logo)], ['dark', darkColors(logo)]]) {
    const copy = await read(`../docs/images/bbflow-${name}.svg`);
    const root = copy.match(/<svg\b[^>]*>/)?.[0] ?? '';
    assert.equal(attribute(root, 'width'), '137');
    assert.equal(attribute(root, 'height'), '40');
    assert.equal(attribute(root, 'viewBox'), '0 -4 137 40');
    assert.equal(attribute(root, 'paint-order'), 'stroke');
    assert.equal(attribute(root, 'stroke'), name === 'light' ? '#ffffff' : '#0d1117');
    assert.equal(attribute(root, 'stroke-width'), '3');
    assert.doesNotMatch(copy, /<(?:style|text)\b/);
    const wordmark = pathByClass(copy, 'wordmark');
    assert.equal(attribute(wordmark, 'd'), lettering);
    assert.equal(attribute(wordmark, 'fill'), colors.letter);
    assert.deepEqual(shapes(copy), shapes(logo), `docs/images/bbflow-${name}.svg shape`);
    assert.deepEqual(lightColors(copy), colors, `docs/images/bbflow-${name}.svg colors`);
  }
});
