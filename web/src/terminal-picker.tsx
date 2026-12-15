import { render } from 'preact';
import { element } from './dom.js';
import type { TerminalInfo } from './protocol.js';

const liveStatuses: readonly string[] = ['starting', 'running'];

// Return the terminal that a view shows. An empty run selects the latest terminal.
export function shownTerminal(terminals: readonly TerminalInfo[], run: string): TerminalInfo | undefined {
  return run ? terminals.find(terminal => terminal.run === run) : terminals.at(-1);
}

// Return the run to request for a terminal. The latest terminal uses an empty run, so the
// view joins its process when it is live.
export function requestRun(terminals: readonly TerminalInfo[], terminal: TerminalInfo): string {
  return terminal === terminals.at(-1) ? '' : terminal.run;
}

// Return the run of the shown terminal when it is an earlier terminal, or an empty run
// for the latest terminal. A view can name the latest terminal by its run. That view
// shows the latest terminal until another view starts a newer one.
export function earlierRun(terminals: readonly TerminalInfo[], run: string): string {
  return run && run !== terminals.at(-1)?.run ? run : '';
}

// Return the run to request for the terminal at offset from the shown terminal, or null
// when no terminal is there.
export function stepRun(terminals: readonly TerminalInfo[], run: string, offset: number): string | null {
  const shown = shownTerminal(terminals, run);
  const target = shown ? terminals[terminals.indexOf(shown) + offset] : undefined;
  return target ? requestRun(terminals, target) : null;
}

// A live terminal has a process that a view can join.
export function isLive(terminal: TerminalInfo): boolean {
  return liveStatuses.includes(terminal.status);
}

export function terminalLabel(terminal: TerminalInfo, count: number): string {
  if (terminal.status === 'running') return `Terminal ${terminal.number} of ${count} · Live · ${terminal.tool || 'Unknown tool'}`;
  const history = terminal.number < count;
  const name = history ? 'History' : 'Terminal';
  const mode = history ? ' · Read-only' : '';
  return `${name} ${terminal.number} of ${count}${mode} · ${terminal.tool || 'Unknown tool'} · ${terminal.status}`;
}

export function latestLabel(terminals: readonly TerminalInfo[]): string {
  return liveStatuses.includes(terminals.at(-1)?.status ?? '') ? 'Back to live terminal' : 'Back to latest terminal';
}

// Show local times. Show the date when it is not today, and show the end date only when
// it is not the start date.
export function terminalTimes(terminal: TerminalInfo, now = new Date(), locale?: string, timeZone?: string): string {
  const day = new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', timeZone });
  const time = new Intl.DateTimeFormat(locale, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone });
  const format = (value: string, after?: Date): string => {
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return '';
    const shown = day.format(date);
    return shown === day.format(after ?? now) ? time.format(date) : `${shown} ${time.format(date)}`;
  };
  const start = format(terminal.started);
  if (liveStatuses.includes(terminal.status)) return start ? `${start} – now` : 'now';
  const end = terminal.ended ? format(terminal.ended, new Date(terminal.started)) : '';
  return end ? `${start} – ${end}` : start;
}

export function earlierHint(terminal: TerminalInfo | undefined): string {
  const name = terminal ? `terminal ${terminal.number}` : 'an earlier terminal';
  return `Saved final screen of ${name}.`;
}

// The selector lists the terminals of the selected session. It shows itself only when
// the session has more than one terminal. A choice asks the host to open that terminal.
export class TerminalPicker {
  private readonly box = element('terminal-picker', HTMLElement);
  private readonly list = element('terminal-list', HTMLElement);
  private readonly latest = element('terminal-latest', HTMLButtonElement);
  private terminals: TerminalInfo[] = [];
  private run = '';
  private blocked = false;
  private expanded = false;
  // The label from reserve, until the next list.
  private reserved = '';

  constructor(private readonly host: { select(run: string): void; refresh(): void }) {
    this.render();
    this.latest.onclick = () => this.host.select('');
    this.list.onkeydown = event => {
      if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
      event.preventDefault();
      const items = [...this.list.querySelectorAll<HTMLButtonElement>('button')];
      const index = items.indexOf(document.activeElement as HTMLButtonElement);
      items[Math.max(0, Math.min(items.length - 1, index + (event.key === 'ArrowDown' ? 1 : -1)))]?.focus();
    };
    const close = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || !this.expanded) return;
      event.preventDefault();
      this.open(false);
      element('terminal-menu', HTMLButtonElement).focus();
    };
    // The list is outside the selector box, so both need the key.
    this.box.addEventListener('keydown', close);
    this.list.addEventListener('keydown', close);
    document.addEventListener('click', event => {
      if (this.expanded && event.target instanceof Node && !this.box.contains(event.target) && !this.list.contains(event.target)) this.open(false);
    });
  }

  // The run of the shown earlier terminal. It is empty when the view shows the latest
  // terminal.
  get shownRun(): string { return earlierRun(this.terminals, this.run); }
  // The terminals of the selected session in start order.
  get all(): readonly TerminalInfo[] { return this.terminals; }
  shown(): TerminalInfo | undefined { return shownTerminal(this.terminals, this.run); }
  // The latest terminal can still be starting. The host then reads the list again.
  starting(): boolean { return this.terminals.at(-1)?.status === 'starting'; }

  show(run: string): void {
    this.run = run;
    this.render();
  }

  update(terminals: TerminalInfo[]): void {
    this.terminals = terminals;
    this.reserved = '';
    this.render();
  }

  // Show the selector with the label of this new latest terminal before the list of a
  // session arrives. A new terminal in an ended session gives the session two
  // or more terminals, and the first fit of that terminal must count the selector. In a
  // narrow window, the width of the label decides whether the selector takes a row of its
  // own. The next list ends it.
  reserve(latest: TerminalInfo): void {
    this.reserved = terminalLabel(latest, latest.number);
    this.render();
  }

  controls(blocked: boolean): void {
    this.blocked = blocked;
    this.render();
  }

  private step(offset: number): void {
    const run = stepRun(this.terminals, this.run, offset);
    if (run !== null) this.host.select(run);
  }

  private open(open: boolean): void {
    this.expanded = open;
    this.render();
    if (!this.expanded) return;
    this.list.querySelector<HTMLButtonElement>('[aria-current="true"]')?.focus();
    // Show the list now. Then read it again, because another view can start a terminal.
    this.host.refresh();
  }

  private render(): void {
    const shown = this.shown();
    const count = this.terminals.length;
    this.box.hidden = count < 2 && !this.reserved;
    if (this.box.hidden) this.expanded = false;
    this.list.hidden = !this.expanded;
    const label = shown ? terminalLabel(shown, count) : this.reserved || 'Terminal';
    render(<>
      <button type="button" id="terminal-previous" aria-label="Earlier terminal" title="Earlier terminal"
        disabled={this.blocked || stepRun(this.terminals, this.run, -1) === null} onClick={() => this.step(-1)}>‹</button>
      <button type="button" id="terminal-menu" aria-haspopup="true" aria-expanded={this.expanded} aria-controls="terminal-list"
        title={label} disabled={this.blocked} onClick={() => this.open(!this.expanded)}>
        <span id="terminal-label">{label}</span><span aria-hidden="true">▾</span>
      </button>
      <button type="button" id="terminal-next" aria-label="Later terminal" title="Later terminal"
        disabled={this.blocked || stepRun(this.terminals, this.run, 1) === null} onClick={() => this.step(1)}>›</button>
    </>, this.box);
    this.latest.hidden = !this.shownRun;
    this.latest.textContent = latestLabel(this.terminals);
    this.latest.disabled = this.blocked;
    if (!this.expanded) return;
    render(<>{this.terminals.map(terminal => {
      const times = terminalTimes(terminal);
      const warning = terminal.status === 'interrupted' || terminal.status === 'failed';
      return <button key={terminal.number} type="button" class="terminal-item" disabled={this.blocked}
        aria-current={terminal === shown} title={`${terminalLabel(terminal, count)}\n${times}\n${terminal.run || 'No run yet'}`}
        onClick={() => {
          this.open(false);
          const run = requestRun(this.terminals, terminal);
          if (run !== this.shownRun) this.host.select(run);
        }}>
        <span class={isLive(terminal) ? 'dot running' : 'dot'} />
        <span class="terminal-number">{terminal.number}</span>
        <span class="terminal-tool">{terminal.tool || 'Unknown tool'}</span>
        <span class={warning ? 'terminal-status warning' : 'terminal-status'}>{terminal.status === 'running' ? 'Live' : terminal.status}</span>
        <span class="terminal-times">{times}</span>
      </button>;
    })}</>, this.list);
  }
}
