// The progress of an import in four steps: built, checked automatically, reviewed by an independent agent, and delivered.
//
// Each deliverable has a row. Below the rows stands the work: what runs, what comes next and what finished last on the
// left, and the queue of the drawing on the right. Each count names what it counts.
import { timestampMs } from '@bufbuild/protobuf/wkt';
import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { agentLabel, agentOf, resultRoute, taskPathById, teamName, teamOf } from '../../data';
import { ago, clock, cx, href, Icon, useNow } from '../../lib';
import { finishedAt, tasksOfProject, TaskEventKind, TaskState, type WireTask } from '../../server/work-records';
import { fullyPaused, type ReviewState } from '../../project-run';
import { t } from '../../texts';
import type { Agent, Deliverable, Id, Ms, Project, State } from '../../types';
import { scopeWork } from './progress-scope';
import type { DrawingWork, Overall, ProgressInput } from './progress-model';
import { planRows, type Count, type PlanRow } from './plan-rows';
import '../../css/import-plan.css';
import '../../css/project-notices.css';

const b = (c: unknown) => <b>{c as string}</b>;
const STEPS = ['built', 'checked', 'reviewed', 'delivered'] as const;
const REVIEW_ICON: Record<ReviewState, string> = { queued: 'circle-dot', running: 'loader-circle', blocked: 'triangle-alert', done: 'check' };
const SHOWN = 3;

/** One piece of work. `deliverable` is a number, because the row of its deliverable names it. */
interface WorkRow { id: Id; title: string; team: string; deliverable?: number | undefined; since?: Ms | undefined; finished?: Ms | undefined; of?: { done: number; total: number } | undefined; to?: string | undefined }
/** `halted` holds the assignments whose reviewer is paused. */
interface Work { halted: Set<Id>; running: WorkRow[]; next: WorkRow[]; last?: WorkRow | undefined; drawing: { now: WorkRow[]; waiting: WorkRow[]; last?: WorkRow | undefined } }

/** The state of a review as a sign, so a row of the sidebar keeps its width for the name of the deliverable. */
export function ReviewMark({ state, agent }: { state?: ReviewState | undefined; agent?: Agent | undefined }) {
  if (agent?.paused) return <Mark icon="pause" word={t('pause.word')} />;
  const shown = state ?? (agent && ['starting', 'working', 'idle'].includes(agent.state) ? 'running' : undefined);
  return shown ? <Mark icon={REVIEW_ICON[shown]} word={t(`reviews.state.${shown}`)} class={shown === 'running' ? 'ip-spin' : shown === 'done' ? 'success-text' : undefined} /> : null;
}
const Mark = ({ icon, word, class: c }: { icon: string; word: string; class?: string | undefined }) =>
  <span class="tree-mark" role="img" aria-label={word} title={word}><Icon name={icon} size={13} class={c} /></span>;

/** The number and the short title of a deliverable, the same pair everywhere. */
export function DeliverableTag({ d, to }: { d: Deliverable; to?: string | undefined }) {
  const body = <><span class="n">{d.number}</span><span class="truncate">{d.title}</span></>;
  return to ? <a class="dl-tag" href={href(to)} title={d.number + ' · ' + d.title}>{body}</a> : <span class="dl-tag" title={d.number + ' · ' + d.title}>{body}</span>;
}

const DRAWING_VERB = { capture_ui_page: 'capture', check_ui_item: 'check', add_ui_flow: 'flow' } as const;

function drawingRow(s: State, x: DrawingWork, i: number): WorkRow {
  const verb = DRAWING_VERB[x.tool as keyof typeof DRAWING_VERB] ?? 'check';
  const agent = agentOf(s, x.agentId) as Agent | undefined;
  const team = teamOf(s, x.teamId);
  const ids = team?.sprintIds ?? [];
  const sprint = s.sprints.find(sp => sp.id === (agent?.assignmentSprintId || (ids.length === 1 ? ids[0] : undefined)));
  const done = x.state === 'finished';
  const what = x.total > 1 ? x.total + ' ' + t(`import_plan.unit.${verb === 'flow' ? 'pages' : 'components'}`, { count: x.total }) : x.key;
  return {
    id: [x.state, x.tool, x.agentId, i].join(':'), team: team ? teamName(team) : agentLabel(s, agent), deliverable: sprint?.number,
    title: t(`import_plan.drawing_${done ? 'did' : 'does'}.${verb}`, { what }),
    ...(x.state === 'running' && x.total > 1 && { of: { done: x.done, total: x.total } }),
  };
}

/** The delivery is next when every review is accepted. Until then the reviews name what comes. */
const deliveryDue = (rows: PlanRow[]) => rows.length > 0 && rows.every(r => r.review === 'done');

/** The work of the import now, from its board, its reviews, its scouts and the queue of the drawing. */
function workOf(s: State, project: Project, input: ProgressInput, rows: PlanRow[]): Work {
  const order = new Map(s.sprints.map(sp => [sp.id, sp.number ?? 0]));
  const tasks = tasksOfProject(project.id).sort((x, y) => (order.get(x.sprintId) ?? 0) - (order.get(y.sprintId) ?? 0) || x.number - y.number);
  const teamFor = (sprint: Id) => teamName(teamOf(s, s.sprints.find(sp => sp.id === sprint)?.team));
  const begun = (task: WireTask) => {
    const at = task.history.findLast(e => e.kind === TaskEventKind.CLAIMED || e.kind === TaskEventKind.ASSIGNED)?.at;
    return at && timestampMs(at);
  };
  const task = (x: WireTask, times: Pick<WorkRow, 'since' | 'finished'> = {}): WorkRow =>
    ({ id: x.id, title: x.title, team: teamFor(x.sprintId), deliverable: order.get(x.sprintId) || undefined, to: taskPathById(project.id, x.id), ...times });
  // Work of a paused agent does not run. It stands before the work that nobody began.
  const still = fullyPaused(project);
  const paused = (agent?: Id) => still || !!(agentOf(s, agent) as Agent | undefined)?.paused;
  const review = (r: PlanRow, since?: Ms): WorkRow => ({ id: 'review:' + r.sprintId, title: t('import_plan.review', { title: r.title }), team: t('reviews.team'), deliverable: r.number, since });
  const reviewer = (sprint: Id) => agentOf(s, input.reviews?.find(r => r.sprintId === sprint)?.reviewerId) as Agent | undefined;
  const parts = (state: string, halted?: boolean) => (project.importDiscovery ?? []).filter(d => !d.waived && d.state === state && (halted === undefined || paused(d.workerId) === halted)).map((d): WorkRow => ({
    id: 'part:' + d.part, title: t('import_plan.discover', { part: t(`import_center.progress.part.${d.part}` as 'import_center.progress.part.products') }),
    team: (agentOf(s, d.workerId) as Agent | undefined)?.name ?? '' }));
  const suites = scopeWork(input.sprints, input).rows.filter(x => x.kind === 'tests' && !x.sprintIds && x.runState === 'running')
    .map((x): WorkRow => ({ id: x.id, title: t('import_plan.run_tests', { name: x.name }), team: '' }));
  const lead = agentLabel(s, agentOf(s, project.lead));
  const delivery: WorkRow = { id: 'delivery', title: t('import_plan.deliver', { count: rows.length }), team: lead };
  const finished = tasks.flatMap(x => { const at = finishedAt(x); return at ? [{ x, at }] : []; }).sort((x, y) => y.at - x.at)[0];
  const claimed = (halted: boolean) => tasks.filter(x => x.state === TaskState.CLAIMED && paused(x.holderAgentId) === halted);
  const reviewing = (halted: boolean) => rows.filter(r => r.review === 'running' && paused(reviewer(r.sprintId)?.id) === halted);
  const drawing = (state: string, halted?: boolean) => (input.drawing ?? []).filter(x => x.state === state && (halted === undefined || paused(x.agentId) === halted)).map((x, i) => drawingRow(s, x, i));
  return {
    halted: new Set(reviewing(true).map(r => r.sprintId)),
    running: [...claimed(false).map(x => task(x, { since: begun(x) })),
      ...reviewing(false).map(r => review(r, reviewer(r.sprintId)?.startedAt)), ...(still ? [] : suites), ...parts('working', false),
      ...(input.delivery === 'running' && !still ? [delivery] : [])],
    next: [...claimed(true).map(x => task(x)), ...reviewing(true).map(r => review(r)), ...(still ? suites : []), ...parts('working', true),
      ...(input.delivery === 'queued' && deliveryDue(rows) || input.delivery === 'running' && still ? [delivery] : []), ...rows.filter(r => r.submitted && r.review === 'queued').map(r => review(r)), ...tasks.filter(x => x.state === TaskState.QUEUED).map(x => task(x)), ...parts('pending')],
    last: finished && task(finished.x, { finished: finished.at }),
    drawing: { now: drawing('running', false), waiting: [...drawing('running', true), ...drawing('queued')], last: drawing('finished')[0] },
  };
}

function Cell({ counts }: { counts: Count[] }) {
  if (!counts.length) return <span class="faint">—</span>;
  return <>{counts.map(c => { const full = c.total !== undefined && c.done === c.total;
    return <span key={c.unit} class={cx('pl-cell', full && 'ok')} data-unit={c.unit}>
      <span>{c.total === undefined ? b(c.done) : t('import_plan.short', { done: c.done, total: c.total, b })}</span>
      {' '}<small>{t(`import_plan.unit.${c.unit}`, { count: c.total ?? c.done })}{c.shared && ' · ' + t('import_plan.shared')}</small>{full && <Icon name="check" size={12} />}
    </span>; })}</>;
}

/** A review that was not asked for yet has no word. */
function Review({ row, paused }: { row: PlanRow; paused: boolean }) {
  const state = row.review as ReviewState;
  if (!REVIEW_ICON[state] || state === 'queued' && !row.submitted) return <span class="faint">—</span>;
  if (paused) return <span class="pl-verdict queued"><Icon name="pause" size={12} />{t('pause.word')}</span>;
  return <span class={cx('pl-verdict', state)}><Icon name={REVIEW_ICON[state]} size={12} class={state === 'running' ? 'ip-spin' : undefined} />{t(`reviews.state.${state}`)}</span>;
}

/** The delivery of the whole import, the same in each row. A delivery that is not due yet has no word. */
function Delivered({ state, due, paused }: { state: string | undefined; due: boolean; paused: boolean }) {
  if (state === 'done') return <span role="img" aria-label={t('import_plan.step.delivered')}><Icon name="check" size={13} class="success-text" /></span>;
  if (state === 'running' && paused) return <span class="pl-verdict queued"><Icon name="pause" size={12} />{t('pause.word')}</span>;
  const shown = state === 'running' ? 'run' : state === 'blocked' || state === 'queued' && due ? state : undefined;
  if (!shown) return <span class="faint">—</span>;
  const mark = shown === 'run' ? 'running' : shown;
  return <span class={cx('pl-verdict', mark)}><Icon name={REVIEW_ICON[mark]} size={12} class={shown === 'run' ? 'ip-spin' : undefined} />{t(`import_center.progress.state.${shown}`)}</span>;
}

function Block({ title, list, icon, numbered = false }: { title: string; list: WorkRow[]; icon: string; numbered?: boolean }) {
  const now = useNow();
  const [all, setAll] = useState(false);
  if (!list.length) return null;
  const more = list.length - SHOWN;
  return <section class="pl-block" aria-label={title}><h3 class="ip-head">{title}{numbered && <span class="n">{list.length}</span>}</h3><ul>
    {(all || more <= 1 ? list : list.slice(0, SHOWN)).map(x => <li key={x.id} class="pl-small">
      <Icon name={icon} size={14} class={icon === 'loader-circle' ? 'ip-spin run' : icon === 'circle-check' ? 'success-text' : 'faint'} />
      <span class="pl-what" title={x.title}>{x.to ? <a href={href(x.to)}>{x.title}</a> : x.title}</span>
      <time>{x.of ? t('import_center.progress.measures.of', { count: x.of.done, total: x.of.total }) : x.finished ? clock(x.finished) : x.since ? ago(x.since, now) : ''}</time>
      <span class="pl-team truncate">{[x.deliverable, x.team].filter(Boolean).join(' · ')}</span>
    </li>)}
    {more > 1 && !all && <li class="pl-more"><button type="button" class="link" onClick={() => setAll(true)}>{t('import_plan.more', { count: more })}</button></li>}
  </ul></section>;
}

/** The share of all four steps, a row for each deliverable, and the work and the drawing side by side. */
export function Plan({ s, project, input, overall, before, button }: { s: State; project: Project; input: ProgressInput; overall: Overall | null; before?: string | undefined; button: ComponentChildren }) {
  const rows = planRows(input.sprints, input);
  const { halted, running, next, last, drawing } = workOf(s, project, input, rows);
  const left = running.length || next.length || last, right = drawing.now.length || drawing.waiting.length || drawing.last;
  return <>
    {(overall || rows.length > 0 || before || button) && <div class="ip-card pl-card" role="group" aria-label={t('import_center.progress.overall.label')}>
      <header class="pl-head">
        {before ? <span class="muted" role="status">{before}</span> : overall?.pct !== undefined ? <><b class="pl-pct">{overall.pct}%</b><span class="muted">{t('import_plan.of_steps')}</span></>
          : <span class="muted">{t(overall?.basis === 'empty' ? 'import_center.progress.overall.empty' : 'import_center.progress.overall.none')}</span>}
        {button}
      </header>
      {rows.length > 0 && <div class="pl-scroll"><table class="pl-table">
        <thead><tr><th scope="col">{t('import_plan.deliverable')}</th>{STEPS.map(step => <th key={step} scope="col">{t(`import_plan.step.${step}`)}</th>)}</tr></thead>
        <tbody>{rows.map(r => <tr key={r.sprintId}>
          <th scope="row"><DeliverableTag d={r} to={resultRoute(project.id)} /></th>
          <td><Cell counts={r.built} /></td><td><Cell counts={r.checked} /></td><td><Review row={r} paused={halted.has(r.sprintId)} /></td>
          <td><Delivered state={input.delivery} due={deliveryDue(rows)} paused={fullyPaused(project)} /></td>
        </tr>)}</tbody>
      </table></div>}
    </div>}
    {!!(left || right) && <div class="ip-card pl-blocks">
      {!!left && <div>
        <Block title={t('import_plan.running')} list={running} icon="loader-circle" numbered />
        <Block title={t('import_plan.next')} list={next} icon="circle" numbered />
        <Block title={t('import_plan.last')} list={last ? [last] : []} icon="circle-check" />
      </div>}
      {!!right && <div>
        <Block title={t('import_plan.drawing_now')} list={drawing.now} icon="loader-circle" />
        <Block title={t('import_plan.drawing_waits')} list={drawing.waiting} icon="circle-dot" numbered />
        <Block title={t('import_plan.drawing_last')} list={drawing.last ? [drawing.last] : []} icon="circle-check" />
      </div>}
    </div>}
  </>;
}
