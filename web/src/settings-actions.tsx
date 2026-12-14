import type { ComponentChildren } from 'preact';

// Keep the menu inside the viewport even on the last row of a long list.
function MoreActions({ name, locked, children }: { name: string; locked: boolean; children: ComponentChildren }) {
  return <>
    <button class="setting-more" type="button" aria-label={`More actions for ${name}`} disabled={locked}
      onClick={event => {
        const button = event.currentTarget;
        const menu = button.nextElementSibling as HTMLElement;
        const rect = button.getBoundingClientRect();
        if (menu.matches(':popover-open')) {
          menu.hidePopover();
          return;
        }
        menu.showPopover({ source: button });
        menu.style.right = `${window.innerWidth - rect.right}px`;
        menu.style.top = `${rect.bottom + menu.offsetHeight <= window.innerHeight ? rect.bottom : rect.top - menu.offsetHeight}px`;
      }}>⋯</button>
    <div class="setting-menu" popover="auto" onClickCapture={event => {
      if (event.target instanceof HTMLButtonElement) event.currentTarget.hidePopover();
    }}>
      {children}
    </div>
  </>;
}

interface Actions {
  prefix: string;
  id: string;
  name: string;
  index: number;
  count: number;
  locked: boolean;
  edit(): void;
  move(offset: number): void;
  remove(): void;
  rename?: boolean;
  summary?: string;
}

export function SettingsActions({ prefix, id, name, index, count, locked, edit, move, remove, rename, summary }: Actions) {
  return <>
    <button type="button" class="setting-edit" id={`${prefix}-${rename ? 'rename' : 'edit'}-${id}`}
      aria-label={rename ? `Rename the group ${name}` : `Edit ${name}`} disabled={locked} onClick={edit}>
      {rename ? <span>{name}</span> : <>
        <span class="prompt-row-name">{name}</span>
        <span class="prompt-row-text">{summary}</span>
      </>}
    </button>
    <MoreActions name={name} locked={locked}>
      <button type="button" id={`${prefix}-move-up-${id}`} aria-label={`Move up ${name}`}
        disabled={locked || index === 0} onClick={() => move(-1)}>Move up</button>
      <button type="button" id={`${prefix}-move-down-${id}`} aria-label={`Move down ${name}`}
        disabled={locked || index === count - 1} onClick={() => move(1)}>Move down</button>
      <button type="button" class="danger" id={`${prefix}-remove-${id}`} aria-label={`Remove ${name}`}
        disabled={locked} onClick={remove}>Remove</button>
    </MoreActions>
  </>;
}
