import { Fragment, render } from 'preact';
import { useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { ChatNav } from './chat-nav.js';
import { element, localPage } from './dom.js';
import { sideImage } from './diff-model.js';
import { chatImagePath, renderMarkdown } from './markdown.js';
import { readContextPrompts } from './context-prompts.js';
import { call, ConnectionError, errorMessage, retryLimit } from './protocol.js';
import type { ChatStep, ChatTurn, ChatTurns, SentMessage, ServerInfo } from './protocol.js';
import { foldLines, foldMinimum } from './sent-history.js';
import { ToolBadge } from './tool-cards.js';

// The chat view shows the turns of a chat session: each sent message, the steps of the
// CLI, and its reply. The server derives the turns from the recorded lines of the CLI. A read gives
// the latest turns that fit in one reply, and Earlier turns reads the turns before them.
// While a turn runs, the view checks for changed turns each second.
export class ChatView {
  private readonly nav: ChatNav;
  private session = '';
  private viewed = '';
  private readonly observer = new window.IntersectionObserver(entries => {
    if (entries.some(entry => entry.isIntersecting)) this.markViewed();
  });
  private readonly images = new window.IntersectionObserver(entries => {
    if (!this.session) return;
    for (const { target, isIntersecting } of entries) {
      if (!isIntersecting || !(target instanceof HTMLElement) || !this.root.contains(target)) continue;
      this.images.unobserve(target);
      const source = target.dataset.src;
      if (!source) continue;
      const path = chatImagePath(source, this.host.workspace(this.session));
      // Polls keep unchanged labels. Only a temporary connection failure needs another read.
      delete target.dataset.src;
      if (!path) continue;
      const { signal } = this.controller;
      const fallback = target.textContent;
      target.textContent = target.dataset.alt || path;
      this.imageReads = this.imageReads.then(() => this.loadImage(target, path, signal)).catch(error => {
        if (error instanceof ConnectionError && error.retryable && !signal.aborted) {
          setTimeout(() => {
            if (signal.aborted || !this.root.contains(target)) return;
            target.dataset.src = source;
            this.images.observe(target);
          }, retryLimit);
        }
      }).finally(() => {
        if (target.isConnected) target.textContent = fallback;
      });
    }
  });
  private imageReads = Promise.resolve();
  private controller = new AbortController();
  private pending: Promise<void> | undefined;
  private changedDuringRead = false;
  private problem = '';
  private earlierProblem = '';
  private timer: ReturnType<typeof setTimeout> | undefined;
  private pages = new ChatPages();
  // The read of earlier turns that runs now.
  private reading: Promise<boolean> | undefined;
  // The run of a turn to scroll to after the next render.
  private target = '';
  // The run whose details show, or an empty string.
  private details = '';
  // The keyboard and the editor resize the transcript without a new turn.
  private height = 0;
  private agent: ChatTurns['agent'];
  private deciding = new Set<string>();
  private decisionProblem = '';

  constructor(private readonly root: HTMLElement, private readonly host: {
    inputVisible?(): void;
    server(): ServerInfo | null;
    workspace(session: string): string;
    previewImage(session: string, path: string): void;
    openError(path: string, reason: string): void;
    agent?(state: ChatTurns['agent'], latest?: ChatTurn): void;
    // Tell whether the latest turn runs, after each read of the latest turns.
    running(running: boolean): void;
    // Open the choices of the next message.
    change(): void;
    // True when the view can change the choices of the next message.
    changeable(): boolean;
    // The label of a permission mode of a plugin, or undefined.
    permission(type: string, value: string): string | undefined;
    // The handoff prompt of the session, or '' when the view has none.
    handoffPrompt(): string;
  }) {
    this.nav = new ChatNav(root, {
      more: () => this.pages.more, earlier: () => this.readEarlier(),
      moved: () => { this.target = ''; },
    });
    window.addEventListener('focus', () => this.markViewed());
    document.addEventListener('visibilitychange', () => this.markViewed());
    new ResizeObserver(() => this.resize()).observe(root);
    root.addEventListener('click', event => {
      if (!this.session || !(event.target instanceof Element)) return;
      const link = event.target.closest<HTMLButtonElement>('.chat-reply button, .chat-progress button')?.dataset;
      if (link?.imagePath) return this.host.previewImage(this.session, link.imagePath);
      const path = link?.htmlPath;
      if (!path || !localPage()) return;
      const server = this.host.server();
      if (!server) return;
      void call(server, { operation: 'workspace-open', session: this.session, diff: { path } })
        .catch(error => this.host.openError(path, errorMessage(error)));
    });
    // A click outside the details or Escape closes them.
    document.addEventListener('click', event => {
      if (this.details && !(event.target instanceof Element && event.target.closest('.chat-details, .chat-info'))) this.showDetails('');
    });
    document.addEventListener('keydown', event => {
      if (event.key === 'Escape' && this.details) this.showDetails('');
    });
  }

  // Show the turns of a session. Another session clears the view first. The view reads
  // the turns again on refresh.
  show(session: string): void {
    if (session === this.session) return;
    this.hide();
    this.controller = new AbortController();
    this.session = session;
    messageTaps(this.root, this.controller.signal);
    const clock = setInterval(() => {
      for (const time of this.root.querySelectorAll<HTMLTimeElement>('.chat-sent time')) {
        const label = sentTime(time.dateTime);
        if (time.textContent !== label) time.textContent = label;
      }
    }, 30000);
    this.controller.signal.addEventListener('abort', () => clearInterval(clock));
    this.height = this.root.clientHeight;
    this.problem = this.earlierProblem = '';
    this.target = '';
    this.pages = new ChatPages();
    this.reading = undefined;
    this.details = '';
    render(null, this.root);
    void this.refresh();
  }

  // A background refresh or a view scrolled to an earlier turn does not count.
  private latestResult(): Element | null {
    return this.root.querySelector('.chat-turn:last-of-type > :is(.chat-reply, .chat-output, .chat-end)');
  }

  private markViewed(): void {
    const server = this.host.server(), turn = this.pages.turns.at(-1);
    if (!turn?.ended) this.host.inputVisible?.();
    if (!server || !this.session || !turn?.ended || this.viewed === turn.run ||
        document.visibilityState !== 'visible' || !document.hasFocus()) return;
    const rect = this.latestResult()?.getBoundingClientRect(), pane = this.root.getBoundingClientRect();
    if (!rect || !rect.width || rect.bottom <= pane.top || rect.top >= pane.bottom) return;
    this.viewed = turn.run;
    void call(server, { operation: 'chat-viewed', session: this.session, run: turn.run }).catch(() => {
      if (this.viewed === turn.run) this.viewed = '';
    });
  }

  get current(): ChatTurn | undefined {
    const last = this.pages.turns.at(-1);
    return this.session && last && !last.ended ? last : undefined;
  }

  hide(): void {
    this.nav.hide();
    this.observer.disconnect();
    this.images.disconnect();
    this.imageReads = Promise.resolve();
    this.viewed = '';
    this.session = '';
    this.agent = undefined;
    this.host.agent?.(undefined);
    this.decisionProblem = '';
    this.controller.abort();
    this.pending = undefined;
    this.changedDuringRead = false;
    clearTimeout(this.timer);
  }

  // Read one file at a time. A streaming reply can replace its labels during a read.
  private async loadImage(label: HTMLElement, path: string, signal: AbortSignal): Promise<void> {
    const server = this.host.server();
    if (!server || signal.aborted || !this.root.contains(label)) return;
    const file = await call(server, {
      operation: 'workspace-file', session: this.session, diff: { path },
    }, signal);
    if (file.new.symlink || signal.aborted || !this.root.contains(label)) return;
    const image = sideImage(path, file.new, true);
    if (!image) return;
    const img = document.createElement('img');
    img.alt = label.dataset.alt || path;
    img.src = image.url;
    await img.decode();
    if (signal.aborted || !this.root.contains(label)) return;
    // A viewBox alone gives an SVG no intrinsic width inside a shrink-to-fit button.
    // Scale the button with the image at the 320px height limit in style.css.
    if (image.format === 'SVG') {
      const scale = Math.min(1, 320 / img.naturalHeight);
      img.width = Math.max(1, Math.round(img.naturalWidth * scale));
    }
    const follow = !this.target && this.root.scrollTop + this.root.clientHeight >= this.root.scrollHeight - 40;
    // Preserve the destination of a Markdown link around an image.
    if (label.closest('a, button')) label.replaceWith(img);
    else {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'chat-image';
      button.dataset.imagePath = path;
      button.title = path;
      button.append(img);
      label.replaceWith(button);
    }
    if (follow) this.nav.scrollTo(this.root.scrollHeight);
  }

  // A status change can arrive after the server took the snapshot for a pending read.
  changed(): void {
    if (this.pending) this.changedDuringRead = true;
    else void this.refresh();
  }

  refresh(): Promise<void> {
    const server = this.host.server();
    if (!server || !this.session) return Promise.resolve();
    this.pending ??= this.readLatest(server, this.controller.signal);
    return this.pending;
  }

  private async readLatest(server: ServerInfo, signal: AbortSignal): Promise<void> {
    clearTimeout(this.timer);
    this.changedDuringRead = false;
    // A receipt can arrive after the last recorded CLI event.
    const since = this.current?.message?.confirmed === false ? Math.max(0, this.pages.through - 1) : this.pages.through;
    let page: ChatTurns;
    try {
      page = await call(server, { operation: 'chat-turns', session: this.session, ...(since && { since }) }, signal);
    } catch (error) {
      if (signal.aborted) return;
      this.problem = errorMessage(error);
      this.renderLatest();
      if (error instanceof ConnectionError && error.retryable) {
        this.timer = setTimeout(() => void this.refresh(), retryLimit);
      }
      return;
    } finally {
      if (!signal.aborted) this.pending = undefined;
    }
    if (signal.aborted) return;
    this.problem = '';
    this.pages.latest(page);
    this.agent = page.agent;
    this.host.agent?.(this.agent, this.pages.turns.at(-1));
    this.renderLatest();
    if (this.changedDuringRead) return this.refresh();
  }

  // Test the old viewport before following a shrinking view. A reader above
  // the end keeps the same top line. A hidden tab has no height.
  private resize(): void {
    const height = this.root.clientHeight;
    if (!this.session || !height) return;
    if (!this.target && height < this.height && this.root.scrollTop + this.height >= this.root.scrollHeight - 40) {
      this.nav.scrollTo(this.root.scrollHeight);
    }
    this.height = height;
    this.positionDetails();
  }

  private renderLatest(): void {
    this.resize();
    const bottom = this.root.scrollHeight - this.root.clientHeight;
    const follow = !this.target && this.root.scrollTop >= bottom - 40;
    this.render();
    if (!this.problem && !this.changedDuringRead) {
      const running = !!this.current;
      if (running || this.agent) this.timer = setTimeout(() => void this.refresh(), running ? 1000 : 5000);
      this.host.running(running);
    }
    this.height = this.root.clientHeight;
    // A status change can resize the editor during the render.
    if (follow && this.root.scrollHeight - this.root.clientHeight !== bottom) this.nav.scrollTo(this.root.scrollHeight);
    this.reach();
  }

  // Scroll to the turn of a run. The view reads earlier turns until it has that turn.
  async reveal(session: string, run: string): Promise<void> {
    this.show(session);
    this.target = run;
    if (!this.reach()) await this.refresh();
    while (this.target === run && this.session === session && !this.reach() && this.pages.more) {
      if (!await this.readEarlier()) return;
    }
  }

  // Read the turns before the first turn that the view has. A second call during a read
  // waits for that read. The view keeps the turns that it shows in place. Return false
  // after a failure.
  private readEarlier(): Promise<boolean> {
    const { signal } = this.controller;
    this.reading ??= this.readPage(signal).finally(() => { if (!signal.aborted) this.reading = undefined; });
    return this.reading;
  }

  private async readPage(signal: AbortSignal): Promise<boolean> {
    const server = this.host.server(), session = this.session, first = this.pages.turns[0];
    if (!server || !first) return false;
    let page: ChatTurns;
    try {
      page = await call(server, { operation: 'chat-turns', session, run: first.run }, signal);
    } catch (error) {
      if (!signal.aborted) {
        this.earlierProblem = errorMessage(error);
        this.render();
      }
      return false;
    }
    if (signal.aborted) return false;
    this.earlierProblem = '';
    this.pages.earlier(page, first.number);
    // Measure the same turn after the prepend. The browser can also adjust the scroll position.
    const anchor = this.target ? null : this.root.querySelector('[data-turn]');
    const top = anchor?.getBoundingClientRect().top ?? 0;
    this.render();
    if (anchor?.isConnected) this.nav.scrollTo(this.root.scrollTop + anchor.getBoundingClientRect().top - top);
    this.reach();
    return true;
  }

  // Scroll to the target turn when the view shows it.
  private reach(): boolean {
    if (!this.target) return true;
    const node = [...this.root.querySelectorAll<HTMLElement>('[data-turn]')].find(item => item.dataset.turn === this.target);
    if (!node) return false;
    this.target = '';
    this.root.querySelector('.search-target')?.classList.remove('search-target');
    node.classList.add('search-target');
    node.scrollIntoView({ block: 'start' });
    return true;
  }

  // Local changes to the handoff or controls need no server read.
  redraw(): void {
    if (this.session && this.pages.turns.length) this.render();
  }

  private showDetails(run: string): void {
    this.details = run;
    this.render();
  }

  // Keep the transcript in place, even when neither side fits the whole panel.
  private positionDetails(): void {
    if (!this.details) return;
    const panel = this.root.querySelector<HTMLElement>('.chat-details:not([hidden])');
    if (!panel) return;
    const pane = this.root.getBoundingClientRect();
    const button = panel.previousElementSibling!.getBoundingClientRect();
    const above = button.top - pane.top - 8;
    const below = pane.bottom - button.bottom - 8;
    const up = below < panel.scrollHeight + 2 && above > below;
    panel.classList.toggle('above', up);
    panel.style.maxHeight = Math.max(0, up ? above : below) + 'px';
  }

  private async decide(run: string, request: string, allow: boolean): Promise<void> {
    const server = this.host.server(), { signal } = this.controller;
    if (!server || this.deciding.has(request)) return;
    this.deciding.add(request);
    this.decisionProblem = '';
    this.render();
    try {
      await call(server, { operation: 'chat-permission', session: this.session, run, request, allow }, signal);
    } catch (error) {
      if (!signal.aborted) this.decisionProblem = errorMessage(error);
    } finally {
      if (!signal.aborted) this.changed();
      this.deciding.delete(request);
    }
  }

  private render(): void {
    const { turns, more } = this.pages;
    const workspace = this.host.workspace(this.session);
    const handoff = this.host.handoffPrompt();
    render(<div class="chat-turns" ref={this.nav.watch}>
      {more && <button type="button" class="chat-earlier" onClick={() => void this.readEarlier()}>Earlier turns</button>}
      {this.earlierProblem && <p class="chat-problem">Cannot read earlier turns. {this.earlierProblem}</p>}
      {turns.map((turn, i) => {
        const previous = turns[i - 1];
        const switched = previous && (previous.toolId || previous.tool) !== (turn.toolId || turn.tool);
        const prompt = handoff && turn.message?.text.startsWith(handoff) ? handoff : undefined;
        const value = turn.choices?.permission ?? '';
        const permission = value && (this.host.permission(turn.toolType ?? '', value) ?? value);
        const open = this.details === turn.run;
        // Only trailing text is still the reply. A follow-up or a tool can
        // leave an unfinished Codex message earlier in the timeline.
        const last = turn.steps.at(-1);
        const tail = last?.kind === 'text' && last.name === 'Usage' ? turn.steps.at(-2) : last;
        const partial = tail?.kind === 'text' && tail.name === 'Partial' ? tail : undefined;
        const requests = !turn.ended && this.agent?.run === turn.run ? this.agent.requests : [];
        return <Fragment key={turn.run}>
          {switched && <ToolSwitch turn={turn} prompt={prompt} />}
          <article class="chat-turn" data-turn={turn.run}>
            {turn.message && <Message message={turn.message} prompt={prompt} session={this.session} server={this.host.server()} />}
            <Timeline turn={turn} partial={partial} session={this.session} server={this.host.server()}
              workspace={workspace} tail={tail} />
            {requests.map(req => <div key={req.id} class="chat-permission" role="group" aria-label="Permission request">
              <strong>{req.title || 'Permission request'}</strong>
              <PermissionInput input={req.input} />
              <div>
                <button disabled={this.deciding.has(req.id)} onClick={() => void this.decide(turn.run, req.id, false)}>Deny</button>
                {req.allow && <button class="primary" disabled={this.deciding.has(req.id)} onClick={() => void this.decide(turn.run, req.id, true)}>{req.forTurn ? 'Allow for this turn' : 'Allow once'}</button>}
              </div>
            </div>)}
            {partial?.text && !turn.result && <AgentText workspace={workspace} text={partial.text} streaming={!turn.ended} />}
            {!turn.ended && !turn.result && !this.problem && <CodexActivity turn={turn} waiting={requests.length > 0} />}
            {turn.result && turn.reply && <AgentText workspace={workspace} text={turn.reply} error={!!turn.replyError} />}
            {turn.problem && <pre class="chat-output">{turn.problem}</pre>}
            {turn.denials.length > 0 && <div class="chat-note chat-denied">
              <strong>Denied actions </strong><span>{turn.denials.join(', ')}</span>
              {i === turns.length - 1 && this.host.changeable() &&
                <button type="button" class="link-button" onClick={() => this.host.change()}>Change permissions</button>}
            </div>}
            {turn.ended && <TurnEnd turn={turn} />}
            {turn.ended && <Details turn={turn} permission={permission} open={open} toggle={() => this.showDetails(open ? '' : turn.run)} />}
          </article>
        </Fragment>;
      })}
      {this.decisionProblem && <p class="chat-problem" role="alert">{this.decisionProblem}</p>}
      {this.problem && <p class="chat-problem">Cannot read the chat. {this.problem}</p>}
    </div>, this.root);
    this.nav.update();
    this.positionDetails();
    this.observer.disconnect();
    this.images.disconnect();
    for (const label of this.root.querySelectorAll('.md-image[data-src]')) this.images.observe(label);
    const latest = turns.at(-1);
    for (const prompt of this.root.querySelectorAll('.chat-permission')) this.observer.observe(prompt);
    if (latest?.ended && latest.run !== this.viewed) {
      const result = this.latestResult();
      if (result) this.observer.observe(result);
    }
  }
}

// Keep the full protocol request under Tool request. Show the proposed
// command or patch first, with the reason and any additional access.
function codexApproval(params: Record<string, unknown>): string {
  const { command, changes, reason, ...rest } = params;
  const lines: string[] = [];
  if (typeof command === 'string') lines.push(command);
  if (Array.isArray(changes)) {
    for (const file of changes) {
      const move = file.kind.move_path ? ` → ${file.kind.move_path}` : '';
      lines.push(`${file.kind.type} ${file.path}${move}\n${file.diff ?? ''}`);
    }
  }
  if (typeof reason === 'string' && reason) lines.push(reason);
  for (const key of ['threadId', 'turnId', 'itemId', 'approvalId', 'startedAtMs', 'commandActions',
    'availableDecisions', 'proposedExecpolicyAmendment', 'proposedNetworkPolicyAmendments']) delete rest[key];
  for (const [key, value] of Object.entries(rest)) {
    if (value != null) lines.push(`${key} = ${JSON.stringify(value, null, 2)}`);
  }
  return lines.join('\n\n');
}

function PermissionInput({ input }: { input: string }) {
  let args: unknown;
  try {
    const tool = JSON.parse(input);
    args = tool.method?.endsWith('/requestApproval') && tool.params
      ? codexApproval(tool.params) : tool.rawInput ?? tool.args ?? tool.input;
    if (args != null && typeof args !== 'string') args = JSON.stringify(args, null, 2);
  } catch { return <pre>{input}</pre>; }
  if (typeof args !== 'string' || !args) return <pre>{input}</pre>;
  return <>
    <pre>{args}</pre>
    <details><summary>Tool request</summary><pre>{input}</pre></details>
  </>;
}

function AgentText({ text, progress = false, streaming = false, error, workspace }: {
  text: string; progress?: boolean; streaming?: boolean; error?: boolean; workspace: string;
}) {
  // Only the Markdown renderer supplies HTML. A poll can repeat a long reply.
  const html = useMemo(() => renderMarkdown(text, workspace, localPage(), { progress, streaming }), [text, workspace, progress, streaming]);
  const reply = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (progress) return;
    for (const code of reply.current!.querySelectorAll('pre > code')) {
      if (!code.textContent) continue;
      const button = document.createElement('button');
      // Omit the final line ending of the Markdown block. Keep other whitespace.
      setupCopy(button, 'block', () => code.textContent!.replace(/\n$/, ''));
      code.after(button);
    }
  }, [html, progress]);
  const style = progress ? 'chat-progress' : error ? 'chat-reply chat-reply-error' : 'chat-reply';
  return <div ref={reply} class={`${style} markdown-body`}
    dangerouslySetInnerHTML={{ __html: html }} />;
}

function setupCopy(button: HTMLButtonElement, kind: 'block' | 'message', text: () => string) {
  const label = `Copy ${kind}`;
  button.type = 'button';
  button.className = 'chat-copy';
  button.setAttribute('aria-label', label);
  button.dataset.tip = label;
  button.innerHTML = `<svg viewBox="0 0 20 20" aria-hidden="true">
    <g><rect x="7" y="7" width="10" height="10" rx="2"/><path d="M13 5V4a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v7a2 2 0 0 0 2 2h1"/></g>
    <path d="m3 10 5 5 9-10"/>
  </svg><span class="sr-only" role="status"></span>`;
  const status = button.querySelector('span')!;
  let timer: number;
  button.onclick = async () => {
    try {
      await window.navigator.clipboard.writeText(text());
      status.textContent = 'Copied';
      button.classList.add('copied');
    } catch {
      status.textContent = `Cannot copy ${kind}`;
      button.classList.remove('copied');
    }
    button.dataset.tip = status.textContent;
    button.classList.add('tip-open');
    window.clearTimeout(timer);
    timer = window.setTimeout(() => {
      button.classList.remove('tip-open', 'copied');
      button.dataset.tip = label;
      status.textContent = '';
    }, 1500);
  };
}

function CodexActivity({ turn, waiting }: { turn: ChatTurn; waiting: boolean }) {
  const quiet = Date.now() - Date.parse(turn.lastUpdate ?? '');
  const timer = !waiting && quiet >= 30000;
  if (!turn.retry && !turn.reviewing && !timer) return null;
  return <div class="chat-activity">
    {turn.retry && <div role="status">{turn.retry}</div>}
    {turn.reviewing && <div role="status">Codex is reviewing an action for approval</div>}
    {timer && <div role="timer">No update from Codex for {seconds(Math.floor(quiet / 1000) * 1000)}</div>}
  </div>;
}

function TurnEnd({ turn }: { turn: ChatTurn }) {
  if (turn.status === 'stopped') return <div class="chat-note chat-end chat-stopped">Stopped</div>;
  if (turn.result) return null;
  const failed = turn.status === 'failed';
  const reason = failed ? 'Turn failed.' : turn.status === 'interrupted' ? 'Turn interrupted.' : 'No result recorded.';
  return <div class={`chat-note chat-end ${failed ? 'chat-failed' : 'chat-incomplete'}`}>
    {reason} Check the output and file changes before retrying.
  </div>;
}

// Leave scrolling and text selection to the browser. Only a short tap toggles the controls.
function messageTaps(root: HTMLElement, signal: AbortSignal) {
  const nav = element('chat-nav', HTMLElement);
  const working = element('chat-working', HTMLElement);
  const tapDistance = 10;
  let touchTop: number | undefined;
  let open: HTMLElement | null = null;
  let hoverTarget: HTMLElement | null = null;
  let hoverTimer: ReturnType<typeof setTimeout> | undefined;
  const place = () => {
    if (!open?.isConnected) return;
    const controls = open.querySelector<HTMLElement>('.chat-sent')!;
    const view = root.getBoundingClientRect(), box = open.getBoundingClientRect();
    const tab = nav.getBoundingClientRect(), stop = working.getBoundingClientRect();
    const height = controls.offsetHeight;
    // Reserve the space above Stop and above a horizontal navigation bar
    // that leaves too little room for the controls on its left.
    let bottom = view.bottom;
    if (stop.height && stop.top < bottom) bottom = stop.top - 4;
    const fitsBeside = tab.left - view.left >= controls.offsetWidth + 6;
    if (tab.width && !fitsBeside) bottom = Math.min(bottom, tab.top - 6);
    // A tall message can extend beyond both edges of the visible chat.
    const below = box.bottom + 6;
    const above = box.top - height - 6;
    const top = below + height <= bottom ? below : above >= view.top ? above : Math.max(view.top, bottom - height - 4);
    const beside = tab.width && fitsBeside && top + height + tapDistance > tab.top && top - tapDistance < tab.bottom;
    controls.style.right = beside ? `${Math.max(0, box.right - tab.left + 6)}px` : '';
    controls.style.setProperty('--sent-top', `${top - box.top}px`);
  };
  const resize = new ResizeObserver(place);
  signal.addEventListener('abort', () => resize.disconnect());
  const show = (message: HTMLElement | null, tapTop?: number) => {
    clearTimeout(hoverTimer);
    hoverTarget = message;
    touchTop = tapTop;
    if (open !== message) {
      resize.disconnect();
      open?.removeAttribute('data-revealed');
      open = message;
      if (open) {
        open.setAttribute('data-revealed', '');
        for (const target of [root, nav, working, open, open.querySelector('.chat-sent')!]) resize.observe(target);
      }
    }
    place();
  };
  const focused = () => {
    const button = document.activeElement;
    return button?.matches('.chat-sent button:focus-visible') ? button.closest<HTMLElement>('.chat-user') : null;
  };
  // Ignore a quick pass over a message. Allow time to reach the floating button.
  const hover = (message: HTMLElement | null) => {
    if (message === hoverTarget) return;
    clearTimeout(hoverTimer);
    hoverTarget = message;
    if (message !== open) hoverTimer = setTimeout(() => show(message ?? focused()), message ? 150 : 200);
  };
  signal.addEventListener('abort', () => clearTimeout(hoverTimer));
  const user = (target: EventTarget | null) => target instanceof Element ? target.closest<HTMLElement>('.chat-user') : null;
  let press: { bubble: Element; start: PointerEvent; top: number; wasOpen: boolean; timer: number } | undefined;
  const cancel = () => {
    if (!press) return;
    press.bubble.removeAttribute('data-pressed');
    window.clearTimeout(press.timer);
    press = undefined;
  };
  signal.addEventListener('abort', cancel);
  root.addEventListener('scroll', () => {
    // A tap can shift the transcript by a few pixels. Measure from the start
    // of the tap so a slow scroll still dismisses the controls.
    const top = press?.top ?? touchTop;
    if (top !== undefined && Math.abs(root.scrollTop - top) <= tapDistance) return;
    cancel();
    // Tab can scroll the focused button into view after focusin. Measure it again.
    show(focused());
  }, { signal });
  root.addEventListener('focusin', event => {
    if (event.target instanceof Element && event.target.matches('.chat-sent button:focus-visible')) show(user(event.target));
  }, { signal });
  root.addEventListener('focusout', event => {
    if (event.target instanceof Element && open?.contains(event.target) && event.target.closest('.chat-sent')) show(null);
  }, { signal });
  root.addEventListener('pointerleave', event => {
    if (event.pointerType === 'mouse') hover(null);
  }, { signal });
  document.addEventListener('pointerdown', event => {
    cancel();
    const target = event.target;
    if (!(target instanceof Element)) return;
    if (!open?.contains(target) || target.closest('.chat-fold, details')) show(null);
    if (!event.isPrimary || (event.pointerType !== 'touch' && event.pointerType !== 'pen') || target.closest('button, details')) return;
    const bubble = target.closest('.chat-bubble');
    if (!bubble || !root.contains(bubble)) return;
    bubble.setAttribute('data-pressed', '');
    // A pen can blur the copy button before pointerup.
    press = { bubble, start: event, top: root.scrollTop, wasOpen: open === user(bubble), timer: window.setTimeout(cancel, 450) };
  }, { signal });
  root.addEventListener('pointermove', event => {
    if (event.pointerType === 'mouse') hover(user(event.target));
    if (!press) return;
    const { start } = press;
    if (Math.hypot(event.clientX - start.clientX, event.clientY - start.clientY) > tapDistance) cancel();
  }, { signal });
  root.addEventListener('pointercancel', cancel, { signal });
  root.addEventListener('pointerup', event => {
    if (!press || event.pointerId !== press.start.pointerId) return;
    const { bubble, top, wasOpen } = press;
    cancel();
    if (window.getSelection()?.isCollapsed !== false) {
      const message = user(bubble);
      if (wasOpen || open === message) show(null);
      else show(message, top);
    }
  }, { signal });
}

const relativeTime = new Intl.RelativeTimeFormat('en');

function sentTime(created: string): string {
  const minutes = Math.floor((Date.now() - Date.parse(created)) / 60000);
  if (!Number.isFinite(minutes)) return '';
  if (minutes < 1) return 'just now';
  if (minutes < 60) return relativeTime.format(-minutes, 'minute');
  if (minutes < 1440) return relativeTime.format(-Math.floor(minutes / 60), 'hour');
  return relativeTime.format(-Math.floor(minutes / 1440), 'day');
}

function Message({ message, prompt, server, session }: {
  message: SentMessage; prompt: string | undefined; server: ServerInfo | null; session: string;
}) {
  const rest = prompt ? message.text.slice(prompt.length).replace(/^\n+/, '') : message.text;
  const { search, operation, rest: text } = readContextPrompts(rest, server, session);
  const copy = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    if (copy.current) setupCopy(copy.current, 'message', () => text);
  }, [text]);
  return <div class="chat-user">
    <div class="chat-bubble">
      {!message.confirmed && <span class="badge unconfirmed"
        title="bbflow did not get a receipt for this message. Check the output and file changes before sending again.">Not confirmed</span>}
      {prompt && <details class="chat-handoff"><summary>Handoff prompt</summary><div>{prompt}</div></details>}
      {search && <details class="chat-handoff"><summary>Search prompt</summary><div>{search.prompt}</div></details>}
      {operation && <details class="chat-handoff"><summary>Operation prompt</summary><div>{operation}</div></details>}
      {text && <MessageText text={text} />}
      {message.attachments.map(file => <div key={file.id} class="chat-file">{file.name}</div>)}
    </div>
    <div class="chat-sent">
      <time dateTime={message.created}>{sentTime(message.created)}</time>
      {text && <button ref={copy} />}
    </div>
  </div>;
}

function MessageText({ text }: { text: string }) {
  const content = useRef<HTMLDivElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const [expanded, setExpanded] = useState(false);
  useLayoutEffect(() => {
    const node = content.current!, button = toggle.current!;
    // Set the initial height before ChatView positions the transcript. Count
    // wrapped lines again when the pane changes width.
    const measure = () => {
      // Keep the fold while the pane is hidden so showing it preserves the scroll position.
      const height = node.scrollHeight;
      if (!height) return;
      const line = parseFloat(getComputedStyle(node).lineHeight) || 20;
      button.hidden = Math.round(height / line) < foldLines + foldMinimum;
      const folded = !button.hidden && !expanded;
      node.classList.toggle('folded', folded);
      node.style.maxHeight = folded ? `${foldLines}lh` : '';
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, [text, expanded]);
  const toggleText = () => {
    setExpanded(!expanded);
    if (expanded) window.requestAnimationFrame(() => {
      content.current?.closest('.chat-user')?.scrollIntoView({ block: 'nearest' });
    });
  };
  return <>
    <div ref={content} class="chat-text">{text}</div>
    <button ref={toggle} type="button" class="chat-fold" hidden aria-expanded={expanded} onClick={toggleText}>
      <Chevron />{expanded ? 'Collapse' : 'Expand'}
    </button>
  </>;
}

// A result can repeat the last agent message even when other steps follow it.
function repeatedReply(turn: ChatTurn): ChatStep | undefined {
  if (!turn.result) return;
  for (let i = turn.steps.length - 1; i >= 0; i--) {
    const step = turn.steps[i]!;
    if (step.message) return;
    if (step.kind === 'text' && !step.name) return step.text === turn.reply.trim() ? step : undefined;
  }
}

function Timeline({ turn, partial, session, server, workspace, tail }: {
  turn: ChatTurn; partial: ChatStep | undefined; session: string; server: ServerInfo | null;
  workspace: string; tail: ChatStep | undefined;
}) {
  // A large turn can lose its first steps between reads. Keep the key of a
  // group if any of its steps remain, even when its first step is gone.
  const previous = useRef(new Map<number, number>());
  const keys = new Map<number, number>();
  const offset = turn.omitted ?? 0;
  const repeated = repeatedReply(turn);
  const items = [];
  for (let i = 0; i < turn.steps.length;) {
    const step = turn.steps[i]!;
    const index = offset + i;
    if (step.kind === 'text') {
      if (step.message) items.push(<Message key={index} message={step.message} session={session} server={server} prompt={undefined} />);
      else if (step !== repeated && step !== partial && step.name !== 'Usage') {
        // Codex can keep adding text to a partial message before a follow-up.
        const streaming = !turn.ended && !turn.result && (step === tail || step.name === 'Partial');
        items.push(<Progress key={index} step={step} workspace={workspace} streaming={streaming} />);
      }
      i++;
      continue;
    }
    const key = previous.current.get(index) ?? index;
    const start = i;
    while (i < turn.steps.length && turn.steps[i]!.kind !== 'text') {
      keys.set(offset + i, key);
      i++;
    }
    items.push(<Work key={key} steps={turn.steps.slice(start, i)} index={index} live={!turn.ended} />);
  }
  previous.current = keys;
  return <>
    {offset > 0 && <div class="chat-note chat-omitted">{offset} earlier {offset === 1 ? 'step is' : 'steps are'} not shown.</div>}
    {items}
  </>;
}

function Progress({ step, workspace, streaming }: { step: ChatStep; workspace: string; streaming: boolean }) {
  if (step.name === 'Plan') return <div class="chat-plan"><strong>Plan</strong>{step.text}</div>;
  if (step.input && step.output) {
    const url = `data:${step.input};base64,${step.output}`;
    if (step.name === 'image' && /^image\/(png|jpeg|webp|gif)$/.test(step.input)) return <img class="chat-media" src={url} alt="Agent output" />;
    if (step.name === 'audio' && /^audio\/(wav|mpeg|ogg|mp4|webm)$/.test(step.input)) return <audio class="chat-media" controls preload="none" src={url} />;
  }
  return step.text ? <AgentText text={step.text} workspace={workspace} streaming={streaming} progress /> : null;
}

function Work({ steps, index, live }: { steps: ChatStep[]; index: number; live: boolean }) {
  const [open, setOpen] = useState(false);
  const tools = steps.filter(step => step.kind === 'tool');
  const running = live && tools.some(step => !step.done);
  return <div class="chat-work">
    <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>
      <Chevron /><span>{workText(tools)}</span>
    </button>
    <div class="chat-steps" hidden={!open && !running}>
      {steps.map((step, i) => <Step key={index + i} step={step} live={live}
        hidden={!open && !(live && step.kind === 'tool' && !step.done)} />)}
    </div>
  </div>;
}

function Step({ step, live, hidden }: { step: ChatStep; live: boolean; hidden: boolean }) {
  if (step.kind === 'thinking') return <div class="chat-step chat-step-thinking" hidden={hidden}>
    <span class="chat-step-mark">✻</span>
    <span class="chat-step-text">{step.text}</span>
  </div>;
  const time = live || step.done ? callTime(step, Date.now()) : null;
  const row = <>
    <span class={step.error ? 'chat-step-mark chat-step-error' : 'chat-step-mark'}>
      {step.done ? (step.error ? '⊘' : '✓') : live ? <span class="chat-spinner" /> : '…'}
    </span>
    <strong class="chat-step-name">{step.name}</strong>
    <code class="chat-step-input">{step.input}</code>
    <span class={`chat-time${time?.long ? ' chat-time-long' : ''}${time && !step.done ? ' chat-time-running' : ''}`}>{time?.text}</span>
    {step.done || step.output || step.text ? <Chevron /> : <span />}
  </>;
  if (!step.done && !step.output && !step.text) return <div class="chat-step chat-step-tool" hidden={hidden}><div class="chat-step-row">{row}</div></div>;
  return <details class="chat-step chat-step-tool" hidden={hidden}>
    <summary class="chat-step-row">{row}</summary>
    {step.text && <details class="chat-args"><summary>Arguments</summary><pre class="chat-step-output">{step.text}</pre></details>}
    <pre class="chat-step-output">{step.output?.includes('[diff ') ? step.output.split('\n').map((line, n) =>
      <span key={n} class={line.startsWith('+') && !line.startsWith('+++ ') ? 'chat-added' : line.startsWith('-') && !line.startsWith('--- ') ? 'chat-removed' : ''}>{line}{'\n'}</span>) : step.output || '(empty)'}</pre>
  </details>;
}

function ToolSwitch({ turn, prompt }: { turn: ChatTurn; prompt: string | undefined }) {
  return <div class="chat-switch"><span>
    <ToolBadge name={turn.tool} type={turn.toolType || turn.tool} />
    <strong>{turn.tool}</strong>
    <span>{prompt ? '· new session with the handoff prompt' : '· new session'}</span>
  </span></div>;
}

const exactTokens = new Intl.NumberFormat('en');
const compactTokens = new Intl.NumberFormat('en', { notation: 'compact', maximumFractionDigits: 1 });

function tokenCount(value: string, scope: 'turn' | 'context') {
  const count = compactTokens.format(Number(value)).replace('K', 'k');
  return { count, description: `${count} ${scope} ${value === '1' ? 'token' : 'tokens'}` };
}

// The server puts ACP counts in the summary and print mode counts in the breakdown.
function usageDetails(step?: ChatStep) {
  let threadCost = '';
  const rows: [string, string, boolean?][] = [];
  let cost = '';
  let thread = '';
  let tokens: ReturnType<typeof tokenCount> | undefined;
  if (!step) return { rows, tokens };
  const summary = step.text?.replace(/ \((\d+) input, (\d+) output\)/, ' · $1 input · $2 output');
  for (const part of [summary, step.output].filter(Boolean).join(' · ').split(' · ')) {
    const total = /^(\d+)( thread)? tokens$/.exec(part);
    const context = /^(\d+) of (\d+) context tokens$/.exec(part);
    const count = /^(\d+) (input|output|cache read|cache write|reasoning)$/.exec(part);
    if (total?.[2]) {
      thread = exactTokens.format(Number(total[1]));
    } else if (total) {
      tokens = tokenCount(total[1]!, 'turn');
      rows.push(['Turn tokens', exactTokens.format(Number(total[1]))]);
    } else if (context) {
      tokens ??= tokenCount(context[1]!, 'context');
      rows.push(['Context tokens', `${exactTokens.format(Number(context[1]))} of ${exactTokens.format(Number(context[2]))}`]);
    } else if (count) {
      const name = count[2]!;
      rows.push([name.charAt(0).toUpperCase() + name.slice(1), exactTokens.format(Number(count[1]))]);
    } else if (part.startsWith('thread cost $')) {
      threadCost = part.slice('thread cost '.length);
    } else if (part.startsWith('$')) {
      cost = part;
    } else if (part) {
      rows.push(['Usage', part]);
    }
  }
  if (cost) rows.push(['Cost', cost]);
  if (thread) {
    const row: [string, string, boolean] = ['Thread tokens', thread, true];
    if (tokens) rows.push(row);
    else rows.unshift(row);
  }
  if (threadCost) rows.push(['Thread cost', threadCost, !thread]);
  return { rows, tokens };
}

function Details({ turn, permission, open, toggle }: { turn: ChatTurn; permission: string; open: boolean; toggle(): void }) {
  const all = [
    ['Tool', turn.tool], ['Model', turn.choices?.model], ['Thinking effort', turn.choices?.effort],
    ['Permissions', permission], ['Time', turn.durationMs ? seconds(turn.durationMs) : ''],
  ];
  const rows = all.filter(([, value]) => value);
  const { rows: usage, tokens } = usageDetails(turn.steps.find(step => step.kind === 'text' && step.name === 'Usage'));
  if (!rows.length && !usage.length) return null;
  return <div class="chat-meta">
    <button type="button" class="chat-info" aria-label="Details" aria-description={tokens?.description} aria-expanded={open} onClick={toggle}>
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <path d="M3 18a10 10 0 1 1 18 0M12 14l5-6M5 13h1M8 8l-1-1M12 6V5M18 13h1" /><circle cx="12" cy="14" r="1" />
      </svg>
      {tokens?.count}
    </button>
    <dl class="chat-details" hidden={!open}>
      {rows.map(([name, value]) => <Fragment key={name}><dt>{name}</dt><dd>{value}</dd></Fragment>)}
      {usage.map(([name, value, divider], i) => <Fragment key={name}>
        <dt class={i === 0 || divider ? 'chat-total' : ''}>{name}</dt><dd>{value}</dd>
      </Fragment>)}
    </dl>
  </div>;
}

function Chevron() {
  return <span class="chat-chevron"><svg viewBox="0 0 16 16" aria-hidden="true"><path d="M6 3.5L10.5 8 6 12.5" /></svg></span>;
}

// ChatPages joins the pages of chat-turns into one list of turns in start order. turns
// has no gap, and more tells that turns exist before the first of them.
export class ChatPages {
  turns: ChatTurn[] = [];
  more = false;
  through = 0;

  // Apply the latest page. The turns before it stay when they reach it. After a gap, the
  // list starts again with the page.
  latest(page: ChatTurns): void {
    if (this.through && !page.turns.length) return;
    this.through = page.through;
    const first = page.turns[0];
    const kept = first ? this.turns.filter(turn => turn.number < first.number) : [];
    // If the final update of a running turn fell outside the page, fetch it
    // through Earlier turns instead of keeping a stale running turn.
    const previous = kept.at(-1);
    if (!first || (previous && (!previous.ended || previous.number !== first.number - 1))) {
      this.turns = page.turns;
      this.more = page.more;
      return;
    }
    if (!kept.length) this.more = page.more;
    this.turns = [...kept, ...page.turns];
  }

  // Apply a page of the turns before the turn with the number before. A page that does
  // not end just before the first turn of the list is out of date.
  earlier(page: ChatTurns, before: number): void {
    const last = page.turns[page.turns.length - 1];
    if (this.turns[0]?.number !== before || (last && last.number !== before - 1)) return;
    this.turns = [...page.turns, ...this.turns];
    this.more = page.more;
  }
}

// The draft watch and the chat read can arrive in either order. Both must
// have moved past the outgoing message before the editor can queue a follow-up.
export function queueRun(turn: ChatTurn | undefined, revision: number): string {
  return turn?.message?.confirmed && revision > turn.message.revision ? turn.run : '';
}

export function workingTime(started: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - Date.parse(started)) / 1000));
  if (!Number.isFinite(seconds)) return 'Working';
  const minutes = Math.floor(seconds / 60);
  return minutes >= 60 ? `${Math.floor(minutes / 60)}h ${minutes % 60}m`
    : minutes ? `${minutes}m ${seconds % 60}s` : `${seconds}s`;
}

function seconds(ms: number): string {
  const total = Math.round(ms / 1000);
  return total < 60 ? `${total} s` : `${Math.floor(total / 60)} min ${total % 60} s`;
}

// Measure the span of the calls so parallel calls do not count time twice.
export function workText(tools: ChatStep[]): string {
  if (!tools.length) return 'Thinking';
  const names = [...new Set(tools.map(step => step.name).filter(Boolean))].join(', ');
  const count = `${tools.length} tool ${tools.length === 1 ? 'call' : 'calls'}`;
  const label = names ? `${count} · ${names}` : count;
  const start = Date.parse(tools[0]!.started ?? '');
  const end = Math.max(...tools.map(step => Date.parse(step.ended ?? '')));
  return end >= start ? `${label} · ${elapsed(end - start)}` : label;
}

// A tool call of at least this time is long, and its time stands out.
const longCall = 5000;

// callTime gives the time of a tool call: the duration that the CLI reported, or else the
// time from its start to its end, or to now while it runs. A running call counts in whole
// seconds. It is null without a start time. The time of a running call uses the clock of
// the device.
export function callTime(step: ChatStep, now: number): { text: string; long: boolean } | null {
  const start = Date.parse(step.started ?? ''), end = step.ended ? Date.parse(step.ended) : now;
  if (Number.isNaN(start) || Number.isNaN(end)) return null;
  const ms = step.ended && step.durationMs ? step.durationMs : Math.max(0, end - start);
  const text = step.ended ? elapsed(ms) : seconds(Math.floor(ms / 1000) * 1000);
  return { text, long: ms >= longCall };
}

function elapsed(ms: number): string {
  if (ms >= 10000) return seconds(ms);
  return ms < 100 ? '<0.1 s' : `${(ms / 1000).toFixed(1)} s`;
}
