import { render } from 'preact';
import { element } from './dom.js';
import { call, sessionTitle } from './protocol.js';
import type { ComposerState, Draft, PreparedSession, Project, SentPage, ServerInfo, SessionInfo, TerminalInfo } from './protocol.js';
import { activityHint, listStatus, listStatusText, statusText } from './session-status.js';

// Home groups live sessions by the status from the server.
export interface HomeGroups { running: SessionInfo[]; idle: SessionInfo[] }

const byTitle = (a: SessionInfo, b: SessionInfo) =>
  sessionTitle(a).localeCompare(sessionTitle(b), undefined, { sensitivity: 'base' }) || a.id.localeCompare(b.id);

// Return the sessions of Home. listed has the sessions of the sidebar list. extra has
// live sessions that the list does not hold. statuses has the pushed statuses of the
// live terminals. An extra session counts only while it has a pushed status, because its
// own status can be old.
// The order of a group does not follow the output of the sessions. Running sorts by
// title. The idle group shows the session with the latest recency first.
export function homeGroups(listed: SessionInfo[], extra: SessionInfo[], statuses: Record<string, string>): HomeGroups {
  const groups: HomeGroups = { running: [], idle: [] };
  const seen = new Set<string>();
  for (const session of [...listed, ...extra.filter(item => item.id in statuses)]) {
    if (seen.has(session.id)) continue;
    seen.add(session.id);
    const status = listStatus(session, statuses);
    if (status === 'waiting' || status === 'running') groups.running.push(status === session.status ? session : { ...session, status });
    else if (status === 'idle') groups.idle.push(session);
  }
  groups.running.sort(byTitle);
  groups.idle.sort((a, b) => updatedTime(b) - updatedTime(a) || byTitle(a, b));
  return groups;
}

// The update time in milliseconds. The server writes no trailing zeros of a fraction, so
// the texts of two times do not sort as the times. A session without a time comes last.
function updatedTime(session: SessionInfo): number {
  const time = Date.parse(session.updated);
  return Number.isNaN(time) ? -Infinity : time;
}

// Return the IDs of the live terminals that the list does not hold.
export function unlisted(listed: SessionInfo[], statuses: Record<string, string>): string[] {
  const known = new Set(listed.map(session => session.id));
  return Object.keys(statuses).filter(id => !known.has(id));
}

// Tell if a saved draft holds a message that the user did not send. A pending draft is
// a send that can have reached the terminal, so it is not an unsent message.
export function unsent(draft: Pick<Draft, 'text' | 'attachments' | 'pending'>): boolean {
  return !draft.pending && (draft.text.trim() !== '' || draft.attachments.length > 0);
}

export interface LastMessage { text: string; created: string }

// Return the latest sent message of a page of sent messages, which lists the newest
// message first. A message without text names the number of its attachments.
export function lastMessage(page: SentPage): LastMessage | undefined {
  const message = page.messages[0];
  if (!message) return undefined;
  const files = message.attachments.length;
  const text = message.text.trim() || (files ? `${files} attachment${files === 1 ? '' : 's'}` : '');
  return text ? { text, created: message.created } : undefined;
}

// Return a time span in one unit, such as "<1 min", "12 min", "3 h", or "2 d".
export function elapsedText(ms: number): string {
  const minutes = Math.floor(Math.max(0, ms) / 60000);
  if (minutes < 1) return '<1 min';
  if (minutes < 60) return `${minutes} min`;
  if (minutes < 1440) return `${Math.floor(minutes / 60)} h`;
  return `${Math.floor(minutes / 1440)} d`;
}

// Return the span from a recorded time to now, or '' without a valid time.
export function since(time: string, now: number): string {
  const then = Date.parse(time);
  return Number.isNaN(then) ? '' : elapsedText(now - then);
}

// Return the line below the title of a row: the project, the tool, the worktree, and
// the top-level session of a sub-session. A session without a saved project shows its
// workspace. tool is the tool of the latest terminal. Before it is known, the line
// shows the tool of the launch.
export function placeLine(session: SessionInfo, projects: Project[], parent: SessionInfo | undefined, tool = ''): string {
  const project = projects.find(item => item.id === session.projectId);
  return [
    project?.name ?? session.workspace,
    tool || session.preparation?.toolName || '',
    session.worktree ? 'worktree' : '',
    parent ? `↳ ${sessionTitle(parent) || 'Untitled session'}` : '',
  ].filter(Boolean).join(' · ');
}

// Return the text that Home shows in place of the groups, or ''. Home has this text only
// without a project and without a live session. A session of a removed project stays
// live, so Home can have rows without a project. With a project, the groups and their
// counts show the state.
export function homeText(projects: number, liveSessions: number): string {
  return projects || liveSessions ? '' : 'No projects yet.';
}

// Convert the saved data of one session to a row of the session list. The update time
// is not part of that data.
export function listedSession(session: PreparedSession): SessionInfo {
  return {
    archived: session.archived, pinned: session.pinned, parentId: session.parentId ?? '', projectId: session.projectId, id: session.id,
    title: session.title, autoTitle: session.autoTitle ?? '', workspace: session.workspace, updated: '', status: session.status, viewers: 0,
    ...(session.preparation ? { preparation: session.preparation } : {}),
    ...(session.worktree ? { worktree: session.worktree } : {}),
    ...(session.run ? { runStatus: session.run.status } : {}),
  };
}

// The data of a row that the session list does not hold.
export interface RowDetail { tool: string; last?: LastMessage; unsent: boolean }

// The reads of that data. HomeView reads from the server.
export interface HomeReads {
  session(id: string): Promise<PreparedSession>;
  sent(id: string): Promise<SentPage>;
  draft(id: string): Promise<ComposerState>;
  terminals(id: string): Promise<TerminalInfo[]>;
}

// HomeRows holds the sessions of Home, and the data that Home reads for each row. It
// uses no page elements. reads returns null while the server is not known. changed
// runs after a reply changes a row.
export class HomeRows {
  private listed: SessionInfo[] = [];
  private statuses: Record<string, string> = {};
  // The live sessions that the session list does not hold, and the IDs that a read
  // asked for since Home opened.
  private readonly extra = new Map<string, SessionInfo>();
  private readonly asked = new Set<string>();
  // The top-level sessions of the rows that the list and extra do not hold, and the IDs
  // that a read asked for since Home opened. Such a session has no live terminal, so it
  // is not a row.
  private readonly parents = new Map<string, SessionInfo>();
  private readonly askedParents = new Set<string>();
  private readonly details = new Map<string, RowDetail>();
  // The status of each row at its latest read, and the number of that read.
  private readonly read = new Map<string, { status: string; turn: number }>();
  // The rows whose terminals a reply gave since Home opened.
  private readonly tools = new Set<string>();
  private turns = 0;

  constructor(private readonly reads: () => HomeReads | null, private readonly changed: () => void) {}

  // Take the session list and the pushed statuses. The list holds only the most recent
  // sessions of each group, so a live session can leave it. That session keeps its row
  // with the data of the earlier list. Its update time does not change after that, so
  // the row shows no time, as for each session outside the list.
  update(listed: SessionInfo[], statuses: Record<string, string>): void {
    const held = new Set(listed.map(session => session.id));
    for (const session of this.listed) {
      if (!held.has(session.id) && session.id in statuses) this.extra.set(session.id, { ...session, updated: '', viewers: 0 });
    }
    this.listed = listed;
    this.statuses = statuses;
  }

  // Make the next load read each row again, with its terminals. Home calls it when it
  // opens. The rows keep their data until the replies arrive.
  reopen(): void {
    this.read.clear();
    this.tools.clear();
    this.asked.clear();
    this.askedParents.clear();
  }

  groups(): HomeGroups { return homeGroups(this.listed, [...this.extra.values()], this.statuses); }

  detail(id: string): RowDetail | undefined { return this.details.get(id); }

  // Return a session by its ID, for the top-level session of a row.
  session(id: string): SessionInfo | undefined {
    return this.listed.find(session => session.id === id) ?? this.extra.get(id) ?? this.parents.get(id);
  }

  // Read the data that the rows need. A row reads again when its status changes, because
  // a send starts output.
  load(): void {
    const reads = this.reads();
    if (!reads) return;
    for (const id of unlisted(this.listed, this.statuses)) {
      if (this.asked.has(id)) continue;
      this.asked.add(id);
      void reads.session(id).then(session => {
        if (!(id in this.statuses)) return;
        this.extra.set(id, listedSession(session));
        this.load();
        this.changed();
      // The next load asks again.
      }).catch(() => { this.asked.delete(id); });
    }
    const { running, idle } = this.groups();
    const shown = new Set<string>(), needed = new Set<string>();
    for (const [status, sessions] of [['running', running], ['idle', idle]] as const) {
      for (const { id, parentId } of sessions) {
        shown.add(id);
        // A live top-level session outside the list comes with the extra sessions.
        if (parentId && !(parentId in this.statuses) && !this.listed.some(session => session.id === parentId)) needed.add(parentId);
        if (this.read.get(id)?.status === status) continue;
        const turn = ++this.turns;
        this.read.set(id, { status, turn });
        // The tool changes only with a new terminal, and a new terminal gives a new row.
        // Thus a row reads its terminals until one reply gives them. A reply that fails,
        // or that a newer read replaces, gives nothing.
        void Promise.all([
          reads.sent(id),
          reads.draft(id),
          this.tools.has(id) ? Promise.resolve<TerminalInfo[] | null>(null) : reads.terminals(id),
        ]).then(([sent, composer, list]) => {
          if (this.read.get(id)?.turn !== turn) return;
          if (list) this.tools.add(id);
          const last = lastMessage(sent);
          const tool = list ? list.at(-1)?.tool ?? '' : this.details.get(id)?.tool ?? '';
          this.details.set(id, { tool, unsent: unsent(composer.draft), ...(last ? { last } : {}) });
          this.changed();
        // After a failed read, the row keeps its earlier data. The next status change
        // reads it again.
        }).catch(() => {});
      }
    }
    // A session that ended leaves Home. A new terminal of it reads its data again.
    for (const id of [...this.details.keys()]) if (!shown.has(id)) this.details.delete(id);
    for (const id of [...this.read.keys()]) if (!shown.has(id)) this.read.delete(id);
    for (const id of [...this.tools]) if (!shown.has(id)) this.tools.delete(id);
    for (const id of [...this.extra.keys()]) if (!(id in this.statuses)) { this.extra.delete(id); this.asked.delete(id); }
    for (const id of needed) {
      if (this.askedParents.has(id)) continue;
      this.askedParents.add(id);
      void reads.session(id).then(session => {
        if (!this.askedParents.has(id)) return;
        this.parents.set(id, listedSession(session));
        this.changed();
      // The next load asks again.
      }).catch(() => { this.askedParents.delete(id); });
    }
    for (const id of [...this.parents.keys()]) if (!needed.has(id)) { this.parents.delete(id); this.askedParents.delete(id); }
  }
}

// Return the reads of the row data from a server.
export const serverReads = (server: ServerInfo): HomeReads => ({
  session: id => call(server, { operation: 'session-config', session: id }),
  sent: id => call(server, { operation: 'composer-sent', session: id }),
  draft: id => call(server, { operation: 'composer-draft', session: id }),
  terminals: id => call(server, { operation: 'session-terminals', session: id }),
});

// Return the indexes of a longest run of positions that increase. A position of -1 is
// not part of the run. The items of the run keep their order, so they need no move.
export function longestIncreasing(positions: number[]): Set<number> {
  const length = positions.map(() => 1), before = positions.map(() => -1);
  let best = -1;
  positions.forEach((position, index) => {
    if (position < 0) return;
    for (let earlier = 0; earlier < index; earlier++) {
      const other = positions[earlier]!;
      if (other >= 0 && other < position && length[earlier]! >= length[index]!) {
        length[index] = length[earlier]! + 1;
        before[index] = earlier;
      }
    }
    if (best < 0 || length[index]! > length[best]!) best = index;
  });
  const run = new Set<number>();
  for (let index = best; index >= 0; index = before[index]!) run.add(index);
  return run;
}

// The contents of one row.
interface RowModel {
  id: string; status: 'running' | 'waiting' | 'idle'; title: string; place: string;
  // The time since the recency of the session and the time of the recency, or '' for no
  // time.
  time: string; updated: string;
  tip: string;
  // The latest sent message and its age, or '' for none.
  last: string; sent: string;
  unsent: boolean;
}

function HomeRow({ item }: { item: RowModel }) {
  const updated = item.time ? new Date(item.updated).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : '';
  return <>
    <span class={`status-icon ${item.status}`} title={item.tip} aria-hidden="true" />
    <span class="home-row-body">
      {item.status === 'waiting' && <span class="sr-only">{item.tip}</span>}
      <span class="home-row-top">
        <strong>{item.title}</strong>
        <span class="home-time" hidden={!item.time} title={updated ? `Last used: ${updated}` : ''}>{item.time && `Last used ${item.time} ago`}</span>
      </span>
      <span class="home-place">{item.place}</span>
      <span class="home-message" hidden={!item.last}>
        <span class="home-message-text">{item.last}</span>{' '}
        <span class="home-message-time" hidden={!item.sent}>{item.sent && `${item.sent} ago`}</span>
      </span>
      <span class="home-chip" hidden={!item.unsent}>Unsent message</span>
    </span>
  </>;
}

interface Host {
  // Return the reads of the row data, or null while the server is not known.
  reads(): HomeReads | null;
  // Open a session of Home.
  open(session: SessionInfo): void;
  // Open the Add project dialog.
  addProject(): void;
}

// HomeView shows the live sessions of all projects. The session list and the status watch supply the rows.
// Home reads the tool, the latest sent message, and the saved draft of each row.
export class HomeView {
  private readonly view = element('home', HTMLElement);
  private readonly problemLine = element('home-problem', HTMLElement);
  private readonly groups = element('home-groups', HTMLElement);
  private readonly text = element('home-text', HTMLElement);
  private readonly addProject = element('home-add-project', HTMLButtonElement);
  private readonly rows: HomeRows;
  private projects: Project[] = [];
  // The first session list arrived. Before it, Home shows only a problem.
  private loaded = false;
  private trouble = '';
  private rowsOff = false;
  private rendered = '';
  // Keep the same button when a session moves between the two groups.
  private readonly buttons = new Map<string, HTMLButtonElement>();

  constructor(private readonly host: Host) {
    // A hidden Home reads nothing, also when a reply arrives after Home hides.
    this.rows = new HomeRows(() => this.visible ? host.reads() : null, () => this.render());
    this.addProject.onclick = () => host.addProject();
    // The times of the rows change without a message from the server.
    window.setInterval(() => this.render(), 30000);
  }

  get visible(): boolean { return !this.view.hidden; }

  // Show or hide Home. A shown Home reads the data of each row again. A hidden Home
  // reads nothing.
  show(visible: boolean): void {
    this.view.hidden = !visible;
    if (!visible) return;
    this.rows.reopen();
    this.refresh();
  }

  // Take the session list and the pushed statuses. The host calls it after each change.
  update(projects: Project[], listed: SessionInfo[], statuses: Record<string, string>): void {
    this.projects = projects;
    this.rows.update(listed, statuses);
    this.loaded = true;
    this.refresh();
  }

  // Show why the page cannot read the session list, or remove that text with ''. The
  // sidebar shows the same text, but Home can show without the sidebar. While the text
  // shows, the rows can be out of date, so Home shows them dimmed.
  problem(text: string): void {
    this.trouble = text;
    this.render();
  }

  // Turn the buttons of Home off while an action runs or the server is not known, as
  // for the buttons of the sidebar. A click then has no effect. rowsOff is for the session
  // rows. They stay on during an open of a session view.
  controls(off: boolean, rowsOff = off): void {
    this.rowsOff = rowsOff;
    this.addProject.disabled = off;
    for (const row of this.groups.querySelectorAll<HTMLButtonElement>('.home-row')) row.disabled = rowsOff;
  }

  private refresh(): void {
    if (this.loaded && this.visible) this.rows.load();
    this.render();
  }

  private render(): void {
    if (!this.visible) return;
    if (this.problemLine.textContent !== this.trouble) this.problemLine.textContent = this.trouble;
    this.problemLine.hidden = !this.trouble;
    this.view.classList.toggle('stale', !!this.trouble);
    if (!this.loaded) return;
    const { running, idle } = this.rows.groups();
    const now = Date.now();
    const row = (session: SessionInfo, status: 'running' | 'waiting' | 'idle'): RowModel => {
      const detail = this.rows.detail(session.id);
      return {
        id: session.id, status,
        title: sessionTitle(session) || 'Untitled session',
        place: placeLine(session, this.projects, session.parentId ? this.rows.session(session.parentId) : undefined, detail?.tool),
        // The group tells that a session runs, so only an idle row shows a time. A running
        // row keeps no update time, so an input in its session does not change the row.
        time: status === 'idle' ? since(session.updated, now) : '',
        updated: status === 'idle' ? session.updated : '',
        tip: listStatusText(status, session),
        last: detail?.last?.text ?? '',
        sent: detail?.last ? since(detail.last.created, now) : '',
        unsent: !!detail?.unsent,
      };
    };
    const model = {
      text: homeText(this.projects.length, running.length + idle.length), projects: this.projects.length,
      running: running.map(session => row(session, session.status === 'waiting' ? 'waiting' : 'running')), idle: idle.map(session => row(session, 'idle')),
    };
    const fingerprint = JSON.stringify(model);
    if (fingerprint === this.rendered) return;
    this.rendered = fingerprint;
    this.text.textContent = model.text;
    this.text.hidden = !model.text;
    this.addProject.hidden = model.projects > 0;
    this.groups.hidden = !!model.text;
    // Safari can lay out the main query container while moving rows are absent.
    // Keep the previous height until the rows reach their new positions, so that
    // the shorter list cannot limit the scroll position.
    if (this.view.scrollTop > 0) {
      this.groups.style.minHeight = `${this.groups.offsetHeight}px`;
      // Apply the minimum before the first button moves.
      void this.groups.offsetHeight;
    }
    const focused = document.activeElement instanceof HTMLElement && this.groups.contains(document.activeElement) ? document.activeElement.dataset.session : undefined;
    const byId = new Map([...running, ...idle].map(session => [session.id, session]));
    const groups = [
      { key: 'running', name: 'Active chats and recent output',
        hint: 'Chat turns in progress, sessions starting or waiting for input, and terminals with output in the last 10 seconds.' },
      { key: 'idle', name: statusText('idle'), hint: activityHint('idle') },
    ] as const;
    render(<>{groups.map(({ key, name, hint }) =>
      <section key={key} class="home-group" aria-labelledby={`home-${key}`}>
        <h2 id={`home-${key}`} title={hint}><span class="home-group-name">{name}</span>{' '}<span class="home-count">{model[key].length}</span></h2>
        <div class="home-rows" hidden={!model[key].length} />
      </section>
    )}</>, this.groups);
    // Preact owns the contents of each button. Move the buttons across lists here
    // because a key only preserves identity within one parent.
    for (const [id, button] of this.buttons) {
      if (byId.has(id)) continue;
      button.remove();
      this.buttons.delete(id);
    }
    for (const { key } of groups) {
      const list = element(`home-${key}`, HTMLElement).nextElementSibling!;
      const buttons = model[key].map(item => {
        let button = this.buttons.get(item.id);
        if (!button) {
          button = document.createElement('button');
          button.className = 'home-row';
          button.dataset.session = item.id;
          button.disabled = this.rowsOff;
          this.buttons.set(item.id, button);
        }
        render(<HomeRow item={item} />, button);
        const session = byId.get(item.id)!;
        button.onclick = () => this.host.open(session);
        return button;
      });
      // Move as few buttons as possible. A button that moves loses the keyboard focus,
      // and the browser cannot keep the visible rows in place with it.
      const places = new Map([...list.children].map((button, index) => [button, index]));
      const kept = longestIncreasing(buttons.map(button => places.get(button) ?? -1));
      let next: HTMLElement | null = null;
      for (let index = buttons.length - 1; index >= 0; index--) {
        const button = buttons[index]!;
        if (!kept.has(index)) list.insertBefore(button, next);
        next = button;
      }
    }
    void this.groups.offsetHeight;
    this.groups.style.minHeight = '';
    const button = focused ? this.buttons.get(focused) : undefined;
    if (button && document.activeElement !== button) button.focus({ preventScroll: true });
  }
}
