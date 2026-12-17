import { test } from 'node:test';
import assert from 'node:assert/strict';
import { continueAction, continueSummary, defaultContinueTool, managedFolder, previewDialogError, terminalNote } from './dist/continue.js';
import { setPlugins } from './dist/plugins.js';
import { insertProblem } from './dist/composer.js';

const tools = [
  { id: 'codex', name: 'Codex', command: 'codex' },
  { id: 'plain', name: 'Plain', command: 'plain --interactive' },
];

test('a terminal explains only the selected exceptions to startup delivery and trust', () => {
  setPlugins([
    { id: 'agy', name: 'Antigravity', origin: 'builtin' },
    { id: 'example/agy', name: 'Antigravity', origin: 'external' },
    { id: 'example/steps', origin: 'external', messageStep: true },
  ]);
  assert.equal(terminalNote('', 'manual', false, true), '');
  assert.equal(terminalNote('', 'manual', true, false), 'Message stays in the editor.');
  assert.equal(terminalNote('example/steps', 'manual', true, false), 'Message stays in the editor.');
  assert.match(terminalNote('example/steps', 'argument', true, false), /waits for the CLI prompt/);
  assert.equal(terminalNote('example/steps', 'argument', false, false), '');
  assert.equal(terminalNote('example/agy', 'argument', true, true), '');
  assert.equal(terminalNote('agy', 'argument', true, false), '');
  assert.match(terminalNote('agy', 'argument', false, true), /trust this folder for this session/);
  assert.match(terminalNote('agy', 'manual', true, true), /stays.*trust/);
  assert.equal(terminalNote('', 'manual', true, false, true), 'Write a message or attach a file to start a new terminal.');
  assert.match(terminalNote('agy', 'argument', true, true, true), /attach a file.*trust/);
  assert.ok(managedFolder('/data/', '/data/worktrees/branch/subfolder'));
  assert.ok(!managedFolder('/data', '/data/worktrees'));
  assert.ok(!managedFolder('/data', '/data/worktrees-old/branch'));
});

test('only an ended, unarchived session without a live view shows Continue', () => {
  const run = { id: 'run-1' };
  assert.deepEqual(continueAction({ status: 'ended', run }, false), { visible: true, problem: '' });
  for (const status of ['running', 'idle', 'draft']) assert.equal(continueAction({ status, run }, false).visible, false, status);
  assert.equal(continueAction({ status: 'ended' }, false).visible, false, 'a session without a run');
  assert.equal(continueAction({ status: 'ended', run, archived: true }, false).visible, false, 'an archived session');
  assert.equal(continueAction({ status: 'ended', run }, true).visible, false, 'a live view');
  assert.equal(continueAction(null, false).visible, false);
});

test('viewing an earlier terminal hides Continue', () => {
  const session = { status: 'ended', run: { id: 'run-2' } };
  assert.equal(continueAction(session, false, 'run-1').visible, false);
  assert.equal(continueAction(session, false, '').visible, true);
});

test('an unavailable managed worktree keeps Continue visible with a reason', () => {
  const session = { status: 'ended', run: { id: 'run-1' } };
  assert.deepEqual(continueAction({ ...session, worktree: { state: 'ready' } }, false), { visible: true, problem: '' });
  assert.deepEqual(continueAction({ ...session, worktree: { state: 'removed' } }, false), {
    visible: true, problem: 'Worktree removed. A new terminal cannot start here.',
  });
  assert.deepEqual(continueAction({ ...session, worktree: { state: 'creating' } }, false), {
    visible: true, problem: 'Worktree unavailable. A new terminal cannot start here.',
  });
});

test('the form prefers the latest tool, then the original tool, then the default tool, then Shell', () => {
  // The preferred tools are the tool of the latest terminal, the tool of the first
  // terminal, and the default tool.
  assert.equal(defaultContinueTool(tools, ['plain', 'codex', 'codex']), 'plain', 'the latest terminal switched to another tool');
  assert.equal(defaultContinueTool(tools, ['', 'codex', 'codex']), '', 'the latest terminal used Shell');
  assert.equal(defaultContinueTool(tools, [undefined, 'plain', 'codex']), 'plain', 'an older run without a tool ID');
  assert.equal(defaultContinueTool(tools, ['removed', 'plain', 'codex']), 'plain', 'the latest tool was removed');
  assert.equal(defaultContinueTool(tools, ['removed', 'removed', 'codex']), 'codex');
  assert.equal(defaultContinueTool(tools, [undefined, undefined, 'removed']), '');
  // When Shell is off, it is no choice, and the first tool takes its place.
  assert.equal(defaultContinueTool(tools, ['', '', ''], false), tools[0].id);
  assert.equal(defaultContinueTool(tools, ['', '', 'plain'], false), 'plain');
  assert.equal(defaultContinueTool([], ['', '', ''], false), '');
});

test('a prompt goes into a loaded editor without a pending send, also next to a draft', () => {
  const ready = { loaded: true, pending: false };
  assert.equal(insertProblem(ready), undefined);
  assert.match(insertProblem({ ...ready, loaded: false }), /not ready/);
  assert.match(insertProblem({ ...ready, pending: true }), /unlock the draft/);
});

test('a passed preview hides only the error of the earlier preview', () => {
  // The error of a preview shows. A passed preview hides it.
  let error = previewDialogError({ text: '', hidden: true }, '', 'Acme has no model "x"');
  assert.deepEqual(error, { text: 'Acme has no model "x"', hidden: false });
  assert.deepEqual(previewDialogError(error, 'Acme has no model "x"', ''), { text: 'Acme has no model "x"', hidden: true });
  // Another error, such as the reason of a failed start, stays after a passed preview.
  error = { text: 'The start failed.', hidden: false };
  assert.deepEqual(previewDialogError(error, '', ''), error);
  assert.deepEqual(previewDialogError(error, 'Acme has no model "x"', ''), error);
  // A new problem replaces any error.
  assert.deepEqual(previewDialogError(error, '', 'Acme has no effort "y"'), { text: 'Acme has no effort "y"', hidden: false });
});

test('the line of a new terminal tells the profile, the choices, and the input values', () => {
  const plugin = { id: 'acme/agent', name: 'Acme', origin: 'external', program: 'acme', hasSession: true,
    models: { source: 'static', efforts: ['high'] }, permissions: [{ value: 'auto', label: 'Auto' }], inputs: [{ id: 'issue', label: 'Issue' }] };
  setPlugins([plugin], 1);
  const tool = { id: 'acme', name: 'Acme', type: 'acme/agent', profiles: [{ id: 'p1', name: 'Daily', model: 'opus', effort: 'high', permission: 'auto' }] };
  const daily = { model: 'opus', effort: 'high', permission: 'auto' };
  assert.equal(continueSummary(tool, plugin, daily, { issue: 'ORB-142' }), 'Daily · opus · High · Auto · Issue ORB-142');
  // Choices that match no profile show without a profile name. An empty input shows nothing.
  assert.equal(continueSummary(tool, plugin, { ...daily, permission: '' }, {}), 'opus · High');
  assert.equal(continueSummary(tool, plugin, { model: '', effort: '', permission: '' }, {}), 'CLI default');
  // Shell and a tool without options have no choices.
  assert.equal(continueSummary(undefined, undefined, { model: '', effort: '', permission: '' }, {}), '');
  setPlugins([], 2);
});
