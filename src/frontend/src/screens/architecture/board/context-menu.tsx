import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon, clamp } from '../../../lib';

export interface ContextAction {
  id: string;
  label: string;
  icon: string;
  run: () => void;
}

export interface ContextMenuProps {
  /** The point of the window where the menu opens: the pointer, or the corner of the element with the focus. */
  x: number;
  y: number;
  /** The name of the menu, which says what it is about. */
  label: string;
  actions: readonly ContextAction[];
  /** Closes the menu. `back` is true when the focus should return to where the menu was opened. */
  onClose: (back: boolean) => void;
}

/**
 * A menu at a point of the window, as a right click or the context-menu key opens it.
 * The arrow keys, Home and End move between the actions, Enter or a click runs one, and Escape, Tab or a press elsewhere closes it.
 */
export function ContextMenu({ x, y, label, actions, onClose }: ContextMenuProps) {
  const menu = useRef<HTMLDivElement>(null);
  const [at, setAt] = useState({ left: -9999, top: -9999 });
  const [active, setActive] = useState(0);
  const closing = useRef(onClose); closing.current = onClose;

  useLayoutEffect(() => {
    const box = menu.current!.getBoundingClientRect();
    setAt({ left: clamp(x, 8, innerWidth - box.width - 8), top: clamp(y, 8, innerHeight - box.height - 8) });
  }, [x, y, actions.length]);
  useEffect(() => { menu.current?.querySelectorAll<HTMLElement>('.menu-item')[active]?.focus({ preventScroll: true }); }, [active, at]);
  useEffect(() => {
    const away = (e: PointerEvent) => { if (!menu.current?.contains(e.target as Node)) closing.current(false); };
    const resize = () => closing.current(false);
    addEventListener('pointerdown', away, true); addEventListener('resize', resize);
    return () => { removeEventListener('pointerdown', away, true); removeEventListener('resize', resize); };
  }, []);

  // The focus returns first, so that an action that moves it, such as Search, keeps its own.
  const run = (action: ContextAction) => { closing.current(true); action.run(); };
  const onKeyDown = (e: KeyboardEvent) => {
    // The keys of the board, such as F to fit, do not reach it while the menu is open.
    e.stopPropagation();
    const last = actions.length - 1;
    const step = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0;
    if (step) setActive((i) => (i + step + actions.length) % actions.length);
    else if (e.key === 'Home') setActive(0);
    else if (e.key === 'End') setActive(last);
    else if (e.key === 'Escape') closing.current(true);
    else if (e.key === 'Tab') closing.current(true);
    else if (e.key === 'Enter' || e.key === ' ') { const action = actions[active]; if (action) run(action); }
    else return;
    e.preventDefault();
  };

  return <div ref={menu} class="menu archb-context" role="menu" aria-label={label} tabIndex={-1} style={{ left: at.left + 'px', top: at.top + 'px' }}
    onKeyDown={onKeyDown} onContextMenu={(e) => e.preventDefault()}>
    {actions.map((action, i) => <button key={action.id} type="button" role="menuitem" class="menu-item" tabIndex={i === active ? 0 : -1} data-active={i === active}
      onMouseEnter={() => setActive(i)} onClick={() => run(action)}>
      <Icon name={action.icon} size={14} /><span class="grow truncate">{action.label}</span>
    </button>)}
  </div>;
}
