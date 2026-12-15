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
/** A board never opens smaller than this, so that its labels can be read. Fit can go lower. */
const OPEN_ZOOM = 0.7;
const STEPS = [0.15, 0.2, 0.25, 0.33, 0.5, 0.67, 0.8, 1, 1.25, 1.5, 2];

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
  /** The zoom that the last request asked for. It is ahead of `zoom` until the next draw. */
  now(): number;
  /** One step in or out. */
  step(direction: 1 | -1): void;
  /** Show the whole picture. */
  fit(): void;
  /** Zoom to a factor around a point of the window. Without a point, around its middle. */
  zoomAt(next: number, x?: number, y?: number): void;
  /** Bring a rectangle of the picture into sight. */
  reveal(rect: Rect, smooth?: boolean): void;
}

interface Pending { anchor?: { wx: number; wy: number; x: number; y: number }; scroll?: { left: number; top: number }; reveal?: Rect; smooth?: boolean }

/**
 * Keeps the zoom and the scroll position of a picture of a known size.
 * `key` names the board. A new key opens the board at a readable zoom with `home` in sight.
 */
export function useBoardCanvas(width: number, height: number, key: string, home: Rect | null): BoardCanvas {
  const view = useRef<HTMLDivElement>(null);
  const [zoom, setZoom] = useState(1);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const [, redraw] = useState(0);
  const pending = useRef<Pending>({});
  const opened = useRef<string | null>(null);
  // Two requests can arrive between two draws, such as two turns of a wheel. The second one builds on the first.
  const asked = useRef(zoom);
  const drawn = useRef(zoom);
  if (drawn.current !== zoom) { drawn.current = zoom; asked.current = zoom; }
  const change = (to: number) => { asked.current = to; setZoom(to); };

  useLayoutEffect(() => {
    const el = view.current;
    if (!el) return;
    const measure = () => setSize((s) => (s.w === el.clientWidth && s.h === el.clientHeight ? s : { w: el.clientWidth, h: el.clientHeight }));
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  const fitZoom = (w: number, h: number) => (!w || !h || !width || !height ? 1 : clamp(Math.min((w - PAD * 2) / width, (h - PAD * 2) / height), MIN_ZOOM, 1));
  const ox = Math.max(PAD, Math.round((size.w - width * zoom) / 2)), oy = Math.max(PAD, Math.round((size.h - height * zoom) / 2));

  useLayoutEffect(() => {
    if (opened.current === key || !width) return;
    opened.current = key;
    const el = view.current;
    change(clamp(fitZoom(el?.clientWidth ?? 0, el?.clientHeight ?? 0), OPEN_ZOOM, 1));
    pending.current = { scroll: { left: 0, top: 0 }, ...(home ? { reveal: home } : {}), ...(pending.current.reveal ? { reveal: pending.current.reveal } : {}), smooth: false };
  }, [key, width > 0]);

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

  const zoomAt = (next: number, x?: number, y?: number) => {
    const el = view.current, to = clamp(next, MIN_ZOOM, MAX_ZOOM);
    if (to === asked.current) return;
    if (el && !pending.current.anchor) {
      const ax = x ?? el.clientWidth / 2, ay = y ?? el.clientHeight / 2;
      pending.current = { anchor: { wx: (el.scrollLeft + ax - ox) / zoom, wy: (el.scrollTop + ay - oy) / zoom, x: ax, y: ay } };
    }
    change(to);
  };
  return {
    view, zoom, ox, oy, now: () => asked.current,
    surfaceWidth: Math.max(size.w, Math.ceil(width * zoom) + PAD * 2), surfaceHeight: Math.max(size.h, Math.ceil(height * zoom) + PAD * 2),
    step(direction) {
      const at = direction > 0 ? STEPS.find((s) => s > asked.current + 1e-6) : [...STEPS].reverse().find((s) => s < asked.current - 1e-6);
      if (at !== undefined) zoomAt(at);
    },
    fit() {
      const el = view.current;
      pending.current = { scroll: { left: 0, top: 0 } };
      change(fitZoom(el?.clientWidth ?? 0, el?.clientHeight ?? 0));
      redraw((n) => n + 1);
    },
    zoomAt,
    reveal(rect, smooth = true) { pending.current = { ...pending.current, reveal: rect, smooth }; redraw((n) => n + 1); },
  };
}
