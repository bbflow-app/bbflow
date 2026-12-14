import { render } from 'preact';
import { NotificationSettings } from './notifications.js';
import { ToolTable, ToolEditor } from './tool-settings.js';
import { element, revealCard } from './dom.js';
import { ProfileSettings } from './profile-settings.js';
import { PromptSettings } from './prompt-settings.js';
import { toolChoices } from './tool-menu.js';
import { forgetModelLists, ModelPicker } from './model-choice.js';
import { applyPluginsRevision, getPlugin, loadPlugins, PreviewRequester } from './plugins.js';
import { call, ConnectionError, errorMessage } from './protocol.js';
import type { PluginCheck, PluginDescriptor, ServerInfo, Settings, TitleTool, Tool } from './protocol.js';
import { defaultLabels, defaultProfileChoices, failedTitleChange, FieldEdit, parsePort, portStatus, portText, remoteStatus, remoteValue, fallbackTool, SettingsSaves, statusText, titleControls, toolEdit, toolSwitch } from './settings-model.js';
import type { Defaults, RemoteKey, RemoteValues, SettingsChange } from './settings-model.js';

// The categories of Settings. Each category shows its own cards.
export type SettingsCategory = 'general' | 'sessions' | 'prompts' | 'server';
const categories: readonly SettingsCategory[] = ['general', 'sessions', 'prompts', 'server'];

// An external plugin of the manifest editor or the Remove dialog.
interface PluginRef { id: string; name: string }

// The size limit of a manifest. The server checks it too.
const maxManifestBytes = 128 * 1024;

const portRange = 'Enter a port from 1024 to 65535, or leave the field empty for an automatic port.';
const portNotSaved = 'The port did not save.';
const remoteNotSaved = 'Remote access did not save.';
const remoteFieldNotSaved = 'Remote access stays off, because a field did not save. Correct the field, or press Esc to restore its saved value. Then turn the switch on.';
const defaultNotSaved = 'A setting did not save.';
const titleToolNotSaved = 'Automatic titles did not save.';

// A field of remote access. It saves alone, as Port does, and it shows its own error.
// sending is the running save of the current text, so that Enter and the blur after it
// save the text once. Its result tells if the text saved. An input or a reset ends it,
// so that the next Enter or blur saves again.
interface RemoteField {
  key: RemoteKey;
  label: string;
  id: string;
  placeholder: string;
  maxLength: number;
  error: string;
  edit: FieldEdit<string>;
  sending: { text: string; saved: Promise<boolean> } | null;
}

function TitleNotes({ shown }: { shown: TitleTool | undefined }) {
  const note = shown?.origin === 'external' ? 'external' : shown?.id;
  const inArguments = shown?.origin === 'external' && getPlugin(shown.id)?.titleInArguments;
  return (
    <div id="title-notes" class="title-notes">
      <p id="title-note-claude" class="form-help" hidden={note !== 'claude'}><strong>Claude</strong> sends your first message to its provider, with paths masked and the tools of the CLI turned off. It can save each call in its own history.</p>
      <p id="title-note-codex" class="form-help" hidden={note !== 'codex'}><strong>Codex</strong> sends your first message to its provider, with paths masked and the tools of the CLI turned off.</p>
      <p id="title-note-pi" class="form-help" hidden={note !== 'pi'}><strong>Pi</strong> sends your first message to the provider of its model, with paths masked and the tools of the CLI turned off.</p>
      <p id="title-note-apple" class="form-help" hidden={note !== 'apple'}><strong>Apple</strong> uses the on-device model of macOS 27 and keeps your message on this Mac. Before you use Apple, run <code>sudo /usr/bin/fm license</code> and accept the terms.</p>
      <p id="title-note-external" class="form-warning" hidden={note !== 'external'}>bbflow cannot check that the title command of a plugin turns off the tools of its CLI or its access to files.<span id="title-note-arguments" hidden={!inArguments}> This plugin gets your message in its command arguments, where other programs on this Mac can read it.</span></p>
    </div>
  );
}

export class SettingsView {
  private readonly panel = element('settings-view', HTMLElement);
  private readonly notifications = new NotificationSettings();
  private readonly theme = element('settings-theme', HTMLElement);
  private readonly updateOption = element('settings-update-option', HTMLElement);
  private base = '';
  private readonly serverPane = element('settings-pane-server', HTMLElement);
  private portError = '';
  private remoteError = '';
  private readonly error = element('settings-error', HTMLElement);
  private readonly status = element('settings-status', HTMLElement);
  private readonly scroll = element('settings-scroll', HTMLElement);
  private readonly categoryViews = categories.map(name => ({ name, button: element(`settings-cat-${name}`, HTMLButtonElement), pane: element(`settings-pane-${name}`, HTMLElement) }));
  private readonly defaultsCard = element('session-defaults', HTMLElement);
  // One table has all tools: the session tools and the title-only plugins.
  private readonly tools = element('settings-tools', HTMLElement);
  // One editor dialog adds a plugin, edits a saved tool, or updates the manifest of a
  // plugin.
  private readonly toolAdd = element('tool-add', HTMLButtonElement);
  private readonly editorDialog = element('tool-editor-dialog', HTMLDialogElement);
  private toolPath = '';
  private toolFirst: Tool['firstMessage'] = 'manual';
  private toolPreview = '';
  private editorError = '';
  private pluginJSON = '';
  private pluginReset = false;
  private pluginEnable = true;
  // The installed plugin of the manifest editor, or null for a new plugin.
  private manifestOf: PluginRef | null = null;
  // The text that the manifest editor showed at its start. Other text is an edit.
  private pluginText = '';
  // The reply of the last check of the manifest, and the parsed JSON that it checked.
  private pluginCheck: PluginCheck | null = null;
  private checkedManifest = '';
  private checkToken = 0;
  private checkTimer: ReturnType<typeof setTimeout> | undefined;
  private readonly toolPreviewReq: PreviewRequester;
  private readonly titlePreviewReq: PreviewRequester;
  // adding reports that the manifest editor holds a new plugin.
  private adding = false;
  private readonly toolError = element('tool-error', HTMLElement);
  private readonly removeDialog = element('tool-remove-dialog', HTMLDialogElement);
  private selectedTitle = 'none';
  private titleCommand = '';
  private titlePreviewError = '';
  private readonly titleModels: ModelPicker;
  // The saved title tool, model, and effort that the model controls showed last. Other
  // values are an edit.
  private renderedTitle = '';
  // titlePending is a title tool of an agent CLI that the list shows but that is not
  // saved. Its model controls wait for Save and test, so the user can choose a model first.
  private titlePending: string | null = null;
  private testResult: { state: 'running' | 'passed' | 'failed'; sample: boolean; outcome: string; detail: string } | null = null;

  private readonly saves: SettingsSaves;
  // The Prompts card. It saves through saves, as the tools do.
  private readonly prompts: PromptSettings;
  private readonly profiles: ProfileSettings;
  private renderedBase = '';
  private readonly portField = new FieldEdit(portText);
  private readonly remoteFields: RemoteField[] = [
    { key: 'remoteHost', label: 'Tailscale host name', id: 'settings-remote-host', maxLength: 259, placeholder: 'my-mac.example.ts.net',
      error: '', edit: new FieldEdit((host: string) => host), sending: null },
    { key: 'remoteLogin', label: 'Tailscale login', id: 'settings-remote-login', maxLength: 254, placeholder: 'you@example.com',
      error: '', edit: new FieldEdit((login: string) => login), sending: null },
  ];
  // switchBusy reports a running save of the switch of remote access. The switch then
  // takes no click.
  private switchBusy = false;
  // The title tools, their commands, and the sample message of a test come from the
  // server.
  private titleTools: TitleTool[] = [];
  private titleSample = '';
  // The number of the latest title test. A result shows only for the latest test.
  private titleRun = 0;
  // busy reports a running title test or title tool change.
  private busy = false;
  // The tool of a running title tool change. The list shows it until the change ends.
  private settingTool: string | null = null;
  // The tool of the shown test result. A result shows only under this tool.
  private testedTool = '';
  private editing: Tool | null = null;
  private toolBusy = false;
  // The agent types whose CLI the server found on PATH, or null before the check.
  private installed: Record<string, boolean> | null = null;

  // The number of times that the user left Settings. A request that started before the
  // latest close has no entry in the view any more, and no place for its error.
  private visits = 0;

  // report shows an error toast. It tells about an entry that did not save when the user
  // left Settings, because the view keeps no entry and no error of it. onSaved runs after
  // each change of the saved settings. send is the server call. A fixture replaces it to
  // control the time of each reply.
  constructor(private readonly server: () => ServerInfo | null, private readonly updateAppearance: () => void,
    private readonly report: (title: string, detail: string) => void, private readonly onSaved: (settings: Settings) => void,
    private readonly send: typeof call = call) {
    this.toolPreviewReq = new PreviewRequester(this.send);
    this.titlePreviewReq = new PreviewRequester(this.send);
    this.toolAdd.onclick = () => this.openNewPlugin();
    for (const view of this.categoryViews) {
      view.button.onclick = () => {
        this.showCategory(view.name);
        this.scroll.scrollTop = 0;
      };
    }
    // Escape is Cancel. The dialog stays open while a save runs.
    this.editorDialog.oncancel = event => {
      event.preventDefault();
      if (!this.toolBusy) this.closeEditor();
    };
    const connected = (): ServerInfo => {
      const server = this.server();
      if (!server) throw new Error('Settings are unavailable.');
      return server;
    };
    this.saves = new SettingsSaves({
      save: settings => this.send(connected(), { operation: 'settings-save', settings }),
      get: () => this.send(connected(), { operation: 'settings-get' }),
      conflict: error => error instanceof ConnectionError && error.fromServer,
    }, () => {
      this.render();
      if (this.saves.saved) this.onSaved(this.saves.saved);
    }, () => this.showStatus());
    this.prompts = new PromptSettings({
      saves: this.saves,
      visits: () => this.visits,
      hidden: () => !!this.panel.hidden,
      report: (title, detail) => this.report(title, detail),
      status: () => this.showStatus(),
    });
    this.profiles = new ProfileSettings({
      saves: this.saves,
      server: () => this.server(),
      send: this.send,
      visits: () => this.visits,
      hidden: () => !!this.panel.hidden,
      report: (title, detail) => this.report(title, detail),
      status: () => this.showStatus(),
    });
    this.renderDefaults();
    this.titleModels = new ModelPicker('title', { server: () => this.server(), changed: () => { this.showTitleTool(); this.showStatus(); }, send: this.send, hidden: () => !!this.panel.hidden });
    window.addEventListener('beforeunload', event => { if (this.unsaved) event.preventDefault(); });
  }

  get unsaved(): boolean { return this.pending(); }

  private get saved(): Settings | null { return this.saves.saved; }

  async open(): Promise<void> {
    const server = this.server();
    if (!server) return;
    await loadPlugins(server, this.send);
    if (!this.titleTools.length) {
      ({ tools: this.titleTools, sample: this.titleSample } = await this.send(server, { operation: 'title-tools' }));
    } else void this.refreshTitleTools(server);
    await this.reload(server);
    this.panel.hidden = false;
    void this.notifications.open(server, this.send);
    this.titleModels.check();
    void this.checkInstalled(server);
  }

  // refreshPlugins reloads Settings, Automatic titles, and installed-CLI chips when
  // another view or the CLI adds, updates, or removes an external plugin while Settings is open.
  async refreshPlugins(): Promise<void> {
    const server = this.server();
    if (!server || this.panel.hidden) return;
    if (this.idle()) {
      await this.reload(server).catch(() => { /* The earlier settings stay. */ });
    } else if (this.editing) {
      this.editorChanged();
    } else if (this.editorOpen()) {
      // An install or an update of the manifest can have another result now.
      this.checkManifest(0);
    }
    this.renderTools();
    void this.refreshTitleTools(server);
    void this.checkInstalled(server);
  }

  // idle tells that the view has no entry that a reload of the settings would replace.
  private idle(): boolean {
    return !this.pending() && !this.editorOpen() && !this.prompts.editorOpen() && !this.profiles.editorOpen();
  }

  // reload reads the settings again while the view is idle. A title tool change can save
  // while the read runs. The saves keep the newer settings.
  private async reload(server: ServerInfo): Promise<void> {
    if (!this.idle()) return;
    const settings = await this.send(server, { operation: 'settings-get' });
    if (!this.idle()) return;
    this.saves.update(settings);
    this.render();
  }

  // showCategory shows the cards of one category of Settings.
  showCategory(category: SettingsCategory): void {
    for (const view of this.categoryViews) {
      view.pane.hidden = view.name !== category;
      view.button.setAttribute('aria-current', view.name === category ? 'page' : 'false');
    }
  }

  private titleLabel(tool: TitleTool): string {
    const notes = [tool.origin === 'external' ? tool.id : '', this.installed && !this.installed[tool.id] ? 'not found' : ''].filter(Boolean);
    return notes.length ? `${tool.name} (${notes.join(', ')})` : tool.name;
  }

  // refreshTitleTools reads the title commands again. The CLI path of a session+title
  // plugin is the program of its title tool, and live plugin changes can add or remove
  // external title tools.
  private async refreshTitleTools(server: ServerInfo): Promise<void> {
    try {
      this.titleTools = (await this.send(server, { operation: 'title-tools' })).tools;
      const valid = new Set(['none', ...this.titleTools.map(tool => tool.id)]);
      if (!valid.has(this.selectedTitle)) {
        const saved = this.saved?.titleTool ?? 'none';
        this.selectedTitle = valid.has(saved) ? saved : 'none';
      }
      this.showTitleTool();
    } catch { /* The earlier commands stay. */ }
  }

  // checkInstalled asks the server which agent CLIs it finds. A plugin tool then tells
  // when its CLI is missing. A failed check shows nothing.
  private async checkInstalled(server: ServerInfo): Promise<void> {
    try {
      this.installed = (await this.send(server, { operation: 'tool-check' })).installed ?? {};
    } catch {
      this.installed = null;
    }
    this.renderTools();
    // A title tool tells when its CLI is missing.
    this.renderDefaults();
  }

  // Leave Settings. Entries that are not saved do not stay in the hidden view. There
  // they would block the reload after a server restart, and the browser would warn about
  // them at a close of the tab, with no entry in view. A running save or title tool
  // change continues.
  close(): void {
    this.panel.hidden = true;
    this.visits++;
    if (this.removeDialog.open) this.removeDialog.close();
    // A default that a save rejected does not join a later save from the hidden view.
    // As for the port below, the click on Done can save a field and get the rejection
    // before the click ends, so the toast repeats the error.
    if (this.saves.rejected.size && !this.error.hidden) this.report(defaultNotSaved, this.error.textContent ?? '');
    this.saves.discardRejected();
    this.error.hidden = true;
    this.base = this.renderedBase;
    // The click on Done first takes focus from the Port field, and the field saves. The
    // server can reject the port before the click ends. The error of the field is then
    // in view only for a moment, so the toast repeats it. A reply after this close
    // gives its own toast.
    if (this.portField.edited) {
      const reason = this.portError || (parsePort(this.portField.text) === null ? portRange : '');
      if (reason) this.report(portNotSaved, reason);
    }
    this.restorePort();
    // The click on Done also saves a remote access field. As for the port, the toast
    // repeats an error that came before the click ended.
    for (const field of this.remoteFields) {
      if (field.edit.edited && field.error) this.report(remoteNotSaved, field.error);
      this.restoreRemote(field);
    }
    this.remoteError = '';
    // A running title tool change continues.
    if (!this.busy) {
      this.titlePending = null;
      this.renderedTitle = '';
    }
    if (this.editorOpen()) this.discardEditor();
    this.prompts.close();
    this.profiles.close();
    this.render();
  }

  // Show the Prompts card. Settings must be open.
  revealPrompts(): void {
    this.showCategory('prompts');
    this.prompts.reveal();
  }

  // Show the profiles of a tool in the Profiles card. Settings must be open.
  revealProfiles(toolId: string): void {
    this.showCategory('sessions');
    this.profiles.reveal(toolId);
  }

  // The entries that are not saved, by the names that the status shows.
  private unsavedNames(): string[] {
    const names = new Set<string>();
    for (const key of Object.keys(this.saves.defaults) as (keyof Defaults)[]) names.add(defaultLabels[key]);
    if (this.base !== this.renderedBase) names.add(defaultLabels.base);
    if (this.portField.edited) names.add('Port');
    for (const field of this.remoteFields) if (field.edit.edited) names.add(field.label);
    if (this.titleModelEdited()) names.add('Title model');
    if (this.titlePending) names.add('Automatic titles');
    if ((this.adding || this.manifestOf) && this.pluginJSON.trim() !== this.pluginText.trim()) {
      names.add(this.manifestOf ? `Manifest of ${this.manifestOf.name}` : 'New plugin');
    }
    if (this.editing && (this.editorFirst() !== this.editing.firstMessage || this.toolPath.trim() !== this.editing.path)) {
      names.add(`Edit of ${this.editing.name}`);
    }
    for (const name of this.prompts.unsaved()) names.add(name);
    for (const name of this.profiles.unsaved()) names.add(name);
    return [...names];
  }

  private saving(): boolean { return this.saves.writes > 0 || this.settingTool !== null; }

  private pending(): boolean { return this.saving() || this.unsavedNames().length > 0; }

  private showStatus(): void {
    this.status.textContent = statusText(this.saving(), this.unsavedNames());
  }

  // Show the saved starting branch or commit again. A rejected value does not stay
  // pending.
  private restoreBase(): void {
    this.saves.discard('base');
    this.base = this.renderedBase;
    if (!this.saves.rejected.size) this.error.hidden = true;
    this.render();
  }

  // Show the saved port again, and hide the error of the discarded text.
  private restorePort(): void {
    this.portField.reset();
    this.portError = '';
    this.render();
  }

  // Show the saved value of a remote access field again, and hide its error.
  private restoreRemote(field: RemoteField): void {
    field.sending = null;
    field.edit.reset();
    field.error = '';
    this.render();
  }

  private applyAppearance(appearance: string): void {
    document.documentElement.dataset.appearance = appearance;
    this.updateAppearance();
  }

  private render(): void {
    const saved = this.saved;
    if (!saved) return;
    const defaults = this.saves.defaults;
    const appearance = defaults.appearance ?? saved.appearance;
    this.applyAppearance(appearance);
    render(<>
      <h3>Appearance</h3>
      <select id="settings-appearance" aria-label="Appearance" value={appearance} onChange={event => {
        const value = event.currentTarget.value;
        this.applyAppearance(value);
        this.saveDefault('appearance', value);
      }}>
        <option value="system">System</option><option value="light">Light</option><option value="dark">Dark</option>
      </select>
    </>, this.theme);
    render(<>
      <input id="settings-update-check" type="checkbox" checked={defaults.updateCheck ?? saved.updateCheck}
        onChange={event => this.saveDefault('updateCheck', event.currentTarget.checked)} />Check for a new version every day
    </>, this.updateOption);
    this.renderServer();
    // Keep any text entered since the last blur or submit.
    if (this.base === this.renderedBase) {
      this.renderedBase = defaults.base ?? saved.base;
      this.base = this.renderedBase;
    }
    this.selectedTitle = this.settingTool ?? this.titlePending ?? saved.titleTool ?? 'none';
    // Keep a model choice that is not saved. Otherwise show the saved model of the tool.
    // renderedTitle holds the tool, the model, and the effort that the controls show.
    const title = `${saved.titleTool}\n${saved.titleModel ?? ''}\n${saved.titleEffort ?? ''}`;
    if (!this.busy && !this.titlePending && title !== this.renderedTitle && !this.titleModelEdited()) {
      this.renderedTitle = title;
      this.titleModels.set(this.titleType(saved.titleTool), saved.titleModel ?? '', saved.titleEffort ?? '');
    }
    this.showTitleTool();
    this.renderTools();
    this.prompts.render();
    this.profiles.render();
    this.showStatus();
  }

  private renderTools(): void {
    const saved = this.saved;
    if (!saved) return;
    const locked = this.toolBusy || this.editorOpen();
    this.toolAdd.disabled = locked;
    render(<ToolTable saved={saved} defaultTool={this.saves.defaults.defaultTool ?? saved.defaultTool}
      selectedTitle={this.selectedTitle} testing={this.busy} installed={this.installed} editing={this.editing} locked={locked}
      titleName={plugin => this.titleName(plugin)} toggle={tool => this.switchTool(tool.id, tool.name, tool.enabled)}
      edit={tool => this.openEditor(tool)} manifest={id => this.openManifest(id)} remove={id => this.confirmRemovePlugin(id)}
      makeDefault={id => this.saveDefault('defaultTool', id)} useForTitles={id => this.useForTitles(id)} />, this.tools);
  }

  // titleName is the name of a plugin in the list of Automatic titles.
  private titleName(plugin: PluginDescriptor): string {
    return this.titleTools.find(tool => tool.id === plugin.id)?.name ?? plugin.name;
  }

  // useForTitles selects a plugin in Automatic titles, as a selection in the list does,
  // and shows the title controls.
  private useForTitles(id: string): void {
    if (this.busy) return;
    this.selectTitleTool(id);
    revealCard(this.defaultsCard, element('session-defaults-title', HTMLElement));
    const save = element('title-model-save', HTMLButtonElement);
    const target = !save.hidden ? save : element('title-tool', HTMLSelectElement);
    if (!target.disabled) target.focus({ preventScroll: true });
  }

  private removedDefault(removed: Set<string>): string {
    const saved = this.saved;
    const tool = saved?.tools.find(candidate => candidate.id === saved.defaultTool);
    if (!saved || !tool || !removed.has(tool.type)) return '';
    const tools = saved.tools.filter(candidate => !removed.has(candidate.type));
    const fallback = fallbackTool({ ...saved, tools }, tool.id);
    const next = fallback === '' ? 'Shell' : tools.find(candidate => candidate.id === fallback)?.name;
    return next
      ? `“${tool.name}” is the default tool. After the removal, ${next} is the default tool.`
      : `“${tool.name}” is the default tool. Turn on a tool outside this plugin before the removal.`;
  }

  // confirmRemovePlugin asks before the removal of an external plugin. The removal also
  // removes its tool and turns automatic titles off when the plugin makes them.
  private confirmRemovePlugin(id: string): void {
    id = getPlugin(id)?.pluginId ?? id;
    if (!this.saved || this.toolBusy) return;
    const manifest = this.saved.plugins?.find(candidate => candidate.id === id);
    if (!manifest) return;
    if (this.editorOpen()) this.discardEditor();
    const members = manifest.tools ?? [manifest];
    const plugin = getPlugin(this.saved.titleTool);
    const names = manifest.tools?.map(tool => tool.name).join(', ');
    this.toolError.hidden = true;
    const drafts = members.some(tool => tool.terminal) ? ' A draft that uses it cannot start until you choose another tool or add the plugin again.' : '';
    const warning = this.removedDefault(new Set(members.map(member => member.id)));
    render(
      <form id="tool-remove-form" onSubmit={event => {
        event.preventDefault();
        this.removeDialog.close();
        void this.removePlugin({ id, name: manifest.name });
      }}>
        <div class="dialog-heading">
          <h2 id="tool-remove-title">Remove this plugin?</h2>
          <button type="button" id="cancel-tool-remove" class="text-button" aria-label="Close remove plugin" onClick={() => this.removeDialog.close()}>✕</button>
        </div>
        <p id="tool-remove-summary" class="form-help">bbflow removes the plugin “{manifest.name}” ({id}) and its settings.{names && ` This removes all its tools (${names}).`}{drafts} A removal has no undo.</p>
        <p id="tool-remove-default" class="form-help" hidden={!warning}>{warning}</p>
        <p id="tool-remove-titles" class="form-help" hidden={!members.some(member => member.id === this.saved?.titleTool)}>
          “{plugin ? this.titleName(plugin) : manifest.name}” makes the automatic titles. After the removal, automatic titles are off.
        </p>
        <button id="tool-remove-submit" type="submit" class="primary">Remove plugin</button>
      </form>, this.removeDialog);
    this.removeDialog.showModal();
  }

  private editorOpen(): boolean { return this.adding || !!this.editing || !!this.manifestOf; }

  // openNewPlugin shows the manifest editor of Add tool.
  private openNewPlugin(): void {
    if (!this.saved || this.editorOpen() || this.toolBusy) return;
    this.resetEditor();
    this.adding = true;
    this.showEditor();
  }

  private openEditor(original: Tool): void {
    if (!this.saved || this.editorOpen() || this.toolBusy) return;
    this.resetEditor();
    this.editing = original;
    this.toolPath = original.path;
    this.toolFirst = original.firstMessage;
    this.toolPreview = original.command;
    this.showEditor();
    this.editorChanged();
  }

  private showEditor(): void {
    this.renderEditor();
    if (!this.editorDialog.open) this.editorDialog.showModal();
    this.renderTools();
    this.showStatus();
    document.getElementById(this.editing ? 'tool-path' : 'plugin-json')?.focus({ preventScroll: true });
  }

  private renderEditor(): void {
    render(<ToolEditor tool={this.editing} manifestName={this.manifestOf?.name} path={this.toolPath}
      first={this.toolFirst} preview={this.toolPreview} error={this.editorError} busy={this.toolBusy}
      text={this.pluginJSON} check={this.pluginCheck} reset={this.pluginReset} enable={this.pluginEnable}
      close={() => this.closeEditor()} update={id => this.openManifest(id)} remove={id => this.confirmRemovePlugin(id)}
      changePath={path => { this.toolPath = path; this.editorChanged(150); }}
      changeFirst={first => { this.toolFirst = first; this.editorChanged(); }} save={() => this.saveTool()}
      read={file => void this.readManifestFile(file)} input={text => { this.pluginJSON = text; this.checkManifest(300); }}
      confirm={reset => { this.pluginReset = reset; this.renderEditor(); }}
      setEnable={enable => { this.pluginEnable = enable; }} install={() => void this.addPlugin()} />, this.editorDialog);
  }

  // editorFirst tells what a session start does with the first message, for the tool in
  // the editor. Only a plugin that takes the first message at its start has the choice.
  private editorFirst(): Tool['firstMessage'] {
    return getPlugin(this.editing?.type ?? '')?.firstMessage && this.toolFirst === 'argument' ? 'argument' : 'manual';
  }

  // editorChanged shows the command that new sessions submit, and the status. The
  // server's tool-preview RPC builds the command, so Go builds every command. The command
  // has the choices of the default profile of the tool, as a new draft does.
  private editorChanged(debounceMs = 0): void {
    const editing = this.editing;
    if (!editing) {
      this.showStatus();
      return;
    }
    const latest = this.saved?.tools.find(tool => tool.id === editing.id) ?? editing;
    this.toolPreviewReq.request(
      this.server(),
      { toolType: editing.type, path: this.toolPath.trim(), ...defaultProfileChoices(latest) },
      preview => {
        if (preview.command) this.toolPreview = preview.command;
        if (preview.error || !this.toolBusy) this.editorError = preview.error ?? '';
        this.renderEditor();
      },
      debounceMs,
    );
    this.showStatus();
  }

  // discardEditor hides the editor and forgets its entry.
  private discardEditor(): void {
    this.resetEditor();
    if (this.editorDialog.open) this.editorDialog.close();
    this.renderTools();
  }

  // resetEditor forgets the entry of the editor, and it keeps the dialog open.
  private resetEditor(): void {
    this.toolPreviewReq.cancel();
    this.editing = null;
    this.adding = false;
    this.editorError = '';
    this.manifestOf = null;
    this.pluginText = this.pluginJSON = '';
    this.pluginEnable = true;
    this.invalidateCheck();
  }

  private invalidateCheck(): number {
    this.pluginCheck = null;
    // A reset applies only to the reason that the user read.
    this.pluginReset = false;
    clearTimeout(this.checkTimer);
    return ++this.checkToken;
  }

  // closeEditor hides the editor and moves focus to Edit of the row, or to Add tool.
  private closeEditor(key = this.editorKey()): void {
    this.discardEditor();
    this.showStatus();
    const edit = key ? document.getElementById(`tool-edit-${key}`) : null;
    (edit ?? this.toolAdd).focus({ preventScroll: true });
  }

  // editorKey names the row of the entry of the editor.
  private editorKey(): string | undefined {
    return this.editing?.id ?? (this.manifestOf ? this.pluginKey(this.manifestOf.id) : undefined);
  }

  // pluginKey names the row of a plugin: the row of its tool, or its title-only row.
  private pluginKey(id: string): string {
    id = this.saved?.plugins?.find(plugin => plugin.id === id)?.tools?.[0]?.id ?? id;
    return this.saved?.tools.find(tool => tool.origin === 'external' && tool.type === id)?.id ?? `title-${id}`;
  }

  // openManifest shows the saved manifest of an external plugin in the editor. An update
  // of the manifest keeps the settings of the plugin.
  private openManifest(id: string): void {
    id = getPlugin(id)?.pluginId ?? id;
    const manifest = this.saved?.plugins?.find(candidate => candidate.id === id);
    if (!manifest || this.toolBusy) return;
    this.resetEditor();
    this.manifestOf = { id, name: manifest.name };
    this.pluginText = this.pluginJSON = JSON.stringify(manifest, null, 2);
    this.showEditor();
    this.checkManifest(0);
  }

  private async readManifestFile(file: File): Promise<void> {
    // A later edit or a different dialog invalidates this read and its preview.
    const token = this.invalidateCheck();
    this.editorError = '';
    if (file.size > maxManifestBytes) {
      this.editorError = 'A manifest has at most 128 KiB.';
      this.renderEditor();
      return;
    }
    this.renderEditor();
    let text: string;
    try {
      text = await file.text();
    } catch (error) {
      if (token !== this.checkToken) return;
      this.editorError = errorMessage(error);
      this.renderEditor();
      return;
    }
    if (token !== this.checkToken) return;
    this.pluginJSON = text;
    this.checkManifest(0);
  }

  // checkManifest asks the server to check the text of the manifest field after delay
  // milliseconds. The server parses it as plugin-add does, and it builds the commands of
  // the preview. A newer text discards the reply of an older one.
  private checkManifest(delay: number): void {
    const token = this.invalidateCheck();
    this.editorError = '';
    this.renderEditor();
    this.showStatus();
    const text = this.pluginJSON;
    if (!text.trim()) return;
    const run = () => {
      try {
        // Show syntax errors locally. The server checks the exact editor text.
        JSON.parse(text);
      } catch (error) {
        this.editorError = `The manifest is not valid JSON: ${errorMessage(error)}`;
        this.renderEditor();
        return;
      }
      const server = this.server();
      if (!server) return;
      this.send(server, { operation: 'plugin-check', plugin: text }).then(check => {
        if (token !== this.checkToken) return;
        this.pluginCheck = check;
        this.checkedManifest = text;
        this.renderEditor();
      }, (error: unknown) => {
        if (token !== this.checkToken) return;
        this.editorError = errorMessage(error);
        this.renderEditor();
      });
    };
    if (delay > 0) this.checkTimer = setTimeout(run, delay);
    else run();
  }

  // addPlugin installs or updates the plugin of the checked manifest.
  private async addPlugin(): Promise<void> {
    const server = this.server();
    const check = this.pluginCheck;
    if (!server || !check || this.toolBusy || (check.reset && !this.pluginReset)) return;
    const visit = this.visits;
    const plugin = check.plugin;
    const saved = await this.savePlugin(server, () => this.send(server, {
      operation: 'plugin-add',
      plugin: this.checkedManifest,
      enable: !check.update && !!plugin.hasSession && this.pluginEnable,
      resetInvalidDefaults: !!check.reset && this.pluginReset,
    }), `The plugin “${plugin.name}” did not save.`, true);
    if (saved && visit === this.visits && this.editorOpen()) this.closeEditor(this.pluginKey(plugin.id));
  }

  // removePlugin removes an external plugin. The server also removes its tool, and it
  // turns automatic titles off when the plugin makes them.
  private async removePlugin(plugin: PluginRef): Promise<void> {
    const server = this.server();
    if (!server || this.toolBusy) return;
    const visit = this.visits;
    await this.savePlugin(server, () => this.send(server, { operation: 'plugin-remove', pluginId: plugin.id }),
      `The removal of “${plugin.name}” did not save.`, false);
    if (visit === this.visits && !this.panel.hidden && document.activeElement === document.body) this.toolAdd.focus({ preventScroll: true });
  }

  // Queue the plugin change with the settings saves and apply the new plugin revision.
  // If the user left Settings, report a failure in a toast.
  private async savePlugin(server: ServerInfo, change: () => Promise<{ settings: Settings; pluginsRevision: number }>, failure: string, editor: boolean): Promise<boolean> {
    const visit = this.visits;
    this.toolFailure(editor, '');
    this.setToolBusy(true);
    let revision = -1;
    try {
      await this.saves.enqueue(async () => {
        const result = await change();
        // The descriptors of the new revision load first. Then the views that the saved
        // settings update, such as the Usage button, see the new plugin.
        await applyPluginsRevision(server, result.pluginsRevision, this.send);
        this.saves.update(result.settings);
        revision = result.pluginsRevision;
      });
    } catch (cause) {
      if (visit !== this.visits) this.report(failure, errorMessage(cause));
      else this.toolFailure(editor, errorMessage(cause));
    } finally {
      this.setToolBusy(false);
    }
    if (revision < 0) return false;
    await this.pluginsChanged(server, revision);
    return true;
  }

  // pluginsChanged applies a plugin change of this view at once. The status watch tells
  // the other views.
  private async pluginsChanged(server: ServerInfo, revision: number): Promise<void> {
    await applyPluginsRevision(server, revision, this.send);
    await this.refreshTitleTools(server);
    this.renderTools();
    void this.checkInstalled(server);
  }

  // saveTool saves the CLI path and the first message choice of the tool in the editor.
  // The server rebuilds the command of the tool from its path.
  private saveTool(): void {
    const original = this.editing;
    if (!this.saved || this.toolBusy || !original) return;
    const path = this.toolPath.trim();
    void this.changeTool(toolEdit({ ...original, path, firstMessage: this.editorFirst() }, original), `The edit of “${original.name}” did not save.`, () => {
      this.closeEditor(original.id);
      // The CLI path of a plugin tool is the program of its model list, the check for its
      // CLI, and (where enabled) its title tool.
      const server = this.server();
      if (path !== original.path && server) {
        forgetModelLists();
        this.renderedTitle = '';
        void this.checkInstalled(server);
        void this.refreshTitleTools(server);
      }
    });
  }

  // switchTool turns a tool on or off. The empty ID is Shell. Turning off the default
  // tool selects Shell, or the first other tool that is on.
  private switchTool(id: string, name: string, enabled: boolean): void {
    const failure = enabled ? `Turning off “${name}” did not save.` : `Turning on “${name}” did not save.`;
    void this.changeTool(toolSwitch(id, !enabled), failure);
  }

  private setToolBusy(busy: boolean): void {
    this.toolBusy = busy;
    if (this.editorOpen()) this.renderEditor();
    this.renderTools();
  }

  private toolFailure(editor: boolean, message: string): void {
    if (editor) this.editorError = message;
    else {
      this.toolError.textContent = message;
      this.toolError.hidden = !message;
    }
  }

  // Show a save error in the editor or table. If the user left Settings, use a toast.
  private async changeTool(change: SettingsChange, failure: string, done?: () => void): Promise<void> {
    if (this.toolBusy) return;
    const visit = this.visits;
    const focused = document.activeElement;
    const toolId = focused?.closest<HTMLElement>('[data-tool-id]')?.dataset.toolId;
    const index = this.saved?.tools.findIndex(tool => tool.id === toolId) ?? -1;
    const editor = !!done;
    this.toolFailure(editor, '');
    this.setToolBusy(true);
    let saved = false;
    try {
      await this.saves.enqueue(() => this.saves.save(change));
      saved = true;
    } catch (cause) {
      if (visit !== this.visits) this.report(failure, errorMessage(cause));
      else this.toolFailure(editor, errorMessage(cause));
    } finally {
      this.setToolBusy(false);
      // After a close, the rows have no entry of this change to reset.
      if (saved && done && visit === this.visits) done();
      else if (focused instanceof HTMLButtonElement && toolId && index >= 0 &&
          document.activeElement === document.body && !this.panel.hidden) {
        this.restoreToolFocus(focused.id, toolId, index);
      }
    }
  }

  private restoreToolFocus(buttonId: string, toolId: string, index: number): void {
    const button = document.getElementById(buttonId);
    if (button instanceof HTMLButtonElement && !button.disabled) {
      button.focus();
      return;
    }
    const tools = this.saved?.tools ?? [];
    const tool = tools.find(tool => tool.id === toolId) ?? tools[Math.min(index, tools.length - 1)];
    const edit = tool ? document.getElementById(`tool-edit-${tool.id}`) : null;
    (edit ?? this.toolAdd).focus();
  }

  // Show the controls of the tool in the list. A tool shows its exact command. None has
  // no command and no test. A running test or change keeps the controls disabled and
  // shows the spinner, also across a render.
  private showTitleTool(): void {
    // Another view or a reload can change the saved tool. Hide a result of another tool.
    if (this.selectedTitle !== this.testedTool) this.testResult = null;
    const controls = titleControls(this.titleTools, this.selectedTitle, this.saved?.titleTool ?? 'none', this.busy);
    // The model controls show for the saved tool and for a pending tool of an agent CLI.
    const shown = this.titleTools.find(tool => tool.id === this.selectedTitle);
    const modelsShown = !!shown?.type && (shown.id === this.saved?.titleTool || shown.id === this.titlePending);
    this.titleModels.disabled = this.busy;
    // Hidden controls forget their values. The next render shows the saved model again.
    if (!modelsShown && this.renderedTitle) {
      this.titleModels.set('', '', '');
      this.renderedTitle = '';
    }
    const { model, effort } = this.titleModels;
    if (shown?.type && modelsShown && (model !== (shown.model ?? '') || effort !== (shown.effort ?? ''))) {
      this.titlePreviewReq.request(
        this.server(),
        { titleTool: shown.id, model, effort },
        preview => {
          if (preview.command) this.titleCommand = preview.command;
          this.titlePreviewError = preview.error ?? '';
          this.renderDefaults();
        },
      );
    } else {
      this.titlePreviewReq.cancel();
      this.titleCommand = controls.command;
      this.titlePreviewError = '';
    }
    this.renderDefaults();
  }

  private renderDefaults(): void {
    const saved = this.saved;
    const defaults = this.saves.defaults;
    const tool = defaults.defaultTool ?? saved?.defaultTool ?? '';
    const chosen = !tool || saved?.tools.some(item => item.id === tool) ? tool : saved?.defaultTool ?? '';
    const selected = this.selectedTitle;
    const shown = this.titleTools.find(item => item.id === selected);
    const controls = titleControls(this.titleTools, selected, saved?.titleTool ?? 'none', this.busy);
    const edited = this.titleModelEdited();
    const result = this.testResult;
    render(<>
      <h3 id="session-defaults-title" tabIndex={-1}>Session defaults</h3>
      <div class="defaults-grid">
        <label>Default tool
          <select id="settings-tool" value={chosen} onChange={event => this.saveDefault('defaultTool', event.currentTarget.value)}>
            {toolChoices(saved?.tools ?? [], !saved?.shellOff).map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
          </select>
        </label>
        <label>Automatic titles
          <select id="title-tool" value={selected} disabled={!controls.select} onChange={event => this.selectTitleTool(event.currentTarget.value)}>
            <option value="none">None</option>
            {this.titleTools.map(item => <option key={item.id} value={item.id}>{this.titleLabel(item)}</option>)}
          </select>
        </label>
      </div>
      <div id="title-panel" class="title-panel" hidden={selected === 'none' && !result && !this.busy}>
        <div id="title-models" class="model-fields" hidden />
        <p id="title-builtin" class="title-command" hidden={!controls.command}>Command <code id="title-tool-command">{this.titleCommand}</code></p>
        <p id="title-preview-error" class="form-error" role="alert" hidden={!this.titlePreviewError}>{this.titlePreviewError}</p>
        <TitleNotes shown={shown} />
        <div class="title-actions">
          <button id="title-model-save" type="button" class="primary" hidden={!edited && selected !== this.titlePending}
            disabled={this.busy || !!this.titlePreviewError}
            onClick={() => void this.setTitleTool(selected, this.titleModels.model, this.titleModels.effort)}>Save and test</button>
          <button id="title-test" type="button" hidden={!controls.testShown || !!this.titlePending} disabled={!controls.test || edited}
            onClick={() => void this.testTitleTool()}>Test</button>
          <button id="title-cancel" type="button" hidden={!this.titlePending && !edited} disabled={this.busy}
            onClick={() => this.cancelTitle()}>Cancel</button>
          <span id="title-spinner" class="spinner" role="img" aria-label="Testing" hidden={!this.busy} />
        </div>
        <div id="title-test-result" role="status" class={result?.state} hidden={!result}>
          <p id="title-test-sample" class="form-help" hidden={!result?.sample}>Sample message: {this.titleSample}</p>
          <p id="title-test-outcome">{result?.outcome}</p>
          <p id="title-test-detail" class="form-help" hidden={!result?.detail}>{result?.detail}</p>
        </div>
      </div>
      <form id="settings-form" class="worktree-defaults" onSubmit={event => { event.preventDefault(); this.saveBase(); }}>
        <label class="checkbox">
          <input id="settings-worktree" type="checkbox" checked={defaults.worktree ?? saved?.worktree ?? false}
            onChange={event => this.saveDefault('worktree', event.currentTarget.checked)} />Start new Git sessions in a new worktree
        </label>
        <label>Starting branch or commit
          <input id="settings-base" placeholder="HEAD" maxLength={250} value={this.base}
            onInput={event => { this.base = event.currentTarget.value; this.showStatus(); }}
            onChange={() => this.saveBase()}
            onKeyDown={event => {
              if (event.key === 'Escape' && (this.base !== this.renderedBase || this.saves.rejected.has('base'))) this.restoreBase();
            }} />
        </label>
        <p class="form-help">Uncommitted changes are not included.</p>
      </form>
    </>, this.defaultsCard);
  }

  // cancelTitle discards a title tool selection or a model that is not saved. The
  // controls then show the saved title tool.
  private cancelTitle(): void {
    if (this.busy) return;
    this.titlePending = null;
    this.renderedTitle = '';
    this.testResult = null;
    this.render();
    element('title-tool', HTMLSelectElement).focus({ preventScroll: true });
  }

  // Show the state of a test: the sample message, the outcome, and a note. state is
  // running, passed, or failed. A result without a test shows no sample.
  private showTest(state: 'running' | 'passed' | 'failed', outcome: string, detail = '', sample = true): void {
    this.testResult = { state, sample, outcome, detail };
    this.renderDefaults();
  }

  // titleType returns the agent type of a title tool, or empty for a title tool without
  // a model choice.
  private titleType(tool: string): string {
    return this.titleTools.find(candidate => candidate.id === tool)?.type ?? '';
  }

  // titleModelEdited reports a model or an effort of the saved title tool that is not
  // saved.
  // It compares the controls with the saved values that they showed last, not with the
  // newest settings. Thus a newer model from another view is no edit of this view.
  private titleModelEdited(): boolean {
    if (!this.renderedTitle) return false;
    const [tool = '', model = '', effort = ''] = this.renderedTitle.split('\n');
    if (!this.titleType(tool) || this.selectedTitle !== tool) return false;
    return this.titleModels.model !== model || this.titleModels.effort !== effort;
  }

  // The name of a title tool for a message.
  private titleToolName(tool: string): string {
    return this.titleTools.find(candidate => candidate.id === tool)?.name ?? 'None';
  }

  // A selection in the list starts a title tool change. None saves at once. Each other
  // tool waits for Save and test, so that the user reads its note before its command
  // runs. A tool with a model choice shows its default model and effort. A selection of
  // the saved tool shows it again, with nothing to save.
  private selectTitleTool(tool: string): void {
    this.selectedTitle = tool;
    const defaults = this.titleTools.find(candidate => candidate.id === tool);
    if (tool !== 'none' && tool !== this.saved?.titleTool) {
      this.titlePending = tool;
      this.renderedTitle = '';
      this.titleModels.set(defaults?.type ?? '', defaults?.model ?? '', defaults?.effort ?? '');
      this.testResult = null;
      this.render();
      return;
    }
    this.titlePending = null;
    if (tool === this.saved?.titleTool) {
      this.render();
      return;
    }
    void this.setTitleTool(tool, defaults?.model ?? '', defaults?.effort ?? '');
  }

  // Save a title tool. The server first tests each tool except None with the sample
  // message. A failed test saves nothing. Then the list shows the saved tool again, with
  // the error below it.
  private async setTitleTool(tool: string, model = '', effort = ''): Promise<void> {
    const server = this.server();
    if (!server || !this.saved || this.busy) {
      this.render();
      return;
    }
    const name = this.titleToolName(tool);
    const before = this.saved.titleTool;
    const visit = this.visits;
    this.busy = true;
    this.settingTool = this.testedTool = tool;
    this.render();
    if (tool !== 'none') this.showTest('running', `Testing ${name}. This can take up to 90 seconds.`);
    else this.testResult = null;
    try {
      const result = await this.send(server, { operation: 'title-tool-set', settings: { titleTool: tool, titleModel: model, titleEffort: effort } });
      this.renderedTitle = '';
      this.titlePending = null;
      this.saves.update(result.settings);
      if (tool !== 'none') this.showTest('passed', `✓ ${name} is configured. Its test made the title “${result.title}” from the sample message.`);
    } catch (error) {
      // Another change can save during the test. Read the settings, so that the list
      // shows the saved tool.
      const latest = await this.send(server, { operation: 'settings-get' }).catch(() => null);
      if (latest) this.saves.update(latest);
      this.showTest('failed', `✕ ${errorMessage(error)}`, failedTitleChange(tool, before, latest?.titleTool ?? null), tool !== 'none');
      // The user left Settings during the test. The view keeps no entry of the change,
      // so a toast tells about the failure.
      if (visit !== this.visits) this.report(titleToolNotSaved, errorMessage(error));
    } finally {
      this.busy = false;
      this.settingTool = null;
      // The result stays below the tool that the list shows after the change. A pending
      // tool or a model edit that failed its test stays for another try, but only while
      // Settings is open. After a close, the controls show the saved values again.
      if (visit !== this.visits) {
        this.titlePending = null;
        this.renderedTitle = '';
      }
      this.testedTool = this.titlePending ?? this.saved?.titleTool ?? 'none';
      this.render();
      this.focusTitle(element('title-tool', HTMLSelectElement));
    }
  }

  // Move focus to a title control at the end of a test, only when focus is not in
  // another field. A test can run for 90 seconds, and the user can type in another field
  // meanwhile. A blur there would save a partial value.
  private focusTitle(control: HTMLElement): void {
    const active = document.activeElement;
    if (!active || active === document.body || active.id === 'title-tool' || active.closest('#title-panel')) control.focus({ preventScroll: true });
  }

  // Run the saved title tool once with the sample message. The test saves nothing.
  private async testTitleTool(): Promise<void> {
    const server = this.server();
    const tool = this.selectedTitle;
    if (!server || tool === 'none' || this.busy) return;
    const name = this.titleToolName(tool);
    const runNumber = ++this.titleRun;
    this.busy = true;
    this.testedTool = tool;
    this.showTitleTool();
    this.showTest('running', `Testing ${name}. This can take up to 90 seconds.`);
    try {
      // Test runs the saved model and effort. A changed model tests with Save and test.
      const titleModel = this.saved?.titleModel ?? '', titleEffort = this.saved?.titleEffort ?? '';
      const result = await this.send(server, { operation: 'title-test', settings: { titleTool: tool, titleModel, titleEffort } });
      if (runNumber === this.titleRun && tool === this.selectedTitle) {
        this.showTest('passed', `✓ Test passed. ${name} made the title “${result.title}” from the sample message.`);
      }
    } catch (error) {
      if (runNumber === this.titleRun && tool === this.selectedTitle) {
        this.showTest('failed', `✕ Test failed: ${errorMessage(error)}`);
      }
    } finally {
      if (runNumber === this.titleRun) {
        this.busy = false;
        this.showTitleTool();
        this.focusTitle(element('title-test', HTMLButtonElement));
      }
    }
  }

  private renderServer(): void {
    const saved = this.saved;
    if (!saved) return;
    const server = this.server();
    render(<>
      <form id="settings-port-form" onSubmit={event => { event.preventDefault(); this.savePort(); }}>
        <section class="settings-card" aria-labelledby="settings-port-title">
          <h3 id="settings-port-title" class="sr-only">Server port</h3>
          <label>Port
            <input id="settings-port" inputMode="numeric" placeholder="Automatic" spellcheck={false} autoComplete="off"
              value={this.portField.render(saved.port)} onChange={() => this.savePort()}
              onInput={event => {
                this.portField.input(event.currentTarget.value, saved.port);
                this.portError = '';
                this.renderServer();
                this.showStatus();
              }}
              onKeyDown={event => { if (event.key === 'Escape' && this.portField.edited) this.restorePort(); }} />
          </label>
          <p id="settings-port-error" class="form-error" role="alert" hidden={!this.portError}>{this.portError}</p>
          <p id="settings-port-status" class="form-help" role="status">{server && portStatus(saved.port, server.port)}</p>
          <p class="form-help">A new port applies after a server restart, which stops all sessions.</p>
        </section>
      </form>
      <section class="settings-card">
        <div class="settings-heading">
          <h3>Remote access</h3>
          {/* Keep focus in the edited field so a click can turn access off before the field saves. */}
          <button id="settings-remote-switch" type="button" class="switch" role="switch" aria-checked={saved.remoteOn}
            aria-label="Remote access" disabled={this.switchBusy} onMouseDown={event => event.preventDefault()}
            onClick={() => void this.switchRemote()} />
        </div>
        <p class="form-help">A person who can use remote access can run commands on this Mac as you.</p>
        <p id="settings-remote-error" class="form-error" role="alert" hidden={!this.remoteError}>{this.remoteError}</p>
        {this.remoteFields.map(field => <>
          <label>{field.label}
            <input id={field.id} maxLength={field.maxLength} placeholder={field.placeholder} spellcheck={false}
              autoComplete="off" autoCapitalize="off" value={field.edit.render(saved[field.key])}
              onChange={() => void this.saveRemoteField(field)}
              onInput={event => {
                field.sending = null;
                field.edit.input(event.currentTarget.value, saved[field.key]);
                field.error = '';
                this.renderServer();
                this.showStatus();
              }}
              onKeyDown={event => {
                if (event.key === 'Enter') {
                  event.preventDefault();
                  void this.saveRemoteField(field);
                }
                if (event.key === 'Escape' && field.edit.edited) this.restoreRemote(field);
              }} />
          </label>
          <p id={`${field.id}-error`} class="form-error" role="alert" hidden={!field.error}>{field.error}</p>
        </>)}
        <p id="settings-remote-status" class="form-help" role="status">{remoteStatus(saved.remoteOn, saved.remoteHost, saved.remoteLogin)}</p>
        <p class="form-help">A remote view that turns the switch off cannot turn it on again.</p>
      </section>
    </>, this.serverPane);
  }

  private saveBase(): void {
    this.renderedBase = this.base;
    this.saveDefault('base', this.base || 'HEAD');
  }

  // An empty Port field selects the automatic port. Other text must be a whole number.
  // The port saves alone. Its error shows below the field.
  private savePort(): void {
    const port = parsePort(this.portField.text);
    if (port === null) {
      this.portError = portRange;
      this.renderServer();
      return;
    }
    if (!this.saved) return;
    const visit = this.visits;
    const token = this.portField.begin();
    void this.saves.savePort(port).then(() => {
      if (this.portField.done(token, true)) this.portError = '';
      this.render();
    }, (error: unknown) => {
      if (!this.portField.done(token, false)) {
        if (visit !== this.visits) this.report(portNotSaved, errorMessage(error));
        return;
      }
      this.portError = errorMessage(error);
      this.renderServer();
    });
  }

  // A field of remote access saves alone, as Port does. The server checks the value and
  // saves the host name in lower case. A failed save keeps the text, with the error below
  // the field. Only a current save changes the error of its field. See FieldEdit. The
  // result tells if the field has no edit that failed to save.
  private saveRemoteField(field: RemoteField): Promise<boolean> {
    const text = field.edit.text.trim();
    if (!this.saved || !field.edit.edited) return Promise.resolve(true);
    if (field.sending?.text === text) return field.sending.saved;
    const visit = this.visits;
    const token = field.edit.begin();
    const finish = (error?: unknown): boolean => {
      if (field.sending === sending) field.sending = null;
      if (!field.edit.done(token, error === undefined)) {
        if (error !== undefined && visit !== this.visits) this.report(remoteNotSaved, errorMessage(error));
      } else if (error === undefined) {
        field.error = '';
      } else {
        field.error = errorMessage(error);
      }
      this.render();
      return error === undefined;
    };
    const sending = { text, saved: this.saves.saveRemoteValue(field.key, text).then(() => finish(), (error: unknown) => finish(error ?? new Error('Unknown error'))) };
    field.sending = sending;
    return sending.saved;
  }

  // The switch of remote access saves at once and alone. It keeps the saved host name and
  // login. The press keeps the focus in a field, so a field with an edit did not save yet.
  // Turning the switch off saves first, so that no change of a value comes before it.
  //
  // Turning it on uses the values that the card shows at the click: the text of a field
  // with an edit, else the saved value. It first saves each field with an edit, and it
  // waits for a running save of a field. When a field keeps an edit that did not save,
  // the switch stays off, and the error of the field stays in view. When the saved values
  // then differ from the values at the click, also after a change in another view, the
  // switch stays off too. The fields then show the new values, and the error names them.
  // A second click turns remote access on for them.
  private async switchRemote(): Promise<void> {
    if (!this.saved || this.switchBusy) return;
    const visit = this.visits;
    const on = !this.saved.remoteOn;
    const shown = Object.fromEntries(this.remoteFields.map(field => [field.key, field.edit.edited ? remoteValue(field.key, field.edit.text) : this.saved![field.key]])) as RemoteValues;
    this.switchBusy = true;
    this.remoteError = '';
    this.render();
    let error: unknown;
    let fieldNotSaved = false;
    if (on) {
      const saved = await Promise.all(this.remoteFields.map(field => this.saveRemoteField(field)));
      fieldNotSaved = saved.includes(false) || (visit === this.visits && this.remoteFields.some(field => field.edit.edited));
      if (fieldNotSaved) error = new Error(remoteFieldNotSaved);
    }
    if (error === undefined) {
      error = await this.saves.saveRemoteSwitch(on, shown).then(() => undefined, (cause: unknown) => cause ?? new Error('Unknown error'));
    }
    this.switchBusy = false;
    if (error !== undefined && visit !== this.visits) {
      this.report(remoteNotSaved, errorMessage(error));
    } else if (error !== undefined && !(fieldNotSaved && this.remoteFields.some(field => field.error))) {
      // The error of a field that did not save explains why the switch stays off.
      this.remoteError = errorMessage(error);
    }
    this.render();
  }

  private saveDefault<K extends keyof Defaults>(key: K, value: Defaults[K]): void {
    if (!this.saved) return;
    const visit = this.visits;
    void this.saves.saveDefault(key, value).then(() => {
      this.error.hidden = true;
      this.render();
    }, (error: unknown) => {
      // The user left Settings before the reply. The rejected default does not stay
      // pending, so a toast tells about it.
      if (visit !== this.visits) {
        this.saves.discardRejected();
        this.report(defaultNotSaved, errorMessage(error));
        this.render();
        return;
      }
      this.error.textContent = errorMessage(error);
      this.error.hidden = false;
    });
  }
}
