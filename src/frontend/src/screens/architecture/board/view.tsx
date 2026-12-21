// The arranged canvas of one Architecture board: cards joined by arrows, which a person reads, pans, zooms and drills into.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { RefObject } from 'preact';
import { ArchitectureBasis as Basis, ArchitectureItemKind as Kind, type ArchitectureBoard, type ArchitectureCard, type ArchitectureLink } from '@lgtm/api/architecture';
import { Icon, clamp, cx, uid } from '../../../lib';
import { t } from '../../../texts';
import { MAX_ZOOM, MIN_ZOOM, PAD, pointOf, READABLE_ZOOM, toWorld, useBoardCanvas, useViewSize } from './canvas';
import { LAYOUT_DEFAULTS, layoutBoard, nearestCard, type BoardLayout, type Direction, type LaidCard, type LaidLink } from './layout';
import { linkKey, type BoardMark, type BoardViewProps } from './types';
import { ContextMenu, type ContextAction } from './context-menu';
import { copyText } from '../../../secure-context';
import { badged, basisName, cardIcon, cardKind, cardTitle, partsText, sentence, statusName, technicalWords } from './words';
import { Term } from './parts';
import '../../../css/architecture-board.css';

const ARROWS: Record<string, Direction> = { ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up', ArrowDown: 'down' };
const MARK_ICON: Record<BoardMark['tone'], string> = { answer: 'sparkles', step: 'milestone', current: 'target', hit: 'search' };

/** The room between a fitted picture and the islands over the canvas, in pixels of the screen. */
const ISLAND_GAP = 12;

/** The room that the islands along the top and the left edge of the canvas take. */
interface Room { left: number; top: number }

/**
 * Measures the islands over the canvas that are marked `data-island`, so that a fitted picture starts clear of them.
 * An island on the left that is taller than wide takes room on the left. Any other island takes room at the top.
 * The picture can still be moved under an island.
 */
function useIslandRoom(stage: RefObject<HTMLDivElement | null>, again: unknown): Room {
  const [room, setRoom] = useState<Room>({ left: 0, top: 0 });
  useLayoutEffect(() => {
    const el = stage.current;
    if (!el) return undefined;
    const islands = () => [...el.querySelectorAll<HTMLElement>(':scope > [data-island]')];
    const measure = () => {
      const box = el.getBoundingClientRect();
      let left = 0, top = 0;
      for (const island of islands()) {
        const r = island.getBoundingClientRect();
        if (!r.width || !r.height) continue;
        if (island.dataset.island === 'left' && r.height > r.width) left = Math.max(left, r.right - box.left);
        else top = Math.max(top, r.bottom - box.top);
      }
      const next = { left: Math.max(0, Math.round(left - PAD + ISLAND_GAP)), top: Math.max(0, Math.round(top - PAD + ISLAND_GAP)) };
      setRoom((old) => (old.left === next.left && old.top === next.top ? old : next));
    };
    measure();
    if (typeof ResizeObserver === 'undefined') return undefined;
    let frame = 0;
    const observer = new ResizeObserver(() => { cancelAnimationFrame(frame); frame = requestAnimationFrame(measure); });
    observer.observe(el);
    for (const island of islands()) observer.observe(island);
    return () => { cancelAnimationFrame(frame); observer.disconnect(); };
  }, [again]);
  return room;
}

/** Half of the widest box of the words of a link, in pixels of the screen. */
const TIP_HALF = 170;
/**
 * How much a card shows at a zoom. A card shows everything at its own size from 80 percent.
 * Below that its texts keep their size on the screen. Below 62 percent it drops its summary and its small print.
 */
const detailAt = (zoom: number): 'full' | 'compact' | 'label' => (zoom >= 0.8 ? 'full' : zoom >= 0.62 ? 'compact' : 'label');
/** The thickness of an arrow: one pixel for one connection, and slowly more for many. */
const thickness = (connections: number): number => Math.round(Math.min(3.6, 1 + Math.log2(Math.max(1, connections)) * 0.4) * 10) / 10;
/** A press that moves this far, in pixels of the screen, is a drag. A shorter one is a click. */
const DRAG_START = 4;
/** The pixels of one line of a wheel that counts in lines. */
const LINE = 16;
type Point = { x: number; y: number };
/** A press on the canvas, from the first pointer down to the last pointer up. */
interface Gesture {
  /** Where each pointer of the gesture is, in pixels of the page. */
  pointers: Map<number, Point>;
  start: Point;
  /** True once the gesture moved the picture. Its click then chooses nothing. */
  moved: boolean;
  /** True when the gesture started on the background and not on a card or an arrow. */
  background: boolean;
  touch: boolean;
  /** The distance of two fingers, the zoom and the point of the picture between them when the pinch started. */
  pinch: { distance: number; k: number; world: Point } | null;
}

const editable = (target: EventTarget | null): boolean => target instanceof HTMLElement && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName));

interface Counts { uses: number; usedBy: number }

/** The name that a screen reader says for a card. */
function cardName(card: ArchitectureCard, counts: Counts, mark: BoardMark | undefined, highlights: boolean, reviewed = 0): string {
  return sentence([
    t('architecture.board.card.name', { kind: cardKind(card), label: cardTitle(card) }),
    card.files > 0 && t('architecture.board.card.files', { count: card.files }),
    t('architecture.board.card.uses', { count: counts.uses }),
    t('architecture.board.card.used_by', { count: counts.usedBy }),
    card.children > 0 && t('architecture.board.card.children', { count: card.children }),
    card.entryPoint && t('architecture.board.card.entry_point'),
    badged(card.status) && statusName(card.status),
    highlights && card.changed > 0 && t('architecture.board.card.changed', { count: card.changed }),
    highlights && card.changeNote && t('architecture.board.card.change_note', { note: card.changeNote }),
    card.findings > 0 && t('architecture.board.card.findings', { count: card.findings }),
    card.corrected && t('architecture.board.card.corrected'),
    card.planned && t('architecture.board.card.planned'),
    reviewed > 0 && t('architecture.board.card.review_findings', { count: reviewed }),
    card.process && t('architecture.board.card.process', { process: card.process }),
    mark && markName(mark),
    mark?.note,
  ]);
}

/** The numbers on a mark: its own, then the other steps that the card holds, shortened when there are many. */
function markOrders(mark: BoardMark): string {
  const all = [mark.order!, ...(mark.also ?? [])];
  return all.length <= 3 ? all.join('·') : `${all[0]}·${all[1]}·+${all.length - 2}`;
}

function markName(mark: BoardMark): string {
  if (mark.also?.length && mark.order && (mark.tone === 'current' || mark.tone === 'step')) {
    const first = mark.tone === 'current' ? t('architecture.board.mark.current_step', { order: mark.order }) : t('architecture.board.mark.step', { order: mark.order });
    return first + ', ' + t('architecture.board.mark.also', { orders: mark.also.join(', ') });
  }
  if (mark.tone === 'current') return mark.order ? t('architecture.board.mark.current_step', { order: mark.order }) : t('architecture.board.mark.current');
  if (mark.tone === 'step') return mark.order ? t('architecture.board.mark.step', { order: mark.order }) : t('architecture.board.mark.on_path');
  return mark.tone === 'answer' ? t('architecture.board.mark.answer') : t('architecture.board.mark.hit');
}

/** The name that a screen reader says for an arrow, and that the label of the arrow shows in two lines. */
function linkWords(link: ArchitectureLink, from: string, to: string): { title: string; detail: string; name: string } {
  const title = t('architecture.board.link.title', { from, to });
  const detail = sentence([
    link.label,
    t('architecture.board.link.connections', { count: Math.max(1, link.connections) }),
    partsText(link.parts),
    basisName(link.basis),
    link.crossesProcess && t('architecture.board.link.crosses'),
  ]);
  return { title, detail, name: sentence([t('architecture.board.link.name', { from, to }), detail]) };
}

/** A file opens at its top, and a symbol, an endpoint or a store at its line, as the server's details panel opens them. */
const opensSource = (card: ArchitectureCard): boolean => !!card.path
  && (card.kind === Kind.FILE || ((card.kind === Kind.SYMBOL || card.kind === Kind.ENDPOINT || card.kind === Kind.STORE) && card.line > 0));

/** What a context menu is about. */
type MenuTarget = { kind: 'card'; id: string } | { kind: 'link'; from: string; to: string } | { kind: 'board' };
interface OpenMenu { x: number; y: number; target: MenuTarget; origin: HTMLElement | null }

export function BoardView({ board, selected, selectedLink = null, marks, markedLinks, reviewed, dimUnmarked = false, highlights = true, changeNotes = false, busy = false, toolbar, head, dock, empty, onSelect, onOpen, onUp, onLink, onPage, onCrumb, onAsk, onOpenSource, view: kept0 = null, onView }: BoardViewProps) {
  const key = board ? board.graphId + '|' + (board.focus?.id ?? '') + '|' + board.page : '';
  const { view, size: whole } = useViewSize();
  // The islands over the top and the left of the canvas keep their room: the picture is fitted into the rest.
  const stage = useRef<HTMLDivElement>(null);
  const room = useIslandRoom(stage, toolbar != null);
  const size = useMemo(() => ({ w: Math.max(0, whole.w - room.left), h: Math.max(0, whole.h - room.top) }), [whole.w, whole.h, room.left, room.top]);
  // A small board is arranged for the room of its window. The arrangement follows the window until the person touches
  // the board. After that a change of the window zooms the picture and does not rearrange it.
  const touched = useRef<string | null>(null);
  const kept = useRef<{ key: string; width: number; height: number }>({ key: '', width: 0, height: 0 });
  if (kept.current.key !== key || touched.current !== key) kept.current = { key, width: Math.max(0, size.w - PAD * 2), height: Math.max(0, size.h - PAD * 2) };
  const small = !!board && board.cards.length <= LAYOUT_DEFAULTS.smallBoard;
  const roomWidth = small ? kept.current.width : 0, roomHeight = small ? kept.current.height : 0;
  const layout = useMemo<BoardLayout>(() => layoutBoard(board ?? { cards: [], usedBy: [], uses: [], links: [] }, { room: roomWidth && roomHeight ? { width: roomWidth, height: roomHeight } : null }), [board, roomWidth, roomHeight]);
  const touch = () => { touched.current = key; };
  const cards = useMemo(() => {
    const map = new Map<string, ArchitectureCard>();
    // An arrow may start or end at the focus itself, so the focus has a name here too.
    if (board?.focus) map.set(board.focus.id, board.focus);
    if (board) for (const c of [...board.cards, ...board.usedBy, ...board.uses]) if (!map.has(c.id)) map.set(c.id, c);
    return map;
  }, [board]);
  // The neighbours of every card, and the number of arrows that leave and reach it.
  const near = useMemo(() => {
    const map = new Map<string, { ids: Set<string>; counts: Counts }>();
    const of = (id: string) => { let n = map.get(id); if (!n) { n = { ids: new Set(), counts: { uses: 0, usedBy: 0 } }; map.set(id, n); } return n; };
    for (const l of layout.links) { const a = of(l.from), b = of(l.to); a.ids.add(l.to); b.ids.add(l.from); a.counts.uses++; b.counts.usedBy++; }
    return map;
  }, [layout]);

  const canvas = useBoardCanvas(view, size, layout.width, layout.height, key, layout.cards[0] ?? null, kept0);
  // The place of the board, for a page that keeps it in its address. It is told once the camera rests.
  const told = useRef<string | null>(null);
  useEffect(() => {
    if (!onView) return;
    const held = canvas.held();
    if (held === null) return;
    const timer = setTimeout(() => {
      const point = held ? pointOf(canvas.current(), size) : null;
      const text = point ? `${point.cx},${point.cy},${point.k}` : '';
      if (told.current === text) return;
      told.current = text;
      onView(point);
    }, 250);
    return () => clearTimeout(timer);
  }, [canvas.camera, size.w, size.h, key]);
  const marker = useMemo(() => uid('archb-arrow'), []);
  const [hovered, hover] = useState<string | null>(null);
  const [focused, focus] = useState<string | null>(null);
  const [cursor, setCursor] = useState<string | null>(null);
  const [linkHover, hoverLink] = useState<number | null>(null);
  const [linkFocus, focusLink] = useState<number | null>(null);
  const [menu, openMenu] = useState<OpenMenu | null>(null);
  const [copied, setCopied] = useState('');
  useEffect(() => { if (!copied) return; const timer = setTimeout(() => setCopied(''), 4000); return () => clearTimeout(timer); }, [copied]);
  const [dragging, setDragging] = useState(false);

  // The card that the Tab key reaches: the selected card, or the last card that had the focus, or the first card.
  const tabStop = (cursor && layout.byId.has(cursor) ? cursor : null) ?? (selected && layout.byId.has(selected) ? selected : null) ?? layout.cards[0]?.id ?? null;
  useEffect(() => { if (selected && layout.byId.has(selected)) setCursor(selected); }, [selected, key]);
  useLayoutEffect(() => { hover(null); hoverLink(null); focusLink(null); openMenu(null); }, [key]);

  // Keep the selected card and the current step of a flow in sight.
  const current = useMemo(() => { if (marks) for (const [id, m] of marks) if (m.tone === 'current') return id; return null; }, [marks]);
  // The arrangement can change while the window settles, so the place of the card is read again then. A window that changes
  // its size places the picture again, as when a conversation opens over a phone, so the card is revealed after that too.
  useLayoutEffect(() => { const card = selected ? layout.byId.get(selected) : null; if (card) canvas.reveal(card); }, [selected, key, layout.width, layout.height, size.w, size.h]);
  useLayoutEffect(() => { const card = current ? layout.byId.get(current) : null; if (card) canvas.reveal(card); }, [current, key, layout.width, layout.height, size.w, size.h]);

  // The gestures of the canvas. The window does not scroll: every move goes through the camera.
  // A drag pans from anywhere, also from a card or an arrow. A wheel pans, and a wheel with the Control key zooms around
  // the pointer, which is also what a pinch on a trackpad sends. One finger pans, and two fingers pinch around their middle.
  const live = useRef({ canvas, selected, selectedLink, onSelect, touch, room, ready: false });
  live.current = { canvas, selected, selectedLink, onSelect, touch, room, ready: !!board && layout.cards.length > 0 };
  useLayoutEffect(() => {
    const el = canvas.view.current;
    if (!el) return;
    // A point of the window, counted from the corner of the room that the islands leave.
    const point = (x: number, y: number) => {
      const r = el.getBoundingClientRect(), { room: at } = live.current;
      return { x: x - r.left - el.clientLeft - at.left, y: y - r.top - el.clientTop - at.top };
    };
    let gesture: Gesture | null = null;
    // A drag ends with a click on what is under the pointer. That click is not a choice of the person, so it is dropped.
    let swallow = false, swallowTimer = 0;
    // The clicks that reached the page since the last click that a drag ended with.
    let clicks = 2;
    const stopSwallow = () => { swallow = false; clearTimeout(swallowTimer); };
    const capture = (id: number) => { try { el.setPointerCapture(id); } catch { /* The pointer is gone, or a script made the event. */ } };
    const two = (g: Gesture) => [...g.pointers.values()] as [Point, Point];
    const pinchFrom = (g: Gesture) => {
      const [a, b] = two(g);
      const mid = point((a.x + b.x) / 2, (a.y + b.y) / 2), cam = live.current.canvas.current();
      g.pinch = { distance: Math.hypot(a.x - b.x, a.y - b.y) || 1, k: cam.k, world: toWorld(cam, mid.x, mid.y) };
    };
    const finish = () => {
      const g = gesture;
      gesture = null;
      setDragging(false);
      if (!g?.moved) return;
      swallow = true;
      clearTimeout(swallowTimer); swallowTimer = window.setTimeout(stopSwallow, 300);
    };
    const down = (e: PointerEvent) => {
      stopSwallow();
      if (!live.current.ready || (e.pointerType === 'mouse' && e.button !== 0)) return;
      if (gesture && gesture.touch && e.pointerType === 'touch' && gesture.pointers.size === 1) {
        // A second finger turns the drag into a pinch.
        gesture.pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
        if (!gesture.moved) { gesture.moved = true; setDragging(true); live.current.touch(); }
        for (const id of gesture.pointers.keys()) capture(id);
        pinchFrom(gesture);
        return;
      }
      // A mouse that was released outside the board before the drag began left its press behind. A new press starts afresh.
      if (gesture && !gesture.touch && e.pointerType === 'mouse') { gesture.moved = false; finish(); }
      if (gesture) return;
      const background = !(e.target as Element).closest('button, a, .archb-link-hit');
      gesture = { pointers: new Map([[e.pointerId, { x: e.clientX, y: e.clientY }]]), start: { x: e.clientX, y: e.clientY }, moved: false, background, touch: e.pointerType === 'touch', pinch: null };
    };
    const move = (e: PointerEvent) => {
      const g = gesture, was = g?.pointers.get(e.pointerId);
      if (!g || !was) return;
      // The button went up outside the board, where the board heard no release. A hover never pans.
      if (e.pointerType === 'mouse' && !(e.buttons & 1)) { finish(); return; }
      const at = { x: e.clientX, y: e.clientY };
      if (g.pinch && g.pointers.size === 2) {
        g.pointers.set(e.pointerId, at);
        const [a, b] = two(g), p = g.pinch;
        const mid = point((a.x + b.x) / 2, (a.y + b.y) / 2), k = clamp(p.k * Math.hypot(a.x - b.x, a.y - b.y) / p.distance, MIN_ZOOM, MAX_ZOOM);
        live.current.canvas.place({ k, x: mid.x - p.world.x * k, y: mid.y - p.world.y * k });
        return;
      }
      if (!g.moved) {
        // A press that moves less than this is a click.
        if (Math.hypot(at.x - g.start.x, at.y - g.start.y) < DRAG_START) return;
        g.moved = true; setDragging(true); capture(e.pointerId);
        live.current.touch();
        live.current.canvas.pan(at.x - g.start.x, at.y - g.start.y);
      } else live.current.canvas.pan(at.x - was.x, at.y - was.y);
      g.pointers.set(e.pointerId, at);
    };
    const up = (e: PointerEvent) => {
      const g = gesture;
      if (!g || !g.pointers.has(e.pointerId)) return;
      g.pointers.delete(e.pointerId);
      // One finger of a pinch is still down. It pans from where it is.
      if (g.pointers.size > 0) { g.pinch = null; return; }
      finish();
      // A click on the background that did not pan closes the details.
      const { selected: chosen, selectedLink: link, onSelect: choose } = live.current;
      if (!g.moved && g.background && (chosen !== null || link)) choose(null);
    };
    const cancel = (e: PointerEvent) => {
      if (!gesture?.pointers.has(e.pointerId)) return;
      // A cancelled gesture chooses nothing, also when it did not move.
      gesture.moved = true;
      finish();
    };
    const lost = (e: PointerEvent) => {
      // Only the capture of the window counts. A button gives up the capture of a finger when the window takes it.
      if (e.target !== el || !gesture?.pointers.has(e.pointerId)) return;
      gesture.pointers.delete(e.pointerId);
      if (gesture.pointers.size === 0) finish(); else gesture.pinch = null;
    };
    const click = (e: MouseEvent) => {
      if (!swallow) { clicks++; return; }
      stopSwallow();
      clicks = 0;
      e.preventDefault(); e.stopPropagation();
    };
    // A double click counts two clicks. When one of them ended a drag, it is not a double click of the person.
    const dblclick = (e: MouseEvent) => {
      if (clicks >= 2) return;
      e.preventDefault(); e.stopPropagation();
    };
    const wheel = (e: WheelEvent) => {
      const { canvas: c, ready, touch: mark } = live.current;
      if (!ready) return;
      mark();
      e.preventDefault();
      if (e.ctrlKey || e.metaKey) {
        const at = point(e.clientX, e.clientY);
        c.zoomAt(c.now() * Math.exp(-e.deltaY * (e.deltaMode ? 0.05 : 0.0015)), at.x, at.y);
        return;
      }
      // A wheel counts in pixels, in lines or in pages.
      const unitX = e.deltaMode === 1 ? LINE : e.deltaMode === 2 ? el.clientWidth : 1, unitY = e.deltaMode === 1 ? LINE : e.deltaMode === 2 ? el.clientHeight : 1;
      let dx = e.deltaX * unitX, dy = e.deltaY * unitY;
      // A mouse with one wheel moves sideways with the Shift key.
      if (e.shiftKey && !dx) { dx = dy; dy = 0; }
      c.pan(-dx, -dy);
    };
    // The browser still scrolls a hidden overflow to show an element that gets the focus, such as a card reached by the Tab key.
    // That scroll becomes a move of the camera, so the window stays at its origin and the card is in sight.
    const scrolled = () => {
      const dx = el.scrollLeft, dy = el.scrollTop;
      if (!dx && !dy) return;
      el.scrollLeft = 0; el.scrollTop = 0;
      live.current.canvas.pan(-dx, -dy);
    };
    const on: [string, (e: never) => void, AddEventListenerOptions | boolean][] = [
      ['pointerdown', down, false], ['pointermove', move, false], ['pointerup', up, false], ['pointercancel', cancel, false],
      ['lostpointercapture', lost, false], ['click', click, true], ['dblclick', dblclick, true], ['keydown', stopSwallow, true],
      ['wheel', wheel, { passive: false }], ['scroll', scrolled, { passive: true }],
    ];
    for (const [type, listener, options] of on) el.addEventListener(type, listener as EventListener, options);
    return () => {
      clearTimeout(swallowTimer);
      for (const [type, listener, options] of on) el.removeEventListener(type, listener as EventListener, options);
    };
  }, []);

  const cardButton = (id: string) => [...(stage.current?.querySelectorAll<HTMLButtonElement>('.archb-card-main') ?? [])].find((el) => el.dataset.card === id) ?? null;
  const moveTo = (id: string | null) => {
    if (!id) return;
    setCursor(id);
    cardButton(id)?.focus({ preventScroll: true });
    const card = layout.byId.get(id);
    if (card) canvas.reveal(card);
  };
  const parent = board && board.breadcrumbs.length > 1 ? board.breadcrumbs[board.breadcrumbs.length - 2]! : null;

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || editable(e.target) || e.ctrlKey || e.metaKey || e.altKey) return;
    const done = () => e.preventDefault();
    // The context-menu key, or Shift and F10, opens the menu of the arrow or the card with the focus, or else of the board.
    if (e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) {
      const origin = e.target instanceof HTMLElement ? e.target : null;
      const link = linkFocus !== null ? layout.links.find((l) => l.index === linkFocus) : undefined;
      const target: MenuTarget = link ? { kind: 'link', from: link.from, to: link.to } : focused ? { kind: 'card', id: focused } : { kind: 'board' };
      const box = (target.kind === 'card' ? cardButton(target.id) : origin ?? stage.current)?.getBoundingClientRect();
      if (box) openMenu({ x: box.left + 8, y: box.top + Math.min(box.height, 32), target, origin });
      return done();
    }
    const direction = ARROWS[e.key];
    if (direction) {
      const from = focused ?? null;
      moveTo(from ? nearestCard(layout, from, direction) : tabStop);
      return done();
    }
    if (e.key === 'Home' || e.key === 'End') { moveTo(layout.cards[e.key === 'Home' ? 0 : layout.cards.length - 1]?.id ?? null); return done(); }
    if (e.key === '+' || e.key === '=') { canvas.step(1); return done(); }
    if (e.key === '-' || e.key === '_') { canvas.step(-1); return done(); }
    if (e.key === '0' || e.key === 'f' || e.key === 'F') { canvas.fit(); return done(); }
    // P shows the details of the card with the focus, and hides the details that are open.
    if (e.key === 'p' || e.key === 'P') {
      if (selected !== null || selectedLink) onSelect(null); else if (focused) onSelect(focused); else return;
      return done();
    }
    if (e.key === 'Escape' || e.key === 'Backspace') {
      // A focused arrow gives the focus back to its card. Then the details close. Then the board goes up.
      if (linkFocus !== null) { moveTo(tabStop); return done(); }
      if (selected !== null || selectedLink) { onSelect(null); return done(); }
      if (parent) { onUp(); return done(); }
    }
  };

  // What is emphasised: the card under the pointer, else the card with the focus, else the selected card.
  const active = [hovered, focused, selected].find((id) => id && layout.byId.has(id)) ?? null;
  const around = active ? near.get(active)?.ids : undefined;
  const marked = marks && (marks.size > 0 || dimUnmarked === 'always') ? marks : null;
  const dim = dimUnmarked && !!marked;
  const linkMarked = (l: LaidLink) => (markedLinks ? markedLinks.has(linkKey(l.from, l.to)) : !!marked && marked.has(l.from) && marked.has(l.to));
  const chosenLink = selectedLink ? layout.links.find((l) => l.from === selectedLink.from && l.to === selectedLink.to)?.index ?? null : null;
  const shownLink = linkHover ?? linkFocus ?? chosenLink;
  const quietCard = (id: string) => dimUnmarked === 'always' ? !marks?.has(id) : (active ? id !== active && !around?.has(id) && !(dim && marked!.has(id)) : dim && !marked!.has(id));
  const processes = useMemo(() => new Set([...cards.values()].map((c) => c.process).filter(Boolean)).size, [cards]);

  const total = layout.cards.length;
  const focusCard = board?.focus ?? null;
  const focusLabel = focusCard ? cardTitle(focusCard) : '';
  const label = (id: string) => { const c = cards.get(id); return c ? cardTitle(c) : id; };

  const fromMenu = (e: MouseEvent, target: MenuTarget) => {
    if (e.shiftKey) return;
    e.preventDefault(); e.stopPropagation();
    // The focus returns to the card, or to the board for an arrow and the background.
    const origin = target.kind === 'card' ? cardButton(target.id) : stage.current?.querySelector<HTMLElement>('[data-card][tabindex="0"]') ?? null;
    openMenu({ x: e.clientX, y: e.clientY, target, origin });
  };
  const copy = (text: string) => void copyText(text).then(() => setCopied(t('architecture.board.menu.copied', { text })), () => setCopied(''));
  const menuActions = (target: MenuTarget): ContextAction[] => {
    const out: (ContextAction | false | undefined)[] = [];
    const around: (ContextAction | false)[] = [
      !!parent && { id: 'up', label: t('architecture.board.menu.up'), icon: 'arrow-up', run: () => onUp() },
      { id: 'fit', label: t('architecture.board.fit'), icon: 'maximize-2', run: () => canvas.fit() },
    ];
    if (target.kind === 'card') {
      const card = cards.get(target.id);
      if (!card) return [];
      out.push(
        card.children > 0 && { id: 'open', label: t('architecture.board.menu.open'), icon: 'chevron-right', run: () => onOpen(card.id) },
        { id: 'details', label: t('architecture.board.menu.details'), icon: 'info', run: () => onSelect(card.id) },
        !!onAsk && { id: 'ask', label: t('architecture.board.menu.ask'), icon: 'message-square', run: () => onAsk([card.id]) },
        { id: 'copy-name', label: t('architecture.board.menu.copy_name'), icon: 'copy', run: () => copy(cardTitle(card)) },
        !!card.path && { id: 'copy-path', label: t('architecture.board.menu.copy_path'), icon: 'copy', run: () => copy(card.path) },
        !!onOpenSource && opensSource(card) && { id: 'source', label: t('architecture.board.menu.source'), icon: 'file-code', run: () => onOpenSource(card.path, card.line) },
      );
    } else if (target.kind === 'link') {
      out.push(
        !!onLink && { id: 'connections', label: t('architecture.board.menu.connections'), icon: 'link', run: () => onLink(target.from, target.to) },
        !!onAsk && { id: 'ask', label: t('architecture.board.menu.ask_link'), icon: 'message-square', run: () => onAsk([target.from, target.to]) },
      );
    } else {
      out.push(
        !!onAsk && { id: 'ask', label: t('architecture.board.menu.ask_board'), icon: 'message-square', run: () => onAsk([]) },
        { id: 'search', label: t('architecture.board.menu.search'), icon: 'search', run: () => {
          // A compact search is a button of the rail until it is opened, and the button opens its field with the focus.
          const root = stage.current?.closest('.archb');
          const field = root?.querySelector<HTMLInputElement>('[data-archb-search]');
          if (field) field.focus();
          else root?.querySelector<HTMLButtonElement>('.archb-search.compact > button')?.click();
        } },
      );
    }
    return [...out, ...around].filter((a): a is ContextAction => !!a);
  };
  const menuLabel = (target: MenuTarget) => target.kind === 'card' ? t('architecture.board.menu.of', { label: label(target.id) })
    : target.kind === 'link' ? t('architecture.board.menu.of', { label: t('architecture.board.link.title', { from: label(target.from), to: label(target.to) }) })
    : t('architecture.board.menu.of', { label: focusLabel });

  const drawCard = (place: LaidCard) => {
    const card = cards.get(place.id)!;
    const inside = place.group === 'inside', mark = marks?.get(card.id), isSelected = selected === card.id;
    const counts = near.get(card.id)?.counts ?? { uses: 0, usedBy: 0 };
    const title = cardTitle(card);
    const note = highlights ? card.changeNote : '';
    return <div key={card.id} data-change-task={note ? card.changeTaskId : undefined} class={cx('archb-card', highlights && card.changed > 0 && 'changed', inside ? 'inside' : 'outside', card.planned && 'planned', isSelected && 'selected', quietCard(card.id) && 'quiet', mark && 'marked')} data-id={card.id} data-group={place.group}
      data-mark={mark?.tone} data-openable={card.children > 0} style={{ left: place.x + 'px', top: place.y + 'px', width: place.width + 'px', height: place.height + 'px' }}
      onMouseEnter={() => hover(card.id)} onMouseLeave={() => hover((id) => (id === card.id ? null : id))} onContextMenu={(e) => fromMenu(e, { kind: 'card', id: card.id })}>
      <button type="button" class="archb-card-main" data-card={card.id} tabindex={tabStop === card.id ? 0 : -1} aria-pressed={isSelected} aria-label={cardName(card, counts, mark, highlights, reviewed?.get(card.id))} title={mark?.note || (note && t('architecture.board.card.change_note', { note })) || card.summary || undefined}
        onClick={() => { setCursor(card.id); onSelect(card.id); }}
        onDblClick={() => { if (card.children > 0) onOpen(card.id); }}
        onKeyDown={(e) => {
          // Enter drills into a card that holds other cards, and shows the details of any other card. Space always shows the details.
          if (e.key !== 'Enter' || e.ctrlKey || e.metaKey || e.altKey) return;
          e.preventDefault();
          if (card.children > 0) onOpen(card.id); else onSelect(card.id);
        }}
        onFocus={() => { focus(card.id); setCursor(card.id); }} onBlur={() => focus((id) => (id === card.id ? null : id))}>
        <span class="archb-card-head">
          <Icon name={cardIcon(card)} size={14} />
          <span class={cx('archb-card-label', card.kind === Kind.ENDPOINT && 'mono')}>{title}</span>
          {card.entryPoint && <span class="archb-card-entry"><Icon name="log-in" size={12} />{inside && <span>{t('architecture.board.card.entry')}</span>}</span>}
        </span>
        {inside && (changeNotes && note
          ? <span class="archb-card-summary archb-card-note" data-change-note="">{note}</span>
          : technicalWords() && card.technical
          ? <span class="archb-card-summary" data-technical="">{card.technical}</span>
          : <span class={cx('archb-card-summary', technicalWords() && card.path && 'mono')}>{technicalWords() ? card.path || card.summary : card.summary || card.path}</span>)}
        <span class="archb-card-meta">
          <span class="archb-card-kind">{sentence([cardKind(card), inside && card.files > 0 && t('architecture.board.card.files', { count: card.files })])}</span>
          {processes > 1 && card.process && <span class="tag archb-card-process">{card.process}</span>}
          {card.planned && <span class="archb-card-planned">{t('architecture.board.card.planned')}</span>}
          {badged(card.status) && <span class="archb-card-status">{statusName(card.status)}</span>}
          {highlights && card.changed > 0 && <span class="archb-card-flag changed"><Icon name="file-diff" size={11} />{card.changed}</span>}
          {card.findings > 0 && <span class="archb-card-flag findings"><Icon name="triangle-alert" size={11} />{card.findings}</span>}
          {(reviewed?.get(card.id) ?? 0) > 0 && <span class="archb-card-flag review"><Icon name="list-checks" size={11} />{reviewed!.get(card.id)}</span>}
          {card.corrected && <span class="archb-card-flag corrected"><Icon name="pencil" size={11} /></span>}
        </span>
      </button>
      {card.children > 0 && <button type="button" class="archb-card-open" tabindex={-1} aria-label={t('architecture.board.card.open', { label: title })} title={t('architecture.board.card.open', { label: title })} onClick={() => onOpen(card.id)}><Icon name="chevron-right" size={14} /></button>}
      {mark && <span class="archb-mark" data-tone={mark.tone} aria-hidden="true">{mark.order ? markOrders(mark) : <Icon name={MARK_ICON[mark.tone]} size={11} />}</span>}
    </div>;
  };
  const group = (name: LaidCard['group'], title: string) => {
    const list = layout.cards.filter((c) => c.group === name);
    return list.length > 0 && <div class="archb-group" role="group" aria-label={title}>{list.map(drawCard)}</div>;
  };

  const state = !board
    ? (busy ? <div class="archb-state" role="status"><Icon name="loader-circle" size={16} class="spin" /><span>{t('architecture.board.loading')}</span></div>
      : <div class="archb-state"><strong>{t('architecture.board.none')}</strong></div>)
    : total === 0 ? <div class="archb-state" data-empty><strong>{t('architecture.board.empty')}</strong><span>{empty ?? t('architecture.board.empty_hint')}</span></div> : null;

  const linkData = (l: LaidLink) => board!.links[l.index]!;
  const tipLink = shownLink !== null ? layout.links.find((l) => l.index === shownLink) ?? null : null;
  const tip = tipLink ? linkWords(linkData(tipLink), label(tipLink.from), label(tipLink.to)) : null;
  // The words of a link stand above its mark, and above an end of the link that they would otherwise cover.
  let tipTop = tipLink ? tipLink.label.y : 0;
  if (tipLink) for (const id of [tipLink.from, tipLink.to]) {
    const end = layout.byId.get(id), reach = TIP_HALF / canvas.zoom;
    if (end && tipLink.label.x > end.x - reach && tipLink.label.x < end.x + end.width + reach) tipTop = Math.min(tipTop, end.y);
  }
  const zoomPercent = Math.round(canvas.zoom * 100);
  // The picture is drawn on whole pixels of the screen, so that its texts stay sharp.
  const camX = Math.round(canvas.camera.x) + room.left, camY = Math.round(canvas.camera.y) + room.top;
  // Below life size the texts of the cards grow in the picture by this factor, so that they keep their size on the screen.
  const seen = clamp(canvas.zoom, READABLE_ZOOM, 1), grow = Math.round(1000 / seen) / 1000;
  // The arrows grow by less, so that a small picture does not fill with ink.
  const ink = Math.round(100 / Math.sqrt(seen)) / 100;
  const hasPager = !!board && (board.pages > 1 || board.moreCards > 0);

  return <section class="archb" aria-label={focusLabel ? t('architecture.board.region', { label: focusLabel }) : t('architecture.board.region_none')} onPointerDown={touch} onKeyDown={touch}>
    <div class="archb-stage" ref={stage} aria-busy={busy ? 'true' : undefined}>
      {/* The islands over the canvas. The ones along the top and the left keep their room when the picture is fitted. */}
      <header class="archb-bar archb-island" data-island="top">
        <button type="button" class="btn sm ghost icon archb-up" disabled={!parent} aria-label={parent ? t('architecture.board.up_to', { label: parent.label }) : t('architecture.board.up')}
          data-tip={parent ? t('architecture.board.up_to', { label: parent.label }) : undefined} onClick={() => onUp()}>
          <Icon name="arrow-up" size={14} />
        </button>
        <nav class="archb-crumbs" aria-label={t('architecture.board.crumbs')}>
          <ol>{(board?.breadcrumbs ?? []).map((c, i, all) => <li key={c.id}>
            {i > 0 && <Icon name="chevron-right" size={12} class="archb-crumb-sep" />}
            {i === all.length - 1 ? <span class="archb-crumb here" aria-current="location">{c.label}</span>
              : <button type="button" class="archb-crumb" onClick={() => onCrumb(c.id)}>{c.label}</button>}
          </li>)}</ol>
        </nav>
        {head}
      </header>
      {toolbar != null && <div class="archb-tools archb-island" data-island="left" role="group" aria-label={t('architecture.board.tools')}>{toolbar}</div>}
      {dock != null && <div class="archb-dock">{dock}</div>}
      {/* The corner holds the explanation of the lines, the way onward, and the zoom. They come before the picture, so the
          keyboard reaches the zoom before the cards. */}
      <div class="archb-corner">
        {board && total > 0 && <div class="archb-legend archb-island" aria-label={t('architecture.board.legend')} role="group">
          <span><svg width="26" height="8" aria-hidden="true"><path d="M 1 4 H 25" class="archb-key-line" /></svg><Term word={t('architecture.board.basis.observed')} explanation={t('architecture.board.legend_why.observed')} /></span>
          <span><svg width="26" height="8" aria-hidden="true"><path d="M 1 4 H 25" class="archb-key-line inferred" /></svg><Term word={t('architecture.board.basis.inferred')} explanation={t('architecture.board.legend_why.inferred')} /></span>
          <span><svg width="26" height="14" aria-hidden="true"><path d="M 1 7 H 25" class="archb-key-line" /><path d="M 10.5 1 V 13 M 15.5 1 V 13" class="archb-key-cross" /></svg><Term word={t('architecture.board.legend_crosses')} explanation={t('architecture.board.legend_why.crosses')} /></span>
        </div>}
        {board && (canvas.beyond || hasPager) && <div class="archb-foot archb-island" data-more="true">
          {canvas.beyond && <button type="button" class="btn sm ghost archb-beyond" onClick={() => canvas.onward()}>
            {t(canvas.beyond === 'right' ? 'architecture.board.beyond.right' : 'architecture.board.beyond.below')}<Icon name={canvas.beyond === 'right' ? 'arrow-right' : 'arrow-down'} size={14} />
          </button>}
          {hasPager && <div class="archb-pager" role="group" aria-label={t('architecture.board.pager')}>
            {board.pages > 1 && <button type="button" class="icon-btn sm" aria-label={t('architecture.board.page_previous')} title={t('architecture.board.page_previous')} disabled={board.page <= 0} onClick={() => onPage(board.page - 1)}><Icon name="chevron-left" size={14} /></button>}
            <span class="num">{sentence([board.pages > 1 && t('architecture.board.page_of', { page: board.page + 1, pages: board.pages }), board.moreCards > 0 && t('architecture.board.more_cards', { count: board.moreCards })])}</span>
            {board.pages > 1 && <button type="button" class="btn sm archb-pager-more" disabled={board.page >= board.pages - 1} onClick={() => onPage(board.page + 1)}>{t('architecture.board.page_more')}<Icon name="chevron-right" size={14} /></button>}
          </div>}
        </div>}
        <div class="archb-zoom archb-island" role="group" aria-label={t('architecture.board.zoom')}>
          <button type="button" class="icon-btn sm" aria-label={t('architecture.board.zoom_out')} title={t('architecture.board.zoom_out')} onClick={() => canvas.step(-1)}><Icon name="minus" size={14} /></button>
          <span class="num" aria-live="polite">{t('architecture.board.zoom_percent', { percent: zoomPercent })}</span>
          <button type="button" class="icon-btn sm" aria-label={t('architecture.board.zoom_in')} title={t('architecture.board.zoom_in')} onClick={() => canvas.step(1)}><Icon name="plus" size={14} /></button>
          <button type="button" class="btn sm ghost" onClick={() => canvas.fit()}>{t('architecture.board.fit')}</button>
        </div>
      </div>
      <div class={cx('archb-scroll', dragging && 'dragging')} ref={canvas.view} data-main data-room-left={room.left} data-room-top={room.top} onKeyDown={onKeyDown} onContextMenu={(e) => { if (board) fromMenu(e, { kind: 'board' }); }}>
        {state ?? <>
          <div class={cx('archb-world', (active || dim) && 'emphasis')} data-detail={detailAt(canvas.zoom)}
            style={{ width: layout.width + 'px', height: layout.height + 'px', transform: `translate(${camX}px, ${camY}px) scale(${canvas.zoom})`, '--archb-k': String(grow) }}>
            <p class="archb-sr">{t('architecture.board.keys')}</p>
            {layout.frame && <div class="archb-frame" style={{ left: layout.frame.x + 'px', top: layout.frame.y + 'px', width: layout.frame.width + 'px', height: layout.frame.height + 'px' }}>
              <span class="archb-frame-title">{focusCard && <Icon name={cardIcon(focusCard)} size={12} />}{focusLabel}</span>
            </div>}
            {layout.loose && layout.layers > 0 && <span class="archb-caption" style={{ left: layout.loose.x + 'px', top: layout.loose.y - 8 + 'px' }}>{t('architecture.board.loose')}</span>}
            <svg class="archb-links" width={layout.width} height={layout.height} viewBox={`0 0 ${layout.width} ${layout.height}`} aria-hidden="true">
              <defs><marker id={marker} markerUnits="userSpaceOnUse" viewBox="0 0 9 8" markerWidth={9 * ink} markerHeight={8 * ink} refX="8.5" refY="4" orient="auto"><path d="M 0 0 L 9 4 L 0 8 z" fill="context-stroke" /></marker></defs>
              {layout.links.map((l) => {
                const data = linkData(l), basis = data.basis === Basis.INFERRED ? 'inferred' : data.basis === Basis.MIXED ? 'mixed' : 'observed';
                const strong = (!!active && (l.from === active || l.to === active)) || l.index === shownLink || linkMarked(l);
                return <g key={l.index} class={cx('archb-link', basis, strong && 'strong', !strong && (active || dim || shownLink !== null) && 'quiet', l.index === chosenLink && 'selected', l.index === linkFocus && 'focused')} data-from={l.from} data-to={l.to} data-basis={basis} data-crosses={data.crossesProcess}>
                  <path class="archb-link-line" d={l.path} stroke-width={Math.round(thickness(data.connections) * ink * 100) / 100} marker-end={`url(#${marker})`} />
                  {data.crossesProcess && <g class="archb-link-cross" transform={`translate(${l.label.x} ${l.label.y}) rotate(${l.angle}) scale(${ink})`}><rect x="-6" y="-7" width="12" height="14" /><path d="M -2.5 -6 V 6 M 2.5 -6 V 6" /></g>}
                  {onLink && <path class="archb-link-hit" d={l.path} onContextMenu={(e) => fromMenu(e, { kind: 'link', from: l.from, to: l.to })} onMouseEnter={() => hoverLink(l.index)} onMouseLeave={() => hoverLink((i) => (i === l.index ? null : i))} onClick={() => onLink(l.from, l.to)} />}
                </g>;
              })}
            </svg>
            {group('inside', t('architecture.board.group.inside', { label: focusLabel }))}
            {group('usedBy', t('architecture.board.group.used_by', { label: focusLabel }))}
            {group('uses', t('architecture.board.group.uses', { label: focusLabel }))}
            {layout.usedByNote && <span class="archb-more" style={{ left: layout.usedByNote.x + 'px', top: layout.usedByNote.y + 'px', width: layout.usedByNote.width + 'px' }}>{t('architecture.board.more_used_by', { count: board!.moreUsedBy })}</span>}
            {layout.usesNote && <span class="archb-more" style={{ left: layout.usesNote.x + 'px', top: layout.usesNote.y + 'px', width: layout.usesNote.width + 'px' }}>{t('architecture.board.more_uses', { count: board!.moreUses })}</span>}
            {onLink && layout.links.length > 0 && <ul class="archb-sr archb-linklist" aria-label={t('architecture.board.links')}>
              {layout.links.map((l) => {
                const words = linkWords(linkData(l), label(l.from), label(l.to));
                return <li key={l.index}><button type="button" data-link={l.index} tabindex={tabStop !== null && (l.from === tabStop || l.to === tabStop) ? 0 : -1} aria-label={words.name}
                  onFocus={() => focusLink(l.index)} onBlur={() => focusLink((i) => (i === l.index ? null : i))} onClick={() => onLink(l.from, l.to)} /></li>;
              })}
            </ul>}
          </div>
          {tip && tipLink && <div class="archb-tip" role="presentation" style={{ left: camX + Math.round(tipLink.label.x * canvas.zoom) + 'px', top: camY + Math.round(tipTop * canvas.zoom) + 'px' }}>
            <b>{tip.title}</b><span>{tip.detail}</span>
          </div>}
        </>}
      </div>
      {menu && <ContextMenu x={menu.x} y={menu.y} label={menuLabel(menu.target)} actions={menuActions(menu.target)}
        onClose={(back) => { const origin = menu.origin; openMenu(null); if (back) origin?.focus({ preventScroll: true }); }} />}
      <span class="archb-sr" role="status">{copied}</span>
      {busy && board && <div class="archb-busy" role="status"><Icon name="loader-circle" size={14} class="spin" /><span>{t('architecture.board.loading')}</span></div>}
    </div>
  </section>;
}
