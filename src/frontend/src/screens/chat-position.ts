import type { DOMAttributes } from 'preact';
import { useLayoutEffect, useRef } from 'preact/hooks';
import { persist, remember } from '../lib';

type Position = { right: number; bottom: number };
type Drag = { id: number; x: number; y: number; start: Position; moved: boolean };

function positionOf(el: HTMLElement): Position {
  const rect = el.getBoundingClientRect();
  return { right: innerWidth - rect.right, bottom: innerHeight - rect.bottom };
}

// Keep the same anchor as the resize grips. A smaller viewport temporarily
// constrains the position without overwriting the user's preferred location.
function place(el: HTMLElement, pos: Position | null) {
  if (!pos) {
    el.style.right = el.style.bottom = '';
    return;
  }
  const rect = el.getBoundingClientRect();
  el.style.right = Math.max(0, Math.min(pos.right, innerWidth - rect.width)) + 'px';
  el.style.bottom = Math.max(0, Math.min(pos.bottom, innerHeight - rect.height)) + 'px';
}

export function useChatPosition(ref: { current: HTMLElement | null }, key: string, enabled: boolean): DOMAttributes<HTMLElement> {
  const drag = useRef<Drag | null>(null);
  const suppressClick = useRef(false);
  const saved = useRef<Position | null>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || !enabled) return;
    const pos = persist<Position | null>(key, null);
    saved.current = pos && Number.isFinite(pos.right) && Number.isFinite(pos.bottom) ? pos : null;
    const fit = () => { if (!drag.current) place(el, saved.current); };
    fit();
    const observer = new ResizeObserver(fit);
    observer.observe(el);
    window.addEventListener('resize', fit);
    return () => {
      observer.disconnect();
      window.removeEventListener('resize', fit);
      drag.current = null;
      place(el, null);
    };
  }, [enabled, key, ref]);

  function save(pos: Position | null) {
    saved.current = pos;
    remember(key, pos);
    place(ref.current!, pos);
  }

  if (!enabled) return {};
  return {
    onPointerDown(e) {
      if (!e.isPrimary || e.button !== 0) return;
      suppressClick.current = false;
      if (e.currentTarget !== ref.current && (e.target as Element).closest('button')) return;
      e.currentTarget.setPointerCapture(e.pointerId);
      drag.current = { id: e.pointerId, x: e.clientX, y: e.clientY, start: positionOf(ref.current!), moved: false };
    },
    onPointerMove(e) {
      const d = drag.current;
      if (!d || d.id !== e.pointerId) return;
      const dx = e.clientX - d.x, dy = e.clientY - d.y;
      if (!d.moved && Math.hypot(dx, dy) < 5) return;
      d.moved = true;
      place(ref.current!, { right: d.start.right - dx, bottom: d.start.bottom - dy });
    },
    onPointerUp(e) {
      const d = drag.current;
      if (!d || d.id !== e.pointerId) return;
      drag.current = null;
      suppressClick.current = d.moved;
      if (d.moved) save(positionOf(ref.current!));
    },
    onLostPointerCapture(e) {
      if (drag.current?.id !== e.pointerId) return;
      drag.current = null;
      place(ref.current!, saved.current);
    },
    onClickCapture(e) {
      if (!suppressClick.current || !e.detail) return;
      suppressClick.current = false;
      e.preventDefault();
      e.stopPropagation();
    },
    onKeyDown(e) {
      if (e.target !== e.currentTarget || e.altKey || e.metaKey || e.ctrlKey) return;
      const step = e.shiftKey ? 64 : 16;
      const dx = e.key === 'ArrowLeft' ? -step : e.key === 'ArrowRight' ? step : 0;
      const dy = e.key === 'ArrowUp' ? -step : e.key === 'ArrowDown' ? step : 0;
      if (!dx && !dy && e.key !== 'Home') return;
      e.preventDefault();
      e.stopPropagation();
      const el = ref.current!;
      const pos = positionOf(el);
      if (e.key === 'Home') return save(null);
      place(el, { right: pos.right - dx, bottom: pos.bottom - dy });
      save(positionOf(el));
    },
  };
}
