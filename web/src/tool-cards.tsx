import { render } from 'preact';
import { profileSummary } from './model-choice.js';
import { getPlugin } from './plugins.js';
import { hasProfiles } from './profile-row.js';
import type { Tool } from './protocol.js';
import type { ProfileChoices } from './settings-model.js';

// A card of the tool cards. The empty ID is Shell. type is the plugin type, or empty for
// Shell. A disabled card is a tool that a draft keeps after the tool was turned off.
export interface ToolCardChoice { id: string; name: string; type: string; tool?: Tool | undefined; disabled?: boolean }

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

// toolDetail is the second line of a card: the choices of the selected tool, or the
// default profile of another tool. Shell and a plugin without options have none.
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
  constructor(private readonly root: HTMLElement, private readonly pick: (id: string) => void) {}

  // Only the tool options dialog passes choices for a second line. The draft
  // shows the choices below the cards. A refresh keeps focus on the same tool.
  show(cards: readonly ToolCardChoice[], selected: string, choices: ProfileChoices | undefined, disabled = false, chat = false): void {
    render(<>{cards.map(card => {
      const on = card.id === selected;
      const detail = choices && toolDetail(card.tool, on, choices, chat);
      return (
        <button key={card.id} type="button" class="tool-card" data-tool={card.id} aria-pressed={on}
          disabled={disabled || !!card.disabled} onClick={() => { if (!on) this.pick(card.id); }}>
          <ToolBadge name={card.name} type={card.type} />
          <span class="tool-card-text">
            <strong>{card.name}</strong>
            {detail && <small>{detail}</small>}
          </span>
        </button>
      );
    })}</>, this.root);
  }
}
