import { render, type ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { element } from './dom.js';
import { sessionTitle, type Project } from './protocol.js';
import { Reorder, type OrderRow } from './reorder.js';
import { DialogEdits } from './restart.js';
import type { StopText } from './session-status.js';

type Member = { id: string; title: string; autoTitle?: string; status?: string };
type Form =
  | { kind: 'unsaved-message'; project: string; text: string }
  | { kind: 'project'; project: Project | null; save(name: string, workspace: string): void }
  | { kind: 'reorder'; group: 'projects' | 'pinned'; order: OrderRow[]; save(ids: string[]): void }
  | { kind: 'remove-project'; project: Project; save(): void }
  | { kind: 'rename'; name: string; placeholder: string; save(name: string): void }
  | { kind: 'archive'; session: Member; members: Member[]; save(ids: string[]): void }
  | { kind: 'stop'; text: StopText; save(): void };

function folderValue(input: HTMLInputElement, project: Project | null): string {
  // Keep the saved path exactly on a name change, even if it ends in a space.
  return project && input.value === input.defaultValue ? project.workspace : input.value.trim();
}

function ProjectFolder({ project, busy }: { project: Project | null; busy: boolean }) {
  const [changed, setChanged] = useState(false);
  return <>
    <label id="project-folder">Folder<input id="project-workspace" placeholder="~/projects/my-project"
      defaultValue={project?.workspace ?? ''} required disabled={busy}
      onInput={event => setChanged(folderValue(event.currentTarget, project) !== project?.workspace)} /></label>
    {project && changed && <p class="form-help">Existing sessions and drafts keep their folders. bbflow does not move files.</p>}
  </>;
}

// The native dialog owns focus and Escape. The form keeps its inputs while a request
// runs or an error shows. Opening the dialog again starts a fresh edit.
export class SessionDialogs {
  private current: { dialog: HTMLDialogElement; form: Form; error: string } | undefined;
  private edits: DialogEdits<HTMLDialogElement> | undefined;
  private busy = false;
  private stopping = false;

  show(form: Form, error = ''): void {
    const dialog = element(`${form.kind}-dialog`, HTMLDialogElement);
    this.current = { dialog, form, error };
    if (!dialog.open) render(null, dialog);
    this.render();
    if (dialog.open) return;
    dialog.showModal();
    const fields = [...dialog.querySelectorAll('input')];
    this.edits = new DialogEdits([{ dialog, fields }]);
    this.edits.opened(dialog);
  }

  get hasUnsavedMessage(): boolean {
    return this.current?.form.kind === 'unsaved-message' && this.current.dialog.open;
  }

  get unsaved(): boolean {
    const dialog = this.current?.dialog;
    return this.hasUnsavedMessage || !!this.edits?.changed() ||
      !!(dialog?.open && dialog.querySelector('.reorder-list[data-changed=true]'));
  }

  controls(busy: boolean): void {
    if (this.busy === busy) return;
    this.busy = busy;
    if (!busy) this.stopping = false;
    if (this.current?.dialog.open) this.render();
  }

  error(message: string): void {
    if (!this.current?.dialog.open) return;
    this.current.error = message;
    this.render();
  }

  private render(): void {
    if (!this.current) return;
    const { dialog, form, error } = this.current;
    const { kind } = form;
    const busy = this.busy;
    const show = (title: string, submit: string, save: () => void, children: ComponentChildren) => {
      render(<form id={`${kind}-form`} onSubmit={event => {
        event.preventDefault();
        if (!busy) save();
      }}>
        <div class="dialog-heading">
          <h2 id={`${kind}-title`}>{title}</h2>
          <button type="button" id={`cancel-${kind}`} class="text-button" aria-label={`Close ${kind.replace('-', ' ')}`}
            disabled={this.stopping} onClick={() => dialog.close()}>✕</button>
        </div>
        {children}
        <p id={`${kind}-error`} class="form-error" role="alert" hidden={!error}>{error}</p>
        <button id={`${kind}-submit`} type="submit" class="primary" disabled={busy}>{submit}</button>
      </form>, dialog);
    };
    switch (form.kind) {
      case 'unsaved-message':
        show(`Unsaved message for ${form.project}`, 'Copy message', async () => {
          try {
            await navigator.clipboard.writeText(form.text);
            if (this.current?.form === form) dialog.close();
          } catch {
            if (this.current?.form === form) this.error('Select the message and copy it manually.');
          }
        }, <label>Closing discards this message.
          <textarea rows={5} readOnly value={form.text} aria-label="Unsaved message" />
        </label>);
        break;
      case 'project': {
        const project = form.project;
        const save = () => form.save(element('project-name', HTMLInputElement).value,
          folderValue(element('project-workspace', HTMLInputElement), project));
        show(project ? 'Edit project' : 'Add project', project ? 'Save' : 'Add project', save, <>
          <label>Project name<input id="project-name" maxLength={200} placeholder="Folder name"
            defaultValue={project?.name ?? ''} required={!!project} disabled={busy} /></label>
          <ProjectFolder project={project} busy={busy} />
        </>);
        break;
      }
      case 'reorder':
        render(<>
          <div class="dialog-heading"><h2 id="reorder-title">{form.group === 'pinned' ? 'Reorder pinned sessions' : 'Reorder projects'}</h2></div>
          {error && <p class="form-error" role="alert">{error}</p>}
          <Reorder order={form.order} busy={busy} save={form.save} close={() => dialog.close()} />
        </>, dialog);
        break;
      case 'remove-project':
        show('Remove this project?', 'Remove project', form.save, <>
          <p id="remove-project-summary" class="form-help">The sessions of “{form.project.name}” move to Standalone. Pinned sessions stay in Pinned.</p>
          <p id="remove-project-keep" class="form-help">The folder and the session history stay.</p>
        </>);
        break;
      case 'rename':
        show('Rename session', 'Save title', () => form.save(element('rename-name', HTMLInputElement).value),
          <label>Session title<input id="rename-name" maxLength={200} defaultValue={form.name} placeholder={form.placeholder} disabled={busy} /></label>);
        break;
      case 'archive': {
        const { session, members } = form;
        const title = sessionTitle(session) || 'Untitled session';
        const summary = members.length
          ? `This archives “${title}” and ${members.length} sub-session${members.length === 1 ? '' : 's'}:`
          : `This archives “${title}”. It has no sub-sessions now.`;
        show('Archive this family?', 'Archive family', () => form.save(members.map(member => member.id)), <>
          <p id="archive-summary" class="form-help">{summary}</p>
          <ul id="archive-members" class="archive-members">{[session, ...members].map(member =>
            <li key={member.id}>{sessionTitle(member) || (member.status === 'draft' ? 'Untitled draft' : 'Untitled session')}</li>
          )}</ul>
        </>);
        break;
      }
      case 'stop': {
        const { text } = form;
        // The page is already busy on open. Keep Close available for initial focus.
        show(text.title, text.submit, () => {
          this.stopping = true;
          form.save();
        }, <>
          <p id="stop-summary" class="form-help">{text.summary}</p>
          <ul id="stop-members" class="archive-members" hidden={!text.lines.length}>{text.lines.map(line => <li>{line}</li>)}</ul>
          <p id="stop-note" class="form-help" hidden={!text.note}>{text.note}</p>
          <p id="stop-help" class="form-help">bbflow keeps the history. Commands in the Shell view keep running.</p>
        </>);
        break;
      }
    }
  }
}
