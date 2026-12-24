// The search field of the map. The page searches, and the box shows the hits and reports the one that a person picks.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ArchitectureHit } from '@lgtm/api/architecture';
import { Icon, cx, uid } from '../../../lib';
import { t } from '../../../texts';
import { useListKeys } from './parts';
import type { SearchBoxProps } from './types';
import { cardIcon, cardKind, cardTitle } from './words';
import '../../../css/architecture-board.css';

const typing = (target: EventTarget | null): boolean => target instanceof HTMLElement && (target.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(target.tagName));
/** Where a hit is: the labels of the path from the system view, without the hit itself. */
const trail = (hit: ArchitectureHit): string => hit.breadcrumbs.filter((c) => c.id !== hit.card?.id).map((c) => c.label).join(' / ');

export function SearchBox({ hits, total, busy, onQuery, onPick, delay = 150, hotkey = true, compact = false }: SearchBoxProps) {
  const base = useMemo(() => uid('archb-search'), []);
  const input = useRef<HTMLInputElement>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [text, setText] = useState('');
  const [open, setOpen] = useState(false);
  // A compact box is a button until it is used. Its field stays out while it holds a query.
  const [out, setOut] = useState(false);
  const focusOnShow = useRef(false);
  const fieldOut = !compact || out;
  const reveal = useRef(() => {});
  reveal.current = () => {
    if (fieldOut) { input.current?.focus(); input.current?.select(); return; }
    focusOnShow.current = true;
    setOut(true);
  };
  useLayoutEffect(() => {
    if (!out || !focusOnShow.current) return;
    focusOnShow.current = false;
    input.current?.focus();
  }, [out]);
  const shown = hits.filter((h) => h.card);
  const listed = open && text.trim() !== '';

  const ask = (next: string) => {
    if (timer.current) clearTimeout(timer.current);
    timer.current = null;
    if (!next.trim() || delay <= 0) onQuery(next.trim());
    else timer.current = setTimeout(() => { timer.current = null; onQuery(next.trim()); }, delay);
  };
  useEffect(() => () => { if (timer.current) clearTimeout(timer.current); }, []);
  const pick = (hit: ArchitectureHit) => { setOpen(false); onPick(hit); };
  const keys = useListKeys(listed ? shown.length : 0, (i) => pick(shown[i]!), () => {
    if (!text && !open) return false;
    if (text) { setText(''); ask(''); } else input.current?.blur();
    setOpen(false);
    return true;
  });

  // The `/` key moves the focus into the box, unless a person is typing somewhere.
  useLayoutEffect(() => {
    if (!hotkey) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== '/' || e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || typing(e.target)) return;
      e.preventDefault(); reveal.current();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [hotkey]);

  const label = t('architecture.board.search.label');
  if (!fieldOut) return <div class="archb-search compact">
    <button type="button" class="btn arch-tool" aria-label={label} data-tip={label} aria-keyshortcuts={hotkey ? '/' : undefined} onClick={() => reveal.current()}>
      <Icon name="search" size={14} />
    </button>
  </div>;
  const field = <div class="search">
      <Icon name="search" size={14} />
      <input ref={input} class="input" type="text" role="combobox" autocomplete="off" spellcheck={false} data-archb-search value={text}
        placeholder={t('architecture.board.search.placeholder')} aria-label={t('architecture.board.search.label')} aria-keyshortcuts={hotkey ? '/' : undefined}
        aria-expanded={listed} aria-controls={base + '-list'} aria-autocomplete="list" aria-activedescendant={keys.active >= 0 ? base + '-hit-' + keys.active : undefined} aria-busy={busy ? 'true' : undefined}
        onInput={(e) => { const next = e.currentTarget.value; setText(next); setOpen(true); keys.setActive(-1); ask(next); }}
        onFocus={() => setOpen(true)} onBlur={(e) => { setOpen(false); if (compact && !e.currentTarget.value) setOut(false); }} onKeyDown={keys.onKeyDown} />
      {busy ? <Icon name="loader-circle" size={14} class="spin archb-search-busy" /> : hotkey && !text && <kbd aria-hidden="true">/</kbd>}
    </div>;
  const box = <>
    {field}
    {listed && <div class="archb-search-pop" onMouseDown={(e) => e.preventDefault()}>
      <ul class="archb-options" id={base + '-list'} role="listbox" aria-label={t('architecture.board.search.results')}>
        {shown.map((hit, i) => {
          const card = hit.card!, where = trail(hit);
          return <li key={card.id} id={base + '-hit-' + i} role="option" aria-selected={i === keys.active} class={cx(i === keys.active && 'active')} onMouseEnter={() => keys.setActive(i)} onClick={() => pick(hit)}>
            <Icon name={cardIcon(card)} size={14} />
            <span class="archb-row-text"><b>{cardTitle(card)}</b><small>{cardKind(card)}{where && <span class="archb-search-where">{where}</span>}</small></span>
          </li>;
        })}
      </ul>
      <p class="archb-search-foot" role="status">{shown.length === 0
        ? (busy ? t('architecture.board.search.searching') : t('architecture.board.search.none'))
        : total !== undefined && total > shown.length ? t('architecture.board.list.partial', { shown: shown.length, total }) : t('architecture.board.search.count', { count: shown.length })}</p>
    </div>}
  </>;
  if (!compact) return <div class="archb-search" role="search" aria-label={label}>{box}</div>;
  return <div class="archb-search compact open">
    <button type="button" class="btn arch-tool" aria-label={label} aria-pressed="true" onClick={() => reveal.current()}><Icon name="search" size={14} /></button>
    <div class="archb-search-fly" role="search" aria-label={label}>{box}</div>
  </div>;
}
