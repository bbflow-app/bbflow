import { element } from './dom.js';
import { barState, stepMark, stepShortcut } from './message-marks.js';

// The edge tab belongs to the chat pane. Only the turns scroll.
export class ChatNav {
  private readonly tab = element('chat-nav', HTMLElement);
  private readonly toggle = element('chat-nav-toggle', HTMLButtonElement);
  private readonly steps = element('chat-nav-steps', HTMLElement);
  private readonly previous = element('chat-previous', HTMLButtonElement);
  private readonly next = element('chat-next', HTMLButtonElement);
  private readonly latest = element('chat-latest', HTMLButtonElement);
  private readonly observer = new ResizeObserver(() => this.update());
  // Several turns near the end can have the same scroll position. Keep the
  // chosen turn until the reader moves, even when a jump cannot put it at the top.
  private pinned: { turn: HTMLElement; minRow: number } | undefined;
  private top = 0;
  private request = 0;

  constructor(private readonly root: HTMLElement, private readonly host: {
    more(): boolean;
    earlier(): Promise<boolean>;
    moved(): void;
  }) {
    this.toggle.onclick = () => this.expand(!!this.steps.hidden);
    this.previous.onclick = () => void this.step(-1);
    this.next.onclick = () => void this.step(1);
    this.latest.onclick = () => this.jump();
    document.addEventListener('click', event => {
      if (!this.steps.hidden && !this.tab.contains(event.target as Node)) this.expand(false);
    });
    document.addEventListener('keydown', event => {
      if (this.tab.hidden || event.defaultPrevented || event.isComposing) return;
      if (event.key === 'Escape' && !this.toggle.hidden && !this.steps.hidden) {
        if (this.tab.contains(document.activeElement)) this.toggle.focus({ preventScroll: true });
        this.expand(false);
        return;
      }
      const direction = stepShortcut(event);
      if (!direction || !(event.target instanceof Element)) return;
      if (event.target !== document.body && !this.root.contains(event.target) && !this.tab.contains(event.target)) return;
      if (event.target.closest('input, textarea, select, [contenteditable]')) return;
      event.preventDefault();
      void this.step(direction);
    });
    root.addEventListener('scroll', () => {
      if (root.scrollTop === this.top) return;
      this.top = root.scrollTop;
      this.reset();
      this.update();
    });
  }

  // A tool group or image can change the content height without resizing the pane.
  watch = (turns: HTMLDivElement | null): void => {
    this.observer.disconnect();
    if (turns) {
      this.observer.observe(this.root);
      this.observer.observe(turns);
    }
  };

  hide(): void {
    this.observer.disconnect();
    this.tab.hidden = true;
    this.root.classList.remove('reading-history');
    this.reset();
  }

  private reset(): void {
    this.request++;
    this.pinned = undefined;
    this.expand(false);
  }

  private expand(open: boolean): void {
    if (this.toggle.hidden) return;
    this.steps.hidden = !open;
    this.toggle.setAttribute('aria-expanded', String(open));
    if (open) this.update();
  }

  private position() {
    const turns = [...this.root.querySelectorAll<HTMLElement>('[data-turn]')];
    const top = this.root.getBoundingClientRect().top;
    const rows = turns.map(turn => Math.round(turn.getBoundingClientRect().top - top));
    // The first turn starts below the padding at the top of the chat.
    if (rows.length && !this.host.more()) rows[0] = -Math.round(this.root.scrollTop);
    // Following new output can move the selected message above the pane.
    // From inside its reply, the first step back must reach that message.
    let pinned = -1;
    if (this.pinned && this.top === this.root.scrollTop) {
      const index = turns.indexOf(this.pinned.turn);
      if (index >= 0 && rows[index]! >= this.pinned.minRow) pinned = index;
    }
    return { turns, rows, pinned };
  }

  update(): void {
    const height = this.root.clientHeight;
    this.tab.hidden = !height || this.root.scrollHeight <= height;
    const bottom = this.root.scrollTop + height >= this.root.scrollHeight - 1;
    this.root.classList.toggle('reading-history', !this.tab.hidden && !bottom);
    if (this.tab.hidden) {
      this.reset();
      return;
    }
    const fixed = getComputedStyle(this.tab).getPropertyValue('--fixed-nav').trim() === '1';
    if (fixed !== this.toggle.hidden) {
      this.toggle.hidden = fixed;
      this.steps.hidden = !fixed;
      this.toggle.setAttribute('aria-expanded', String(fixed));
    }
    if (this.steps.hidden) return;
    const { rows, pinned } = this.position();
    const state = barState(rows, 0, pinned, bottom);
    this.previous.disabled = !state.previous && !this.host.more();
    this.next.disabled = !state.next;
    this.latest.disabled = !state.latest;
  }

  private async step(direction: -1 | 1): Promise<void> {
    const { turns, rows, pinned } = this.position();
    const index = stepMark(rows, 0, pinned, direction);
    if (index === 'end') this.jump();
    else if (index !== null) this.jump(turns[index]);
    else if (this.host.more() && turns[0]) {
      const request = ++this.request;
      this.host.moved();
      if (!await this.host.earlier() || request !== this.request) return;
      const loaded = [...this.root.querySelectorAll<HTMLElement>('[data-turn]')];
      const previous = loaded[loaded.indexOf(turns[0]) - 1];
      if (previous) this.jump(previous);
    }
  }

  private jump(turn?: HTMLElement): void {
    this.request++;
    this.host.moved();
    if (!turn) {
      this.pinned = undefined;
      this.scrollTo(this.root.scrollHeight);
      return;
    }
    const first = !this.host.more() && turn === this.root.querySelector('[data-turn]');
    const top = this.root.scrollTop + turn.getBoundingClientRect().top - this.root.getBoundingClientRect().top;
    this.scrollTo(first ? 0 : top, turn);
  }

  // Record the position the browser accepted so the scroll event from a jump
  // or an automatic adjustment does not close the buttons.
  scrollTo(top: number, turn?: HTMLElement): void {
    this.root.scrollTop = top;
    this.top = this.root.scrollTop;
    if (turn) {
      // At reduced zoom the nearest physical pixel can put the message just above the pane.
      const row = Math.round(turn.getBoundingClientRect().top - this.root.getBoundingClientRect().top);
      this.pinned = { turn, minRow: Math.min(0, row) };
    }
    this.update();
  }
}
