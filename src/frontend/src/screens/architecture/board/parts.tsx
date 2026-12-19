// Small parts that the panels and the search box of the Architecture board share.
import { useMemo, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import type { ArchitectureCard, ArchitectureEvidence } from '@lgtm/api/architecture';
import { Icon, clamp, cx, uid } from '../../../lib';
import { t } from '../../../texts';
import { cardIcon, cardKind, cardTitle, sourceText } from './words';

/**
 * A word with an explanation, underlined. The explanation shows while the pointer is on the word or the word has the focus,
 * and a screen reader says it as the description of the word. It is placed on the window, so a clipped row never hides it.
 */
export function Term({ word, explanation, class: cls }: { word: string; explanation: string; class?: string }) {
  const id = useMemo(() => uid('archb-term'), []);
  const self = useRef<HTMLSpanElement>(null);
  const [at, setAt] = useState<{ left: number; top: number } | null>(null);
  const show = () => {
    const box = self.current?.getBoundingClientRect();
    if (box) setAt({ left: clamp(box.left, 8, innerWidth - 288), top: box.top });
  };
  const hide = () => setAt(null);
  // The explanation is the description of the word at all times, and it is drawn only while it shows, so that the text of a row
  // that holds the word is the word alone.
  return <>
    <span ref={self} class={cx('archb-term', cls)} tabIndex={0} aria-description={explanation} aria-describedby={at ? id : undefined}
      onMouseEnter={show} onMouseLeave={hide} onFocus={show} onBlur={hide}
      onKeyDown={(e) => { if (e.key === 'Escape' && at) { e.stopPropagation(); hide(); } }}>{word}</span>
    {at && <span id={id} role="tooltip" class="archb-term-tip" style={{ left: at.left + 'px', top: at.top + 'px' }}>{explanation}</span>}
  </>;
}

/** How many rows a long list shows before a person asks for all of them. */
export const SHORT_LIST = 6;

/** One titled part of a panel. The number beside the title is the total, which may be more than the rows shown. */
export function Section({ title, count, children, class: cls }: { title: string; count?: number | undefined; children: ComponentChildren; class?: string }) {
  return <section class={cx('archb-section', cls)}>
    <h3>{title}{count !== undefined && <span class="count">{count}</span>}</h3>
    {children}
  </section>;
}

/** A list that shows its first rows and a button for the rest. */
export function MoreList<T>({ items, row, limit = SHORT_LIST, label }: { items: readonly T[]; row: (item: T, index: number) => ComponentChildren; limit?: number; label: string }) {
  const [all, setAll] = useState(false);
  const shown = all ? items : items.slice(0, limit);
  return <>
    <ul class="archb-list" aria-label={label}>{shown.map((item, i) => <li key={i}>{row(item, i)}</li>)}</ul>
    {items.length > limit && <button type="button" class="btn sm ghost archb-more-button" aria-expanded={all} onClick={() => setAll(!all)}>
      <Icon name={all ? 'chevron-up' : 'chevron-down'} size={12} />{all ? t('architecture.board.list.fewer') : t('architecture.board.list.all', { count: items.length })}
    </button>}
  </>;
}

/** A card as a row that a person can open. The second line says what kind of item it is, or what the caller passes. */
export function CardRow({ card, detail, onPick }: { card: ArchitectureCard; detail?: ComponentChildren; onPick: (id: string) => void }) {
  return <button type="button" class="archb-row" onClick={() => onPick(card.id)}>
    <Icon name={cardIcon(card)} size={14} />
    <span class="archb-row-text">
      <b>{cardTitle(card)}</b>
      <small>{detail ?? cardKind(card)}</small>
    </span>
    <Icon name="chevron-right" size={12} class="archb-row-go" />
  </button>;
}

/** The places in the source that support a statement. Each row opens its file at its line. */
export function EvidenceList({ evidence, onOpenSource, label }: { evidence: readonly ArchitectureEvidence[]; onOpenSource: (path: string, line: number) => void; label: string }) {
  return <MoreList items={evidence} label={label} row={(e) => {
    const where = sourceText(e.path, e.line, e.endLine);
    return <button type="button" class="archb-row archb-evidence" aria-label={t('architecture.board.evidence.open', { where })} onClick={() => onOpenSource(e.path, e.line)}>
      <Icon name="file-code" size={14} />
      <span class="archb-row-text">
        <b class="mono">{where}</b>
        {(e.note || e.revision) && <small>{e.note}{e.revision && <span class="tag" title={t('architecture.board.evidence.revision', { revision: e.revision })}>{e.revision.slice(0, 8)}</span>}</small>}
      </span>
      <Icon name="external-link" size={12} class="archb-row-go" />
    </button>;
  }} />;
}

/** The keys of a list under a text field: the arrows move, Enter chooses, Escape leaves. */
export function useListKeys(length: number, choose: (index: number) => void, leave: () => boolean) {
  const [active, setActive] = useState(-1);
  const at = active < length ? active : -1;
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      if (!length) return;
      e.preventDefault();
      setActive(e.key === 'ArrowDown' ? (at + 1) % length : (at <= 0 ? length : at) - 1);
    } else if (e.key === 'Enter') {
      if (!length) return;
      e.preventDefault(); choose(at < 0 ? 0 : at);
    } else if (e.key === 'Escape' && leave()) { e.preventDefault(); e.stopPropagation(); }
  };
  return { active: at, setActive, onKeyDown };
}

/** A field that chooses one card from the targets that the page offers. */
export function TargetPicker({ id, label, targets, exclude, value, disabled, onQuery, onPick }: {
  id: string; label: string; targets: readonly ArchitectureCard[]; exclude: string; value: ArchitectureCard | null; disabled?: boolean | undefined;
  onQuery?: ((text: string) => void) | undefined; onPick: (card: ArchitectureCard | null) => void;
}) {
  const [text, setText] = useState('');
  const [open, setOpen] = useState(false);
  const wanted = text.trim().toLowerCase();
  const found = targets.filter((c) => c.id !== exclude && (!wanted || cardTitle(c).toLowerCase().includes(wanted) || c.path.toLowerCase().includes(wanted))).slice(0, 8);
  const pick = (card: ArchitectureCard) => { onPick(card); setText(''); setOpen(false); };
  const keys = useListKeys(open ? found.length : 0, (i) => pick(found[i]!), () => { if (!open && !text) return false; setOpen(false); setText(''); return true; });
  if (value) return <div class="archb-target chosen">
    <span class="label" id={id + '-label'}>{label}</span>
    <span class="archb-target-value"><Icon name={cardIcon(value)} size={14} /><b>{cardTitle(value)}</b>
      <button type="button" class="icon-btn sm" disabled={disabled} aria-label={t('architecture.board.target.clear', { label: cardTitle(value) })} onClick={() => onPick(null)}><Icon name="x" size={12} /></button>
    </span>
  </div>;
  return <div class="archb-target">
    <label class="label" for={id}>{label}</label>
    <input id={id} class="input" type="text" role="combobox" autocomplete="off" disabled={disabled} value={text} placeholder={t('architecture.board.target.placeholder')}
      aria-expanded={open && found.length > 0} aria-controls={id + '-list'} aria-autocomplete="list" aria-activedescendant={keys.active >= 0 ? id + '-option-' + keys.active : undefined}
      onInput={(e) => { const next = e.currentTarget.value; setText(next); setOpen(true); keys.setActive(-1); onQuery?.(next); }}
      onFocus={() => setOpen(true)} onBlur={() => setOpen(false)} onKeyDown={keys.onKeyDown} />
    {open && <ul class="archb-options" id={id + '-list'} role="listbox" aria-label={label} onMouseDown={(e) => e.preventDefault()}>
      {found.map((c, i) => <li key={c.id} id={id + '-option-' + i} role="option" aria-selected={i === keys.active} class={cx(i === keys.active && 'active')} onMouseEnter={() => keys.setActive(i)} onClick={() => pick(c)}>
        <Icon name={cardIcon(c)} size={14} /><span class="archb-row-text"><b>{cardTitle(c)}</b><small>{c.path || cardKind(c)}</small></span>
      </li>)}
      {found.length === 0 && <li class="archb-options-none" role="presentation">{t('architecture.board.target.none')}</li>}
    </ul>}
  </div>;
}
