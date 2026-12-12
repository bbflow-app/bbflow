import { render } from 'preact';
import { previewDialogError } from './continue.js';
import { element, showCommand } from './dom.js';
import { InputFields } from './launch-inputs.js';
import { ModelPicker } from './model-choice.js';
import { getPlugin, loadPlugins, onPluginsChanged, PreviewRequester } from './plugins.js';
import { ProfileRow } from './profile-row.js';
import { call, errorMessage } from './protocol.js';
import { defaultProfileChoices } from './settings-model.js';
import { ToolCards } from './tool-cards.js';
import type { ToolCardChoice } from './tool-cards.js';
import { modeTools, toolChoices } from './tool-menu.js';
import type { InputValues, PreparedSession, ServerInfo, Tool } from './protocol.js';

export class PreparationEditor {
  private readonly panel = element('preparation', HTMLElement);
  private readonly form = element('launch-form', HTMLFormElement);
  // The name is a field in the toolbar, in the place of the session title.
  private readonly name = element('launch-name', HTMLInputElement);
  private readonly tool = element('launch-tool', HTMLSelectElement);
  private readonly workspace = element('launch-workspace', HTMLElement);
  private worktree = false;
  private base = '';
  private branch = '';
  private parentPath = '';
  private repository = '';
  private readonly error = element('launch-error', HTMLElement);
  private readonly command = element('launch-command', HTMLElement);
  // The mode of the session. A chat runs the CLI once for each message, and only a
  // plugin with chat offers it. A terminal session offers each tool.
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
    this.toolCards = new ToolCards(element('launch-tool-cards', HTMLElement), id => {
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
    // Enter in a text field of the form starts the session. The form has no button of
    // its own, because the button of the message editor starts the session.
    this.form.onsubmit = event => event.preventDefault();
    this.form.onkeydown = event => {
      if (event.key !== 'Enter' || event.isComposing || !(event.target instanceof HTMLInputElement) || event.target.type !== 'text') return;
      event.preventDefault();
      this.host.start();
    };
    window.addEventListener('beforeunload', event => { if (this.unsaved) event.preventDefault(); });
    onPluginsChanged(() => {
      if (!this.visible) return;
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
    return !this.archived && !this.checking && !this.previewProblem && !!this.session && !this.inputs.missing &&
      !(this.chat && !this.tool.value) &&
      !(this.worktree && !this.available) &&
      !(!!this.session.parentId && !this.worktree && !this.parentReady);
  }

  // True when the draft can start now. The button of the message editor starts it.
  get canStart(): boolean { return this.visible && this.startable; }

  // The text of that button. An archived draft cannot start.
  get startLabel(): string { return this.archived ? 'Restore before starting' : this.chat ? 'Start chat' : 'Start session'; }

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

  // Chat is off while no tool with chat is on.
  private showChat(): void {
    const unavailable = !this.chat && !modeTools(this.tools, true).length;
    render(<>
      <button id="launch-mode-terminal" type="button" class="mode-card" aria-pressed={!this.chat} onClick={() => this.setMode(false)}>
        <svg viewBox="0 0 16 16" aria-hidden="true"><rect x="1.5" y="2.5" width="13" height="11" rx="2"/><path d="M4.5 6l2 2-2 2M8 10.5h3.5"/></svg>Terminal
      </button>
      <button id="launch-mode-chat" type="button" class="mode-card" aria-pressed={this.chat} onClick={() => this.setMode(true)}
        disabled={unavailable} title={unavailable ? 'Turn on a tool with a chat mode in Settings.' : ''}>
        <svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2.5 3.5h11a1 1 0 011 1v6a1 1 0 01-1 1H7l-3 2.5v-2.5H2.5a1 1 0 01-1-1v-6a1 1 0 011-1z"/></svg>Chat
      </button>
    </>, this.mode);
    this.models.chat = this.chat;
  }

  // Show the tools of the mode in the menu. A draft keeps a tool that is off as a choice
  // that cannot be selected again.
  private fillTools(chosen = this.tool.value): void {
    const p = this.session?.preparation;
    const tools = modeTools(this.tools, this.chat), shellOn = !this.shellOff && !this.chat;
    this.cardChoices = toolChoices(tools, shellOn).map(choice => {
      const tool = this.tools.find(item => item.id === choice.id);
      return { ...choice, type: tool?.type ?? '', tool };
    });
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
    if (!this.session || !this.canStart) throw new Error('This draft cannot start now.');
    return this.session;
  }

  // Stop an open that still waits. The form stays as it is. The view calls it when it
  // leaves, because an open of another view can replace the open of a draft.
  stopOpen(): void { this.turns++; }

  // Hide the form unless it shows the draft of this session. The view calls it when it
  // selects a session. The form and its Start session button thus never show for
  // another session than the selected one, also when the open of that session fails.
  // The form keeps its draft, so that a save that still waits completes.
  showOnly(session: string): void {
    if (this.session?.id === session) return;
    this.show(false);
    this.inspecting++;
  }

  // The form and the name field show together.
  private show(visible: boolean): void {
    this.panel.hidden = this.name.hidden = !visible;
  }

  // The open reads all of its data before it changes the form. A stopped or failed open
  // thus leaves the form of an earlier draft complete. The open ends when the form
  // shows. The check of the workspace continues, and Start session is off until it ends.
  async open(session: PreparedSession): Promise<void> {
    const turn = ++this.turns;
    await this.flush();
    const server = this.host.server(); if (turn !== this.turns || !server || !session.preparation) return;
    // The session whose workspace the draft can use: the parent of a sub-session, or the
    // source of a fork.
    const origin = session.parentId || session.forkSource;
    const [settings, parent] = await Promise.all([
      call(server, { operation: 'settings-get' }),
      origin ? call(server, { operation: 'session-config', session: origin }) : undefined,
      loadPlugins(server),
    ]);
    if (turn !== this.turns) return;
    this.session = session; this.edits = this.saved = 0;
    this.previewProblem = '';
    this.error.hidden = true;
    const p = session.preparation;
    this.name.value = session.title;
    // A tool that is off is not a choice. A draft that chose it before keeps its copy.
    this.tools = settings.tools.filter(tool => tool.enabled);
    this.settingsTools = settings.tools;
    this.shellOff = settings.shellOff;
    this.defaultTool = settings.defaultTool;
    this.chat = !!p.chat;
    this.fillTools(p.toolId);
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
    this.parentReady = !parent || !!parent.run;
    this.parentPath = !parent ? '' : !this.parentReady ? 'Start the parent session first. Its workspace is not set yet.'
      : parent.worktree ? `⑂ ${parent.worktree.branch} · ${parent.workspace}` : parent.workspace;
    this.show(true);
    this.preview();
    this.showProfiles();
    void this.inspect();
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
        <input id="launch-worktree" type="checkbox" checked={this.worktree} disabled={disabled}
          onChange={event => choose(event.currentTarget.checked)} />Use worktree
      </label>
      <span id="launch-place-title" class="launch-box-title" hidden={!shared}>Workspace</span>
      <div id="launch-place" class="place-group" role="radiogroup" aria-labelledby="launch-place-title" hidden={!shared}>
        <label class="place">
          <input id="launch-place-parent" type="radio" name="launch-place" checked={!this.worktree}
            disabled={this.blocked || !this.parentReady} onChange={() => choose(false)} />
          <span class="place-text">
            <strong id="launch-place-parent-label">{sub ? 'Parent workspace' : 'Source workspace'}</strong>
            <small id="launch-parent-path">{this.parentPath}</small>
          </span>
        </label>
        <label class="place">
          <input id="launch-place-worktree" type="radio" name="launch-place" checked={this.worktree}
            disabled={disabled} onChange={() => choose(true)} />
          <span class="place-text"><strong>New worktree</strong></span>
        </label>
        <p id="launch-place-help" class="form-help place-help">In the {sub ? 'parent' : 'source'} workspace, both sessions change the same files.</p>
      </div>
      <div id="worktree-options" class="worktree-fields" hidden={!this.worktree}>
        <label>from<input id="launch-base" placeholder="HEAD" maxLength={250} disabled={this.blocked}
          value={this.base} onInput={event => { this.base = event.currentTarget.value; }} /></label>
        <label>branch<input id="launch-branch" placeholder="automatic" maxLength={250} disabled={this.blocked}
          value={this.branch} onInput={event => { this.branch = event.currentTarget.value; }} /></label>
      </div>
      <p id="launch-repository" class="form-help">{this.repository}</p>
    </>, this.workspace);
  }

  private inspect(): Promise<void> {
    return this.inspection = this.inspectWorkspace();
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
        `${info.branch || 'Detached HEAD'} · ${info.head.slice(0, 8)}. A worktree gets only committed files.` : info.reason;
    } catch (error) { if (token === this.inspecting) this.repository = errorMessage(error); }
    if (token === this.inspecting) { this.checking = false; this.controls(); }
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
  }

  private changed(): void {
    this.showChat();
    this.preview();
    this.showProfiles();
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
        session.title = updated.title; session.workspace = updated.workspace; session.projectId = updated.projectId;
        this.saved = version; this.host.changed(updated);
      }
      if (!this.previewProblem) this.error.hidden = true;
    })();
    try { await this.saving; }
    catch (error) { this.showError(error, 'Launch settings not saved. '); throw error; }
    finally { this.saving = undefined; }
  }
}
