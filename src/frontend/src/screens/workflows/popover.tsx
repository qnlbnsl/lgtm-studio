import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import type { PickerAnchor } from './next-step';

// Shared by the transition form and the next-step combobox. Like Menu, it shifts
// and flips against its available area; the canvas can keep scrolling behind it.
export function Popover({ title, close, children, anchor, trigger }: { title: string; close: (restoreFocus?: boolean) => void; children: ComponentChildren; anchor?: PickerAnchor; trigger?: HTMLElement }) {
  const host = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState<{ left: number; top: number; width: number } | null>(null);
  const dismiss = useRef(close); dismiss.current = close;
  useLayoutEffect(() => {
    if (!anchor || !host.current) return;
    const place = () => {
      const box = trigger?.closest('.wfb-map-scroll')?.getBoundingClientRect();
      const leftEdge = Math.max(8, box?.left ?? 8), rightEdge = Math.min(innerWidth - 8, box?.right ?? innerWidth - 8);
      const topEdge = Math.max(8, box?.top ?? 8), bottomEdge = Math.min(innerHeight - 8, box?.bottom ?? innerHeight - 8);
      const width = Math.min(360, rightEdge - leftEdge - 8);
      const height = host.current!.offsetHeight;
      const left = Math.max(leftEdge, Math.min(anchor.left, rightEdge - width));
      const below = anchor.bottom + 4;
      const top = Math.max(topEdge, Math.min(below + height <= bottomEdge ? below : anchor.top - height - 4, bottomEdge - height));
      setPosition({ left, top, width });
    };
    place(); const observer = new ResizeObserver(place); observer.observe(host.current);
    addEventListener('resize', place);
    return () => { observer.disconnect(); removeEventListener('resize', place); };
  }, [anchor, trigger]);
  useEffect(() => {
    const previous = document.activeElement as HTMLElement;
    (host.current?.querySelector<HTMLElement>('[role=combobox]') ?? host.current?.querySelector<HTMLElement>('input, select, button'))?.focus();
    const contains = (target: EventTarget | null) => host.current?.contains(target as Node) || (trigger ? trigger.contains(target as Node) : host.current?.parentElement?.contains(target as Node));
    const outside = (e: PointerEvent | FocusEvent) => { if (host.current?.isConnected && !contains(e.target)) dismiss.current(false); };
    document.addEventListener('pointerdown', outside); document.addEventListener('focusin', outside);
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('focusin', outside); if (!anchor && document.activeElement === document.body) previous?.focus(); };
  }, []);
  return <div ref={host} class={'wfb-add-popover' + (anchor ? ' wfb-next-popover' : '')} style={anchor ? { position: 'fixed', left: (position?.left ?? -9999) + 'px', top: (position?.top ?? -9999) + 'px', width: (position?.width ?? 360) + 'px' } : undefined} role="dialog" aria-label={title} onKeyDown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); e.preventDefault(); close(); } }}>{children}</div>;
}
