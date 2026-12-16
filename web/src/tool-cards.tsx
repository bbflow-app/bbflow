import { render } from 'preact';
import { element } from './dom.js';
import { followField } from './keyboard.js';
import { profileSummary } from './model-choice.js';
import { getPlugin } from './plugins.js';
import { hasProfiles } from './profile-row.js';
import { toolChoices } from './tool-menu.js';
import type { Tool } from './protocol.js';
import type { ProfileChoices } from './settings-model.js';

type ToolPanel = 'launch' | 'continue';

// Both views bind their own choices to the same controls. Mount the controls
// once so that a tool change keeps focus and the list's scroll position.
export function mountToolPanels(): void {
  for (const prefix of ['launch', 'continue'] as const) {
    render(<>
      <select id={`${prefix}-tool`} aria-label="Tool" hidden />
      <div id={`${prefix}-tool-cards`} class="tool-cards" role="group" aria-label="Tool" />
      <div id={`${prefix}-options`} class="options-panel" role="group" aria-labelledby={`${prefix}-tool-name`}>
        <div id={`${prefix}-tool-name`} class="tool-heading" />
        <div id={`${prefix}-profiles`} class="profile-row" hidden>
          <span id={`${prefix}-profiles-label`} class="profile-label">Profile</span>
          <div id={`${prefix}-profile-chips`} class="profile-chips" role="group" aria-labelledby={`${prefix}-profiles-label`} />
        </div>
        <div id={`${prefix}-models`} class="model-fields" hidden />
        <div id={`${prefix}-inputs`} class="input-fields" hidden />
        <details class="form-help launch-command">
          <summary>Command preview</summary>
          <code id={`${prefix}-command`} />
        </details>
      </div>
    </>, element(`${prefix}-panel`, HTMLElement));
    followField(element(`${prefix}-options`, HTMLElement), element(`${prefix}-command`, HTMLElement));
  }
}

// A card of the tool cards. The empty ID is Shell. type is the plugin type, or empty for
// Shell. A disabled card is a tool that a draft keeps after the tool was turned off.
export interface ToolCardChoice { id: string; name: string; type: string; tool?: Tool | undefined; disabled?: boolean }

export function toolCardChoices(tools: readonly Tool[], shell: boolean): ToolCardChoice[] {
  return toolChoices(tools, shell).map(choice => {
    const tool = tools.find(item => item.id === choice.id);
    return { ...choice, type: tool?.type ?? '', tool };
  });
}

const builtinIcons = new Set(['agy', 'apple', 'claude', 'codex', 'pi']);
const badgeColors = ['#7a6fb0', '#9a5f8f', '#3f8fb0', '#a0524d', '#5c8a3a', '#8a6d3b'];

// Each external plugin keeps the same color across views.
function badgeColor(type: string): string {
  let hash = 0;
  for (const char of type) hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  return badgeColors[hash % badgeColors.length] ?? '#666a70';
}

export function showToolBadge(root: HTMLElement, name: string, type: string): void {
  render(<ToolBadge name={name} type={type} />, root);
}

export function ToolBadge({ name, type }: { name: string; type: string }) {
  if (!type || builtinIcons.has(type)) {
    return <img class="tool-badge" alt="" src={`/assets/tool-icons/${type || 'shell'}.svg`} />;
  }
  const icon = getPlugin(type)?.icon;
  if (icon) return <img class="tool-badge" alt="" src={icon} />;
  return <span class="tool-badge" aria-hidden="true" style={{ backgroundColor: badgeColor(type) }}>
    {(name.trim()[0] ?? '?').toUpperCase()}
  </span>;
}

// The tooltip shows the current choices or the default profile of another tool.
export function toolDetail(tool: Tool | undefined, selected: boolean, choices: ProfileChoices, chat = false): string {
  if (!tool) return '';
  if (!hasProfiles(tool)) return selected ? choices.model : '';
  if (selected) return profileSummary(getPlugin(tool.type), choices, chat);
  return tool.profiles.find(profile => profile.id === tool.defaultProfile)?.name ?? 'CLI default';
}

// ToolCards shows the tools of a draft or of the tool options dialog as cards. One
// click selects a tool. The view keeps its tool menu as the value, and a click selects
// the tool in that menu.
export class ToolCards {
  private readonly root: HTMLElement;
  private readonly heading: HTMLElement;
  private readonly options: HTMLElement;
  private selected: string | undefined;
  private index = -1;

  constructor(prefix: ToolPanel, private readonly pick: (id: string) => void) {
    this.root = element(`${prefix}-tool-cards`, HTMLElement);
    this.heading = element(`${prefix}-tool-name`, HTMLElement);
    this.options = element(`${prefix}-options`, HTMLElement);
    // A draft or dialog can open with a selection below the visible rows.
    new ResizeObserver(() => this.reveal()).observe(this.root);
  }

  private reveal(): void {
    const card = this.root.querySelector<HTMLElement>('[aria-pressed="true"]');
    if (!card || !this.root.clientHeight) return;
    const area = this.root.getBoundingClientRect(), rect = card.getBoundingClientRect();
    if (rect.top < area.top) this.root.scrollTop += rect.top - area.top;
    else if (rect.bottom > area.bottom) this.root.scrollTop += rect.bottom - area.bottom;
  }

  show(cards: readonly ToolCardChoice[], selected: string, choices: ProfileChoices, disabled = false, chat = false): void {
    render(<>{cards.map(card => {
      const on = card.id === selected;
      const detail = toolDetail(card.tool, on, choices, chat);
      return (
        <button key={card.id} type="button" class="tool-card" data-tool={card.id} aria-pressed={on}
          title={detail || undefined}
          disabled={disabled || !!card.disabled} onClick={() => { if (!on) this.pick(card.id); }}>
          <ToolBadge name={card.name} type={card.type} />
          <strong>{card.name}</strong>
        </button>
      );
    })}</>, this.root);
    const index = cards.findIndex(card => card.id === selected);
    const current = cards[index];
    render(current ? <><ToolBadge name={current.name} type={current.type} /><strong>{current.name}</strong></> : 'No tool', this.heading);
    if (selected !== this.selected) {
      this.options.scrollTop = 0;
      const preview = this.options.querySelector('details')!;
      preview.open = !!current && !hasProfiles(current.tool) && !getPlugin(current.type)?.inputs.length;
    }
    // A mode change can move the same tool to another row.
    if (index !== this.index || selected !== this.selected) this.reveal();
    this.selected = selected;
    this.index = index;
  }
}
