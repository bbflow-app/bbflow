import { render } from 'preact';
import { element } from './dom.js';
import { currentPluginsRevision, getPlugin, hasDynamicModels, hasModels, hasPermissions, onPluginsChanged } from './plugins.js';
import { call, errorMessage } from './protocol.js';
import type { ChatTurns, PluginDescriptor, ServerInfo, ToolModels } from './protocol.js';

export function effortName(effort: string): string {
  if (effort === 'xhigh') return 'XHigh';
  return effort ? effort[0]!.toUpperCase() + effort.slice(1) : effort;
}

export interface Choice { value: string; label: string }

export function permissionLabel(plugin: PluginDescriptor | undefined, value: string, chat = false): string {
  if (chat && plugin?.id === 'codex' && value === 'ask') return 'Workspace write';
  return plugin?.permissions?.find(mode => mode.value === value)?.label ?? value;
}

export function permissionHelp(type: string, permission: string, resume: boolean): string {
  if (type === 'codex') {
    if (resume && !permission) return 'Codex can keep the previous permissions, including Full Access.';
    if (permission === 'ask' || permission === 'read-only') return 'Codex denies actions that need approval in chat.';
  }
  if (type === 'pi' && permission === 'read-only') return 'Only read, grep, find and ls are available. Extensions and MCP are off.';
  if (type === 'claude' && !['bypass-permissions', 'dont-ask'].includes(permission)) return 'Claude Code denies actions that need approval in chat.';
  return '';
}

// permissionChoices lists the permission modes of a plugin. The first choice, the CLI
// default, adds no option. A saved mode that the list does not have stays a choice so
// the view shows it.
export function permissionChoices(plugin: PluginDescriptor | undefined, permission = '', chat = false): Choice[] {
  const choices: Choice[] = [{ value: '', label: 'CLI default' }];
  for (const mode of plugin?.permissions ?? []) choices.push({ value: mode.value, label: permissionLabel(plugin, mode.value, chat) });
  if (permission && !choices.some(choice => choice.value === permission)) choices.push({ value: permission, label: permission });
  return choices;
}

// profileSummary is the short text of the choices of a profile, such as
// "opus · High · Auto". A profile without choices uses the defaults of the CLI.
export function profileSummary(plugin: PluginDescriptor | undefined, choices: { model: string; effort: string; permission: string }, chat = false): string {
  const permission = permissionLabel(plugin, choices.permission, chat);
  return [choices.model, effortName(choices.effort), permission].filter(Boolean).join(' · ') || 'CLI default';
}

// The value of the Other choice. A model name starts with a letter or a digit.
export const otherModel = '*other';

// modelChoices lists the models of a plugin. A saved model that is not in the list stays
// a choice so the view shows it.
export function modelChoices(list: ToolModels | null, model: string): Choice[] {
  const choices: Choice[] = [{ value: '', label: 'CLI default' }];
  for (const m of list?.models ?? []) choices.push({ value: m.id, label: m.name });
  if (model && !choices.some(choice => choice.value === model)) choices.push({ value: model, label: model });
  choices.push({ value: otherModel, label: 'Other…' });
  return choices;
}

export interface EffortChoices { show: boolean; choices: Choice[]; note: string }

// effortChoices lists the thinking efforts of a model from the plugin descriptor and
// loaded model catalog. other tells that the user types the model name directly. A saved
// effort that the plugin or the model does not allow stays a choice after the CLI
// default, so that the view shows it and the user can clear it.
export function effortChoices(plugin: PluginDescriptor | undefined, list: ToolModels | null, model: string, effort: string, other: boolean): EffortChoices {
  const saved = (note: string): EffortChoices => effort
    ? { show: true, choices: [{ value: '', label: 'CLI default' }, { value: effort, label: effortName(effort) }], note }
    : { show: false, choices: [], note };
  const spec = plugin?.models?.effort;
  if (!plugin?.models || !spec) return saved('');
  const known = other ? undefined : list?.models.find(m => m.id === model);
  // A model without the efforts key has no efforts.
  const modelEfforts = known?.efforts ?? [];
  const choices = (values: string[], first?: string): Choice[] => {
    const result = first === undefined ? [] : [{ value: '', label: first }];
    for (const value of values) result.push({ value, label: effortName(value) });
    if (effort && !values.includes(effort)) result.push({ value: effort, label: effortName(effort) });
    return result;
  };
  if (spec.style === 'model-suffix') {
    if (other) return { show: false, choices: [], note: 'Type the whole model ID, with its effort.' };
    if (!model) return saved('Choose a model to choose its effort.');
    if (known && !modelEfforts.length) return saved('This model has no effort levels.');
    if (!known && !effort) return { show: false, choices: [], note: '' };
    return { show: true, choices: choices(modelEfforts), note: `${plugin.name} names the effort in the model ID.` };
  }
  const fallback = list?.efforts.length ? list.efforts : (spec.defaultChoices ?? []);
  // A model of a list command, or a model with its own efforts, offers its efforts.
  if (known && (known.default || plugin.models.source === 'command' || modelEfforts.length)) {
    return {
      show: true,
      choices: choices(modelEfforts, known.default ? `Model default (${effortName(known.default)})` : 'Model default'),
      note: '',
    };
  }
  return { show: true, choices: choices(fallback, 'CLI default'), note: '' };
}

// fitEffort keeps the effort after a change of the model when the new model has it. For
// model-suffix plugins (Antigravity), a model with efforts needs one because the effort
// is part of its model ID.
export function fitEffort(plugin: PluginDescriptor | undefined, list: ToolModels | null, model: string, effort: string): string {
  const spec = plugin?.models?.effort;
  if (!spec) return '';
  const known = list?.models.find(m => m.id === model);
  const efforts = known?.efforts ?? [];
  if (spec.style === 'model-suffix') {
    if (!efforts.length) return '';
    if (efforts.includes(effort)) return effort;
    return efforts.includes('medium') ? 'medium' : efforts[0]!;
  }
  if (effort && efforts.length && !efforts.includes(effort)) return '';
  return effort;
}

// The model lists of this page, keyed by (server instance, plugins revision, plugin ID).
// The server keeps the lists too, and it decides when to run the list command again. A
// page reuses a reply for listReuse. A request on its way serves all pickers. lists holds
// the newest request of each key, and lastLists holds the newest list that came.
const lists = new Map<string, Promise<ToolModels>>();
const lastLists = new Map<string, ToolModels>();
const listReuse = 60_000;
// The time of the reply of each list request that has one.
const replies = new WeakMap<Promise<ToolModels>, number>();
// generation counts the calls of forgetModelLists. A reply of an earlier generation does
// not enter lastLists.
let generation = 0;

// reusable reports whether a shared list can serve a picker without a new request.
function reusable(list: Promise<ToolModels>): boolean {
  const at = replies.get(list);
  return at === undefined || Date.now() - at < listReuse;
}

// forgetModelLists drops the cached model lists of this page (after a CLI path change or
// a plugin mutation).
export function forgetModelLists(): void {
  lists.clear();
  lastLists.clear();
  generation++;
}

const listKey = (server: ServerInfo, type: string) => `${server.instance} ${currentPluginsRevision()} ${type}`;

// The pickers of this page. A refresh in one picker updates the others of its type, and
// a plugin revision update invalidates and reloads open pickers.
const pickers = new Set<ModelPicker>();

onPluginsChanged(() => {
  forgetModelLists();
  for (const picker of pickers) picker.pluginsChanged();
});

function loadList(server: ServerInfo, type: string, refresh: boolean, send: typeof call): Promise<ToolModels> {
  const key = listKey(server, type);
  const current = lists.get(key);
  if (current && !refresh && reusable(current)) return current;
  const list = send(server, { operation: 'tool-models', toolType: type, refresh });
  lists.set(key, list);
  const asked = generation;
  // A reply does not replace a reply of a later request. A failure keeps lastLists.
  list.then(reply => {
    replies.set(list, Date.now());
    if (asked !== generation) return;
    const newest = lists.get(key);
    if (!newest || newest === list || !replies.has(newest)) lastLists.set(key, reply);
  }, () => { if (lists.get(key) === list) lists.delete(key); });
  return list;
}

// Keep the same option nodes when a refresh repeats the choices of an open menu.
function options(choices: Choice[]) {
  return choices.map(choice => <option key={choice.value} value={choice.value}>{choice.label}</option>);
}

// ModelPicker shows model, thinking effort, and (for launch pickers) permission controls
// driven strictly by the active plugin descriptor. Each control group is hidden unless
// the plugin declares that capability. changed runs after each change by the user.
export class ModelPicker {
  private readonly fields: HTMLElement;
  private typed = '';
  private inChat = false;
  private agent: ChatTurns['acp'];
  private changes = new Map<string, string>();

  setAgent(agent: ChatTurns['acp']): void {
    if (this.agent === agent) return;
    if (this.agent?.run !== agent?.run) this.changes.clear();
    this.agent = agent;
    this.render();
  }

  get config(): Record<string, string> { return Object.fromEntries(this.changes); }
  private type = '';
  private chosen = '';
  private chosenEffort = '';
  private chosenPermission = '';
  private other = false;
  private list: ToolModels | null = null;
  private error = '';
  private loading = false;
  private token = 0;
  private locked = false;
  // The shared list that the picker read last. A refresh in another picker replaces the
  // shared list, and the next set reads the new one.
  private from: Promise<ToolModels> | undefined;

  constructor(private readonly prefix: 'launch' | 'continue' | 'profile' | 'title', private readonly host: {
    server(): ServerInfo | null; changed(): void; send?: typeof call; hidden?(): boolean;
  }) {
    this.fields = element(`${prefix}-models`, HTMLElement);
    this.render();
    pickers.add(this);
  }

  set chat(chat: boolean) {
    if (this.inChat === chat) return;
    this.inChat = chat;
    this.render();
  }

  private chooseModel(value: string): void {
    const plugin = getPlugin(this.type);
    this.other = value === otherModel;
    if (this.other) {
      this.chosen = this.typed.trim();
      if (plugin?.models?.effort?.style === 'model-suffix') this.chosenEffort = '';
    } else {
      this.chosen = value;
      this.chosenEffort = fitEffort(plugin, this.list, value, this.chosenEffort);
    }
    this.render();
    if (this.other) element(`${this.prefix}-model-other`, HTMLInputElement).focus();
    this.host.changed();
  }

  get model(): string { return this.chosen; }
  // options are the model, the effort, and the permission mode of the picker. A choice
  // that the plugin no longer supports stays, so that a save keeps it and the preview
  // tells why it cannot start.
  get options(): { model: string; effort: string; permission: string } {
    return { model: this.chosen, effort: this.chosenEffort, permission: this.chosenPermission };
  }
  // A live model label describes the card only. Never save it as a launch choice.
  get cardChoices() {
    const model = this.agent?.options.find(o => o.category === 'model' || (!o.category && o.id === 'model'));
    if (!model || this.chosen) return this.options;
    const value = this.changes.get(model.id) ?? model.current;
    return { ...this.options, model: model.values.find(v => v.value === value)?.name || value };
  }

  get effort(): string { return this.chosenEffort; }
  get permission(): string { return this.chosenPermission; }

  // set shows the plugin type with a model, an effort, and a permission mode, and loads
  // the model list only if the plugin declares models.
  set(type: string, model: string, effort: string, permission = ''): void {
    const sameType = type === this.type;
    this.type = type; this.chosen = model; this.chosenEffort = effort; this.chosenPermission = permission; this.other = false;
    this.typed = '';
    this.show(!sameType);
  }

  // Cancel restores local edits without undoing model list or agent updates.
  restorePoint(): () => void {
    const { type, typed, other, chosen, chosenEffort, chosenPermission } = this;
    const run = this.agent?.run, changes = new Map(this.changes);
    return () => {
      const newType = type !== this.type;
      this.type = type;
      this.typed = typed;
      this.other = other;
      this.chosen = chosen;
      this.chosenEffort = chosenEffort;
      this.chosenPermission = chosenPermission;
      if (run === this.agent?.run) this.changes = changes;
      this.show(newType);
    };
  }

  // check shows the newest list of the page, and it keeps the choices.
  check(): void {
    this.show(false);
  }

  // show takes the last list of the type. That list stays in the menu while the picker
  // asks the server again. A hidden picker does not ask.
  private show(newType: boolean): void {
    const server = this.host.server();
    const key = server ? listKey(server, this.type) : '';
    const shared = lists.get(key);
    const reset = newType || !shared || shared !== this.from;
    if (reset) {
      this.token++; this.error = ''; this.loading = false;
      this.from = shared;
      this.list = lastLists.get(key) ?? null;
    }
    this.render();
    // A request of this picker that is on its way already waits for the shared list. A
    // hidden picker does not wait, so its next show reads the list again.
    const ask = !shared || !reusable(shared) || (reset && !replies.has(shared));
    if (!ask) return;
    if (this.host.hidden?.()) this.from = undefined;
    else void this.load(false, !!this.list);
  }

  set disabled(disabled: boolean) {
    this.locked = disabled;
    this.render();
  }

  // pluginsChanged drops the list and a reply that is still on its way, and it loads the
  // list of the new plugin revision. A hidden picker loads it at its next show.
  pluginsChanged(): void {
    this.token++;
    this.list = null;
    this.error = '';
    this.loading = false;
    this.from = undefined;
    this.render();
    if (!this.host.hidden?.()) void this.load(false);
  }

  // load asks the server for the list. A background load shows no loading state.
  private async load(refresh: boolean, background = false): Promise<void> {
    const server = this.host.server(), type = this.type;
    const plugin = getPlugin(type);
    if (!server || !hasModels(plugin)) return;
    const token = ++this.token;
    const revision = currentPluginsRevision();
    if (!background) {
      this.loading = true; this.error = '';
      this.render();
    }
    const asked = generation;
    // A result from before forgetModelLists is of an earlier program. The picker then
    // shows the list of the current program, with the same choices.
    const forgotten = () => {
      if (asked === generation) return false;
      this.show(false);
      return true;
    };
    try {
      const from = loadList(server, type, refresh, this.host.send ?? call);
      this.from = from;
      const list = await from;
      if (token !== this.token || revision !== currentPluginsRevision() || forgotten()) return;
      this.list = list;
      this.error = '';
      // Only the current shared list goes to the other pickers. An earlier refresh that
      // ends after a later one started is no longer current.
      if (refresh && lists.get(listKey(server, type)) === from) {
        for (const other of pickers) if (other !== this) other.adopt(server, type, from, list);
      }
    } catch (error) {
      if (token !== this.token || revision !== currentPluginsRevision() || forgotten()) return;
      this.error = errorMessage(error);
    }
    this.loading = false;
    this.render();
  }

  // adopt shows a list that another picker refreshed, when this picker shows the same
  // type. The chosen model and effort stay, also a model that the new list does not have.
  private adopt(server: ServerInfo, type: string, from: Promise<ToolModels>, list: ToolModels): void {
    const current = this.host.server();
    if (this.type !== type || !current || listKey(current, type) !== listKey(server, type) || this.from === from) return;
    if (lists.get(listKey(server, type)) !== from) return;
    this.token++;
    this.from = from;
    this.list = list;
    this.error = '';
    this.loading = false;
    this.render();
  }

  private render(): void {
    const plugin = getPlugin(this.type);
    // A control shows when the plugin supports it. It also shows a saved choice that the
    // plugin no longer supports, so that the user can see it and choose CLI default.
    const live = this.agent?.options ?? [];
    const model = hasModels(plugin) && live.find(o => o.category === 'model');
    const effort = plugin?.models?.effort && live.find(o => o.category === 'thought_level');
    const mode = hasPermissions(plugin) && live.find(o => o.category === 'mode');
    const extra = live.filter(o => o !== model && o !== effort && o !== mode);
    const choices = (option: typeof live[number], chosen: string) => {
      const items = option.values.map(v => ({ value: v.value, label: v.name || v.value }));
      const current = items.find(v => v.value === option.current)?.label ?? option.current;
      if (chosen && !items.some(v => v.value === chosen)) items.push({ value: chosen, label: chosen });
      return [{ value: '', label: current ? `Keep ${current}` : 'CLI default' }, ...items];
    };
    const permissions = permissionChoices(plugin, this.chosenPermission, this.inChat);
    const note = !this.inChat || plugin?.acp ? '' : plugin?.origin === 'external'
      ? 'A chat shows no approval prompts. Choose the permissions before you send.'
      : permissionHelp(this.type, this.chosenPermission, this.prefix === 'continue');
    if (mode) {
      const current = mode.values.find(v => v.value === mode.current);
      permissions[0]!.label = 'Keep ' + (current?.name || mode.current);
    }
    const showModels = hasModels(plugin) || (!!plugin && !!this.chosen);
    const prefix = this.prefix;
    const quiet = prefix === 'launch' || prefix === 'continue';
    const efforts = effortChoices(plugin, this.list, this.chosen, this.chosenEffort, this.other);
    if (effort) { efforts.show = true; efforts.choices = choices(effort, this.chosenEffort); }
    const effortHelp = quiet ? '' : efforts.note;
    const showEfforts = !!plugin && (efforts.show || !!effortHelp);
    const showPermissions = prefix !== 'title' && (hasPermissions(plugin) || (!!plugin && !!this.chosenPermission));
    this.fields.hidden = !showModels && !showEfforts && !showPermissions && !extra.length;
    const help = model ? '' : this.error ? `${this.error} Choose Other to type a model name.` :
      !quiet && this.loading ? 'Loading the model list…' : '';
    const refresh = !model && (quiet ? !!this.error : hasDynamicModels(plugin) && !this.loading);
    const changed = () => { this.render(); this.host.changed(); };
    render(<>
      <div class="model-field" hidden={!showModels}>
        <label for={`${prefix}-model`}>Model</label>
        <select id={`${prefix}-model`} disabled={this.locked} value={this.other ? otherModel : this.chosen}
          onChange={event => this.chooseModel(event.currentTarget.value)}>
          {options(model ? choices(model, this.chosen) : modelChoices(this.list, this.other ? '' : this.chosen))}
        </select>
        <input id={`${prefix}-model-other`} maxLength={200} spellcheck={false} autoComplete="off"
          placeholder="Type the full model name" aria-label={prefix === 'title' ? 'Title model name' : 'Model name'}
          hidden={!this.other} disabled={this.locked} value={this.typed} onInput={event => {
            this.typed = event.currentTarget.value;
            this.chosen = this.typed.trim();
            changed();
          }} />
        <p class="model-help" hidden={!help && !refresh}>
          <span id={`${prefix}-model-help`}>{help}</span>{' '}
          <button type="button" id={`${prefix}-model-refresh`} class="link-button" disabled={this.locked}
            hidden={!refresh} onClick={() => void this.load(true)}>Refresh list</button>
        </p>
      </div>
      <div class="model-field" hidden={!showEfforts}>
        <label for={`${prefix}-effort`}>Thinking effort</label>
        <select id={`${prefix}-effort`} disabled={this.locked} hidden={!efforts.show} value={this.chosenEffort}
          onChange={event => { this.chosenEffort = event.currentTarget.value; changed(); }}>
          {options(efforts.choices)}
        </select>
        <p id={`${prefix}-effort-help`} class="model-help" hidden={!effortHelp}>{effortHelp}</p>
      </div>
      {prefix !== 'title' && <div class="model-field" hidden={!showPermissions}>
        <label for={`${prefix}-permission`}>Permissions</label>
        <select id={`${prefix}-permission`} disabled={this.locked} value={this.chosenPermission}
          onChange={event => { this.chosenPermission = event.currentTarget.value; changed(); }}>
          {options(permissions)}
        </select>
        {quiet && <p id={`${prefix}-chat-help`} class="form-help chat-help" hidden={!note}>
          {note}
        </p>}
      </div>}
      {extra.map((o, index) => <div class="model-field" key={o.id}>
        <label for={`${prefix}-option-${index}`}>{o.name}</label>
        <select id={`${prefix}-option-${index}`} disabled={this.locked} value={this.changes.get(o.id) ?? o.current} onChange={event => {
          const value = event.currentTarget.value;
          if (value === o.current) this.changes.delete(o.id);
          else this.changes.set(o.id, value);
          changed();
        }}>{o.values.map(v => <option key={v.value} value={v.value}>{v.name || v.value}</option>)}</select>
      </div>)}
    </>, this.fields);
  }
}
