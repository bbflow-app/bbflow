import { ConfirmRemoval, SettingsEditor } from './settings-dialogs.js';
import { render } from 'preact';
import { SettingsList, type SettingsItem } from './settings-list.js';
import { SettingsActions } from './settings-actions.js';
import { element } from './dom.js';
import { errorMessage } from './protocol.js';
import type { Prompt, PromptGroup } from './protocol.js';
import { groupEdit, groupMove, groupProblem, groupPrompts, groupRemoval, promptEdit, promptMove, promptProblem, promptRemoval } from './settings-model.js';
import type { SettingsChange, SettingsSaves } from './settings-model.js';

interface Host {
  leave(next?: () => void): void;
  saves: SettingsSaves;
  // The number of times that the user left Settings. A reply after a close has no entry
  // in the view any more, so its error goes to a toast.
  visits(): number;
  hidden(): boolean;
  report(title: string, detail: string): void;
  // status shows the status of Settings again after an edit.
  status(): void;
}

// The value of New group… in the Group list of the prompt editor. A group ID is never
// this value, because the client makes the IDs with crypto.randomUUID.
const newGroupChoice = '\u0000new';
// The removal of a group lists this many names of its prompts.
const listedNames = 6;

const count = (n: number) => `${n} ${n === 1 ? 'prompt' : 'prompts'}`;

// The Prompts tab of Settings shows the prompts at the top level of the ＋ menu, then
// one block for each group, in the order of the menu. One editor dialog adds a prompt
// or edits a saved prompt. Another dialog adds or renames a group. The fields save only
// with the button of the dialog. A removal asks first, because it has no undo.
export class PromptSettings {
  private readonly list: SettingsList;
  private readonly heading = element('settings-prompts-title', HTMLElement);
  private readonly addGroup = element('prompt-group-add', HTMLButtonElement);
  private readonly error = element('prompt-error', HTMLElement);
  private readonly dialog = element('prompt-editor-dialog', HTMLDialogElement);
  private readonly removeDialog = element('prompt-remove-dialog', HTMLDialogElement);
  private readonly groupDialog = element('prompt-group-dialog', HTMLDialogElement);
  private readonly groupRemoveDialog = element('prompt-group-remove-dialog', HTMLDialogElement);
  private name = '';
  private text = '';
  private group = '';
  private newGroup = '';
  private groupName = '';
  private editorError = '';
  // The editor holds a new prompt, or an edit of editing.
  private adding = false;
  private editing: Prompt | null = null;
  // The group of a new prompt when the editor opened.
  private addGroupId = '';
  // The IDs of the new prompt and of a new group of the editor. They stay for each
  // attempt of the same entry.
  private newId = '';
  private newGroupId = '';
  // The group dialog holds a new group, or a rename of renaming.
  private groupAdding = false;
  private renaming: PromptGroup | null = null;
  private groupDialogId = '';
  private busy = false;

  constructor(private readonly host: Host) {
    this.list = new SettingsList('prompt', host.leave);
    this.addGroup.onclick = () => host.leave(() => this.openGroupEditor(null));
  }

  get saving(): boolean { return this.busy; }

  cancelEditor(): void {
    if (this.groupAdding || this.renaming) this.closeGroupEditor();
    else this.closeEditor();
  }

  private get prompts(): Prompt[] { return this.host.saves.saved?.prompts ?? []; }
  private get promptGroups(): PromptGroup[] { return this.host.saves.saved?.promptGroups ?? []; }

  editorOpen(): boolean { return this.adding || !!this.editing || this.groupAdding || !!this.renaming; }

  // The entries that are not saved, by the names that the status of Settings shows.
  unsaved(): string[] {
    const names: string[] = [];
    if (this.adding && (this.name.trim() || this.text || this.group !== this.addGroupId)) names.push('New prompt');
    if (this.editing && (this.name.trim() !== this.editing.name || this.text !== this.editing.text || this.group !== this.editing.group)) names.push(`Edit of ${this.editing.name}`);
    if (this.groupAdding && this.groupName.trim()) names.push('New group');
    if (this.renaming && this.groupName.trim() !== this.renaming.name) names.push(`Rename of ${this.renaming.name}`);
    return names;
  }

  reveal(): void {
    this.list.select('');
    this.heading.focus({ preventScroll: true });
  }

  // Closing Settings discards edits. A running save continues.
  close(): void {
    if (this.removeDialog.open) this.removeDialog.close();
    if (this.groupRemoveDialog.open) this.groupRemoveDialog.close();
    if (this.adding || this.editing) this.discardEditor();
    if (this.groupAdding || this.renaming) this.discardGroupEditor();
    this.error.hidden = true;
  }

  render(): void {
    const prompts = this.prompts, groups = this.promptGroups;
    const locked = this.busy || this.editorOpen();
    this.addGroup.disabled = this.busy || this.groupAdding;
    const block = (group: PromptGroup | null, index: number): SettingsItem => {
      const id = group?.id ?? '';
      const list = groupPrompts(prompts, id);
      const name = group?.name ?? 'Top level';
      const detail = (
        <section key={id} class="prompt-group" data-group-id={id} data-detail={id}>
          <div class="prompt-group-head">
            {!group && <h4>{name}</h4>}
            {group && <SettingsActions prefix="prompt-group" id={id} name={name} rename
              index={index} count={groups.length} locked={locked} edit={() => this.openGroupEditor(group)}
              move={offset => this.moveGroup(group, offset)} remove={() => this.confirmRemoveGroup(group)} />}
            <button type="button" class="prompt-add-row" id={group ? `prompt-add-group-${id}` : 'prompt-add-top-level'}
              aria-label={`Add a prompt to ${name}`} disabled={locked} onClick={() => this.openEditor(null, id)}>＋ Add prompt</button>
          </div>
          <div class="settings-card">
            {!list.length && <p class="empty-prompts">No prompts yet.</p>}
            {list.map((prompt, position) => (
              <div key={prompt.id} data-prompt-id={prompt.id} class="prompt-row">
                <SettingsActions prefix="prompt" id={prompt.id} name={prompt.name} summary={prompt.text.trim().replace(/\s+/g, ' ')} index={position} count={list.length}
                  locked={locked} edit={() => this.openEditor(prompt)} move={offset => this.move(prompt, offset)}
                  remove={() => this.confirmRemove(prompt)} />
              </div>
            ))}
          </div>
        </section>
      );
      const icon = <svg class={group ? 'setting-icon folder' : 'setting-icon'} viewBox="0 0 24 24" aria-hidden="true">
        <path d={group ? 'M2 5h8l2 2h10v12H2zM2 9h20' : 'M5 3h14v18l-7-5-7 5ZM9 7h6m-6 4h4'} />
      </svg>;
      return { key: id, name, icon, note: String(list.length), detail };
    };
    this.list.update([block(null, -1), ...groups.map(block)], prompts[0]?.group ?? '');
  }

  // openEditor shows the editor with a saved prompt, or empty for a new prompt of group.
  private openEditor(original: Prompt | null, group = ''): void {
    if (!this.host.saves.saved || this.editorOpen() || this.busy) return;
    this.editing = original;
    this.adding = !original;
    if (!original) this.newId = '';
    this.newGroupId = '';
    this.addGroupId = group;
    this.name = original?.name ?? '';
    this.text = original?.text ?? '';
    this.group = original?.group ?? group;
    this.newGroup = '';
    this.editorError = '';
    this.renderEditor();
    this.error.hidden = true;
    this.dialog.show();
    this.dialog.scrollTop = 0;
    this.render();
    this.host.status();
    element('prompt-name', HTMLInputElement).focus({ preventScroll: true });
  }

  private renderEditor(): void {
    const original = this.editing;
    render(
      <SettingsEditor kind="prompt" title={original ? `Edit ${original.name}` : 'New prompt'} submit={original ? 'Save' : 'Add prompt'}
        busy={this.busy} error={this.editorError} close={() => this.closeEditor()} save={() => this.save()}>
        <div class="model-field">
          <label for="prompt-name">Name</label>
          <input id="prompt-name" placeholder="Review PR" autoComplete="off" disabled={this.busy} value={this.name}
            onInput={event => { this.name = event.currentTarget.value; this.host.status(); }} />
        </div>
        <div class="model-field">
          <label for="prompt-group">Group</label>
          <select id="prompt-group" disabled={this.busy} value={this.group} onChange={event => {
            this.group = event.currentTarget.value;
            this.renderEditor();
            if (this.group === newGroupChoice) element('prompt-new-group', HTMLInputElement).focus();
            this.host.status();
          }}>
            <option value="">None (top level)</option>
            {this.promptGroups.map(group => <option key={group.id} value={group.id}>{group.name}</option>)}
            <option value={newGroupChoice}>New group…</option>
          </select>
        </div>
        <div id="prompt-new-group-field" class="model-field" hidden={this.group !== newGroupChoice}>
          <label for="prompt-new-group">Name of the new group</label>
          <input id="prompt-new-group" placeholder="Reviews" autoComplete="off" disabled={this.busy} value={this.newGroup}
            onInput={event => { this.newGroup = event.currentTarget.value; this.host.status(); }} />
        </div>
        <div class="model-field">
          <label for="prompt-text">Text</label>
          <textarea id="prompt-text" rows={8} placeholder="Use the review-loop skill as the reviewer for PR #" spellcheck
            disabled={this.busy} value={this.text} onInput={event => { this.text = event.currentTarget.value; this.host.status(); }} />
        </div>
      </SettingsEditor>, this.dialog);
  }

  // discardEditor hides the editor and forgets its entry.
  private discardEditor(): void {
    this.editing = null;
    this.adding = false;
    this.newId = this.newGroupId = '';
    if (this.dialog.open) this.dialog.close();
    this.render();
  }

  // closeEditor hides the editor and moves the focus to Edit of the prompt, or to Add
  // prompt of the group of the new prompt.
  private closeEditor(focusId = this.editing?.id): void {
    const group = this.addGroupId;
    this.discardEditor();
    this.host.status();
    const item = this.prompts.find(prompt => prompt.id === focusId);
    if (item) this.list.select(item.group);
    const edit = focusId ? document.getElementById(`prompt-edit-${focusId}`) : null;
    (edit ?? this.addButton(group)).focus();
  }

  private addButton(group: string): HTMLElement {
    return document.getElementById(group ? `prompt-add-group-${group}` : 'prompt-add-top-level') ?? this.addGroup;
  }

  private showEditorError(message: string, id: string): void {
    this.editorError = message;
    this.renderEditor();
    document.getElementById(id)?.focus();
  }

  private save(): void {
    if (!this.host.saves.saved || this.busy || !(this.adding || this.editing)) return;
    const original = this.editing;
    const name = this.name.trim();
    const text = this.text.replace(/\r\n?/g, '\n');
    const id = original?.id ?? (this.newId ||= crypto.randomUUID());
    // These checks give the error without a request. The change checks the names again
    // against the latest settings, which can have a prompt or a group from another view.
    const problem = promptProblem(this.prompts, name, text, id);
    if (problem?.field === 'name') return this.showEditorError(problem.message, 'prompt-name');
    let group = this.group;
    let newGroup: PromptGroup | undefined;
    if (group === newGroupChoice) {
      newGroup = { id: this.newGroupId ||= crypto.randomUUID(), name: this.newGroup.trim() };
      const groupError = groupProblem(this.promptGroups, newGroup.name, newGroup.id);
      if (groupError) return this.showEditorError(groupError, 'prompt-new-group');
      group = newGroup.id;
    }
    if (problem) return this.showEditorError(problem.message, 'prompt-text');
    const failure = original ? `The edit of “${original.name}” did not save.` : `The new prompt “${name}” did not save.`;
    void this.change(promptEdit({ id, name, text, group }, original ?? undefined, newGroup), failure, () => this.closeEditor(id));
  }

  private confirmRemove(prompt: Prompt): void {
    if (this.busy) return;
    this.error.hidden = true;
    const close = () => this.removeDialog.close();
    render(
      <ConfirmRemoval kind="prompt" close={close} remove={() => {
        close();
        void this.change(promptRemoval(prompt.id), `The removal of “${prompt.name}” did not save.`);
      }}>
        <p id="prompt-remove-summary" class="form-help">
          “{prompt.name}” leaves the ＋ menu of every session. Drafts and sent messages keep their text. A removal has no undo.
        </p>
      </ConfirmRemoval>, this.removeDialog);
    this.removeDialog.showModal();
  }

  private move(prompt: Prompt, offset: number): void {
    void this.change(promptMove(prompt.id, offset), `The move of “${prompt.name}” did not save.`);
  }

  // openGroupEditor shows the group dialog with a saved group to rename, or empty for a
  // new group.
  private openGroupEditor(original: PromptGroup | null): void {
    if (!this.host.saves.saved || this.editorOpen() || this.busy) return;
    this.renaming = original;
    this.groupAdding = !original;
    if (!original) this.groupDialogId = '';
    this.groupName = original?.name ?? '';
    this.editorError = '';
    this.renderGroupEditor();
    this.error.hidden = true;
    this.groupDialog.show();
    this.groupDialog.scrollTop = 0;
    this.render();
    this.host.status();
    element('prompt-group-name', HTMLInputElement).focus({ preventScroll: true });
  }

  private renderGroupEditor(): void {
    const original = this.renaming;
    render(
      <SettingsEditor kind="prompt-group" title={original ? `Rename ${original.name}` : 'New group'}
        submit={original ? 'Rename' : 'Add group'} busy={this.busy} error={this.editorError}
        close={() => this.closeGroupEditor()} save={() => this.saveGroup()}>
        <div class="model-field">
          <label for="prompt-group-name">Name</label>
          <input id="prompt-group-name" placeholder="Reviews" autoComplete="off" disabled={this.busy} value={this.groupName}
            onInput={event => { this.groupName = event.currentTarget.value; this.host.status(); }} />
        </div>
      </SettingsEditor>, this.groupDialog);
  }

  private discardGroupEditor(): void {
    this.renaming = null;
    this.groupAdding = false;
    this.groupDialogId = '';
    if (this.groupDialog.open) this.groupDialog.close();
    this.render();
  }

  // closeGroupEditor hides the group dialog and moves the focus to Rename of the group.
  // A new group has no prompts yet, so the focus goes to its Add prompt.
  private closeGroupEditor(saved?: string): void {
    const renamed = this.renaming?.id;
    this.discardGroupEditor();
    this.host.status();
    if (saved) this.list.select(saved);
    const target = renamed ? document.getElementById(`prompt-group-rename-${renamed}`) : saved ? document.getElementById(`prompt-add-group-${saved}`) : null;
    (target ?? this.addGroup).focus({ preventScroll: true });
  }

  private saveGroup(): void {
    if (!this.host.saves.saved || this.busy || !(this.groupAdding || this.renaming)) return;
    const original = this.renaming;
    const name = this.groupName.trim();
    const id = original?.id ?? (this.groupDialogId ||= crypto.randomUUID());
    const problem = groupProblem(this.promptGroups, name, id);
    if (problem) {
      this.editorError = problem;
      this.renderGroupEditor();
      element('prompt-group-name', HTMLInputElement).focus();
      return;
    }
    const failure = original ? `The rename of the group “${original.name}” did not save.` : `The new group “${name}” did not save.`;
    void this.change(groupEdit({ id, name }, original ?? undefined), failure, () => this.closeGroupEditor(id));
  }

  private moveGroup(group: PromptGroup, offset: number): void {
    void this.change(groupMove(group.id, offset), `The move of the group “${group.name}” did not save.`);
  }

  // confirmRemoveGroup asks what happens to the prompts of the group. Keep is selected
  // first, so that Enter never removes prompts.
  private confirmRemoveGroup(group: PromptGroup): void {
    if (this.busy) return;
    const prompts = groupPrompts(this.prompts, group.id);
    this.error.hidden = true;
    const names = prompts.slice(0, listedNames).map(prompt => prompt.name).join(', ');
    const groups = this.promptGroups.filter(item => item.id !== group.id);
    const close = () => this.groupRemoveDialog.close();
    let destination = '';
    const show = (drop: boolean) => {
      const keep = () => show(false);
      render(
        <ConfirmRemoval kind="prompt-group" title={`Remove “${group.name}”?`} danger={drop}
          action={!prompts.length ? 'Remove group' : drop ? 'Remove group and prompts' : 'Move prompts and remove group'}
          close={close} remove={() => {
            close();
            const remove = drop ? prompts.map(prompt => prompt.id) : [];
            void this.change(groupRemoval(group.id, drop ? '' : destination, remove), `The removal of the group “${group.name}” did not save.`);
          }}>
          <fieldset id="prompt-group-remove-choice" class="group-removal" hidden={!prompts.length}>
            <legend class="sr-only">The prompts of the group</legend>
            <div class="group-removal-choice">
              <input id="prompt-group-keep" type="radio" name="prompt-group-fate" value="keep" checked={!drop} onChange={keep} />
              <span class="group-removal-body">
                <label id="prompt-group-keep-text" for="prompt-group-keep">Move its {count(prompts.length)} to</label>
                <select id="prompt-group-destination" aria-label="Move the prompts to" value={destination}
                  onFocus={keep} onClick={keep} onChange={event => { destination = event.currentTarget.value; keep(); }}>
                  <option value="">Top level</option>
                  {groups.map(item => <option key={item.id} value={item.id}>{item.name}</option>)}
                </select>
              </span>
            </div>
            <label class="group-removal-choice" for="prompt-group-drop">
              <input id="prompt-group-drop" type="radio" name="prompt-group-fate" value="remove" checked={drop} onChange={() => show(true)} />
              <span class="group-removal-body">
                <span id="prompt-group-drop-text">Remove its {count(prompts.length)}</span>
                <span id="prompt-group-drop-names" class="group-removal-names">
                  {prompts.length > listedNames ? `${names}, and ${prompts.length - listedNames} more` : names}
                </span>
              </span>
            </label>
            <p class="form-help">A removal has no undo.</p>
          </fieldset>
        </ConfirmRemoval>, this.groupRemoveDialog);
    };
    show(false);
    this.groupRemoveDialog.showModal();
    document.getElementById(prompts.length ? 'prompt-group-keep' : 'prompt-group-remove-submit')?.focus();
  }

  private setBusy(busy: boolean): void {
    this.busy = busy;
    if (this.adding || this.editing) this.renderEditor();
    if (this.groupAdding || this.renaming) this.renderGroupEditor();
    this.render();
  }

  // Save a change of the prompts. failure names the action for the error toast. The
  // toast shows when the user left Settings before the reply. Otherwise the editor or
  // the card shows the error.
  private async change(change: SettingsChange, failure: string, done?: () => void): Promise<void> {
    if (this.busy) return;
    const visit = this.host.visits();
    const focused = document.activeElement;
    const promptId = focused instanceof HTMLElement ? focused.closest<HTMLElement>('[data-prompt-id]')?.dataset.promptId : undefined;
    const index = this.prompts.findIndex(prompt => prompt.id === promptId);
    this.editorError = '';
    this.error.hidden = true;
    this.setBusy(true);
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
      if (saved && done && visit === this.host.visits()) done();
      else if (focused instanceof HTMLButtonElement && document.activeElement === document.body && !this.host.hidden()) this.restoreFocus(focused.id, index);
    }
  }

  // restoreFocus moves the focus back to the button of the change. After a removal, or
  // at the end of a group, it moves the focus to Edit of the nearest prompt, or to Add
  // group.
  private restoreFocus(buttonId: string, index: number): void {
    const button = document.getElementById(buttonId);
    if (button instanceof HTMLButtonElement && !button.disabled) {
      button.focus();
      return;
    }
    const prompts = this.prompts;
    const id = buttonId.replace(/^prompt-(edit|move-up|move-down|remove)-/, '');
    const prompt = prompts.find(candidate => candidate.id === id) ?? (index >= 0 ? prompts[Math.min(index, prompts.length - 1)] : undefined);
    const edit = prompt ? document.getElementById(`prompt-edit-${prompt.id}`) : null;
    (edit ?? this.addGroup).focus();
  }
}
