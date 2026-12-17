import { test } from 'node:test';
import assert from 'node:assert/strict';
import { endReasonText, exitReason, forkShows, hasTerminal, listStatus, listStatusLabel, listStatusText, live, statusIcon, statusText, stopAsks, stopMembers, stopShows, stopText, terminalsChanged, workspacePathShows } from './dist/session-status.js';

test('running, waiting and idle sessions are live', () => {
  for (const status of ['running', 'waiting', 'idle']) assert.equal(live(status), true, status);
  for (const status of ['draft', 'ended', '', undefined]) assert.equal(live(status), false, String(status));
});

test('an ended session shows the reason for its end', () => {
  assert.equal(statusText('running'), 'Recent output');
  assert.equal(statusText('idle'), 'No recent output');
  assert.equal(statusText('ended'), 'Ended');
  assert.equal(statusText('ended', 'exit 3'), 'Ended · exit 3');
  assert.equal(statusText('ended', 'interrupted'), 'Ended · interrupted');
  assert.equal(statusText('idle', 'exited'), 'No recent output', 'a live session has no end reason');
});

test('a session that creates its worktree has no terminal to stop', () => {
  assert.equal(hasTerminal({ status: 'running', preparation: { state: 'creating' } }), false);
  assert.equal(hasTerminal({ status: 'running', preparation: { state: 'launched' } }), true);
  assert.equal(hasTerminal({ status: 'idle' }), true);
  for (const session of [{ status: 'ended' }, { status: 'draft', preparation: { state: 'draft' } }, null, undefined]) {
    assert.equal(hasTerminal(session), false, JSON.stringify(session));
  }
});

test('the session list shows a pushed status before its own status', () => {
  assert.equal(listStatus({ id: 'one', status: 'idle' }, { one: 'running' }), 'running');
  assert.equal(listStatus({ id: 'one', status: 'ended' }, { one: 'idle' }), 'idle');
  assert.equal(listStatus({ id: 'one', status: 'ended' }, { two: 'running' }), 'ended');
  assert.equal(listStatus({ id: 'one', status: 'draft' }, {}), 'draft');
});

test('only a started or ended terminal changes the set of live terminals', () => {
  assert.equal(terminalsChanged({}, {}), false);
  assert.equal(terminalsChanged({ one: 'idle' }, { one: 'running' }), false);
  assert.equal(terminalsChanged({}, { one: 'running' }), true);
  assert.equal(terminalsChanged({ one: 'idle' }, {}), true);
  assert.equal(terminalsChanged({ one: 'idle' }, { two: 'idle' }), true);
});

test('an exit shows its code, and other ends show the recorded run status', () => {
  assert.equal(exitReason(0, 'exited'), 'exit 0');
  assert.equal(exitReason(3, 'exited'), 'exit 3');
  assert.equal(exitReason(129, 'stopped'), 'stopped');
  assert.equal(exitReason(1, 'failed'), 'failed');
  assert.equal(exitReason(undefined, undefined), 'exit 0');
});

test('the status line of a listed session shows its status, archive state, and views', () => {
  assert.equal(listStatusText('running', {}), 'Output in the last 10 seconds or a session starting.');
  assert.equal(listStatusText('draft', { archived: true }), 'Draft · Archived');
  assert.equal(listStatusText('idle', { viewers: 1 }, 'own worktree'), 'No output in the last 10 seconds. The tool may still be working. · 1 view · own worktree');
  assert.equal(listStatusText('ended', { archived: true, viewers: 2, runStatus: 'stopped' }), 'Stopped · Archived · 2 views');
  assert.equal(listStatusLabel('running', { runStatus: 'starting' }), 'starting');
  assert.equal(listStatusText('running', { preparation: { state: 'creating' } }), 'Starting');
  assert.equal(listStatusText('ended', {}), 'Ended');
  assert.equal(listStatusLabel('idle', { viewers: 1 }, 'parent workspace'), 'no recent output, 1 view, parent workspace');
  assert.equal(listStatusLabel('ended', { runStatus: 'stopped' }), 'stopped');
  assert.equal(listStatusLabel('ended', { runStatus: 'interrupted' }), 'ended, interrupted');
  assert.equal(listStatusLabel('ended', { runStatus: 'exited', archived: true }), 'ended, Archived');
  // A failed or interrupted end has its own icon. A stop or an exit does not.
  assert.deepEqual(['exited', 'stopped', 'failed', 'interrupted', ''].map(run => statusIcon('ended', run)), ['ended', 'ended', 'failed', 'failed', 'ended']);
  assert.equal(statusIcon('running', 'failed'), 'running');
});

test('a chat turn stays in progress without claiming recent output', () => {
  const chat = { preparation: { state: 'started', chat: true }, runStatus: 'running' };
  assert.equal(listStatusLabel('running', chat), 'chat turn in progress');
  assert.equal(listStatusText('running', chat), 'Chat turn in progress');
  assert.equal(listStatusText('running', { ...chat, runStatus: 'starting' }), 'Starting');
  assert.equal(listStatusLabel('ended', { ...chat, runStatus: 'stopped' }), 'stopped');
});

test('an end reason applies only to the run that it is about', () => {
  const seen = { run: 'run-1', text: 'exit 3' };
  assert.equal(endReasonText(seen, { id: 'run-1', status: 'exited' }), 'exit 3');
  // Another view continued the session and stopped the new terminal.
  assert.equal(endReasonText(seen, { id: 'run-2', status: 'stopped' }), 'stopped');
  assert.equal(endReasonText(null, { id: 'run-2', status: 'interrupted' }), 'interrupted');
  assert.equal(endReasonText(null, undefined), '');
});

test('a terminal that failed before its run started keeps its reason only without a run', () => {
  const seen = { run: '', text: 'exit 1' };
  assert.equal(endReasonText(seen, undefined), 'exit 1');
  assert.equal(endReasonText(seen, { id: 'run-1', status: 'exited' }), 'exited');
});

test('an ended session does not show the status of a run that is not ended', () => {
  for (const status of ['starting', 'running']) {
    assert.equal(endReasonText(null, { id: 'run-1', status }), '', status);
    assert.equal(endReasonText({ run: 'run-1', text: 'exit 3' }, { id: 'run-2', status }), '', status);
  }
});

test('Stop family stops the members with a live terminal and names the members that create their worktree', () => {
  const member = (id, status, extra = {}) => ({ id, title: id, autoTitle: '', status, ...extra });
  const family = [
    member('Parent', 'idle'),
    member('Ended', 'ended'),
    member('Draft', 'draft'),
    member('Tests', 'running'),
    member('Docs', 'running', { preparation: { state: 'creating' } }),
  ];
  const { stop, starting } = stopMembers(family);
  assert.deepEqual(stop.map(item => item.id), ['Parent', 'Tests']);
  assert.deepEqual(starting.map(item => item.id), ['Docs']);
  assert.deepEqual(stopText(family[0], stop, starting, true), {
    title: 'Stop this family?',
    summary: 'This stops 2 sessions of the family “Parent”:',
    lines: ['Parent', 'Tests · Recent output'],
    note: '“Docs” creates its worktree and has no terminal yet. It does not stop.',
    submit: 'Stop family',
  });
});

test('the Stop family text counts one session, uses derived titles, and joins several names', () => {
  const root = { title: '', autoTitle: 'Fix links', status: 'ended' };
  const untitled = { title: '', autoTitle: '', status: 'idle' };
  const starting = ['A', 'B', 'C'].map(title => ({ title, status: 'running', preparation: { state: 'creating' } }));
  assert.deepEqual(familyText(root, [untitled], []), { summary: 'This stops 1 session of the family “Fix links”:', lines: ['Untitled session'], note: '' });
  assert.equal(stopText(root, [untitled], starting.slice(0, 2), true).note, '“A” and “B” create their worktrees and have no terminals yet. They do not stop.');
  assert.equal(stopText(root, [untitled], starting, true).note, '“A”, “B”, and “C” create their worktrees and have no terminals yet. They do not stop.');
});

function familyText(root, stop, starting) {
  const { summary, lines, note } = stopText(root, stop, starting, true);
  return { summary, lines, note };
}

test('a stop from the sidebar asks first only while a session to stop is running or a member creates its worktree', () => {
  const member = (title, status, extra = {}) => ({ title, status, ...extra });
  const asks = members => {
    const { stop, starting } = stopMembers(members);
    return stopAsks(stop, starting);
  };
  assert.equal(asks([member('Review', 'idle')]), false);
  assert.equal(asks([member('Review', 'running')]), true);
  // A family stops at once when each member to stop is idle. Ended members and drafts do
  // not stop, so they do not count.
  assert.equal(asks([member('Parent', 'idle'), member('Tests', 'idle'), member('Ended', 'ended'), member('Draft', 'draft')]), false);
  assert.equal(asks([member('Parent', 'idle'), member('Tests', 'running')]), true);
  assert.equal(asks([member('Parent', 'running'), member('Tests', 'idle')]), true);
  // A member that creates its worktree does not stop, and the dialog names it.
  assert.equal(asks([member('Parent', 'idle'), member('Docs', 'running', { preparation: { state: 'creating' } })]), true);
});

test('Stop session names the session and identifies recent terminal output', () => {
  const root = { title: '', autoTitle: 'Build tide chart', status: 'running' };
  assert.deepEqual(stopMembers([root]), { stop: [root], starting: [] });
  assert.deepEqual(stopText(root, [root], [], false), {
    title: 'Stop this session?',
    summary: '“Build tide chart” · Recent output',
    lines: [],
    note: '',
    submit: 'Stop session',
  });
  // A session that creates its worktree has no terminal yet, so Stop session does not apply.
  assert.deepEqual(stopMembers([{ ...root, preparation: { state: 'creating' } }]).stop, []);
});

test('Stop session and Stop family use the same labels for chats and starts as the sidebar', () => {
  const chat = { title: 'Review', status: 'running', preparation: { state: 'started', chat: true } };
  const start = { title: 'Build', status: 'running', runStatus: 'starting' };
  assert.equal(stopText(chat, [chat], [], false).summary, '“Review” · Chat turn in progress');
  assert.deepEqual(stopText(chat, [chat, start], [], true).lines, ['Review · Chat turn in progress', 'Build · Starting']);
});

test('Stop session shows while its session has a live terminal', () => {
  const session = status => ({ title: 'Review the refactor', status });
  assert.equal(stopShows([session('running')], false), true);
  assert.equal(stopShows([session('idle')], false), true);
  assert.equal(stopShows([session('ended')], false), false);
  assert.equal(stopShows([session('draft')], false), false);
  assert.equal(stopShows([{ ...session('running'), preparation: { state: 'creating' } }], false), false);
});

test('Fork session shows only for a session that has a terminal', () => {
  assert.equal(forkShows({ status: 'running' }), true);
  assert.equal(forkShows({ status: 'idle', runStatus: 'running', preparation: { state: 'launched' } }), true);
  assert.equal(forkShows({ status: 'ended', runStatus: 'exited' }), true);
  assert.equal(forkShows({ status: 'ended', runStatus: 'interrupted' }), true);
  assert.equal(forkShows({ status: 'draft', preparation: { state: 'draft' } }), false);
  // A session that creates its worktree is running, and it has no terminal yet.
  assert.equal(forkShows({ status: 'running', preparation: { state: 'creating' } }), false);
  // A launch that stopped before its first terminal is ended, and it has no run.
  assert.equal(forkShows({ status: 'ended', preparation: { state: 'interrupted' } }), false);
  assert.equal(forkShows({ status: 'ended', runStatus: '' }), false);
});

test('Stop family shows only while a sub-session has a live terminal', () => {
  const member = (title, status, extra = {}) => ({ title, status, ...extra });
  // With only the top-level session live, Stop family would stop what Stop session stops.
  assert.equal(stopShows([member('Parent', 'running'), member('Child', 'ended')], true), false);
  assert.equal(stopShows([member('Parent', 'idle'), member('Child', 'running')], true), true);
  assert.equal(stopShows([member('Parent', 'ended'), member('Child', 'draft'), member('Tests', 'idle')], true), true);
  assert.equal(stopShows([member('Parent', 'running'), member('Docs', 'running', { preparation: { state: 'creating' } })], true), false);
  assert.equal(stopShows([member('Parent', 'ended'), member('Child', 'ended')], true), false);
});

test('Copy workspace path shows only for a started session with an existing workspace', () => {
  assert.equal(workspacePathShows({ status: 'running', workspace: '/repo', preparation: { state: 'launched' } }), true);
  assert.equal(workspacePathShows({ status: 'idle', workspace: '/wt', worktree: { state: 'active' } }), true);
  assert.equal(workspacePathShows({ status: 'ended', workspace: '/repo' }), true);
  assert.equal(workspacePathShows({ status: 'draft', workspace: '/repo', preparation: { state: 'draft' } }), false);
  assert.equal(workspacePathShows({ status: 'running', workspace: '/repo', preparation: { state: 'creating' } }), false);
  assert.equal(workspacePathShows({ status: 'ended', workspace: '/wt', worktree: { state: 'removed' } }), false);
  assert.equal(workspacePathShows({ status: 'running', workspace: '' }), false);
  assert.equal(workspacePathShows(null), false);
});

test('waiting sessions name the input and ask before stopping', () => {
  const chat = { preparation: { state: 'launched', chat: true } };
  assert.equal(listStatusText('waiting', chat), 'Needs approval');
  assert.equal(listStatusLabel('waiting', chat), 'needs approval');
  assert.equal(listStatusText('waiting', {}), 'Needs input');
  assert.equal(listStatusLabel('waiting', {}), 'needs input');
  assert.equal(stopAsks([{ status: 'waiting' }], []), true);
});
