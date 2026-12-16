import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { errorMessage, type WorkspaceBases } from './protocol.js';
import { shortId } from './diff-model.js';

interface Props {
  read: (signal: AbortSignal) => Promise<WorkspaceBases>;
  save: (value: string) => Promise<void>;
  back: () => void;
}

export function BasePicker({ read, save, back }: Props) {
  const input = useRef<HTMLInputElement>(null);
  const [bases, setBases] = useState<WorkspaceBases>();
  const [query, setQuery] = useState('');
  const [readError, setReadError] = useState('');
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  useLayoutEffect(() => {
    input.current?.focus();
    const abort = new AbortController();
    void read(abort.signal).then(setBases, reason => {
      if (!abort.signal.aborted) setReadError(errorMessage(reason));
    });
    return () => abort.abort();
  }, []);

  async function choose(value: string) {
    if (saving) return;
    setSaving(true);
    setError('');
    try {
      await save(value);
    } catch (reason) {
      setSaving(false);
      setError(errorMessage(reason));
    }
  }

  const text = query.trim();
  const commit = /^[0-9a-f]{4,64}$/i.test(text);
  const branches = bases?.branches.filter(branch => branch.ref.replace(/^refs\/(heads|remotes)\//, '').toLowerCase().includes(text.toLowerCase())) ?? [];
  const selected = bases?.selected;
  const pinned = selected && !selected.startsWith('refs/') && selected !== bases?.worktreeCommit;
  function option(value: string, label: string, id = '') {
    return <button key={value} type="button" class="base-option" disabled={saving}
      aria-pressed={selected === value} title={value || label} onClick={() => void choose(value)}>
      <span class="base-check" aria-hidden="true">{selected === value ? '✓' : ''}</span>
      <span class="scope-subject">{label}</span>
      {id && <span class="scope-id">{shortId(id)}</span>}
    </button>;
  }

  return <>
    <div class="base-search">
      <button type="button" aria-label="Back to changes" onClick={back}>‹</button>
      <input ref={input} type="text" aria-label="Branch or commit ID" placeholder="Search branches or enter a commit ID"
        autoComplete="off" spellcheck={false} value={query} onInput={event => {
          setQuery(event.currentTarget.value);
          setError('');
        }} onKeyDown={event => {
          if (event.key !== 'Enter' || event.isComposing) return;
          event.preventDefault();
          if (commit) void choose(text);
          else if (text && branches.length === 1) void choose(branches[0]!.ref);
        }} />
    </div>
    {(error || readError) && <span class="scope-note base-error" role="alert">{error || readError}</span>}
    {!bases && !readError && <span class="scope-note">Reading branches…</span>}
    {commit && option(text, 'Use commit ' + text)}
    {bases && !text && <>
      {option('', 'Default')}
      {bases.worktreeCommit && option(bases.worktreeCommit, 'Worktree base', bases.worktreeCommit)}
      {pinned && option(selected, 'Commit', selected)}
    </>}
    {bases && !commit && text && !branches.length && <span class="scope-note">No matching branches.</span>}
    {branches.slice(0, 100).map(({ ref, commit }) => option(ref, ref.replace(/^refs\/(heads|remotes)\//, ''), commit))}
    {branches.length > 100 && <span class="scope-note">Type more to narrow the list.</span>}
    {bases?.truncated && <span class="scope-note">The branch list is incomplete.</span>}
  </>;
}
