// The server derives one status for each session: draft, running, idle, or ended.
// A live session is starting, running a chat turn, or has a live terminal.
// Only a terminal can become idle. It can still be working.
export function live(status: string | undefined): boolean {
  return status === 'running' || status === 'idle';
}

// A session that creates its worktree shows running, but it has no terminal yet.
export function hasTerminal(session: { status: string; preparation?: { state: string } } | null | undefined): boolean {
  return live(session?.status) && session?.preparation?.state !== 'creating';
}

// Return the status that the session list shows. The status watch pushes the statuses
// of the live terminals. A pushed status is newer than the status in the list.
export function listStatus(session: { id: string; status: string }, pushed: Record<string, string>): string {
  return pushed[session.id] ?? session.status;
}

// Return the icon of a status in the list: running, idle, draft, ended, or failed. A
// failed or interrupted latest run has its own icon.
export function statusIcon(status: string, runStatus = ''): string {
  return status === 'ended' && (runStatus === 'failed' || runStatus === 'interrupted') ? 'failed' : status;
}

const meanings: Record<string, string> = {
  running: 'Recent output',
  idle: 'No recent output',
  draft: 'Draft',
};

type ListedStatus = { archived?: boolean; viewers?: number; runStatus?: string; preparation?: { state: string; chat?: boolean } };

// The watch reports a start as running even before the first output.
export function activityHint(status: string): string {
  if (status === 'running') return 'Output in the last 10 seconds or a session starting.';
  if (status === 'idle') return 'No output in the last 10 seconds. The tool may still be working.';
  return '';
}

export function sessionStarting(status: string, preparation: string | undefined, run: string | undefined): boolean {
  return status === 'running' && (preparation === 'creating' || run === 'starting');
}

// A chat stays running for the entire turn, even while the tool has no output.
function liveText(status: string, session: ListedStatus, hint = false): string {
  if (sessionStarting(status, session.preparation?.state, session.runStatus)) return 'Starting';
  if (session.preparation?.chat) return 'Chat turn in progress';
  return hint ? activityHint(status) : statusText(status);
}

function extras(session: ListedStatus, place: string): string {
  const views = session.viewers ? ` · ${session.viewers} view${session.viewers === 1 ? '' : 's'}` : '';
  return (session.archived ? ' · Archived' : '') + views + (place ? ` · ${place}` : '');
}

// Return the status text of a session in the list. The list shows it when the pointer is
// on the status icon. place tells where a sub-session works.
export function listStatusText(status: string, session: ListedStatus, place = ''): string {
  const text = live(status) ? liveText(status, session, true) : statusText(status, session.runStatus);
  return text + extras(session, place);
}

// Return the short status of a session in the list for screen readers.
export function listStatusLabel(status: string, session: ListedStatus, place = ''): string {
  const label = live(status) ? liveText(status, session).toLowerCase() :
    status === 'ended' && session.runStatus === 'stopped' ? 'stopped' :
    statusIcon(status, session.runStatus) === 'failed' ? `ended, ${session.runStatus}` : status;
  return label + extras(session, place).replaceAll(' · ', ', ');
}

// Report whether a pushed set of statuses has a different set of live terminals.
export function terminalsChanged(before: Record<string, string>, after: Record<string, string>): boolean {
  const ids = Object.keys(after);
  return ids.length !== Object.keys(before).length || ids.some(id => !(id in before));
}

// Return the reason that an exit message gives for the end of a terminal. A normal exit
// shows its code. Other ends show the recorded run status, for example stopped.
export function exitReason(code = 0, status = ''): string {
  return status && status !== 'exited' ? status : `exit ${code}`;
}

// The reason that a view saw for the end of one run. The run is empty when the terminal
// failed before its run started.
export interface EndReason { run: string; text: string }

const endedRun = new Set(['exited', 'stopped', 'failed', 'interrupted']);

// Return the reason for the end of a session. The reason that a view saw applies only to
// its own run. After a later run, the session shows the stored status of that run.
export function endReasonText(seen: EndReason | null, latest: { id: string; status: string } | undefined): string {
  if (seen && seen.run === (latest?.id ?? '')) return seen.text;
  return latest && endedRun.has(latest.status) ? latest.status : '';
}

// Return the status text of the session view. An ended session adds the reason for its
// end, for example the status of its latest run or an exit code.
export function statusText(status: string, reason = ''): string {
  if (status === 'ended' && reason === 'stopped') return 'Stopped';
  if (status === 'ended' && reason) return `Ended · ${reason}`;
  return meanings[status] ?? status.charAt(0).toUpperCase() + status.slice(1);
}

type Member = { title: string; autoTitle?: string; status: string; preparation?: { state: string } };

// Split the sessions of a stop from the sidebar. A session with a live terminal stops. A
// session that creates its worktree has no terminal yet, so it cannot stop.
export function stopMembers<T extends Member>(members: T[]): { stop: T[]; starting: T[] } {
  return {
    stop: members.filter(member => hasTerminal(member)),
    starting: members.filter(member => live(member.status) && !hasTerminal(member)),
  };
}

// Tell whether Fork session shows in the row menu of a session. A fork needs a source
// with a terminal. A session with a live terminal has one. A session that creates its
// worktree is running without one. An ended session has one only with a latest run: a
// launch that stopped before its first terminal is ended without a run. A draft has
// none.
export function forkShows(session: { status: string; runStatus?: string; preparation?: { state: string } }): boolean {
  return hasTerminal(session) || (session.status === 'ended' && !!session.runStatus);
}

// Tell whether Copy workspace path shows for a session. A draft has no worktree yet, a
// session that creates its worktree has no path yet, and a removed managed worktree of
// that session is gone.
export function workspacePathShows(session: { status: string; workspace?: string; preparation?: { state: string }; worktree?: { state: string } } | null | undefined): boolean {
  return !!session?.workspace && session.status !== 'draft' && session.preparation?.state !== 'creating' && session.worktree?.state !== 'removed';
}

// Tell whether a stop item of the sidebar shows. members holds the sessions that the item
// can stop. For Stop family, family is true and members holds the top-level session first.
// Stop session shows while its session has a live terminal. Stop family shows while a
// sub-session has a live terminal. Otherwise it stops only what Stop session stops.
export function stopShows(members: Member[], family: boolean): boolean {
  return (family ? members.slice(1) : members).some(member => hasTerminal(member));
}

// Tell whether a stop from the sidebar asks first. It asks while a session to stop is
// running, because its agent can still work. It also asks while a member creates its
// worktree, because that member does not stop. Otherwise the stop runs at once.
export function stopAsks(stop: Member[], starting: Member[]): boolean {
  return starting.length > 0 || stop.some(member => member.status === 'running');
}

const title = (member: Member) => member.title || member.autoTitle || 'Untitled session';
const quoted = (member: Member) => `“${title(member)}”`;

function names(members: Member[]): string {
  const all = members.map(quoted);
  return all.length < 3 ? all.join(' and ') : `${all.slice(0, -1).join(', ')}, and ${all.at(-1)}`;
}

// The text of the stop dialog. lines has one line for each session that stops, and the
// line of a running session marks it. lines is empty for Stop session, because the
// summary names the session. note names the sessions that cannot stop, or it is empty.
export interface StopText { title: string; summary: string; lines: string[]; note: string; submit: string }

// Return the text of the stop dialog. family is true for Stop family, which stops the
// sessions in stop, and then session is the top-level session. Otherwise the dialog is for
// Stop session, and stop holds session only. The dialog shows only when stopAsks is true,
// so the summary of Stop session names a running session.
export function stopText(session: Member, stop: Member[], starting: Member[], family: boolean): StopText {
  if (!family) {
    return { title: 'Stop this session?', summary: `${quoted(session)} is ${session.status}.`, lines: [], note: '', submit: 'Stop session' };
  }
  const count = stop.length === 1 ? '1 session' : `${stop.length} sessions`;
  let note = '';
  if (starting.length === 1) note = `${names(starting)} creates its worktree and has no terminal yet. It does not stop.`;
  else if (starting.length) note = `${names(starting)} create their worktrees and have no terminals yet. They do not stop.`;
  return {
    title: 'Stop this family?',
    summary: `This stops ${count} of the family ${quoted(session)}:`,
    lines: stop.map(member => member.status === 'running' ? `${title(member)} · Running` : title(member)),
    note,
    submit: 'Stop family',
  };
}
