// The Import step of the Import center. See ./index.tsx and docs/specs/2026-12-20-import-wizard/.
//
// It groups the work of the import into Needs you, Running, Done and Not in this import.
// Each percentage sits beside the work it measures, and a part that the server does not offer is left out.
import type { StepProps } from './index';
import { t } from '../../texts';
import { resultRoute } from '../../data';
import { Icon, href } from '../../lib';
import { buildProgress, type Asset, type MeasureRow, type Overall, type ProgressItem, type ProgressGroup } from './progress-model';
import { progressInputOf } from './progress-input';
import { useServerProgress } from './progress-server';
import '../../css/import-progress.css';

const GROUP_ICON = { needs: 'triangle-alert', running: 'loader-circle', unresolved: 'circle-alert', done: 'circle-check', left: 'circle-dot' } as const;
const ITEM_ICON = { blocked: 'triangle-alert', run: 'loader-circle', queued: 'circle-dot', found: 'scan-search', done: 'circle-check', deferred: 'circle-dot', unresolved: 'circle-alert', documentation: 'file-text' } as const;
const b = (c: unknown) => <b>{c as string}</b>;

/** The rest of the work goes on while one part waits, so a measured import keeps its percentage and marks the wait. */
export function ImportPercentage({ s, project, waits }: Pick<StepProps, 's' | 'project'> & { waits?: string }) {
  const input = progressInputOf(s, project, useServerProgress(s, project));
  const pct = buildProgress(input).overall?.pct;
  if (!waits) return <>{pct === undefined ? t('import_center.status.active') : pct + '%'}</>;
  if (pct === undefined) return <span title={waits}>{t('chats.waiting')}</span>;
  return <span class="ip-waits" title={waits}><span role="img" aria-label={waits}><Icon name={GROUP_ICON.needs} size={12} /></span>{pct}%</span>;
}

export function ProgressStep({ s, project, blockedSprints }: StepProps & { blockedSprints: string[] }) {
  const input = progressInputOf(s, project, useServerProgress(s, project));
  const { groups, overall, loading, decision } = buildProgress(input, blockedSprints);
  const extras = groups.flatMap(group => group.items).filter(item => item.capability && item.component);
  return <section class="ic-progress" aria-label={t('import_center.progress.title')}>
    {overall && <OverallCard o={overall} extras={extras} />}
    <div class="ip-scope">
      <a class="link" href={href(resultRoute(project.id))}>{t('import_center.extras.requirements')}</a>
    </div>
    {loading && <p class="ip-empty">{t('import_center.progress.loading')}</p>}
    {!loading && !decision && groups.length === 0 && <p class="ip-empty">{t('import_center.progress.empty')}</p>}
    {groups.map((g) => <Group key={g.id} g={g} />)}
  </section>;
}

function OverallCard({ o, extras }: { o: Overall; extras: ProgressItem[] }) {
  const label = o.pct === undefined && o.basis !== 'empty' ? t('import_center.progress.overall.none') : t(`import_center.progress.overall.${o.basis}`);
  return <div class="ip-card ip-overall" role="group" aria-label={t('import_center.progress.overall.label')}>
    {o.pct !== undefined && <span class="ip-pc">{o.pct}%</span>}
    <div class="ip-row"><b>{label}</b>
      {extras.length > 0 && <span class="muted">· {t('import_center.progress.overall.extras', {
        done: extras.filter(x => x.state === 'done').length, count: extras.length,
      })}</span>}
    </div>
    {o.pct !== undefined && <div class="ip-bar" role="progressbar" aria-label={label} aria-valuenow={o.pct}><i class="ok" style={{ width: o.pct + '%' }} /></div>}
    {(!extras.length || o.agents > 0 || o.basis === 'tasks') && <div class="ip-meta">
      {o.basis === 'tasks' && o.total > 0 && <span>{t('import_center.progress.overall.tasks_done', { done: o.done, total: o.total, b })}</span>}
      {!extras.length && <span>{t('import_center.progress.overall.deliverables', { done: o.deliverablesDone, total: o.deliverables, b })}</span>}
      {o.agents > 0 && <span><Icon name="bot" size={13} /> {t('import_center.progress.overall.agents', { count: o.agents, b })}</span>}
    </div>}
  </div>;
}

function Group({ g }: { g: ProgressGroup }) {
  const name = t(`import_center.progress.group.${g.id}`);
  return <div class="ip-group" data-group={g.id}>
    <div class="ip-head"><Icon name={GROUP_ICON[g.id]} size={13} />{name}<span class="n">{g.items.length}</span></div>
    <ul class="ip-card" aria-label={name}>{g.items.map((x) => <Item key={x.id} x={x} />)}</ul>
  </div>;
}

function titleOf(x: ProgressItem): string {
  const kind = x.capability ?? x.leftKind;
  if (kind === 'tests' || kind === 'interface') {
    const part = t(`import_center.progress.part.${kind}`);
    return x.component ? part + ' · ' + x.title : x.leftKind || !x.title ? part : x.title;
  }
  return x.part ? t(`import_center.progress.part.${x.part}` as 'import_center.progress.part.products') : x.title;
}

const measureName = (id: NonNullable<ProgressItem['primary']>) => t(`import_center.progress.measures.${id}`);
const amount = (m: MeasureRow) => m.total !== undefined ? t('import_center.progress.measures.of', { count: m.count, total: m.total }) : String(m.count);

/** The steps of the components or of the screens, from the first to the last. */
function Steps({ asset, steps }: { asset: Asset; steps: MeasureRow[] }) {
  return <span class="ip-steps" data-asset={asset}>
    <span class="asset">{t(`import_center.progress.assets.${asset}`)}</span>
    {steps.map(m => {
      const step = m.id === 'build_tasks' ? m.id : m.id.slice(asset.length + 1) as 'built' | 'recorded' | 'verified';
      return <span class="step" key={m.id} data-measure={m.id}>{t(`import_center.progress.steps.${step}`, { amount: amount(m), b })}</span>;
    })}
  </span>;
}

const Estimate = ({ x }: { x: NonNullable<ProgressItem['estimate']> }) => <>{t('import_center.progress.measure.estimate', { low: x.low, high: x.high })}</>;

function Measure({ x }: { x: ProgressItem }) {
  if (x.part) {
    const word = x.part !== 'architecture' && x.discoveryState === 'reused' ? t('import_center.discover.report_reused')
      : x.part !== 'architecture' && x.discoveryState === 'partial' ? t('import_center.discover.report_partial')
      : t(`import_center.progress.discovery.${x.discoveryState}` as 'import_center.progress.discovery.pending');
    return <>{word}{x.detail ? ' ' + x.detail : ''}</>;
  }
  if (x.state === 'deferred') {
    if (x.component && !x.answer) return <>{t(x.asYouGo ? 'import_center.progress.left.later' : 'import_center.progress.left.skipped')}</>;
    return <>{x.leftKind === 'product' ? t('import_center.progress.left.product')
      : t('import_center.progress.left.answered', { answer: x.answer })}</>;
  }
  if (x.request && x.who) return <>{t('import_center.progress.measure.asked_by', { who: x.who })}{x.stage && ' ' + t('import_center.progress.measure.sprint', { sprint: x.stage })}</>;
  if (x.capability) return <>
    {(['components', 'screens'] as const).map(asset => {
      const steps = x.measures?.filter(m => m.asset === asset) ?? [];
      return steps.length > 0 && <Steps key={asset} asset={asset} steps={steps} />;
    })}
    {x.measures?.map(m => (m.id === 'tests_mapped' || m.id === 'tests_run') && <span class="ip-count" key={m.id + ':' + (m.suite ?? '')} data-measure={m.id}>
      {m.suite && <>{t('import_center.progress.measure.shared', { suite: m.suite })} </>}
      {measureName(m.id)} <b>{amount(m)}</b>
      {m.pct !== undefined && ` (${m.pct}%)`}
    </span>)}
    {x.sharedSuites?.map(suite => <span class="ip-count" key={suite}>{t('import_center.progress.measure.shared', { suite })}</span>)}
    {!x.measures?.length && !x.sharedSuites && !x.reason && t('import_center.progress.measure.pending')}
    {x.reason && t(`import_center.progress.measure.${x.reason}`)}
    {x.primary === 'interface' ? (x.stage && x.state !== 'done' || x.estimate) && <span>
      {x.stage && x.state !== 'done' && t('import_center.progress.measure.stage', { stage: x.stage }) + ' '}
      {x.estimate && <Estimate x={x.estimate} />}
    </span> : x.stage && x.state !== 'done' && ' ' + t('import_center.progress.measure.stage', { stage: x.stage })}
  </>;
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
  const basis = x.primary ? measureName(x.primary) : t('import_center.progress.overall.tasks');
  const actionText = x.conversation ? 'import_center.progress.action.answer'
    : x.request ? 'import_center.progress.action.request' : 'import_center.progress.action.conversation';
  const action = x.route && x.state === 'blocked'
    ? <a class="btn sm" href={href(x.route)}><Icon name="message-square" size={13} />{t(actionText)}</a> : null;
  return <li class={`ip-item ${x.state}${x.primary === 'interface' ? ' steps' : ''}`} data-item={x.id}>
    <span class="st"><Icon name={ITEM_ICON[x.state]} size={16} class={x.state === 'run' ? 'ip-spin' : undefined} /></span>
    <span class="name">{x.route && x.state !== 'blocked' ? <a href={href(x.route)}>{title}</a> : title}{word && <span class={`ip-tag ${x.state}`}>{word}</span>}</span>
    <span class="measure"><Measure x={x} />{x.pct !== undefined && !x.primary && <> <span class="num">({x.pct}%)</span></>}</span>
    <span class="right">
      {x.estimate && x.primary !== 'interface' && <span><Estimate x={x.estimate} /></span>}
      {x.pct !== undefined && <><span class="num">{x.primary ? basis + ' · ' + x.pct + '%' : x.pct + '% ' + basis}</span><div class="ip-bar" role="progressbar" aria-label={title + ' · ' + basis} aria-valuenow={x.pct}><i class={x.state === 'done' ? 'ok' : 'run'} style={{ width: x.pct + '%' }} /></div></>}
      {action}
      {x.requests?.map(r => <a key={r.id} class="btn sm" href={href(r.route)}><Icon name="message-square" size={13} />{r.title}</a>)}
    </span>
  </li>;
}
