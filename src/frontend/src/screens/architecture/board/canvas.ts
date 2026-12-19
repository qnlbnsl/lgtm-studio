// The window onto one board: a camera with a zoom and a place, and the ways to change them.
//
// The window does not scroll. The picture is moved and scaled by one transform, so it can be dragged at any zoom,
// including a zoom at which the whole picture is smaller than the window.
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
/** A drag can move the picture almost out of the window, but this much of it stays inside, in pixels of the screen. */
export const KEEP = 96;
/** The zoom of a board that is too large for the window in both directions at the readable zoom. */
const PART_ZOOM = 0.5;
/** A board that fits the window only by its height opens no larger than this, so that the window shows more than one layer. */
const TALL_ZOOM = 0.7;
const STEPS = [0.15, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.85, 1, 1.25, 1.5, 2];
/** The length of an animated move of the camera, in milliseconds. */
const GLIDE_MS = 220;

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

/**
 * The camera of a board. A point of the picture at (wx, wy) stands at (x + wx * k, y + wy * k) in the window.
 * The place is kept in fractions of a pixel, so that many small moves of a trackpad add up. It is drawn rounded.
 */
export interface Camera { x: number; y: number; k: number }

/** A camera that does not depend on the size of the window: the point of the picture in the middle of it, and the zoom. */
export interface BoardPoint { cx: number; cy: number; k: number }

/** The point of the picture in the middle of a window, rounded so that an address keeps it short. */
export const pointOf = (cam: Camera, view: { w: number; h: number }): BoardPoint =>
  ({ cx: Math.round((view.w / 2 - cam.x) / cam.k), cy: Math.round((view.h / 2 - cam.y) / cam.k), k: Math.round(cam.k * 1000) / 1000 });
/** The camera that puts a point of the picture in the middle of a window. */
export const cameraAt = (point: BoardPoint, view: { w: number; h: number }): Camera =>
  ({ k: point.k, x: Math.round(view.w / 2 - point.cx * point.k), y: Math.round(view.h / 2 - point.cy * point.k) });

/** The point of the picture under a point of the window. */
export const toWorld = (cam: Camera, sx: number, sy: number): { x: number; y: number } => ({ x: (sx - cam.x) / cam.k, y: (sy - cam.y) / cam.k });
/** The point of the window over a point of the picture. */
export const toScreen = (cam: Camera, wx: number, wy: number): { x: number; y: number } => ({ x: cam.x + wx * cam.k, y: cam.y + wy * cam.k });

/** The camera at another zoom, with the point of the window at (sx, sy) over the same point of the picture as before. */
export function zoomAround(cam: Camera, k: number, sx: number, sy: number): Camera {
  const w = toWorld(cam, sx, sy);
  return { x: sx - w.x * k, y: sy - w.y * k, k };
}

/**
 * Keeps a part of the picture in the window, so that a drag or a wheel cannot lose it.
 * The part is KEEP pixels in each direction, or the whole picture when it is smaller than that.
 */
export function keepInside(cam: Camera, view: { w: number; h: number }, width: number, height: number): Camera {
  if (!view.w || !view.h || !width || !height) return cam;
  const axis = (at: number, size: number, window: number) => {
    const keep = Math.min(KEEP, size, window);
    return clamp(at, keep - size, window - keep);
  };
  const x = axis(cam.x, width * cam.k, view.w), y = axis(cam.y, height * cam.k, view.h);
  return x === cam.x && y === cam.y ? cam : { ...cam, x, y };
}

/** The camera that brings a rectangle of the picture into the window, or the same camera when the rectangle is in sight. */
export function revealCamera(cam: Camera, view: { w: number; h: number }, rect: Rect, margin = 24): Camera {
  const axis = (at: number, window: number, start: number, length: number) => {
    const s = at + start * cam.k, l = length * cam.k;
    const room = Math.max(0, Math.min(margin, (window - l) / 2));
    if (s < room) return at + room - s;
    if (s + l > window - room) return at - (s + l - window + room);
    return at;
  };
  const x = axis(cam.x, view.w, rect.x, rect.width), y = axis(cam.y, view.h, rect.y, rect.height);
  return x === cam.x && y === cam.y ? cam : { ...cam, x, y };
}

/** The camera that shows a whole picture in the middle of a window. */
export function fitCamera(view: { w: number; h: number }, width: number, height: number): Camera {
  const k = clamp(wholeZoom(view.w, view.h, width, height), MIN_ZOOM, 1);
  return { k, x: Math.round((view.w - width * k) / 2), y: Math.round((view.h - height * k) / 2) };
}

export interface BoardCanvas {
  view: RefObject<HTMLDivElement | null>;
  /** The camera of the last draw. */
  camera: Camera;
  /** The zoom of the last draw. It is `camera.k`. */
  zoom: number;
  /** Where the board opened on a part of the picture, the side on which the rest lies. Null once the person moved or zoomed. */
  beyond: 'right' | 'below' | null;
  /** The zoom that the last request asked for. It is ahead of `zoom` until the next draw. */
  now(): number;
  /** The camera that the last request asked for. It is ahead of `camera` until the next draw. */
  current(): Camera;
  /** One step in or out. */
  step(direction: 1 | -1): void;
  /** Show the whole picture, in the middle of the window. */
  fit(): void;
  /** Zoom to a factor around a point of the window. Without a point, around its middle. */
  zoomAt(next: number, x?: number, y?: number): void;
  /** Move the picture by a distance of the screen. It is the move of a drag or of a wheel. */
  pan(dx: number, dy: number): void;
  /** Put the camera where a gesture says, such as a pinch that zooms and moves at once. The picture stays in sight. */
  place(cam: Camera): void;
  /** Bring a rectangle of the picture into sight. */
  reveal(rect: Rect, smooth?: boolean): void;
  /** The person moved the picture. It is no longer fitted to the window when the window changes. */
  hold(): void;
  /** Move the picture by a part of the window towards the rest of it. */
  onward(): void;
  /** True once the person moved or zoomed the open board, false while it is fitted, and null before it opened. */
  held(): boolean | null;
}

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
 * Keeps the camera of a picture of a known size.
 * `key` names the board. A new key opens the board with every card in the window, or on `home` when the board is too large.
 * Until the person moves or zooms, the picture is fitted again whenever the window or the picture changes its size.
 * After that, a new size of the window keeps the point of the picture that was in the middle of the window in its middle.
 * `start` is a place that a board opens at instead, such as the place that an address kept. The person then holds it.
 */
export function useBoardCanvas(view: RefObject<HTMLDivElement | null>, size: ViewSize, width: number, height: number, key: string, home: Rect | null,
  start: BoardPoint | null = null): BoardCanvas {
  const [camera, setCamera] = useState<Camera>({ x: 0, y: 0, k: 1 });
  const [part, setPart] = useState(false);
  // The camera that the last request asked for. Two requests can arrive between two draws, such as two turns of a wheel,
  // and the second one builds on the first.
  const asked = useRef(camera);
  const opened = useRef<string | null>(null);
  // What keeps the picture fitted: the way a board opens, the Fit button, or nothing once the person took over.
  const auto = useRef<'open' | 'fit' | null>('open');
  // A reveal waits for a window with a size and a picture with a size.
  const pending = useRef<{ rect: Rect; smooth: boolean } | null>(null);
  const [, redraw] = useState(0);
  const glide = useRef(0);
  const last = useRef<ViewSize>({ w: 0, h: 0 });
  // The camera where a board that opened on a part of the picture was put. The hint about the rest goes away when the picture leaves it.
  const placed = useRef<Camera | null>(null);

  const stop = () => { if (glide.current) { cancelAnimationFrame(glide.current); glide.current = 0; } };
  const set = (cam: Camera) => { asked.current = cam; setCamera(cam); };
  const jump = (cam: Camera) => { stop(); set(cam); };
  /** Moves the camera to a place, over a short time unless the person asked for reduced motion. The zoom does not change. */
  const go = (to: Camera, smooth: boolean) => {
    stop();
    const from = asked.current;
    if (!smooth || prefersReducedMotion() || typeof requestAnimationFrame !== 'function') { set(to); return; }
    // The clock of the glide starts at its first frame, because the time of a frame is not the time of `performance.now()`.
    let start = -1;
    const frame = (time: number) => {
      if (start < 0) start = time;
      const p = clamp((time - start) / GLIDE_MS, 0, 1), e = 1 - (1 - p) ** 3;
      set(p >= 1 ? to : { k: to.k, x: from.x + (to.x - from.x) * e, y: from.y + (to.y - from.y) * e });
      glide.current = p >= 1 ? 0 : requestAnimationFrame(frame);
    };
    glide.current = requestAnimationFrame(frame);
  };
  useLayoutEffect(() => stop, []);

  const fitted = () => fitCamera(size, width, height);
  const opening = (): Camera => {
    const to = openingZoom(size.w, size.h, width, height), k = to.zoom;
    if (to.whole) return fitted();
    // The left side of the picture, with the home card in the middle of the height of the window.
    // The picture does not leave more than PAD of empty room below itself.
    const x = Math.max(PAD, Math.round((size.w - width * k) / 2)), top = Math.max(PAD, Math.round((size.h - height * k) / 2));
    let y = home ? Math.min(top, Math.round(size.h / 2 - (home.y + home.height / 2) * k)) : top;
    y = Math.max(y, Math.min(top, Math.round(size.h - PAD - height * k)));
    return { x, y, k };
  };

  const place = (mode: 'open' | 'fit') => {
    if (mode === 'fit') { jump(fitted()); setPart(false); return; }
    const whole = openingZoom(size.w, size.h, width, height).whole, cam = opening();
    jump(cam);
    setPart(!whole);
    placed.current = whole ? null : cam;
    if (!whole) auto.current = null;
  };

  useLayoutEffect(() => {
    const before = last.current;
    last.current = size;
    if (!width || !size.w || !size.h) return;
    if (opened.current !== key) {
      opened.current = key;
      auto.current = 'open';
      if (start) {
        auto.current = null; setPart(false); placed.current = null;
        jump(keepInside(cameraAt({ ...start, k: clamp(start.k, MIN_ZOOM, MAX_ZOOM) }, size), size, width, height));
        return;
      }
    }
    if (auto.current) { place(auto.current); return; }
    // The person took over: the point in the middle of the window stays in its middle.
    if (before.w && before.h && (before.w !== size.w || before.h !== size.h)) {
      const cam = asked.current;
      jump({ ...cam, x: cam.x + (size.w - before.w) / 2, y: cam.y + (size.h - before.h) / 2 });
    }
  }, [key, width, height, size.w, size.h]);

  // Runs after every draw, so that a reveal is answered with the camera of the board as it opened.
  useLayoutEffect(() => {
    const p = pending.current;
    if (!p || !width || !size.w || !size.h) return;
    pending.current = null;
    const from = asked.current, to = revealCamera(from, size, p.rect);
    if (to === from) return;
    // A reveal that moves a board which opened on a part of it far enough also ends the hint about the rest.
    const at = placed.current;
    if (part && at && Math.max(Math.abs(to.x - at.x), Math.abs(to.y - at.y)) > 24) setPart(false);
    go(to, p.smooth);
  });

  const hold = () => { auto.current = null; setPart(false); };
  const pan = (dx: number, dy: number) => {
    if (!dx && !dy) return;
    hold();
    const cam = asked.current;
    jump(keepInside({ ...cam, x: cam.x + dx, y: cam.y + dy }, size, width, height));
  };
  const zoomAt = (next: number, x?: number, y?: number) => {
    const to = clamp(next, MIN_ZOOM, MAX_ZOOM);
    if (to === asked.current.k) return;
    hold();
    jump(keepInside(zoomAround(asked.current, to, x ?? size.w / 2, y ?? size.h / 2), size, width, height));
  };
  const wide = width * camera.k + PAD * 2 > size.w, tall = height * camera.k + PAD * 2 > size.h;
  const beyond = !part ? null : wide ? 'right' : tall ? 'below' : null;
  return {
    view, camera, zoom: camera.k, beyond, now: () => asked.current.k, current: () => asked.current, hold, zoomAt, pan,
    held: () => (opened.current === key && width && size.w && size.h ? auto.current === null : null),
    place(cam) {
      hold();
      jump(keepInside({ ...cam, k: clamp(cam.k, MIN_ZOOM, MAX_ZOOM) }, size, width, height));
    },
    step(direction) {
      const k = asked.current.k;
      const at = direction > 0 ? STEPS.find((s) => s > k + 1e-6) : [...STEPS].reverse().find((s) => s < k - 1e-6);
      if (at !== undefined) zoomAt(at);
    },
    fit() {
      auto.current = 'fit';
      pending.current = null;
      place('fit');
    },
    reveal(rect, smooth = true) { pending.current = { rect, smooth }; redraw((n) => n + 1); },
    onward() {
      const side = beyond, cam = asked.current;
      hold();
      if (!side) return;
      // The move stops where the end of the picture reaches the edge of the window with PAD of room.
      const to = side === 'right'
        ? { ...cam, x: Math.max(Math.min(cam.x, size.w - PAD - width * cam.k), cam.x - Math.round(size.w * 0.8)) }
        : { ...cam, y: Math.max(Math.min(cam.y, size.h - PAD - height * cam.k), cam.y - Math.round(size.h * 0.8)) };
      go(to, true);
    },
  };
}
