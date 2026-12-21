// The Import step of the Import center. See ./index.tsx and docs/specs/2026-12-20-import-wizard/.
//
// It groups the work of the import into Needs you, Running, Done and Not in this import.
// Each percentage sits beside the work it measures, and a part that the server does not offer is left out.
import type { StepProps } from './index';
import { t } from '../../texts';
import { Icon, href } from '../../lib';
import { sprintsOf } from '../../data';
import { sprintCounts } from '../../server/work-records';
import { buildProgress, type MeasureRow, type Overall, type ProgressItem, type ProgressGroup } from './progress-model';
import { progressInputOf } from './progress-input';
import { useServerProgress } from './progress-server';
import '../../css/import-progress.css';

const GROUP_ICON = { needs: 'triangle-alert', running: 'loader-circle', unresolved: 'circle-alert', done: 'circle-check', left: 'circle-dot' } as const;
const ITEM_ICON = { blocked: 'triangle-alert', run: 'loader-circle', queued: 'circle-dot', found: 'scan-search', done: 'circle-check', deferred: 'circle-dot', unresolved: 'circle-alert' } as const;
const b = (c: unknown) => <b>{c as string}</b>;

export function ProgressStep({ s, project }: StepProps) {
  // The counts of the server are asked again when a sprint's counts, the open requests or the discovery states change.
  const key = [sprintsOf(s, project.id).map((x) => { const c = sprintCounts(x.id); return `${x.id}:${x.phaseId}:${c?.done}/${c?.total}`; }),
    s.requests.filter((r) => r.status === 'open').length, (project.importDiscovery ?? []).map((d) => d.state)].join('|');
  const { groups, overall, measures, loading } = buildProgress(progressInputOf(s, project, useServerProgress(s, project, key)));
  return <section class="ic-progress" aria-label={t('import_center.progress.title')}>
    {overall && <OverallCard o={overall} />}
    {measures.length > 0 && <MeasuresCard rows={measures} />}
    {loading && <p class="ip-empty">{t('import_center.progress.loading')}</p>}
    {!loading && groups.length === 0 && <p class="ip-empty">{t('import_center.progress.empty')}</p>}
    {groups.map((g) => <Group key={g.id} g={g} />)}
  </section>;
}

function OverallCard({ o }: { o: Overall }) {
  const ok = o.total ? o.done / o.total * 100 : 0;
  return <div class="ip-card ip-overall" role="group" aria-label={t('import_center.progress.overall.label')}>
    {o.pct !== undefined && <span class="ip-pc">{o.pct}%</span>}
    <div class="ip-row"><b>{t(o.pct !== undefined ? 'import_center.progress.overall.of_tasks' : 'import_center.progress.overall.none')}</b></div>
    {o.pct !== undefined && <div class="ip-bar"><i class="ok" style={{ width: ok + '%' }} /></div>}
    <div class="ip-meta">
      {o.total > 0 && <span>{t('import_center.progress.overall.tasks_done', { done: o.done, total: o.total, b })}</span>}
      <span>{t('import_center.progress.overall.deliverables', { done: o.deliverablesDone, total: o.deliverables, b })}</span>
      {o.agents > 0 && <span><Icon name="bot" size={13} /> {t('import_center.progress.overall.agents', { count: o.agents, b })}</span>}
    </div>
  </div>;
}

function MeasuresCard({ rows }: { rows: MeasureRow[] }) {
  return <ul class="ip-card ip-measures" aria-label={t('import_center.progress.measures.label')}>
    {rows.map((r) => <li key={r.id} data-measure={r.id}>
      <span class="name">{t(`import_center.progress.measures.${r.id}` as 'import_center.progress.measures.screens_recorded')}</span>
      <span class="num">{r.total !== undefined ? t('import_center.progress.measures.of', { count: r.count, total: r.total }) : r.count}{r.pct !== undefined && ` (${r.pct}%)`}</span>
    </li>)}
  </ul>;
}

function Group({ g }: { g: ProgressGroup }) {
  const name = t(`import_center.progress.group.${g.id}`);
  return <div class="ip-group" data-group={g.id}>
    <div class="ip-head"><Icon name={GROUP_ICON[g.id]} size={13} />{name}<span class="n">{g.items.length}</span></div>
    <ul class="ip-card" aria-label={name}>{g.items.map((x) => <Item key={x.id} x={x} />)}</ul>
  </div>;
}

function titleOf(x: ProgressItem): string {
  if (x.leftKind === 'tests' || x.leftKind === 'interface') return t(`import_center.progress.part.${x.leftKind}` as 'import_center.progress.part.tests');
  return x.part ? t(`import_center.progress.part.${x.part}` as 'import_center.progress.part.products') : x.title;
}

function Measure({ x }: { x: ProgressItem }) {
  if (x.part) {
    const word = t(`import_center.progress.discovery.${x.discoveryState}` as 'import_center.progress.discovery.pending');
    return <>{word}{x.detail ? ' ' + x.detail : ''}{x.estimate && ' ' + t('import_center.progress.measure.estimate', x.estimate)}</>;
  }
  if (x.state === 'deferred') {
    return <>{x.leftKind === 'product' ? t('import_center.progress.left.product')
      : t('import_center.progress.left.answered', { answer: x.answer })}</>;
  }
  if (x.request && x.who) return <>{t('import_center.progress.measure.asked_by', { who: x.who })}{x.stage && ' ' + t('import_center.progress.measure.sprint', { sprint: x.stage })}</>;
  const counted = x.total !== undefined;
  return <>
    {counted ? t('import_center.progress.measure.tasks', { done: x.done, total: x.total, b })
      : x.state === 'done' ? t('import_center.progress.measure.verified') : t('import_center.progress.measure.uncounted')}
    {' '}{x.state !== 'done' && t('import_center.progress.measure.stage', { stage: x.stage })}
  </>;
}

function Item({ x }: { x: ProgressItem }) {
  const word = x.state === 'deferred' ? '' : t(`import_center.progress.state.${x.state}` as 'import_center.progress.state.run');
  const title = titleOf(x);
  const action = x.route && x.state === 'blocked'
    ? <a class="btn sm" href={href(x.route)}><Icon name="message-square" size={13} />{t(x.request ? 'import_center.progress.action.request' : 'import_center.progress.action.conversation')}</a> : null;
  return <li class={`ip-item ${x.state}`} data-item={x.id}>
    <span class="st"><Icon name={ITEM_ICON[x.state]} size={16} class={x.state === 'run' ? 'ip-spin' : undefined} /></span>
    <span class="name">{x.route && x.state !== 'blocked' ? <a href={href(x.route)}>{title}</a> : title}{word && <span class={`ip-tag ${x.state}`}>{word}</span>}</span>
    <span class="measure"><Measure x={x} />{x.pct !== undefined && x.state !== 'blocked' && <> <span class="num">({x.pct}%)</span></>}</span>
    <span class="right">
      {x.pct !== undefined && x.state !== 'blocked' && <><span class="num">{x.pct}%</span><div class="ip-bar"><i class={x.state === 'done' ? 'ok' : 'run'} style={{ width: x.pct + '%' }} /></div></>}
      {action}
    </span>
  </li>;
}
