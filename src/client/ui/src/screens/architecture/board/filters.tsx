// The menu that hides kinds of connection and statuses of cards. The page asks the server for the board again.
import { useMemo, useRef, useState } from 'preact/hooks';
import type { ArchitectureLinkKind, ArchitectureStatus } from '@lgtm/api/architecture';
import { Icon, uid, useOutside } from '../../../lib';
import { t } from '../../../texts';
import type { FilterMenuProps } from './types';
import { LINK_KINDS, STATUSES, linkKindName, statusName } from './words';
import '../../../css/architecture-board.css';

export function FilterMenu({ hiddenKinds, hiddenStatuses, onHiddenKinds, onHiddenStatuses, technical = false, onTechnical }: FilterMenuProps) {
  const root = useRef<HTMLDivElement>(null), button = useRef<HTMLButtonElement>(null);
  const base = useMemo(() => uid('archb-filter'), []);
  const [open, setOpen] = useState(false);
  useOutside(root, () => setOpen(false), open);
  const hidden = hiddenKinds.length + hiddenStatuses.length;
  const flip = <T extends number>(list: readonly T[], value: T, shown: boolean): T[] => (shown ? list.filter((v) => v !== value) : list.includes(value) ? [...list] : [...list, value]);
  const group = <T extends number>(legend: string, all: readonly T[], off: readonly T[], name: (value: T) => string, change: (next: T[]) => void) => <fieldset>
    <legend>{legend}</legend>
    {all.map((value) => <label key={value}>
      <input type="checkbox" checked={!off.includes(value)} onChange={(e) => change(flip(off, value, e.currentTarget.checked))} />
      <span>{name(value)}</span>
    </label>)}
  </fieldset>;
  return <div class="archb-filter" ref={root} onKeyDown={(e) => { if (e.key === 'Escape' && open) { e.preventDefault(); e.stopPropagation(); setOpen(false); button.current?.focus(); } }}>
    <button ref={button} type="button" class="btn sm" aria-expanded={open} aria-controls={base} data-tip={open ? undefined : t('architecture.board.filter.button')} onClick={() => setOpen(!open)}>
      <Icon name="filter" size={14} /><span>{t('architecture.board.filter.button')}</span>
      {hidden > 0 && <span class="count" aria-label={t('architecture.board.filter.hidden', { count: hidden })}>{hidden}</span>}
    </button>
    {open && <div class="archb-filter-pop" id={base} role="group" aria-label={t('architecture.board.filter.label')}>
      {onTechnical && <fieldset>
        <legend>{t('architecture.board.filter.words')}</legend>
        <label><input type="checkbox" checked={technical} onChange={(e) => onTechnical(e.currentTarget.checked)} /><span>{t('architecture.board.filter.technical')}</span></label>
      </fieldset>}
      {group<ArchitectureLinkKind>(t('architecture.board.filter.links'), LINK_KINDS, hiddenKinds, linkKindName, onHiddenKinds)}
      {group<ArchitectureStatus>(t('architecture.board.filter.cards'), STATUSES, hiddenStatuses, statusName, onHiddenStatuses)}
      <button type="button" class="btn sm ghost" disabled={hidden === 0} onClick={() => { if (hiddenKinds.length) onHiddenKinds([]); if (hiddenStatuses.length) onHiddenStatuses([]); }}>{t('architecture.board.filter.all')}</button>
    </div>}
  </div>;
}
