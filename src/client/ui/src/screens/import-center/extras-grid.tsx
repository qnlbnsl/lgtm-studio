import { useState } from 'preact/hooks';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import { Icon, cx } from '../../lib';
import { t } from '../../texts';
import { eligible, estimateOf, type Cap, type ExtrasComponent, type ExtraRow } from './extras-model';
import { CAP_ICON, Time, absentText, capName, countText, options, timingName, timingClass, timingIcon } from './extras-parts';

export function ExtrasGrid({ components, caps, rows, focus, show, choose, locked }: {
  components: ExtrasComponent[]; caps: Cap[]; rows: ExtraRow[]; focus?: string; show: (key: string) => void;
  choose: (rows: ExtraRow[], value: Timing) => void; locked: (rows: ExtraRow[]) => boolean;
}) {
  const [byExtra, groupByExtra] = useState(false);
  const grouped = new Map<Cap | ExtrasComponent, ExtraRow[]>();
  for (const row of rows) {
    const key = byExtra ? row.cap : row.component;
    const group = grouped.get(key);
    if (group) group.push(row);
    else grouped.set(key, [row]);
  }
  const groups = byExtra
    ? caps.map(cap => ({ name: capName(cap), icon: CAP_ICON[cap], component: undefined, rows: grouped.get(cap) ?? [] }))
    : components.map(component => ({ name: component.name, icon: component.shared ? 'layers' : 'component', component,
      rows: grouped.get(component) ?? [] }));
  const available = (row: ExtraRow) => eligible(row.component[row.cap]);
  const all = rows.filter(available);
  return <>
    <div class="ex-bar">
      <h2>{t('import_center.extras.more')}</h2>
      <div class="ex-seg">
        {[false, true].map(extra => <button key={String(extra)} type="button" aria-pressed={extra === byExtra}
          onClick={() => groupByExtra(extra)}><Icon name={extra ? 'list-checks' : 'layers'} size={14} />
          {t(extra ? 'import_center.extras.by_extra' : 'import_center.extras.by_component')}</button>)}
      </div>
    </div>
    <table class="ex-table" aria-label={t('import_center.extras.grid')}>
      <colgroup><col /><col class="ex-duration" />{options.map(value => <col key={value} class="ex-choice" />)}</colgroup>
      <thead><tr>
        <th scope="col">{t(byExtra ? 'import_center.extras.col_extra' : 'import_center.extras.col_component')}</th>
        <th scope="col">{t('import_center.extras.estimate_label')}</th>
        {options.map(value => <th key={value} scope="col" class="ex-center">
          <button type="button" class={cx('ex-all', timingClass(value))} disabled={locked(all)} onClick={() => choose(all, value)}
            aria-label={t('import_center.extras.all', { choice: timingName(value) })}>
            <Icon name={timingIcon(value)} size={12} />{timingName(value)} <span>{all.filter(r => r.timing === value).length}</span>
          </button>
        </th>)}
      </tr></thead>
      {groups.map(group => {
        const active = group.rows.filter(available);
        const c = group.component;
        return <tbody key={c?.path ?? group.name}>
          <tr class="ex-group">
            <th scope="rowgroup" colSpan={2}><div class="ex-name">
              <Icon name={group.icon} size={15} /><b>{group.name}</b>
              {c && <span class="ex-path" title={c.path}>{c.path}</span>}
              {c?.shared && <span class="ex-tag info">{t('import_center.extras.shared')}</span>}
            </div></th>
            {options.map(value => {
              const count = active.filter(r => r.timing === value).length;
              return <td key={value} class="ex-center">{active.length > 0 && <button type="button"
                class={cx('ex-set', timingClass(value))} disabled={locked(active)} onClick={() => choose(active, value)}
                aria-pressed={count === active.length ? true : count ? 'mixed' : false}
                aria-label={t('import_center.extras.group', { choice: timingName(value), group: c?.path ?? group.name })}><i /></button>}</td>;
            })}
          </tr>
          {group.rows.map(row => {
            const { component, cap, key, timing } = row;
            const cell = component[cap], estimate = estimateOf(cell);
            const label = t('import_center.extras.pick', { kind: capName(cap), component: component.path });
            const details = estimate ? countText(cap, estimate) : absentText(cap, 'absent' in cell ? cell.absent : 'unknown');
            return <tr key={key} class={cx('ex-item', { focus: focus === key })} onMouseEnter={() => show(key)} onFocusIn={() => show(key)}>
              <th scope="row">
                <button type="button" class="ex-info" aria-label={label} aria-pressed={focus === key} onClick={() => show(key)}>
                  <span class="ex-name"><Icon name={byExtra ? 'component' : CAP_ICON[cap]} size={14} />{byExtra ? component.name : capName(cap)}</span>
                  {byExtra && <span class="ex-path" title={component.path}>{component.path}</span>}
                  {eligible(cell) && <span class="ex-what">{details}</span>}
                </button>
              </th>
              {!eligible(cell) ? <td colSpan={4} class="ex-muted">{details}</td> : <>
                <td class={timing === Timing.NOW ? '' : 'ex-dim'}>{estimate ? <Time {...estimate} /> : '—'}</td>
                {options.map(value => <td key={value} class="ex-center"><label class={cx('ex-radio', timingClass(value))}>
                  <input type="radio" name={'extra-' + key} checked={timing === value} disabled={locked([row])}
                    aria-label={t('import_center.extras.group', { choice: timingName(value), group: label })}
                    onChange={() => { show(key); choose([row], value); }} />
                </label></td>)}
              </>}
            </tr>;
          })}
        </tbody>;
      })}
    </table>
  </>;
}
