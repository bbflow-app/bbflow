import { render } from 'preact';
import { element } from './dom.js';
import { profileSummary } from './model-choice.js';
import { getPlugin, hasModels, hasPermissions } from './plugins.js';
import type { Profile, Tool } from './protocol.js';
import { matchingProfile } from './settings-model.js';
import type { ProfileChoices } from './settings-model.js';

// hasProfiles tells if a tool can have profiles: a plugin tool whose plugin has models or
// permission modes. Shell and a plugin without these options have none.
export function hasProfiles(tool: Pick<Tool, 'type'> | undefined): boolean {
  const plugin = tool ? getPlugin(tool.type) : undefined;
  return hasModels(plugin) || hasPermissions(plugin);
}

// ProfileRow is the Profile row of a draft and of the tool options dialog. It shows the
// profiles of the selected tool, then Manage…, which opens Settings at the profiles of
// the tool. A profile is selected when the choices of the view match it, so a change in a
// menu can leave no profile selected. A click on a profile applies its choices. The row
// shows for each tool that can have profiles, also without profiles, so that Manage… is
// always there.
export class ProfileRow {
  private readonly row: HTMLElement;
  private readonly label: HTMLElement;
  private readonly chips: HTMLElement;

  constructor(prefix: string, private readonly host: { apply(profile: Profile): void; manage(tool: Tool): void }) {
    this.row = element(`${prefix}-profiles`, HTMLElement);
    this.label = element(`${prefix}-profiles-label`, HTMLElement);
    this.chips = element(`${prefix}-profile-chips`, HTMLElement);
  }

  // show renders the row for tool with the choices of the view. disabled turns the buttons
  // off, as for the other fields of the view. A refresh with the same content changes
  // nothing, and a new render keeps the focus on the button of the same profile.
  show(tool: Tool | undefined, choices: ProfileChoices, disabled = false): void {
    const visible = !!tool && hasProfiles(tool);
    this.row.hidden = !visible;
    if (!tool || !visible) {
      render(null, this.chips);
      return;
    }
    const plugin = getPlugin(tool.type);
    const selected = matchingProfile(tool.profiles, choices);
    const custom = !selected && (choices.model || choices.effort || choices.permission);
    this.label.textContent = custom ? 'Profile · Custom' : 'Profile';
    render(<>
      <div class="profile-choices">{tool.profiles.map(profile =>
        <button key={profile.id} type="button" class="profile-chip" data-profile={profile.id} disabled={disabled}
          title={profileSummary(plugin, profile)} aria-pressed={profile === selected}
          onClick={() => this.host.apply(profile)}>{profile.name}</button>
      )}</div>
      <button type="button" class="link-button profile-manage" data-profile="" disabled={disabled}
        aria-label={`Manage the profiles of ${tool.name}`} onClick={() => this.host.manage(tool)}>Manage…</button>
    </>, this.chips);
  }
}
