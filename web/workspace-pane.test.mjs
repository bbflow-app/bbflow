import { test } from 'node:test';
import assert from 'node:assert/strict';
import { WorkspacePane } from './dist/workspace-pane.js';

// A small fake DOM. It has only the parts that the pane uses.
class Node {
  hidden = false;
  dataset = {};
  style = { setProperty(key, value) { this[key] = value; } };
  attributes = new Map();
  // The shown width and the CSS minimum width.
  width = 400;
  minWidth = '0px';
  // The CSS gives the pane --narrow when the main area cannot hold the page and the pane.
  narrow = false;
  addEventListener(name, handler) { this[name] = handler; }
  setAttribute(key, value) { this.attributes.set(key, value); }
  getBoundingClientRect() { return { width: this.width }; }
}

// The views with a button in the view switch. Search has only its icon.
const views = ['messages', 'changes', 'files', 'terminal'];
const ids = ['session-view', 'home', 'workspace-pane', 'workspace-divider', 'search-pane', 'search-close', 'pane-search', 'diff-pane', 'side-terminal', 'side-close',
  'messages-pane', 'sent-close', 'view-switch', 'view-session', ...views.flatMap(view => [`pane-${view}`, `view-${view}`])];

function setup() {
  const nodes = Object.fromEntries(ids.map(id => [id, new Node()]));
  // The page shows a session. Home is hidden.
  nodes.home.hidden = true;
  globalThis.HTMLElement = globalThis.HTMLButtonElement = Node;
  globalThis.window = { addEventListener() {} };
  globalThis.document = { getElementById: id => nodes[id] };
  globalThis.getComputedStyle = node => ({ minWidth: node.minWidth, getPropertyValue: name => (name === '--narrow' && node.narrow ? ' 1' : '') });
  // Fake views. Each one keeps its session and its last shown state. A real view that is
  // shown when it selects a session can load data or join a shell for the wrong session.
  // Thus each fake records the sessions that it selected while shown.
  const changes = {
    session: '', shown: false, scope: undefined, selectedWhileShown: [],
    select(session) { if (this.shown) this.selectedWhileShown.push(session); this.session = session; },
    setShown(open, scope) { this.shown = open; if (scope) this.scope = scope; },
  };
  const terminal = {
    session: '', shown: false, click: false, selectedWhileShown: [],
    select(session) { if (this.shown) this.selectedWhileShown.push(session); this.session = session; },
    setShown(shown, click) { this.shown = shown; this.click = shown && click; },
  };
  const messages = {
    session: '', shown: false, selectedWhileShown: [],
    select(session) { if (this.shown) this.selectedWhileShown.push(session); this.session = session; },
    setShown(shown) { this.shown = shown; },
  };
  const search = { shown: false, click: false, setShown(shown, click) { this.shown = shown; this.click = shown && click; } };
  const pane = new WorkspacePane(changes, terminal, messages, search);
  // Return the pressed view, or closed when the pane is hidden.
  const shown = () => {
    if (nodes['workspace-pane'].hidden) return 'closed';
    return ['search', ...views].find(view => nodes[`pane-${view}`].attributes.get('aria-pressed') === 'true');
  };
  const click = view => nodes[`pane-${view}`].onclick();
  return { nodes, pane, changes, terminal, messages, search, shown, click };
}

test('each session shows its own view, and a session not shown yet starts with a closed pane', () => {
  const { pane, changes, shown, click } = setup();
  pane.select('a');
  assert.equal(shown(), 'closed');
  click('terminal');
  assert.equal(shown(), 'terminal');

  pane.select('b');
  assert.equal(shown(), 'closed', 'a new session does not take the view of the previous session');
  click('files');
  assert.equal(shown(), 'files');

  pane.select('a');
  assert.equal(shown(), 'terminal');
  pane.select('b');
  assert.equal(shown(), 'files');
  pane.select('c');
  assert.equal(shown(), 'closed');

  // The button of a file in Files opens Changes only for the selected session.
  pane.select('b');
  changes.openChanges();
  assert.equal(shown(), 'changes');
  pane.select('a');
  assert.equal(shown(), 'terminal');
});

test('a click on the pressed icon or on the close button closes the pane of that session only', () => {
  const { nodes, pane, changes, shown, click } = setup();
  pane.select('a');
  click('terminal');
  pane.select('b');
  click('changes');

  pane.select('a');
  click('terminal');
  assert.equal(shown(), 'closed');
  pane.select('b');
  assert.equal(shown(), 'changes');
  nodes['side-close'].onclick();
  assert.equal(shown(), 'closed');
  click('files');
  changes.close();
  assert.equal(shown(), 'closed');

  pane.select('a');
  assert.equal(shown(), 'closed');
  pane.select('b');
  assert.equal(shown(), 'closed');
});

test('the view switch shows the session or one view, and does not show without a session', () => {
  const { nodes, pane, terminal, shown } = setup();
  // The pressed button of the switch.
  const pressed = () => ['session', ...views].filter(name => nodes[`view-${name}`].attributes.get('aria-pressed') === 'true');
  pane.select('a');
  assert.equal(nodes['view-switch'].hidden, false);
  assert.deepEqual(pressed(), ['session']);

  nodes['view-changes'].onclick();
  assert.equal(shown(), 'changes');
  assert.deepEqual(pressed(), ['changes']);
  nodes['view-changes'].onclick();
  assert.equal(shown(), 'changes', 'a second click keeps the view');
  nodes['view-terminal'].onclick();
  assert.equal(shown(), 'terminal');
  assert.equal(nodes['pane-terminal'].attributes.get('aria-label'), 'Hide shell');
  assert.equal(terminal.click, true, 'a click on Shell can start a shell');
  assert.deepEqual(pressed(), ['terminal']);
  nodes['view-session'].onclick();
  assert.equal(shown(), 'closed');
  assert.deepEqual(pressed(), ['session']);

  // The icons and the switch show the same state.
  nodes['pane-files'].onclick();
  assert.deepEqual(pressed(), ['files']);
  pane.select('');
  assert.equal(nodes['view-switch'].hidden, true);
  pane.select('a');
  assert.deepEqual(pressed(), ['files']);
});

test('a draft or the home page shows only Search and keeps the state of each session', () => {
  const { nodes, pane, search, shown, click } = setup();
  pane.select('a');
  click('changes');
  pane.select('');
  assert.equal(shown(), 'closed');
  for (const view of views) assert.equal(nodes[`pane-${view}`].hidden, true, view);
  assert.equal(nodes['pane-search'].hidden, false);
  click('terminal');
  assert.equal(shown(), 'closed', 'an icon click without a session does not open a view of a session');
  pane.show('messages');
  assert.equal(shown(), 'closed');

  // The pages without a session share one state.
  click('search');
  assert.equal(shown(), 'search');
  assert.deepEqual([search.shown, search.click], [true, true]);
  assert.deepEqual([nodes['search-pane'].hidden, nodes['diff-pane'].hidden], [false, true]);
  pane.select('');
  assert.equal(shown(), 'search');

  pane.select('a');
  for (const view of ['search', ...views]) assert.equal(nodes[`pane-${view}`].hidden, false, view);
  assert.equal(shown(), 'changes');
  assert.equal(search.shown, false);
  assert.equal(nodes['diff-pane'].hidden, false);
  assert.equal(nodes['side-terminal'].hidden, true);
  assert.equal(nodes['search-pane'].hidden, true);

  pane.select('');
  nodes['search-close'].onclick();
  assert.equal(shown(), 'closed');
  assert.equal(search.shown, false);
});

test('the search icon shows Search with its shortcut, and only a click moves the focus to the search field', () => {
  const { nodes, pane, search, shown, click } = setup();
  pane.select('a');
  assert.equal(nodes['pane-search'].dataset.tip, 'Search history (⌘⇧F or Ctrl+Shift+F)');
  click('search');
  assert.equal(shown(), 'search');
  assert.equal(nodes['pane-search'].attributes.get('aria-label'), 'Search history');
  assert.equal(nodes['pane-search'].attributes.get('aria-pressed'), 'true');
  assert.equal(search.click, true);
  // The view switch has no Search button. Its session button is not pressed.
  assert.equal(nodes['view-session'].attributes.get('aria-pressed'), 'false');
  click('search');
  assert.equal(shown(), 'closed');

  // The shortcut, a project menu, and a jump that did not find its row show the view.
  pane.show('search');
  assert.deepEqual([shown(), search.shown, search.click], ['search', true, false]);
  click('messages');
  assert.equal(search.shown, false);
});

test('covers tells when the open pane takes the place of the page', () => {
  const { nodes, pane, click } = setup();
  pane.select('a');
  assert.equal(pane.covers(), false, 'a closed pane covers nothing');
  click('search');
  assert.equal(pane.covers(), false, 'a wide main area shows the page beside the pane');
  nodes['workspace-pane'].narrow = true;
  assert.equal(pane.covers(), true);
  click('search');
  assert.equal(pane.covers(), false);
});

test('in a narrow main area, a change to a page without a session shows that page', () => {
  const { nodes, pane, shown, click } = setup();
  // In a wide main area, Search stays beside Home and drafts.
  pane.select('');
  click('search');
  pane.select('');
  assert.equal(shown(), 'search');
  // In a narrow main area, the selected page shows.
  nodes['workspace-pane'].narrow = true;
  pane.select('');
  assert.equal(shown(), 'closed');
  click('search');
  pane.select('a');
  click('search');
  pane.select('');
  assert.equal(shown(), 'closed', 'Home after a session shows Home');
  // A session keeps its own view.
  pane.select('a');
  assert.equal(shown(), 'search');
});

test('a jump from Search to another session gives that session the Search view or a closed pane', () => {
  const { pane, shown, click } = setup();
  pane.select('b');
  click('changes');
  pane.select('a');
  click('search');
  // A wide main area keeps the pane open, so the next session shows Search too.
  pane.follow('b');
  pane.select('b');
  assert.equal(shown(), 'search');

  // A narrow main area closed the pane for the jump, so the next session shows its terminal.
  pane.select('c');
  click('files');
  pane.select('b');
  pane.close();
  pane.follow('c');
  pane.select('c');
  assert.equal(shown(), 'closed');
  // A jump inside the session keeps its state.
  click('search');
  pane.follow('c');
  assert.equal(shown(), 'search');
});

test('the views hide before they select the next session, then show the view of that session', () => {
  const { pane, changes, terminal, click } = setup();
  pane.select('a');
  click('terminal');
  assert.deepEqual([changes.shown, terminal.shown, terminal.click], [false, true, true]);

  // Session b has a closed pane. The terminal view does not join a shell of session b.
  pane.select('b');
  assert.deepEqual([changes.session, terminal.session], ['b', 'b']);
  assert.deepEqual([changes.shown, terminal.shown], [false, false]);

  click('files');
  assert.deepEqual([changes.shown, changes.scope, terminal.shown], [true, 'files', false]);

  // Session a shows its terminal again. The view joins the shell without a click.
  pane.select('a');
  assert.deepEqual([changes.session, terminal.session], ['a', 'a']);
  assert.deepEqual([changes.shown, terminal.shown, terminal.click], [false, true, false]);

  // Session b shows Files again.
  pane.select('b');
  assert.deepEqual([changes.shown, changes.scope, terminal.shown], [true, 'files', false]);

  assert.deepEqual(changes.selectedWhileShown, [], 'the Changes and Files view was shown when it selected a session');
  assert.deepEqual(terminal.selectedWhileShown, [], 'the Shell view was shown when it selected a session');
});

test('the Messages view shows only its own panel, and show and close work without a click on an icon', () => {
  const { nodes, pane, changes, terminal, messages, shown } = setup();
  pane.select('a');
  // The label of the message bar shows the view.
  pane.show('messages');
  assert.equal(shown(), 'messages');
  assert.deepEqual([changes.shown, terminal.shown, messages.shown], [false, false, true]);
  assert.deepEqual([nodes['diff-pane'].hidden, nodes['side-terminal'].hidden, nodes['messages-pane'].hidden], [true, true, false]);
  assert.equal(nodes['view-messages'].attributes.get('aria-pressed'), 'true');

  nodes['pane-changes'].onclick();
  assert.deepEqual([changes.shown, messages.shown], [true, false]);
  assert.deepEqual([nodes['diff-pane'].hidden, nodes['messages-pane'].hidden], [false, true]);

  // Session b has a closed pane. The view selects the session while it is hidden.
  pane.show('messages');
  pane.select('b');
  assert.deepEqual([messages.session, messages.shown], ['b', false]);
  pane.select('a');
  assert.deepEqual([messages.session, messages.shown], ['a', true]);
  assert.deepEqual(messages.selectedWhileShown, [], 'the Messages view was shown when it selected a session');

  // A jump to a message closes the pane when the pane hides the session.
  pane.close();
  assert.equal(shown(), 'closed');
  assert.equal(messages.shown, false);
  nodes['sent-close'].onclick();
  assert.equal(shown(), 'closed');
});

test('the arrow keys change the preferred width inside the widths that the row can show', () => {
  const { nodes } = setup();
  const pane = nodes['workspace-pane'];
  const session = nodes['session-view'];
  const divider = nodes['workspace-divider'];
  pane.minWidth = '320px';
  session.minWidth = '360px';
  const key = name => {
    let prevented = false;
    divider.onkeydown({ key: name, preventDefault() { prevented = true; } });
    return prevented;
  };

  // The session has 40 px more than its minimum width. The pane can take all of it.
  session.width = 400;
  assert.equal(key('ArrowLeft'), true);
  assert.equal(pane.style['--pane-width'], '420px');
  // The session has only 10 px to spare. The pane stops at 410 px.
  session.width = 370;
  key('ArrowLeft');
  assert.equal(pane.style['--pane-width'], '410px');
  // A step to the right stops at the minimum width of the pane.
  pane.width = 330;
  key('ArrowRight');
  assert.equal(pane.style['--pane-width'], '320px');
  assert.equal(key('Enter'), false, 'other keys keep their default action');
});

test('returning by keyboard restores focus only in the same session', () => {
  const { pane, nodes } = setup();
  pane.select('a');
  const editor = new Node();
  let focused = 0;
  editor.focus = () => focused++;
  editor.isConnected = true;
  nodes['session-view'].focusin({ target: editor });
  pane.show('changes');
  nodes['view-session'].onclick({ detail: 0 });
  assert.equal(focused, 1);
  pane.show('files');
  nodes['view-session'].onclick({ detail: 1 });
  pane.select('b');
  pane.show('files');
  nodes['view-session'].onclick({ detail: 0 });
  assert.equal(focused, 1);
});

test('the chat switch names Chat and leaves out Messages only for a chat', () => {
  const { nodes, pane } = setup();
  pane.select('a');
  pane.setChat(true);
  assert.equal(nodes['view-session'].textContent, 'Chat');
  assert.equal(nodes['view-messages'].hidden, true);
  pane.setChat(false);
  assert.equal(nodes['view-session'].textContent, 'Terminal');
  assert.equal(nodes['view-messages'].hidden, false);
});
