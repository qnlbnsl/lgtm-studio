// The grid of widgets on a command center, and its "Arrange" state.
//
// At rest a widget carries no controls. While arranging, each widget has a handle to drag, "Move earlier" and
// "Move later", the S, M and L buttons, draggable edges and "Remove". Dragging comes from dnd kit's framework-free
// package: it starts only from the handle, the widget stays in place at half opacity, a 2-pixel line marks where it
// will land, and nothing moves until release. The keyboard sensor of dnd kit gives the same result from the handle.
// Resizing keeps a twelfth-column width and a pixel height. Presets also restore automatic height.
import type { ComponentChildren } from 'preact';
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import {
  Accessibility, AutoScroller, Cursor, DragDropManager, Feedback, PreventSelection,
  type DragEndEvent, type DragOverEvent, type DragStartEvent,
} from '@dnd-kit/dom';
import { Sortable, SortableKeyboardPlugin } from '@dnd-kit/dom/sortable';
import { Icon, cx } from '../../lib';
import { t as tx } from '../../texts';
import { durationMs, landingIndex, moveTo, offeredSizes, SPAN, SIZES, type Size } from './layout';

export interface Tile {
  key: string;
  name: string;
  size: Size;
  columns: number;
  height: number;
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
  onSize: (key: string, size: Size, columns?: number, height?: number) => void;
  onRemove: (key: string) => void;
}

const SIZE_WORD: Record<Size, string> = {
  S: tx('home.centers.small'), M: tx('home.centers.medium'), L: tx('home.centers.large'),
};

type Dimensions = Pick<Tile, 'key' | 'size' | 'columns' | 'height'>;
const edges = ['n', 's', 'w', 'e', 'nw', 'ne', 'sw', 'se'];
const span = (size: Size) => 3 * SPAN[size];

function dimensions(tile: Tile, horizontal: number, vertical: number, actualHeight: number): Dimensions {
  const offered = offeredSizes(tile.sizes);
  const min = span(offered[0]!);
  const columns = horizontal ? Math.max(min, Math.min(12, (tile.columns || span(tile.size)) + horizontal)) : tile.columns;
  const size = columns ? offered.filter(s => span(s) <= columns).pop() ?? offered[0]! : tile.size;
  const height = vertical ? Math.max(152, Math.min(1200, actualHeight + vertical)) : tile.height;
  return { key: tile.key, size, columns, height };
}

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
  const [preview, setPreview] = useState<Dimensions | null>(null);
  const resize = useRef<{ tile: Tile; edge: string; pointer: number; x: number; y: number;
    height: number; step: number; next: Dimensions } | null>(null);
  /** After a removal, focus goes to the widget that took its place, or to "Done". */
  const focusNext = useRef<string | null>(null);
  const latest = useRef({ tiles, onOrder });
  latest.current = { tiles, onOrder };
  const order = tiles.map((tile) => tile.key).join('\n');
  const sizes = tiles.map((tile) => [tile.size, tile.columns, tile.height].join('/')).join(',');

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

  // Short grid rows let another column fill the space alongside a tall widget.
  // Observe the border box, including the controls appearing in Arrange.
  useLayoutEffect(() => {
    const measure = (el: HTMLElement) => { el.style.gridRowEnd = 'span ' + Math.ceil((el.offsetHeight + 12) / 4); };
    const observer = new ResizeObserver(entries => entries.forEach(entry => measure(entry.target as HTMLElement)));
    for (const el of elements.current.values()) {
      measure(el);
      observer.observe(el, { box: 'border-box' });
    }
    return () => observer.disconnect();
  }, [order]);
  const startResize = (event: PointerEvent, tile: Tile, edge: string) => {
    const el = elements.current.get(tile.key);
    if (!el || !grid.current || event.button !== 0 || resize.current) return;
    event.preventDefault();
    (event.currentTarget as Element).setPointerCapture(event.pointerId);
    for (const tileEl of elements.current.values()) for (const animation of tileEl.getAnimations()) animation.finish();
    const gap = parseFloat(getComputedStyle(grid.current).columnGap) || 12;
    resize.current = { tile, edge, pointer: event.pointerId, x: event.clientX, y: event.clientY, height: el.offsetHeight,
      step: (grid.current.clientWidth + gap) / 12, next: tile };
    setPreview(tile);
  };
  const moveResize = (event: PointerEvent) => {
    const r = resize.current;
    if (!r || r.pointer !== event.pointerId) return;
    const dx = (event.clientX - r.x) * (r.edge.includes('w') ? -1 : Number(r.edge.includes('e')));
    const dy = (event.clientY - r.y) * (r.edge.includes('n') ? -1 : Number(r.edge.includes('s')));
    r.next = dimensions(r.tile, Math.round(dx / r.step), Math.abs(dy) > 4 ? Math.round(dy) : 0, r.height);
    setPreview(r.next);
  };
  const endResize = (event: PointerEvent, commit: boolean) => {
    const r = resize.current;
    if (!r || r.pointer !== event.pointerId) return;
    resize.current = null;
    setPreview(null);
    if (commit && (r.next.columns !== r.tile.columns || r.next.height !== r.tile.height)) {
      onSize(r.next.key, r.next.size, r.next.columns, r.next.height);
    }
  };
  const keyResize = (e: KeyboardEvent, tile: Tile) => {
    if (!['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(e.key)) return;
    e.preventDefault();
    const next = dimensions(tile, Number(e.key === 'ArrowRight') - Number(e.key === 'ArrowLeft'),
      24 * (Number(e.key === 'ArrowDown') - Number(e.key === 'ArrowUp')), elements.current.get(tile.key)!.offsetHeight);
    onSize(next.key, next.size, next.columns, next.height);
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
      const { size, columns, height } = preview?.key === tile.key ? preview : tile;
      const offered = offeredSizes(tile.sizes);
      const keep = (map: Map<string, HTMLElement>) => (el: HTMLElement | null) => { if (el) map.set(tile.key, el); else map.delete(tile.key); };
      return <section key={tile.key} class={cx('hc-w', size, editing && 'editing', preview?.key === tile.key && 'resizing')}
        style={{ '--hc-columns': String(columns || span(size)), height: height ? height + 'px' : '' }}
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
                aria-label={SIZE_WORD[option]} title={SIZE_WORD[option]} onClick={() => { if (option !== tile.size || tile.columns || tile.height) { remember(); onSize(tile.key, option); } }}>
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
        {editing && edges.map(edge => <span key={edge} class={cx('hc-edge', edge === 'se' && 'hc-corner')} data-edge={edge}
          role={edge === 'se' ? 'button' : undefined} tabIndex={edge === 'se' ? 0 : undefined}
          aria-label={edge === 'se' ? tx('home.centers.resize_keys', { name: tile.name }) : undefined}
          title={tx('home.centers.drag_to_resize')} onKeyDown={e => keyResize(e, tile)}
          onPointerDown={e => startResize(e, tile, edge)} onPointerMove={moveResize} onPointerUp={e => endResize(e, true)}
          onPointerCancel={e => endResize(e, false)} onLostPointerCapture={e => endResize(e, false)} />)}
      </section>;
    })}
    <div class="hc-drop" ref={line} hidden aria-hidden="true" />
  </div>;
}
