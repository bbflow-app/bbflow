import MarkdownIt from 'markdown-it';
import type { StateCore, Token } from 'markdown-it';
import { highlightCode } from '@lezer/highlight';
import type { FileSide, WorkspaceFile } from './protocol.js';
import { codeHighlighter, parser } from './code-highlight.js';
import { darkScheme } from './dom.js';
import { fenceLanguage, languageName, sideImage } from './diff-model.js';

// The preview renders untrusted file text. markdown-it escapes all text, and html: false
// shows raw HTML as text. fencedCode escapes the code text that it colors. The rules
// below never give the browser an image URL from the file.
const md = new MarkdownIt({ html: false, linkify: false, typographer: false, highlight: fencedCode });

// A fenced code block gets the syntax colors of the file view when the first word of its
// info string names a supported language. An empty result lets markdown-it escape the
// block as plain text.
function fencedCode(code: string, info: string): string {
  const language = parser(fenceLanguage(info));
  if (!language) return '';
  let html = '';
  highlightCode(code, language.parser.parse(code), codeHighlighter, (text, classes) => {
    const escaped = md.utils.escapeHtml(text);
    html += classes ? `<span class="${classes}">${escaped}</span>` : escaped;
  }, () => { html += '\n'; });
  return html;
}

// Only these links open in a new tab. Chat can preview workspace images and open local HTML.
// The markdown-it link check also keeps javascript:, vbscript:, file:, and most data:
// links as Markdown source text.
const linkProtocols = new Set(['http:', 'https:', 'mailto:']);

function opens(href: string): boolean {
  try {
    return linkProtocols.has(new URL(href).protocol);
  } catch {
    return false;
  }
}

// The server accepts a clean relative path and checks it for symlinks.
function workspacePath(href: string, workspace: unknown): string {
  if (typeof workspace !== 'string' || !workspace || /[?#]/.test(href)) return '';
  let path: string;
  try {
    path = decodeURIComponent(href);
  } catch {
    return '';
  }
  if (/[:\\\x00-\x1f]/.test(path) || path.startsWith('//')) return '';
  if (path.startsWith('/')) {
    const prefix = workspace.endsWith('/') ? workspace : workspace + '/';
    if (!path.startsWith(prefix)) return '';
    path = path.slice(prefix.length);
  }
  path = path.replace(/^\.\//, '');
  return path.split('/').some(part => !part || part === '.' || part === '..') ? '' : path;
}

const imageExtension = /\.(png|jpe?g|gif|webp|svg)$/i;

export function chatImagePath(source: string, workspace: string): string {
  const path = workspacePath(source, workspace);
  return imageExtension.test(path) ? path : '';
}

function links(state: StateCore): void {
  for (const block of state.tokens) {
    let open: Token | null = null;
    for (const token of block.children ?? []) {
      if (token.type === 'link_open') {
        const href = String(token.attrGet('href') ?? '');
        if (opens(href) || (!state.env.filePreview && /^\/artifacts\/[a-f0-9]{32}$/.test(href))) {
          token.attrSet('target', '_blank');
          token.attrSet('rel', 'noopener noreferrer');
          open = null;
        } else {
          const path = workspacePath(href, state.env.workspace);
          const html = !state.env.progress && /\.html?$/i.test(path);
          if (html && !state.env.local) state.env.remoteFile = true;
          const active = (html && state.env.local) || imageExtension.test(path);
          token.tag = active ? 'button' : 'span';
          token.attrs = active
            ? [['type', 'button'], ['class', 'md-file'], [html ? 'data-html-path' : 'data-image-path', path], ['title', path]]
            : [['class', 'md-link'], ['title', href]];
          open = token;
        }
      } else if (token.type === 'link_close' && open) {
        // Links do not nest, so the next close belongs to the open link.
        token.tag = open.tag;
        open = null;
      }
    }
  }
}

// GitHub task list items. The checkbox is disabled. The preview never changes the file.
function taskLists(state: StateCore): void {
  const tokens = state.tokens;
  for (let index = 2; index < tokens.length; index++) {
    const inline = tokens[index];
    const item = tokens[index - 2];
    if (inline?.type !== 'inline' || item?.type !== 'list_item_open' || tokens[index - 1]?.type !== 'paragraph_open') continue;
    // Read the marker in the source text. The text token has resolved escapes and
    // entities, so "\[x]" and "&#91;x]" must stay text.
    const match = /^\[([ xX])\] /.exec(inline.content);
    const first = inline.children?.[0];
    if (!match || first?.type !== 'text' || !first.content.startsWith(match[0])) continue;
    first.content = first.content.slice(match[0].length);
    const box = new state.Token('html_inline', '', 0);
    box.content = `<input type="checkbox" disabled${match[1] === ' ' ? '' : ' checked'}> `;
    inline.children?.unshift(box);
    item.attrJoin('class', 'task-item');
  }
}

md.core.ruler.push('preview_links', links);
md.core.ruler.push('preview_task_lists', taskLists);

// Keep the label until the server supplies a workspace image.
md.renderer.rules.image = (tokens, index, options, env, self) => {
  const token = tokens[index];
  if (!token) return '';
  const alt = self.renderInlineAsText(token.children ?? [], options, env);
  const source = String(token.attrGet('src') ?? '');
  // The view replaces streaming text on every update. Wait for stable text before reading files.
  if (env?.streaming) return md.utils.escapeHtml(alt || source);
  return imageLabel(source, alt);
};

function imageLabel(source: string, alt: string, width = ''): string {
  const label = alt ? `${alt} (${source})` : source;
  const attrs = ` data-src="${md.utils.escapeHtml(source)}" data-alt="${md.utils.escapeHtml(alt)}" data-width="${width}"`;
  return `<span class="md-image"${attrs}>Image not loaded: ${md.utils.escapeHtml(label)}</span>`;
}

// Recognize a standalone img or picture, optionally inside an h1 with text.
// A template keeps the markup inert. Copy only text and the supported image fields.
// No node or raw HTML from the template enters the page.
function imageBlocks(state: StateCore): void {
  if (!state.env.filePreview) return;
  for (const [index, block] of state.tokens.entries()) {
    const open = state.tokens[index - 1], close = state.tokens[index + 1];
    if (block.type !== 'inline' || open?.type !== 'paragraph_open' || close?.type !== 'paragraph_close') continue;
    if (!/^<(?:img|picture|h1)\b/i.test(block.content) || !/<img\b/i.test(block.content)) continue;
    const template = document.createElement('template');
    template.innerHTML = block.content;
    const root = template.content.firstElementChild;
    if (!root || template.content.childNodes.length !== 1) continue;
    const container = root.localName === 'h1' ? root : template.content;
    const media = container.firstElementChild;
    if (!media || container.childElementCount !== 1) continue;
    const picture = media.localName === 'picture' ? media : null;
    const img = picture ? picture.querySelector(':scope > img') : media;
    if (img?.localName !== 'img' || !img.hasAttribute('src')) continue;
    let source = img.getAttribute('src') ?? '';
    if (picture) {
      const scheme = darkScheme() ? 'dark' : 'light';
      for (const choice of picture.querySelectorAll(':scope > source')) {
        const match = choice.getAttribute('media')?.match(/^\(prefers-color-scheme:\s*(dark|light)\)$/i);
        const path = choice.getAttribute('srcset');
        if (match?.[1]?.toLowerCase() === scheme && path && !/[,\s]/.test(path)) {
          source = path;
          break;
        }
      }
    }
    const width = img.getAttribute('width') ?? '';
    const label = imageLabel(source, img.getAttribute('alt') ?? '', /^[1-9]\d*$/.test(width) ? width : '');
    if (container === root) open.tag = close.tag = 'h1';
    block.type = 'html_inline';
    block.content = Array.from(container.childNodes, node => {
      if (node === media) return label;
      return node.nodeType === Node.TEXT_NODE ? md.utils.escapeHtml(node.textContent ?? '') : '';
    }).join('');
  }
}

md.core.ruler.before('inline', 'preview_image_blocks', imageBlocks);

function imagePath(file: string, source: string): string {
  let path: string;
  try {
    path = decodeURIComponent(source.trim().split(/[?#]/, 1)[0] ?? '');
  } catch {
    return '';
  }
  if (!path || path.startsWith('/') || /[:\\\x00-\x1f]/.test(path)) return '';
  const parts = file.split('/');
  parts.pop();
  for (const part of path.split('/')) {
    if (!part || part === '.') continue;
    if (part === '..') {
      if (!parts.pop()) return '';
    } else parts.push(part);
  }
  return parts.join('/');
}

// Read each path once, one at a time. Keep the label for missing or invalid images.
export async function previewMarkdown(body: HTMLElement, file: WorkspaceFile, read: (path: string) => Promise<FileSide | null>, signal: AbortSignal): Promise<void> {
  body.innerHTML = md.render(file.new.text ?? '', { filePreview: true });
  const urls = new Map<string, string>();
  for (const label of body.querySelectorAll<HTMLElement>('.md-image[data-src]')) {
    if (signal.aborted) return;
    const path = imagePath(file.path, label.dataset.src ?? '');
    if (!path) continue;
    if (!urls.has(path)) {
      const side = await read(path).catch(() => null);
      if (signal.aborted) return;
      urls.set(path, side && !side.symlink ? sideImage(path, side, true)?.url ?? '' : '');
    }
    const url = urls.get(path);
    if (!url) continue;
    const img = document.createElement('img');
    img.alt = label.dataset.alt ?? '';
    if (label.dataset.width) img.setAttribute('width', label.dataset.width);
    img.onerror = () => img.replaceWith(label);
    img.src = url;
    label.replaceWith(img);
  }
}

export function renderMarkdown(text: string, workspace = '', local = true, options: { progress?: boolean; streaming?: boolean } = {}): string {
  const env = { workspace, local, remoteFile: false, ...options };
  const html = md.render(text, env);
  if (!env.remoteFile) return html;
  return html + '<aside class="chat-note chat-file-note">HTML files open only on the host computer. Ask the agent for an HTML artifact to view it here.</aside>';
}

// Preview shows the current text of a Markdown file. It is not available for a deleted
// file, a binary file, a file above the size limit, or a symbolic link.
export function previewable(file: WorkspaceFile): boolean {
  return languageName(file.path) === 'markdown' && file.new.state === 'text' && !file.new.symlink;
}
