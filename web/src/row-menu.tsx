// A row menu holds the actions of one row in the sidebar: a session row or a project
// heading. The ⋯ button of the row opens it, so a single click never runs an action. One
// row menu opens at a time. While it is open, the host keeps the buttons of the list. Thus
// a list refresh does not close the menu.

// run gets true when the user chose the item with the keyboard. danger marks an item that
// removes something. divider puts a line above the item.
export interface RowAction { label: string; run: (keyboard: boolean) => void; danger?: boolean; divider?: boolean; hidden?: boolean; disabled?: boolean }

// The class and the text of a ⋯ button that does not use the button of a session row.
export interface RowButton { className: string; text: string }

interface OpenMenu { box: HTMLElement; button: HTMLButtonElement; menu: HTMLElement }

// Show a confirmation as the tooltip of a ⋯ button.
function mark(button: HTMLButtonElement, text: string, up = false): void {
  button.dataset.tip = text;
  button.classList.add('tip-open');
  if (up) button.classList.add('tip-up');
}

export class RowMenus {
  private current: OpenMenu | null = null;
  // The confirmation that shows now, and the focus key of its ⋯ button.
  private confirmation: { key: string; text: string; up: boolean } | null = null;
  private confirmTimer: ReturnType<typeof setTimeout> | undefined;

  // closed runs after a menu closes. The host then applies the list changes that it kept.
  // A screen reader reads the confirmations from status.
  constructor(private readonly closed: () => void, private readonly status: HTMLElement) {
    document.addEventListener('click', event => {
      if (this.current && event.target instanceof Node && !this.current.box.contains(event.target)) this.close();
    });
  }

  get open(): boolean { return !!this.current; }

  // Status changes update the items in place while a menu stays open.
  render(name: string, focus: string, actions: RowAction[], look?: RowButton) {
    const title = `Actions for ${name}`;
    return (
      <span class="row-menu-box" onKeyDown={event => {
        if (this.current?.box !== event.currentTarget) return;
        const { menu, button } = this.current;
        if (event.key === 'Escape' || event.key === 'Tab') {
          if (event.key === 'Escape') event.preventDefault();
          this.close();
          button.focus();
        } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
          event.preventDefault();
          const shown = [...menu.querySelectorAll<HTMLButtonElement>('button:not([hidden]):not(:disabled)')];
          const index = shown.indexOf(document.activeElement as HTMLButtonElement);
          const step = event.key === 'ArrowDown' ? 1 : -1;
          shown[(index + step + shown.length) % shown.length]?.focus();
        }
      }} onFocusOut={event => {
        // WebKit can move focus to the sidebar before an item receives its click.
        const box = event.currentTarget, next = event.relatedTarget;
        if (this.current?.box === box && next instanceof Node && !box.contains(next) && !next.contains(box)) this.close();
      }}>
        <button class={look?.className ?? 'row-menu-button'} title={title} aria-label={title} aria-haspopup="menu"
          aria-expanded="false" data-focus={focus} hidden={actions.every(action => action.hidden)}
          ref={button => {
            if (button && this.confirmation?.key === focus) mark(button, this.confirmation.text, this.confirmation.up);
          }}
          onClick={event => {
            const button = event.currentTarget;
            if (this.current?.button === button) this.close();
            else this.show({ box: button.parentElement!, button, menu: button.parentElement!.querySelector<HTMLElement>('.row-menu')! });
          }}>
          {look ? look.text : <svg viewBox="0 0 20 20" aria-hidden="true">
            <circle cx="4.5" cy="10" r="1.4"/><circle cx="10" cy="10" r="1.4"/><circle cx="15.5" cy="10" r="1.4"/>
          </svg>}
        </button>
        <div class="row-menu" role="menu" aria-label={title} hidden>
          {actions.map(item => <>
            {item.divider && <div role="separator" />}
            <button role="menuitem" class={item.danger ? 'danger' : ''} hidden={!!item.hidden}
              disabled={!!item.disabled} data-disabled={item.disabled || undefined} onClick={event => {
              // Return focus before the action opens a dialog.
              this.current?.button.focus();
              this.close();
              item.run(event.detail === 0);
            }}>{item.label}</button>
          </>)}
        </div>
      </span>
    );
  }

  // Show a short confirmation of an item, such as a copy, as the tooltip of the ⋯ button
  // with the focus key key. The action can end after a list refresh replaced the button
  // that opened the menu, so the key selects the button.
  confirm(key: string, text: string): void {
    this.clear();
    let up = false;
    for (const button of document.querySelectorAll<HTMLButtonElement>('.row-menu-box > button')) {
      if (button.dataset.focus !== key) continue;
      // Show the confirmation above the button when the list has no room below it.
      const list = button.closest('#sessions')?.getBoundingClientRect();
      const rect = button.getBoundingClientRect();
      up = !!list && list.bottom - rect.bottom < 40 && rect.top - list.top >= 40;
      mark(button, text, up);
    }
    this.confirmation = { key, text, up };
    this.status.textContent = text;
    this.confirmTimer = setTimeout(() => this.clear(), 1800);
  }

  private clear(): void {
    clearTimeout(this.confirmTimer);
    this.confirmation = null;
    this.status.textContent = '';
    for (const button of document.querySelectorAll<HTMLButtonElement>('.row-menu-box > .tip-open')) {
      delete button.dataset.tip;
      button.classList.remove('tip-open', 'tip-up');
    }
  }

  close(): void {
    const current = this.current;
    if (!current) return;
    this.current = null;
    current.menu.hidden = true;
    current.button.setAttribute('aria-expanded', 'false');
    current.box.classList.remove('open', 'up');
    this.closed();
  }

  private show(next: OpenMenu): void {
    this.close();
    this.current = next;
    next.menu.hidden = false;
    next.button.setAttribute('aria-expanded', 'true');
    next.box.classList.add('open');
    // Open upward when the list has no room below the button.
    const list = next.box.closest('#sessions')?.getBoundingClientRect();
    const menu = next.menu.getBoundingClientRect();
    if (list && menu.bottom > list.bottom && menu.height < next.button.getBoundingClientRect().top - list.top) next.box.classList.add('up');
    next.menu.querySelector<HTMLButtonElement>('button:not([hidden]):not(:disabled)')?.focus();
  }
}
