import { useRef, useState } from 'preact/hooks';

export interface OrderRow { id: string; name: string; detail?: string }

interface Props {
  order: OrderRow[];
  busy: boolean;
  save(ids: string[]): void;
  close(): void;
}

export function Reorder({ order, busy, save, close }: Props) {
  const [rows, setRows] = useState(order);
  const changed = rows.some((row, i) => row.id !== order[i]!.id);
  const [notice, setNotice] = useState('');
  const drag = useRef<{ pointer: number; move(y: number): void; finish(commit: boolean): void } | null>(null);

  function move(row: HTMLElement, from: number, to: number) {
    if (from === to || to < 0 || to >= rows.length) return;
    const next = [...rows];
    const item = rows[from]!;
    next.splice(from, 1);
    next.splice(to, 0, item);
    setRows(next);
    setNotice(`${item.name}, position ${to + 1} of ${rows.length}`);
    requestAnimationFrame(() => {
      if (!row.closest('dialog[open]')) return;
      row.focus({ preventScroll: true });
      row.scrollIntoView({ block: 'nearest' });
    });
  }

  // Preview the drop with transforms. Only a completed drag changes the order.
  function start(row: HTMLElement, from: number, pointer: number, y: number) {
    const list = row.parentElement!;
    const items = [...list.children] as HTMLElement[];
    const { height, top } = row.getBoundingClientRect();
    const offset = y - top;
    let to = from;
    let frame = 0;
    let dragging = false;
    list.setPointerCapture(pointer);
    function preview() {
      const bounds = list.getBoundingClientRect();
      const max = (items.length - 1) * height;
      const pos = Math.max(0, Math.min(max, y - offset - bounds.top - list.clientTop + list.scrollTop));
      to = Math.round(pos / height);
      items.forEach((item, i) => {
        const shift = i > from && i <= to ? -height : i < from && i >= to ? height : 0;
        item.style.transform = `translateY(${i === from ? pos - from * height : shift}px)`;
      });
      const before = list.scrollTop;
      list.scrollTop += y < bounds.top + 30 ? -6 : y > bounds.bottom - 30 ? 6 : 0;
      if (before !== list.scrollTop) frame = requestAnimationFrame(preview);
    }
    drag.current = {
      pointer,
      move(next) {
        // A small movement during a click must not start scrolling at the edge.
        if (!dragging) {
          if (Math.abs(next - y) < 4) return;
          dragging = true;
          row.classList.add('lifted');
        }
        y = next;
        cancelAnimationFrame(frame);
        preview();
      },
      finish(commit) {
        drag.current = null;
        cancelAnimationFrame(frame);
        row.classList.remove('lifted');
        for (const item of items) item.style.transform = '';
        if (commit) move(row, from, to);
      },
    };
  }

  return <>
    <p class="form-help">Drag a handle or use the ↑ and ↓ keys.</p>
    <ol class="reorder-list" aria-labelledby="reorder-title" data-changed={changed}
      onPointerMove={event => { if (event.pointerId === drag.current?.pointer) drag.current.move(event.clientY); }}
      onPointerUp={event => { if (event.pointerId === drag.current?.pointer) drag.current.finish(true); }}
      onLostPointerCapture={event => { if (event.pointerId === drag.current?.pointer) drag.current.finish(false); }}>
      {rows.map((item, index) => <li key={item.id} tabIndex={busy ? -1 : 0} title={item.name}
        onPointerDown={event => {
          if (busy || drag.current || !event.isPrimary || event.button !== 0) return;
          // A swipe on the name scrolls the list.
          if (event.pointerType === 'touch' && !(event.target as Element).closest('svg')) return;
          event.preventDefault();
          event.currentTarget.focus({ preventScroll: true });
          start(event.currentTarget, index, event.pointerId, event.clientY);
        }}
        onKeyDown={event => {
          if (busy || drag.current) return;
          const to = { ArrowUp: index - 1, ArrowDown: index + 1, Home: 0, End: rows.length - 1 }[event.key];
          if (to === undefined) return;
          event.preventDefault();
          move(event.currentTarget, index, to);
        }}>
        <svg viewBox="0 0 18 18" aria-hidden="true">
          <path d="M6 4h.1M12 4h.1M6 9h.1M12 9h.1M6 14h.1M12 14h.1" />
        </svg>
        <span>{item.name}{item.detail && <small>{item.detail}</small>}</span>
      </li>)}
    </ol>
    <span class="sr-only" role="status">{notice}</span>
    <div class="dialog-actions">
      <button type="button" disabled={busy} onClick={close}>Cancel</button>
      <button type="button" class="primary" disabled={busy || !changed} onClick={() => save(rows.map(row => row.id))}>Done</button>
    </div>
  </>;
}
