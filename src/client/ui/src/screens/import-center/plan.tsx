// The progress of an import in four steps: built, checked automatically, reviewed independently, and delivered.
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
import { scopeWork, type ComponentReuse } from './progress-scope';
import type { DrawingWork, Overall, ProgressInput } from './progress-model';
import { Finding, OverrideHistory } from './finding-override';
import { planRows, type Count, type PlanRow } from './plan-rows';
import '../../css/import-plan.css';
import '../../css/project-notices.css';

const b = (c: unknown) => <b>{c as string}</b>;
const STEPS = ['built', 'checked', 'reviewed', 'delivered'] as const;
const REVIEW_ICON: Record<ReviewState, string> = { queued: 'circle-dot', running: 'loader-circle', answered: 'message-square', blocked: 'triangle-alert', done: 'check', overridden: 'user' };
const SHOWN = 3;

/** One piece of work. `deliverable` is a number, because the row of its deliverable names it. */
interface WorkRow { id: Id; title: string; team: string; deliverable?: number | undefined; since?: Ms | undefined; finished?: Ms | undefined; of?: { done: number; total: number } | undefined; to?: string | undefined }
/** `halted` holds the assignments whose worker is paused. */
interface Work { halted: Set<Id>; running: WorkRow[]; next: WorkRow[]; last?: WorkRow | undefined; drawing: { now: WorkRow[]; waiting: WorkRow[]; last?: WorkRow | undefined } }

/** The state of a review as a sign, so a row of the sidebar keeps its width for the name of the deliverable. */
export function ReviewMark({ state, agent }: { state?: ReviewState | undefined; agent?: Agent | undefined }) {
  if (agent?.paused) return <Mark icon="pause" word={t('pause.word')} />;
  const shown = state ?? (agent && ['starting', 'working', 'idle'].includes(agent.state) ? 'running' : undefined);
  return shown && Object.hasOwn(REVIEW_ICON, shown) ? <Mark icon={REVIEW_ICON[shown]} word={t(`reviews.state.${shown}`)} class={shown === 'running' ? 'ip-spin' : shown === 'done' ? 'success-text' : undefined} /> : null;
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
const deliveryDue = (rows: PlanRow[], delivery: string | undefined) => delivery === 'queued' && rows.length > 0 && rows.every(r => r.submitted && (r.review === 'done' || r.review === 'overridden'));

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
  const parts = (state: string, halted?: boolean) => (project.importDiscovery ?? []).filter(d => !d.waived && d.state === state && (halted === undefined || paused(d.workerId) === halted)).map((d): WorkRow => ({
    id: 'part:' + d.part, title: t('import_plan.discover', { part: t(`import_center.progress.part.${d.part}` as 'import_center.progress.part.products') }),
    team: (agentOf(s, d.workerId) as Agent | undefined)?.name ?? '' }));
  const suites = scopeWork(input.sprints, input).rows.filter(x => x.kind === 'tests' && x.runState === 'running' &&
    !tasks.some(task => task.state === TaskState.CLAIMED && x.sprintIds?.includes(task.sprintId)))
    .map((x): WorkRow => ({ id: x.id, title: t('import_plan.run_tests', { name: x.name }), team: '' }));
  const lead = agentLabel(s, agentOf(s, project.lead));
  const delivery: WorkRow = { id: 'delivery', title: t('import_plan.deliver', { count: rows.length }), team: lead };
  const finished = tasks.flatMap(x => { const at = finishedAt(x); return at ? [{ x, at }] : []; }).sort((x, y) => y.at - x.at)[0];
  const claimed = (halted: boolean) => tasks.filter(x => x.state === TaskState.CLAIMED && paused(x.holderAgentId) === halted);
  const halted = (input.reviews ?? []).filter(r => r.state === 'running' && paused(r.reviewerId));
  const drawing = (state: string, halted?: boolean) => (input.drawing ?? []).filter(x => x.state === state && (halted === undefined || paused(x.agentId) === halted)).map((x, i) => drawingRow(s, x, i));
  return {
    halted: new Set([...halted.map(r => r.assignmentId),
      ...(input.repairs ?? []).filter(r => r.state === 'running' && paused(r.workerId)).map(r => r.assignmentId)]),
    running: [...claimed(false).map(x => task(x, { since: begun(x) })),
      ...(still ? [] : suites), ...parts('working', false),
      ...(input.delivery === 'running' && !still ? [delivery] : [])],
    next: [...claimed(true).map(x => task(x)), ...(still ? suites : []), ...parts('working', true),
      ...(deliveryDue(rows, input.delivery) || input.delivery === 'running' && still ? [delivery] : []), ...tasks.filter(x => x.state === TaskState.QUEUED).map(x => task(x)), ...parts('pending')],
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
function Review({ value, paused }: { value: string | undefined; paused: boolean }) {
  const state = value as ReviewState;
  if (!Object.hasOwn(REVIEW_ICON, state)) return <span class="faint">—</span>;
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

function DrawingEvidence({ reuse }: { reuse: ComponentReuse }) {
  const { linkedOccurrences, localOverrides, unresolvedFamilies } = reuse;
  const title = t('import_plan.reuse');
  return <section class="ip-card pl-evidence" aria-label={title}>
    <h3 class="ip-head"><Icon name="layers" size={14} />{title}</h3>
    <div class="pl-stats">
      <span>{t('import_plan.linked', { count: linkedOccurrences, b })}</span>
      <span>{t('import_plan.overrides', { count: localOverrides, b })}</span>
      <span class={unresolvedFamilies.length ? 'pl-attention' : undefined}>{t('import_plan.families', { count: unresolvedFamilies.length, b })}</span>
    </div>
    {unresolvedFamilies.map(family => <details key={family.id}>
      <summary>{family.reason || family.id}</summary>
      {family.source && <div class="pl-source"><span>{t('import_plan.source')}</span> <code>{family.source}</code></div>}
      {family.screens.length > 0 && <div class="pl-source"><span>{t('import_plan.affected')}</span>
        <ul>{family.screens.map(name => <li key={name}>{name}</li>)}</ul>
      </div>}
    </details>)}
  </section>;
}

function reviewArea(area: string) {
  switch (area) {
    case 'integration': return t('import_plan.review_flow');
    case 'interface': return t('import_plan.review_interface');
    case 'scope': return t('import_plan.review_scope');
    case 'sources': return t('import_plan.review_sources');
    case 'tests': return t('import_plan.review_tests');
    default: return area;
  }
}

function RepairStatus({ state }: { state: string }) {
  switch (state) {
    case 'queued':
    case 'blocked': return <Review value={state} paused={false} />;
    case 'running': return <span class="pl-verdict running"><Icon name="loader-circle" size={12} class="ip-spin" />{t('import_plan.repairing')}</span>;
    case 'reported': return <span class="pl-verdict"><Icon name="message-square" size={12} />{t('import_plan.reported')}</span>;
    default: return <span class="faint">—</span>;
  }
}

function Repairs({ s, rows, halted }: { s: State; halted: Set<Id>; rows: ProgressInput['repairs'] }) {
  if (!rows?.length) return null;
  const title = t('import_plan.repairs');
  return <>
    <h4 class="ip-head">{title}</h4>
    <ul aria-label={title}>{rows.map(row => {
      const worker = agentOf(s, row.workerId) as Agent | undefined;
      return <li key={row.assignmentId}>
        <span>{reviewArea(row.area)}</span>
        <span class="pl-reviewer">{worker ? agentLabel(s, worker) : row.workerId}</span>
        {halted.has(row.assignmentId) ? <Review value={row.state} paused /> : <RepairStatus state={row.state} />}
        {row.branch && <code class="pl-report muted">{row.branch}</code>}
        {row.summary && (row.state !== 'reported' ? <p class="pl-report pl-attention">{row.summary}</p>
          : <details class="pl-report"><summary>{t('import_plan.repair_report')}</summary><p>{row.summary}</p></details>)}
      </li>;
    })}</ul>
  </>;
}

/** The review is of the entire candidate. The rows name the parallel
 * assignments and the evidence that has to be checked again after a repair. */
function IndependentReview({ s, project, input, halted, retry }: { project: Project; retry: ComponentChildren; s: State; input: ProgressInput; halted: Set<Id> }) {
  const rows = [...input.reviews ?? []].sort((a, b) => a.number - b.number);
  const problem = input.delivery === 'blocked' && !input.reviewBlocked ? '' : input.reviewProblem ?? '';
  if (!rows.length && !problem && !input.findingOverrides?.length && !input.repairs?.length) return null;
  const title = t('import_plan.independent');
  const accepted = rows.filter(r => r.state === 'done' && !r.overridden).length;
  const overridden = rows.filter(r => r.overridden).length;
  // Keep the full report available without repeating each proposal above its assignment.
  const split = rows.some(r => r.findings?.length || r.fixes?.length) ? problem.indexOf('\n\n') : -1;
  return <section class="ip-card pl-review" aria-label={title}>
    <header><h3 class="ip-head"><Icon name="users" size={14} />{title}</h3>
      {rows.length > 0 && <span>{t('import_plan.accepted', { accepted, total: rows.length })}
        {overridden > 0 && <> · {t('import_plan.overridden_count', { count: overridden })}</>}</span>}
    </header>
    {problem && (split > 0 ? <details class="pl-report pl-attention">
      <summary>{problem.slice(0, split)}</summary>
      <p>{problem.slice(split + 2)}</p>
    </details> : <p class="pl-report pl-attention" role="status">{problem}</p>)}
    {retry}
    {input.parts.some(p => p.acceptanceStale) && <p class="pl-attention">{t('import_plan.recheck')}</p>}
    <ul>{rows.map(row => {
      const reviewer = agentOf(s, row.reviewerId) as Agent | undefined;
      return <li key={row.assignmentId}>
        <span>{reviewArea(row.title)}</span>
        <span class="pl-reviewer">{reviewer ? agentLabel(s, reviewer) : t('import_plan.unassigned')}</span>
        <Review value={row.overridden ? 'overridden' : row.state} paused={halted.has(row.assignmentId)} />
        {row.notes?.map((note, i) => <p class="pl-report" key={'note-' + i}><strong>{t('import_plan.note')}</strong> {note}</p>)}
        {row.findings?.map((finding, i) => <Finding key={'finding-' + i} project={project} input={input} row={row} index={i} finding={finding} />)}
        {row.fixes?.map((fix, i) => <details class="pl-report" key={'fix-' + i}>
          <summary>{t('import_plan.proposed_fix')}</summary>
          <code>{fix}</code>
        </details>)}
      </li>;
    })}</ul>
    <OverrideHistory input={input} />
    <Repairs s={s} rows={input.repairs} halted={halted} />
  </section>;
}

/** The share of all four steps, a row for each deliverable, and the work and the drawing side by side. */
export function Plan({ s, project, input, overall, before, button, retryReview }: { retryReview?: ComponentChildren; s: State; project: Project; input: ProgressInput; overall: Overall | null; before?: string | undefined; button: ComponentChildren }) {
  const rows = planRows(input.sprints, input);
  const { halted, running, next, last, drawing } = workOf(s, project, input, rows);
  const pending = input.paused || input.parts.some(p => p.acceptanceStale);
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
          <td data-label={t('import_plan.step.built')}><Cell counts={r.built} /></td>
          <td data-label={t('import_plan.step.checked')}><Cell counts={r.checked} /></td>
          <td data-label={t('import_plan.step.reviewed')}><Review value={r.submitted ? r.review : undefined} paused={!!input.paused && r.review === 'running'} /></td>
          <td data-label={t('import_plan.step.delivered')}><Delivered state={pending && input.delivery === 'done' ? undefined : input.delivery} due={!pending && deliveryDue(rows, input.delivery)} paused={!!input.paused} /></td>
        </tr>)}</tbody>
      </table></div>}
    </div>}
    {input.reuse && <DrawingEvidence reuse={input.reuse} />}
    <IndependentReview project={project} retry={retryReview} s={s} input={input} halted={halted} />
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
