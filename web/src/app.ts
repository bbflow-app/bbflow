import { getServerInfo, call, errorMessage, sessionTitle, VERSION } from './protocol.js';
import type { ChatTurns, Handoff, HistoryHit, InputValues, PreparedSession, Project, StartedChat, Preparation, Run, Settings, TerminalInfo, Tool, Worktree, ServerInfo, SessionInfo, Size, StreamRequest } from './protocol.js';
import { ChatView, queueRun, workingTime } from './chat.js';
import { ComposerMenu } from './composer-menu.js';
import { HistorySearch } from './history-search.js';
import type { SearchPage } from './history-search.js';
import { DiffPane } from './diff-pane.js';
import { SideTerminal } from './side-terminal.js';
import { WorkspacePane } from './workspace-pane.js';
import { ToolCards, mountToolPanels, toolCardChoices } from './tool-cards.js';
import { fillToolMenu, modeTools, toolChoices } from './tool-menu.js';
import { UsageDialog, usageTools } from './usage.js';
import { ToolOptions, continueAction, defaultContinueTool, managedFolder, showToolChoices, terminalNote } from './continue.js';
import { activityHint, endReasonText, exitReason, forkShows, hasTerminal, listStatus, live, sessionStarting, statusText, stopAsks, stopMembers, stopText, terminalsChanged, workspacePathShows } from './session-status.js';
import { inputVisible } from './notifications.js';
import type { EndReason } from './session-status.js';
import { Watch } from './watch.js';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import './style.css';
import './tool-panel.css';
import './draft.css';
import './chat.css';
import './settings.css';
import { darkScheme, element, onBackdropClick, showCommand } from './dom.js';
import { Composer } from './composer.js';
import { ActionMenu } from './action-menu.js';
import { RowMenus } from './row-menu.js';
import { SessionList } from './session-list.js';
import { followKeyboard, hideKeyboard, keyboardShown } from './keyboard.js';
import { followCursor, showCursor, showRow, wheelScroll } from './terminal-clip.js';
import { fitEndedRows } from './ended-fit.js';
import { touchScroll } from './terminal-touch.js';
import { hiddenSize, smallestSize, terminalSize } from './terminal-size.js';
import { fitSize } from './terminal-fit.js';
import { exactWidths } from './terminal-width.js';
import { onTerminalInput } from './terminal-input.js';
import { KeyBar } from './key-bar.js';
import { Sidebar, nearestRow } from './sidebar.js';
import { FileListWidth } from './file-list-width.js';
import { familyGroup, mergeSessions, pinLimit, pinnedGroup, sessionWindow } from './projects.js';
import { HomeView, serverReads } from './home.js';
import { SessionConnection } from './session-connection.js';
import { PreparationEditor } from './preparation.js';
import { ModelPicker, permissionLabel } from './model-choice.js';
import { InputFields } from './launch-inputs.js';
import { applyPluginsRevision, getPlugin, loadPlugins, PreviewRequester } from './plugins.js';
import { ProfileRow } from './profile-row.js';
import { SettingsView } from './settings.js';
import { defaultProfileChoices, NewestSettings } from './settings-model.js';
import type { ProfileChoices } from './settings-model.js';
import { UpdatePanel } from './update.js';
import { ErrorToasts } from './toasts.js';
import { pageBar } from './page-bar.js';
import { TerminalPicker, earlierHint } from './terminal-picker.js';
import { MessageNav } from './message-nav.js';
import { MessageJump } from './message-jump.js';
import { RowJump } from './row-jump.js';
import { stepShortcut } from './message-marks.js';
import { SentHistory } from './sent-history.js';
import { homePath, parseRoute, replacePath, sessionURL, settingsPath } from './route.js';
import { SessionDialogs } from './session-dialogs.js';
import { lastReload, onServerReplaced, recordReload, reloadPlan, restartedMessage } from './restart.js';

mountToolPanels();

// Safari supports requestClose but ignores closedby. Keep the cancel event
// so a pending stop can prevent dismissal.
if (!('closedBy' in HTMLDialogElement.prototype) && 'requestClose' in HTMLDialogElement.prototype) {
  const dialogs = document.querySelectorAll<HTMLDialogElement>('dialog[closedby="any"]');
  onBackdropClick(dialogs, dialog => dialog.requestClose());
}

const elements = {
  'home-link': element('home-link', HTMLAnchorElement),
  'sessions-open': element('sessions-open', HTMLButtonElement),
  'archives-open': element('archives-open', HTMLButtonElement),
  'archived-heading': element('archived-heading', HTMLElement),
  'archive-session': element('archive-session', HTMLButtonElement),
  'pin-session': element('pin-session', HTMLButtonElement),
  'settings-open': element('settings-open', HTMLButtonElement),
  'usage-open': element('usage-open', HTMLButtonElement),
  'settings-close': element('settings-close', HTMLButtonElement),
  'remove-worktree': element('remove-worktree', HTMLButtonElement),
  'terminal-pane': element('terminal-pane', HTMLElement),
  'draft-entry': element('draft-entry', HTMLTextAreaElement),
  'reorder-dialog': element('reorder-dialog', HTMLDialogElement),
  'project-dialog': element('project-dialog', HTMLDialogElement),
  'remove-project-dialog': element('remove-project-dialog', HTMLDialogElement),
  'row-menu-status': element('row-menu-status', HTMLElement),
  'rename-session': element('rename-session', HTMLButtonElement),
  'new-sub-session': element('new-sub-session', HTMLButtonElement),
  'fork-session': element('fork-session', HTMLButtonElement),
  'archive-dialog': element('archive-dialog', HTMLDialogElement),
  'stop-dialog': element('stop-dialog', HTMLDialogElement),
  'copy-session-id': element('copy-session-id', HTMLButtonElement),
  'copy-workspace-path': element('copy-workspace-path', HTMLButtonElement),
  'rename-dialog': element('rename-dialog', HTMLDialogElement),
  'page-bar': element('page-bar', HTMLElement),
  'page-bar-text': element('page-bar-text', HTMLElement),
  'page-bar-reload': element('page-bar-reload', HTMLButtonElement),
  'list-problem': element('list-problem', HTMLElement),
  'stop-session': element('stop-session', HTMLButtonElement),
  'fit-terminal': element('fit-terminal', HTMLButtonElement),
  'reconnect': element('reconnect', HTMLButtonElement),
  'chat-options': element('chat-options', HTMLDialogElement),
  'chat-choices': element('chat-choices', HTMLButtonElement),
  'continue-bar': element('continue-bar', HTMLElement),
  'continue-heading': element('continue-heading', HTMLElement),
  'continue-tool': element('continue-tool', HTMLSelectElement),
  'continue-inputs': element('continue-inputs', HTMLElement),
  'continue-command': element('continue-command', HTMLElement),
  'continue-warning': element('continue-warning', HTMLElement),
  'continue-note': element('continue-note', HTMLElement),
  'continue-error': element('continue-error', HTMLElement),
  'chat-conflict': element('chat-conflict', HTMLElement),
  'handoff-reason': element('handoff-reason', HTMLElement),
  'handoff-choose': element('handoff-choose', HTMLButtonElement),
  'handoff-remove': element('handoff-remove', HTMLButtonElement),
  'handoff-open': element('handoff-open', HTMLButtonElement),
  'operation-prompt-open': element('operation-prompt-open', HTMLButtonElement),
  'search-prompt-open': element('search-prompt-open', HTMLButtonElement),
  'sessions': element('sessions', HTMLElement),
  'connection': element('connection', HTMLElement),
  'session-title': element('session-title', HTMLElement),
  'workspace': element('workspace', HTMLElement),
  'workspace-path': element('workspace-path', HTMLElement),
  'workspace-removed': element('workspace-removed', HTMLElement),
  'workspace-warning': element('workspace-warning', HTMLButtonElement),
  'terminal': element('terminal', HTMLElement),
  'chat-working': element('chat-working', HTMLElement),
  'chat-elapsed': element('chat-elapsed', HTMLElement),
  'chat-stop': element('chat-stop', HTMLButtonElement),
  'chat-view': element('chat-view', HTMLElement),
  'status': element('status', HTMLElement),
  'terminal-keys': element('terminal-keys', HTMLElement),
  'composer': element('composer', HTMLElement),
  'composer-close': element('composer-close', HTMLButtonElement),
  'terminal-hint': element('terminal-hint', HTMLElement),
  'terminal-announce': element('terminal-announce', HTMLElement),
  'session-view': element('session-view', HTMLElement),
  'instance-dir': element('instance-dir', HTMLElement),
};

const $ = <K extends keyof typeof elements>(id: K): typeof elements[K] => elements[id];

interface SessionView {
  archived?: boolean;
  pinned?: boolean;
  preparation?: Preparation;
  worktree?: Worktree;
  run?: Run;
  projectId?: string;
  // The top-level session of a sub-session, or empty.
  parentId?: string;
  // The source session of a fork, or empty.
  forkSource?: string;
  id?: string;
  title: string;
  autoTitle?: string;
  workspace: string;
  status: string;
}

// start claims a prepared draft. continue starts a new terminal in an ended session.
// message names the draft revision that the startup command passes to the agent, or zero.
type Launch = { kind: 'start'; message: number } | { kind: 'continue'; tool: string; name: string; model: string; effort: string; permission: string; inputs: InputValues; config: Record<string, string>; message: number };

let server: ServerInfo | null = null;
let connection: SessionConnection | null = null;
let terminal: Terminal | null = null;
const systemDark = matchMedia('(prefers-color-scheme: dark)');
let sessions: SessionInfo[] = [];
// The status of each session that has a live terminal, from the status watch.
let liveStatuses: Record<string, string> = {};
// The count of title changes from the status watch.
let titleRevision = 0;
let projects: Project[] = [];
const collapsedProjects = new Set<string>();
// The families that show all of their sub-sessions in this view until reload.
const shownFamilies = new Set<string>();
let selected: SessionView | null = null;
// The tools available when the view loaded the tool options.
let continueTools: Tool[] = [];
// The handoff prompt of the selected session. It stays available after a new terminal
// starts, so the user can copy or send it later.
let handoff: { session: string; info: Handoff } | null = null;
// The reason that this view saw for the end of a run of the selected session: an exit
// code, or the recorded run status.
let endReason: EndReason | null = null;
let terminalsGeneration = 0;
// One action of the page runs at a time. While it runs, the buttons of the page are off,
// and a click on them has no effect. An open of a session view from a list is the
// exception. The session rows stay on while it runs, and an open from a row replaces it.
// See action.
let busy = false;
// True while the action that runs is an open that a later open can replace.
let replaceable = false;
// The number of the action that started last. Each action adds one.
let actions = 0;
// Makes the promise of the action that started last follow a later action. See action.
let follow: (later: Promise<void>) => void = () => {};
let archivedList = false, refreshGeneration = 0;
// Standalone and each project page independently. The list and
// Archived keep separate limits. Pinned fits in one request.
const sessionStep = 5;
const groupLimits = { list: new Map<string, number>(), archived: new Map<string, number>() };
let moreGroups = new Set<string>();
let familyTotals: Record<string, number> = {};
const limits = () => archivedList ? groupLimits.archived : groupLimits.list;
// The ＋ menu of the message editor. Manage prompts opens the Prompts tab of Settings.
// The menu comes before the editor, because the editor reports each change of its
// controls to it.
const composerMenu = new ComposerMenu({
  server: () => server,
  blocked: () => composer.insertBlocked(),
  insert: text => composer.insert(text),
  problem: text => composer.problem(text),
  manage: () => void showSettings(() => settingsView.revealPrompts()),
});
const composer = new Composer({
  server: () => server,
  projectName: id => projects.find(project => project.id === id)?.name,
  peer: () => connection?.peer ?? null,
  earlierTerminal: () => !!terminalPicker.shownRun,
  bracketed: () => !!terminal?.modes.bracketedPasteMode,
  action,
  sent: () => messageNav.reload(),
  controls: (text, files, waiting) => {
    const turn = chatView.current;
    if (turn) $('chat-elapsed').textContent = waiting ? `Starting ${turn.tool}…` : workingTime(turn.started, Date.now());
    const writing = selected?.id && (selected.status !== 'draft' || preparation.writing);
    $('search-prompt-open').hidden = !writing || composer.hasSearch;
    $('operation-prompt-open').hidden = !writing || composer.hasOperation;
    $('operation-prompt-open').disabled = $('search-prompt-open').disabled = busy || !!composer.insertBlocked();
    showPlaceholder();
    composerMenu.update();
    markEditorKey();
    showContinueProblem();
    preparation.showSummary(text, files, composer.needsTask);
    const note = $('continue-note');
    const terminal = continueReady && continueShown() && !chatActive() && !continueStarting && !continueProblem();
    const hint = terminal ? terminalNote(continueTool()?.type ?? '', continueDelivery(), !!text.trim() || files > 0,
      !!selected?.worktree || managedFolder(server?.dataDir ?? '', selected?.workspace ?? ''), composer.needsTask) : '';
    note.hidden = !hint;
    note.textContent = hint;
  },
  // The button of the editor starts the session of an open draft form, or a new terminal
  // in an ended session.
  draft: () => {
    if (selected?.status === 'draft' && preparation.visible) {
      if (preparation.writing) return { ready: true, delivery: 'manual', label: 'Next', target: 'session options', next: () => preparation.next() };
      return { ready: preparation.canStart, delivery: preparation.delivery, label: preparation.startLabel, target: 'the session', chat: preparation.chatOn ? 'start' : undefined };
    }
    // Each message of a chat starts the next turn, after the turn before it ended.
    if (chatActive()) return { ready: continueShown() && continueReady && !continueProblem() && !chatHandoffProblem() && !continueInputs.missing, delivery: 'argument', label: 'Send', target: 'the next turn', chat: 'continue' };
    if (continueShown()) return { ready: continueReady && !continueProblem() && !continueInputs.missing, delivery: continueDelivery(), label: 'Start new terminal', target: 'a new terminal' };
    return null;
  },
  async start(message) {
    if (!(selected?.status === 'draft' && preparation.visible)) return startContinue(message);
    const session = await preparation.starting();
    collapsedProjects.delete(groupKey(session.projectId));
    await openSession({ ...session, status: 'draft' }, { kind: 'start', message });
  },
  // A send of this view reached the terminal, so a note about a message that the
  // startup steps did not send is over.
  delivered: () => { closeEditor(); startupHint(); },
  canSteer: () => {
    const turn = chatView.current;
    return !!turn && !turn.result && (turn.toolType === 'codex' || turn.toolType === 'claude');
  },
  turn: revision => chatActive() && live(selected?.status) ? queueRun(chatView.current, revision) : undefined,
});
let chatAgent: ChatTurns['agent'];
let latestChatTurn: ChatTurns['turns'][number] | undefined;
let loadingChatInputs = '';
function syncAgent(): void {
  const agent = chatAgent && chatAgent.tool === $('continue-tool').value && chatAgent.run === selected?.run?.id ? chatAgent : undefined;
  const previous = continueModels.cardChoices.model;
  continueModels.setAgent(agent);
  if (continueReady && previous !== continueModels.cardChoices.model) showContinueCards();
  const print = latestChatTurn && latestChatTurn.toolId === $('continue-tool').value && latestChatTurn.run === selected?.run?.id ? latestChatTurn : undefined;
  composer.commands(agent?.commands ?? print?.commands ?? []);
}

function sessionWorkspace(session: string): string {
  return selected?.id === session ? selected.workspace : '';
}

const chatView = new ChatView($('chat-view'), {
  inputVisible: markInputViewed,
  server: () => server,
  workspace: sessionWorkspace,
  previewImage: (session, path) => void diffPane.previewImage(session, path),
  openError: (path, reason) => toasts.show(`Cannot open ${path} in the browser.`, reason),
  // The status watch can miss a short turn, so the turns tell the end of a turn too.
  running: running => {
    followChat(running, true);
    showEditorControls();
    composer.controls();
  },
  agent: (state, latest) => {
    // A queued follow-up can replace a running turn without a status change.
    // Keep the summary in place until the new run supplies its launch inputs.
    const previous = latestChatTurn;
    chatAgent = state;
    latestChatTurn = latest;
    syncAgent();
    if (!latest) loadingChatInputs = '';
    if (selected?.id && previous && !previous.ended && latest && !latest.ended &&
        previous.run !== latest.run && terminalPicker.shown()?.run !== latest.run &&
        getPlugin(latest.toolType ?? '')?.inputs.length) {
      if (previous.toolId === latest.toolId) loadingChatInputs = latest.run;
      void loadTerminals(selected.id);
    }
  },
  change: openToolOptions,
  changeable: () => chatChangeable,
  handoffPrompt: () => handoff && handoff.session === selected?.id ? handoff.info.prompt : '',
  permission: (type, value) => permissionLabel(getPlugin(type), value),
});
// When the editor shows the tool button, Change permissions opens the same dialog.
let chatChangeable = false;
// True when the selected session is a started chat. The mode of a session stays fixed
// after its start.
function chatActive(): boolean {
  return !!selected?.id && selected.status !== 'draft' && !!selected.preparation?.chat;
}

// Show the chat view in place of the terminal of a chat session.
function showChat(): void {
  const chat = chatActive();
  $('chat-view').hidden = !chat;
  if ($('session-view').classList.contains('chat-mode') !== chat) {
    $('session-view').classList.toggle('chat-mode', chat);
    $('continue-heading').textContent = chat ? 'Next turn' : 'New terminal';
  }
  workspacePane.setChat(chat);
  continueModels.chat = chat;
  // The terminal of a chat turn runs the CLI for its JSON output. It takes no focus and
  // no keys, so that a key does not reach the CLI or break an event line.
  element('terminal', HTMLElement).inert = chatActive();
  if (chatActive() && terminal) terminal.options.disableStdin = true;
  if (chat && selected?.id) chatView.show(selected.id);
  else chatView.hide();
  showEditorControls();
}

// The turn read refreshes once a second, including when the CLI prints nothing.
function showEditorControls(): void {
  const chat = chatActive();
  const turn = chat && live(selected?.status) ? chatView.current : undefined;
  const terminal = terminalPicker.shown();
  const button = $('chat-choices');
  $('chat-working').hidden = !turn;
  $('chat-stop').disabled = busy || !turn;
  if (turn) {
    const tool = settingsTools.find(item => item.id === turn.toolId);
    if (loadingChatInputs === turn.run && button.disabled && !button.hidden) return;
    const inputs = terminal?.run === turn.run ? terminal.inputs : undefined;
    showToolChoices(button, tool, inputs ?? {}, turn, true);
  } else if (!chat && terminal && !terminalPicker.shownRun && hasTerminal(selected)) {
    const tool = settingsTools.find(item => item.id === terminal.toolId);
    showToolChoices(button, tool, terminal.inputs, terminal, false);
  } else if (continueShown() && continueReady && !continueStarting) {
    showToolChoices(button, continueTool(), continueInputs.values, continueModels.options, chat);
  } else {
    button.hidden = true;
  }
}

const sessionMenu = new ActionMenu('session-menu');
const rowMenus = new RowMenus(() => renderSessions(), $('row-menu-status'));
const usageDialog = new UsageDialog({ server: () => server, settings: updateToolSettings });
// A close returns the focus to Usage. The browser cannot do it: Usage is off during the
// read of the open, so the dialog can have no opener. The read can also hide Usage. The
// focus then goes to Settings, the next button of the row. A hidden sidebar, after ⌘B
// or in the drawer layout, gives the focus to the sidebar button of the toolbar.
element('usage-dialog', HTMLDialogElement).addEventListener('close', () => {
  if (element('sidebar', HTMLElement).hidden) element('sidebar-toggle', HTMLButtonElement).focus();
  else ($('usage-open').hidden ? $('settings-open') : $('usage-open')).focus();
});
// A view shows one terminal of the selected session. Earlier terminals show their saved
// final screen. The live process continues while a view shows an earlier terminal.
const terminalPicker = new TerminalPicker({
  select: run => action(async () => { if (selected?.id) await openSession(selected, undefined, run); }, failed('show the terminal of', selected), true),
  refresh: () => { if (selected?.id) void loadTerminals(selected.id); },
});
// The Search view of the workspace pane. Show in terminal jumps to the row of a result,
// also in another session.
const historySearch = new HistorySearch(() => server, {
  show: target => { void rowJump.show(target); },
  showTurn: hit => { void showChatTurn(hit); },
  reveal: () => workspacePane.show('search'),
  terminals: () => terminalPicker.all,
  shown: () => terminalPicker.shown(),
});
const diffPane = new DiffPane(() => server);
// Copy path of the file menu joins this workspace and the relative path of the file.
diffPane.workspace = sessionWorkspace;
const sideTerminal = new SideTerminal(() => server, terminalTheme);
// The key bar below the session terminal.
const terminalKeys = new KeyBar($('terminal-keys'), () => terminal);
// The last button of the key bar gives the focus to the message editor.
//
// On a phone, the editor is a pop-up above the session terminal. The style sheet shows
// it while the session view has the editor-open class. A phone is a touch device in
// the mobile layout. The terminal pane below the open pop-up is inert: its controls
// are not visible, so they must not get the focus or send a key. The focus goes to
// the editor first, so that the on-screen keyboard stays.
//
// On another touch device, the page hides the editor only while the on-screen keyboard
// shows and the terminal has the focus. There, the class shows the editor for the
// focus call: a hidden control cannot get the focus. Then the focus keeps the editor
// shown, and the keyboard stays. While the text of the editor is off, the terminal
// gives up the focus, so that the editor shows with its other controls.
const phone = matchMedia('(pointer: coarse) and (max-width: 700px)');
const editorKey = terminalKeys.add('✎', 'Message editor', () => {
  const view = $('session-view');
  view.classList.add('editor-open');
  composer.focus();
  if (phone.matches) {
    $('terminal-pane').inert = true;
    placeToolWarnings();
    return;
  }
  view.classList.remove('editor-open');
  if (!composer.focused && document.activeElement instanceof HTMLElement) document.activeElement.blur();
});
// Close the pop-up editor of a phone. The draft stays. The focus leaves the editor, so
// the on-screen keyboard goes away and the terminal shows all of its rows. Each action
// that shows a terminal or leaves the session view closes the pop-up.
function closeEditor(): void {
  const active = document.activeElement;
  if (active instanceof HTMLElement && $('composer').contains(active)) active.blur();
  composer.expand(false);
  $('session-view').classList.remove('editor-open');
  placeToolWarnings();
  if ($('terminal-pane').inert) {
    $('terminal-pane').inert = false;
    requestAnimationFrame(markInputViewed);
  }
}
$('composer-close').onclick = closeEditor;
phone.addEventListener('change', closeEditor);
// The button has a mark while the editor holds text, a file, or a draft that waits for
// a check of the terminal. On a phone, the closed editor does not show them.
function markEditorKey(): void {
  const waiting = composer.waiting;
  editorKey.classList.toggle('marked', waiting);
  editorKey.setAttribute('aria-label', waiting ? 'Message editor, with a draft' : 'Message editor');
}
// Open the session of a search result in a chat, and scroll the chat to its turn.
async function showChatTurn(hit: HistoryHit): Promise<void> {
  const id = hit.anchor.session;
  if (selected?.id !== id) {
    const session: SessionView = sessions.find(item => item.id === id) ?? { id, title: hit.title, workspace: hit.workspace, status: 'unknown' };
    workspacePane.follow(id);
    await action(async () => { await openSession(session); }, failed('show the chat of', session));
    await settled;
  }
  if (selected?.id !== id || !chatActive()) return;
  showTerminal();
  await chatView.reveal(id, hit.anchor.run);
}

// Show the session terminal for a jump to one of its rows. A narrow main area shows
// the workspace pane in place of the page, and the pop-up editor of a phone covers
// the terminal.
function showTerminal(): void {
  closeEditor();
  if (workspacePane.covers()) workspacePane.close();
}
// The bar above the session terminal and the Messages view show the same positions.
const messageNav: MessageNav = new MessageNav({
  server: () => server,
  color: markColor,
  reveal: () => showTerminal(),
  scrolled: row => showScrolled(row),
  list: () => workspacePane.show('messages'),
  // A move in the shown terminal stops a jump to another terminal that did not seek yet.
  moved: () => { messageJump.cancel(); rowJump.cancel(); },
  changed: () => sentHistory.mark(),
  sent: () => sentHistory.refresh(),
});
// A jump from the Messages view to a message in another terminal of the session.
const messageJump = new MessageJump({
  session: () => selected?.id ?? '',
  busy: () => busy,
  opens: () => opens,
  loadTerminals: id => loadTerminals(id),
  terminals: () => terminalPicker.all,
  shownRun: () => terminalPicker.shown()?.run ?? '',
  reveal: () => showTerminal(),
  async open(id, run) {
    let open = null as number | null;
    await action(async () => {
      if (selected?.id === id) open = await openSession(selected, undefined, run);
    }, failed('show the terminal of', selected));
    // The seek uses the terminal list of the open.
    await settled;
    return open;
  },
  seek: revision => messageNav.seek(revision),
  readError: () => messageNav.readError,
  failed: (number, detail) => toasts.show(failed(number ? `show the message in terminal ${number} of` : 'show the message of', selected), detail),
});
// A jump from Search history to a row of a terminal, also of another session.
const rowJump = new RowJump({
  session: () => selected?.id ?? '',
  shownRun: () => terminalPicker.shown()?.run ?? '',
  drawn: () => !!connection?.ready,
  opens: () => opens,
  reveal: () => showTerminal(),
  async open(target) {
    let open = null as number | null;
    const session: SessionView = sessions.find(item => item.id === target.session) ?? { id: target.session, title: target.title, workspace: target.workspace, status: 'unknown' };
    workspacePane.follow(target.session);
    await action(async () => { open = await openSession(session, undefined, target.run); }, failed(`show terminal ${target.terminal} of`, session));
    // The terminal list of the open can change the height of the terminal.
    await settled;
    return open;
  },
  // The frames of the server draw an alternate screen on the screen rows of the normal
  // buffer, below its scrollback. Thus the view always reads the normal buffer.
  rows() {
    const buffer = terminal?.buffer.active;
    if (!buffer) return null;
    const rows: string[] = [];
    for (let y = 0; y < buffer.length; y++) rows.push(buffer.getLine(y)?.translateToString(true) ?? '');
    return rows;
  },
  scroll(row) {
    const view = terminal;
    if (!view) return;
    // A jump to a message that did not seek yet must not move the view after this.
    messageJump.cancel();
    view.scrollToLine(row);
    showScrolled(row);
    // Show the row for a moment, because a row near the end is not at the top.
    const buffer = view.buffer.active;
    const marker = view.registerMarker(row - buffer.baseY - buffer.cursorY);
    const flash = view.registerDecoration({ marker, width: view.cols });
    flash?.onRender(node => node.classList.add('message-flash'));
    setTimeout(() => { flash?.dispose(); marker.dispose(); }, 1200);
    if (matchMedia('(pointer: fine)').matches && !historySearch.hasFocus()) view.focus();
  },
  top: () => terminal?.buffer.active.viewportY ?? 0,
  atEnd() {
    const buffer = terminal?.buffer.active;
    return !buffer || buffer.viewportY >= buffer.baseY;
  },
  // The Search view shows the recorded rows of the result in place of the jump.
  failed: (target, detail) => { if (!historySearch.notShown(target)) toasts.show(failed(`show the row in terminal ${target.terminal} of`, target), detail); },
});
const sentHistory: SentHistory = new SentHistory(() => server, {
  state: revision => messageNav.state(revision),
  go: revision => messageNav.go(revision),
  terminals: () => terminalPicker.all,
  shown: () => terminalPicker.shown(),
  open: (revision, target) => { void messageJump.show(revision, target); },
  unread: () => !!messageNav.readError,
  retry: revision => { void messageJump.retry(revision); },
});
const workspacePane = new WorkspacePane(diffPane, sideTerminal, sentHistory, historySearch);
// The address tells the view before a session of the address is open.
const sidebar = new Sidebar(() => requestAnimationFrame(markInputViewed));
// Home shows the live sessions of all projects. It stays hidden while the page opens the
// session of its URL.
const home = new HomeView({
  reads: () => server ? serverReads(server) : null,
  open: session => void action(() => openSession(session), failed('open', session), true),
  addProject: () => showProject(),
});
home.show(parseRoute(location.pathname).page !== 'session');
new FileListWidth();

// The Usage button and the active tool use the latest settings of this view.
const toolRevision = new NewestSettings();
let settingsTools: Tool[] = [];
const continuePreviewReq = new PreviewRequester();
function updateToolSettings(settings: Settings): boolean {
  if (!toolRevision.accept(settings)) return false;
  settingsTools = settings.tools;
  $('usage-open').hidden = !usageTools(settings.tools).length;
  return true;
}
const settingsView = new SettingsView(() => server, updateTerminalTheme, (title, detail) => toasts.show(title, detail), settings => {
  if (!updateToolSettings(settings)) return;
  if (continueReady) refreshContinueTools(settings);
  if (preparation.visible) preparation.refreshTools(settings);
});
const preparation = new PreparationEditor({
  server: () => server,
  changed(session) {
    if (selected?.id === session.id) {
      selected = { ...selected, ...session };
      heading(session.title || 'Untitled draft');
      showWorkspace(session.workspace, session.worktree);
    }
    void refreshSessions();
  },
  start: () => composer.startDraft(),
  controls: () => composer.controls(),
  // Manage… opens Settings at the profiles of this tool.
  manage: toolId => void showSettings(() => settingsView.revealProfiles(toolId)),
});

// The status watch sends the release check state of the server. The Updates card of
// Settings shows it. An update restarts the server, so save the drafts of this view
// first. The reload after the restart shows the new UI.
const updatePanel = new UpdatePanel({
  title(id) {
    const session = sessions.find(item => item.id === id);
    return session ? sessionTitle(session) || 'Untitled session' : undefined;
  },
  async startPlugin(pluginId, version, revision) {
    if (!server) throw new Error('The server is not connected.');
    await call(server, { operation: 'update-start', version, revision, pluginId });
  },
  async start(offer) {
    if (!server) throw new Error('The server is not connected.');
    await preparation.flush();
    await composer.flush();
    await call(server, { operation: 'update-start', version: offer.available, revision: offer.revision });
  },
  async check() {
    if (!server) throw new Error('The server is not connected.');
    await call(server, { operation: 'update-check' });
  },
});

// Each message shows next to its subject. A failed action without such a place shows an
// error toast that names the action.
const toasts = new ErrorToasts();

// The page bar shows a restart of the server, or an update in progress from the status
// watch. Call this after either one changes.
let restarted = false;
function showPageBar() {
  const bar = pageBar(restarted, updatePanel.current);
  $('page-bar').hidden = !bar.text;
  $('page-bar').className = bar.kind;
  $('page-bar-text').textContent = bar.text;
  $('page-bar-reload').hidden = !bar.reload;
}

// The sidebar tells when the session list cannot load. Home tells it too, because Home
// can show without the sidebar. An empty text removes the problem.
function listProblem(text = '') {
  $('list-problem').textContent = text;
  $('list-problem').hidden = !text;
  home.problem(text);
}

// The title of the error toast of a failed action on a session.
function failed(what: string, session?: { title: string; autoTitle?: string } | null): string {
  return session ? `Could not ${what} “${sessionTitle(session) || 'Untitled session'}”.` : `Could not ${what}.`;
}

// A new terminal needs a value for each launch input, such as Issue.
const continueInputs = new InputFields($('continue-inputs'), 'continue', () => { previewContinue(); controls(); });

const dialogs = new SessionDialogs();

// A restart or an update replaced the server of this instance. Reload once to get the
// new UI. The reload keeps the path, so the tab shows the same view again.
let replaced = false;
onServerReplaced(() => {
  if (replaced) return;
  replaced = true;
  const now = Date.now();
  const unsaved = dialogs.unsaved;
  if (reloadPlan(unsaved || !!$('draft-entry').value || composer.unsaved || preparation.unsaved || settingsView.unsaved || continueChanged(), lastReload(), now) === 'reload') {
    recordReload(now);
    location.reload();
    return;
  }
  restarted = true;
  showPageBar();
  // The page bar tells the user to reload, so the list does not repeat it.
  listProblem();
  // A modal dialog covers the page bar. Show the message in the dialog too.
  if (unsaved) dialogs.error(restartedMessage);
});

// A live view gets status changes on its stream. Keep that status over a slower read.
function withDetail(session: SessionView, detail: PreparedSession): SessionView {
  return { ...session, ...detail, status: connection?.peer?.active ? session.status : detail.status };
}

function statusBadge(text: string, title = '') {
  const badge = $('status');
  badge.textContent = text;
  badge.title = title;
  badge.classList.toggle('stopped', text === 'Stopped');
}

// Show the status of the selected session. An ended session adds the reason that this
// view saw for the latest run, or the stored status of that run.
function showStatus() {
  if (!selected || selected.status === 'draft') return;
  // A chat session runs a process only during a turn, so an ended run is not news.
  const chat = !!selected.preparation?.chat;
  $('status').hidden = chat;
  const starting = sessionStarting(selected.status, selected.preparation?.state, selected.run?.status);
  if (chat || starting) statusBadge(chat ? '' : 'Starting');
  else statusBadge(statusText(selected.status, endReasonText(endReason, selected.run)), activityHint(selected.status));
}

// Show the view name in the page heading and in the browser tab.
function heading(title: string, tab = title) {
  $('session-title').textContent = title;
  document.title = tab;
}

// Return the tool of the shown terminal. Each terminal records its own tool, so a new
// terminal can show another tool than the first one. A draft has no terminal yet. While
// the terminal list is not loaded, or when it cannot load, the tool is unknown. The
// tool of the first start would then be wrong after a continue with another tool.
function shownTool(): string {
  if (!selected || selected.status === 'draft') return '';
  return terminalPicker.shown()?.tool ?? '';
}

// The server sends a start warning only to the view that started the session, such as a
// base fetch that failed. This page keeps it for each session until the page reloads.
const startWarnings = new Map<string, string>();

// Show the active worktree branch and any start warning below the session title.
// Only a terminal session includes the tool name. An empty path hides the line.
function showWorkspace(path: string, worktree?: Worktree) {
  const tool = path && !chatActive() ? shownTool() : '';
  const branch = path && worktree ? `⑂ ${worktree.branch}` : '';
  const removed = !!path && worktree?.state === 'removed';
  const label = [tool, removed ? '' : branch].filter(Boolean).join(' · ');
  const warning = path && !removed && selected?.id ? startWarnings.get(selected.id) ?? '' : '';
  $('workspace').hidden = !label && !removed && !warning;
  $('workspace-path').textContent = label;
  $('workspace-path').hidden = !label;
  $('workspace-removed').hidden = !removed;
  $('workspace').title = removed ? [label, branch].filter(Boolean).join(' · ') : label;
  const mark = $('workspace-warning');
  mark.hidden = !warning;
  mark.dataset.tip = warning;
  mark.setAttribute('aria-label', `Start warning: ${warning}`);
  if (!warning) mark.classList.remove('tip-open');
}

// The hint below the terminal tells why this view cannot send input. A view of the live
// terminal has no hint. An error or information hint has its own color.
function hint(text = '', kind: '' | 'error' | 'info' = '') {
  $('terminal-hint').textContent = text;
  $('terminal-hint').hidden = !text;
  $('terminal-hint').className = kind;
  // The focus can stay in the terminal, so a screen reader also announces an error or
  // information hint. The live region always exists, so that a change is announced.
  $('terminal-announce').textContent = kind ? text : '';
}

// The placeholder of the message editor tells what the message is for: the start of a
// draft, the next turn of a chat, the first message of a new terminal, or input of the
// live terminal.
function showPlaceholder(): void {
  let text = 'Write a message…';
  if (composer.hasSearch) text = 'What would you like to find in your session history?';
  else if (selected?.status === 'draft' && preparation.visible) {
    if (preparation.writing) text = 'What would you like to work on?';
    else if (preparation.chatOn) text = 'Describe the task for the chat…';
    else if (preparation.delivery === 'argument') text = 'Describe the task, or leave it empty…';
  } else if (continueShown() && !chatActive() && !composer.needsTask && continueDelivery() === 'argument') {
    text = 'First message for the new terminal, or leave it empty…';
  }
  const editor = element('composer-text', HTMLTextAreaElement);
  if (editor.placeholder !== text) editor.placeholder = text;
}

// startupNote is the hint of the startup steps that the terminal shows, or empty.
let startupNote = '';

// Show the state of the startup steps as the hint of the terminal. Without a text, the
// hint of the steps goes away. Another hint stays.
function startupHint(text = '', kind: '' | 'error' | 'info' = '') {
  if (!text && (!startupNote || $('terminal-hint').textContent !== startupNote)) return;
  startupNote = text;
  hint(text, kind);
}

function controls() {
  preparation.controls(busy, !!selected?.archived);
  $('sessions-open').disabled = $('archives-open').disabled = busy || !server;
  $('archive-session').hidden = !selected?.id || live(selected.status);
  $('archive-session').disabled = busy;
  $('archive-session').textContent = selected?.archived ? 'Restore' : 'Archive';
  $('pin-session').hidden = !selected?.id || !!selected.parentId || !!selected.archived;
  $('pin-session').disabled = busy;
  $('pin-session').textContent = selected?.pinned ? 'Unpin' : 'Pin';
  $('settings-open').disabled = $('usage-open').disabled = busy || !server;
  updatePanel.controls(busy || !server);
  $('settings-close').disabled = busy;
  composer.controls(busy, !!connection?.ready && !!connection.peer?.active);
  terminalKeys.setEnabled(!!terminal && !terminal.options.disableStdin);
  // The session rows of the sidebar and of Home stay on during an open of a session view.
  // A click on a row then replaces that open.
  const rowsOff = busy && !replaceable;
  home.controls(busy || !server, rowsOff || !server);
  // Worktree creation shows as running, but only a terminal can stop or reconnect.
  const terminalLive = !!connection?.peer?.active || hasTerminal(selected);
  const shownRun = terminalPicker.shownRun;
  // Stop session ends the process at once, so it is the last item of the More menu, away
  // from the toolbar icons. The menu moves the focus to its first item when it opens.
  const stoppable = terminalLive && !shownRun;
  $('stop-session').hidden = !stoppable;
  $('stop-session').disabled = busy;
  // A view of an earlier terminal uses Back to live terminal instead. Only a live terminal
  // gets Reconnect. An ended terminal has no process to connect to.
  const connected = !selected || selected.status === 'draft' || !!connection?.peer?.active || !!shownRun || chatActive();
  $('reconnect').hidden = connected || !terminalLive;
  $('reconnect').disabled = busy;
  renderContinueBar();
  $('handoff-open').hidden = !selected?.id || handoff?.session !== selected.id || !handoff.info.available || chatResumes();
  $('handoff-open').disabled = busy;
  composerMenu.controls();
  terminalPicker.controls(busy);
  dialogs.controls(busy);
  $('rename-session').hidden = $('copy-session-id').hidden = !selected?.id || selected.status === 'draft';
  $('copy-workspace-path').hidden = !selected?.id || !workspacePathShows(selected);
  // A family has one level. On a sub-session, New sub-session adds one to the same parent.
  // A sub-session draft and a fork need a saved project. The server checks the other rules too.
  const organize = !!selected?.id && !selected.archived;
  const hasProject = organize && projects.some(project => project.id === selected?.projectId);
  $('new-sub-session').hidden = !hasProject;
  $('new-sub-session').textContent = selected?.parentId ? 'New sub-session in this family' : 'New sub-session';
  const runStatus = selected?.run?.status ?? (selected?.id ? sessions.find(item => item.id === selected?.id)?.runStatus : undefined);
  $('fork-session').hidden = !hasProject || !selected || !forkShows({ ...selected, ...(runStatus ? { runStatus } : {}) });
  $('new-sub-session').disabled = $('fork-session').disabled = busy;
  // The More menu lists only the actions that apply. A live session keeps its worktree.
  $('remove-worktree').hidden = !selected?.worktree || selected.worktree.state === 'removed' || live(selected.status);
  $('remove-worktree').disabled = $('rename-session').disabled = $('copy-session-id').disabled = $('copy-workspace-path').disabled = busy;
  sessionMenu.controls();
  showChat();
  for (const button of $('sessions').querySelectorAll('button')) {
    button.disabled = button.classList.contains('session-item') ? rowsOff : busy || button.hasAttribute('data-disabled');
  }
}

// failure is the title of the error toast when the work fails. It names the action.
//
// open marks an open of a session view that reads the session and changes only this
// view. Such an action replaces an action with the same mark that still runs. The
// earlier open stops at its next step, and it shows no error. See current.
//
// The promise resolves when no action runs: at the end of this action, or at the end of
// the action that replaced it. Thus the caller of a replaced open does not continue
// while the later open still changes the view. It also does not wait for the work of
// the replaced open, which can end later than the later action.
function action(work: () => Promise<unknown>, failure = 'The action failed.', open = false): Promise<void> {
  if (busy) {
    if (!open || !replaceable) return Promise.resolve();
    // Stop the open that runs, also when the work of this action opens nothing.
    endOpen(++opens);
  }
  const replaced = busy ? follow : undefined;
  const own = ++actions;
  busy = true;
  replaceable = open;
  controls();
  const done = new Promise<void>(resolve => {
    follow = resolve;
    void (async () => {
      // After a later action replaced this one, the controls and the error toast belong
      // to the later action.
      try { await work(); } catch (error) { if (own === actions) toasts.show(failure, errorMessage(error)); }
      if (own !== actions) return;
      busy = replaceable = false;
      controls();
      resolve();
    })();
  });
  replaced?.(done);
  return done;
}

// Copy the ID of a session from its row menu.
async function copySessionID(session: SessionInfo): Promise<void> {
  try {
    await navigator.clipboard.writeText(session.id);
    rowMenus.confirm(`menu:${session.id}`, 'Session ID copied');
  } catch (error) { toasts.show(failed('copy the session ID of', session), errorMessage(error)); }
}

// Copy the workspace path of a session from its row menu.
async function copyWorkspacePath(session: SessionInfo): Promise<void> {
  try {
    await navigator.clipboard.writeText(session.workspace);
    rowMenus.confirm(`menu:${session.id}`, 'Workspace path copied');
  } catch (error) { toasts.show(failed('copy the workspace path of', session), errorMessage(error)); }
}

// Archive or restore a session from its row menu. The row leaves the list. A keyboard user
// then gets the nearest session row that shows, or else a sidebar control.
async function archiveFromList(session: SessionInfo, keyboard: boolean): Promise<void> {
  const before = shownSessionKeys();
  await action(() => requestArchive(session, !session.archived), failed(session.archived ? 'restore' : 'archive', session));
  if (!keyboard || (document.activeElement && document.activeElement !== document.body)) return;
  const key = nearestRow(before, `session:${session.id}`, shownSessionKeys());
  if (key) focusSidebar(key);
  else focusListHeading();
}

// Pin or unpin a session from its row menu. The row moves between Pinned and its project
// group. A keyboard user keeps the focus on the menu button of the row in its new place.
// An unpinned family that is older than the shown families of its group is not in the
// list. The focus then moves to the nearest session row that shows, as after an archive.
async function pinFromList(session: SessionInfo, keyboard: boolean): Promise<void> {
  const before = shownSessionKeys();
  await action(() => setPinned(session, !session.pinned), failed(session.pinned ? 'unpin' : 'pin', session));
  if (!keyboard || (document.activeElement && document.activeElement !== document.body)) return;
  // The row can move out of the visible part of the list, so scroll to the focus.
  focusSidebar(`menu:${session.id}`, true);
  if (document.activeElement instanceof HTMLElement && document.activeElement.dataset.focus === `menu:${session.id}`) return;
  const key = nearestRow(before, `session:${session.id}`, shownSessionKeys());
  if (key) focusSidebar(key, true);
  else focusListHeading();
}

// An unpin opens the project group so the user sees where the family went.
async function setPinned(session: { id: string; projectId?: string }, pinned: boolean): Promise<void> {
  if (!server) return;
  await call(server, { operation: 'session-pin', session: session.id, pinned });
  if (selected?.id === session.id) selected.pinned = pinned;
  if (!pinned) collapsedProjects.delete(groupKey(session.projectId));
  await refreshSessions();
}

// Return the focus keys of the session rows that show. A collapsed group hides its rows.
function shownSessionKeys(): string[] {
  return [...$('sessions').querySelectorAll<HTMLElement>('.session-item')]
    .filter(item => item.getClientRects().length)
    .map(item => item.dataset.focus!);
}

// Return the status of a session in the list. A live view and the status watch get
// status changes at once. The list is older.
function rowStatus(session: SessionInfo): string {
  return connection?.peer?.active && selected?.id === session.id ? selected.status : listStatus(session, liveStatuses);
}

function showSessionList(archived: boolean): Promise<void> {
  return action(async () => {
    archivedList = archived;
    await refreshSessions();
  }, 'Could not change the session list.');
}

const sessionList = new SessionList($('sessions'), {
  menus: rowMenus, step: sessionStep, status: rowStatus,
  open: session => action(() => openSession(session), failed('open', session), true),
  pin: pinFromList, copyID: copySessionID, copyPath: copyWorkspacePath, archive: archiveFromList, stop: stopFromList,
  addChild: session => action(() => showSubLaunch(session.id), failed('add a sub-session to', session)),
  fork: session => action(() => showFork(session.id), failed('fork', session)),
  add: project => action(() => newDraft(project), `Could not add a draft to ${project.name}.`),
  editProject: showProject, copyFolder, removeProject: showRemoveProject,
  searchProject: project => searchProject(project.id, project.name),
  smartSearch: project => action(() => newDraft(project, true), `Could not open a search draft in ${project.name}.`),
  newProject: () => showProject(),
  reorder(group, order) {
    dialogs.show({ kind: 'reorder', group, order, save(ids) {
      void action(async () => {
        if (!server) return;
        try {
          if (group === 'pinned') await call(server, { operation: 'session-reorder-pins', sessions: ids });
          else await call(server, { operation: 'project-reorder', projects: ids });
        } catch (error) {
          dialogs.error(errorMessage(error));
          return;
        }
        $('reorder-dialog').close();
        await refreshSessions();
      }, group === 'pinned' ? 'Could not reorder pinned sessions.' : 'Could not reorder projects.').then(() => {
        if (!$('reorder-dialog').open) refocusSidebar(`${group}-menu`);
      });
    } });
  },
  collapseAll(ids) {
    collapsedProjects.clear();
    for (const id of ids) collapsedProjects.add(id);
    renderSessions();
  },
  toggle(id) {
    if (collapsedProjects.has(id)) collapsedProjects.delete(id); else collapsedProjects.add(id);
    renderSessions();
  },
  expand(id, focus) {
    shownFamilies.add(id);
    renderSessions();
    if (focus) focusSidebar(`session:${focus}`);
  },
  async loadMore(id, name, keyboard) {
    await action(async () => {
      limits().set(id, (limits().get(id) ?? sessionStep) + sessionStep);
      await refreshSessions();
    }, `Could not show more sessions of ${name}.`);
    // The busy action disabled the button and took its focus.
    if (keyboard && (document.activeElement === document.body || !document.activeElement)) focusSidebar(`more:${id}`);
  },
});

function renderSessions() {
  home.update(projects, sessions, liveStatuses);
  const focused = document.activeElement instanceof HTMLElement && $('sessions').contains(document.activeElement) ? document.activeElement.dataset.focus : undefined;
  $('archives-open').setAttribute('aria-pressed', String(archivedList));
  $('archived-heading').hidden = !archivedList;
  $('sessions').setAttribute('aria-label', archivedList ? 'Archived sessions' : 'Projects and sessions');
  sessionList.update({
    projects, sessions, archived: archivedList,
    selected: selected?.id, selectedProject: selected?.projectId,
    collapsed: collapsedProjects, expanded: shownFamilies, more: moreGroups, totals: familyTotals,
  });
  if (focused && document.activeElement === document.body) focusSidebar(focused);
  controls();
}

function focusListHeading(): void {
  if (archivedList) $('sessions-open').focus();
  else focusSidebar('projects-menu', true);
}

// Give the keyboard focus to the sidebar button with this focus key. Show more is not there
// after a group shows all of its sessions. Then its key selects the last session of the group.
// A list refresh keeps the scroll position. reveal scrolls the list to the button, for a
// row that an action moved to another group.
function focusSidebar(key: string, reveal = false): void {
  const target = [...$('sessions').querySelectorAll<HTMLElement>('[data-focus]')].find(button => button.dataset.focus === key)
    ?? (key.startsWith('more:') ? [...document.getElementById(`project-sessions-${key.slice(5) || 'standalone'}`)?.querySelectorAll<HTMLElement>('.session-item') ?? []].at(-1) : undefined);
  target?.focus({ preventScroll: true });
  if (reveal) target?.scrollIntoView({ block: 'nearest' });
}

// Expand the group that shows the family of a session in the list: Pinned for a pinned
// family, or else the group of its project. Call it after a refresh, which lists the
// family of the selected session.
function revealFamily(id: string): void {
  const session = sessions.find(item => item.id === id);
  const root = session?.parentId ? sessions.find(item => item.id === session.parentId) : session;
  if (!root) return;
  const known = new Set(projects.map(project => project.id));
  if (collapsedProjects.delete(familyGroup(root, known, archivedList))) renderSessions();
}

// Only a focused view of the prompt can silence its notification. The status
// watch can arrive before a chat read or a terminal frame.
let waits: Record<string, string> = {};
let viewedWait = '';
function markInputViewed(): void {
  const session = selected?.id;
  const wait = session && waits[session];
  if (!server || !session || !wait || viewedWait === wait) return;
  if (!inputVisible(chatActive() ? 'chat' : {
    buffer: terminal?.buffer.active,
    ready: !!connection?.ready,
    live: !!connection?.peer?.active && !terminalPicker.shownRun && selected?.status === 'waiting',
  })) return;
  viewedWait = wait;
  void call(server, { operation: 'input-viewed', session, wait }).catch(() => {
    if (viewedWait === wait) viewedWait = '';
  });
}

// Show brief activity of each session in the list. The list refresh is too slow for it.
function watchStatuses(info: ServerInfo) {
  new Watch(info, { operation: 'status-watch' }, {
    message(message) {
      if (message.type !== 'statuses') return;
      const next = message.statuses ?? {};
      const changed = terminalsChanged(liveStatuses, next);
      // Another view can start or end a terminal of the selected session. Then read its
      // terminals again, so the Messages view names the terminal of each message.
      const id = selected?.id;
      if (id && (id in liveStatuses) !== (id in next)) void loadTerminals(id);
      liveStatuses = next;
      waits = message.waits ?? {};
      markInputViewed();
      if (id) followChat(id in next);
      // The update dialog counts the live sessions of the same message as the offer.
      updatePanel.show(message.release, Object.keys(next));
      showPageBar();
      renderSessions();
      // A terminal started or ended, or a session title changed. Read the stored session
      // data again.
      const titles = message.revision ?? 0;
      if ((changed || titles !== titleRevision) && !busy) void refreshSessions();
      titleRevision = titles;
      // An external plugin was added, updated, or removed. Read the descriptors, and
      // update the open views.
      void applyPluginsRevision(info, message.pluginsRevision ?? 0).then(newer => {
        if (!newer) return;
        void call(info, { operation: 'settings-get' }).then(settings => {
          // A reply can come after the reply of a newer change.
          if (!updateToolSettings(settings)) return;
          usageDialog.update(settings);
          if (continueReady) refreshContinueTools(settings);
        }, () => {});
        void settingsView.refreshPlugins();
      });
    },
    // Without the watch, the list refresh supplies each status.
    failed() {
      liveStatuses = {};
      waits = {};
      updatePanel.lost();
      showPageBar();
      renderSessions();
    },
  });
}

// Show the connection line only while the server is unavailable.
function showConnection(available: boolean) {
  $('connection').textContent = available ? '' : '○ Server unavailable';
  $('connection').hidden = available;
}

async function refreshSessions(selectedId = selected?.id) {
  if (!server) return;
  const generation = ++refreshGeneration;
  try {
    const [nextProjects, detail] = await Promise.all([
      call(server, { operation: 'project-list' }),
      selectedId && selected?.id === selectedId ? call(server, { operation: 'session-config', session: selectedId }) : Promise.resolve(null),
    ]);
    if (generation !== refreshGeneration) return;
    // One reply lists at most sessionWindow sessions. Thus the most recent sessions come in
    // batches of groups, and a group that shows more than one step reads its older sessions
    // in windows. The selected session stays in its group, also when it is older.
    // Pinned has at most pinLimit families, so one request reads the whole group. Archived
    // groups all families by project.
    const groups = ['', ...nextProjects.map(project => project.id)];
    const batch = sessionWindow / sessionStep;
    const recentReads = archivedList ? [] : [call(server, { operation: 'session-list', limit: pinLimit, groups: [pinnedGroup] })];
    for (let i = 0; i < groups.length; i += batch) {
      recentReads.push(call(server, { operation: 'session-list', limit: sessionStep, groups: groups.slice(i, i + batch), archived: archivedList, ...(selectedId ? { session: selectedId } : {}) }));
    }
    const windowReads = [...limits()].flatMap(([group, limit]) => {
      const reads = [];
      for (let offset = sessionStep; offset < limit; offset += sessionWindow) {
        reads.push(call(server!, { operation: 'session-list', groups: [group], offset, limit: Math.min(sessionWindow, limit - offset), archived: archivedList })
          .then(page => ({ group, offset, page })));
      }
      return reads;
    });
    const [recentPages, nextWindows] = await Promise.all([Promise.all(recentReads), Promise.all(windowReads)]);
    if (generation !== refreshGeneration) return;
    const recent = {
      sessions: recentPages.flatMap(page => page.sessions),
      more: recentPages.flatMap(page => page.more),
      totals: Object.assign({}, ...recentPages.map(page => page.totals)),
    };
    projects = nextProjects;
    historySearch.projectsChanged(projects);
    const merged = mergeSessions(projects, recent, nextWindows, sessionStep, archivedList);
    sessions = merged.sessions;
    moreGroups = new Set(merged.more);
    familyTotals = merged.totals;
    updatePanel.sessionsChanged();
    // Keep local draft edits while following project and toolbar changes from other views.
    if (detail && selected && selected.id === selectedId) {
      selected.archived = detail.archived;
      selected.pinned = detail.pinned;
      selected.projectId = detail.projectId;
      if (composer.holds(detail.id)) composer.setProject(detail.projectId);
      // A second view can still show setup when the first chat turn starts.
      // Open that chat so the shared editor has Queue and Stop.
      if (!busy && !opening && !settingsView.visible && preparation.visible && detail.preparation?.chat && detail.run && !preparation.unsaved) {
        const session = selected;
        void action(() => openSession(session), failed('show the chat of', session), true);
        return;
      }
    }
    showConnection(true);
    listProblem();
    if (selected && !preparation.visible) {
      if (detail && selected.id === detail.id) {
        // The status watch misses a terminal that another view started and that ended
        // within one status message. A new latest run here reads the terminal list again.
        const latest = terminalPicker.all.at(-1);
        if (!opening && detail.run?.id && latest?.run && latest.run !== detail.run.id) {
          void loadTerminals(detail.id);
          if (chatActive()) chatView.changed();
        }
        selected = withDetail(selected, detail);
        if (connection?.ready) showStatus();
      }
      heading(sessionTitle(selected) || 'Untitled session');
      showWorkspace(selected.workspace, selected.worktree);
    }
    renderSessions();
  } catch (error) {
    if (generation !== refreshGeneration) return;
    showConnection(false);
    if (!restarted) listProblem(`Cannot load the session list. The list can be out of date. ${errorMessage(error)}`);
  } finally {
    if (generation === refreshGeneration) controls();
  }
}

function size(view: Terminal) { return terminalSize(view); }

// A hidden terminal has no size. A narrow main area hides the session while it shows the
// workspace pane. See hiddenSize in terminal-size.ts for the size that it uses.
const shownSizes = new Map<string, Size>();

function terminalShown(): boolean {
  return !!$('terminal').clientWidth && !!$('terminal').clientHeight;
}

function rememberSize(value: Size): void {
  if (!selected?.id) return;
  shownSizes.delete(selected.id);
  shownSizes.set(selected.id, value);
}


// True while a view opens. The terminal list of the open reads the session message.
let opening = false;
// The size of the terminal area of a live session terminal, from the latest fit. The
// terminal keeps its PTY size. Fit to this view asks the server for this size.
let fitted: Size | undefined;
// The number of opens of a session view. Each open adds one, so a jump from the Messages
// view can tell that another open came after its click. A replaced open also adds one.
let opens = 0;

// Stop an open that a later open replaced. An open calls it after each wait, before it
// changes the view again. The later open owns the view. leaveView stops the draft form
// of the earlier open, which has waits of its own.
function current(open: number): void {
  if (open !== opens) throw new Error('A later open replaced this open.');
}

// A jump moved the session terminal to a row of the buffer, or to the latest output
// without a row. A view that shows a part of the rows then shows that row, or the cursor
// row.
function showScrolled(row?: number): void {
  if (!terminal) return;
  if (row === undefined) showCursor($('terminal'), terminal);
  else showRow($('terminal'), terminal, row);
}

// resized tells that the size of the terminal view changed. Each frame also calls this
// function.
//
// A live session terminal keeps its PTY size. A view of another size shows the terminal
// at its PTY size, and its area scrolls. A lower area shows the part with the cursor row.
// A frame keeps the part that a drag shows. Only Fit to this view resizes the PTY.
function requestFit(resized = false) {
  if (!terminal || !connection?.ready || connection.resizing) return showFit();
  if (!terminalShown()) {
    fitted = undefined;
    return showFit();
  }
  const peer = connection.peer;
  // The on-screen keyboard makes the area lower for a short time. The fit ignores it.
  if (!keyboardShown()) {
    const proposed = fitSize(terminal, $('terminal'), composer.growth);
    const dimensions = proposed ? terminalSize(proposed) : undefined;
    if (!dimensions) return showFit();
    // An ended terminal has no PTY and gets no more frames. The view sets its rows itself.
    if (!peer?.active) {
      fitted = undefined;
      showFit();
      const view = terminal;
      void fitEndedRows(view, dimensions.rows, () => terminal === view).then(() => {
        if (terminal === view) showCursor($('terminal'), view);
      });
      return;
    }
    rememberSize(dimensions);
    fitted = dimensions;
  }
  showFit();
  if (!peer?.active) return;
  if (resized) showCursor($('terminal'), terminal);
  else followCursor($('terminal'), terminal);
}

// The size that Fit to this view gives, or undefined when the live terminal has the size
// of its area.
function fitTarget(): Size | undefined {
  if (!terminal || !fitted || !connection?.ready || !connection.peer?.active || terminalPicker.shownRun) return undefined;
  return fitted.cols === terminal.cols && fitted.rows === terminal.rows ? undefined : fitted;
}

// Show Fit to this view in the More menu only when it changes the size.
function showFit(): void {
  const hidden = chatActive() || !fitTarget();
  if ($('fit-terminal').hidden === hidden) return;
  $('fit-terminal').hidden = hidden;
  sessionMenu.controls();
}

// Resize the PTY to the terminal area of this view. The application draws its screen
// again at the new size.
async function fitToView(): Promise<void> {
  await hideKeyboard();
  requestFit();
  const size = fitTarget();
  if (size) connection?.fit(size);
}

// The color of the marks of the sent messages, on the terminal background.
function markColor(): string {
  return darkScheme() ? '#8bbcff' : '#8fd6ac';
}

function terminalTheme() {
  const background = getComputedStyle($('terminal')).backgroundColor;
  // The scroll bar has no border line beside the marks of the sent messages.
  const shared = { background, overviewRulerBorder: background };
  return darkScheme()
    ? { ...shared, foreground: '#efeff1', cursor: '#d6d6dc', selectionBackground: '#46536b' }
    : { ...shared, foreground: '#d7e4dc', cursor: '#b8dcc3', selectionBackground: '#486e59' };
}

function updateTerminalTheme(): void {
  sideTerminal.updateTheme();
  if (!terminal) return;
  const theme = terminalTheme();
  if (terminal.options.theme?.background !== theme.background) {
    terminal.options.theme = theme;
    messageNav.restyle();
  }
}

// Stop the glide of a finger drag in the session terminal.
let stopGlide = () => {};

function makeTerminal(): Terminal {
  terminal?.dispose();
  $('terminal').replaceChildren();
  const view = terminal = new Terminal({
    ...smallestSize,
    cursorBlink: true, fontSize: 13, lineHeight: 1.25,
    fontFamily: 'Menlo, Monaco, Consolas, monospace', disableStdin: true, screenReaderMode: true,
    theme: terminalTheme(),
    // Terminal output must not open links, read the browser clipboard, or write to it.
    linkHandler: { activate() {} },
    // The scroll bar shows the marks of the sent messages. This width is the default
    // width of the scroll bar, so the terminal keeps its columns.
    overviewRuler: { width: 14 },
    // xterm.js names its decoration interface a proposed interface. The marks use it.
    // The option changes no handling of terminal output.
    allowProposedApi: true,
  });
  // The step keys go to the earlier or the later sent message. They are not terminal
  // input.
  view.attachCustomKeyEventHandler(event => {
    const direction = stepShortcut(event);
    if (!direction) return true;
    event.preventDefault();
    if (event.type === 'keydown') messageNav.step(direction);
    return false;
  });
  const host = document.createElement('div');
  host.className = 'terminal-host';
  $('terminal').append(host);
  terminal.open(host);
  exactWidths(view);
  // The hint of the earlier view goes before the fit. Its row would make the fit lower.
  hint();
  if (terminalShown()) {
    const fitted = fitSize(view, $('terminal'), composer.growth);
    if (fitted) view.resize(fitted.cols, fitted.rows);
    rememberSize(size(view));
    // The part with the cursor row replaces the part of the earlier terminal.
    showCursor($('terminal'), view);
  } else {
    const hidden = hiddenSize(shownSizes, selected?.id ?? '');
    view.resize(hidden.cols, hidden.rows);
  }
  onTerminalInput(terminal, input => {
    // Typed input shows the cursor row again, after a drag showed other rows. xterm.js
    // shows the last rows for typed input. A glide must not move the view after that.
    if (!input.report) {
      stopGlide();
      showCursor($('terminal'), view);
    }
    return !!connection?.ready && !!connection.peer?.active && connection.peer.send(input);
  }, data => terminalKeys.typed(data));
  messageNav.attach(view);
  view.onRender(markInputViewed);
  view.onScroll(markInputViewed);
  view.onCursorMove(() => followCursor($('terminal'), view));
  // Another view can change the PTY size. Then the rows of this view change.
  view.onResize(() => { showCursor($('terminal'), view); showFit(); });
  return view;
}

// An open passes check, which stops the open after a later open replaced it. Thus an
// earlier open cannot close the connection of the later open.
async function leaveView(check: () => void = () => {}) {
  // The next view shows a terminal, a draft form, or another page. The pop-up editor of
  // a phone would cover it.
  closeEditor();
  // An open that a later open replaced can still wait for the data of its draft form.
  preparation.stopOpen();
  await preparation.flush();
  check();
  await composer.flush();
  check();
  connection?.close();
  connection = null;
  if (terminal) terminal.options.disableStdin = true;
}

// The terminal list that the latest session message asked for. The end of an open waits
// for it, because the terminal selector can change the height of the terminal area.
let terminalsLoad: Promise<void> = Promise.resolve();

// The other parts of a session view load after the action of its open: the terminal
// list, the draft, and Handoff prompt. Thus the page takes other actions while they load.
// settling is the number of the open that loaded these parts last. settled resolves when
// they loaded.
let settling = 0, settled: Promise<void> = Promise.resolve();

// run shows an earlier terminal of the session. Without run, the view shows the latest
// terminal. The promise resolves when the view shows the session. See settled.
async function openSession(session: SessionView, launch?: Launch, run = ''): Promise<number> {
  // The view already shows the live terminal of the session. This is not a new open, so
  // the other parts of the view continue to load. See settled.
  if (!launch && !run && selected?.id === session.id && connection?.peer?.active) {
    sidebar.setDrawer(false);
    closeEditor();
    if (!chatActive()) terminal?.focus();
    return opens;
  }
  const open = ++opens;
  opening = true;
  try {
    await showSession(session, open, launch, run);
    return open;
  } finally {
    // An open that loads no other parts ends here.
    if (settling !== open) endOpen(open);
  }
}

// Load the other parts of the view of the selected session. See settled.
function settleOpen(open: number): void {
  settling = open;
  const session = selected;
  settled = (async () => {
    try {
      // A draft has no terminal, so it has no handoff prompt. The draft of a fork has
      // one, because its start writes the handoff folder.
      if (session?.id) {
        const id = session.id;
        await settleHandoff(id, Promise.all([terminalsLoad, loadDraft(id, session.projectId), preparation.visible && !session.forkSource ? undefined : loadHandoff(id)]).then(() => {}));
      }
    } catch (error) {
      if (open === opens) toasts.show(failed('load the draft of', session), errorMessage(error));
    } finally {
      endOpen(open);
    }
  })();
}

// End an open, unless a later open came. The terminal selector, the draft, and Handoff
// prompt load after the request, and they can change the height of the terminal area.
// The fit then tells whether Fit to this view applies.
function endOpen(open: number): void {
  if (open !== opens) return;
  opening = false;
  requestFit();
}

async function showSession(session: SessionView, open: number, launch?: Launch, run = ''): Promise<void> {
  if (!server) throw new Error('The server is unavailable. Reload this page.');
  const start = !!launch;
  sidebar.setDrawer(false);
  await leaveView(() => current(open));
  if (!start && session.id) {
    const detail = await call(server, { operation: 'session-config', session: session.id });
    current(open);
    session = { ...session, ...detail };
  }
  if (archivedList !== !!session.archived) {
    archivedList = !!session.archived;
    await refreshSessions(session.id);
    current(open);
  }
  const preparing = session.status === 'draft' && !start;
  // Keep the current layout until the draft and its message can appear together.
  if (preparing && session.id) {
    await preparation.open({ ...session, archived: !!session.archived, pinned: !!session.pinned, id: session.id, projectId: session.projectId ?? '' }, composer);
    current(open);
  }
  // Wait for the first turn before replacing the draft with the chat and its tabs.
  let started: StartedChat | undefined;
  if (session.preparation?.chat && launch && session.id) {
    const id = session.id;
    try {
      if (launch.kind === 'start') {
        started = await call(server, { operation: 'chat-start', session: id, revision: session.preparation.revision, message: launch.message });
      } else if (session.run) {
        started = await call(server, { operation: 'chat-send', session: id, latestRun: session.run.id, tool: launch.tool, model: launch.model, effort: launch.effort, permission: launch.permission, inputs: launch.inputs, config: launch.config, message: launch.message });
      }
    } catch (error) {
      current(open);
      if (launch.kind !== 'start') throw error;
      // A start that failed leaves the draft, and its form shows the reason.
      await openSession(session);
      if (preparation.visible) preparation.showError(error);
      else toasts.show(failed('start', session), errorMessage(error));
      return;
    }
    current(open);
    if (started) {
      session = { ...session, ...started };
      if (started.notice) startWarnings.set(id, started.notice);
    }
  }
  endReason = null;
  // A start, a new terminal, or a reconnect opens the same session again. The message
  // editor then keeps its draft, so the user can write while the terminal starts.
  if (!preparing && !composer.holds(session.id ?? '')) {
    await composer.select('');
    current(open);
  }
  messageNav.select('');
  // A start or a continue adds a terminal, so the list of the session is stale. Until the
  // new list arrives, the view shows no terminal selector and no tool.
  // The selector of a new terminal from a continue shows before the first fit, with the
  // label that the terminal gets.
  const number = launch?.kind === 'continue' ? Math.max(2, (selected?.id === session.id ? terminalPicker.all.length : 0) + 1) : 0;
  if (start || selected?.id !== session.id) terminalPicker.update([]);
  if (launch?.kind === 'continue') terminalPicker.reserve({ number, run: '', tool: launch.name, inputs: launch.inputs, status: 'running', started: '', ended: '' });
  selected = session;
  // The form of another draft does not stay with this session. Its Start terminal button
  // would start that draft.
  preparation.showOnly(session.id ?? '');
  terminalPicker.show(start ? '' : run);
  home.show(false);
  $('session-view').hidden = false;
  historySearch.select(searchPage(session, preparing));
  workspacePane.select(preparing ? '' : session.id ?? '');
  heading(sessionTitle(session) || (preparing ? 'Untitled draft' : 'Untitled session'));
  showWorkspace(session.workspace, session.worktree);
  replacePath(sessionURL(session.id ?? ''));
  $('terminal-pane').hidden = preparing;
  composer.setProject(session.projectId ?? '');
  if (preparing && session.id) {
    renderSessions();
    settleOpen(open);
    return;
  }
  $('status').hidden = false;
  statusBadge('Connecting');
  await preparation.close();
  current(open);
  if (session.preparation?.chat && session.id) {
    showChatSession(session.id, open, !!started);
    return;
  }
  // The row above the terminal holds the message bar of each session terminal. Show it
  // before the first fit, so that the size in the request is already the final size.
  messageNav.select(session.id ?? '');
  messageNav.window(terminalPicker.shown());
  // The first fit gives the size of the request. The on-screen keyboard must not make it
  // lower, so the fit waits until the keyboard goes away. leaveView took the focus from
  // the message editor, so the wait is usually short.
  await hideKeyboard();
  current(open);
  const view = makeTerminal();
  let request: StreamRequest;
  if (launch?.kind === 'start' && session.id && session.preparation) {
    request = { operation: 'session-start', session: session.id, revision: session.preparation.revision, size: size(view), ...(launch.message ? { message: launch.message } : {}) };
  } else if (launch?.kind === 'continue' && session.id && session.run) {
    request = { operation: 'session-continue', session: session.id, latestRun: session.run.id, tool: launch.tool, model: launch.model, effort: launch.effort, permission: launch.permission, inputs: launch.inputs, size: size(view), ...(launch.message ? { message: launch.message } : {}) };
  } else if (session.id) {
    request = { operation: 'session-resume', session: session.id, size: size(view), ...(run ? { run } : {}) };
  } else {
    throw new Error('No session was selected.');
  }
  renderSessions();
  connection = new SessionConnection(server, view, request, {
    size: () => size(view),
    ready() {
      view.options.disableStdin = !connection?.peer?.active || chatActive();
      messageNav.rendered();
      rowJump.rendered();
      showStatus();
      requestAnimationFrame(markInputViewed);
      requestFit();
      controls();
    },
    message(message) {
      if (!selected) return;
      switch (message.type) {
        case 'session':
          selected.id = message.session;
          historySearch.select(searchPage(selected, false));
          workspacePane.select(message.session);
          // A status message follows for a live terminal. A saved screen of the latest
          // terminal means that the session ended. A saved screen of an earlier terminal
          // does not change the status of the session.
          if (message.active) { if (!live(selected.status)) selected.status = 'running'; }
          else if (!terminalPicker.shownRun) selected.status = 'ended';
          statusBadge('Restoring');
          hint(!message.active && terminalPicker.shownRun ? earlierHint(terminalPicker.shown()) : '');
          terminalsLoad = loadTerminals(message.session, true);
          void chatView.refresh();
          view.options.disableStdin = true;
          replacePath(sessionURL(message.session));
          if (message.notice) {
            startWarnings.set(message.session, message.notice);
            showWorkspace(selected.workspace, selected.worktree);
          }
          refreshSessions();
          // The user can write in the message editor while the terminal starts, or move
          // between the results of Search. Then the focus stays there, so that the next
          // keys do not go to the terminal.
          if (!composer.focused && !historySearch.hasFocus() && !chatActive()) view.focus();
          break;
        case 'status':
          selected.status = message.status;
          markInputViewed();
          if (connection?.ready) showStatus();
          renderSessions();
          break;
        case 'startup':
          // The steps wait to type a value, such as the message. A stop sent no message.
          if (message.status === 'stopped') {
            startupHint(message.notice ?? '', 'error');
            composer.startupStopped();
          } else if (message.status === 'waiting' && message.notice) {
            startupHint(message.notice, 'info');
          } else {
            startupHint();
          }
          break;
        case 'exit':
          selected.status = 'ended';
          // The exit message names its run. This view can have an earlier run, or no run,
          // because the run of a new terminal starts after the view reads the session.
          if (message.run) selected.run = { id: message.run, status: message.status ?? '' };
          endReason = { run: message.run ?? '', text: exitReason(message.code, message.status) };
          view.options.disableStdin = true;
          showStatus();
          if (message.error) hint(`Process ended with an error: ${message.error}`, 'error');
          else hint();
          // The view now sets its own rows. The first fit applies at once, also when the
          // size does not change.
          requestFit();
          refreshSessions();
          void loadTerminals(selected.id ?? '');
          void chatView.refresh();
          if (selected.id) {
            const id = selected.id;
            void settleHandoff(id, loadHandoff(id));
          }
          break;
        case 'history-end': view.options.disableStdin = true; break;
      }
      controls();
    },
    disconnected(error, retrying) {
      view.options.disableStdin = true;
      statusBadge(retrying ? 'Reconnecting' : 'Disconnected');
      hint(`Connection lost: ${errorMessage(error).replace(/\.$/, '')}. Showing the last screen. Input is off until this view connects again.`, 'error');
      controls();
      refreshSessions();
    },
  });
  try { await connection.connect(); }
  catch (error) {
    // A later open closed this connection.
    current(open);
    if (start && session.id) {
      await openSession(session);
      // A start that failed leaves the draft, and its form shows the reason. Otherwise the
      // session has a terminal now, and an error toast shows the reason.
      if (preparation.visible) preparation.showError(error);
      else toasts.show(failed('start', session), errorMessage(error));
      return;
    }
    throw error;
  } finally {
    // A terminal that did not connect still shows the draft of its session.
    if (open === opens && selected?.id) settleOpen(open);
  }
}

// A chat session has no terminal. A start or a send starts a turn with a request that
// replies after the CLI started. The chat view reads the turns, and it and the status
// watch tell when a turn ends. See followChat.
function showChatSession(id: string, open: number, started: boolean): void {
  clearTerminal();
  terminalsLoad = loadTerminals(id, true);
  showStatus();
  renderSessions();
  if (started) void refreshSessions();
  controls();
  if (started) chatView.changed();
  else void chatView.refresh();
  settleOpen(open);
}

// Follow the status of the selected chat. A turn that another view started, and the end
// of a turn, show at once.
function followChat(running: boolean, fromRead = false): void {
  if (!chatActive() || !selected?.id || live(selected.status) === running) return;
  const id = selected.id;
  selected.status = running ? 'running' : 'ended';
  showStatus();
  if (!fromRead) chatView.changed();
  void loadTerminals(id);
  void refreshSessions();
  if (!running) void settleHandoff(id, loadHandoff(id));
  controls();
}

// Stop the live terminal or the running chat turn of the selected session. The request
// replies after the process ended.
async function stopSelected(run?: string): Promise<void> {
  const id = selected?.id;
  if (!server || !id) return;
  const { stopped } = await call(server, { operation: 'session-stop', session: id, ...(run && { run }) });
  // The status and the exit hint show a stop. The hint also shows a stop without effect.
  if (stopped && selected?.id === id) selected.status = 'ended';
  else if (!stopped) hint(run ? 'That turn already ended.' : 'The session has no live terminal. Nothing was stopped.', 'info');
  // A view of an earlier terminal gets no exit message. The refresh reads the stored
  // status of the stopped run.
  await refreshSessions();
  if (selected?.id !== id) return;
  if (stopped) showStatus();
  await loadTerminals(id);
  // The status is ended now, so the status watch does not report the end of a chat
  // turn. Read the handoff offer here and show the tool button for the next turn.
  // A turn that ended just before the stop also needs this, so stopped does not matter.
  if (selected?.id === id && chatActive() && !live(selected.status)) {
    chatView.changed();
    controls();
    await settleHandoff(id, loadHandoff(id));
  }
}

// A chat session shows no terminal.
function clearTerminal(): void {
  terminal?.dispose();
  terminal = null;
  $('terminal').replaceChildren();
}

// Load the draft of the session into the message editor, unless the editor has it.
async function loadDraft(id: string, project: string | undefined): Promise<void> {
  if (composer.holds(id)) return;
  await composer.select(id, undefined, undefined, project);
  if (handoff?.session === id) composer.handoff(id, handoff.info.prompt);
}

// A missing handoff only hides the button. It does not block the session view.
async function loadHandoff(id: string): Promise<void> {
  if (!server) return;
  try {
    const info = await call(server, { operation: 'session-handoff', session: id });
    if (selected?.id === id) {
      handoff = { session: id, info };
      composer.handoff(id, info.prompt);
      chatView.redraw();
    }
  } catch { if (handoff?.session === id) handoff = null; }
  controls();
}

// Put the handoff prompt at the top of the message when the server offers it: after the
// latest terminal ended, and in the draft of a fork. The user sends it.
// The view sends the revision that it shows. The server then saves the block only when
// no view changed the draft after that revision, so a later edit or removal wins.
async function offerHandoff(id: string): Promise<void> {
  const revision = composer.shownRevision;
  if (!server || selected?.id !== id || handoff?.session !== id || !handoff.info.offer || !composer.holds(id) || revision === undefined) return;
  try {
    const state = await call(server, { operation: 'composer-handoff', session: id, revision });
    if (composer.holds(id)) composer.pushed(state);
  } catch (error) {
    if (composer.holds(id)) composer.problem(errorMessage(error));
  }
}

// Load the handoff prompt and apply its offer. The start of a new terminal or of a fork
// waits for this, so that it does not go out without the offered prompt.
async function settleHandoff(id: string, load: Promise<void>): Promise<void> {
  composer.holdStart(true);
  try {
    await load;
    await offerHandoff(id);
  } finally {
    composer.holdStart(false);
  }
}

// The open whose session message read the terminal list last, and the open for which
// the view has a list from a read after that session message. See loadTerminals.
let openRead = 0, listed = 0;

// Only the newest request updates the list. A failed read keeps the list that the view
// has, so the selector and the buttons of the Messages view stay. A view without a list
// shows no selector.
//
// opening marks the read for the session message of an open. The server chose the
// terminal of an empty run before that read, so the read has that terminal. Each later
// read keeps the shown terminal: a view of the saved screen of the latest terminal first
// names that terminal by its run. When another view started a newer terminal, the view
// then shows its terminal as an earlier terminal. A read that started before the session
// message can lack the shown terminal, so it does not count for this rule.
async function loadTerminals(id: string, opening = false): Promise<void> {
  if (!server || !id) return;
  const generation = ++terminalsGeneration;
  const open = opens;
  if (opening) openRead = open;
  const fresh = openRead === open;
  let terminals: TerminalInfo[] | null = null;
  try { terminals = await call(server, { operation: 'session-terminals', session: id }); } catch { /* Keep the known list. */ }
  if (generation !== terminalsGeneration || selected?.id !== id) return;
  loadingChatInputs = '';
  const shown = terminalPicker.shown();
  // A chat has no earlier-terminal view. When another view started a turn, this view
  // opens the session again, so that it shows the new turn.
  const newer = !!terminals?.length && terminals[terminals.length - 1]!.run !== shown?.run;
  if (chatActive() && newer && listed === opens && shown?.run && connection?.ready && !connection.peer?.active && selected) {
    const session = selected;
    void action(async () => { await openSession(session); }, failed('show the chat of', session));
    return;
  }
  if (listed === opens && !terminalPicker.shownRun && shown?.run && connection?.ready && !connection.peer?.active) terminalPicker.show(shown.run);
  terminalPicker.update(terminals ?? [...terminalPicker.all]);
  if (terminals && fresh && open === opens) listed = open;
  messageNav.window(terminalPicker.shown());
  // The Messages view names the terminal of each message, and the Search view names the
  // terminal of each result.
  sentHistory.mark();
  historySearch.mark();
  if (terminalPicker.shownRun && connection?.ready) hint(earlierHint(terminalPicker.shown()));
  // The tool on the workspace line comes from the shown terminal.
  if (selected && !preparation.visible) showWorkspace(selected.workspace, selected.worktree);
  controls();
}

// The tool button opens the same options for a new terminal and the next chat turn.
const continueModels = new ModelPicker('continue', { server: () => server, changed: previewContinue });
// Reuse the choices and input values when the user selects the latest tool.
let continueLast: { tool: string | undefined; choices: ProfileChoices | undefined; inputs: InputValues | undefined } = { tool: undefined, choices: undefined, inputs: undefined };
// The view loads the tool options again when the session or latest run changes.
// During a start, hide the options before the first fit so the request uses the
// terminal size after the start.
let continueKey = '', continueReady = false, continueLoadProblem = '', continueStarting = false;
const continueProfiles = new ProfileRow('continue', {
  apply: profile => {
    continueModels.set(continueTool()?.type ?? '', profile.model, profile.effort, profile.permission);
    previewContinue();
  },
  manage: tool => {
    if (selected?.id) void showSettings(() => settingsView.revealProfiles(tool.id));
  },
});

// The tool menu holds the value of the selected card.
const continueCards = new ToolCards('continue', id => {
  $('continue-tool').value = id;
  selectContinueTool();
});
let continueShellOn = false;

// True when the next turn of the chat resumes the native session, which is only with the
// tool that the server names. Such a turn writes no handoff folder.
function chatResumes(): boolean {
  const resume = handoff?.session === selected?.id ? handoff?.info.resume : undefined;
  return chatActive() && continueReady && !!resume && $('continue-tool').value === resume;
}

// The tool belongs to this view. Keep the shared handoff until the user removes it.
function chatToolChanged(): void {
  const id = selected?.id ?? '';
  if (!chatActive() || !continueReady || handoff?.session !== id || !composer.holds(id)) return;
  if (!chatResumes() && !composer.hasHandoff) {
    void action(() => composer.saveChatHandoff(), 'Could not add the handoff prompt.');
  }
}

// A chat turn that resumes writes no handoff folder, so its message must not have the
// handoff prompt.
function chatToolProblem(): string {
  return continueReady && chatActive() && !continueTool() ? 'No tool with a chat mode is on. Turn one on in Settings.' : '';
}

function chatHandoffProblem(): string {
  if (!chatResumes() || !composer.hasHandoff) return '';
  return `${continueTool()?.name ?? 'This tool'} can resume this chat. Choose another tool for the handoff or remove the prompt.`;
}

// The selected tool. Shell has no tool.
function continueTool(): Tool | undefined {
  return continueTools.find(tool => tool.id === $('continue-tool').value);
}

// A newly selected tool brings the choices and the input values of the latest terminal
// when that terminal used the tool. Another tool brings the choices of its default
// profile, as in a draft.
function selectContinueTool(): void {
  const tool = continueTool();
  syncAgent();
  const latest = $('continue-tool').value === continueLast.tool;
  const choices = latest && continueLast.choices ? continueLast.choices : defaultProfileChoices(tool);
  continueModels.set(tool?.type ?? '', choices.model, choices.effort, choices.permission);
  continueInputs.set(getPlugin(tool?.type ?? '')?.inputs, latest ? continueLast.inputs : undefined);
  previewContinue();
  controls();
}

// After a plugin change, the view reads the tools again. It keeps the selected tool and
// its pending model, effort, and permission mode, and it shows the current command of
// the tool. A tool that is no longer a choice gives way to the default tool.
function refreshContinueTools(settings: Settings): void {
  const menu = $('continue-tool') as HTMLSelectElement;
  const chosen = menu.value;
  const tools = modeTools(settings.tools, chatActive()), shellOn = !settings.shellOff && !chatActive();
  fillToolMenu(menu, tools, shellOn);
  continueShellOn = shellOn;
  continueTools = tools.filter(tool => tool.enabled);
  const choices = toolChoices(tools, shellOn).filter(choice => choice.id);
  const kept = defaultContinueTool(choices, [chosen, settings.defaultTool], shellOn);
  menu.value = kept;
  if (kept !== chosen) {
    toolOptions.reset();
    return selectContinueTool();
  }
  continueInputs.set(getPlugin(continueTool()?.type ?? '')?.inputs, continueInputs.values);
  previewContinue();
  controls();
}

function showContinueCards(): void {
  const cards = toolCardChoices(continueTools, continueShellOn);
  continueCards.show(cards, $('continue-tool').value, continueModels.cardChoices);
}

// Update the command preview, the matching profile, and the tool button.
function previewContinue(): void {
  const tool = continueTool(), type = tool?.type ?? '';
  showContinueCards();
  continueProfiles.show(tool, continueModels.options);
  showEditorControls();
  const base = tool?.command ?? '';
  showCommand($('continue-command'), base);
  if (!type) {
    continuePreviewReq.cancel();
    setContinuePreviewProblem('');
    return;
  }
  continuePreviewReq.request(
    server,
    { toolType: type, base, ...(chatActive() ? { chat: true } : {}), ...continueModels.options, inputs: continueInputs.values },
    preview => {
      showCommand($('continue-command'), preview.command);
      setContinuePreviewProblem(preview.error ?? '');
    },
  );
}

// A command preview error, such as a model the plugin no longer accepts, blocks the start.
let continuePreviewProblem = '';

function setContinuePreviewProblem(problem: string): void {
  continuePreviewProblem = problem;
  controls();
}

// Compare the current choices with the last load to preserve edits across a restart.
let continueLoaded = '';
const continueValues = () => JSON.stringify([$('continue-tool').value, continueModels.options, continueInputs.values, continueModels.config]);

function continueChanged(): boolean {
  return continueShown() && continueReady && continueValues() !== continueLoaded;
}

// Only the latest ended terminal of an unarchived session offers a new start.
function continueShown(): boolean {
  return !!selected?.id && continueAction(selected, !!connection?.peer?.active, terminalPicker.shownRun).visible;
}

// The reason a new terminal cannot start now, or empty.
function continueProblem(): string {
  if (restarted) return restartedMessage;
  return continueAction(selected, !!connection?.peer?.active, terminalPicker.shownRun).problem || continueLoadProblem || continuePreviewProblem || chatToolProblem();
}

const toolOptions = new ToolOptions(changed => {
  placeToolWarnings();
  if (changed) chatToolChanged();
  controls();
});

function openToolOptions(): void {
  if (busy || !continueReady || !continueShown()) return;
  toolOptions.show();
  showContinueProblem();
}

// Show problems above the editor or inside the pop-up editor on a phone.
function placeToolWarnings(): void {
  const dialog = $('chat-options');
  if (dialog.open) return;
  const bar = $('continue-bar');
  if ($('session-view').classList.contains('editor-open')) $('composer-close').after(bar);
  else dialog.before(bar);
}

function renderContinueBar(): void {
  const shown = continueShown();
  if (chatChangeable !== shown) {
    chatChangeable = shown;
    if (chatActive()) chatView.redraw();
  }
  $('continue-bar').hidden = !shown || continueStarting;
  if (!shown || continueStarting) {
    toolOptions.reset();
    if (!continueStarting) continueKey = '';
    return;
  }
  const key = `${selected?.id}:${selected?.run?.id ?? ''}`;
  if (continueKey !== key) void loadContinue();
  showContinueProblem();
}

function showContinueProblem(): void {
  const missing = continueReady && !$('chat-options').open && continueInputs.missing;
  const conflict = chatHandoffProblem();
  const show = !!conflict && continueShown() && !$('chat-options').open;
  $('chat-conflict').hidden = !show;
  $('handoff-reason').textContent = show ? conflict : '';
  $('handoff-choose').disabled = busy;
  $('handoff-remove').disabled = busy || !!composer.insertBlocked();
  const problem = continueProblem() || (!conflict && missing ? 'Open the tool options and fill in the required fields.' : '');
  $('continue-error').textContent = problem;
  $('continue-error').hidden = !problem;
}

// The start of the new terminal passes the message in the startup command of a tool
// that takes one. Otherwise the message stays in the editor.
function continueDelivery(): 'argument' | 'manual' {
  return continueTool()?.firstMessage ?? 'manual';
}

// Read the tools and the latest terminal of the selected session.
async function loadContinue(): Promise<void> {
  if (!server || !selected?.id) return;
  const id = selected.id, key = `${id}:${selected.run?.id ?? ''}`;
  continueKey = key;
  continueReady = false;
  toolOptions.reset();
  continueLoadProblem = continuePreviewProblem = '';
  try {
    const [settings, terminals] = await Promise.all([
      call(server, { operation: 'settings-get' }),
      call(server, { operation: 'session-terminals', session: id }),
      loadPlugins(server),
    ]);
    if (continueKey !== key || selected?.id !== id) return;
    updateToolSettings(settings);
    // A tool that is off is not a choice for a new terminal.
    // A chat offers only the tools with chat, and no Shell.
    const tools = modeTools(settings.tools, chatActive()), shellOn = !settings.shellOff && !chatActive();
    fillToolMenu($('continue-tool') as HTMLSelectElement, tools, shellOn);
    continueShellOn = shellOn;
    continueTools = tools.filter(tool => tool.enabled);
    const choices = toolChoices(tools, shellOn).filter(choice => choice.id);
    const latest = terminals[terminals.length - 1];
    continueLast = { tool: latest?.toolId, choices: latest?.choices, inputs: latest?.inputs };
    $('continue-tool').value = defaultContinueTool(choices, [latest?.toolId, selected.preparation?.toolId, settings.defaultTool], shellOn);
    selectContinueTool();
    continueLoaded = continueValues();
    $('continue-warning').hidden = selected.run?.status !== 'interrupted';
    continueReady = true;
  } catch (error) {
    if (continueKey === key) continueLoadProblem = `Cannot read the tools for ${chatActive() ? 'the next turn' : 'a new terminal'}. ${errorMessage(error)}`;
  }
  controls();
}

// Start the new terminal with the selected options. message names the draft revision
// that the startup command passes to the agent, or zero.
async function startContinue(message: number): Promise<void> {
  if (toolOptions.active || !selected?.id || !continueShown() || !continueReady || continueProblem() || chatHandoffProblem() || continueInputs.missing) return;
  const tool = $('continue-tool').value;
  const name = continueTool()?.name ?? 'Shell';
  const { model, effort, permission } = continueModels.options;
  continueStarting = true;
  controls();
  try {
    await openSession(selected, { kind: 'continue', tool, name, model, effort, permission, inputs: continueInputs.values, config: continueModels.config, message });
  } finally {
    continueStarting = false;
    controls();
  }
}

function addContextPrompt(session: string, kind: 'Search' | 'Operation'): void {
  if (selected?.id !== session || !composer.holds(session)) return;
  const draft = selected.status === 'draft';
  if (draft && !preparation.writing) return;
  const selectChat = draft && kind === 'Search';
  if (selectChat && !preparation.chatAvailable) {
    composer.problem('Turn on a tool with a chat mode in Settings to use Smart search.');
    return;
  }
  const problem = kind === 'Search' ? composer.addSearch() : composer.addOperation();
  if (problem) { composer.problem(problem); return; }
  if (selectChat) preparation.selectChat();
  composer.focus();
}

// Safari opens the keyboard only during the tap. Keep any text typed while
// the server creates the draft separate from the previous session's message.
async function newDraft(project: Project, search = false): Promise<void> {
  if (!server) return;
  sidebar.setDrawer(false);
  const entry = $('draft-entry');
  entry.hidden = false;
  entry.focus({ preventScroll: true });
  try {
    await leaveView();
    const session = await call(server, { operation: 'project-draft', project: project.id });
    archivedList = false;
    collapsedProjects.delete(project.id);
    await openSession({ ...session, status: 'draft' });
    if (entry.value) {
      if (!composer.holds(session.id)) throw new Error('The new draft is unavailable.');
      const problem = composer.insert(entry.value);
      if (problem) throw new Error(problem);
    } else if (document.activeElement === entry) composer.focus();
    if (search) addContextPrompt(session.id, 'Search');
  } catch (error) {
    if (!entry.value) throw error;
    dialogs.show({ kind: 'unsaved-message', project: project.name, text: entry.value }, errorMessage(error));
  } finally {
    entry.value = '';
    entry.hidden = true;
  }
  await refreshSessions();
}

// Create a sub-session draft in the family of a session and open it.
async function showSubLaunch(parent: string): Promise<void> {
  if (!server) return;
  await leaveView();
  const session = await call(server, { operation: 'project-draft', parent });
  archivedList = false;
  await openSession({ ...session, status: 'draft' });
  await refreshSessions();
  // The family can be in Pinned.
  revealFamily(session.id);
}

// Create the draft of a fork of a session and open it. The fork is a top-level session
// in the project of its source.
async function showFork(source: string): Promise<void> {
  if (!server) return;
  await leaveView();
  const session = await call(server, { operation: 'session-fork', session: source });
  archivedList = false;
  collapsedProjects.delete(session.projectId);
  await openSession({ ...session, status: 'draft' });
  await refreshSessions();
}

async function showHome(): Promise<void> {
  await leaveView();
  await preparation.close();
  await composer.select('');
  selected = null;
  historySearch.select({});
  workspacePane.select('');
  terminalPicker.update([]); terminalPicker.show('');
  messageNav.detach();
  terminal?.dispose(); terminal = null;
  $('session-view').hidden = true;
  home.show(true);
  heading('Home', 'bbflow');
  showWorkspace('');
  $('status').hidden = true;
  replacePath(homePath);
  renderSessions();
  sidebar.setDrawer(false);
}

function showSettings(reveal?: () => void): Promise<void> {
  // Remember the focused control before action disables the workspace controls.
  const previous = document.activeElement;
  return action(async () => {
    closeEditor();
    await preparation.flush();
    await composer.flush();
    sidebar.setDrawer(false);
    await settingsView.open(previous);
    replacePath(settingsPath);
    reveal?.();
  }, 'Could not open Settings.');
}

// The page of the Search view: the session, and the project of the session or the draft.
function searchPage(session: SessionView, preparing: boolean): SearchPage {
  const project = projects.find(item => item.id === session.projectId);
  return { ...(!preparing && session.id ? { session: session.id, chat: !!session.preparation?.chat } : {}), ...(project ? { project: project.id, projectName: project.name } : {}) };
}

// Open Text search from the project menu. The drawer of the mobile layout
// closes, so that the Search view shows.
function searchProject(project: string, name: string): void {
  historySearch.searchProject(project, name);
  workspacePane.show('search');
  sidebar.setDrawer(false);
  if (matchMedia('(pointer: fine)').matches) historySearch.focus();
}

function showProject(project: Project | null = null) {
  dialogs.show({ kind: 'project', project, save(name, workspace) {
    void action(async () => {
      if (!server) return;
      try {
        if (project) {
          await call(server, { operation: 'project-edit', project: project.id,
            ...(name !== project.name && { name }), ...(workspace !== project.workspace && { workspace }) });
        } else {
          await call(server, { operation: 'project-add', name, workspace });
          // The archived list shows only groups with archived sessions. Show the new project.
          archivedList = false;
        }
        $('project-dialog').close();
        await refreshSessions();
      } catch (error) {
        dialogs.error(errorMessage(error));
      }
    }, 'Could not save the project.').then(() => {
      if (project && !$('project-dialog').open) refocusSidebar(`project-menu:${project.id}`);
    });
  } });
}

// Copy the folder of a project. The ⋯ button of the project then shows a confirmation.
async function copyFolder(project: Project): Promise<void> {
  try {
    await navigator.clipboard.writeText(project.workspace);
    rowMenus.confirm(`project-menu:${project.id}`, 'Folder path copied');
  } catch (error) { toasts.show(`Could not copy the folder path of ${project.name}.`, errorMessage(error)); }
}

// Ask before the removal of a project. keyboard is true when the user chose Remove
// project with the keyboard.
function showRemoveProject(project: Project, keyboard: boolean): void {
  dialogs.show({ kind: 'remove-project', project, save() {
    void action(async () => {
      if (!server) return;
      try {
        // A save of the launch choices that ends after the removal would bring back the
        // old project of the selected draft.
        await preparation.flush();
        await call(server, { operation: 'project-remove', project: project.id });
      } catch (error) {
        dialogs.error(errorMessage(error));
        return;
      }
      $('remove-project-dialog').close();
      // The selected session leaves the project but keeps its view. The sidebar drawer stays open.
      if (selected?.projectId === project.id) selected.projectId = '';
      await refreshSessions();
    }, `Could not remove ${project.name}.`).then(() => {
      // The ⋯ button of the project is gone. A keyboard user continues from the Projects menu.
      if (keyboard && !$('remove-project-dialog').open) refocusSidebar(`project-menu:${project.id}`);
    });
  } });
}

// A busy action disables the sidebar buttons, so a closed dialog cannot return the focus
// to the button that opened it. Give the focus to the sidebar button with this key, or to
// the list heading when that button is gone. A move can put the button out of the
// visible part of the list, so the list scrolls to it.
function refocusSidebar(key: string): void {
  if (document.activeElement && document.activeElement !== document.body) return;
  focusSidebar(key, true);
  if (!document.activeElement || document.activeElement === document.body) focusListHeading();
}

// The group key of a project in the session list. A session without a saved project is
// in the Standalone group.
function groupKey(projectId = ''): string {
  return projects.some(project => project.id === projectId) ? projectId : '';
}

type ArchiveTarget = { id: string; parentId?: string; projectId?: string; title: string; autoTitle?: string; status?: string };

// The server rejects a family archive when the sub-sessions changed after the check.
const familyChanged = 'sub-sessions of this family changed';

// Read a top-level session and its sub-sessions that are not archived, with their current
// status. For a sub-session, read only that session. Include the groups that
// span projects because a family can be pinned or missing its project.
async function readFamily(session: ArchiveTarget): Promise<SessionInfo[]> {
  if (!server) return [];
  const groups = [...new Set([pinnedGroup, groupKey(session.projectId), ''])];
  const page = await call(server, { operation: 'session-list', groups, limit: 1, session: session.id });
  return page.sessions.filter(item => (item.id === session.id || item.parentId === session.id) && !item.archived);
}

// Read the sub-sessions of a top-level session that are not archived.
async function familyChildren(session: ArchiveTarget): Promise<SessionInfo[]> {
  return (await readFamily(session)).filter(item => item.parentId === session.id);
}

// Send a stop from the sidebar. members holds the sessions to stop. A family stop sends
// them, so a member that starts later continues.
async function sendStop(session: SessionInfo, family: boolean, members: string[]): Promise<void> {
  if (!server) return;
  await call(server, { operation: 'session-stop', session: session.id, ...(family ? { members } : {}) });
}

// Show the result of a stop from the sidebar. The list shows the ended statuses. A view of
// the live terminal gets the exit message. A view of an earlier terminal reads the stored
// status of the stopped run.
async function showStopped(members: string[]): Promise<void> {
  await refreshSessions();
  if (selected?.id && members.includes(selected.id)) await loadTerminals(selected.id);
}

// Stop from the sidebar. Stop session stops the session of the row. Stop family stops the
// members with a live terminal. A dialog asks first only while a session to stop is
// running or a member creates its worktree, because the view may not show them. The
// dialog marks the running sessions, and it names the members that cannot stop yet.
// Otherwise the stop runs at once. When no session to stop has a live terminal now, the
// list refresh shows that, and nothing stops.
async function requestStop(session: SessionInfo, family: boolean, keyboard: boolean): Promise<void> {
  // The read has no session that another view archived, so that session has nothing to
  // stop.
  const read = await readFamily(session);
  const current = read.find(member => member.id === session.id);
  const { stop, starting } = stopMembers(family ? read : current ? [current] : []);
  if (!stop.length) {
    await refreshSessions();
    return;
  }
  const members = stop.map(member => member.id);
  if (!stopAsks(stop, starting)) {
    try {
      await sendStop(session, family, members);
    } catch (error) {
      // The sessions that stopped show in the list. The action shows the error in a toast.
      await refreshSessions();
      throw error;
    }
    await showStopped(members);
    return;
  }
  // On cancel, return focus to the menu. A submit waits for the list refresh first.
  $('stop-dialog').onclose = () => {
    if (!busy && keyboard) refocusSidebar(`menu:${session.id}`);
  };
  dialogs.show({ kind: 'stop', text: stopText(current ?? session, stop, starting, family), save() {
    void action(async () => {
      if (!server) return;
      try {
        await sendStop(session, family, members);
      } catch (error) {
        // The sessions that stopped show in the list. An open dialog shows the error and
        // stays open for a retry. After a close by the browser, a toast shows the error.
        const open = $('stop-dialog').open;
        if (open) dialogs.error(errorMessage(error));
        await refreshSessions();
        if (open) return;
        $('stop-dialog').onclose = null;
        throw error;
      }
      $('stop-dialog').onclose = null;
      $('stop-dialog').close();
      await showStopped(members);
    }, failed(family ? 'stop the family of' : 'stop', session)).then(() => {
      if (keyboard && !$('stop-dialog').open) refocusSidebar(`menu:${session.id}`);
    });
  } });
}

// Run a stop item of a row menu. The busy action disables the ⋯ button, so the focus of a
// keyboard user returns to it here when no dialog opens. The close of the dialog returns
// it after a cancel.
async function stopFromList(session: SessionInfo, family: boolean, keyboard: boolean): Promise<void> {
  await action(() => requestStop(session, family, keyboard), failed(family ? 'stop the family of' : 'stop', session));
  if (keyboard && !$('stop-dialog').open) refocusSidebar(`menu:${session.id}`);
}

// Send only the members that the user saw. Another view can change the family.
function showArchive(session: ArchiveTarget, children: SessionInfo[], changed = false): void {
  const warning = 'The sub-sessions of this family changed. Check the list again.';
  dialogs.show({ kind: 'archive', session, members: children, save(members) {
    void action(async () => {
      try {
        await setArchived(session.id, true, members.length > 0, members);
        $('archive-dialog').close();
      } catch (error) {
        const message = errorMessage(error);
        if (message.includes(familyChanged)) {
          const current = await familyChildren(session);
          if ($('archive-dialog').open) showArchive(session, current, true);
        } else dialogs.error(message);
      }
    }, failed('archive', session));
  } }, changed ? warning : '');
}

// Archive or restore a session. Archive of a top-level session with sub-sessions asks
// first, because it archives the whole family. Each archive sends the sub-sessions that
// the user saw, also an empty list. The server archives nothing if another view added a
// sub-session. The dialog then shows the current members.
async function requestArchive(session: ArchiveTarget, archived: boolean): Promise<void> {
  if (!server) return;
  if (!archived) {
    await setArchived(session.id, false);
    return;
  }
  const children = session.parentId ? [] : await familyChildren(session);
  if (children.length) {
    showArchive(session, children);
    return;
  }
  try {
    await setArchived(session.id, true, false, []);
    return;
  } catch (error) {
    if (!errorMessage(error).includes(familyChanged)) throw error;
  }
  const now = await familyChildren(session);
  if (!now.length) throw new Error('The sub-sessions of this family changed. Try the archive again.');
  showArchive(session, now, true);
}

// Archive or restore a session. The selected session first saves its launch choices and
// message editor. Its view then closes, or opens in the normal list after a restore.
async function setArchived(id: string, archived: boolean, family = false, members?: string[]): Promise<void> {
  if (!server) return;
  // The archive of a family also archives a selected sub-session of that family.
  const current = selected?.id === id || (family && archived && !!selected?.parentId && selected.parentId === id) ? selected : null;
  if (current) {
    await preparation.flush();
    await composer.flush();
  }
  await call(server, { operation: 'session-archive', session: id, archived, ...(members ? { members } : {}) });
  if (current) {
    current.archived = archived;
    // Archive removes the pin.
    if (archived) current.pinned = false;
    if (archived) await showHome();
    else {
      archivedList = false;
      await openSession(current);
    }
  }
  await refreshSessions();
  // A restored session opens in the normal list. Its family can be in Pinned.
  if (current?.id && !archived) {
    revealFamily(current.id);
    $('sessions').querySelector('.session-item.selected')?.scrollIntoView({ block: 'nearest' });
  }
}

async function initialize() {
  systemDark.addEventListener('change', updateTerminalTheme);
  controls();
  $('archive-session').onclick = () => action(async () => {
    if (selected?.id) await requestArchive({ ...selected, id: selected.id }, !selected.archived);
  }, failed(selected?.archived ? 'restore' : 'archive', selected));
  $('pin-session').onclick = () => action(async () => {
    if (selected?.id) await setPinned({ ...selected, id: selected.id }, !selected.pinned);
  }, failed(selected?.pinned ? 'unpin' : 'pin', selected));
  // Escape is Cancel. The dialog stays open while a stop runs, so its result shows there.
  // A browser can still close it, for example after a second Escape.
  $('stop-dialog').oncancel = event => { if (busy) event.preventDefault(); };
  $('page-bar-reload').onclick = () => location.reload();
  // A click shows the start warning on devices without hover. A focus loss hides it.
  $('workspace-warning').onclick = () => $('workspace-warning').classList.toggle('tip-open');
  $('workspace-warning').onblur = () => $('workspace-warning').classList.remove('tip-open');
  $('new-sub-session').onclick = () => action(async () => {
    if (selected?.id) await showSubLaunch(selected.id);
  }, failed('add a sub-session to', selected));
  $('fork-session').onclick = () => action(async () => {
    if (selected?.id) await showFork(selected.id);
  }, failed('fork', selected));
  $('archives-open').onclick = () => showSessionList(!archivedList);
  $('sessions-open').onclick = () => showSessionList(false);
  $('home-link').onclick = event => {
    // Keep a plain click in this page so drafts save. Let modified clicks open a new tab.
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    void action(showHome, 'Could not open Home.');
  };
  // Keep the focus in the workspace until Settings opens.
  $('settings-open').onmousedown = event => { if (event.button === 0) event.preventDefault(); };
  $('settings-open').onclick = () => showSettings(updatePanel.attention ? () => updatePanel.reveal() : undefined);
  $('usage-open').onclick = () => action(() => usageDialog.open(), 'Could not open Usage.');
  $('settings-close').onclick = () => settingsView.leaveEditor(() => {
    settingsView.close();
    replacePath(selected?.id ? sessionURL(selected.id) : homePath);
  });
  $('remove-worktree').onclick = () => action(async () => {
    if (!server || !selected?.id) return;
    await call(server, { operation: 'worktree-remove', session: selected.id });
    await refreshSessions();
  }, failed('remove the worktree of', selected));
  window.addEventListener('beforeunload', event => {
    if ($('draft-entry').value || dialogs.hasUnsavedMessage) event.preventDefault();
  });
  $('rename-session').onclick = () => {
    // An empty title restores the derived title.
    dialogs.show({ kind: 'rename', name: selected?.title ?? '', placeholder: selected?.autoTitle || 'Untitled session', save(name) {
      action(async () => {
        if (!server || !selected?.id) return;
        try {
          await call(server, { operation: 'session-rename', session: selected.id, name });
          selected.title = name.trim();
          $('rename-dialog').close();
          await refreshSessions();
        } catch (error) {
          dialogs.error(errorMessage(error));
        }
      }, failed('rename', selected));
    } });
  };
  $('copy-session-id').onclick = () => action(async () => {
    if (!selected?.id) return;
    await navigator.clipboard.writeText(selected.id);
    sessionMenu.confirm('Session ID copied');
  }, failed('copy the session ID of', selected));
  $('copy-workspace-path').onclick = () => action(async () => {
    if (!selected?.workspace) return;
    await navigator.clipboard.writeText(selected.workspace);
    sessionMenu.confirm('Workspace path copied');
  }, failed('copy the workspace path of', selected));
  // Command+Shift+F or Ctrl+Shift+F shows the Search view and moves the focus to its
  // search field.
  window.addEventListener('keydown', event => {
    if ((!event.metaKey && !event.ctrlKey) || !event.shiftKey || event.altKey || event.key.toLowerCase() !== 'f') return;
    if (document.querySelector('dialog[open]')) return;
    event.preventDefault();
    event.stopPropagation();
    if (event.repeat) return;
    workspacePane.show('search');
    historySearch.focus();
  }, true);
  $('reconnect').onclick = () => action(async () => { if (selected) await openSession(selected); }, failed('reconnect to', selected), true);
  $('search-prompt-open').onclick = () => {
    if (selected?.id) addContextPrompt(selected.id, 'Search');
  };
  $('operation-prompt-open').onclick = () => {
    if (selected?.id) addContextPrompt(selected.id, 'Operation');
  };
  $('handoff-open').onclick = () => action(async () => {
    if (!selected?.id) return;
    await loadHandoff(selected.id);
    if (handoff?.session !== selected.id || !handoff.info.available) {
      composer.problem('The handoff folder of this session is not available. Continue in a new terminal to write it again.');
      return;
    }
    const problem = composer.addHandoff();
    if (problem) composer.problem(problem);
    else composer.focus();
  }, failed('add the handoff prompt of', selected));
  $('handoff-choose').onclick = openToolOptions;
  $('handoff-remove').onclick = () => {
    if (chatHandoffProblem()) composer.removePrompt('Handoff');
  };
  $('chat-choices').onclick = openToolOptions;
  $('continue-tool').onchange = selectContinueTool;
  $('fit-terminal').onclick = () => { void fitToView(); };
  $('chat-stop').onclick = () => {
    const run = chatView.current?.run;
    if (run) void action(() => stopSelected(run), 'Could not stop the turn.');
  };
  $('stop-session').onclick = () => action(async () => {
    if (terminalPicker.shownRun) return;
    await stopSelected();
  }, failed('stop', selected));
  new ResizeObserver(() => requestFit(true)).observe($('terminal'));
  stopGlide = touchScroll($('terminal'), () => terminal);
  wheelScroll($('terminal'));
  // Check focus on entry. After a click, Space can also make :focus-visible match.
  for (const view of [$('chat-view'), element('preview-body', HTMLElement)]) {
    let focused = false;
    view.addEventListener('focus', () => {
      if (focused) return;
      focused = true;
      view.classList.toggle('keyboard-focus', view.matches(':focus-visible'));
    });
    view.addEventListener('pointerdown', () => view.classList.remove('keyboard-focus'));
    const clearIfInactive = () => {
      if (document.activeElement === view) return;
      focused = false;
      view.classList.remove('keyboard-focus');
    };
    // A tab switch can blur the view before focus moves in the background.
    view.addEventListener('blur', clearIfInactive);
    window.addEventListener('focus', clearIfInactive);
  }
  followKeyboard();
  window.addEventListener('pagehide', () => connection?.close());
  try {
    const info = await getServerInfo();
    if (info.protocol !== VERSION) throw new Error('Unsupported server protocol. Rebuild and restart bbflow.');
    server = info;
    $('instance-dir').textContent = server.dataDir;
    await loadPlugins(info).catch(() => {});
    const route = parseRoute(location.pathname);
    await refreshSessions(route.page === 'session' ? route.id : undefined);
    void call(info, { operation: 'settings-get' }).then(updateToolSettings, () => {});
    watchStatuses(info);
    window.addEventListener('focus', markInputViewed);
    document.addEventListener('visibilitychange', markInputViewed);
    document.addEventListener('close', markInputViewed, true);
    void composerMenu.refresh();
    if (route.page === 'settings') await showSettings();
    else if (route.page === 'session') await action(() => openSession(sessions.find(s => s.id === route.id) || { id: route.id, title: 'Session', workspace: '', status: 'unknown' }), 'Could not open the session of this address.', true);
    setInterval(() => {
      if (document.hidden || busy) return;
      refreshSessions();
      // A new terminal has no run until its process starts. Read the list again until then.
      if (selected?.id && terminalPicker.starting()) void loadTerminals(selected.id);
    }, 5000);
  } catch (error) {
    server = null;
    showConnection(false);
    sessionList.clear();
    listProblem(`Cannot connect to the bbflow server. ${errorMessage(error)}`);
  }
  // A session or Settings that did not open leaves Home. Home also shows a failed
  // connection, because the sidebar can be closed.
  if (!selected && !home.visible) home.show(true);
  controls();
}

window.addEventListener('DOMContentLoaded', initialize);
