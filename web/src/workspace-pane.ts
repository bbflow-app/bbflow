import type { DiffPane } from './diff-pane.js';
import type { SideTerminal } from './side-terminal.js';
import { dragDivider } from './divider-drag.js';
import { element } from './dom.js';

export type PaneView = 'search' | 'messages' | 'changes' | 'files' | 'terminal';
type SwitchView = Exclude<PaneView, 'search'>;

const views: PaneView[] = ['search', 'messages', 'changes', 'files', 'terminal'];
const switchViews: SwitchView[] = ['messages', 'changes', 'files', 'terminal'];
// The names of the views in the labels of their icons.
const names: Record<PaneView, string> = { search: 'Search history', messages: 'messages', changes: 'changes', files: 'files', terminal: 'terminal' };

// The Search view finds rows that the terminals showed. A click on its icon can move the
// focus to its search field.
interface SearchView { setShown(shown: boolean, click: boolean): void }
// The Messages view lists the sent messages of the session.
interface MessagesView { select(session: string): void; setShown(shown: boolean): void }

// WorkspacePane is the pane to the right of the page. It shows one view at a time.
// Search finds rows that the terminals showed. Messages lists the sent messages. Changes
// shows the changed files and their diffs. Files shows the folders of the workspace and
// the current files. Terminal shows the side terminal. Each view has an icon in the
// toolbar. The icon of the shown view closes the pane.
//
// Each session has its own open state and view. A session that this view of the page has
// not shown yet starts with a closed pane. A page without a session, such as Home or a
// draft, can show only Search. These pages share one state. All pages use
// the same width. This view of the page keeps the state. Other browser tabs keep their
// own state.
//
// The CSS keeps the minimum widths of the page and the pane. A narrower window makes the
// pane narrower first, and a wider window gives back the preferred width.
//
// When the main area is narrower than 1187 pixels, the CSS shows the view switch in or below
// the toolbar of a session. The switch replaces the close buttons and the icons, except
// the icon of Search. It has one button for the session and one for each other view.
// The open pane then takes the place of the page.
export class WorkspacePane {
  private readonly sessionView = element('session-view', HTMLElement);
  // The pane can also show search beside Home.
  private readonly home = element('home', HTMLElement);
  private readonly pane = element('workspace-pane', HTMLElement);
  private readonly divider = element('workspace-divider', HTMLElement);
  private readonly searchPanel = element('search-pane', HTMLElement);
  private readonly diffPanel = element('diff-pane', HTMLElement);
  private readonly terminalPanel = element('side-terminal', HTMLElement);
  private readonly messagesPanel = element('messages-pane', HTMLElement);
  private readonly icons: Record<PaneView, HTMLButtonElement> = {
    search: element('pane-search', HTMLButtonElement),
    messages: element('pane-messages', HTMLButtonElement),
    changes: element('pane-changes', HTMLButtonElement),
    files: element('pane-files', HTMLButtonElement),
    terminal: element('pane-terminal', HTMLButtonElement),
  };

  private chat = false;
  private readonly viewSwitch = element('view-switch', HTMLElement);
  private readonly sessionButton = element('view-session', HTMLButtonElement);
  private readonly switchButtons: Record<SwitchView, HTMLButtonElement> = {
    messages: element('view-messages', HTMLButtonElement),
    changes: element('view-changes', HTMLButtonElement),
    files: element('view-files', HTMLButtonElement),
    terminal: element('view-terminal', HTMLButtonElement),
  };

  private session = '';
  private lastFocus: HTMLElement | null = null;
  // The shown view of each session with an open pane. A closed pane has no entry. The
  // empty key holds the state of the pages without a session.
  private readonly views = new Map<string, PaneView>();

  constructor(private readonly changes: DiffPane, private readonly terminal: SideTerminal, private readonly messages: MessagesView, private readonly search: SearchView) {
    for (const view of views) this.icons[view].onclick = () => this.open(this.views.get(this.session) === view ? null : view, true);
    for (const view of switchViews) this.switchButtons[view].onclick = () => this.open(view, true);
    this.sessionView.addEventListener('focusin', event => {
      if (event.target instanceof HTMLElement) this.lastFocus = event.target;
    });
    this.sessionButton.onclick = event => {
      this.open(null, false);
      // Keyboard users can return to the editor without tabbing through the toolbar.
      if (this.lastFocus?.isConnected && event.detail === 0) this.lastFocus.focus({ preventScroll: true });
    };
    changes.close = () => this.open(null, false);
    changes.openChanges = () => this.open('changes', true);
    for (const id of ['search-close', 'side-close', 'sent-close']) element(id, HTMLButtonElement).onclick = () => this.open(null, false);
    dragDivider(this.divider, 'x', 'resizing-diff', {
      start: () => this.pane.getBoundingClientRect().width,
      // A drag to the left makes the pane wider.
      move: (width, offset) => this.resize(width - offset),
    });
    this.divider.onkeydown = event => {
      const width = this.pane.getBoundingClientRect().width;
      if (event.key === 'ArrowLeft') this.resize(width + 20);
      else if (event.key === 'ArrowRight') this.resize(width - 20);
      else return;
      event.preventDefault();
    };
    this.apply(false);
  }

  // Select the session of this view. An empty session, for a draft or the
  // home page, hides the icons of the views that need a session. The pane shows the state
  // of the selected session. Such a page has no view switch. Thus in a narrow main area,
  // a change to such a page closes the pane, so that the selected page shows.
  select(session: string): void {
    if (!session && this.narrow()) this.views.delete(session);
    if (this.session !== session) this.lastFocus = null;
    this.session = session;
    // Hide the views first. Then they do not load or join anything with the state of
    // the previous session. apply shows the view of the selected session.
    this.changes.setShown(false);
    this.terminal.setShown(false, false);
    this.messages.setShown(false);
    this.changes.select(session);
    this.terminal.select(session);
    this.messages.select(session);
    this.apply(false);
  }

  // Show a view of the selected page.
  show(view: PaneView): void { this.open(view, false); }

  // A chat session shows its messages in the chat, so it has no Messages view.
  setChat(chat: boolean): void {
    if (chat === this.chat) return;
    this.chat = chat;
    this.sessionButton.textContent = chat ? 'Chat' : 'Session';
    if (chat && this.views.get(this.session) === 'messages') this.views.delete(this.session);
    this.apply(false);
  }

  // Close the pane, so that a narrow main area shows the page again.
  close(): void { this.open(null, false); }

  // Whether the open pane takes the place of the page.
  covers(): boolean { return !this.pane.hidden && this.narrow(); }

  // Whether the main area is too narrow for the page and the pane. The open pane takes the
  // place of the page. The CSS sets --narrow on the pane in that case.
  private narrow(): boolean { return getComputedStyle(this.pane).getPropertyValue('--narrow').trim() === '1'; }

  // A jump from the Search view opens another session. That session shows the Search
  // view too. When the pane took the place of the page, the jump closed the pane, and
  // that session shows its terminal.
  follow(session: string): void {
    if (session === this.session) return;
    if (this.views.get(this.session) === 'search') this.views.set(session, 'search');
    else this.views.delete(session);
  }

  // Show a view, or close the pane with null. A click starts a shell in Terminal when
  // the session has none, and moves the focus to the search field of Search. A page
  // without a session shows only Search.
  private open(view: PaneView | null, click: boolean): void {
    if (view && view !== 'search' && !this.session) return;
    if (view === 'messages' && this.chat) return;
    if (view) this.views.set(this.session, view);
    else this.views.delete(this.session);
    this.apply(click);
  }

  private apply(click: boolean): void {
    const view = this.views.get(this.session);
    this.pane.hidden = this.divider.hidden = !view;
    for (const name of views) {
      const icon = this.icons[name];
      const current = view === name;
      const label = name === 'search' ? names.search : `${current ? 'Hide' : 'Show'} ${names[name]}`;
      icon.hidden = (!this.session && name !== 'search') || (name === 'messages' && this.chat);
      icon.setAttribute('aria-pressed', String(current));
      icon.setAttribute('aria-label', label);
      icon.dataset.tip = name === 'search' ? `${label} (⌘⇧F or Ctrl+Shift+F)` : label;
    }
    for (const name of switchViews) this.switchButtons[name].setAttribute('aria-pressed', String(view === name));
    this.switchButtons.messages.hidden = this.chat;
    this.viewSwitch.hidden = !this.session;
    this.sessionButton.setAttribute('aria-pressed', String(!view));
    // A closed pane keeps its panel and its scope until it shows a view again.
    if (view) {
      this.searchPanel.hidden = view !== 'search';
      this.diffPanel.hidden = view !== 'changes' && view !== 'files';
      this.terminalPanel.hidden = view !== 'terminal';
      this.messagesPanel.hidden = view !== 'messages';
    }
    // Show the panel before its content measures its size.
    const scope = view === 'files' ? 'files' : view === 'changes' ? 'changed' : undefined;
    this.changes.setShown(!!scope, scope);
    this.terminal.setShown(view === 'terminal', click);
    this.messages.setShown(view === 'messages');
    this.search.setShown(view === 'search', click);
  }

  // Set the preferred width. Limit it to the widths that the row can show now, so that
  // the pane never gets wider than a width that the user saw.
  private resize(width: number): void {
    const page = this.home.hidden ? this.sessionView : this.home;
    const min = parseFloat(getComputedStyle(this.pane).minWidth);
    const spare = page.getBoundingClientRect().width - parseFloat(getComputedStyle(page).minWidth);
    const max = Math.max(min, this.pane.getBoundingClientRect().width + spare);
    this.pane.style.setProperty('--pane-width', `${Math.round(Math.max(min, Math.min(max, width)))}px`);
  }
}
