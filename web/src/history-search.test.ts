import { test } from 'node:test';
import assert from 'node:assert/strict';
import { HistorySearch, showButton } from './history-search.js';
import { mountPage, node } from './test/page.js';
import type { HistoryContext, HistoryHit, TerminalInfo, ServerInfo, call } from './protocol.js';
import type { RequestFor, Replies } from './gen/api.js';
import type { RowTarget } from './row-jump.js';
import type { SearchPage } from './history-search.js';

const server: ServerInfo = { pid: 1, executable: '', protocol: 'test', instance: 'test', port: 1234, dataDir: '/fixture' };
const terminal = (number: number): TerminalInfo => ({ number, run: `own-run-${number}`, tool: '', status: number === 1 ? 'exited' : 'running', started: '', ended: '', inputs: {} });
const context = { before: '<script>before</script> ', match: 'needle', after: ' after', moreBefore: true, moreAfter: true };
const hit = ({ row = 1, terminal = 1, session = 'own', title = 'Example', text = context, chat = false } = {}) => ({
  anchor: { session, run: `${session}-run-${terminal}`, row, offset: 0, length: 6, text: 'needle' },
  title, workspace: '/fixture', terminal, tool: 'Shell', created: '2026-10-28T12:00:00Z', context: text, ...(chat ? { chat } : {}) });
const tick = async () => { await Promise.resolve(); await Promise.resolve(); };

// page is the first page of the view, or null for a view that has not selected a page.
function setup({ fine = true, page = { session: 'own', project: 'project', projectName: 'bbflow' } }: { fine?: boolean; page?: SearchPage | null } = {}) {
  mountPage();
  const nodes = {
    'search-form': node<HTMLFormElement>('search-form'), 'search-query': node<HTMLInputElement>('search-query'),
    'search-scope': node<HTMLSelectElement>('search-scope'), 'search-status': node('search-status'),
    'search-results': node('search-results'), 'search-list': node('search-list'), 'search-more': node<HTMLButtonElement>('search-more'),
  };
  Object.defineProperty(nodes['search-results'], 'clientHeight', { value: 100, writable: true });
  Object.assign(globalThis, { matchMedia: () => ({ matches: fine }) });
  type Request = RequestFor<'history-search' | 'history-context'>;
  type Page = Pick<Replies['history-search'], 'matches' | 'more'> & Partial<Replies['history-search']>;
  const pending: { request: Request & { search?: RequestFor<'history-search'>['search']; context?: RequestFor<'history-context'>['context'] };
    signal: AbortSignal; resolve(result: Page | HistoryContext): void; reject(error: Error): void }[] = [];
  const send = ((_target: ServerInfo, request: Request, signal: AbortSignal) =>
    new Promise<Page | HistoryContext>((resolve, reject) => pending.push({ request, signal, resolve, reject }))) as typeof call;
  const jumps: RowTarget[] = [], reveals: boolean[] = [], turns: HistoryHit[] = [];
  const host: { terminals: TerminalInfo[]; shown: TerminalInfo | undefined } = { terminals: [], shown: undefined };
  const search = new HistorySearch(() => server, { show: target => jumps.push(target), showTurn: hit => turns.push(hit), reveal: () => reveals.push(true), terminals: () => host.terminals, shown: () => host.shown }, send);
  if (page) search.select(page);
  search.setShown(true);
  const submit = (query: string) => {
    nodes['search-query'].value = query;
    nodes['search-form'].dispatchEvent(new window.Event('submit', { cancelable: true }));
  };
  const results = () => [...nodes['search-list'].querySelectorAll<HTMLElement>('.search-result')];
  const headings = () => [...nodes['search-list'].querySelectorAll<HTMLElement>('.search-terminal')];
  const go = (index: number) => results()[index]!.querySelector<HTMLButtonElement>('.search-go')!;
  return { nodes, pending, search, submit, jumps, reveals, turns, host, results, headings, go };
}

test('search renders plain text and appends cursor pages in oldest-first order', async () => {
  const { nodes, pending, submit, results } = setup();
  submit('needle');
  assert.deepEqual(pending[0]!.request.search, { query: 'needle', scope: 'session', session: 'own', matchCase: false });
  const cursor = { run: 3, row: 2 };
  pending[0]!.resolve({ matches: [hit({ row: 1 }), hit({ row: 2 })], more: true, cursor });
  await tick();
  // The list reads no context. Each result shows its snippet.
  assert.equal(pending.length, 1);
  assert.match(nodes['search-status'].textContent, /2 results loaded · Oldest first/);
  const snippet = results()[0]!.querySelector<HTMLElement>('.search-snippet')!;
  assert.equal(snippet.textContent, '…<script>before</script> needle after…');
  assert.equal(snippet.querySelectorAll('script').length, 0);
  assert.equal(snippet.querySelectorAll('mark').length, 1);
  assert.equal(nodes['search-more'].hidden, false);
  nodes['search-more'].click();
  assert.deepEqual(pending[1]!.request.search, { query: 'needle', scope: 'session', session: 'own', matchCase: false, cursor });
  pending[1]!.resolve({ matches: [hit({ row: 3, terminal: 2 })], more: false });
  await tick();
  assert.equal(results().length, 3);
  assert.equal(nodes['search-more'].hidden, true);
  assert.match(nodes['search-status'].textContent, /^3 results · Oldest first/);
});

test('a heading names each terminal, and outside This session it names the session first', async () => {
  const { nodes, pending, submit, headings } = setup();
  submit('needle');
  pending[0]!.resolve({ matches: [hit({ row: 1 }), hit({ row: 2 }), hit({ row: 1, terminal: 2 })], more: true });
  await tick();
  assert.deepEqual(headings().map(heading => heading.querySelector<HTMLElement>('.search-terminal-names')!.textContent), ['Terminal 1 · Shell', 'Terminal 2 · Shell']);
  // A later page continues the heading of the last terminal.
  nodes['search-more'].click();
  pending[1]!.resolve({ matches: [hit({ row: 5, terminal: 2 }), hit({ row: 1, session: 'other', title: 'Other' })], more: false });
  await tick();
  assert.equal(headings().length, 3);

  nodes['search-scope'].value = 'all';
  nodes['search-scope'].dispatchEvent(new window.Event('change'));
  pending[2]!.resolve({ matches: [hit({ row: 1, title: '' }), hit({ row: 1, session: 'other', title: 'Other' })], more: false });
  await tick();
  const names = headings().map(heading => [...heading.querySelector<HTMLElement>('.search-terminal-names')!.children].map(child => child.textContent));
  assert.deepEqual(names, [['Untitled session', 'Terminal 1 · Shell'], ['Other', 'Terminal 1 · Shell']]);
});

test('the menu of a project searches that project, also on a page without a session', () => {
  const { nodes, pending, search, submit } = setup();
  const own = nodes['search-scope'].querySelector<HTMLOptionElement>('option[value="session"]')!;
  const project = nodes['search-scope'].querySelector<HTMLOptionElement>('option[value="project"]')!;
  assert.deepEqual([own.disabled, project.disabled, project.textContent], [false, false, 'bbflow']);
  submit('needle');
  // Home has no This session, so the search changes to All sessions when the view shows.
  search.select({});
  search.setShown(true);
  assert.equal(nodes['search-scope'].value, 'all');
  assert.deepEqual([own.disabled, project.disabled, project.textContent], [true, true, 'This project']);
  search.searchProject('other', 'Docs');
  assert.equal(nodes['search-scope'].value, 'project');
  assert.deepEqual([project.disabled, project.textContent], [false, 'Docs']);
  assert.deepEqual(pending.at(-1)!.request.search, { query: 'needle', scope: 'project', project: 'other', matchCase: false });
  // The option keeps the project of the search while the page changes.
  search.select({ session: 'own', project: 'project', projectName: 'bbflow' });
  assert.equal(project.textContent, 'Docs');
  // Another scope gives the option the project of the page again.
  nodes['search-scope'].value = 'all';
  nodes['search-scope'].dispatchEvent(new window.Event('change'));
  assert.equal(project.textContent, 'bbflow');
  assert.deepEqual(pending.at(-1)!.request.search, { query: 'needle', scope: 'all', matchCase: false });
});

test('the project option follows a rename and a removal of its project', () => {
  const { nodes, pending, search, submit } = setup();
  const scope = nodes['search-scope'];
  const project = scope.querySelector<HTMLOptionElement>('option[value="project"]')!;
  submit('needle');
  // A rename of the project of the page.
  search.projectsChanged([{ id: 'project', name: 'Renamed' }, { id: 'other', name: 'Docs' }]);
  assert.deepEqual([project.disabled, project.textContent], [false, 'Renamed']);
  // A search of another project follows a rename of that project. A rename does not
  // search again.
  search.searchProject('other', 'Docs');
  search.projectsChanged([{ id: 'project', name: 'Renamed' }, { id: 'other', name: 'Docs 2' }]);
  assert.equal(project.textContent, 'Docs 2');
  assert.equal(pending.length, 2);
  // The removal of the searched project changes the search to All sessions.
  search.projectsChanged([{ id: 'project', name: 'Renamed' }]);
  assert.equal(scope.value, 'all');
  assert.deepEqual(pending.at(-1)!.request.search, { query: 'needle', scope: 'all', matchCase: false });
  assert.equal(project.textContent, 'Renamed');
  // The removal of the project of the page leaves no project to select.
  search.projectsChanged([]);
  assert.deepEqual([project.disabled, project.textContent], [true, 'This project']);
});

test('a browser tab that opens on a page without a session searches all sessions', () => {
  const { nodes, pending, submit } = setup({ page: null });
  assert.equal(nodes['search-scope'].value, 'all');
  assert.equal(nodes['search-scope'].querySelector<HTMLOptionElement>('option[value="session"]')!.disabled, true);
  submit('needle');
  assert.deepEqual(pending.at(-1)!.request.search, { query: 'needle', scope: 'all', matchCase: false });
});

test('This session follows the selected session, and a hidden view searches when it shows', async () => {
  const { nodes, pending, search, submit, results } = setup();
  submit('needle');
  pending[0]!.resolve({ matches: [hit()], more: false });
  await tick();
  search.setShown(false);
  search.select({ session: 'other' });
  assert.equal(pending.length, 1, 'a hidden view does not search');
  assert.equal(results().length, 1);
  search.setShown(true);
  assert.deepEqual(pending[1]!.request.search, { query: 'needle', scope: 'session', session: 'other', matchCase: false });
  // The same session, or a search of all sessions, does not search again.
  search.select({ session: 'other' });
  nodes['search-scope'].value = 'all';
  nodes['search-scope'].dispatchEvent(new window.Event('change'));
  search.select({ session: 'third' });
  search.setShown(true);
  assert.equal(pending.length, 3);
});

test('a return to the session of the results keeps them, with their scroll position and their mark', async () => {
  const { nodes, pending, search, submit, results, go } = setup();
  submit('needle');
  pending[0]!.resolve({ matches: [hit({ row: 1 }), hit({ row: 2 })], more: false });
  await tick();
  go(1).click();
  const area = nodes['search-results'];
  area.scrollTop = 40;
  area.dispatchEvent(new window.Event('scroll'));
  // Another session opens without the view. Then the first session opens again.
  search.setShown(false);
  search.select({ session: 'other' });
  search.select({ session: 'own', project: 'project', projectName: 'bbflow' });
  area.scrollTop = 0;
  search.setShown(true);
  assert.equal(pending.length, 1);
  assert.equal(area.scrollTop, 40);
  assert.deepEqual(results().map(result => result.classList.contains('current')), [false, true]);
});

test('This session changes to All sessions only while the view shows on a page without a session', async () => {
  const { nodes, pending, search, submit, go } = setup();
  const scope = nodes['search-scope'];
  submit('needle');
  pending[0]!.resolve({ matches: [hit()], more: false });
  await tick();
  // Settings without the view, then the session again. The scope and the results stay.
  search.setShown(false);
  search.select({});
  assert.equal(scope.value, 'session');
  search.select({ session: 'own', project: 'project', projectName: 'bbflow' });
  search.setShown(true);
  assert.deepEqual([scope.value, pending.length], ['session', 1]);
  // The view shows on Home, so the search reads all sessions.
  search.select({});
  search.setShown(true);
  assert.equal(scope.value, 'all');
  assert.deepEqual(pending[1]!.request.search, { query: 'needle', scope: 'all', matchCase: false });
  // The next session returns to This session.
  search.select({ session: 'other' });
  search.setShown(true);
  assert.equal(scope.value, 'session');
  assert.deepEqual(pending[2]!.request.search, { query: 'needle', scope: 'session', session: 'other', matchCase: false });
  // After Show in terminal on a result of All sessions, the jump to the session of the
  // result keeps the scope and the results.
  search.select({});
  search.setShown(true);
  pending[3]!.resolve({ matches: [hit({ session: 'third' })], more: false });
  await tick();
  go(0).click();
  search.select({ session: 'third' });
  search.setShown(true);
  assert.deepEqual([scope.value, pending.length], ['all', 4]);
  // A scope that the user selects after the change stays too. A draft has a project.
  scope.value = 'session';
  scope.dispatchEvent(new window.Event('change'));
  search.select({ project: 'project', projectName: 'bbflow' });
  search.setShown(true);
  assert.equal(scope.value, 'all');
  scope.value = 'project';
  scope.dispatchEvent(new window.Event('change'));
  search.select({ session: 'own', project: 'project', projectName: 'bbflow' });
  assert.equal(scope.value, 'project');
});

test('the view tells whether it has the keyboard focus, so that a jump leaves the focus there', async () => {
  const { nodes, pending, search, submit, go } = setup();
  submit('needle');
  pending[0]!.resolve({ matches: [hit()], more: false });
  await tick();
  go(0).focus();
  assert.equal(search.hasFocus(), true);
  nodes['search-query'].focus();
  assert.equal(search.hasFocus(), true);
  node('settings-open').focus();
  assert.equal(search.hasFocus(), false);
  // A narrow main area closes the pane for a jump. A hidden view has no focus.
  go(0).focus();
  search.setShown(false);
  assert.equal(search.hasFocus(), false);
});

test('query changes cancel obsolete searches, and a hidden view keeps its results', async () => {
  const { nodes, pending, search, submit, results } = setup();
  submit('old');
  submit('new');
  assert.equal(pending[0]!.signal.aborted, true);
  pending[1]!.resolve({ matches: [hit({ terminal: 2 })], more: false });
  await tick();
  pending[0]!.resolve({ matches: [hit({ terminal: 1 })], more: false });
  await tick();
  assert.match(nodes['search-list'].textContent, /Terminal 2/);
  assert.doesNotMatch(nodes['search-list'].textContent, /Terminal 1/);
  submit('pending');
  // A hidden view lets its search finish.
  search.setShown(false);
  assert.equal(pending[2]!.signal.aborted, false);
  pending[2]!.resolve({ matches: [hit({ terminal: 3 })], more: false });
  await tick();
  search.setShown(true);
  assert.equal(pending.length, 3);
  assert.match(results()[0]!.textContent, /needle/);
  assert.match(nodes['search-list'].textContent, /Terminal 3/);
  // Typed text starts a new search after a pause.
  nodes['search-query'].value = 'typed';
  nodes['search-query'].dispatchEvent(new window.Event('input'));
  assert.equal(results().length, 0);
  assert.match(nodes['search-status'].textContent, /Search text changed/);
});

test('an incomplete scan can continue with no matches and retains its cursor after a temporary error', async () => {
  const { nodes, pending, submit } = setup();
  submit('needle');
  const cursor = { run: 7, row: 100001 };
  pending[0]!.resolve({ matches: [], more: true, incomplete: true, cursor });
  await tick();
  assert.match(nodes['search-status'].textContent, /Search incomplete/);
  assert.equal(nodes['search-more'].textContent, 'Continue search');
  assert.equal(nodes['search-more'].hidden, false);
  nodes['search-more'].click();
  assert.deepEqual(pending[1]!.request.search?.cursor, cursor);
  pending[1]!.reject(new Error('Connection failed.'));
  await tick();
  assert.match(nodes['search-status'].textContent, /Cannot search history: Connection failed/);
  nodes['search-more'].click();
  assert.deepEqual(pending[2]!.request.search?.cursor, cursor);
  pending[2]!.resolve({ matches: [], more: false, incomplete: false });
  await tick();
  assert.equal(nodes['search-more'].hidden, true);
  assert.match(nodes['search-status'].textContent, /No matching output/);
});

test('a stopped incomplete page offers retry and uses the singular result label', async () => {
  const { nodes, pending, submit } = setup();
  submit('needle');
  pending[0]!.resolve({ matches: [hit()], more: false, incomplete: true });
  await tick();
  assert.match(nodes['search-status'].textContent, /1 result loaded/);
  assert.doesNotMatch(nodes['search-status'].textContent, /1 results/);
  assert.match(nodes['search-status'].textContent, /No progress/);
  assert.equal(nodes['search-more'].hidden, false);
  assert.equal(nodes['search-more'].textContent, 'Retry search');
});

test('retry after a stopped page retains the attempted cursor', async () => {
  const { nodes, pending, submit, results } = setup();
  const cursor = { run: 19, row: 3 };
  submit('needle');
  pending[0]!.resolve({ matches: [hit()], more: true, cursor });
  await tick();
  nodes['search-more'].click();
  assert.deepEqual(pending[1]!.request.search?.cursor, cursor);
  pending[1]!.resolve({ matches: [], more: false, incomplete: true });
  await tick();
  assert.equal(results().length, 1);
  assert.equal(nodes['search-more'].textContent, 'Retry search');
  nodes['search-more'].click();
  assert.deepEqual(pending[2]!.request.search?.cursor, cursor);
  pending[2]!.resolve({ matches: [hit({ row: 2 })], more: false });
  await tick();
  assert.equal(results().length, 2);
  assert.equal(nodes['search-more'].hidden, true);
});

test('the status tells that earlier terminals are not ready for search', async () => {
  const { nodes, pending, submit } = setup();
  submit('needle');
  pending[0]!.resolve({ matches: [], more: false, preparing: true });
  await tick();
  assert.match(nodes['search-status'].textContent, /No matching output.*Some earlier terminals are not ready for search yet/);
  submit('other');
  pending[1]!.resolve({ matches: [hit()], more: false, preparing: false });
  await tick();
  assert.doesNotMatch(nodes['search-status'].textContent, /not ready/);
});

test('Show in terminal gives the line of the match with its nearest lines and marks the result', async () => {
  const { pending, submit, jumps, results, go } = setup();
  submit('needle');
  const text = { before: 'a\nb\nc\nthe ', match: 'needle', after: ' row\nd\ne\nf', moreBefore: true, moreAfter: true };
  pending[0]!.resolve({ matches: [hit({ row: 4, terminal: 2, text }), hit({ row: 9, terminal: 2 })], more: false });
  await tick();
  go(0).click();
  assert.deepEqual(jumps, [{ session: 'own', run: 'own-run-2', terminal: 2, title: 'Example', workspace: '/fixture',
    before: ['b', 'c'], lead: 'the ', match: 'needle', tail: ' row', after: ['d', 'e'], cutStart: false, cutEnd: false, later: 0 }]);
  assert.deepEqual(results().map(result => result.classList.contains('current')), [true, false]);
  assert.equal(results()[0]!.getAttribute('aria-current'), 'true');
  go(1).click();
  assert.deepEqual(results().map(result => result.classList.contains('current')), [false, true]);
  assert.equal(results()[0]!.getAttribute('aria-current'), null);
});

test('Show in terminal tells when the context ends inside the line of the match', async () => {
  const { pending, submit, jumps, go } = setup();
  submit('needle');
  // The context has no line break on either side, and more rows on both sides.
  const long = { before: 'part of a long line ', match: 'needle', after: ' and more of it', moreBefore: true, moreAfter: true };
  // The line ends in the context, and the terminal has no more rows after it.
  const ended = { before: 'a\nthe ', match: 'needle', after: ' row', moreBefore: true, moreAfter: false };
  // A match without other rows.
  const alone = { before: '', match: 'needle', after: '', moreBefore: false, moreAfter: false };
  pending[0]!.resolve({ matches: [hit({ text: long }), hit({ row: 2, text: ended }), hit({ row: 3, text: alone })], more: false });
  await tick();
  for (const index of [0, 1, 2]) go(index).click();
  assert.deepEqual(jumps.map(jump => [jump.cutStart, jump.cutEnd]), [[true, true], [false, false], [false, false]]);
  assert.deepEqual([jumps[2]!.before, jumps[2]!.lead, jumps[2]!.tail, jumps[2]!.after], [[], '', '', []]);
});

test('Show in terminal counts the copies of a result below it in the same terminal', async () => {
  const { nodes, pending, submit, jumps, go } = setup();
  submit('part5');
  // The same reply to three messages, and a line with another line below it.
  const reply = { before: '- Search "period"\n  1 matches\n- Read internal/orbit/', match: 'part5', after: '.go\n  62 lines\n- Search "period"', moreBefore: true, moreAfter: true };
  const other = { ...reply, after: '.go\n  63 lines\n- Search "period"' };
  // Spaces do not count, as in the search of the terminal rows.
  const indented = { ...reply, before: '- Search "period"\n    1 matches\n  - Read internal/orbit/' };
  pending[0]!.resolve({ matches: [hit({ row: 16, text: reply }), hit({ row: 30, text: other }), hit({ row: 55, text: indented }), hit({ row: 96, text: reply }),
    hit({ row: 5, terminal: 2, text: reply })], more: true, cursor: { run: 1, row: 6 } });
  await tick();
  for (const index of [0, 1, 2, 3, 4]) go(index).click();
  assert.deepEqual(jumps.map(jump => jump.later), [2, 0, 1, 0, 0]);
  // A copy on a later page counts after that page loads.
  nodes['search-more'].click();
  pending[1]!.resolve({ matches: [hit({ row: 40, terminal: 2, text: reply })], more: false });
  await tick();
  go(4).click();
  assert.equal(jumps.at(-1)!.later, 1);
});

test('a result of another terminal names that terminal, and the heading of the shown terminal says so', async () => {
  const { pending, search, submit, host, headings, go } = setup();
  host.terminals = [terminal(1), terminal(2)];
  host.shown = host.terminals[1];
  submit('needle');
  pending[0]!.resolve({ matches: [hit({ terminal: 1 }), hit({ terminal: 2 })], more: false });
  await tick();
  assert.deepEqual([go(0).textContent, go(1).textContent], ['Show in terminal 1', 'Show in terminal']);
  assert.match(go(0).title, /saved final screen of terminal 1/);
  assert.deepEqual(headings().map(heading => heading.querySelector<HTMLElement>('.badge')!.hidden), [true, false]);
  // The view shows the earlier terminal. Terminal 2 is the live terminal.
  host.shown = host.terminals[0];
  search.mark();
  assert.deepEqual([go(0).textContent, go(1).textContent], ['Show in terminal', 'Show in terminal 2']);
  assert.match(go(1).title, /terminal 2, the live terminal/);
  assert.deepEqual(headings().map(heading => heading.querySelector<HTMLElement>('.badge')!.hidden), [false, true]);
  // On a page without a session, no result is in the shown terminal.
  search.select({});
  assert.deepEqual(headings().map(heading => heading.querySelector<HTMLElement>('.badge')!.hidden), [true, true]);
  assert.equal(go(0).textContent, 'Show in terminal');
});

test('the button of a result of another session opens that session', () => {
  const button = showButton(hit({ session: 'other', title: 'Release notes' }), 'own', [], undefined);
  assert.deepEqual(button, { text: 'Show in terminal', title: 'Open “Release notes” and scroll its terminal to this row.' });
  assert.equal(showButton(hit(), 'own', [], undefined).text, 'Show in terminal');
});

test('chat search names its scope and trims only shared context in the same turn', async () => {
  const { nodes, pending, submit, results, go, turns, search } = setup({ page: { session: 'own', chat: true } });
  search.projectsChanged([]);
  const field = nodes['search-query'];
  assert.equal(field.placeholder, 'Search this chat…');
  assert.equal(field.getAttribute('aria-label'), 'Search this chat');
  submit('needle');
  const a = { ...context, before: 'first ', after: ' here\nshared\nsecond needle' };
  const b = { ...context, before: 'first needle here\nshared\nsecond ', after: '' };
  pending[0]!.resolve({ matches: [hit({ chat: true, text: a }), hit({ chat: true, row: 3, text: b }),
    hit({ chat: true, terminal: 2, row: 3, text: b })], more: false });
  await tick();
  const snippets = results().map(item => item.querySelector('.search-snippet')!.textContent);
  assert.deepEqual(snippets, ['…first needle here\nshared…', '…second needle…', '…first needle here\nshared\nsecond needle…']);
  go(1).click();
  assert.deepEqual(turns[0]!.context, b);
  nodes['search-scope'].value = 'all';
  nodes['search-scope'].dispatchEvent(new window.Event('change'));
  assert.equal(field.placeholder, 'Search recorded output…');
});

test('a result of a chat shows its turn in the chat, not a terminal row', async () => {
  const { pending, submit, jumps, turns, host, headings, go } = setup();
  host.terminals = [terminal(1), terminal(2)];
  host.shown = host.terminals[1];
  submit('needle');
  pending[0]!.resolve({ matches: [hit({ chat: true })], more: false });
  await tick();
  assert.equal(headings()[0]!.querySelector<HTMLElement>('strong')!.textContent, 'Turn 1 · Shell');
  assert.equal(headings()[0]!.querySelector<HTMLElement>('.badge')!.hidden, true);
  assert.deepEqual([go(0).textContent, go(0).title], ['Show in chat', 'Scroll the chat to turn 1.']);
  go(0).click();
  assert.deepEqual([jumps.length, turns.map(turn => turn.anchor.run)], [0, ['own-run-1']]);
  assert.equal(showButton(hit({ chat: true, session: 'other', title: 'Release notes' }), 'own', [], undefined).title, 'Open “Release notes” and scroll its chat to turn 1.');
});

test('a jump that did not find its row shows the recorded rows of the result', async () => {
  const { nodes, pending, search, submit, jumps, reveals, results, go } = setup();
  submit('needle');
  pending[0]!.resolve({ matches: [hit({ row: 1 }), hit({ row: 2 })], more: false });
  await tick();
  go(1).click();
  assert.equal(search.notShown({ ...jumps[0]! }), false, 'another target is not the jump of the result');
  let scrolled = false;
  results()[1]!.scrollIntoView = () => { scrolled = true; };
  assert.equal(search.notShown(jumps[0]!), true);
  assert.equal(reveals.length, 1);
  assert.equal(scrolled, true);
  assert.equal(pending[1]!.request.operation, 'history-context');
  assert.deepEqual(pending[1]!.request.context, { anchor: hit({ row: 2 }).anchor, before: 12, after: 12 });
  const rows = results()[1]!.querySelector<HTMLElement>('.search-rows')!;
  assert.match(rows.querySelector<HTMLElement>('.search-rows-status')!.textContent, /Loading/);
  pending[1]!.resolve({ before: '<b>one</b>\nthe ', match: 'needle', after: ' row\nend', moreBefore: false, moreAfter: false });
  await tick();
  const text = rows.querySelector<HTMLElement>('pre')!;
  assert.equal(text.textContent, '<b>one</b>\nthe needle row\nend');
  assert.equal(text.querySelectorAll('b').length, 0);
  assert.equal(text.querySelectorAll('mark').length, 1);
  assert.equal(rows.querySelector<HTMLElement>('.search-rows-status')!.textContent, '');
  // The close button removes the rows and gives the focus to Show in terminal.
  rows.querySelector<HTMLElement>('.icon-button')!.click();
  assert.equal(results()[1]!.querySelector<HTMLElement>('.search-rows')!, null);
  assert.ok(document.activeElement === go(1));

  // A failed read keeps the result and tells why.
  go(0).click();
  search.notShown(jumps[1]!);
  pending[2]!.reject(new Error('The row changed.'));
  await tick();
  const status = results()[0]!.querySelector<HTMLElement>('.search-rows-status')!;
  assert.match(status.textContent, /Cannot read the recorded rows: The row changed/);
  assert.equal(status.classList.contains('form-error'), true);
  assert.equal(results().length, 2);

  // A new search stops a read and forgets the jump.
  go(1).click();
  search.notShown(jumps[2]!);
  submit('other');
  assert.equal(pending[3]!.signal.aborted, true);
  assert.equal(search.notShown(jumps[2]!), false);
  assert.equal(nodes['search-list'].children.length, 0);
});

test('Down in the search field goes to the first result, and Up and Down move between results', async () => {
  const { nodes, pending, submit, go } = setup();
  const key = (target: HTMLElement, key: string) => !target.dispatchEvent(new window.KeyboardEvent('keydown', { key, cancelable: true }));
  assert.equal(key(nodes['search-query'], 'ArrowDown'), false, 'no result to go to');
  submit('needle');
  pending[0]!.resolve({ matches: [hit({ row: 1 }), hit({ row: 2 }), hit({ row: 3 })], more: false });
  await tick();
  assert.equal(key(nodes['search-query'], 'ArrowDown'), true);
  assert.ok(document.activeElement === go(0));
  key(nodes['search-list'], 'ArrowDown');
  key(nodes['search-list'], 'ArrowDown');
  key(nodes['search-list'], 'ArrowDown');
  assert.ok(document.activeElement === go(2));
  key(nodes['search-list'], 'ArrowUp');
  assert.ok(document.activeElement === go(1));
  assert.equal(key(nodes['search-list'], 'Enter'), false, 'other keys keep their default action');
});

test('a click on the search icon moves the focus to the search field only with a fine pointer', () => {
  for (const fine of [true, false]) {
    const { nodes, search } = setup({ fine });
    search.setShown(false);
    nodes['search-query'].blur();
    search.setShown(true, true);
    assert.equal(document.activeElement === nodes['search-query'], fine);
    search.setShown(false);
    nodes['search-query'].blur();
    search.setShown(true, false);
    assert.ok(document.activeElement === document.body);
  }
});

test('the view keeps the scroll position of its results while it is hidden', async () => {
  const { nodes, pending, search, submit } = setup();
  submit('needle');
  pending[0]!.resolve({ matches: [hit()], more: false });
  await tick();
  const results = nodes['search-results'];
  results.scrollTop = 120;
  results.dispatchEvent(new window.Event('scroll'));
  search.setShown(false);
  // A hidden scroll area loses its position.
  Object.assign(results, { clientHeight: 0 });
  results.scrollTop = 0;
  results.dispatchEvent(new window.Event('scroll'));
  Object.assign(results, { clientHeight: 100 });
  search.setShown(true);
  assert.equal(results.scrollTop, 120);
  // A new search starts at the top.
  submit('other');
  assert.equal(results.scrollTop, 0);
});
