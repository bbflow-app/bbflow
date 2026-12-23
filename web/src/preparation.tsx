import { render } from 'preact';
import { type Composer, sendShortcut } from './composer.js';
import { managedFolder, previewDialogError, terminalNote } from './continue.js';
import { element, showCommand } from './dom.js';
import { InputFields } from './launch-inputs.js';
import { DraftHeading } from './draft-heading.js';
import { followField, keyboardShown } from './keyboard.js';
import { ModelPicker } from './model-choice.js';
import { getPlugin, loadPlugins, onPluginsChanged, PreviewRequester } from './plugins.js';
import { ProfileRow } from './profile-row.js';
import { call, errorMessage } from './protocol.js';
import { defaultProfileChoices } from './settings-model.js';
import { ToolCards, toolCardChoices } from './tool-cards.js';
import type { ToolCardChoice } from './tool-cards.js';
import { modeTools } from './tool-menu.js';
import type { InputValues, PreparedSession, ServerInfo, Settings, Tool } from './protocol.js';

function ModeIcon({ chat }: { chat: boolean }) {
  return <svg class="mode-icon" viewBox="0 0 16 16" aria-hidden="true">
    {chat ? <path d="M2.5 3.5h11a1 1 0 011 1v6a1 1 0 01-1 1H7l-3 2.5v-2.5H2.5a1 1 0 01-1-1v-6a1 1 0 011-1z"/> :
      <><rect x="1.5" y="2.5" width="13" height="11" rx="2"/><path d="M4.5 6l2 2-2 2M8 10.5h3.5"/></>}
  </svg>;
}

export class PreparationEditor {
  private readonly panel = element('preparation', HTMLElement);
  private readonly editor = element('composer', HTMLElement);
  private readonly editorSlot = element('draft-editor', HTMLElement);
  private readonly message = element('composer-text', HTMLTextAreaElement);
  private readonly startInfo = element('draft-info', HTMLElement);
  private readonly startButtons = element('draft-buttons', HTMLElement);
  private readonly otherStart = element('other-start', HTMLButtonElement);
  private readonly note = element('draft-note', HTMLElement);
  private readonly fix = element('draft-fix', HTMLButtonElement);
  private readonly startIcon = document.createElement('span');
  private readonly status = element('composer-status', HTMLElement);
  private readonly review = element('composer-review', HTMLButtonElement);
  private readonly working = element('chat-working', HTMLElement);
  private readonly submit = element('composer-submit', HTMLButtonElement);
  private readonly back = element('draft-back', HTMLElement);
  private readonly settings = element('draft-settings', HTMLElement);
  private readonly heading = element('draft-heading', HTMLElement);
  // Keep the step when the same draft reopens after Manage… or a failed start.
  private configuring = '';
  private readonly form = element('launch-form', HTMLFormElement);
  // The name is a field in the toolbar, in the place of the session title.
  private readonly name = element('launch-name', HTMLInputElement);
  private readonly tool = element('launch-tool', HTMLSelectElement);
  private readonly workspace = element('launch-workspace', HTMLElement);
  private worktree = false;
  private base = '';
  private branch = '';
  private parentPath = '';
  private managed = false;
  private repository = '';
  private readonly error = element('launch-error', HTMLElement);
  private readonly command = element('launch-command', HTMLElement);
  // The mode of the session. Only a plugin with chat offers chat mode. A terminal session offers each tool.
  private readonly mode = element('launch-mode', HTMLElement);
  private chat = false;
  private shellOff = false;
  private defaultTool = '';
  private readonly models: ModelPicker;
  private readonly profiles: ProfileRow;
  // The cards of the tools of the mode. The tool menu holds the value.
  private readonly toolCards: ToolCards;
  private cardChoices: ToolCardChoice[] = [];
  private readonly inputs: InputFields;
  private readonly previewReq = new PreviewRequester();
  // The tools of Settings that are on, when the draft opened.
  private tools: Tool[] = [];
  // All tools of Settings then, also a tool that is off. A draft keeps such a tool.
  private settingsTools: Tool[] = [];
  private session: PreparedSession | null = null;
  private edits = 0;
  private saved = 0;
  private saving: Promise<void> | undefined;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private inspecting = 0;
  private inspection: Promise<void> | undefined;
  private checking = false;
  private available = false;
  private blocked = false;
  private archived = false;
  // previewProblem blocks Start when a plugin is missing or options fail validation.
  private previewProblem = '';
  // A sub-session can start in the parent workspace only after the first terminal of the
  // parent started. Before that, the parent has no launch workspace.
  private parentReady = true;
  // The number of opens, closes, and stops of the editor. An open ends without a change
  // of the form when a later one came during its wait.
  private turns = 0;

  constructor(private readonly host: {
    server(): ServerInfo | null;
    changed(session: PreparedSession): void;
    // The user asked for the start from the form, with Enter in a field.
    start(): void;
    // The form can start now, or cannot.
    controls(): void;
    // Manage… of the Profile row opens the profiles of the tool in Settings.
    manage(toolId: string): void;
  }) {
    const writing = () => this.writing || this.editor.parentElement?.classList.contains('chat-mode');
    // iOS pans the whole page to a visible caret even when the editor fits.
    // Move only the textarea offscreen during focus and restore it before paint.
    this.message.addEventListener('focus', () => {
      if (!writing() || keyboardShown() || !window.CSS.supports('-webkit-touch-callout', 'none')) return;
      this.message.style.transform = 'translateY(-100vh)';
      window.requestAnimationFrame(() => this.message.style.removeProperty('transform'));
    });
    // On iOS, blurring the message on mousedown can move a button before the click.
    // Let the menu or session options take focus on click.
    const keepFocus = (event: MouseEvent) => {
      if (event.button === 0 && writing() && keyboardShown() && document.activeElement === this.message) event.preventDefault();
    };
    for (const id of ['composer-submit', 'composer-menu-open', 'chat-choices', 'chat-expand']) {
      element(id, HTMLButtonElement).addEventListener('mousedown', keepFocus);
    }
    // Safari scrolls the page to the caret. Reset that offset when the draft
    // returns to full height, without scrolling the message or the draft panel.
    this.editorSlot.addEventListener('focusout', event => {
      if (!this.writing || !keyboardShown() || !window.scrollY || !(event.target instanceof HTMLTextAreaElement)) return;
      if (event.relatedTarget instanceof HTMLElement && event.relatedTarget.matches('input, textarea, [contenteditable]')) return;
      queueMicrotask(() => {
        if (this.writing && keyboardShown() && document.activeElement !== event.target) window.scrollTo(0, 0);
      });
    });
    followField(this.panel, this.form);
    // The draft shows no notes about the model list. Settings shows them.
    this.models = new ModelPicker('launch', { server: () => this.host.server(), changed: () => this.changed() });
    // A profile applies its choices to the menus of the draft.
    this.profiles = new ProfileRow('launch', {
      apply: profile => {
        this.models.set(this.profileTool()?.type ?? '', profile.model, profile.effort, profile.permission);
        this.changed();
      },
      manage: tool => this.host.manage(tool.id),
    });
    this.toolCards = new ToolCards('launch', id => {
      if (this.tool.value === id) return;
      this.tool.value = id;
      this.tool.onchange?.(new Event('change'));
    });
    // The input event of the form saves an edit of an input field. A start waits for a
    // value in each field.
    this.inputs = new InputFields(element('launch-inputs', HTMLElement), 'launch', () => this.host.controls());
    this.name.oninput = () => this.changed();
    this.form.oninput = event => {
      if (event.target instanceof HTMLInputElement && event.target.type === 'text') this.changed();
    };
    // Enter in the name completes the edit. It does not start the session.
    this.name.onkeydown = event => { if (event.key === 'Enter' && !event.isComposing) this.name.blur(); };
    this.renderWorkspace();
    // The shortcut and the link above Start take the same path to the missing value.
    this.form.onsubmit = event => event.preventDefault();
    this.form.onkeydown = event => {
      if (event.defaultPrevented || this.writing || event.key !== 'Enter' || event.isComposing) return;
      if (!sendShortcut(event) && !(event.target instanceof HTMLInputElement && event.target.type === 'text')) return;
      event.preventDefault();
      if (event.repeat) return;
      if (!this.fix.hidden) this.fix.click();
      else this.host.start();
    };
    window.addEventListener('beforeunload', event => { if (this.unsaved) event.preventDefault(); });
    onPluginsChanged(() => {
      if (!this.panel.isConnected || !this.visible) return;
      // A reinstall of a missing plugin shows the saved values of the draft again.
      this.inputs.set(getPlugin(this.toolType())?.inputs, { ...this.savedValues(), ...this.inputs.values });
      this.preview();
      this.showProfiles();
      this.host.controls();
    });
  }

  // True when the server has not saved the latest edit.
  get unsaved(): boolean { return this.edits !== this.saved; }

  get visible(): boolean { return !this.panel.hidden; }

  // True when the choices of the form allow a start. An action of the view does not
  // count, because the start is such an action.
  private get startable(): boolean {
    return !this.inputs.invalid && !this.archived && !this.checking && !this.previewProblem && !!this.session && !this.inputs.missing &&
      !(this.chat && !this.tool.value) &&
      !(this.worktree && !this.available) &&
      !(!!this.session.parentId && !this.worktree && !this.parentReady);
  }

  // Readiness of the launch options is independent of the current draft step.
  get canStart(): boolean { return this.visible && this.startable; }

  // The text of that button. An archived draft cannot start.
  get startLabel(): string { return this.archived ? 'Restore before starting' : this.chat ? 'Start chat' : 'Start terminal'; }

  // What the start does with the message of the editor. Settings has this choice for
  // each plugin tool that supports firstMessage: pass it in the startup command, or keep
  // it in the editor. Shell and plugins without firstMessage stay manual.
  get delivery(): 'argument' | 'manual' {
    if (!this.tool.value) return 'manual';
    if (this.chatOn) return 'argument';
    const tool = this.settingsTools.find(tool => tool.id === this.tool.value);
    if (tool) return tool.firstMessage;
    return getPlugin(this.session?.preparation?.toolType ?? '')?.firstMessage ? 'argument' : 'manual';
  }

  // True when the draft starts a chat.
  get chatOn(): boolean { return this.chat; }

  get chatAvailable(): boolean { return this.chat || modeTools(this.tools, true).length > 0; }

  selectChat(): void { this.setMode(true); }

  // Chat is off while no tool with chat is on.
  private showChat(): void {
    const unavailable = !this.chatAvailable;
    render(<>
      <button id="launch-mode-terminal" type="button" class="mode-card" aria-pressed={!this.chat} onClick={() => this.setMode(false)}>
        <ModeIcon chat={false} />Terminal
      </button>
      <button id="launch-mode-chat" type="button" class="mode-card" aria-pressed={this.chat} onClick={() => this.setMode(true)}
        disabled={unavailable} title={unavailable ? 'Turn on a tool with a chat mode in Settings.' : ''}>
        <ModeIcon chat />Chat
      </button>
    </>, this.mode);
    render(<ModeIcon chat={this.chat} />, this.startIcon);
    render(<><ModeIcon chat={!this.chat} />{this.chat ? 'Start terminal' : 'Start chat'}</>, this.otherStart);
    this.models.chat = this.chat;
  }

  // Settings can change tool availability and profiles while a draft stays open.
  refreshTools(settings: Settings): void {
    this.setTools(settings, this.tool.value);
    this.showChat();
    this.preview();
    this.showProfiles();
  }

  private setTools(settings: Settings, chosen: string): void {
    this.tools = settings.tools.filter(tool => tool.enabled);
    this.settingsTools = settings.tools;
    this.shellOff = settings.shellOff;
    this.defaultTool = settings.defaultTool;
    this.fillTools(chosen);
  }

  // A draft keeps a tool that is off as a choice that cannot be selected again.
  private fillTools(chosen = this.tool.value): void {
    const p = this.session?.preparation;
    const tools = modeTools(this.tools, this.chat), shellOn = !this.shellOff && !this.chat;
    this.cardChoices = toolCardChoices(tools, shellOn);
    if (p?.toolId && p.toolId === chosen && !this.tools.some(tool => tool.id === p.toolId)) {
      this.cardChoices.push({ id: p.toolId, name: `${p.toolName} (saved command)`, type: p.toolType || p.toolId, disabled: true });
    } else if (p && !p.toolId && chosen === '' && this.shellOff) {
      this.cardChoices.push({ id: '', name: 'Shell (off)', type: '', disabled: true });
    }
    render(<>{this.cardChoices.map(card =>
      <option key={card.id} value={card.id} disabled={!!card.disabled}>{card.name}</option>
    )}</>, this.tool);
    this.tool.value = chosen;
  }

  // Change the mode. A tool that the mode does not offer gives way to the default tool,
  // or to the first tool of the menu.
  private setMode(chat: boolean): void {
    if (chat === this.chat) return;
    const chosen = this.tool.value;
    this.chat = chat;
    this.fillTools();
    const option = this.tool.selectedOptions[0];
    if (!option || option.disabled || option.value !== chosen) {
      const choices = [...this.tool.options].filter(item => !item.disabled);
      const fallback = choices.find(item => item.value === this.defaultTool) ?? choices[0];
      if (fallback) {
        this.tool.value = fallback.value;
        this.tool.onchange?.(new Event('change'));
        return;
      }
    }
    this.changed();
  }

  // Save the form and return its draft for a start.
  async starting(): Promise<PreparedSession> {
    await this.flush();
    if (!this.session || this.writing || !this.canStart) throw new Error('This draft cannot start now.');
    return this.session;
  }

  // Stop an open that still waits. The form stays as it is. The view calls it when it
  // leaves, because an open of another view can replace the open of a draft.
  stopOpen(): void { this.turns++; }

  // Hide the form unless it shows the draft of this session. The view calls it when it
  // selects a session. The form and its Start buttons thus never show for
  // another session than the selected one, also when the open of that session fails.
  // The form keeps its draft, so that a save that still waits completes.
  showOnly(session: string): void {
    if (this.session?.id === session) return;
    this.show(false);
    this.inspecting++;
  }

  get writing(): boolean { return this.visible && !!this.settings.hidden; }

  showSummary(text: string, files: number, needsTask = false): void {
    if (!this.visible || this.writing) return;
    const preview = text.trim().slice(0, 256).replace(/\s+/g, ' ');
    const filled = !needsTask && (!!preview || files > 0);
    const hint = this.chat ? '' : terminalNote(this.toolType(), this.delivery, filled, this.worktree || this.managed);
    this.note.hidden = !hint;
    this.note.textContent = hint;
    const needsMessage = needsTask || (this.chat && !filled);
    const missing = this.inputs.firstMissing;
    this.fix.hidden = !needsMessage && !missing;
    this.fix.disabled = this.blocked;
    this.fix.textContent = needsMessage ? 'Add a message' : missing ? `Enter ${missing.label}` : '';
    this.fix.onclick = () => needsMessage ? this.setStep(false) : missing?.field.focus();
    render(<button type="button" class="text-button" onClick={() => this.setStep(false)}>
      <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M10 3 5 8l5 5"/></svg>Message
      <span dir="auto">{preview || (!files && (this.chat ? 'Add a message to start chat' : 'Add a message…'))}</span>
      {files > 0 && <small>{files} {files === 1 ? 'file' : 'files'}</small>}
    </button>, this.back);
  }

  next(): void {
    if (this.writing) this.setStep(true);
  }

  private showEditor(): void {
    this.heading.hidden = this.editorSlot.hidden = !this.writing;
    render(this.writing ? <DraftHeading /> : null, this.heading);
  }

  private setStep(settings: boolean): void {
    if (!this.session) return;
    this.configuring = settings ? this.session.id : '';
    this.settings.hidden = !settings;
    this.showEditor();
    this.placeSubmit();
    this.panel.scrollTop = 0;
    this.host.controls();
    if (settings) {
      this.settings.focus({ preventScroll: true });
      // Clear Safari's caret offset before the first full-height frame.
      if (keyboardShown() && window.scrollY) window.scrollTo(0, 0);
    } else this.message.focus({ preventScroll: true });
  }

  private show(visible: boolean): void {
    this.panel.hidden = this.name.hidden = !visible;
    const target = visible ? this.editorSlot : element('session-view', HTMLElement);
    if (this.editor.parentElement !== target) target.append(this.editor);
    if (visible) {
      this.settings.hidden = this.configuring !== this.session?.id;
      this.panel.scrollTop = 0;
    } else this.placeSubmit();
    this.showEditor();
  }

  // The open reads all of its data before it changes the form. A stopped or failed open
  // thus leaves the form of an earlier draft complete. The open ends when the form
  // shows. The check of the workspace continues, and both Start buttons stay off until it ends.
  async open(session: PreparedSession, composer?: Pick<Composer, 'holds' | 'select'>): Promise<void> {
    const turn = ++this.turns;
    await this.flush();
    const server = this.host.server(); if (turn !== this.turns || !server || !session.preparation) return;
    // The session whose workspace the draft can use: the parent of a sub-session, or the
    // source of a fork.
    const origin = session.parentId || session.forkSource;
    const [settings, parent, , message] = await Promise.all([
      call(server, { operation: 'settings-get' }),
      origin ? call(server, { operation: 'session-config', session: origin }) : undefined,
      loadPlugins(server),
      composer && !composer.holds(session.id) ? call(server, { operation: 'composer-draft', session: session.id }) : undefined,
    ]);
    if (turn !== this.turns) return;
    if (message && composer) {
      await composer.select(session.id, message, () => turn === this.turns, session.projectId);
      if (turn !== this.turns) return;
    }
    if (session.id !== this.configuring) this.configuring = '';
    this.session = session; this.edits = this.saved = 0;
    this.previewProblem = '';
    this.error.hidden = true;
    const p = session.preparation;
    this.name.value = session.title;
    // A tool that is off is not a choice. A draft that chose it before keeps its copy.
    this.chat = !!p.chat;
    this.setTools(settings, p.toolId);
    this.models.set(p.toolType, p.model, p.effort, p.permission);
    this.inputs.set(getPlugin(p.toolType)?.inputs, p.inputs);
    // A newly selected tool brings the choices of its default profile, and empty input
    // fields.
    this.tool.onchange = () => {
      const tool = this.selectedTool();
      const choices = defaultProfileChoices(tool);
      this.models.set(tool?.type ?? '', choices.model, choices.effort, choices.permission);
      this.inputs.set(getPlugin(tool?.type ?? '')?.inputs);
      this.changed();
    };
    this.showChat();
    this.worktree = p.worktree;
    this.base = p.base;
    this.branch = p.branch;
    this.managed = !!parent?.worktree || managedFolder(server.dataDir, parent?.workspace ?? session.workspace);
    this.parentReady = !parent || !!parent.run;
    this.parentPath = !parent ? '' : !this.parentReady ? 'Start the parent session first. Its workspace is not set yet.'
      : parent.worktree ? `⑂ ${parent.worktree.branch} · ${parent.workspace}` : parent.workspace;
    this.show(true);
    this.preview();
    this.showProfiles();
    this.inspection = this.inspectWorkspace();
  }

  async close(): Promise<void> {
    this.turns++;
    this.previewReq.cancel();
    await this.flush(); this.show(false); this.session = null; this.inspecting++;
  }

  controls(blocked = this.blocked, archived = this.archived): void {
    this.blocked = blocked;
    this.archived = archived;
    this.tool.disabled = blocked;
    this.mode.inert = blocked;
    this.back.inert = blocked;
    this.models.disabled = this.name.disabled = this.inputs.disabled = blocked;
    this.showProfiles();
    this.renderWorkspace();
    this.host.controls();
  }

  private renderWorkspace(): void {
    const shared = !!(this.session?.parentId || this.session?.forkSource);
    const sub = !!this.session?.parentId;
    const disabled = this.blocked || !this.available;
    const choose = (worktree: boolean) => {
      this.worktree = worktree;
      this.renderWorkspace();
      this.changed();
    };
    render(<>
      <label id="launch-worktree-option" class="checkbox" hidden={shared}>
        <input id="launch-worktree" type="checkbox" checked={this.worktree} disabled={this.blocked || (!this.available && !this.worktree)}
          onChange={event => choose(event.currentTarget.checked)} />Use worktree
      </label>
      <span id="launch-place-title" class="launch-box-title" hidden={!shared}>Workspace</span>
      <div id="launch-place" class="place-group" role="radiogroup" aria-labelledby="launch-place-title" hidden={!shared}>
        <label class="place">
          <input id="launch-place-parent" type="radio" name="launch-place" checked={!this.worktree}
            disabled={this.blocked || !this.parentReady} onChange={() => choose(false)} />
          <span class="place-text">
            <strong id="launch-place-parent-label">{sub ? 'Parent workspace' : 'Source workspace'}</strong>
            <small id="launch-place-help">Both sessions change the same files.</small>
            <small id="launch-parent-path">{this.parentPath}</small>
          </span>
        </label>
        <label class="place">
          <input id="launch-place-worktree" type="radio" name="launch-place" checked={this.worktree}
            disabled={disabled} onChange={() => choose(true)} />
          <span class="place-text">
            <strong>New worktree</strong>
            <small>Only committed files go into the new worktree.</small>
          </span>
        </label>
      </div>
      <div id="worktree-options" class="worktree-fields" hidden={!this.worktree}>
        <label>from<input id="launch-base" placeholder="HEAD" maxLength={250} disabled={this.blocked}
          value={this.base} onInput={event => { this.base = event.currentTarget.value; }} /></label>
        <label>branch<input id="launch-branch" placeholder="automatic" maxLength={250} disabled={this.blocked}
          value={this.branch} onInput={event => { this.branch = event.currentTarget.value; }} /></label>
      </div>
      <p id="launch-repository" class="form-help">
        {this.repository}{!shared && this.available && this.worktree && '. A worktree gets only committed files.'}
      </p>
    </>, this.workspace);
  }

  private async inspectWorkspace(): Promise<void> {
    const token = ++this.inspecting, server = this.host.server();
    if (!server) return;
    this.checking = true; this.available = false; this.repository = 'Checking workspace…'; this.controls();
    try {
      const info = await call(server, { operation: 'workspace-inspect', workspace: this.session?.workspace ?? '' });
      if (token !== this.inspecting) return;
      this.available = info.available;
      this.repository = info.available ?
        `${info.branch || 'Detached HEAD'} · ${info.head.slice(0, 8)}` : info.reason;
    } catch (error) { if (token === this.inspecting) this.repository = errorMessage(error); }
    if (token === this.inspecting) {
      this.checking = false;
      this.controls();
    }
  }

  // The tool of the tool menu. A removed tool has only the snapshot of the draft.
  private selectedTool(): Tool | undefined {
    return this.tools.find(tool => tool.id === this.tool.value);
  }

  // The input values that a save sends. With the plugin of the tool, a save sends only the
  // values of its fields. It thus drops the value of an input that an update removed.
  // While the plugin is missing or has no sessions, the form has no fields, and a save
  // sends the saved values of the draft again, so that the server keeps the draft.
  private savedInputs(): InputValues {
    return getPlugin(this.toolType())?.hasSession ? this.inputs.values : this.savedValues();
  }

  // The input values that the server saved for the draft, while the menu shows the tool of
  // the draft. They belong to no other tool.
  private savedValues(): InputValues {
    const p = this.session?.preparation;
    return p && this.tool.value === p.toolId ? { ...(p.inputs ?? {}) } : {};
  }

  // The type of the tool of the menu. The tool of the draft can be a removed tool, which
  // has only the snapshot of the draft.
  private toolType(): string {
    const p = this.session?.preparation;
    if (p && this.tool.value === p.toolId) return p.toolType;
    return this.selectedTool()?.type ?? '';
  }

  // preview asks the server's tool-preview RPC for the exact command that the launch
  // submits, and blocks Start when the draft's plugin is missing or changed option args.
  private preview(): void {
    const p = this.session?.preparation;
    if (!p) return;
    let type = p.toolType;
    let base = p.command;
    if (this.tool.value !== p.toolId) {
      const tool = this.selectedTool();
      type = tool?.type ?? '';
      base = tool?.command ?? '';
    }
    if (!type) {
      this.previewReq.cancel();
      showCommand(this.command, base);
      this.setPreviewProblem('');
      return;
    }
    const plugin = getPlugin(type);
    if (!plugin?.hasSession) {
      this.previewReq.cancel();
      showCommand(this.command, base, '(plugin unavailable)');
      this.setPreviewProblem(plugin
        ? `${plugin.name} does not support interactive sessions. Choose another tool before starting.`
        : `Plugin "${type}" is not installed. Choose another tool before starting.`);
      return;
    }
    showCommand(this.command, base);
    this.previewReq.request(
      this.host.server(),
      { toolType: type, base, ...(this.chat ? { chat: true } : {}), ...this.models.options, inputs: this.inputs.values },
      reply => {
        if (!this.session?.preparation) return;
        if (reply.command) showCommand(this.command, reply.command);
        this.setPreviewProblem(reply.error ?? '');
      },
    );
  }

  private setPreviewProblem(problem: string): void {
    const next = previewDialogError({ text: this.error.textContent ?? '', hidden: this.error.hidden === true }, this.previewProblem, problem);
    this.error.textContent = next.text;
    this.error.hidden = next.hidden;
    this.previewProblem = problem;
    this.host.controls();
  }

  // The tool of the Profile row. A tool that is off is not a new choice, but a draft that
  // selected it keeps its profiles.
  private profileTool(): Tool | undefined {
    return this.settingsTools.find(tool => tool.id === this.tool.value);
  }

  // showProfiles shows the tool cards and the Profile row of the selected tool with the
  // choices of the menus.
  private showProfiles(): void {
    this.toolCards.show(this.cardChoices, this.tool.value, this.models.options, this.blocked);
    this.profiles.show(this.profileTool(), this.models.options, this.blocked);
    if (!this.visible || !this.session) return;
    this.placeSubmit();
  }

  // Keep a single submit action for mouse, keyboard and touch in every session.
  private placeSubmit(): void {
    if (!this.visible || this.writing) {
      this.startIcon.remove();
      if (this.submit.parentElement === this.startButtons) {
        // Restore the original tab order and keep Unqueue next to Send now.
        this.working.before(this.status, this.review);
        this.working.after(this.submit);
      }
      return;
    }
    if (this.status.parentElement !== this.startInfo) this.startInfo.append(this.status, this.review);
    if (this.startIcon.parentElement !== this.submit) this.submit.prepend(this.startIcon);
    // The composer owns the selected action. Keep the disabled button on the other side.
    if (this.startButtons.children[this.chat ? 1 : 0] !== this.submit) {
      if (this.chat) this.startButtons.append(this.submit);
      else this.startButtons.prepend(this.submit);
    }
  }

  private changed(): void {
    this.showChat();
    this.preview();
    this.showProfiles();
    // A new tool can require input before its command preview comes back.
    this.host.controls();
    this.edits++;
    clearTimeout(this.timer);
    this.timer = setTimeout(() => { void this.flush().catch(() => {}); }, 400);
  }

  // Show why the draft cannot save or start. The app also uses it after a start fails.
  showError(error: unknown, lead = ''): void { this.error.textContent = lead + errorMessage(error); this.error.hidden = false; }

  // A save waits for the check of the workspace. A draft without an edit has nothing to
  // save, so the view can leave it during the check.
  async flush(): Promise<void> {
    clearTimeout(this.timer);
    if (this.saving) { await this.saving; return this.flush(); }
    if (this.edits === this.saved) return;
    const inspection = this.inspection;
    await inspection;
    // A new check or another save can start during the wait.
    if (inspection !== this.inspection || this.saving) return this.flush();
    const session = this.session, server = this.host.server();
    if (!session?.preparation || !server) throw new Error('Cannot save launch settings while disconnected.');
    this.saving = (async () => {
      while (this.edits !== this.saved) {
        const version = this.edits;
        // The save sends the choices of the preview.
        const preparation = { revision: session.preparation!.revision, toolId: this.tool.value,
          ...this.models.options, inputs: this.savedInputs(), chat: this.chatOn, worktree: this.worktree, base: this.base, branch: this.branch };
        const updated = await call(server, { operation: 'session-config', session: session.id,
          preparation, name: this.name.value });
        if (!updated.preparation) throw new Error("Session preparation is missing.");
        session.preparation = updated.preparation;
        session.title = updated.title;
        this.saved = version; this.host.changed(updated);
      }
      if (!this.previewProblem) this.error.hidden = true;
    })();
    try { await this.saving; }
    catch (error) { this.showError(error, 'Launch settings not saved. '); throw error; }
    finally { this.saving = undefined; }
  }
}
