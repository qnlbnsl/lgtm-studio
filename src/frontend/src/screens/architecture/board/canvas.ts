// The window onto one board: its zoom, its scroll position, and the ways to change them.
//
// The Design page has a canvas of its own in screens/design.tsx. This one is separate for three reasons.
// It knows the size of its world from the layout, so it measures nothing.
// It zooms around the pointer, which a pinch and a wheel with the Control key need.
// It moves without animation when the person asked for reduced motion.
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { RefObject } from 'preact';
import { clamp } from '../../../lib';
import type { Rect } from './layout';

export const MIN_ZOOM = 0.15, MAX_ZOOM = 2;
/** The space between the edge of the window and the picture, in pixels of the screen. */
export const PAD = 32;
/** The labels of the cards stay readable down to this zoom, so a board does not open smaller. Fit can go lower. */
export const READABLE_ZOOM = 0.4;
/** The zoom of a board that is too large for the window in both directions at the readable zoom. */
const PART_ZOOM = 0.5;
/** A board that fits the window only by its height opens no larger than this, so that the window shows more than one layer. */
const TALL_ZOOM = 0.7;
const STEPS = [0.15, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.85, 1, 1.25, 1.5, 2];

/** The zoom at which a whole picture fits a window, never larger than life. It is 1 while a size is unknown. */
export function wholeZoom(w: number, h: number, width: number, height: number): number {
  if (!w || !h || !width || !height) return 1;
  // Rounded down, so that the picture never asks for one pixel more than the window has.
  return Math.max(0.01, Math.floor(Math.min(1, (w - PAD * 2) / width, (h - PAD * 2) / height) * 1000) / 1000);
}

/**
 * How a board opens. It shows every card when that leaves the labels readable.
 * Otherwise it shows the left side, where the entry points stand, and `whole` is false.
 */
export function openingZoom(w: number, h: number, width: number, height: number): { zoom: number; whole: boolean } {
  const whole = wholeZoom(w, h, width, height);
  if (whole >= READABLE_ZOOM) return { zoom: whole, whole: true };
  const tall = Math.floor((h - PAD * 2) / height * 1000) / 1000;
  return { zoom: tall >= READABLE_ZOOM ? Math.min(tall, TALL_ZOOM) : PART_ZOOM, whole: false };
}

/** True when the person asked the system for less motion. */
export function prefersReducedMotion(): boolean {
  return typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
}

/** The scroll position that brings a rectangle of the screen into a window, or the same position when it is in sight. */
export function revealScroll(view: { left: number; top: number; width: number; height: number }, rect: Rect, margin = 24): { left: number; top: number } {
  const axis = (at: number, size: number, start: number, length: number) => {
    const room = Math.max(0, Math.min(margin, (size - length) / 2));
    if (start < at + room) return start - room;
    if (start + length > at + size - room) return start + length - size + room;
    return at;
  };
  return { left: Math.max(0, axis(view.left, view.width, rect.x, rect.width)), top: Math.max(0, axis(view.top, view.height, rect.y, rect.height)) };
}

export interface BoardCanvas {
  view: RefObject<HTMLDivElement | null>;
  zoom: number;
  /** Where the picture starts inside the scrolled surface, and the size of that surface, in pixels of the screen. */
  ox: number; oy: number; surfaceWidth: number; surfaceHeight: number;
  /** Where the board opened on a part of the picture, the side on which the rest lies. Null once the person moved or zoomed. */
  beyond: 'right' | 'below' | null;
  /** The zoom that the last request asked for. It is ahead of `zoom` until the next draw. */
  now(): number;
  /** One step in or out. */
  step(direction: 1 | -1): void;
  /** Show the whole picture, in the middle of the window. */
  fit(): void;
  /** Zoom to a factor around a point of the window. Without a point, around its middle. */
  zoomAt(next: number, x?: number, y?: number): void;
  /** Bring a rectangle of the picture into sight. */
  reveal(rect: Rect, smooth?: boolean): void;
  /** The person moved the picture. It is no longer fitted to the window when the window changes. */
  hold(): void;
  /** Move the picture by a part of the window towards the rest of it. */
  onward(): void;
}

interface Pending { anchor?: { wx: number; wy: number; x: number; y: number }; scroll?: { left: number; top: number }; reveal?: Rect; smooth?: boolean }
export interface ViewSize { w: number; h: number }

/** Measures the window of a board. The size is zero until the window is drawn. */
export function useViewSize(): { view: RefObject<HTMLDivElement | null>; size: ViewSize } {
  const view = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState<ViewSize>({ w: 0, h: 0 });
  useLayoutEffect(() => {
    const el = view.current;
    if (!el) return;
    const measure = () => setSize((s) => (s.w === el.clientWidth && s.h === el.clientHeight ? s : { w: el.clientWidth, h: el.clientHeight }));
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    // The answer to a new size changes the page, so it waits for the next frame. An observer must not answer itself.
    let frame = 0;
    const observer = new ResizeObserver(() => { cancelAnimationFrame(frame); frame = requestAnimationFrame(measure); });
    observer.observe(el);
    return () => { cancelAnimationFrame(frame); observer.disconnect(); };
  }, []);
  return { view, size };
}

/**
 * Keeps the zoom and the scroll position of a picture of a known size.
 * `key` names the board. A new key opens the board with every card in the window, or on `home` when the board is too large.
 * Until the person moves or zooms, the picture is fitted again whenever the window or the picture changes its size.
 */
export function useBoardCanvas(view: RefObject<HTMLDivElement | null>, size: ViewSize, width: number, height: number, key: string, home: Rect | null): BoardCanvas {
  const [zoom, setZoom] = useState(1);
  const [, redraw] = useState(0);
  const [part, setPart] = useState(false);
  const pending = useRef<Pending>({});
  const opened = useRef<string | null>(null);
  // Where a board that opened on a part of the picture was put. The hint about the rest goes away when the picture leaves that place.
  const placed = useRef({ left: 0, top: 0 });
  // What keeps the picture fitted: the way a board opens, the Fit button, or nothing once the person took over.
  const auto = useRef<'open' | 'fit' | null>('open');
  // Two requests can arrive between two draws, such as two turns of a wheel. The second one builds on the first.
  const asked = useRef(zoom);
  const drawn = useRef(zoom);
  if (drawn.current !== zoom) { drawn.current = zoom; asked.current = zoom; }
  const change = (to: number) => { asked.current = to; setZoom(to); };

  const ox = Math.max(PAD, Math.round((size.w - width * zoom) / 2)), oy = Math.max(PAD, Math.round((size.h - height * zoom) / 2));

  const place = (mode: 'open' | 'fit') => {
    if (mode === 'fit') {
      change(clamp(wholeZoom(size.w, size.h, width, height), MIN_ZOOM, 1));
      pending.current = { scroll: { left: 0, top: 0 } };
      setPart(false);
      return;
    }
    const to = openingZoom(size.w, size.h, width, height), asks = pending.current.reveal;
    change(to.zoom);
    setPart(!to.whole);
    if (to.whole) { pending.current = { scroll: { left: 0, top: 0 } }; return; }
    // The left side of the picture, with the home card in the middle of the height of the window.
    const startY = Math.max(PAD, Math.round((size.h - height * to.zoom) / 2));
    const top = home ? Math.max(0, Math.round(startY + (home.y + home.height / 2) * to.zoom - size.h / 2)) : 0;
    pending.current = { scroll: { left: 0, top }, ...(asks ? { reveal: asks } : {}), smooth: false };
    placed.current = { left: 0, top };
    auto.current = null;
  };

  useLayoutEffect(() => {
    const el = view.current;
    if (!el || !part) return;
    // The rest lies to the right when the picture is wider than the window, and below otherwise.
    const moved = () => {
      const wide = el.scrollWidth > el.clientWidth + 1;
      if (wide ? Math.abs(el.scrollLeft - placed.current.left) > 24 : Math.abs(el.scrollTop - placed.current.top) > 24) setPart(false);
    };
    el.addEventListener('scroll', moved, { passive: true });
    return () => el.removeEventListener('scroll', moved);
  }, [part]);

  useLayoutEffect(() => {
    if (!width) return;
    if (opened.current !== key) { opened.current = key; auto.current = 'open'; }
    if (auto.current) place(auto.current);
  }, [key, width, height, size.w, size.h]);

  // Runs after every draw, so a request to move is answered with the zoom that the draw used.
  useLayoutEffect(() => {
    const el = view.current, p = pending.current;
    if (!el || (!p.anchor && !p.scroll && !p.reveal)) return;
    pending.current = {};
    if (p.anchor) { el.scrollLeft = p.anchor.wx * zoom + ox - p.anchor.x; el.scrollTop = p.anchor.wy * zoom + oy - p.anchor.y; }
    if (p.scroll) { el.scrollLeft = p.scroll.left; el.scrollTop = p.scroll.top; }
    if (p.reveal && el.clientWidth) {
      const to = revealScroll({ left: el.scrollLeft, top: el.scrollTop, width: el.clientWidth, height: el.clientHeight },
        { x: ox + p.reveal.x * zoom, y: oy + p.reveal.y * zoom, width: p.reveal.width * zoom, height: p.reveal.height * zoom });
      if (to.left === el.scrollLeft && to.top === el.scrollTop) return;
      if (typeof el.scrollTo === 'function') el.scrollTo({ ...to, behavior: p.smooth && !prefersReducedMotion() ? 'smooth' : 'auto' });
      else { el.scrollLeft = to.left; el.scrollTop = to.top; }
    }
  });

  const hold = () => { auto.current = null; setPart(false); };
  const zoomAt = (next: number, x?: number, y?: number) => {
    const el = view.current, to = clamp(next, MIN_ZOOM, MAX_ZOOM);
    if (to === asked.current) return;
    hold();
    if (el && !pending.current.anchor) {
      const ax = x ?? el.clientWidth / 2, ay = y ?? el.clientHeight / 2;
      pending.current = { anchor: { wx: (el.scrollLeft + ax - ox) / zoom, wy: (el.scrollTop + ay - oy) / zoom, x: ax, y: ay } };
    }
    change(to);
  };
  const surfaceWidth = Math.max(size.w, Math.ceil(width * zoom) + PAD * 2), surfaceHeight = Math.max(size.h, Math.ceil(height * zoom) + PAD * 2);
  const beyond = !part ? null : surfaceWidth > size.w ? 'right' : surfaceHeight > size.h ? 'below' : null;
  return {
    view, zoom, ox, oy, surfaceWidth, surfaceHeight, beyond, now: () => asked.current, hold, zoomAt,
    step(direction) {
      const at = direction > 0 ? STEPS.find((s) => s > asked.current + 1e-6) : [...STEPS].reverse().find((s) => s < asked.current - 1e-6);
      if (at !== undefined) zoomAt(at);
    },
    fit() {
      auto.current = 'fit';
      place('fit');
      redraw((n) => n + 1);
    },
    reveal(rect, smooth = true) { pending.current = { ...pending.current, reveal: rect, smooth }; redraw((n) => n + 1); },
    onward() {
      const el = view.current, side = beyond;
      hold();
      if (!el || !side) return;
      const to = { left: el.scrollLeft + (side === 'right' ? Math.round(el.clientWidth * 0.8) : 0), top: el.scrollTop + (side === 'below' ? Math.round(el.clientHeight * 0.8) : 0) };
      if (typeof el.scrollTo === 'function') el.scrollTo({ ...to, behavior: prefersReducedMotion() ? 'auto' : 'smooth' });
      else { el.scrollLeft = to.left; el.scrollTop = to.top; }
    },
  };
}
