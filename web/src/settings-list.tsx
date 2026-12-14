import { Fragment, render, type ComponentChildren } from 'preact';
import { element } from './dom.js';

export interface SettingsItem {
  key: string;
  name: string;
  icon: ComponentChildren;
  detail: ComponentChildren;
  note: string;
  off?: boolean;
  titleOnly?: boolean;
}

// Both layouts use the same detail rows. A narrow window shows them all and
// scrolls to the selected row. A wide window shows just the selected row.
export class SettingsList {
  private readonly list: HTMLElement;
  private readonly rows: HTMLElement;
  private readonly jump: HTMLSelectElement | null;
  private current: string | undefined;

  constructor(kind: 'tool' | 'prompt', private readonly leave: (next: () => void) => void) {
    this.list = element(`${kind}-list`, HTMLElement);
    this.rows = element(kind === 'tool' ? 'settings-tools' : 'settings-prompt-groups', HTMLElement);
    this.jump = kind === 'tool' ? element('tool-jump', HTMLSelectElement) : null;
    if (this.jump) this.jump.onchange = event => {
      const select = event.currentTarget as HTMLSelectElement;
      this.select(select.value);
      select.value = '';
    };
  }

  update(items: SettingsItem[], preferred: string): void {
    if (!items.some(item => item.key === this.current)) {
      this.current = items.find(item => item.key === preferred)?.key ?? items[0]?.key;
    }
    render(<>{items.map((item, index) => <Fragment key={item.key}>
      {item.titleOnly && !items[index - 1]?.titleOnly && <h3 class="setting-label">Title only</h3>}
      <button type="button" data-choice={item.key} class={item.off ? 'off' : ''}
        onClick={() => this.leave(() => this.select(item.key))}>
        {item.icon}<span>{item.name}</span>{item.note && <small>{item.note}</small>}
      </button>
    </Fragment>)}</>, this.list);
    if (this.jump) render(<>
      <option value="" disabled selected>Jump to tool</option>
      {items.map(item => <option key={item.key} value={item.key}>{item.name}{item.titleOnly && ' · Title only'}</option>)}
    </>, this.jump);
    render(<>{items.map(item => item.detail)}</>, this.rows);
    this.markCurrent();
  }

  select(key: string): void {
    if (![...this.list.querySelectorAll('button')].some(button => button.dataset.choice === key)) return;
    this.current = key;
    this.markCurrent();
    const selected = this.rows.querySelector<HTMLElement>('[data-current]');
    selected?.scrollIntoView({ block: 'start' });
    this.list.querySelector('button[aria-current]')?.scrollIntoView({ block: 'nearest' });
  }

  private markCurrent(): void {
    for (const button of this.list.querySelectorAll('button')) {
      if (button.dataset.choice === this.current) button.setAttribute('aria-current', 'true');
      else button.removeAttribute('aria-current');
    }
    for (const row of this.rows.querySelectorAll<HTMLElement>('[data-detail]')) {
      row.toggleAttribute('data-current', row.dataset.detail === this.current);
    }
  }
}
