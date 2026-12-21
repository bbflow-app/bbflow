import type { Profile, Prompt, PromptGroup, Settings, TitleTool, Tool } from './protocol.js';

// A tool edit applies only the fields that the user changed. The profiles of the tool
// have their own changes, so a tool edit keeps the profiles of the settings.
export function mergeToolEdit(tools: Tool[], edited: Tool, original: Tool): Tool[] {
  const index = tools.findIndex(tool => tool.id === edited.id);
  const current = tools[index];
  if (!current) throw new Error('This tool was removed in another view.');
  const updated = [...tools];
  const field = <K extends 'path' | 'firstMessage'>(key: K) => edited[key] === original[key] ? current[key] : edited[key];
  updated[index] = { ...current, path: field('path'), firstMessage: field('firstMessage') };
  return updated;
}

// The title tool is not a default. It saves alone, after its test.
export type Defaults = Pick<Settings, 'appearance' | 'chat' | 'defaultTool' | 'worktree' | 'base' | 'updateCheck'>;
export type SettingsChange = (settings: Settings) => Settings;

// The names of the defaults in the status of the Settings view.
export const defaultLabels: Record<keyof Defaults, string> = {
  appearance: 'Appearance',
  chat: 'Default session mode',
  defaultTool: 'Default tool',
  worktree: 'Worktree default',
  base: 'Starting branch or commit',
  updateCheck: 'Update check',
};

// statusText is the status of the Settings view. unsaved names each entry that is not
// saved, so that the user knows which field to complete or restore.
export function statusText(saving: boolean, unsaved: string[]): string {
  if (saving) return 'Saving…';
  return unsaved.length ? `Not saved: ${unsaved.join(', ')}` : '';
}

// toolEdit is the change that saves an edit of original.
export function toolEdit(edited: Tool, original: Tool): SettingsChange {
  return settings => ({ ...settings, tools: mergeToolEdit(settings.tools, edited, original) });
}

// fallbackTool is the default tool after the default tool turns off or leaves the list:
// Shell when it is on, else the first other tool that is on. It is null when no tool is
// left. It matches history.FallbackTool.
export function fallbackTool(settings: Settings, leaving: string): string | null {
  if (!settings.shellOff && leaving !== '') return '';
  return settings.tools.find(tool => tool.enabled && tool.id !== leaving)?.id ?? null;
}

// nextDefault returns the default tool of the settings after the tool with the ID turns
// off or leaves the list.
function nextDefault(settings: Settings, id: string): string {
  if (settings.defaultTool !== id) return settings.defaultTool;
  const fallback = fallbackTool(settings, id);
  if (fallback === null) throw new Error('This is the only tool that is on. Turn on another tool first.');
  return fallback;
}

// toolSwitch is the change that turns a tool on or off. The empty ID is Shell. A tool that
// is off cannot be the default tool, so turning off the default tool selects the
// fallback tool.
export function toolSwitch(id: string, enabled: boolean): SettingsChange {
  return settings => {
    const defaultTool = enabled ? settings.defaultTool : nextDefault(settings, id);
    if (id === '') return { ...settings, shellOff: !enabled, defaultTool };
    const index = settings.tools.findIndex(tool => tool.id === id);
    if (index < 0) throw new Error('This tool was removed in another view.');
    const tools = [...settings.tools];
    tools[index] = { ...tools[index]!, enabled };
    return { ...settings, tools, defaultTool };
  };
}

// The limits of the saved prompts and their groups. The server checks them too.
export const maxPrompts = 100;
export const maxPromptBytes = 16 * 1024;
export const maxPromptGroups = 50;

// duplicatePromptName tells if a prompt other than id has the name, without regard to
// case. The server rejects such a list, because the ＋ menu shows prompts by name. The
// names are unique in all groups, so a move to another group never makes a duplicate.
export function duplicatePromptName(prompts: Prompt[], name: string, id: string): boolean {
  const key = name.toLowerCase();
  return prompts.some(prompt => prompt.id !== id && prompt.name.toLowerCase() === key);
}

// duplicateGroupName tells if a group other than id has the name, without regard to case.
export function duplicateGroupName(groups: PromptGroup[], name: string, id: string): boolean {
  const key = name.toLowerCase();
  return groups.some(group => group.id !== id && group.name.toLowerCase() === key);
}

export const duplicatePromptError = 'Another prompt has this name. Enter a different name.';
export const duplicateGroupError = 'Another group has this name. Enter a different name.';
const removedPromptError = 'This prompt was removed in another view.';
const removedGroupError = 'This group was removed in another view. Choose another group.';

// nameProblem checks a name of a prompt or a group. The server counts the characters of
// a name as code points, as [...name] does.
function nameProblem(name: string): string | null {
  if (!name) return 'Enter a name.';
  if ([...name].length > 200) return 'Use a name of at most 200 characters.';
  if (/\p{Cc}/u.test(name)) return 'Remove the control characters from the name, such as a tab.';
  return null;
}

// promptProblem checks the entry of the prompt editor before a request. It returns the
// first problem and the field to correct, or null.
export function promptProblem(prompts: Prompt[], name: string, text: string, id: string): { field: 'name' | 'text'; message: string } | null {
  const named = nameProblem(name);
  if (named) return { field: 'name', message: named };
  if (duplicatePromptName(prompts, name, id)) return { field: 'name', message: duplicatePromptError };
  if (!text.trim()) return { field: 'text', message: 'Enter the text of the prompt.' };
  if (new TextEncoder().encode(text).length > maxPromptBytes) return { field: 'text', message: 'The text of a prompt can have at most 16 KiB.' };
  if (/[\x00-\x08\x0b-\x1f\x7f-\x9f]/.test(text)) return { field: 'text', message: 'Remove the control characters from the text. Tabs and new lines are allowed.' };
  if (!prompts.some(prompt => prompt.id === id) && prompts.length >= maxPrompts) return { field: 'name', message: `You can save at most ${maxPrompts} prompts. Remove a prompt first.` };
  return null;
}

// groupProblem checks the name of a new or renamed group, or null.
export function groupProblem(groups: PromptGroup[], name: string, id: string): string | null {
  const named = nameProblem(name);
  if (named) return named;
  if (duplicateGroupName(groups, name, id)) return duplicateGroupError;
  if (!groups.some(group => group.id === id) && groups.length >= maxPromptGroups) return `You can save at most ${maxPromptGroups} groups. Remove a group first.`;
  return null;
}

// groupPrompts lists the prompts of a group, or of the top level for the empty ID, in
// their order.
export function groupPrompts(prompts: Prompt[], group: string): Prompt[] {
  return prompts.filter(prompt => prompt.group === group);
}

// withGroup adds a new group, unless the settings have it. An earlier attempt of the same
// save can have added it before its reply was lost.
function withGroup(groups: PromptGroup[], group: PromptGroup | undefined): PromptGroup[] {
  if (!group || groups.some(candidate => candidate.id === group.id)) return groups;
  if (duplicateGroupName(groups, group.name, group.id)) throw new Error(duplicateGroupError);
  return [...groups, group];
}

// promptEdit is the change that adds a prompt, or that saves an edit of original. An
// edit applies only the fields that the user changed, as for the tools. It checks the
// name against the settings of each attempt, because another view can save the name
// first. An add can find its own ID when an earlier attempt saved but its reply did not
// come. The entry of the new attempt then replaces that prompt. newGroup is a group that
// the editor adds for the prompt. A prompt that gets another group goes to the end of
// that group.
export function promptEdit(edited: Prompt, original?: Prompt, newGroup?: PromptGroup): SettingsChange {
  return settings => {
    const prompts = [...settings.prompts];
    const promptGroups = withGroup(settings.promptGroups, newGroup);
    const index = prompts.findIndex(prompt => prompt.id === edited.id);
    let next = edited;
    if (original) {
      const current = prompts[index];
      if (!current) throw new Error(removedPromptError);
      next = {
        id: current.id,
        name: edited.name === original.name ? current.name : edited.name,
        text: edited.text === original.text ? current.text : edited.text,
        group: edited.group === original.group ? current.group : edited.group,
      };
    }
    if (next.name !== original?.name && duplicatePromptName(prompts, next.name, next.id)) throw new Error(duplicatePromptError);
    if (next.group && !promptGroups.some(group => group.id === next.group)) throw new Error(removedGroupError);
    if (index >= 0 && prompts[index]!.group === next.group) prompts[index] = next;
    else {
      if (index >= 0) prompts.splice(index, 1);
      prompts.push(next);
    }
    return { ...settings, prompts, promptGroups };
  };
}

// promptRemoval is the change that removes a prompt.
export function promptRemoval(id: string): SettingsChange {
  return settings => ({ ...settings, prompts: settings.prompts.filter(prompt => prompt.id !== id) });
}

// promptMove is the change that moves a prompt up in its group, with a negative offset,
// or down. The prompt changes its place with the next prompt of the same group, so the
// other groups keep their order.
export function promptMove(id: string, offset: number): SettingsChange {
  return settings => {
    const prompts = [...settings.prompts];
    const index = prompts.findIndex(prompt => prompt.id === id);
    if (index < 0) throw new Error(removedPromptError);
    const prompt = prompts[index]!;
    const places = prompts.flatMap((candidate, place) => candidate.group === prompt.group ? [place] : []);
    const destination = places[places.indexOf(index) + offset];
    if (destination === undefined) return settings;
    [prompts[index], prompts[destination]] = [prompts[destination]!, prompt];
    return { ...settings, prompts };
  };
}

// groupEdit is the change that adds a group, or that renames original.
export function groupEdit(edited: PromptGroup, original?: PromptGroup): SettingsChange {
  return settings => {
    const promptGroups = [...settings.promptGroups];
    const index = promptGroups.findIndex(group => group.id === edited.id);
    if (original && index < 0) throw new Error('This group was removed in another view.');
    if (duplicateGroupName(promptGroups, edited.name, edited.id)) throw new Error(duplicateGroupError);
    if (index >= 0) promptGroups[index] = edited;
    else promptGroups.push(edited);
    return { ...settings, promptGroups };
  };
}

// groupMove is the change that moves a group up, with a negative offset, or down.
export function groupMove(id: string, offset: number): SettingsChange {
  return settings => {
    const promptGroups = [...settings.promptGroups];
    const index = promptGroups.findIndex(group => group.id === id);
    if (index < 0) throw new Error('This group was removed in another view.');
    const destination = index + offset;
    if (destination < 0 || destination >= promptGroups.length) return settings;
    const [group] = promptGroups.splice(index, 1);
    promptGroups.splice(destination, 0, group!);
    return { ...settings, promptGroups };
  };
}

// groupRemoval is the change that removes a group. It removes the prompts in remove,
// which the user confirmed. The other prompts of the group go to the end of destination,
// a group ID or the top level, in their order. A prompt that another view added to the
// group after the confirmation thus stays.
export function groupRemoval(id: string, destination: string, remove: string[] = []): SettingsChange {
  return settings => {
    if (!settings.promptGroups.some(group => group.id === id)) return settings;
    if (destination && !settings.promptGroups.some(group => group.id === destination && group.id !== id)) throw new Error(removedGroupError);
    const moved = settings.prompts.filter(prompt => prompt.group === id && !remove.includes(prompt.id)).map(prompt => ({ ...prompt, group: destination }));
    return {
      ...settings,
      promptGroups: settings.promptGroups.filter(group => group.id !== id),
      prompts: [...settings.prompts.filter(prompt => prompt.group !== id), ...moved],
    };
  };
}

export function samePrompts(a: Prompt[], b: Prompt[]): boolean {
  return a.length === b.length && a.every((prompt, index) => {
    const other = b[index]!;
    return prompt.id === other.id && prompt.name === other.name && prompt.text === other.text && prompt.group === other.group;
  });
}

export function samePromptGroups(a: PromptGroup[], b: PromptGroup[]): boolean {
  return a.length === b.length && a.every((group, index) => group.id === b[index]!.id && group.name === b[index]!.name);
}

// The most profiles of one tool. It matches history.maxProfiles.
export const maxProfiles = 50;
export const duplicateProfileError = 'This tool has another profile with this name. Enter a different name.';
const removedProfileError = 'This profile was removed in another view.';

// The choices of a profile, of a draft, or of a new terminal.
export type ProfileChoices = Pick<Profile, 'model' | 'effort' | 'permission'>;
export const noChoices: ProfileChoices = { model: '', effort: '', permission: '' };

const sameChoices = (a: ProfileChoices, b: ProfileChoices) => a.model === b.model && a.effort === b.effort && a.permission === b.permission;

// matchingProfile is the first profile with the choices, or undefined. The Profile row of
// a draft selects it. After a change in a menu, no profile can match.
export function matchingProfile(profiles: readonly Profile[], choices: ProfileChoices): Profile | undefined {
  return profiles.find(profile => sameChoices(profile, choices));
}

// defaultProfileChoices are the choices of the default profile of a tool. A tool without a
// default profile and Shell get no choices, so the CLI uses its own defaults.
export function defaultProfileChoices(tool: Pick<Tool, 'profiles' | 'defaultProfile'> | undefined): ProfileChoices {
  const profile = tool?.defaultProfile ? tool.profiles.find(candidate => candidate.id === tool.defaultProfile) : undefined;
  return profile ? { model: profile.model, effort: profile.effort, permission: profile.permission } : { ...noChoices };
}

// duplicateProfileName tells if a profile other than id has the name, without regard to
// case. The names are unique in one tool. Two tools can have the same name.
function duplicateProfileName(profiles: readonly Profile[], name: string, id: string): boolean {
  const key = name.toLowerCase();
  return profiles.some(profile => profile.id !== id && profile.name.toLowerCase() === key);
}

// profileProblem checks the name of a new or edited profile of a tool before a request,
// or null.
export function profileProblem(profiles: readonly Profile[], name: string, id: string): string | null {
  const named = nameProblem(name);
  if (named) return named;
  if (duplicateProfileName(profiles, name, id)) return duplicateProfileError;
  if (!profiles.some(profile => profile.id === id) && profiles.length >= maxProfiles) return `A tool has at most ${maxProfiles} profiles. Remove a profile first.`;
  return null;
}

// withTool applies change to the profiles of the tool id. It fails when another view
// removed the tool.
function withTool(settings: Settings, id: string, change: (tool: Tool) => Tool): Settings {
  const index = settings.tools.findIndex(tool => tool.id === id);
  const tool = settings.tools[index];
  if (!tool) throw new Error('This tool was removed in another view.');
  const tools = [...settings.tools];
  tools[index] = change(tool);
  return { ...settings, tools };
}

// profileEdit is the change that adds a profile to a tool, or that saves an edit of
// original. An edit applies only the fields that the user changed, as a tool edit does.
// The model and the effort count as one field, because the effort belongs to the model.
// The name and the permission mode are separate fields. The change checks the name
// against the settings of each attempt, because another view can save the name first.
// An add can find its own ID when an earlier attempt saved but its reply did not come.
// The entry of the new attempt then replaces that profile.
export function profileEdit(toolId: string, edited: Profile, original?: Profile): SettingsChange {
  return settings => withTool(settings, toolId, tool => {
    const profiles = [...tool.profiles];
    const index = profiles.findIndex(profile => profile.id === edited.id);
    let next = edited;
    if (original) {
      const current = profiles[index];
      if (!current) throw new Error(removedProfileError);
      const model = edited.model !== original.model || edited.effort !== original.effort ? edited : current;
      next = {
        id: current.id,
        name: edited.name === original.name ? current.name : edited.name,
        model: model.model,
        effort: model.effort,
        permission: edited.permission === original.permission ? current.permission : edited.permission,
      };
    }
    if (next.name !== original?.name && duplicateProfileName(profiles, next.name, next.id)) throw new Error(duplicateProfileError);
    if (index >= 0) profiles[index] = next;
    else profiles.push(next);
    return { ...tool, profiles };
  });
}

// profileRemoval is the change that removes a profile. A tool whose default profile goes
// starts with the defaults of the CLI.
export function profileRemoval(toolId: string, id: string): SettingsChange {
  return settings => withTool(settings, toolId, tool => ({
    ...tool,
    profiles: tool.profiles.filter(profile => profile.id !== id),
    defaultProfile: tool.defaultProfile === id ? '' : tool.defaultProfile,
  }));
}

// profileMove is the change that moves a profile up, with a negative offset, or down.
export function profileMove(toolId: string, id: string, offset: number): SettingsChange {
  return settings => withTool(settings, toolId, tool => {
    const profiles = [...tool.profiles];
    const index = profiles.findIndex(profile => profile.id === id);
    if (index < 0) throw new Error(removedProfileError);
    const destination = index + offset;
    if (destination < 0 || destination >= profiles.length) return tool;
    const [profile] = profiles.splice(index, 1);
    profiles.splice(destination, 0, profile!);
    return { ...tool, profiles };
  });
}

// defaultProfileChange is the change that makes a profile the default of its tool, or
// that clears the default with the empty ID.
export function defaultProfileChange(toolId: string, id: string): SettingsChange {
  return settings => withTool(settings, toolId, tool => {
    if (id && !tool.profiles.some(profile => profile.id === id)) throw new Error(removedProfileError);
    return { ...tool, defaultProfile: id };
  });
}

function sameProfiles(a: readonly Profile[], b: readonly Profile[]): boolean {
  return a.length === b.length && a.every((profile, index) => {
    const other = b[index]!;
    return profile.id === other.id && profile.name === other.name && sameChoices(profile, other);
  });
}

// The two values of remote access. Each has its own field in Settings.
export type RemoteKey = 'remoteHost' | 'remoteLogin';
export type RemoteValues = Pick<Settings, RemoteKey>;

// remoteValue gives the value that the server saves for the text of a field. The server
// saves the host name in lower case, and it removes the spaces around each value.
export function remoteValue(key: RemoteKey, text: string): string {
  return key === 'remoteHost' ? text.trim().toLowerCase() : text.trim();
}

// RemoteChanged is the failure of a click that turns remote access on after another
// client changed the host name or the login. The message names the saved values. A
// second click turns remote access on for them.
export class RemoteChanged extends Error {
  constructor(settings: Settings) {
    const host = settings.remoteHost || 'none';
    const login = settings.remoteLogin || 'none';
    super(`Another view changed remote access. The saved host name is ${host}, and the saved login is ${login}. Turn the switch on again to use them.`);
  }
}

// The server calls of the Settings saves. conflict tells a rejected save that another
// save can cause, such as a revision change.
export interface SettingsService {
  save(settings: Settings): Promise<Settings>;
  get(): Promise<Settings>;
  conflict(error: unknown): boolean;
}

// NewestSettings accepts settings that are not older than the settings that it accepted
// last. The server runs the calls of a tab at the same time, so a reply can come after a
// newer one.
export class NewestSettings {
  private revision = -1;

  accept(settings: { revision: number }): boolean {
    if (settings.revision < this.revision) return false;
    this.revision = settings.revision;
    return true;
  }
}

// SettingsSaves runs the saves of one Settings view one at a time. Each save applies its
// change to the latest saved settings. After a conflict, it applies the change again to
// the latest settings. Pending defaults save together. The port and remote access each
// save alone, so a rejected value never joins a save of another setting.
export class SettingsSaves {
  saved: Settings | null = null;
  // A default stays pending until a save with its value succeeds.
  readonly defaults: Partial<Defaults> = {};
  // The pending defaults that the last save of them rejected. No save of them runs.
  readonly rejected = new Set<keyof Defaults>();
  writes = 0;
  private queue = Promise.resolve();

  // changed runs after a change of saved. status runs when writes changes.
  constructor(private readonly service: SettingsService, private readonly changed: () => void, private readonly status: () => void) {}

  enqueue(write: () => Promise<void>): Promise<void> {
    this.writes++;
    this.status();
    const result = this.queue.then(write).finally(() => {
      this.writes--;
      this.status();
    });
    this.queue = result.catch(() => {});
    return result;
  }

  async save(change: SettingsChange): Promise<void> {
    if (!this.saved) throw new Error('Settings are unavailable.');
    for (let attempt = 0; ; attempt++) {
      const saved = this.saved;
      const next = change(saved);
      if (sameSettings(next, saved)) return;
      try {
        this.update(await this.service.save(next));
        return;
      } catch (error) {
        if (!this.service.conflict(error) || attempt === 2) throw error;
        const latest = await this.service.get().catch(() => null);
        if (!latest || latest.revision === saved.revision) throw error;
        // A read can reply after a newer title tool change. Keep the newer settings.
        this.update(latest);
      }
    }
  }

  saveDefault<K extends keyof Defaults>(key: K, value: Defaults[K]): Promise<void> {
    this.defaults[key] = value;
    this.rejected.delete(key);
    return this.enqueue(async () => {
      const defaults = { ...this.defaults };
      const keys = Object.keys(defaults) as (keyof Defaults)[];
      try {
        await this.save(settings => {
          const next = { ...settings, ...defaults };
          if (next.defaultTool && !next.tools.some(tool => tool.id === next.defaultTool)) next.defaultTool = settings.defaultTool;
          return next;
        });
      } catch (error) {
        for (const key of keys) {
          if (this.defaults[key] === defaults[key]) this.rejected.add(key);
        }
        throw error;
      }
      for (const key of keys) {
        if (this.defaults[key] !== defaults[key]) continue;
        delete this.defaults[key];
        this.rejected.delete(key);
      }
    });
  }

  // discard removes a pending default, so that it does not join a later save. A save
  // that already runs keeps its copy of the value.
  discard(key: keyof Defaults): void {
    delete this.defaults[key];
    this.rejected.delete(key);
  }

  // discardRejected removes each default that a save rejected. A default that waits for
  // its save, or whose save runs, stays.
  discardRejected(): void {
    for (const key of [...this.rejected]) this.discard(key);
  }

  savePort(port: number): Promise<void> {
    return this.enqueue(() => this.save(settings => ({ ...settings, port })));
  }

  // Each value of remote access saves alone, as the port does. The save keeps the other
  // value of the latest settings. Thus a view with an earlier login cannot restore a
  // login that another view removed.
  saveRemoteValue(key: RemoteKey, value: string): Promise<void> {
    return this.enqueue(() => this.save(settings => ({ ...settings, [key]: value })));
  }

  // The switch of remote access saves alone. It keeps the saved host name and login.
  // Turning it on admits the remote requests for them. Thus it needs the values that the
  // view showed at the click, shown. When the saved values differ, also after a change
  // in another view, the save fails with RemoteChanged. Turning the switch off needs no
  // check.
  saveRemoteSwitch(remoteOn: boolean, shown: RemoteValues): Promise<void> {
    return this.enqueue(() => this.save(settings => {
      if (remoteOn && !settings.remoteOn && (settings.remoteHost !== shown.remoteHost || settings.remoteLogin !== shown.remoteLogin)) {
        throw new RemoteChanged(settings);
      }
      return { ...settings, remoteOn };
    }));
  }

  // update takes the settings that a request outside the queue saved, such as a title
  // tool change. Only a newer revision applies, so a late reply cannot undo a later save.
  update(settings: Settings): void {
    if (this.saved && settings.revision <= this.saved.revision) return;
    this.saved = settings;
    this.changed();
  }
}

// failedTitleChange tells what to do after a failed title tool change. tool is the tool
// of the change. before is the saved title tool at the start of the change, and after is
// the saved title tool after it, or null when the read failed. When another change of the
// title tool saved meanwhile, the tool can have no fault, so the text tells about that
// change.
export function failedTitleChange(tool: string, before: string, after: string | null): string {
  if (after !== null && after !== before) return 'Another change of the title tool saved during the test.';
  return tool !== 'none' ? 'Fix the problem, then click Save and test again.' : '';
}

// The revision tracks saves. The other fields determine if a save is necessary. A
// settings save keeps the saved title tool, so it is not among them.
export function sameSettings(a: Settings, b: Settings): boolean {
  return a.appearance === b.appearance && a.defaultTool === b.defaultTool && !!a.shellOff === !!b.shellOff &&
    !!a.chat === !!b.chat && a.worktree === b.worktree && a.base === b.base &&
    a.updateCheck === b.updateCheck && a.port === b.port &&
    a.remoteOn === b.remoteOn && a.remoteHost === b.remoteHost && a.remoteLogin === b.remoteLogin && sameTools(a.tools, b.tools) &&
    samePrompts(a.prompts ?? [], b.prompts ?? []) && samePromptGroups(a.promptGroups ?? [], b.promptGroups ?? []);
}

// parsePort reads the Port field. An empty field selects the automatic port, 0. Text
// that is not a whole number from 1024 to 65535, or 0, gives null. The server checks the
// range too, and it rejects the ports that browsers refuse.
export function parsePort(text: string): number | null {
  const value = text.trim();
  if (!value) return 0;
  if (!/^\d{1,5}$/.test(value)) return null;
  const port = Number(value);
  return port === 0 || (port >= 1024 && port <= 65535) ? port : null;
}

// portText shows a saved port in the Port field. The automatic port shows an empty field.
export function portText(port: number): string {
  return port ? String(port) : '';
}

// FieldEdit keeps the state of a text field that saves on Enter or blur, such as Port.
// format gives the text of a saved value. A render shows the saved value only when the
// field has no edit. During a save, each input is an edit, also when its text is the
// same as the earlier value. A save clears the edit only when no input came after the
// save started.
export class FieldEdit<T> {
  text = '';
  edited = false;
  private inputs = 0;
  private saving = 0;

  constructor(private readonly format: (saved: T) => string) {}

  input(text: string, saved: T): void {
    this.inputs++;
    this.text = text;
    this.edited = this.saving > 0 || text !== this.format(saved);
  }

  render(saved: T): string {
    if (!this.edited) this.text = this.format(saved);
    return this.text;
  }

  // reset discards the edit, so that the field shows the saved value again. A running
  // save is then not current, and its reply does not change the error of the field.
  reset(): void {
    this.inputs++;
    this.edited = false;
  }

  // begin returns the token for done.
  begin(): number {
    this.saving++;
    return this.inputs;
  }

  // done tells if the save is current: no input came after the save started. Only a
  // current save changes the error of the field. Thus a late reply keeps the error of a
  // newer edit.
  done(token: number, saved: boolean): boolean {
    this.saving--;
    const current = token === this.inputs;
    if (saved && current) this.edited = false;
    return current;
  }
}

// portStatus tells which port the server uses now and when the saved port applies.
export function portStatus(saved: number, current: number): string {
  if (!saved) return `The server uses port ${current} now.`;
  if (saved === current) return `The server uses port ${current}.`;
  return `The server uses port ${current} now. It uses port ${saved} after the next server start, when no other program uses that port.`;
}

// remoteStatus warns when the saved switch is on without both values. The switch and
// the values are independent.
export function remoteStatus(on: boolean, host: string, login: string): string {
  return on && !(host && login) ? 'The switch is on, but remote access needs both the host name and the login.' : '';
}

export function sameTools(a: Tool[], b: Tool[]): boolean {
  return a.length === b.length && a.every((tool, index) => {
    const other = b[index]!;
    return tool.id === other.id && tool.name === other.name && tool.command === other.command &&
      tool.type === other.type && tool.origin === other.origin && tool.defaultProfile === other.defaultProfile && sameProfiles(tool.profiles, other.profiles) &&
      tool.enabled === other.enabled && tool.path === other.path && tool.firstMessage === other.firstMessage;
  });
}

// The state of the title tool controls. shown is the tool in the list, and saved is the
// saved tool. busy reports a running title test or title tool change. command is the
// exact command of the tool. Test needs the saved tool, other than none, and no busy
// state. testShown shows Test. None has nothing to test. A save of another setting does
// not change this state.
export function titleControls(tools: TitleTool[], shown: string, saved: string, busy: boolean):
  { command: string; test: boolean; testShown: boolean; select: boolean } {
  const tool = tools.find(tool => tool.id === shown);
  return {
    command: tool?.command ?? '',
    test: shown !== 'none' && shown === saved && !busy,
    testShown: shown !== 'none',
    select: !busy,
  };
}
