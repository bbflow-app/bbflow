import { render } from 'preact';
import { profileSummary } from './model-choice.js';
import { getPlugin } from './plugins.js';
import { hasProfiles } from './profile-row.js';
import type { Tool } from './protocol.js';
import type { ProfileChoices } from './settings-model.js';

// A card of the tool cards. The empty ID is Shell. type is the plugin type, or empty for
// Shell. A disabled card is a tool that a draft keeps after the tool was turned off.
export interface ToolCardChoice { id: string; name: string; type: string; tool?: Tool | undefined; disabled?: boolean }

// The built-in agent tools have colors of their own. Another plugin gets one of the
// other colors.
const builtinColors: Record<string, string> = { agy: '#4f7bd9', claude: '#c96f45', codex: '#3f9b7a', pi: '#b0913a' };
const badgeColors = ['#7a6fb0', '#9a5f8f', '#3f8fb0', '#a0524d', '#5c8a3a', '#8a6d3b'];

// badgeColor gives the color of the badge of a tool. The color comes from the plugin
// type, so each view shows a tool in the same color.
export function badgeColor(type: string): string {
  if (!type) return '#666a70';
  const builtin = builtinColors[type];
  if (builtin) return builtin;
  let hash = 0;
  for (const char of type) hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  return badgeColors[hash % badgeColors.length] ?? '#666a70';
}

function badgeText(name: string, type: string): string {
  return type ? (name.trim()[0] ?? '?').toUpperCase() : '$';
}

// The chat transcript inserts a badge into a DOM node.
export function toolBadge(name: string, type: string): HTMLElement {
  const badge = document.createElement('span');
  badge.className = 'tool-badge';
  badge.setAttribute('aria-hidden', 'true');
  badge.setAttribute('style', `--badge: ${badgeColor(type)}`);
  badge.textContent = badgeText(name, type);
  return badge;
}

export function ToolBadge({ name, type }: { name: string; type: string }) {
  return <span class="tool-badge" aria-hidden="true" style={{ '--badge': badgeColor(type) }}>
    {badgeText(name, type)}
  </span>;
}

// toolDetail is the second line of a card: the choices of the selected tool, or the
// default profile of another tool. Shell and a plugin without options have none.
export function toolDetail(tool: Tool | undefined, selected: boolean, choices: ProfileChoices): string {
  if (!tool || !hasProfiles(tool)) return 'No options';
  if (selected) return profileSummary(getPlugin(tool.type), choices);
  return tool.profiles.find(profile => profile.id === tool.defaultProfile)?.name ?? 'CLI defaults';
}

// ToolCards shows the tools of a draft or of the bar of a new terminal as cards. One
// click selects a tool. The view keeps its tool menu as the value, and a click selects
// the tool in that menu.
export class ToolCards {
  constructor(private readonly root: HTMLElement, private readonly pick: (id: string) => void) {}

  // Only the new terminal bar passes choices for a second line. The draft
  // shows the choices below the cards. A refresh keeps focus on the same tool.
  show(cards: readonly ToolCardChoice[], selected: string, choices: ProfileChoices | undefined, disabled = false): void {
    render(<>{cards.map(card => {
      const on = card.id === selected;
      return (
        <button key={card.id} type="button" class="tool-card" data-tool={card.id} aria-pressed={on}
          disabled={disabled || !!card.disabled} onClick={() => { if (!on) this.pick(card.id); }}>
          <ToolBadge name={card.name} type={card.type} />
          <span class="tool-card-text">
            <strong>{card.name}</strong>
            {choices && <small>{toolDetail(card.tool, on, choices)}</small>}
          </span>
        </button>
      );
    })}</>, this.root);
  }
}
