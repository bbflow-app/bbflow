import { element } from './dom.js';
import { followField } from './keyboard.js';
import { permissionLabel, profileSummary } from './model-choice.js';
import { getPlugin, hasModels, hasPermissions } from './plugins.js';
import type { ChatTurn, InputValues, PluginDescriptor, Tool } from './protocol.js';
import { showToolBadge } from './tool-cards.js';
import { matchingProfile, noChoices } from './settings-model.js';
import type { ProfileChoices } from './settings-model.js';

// Tool choices take effect in this view as the user makes them. Only the
// final tool can change the shared message when the user closes the dialog.
export class ToolOptions {
  private readonly dialog = element('chat-options', HTMLDialogElement);
  private readonly bar = element('continue-bar', HTMLElement);
  private readonly menu = element('continue-tool', HTMLSelectElement);
  private original: string | undefined;

  constructor(closed: (toolChanged: boolean) => void) {
    followField(this.bar, element('continue-command', HTMLElement));
    element('continue-close', HTMLButtonElement).onclick = () => this.dialog.close();
    this.dialog.onclose = () => {
      if (this.dialog.open) return;
      const before = this.original;
      this.original = undefined;
      closed(before !== undefined && this.menu.value !== before);
    };
  }

  // Keep the start blocked until the close event handles the handoff.
  get active(): boolean { return this.original !== undefined; }

  show(): void {
    if (this.active) return;
    this.original = this.menu.value;
    this.dialog.append(this.bar);
    this.dialog.showModal();
    this.bar.scrollTop = 0;
  }

  // A session change or an unavailable tool must not trigger a handoff.
  reset(): void {
    this.original = undefined;
    this.dialog.close();
  }
}

export interface ContinueTarget { status: string; archived?: boolean; run?: { id: string }; worktree?: { state: string } }
interface ContinueAction { visible: boolean; problem: string }

// An empty run selects the latest terminal.
export function continueAction(session: ContinueTarget | null, live: boolean, shownRun = ''): ContinueAction {
  if (shownRun || !session?.run || session.archived || live || session.status !== 'ended') return { visible: false, problem: '' };
  if (session.worktree?.state === 'removed') return { visible: true, problem: 'Worktree removed. A new terminal cannot start here.' };
  if (session.worktree && session.worktree.state !== 'ready') return { visible: true, problem: 'Worktree unavailable. A new terminal cannot start here.' };
  return { visible: true, problem: '' };
}

// A shared workspace can be a subfolder of another session's managed worktree.
export function managedFolder(dataDir: string, workspace: string): boolean {
  const root = dataDir.replace(/\/$/, '') + '/worktrees/';
  return !!dataDir && workspace.startsWith(root) && workspace.length > root.length;
}

// A normal startup argument needs no extra instruction.
export function terminalNote(type: string, delivery: Tool['firstMessage'], filled: boolean, managed: boolean, needsTask = false): string {
  const plugin = getPlugin(type);
  const notes = [];
  if (needsTask) notes.push('Write a message or attach a file to start a new terminal.');
  else if (filled && delivery === 'manual') notes.push('Message stays in the editor.');
  else if (filled && plugin?.messageStep) notes.push('bbflow waits for the CLI prompt before sending the message.');
  if (managed && plugin?.origin === 'builtin' && plugin.id === 'agy') {
    notes.push(`${plugin.name} will trust this folder for this session.`);
  }
  return notes.join(' ');
}

// continueSummary tells the choices of a new terminal on one line: the matching
// profile, the model, the effort, the permission mode, and the values of the launch
// inputs. Shell and a tool without these options give no choices.
export function continueSummary(tool: Tool | undefined, plugin: PluginDescriptor | undefined, choices: ProfileChoices, inputs: InputValues, chat = false): string {
  const parts: string[] = [];
  if (hasModels(plugin) || hasPermissions(plugin) || choices.model || choices.effort || choices.permission) {
    const profile = tool && matchingProfile(tool.profiles, choices);
    if (profile) parts.push(profile.name);
    parts.push(profileSummary(plugin, choices, chat));
  }
  for (const input of plugin?.inputs ?? []) {
    const value = Object.hasOwn(inputs, input.id) ? inputs[input.id] : '';
    if (value) parts.push(`${input.label} ${value}`);
  }
  return parts.join(' · ');
}

type RecordedTool = Pick<ChatTurn, 'run' | 'tool' | 'toolType' | 'choices'>;

// A running terminal or turn keeps its recorded name and choices. Only the
// next launch can change tools.
export function showToolChoices(button: HTMLButtonElement, tool: Tool | undefined, inputs: InputValues, source: RecordedTool | ProfileChoices, chat: boolean): void {
  const run = 'run' in source ? source : undefined;
  const choices = 'run' in source ? source.choices ?? noChoices : source;
  const name = run?.tool ?? tool?.name ?? (chat ? 'No tool' : 'Shell');
  const type = run?.toolType || tool?.type || (run && name !== 'Shell' ? name : '');
  const plugin = getPlugin(type);
  button.hidden = false;
  button.disabled = !!run;
  showToolBadge(element('chat-badge', HTMLElement), name, type);
  element('chat-tool', HTMLElement).textContent = name;
  element('chat-profile', HTMLElement).textContent = continueSummary(tool, plugin, choices, inputs, chat);
  element('chat-permission', HTMLElement).textContent = choices.permission
    ? permissionLabel(plugin, choices.permission, chat)
    : plugin?.permissions?.length ? 'CLI default' : '';
}

export interface DialogError { text: string; hidden: boolean }

// previewDialogError returns the error of a dialog after the reply of a command preview.
// problem is the error of the reply, or empty. shown is the error of the earlier reply.
// A passed preview hides only that error, so another error, such as the reason of a
// failed start, stays.
export function previewDialogError(error: DialogError, shown: string, problem: string): DialogError {
  if (problem) return { text: problem, hidden: false };
  if (shown && !error.hidden && error.text === shown) return { text: error.text, hidden: true };
  return error;
}

// Return the first preferred tool that is still a choice. The view prefers the tool of
// the latest terminal, then the tool that the session started with, then the default
// tool. An undefined ID is unknown. tools are the tools that are on, in the order of the
// menu. shell tells that Shell, the empty ID, is on. Without a choice, the first tool is
// the answer.
export function defaultContinueTool(tools: readonly { id: string }[], preferred: readonly (string | undefined)[], shell = true): string {
  const choice = (id: string | undefined) => id !== undefined && (id === '' ? shell : tools.some(tool => tool.id === id));
  const found = preferred.find(choice);
  if (found !== undefined) return found;
  return shell ? '' : tools[0]?.id ?? '';
}
