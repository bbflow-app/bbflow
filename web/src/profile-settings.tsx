import { ConfirmRemoval, SettingsEditor } from './settings-dialogs.js';
import { render } from 'preact';
import { SettingsActions } from './settings-actions.js';
import { element, revealCard } from './dom.js';
import { ModelPicker, profileSummary } from './model-choice.js';
import { getPlugin, onPluginsChanged, PreviewRequester } from './plugins.js';
import { hasProfiles } from './profile-row.js';
import { call, errorMessage } from './protocol.js';
import type { Profile, ServerInfo, Tool } from './protocol.js';
import { defaultProfileChange, noChoices, profileEdit, profileMove, profileProblem, profileRemoval } from './settings-model.js';
import type { SettingsChange, SettingsSaves } from './settings-model.js';
import { sortedBuiltins } from './tool-menu.js';

interface Host {
  saves: SettingsSaves;
  server(): ServerInfo | null;
  send: typeof call;
  // The number of times that the user left Settings. A reply after a close has no entry
  // in the view any more, so its error goes to a toast.
  visits(): number;
  hidden(): boolean;
  report(title: string, detail: string): void;
  // status shows the status of Settings again after an edit.
  status(): void;
}

// The Profiles card of Settings shows one group for each tool that can have profiles,
// sorted by name as in the Tools table. Each group has the Default profile menu of its
// tool, its profiles in the order of the Profile row of a draft, and Add profile. One
// editor dialog adds a profile or edits a saved profile. The fields save only with the
// button of the dialog. A removal asks first, because it has no undo. This card is the
// only place that changes profiles. Drafts and new terminals only select them.
export class ProfileSettings {
  private readonly card = element('settings-profiles', HTMLElement);
  private readonly heading = element('settings-profiles-title', HTMLElement);
  private readonly groups = element('settings-profile-groups', HTMLElement);
  private readonly error = element('profile-error', HTMLElement);
  private readonly dialog = element('profile-editor-dialog', HTMLDialogElement);
  private readonly removeDialog = element('profile-remove-dialog', HTMLDialogElement);
  private name = '';
  private command = '';
  private editorError = '';
  private readonly models: ModelPicker;
  private readonly previewReq: PreviewRequester;
  // The editor holds a new profile of tool, or an edit of profile.
  private editing: { tool: Tool; profile: Profile | null } | null = null;
  // The ID of the new profile of the editor. It stays for each attempt of the same entry.
  private newId = '';
  // The group that Manage… of a draft or of a new terminal opened.
  private focused = '';
  private busy = false;

  constructor(private readonly host: Host) {
    this.renderEditor();
    this.models = new ModelPicker('profile', { server: () => this.host.server(), changed: () => this.editorChanged(), send: this.host.send, hidden: () => !this.editorOpen() });
    this.previewReq = new PreviewRequester(this.host.send);
    // Escape is Cancel. The dialog stays open while a save runs.
    this.dialog.oncancel = event => {
      event.preventDefault();
      if (!this.busy) this.closeEditor();
    };
    // A plugin change can add or remove a group, for example after an install. The open
    // editor shows the command of the new plugin.
    onPluginsChanged(() => {
      if (this.host.saves.saved) this.render();
      if (this.editing) this.editorChanged();
    });
  }

  // The tools of the groups. A tool that is off keeps its group, so its profiles stay
  // for the time that it is on again. A tool whose plugin lost its options keeps its group
  // while it has profiles, so that the user can remove them.
  private get tools(): Tool[] {
    return sortedBuiltins((this.host.saves.saved?.tools ?? []).filter(tool => hasProfiles(tool) || tool.profiles.length > 0 || tool.defaultProfile));
  }

  private tool(id: string): Tool | undefined {
    return this.host.saves.saved?.tools.find(tool => tool.id === id);
  }

  editorOpen(): boolean { return !!this.editing; }

  // The entries that are not saved, by the names that the status of Settings shows.
  unsaved(): string[] {
    const entry = this.editing;
    if (!entry) return [];
    const { model, effort, permission } = this.models.options;
    const original = entry.profile ?? { name: '', ...noChoices };
    const edited = this.name.trim() !== original.name || model !== original.model || effort !== original.effort || permission !== original.permission;
    if (!edited) return [];
    return [entry.profile ? `Edit of ${entry.profile.name}` : `New profile for ${entry.tool.name}`];
  }

  // reveal scrolls to the group of a tool and moves the focus to its heading. Without a
  // group, it shows the card. Manage… of a draft and of a new terminal opens Settings
  // here.
  reveal(toolId: string): void {
    this.focused = toolId;
    this.render();
    const group = document.getElementById(groupId(toolId));
    const heading = document.getElementById(headingId(toolId));
    if (group && heading) revealCard(group, heading);
    else revealCard(this.card, this.heading);
  }

  // close discards the entries of the card when the user leaves Settings. A running save
  // continues.
  close(): void {
    this.focused = '';
    if (this.removeDialog.open) this.removeDialog.close();
    if (this.editing) this.discardEditor();
    this.error.hidden = true;
  }

  render(): void {
    const locked = this.busy || this.editorOpen();
    render(<>{this.tools.map(tool => {
      const plugin = getPlugin(tool.type);
      return (
        <section key={tool.id} id={groupId(tool.id)} class={`prompt-group profile-group${tool.id === this.focused ? ' focus' : ''}`}>
          <div class="prompt-group-head">
            <h4 id={headingId(tool.id)} tabIndex={-1}>{tool.name}</h4>
            <label class="profile-default">Default profile
              <select id={`profile-default-${tool.id}`} value={tool.defaultProfile} disabled={locked}
                onChange={event => void this.change(tool.id, defaultProfileChange(tool.id, event.currentTarget.value),
                  `The default profile of “${tool.name}” did not save.`)}>
                <option value="">CLI defaults</option>
                {tool.profiles.map(profile => <option key={profile.id} value={profile.id}>{profile.name}</option>)}
              </select>
            </label>
          </div>
          {tool.profiles.map((profile, index) => {
            const editing = this.editing?.profile?.id === profile.id && this.editing.tool.id === tool.id;
            return (
              <div key={profile.id} class={editing ? 'prompt-row editing' : 'prompt-row'}>
                <div class="prompt-row-name">{profile.name}</div>
                <div class="prompt-row-text">{profileSummary(plugin, profile)}</div>
                <SettingsActions prefix="profile" id={`${tool.id}-${profile.id}`} name={profile.name}
                  index={index} count={tool.profiles.length} locked={locked}
                  edit={() => this.openEditor(tool, profile)} move={offset => this.move(tool, profile, offset)}
                  remove={() => this.confirmRemove(tool, profile)} />
              </div>
            );
          })}
          {hasProfiles(tool) && <button type="button" id={addId(tool.id)} class="prompt-add-row"
            aria-label={`Add a profile to ${tool.name}`} disabled={locked} onClick={() => this.openEditor(tool, null)}>＋ Add profile</button>}
        </section>
      );
    })}</>, this.groups);
  }

  // openEditor shows the editor with a saved profile of a tool, or empty for a new
  // profile.
  private openEditor(tool: Tool, original: Profile | null): void {
    if (!this.host.saves.saved || this.editorOpen() || this.busy) return;
    this.editing = { tool, profile: original };
    if (!original) this.newId = '';
    this.name = original?.name ?? '';
    const choices = original ?? noChoices;
    this.models.set(tool.type, choices.model, choices.effort, choices.permission);
    this.editorError = '';
    this.error.hidden = true;
    this.editorChanged();
    if (!this.dialog.open) this.dialog.showModal();
    this.render();
    element('profile-name', HTMLInputElement).focus({ preventScroll: true });
  }

  private renderEditor(): void {
    const profile = this.editing?.profile;
    render(
      <SettingsEditor kind="profile" title={profile ? `Edit of ${profile.name}` : `New profile for ${this.editing?.tool.name ?? ''}`}
        submit={profile ? 'Save' : 'Add profile'} busy={this.busy} error={this.editorError}
        close={() => this.closeEditor()} save={() => this.save()}>
        <div class="model-field">
          <label for="profile-name">Name</label>
          <input id="profile-name" maxLength={200} placeholder="Deep work" autoComplete="off"
            disabled={this.busy} value={this.name} onInput={event => { this.name = event.currentTarget.value; this.host.status(); }} />
        </div>
        <div id="profile-models" class="model-fields" hidden />
        <p class="tool-preview"><code id="profile-command" class={this.command ? '' : 'no-command'}>{this.command || '(no startup command)'}</code></p>
      </SettingsEditor>, this.dialog);
  }

  // editorChanged shows the command that new sessions with the profile submit. The
  // server builds it with the CLI path of the tool.
  private editorChanged(): void {
    const entry = this.editing;
    if (!entry) return;
    this.command = entry.tool.command;
    this.renderEditor();
    this.previewReq.request(
      this.host.server(),
      { toolType: entry.tool.type, path: entry.tool.path, ...this.models.options },
      preview => {
        if (preview.command) this.command = preview.command;
        if (preview.error || !this.busy) this.editorError = preview.error ?? '';
        this.renderEditor();
      },
    );
    this.host.status();
  }

  // discardEditor hides the editor and forgets its entry.
  private discardEditor(): void {
    this.editing = null;
    this.newId = '';
    this.previewReq.cancel();
    if (this.dialog.open) this.dialog.close();
    this.editorError = '';
    this.render();
  }

  // closeEditor hides the editor and moves the focus to Edit of the profile, or to Add
  // profile of its tool.
  private closeEditor(profileId = this.editing?.profile?.id): void {
    const toolId = this.editing?.tool.id ?? '';
    this.discardEditor();
    this.host.status();
    const edit = profileId ? document.getElementById(`profile-edit-${toolId}-${profileId}`) : null;
    (edit ?? document.getElementById(addId(toolId)) ?? this.heading).focus({ preventScroll: true });
  }

  private save(): void {
    const entry = this.editing;
    if (!this.host.saves.saved || this.busy || !entry) return;
    const original = entry.profile;
    const name = this.name.trim();
    const id = original?.id ?? (this.newId ||= crypto.randomUUID());
    // This check gives the error without a request. The change checks the name again
    // against the latest settings, which can have a profile from another view.
    const problem = profileProblem(this.tool(entry.tool.id)?.profiles ?? [], name, id);
    if (problem) {
      this.editorError = problem;
      this.renderEditor();
      element('profile-name', HTMLInputElement).focus();
      return;
    }
    const failure = original ? `The edit of “${original.name}” did not save.` : `The new profile “${name}” did not save.`;
    void this.change(entry.tool.id, profileEdit(entry.tool.id, { id, name, ...this.models.options }, original ?? undefined), failure, () => this.closeEditor(id));
  }

  private confirmRemove(tool: Tool, profile: Profile): void {
    if (this.busy) return;
    this.error.hidden = true;
    const fallback = tool.defaultProfile === profile.id ? ` New ${tool.name} sessions then start with the CLI defaults.` : '';
    const close = () => this.removeDialog.close();
    render(
      <ConfirmRemoval kind="profile" close={close} remove={() => {
        close();
        void this.change(tool.id, profileRemoval(tool.id, profile.id), `The removal of “${profile.name}” did not save.`);
      }}>
        <p id="profile-remove-summary" class="form-help">
          “{profile.name}” leaves the Profile row of {tool.name}. Drafts and terminals keep their choices.{fallback} A removal has no undo.
        </p>
      </ConfirmRemoval>, this.removeDialog);
    this.removeDialog.showModal();
  }

  private move(tool: Tool, profile: Profile, offset: number): void {
    void this.change(tool.id, profileMove(tool.id, profile.id, offset), `The move of “${profile.name}” did not save.`);
  }

  private setBusy(busy: boolean): void {
    this.busy = busy;
    if (this.editing) this.renderEditor();
    this.models.disabled = busy;
  }

  // Save a change of the profiles of a tool. failure names the action for the error
  // toast. The toast shows when the user left Settings before the reply. Otherwise the
  // editor or the card shows the error.
  private async change(toolId: string, change: SettingsChange, failure: string, done?: () => void): Promise<void> {
    if (this.busy) return;
    const visit = this.host.visits();
    const focused = document.activeElement;
    this.editorError = '';
    this.error.hidden = true;
    this.setBusy(true);
    this.render();
    let saved = false;
    try {
      await this.host.saves.enqueue(() => this.host.saves.save(change));
      saved = true;
    } catch (cause) {
      if (visit !== this.host.visits()) this.host.report(failure, errorMessage(cause));
      else if (done) this.editorError = errorMessage(cause);
      else {
        this.error.textContent = errorMessage(cause);
        this.error.hidden = false;
      }
    } finally {
      this.setBusy(false);
      this.render();
      if (saved && done && visit === this.host.visits()) done();
      else if ((focused instanceof HTMLButtonElement || focused instanceof HTMLSelectElement) && document.activeElement === document.body && !this.host.hidden()) this.restoreFocus(focused.id, toolId);
    }
  }

  // restoreFocus moves the focus back to the control of the change. After a removal, it
  // moves the focus to Add profile of the tool.
  private restoreFocus(controlId: string, toolId: string): void {
    const control = document.getElementById(controlId);
    if ((control instanceof HTMLButtonElement || control instanceof HTMLSelectElement) && !control.disabled) {
      control.focus();
      return;
    }
    document.getElementById(addId(toolId))?.focus();
  }
}

const groupId = (toolId: string) => `profile-group-${toolId}`;
const headingId = (toolId: string) => `profile-group-title-${toolId}`;
const addId = (toolId: string) => `profile-add-${toolId}`;
