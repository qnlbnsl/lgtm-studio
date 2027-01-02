// The Import step of the Import center. See ./index.tsx and docs/specs/2026-12-20-import-wizard/.
//
// A row for each deliverable shows its four steps, and the work stands below it. What needs a person, what is unresolved
// and what this import leaves out stand around them. A part that the server does not offer is left out.
import type { StepProps } from './index';
import { t } from '../../texts';
import { importActive, ownerDecisions, resultRoute } from '../../data';
import { Icon, href } from '../../lib';
import { projectRecord } from '../../server/sync';
import { moveProject, projectStage, workBusy } from '../../server/work-records';
import { ReviewDeliverables } from './review-deliverables';
import { buildProgress, type MeasureRow, type ProgressItem, type ProgressGroup } from './progress-model';
import { progressInputOf } from './progress-input';
import { useServerProgress } from './progress-server';
import { deliverablesReady } from './waits';
import { Plan } from './plan';
import '../../css/import-progress.css';

const GROUP_ICON = { needs: 'triangle-alert', unresolved: 'circle-alert', left: 'circle-dot' } as const;
type GroupId = keyof typeof GROUP_ICON;
const ITEM_ICON = { blocked: 'triangle-alert', run: 'loader-circle', queued: 'circle-dot', found: 'scan-search', done: 'circle-check', deferred: 'circle-dot', unresolved: 'circle-alert', documentation: 'file-text' } as const;
const b = (c: unknown) => <b>{c as string}</b>;

/** The rest of the work goes on while one part waits, so a measured import keeps its percentage and marks the wait. */
export function ImportPercentage({ s, project, waits }: Pick<StepProps, 's' | 'project'> & { waits?: string }) {
  const pct = buildProgress(progressInputOf(s, project, useServerProgress(s, project))).overall?.pct;
  if (!waits) return <>{pct === undefined ? t('import_center.status.active') : pct + '%'}</>;
  if (pct === undefined) return <span title={waits}>{t('chats.waiting')}</span>;
  return <span class="ip-waits" title={waits}><span role="img" aria-label={waits}><Icon name="circle-help" size={12} /></span>{pct}%</span>;
}

export function ProgressStep({ s, project, settled, blockedSprints }: StepProps & { settled: boolean; blockedSprints: string[] }) {
  const all = progressInputOf(s, project, useServerProgress(s, project));
  // The plan and its button already show the approval and the delivery.
  const step = ownerDecisions(s, project.id).find((r) => r.importStep)?.id;
  const input = { ...all, requests: all.requests.filter((r) => r.id !== step) };
  const { groups, overall, loading, decision } = buildProgress(input, blockedSprints);
  // Only a retryable hold can replace an unanswered reviewer.
  const stage = projectStage(project.id);
  const retry = stage?.phaseId === 'import' && stage.endResult?.agreed && importActive(project) && !project.pause &&
    input.reviewProblem && !all.requests.length && !blockedSprints.length && input.sprints.length > 0 &&
    input.sprints.every(sprint => sprint.phaseId === 'done') && !input.parts.some(p => p.acceptanceStale) &&
    (input.reviewRetryable || !input.reviews?.some(r => r.state === 'running' || r.state === 'blocked'));
  const blocked: ProgressItem[] = !loading && input.delivery === 'blocked' && !input.reviewBlocked ? [{ id: 'delivery', state: 'blocked', title: t('import_plan.deliver', { count: input.sprints.length }),
    detail: input.reviewProblem || projectRecord(project.id)?.merge?.deliveryError, route: resultRoute(project.id), ...(retry && { retryDelivery: project.id }) }] : [];
  const group = (id: GroupId) => {
    const items = [...(id === 'needs' ? blocked : []), ...groups.find((x) => x.id === id)?.items ?? []];
    return items.length > 0 && <Group id={id} items={items} />;
  };
  // Before the scope is approved there is no work to count.
  const before = !settled && project.importExtras ? t(project.importScopeReady ? 'import_center.extras.ready' : 'import_center.extras.waiting') : undefined;
  const button = deliverablesReady(project) && <ReviewDeliverables project={project} />;
  return <section class="ic-progress" aria-label={t('import_center.progress.title')}>
    {loading ? <div class="ip-card"><header class="pl-head"><span class="muted">{t('import_center.progress.loading')}</span>{button}</header></div>
      : !decision && groups.length === 0 && !blocked.length && !input.reviews?.length && !input.findingOverrides?.length && !input.repairs?.length && !input.reuse && !before ? <p class="ip-empty">{t('import_center.progress.empty')}</p> : null}
    {!loading && <Plan s={s} project={project} input={input} overall={overall} before={before} button={button} retryReview={retry && input.reviewRetryable && <RetryDelivery project={project.id} />} />}
    {group('needs')}
    {group('unresolved')}
    {group('left')}
  </section>;
}

function RetryDelivery({ project }: { project: string }) {
  return <button type="button" class="btn sm" disabled={workBusy('project:' + project)}
    onClick={() => void moveProject(project, 'delivery')}>{t('import_plan.retry_delivery')}</button>;
}

function Group({ id, items }: { id: GroupId; items: ProgressGroup['items'] }) {
  const name = t(`import_center.progress.group.${id}`);
  return <div class="ip-group" data-group={id}>
    <div class="ip-head"><Icon name={GROUP_ICON[id]} size={13} />{name}<span class="n">{items.length}</span></div>
    <ul class="ip-card" aria-label={name}>{items.map((x) => <Item key={x.id} x={x} />)}</ul>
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

function Measure({ x }: { x: ProgressItem }) {
  if (x.id === 'delivery') return <>{x.detail}</>;
  if (x.part) {
    const word = x.part !== 'architecture' && x.discoveryState === 'reused' ? t('import_center.discover.report_reused')
      : x.part !== 'architecture' && x.discoveryState === 'partial' ? t('import_center.discover.report_partial')
      : t(`import_center.progress.discovery.${x.discoveryState}` as 'import_center.progress.discovery.pending');
    return <>{word}{x.detail ? ' ' + x.detail : ''}</>;
  }
  if (x.reason === 'deferred') return <>{t('import_center.progress.measure.deferred')}</>;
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

function Item({ x }: { x: ProgressItem }) {
  const title = titleOf(x);
  const actionText = x.id === 'delivery' ? 'workflow.result.deliverables' : x.conversation ? 'import_center.progress.action.answer'
    : x.request ? 'import_center.progress.action.request' : 'import_center.progress.action.conversation';
  return <li class={`ip-item ${x.state}`} data-item={x.id}>
    <StateIcon x={x} />
    <span class="name">{x.route && x.state !== 'blocked' ? <a href={href(x.route)}>{title}</a> : title}<StateTag x={x} /></span>
    <span class="measure"><Measure x={x} /></span>
    <span class="right">
      {x.retryDelivery && <RetryDelivery project={x.retryDelivery} />}
      {x.route && x.state === 'blocked' && <a class="btn sm" href={href(x.route)}>{x.id !== 'delivery' && <Icon name="message-square" size={13} />}{t(actionText)}</a>}
      {x.requests?.map(r => <a key={r.id} class="btn sm" href={href(r.route)}><Icon name="message-square" size={13} />{r.title}</a>)}
    </span>
  </li>;
}
