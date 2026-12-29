// The Import step of the Import center. See ./index.tsx and docs/specs/2026-12-20-import-wizard/.
//
// It groups the work of the import into Needs you, Running, Done and Not in this import.
// Each percentage sits beside the work it measures, and a part that the server does not offer is left out.
import type { StepProps } from './index';
import { t } from '../../texts';
import { Icon, href } from '../../lib';
import { discoveryRunning } from './discover';
import { ReviewDeliverables } from './review-deliverables';
import { buildProgress, type Asset, type MeasureRow, type Overall, type ProgressItem, type ProgressGroup, type Step } from './progress-model';
import { progressInputOf } from './progress-input';
import { useServerProgress } from './progress-server';
import { runOf } from '../../project-run';
import { resultRoute } from '../../data';
import { parseRoute } from '../../lib';
import { PlanByDeliverable, PlanByTime } from './plan';
import '../../css/import-progress.css';

const GROUP_ICON = { needs: 'triangle-alert', running: 'loader-circle', unresolved: 'circle-alert', done: 'circle-check', left: 'circle-dot' } as const;
const ITEM_ICON = { blocked: 'triangle-alert', run: 'loader-circle', queued: 'circle-dot', found: 'scan-search', done: 'circle-check', deferred: 'circle-dot', unresolved: 'circle-alert', documentation: 'file-text' } as const;
const b = (c: unknown) => <b>{c as string}</b>;

/** The rest of the work goes on while one part waits, so a measured import keeps its percentage and marks the wait. */
export function ImportPercentage({ s, project, waits }: Pick<StepProps, 's' | 'project'> & { waits?: string }) {
  const input = progressInputOf(s, project, useServerProgress(s, project));
  const pct = runOf(s, project.id).plan?.pct ?? buildProgress(input).overall?.pct;
  if (!waits) return <>{pct === undefined ? t('import_center.status.active') : pct + '%'}</>;
  if (pct === undefined) return <span title={waits}>{t('chats.waiting')}</span>;
  return <span class="ip-waits" title={waits}><span role="img" aria-label={waits}><Icon name={GROUP_ICON.needs} size={12} /></span>{pct}%</span>;
}

export function ProgressStep({ s, project, blockedSprints }: StepProps & { blockedSprints: string[] }) {
  const input = progressInputOf(s, project, useServerProgress(s, project));
  const { groups, overall, loading, decision } = buildProgress(input, blockedSprints);
  const extras = groups.flatMap(group => group.items).filter(item => item.capability && item.component);
  const plan = runOf(s, project.id).plan;
  if (plan) {
    const button = <ReviewDeliverables project={project} />;
    // Two layouts until the owner has chosen one.
    const second = parseRoute().query.get('plan') === '2';
    const kept = groups.filter((g) => g.id === 'needs' || g.id === 'left');
    return <section class="ic-progress plan" aria-label={t('import_center.progress.title')}>
      {second ? <PlanByDeliverable plan={plan} button={button} to={resultRoute(project.id)} /> : <PlanByTime plan={plan} button={button} />}
      {kept.map((g) => <Group key={g.id} g={g} />)}
    </section>;
  }
  return <section class="ic-progress" aria-label={t('import_center.progress.title')}>
    {overall && <OverallCard o={overall} extras={extras} />}
    <div class="ip-scope">
      <ReviewDeliverables project={project} scanning={!!project.importDiscovery?.length && discoveryRunning(project)} />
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
    <ul class="ip-card" aria-label={name}>{g.items.map((x) => x.capability === 'interface' ? <InterfaceItem key={x.id} x={x} /> : <Item key={x.id} x={x} />)}</ul>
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

const measureName = (id: Exclude<ProgressItem['primary'], 'interface' | undefined>) => t(`import_center.progress.measures.${id}`);
const amount = (m: MeasureRow) => m.total !== undefined ? t('import_center.progress.measures.of', { count: m.count, total: m.total }) : String(m.count);

const ASSETS: Asset[] = ['components', 'screens'];
const STEPS: Step[] = ['built', 'recorded', 'verified'];

/** The components and the screens in rows, and their steps in columns. A step that nothing measures has no column. */
function StepTable({ measures }: { measures: MeasureRow[] }) {
  const find = (asset: Asset, step: Step) => measures.find(m => m.id === `${asset}_${step}`);
  const assets = ASSETS.filter(asset => measures.some(m => m.asset === asset && m.total !== 0));
  const steps = STEPS.filter(step => assets.some(asset => find(asset, step)));
  if (!assets.length) return null;
  return <table class="ip-table">
    <thead><tr><td />{steps.map(step => <th key={step} scope="col">{t(`import_center.progress.steps.${step}`)}</th>)}</tr></thead>
    <tbody>{assets.map(asset => <tr key={asset} data-asset={asset}>
      <th scope="row">{t(`import_center.progress.assets.${asset}`)}</th>
      {steps.map(step => { const m = find(asset, step); return <td key={step} data-measure={m?.id}>{m && <Count m={m} />}</td>; })}
    </tr>)}</tbody>
  </table>;
}

function Count({ m }: { m: MeasureRow }) {
  return <span class={`ip-frac${m.count ? '' : ' zero'}`}>
    <span>{m.total === undefined ? <b>{m.count}</b>
      : t(m.tasks ? 'import_center.progress.steps.of_tasks' : 'import_center.progress.steps.of', { count: m.count, total: m.total, b })}</span>
    {m.count > 0 && m.count === m.total && <Icon name="check" size={13} />}
  </span>;
}

/** The work on one interface path. Its bar and its percentage follow the counts of its table. */
function InterfaceItem({ x }: { x: ProgressItem }) {
  const title = titleOf(x);
  return <li class={`ip-item interface ${x.state}`} data-item={x.id}>
    <StateIcon x={x} />
    <span class="name">{title}<StateTag x={x} /></span>
    {x.pct !== undefined && <>
      <b class="pct">{x.pct}%</b>
      <div class="ip-bar" role="progressbar" aria-label={title} aria-valuenow={x.pct}><i class={x.state === 'done' ? 'ok' : undefined} style={{ width: x.pct + '%' }} /></div>
    </>}
    <StepTable measures={x.measures ?? []} />
    {(x.reason || !x.measures?.length) && <span class="measure">{t(`import_center.progress.measure.${x.reason ?? 'pending'}`)}</span>}
    {!!x.requests?.length && <span class="asks"><Requests x={x} /></span>}
  </li>;
}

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
    {x.measures?.map(m => (m.id === 'tests_mapped' || m.id === 'tests_run') && <span class="ip-count" key={m.id + ':' + (m.suite ?? '')} data-measure={m.id}>
      {m.suite && <>{t('import_center.progress.measure.shared', { suite: m.suite })} </>}
      {measureName(m.id)} <b>{amount(m)}</b>
      {m.pct !== undefined && ` (${m.pct}%)`}
    </span>)}
    {x.sharedSuites?.map(suite => <span class="ip-count" key={suite}>{t('import_center.progress.measure.shared', { suite })}</span>)}
    {!x.measures?.length && !x.sharedSuites && !x.reason && t('import_center.progress.measure.pending')}
    {x.reason && t(`import_center.progress.measure.${x.reason}`)}
    {x.stage && x.state !== 'done' && ' ' + t('import_center.progress.measure.stage', { stage: x.stage })}
  </>;
  const counted = x.total !== undefined;
  return <>
    {counted ? t('import_center.progress.measure.tasks', { done: x.done, total: x.total, b })
      : x.state === 'done' ? t('import_center.progress.measure.verified') : t('import_center.progress.measure.uncounted')}
    {' '}{x.state !== 'done' && t('import_center.progress.measure.stage', { stage: x.stage })}
  </>;
}

const StateIcon = ({ x }: { x: ProgressItem }) => <span class="st"><Icon name={ITEM_ICON[x.state]} size={16} class={x.state === 'run' ? 'ip-spin' : undefined} /></span>;
const StateTag = ({ x }: { x: ProgressItem }) => x.state === 'deferred' ? null
  : <span class={`ip-tag ${x.state}`}>{t(`import_center.progress.state.${x.state}` as 'import_center.progress.state.run')}</span>;
const Requests = ({ x }: { x: ProgressItem }) => <>{x.requests?.map(r => <a key={r.id} class="btn sm" href={href(r.route)}><Icon name="message-square" size={13} />{r.title}</a>)}</>;

function Item({ x }: { x: ProgressItem }) {
  const title = titleOf(x);
  const basis = x.primary && x.primary !== 'interface' ? measureName(x.primary) : t('import_center.progress.overall.tasks');
  const actionText = x.conversation ? 'import_center.progress.action.answer'
    : x.request ? 'import_center.progress.action.request' : 'import_center.progress.action.conversation';
  const action = x.route && x.state === 'blocked'
    ? <a class="btn sm" href={href(x.route)}><Icon name="message-square" size={13} />{t(actionText)}</a> : null;
  return <li class={`ip-item ${x.state}`} data-item={x.id}>
    <StateIcon x={x} />
    <span class="name">{x.route && x.state !== 'blocked' ? <a href={href(x.route)}>{title}</a> : title}<StateTag x={x} /></span>
    <span class="measure"><Measure x={x} />{x.pct !== undefined && !x.primary && <> <span class="num">({x.pct}%)</span></>}</span>
    <span class="right">
      {x.estimate && <span>{t('import_center.progress.measure.estimate', { low: x.estimate.low, high: x.estimate.high })}</span>}
      {x.pct !== undefined && <><span class="num">{x.primary ? basis + ' · ' + x.pct + '%' : x.pct + '% ' + basis}</span><div class="ip-bar" role="progressbar" aria-label={title + ' · ' + basis} aria-valuenow={x.pct}><i class={x.state === 'done' ? 'ok' : 'run'} style={{ width: x.pct + '%' }} /></div></>}
      {action}
      <Requests x={x} />
    </span>
  </li>;
}
