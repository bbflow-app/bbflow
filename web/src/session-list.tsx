import { render } from 'preact';
import { placeText, sessionGroups, shownChildren, type Family, type SessionGroup } from './projects.js';
import { sessionTitle, type Project, type SessionInfo } from './protocol.js';
import { RowMenus, type RowAction } from './row-menu.js';
import { forkShows, listStatusLabel, listStatusText, live, statusIcon, stopShows, workspacePathShows } from './session-status.js';

interface ListState {
  projects: Project[];
  sessions: SessionInfo[];
  archived: boolean;
  query: string;
  selected: string | undefined;
  collapsed: Set<string>;
  expanded: Set<string>;
  more: Set<string>;
}

interface Host {
  menus: RowMenus;
  step: number;
  otherList(keyboard: boolean): void;
  status(session: SessionInfo): string;
  open(session: SessionInfo): void;
  pin(session: SessionInfo, keyboard: boolean): void;
  addChild(session: SessionInfo): void;
  fork(session: SessionInfo): void;
  copyID(session: SessionInfo): void;
  copyPath(session: SessionInfo): void;
  archive(session: SessionInfo, keyboard: boolean): void;
  stop(session: SessionInfo, family: boolean, keyboard: boolean): void;
  add(project: Project): void;
  editProject(project: Project): void;
  copyFolder(project: Project): void;
  searchProject(project: Project): void;
  smartSearch(project: Project): void;
  moveProject(project: Project, step: -1 | 1): void;
  removeProject(project: Project, keyboard: boolean): void;
  toggle(id: string): void;
  expand(id: string, focus: string | undefined): void;
  loadMore(id: string, name: string, keyboard: boolean): void;
}

// An open menu holds its row in place. The status watch can still change which
// actions apply to that row while the next list waits for the menu to close.
export class SessionList {
  private state: ListState | undefined;

  constructor(private readonly root: HTMLElement, private readonly host: Host) {
    render(<p class="muted">Connecting…</p>, root);
  }

  update(next: ListState): void {
    if (!this.state || !this.host.menus.open) this.state = { ...next };
    const state = this.state;
    const { projects, sessions, query, archived } = state;
    const groups = sessionGroups(projects, sessions, query, archived).filter(group => !archived || group.families.length);
    render(<>
      {groups.map(group => group.pinned ? this.pinned(group.families, state) : this.group(group, state))}
      {!groups.length && <p class="muted">{archived ? 'No archived sessions found.' : query.trim() ? 'No matching projects or sessions.' : 'No projects yet.'}</p>}
      {!!query.trim() && !groups.some(group => group.families.length) &&
        <button class="other-list" onClick={event => this.host.otherList(event.detail === 0)}>
          {archived ? 'Filter unarchived sessions' : 'Filter archived sessions'}
        </button>}
    </>, this.root);
  }

  clear(): void {
    this.state = undefined;
    render(null, this.root);
  }

  private pinned(families: Family[], state: ListState) {
    return (
      <section key="pinned" class="session-section" aria-label="Pinned">
        <h2>Pinned <span>{families.length}</span></h2>
        {families.map(family => {
          const { projectId, workspace } = family.root;
          const project = state.projects.find(p => p.id === projectId);
          return this.family(family, state, project?.name ?? workspace);
        })}
      </section>
    );
  }

  private group({ project, families }: SessionGroup, state: ListState) {
    const { host } = this;
    const id = project?.id ?? '';
    const name = project?.name ?? 'Standalone';
    const list = `project-sessions-${id || 'standalone'}`;
    const collapsed = !state.query && state.collapsed.has(id);
    return (
      <section key={id} class="project-group">
        <div class="project-heading">
          <button class="project-toggle" data-focus={`toggle:${id}`} aria-controls={list} aria-expanded={!collapsed}
            aria-label={`${collapsed ? 'Expand' : 'Collapse'} ${name}`} onClick={() => host.toggle(id)}>{collapsed ? '▸' : '▾'}</button>
          <span class="project-name" title={project?.workspace ?? 'Sessions without a saved project'}>{name}</span>
          {project && !state.archived && <>
            <button class="project-action project-add" title={`New draft in ${name}`} aria-label={`New draft in ${name}`}
              data-focus={`add:${id}`} onClick={() => host.add(project)}>＋</button>
            {host.menus.render(name, `project-menu:${id}`, this.projectActions(project, state), { className: 'project-action', text: '⋯' })}
          </>}
        </div>
        <div class="project-sessions" id={list} hidden={collapsed}>
          {families.map(family => this.family(family, state, project ? '' : family.root.workspace))}
          {state.more.has(id) && this.more(id, name)}
          {!families.length && <p class="project-empty">{state.query ? 'No matching sessions.' : 'No sessions yet.'}</p>}
        </div>
      </section>
    );
  }

  private projectActions(project: Project, state: ListState): RowAction[] {
    const { host } = this;
    const filtered = !!state.query.trim();
    return [
      { label: 'Edit', run: () => host.editProject(project) },
      { label: 'Copy folder path', run: () => host.copyFolder(project) },
      { label: 'Text search', divider: true, run: () => host.searchProject(project) },
      { label: 'Smart search', run: () => host.smartSearch(project) },
      { label: 'Move up', divider: true, disabled: filtered || state.projects[0] === project, run: () => host.moveProject(project, -1) },
      { label: 'Move down', disabled: filtered || state.projects.at(-1) === project, run: () => host.moveProject(project, 1) },
      { label: 'Remove project', danger: true, divider: true, run: keyboard => host.removeProject(project, keyboard) },
    ];
  }

  private more(id: string, name: string) {
    return <button class="project-more" title={`Show ${this.host.step} more families of ${name}`} data-focus={`more:${id}`}
      onClick={event => this.host.loadMore(id, name, document.activeElement === event.currentTarget)}>Show more</button>;
  }

  private family(family: Family, state: ListState, subtitle: string) {
    const { root, children } = family;
    const all = !!state.query.trim() || state.expanded.has(root.id);
    const { shown, hidden } = shownChildren(children, all, state.selected);
    return (
      <div key={root.id} class="family">
        {this.row(root, state, family, subtitle)}
        {!!children.length && <div class="family-children" id={`family-${root.id}`}>
          {shown.map(child => this.row(child, state, family, ''))}
          {!!hidden && <div class="session-row family-more-row">
            <button class="family-more" data-focus={`family-more:${root.id}`}
              aria-label={`Show ${hidden} more sub-sessions of ${sessionTitle(root) || 'this session'}`}
              onClick={event => {
                const next = document.activeElement === event.currentTarget ? children.find(child => !shown.includes(child)) : undefined;
                this.host.expand(root.id, next?.id);
              }}>Show {hidden} more</button>
          </div>}
        </div>}
      </div>
    );
  }

  private row(session: SessionInfo, state: ListState, family: Family, subtitle: string) {
    const { host } = this;
    const child = family.root !== session;
    const context = !child && family.context;
    const selected = session.id === state.selected;
    const place = child ? placeText(session, family.root) : '';
    const status = context ? session.status : host.status(session);
    const title = sessionTitle(session) || (session.status === 'draft' ? 'Untitled draft' : 'Untitled session');
    const text = listStatusText(status, session, place);
    const tip = `${sessionTitle(session)}\n${text}\n${session.workspace}\n${session.id}\n${session.updated}`;
    return (
      <div key={session.id} class={'session-row' + (child ? ' sub-session' : '') + (context ? ' context' : '')}>
        <button class={selected ? 'session-item selected' : 'session-item'} aria-current={selected}
          data-focus={`session:${session.id}`} title={tip} onClick={() => host.open(session)}>
          <span class="session-line">
            <span class={`status-icon ${statusIcon(status, session.runStatus)}`} title={text} />
            <strong>{title}</strong>
            {(place === 'own worktree' || place === 'new worktree') && <span class="worktree-mark" aria-hidden="true"
              title={place === 'new worktree' ? 'Starts in a new worktree' : 'Own worktree'}>⑂</span>}
          </span>
          <span class="sr-only">, {listStatusLabel(status, session, place)}</span>
          {context && <small class="context-tag">{session.archived === state.archived ? 'Parent of a match' : session.archived ? 'Archived' : 'Not archived'}</small>}
          {subtitle && <small>{subtitle}</small>}
        </button>
        {!context && host.menus.render(title, `menu:${session.id}`, this.actions(session, state, family, status))}
      </div>
    );
  }

  private actions(session: SessionInfo, state: ListState, family: Family, status: string): RowAction[] {
    const { host } = this;
    const current = { ...session, status };
    const root = family.root === session;
    const actions: RowAction[] = [];
    if (!state.archived) {
      if (root) actions.push({ label: session.pinned ? 'Unpin' : 'Pin', run: keyboard => host.pin(session, keyboard) });
      if (state.projects.some(project => project.id === session.projectId)) {
        if (root) actions.push({ label: 'New sub-session', run: () => host.addChild(session) });
        actions.push({ label: 'Fork session', hidden: !forkShows(current), run: () => host.fork(session) });
      }
    }
    actions.push(
      { label: 'Copy session ID', hidden: status === 'draft', run: () => host.copyID(session) },
      { label: 'Copy workspace path', hidden: !workspacePathShows(current), run: () => host.copyPath(session) },
      { label: session.archived ? 'Restore' : 'Archive', hidden: live(status), run: keyboard => host.archive(session, keyboard) },
    );
    if (!state.archived) {
      actions.push({ label: 'Stop session', danger: true, divider: true, hidden: !stopShows([current], false), run: keyboard => host.stop(session, false, keyboard) });
      if (root && family.children.length) {
        const members = [current, ...family.children.map(child => ({ ...child, status: host.status(child) }))];
        actions.push({ label: 'Stop family', danger: true, hidden: !stopShows(members, true), run: keyboard => host.stop(session, true, keyboard) });
      }
    }
    return actions;
  }
}
