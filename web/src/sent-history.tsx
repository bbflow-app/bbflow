import { Fragment, render } from 'preact';
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { element } from './dom.js';
import { messageTerminal } from './message-marks.js';
import { call, errorMessage } from './protocol.js';
import type { SentMessage, ServerInfo, TerminalInfo } from './protocol.js';
import type { MarkState } from './message-nav.js';
import { isLive, terminalTimes } from './terminal-picker.js';

// A long message first shows foldLines lines. The first Show more adds foldStep lines.
// A message is not folded when fewer than foldMinimum lines would stay hidden.
export const foldLines = 8, foldMinimum = 4;
const foldStep = 16;

// The parts of the page that the Messages view uses.
export interface SentHost {
  // Whether the shown terminal shows the message, and whether the view reads it.
  state(revision: number): MarkState;
  // Scroll the shown terminal to the message.
  go(revision: number): boolean;
  // The terminals of the session in start order.
  terminals(): readonly TerminalInfo[];
  // The terminal that the session view shows.
  shown(): TerminalInfo | undefined;
  // Open another terminal of the session and scroll it to the message.
  open(revision: number, terminal: TerminalInfo): void;
  // Whether the last read of the sent messages of the shown terminal failed.
  unread(): boolean;
  // Read the sent messages of the shown terminal again, then scroll to the message.
  retry(revision: number): void;
}

// The Messages view of the workspace pane lists the messages that Send sent in one
// session. The newest message is at the bottom. The view only reads history. A session
// with several terminals shows a heading above the messages of each terminal. Show in
// terminal scrolls the shown terminal to the message. For a message of another terminal,
// the button names that terminal, and a click opens that terminal first. Copy puts the
// message text on the clipboard, for use in any session.
export class SentHistory {
  private readonly list = element('sent-list', HTMLOListElement);
  private readonly status = element('sent-status', HTMLElement);
  private readonly more = element('sent-more', HTMLButtonElement);
  private session = '';
  private shown = false;
  private loaded = false; // The list shows the newest messages of the session.
  private oldest = 0;
  private request = 0; // Changes on each load and each session. A late reply is ignored.
  private messages: SentMessage[] = [];
  private current: number | undefined;

  constructor(private readonly server: () => ServerInfo | null, private readonly host: SentHost, private readonly send: typeof call = call) {
    this.more.onclick = () => { void this.load(); };
  }

  // Select the session of the view. The list loads when the view shows. A change of the
  // shown terminal keeps the list, because the list has the messages of all terminals.
  select(session: string): void {
    if (session === this.session) return;
    this.session = session;
    this.clear();
    if (this.shown) void this.load();
  }

  setShown(shown: boolean): void {
    this.shown = shown;
    if (shown && !this.loaded) void this.load();
  }

  // A message was sent. Read the newest messages again.
  refresh(): void {
    this.clear();
    if (this.shown) void this.load();
  }

  // Show which messages the shown terminal shows, and the message that the view reads. A
  // message of another terminal gets a button that names its terminal.
  mark(): void {
    this.render();
  }

  private render(position?: () => void): void {
    const terminals = this.host.terminals();
    const shown = this.host.shown();
    const unread = this.host.unread();
    let last: TerminalInfo | null | undefined = null;
    let selected: number | undefined;
    this.list.classList.toggle('grouped', terminals.length > 1);
    render(<>{this.messages.map(message => {
      const { revision, created } = message;
      const terminal = terminals.length > 1 ? messageTerminal(terminals, created) : undefined;
      const heading = terminals.length > 1 && terminal !== last;
      last = terminal;
      const state = this.host.state(revision);
      if (state === 'current') selected = revision;
      return (
        <Fragment key={revision}>
          {heading && <TerminalHeading terminal={terminal} shown={!!terminal && terminal.number === shown?.number} />}
          <Message message={message} current={state === 'current'} button={showButton(state, terminals, shown, created, unread)}
            go={() => { if (!showMessage(this.host, message)) this.mark(); }}
            failed={error => this.message(`Cannot copy the message: ${errorMessage(error)}`, true)} />
        </Fragment>
      );
    })}</>, this.list);
    const changed = selected !== undefined && this.current !== selected;
    this.current = selected;
    const scroll = () => {
      position?.();
      if (changed && this.shown) this.list.querySelector('.current')?.scrollIntoView({ block: 'nearest' });
    };
    if (!position) return scroll();
    // Preact queues the fold button updates during layout. Measure the page after them.
    const request = this.request;
    queueMicrotask(() => {
      if (request === this.request && selected === this.current) scroll();
    });
  }

  private clear(): void {
    this.request++;
    this.loaded = false;
    this.oldest = 0;
    this.messages = [];
    this.current = undefined;
    render(null, this.list);
    this.more.hidden = true;
    this.message('');
  }

  private message(text: string, error = false): void {
    this.status.textContent = text;
    this.status.classList.toggle('form-error', error);
  }

  // The server returns each page newest first. Each page goes above the messages that the
  // list already shows. The first page scrolls to the newest message. An older page keeps
  // the visible messages in place.
  private async load(): Promise<void> {
    const server = this.server();
    if (!server || !this.session) return;
    const request = ++this.request;
    const older = this.oldest !== 0;
    this.more.disabled = true;
    if (older) this.more.textContent = 'Loading…';
    else this.message('Loading sent messages…');
    try {
      const page = await this.send(server, { operation: 'composer-sent', session: this.session, ...(older ? { revision: this.oldest } : {}) });
      if (request !== this.request) return;
      this.loaded = true;
      // An older page keeps the first visible message in place. A heading above it can
      // move to the new messages, so the view measures the message itself.
      const anchor = older ? this.list.querySelector('.sent-item') : null;
      const top = anchor?.getBoundingClientRect().top ?? 0;
      this.messages = [...page.messages].reverse().concat(this.messages);
      this.oldest = page.messages.at(-1)?.revision ?? this.oldest;
      this.more.hidden = !page.more;
      this.render(() => {
        if (anchor) this.list.scrollTop += anchor.getBoundingClientRect().top - top;
        else this.list.scrollTop = this.list.scrollHeight;
      });
      this.message(this.list.childElementCount ? '' : 'Send has not sent a message in this session.');
    } catch (error) {
      if (request === this.request) this.message(`Cannot load sent messages: ${errorMessage(error)}`, true);
    } finally {
      if (request === this.request) {
        this.more.disabled = false;
        this.more.textContent = 'Show older messages';
      }
    }
  }

}

interface MessageProps {
  message: SentMessage;
  current: boolean;
  button: ReturnType<typeof showButton>;
  go(): void;
  failed(error: unknown): void;
}

function Message({ message, current, button, go, failed }: MessageProps) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useLayoutEffect(() => () => clearTimeout(timer.current), []);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(message.text);
      setCopied(true);
      clearTimeout(timer.current);
      timer.current = setTimeout(() => setCopied(false), 1500);
    } catch (error) { failed(error); }
  };
  return (
    <li class={current ? 'sent-item current' : 'sent-item'} data-created={message.created}>
      <div class="sent-meta">
        {!message.confirmed && <span class="badge unconfirmed"
          title="bbflow did not get a receipt for this message. Check the terminal output.">Not confirmed</span>}
        <time dateTime={message.created}>{new Date(message.created).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}</time>
        <button disabled={button.disabled} title={button.title} onClick={go}>{button.text}</button>
        <button disabled={!message.text} onClick={copy}>{copied ? 'Copied' : 'Copy'}</button>
      </div>
      <MessageText text={message.text} />
      {!!message.attachments.length && <div class="sent-files" aria-label="Attached files">
        {message.attachments.map(file => <span key={file.id} class="composer-file" title={file.path}>{file.name}</span>)}
      </div>}
    </li>
  );
}

// Measure the wrapped lines after the browser lays out the text. Each click doubles
// the step. Keep the expansion when a terminal changes or an older page arrives.
function MessageText({ text }: { text: string }) {
  const content = useRef<HTMLDivElement>(null);
  const more = useRef<HTMLButtonElement>(null);
  const less = useRef<HTMLButtonElement>(null);
  const clicked = useRef<'more' | 'less' | null>(null);
  const [fold, setFold] = useState({ shown: foldLines, hidden: 0, step: foldStep });
  const measure = (count: number, step: number) => {
    const node = content.current!;
    const line = parseFloat(getComputedStyle(node).lineHeight) || 20;
    node.style.maxHeight = `${count * line}px`;
    const total = Math.round(node.scrollHeight / line);
    const shown = total - count < foldMinimum ? total : count;
    node.style.maxHeight = total > shown ? `${shown * line}px` : '';
    setFold({ shown, hidden: total - shown, step });
  };
  useLayoutEffect(() => { measure(foldLines, foldStep); }, [text]);
  useLayoutEffect(() => {
    // A button loses focus as soon as it becomes hidden.
    if (clicked.current === 'more' && !fold.hidden) less.current?.focus();
    if (clicked.current === 'less') {
      more.current?.focus({ preventScroll: true });
      content.current?.closest('li')?.scrollIntoView({ block: 'nearest' });
    }
    clicked.current = null;
  }, [fold]);
  const { shown, hidden, step } = fold;
  return <>
    <div ref={content} class={'sent-text' + (text ? '' : ' empty') + (hidden ? ' folded' : '')}>{text || 'No text'}</div>
    <div class="sent-fold" hidden={!hidden && shown <= foldLines}>
      <button ref={more} hidden={!hidden} onClick={() => { clicked.current = 'more'; measure(shown + step, step * 2); }}>
        {hidden - step < foldMinimum ? `Show ${hidden} more lines` : `Show ${step} more lines (${hidden} hidden)`}
      </button>
      <button ref={less} hidden={shown <= foldLines} onClick={() => {
        clicked.current = 'less';
        measure(foldLines, foldStep);
      }}>Show less</button>
    </div>
  </>;
}

// showMessage does a click of Show in terminal. It scrolls the shown terminal to the
// message. A message of another terminal first opens that terminal. After a failed read
// of the sent messages of the shown terminal, a click reads them again. It returns false
// when it did nothing.
export function showMessage(host: SentHost, message: Pick<SentMessage, 'revision' | 'created'>): boolean {
  if (host.go(message.revision)) return true;
  const other = elsewhere(host.terminals(), host.shown(), message.created);
  if (other) host.open(message.revision, other);
  else if (host.unread()) host.retry(message.revision);
  else return false;
  return true;
}

// showButton returns the Show in terminal button of a message. The button scrolls the
// shown terminal to a message that it shows. For a message of another terminal, the
// button names that terminal. After a failed read of the sent messages of the shown
// terminal, the button reads them again. Otherwise the button is off.
export function showButton(state: MarkState, terminals: readonly TerminalInfo[], shown: TerminalInfo | undefined, created: string, unread = false): { text: string; title: string; disabled: boolean } {
  const other = state === 'missing' ? elsewhere(terminals, shown, created) : undefined;
  if (other) {
    return {
      text: `Show in terminal ${other.number}`,
      title: other === terminals.at(-1) && isLive(other)
        ? `Open terminal ${other.number}, the live terminal, and scroll it to this message.`
        : `Open the saved final screen of terminal ${other.number} and scroll it to this message. Input and Send are off in that view.`,
      disabled: false,
    };
  }
  if (state === 'missing' && unread) {
    return { text: 'Show in terminal', title: 'The view could not read the sent messages of this terminal. Read them again, then scroll to this message.', disabled: false };
  }
  return state === 'missing'
    ? { text: 'Show in terminal', title: 'The terminal that this view shows does not show this message.', disabled: true }
    : { text: 'Show in terminal', title: 'Scroll the session terminal to this message. The position comes from the terminal text.', disabled: false };
}

// terminalHeadingText names a terminal, its tool, and its status for the heading above
// its messages.
export function terminalHeadingText(terminal: TerminalInfo | undefined): string {
  return terminal ? `Terminal ${terminal.number} · ${terminal.tool || 'Unknown tool'} · ${terminal.status}` : 'Unknown terminal';
}

// elsewhere returns the terminal of a message when it is not the shown terminal, or
// undefined.
function elsewhere(terminals: readonly TerminalInfo[], shown: TerminalInfo | undefined, created: string): TerminalInfo | undefined {
  const terminal = messageTerminal(terminals, created);
  return terminal && shown && terminal.number !== shown.number ? terminal : undefined;
}

// The heading above the messages of one terminal. It names the terminal, its tool, its
// status, and its times.
function TerminalHeading({ terminal, shown }: { terminal: TerminalInfo | undefined; shown: boolean }) {
  return (
    <li class="sent-terminal">
      <span class="sent-terminal-name">{terminalHeadingText(terminal)}</span>
      {terminal && <span class="sent-terminal-times">{terminalTimes(terminal)}</span>}
      {shown && <span class="badge">Shown</span>}
    </li>
  );
}
