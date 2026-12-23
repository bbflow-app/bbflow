import { render } from 'preact';
import { element } from './dom.js';
import { operationPrompt, readContextPrompts, searchPrompt } from './context-prompts.js';
import { DraftWatch } from './draft-watch.js';
import { call, errorMessage, maxAttachment, transport } from './protocol.js';
import type { ChatTurns, Attachment, ComposerState, Draft, Peer, ServerInfo } from './protocol.js';

const encoder = new TextEncoder();
const empty = (): ComposerState => ({ draft: { revision: 0, text: '', attachments: [], pending: false }, attachments: [] });
const sentElsewhere = 'A message was sent from another view. Your last edit here was not saved.';
const queuedElsewhere = 'Another view queued this message. Your last edit here was not saved.';

// Decide whether a pushed draft replaces the draft in this view. The latest save wins,
// so this view keeps its own unsaved edits. A pushed pending draft always applies,
// because it records a send from another view.
export function acceptPushed(local: { revision: number; dirty: boolean }, pushed: Draft): boolean {
  return pushed.revision > local.revision && (!local.dirty || pushed.pending);
}

// This sends terminal paste through the PTY. It does not use a provider API. Do not
// infer readiness from output.
export function composeInput(text: string, files: Attachment[], bracketed: boolean): string {
  if (encoder.encode(text).length > 64 * 1024) throw new Error('The message limit is 64 KiB.');
  if (!text.trim() && !files.length) throw new Error('Write a message or attach a file first.');
  const paths = files.map(file => "'" + file.path.replaceAll("'", "'\\''") + "'");
  const message = (text + (text && paths.length ? '\n\n' : '') + paths.join('\n')).replace(/\r\n?/g, '\n');
  if (/[\x00-\x08\x0b-\x1f\x7f-\x9f]/.test(message)) {
    throw new Error('Remove terminal control characters from the message before submitting.');
  }
  if (/[\n\t]/.test(message) && !bracketed) {
    throw new Error('This terminal has not enabled bracketed paste. Use direct terminal input for multiline messages, tabs, or multiple files.');
  }
  const paste = message.replaceAll('\n', '\r');
  return (bracketed ? `\x1b[200~${paste}\x1b[201~` : paste) + '\r';
}

// The height in CSS pixels that the editor has beyond its lowest height: one line of
// text, no attached files, and an action row of one line. text and line are the heights
// of the text and of one line. files is the height of the attached files, and gap is
// the space above them. row is the height of the action row, and controls is the
// height of the controls of the lowest action row: ＋ and Send.
export function extraHeight(parts: { text: number; line: number; files: number; gap: number; row: number; controls: number }): number {
  return Math.max(0, parts.text - parts.line) + (parts.files > 0 ? parts.files + parts.gap : 0) + Math.max(0, parts.row - parts.controls);
}

// Command-Enter or Ctrl+Enter sends. Plain Enter adds a line. A key that completes an
// input method composition does not send.
export function sendShortcut(event: { key: string; metaKey: boolean; ctrlKey: boolean; altKey: boolean; shiftKey: boolean; isComposing: boolean }): boolean {
  return event.key === 'Enter' && (event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey && !event.isComposing;
}

// Text goes into the editor at the cursor, or in place of the selected text. The rest of
// the draft and its files stay. No text goes in while a send is pending, because the
// draft is locked until the user checks the terminal.
export function insertProblem(state: { loaded: boolean; pending: boolean }): string | undefined {
  if (!state.loaded) return 'The message editor is not ready.';
  if (state.pending) return 'A send may have reached the terminal. Check the terminal and unlock the draft first.';
  return undefined;
}

// The handoff prompt shows as a block at the top of the message. The saved draft text
// then starts with the prompt, and a blank line comes before the text of the editor.
// handoffRest returns the text of the editor, or undefined when the draft text does not
// start with the prompt.
export function handoffRest(text: string, prompt: string): string | undefined {
  if (!prompt) return undefined;
  if (text === prompt) return '';
  return text.startsWith(prompt + '\n\n') ? text.slice(prompt.length + 2) : undefined;
}

export function withHandoff(prompt: string, rest: string): string {
  return rest ? `${prompt}\n\n${rest}` : prompt;
}

interface Host {
  server(): ServerInfo | null;
  peer(): Pick<Peer, 'active' | 'writeInput'> | null;
  projectName?(id: string): string | undefined;
  bracketed(): boolean;
  earlierTerminal?(): boolean;
  action(work: () => Promise<void>): Promise<void>;
  // The sent messages of the session can have changed: this view sent a message, or
  // another view saved a draft.
  sent(): void;
  // The controls changed, for example the lock of a pending draft.
  controls?(text: string, files: number, waiting: boolean): void;
  // On the first draft step, next opens session options. Otherwise the button of the
  // editor then starts the session. ready tells that the form can start now. label is
  // the text of the button. target names what the button starts, such as "the session". delivery tells what the start does with the message: it
  // passes the message in the startup command, or it keeps the message in the editor,
  // and the user sends it.
  draft?(): { next?: () => void; ready: boolean; delivery: 'argument' | 'manual'; label: string; target: string; chat?: 'start' | 'continue' | undefined } | null;
  // Start the session of the draft form. message names the draft revision that the
  // startup command passes to the agent, or zero.
  start?(message: number): Promise<void>;
  // A send of this view reached the terminal, and the draft is clear.
  delivered?(): void;
  // The run that can accept a follow-up, an empty string during startup, or undefined when idle.
  canSteer?(): boolean;
  turn?(revision: number): string | undefined;
}

export class Composer {
  private readonly panel = element('composer', HTMLElement);
  private readonly text = element('composer-text', HTMLTextAreaElement);
  // The description of the text for a screen reader. It names the action of the shortcut.
  private readonly help = element('composer-help', HTMLElement);
  private readonly status = element('composer-status', HTMLElement);
  private readonly files = element('composer-files', HTMLElement);
  private readonly picker = element('composer-picker', HTMLInputElement);
  private readonly attach = element('composer-attach', HTMLButtonElement);
  private readonly submit = element('composer-submit', HTMLButtonElement);
  private readonly sendNow = element('composer-send-now', HTMLButtonElement);
  private queuedAt = -Infinity;
  private readonly submitLabel = element('composer-submit-label', HTMLElement);
  private readonly expandButton = element('chat-expand', HTMLButtonElement);
  private readonly review = element('composer-review', HTMLButtonElement);
  private readonly menuBox = element('composer-menu-box', HTMLElement);
  private session = '';
  private state = empty();
  private edits = 0;
  private saved = 0;
  private saving: Promise<void> | undefined;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private blocked = false;
  // The upload that runs, or undefined. It is not an action of the page.
  private upload: AbortController | undefined;
  private copying: { name: string; percent: number; cancel: AbortController } | undefined;
  private active = false;
  private loaded = false;
  private watch: DraftWatch | null = null;
  private loading: (() => void) | undefined;
  private remote: ComposerState | undefined; // The newest pushed draft not yet applied.
  private generation = 0; // Changes when a draft from the server replaces this view's draft.
  private sending = false;
  private syncLost = false;
  // starting tells that a start passes the message in the startup command. The text is
  // off, as during a send. launching tells that the request went out. The server
  // then records the send, and the draft watch brings its pending draft and then the
  // clear draft.
  private starting = false;
  private launching = false;
  // The status text of a start with a message, while the status shows it.
  private progress = '';
  // The handoff prompt of the session, or empty. block tells that the draft text starts
  // with it, so that the editor shows it as a block. reading tells that the block shows
  // the text of the prompt.
  private prompt = '';
  private block = false;
  private readonly reading = { Handoff: false, Search: false, Operation: false };
  private search: { project: string; prompt: string } | undefined;
  private operation = '';
  private project = '';
  // held counts the reads of the handoff offer that the view has not applied yet. A start
  // then waits, so that it does not go out without the prompt.
  private held = 0;

  private available: NonNullable<ChatTurns['agent']>['commands'] = [];
  private readonly suggestions = document.createElement('div');
  private index = 0;

  commands(commands: NonNullable<ChatTurns['agent']>['commands']): void {
    this.available = commands;
    this.complete();
  }

  private complete(): void {
    const prefix = this.text.value;
    const matches = !this.text.disabled && !this.text.readOnly && document.activeElement === this.text && /^\/[^\s/]*$/.test(prefix)
      ? this.available.filter(c => c.name.startsWith(prefix.slice(1))) : [];
    if (this.index >= matches.length) this.index = 0;
    render(<>{matches.map((c, i) => <button type="button" key={c.name} class={i === this.index ? 'selected' : ''}
      onMouseDown={event => event.preventDefault()} onClick={() => {
        if (this.text.value !== prefix || this.text.disabled) return;
        this.text.select();
        this.insert('/' + c.name + ' ');
        this.suggestions.hidden = true;
      }}><strong>/{c.name}</strong> {c.hint} <span>{c.description}</span></button>)}</>, this.suggestions);
    this.suggestions.hidden = !matches.length;
  }

  constructor(private readonly host: Host) {
    this.expandButton.onclick = () => {
      this.expand(!this.panel.classList.contains('expanded'));
      this.text.focus({ preventScroll: true });
    };
    this.suggestions.className = 'chat-commands';
    this.suggestions.hidden = true;
    this.suggestions.setAttribute('aria-label', 'Agent commands');
    this.text.before(this.suggestions);
    this.text.addEventListener('focus', () => this.complete());
    this.panel.addEventListener('focusout', event => {
      if (!(event.relatedTarget instanceof Node && this.suggestions.contains(event.relatedTarget))) this.suggestions.hidden = true;
    });
    this.text.oninput = () => { this.index = 0; this.edited(); this.complete(); };
    this.text.onkeydown = event => {
      if (!this.suggestions.hidden && !event.isComposing) {
        const n = this.suggestions.children.length;
        if (event.key === 'Escape') { this.suggestions.hidden = true; event.preventDefault(); return; }
        if (event.key === 'Tab' && !event.shiftKey) {
          event.preventDefault();
          this.suggestions.querySelector<HTMLButtonElement>('.selected')?.click();
          this.suggestions.hidden = true;
          return;
        }
        if (n && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
          event.preventDefault();
          this.index = (this.index + n + (event.key === 'ArrowDown' ? 1 : -1)) % n;
          this.complete();
          this.suggestions.querySelector('.selected')?.scrollIntoView({ block: 'nearest' });
          return;
        }
      }
      if (!sendShortcut(event)) return;
      event.preventDefault();
      if (event.repeat || this.submit.disabled || this.state.queued) return;
      // The send disables the editor, so the browser moves the focus to the page. Then
      // give the focus back to the editor, unless the user moved it to another control.
      void this.host.action(() => this.submitted()).then(() => {
        if (!document.activeElement || document.activeElement === document.body) this.text.focus();
      });
    };
    this.attach.onclick = () => this.picker.click();
    this.picker.onchange = () => {
      const files = Array.from(this.picker.files || []);
      this.picker.value = '';
      this.addFiles(files);
    };
    this.panel.onpaste = event => {
      const files = Array.from(event.clipboardData?.files || []);
      if (files.length) { event.preventDefault(); this.addFiles(files); }
    };
    this.panel.ondragover = event => {
      if (event.dataTransfer?.types.includes('Files')) event.preventDefault();
    };
    this.panel.ondrop = event => {
      event.preventDefault();
      this.addFiles(Array.from(event.dataTransfer?.files || []));
    };
    this.submit.onclick = event => {
      if (event.detail && this.turn && !this.state.queued) this.queuedAt = performance.now();
      return this.host.action(() => this.submitted());
    };
    this.sendNow.onclick = event => {
      // A double-click on Queue can land on Send now when the buttons change.
      if (event.detail && performance.now() - this.queuedAt < 350) return;
      const run = this.turn;
      if (run && this.state.queued && !this.sendNow.hidden && !this.sendNow.disabled) {
        return this.host.action(() => this.queue(run, true));
      }
    };
    this.review.onclick = () => {
      this.state.draft.pending = false;
      this.changed();
      this.text.focus();
    };
    window.addEventListener('beforeunload', event => {
      if (this.unsaved) event.preventDefault();
    });
    // The size of the session and of the parts of the editor set the most lines.
    const limit = new ResizeObserver(() => this.limitLines());
    limit.observe(this.panel);
    if (this.panel.parentElement) limit.observe(this.panel.parentElement);
  }

  expand(open: boolean): void {
    if (this.panel.classList.contains('expanded') === open) return;
    this.panel.classList.toggle('expanded', open);
    this.expandButton.setAttribute('aria-expanded', String(open));
    this.expandButton.title = open ? 'Collapse message' : 'Expand message';
    this.expandButton.setAttribute('aria-label', this.expandButton.title);
    this.fitText();
  }

  // The draft and chat editors grow with the message. Browsers without
  // field-sizing need the height of the wrapped text after an edit or a resize.
  private fitText(): void {
    const chat = this.panel.parentElement?.classList.contains('chat-mode');
    if (!chat && this.panel.parentElement?.id !== 'draft-editor') return;
    const expanded = this.panel.classList.contains('expanded');
    if (!expanded && !window.CSS.supports('field-sizing', 'content')) {
      const top = this.text.scrollTop;
      this.text.style.removeProperty('--draft-text-height');
      this.text.style.setProperty('--draft-text-height', `${this.text.scrollHeight}px`);
      this.text.scrollTop = top;
    }
    if (chat) {
      this.expandButton.hidden = !expanded && this.text.scrollHeight <= this.text.clientHeight + 1;
      // Safari can leave the start of an inserted prompt in view when the
      // keyboard shortens the editor. Keep the insertion point visible.
      if (this.focused && this.text.selectionStart === this.text.value.length) this.text.scrollTop = this.text.scrollHeight;
    }
  }

  // During a session the editor takes at most 40% of the height of the view.
  private limitLines(): void {
    const view = this.panel.parentElement;
    if (view?.id === 'draft-editor' || view?.classList.contains('chat-mode')) return this.fitText();
    const line = parseFloat(getComputedStyle(this.text).lineHeight);
    if (!view || !(line > 0)) return;
    const style = getComputedStyle(view);
    const height = view.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom);
    const parts = this.panel.getBoundingClientRect().height - this.text.getBoundingClientRect().height;
    const lines = String(Math.max(1, Math.min(10, Math.floor((0.4 * height - parts) / line))));
    if (this.text.style.getPropertyValue('--lines') !== lines) this.text.style.setProperty('--lines', lines);
  }

  // True when the server has not saved the latest edit.
  get unsaved(): boolean { return this.edits !== this.saved; }

  // blocked tells that an action of the view runs, such as a session start. The text
  // stays on, so that the user can write during the action. Send, the files, and the
  // unlock of a pending draft wait for the end of the action. A send of this view is the
  // exception: the text is off from its start, so that a later edit is not part of the
  // message that the user sent.
  controls(blocked = this.blocked, active = this.active): void {
    this.blocked = blocked;
    this.active = active;
    const unavailable = blocked || !this.loaded || !!this.upload;
    const draft = this.host.draft?.() ?? null;
    const turn = this.turn;
    const waiting = turn === '';
    this.text.readOnly = waiting || !!this.state.queued;
    this.panel.classList.toggle('waiting', waiting);
    this.panel.classList.toggle('queued', !!this.state.queued);
    this.text.disabled = !this.loaded || this.sending || this.starting || this.state.draft.pending;
    if (this.text.disabled || this.text.readOnly || !this.text.value.startsWith('/')) this.suggestions.hidden = true;
    this.attach.disabled = this.filesOff;
    // On a draft, the button starts the session, also without a message. A chat needs a
    // message.
    const empty = this.empty;
    const history = !!this.host.earlierTerminal?.();
    this.submit.hidden = history;
    if (waiting) {
      this.submit.disabled = true;
      this.submitLabel.textContent = 'Send';
      this.submit.title = this.help.textContent = 'Wait for the current message to appear in the chat.';
    } else if (turn !== undefined || this.state.queued) {
      this.submit.disabled = unavailable || !turn || this.starting || this.state.draft.pending || empty;
      this.submitLabel.textContent = this.state.queued ? 'Unqueue' : 'Queue';
      this.submit.title = this.state.queued ? 'Move the message back to the editor' : 'Send after this turn finishes (⌘Enter or Ctrl+Enter)';
      this.help.textContent = this.state.queued ? 'Choose Unqueue to return it to the editor.' : 'Enter adds a line. Command+Enter or Ctrl+Enter queues the message.';
    } else if (draft) this.submit.disabled = unavailable || this.starting || !draft.ready || this.state.draft.pending || this.held > 0 || (empty && (!!draft.chat || (!draft.next && this.hasContext)));
    else this.submit.disabled = history || unavailable || !active || this.state.draft.pending || empty;
    if (turn === undefined && !this.state.queued) {
      this.submitLabel.textContent = this.starting && draft?.chat === 'start' ? 'Starting…' : draft?.label ?? 'Send';
      if (history) {
        this.help.textContent = 'You can edit the draft here. Return to the latest terminal to send it.';
      } else if (draft?.next) {
        this.help.textContent = 'Enter adds a line. Command+Enter or Ctrl+Enter opens session options.';
        this.submit.title = 'Next (⌘Enter or Ctrl+Enter)';
      } else {
        this.help.textContent = `Enter adds a line. Command+Enter or Ctrl+Enter ${draft ? `starts ${draft.target}` : 'sends the message'}.`;
        this.submit.title = draft ? `Start ${draft.target} (⌘Enter or Ctrl+Enter)` : 'Send (⌘Enter or Ctrl+Enter)';
      }
    }
    this.sendNow.hidden = history || !turn || !this.state.queued || !this.host.canSteer?.();
    this.sendNow.disabled = this.submit.disabled;
    this.review.hidden = !this.state.draft.pending || waiting || this.starting;
    this.review.textContent = draft?.chat ? 'I checked the chat · edit message' : 'I checked the terminal · edit draft';
    this.review.disabled = unavailable;
    for (const button of this.files.querySelectorAll<HTMLButtonElement | HTMLSelectElement>('button:not(.cancel-upload),select')) button.disabled = this.filesOff;
    const summary = this.hasContext ? [
      this.block && 'Handoff prompt', this.search && 'Search prompt', this.search && this.searchLabel(this.search.project),
      this.operation && 'Operation prompt', this.text.value,
    ].filter(Boolean).join(' · ') : this.state.draft.text;
    this.host.controls?.(summary, this.state.attachments.length, waiting);
  }

  private get turn(): string | undefined { return this.host.turn?.(this.state.draft.revision); }

  // True when the draft has no text and no file.
  private get empty(): boolean {
    return !(this.hasContext ? this.text.value : this.state.draft.text).trim() && !this.state.attachments.length;
  }

  // True when the user cannot add or remove a file now.
  private get filesOff(): boolean {
    return this.blocked || !this.loaded || this.turn === '' || !!this.state.queued || this.state.draft.pending || this.starting || !!this.upload;
  }

  // The form of the draft asks for the start, as a click on the button does.
  startDraft(): void {
    if (!this.submit.disabled && this.host.draft?.()) this.submit.click();
  }

  // The button and its shortcut start the session of a draft. Otherwise they send the
  // message. During a chat turn, the button changes the queue.
  private submitted(): Promise<void> {
    const turn = this.turn;
    if (turn !== undefined || this.state.queued) return turn ? this.queue(turn) : Promise.resolve();
    const draft = this.host.draft?.();
    if (draft?.next) {
      draft.next();
      return Promise.resolve();
    }
    return draft ? this.begin() : this.send();
  }

  // Keep the turn and message from the click, even if a save takes time.
  private async queue(run: string, sendNow = false): Promise<void> {
    const server = this.host.server();
    if (!server || this.empty || this.starting) return;
    const session = this.session, generation = this.generation;
    const queued = !this.state.queued;
    this.starting = true;
    this.controls();
    try {
      await this.flush();
      if (session !== this.session || generation !== this.generation) return;
      const revision = this.state.draft.revision;
      this.launching = sendNow;
      const next = sendNow
        ? await call(server, { operation: 'chat-steer', session, run, revision })
        : await call(server, { operation: 'chat-queue', session, run, revision, queued });
      if (session === this.session) this.receive(next);
    } finally {
      this.starting = this.launching = false;
      this.reconcile();
      this.controls();
    }
    if (!queued && session === this.session && !this.state.queued) this.text.focus({ preventScroll: true });
  }

  // Start the session of the draft. A tool can take the message in its startup command.
  // Otherwise the message stays in the editor, and the user sends it when the terminal
  // is ready. bbflow does not guess that moment.
  private async begin(): Promise<void> {
    const draft = this.host.draft?.();
    if (!draft?.ready || !this.host.start || !this.loaded || this.state.draft.pending || this.held > 0) return;
    const filled = !this.empty;
    if ((draft.chat || this.hasContext) && !filled) return;
    if (!filled || draft.delivery !== 'argument') {
      await this.flush();
      await this.host.start(0);
      return;
    }
    // The start passes the message that the editor shows now. Thus the text is off from
    // here, as during a send, and a draft from another view does not replace it. Such a
    // draft is newer than the revision of this start, so the server refuses the start.
    // A send from another view replaces the draft, and the start then stops here.
    const generation = this.generation;
    const progress = this.progress = `Starting ${draft.target} with this message…`;
    this.starting = true;
    this.controls();
    let started = false;
    try {
      await this.flush();
      if (generation !== this.generation) return;
      if (draft.chat !== 'start') this.message(progress);
      this.launching = true;
      await this.host.start(this.state.draft.revision);
      // The draft form shows again after a start that failed. The form has the error.
      started = !this.host.draft?.();
    } finally {
      this.starting = this.launching = false;
      this.reconcile();
      // A start that failed sent nothing. The message is the saved draft again.
      if (!started && this.status.textContent === progress) this.message(this.savedMessage());
      this.controls();
      // The server recorded the send. Read the sent messages again.
      if (started) this.host.sent();
    }
  }

  // The startup steps of the terminal stopped before they sent the message of the start.
  // The message is the saved draft again.
  startupStopped(): void {
    if (this.progress && this.status.textContent === this.progress) this.message(this.savedMessage());
    this.progress = '';
  }

  // insertBlocked tells why text cannot go into the editor now, or undefined. An insert
  // is an edit of the text, so only a send or a start with a message of this view blocks
  // it, not other actions.
  insertBlocked(): string | undefined {
    if (this.turn === '') return 'Wait for the current message to appear in the chat.';
    if (this.state.draft.pending && this.host.draft?.()?.chat) return this.savedMessage();
    if (this.state.queued) return 'Choose Unqueue first.';
    return this.sending || this.starting ? 'Wait for the current action to finish.' : insertProblem({ loaded: this.loaded, pending: this.state.draft.pending });
  }

  // True when the editor shows the draft of the session and its watch is connected. The
  // draft belongs to the session, not to a terminal. A view that opens a terminal of the
  // same session then keeps the editor as it is.
  holds(session: string): boolean {
    return !!session && this.session === session && this.loaded && !this.syncLost;
  }

  // True when the text of the editor has the keyboard focus.
  get focused(): boolean { return document.activeElement === this.text; }

  // The height in CSS pixels that the editor has beyond its lowest height. See
  // extraHeight. A status of two lines and the button of a pending draft make the action
  // row higher than ＋ and Send. The pop-up editor of a phone covers the terminal, so it
  // adds no height there. See requestFit in app.ts.
  get growth(): number {
    if (getComputedStyle(this.panel).position === 'absolute') return 0;
    const height = (node: Element) => node.getBoundingClientRect().height;
    const row = this.submit.parentElement;
    return extraHeight({
      text: height(this.text), line: parseFloat(getComputedStyle(this.text).minHeight),
      files: height(this.files), gap: parseFloat(getComputedStyle(this.panel).rowGap) || 0,
      row: row ? height(row) : 0, controls: Math.max(height(this.menuBox), height(this.submit)),
    });
  }

  // Give the keyboard focus to the text of the editor. The focus stays where it is
  // while the text is off.
  focus(): void { this.text.focus(); }

  // True when the editor holds something that the user did not send: text, a file, or
  // a draft that waits for a check of the terminal.
  get waiting(): boolean {
    return !!this.state.draft.text.trim() || this.state.attachments.length > 0 || this.state.draft.pending;
  }

  // Put text in the editor at the cursor, or in place of the selected text, as a normal
  // edit. The editor keeps its cursor while another control has the focus. The browser
  // command keeps the edit in the undo history of the editor. The user still decides
  // when to send the message.
  insert(text: string): string | undefined {
    const problem = this.insertBlocked();
    if (problem) return problem;
    const start = this.text.selectionStart, end = this.text.selectionEnd;
    this.text.focus();
    this.text.setSelectionRange(start, end);
    // The command writes to the focused element. A modal dialog can keep the focus, so
    // the command runs only when the editor has it.
    let inserted = false;
    if (document.activeElement === this.text) {
      try { inserted = document.execCommand('insertText', false, text); } catch { inserted = false; }
    }
    // The command gives an input event, which saves the edit. Without the command, the
    // text goes in directly.
    if (!inserted) {
      this.text.setRangeText(text, start, end, 'end');
      this.edited();
    }
    return undefined;
  }

  private edited(): void {
    this.fitText();
    this.state.draft.text = this.messageText(this.search?.prompt, this.operation);
    this.changed();
  }

  private messageText(search: string | undefined, operation: string): string {
    return [this.block && this.prompt, search, operation, this.text.value].filter(Boolean).join('\n\n');
  }

  get hasSearch(): boolean { return !!this.search; }
  get hasOperation(): boolean { return !!this.operation; }
  private get hasContext(): boolean { return this.hasSearch || this.hasOperation; }
  get needsTask(): boolean { return this.hasContext && this.empty; }

  private searchLabel(id: string): string {
    if (!id) return 'All projects';
    return id === this.project ? this.host.projectName?.(id) || id : 'Removed project';
  }

  addSearch(project = this.project): string | undefined {
    const problem = this.insertBlocked();
    if (problem) return problem;
    const server = this.host.server();
    if (!server) return 'The server is unavailable. Reload this page.';
    const prompt = searchPrompt(server, this.session, project);
    if (encoder.encode(this.messageText(prompt, this.operation)).length > 64 * 1024) {
      return 'The search prompt does not fit in this message. The message limit is 64 KiB.';
    }
    this.search = { prompt, project };
    this.edited();
    this.renderFiles();
  }

  addOperation(): string | undefined {
    const problem = this.insertBlocked();
    if (problem) return problem;
    const server = this.host.server();
    if (!server) return 'The server is unavailable. Reload this page.';
    const prompt = operationPrompt(server, this.session);
    if (encoder.encode(this.messageText(this.search?.prompt, prompt)).length > 64 * 1024) {
      return 'The operation prompt does not fit in this message. The message limit is 64 KiB.';
    }
    this.operation = prompt;
    this.edited();
    this.renderFiles();
  }

  // Set the handoff prompt of the session. A draft text that starts with it shows the
  // block.
  handoff(session: string, prompt: string): void {
    if (session !== this.session || prompt === this.prompt) return;
    this.prompt = prompt;
    this.showText();
  }

  // Hold the start while the view reads the handoff offer of the session. Each hold
  // needs a release. See held.
  holdStart(hold: boolean): void {
    this.held = Math.max(0, this.held + (hold ? 1 : -1));
    this.controls();
  }

  // The revision of the draft that the editor shows, when the server saved each edit of
  // the editor. Otherwise undefined.
  get shownRevision(): number | undefined {
    return this.loaded && !this.unsaved && !this.saving ? this.state.draft.revision : undefined;
  }

  // Apply a draft from a reply of the server, as a draft of the watch.
  pushed(state: ComposerState): void { this.receive(state); }

  // A tool change affects only the prefix. The watch can lag behind a change
  // in another view, so save against an exact revision and keep newer text and files.
  async saveChatHandoff(): Promise<void> {
    const server = this.host.server(), session = this.session;
    if (!server || !session) return;
    await this.flush();
    for (let attempt = 0; ; attempt++) {
      if (this.session !== session || this.block || this.turn !== undefined) return;
      const problem = this.handoffProblem();
      if (problem) throw new Error(problem);
      const base = this.shownRevision;
      if (base === undefined) throw new Error('The message changed. Check it before adding the handoff prompt.');
      // The editor stays live during the request. Include the prefix in any
      // edit or attachment save that starts before the reply arrives.
      const previous = this.state.draft, edits = this.edits;
      const draft = { ...previous, text: withHandoff(this.prompt, previous.text) };
      this.state.draft = draft;
      this.showText();
      this.message('Saving draft…');
      try {
        const result = await call(server, { operation: 'composer-draft', session, latest: true,
          draft: { ...draft, attachments: [...draft.attachments] } });
        if (this.session === session) this.receive(result);
        return;
      } catch (error) {
        // Roll back only our own change. A later edit owns its copy of the prompt.
        if (this.state.draft === draft && this.edits === edits) {
          this.state.draft = previous;
          this.showText();
          this.message(this.savedMessage());
        }
        if (attempt > 0 || this.session !== session) throw error;
        const fresh = await call(server, { operation: 'composer-draft', session });
        if (fresh.draft.revision <= base || this.session !== session) throw error;
        this.receive(fresh);
      }
    }
  }

  private handoffProblem(): string | undefined {
    const problem = this.insertBlocked();
    if (problem) return problem;
    if (!this.prompt) return 'The handoff prompt of this session is not available.';
    if (this.block) return undefined;
    if (encoder.encode(withHandoff(this.prompt, this.state.draft.text)).length > 64 * 1024) return 'The handoff prompt does not fit in this message. The message limit is 64 KiB.';
    return undefined;
  }

  // Put the prompt above the message. The user still decides when to send it.
  addHandoff(): string | undefined {
    const problem = this.handoffProblem();
    if (problem || this.block) return problem;
    this.block = true;
    this.edited();
    this.renderFiles();
    return undefined;
  }

  // True when the message has the block of the handoff prompt.
  get hasHandoff(): boolean { return this.block; }

  removePrompt(kind: keyof typeof this.reading): void {
    if (this.filesOff || (kind === 'Handoff' && !this.block)) return;
    if (kind === 'Handoff') this.block = false;
    if (kind === 'Search') this.search = undefined;
    if (kind === 'Operation') this.operation = '';
    this.reading[kind] = false;
    this.edited();
    this.renderFiles();
    this.text.focus();
  }

  // Update the scope menu without rewriting the user's saved search.
  setProject(project: string): void {
    this.project = project;
    if (this.search) this.renderFiles();
  }

  // Keep exact prompt blocks outside the editor and preserve the cursor on refresh.
  private showText(): void {
    const text = this.state.draft.text;
    const rest = handoffRest(text, this.prompt);
    this.block = rest !== undefined;
    if (!this.block) this.reading.Handoff = false;
    const { search, operation, rest: shown } = readContextPrompts(rest ?? text, this.host.server(), this.session);
    this.search = search;
    this.operation = operation;
    if (!search) this.reading.Search = false;
    if (!operation) this.reading.Operation = false;
    if (this.text.value !== shown) {
      const focused = document.activeElement === this.text;
      const { selectionStart, selectionEnd } = this.text;
      this.text.value = shown;
      this.fitText();
      if (focused) this.text.setSelectionRange(Math.min(selectionStart, shown.length), Math.min(selectionEnd, shown.length));
    }
    this.renderFiles();
  }

  // Show a problem of a message editor action, such as a handoff prompt that is not
  // available. The next edit replaces it.
  problem(text: string): void { this.message(text, true); }

  private message(text: string, error = false): void {
    this.status.textContent = text;
    this.status.classList.toggle('form-error', error);
    this.status.classList.toggle('sr-only', !error && text === 'Queued');
    this.status.classList.toggle('saved', text === 'Draft saved' || text === 'Message saved');
    this.status.classList.toggle('saving', text === 'Saving draft…');
  }

  private savedMessage(): string {
    if (this.state.queued) return 'Queued';
    if (this.state.draft.pending && this.host.draft?.()?.chat) return 'Delivery is uncertain. Check the chat and file changes before sending again.';
    if (this.state.draft.pending) return 'Submission may have reached the terminal. Check it before editing and submitting again.';
    if (this.copying) return '';
    return this.host.draft?.()?.chat === 'continue' ? 'Message saved' : 'Draft saved';
  }

  private changed(): void {
    this.edits++;
    this.message('Saving draft…');
    clearTimeout(this.timer);
    this.timer = setTimeout(() => { this.flush().catch(() => {}); }, 400);
    this.controls();
  }

  // Serialize saves with the server revision from the previous save. Edits during an
  // active save get another revision. A send or queue in another view
  // rejects a stale edit and returns the current message.
  async flush(): Promise<void> {
    clearTimeout(this.timer);
    if (this.saving) {
      await this.saving;
      return this.flush();
    }
    if (this.saved === this.edits) return;
    const server = this.host.server();
    if (!server || !this.session) throw new Error('Cannot save this draft until the server is connected.');
    this.saving = (async () => {
      while (this.saved !== this.edits) {
        const version = this.edits;
        const result = await call(server, { operation: 'composer-draft', session: this.session,
          draft: { ...this.state.draft, attachments: [...this.state.draft.attachments] } });
        if (result.rejected) {
          this.apply(result, result.queued ? queuedElsewhere : sentElsewhere);
          this.host.sent();
          return;
        }
        this.state.draft.revision = result.draft.revision;
        this.saved = version;
      }
      this.message(this.savedMessage());
    })();
    try { await this.saving; }
    catch (error) { this.message(`Draft not saved: ${errorMessage(error)}`, true); throw error; }
    finally {
      this.saving = undefined;
      this.reconcile();
    }
  }

  // A draft form loads the message with its settings. For other sessions the first
  // update from the watch loads the editor.
  async select(session: string, initial?: ComposerState, current?: () => boolean, project = ''): Promise<void> {
    this.upload?.abort();
    this.upload = undefined;
    this.copying = undefined;
    await this.flush();
    if (current && !current()) return;
    this.finishLoading();
    this.watch?.close();
    this.watch = null;
    this.session = session;
    this.project = project;
    this.operation = '';
    this.search = undefined;
    this.starting = this.launching = false;
    this.loaded = this.syncLost = false;
    this.state = empty();
    this.remote = undefined;
    this.edits = this.saved = 0;
    this.generation++;
    this.prompt = '';
    this.block = this.reading.Handoff = this.reading.Search = this.reading.Operation = false;
    if (initial) this.apply(initial);
    else {
      this.text.value = '';
      this.renderFiles();
      this.controls();
      if (!session) { this.message(''); return; }
      this.message('Loading draft…');
    }
    const server = this.host.server();
    if (!server) return;
    await new Promise<void>(resolve => {
      if (initial) resolve();
      else this.loading = resolve;
      this.watch = new DraftWatch(server, session, {
        draft: state => {
          this.receive(state);
          this.finishLoading();
        },
        failed: (error, retrying) => {
          this.syncLost = true;
          if (!this.loaded) this.message(`Cannot load draft: ${errorMessage(error)}`, true);
          else if (retrying) this.message('Draft sync paused. Reconnecting…', true);
          else this.message(`Draft sync stopped: ${errorMessage(error)}`, true);
          this.finishLoading();
          this.controls();
        },
      });
    });
  }

  private finishLoading(): void {
    this.loading?.();
    this.loading = undefined;
  }

  private receive(next: ComposerState): void {
    if (this.syncLost) {
      this.syncLost = false;
      if (this.loaded && !this.saving && this.edits === this.saved) this.message(this.savedMessage());
    }
    if (!this.loaded) { this.apply(next); return; }
    if (next.draft.revision <= this.state.draft.revision) return;
    // A send from another view saves a pending draft and then a clear draft. The watch
    // keeps only the latest draft, also for a connected view, so a newer draft of any
    // kind can follow a send. The host reads the sent messages to find out.
    this.host.sent();
    if (!this.remote || next.draft.revision > this.remote.draft.revision) this.remote = next;
    this.reconcile();
  }

  // Wait for an active save. Its reply decides which draft is newer.
  private reconcile(): void {
    const next = this.remote;
    if (!next || this.saving) return;
    // The watch can clear the first message before chat-start returns.
    if (this.launching && this.host.draft?.()?.chat === 'start') return;
    if (next.draft.revision <= this.state.draft.revision) { this.remote = undefined; return; }
    // Before the start request goes out, a start keeps its message as a send does.
    const dirty = this.sending || (this.starting && !this.launching) || this.edits !== this.saved;
    if (!acceptPushed({ revision: this.state.draft.revision, dirty }, next.draft)) return;
    this.apply(next, dirty ? sentElsewhere : undefined);
  }

  // Replace the whole draft with a draft from the server.
  private apply(next: ComposerState, note?: string): void {
    this.generation++;
    clearTimeout(this.timer);
    this.remote = undefined;
    this.state = next;
    if (next.queued) {
      this.upload?.abort();
      this.expand(false);
    }
    this.saved = this.edits;
    this.loaded = true;
    this.showText();
    this.message(note ?? this.savedMessage(), !!note);
    this.controls();
  }

  private promptBlock(kind: keyof typeof this.reading, text: string) {
    const search = kind === 'Search' && this.search;
    const project = this.search?.project || this.project;
    return <>
      <span class={`composer-file composer-handoff${search ? ' composer-search' : ''}`}>
        <button type="button" aria-expanded={this.reading[kind]} disabled={this.filesOff}
          onClick={() => { this.reading[kind] = !this.reading[kind]; this.renderFiles(); }}>{kind} prompt</button>
        {search && <select aria-label="Search scope" disabled={this.filesOff} value={search.project}
          onChange={event => {
            const problem = this.addSearch(event.currentTarget.value);
            if (problem) { this.problem(problem); this.renderFiles(); }
          }}>
          {project && <option value={project} disabled={project !== this.project}>{this.searchLabel(project)}</option>}
          <option value="">All projects</option>
        </select>}
        <button type="button" disabled={this.filesOff} aria-label={`Remove the ${kind.toLowerCase()} prompt`}
          onClick={() => this.removePrompt(kind)}>×</button>
      </span>
      {this.reading[kind] && <p class="composer-handoff-text">{text}</p>}
    </>;
  }

  private renderFiles(): void {
    render(<>
      {this.block && this.promptBlock('Handoff', this.prompt)}
      {this.search && this.promptBlock('Search', this.search.prompt)}
      {this.operation && this.promptBlock('Operation', this.operation)}
      {this.state.attachments.map(file =>
        <span key={file.id} class="composer-file" title={file.path}>
          <span>{file.name}</span>
          <button disabled={this.filesOff} aria-label={`Remove ${file.name}`} onClick={() => {
            this.state.attachments = this.state.attachments.filter(item => item.id !== file.id);
            this.state.draft.attachments = this.state.attachments.map(item => item.id);
            this.changed();
            this.renderFiles();
            this.controls();
          }}>×</button>
        </span>
      )}
      {this.copying && <span class="composer-file uploading" title={this.copying.name}>
        <span>{this.copying.name}</span>
        <progress aria-label={`Uploading ${this.copying.name}`} value={this.copying.percent} max={100} />
        <span>{this.copying.percent === 100 ? 'Saving…' : `${this.copying.percent}%`}</span>
        <button type="button" class="cancel-upload" title="Cancel upload" aria-label={`Cancel upload of ${this.copying.name}`}
          disabled={this.copying.percent === 100} onClick={() => this.copying?.cancel.abort()}>×</button>
      </span>}
    </>, this.files);
  }

  private addFiles(files: File[]): void {
    if (!files.length || !this.loaded || this.turn === '' || this.state.queued || this.state.draft.pending) return;
    // The text is on during an action of the view and during an upload, so a paste or a
    // drop can bring files then.
    if (this.blocked || this.upload) { this.message('Wait for the current action to finish.', true); return; }
    void this.copy(files);
  }

  // An upload can take minutes. Keep the page usable while the editor waits.
  // Cancel stops one file. Opening another session or Home stops the whole batch.
  private async copy(files: File[]): Promise<void> {
    const server = this.host.server();
    if (!server) return;
    const upload = this.upload = new AbortController();
    const session = this.session;
    this.controls();
    try {
      if (files.length + this.state.attachments.length > 8) throw new Error('Attach up to 8 files per message.');
      if (files.some(file => file.size > maxAttachment)) throw new Error('Each file must be 128 MiB or smaller.');
      await this.flush();
      for (const file of files) {
        if (upload.signal.aborted) return;
        const cancel = new AbortController();
        const signal = AbortSignal.any([upload.signal, cancel.signal]);
        this.copying = { name: file.name, percent: 0, cancel };
        this.renderFiles();
        this.files.querySelector('.uploading')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
        this.message(this.savedMessage());
        const attachment = await transport.upload(server, session, file, signal, received => {
          if (signal.aborted || !this.copying) return;
          this.copying.percent = file.size ? Math.floor(received * 100 / file.size) : 100;
          this.renderFiles();
        }).catch(error => {
          if (!signal.aborted) throw error;
        });
        if (upload.signal.aborted) return;
        this.copying = undefined;
        if (!attachment || cancel.signal.aborted) {
          if (!this.status.textContent) this.message(this.savedMessage());
          continue;
        }
        this.state.attachments.push(attachment);
        this.state.draft.attachments.push(attachment.id);
        this.changed();
        this.renderFiles();
        await this.flush();
      }
    } catch (error) {
      if (upload.signal.aborted) return;
      this.message(errorMessage(error), true);
    } finally {
      if (this.upload === upload) {
        this.upload = undefined;
        this.copying = undefined;
        this.renderFiles();
        this.controls();
      }
    }
  }

  // Stop when a draft from another view replaces this draft during the send.
  private async send(): Promise<void> {
    const peer = this.host.peer();
    if (!this.loaded || !this.active || !peer?.active || this.state.draft.pending) return;
    const generation = this.generation;
    this.sending = true;
    this.controls();
    // The archive has the pending revision of this send. The list of the sent messages
    // then has the message, also when its receipt is lost.
    let recorded = false;
    try {
      await this.flush();
      if (generation !== this.generation) return;
      const input = composeInput(this.state.draft.text, this.state.attachments, this.host.bracketed());
      // Save the uncertainty marker before any bytes leave this browser.
      this.state.draft.pending = true;
      this.changed();
      await this.flush();
      if (generation !== this.generation) return;
      recorded = true;
      this.message('Submitting to terminal…');
      // The input ID names the pending revision. Its receipt can start the title job.
      await peer.writeInput(encoder.encode(input), `draft-${this.state.draft.revision}`);
      if (generation !== this.generation) {
        this.message('Submitted to terminal. Another view changed the draft, so this view did not clear it.', true);
        return;
      }
      this.state.draft.text = '';
      this.state.draft.attachments = [];
      this.state.draft.pending = false;
      this.state.attachments = [];
      this.block = this.reading.Handoff = this.reading.Search = this.reading.Operation = false;
      this.search = undefined;
      this.operation = '';
      this.text.value = '';
      this.renderFiles();
      this.changed();
      await this.flush();
      this.message('Submitted to terminal');
      this.host.delivered?.();
    } catch (error) { this.message(errorMessage(error), true); }
    finally {
      this.sending = false;
      this.reconcile();
      this.controls();
      // Report the send after the draft is clear, so that the list shows its receipt.
      // After a lost receipt, the list shows the message as not confirmed.
      if (recorded) this.host.sent();
    }
  }
}
