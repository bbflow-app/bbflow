import { build } from 'esbuild';
import { Resvg } from '@resvg/resvg-js';
import { createHash } from 'node:crypto';
import { copyFile, cp, mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { basename, extname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';
import { bundledPackages, licenseNotices } from './licenses.mjs';

const output = new URL('../internal/webui/dist/', import.meta.url);
await rm(output, { recursive: true, force: true });
const result = await build({
  entryPoints: [fileURLToPath(new URL('src/app.ts', import.meta.url))],
  bundle: true,
  format: 'esm',
  target: 'es2022',
  minify: true,
  metafile: true,
  write: false,
  outfile: fileURLToPath(new URL('assets/app.js', output)),
});
// Both encodings share a URL. Only a change to the bundle changes its URL.
await mkdir(new URL('assets/', output), { recursive: true });
await mkdir(new URL('gzip/', output));
let page = await readFile(new URL('index.html', import.meta.url), 'utf8');
for (const file of result.outputFiles) {
  const hash = createHash('sha256').update(file.contents).digest('hex').slice(0, 32);
  const name = `app-${hash}${extname(file.path)}`;
  await writeFile(new URL(`assets/${name}`, output), file.contents);
  await writeFile(new URL(`gzip/${name}`, output), gzipSync(file.contents, { level: 9 }));
  page = page.replace(`/assets/${basename(file.path)}`, `/assets/${name}`);
}
await writeFile(new URL('index.html', output), page);
for (const file of ['push.js', 'manifest.webmanifest']) {
  await copyFile(new URL(file, import.meta.url), new URL(file, output));
}
await cp(new URL('src/tool-icons/', import.meta.url), new URL('assets/tool-icons/', output), { recursive: true });
const logo = await readFile(new URL('src/bbflow.svg', import.meta.url), 'utf8');
// macOS shows the status item image at 22 points. Render it at 2x (44 pixels) with a
// 4-unit margin around the 32-unit viewBox, so the mark fills roughly 16 points.
// Template coloring uses only the alpha channel, so the menu bar ignores the logo colors.
if (!logo.includes('viewBox="0 0 32 32"')) throw new Error('src/bbflow.svg must use a 32-unit viewBox');
const menuLogo = logo.replace('<svg ', '<svg width="44" height="44" ').replace('viewBox="0 0 32 32"', 'viewBox="-4 -4 40 40"');
await writeFile(new URL('assets/menubar.png', output),
  new Resvg(menuLogo, { font: { loadSystemFonts: false } }).render().asPng());
// iOS ignores SVG icons for a home screen web app and shows transparent pixels as black.
// Render a 180-pixel PNG with a 4-unit margin around the 32-unit viewBox (18 pixels on each side).
// A mid-gray tile stays visible on light and dark wallpapers. The dark-appearance colors
// apply without their media query, because the icon has one fixed appearance.
const darkRules = logo.match(/@media \(prefers-color-scheme: dark\) \{([\s\S]*)\}\s*<\/style>/)?.[1];
if (!darkRules) throw new Error('src/bbflow.svg must define its dark colors in one media query');
const touchLogo = logo
  .replace(/<style>[\s\S]*<\/style>/, `<style>${darkRules}</style>`)
  .replace(/<svg [^>]*>/, (tag) => `${tag.replace('<svg ', '<svg width="180" height="180" ').replace('viewBox="0 0 32 32"', 'viewBox="-4 -4 40 40"')}
  <linearGradient id="tile" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#4a4d55"/><stop offset="1" stop-color="#33353b"/></linearGradient>
  <rect x="-4" y="-4" width="40" height="40" fill="url(#tile)"/>`);
await writeFile(new URL('assets/apple-touch-icon.png', output),
  new Resvg(touchLogo, { font: { loadSystemFonts: false } }).render().asPng());
// The logo selects its own light or dark colors.
await writeFile(new URL('assets/favicon.svg', output), logo.replace('<svg ', '<svg width="32" height="32" '));
await writeFile(new URL('assets/licenses.txt', output), await licenseNotices(bundledPackages(result.metafile)));
