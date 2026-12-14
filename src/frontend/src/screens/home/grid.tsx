// The grid of widgets on a command center, and its "Arrange" state.
//
// At rest a widget carries no controls. While arranging, each widget has a handle to drag, "Move earlier" and
// "Move later", the S, M and L buttons, a corner to drag and "Remove". Dragging comes from dnd kit's framework-free
// package: it starts only from the handle, the widget stays in place at half opacity, a 2-pixel line marks where it
// will land, and nothing moves until release. The keyboard sensor of dnd kit gives the same result from the handle.
// Resizing by the corner uses pointer events and snaps to the nearest size the widget offers.
import type { ComponentChildren } from 'preact';
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import {
  Accessibility, AutoScroller, Cursor, DragDropManager, Feedback, PreventSelection,
  type DragEndEvent, type DragOverEvent, type DragStartEvent,
} from '@dnd-kit/dom';
import { Sortable, SortableKeyboardPlugin } from '@dnd-kit/dom/sortable';
import { Icon, cx } from '../../lib';
import { t as tx } from '../../texts';
import { durationMs, landingIndex, moveTo, offeredSizes, snapSize, spanAt, SIZES, type Size } from './layout';

export interface Tile {
  key: string;
  name: string;
  size: Size;
  sizes: readonly string[];
  /** A figure beside the name, such as the number of open requests. */
  count?: number | undefined;
  /** Where an add-on's widget comes from, shown at rest. */
  source?: ComponentChildren;
  body: ComponentChildren;
}

export interface GridProps {
  tiles: Tile[];
  editing: boolean;
  onOrder: (keys: string[]) => void;
  onSize: (key: string, size: Size) => void;
  onRemove: (key: string) => void;
}

const SIZE_WORD: Record<Size, string> = {
  S: tx('home.centers.small'), M: tx('home.centers.medium'), L: tx('home.centers.large'),
};

interface Landing { target: string; after: boolean }

function motion(): { duration: number; easing: string } | null {
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) return null;
  const style = getComputedStyle(document.documentElement);
  // The token may be written in seconds or milliseconds; the browser takes milliseconds.
  const duration = durationMs(style.getPropertyValue('--motion-fast'));
  return { duration, easing: style.getPropertyValue('--ease').trim() || 'ease' };
}

export function WidgetGrid({ tiles, editing, onOrder, onSize, onRemove }: GridProps) {
  const grid = useRef<HTMLDivElement>(null);
  const line = useRef<HTMLDivElement>(null);
  const elements = useRef(new Map<string, HTMLElement>());
  const handles = useRef(new Map<string, HTMLElement>());
  const before = useRef<Map<string, DOMRect> | null>(null);
  const [preview, setPreview] = useState<{ key: string; size: Size } | null>(null);
  const resize = useRef<{ key: string; left: number; top: number; width: number; columns: number; gap: number; size: Size; offered: Size[]; preview: Size } | null>(null);
  /** After a removal, focus goes to the widget that took its place, or to "Done". */
  const focusNext = useRef<string | null>(null);
  const latest = useRef({ tiles, onOrder });
  latest.current = { tiles, onOrder };
  const order = tiles.map((tile) => tile.key).join('\n');
  const sizes = tiles.map((tile) => tile.size).join('');

  /** Remembers where each widget stands, so it can settle from there after the change. */
  const remember = () => {
    const rects = new Map<string, DOMRect>();
    for (const [key, el] of elements.current) rects.set(key, el.getBoundingClientRect());
    before.current = rects;
  };
  const reorder = (keys: string[]) => { remember(); latest.current.onOrder(keys); };

  // Items settle with --motion-fast once a change lands, and with no motion under reduced motion.
  useLayoutEffect(() => {
    const rects = before.current;
    before.current = null;
    const settle = rects && motion();
    if (!rects || !settle) return;
    for (const [key, el] of elements.current) {
      const was = rects.get(key);
      if (!was) continue;
      const now = el.getBoundingClientRect();
      const dx = was.left - now.left; const dy = was.top - now.top;
      if (Math.abs(dx) < 1 && Math.abs(dy) < 1) continue;
      el.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }], settle);
    }
  }, [order, sizes]);

  // dnd kit, while arranging. The manager and its sortables are made again when the order changes.
  useLayoutEffect(() => {
    if (!editing || !grid.current) return;
    const keys = order.split('\n');
    const nameOf = (id: unknown) => latest.current.tiles.find((tile) => tile.key === id)?.name ?? '';
    const manager = new DragDropManager({
      plugins: [
        Accessibility.configure({
          screenReaderInstructions: { draggable: tx('home.centers.drag_instructions') },
          announcements: {
            dragstart: ({ operation }: DragStartEvent) => tx('home.centers.picked_up', { name: nameOf(operation.source?.id) }),
            dragover: ({ operation }: DragOverEvent) => operation.target && operation.target.id !== operation.source?.id
              ? tx('home.centers.over', { name: nameOf(operation.source?.id), target: nameOf(operation.target.id) }) : undefined,
            dragend: ({ operation, canceled }: DragEndEvent) => canceled
              ? tx('home.centers.put_back', { name: nameOf(operation.source?.id) })
              : tx('home.centers.dropped', { name: nameOf(operation.source?.id) }),
          },
        }),
        AutoScroller, Cursor, PreventSelection,
        // The moving copy follows the pointer while the widget itself stays where it is.
        Feedback.configure({ feedback: 'clone', dropAnimation: null, keyboardTransition: null }),
      ],
    });
    // Without dnd kit's optimistic sorting, the other widgets do not move until release.
    const sortables = keys.map((key, index) => {
      return new Sortable({ id: key, index, element: elements.current.get(key)!, handle: handles.current.get(key),
        transition: null, plugins: [SortableKeyboardPlugin] }, manager);
    });
    let landing: Landing | null = null;
    const hide = () => { if (line.current) line.current.hidden = true; };
    const place = () => {
      const { source, target, position, activatorEvent } = manager.dragOperation;
      if (!source || !target || target.id === source.id || !grid.current || !line.current) { landing = null; hide(); return; }
      const targetEl = elements.current.get(String(target.id));
      if (!targetEl) { landing = null; hide(); return; }
      const box = targetEl.getBoundingClientRect();
      const frame = grid.current.getBoundingClientRect();
      const gap = parseFloat(getComputedStyle(grid.current).columnGap) || 12;
      // A widget as wide as the grid takes a line above or below it. Any other takes a line at its side.
      const across = box.width >= frame.width - 1;
      const keyboard = activatorEvent instanceof KeyboardEvent;
      const point = position.current;
      const after = keyboard ? keys.indexOf(String(target.id)) > keys.indexOf(String(source.id))
        : across ? point.y > box.top + box.height / 2 : point.x > box.left + box.width / 2;
      landing = { target: String(target.id), after };
      const style = line.current.style;
      line.current.hidden = false;
      line.current.dataset.axis = across ? 'x' : 'y';
      if (across) {
        style.left = `${box.left - frame.left}px`; style.width = `${box.width}px`; style.height = '';
        style.top = `${(after ? box.bottom + gap / 2 : box.top - gap / 2) - frame.top - 1}px`;
      } else {
        style.top = `${box.top - frame.top}px`; style.height = `${box.height}px`; style.width = '';
        style.left = `${(after ? box.right + gap / 2 : box.left - gap / 2) - frame.left - 1}px`;
      }
    };
    const offMove = manager.monitor.addEventListener('dragmove', () => queueMicrotask(place));
    const offOver = manager.monitor.addEventListener('dragover', () => queueMicrotask(place));
    const offEnd = manager.monitor.addEventListener('dragend', (event) => {
      hide();
      const drop = landing;
      landing = null;
      const source = String(event.operation.source?.id ?? '');
      if (event.canceled || !drop) return;
      const from = keys.indexOf(source); const target = keys.indexOf(drop.target);
      if (from < 0 || target < 0) return;
      const to = landingIndex(from, target, drop.after);
      // dnd kit puts the widget back first. The new order is drawn on the next frame.
      if (to !== from) requestAnimationFrame(() => reorder(moveTo(keys, from, to)));
    });
    return () => {
      offMove(); offOver(); offEnd(); hide();
      for (const sortable of sortables) sortable.destroy();
      manager.destroy();
    };
  }, [editing, order]);

  const startResize = (event: PointerEvent, tile: Tile) => {
    const el = elements.current.get(tile.key);
    if (!el || !grid.current || event.button !== 0) return;
    event.preventDefault();
    (event.currentTarget as Element).setPointerCapture(event.pointerId);
    // A widget still settling from the last change jumps to its place first, so the drag measures where it stands.
    for (const tileEl of elements.current.values()) for (const animation of tileEl.getAnimations()) animation.finish();
    const style = getComputedStyle(grid.current);
    resize.current = {
      key: tile.key, left: el.getBoundingClientRect().left, top: event.clientY, width: grid.current.clientWidth,
      columns: style.gridTemplateColumns.split(' ').filter(Boolean).length || 4, gap: parseFloat(style.columnGap) || 12,
      size: tile.size, offered: offeredSizes(tile.sizes), preview: tile.size,
    };
    setPreview({ key: tile.key, size: tile.size });
  };
  const moveResize = (event: PointerEvent) => {
    const r = resize.current;
    if (!r) return;
    const size = snapSize(spanAt(event.clientX, r.left, r.width, r.columns, r.gap), r.columns, r.size, r.offered, event.clientY - r.top);
    if (size !== r.preview) { r.preview = size; setPreview({ key: r.key, size }); }
  };
  // Release commits the size shown last. An interrupted drag puts the widget back as it was.
  const endResize = (commit: boolean) => {
    const r = resize.current;
    resize.current = null;
    setPreview(null);
    if (commit && r && r.preview !== r.size) { remember(); onSize(r.key, r.preview); }
  };
  const removeTile = (index: number) => {
    const key = tiles[index]!.key;
    focusNext.current = tiles[index + 1]?.key ?? tiles[index - 1]?.key ?? '';
    onRemove(key);
  };
  useLayoutEffect(() => {
    const next = focusNext.current;
    if (next === null) return;
    focusNext.current = null;
    const target = next ? handles.current.get(next) : document.querySelector<HTMLElement>('.hc-actions .btn.primary');
    target?.focus();
  }, [order]);

  return <div class={cx('hc-grid', editing && 'editing')} ref={grid}>
    {tiles.map((tile, index) => {
      const size = preview?.key === tile.key ? preview.size : tile.size;
      const offered = offeredSizes(tile.sizes);
      const keep = (map: Map<string, HTMLElement>) => (el: HTMLElement | null) => { if (el) map.set(tile.key, el); else map.delete(tile.key); };
      return <section key={tile.key} class={cx('hc-w', size, editing && 'editing', preview?.key === tile.key && 'resizing')}
        data-widget={tile.key} aria-label={tile.name} ref={keep(elements.current)}>
        <div class="hc-w-head">
          {editing && <button type="button" class="hc-handle" ref={keep(handles.current)} aria-label={tx('home.centers.move', { name: tile.name })}
            title={tx('home.centers.drag_to_move')}>
            <Icon name="grip-vertical" size={14} />
          </button>}
          <h2 class="hc-w-name" title={tile.name}>{tile.name}</h2>
          {tile.count !== undefined && <span class={cx('count', tile.count > 0 && 'warn')}>{tile.count}</span>}
          {!editing && tile.source && <span class="hc-w-source">{tile.source}</span>}
          {editing && <span class="hc-w-tools">
            <button type="button" class="hc-tool" disabled={index === 0} aria-label={tx('home.centers.move_earlier', { name: tile.name })}
              title={tx('home.centers.move_earlier_short')} onClick={() => reorder(moveTo(order.split('\n'), index, index - 1))}>
              <Icon name="arrow-left" size={14} />
            </button>
            <button type="button" class="hc-tool" disabled={index === tiles.length - 1} aria-label={tx('home.centers.move_later', { name: tile.name })}
              title={tx('home.centers.move_later_short')} onClick={() => reorder(moveTo(order.split('\n'), index, index + 1))}>
              <Icon name="arrow-right" size={14} />
            </button>
            <span class="seg hc-sizes" role="group" aria-label={tx('home.centers.size_of', { name: tile.name })}>
              {SIZES.map((option) => <button type="button" key={option} aria-pressed={size === option} disabled={!offered.includes(option)}
                aria-label={SIZE_WORD[option]} title={SIZE_WORD[option]} onClick={() => { if (option !== tile.size) { remember(); onSize(tile.key, option); } }}>
                {option}
              </button>)}
            </span>
            <button type="button" class="hc-tool" aria-label={tx('home.centers.remove', { name: tile.name })} title={tx('home.centers.remove_short')}
              onClick={() => removeTile(index)}>
              <Icon name="x" size={14} />
            </button>
          </span>}
        </div>
        <div class="hc-w-body">{tile.body}</div>
        {editing && offered.length > 1 && <span class="hc-corner" aria-hidden="true" title={tx('home.centers.drag_to_resize')}
          onPointerDown={(e) => startResize(e, tile)} onPointerMove={moveResize} onPointerUp={() => endResize(true)}
          onPointerCancel={() => endResize(false)} onLostPointerCapture={() => resize.current && endResize(false)} />}
      </section>;
    })}
    <div class="hc-drop" ref={line} hidden aria-hidden="true" />
  </div>;
}
