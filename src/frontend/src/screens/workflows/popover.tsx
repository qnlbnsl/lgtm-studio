import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import type { PickerAnchor } from './next-step';

// Shared by the transition form and the next-step combobox. Like Menu, it shifts
// and flips against its available area; the canvas can keep scrolling behind it.
export function Popover({ title, close, children, anchor, trigger, ghost = false }: { title: string; close: (restoreFocus?: boolean) => void; children: ComponentChildren; anchor?: PickerAnchor; trigger?: HTMLElement; ghost?: boolean }) {
  const host = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState<{ left: number; top: number; width: number; maxHeight: number } | null>(null);
  const dismiss = useRef(close); dismiss.current = close;
  useLayoutEffect(() => {
    if (!anchor || !host.current) return;
    const place = () => {
      const canvas = trigger?.closest('.wfb')?.querySelector('.wfb-map-scroll');
      const box = canvas?.getBoundingClientRect();
      const leftEdge = Math.max(8, box?.left ?? 8), rightEdge = Math.min(innerWidth - 8, box?.right ?? innerWidth - 8);
      const topEdge = Math.max(8, box?.top ?? 8), bottomEdge = Math.min(innerHeight - 8, box?.bottom ?? innerHeight - 8);
      const width = Math.min(320, rightEdge - leftEdge);
      const maxHeight = Math.min(360, bottomEdge - topEdge);
      const height = Math.min(host.current!.offsetHeight, maxHeight);
      const origin = (ghost ? canvas?.querySelector('.wfb-ghost-node') : trigger)?.getBoundingClientRect() ?? anchor;
      const right = rightEdge - origin.right >= origin.left - leftEdge;
      const beside = right ? origin.right + 8 : origin.left - width - 8;
      const left = Math.max(leftEdge, Math.min(beside, rightEdge - width));
      const top = Math.max(topEdge, Math.min(origin.top, bottomEdge - height));
      setPosition({ left, top, width, maxHeight });
    };
    place(); const observer = new ResizeObserver(place); observer.observe(host.current);
    addEventListener('resize', place); addEventListener('scroll', place, true);
    return () => { observer.disconnect(); removeEventListener('resize', place); removeEventListener('scroll', place, true); };
  }, [anchor, trigger, ghost]);
  useEffect(() => {
    const previous = document.activeElement as HTMLElement;
    (host.current?.querySelector<HTMLElement>('[role=combobox]') ?? host.current?.querySelector<HTMLElement>('input, select, button'))?.focus();
    const contains = (target: EventTarget | null) => host.current?.contains(target as Node) || (trigger ? trigger.contains(target as Node) : host.current?.parentElement?.contains(target as Node));
    const outside = (e: PointerEvent | FocusEvent) => { if (host.current?.isConnected && !contains(e.target)) dismiss.current(false); };
    document.addEventListener('pointerdown', outside); document.addEventListener('focusin', outside);
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('focusin', outside); if (!anchor && document.activeElement === document.body) previous?.focus(); };
  }, []);
  return <div ref={host} class={'wfb-add-popover' + (anchor ? ' wfb-next-popover' : '')} style={anchor ? { position: 'fixed', left: (position?.left ?? -9999) + 'px', top: (position?.top ?? -9999) + 'px', width: (position?.width ?? 320) + 'px', maxHeight: (position?.maxHeight ?? 360) + 'px' } : undefined} role="dialog" aria-label={title} onKeyDown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); e.preventDefault(); close(); } }}>{children}</div>;
}
