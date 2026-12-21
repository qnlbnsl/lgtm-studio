// The command center: the first view of a project, and the first view of a repository.
// It is made of widgets. A widget is one status the owner skims: what waits, who works, how far
// the work is, how much it costs. Files, Git and the terminal are views, not widgets.
//
// The widgets stand on a grid, and a menu at the end of the row of views hides and shows them.
// Every number that is not in the sample's records is made up from the project's id, and it
// stays the same between visits.
import { createContext, type ComponentChildren } from 'preact';
import { useState, useContext, useEffect } from 'preact/hooks';
import { Icon, cx, href, ago, useNow, update, DAY } from '../lib';
import {
  PHASES, KIND_LABEL, byId, agentOf, agentLabel, agentsOfProject, answerableRequests, ownerDecisions, pendingProposals, importRetries, proposalRoute, sprintsOf, tasksOfSprint, machineOf,
  projectStatus, roleLabel, requestLabel, routeForAgent, routeForRequest, subLabel, defineQuestions, leadOf, USAGE_WARN_PERCENT, agentWaitWord,
} from '../data';
import * as act from '../actions';
import { Avatar, Menu, NotConnected } from '../ui';
import { workflowOf, agentGroups, lastFullRun } from './workflow';
import type { Agent, Id, Project, Repo, Request, State } from '../types';
import { showCommit, type Worktree } from './git';
import { showView } from './mission';
import { t } from '../texts';
import { projectActivity, activityLabel, type Activity } from '../project-activity';
import { AssignmentLabel, WorkLabel, currentAssignment } from '../work-label';
import { placeOf, projectWorkers, repositoryAgentOf, workerStateWord, type DisplayWorker } from '../server/agent-records';
import { DECLINE_NOTE_BYTES, approveMerge, declineMerge, readBaseBranch, type BaseBranch } from '../server/repositories';
import { captureSession, expireSession, projectRecord, reason, type SessionScope } from '../server/sync';
import { ProjectMergeState, type ProjectMerge } from '@lgtm/api/projects';
import { UsageDimension } from '@lgtm/api/usage';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { formatTokens, periodBounds, readUsage, usageOffered } from '../server/usage';
import { agentRunsLine, harnessName } from '../harnesses';
import * as work from '../server/work-records';
import { PhaseScope, SprintLane } from '../server/work-records';
import { addonsOffered, commandCentersOffered, watchAddons, watchCommandCenters } from '../server/addons';
import { Recommendations } from './recommendations';
import { WidgetGrid, type Tile } from './home/grid';
import { WidgetsPanel, type PanelEntry } from './home/panel';
import { WidgetBody } from './home/widgets';
import { isSize, mergeShown, nearestSize, offeredSizes, type Size } from './home/layout';
import type { Placement } from './home/saves';
import { addonByline } from './addons-shared';
import './home/home.css';
import { ProjectAcceptance } from './acceptance';
import { MainBranch } from './main-branch';
import { PullRequests } from './pull-requests';
import * as actions from '../server/actions';
import * as checks from '../server/tests';
import * as co from '../server/checkouts';
import type { FullRunWeek } from '@lgtm/api/actions';
import type { StartState } from './start-state';
import { StartImportGate } from './start-import';

// ---- made-up numbers that stay the same --------------------------------------------
function rng(seed: string): () => number {
  let h = 2166136261;
  for (let i = 0; i < seed.length; i++) h = Math.imul(h ^ seed.charCodeAt(i), 16777619);
  return () => { h ^= h << 13; h ^= h >>> 17; h ^= h << 5; return ((h >>> 0) % 1000) / 1000; };
}
const series = (seed: string, n: number, lo: number, hi: number): number[] => { const r = rng(seed); return Array.from({ length: n }, () => Math.round(lo + r() * (hi - lo))); };
const sum = (xs: number[]) => xs.reduce((a, b) => a + b, 0);
const fmt = (n: number) => n.toLocaleString('en-US');
const tokens = (m: number) => (m >= 100 ? Math.round(m) + 'M' : m >= 1 ? m.toFixed(1) + 'M' : Math.round(m * 1000) + 'k');
const dayName = (ts: number) => new Date(ts).toLocaleDateString('en-US', { weekday: 'short', day: 'numeric', month: 'short' });
const lastDays = (now: number, n: number) => Array.from({ length: n }, (_, i) => dayName(now - (n - 1 - i) * DAY));
const lastWeeks = (now: number, n: number) => Array.from({ length: n }, (_, i) => t('center.last_weeks.week_of_short', { short: new Date(now - (n - 1 - i) * 7 * DAY).toLocaleDateString('en-US', { day: 'numeric', month: 'short' }) }));

// ---- the parts of a chart -----------------------------------------------------------
/**
 * A row of thin bars on one baseline. Each bar names its value on hover. Bars before `from` belong
 * to the window the figure compares with, and they are quieter. The ends of the time axis are named.
 */
const BAR_TIPS = {
  task: 'center.bars.task',
  sprint: 'center.bars.sprint',
  run: 'center.bars.run',
  project: 'center.bars.project',
} as const;

function Bars({ data, labels, unit, label, from = 0, last }: { data: number[]; labels: string[]; unit: keyof typeof BAR_TIPS; label: string; from?: number; last: string }) {
  const max = Math.max(1, ...data); const [table, setTable] = useState(false);
  return <div class="cc-chart">
    {table ? <div class="cc-values" tabindex={0} role="region" aria-label={label}><table>
      <tbody>{data.map((v, i) => <tr key={i}><th scope="row">{labels[i]}</th><td class="num">{v}</td></tr>).reverse()}</tbody>
    </table></div> : <>
      <div class="cc-bars" role="img" aria-label={`${label}: ${data.map((v, i) => `${labels[i]} ${v}`).join(', ')}`}>
        {data.map((v, i) => <i key={i} class={cx(!v && 'zero', i < from && 'was')} style={{ height: v ? Math.max(6, v / max * 100) + '%' : undefined }} data-tip={t(BAR_TIPS[unit], { day: labels[i], count: v })} data-tip-side="top" />)}
      </div>
      <div class="cc-axis" aria-hidden="true"><span>{labels[0]}</span><span>{last}</span></div>
    </>}
    <button type="button" class="cc-as link" aria-pressed={table} onClick={() => setTable(!table)}>{table ? t('center.bars.show_the_bars') : t('center.bars.show_the_numbers')}</button>
  </div>;
}
/** A small line of the last days, with a dot on the last one. It shows a shape; the figure beside it is a total. */
function Spark({ data, label }: { data: number[]; label: string }) {
  const w = 88; const h = 24; const max = Math.max(1, ...data); const min = Math.min(...data); const span = Math.max(1, max - min);
  const pts = data.map((v, i) => [3 + i * (w - 6) / Math.max(1, data.length - 1), h - 3 - (v - min) / span * (h - 6)] as const);
  const end = pts[pts.length - 1]!;
  return <svg class="cc-spark" width={w} height={h} viewBox={`0 0 ${w} ${h}`} role="img" aria-label={label}>
    <polyline points={pts.map((p) => p.join(',')).join(' ')} />
    <circle cx={end[0]} cy={end[1]} r="3" />
  </svg>;
}
/** One number with its name, and how it moved. */
function Figure({ name, value, unit, was, than = t('center.figure.the_week_before') }: { name: string; value: ComponentChildren; unit?: string; was?: number | undefined; than?: string }) {
  return <div class="cc-fig">
    <span class="k">{name}</span>
    <span class="v"><b class="num">{value}</b>{unit && <span class="u">{unit}</span>}</span>
    {was != null && <span class="d"><Icon name={was > 0 ? 'arrow-up' : was < 0 ? 'arrow-down' : 'minus'} size={11} />{was === 0 ? t('center.figure.no_change') : (was > 0) ? t('center.figure.was_more_than', { was: Math.abs(was), than }) : t('center.figure.was_fewer_than', { was: Math.abs(was), than })}</span>}
  </div>;
}
/** Rows of one bar each, on one scale. */
function Shares({ rows, unit }: { rows: { name: string; to?: string; value: number; text: string }[]; unit: string }) {
  const max = Math.max(1, ...rows.map((r) => r.value));
  return <ul class="cc-shares" aria-label={unit}>
    {rows.map((r) => <li key={r.name}>
      {r.to ? <a class="truncate" href={href(r.to)}>{r.name}</a> : <span class="truncate">{r.name}</span>}
      <span class="track"><i style={{ width: Math.max(2, r.value / max * 100) + '%' }} /></span>
      <b class="num">{r.text}</b>
    </li>)}
  </ul>;
}

// ---- one widget ---------------------------------------------------------------------
/** What a widget knows about its place on the grid. The grid sets it; a widget only reads it. */
interface Slot { edit: boolean; wide: boolean | undefined; first: boolean; last: boolean; move: (by: number) => void; size: (wide: boolean) => void; hide: () => void }
const SlotOf = createContext<Slot | null>(null);
interface WidgetProps { title: string; n?: number | undefined; tone?: string | undefined; to?: string | undefined; end?: ComponentChildren; wide?: boolean; children?: ComponentChildren }
function Widget({ title, n, tone, to, end, wide, children }: WidgetProps) {
  const slot = useContext(SlotOf); const isWide = slot?.wide ?? !!wide; const edit = !!slot?.edit;
  return <section class={cx('cc-w', isWide && 'wide', tone === 'warn' && !!n && 'waits', edit && 'edit')} aria-label={title}>
    <header class="cc-head">
      <h2>{to && !edit ? <a href={href(to)}>{title}<Icon name="chevron-right" size={13} /></a> : title}</h2>
      {n != null && n > 0 && <span class={cx('count', tone)}>{n}</span>}
      {edit && slot ? <span class="cc-end cc-tools">
        <button type="button" class="icon-btn" disabled={slot.first} aria-label={t('center.widget.move_title_earlier', { title })} data-tip={t('center.widget.earlier')} onClick={() => slot.move(-1)}><Icon name="arrow-left" size={14} /></button>
        <button type="button" class="icon-btn" disabled={slot.last} aria-label={t('center.widget.move_title_later', { title })} data-tip={t('center.widget.later')} onClick={() => slot.move(1)}><Icon name="arrow-right" size={14} /></button>
        <button type="button" class="icon-btn" aria-label={isWide ? t('center.widget.make_title_one_column_wide', { title }) : t('center.widget.make_title_two_columns_wide', { title })} data-tip={isWide ? t('center.widget.one_column') : t('center.widget.two_columns')} onClick={() => slot.size(!isWide)}><Icon name={isWide ? 'minimize-2' : 'maximize-2'} size={14} /></button>
        <button type="button" class="icon-btn" aria-label={t('center.widget.hide_title', { title })} data-tip={t('center.widget.hide')} onClick={slot.hide}><Icon name="eye-off" size={14} /></button>
      </span> : end && <span class="cc-end">{end}</span>}
    </header>
    <div inert={edit} style={edit ? { display: 'grid', gap: '6px' } : { display: 'contents' }}>{children}</div>
  </section>;
}
const None = ({ children }: { children: ComponentChildren }) => <p class="cc-none muted" data-empty>{children}</p>;

// ---- what a project's widgets read ---------------------------------------------------
function facts(s: State, p: Project, now: number) {
  // The groups and the run are the ones the Status view and the Actions tab show, so the views agree.
  const agents = agentsOfProject(s, p.id); const groups = agentGroups(s, p);
  const lane = (l: string) => groups.find((g) => g.id === l)?.agents || [];
  const sps = sprintsOf(s, p.id); const done = sps.filter((x) => x.column === 'Done').length;
  const w = workflowOf(s, p); const run = lastFullRun(w); const bad = !!run && run.failed > 0 && !run.expected && !run.running; const cur = Math.max(0, PHASES.findIndex((x) => x.id === p.phase));
  // A project with no sprint has finished no task, so its chart is flat.
  const active = sps.length > 0;
  const daily = active ? series('tasks:' + p.id, 14, 0, 7) : Array(14).fill(0) as number[];
  const spend = series('tokens:' + p.id, 14, 4, 22).map((v) => (agents.length ? v : 0));
  void now;
  return { agents, lane, sps, done, w, run, bad, cur, daily, spend, reqs: answerableRequests(s, { project: p.id }) };
}
type Facts = ReturnType<typeof facts>;
interface PW { s: State; p: Project; f: Facts; now: number }

function NeedsYou({ s, p, f, now }: PW) {
  return <OpenRequests s={s} p={p} reqs={f.reqs} now={now} />;
}
/** The project's open requests, the longest wait first, each a link to where it is answered. */
function OpenRequests({ s, p, reqs, now }: { s: State; p: Project; reqs: Request[]; now: number }) {
  return <Widget title={t('center.needs_you.open_requests')} n={reqs.length} tone="warn" to={(reqs[0]?.proposalNumber !== undefined || reqs[0]?.importRetry) ? routeForRequest(s, reqs[0]) : `/p/${p.id}/questions`} wide>
    {reqs.length === 0 ? <None>{t('center.needs_you.nothing_waits_for_you')}</None> : <RequestRows s={s} p={p} reqs={reqs} now={now} />}
  </Widget>;
}
function RequestRows({ s, p, reqs, now }: { s: State; p: Project; reqs: Request[]; now: number }) {
  const rows = reqs.filter(r => (r.proposalNumber !== undefined || r.importRetry)).concat(reqs.filter(r => r.proposalNumber === undefined && !r.importRetry).slice(0, 6));
  return <>
    <ul class="cc-rows">
      {rows.map((r) => { const a = agentOf(s, r.agent);
        return <li key={r.id}>
          <a class="cc-row" href={href(routeForRequest(s, r))}>
            <Avatar agent={a} s={s} size="sm" status={false} />
            <span class="who truncate">{agentLabel(s, a, { withTeam: true })}</span>
            <span class="what"><WorkLabel title={requestLabel(r)} /></span>
            <span class="kind">{KIND_LABEL[r.kind] || r.kind}</span>
            <span class="age num">{(r.proposalNumber !== undefined || r.importRetry) ? t('chats.waiting') : ago(r.createdAt, now)}</span>
          </a>
        </li>; })}
    </ul>
    {reqs.length > rows.length && <a class="cc-more link" href={href(`/p/${p.id}/questions`)}>{t('center.needs_you.reqs_more', { reqs: reqs.length - rows.length })}</a>}
  </>;
}
function Working({ s, p, f }: PW) {
  const list = f.lane('working'); const waiting = f.lane('waiting').length; const idle = f.lane('idle').length;
  const rest = waiting && idle ? t('center.working.waiting_and_idle', { waiting, idle })
    : waiting ? t('center.working.waiting', { waiting }) : idle ? t('center.working.idle', { idle }) : '';
  return <Widget title={t('center.working.active_agents')} n={list.length} to={`/p/${p.id}/status`} end={rest && <span class="muted">{rest}</span>} wide>
    {list.length === 0 ? <None>{t('center.working.no_active_agents')}</None> : <ul class="cc-rows">
      {list.map((a: Agent) => <li key={a.id}>
        <a class="cc-row agent" href={href(routeForAgent(s, a))}>
          <Avatar agent={a} s={s} size="sm" status={false} />
          <span class="who truncate">{agentLabel(s, a, { withTeam: true })}</span>
          <span class="what truncate">{a.activity}</span>
        </a>
        <AssignmentLabel s={s} agent={a} />
      </li>)}
    </ul>}
  </Widget>;
}
/** Where the project is in the build loop. */
function Phase({ p, f, now }: PW) {
  const ph = PHASES[f.cur]!; const holds = f.w.result.statements.filter((x) => x.state === 'holds').length; const all = f.w.result.statements.length;
  return <Widget title={t('center.phase.progress')} to={`/p/${p.id}/status`}>
    <ol class="cc-phase" aria-label={t('center.phase.phase_cur_of_phases_name', { cur: f.cur + 1, phases: PHASES.length, name: ph.name })}>
      {PHASES.map((x, i) => <li key={x.id} class={i < f.cur ? 'done' : i === f.cur ? 'now' : undefined} data-tip={x.name} data-tip-side="top" />)}
    </ol>
    <p class="cc-line"><b>{ph.name}</b><span class="muted">{p.createdAt ? t('center.phase.phase_cur_of_phases_day', { cur: f.cur + 1, phases: PHASES.length, day: Math.max(1, Math.ceil((now - p.createdAt) / DAY)) }) : t('center.phase.phase_cur_of_phases', { cur: f.cur + 1, phases: PHASES.length })}</span></p>
    <dl class="cc-pairs">
      <dt>{t('center.phase.sprints')}</dt><dd>{f.sps.length ? <>{t('center.phase.done_of_sps_done', { done: <b class="num">{f.done}</b>, sps: f.sps.length })}</> : <span class="muted">{t('center.phase.none')}</span>}</dd>
      <dt>{t('center.phase.end_result')}</dt><dd>{all ? <a class="link" href={href(`/p/${p.id}/end-result`)}>{t('center.phase.holds_of_all_hold', { holds: <b class="num">{holds}</b>, all })}</a> : <span class="muted">{t('center.phase.not_written')}</span>}</dd>
    </dl>
  </Widget>;
}
function Sprints({ s, p, f }: PW) {
  const list = f.sps.filter((x) => x.column === 'In progress' || x.column === 'Review');
  return <Widget title={t('center.sprints.active_sprints')} n={list.length} to={`/p/${p.id}/board`} wide>
    {list.length === 0 ? <None>{t('center.sprints.no_active_sprints')}</None> : <ul class="cc-rows">
      {list.map((sp) => { const ts = tasksOfSprint(s, sp.id); const d = ts.filter((t) => t.state === 'done').length;
        return <li key={sp.id}>
          <a class="cc-row sprint" href={href(`/p/${p.id}/sprint/${sp.id}`)}>
            <span class="tag">{sp.label}</span>
            <span class="what"><WorkLabel title={sp.name} /></span>
            <span class="meter"><span class="progress"><i style={{ width: (ts.length ? d / ts.length * 100 : 0) + '%' }} /></span><span class="num">{d}/{ts.length}</span></span>
          </a>
        </li>; })}
    </ul>}
  </Widget>;
}
function Throughput({ f, now }: PW) {
  const week = sum(f.daily.slice(7)); const before = sum(f.daily.slice(0, 7));
  return <Widget title={t('center.throughput.completed_tasks')}>
    <Figure name={t('center.figures.last_7_days')} value={week} was={week - before} />
    <Bars data={f.daily} labels={lastDays(now, 14)} from={7} last={t('center.figures.today')} unit="task" label={t('center.throughput.tasks_completed_on_each_of_the')} />
  </Widget>;
}
function Checks({ p, f, now }: PW) {
  const run = f.run; const rv = f.w.reviews[0]; const round = rv?.rounds[rv.rounds.length - 1];
  const pts = round ? round.findings.reduce((n, x) => n + ({ minor: 1, major: 3, blocker: 9 } as Record<string, number>)[x.sev]!, 0) : 0;
  return <Widget title={t('center.checks.checks')} to={`/p/${p.id}/actions`}>
    <ul class="cc-rows">
      <li><a class="cc-row check" href={href(`/p/${p.id}/actions`)}>
        <i class={cx('dot', !run ? 'idle' : f.bad ? 'failed' : 'working')} />
        <span class="who">{run ? run.kind : t('center.checks.full_run')}</span>
        <span class={cx('what truncate', f.bad && 'error-text')}>{!run ? t('center.checks.no_run') : run.running ? t('center.checks.running') : run.failed ? t('center.checks.count_failures_of_fmt', { count: run.failed, fmt: fmt(run.passed + run.failed) }) : t('center.checks.fmt_passed', { fmt: fmt(run.passed) })}</span>
        {run && <span class="age num">{t('center.checks.ago', { ago: ago(run.ts, now) })}</span>}
      </a></li>
      <li><a class="cc-row check" href={href(`/p/${p.id}/status/review`)}>
        <i class={cx('dot', !rv ? 'idle' : pts ? 'waiting' : 'working')} />
        <span class="who">{t('center.checks.review')}</span>
        <span class="what truncate">{rv ? pts ? t('center.checks.round_rounds_of_max_rounds_count', { count: pts, rounds: rv.rounds.length, max_rounds: f.w.settings.maxRounds }) : t('center.checks.round_rounds_of_max_rounds_clean', { rounds: rv.rounds.length, max_rounds: f.w.settings.maxRounds }) : t('center.checks.no_review')}</span>
      </a></li>
    </ul>
  </Widget>;
}
function Spend({ s, f, now }: PW) {
  const total = sum(f.agents.map((a) => a.tokens)); const subs = [...new Set(f.agents.map((a) => a.subscription).filter((x): x is Id => !!x))].map((id) => byId(s.subscriptions, id)!).filter(Boolean);
  return <Widget title={t('center.spend.usage')} to="/usage">
    <div class="cc-split">
      <Figure name={t('center.figures.tokens_used')} value={tokens(total)} />
      <Spark data={f.spend} label={t('center.spend.tokens_on_each_of_the_last', { day_name: dayName(now) })} />
    </div>
    <ul class="cc-limits" aria-label={t('center.spend.used_of_each_subscription_s_limit')}>
      {subs.length > 0 && <li class="k">{t('center.spend.limit_used')}</li>}
      {subs.map((x) => <li key={x.id}>
        <span class="truncate">{subLabel(s, x.id)}</span>
        {x.usage ? <span class="meter"><span class="progress"><i class={x.usage.pct >= USAGE_WARN_PERCENT ? 'warn' : undefined} style={{ width: x.usage.pct + '%' }} /></span><span class={cx('num', x.usage.pct >= USAGE_WARN_PERCENT && 'warn-text')}>{x.usage.pct}%</span></span> : <span class="muted">{t('center.spend.signed_out')}</span>}
      </li>)}
    </ul>
  </Widget>;
}
function Recent({ s, p, now }: PW) {
  const commits = ((s.worktrees || []) as Worktree[]).filter((w) => w.project === p.id).flatMap((w) => w.commits.map((c) => ({ c, w }))).sort((a, b) => b.c.ts - a.c.ts)
    .filter((x, i, all) => all.findIndex((y) => y.c.subject === x.c.subject) === i).slice(0, 5);
  return <Widget title={t('center.recent.latest_commits')} to={`/p/${p.id}/git`} wide>
    {commits.length === 0 ? <None>{t('center.recent.no_commits')}</None> : <ul class="cc-rows">
      {commits.map(({ c, w }) => <li key={c.hash}>
        <a class="cc-row commit" href={href(`/p/${p.id}/git`)} onClick={() => showCommit(s, p, c.hash)}>
          <Icon name={/^Merge/.test(c.subject) ? 'git-merge' : 'git-commit-horizontal'} size={14} class="faint" />
          <span class="what truncate">{c.subject}</span>
          <span class="kind mono truncate">{w.branch.split('/').pop()}</span>
          <span class="age num">{ago(c.ts, now)}</span>
        </a>
      </li>)}
    </ul>}
  </Widget>;
}

// ---- a project's command center --------------------------------------------------------
// The owner chose the grid on 2026-11-24, out of three layouts. The order below is the order
// on the grid. A wide widget takes two columns.
const PROJECT_WIDGETS: { id: string; name: string }[] = [
  { id: 'needs', name: t('center.figures.open_requests') }, { id: 'phase', name: t('center.figures.progress') }, { id: 'working', name: t('center.figures.active_agents') }, { id: 'checks', name: t('center.figures.checks') },
  { id: 'sprints', name: t('center.figures.active_sprints') }, { id: 'tasks', name: t('center.figures.completed_tasks') }, { id: 'usage', name: t('center.figures.usage') }, { id: 'recent', name: t('center.figures.latest_commits') },
];
type Named = { id: string; name: string };
/** The four things the browser remembers about one command center. */
interface Keys { hidden: 'centerHidden' | 'repoCenterHidden'; order: 'centerOrder' | 'repoCenterOrder'; wide: 'centerWide' | 'repoCenterWide' }
const PROJECT_KEYS: Keys = { hidden: 'centerHidden', order: 'centerOrder', wide: 'centerWide' };
const REPO_KEYS: Keys = { hidden: 'repoCenterHidden', order: 'repoCenterOrder', wide: 'repoCenterWide' };
/** The owner's order, with any widget the owner has never placed at its usual place after it. */
const orderOf = (s: State, k: Keys, all: Named[]): string[] => { const saved = (s.prefs[k.order] || []).filter((id) => all.some((x) => x.id === id)); return [...saved, ...all.map((x) => x.id).filter((id) => !saved.includes(id))]; };
const setEdit = (on: boolean) => update((s) => { s.ui.ccEdit = on; });
// Keep disabled widgets in the saved order, even while arranging the others.
function offeredWidgets(all: Named[]): Named[] {
  if (all !== REAL_REPO_WIDGETS) return all;
  if (!checks.testsOffered()) all = all.filter(w => w.id !== 'health');
  if (!addonsOffered()) return all;
  const catalog = watchAddons();
  const plugin = catalog?.addons.find(a => a.id === 'studio-recommendations');
  if (catalog && (!plugin || plugin.installed?.effective === 'on')) return all;
  return all.filter(w => w.id !== 'recommendations');
}

/**
 * The menu of a command center: which widgets show, and the way into arranging them.
 * While the owner arranges, the menu gives way to one button that ends it.
 */
function WidgetMenu({ s, k, all: registered }: { s: State; k: Keys; all: Named[] }) {
  const all = offeredWidgets(registered);
  const hidden = s.prefs[k.hidden] || []; const changed = hidden.length > 0 || (s.prefs[k.order] || []).length > 0 || Object.keys(s.prefs[k.wide] || {}).length > 0;
  const visible = all.filter(w => !hidden.includes(w.id)).length;
  if (s.ui.ccEdit) return <button type="button" class="btn sm primary cc-menu" onClick={() => setEdit(false)}><Icon name="check" size={14} />{t('center.widget_menu.done')}</button>;
  return <Menu class="btn sm cc-menu" align="end" width={230} trigger={<><Icon name="sliders-horizontal" size={14} /><span class="cc-menu-k" data-space-waive="clipped-value">{t('center.widget_menu.widgets')}</span><span class="count">{visible}</span></>} items={[
    ...all.map((x) => ({ label: x.name, checked: !hidden.includes(x.id), onSelect: () => act.setPref(k.hidden, hidden.includes(x.id) ? hidden.filter((h) => h !== x.id) : [...hidden, x.id]) })),
    { sep: true },
    { label: t('center.widget_menu.arrange_widgets'), icon: 'chevrons-up-down', disabled: !visible, onSelect: () => setEdit(true) },
    { label: t('center.widget_menu.reset_layout'), icon: 'rotate-ccw', disabled: !changed, onSelect: () => { act.setPref(k.hidden, []); act.setPref(k.order, []); act.setPref(k.wide, {}); } },
  ]} />;
}
/** The menus stand at the end of the row of views, so the grid starts at the top of the pane. */
export const ProjectWidgets = ({ s }: { s: State }) => <WidgetMenu s={s} k={PROJECT_KEYS} all={PROJECT_WIDGETS} />;
export const RepoWidgets = ({ s }: { s: State }) => <WidgetMenu s={s} k={REPO_KEYS} all={s.server.repositoryMode && s.server.agentMode ? REAL_REPO_WIDGETS : REPO_WIDGETS} />;
/**
 * The grid of one command center. It puts the widgets in the owner's order, leaves out the hidden
 * ones, and tells each widget its place. Arranging ends when the owner leaves the command center.
 */
function Grid({ s, k, all, parts }: { s: State; k: Keys; all: Named[]; parts: Record<string, ComponentChildren> }) {
  useEffect(() => () => setEdit(false), []);
  const hidden = s.prefs[k.hidden] || []; const order = orderOf(s, k, all); const wide = s.prefs[k.wide] || {};
  const available = offeredWidgets(all);
  const shown = order.filter((id) => !hidden.includes(id) && available.some(w => w.id === id));
  const move = (id: string, by: number) => { const at = shown.indexOf(id); const other = shown[at + by]; if (!other) return; const next = [...order]; const a = next.indexOf(id), b = next.indexOf(other); next[a] = other; next[b] = id; act.setPref(k.order, next); };
  return <div class={cx('cc', s.ui.ccEdit && 'arranging')} data-main>
    <div class="cc-grid">
      {shown.map((id, i) => <SlotOf.Provider key={id} value={{ edit: !!s.ui.ccEdit, wide: wide[id], first: i === 0, last: i === shown.length - 1, move: (by) => move(id, by), size: (w) => act.setPref(k.wide, { ...wide, [id]: w }), hide: () => act.setPref(k.hidden, [...hidden, id]) }}>{parts[id]}</SlotOf.Provider>)}
    </div>
    {shown.length === 0 && <p class="cc-none muted" data-empty>{t('center.grid.no_widgets_shown')}</p>}
  </div>;
}

export function ProjectCenter({ s, project: p }: { s: State; project: Project }) {
  return s.server.agentMode ? <WorkerCenter s={s} project={p} /> : <SampleProjectCenter s={s} project={p} />;
}

// ---- a project's command center on a server ----------------------------------------------
// The owner chose on 2026-12-19 that this command center stands on Home's grid: "Edit" at the top right arranges the
// widgets by dragging, sizes them and adds or removes them through the Widgets panel. The usual layout opens with four
// small figures, and a figure made Medium or Large lists what it counts. The panel also offers the widgets of Home
// that add-ons bring, limited to the project's repository. The layout is saved in this browser.
const PROJECT_LAYOUT: Placement[] = [
  { widget: 'working', size: 'S' }, { widget: 'requests', size: 'S' }, { widget: 'tasks', size: 'S' }, { widget: 'usage', size: 'S' },
  { widget: 'progress', size: 'M', columns: 4 }, { widget: 'acceptance', size: 'M', columns: 8 },
  { widget: 'sprints', size: 'M', columns: 8 }, { widget: 'checks', size: 'S', columns: 4 },
  { widget: 'commits', size: 'L' }, { widget: 'workers', size: 'L' },
];
/** One widget a project's command center can place. */
interface ProjectEntry {
  key: string; name: string; sizes: Size[]; available: boolean; from: string;
  to?: string | undefined; count?: number | undefined; countTone?: string | undefined; end?: ComponentChildren;
  /** A small one shows its count as its figure, so the head leaves it out. */
  figure?: boolean;
  body: (size: Size) => ComponentChildren;
}
const STUDIO = (): string => addonByline(true);

/** The project's agents at work, the latest output first. A small one names the first; a larger one lists them. */
function WorkingBody({ s, project, size, now }: { s: State; project: Project; size: Size; now: number }) {
  const activity = projectActivity(s).projects.get(project.id);
  const active = [...activity?.active ?? []].sort((a, b) => (b.lastOutputAt ?? b.startedAt) - (a.lastOutputAt ?? a.startedAt));
  const output = (agent: Agent) => { const at = agent.lastOutputAt;
    return <span class="age num" title={at ? new Date(at).toLocaleString() : undefined}>{!at ? t('center.projects.awaiting_output')
      : now - at < 60_000 ? t('center.working_now.now') : ago(at, now)}</span>; };
  const warn = activity && (activity.offline || activity.stalled) && <p class="warn-text cc-small">
    {activity.offline ? (s.conn.status === 'reconnecting' ? t('live.startup.connection_word.reconnecting') : t('center.checkouts.offline')) : t('center.projects.stalled')}</p>;
  if (size === 'S') {
    const first = active[0]; const title = first && currentAssignment(s, first)?.title;
    return <>
      <div class="cc-fig"><span class="v"><b class="num">{active.length}</b><span class="u">{t('center.working_now.of_all', { all: agentsOfProject(s, project.id).length })}</span></span></div>
      {first ? <p class="cc-now"><a class="link" href={href(routeForAgent(s, first))}>{first.name}</a>{title && <span class="truncate" title={title}>{title}</span>}</p>
        : <None>{t('center.working.no_active_agents')}</None>}
      {first && <p class="muted cc-small">{first.lastOutputAt ? now - first.lastOutputAt < 60_000 ? t('center.projects.output_now') : t('center.projects.last_output', { age: ago(first.lastOutputAt, now) }) : t('center.projects.awaiting_output')}</p>}
      {warn}
    </>;
  }
  return <>
    {active.length === 0 ? <None>{t('center.working.no_active_agents')}</None> : <ul class="cc-rows cc-scroll">
      {active.map((agent) => { const title = currentAssignment(s, agent)?.title;
        return <li key={agent.id}><a class="cc-row agent" href={href(routeForAgent(s, agent))}>
          <i class={cx('dot', agent.state === 'working' ? 'working pulse' : 'starting')} />
          <span class="who truncate">{agentLabel(s, agent, { withTeam: true })}</span>
          <span class="what truncate" title={title}>{title ?? agent.activity}</span>
          {output(agent)}
        </a></li>; })}
    </ul>}
    {warn}
  </>;
}
/** What the project's agents wait for, besides work: idle and waiting workers. */
function restOf(s: State, workers: Agent[]): string {
  const waiting = workers.filter((w) => agentWaitWord(s, w)).length;
  const idle = workers.filter((w) => w.state === 'idle' && !agentWaitWord(s, w)).length;
  return waiting && idle ? t('center.working.waiting_and_idle', { waiting, idle })
    : waiting ? t('center.working.waiting', { waiting }) : idle ? t('center.working.idle', { idle }) : '';
}

function RequestsBody({ s, project, reqs, size, now }: { s: State; project: Project; reqs: Request[]; size: Size; now: number }) {
  if (size !== 'S') return reqs.length === 0 ? <None>{t('center.needs_you.nothing_waits_for_you')}</None> : <RequestRows s={s} p={project} reqs={reqs} now={now} />;
  const first = reqs[0];
  return <>
    <div class="cc-fig"><span class="v"><b class="num">{reqs.length}</b></span></div>
    {first ? <p class="cc-now"><WorkLabel title={requestLabel(first)} to={routeForRequest(s, first)} /></p>
      : <None>{t('center.needs_you.nothing_waits_for_you')}</None>}
    {first && <p class="muted cc-small">{(first.proposalNumber !== undefined || first.importRetry) ? t('chats.waiting') : ago(first.createdAt, now)}</p>}
  </>;
}

// The project's phase, its active sprints and its finished tasks, from the server's stage, sprints and tasks.
function ProgressBody({ p, now }: { p: Project; now: number }) {
  const stage = work.projectStage(p.id); const phases = work.phasesOf(p.id, PhaseScope.PROJECT);
  const cur = phases.findIndex((x) => x.id === stage?.phaseId); const name = stage ? work.phaseName(p.id, stage.phaseId) : '';
  const sprints = work.sprintsOfProject(p.id); const done = sprints.filter((sp) => sp.lane === SprintLane.DONE).length;
  const { holds, count, pending } = work.statementProgress(p.id);
  const entered = stage?.phaseEnteredAt ? timestampMs(stage.phaseEnteredAt) : undefined;
  return <>
    <ol class="cc-phase" style={{ gridTemplateColumns: `repeat(${Math.max(1, phases.length)}, minmax(0, 1fr))` }} aria-label={name}>
      {phases.map((x, i) => <li key={x.id} class={i < cur ? 'done' : i === cur ? 'now' : undefined} data-tip={x.name} data-tip-side="top" />)}
    </ol>
    <p class="cc-line"><b>{name}</b>{entered != null && <span class="muted">{t('board.center.entered_ago', { ago: ago(entered, now) })}</span>}</p>
    <dl class="cc-pairs">
      <dt>{t('center.phase.sprints')}</dt><dd>{sprints.length ? t('board.status.sprints_done', { done, count: sprints.length }) : <span class="muted">{t('center.phase.none')}</span>}</dd>
      <dt>{t('center.phase.end_result')}</dt><dd>
        {count > 0 && <a class="link" href={href(`/p/${p.id}/end-result`)}>{t('board.status.statements_hold', { holds, count })}</a>}
        {!count && !pending && <span class="muted">{t('center.phase.not_written')}</span>}
        {pending > 0 && <div><a class="link" href={href(`/p/${p.id}/end-result`)}>{t('board.end_result.pending', { count: pending })}</a></div>}
      </dd>
    </dl>
  </>;
}
const activeSprints = (p: Project) => work.sprintsOfProject(p.id).filter((sp) => sp.lane === SprintLane.IN_PROGRESS || sp.lane === SprintLane.REVIEW);
function SprintsBody({ p }: { p: Project }) {
  const list = activeSprints(p);
  return list.length === 0 ? <None>{t('center.sprints.no_active_sprints')}</None> : <ul class="cc-rows">
    {list.map((sp) => { const c = work.sprintCounts(sp.id); const d = c?.done ?? 0; const all = c?.total ?? 0;
      return <li key={sp.id}>
        <a class="cc-row sprint" href={href(`/p/${p.id}/sprint/${sp.id}`)}>
          <span class="tag">{sp.label}</span>
          <span class="what"><WorkLabel title={sp.name} /></span>
          <span class="kind truncate">{work.phaseName(p.id, sp.phaseId)}</span>
          <span class="meter"><span class="progress"><i style={{ width: (all ? d / all * 100 : 0) + '%' }} /></span><span class="num">{d}/{all}</span></span>
        </a>
      </li>; })}
  </ul>;
}
function TasksBody({ p, size, now }: { p: Project; size: Size; now: number }) {
  const today = new Date(now); today.setHours(0, 0, 0, 0);
  const daily = Array(14).fill(0) as number[];
  for (const task of work.tasksOfProject(p.id)) {
    const at = work.finishedAt(task); if (at == null) continue;
    const back = at >= today.getTime() ? 0 : Math.ceil((today.getTime() - at) / DAY);
    if (back >= 0 && back < 14) daily[13 - back]! += 1;
  }
  const week = sum(daily.slice(7)); const before = sum(daily.slice(0, 7));
  return <>
    <Figure name={t('center.figures.last_7_days')} value={week} was={week - before} />
    {size !== 'S' && <Bars data={daily} labels={lastDays(now, 14)} from={7} last={t('center.figures.today')} unit="task" label={t('center.throughput.tasks_completed_on_each_of_the')} />}
  </>;
}

function ChecksBody({ project, now }: { project: Project; now: number }) {
  const { runs, ready } = actions.useActionRuns(captureSession(), { projectId: project.id });
  const base = `/p/${project.id}/actions`;
  return <ul class="cc-rows" aria-busy={!ready}>
    {[actions.ActionRole.CHECK, actions.ActionRole.FULL_RUN].map((role) => {
      const run = actions.newestOf(runs, role, project.branch);
      const tone = run && actions.tone(run.state);
      const dot = tone === 'fail' ? 'failed' : tone === 'pass' ? 'working' : tone === 'run' || tone === 'queued' ? 'waiting' : 'idle';
      const tests = run?.tests;
      const to = run ? base + '?' + new URLSearchParams({ action: actions.slugOf(run.path), run: run.id }) : base;
      const count = tests && (tests.failed
        ? t('center.checks.count_failures_of_fmt', { count: tests.failed, fmt: fmt(tests.passed + tests.failed) })
        : t('center.checks.fmt_passed', { fmt: fmt(tests.passed) }));
      return <li key={role}><a class="cc-row check" href={href(to)}>
        <i class={cx('dot', dot)} />
        <span class="who">{t(role === actions.ActionRole.CHECK ? 'action_runs.role.check' : 'action_runs.role.full_run')}</span>
        <span class={cx('what truncate', tone === 'fail' && 'error-text')}>{run
          ? [actions.stateWord(run.state, run.tests), count].filter(Boolean).join(' · ')
          : t(ready ? 'center.checks.no_run' : 'app.app.loading')}</span>
        {run && <span class="age num">{t('center.checks.ago', { ago: ago(actions.createdMs(run), now) })}</span>}
      </a></li>;
    })}
  </ul>;
}

function UsageBody({ project, now }: { project: Project; now: number }) {
  const scope = captureSession();
  const { from, until } = periodBounds('month', now);
  const [read, setRead] = useState<{ tokens?: bigint; error?: string }>({});
  useEffect(() => {
    if (!scope) return;
    let current = true;
    setRead({});
    void readUsage(scope, {
      from, until, groupBy: UsageDimension.UNSPECIFIED,
      filters: [{ dimension: UsageDimension.PROJECT, key: project.id }], pageSize: 0, pageToken: '',
    }).then(
      (reply) => { if (current && scope.isCurrent()) setRead({ tokens: reply.parentTotal?.tokens ?? 0n }); },
      (error) => { if (current && scope.isCurrent()) setRead({ error: reason(error) }); },
    );
    return () => { current = false; };
  }, [scope, project.id, from, until]);
  return read.tokens !== undefined ? <Figure name={t('center.spend.tokens_used')} value={formatTokens(read.tokens)} />
    : read.error ? <p class="cc-none error-text" role="alert">{read.error}</p>
    : <p class="cc-none muted" role="status">{t('app.app.loading')}</p>;
}

function CommitsBody({ project, now }: { project: Project; now: number }) {
  const place = co.placeView({ projectId: project.id });
  const checkout = place.checkouts.find((c) => c.kind === co.CheckoutKind.PROJECT);
  const key = co.refKey(checkout?.ref);
  const view = key ? co.checkoutView(key) : undefined;
  useEffect(() => { if (key) void co.loadHistory(key); }, [key]);
  const base = `/p/${project.id}`;
  const commits = view?.commits.slice(0, 5) ?? [];
  const error = place.error || view?.historyError;
  return <>
    {error && <p class="cc-none error-text" role="alert">{error}</p>}
    {commits.length ? <ul class="cc-rows">
      {commits.map((commit) => <li key={commit.hash}>
        <a class="cc-row commit" href={href(co.commitPath(base, key, commit.hash))}>
          <Icon name={commit.parents.length > 1 ? 'git-merge' : 'git-commit-horizontal'} size={14} class="faint" />
          <span class="what truncate">{commit.subject}</span>
          <span class="kind mono truncate">{checkout?.branch?.split('/').pop()}</span>
          <span class="age num">{ago(co.commitTime(commit), now)}</span>
        </a>
      </li>)}
    </ul> : !error && (place.loaded && (!key || view?.historyLoaded)
      ? <None>{t('center.recent.no_commits')}</None>
      : <p class="cc-none muted" role="status">{t('app.app.loading')}</p>)}
  </>;
}

function ActivitySummary({ s, activity, now }: { s: State; activity: Activity; now: number }) {
  const { active, offline, stalled } = activity;
  const recent = [...active].sort((a, b) => (b.lastOutputAt ?? b.startedAt) - (a.lastOutputAt ?? a.startedAt));
  return <div class="cc-activity">
    {recent.slice(0, 3).map((agent, index) => {
      const title = currentAssignment(s, agent)?.title;
      const at = agent.lastOutputAt;
      return <div class="cc-agent-activity" key={agent.id}>
        <i class={cx('dot', agent.state === 'working' ? 'working pulse' : 'starting')} />
        {index === 0 && <span>{activityLabel(active)}</span>}
        <a class="link" href={href(routeForAgent(s, agent))}>{agent.name}</a>
        {title && <span class="subject" title={title}>{title}</span>}
        <span class="muted" title={at ? new Date(at).toLocaleString() : undefined}>{!at ? t('center.projects.awaiting_output')
          : now - at < 60_000 ? t('center.projects.output_now') : t('center.projects.last_output', { age: ago(at, now) })}</span>
      </div>;
    })}
    {recent.length > 3 && <a class="link" href={href(`/p/${recent[0]!.project}/agents`)}>{t('center.working.active_agents')}</a>}
    {offline && <span class="warn-text">{s.conn.status === 'reconnecting' ? t('live.startup.connection_word.reconnecting') : t('center.checkouts.offline')}</span>}
    {stalled && <span class="warn-text">{t('center.projects.stalled')}</span>}
  </div>;
}

/** The order of the workers: who works, who waits for the owner, who starts, who is idle, then the rest. */
function workerRank(s: State, worker: Agent): number {
  if (worker.state === 'working') return 0;
  if (agentWaitWord(s, worker)) return 1;
  return ({ starting: 2, idle: 3, stopping: 4 } as Record<string, number>)[worker.state] ?? 5;
}
/**
 * Every worker of the project, one line each, on a list with a ceiling: the rows scroll inside the widget, and the
 * ones at work come first. A Large widget also names each branch.
 */
function WorkersBody({ s, project, workers, size }: { s: State; project: Project; workers: DisplayWorker[]; size: Size }) {
  if (workers.length === 0) return <None>{t('center.workers.no_workers')}</None>;
  const ranked = workers.map((worker, i) => ({ worker, i, rank: workerRank(s, worker) }))
    .sort((a, b) => a.rank - b.rank || a.i - b.i).map((x) => x.worker);
  const active = ranked.filter((w) => workerRank(s, w) < 5).length;
  const row = (worker: DisplayWorker) => { const wait = agentWaitWord(s, worker);
    return <li key={worker.id}>
      <a class="cc-row worker" href={href(routeForAgent(s, worker))} title={worker.name}>
        <Avatar agent={worker} size="sm" status={false} />
        <strong class="truncate">{worker.name}</strong>
      </a>
      <span class="what"><AssignmentLabel s={s} agent={worker} /></span>
      <span class="kind truncate"><span>{roleLabel(worker)}</span> · <span title={agentRunsLine(s, worker)}>{harnessName(worker.harness)}</span></span>
      {size === 'L' && <span class="branch mono truncate" title={worker.branch || undefined}>{worker.branch || '—'}</span>}
      <span class={cx('state', worker.state === 'failed' ? 'error-text' : wait ? 'warn-text' : worker.state !== 'working' && 'muted')}>
        {worker.state === 'working' && <i class="dot working" />}{wait ?? workerStateWord(worker)}
      </span>
    </li>; };
  return <>
    <div class={cx('cc-workers-scroll', size)} tabindex={0} role="region" aria-label={t('center.workers.list', { count: workers.length })}>
      <ul class="cc-rows cc-workers">
        {active > 0 && <li class="cc-group">{t('center.workers.active_group', { count: active })}</li>}
        {ranked.slice(0, active).map(row)}
        {active < ranked.length && <li class="cc-group">{t('center.workers.ended_group', { count: ranked.length - active })}</li>}
        {ranked.slice(active).map(row)}
      </ul>
    </div>
    <a class="cc-more link" href={href(`/p/${project.id}/agents`)}>{t('center.workers.all_in_agents')}<Icon name="chevron-right" size={13} /></a>
  </>;
}

function WorkerCenter({ s, project }: { s: State; project: Project }) {
  const workers = projectWorkers(s, project); const now = useNow();
  const offered = work.workOffered();
  work.useStage(s, project.id);
  work.useBoard(s, offered ? { projectId: project.id } : null);
  const [editing, setEditing] = useState(false);
  const [panel, setPanel] = useState(false);
  const home = commandCentersOffered() ? watchCommandCenters() : undefined;
  const reqs = ownerDecisions(s, project.id);
  const activity = projectActivity(s).projects.get(project.id);
  const scope = { repositoryIds: [project.repo], kinds: [] };
  const studio = STUDIO();
  const entries: ProjectEntry[] = [
    { key: 'working', name: t('center.working_now.title'), sizes: ['S', 'M', 'L'], available: true, from: studio, to: `/p/${project.id}/agents`,
      count: activity?.active.length || undefined, countTone: '', end: restOf(s, workers), figure: true,
      body: (size) => <WorkingBody s={s} project={project} size={size} now={now} /> },
    { key: 'requests', name: t('center.needs_you.open_requests'), sizes: ['S', 'M', 'L'], available: true, from: studio, to: `/p/${project.id}/questions`,
      count: reqs.length || undefined, figure: true, body: (size) => <RequestsBody s={s} project={project} reqs={reqs} size={size} now={now} /> },
    { key: 'tasks', name: t('center.throughput.completed_tasks'), sizes: ['S', 'M'], available: offered, from: studio,
      body: (size) => <TasksBody p={project} size={size} now={now} /> },
    { key: 'usage', name: t('center.spend.usage'), sizes: ['S', 'M'], available: usageOffered(), from: studio, to: '/usage',
      body: () => <UsageBody key={project.id} project={project} now={now} /> },
    { key: 'progress', name: t('center.phase.progress'), sizes: ['S', 'M', 'L'], available: offered, from: studio, to: `/p/${project.id}/status`,
      body: () => <ProgressBody p={project} now={now} /> },
    { key: 'acceptance', name: t('acceptance.title'), sizes: ['M', 'L'], available: offered, from: studio,
      body: () => <ProjectAcceptance key={project.id} s={s} projectId={project.id} /> },
    { key: 'sprints', name: t('center.sprints.active_sprints'), sizes: ['M', 'L'], available: offered, from: studio, to: `/p/${project.id}/board`,
      count: (offered && activeSprints(project).length) || undefined, countTone: '', body: () => <SprintsBody p={project} /> },
    { key: 'checks', name: t('center.checks.checks'), sizes: ['S', 'M', 'L'], available: actions.actionsOffered(), from: studio, to: `/p/${project.id}/actions`,
      body: () => <ChecksBody project={project} now={now} /> },
    { key: 'commits', name: t('center.recent.recent_commits'), sizes: ['M', 'L'], available: co.filesOffered() && co.gitOffered(), from: studio, to: `/p/${project.id}/git`,
      body: () => <CommitsBody key={project.id} project={project} now={now} /> },
    { key: 'workers', name: t('center.workers.workers'), sizes: ['M', 'L'], available: true, from: studio, count: workers.length || undefined, countTone: '',
      body: (size) => <WorkersBody s={s} project={project} workers={workers} size={size} /> },
    // The widgets add-ons bring to Home, over this project's repository. Home's own list of requests stays on Home.
    ...(home?.widgets ?? []).filter((w) => w.key !== 'studio/needs-attention').map((w): ProjectEntry => ({
      key: w.key, name: w.name, sizes: offeredSizes(w.sizes), available: w.available, from: w.from,
      body: (size) => <WidgetBody s={s} scope={scope} entry={w} size={size} />,
    })),
  ];
  const registry = new Map(entries.map((e) => [e.key, e]));
  const placements = s.prefs.projectCenter ?? PROJECT_LAYOUT;
  const shown = (p: Placement) => !!registry.get(p.widget)?.available;
  const visible = placements.filter(shown);
  const save = (next: Placement[]) => act.setPref('projectCenter', next);
  const sizeOf = (p: Placement, e: ProjectEntry): Size => nearestSize(isSize(p.size) ? p.size : 'M', e.sizes);
  const tiles: Tile[] = visible.map((p) => { const e = registry.get(p.widget)!; const size = sizeOf(p, e);
    return { key: e.key, name: e.name, size, columns: p.columns || 0, height: p.height || 0, sizes: e.sizes,
      count: size === 'S' && e.figure ? undefined : e.count, countTone: e.countTone, to: e.to, end: e.end, body: e.body(size) }; });
  const panelEntry = (e: ProjectEntry, off = false): PanelEntry => ({ key: e.key, name: e.name, sizes: e.sizes, size: e.sizes[0]!, available: e.available,
    from: e.from, addonId: undefined, view: undefined, sample: undefined, off });
  // A widget this server does not offer stays in the saved layout and out of the panel, so it returns when it is offered.
  const placed = placements.map((p) => registry.get(p.widget)).filter((e): e is ProjectEntry => !!e?.available).map((e) => panelEntry(e));
  const more = entries.filter((e) => e.available && !placements.some((p) => p.widget === e.key)).map((e) => panelEntry(e));
  const done = () => { setEditing(false); setPanel(false); };
  return <div class="cc pc" data-main>
    <div class="pc-bar">
      {editing ? <>
        <button type="button" class="btn sm" aria-expanded={panel} onClick={() => setPanel(!panel)}><Icon name="plus" size={14} />{t('center.edit.add_widget')}</button>
        <button type="button" class="btn sm ghost" disabled={!s.prefs.projectCenter} onClick={() => act.setPref('projectCenter', null)}><Icon name="rotate-ccw" size={14} />{t('center.widget_menu.reset_layout')}</button>
        <button type="button" class="btn sm primary" onClick={done}><Icon name="check" size={14} />{t('center.widget_menu.done')}</button>
      </> : <button type="button" class="btn sm" onClick={() => setEditing(true)}><Icon name="pencil" size={14} />{t('center.edit.edit')}</button>}
    </div>
    <div class={cx('hc', panel && 'open')}>
      <div class="hc-body">
        {tiles.length ? <WidgetGrid tiles={tiles} editing={editing}
          onOrder={(keys) => { const byKey = new Map(visible.map((p) => [p.widget, p])); save(mergeShown(placements, shown, keys.map((k) => byKey.get(k)!).filter(Boolean))); }}
          onSize={(widget, size, columns = 0, height = 0) => save(placements.map((p) => (p.widget === widget ? { ...p, size, columns, height } : p)))}
          onRemove={(widget) => save(placements.filter((p) => p.widget !== widget))} />
          : <p class="cc-none muted" data-empty>{t('center.grid.no_widgets_shown')}</p>}
      </div>
      {panel && <WidgetsPanel center={project.name} busy={false} placed={placed} more={more}
        onAdd={(entry) => save([...placements, { widget: entry.key, size: registry.get(entry.key)?.sizes.includes('M') ? 'M' : entry.sizes[0]! }])}
        onRemove={(widget) => save(placements.filter((p) => p.widget !== widget))} onClose={() => setPanel(false)} />}
    </div>
  </div>;
}

function SampleProjectCenter({ s, project: p }: { s: State; project: Project }) {
  const now = useNow(); const f = facts(s, p, now); const w: PW = { s, p, f, now };
  return <Grid s={s} k={PROJECT_KEYS} all={PROJECT_WIDGETS} parts={{
    needs: <NeedsYou {...w} />, phase: <Phase {...w} />, working: <Working {...w} />, checks: <Checks {...w} />,
    sprints: <Sprints {...w} />, tasks: <Throughput {...w} />, usage: <Spend {...w} />, recent: <Recent {...w} />,
  }} />;
}

// ---- what a repository's widgets read ---------------------------------------------------
function repoFacts(s: State, r: Repo, now: number) {
  const projects = s.projects.filter((p) => p.repo === r.id && !p.archived);
  const rows = projects.map((p) => { const f = facts(s, p, now); return { p, f, st: projectStatus(s, p) }; });
  const base = ((s.worktrees || []) as Worktree[]).find((w) => w.repo === r.id && w.kind === 'base');
  const weekly = projects.length ? series('merged:' + r.id, 12, 0, 5) : Array(12).fill(0) as number[];
  const runs = series('runs:' + r.id, 12, 3, 9); const failed = runs.map((v, i) => (i % 5 === 3 ? 1 : 0));
  const reqs = answerableRequests(s).filter((q) => projects.some((p) => p.id === q.project));
  // Open questions of Define wait for the owner too. The sidebar and the Projects table count them.
  const defs = projects.map((p) => ({ p, n: defineQuestions(s, p.id) })).filter((x) => x.n > 0);
  const agent = r.agent ? byId(s.agents, r.agent) : undefined;
  return { rows, base, weekly, runs, failed, reqs, defs, agent };
}
type RepoFacts = ReturnType<typeof repoFacts>;
interface RW { s: State; r: Repo; f: RepoFacts; now: number }

// `real` holds the projects of a real repository. They show as a plain list of names, each a link to its End result.
function Projects({ r, rows = [], real }: { r: Repo; rows?: RepoFacts['rows']; real?: Project[] }) {
  const n = real ? real.length : rows.length;
  return <Widget title={t('center.projects.projects')} n={n} wide end={<button type="button" class="btn sm" onClick={() => act.openDialog({ type: 'new-project', repo: r.id })}><Icon name="plus" size={13} />{t('center.projects.new_project')}</button>}>
    {n === 0 ? <None>{t('center.projects.no_projects')}</None> : real ? <ul class="cc-rows">
      {real.map((p) => <li key={p.id}>
        {/* The link opens the End result itself, also on a phone where a project in Define first shows its conversation. */}
        <a class="cc-row" href={href(`/p/${p.id}/end-result`)} onClick={showView}><span class="what truncate">{p.name}</span></a>
      </li>)}
    </ul> : <table class="cc-table">
      <thead><tr><th>{t('center.projects.project')}</th><th>{t('center.projects.phase')}</th><th>{t('center.projects.sprints')}</th><th>{t('center.projects.activity')}</th></tr></thead>
      <tbody>
        {rows.map(({ p, f: pf, st }) => <tr key={p.id}>
          <td><a class="truncate" href={href(`/p/${p.id}/center`)} title={p.name}>{p.name}</a></td>
          <td class="muted">{PHASES[pf.cur]!.name}</td>
          <td>{pf.sps.length ? <span class="meter"><span class="progress"><i style={{ width: pf.done / pf.sps.length * 100 + '%' }} /></span><span class="num">{pf.done}/{pf.sps.length}</span></span> : <span class="muted">{t('center.projects.none')}</span>}</td>
          <td><span class="cc-now"><i class={cx('dot', st.tone === 'warn' ? 'waiting' : pf.lane('working').length ? 'working' : 'idle')} /><span class={cx('truncate', st.tone === 'warn' && 'warn-text')}>{st.tone === 'warn' ? st.word : pf.lane('working').length ? t('center.projects.working', { working: pf.lane('working').length }) : t('center.projects.idle')}</span></span></td>
        </tr>)}
      </tbody>
    </table>}
  </Widget>;
}
/** What the owner wants from the repository. The repository agent keeps it, and makes the projects. */
function Plan({ s, r }: { s: State; r: Repo }) {
  const plan = r.plan || []; const open = plan.filter((g) => g.state === 'open').length;
  // A long plan shows its first eight goals, so the widgets after it stay near.
  const [all, setAll] = useState(false); const shown = all ? plan : plan.slice(0, 8);
  return <Widget title={t('center.plan.plan')} wide end={open > 0 && <span class="muted">{t('center.plan.count_goals_without_a_project', { count: open })}</span>}>
    {plan.length === 0 ? <None>{t('center.plan.no_goals')}</None> : <ul class="cc-rows">
      {shown.map((g) => { const p = g.project ? byId(s.projects, g.project) : undefined;
        return <li key={g.id}>
          <div class={cx('cc-row goal', g.state)}>
            <Icon name={g.state === 'done' ? 'circle-check' : g.state === 'project' ? 'circle-dot' : 'circle'} size={14} class={g.state === 'done' ? 'success-text' : 'faint'} />
            <span class="what truncate">{g.title}</span>
            {g.state === 'open' ? <span class="kind truncate">{g.note || t('center.plan.no_project')}</span>
              // On a server the project of a line stays in view on a narrow widget, where the column of kinds is hidden.
              : p ? <a class={cx(!s.server.agentMode && 'kind', 'link truncate')} style={s.server.agentMode ? { flex: '0 1 auto', maxWidth: '38%', fontSize: 'var(--text-sm)' } : undefined}
                href={href(`/p/${p.id}/center`)}>{g.state === 'done' ? g.note || p.name : p.name}</a>
              : g.note && <span class="kind truncate" title={g.note}>{g.note}</span>}
          </div>
          {/* The new project carries the line, so the line shows the project once it exists. */}
          {g.state === 'open' && <button type="button" class="btn sm" onClick={() => act.openDialog({ type: 'new-project', repo: r.id, goal: g.title, planGoal: g.id })}>{t('center.plan.new_project')}</button>}
        </li>; })}
    </ul>}
    {plan.length > 8 && <button type="button" class="cc-more link" aria-expanded={all} onClick={() => setAll(!all)}>{all ? t('center.plan.show_the_first_8') : t('center.plan.show_all_plan_goals', { plan: plan.length })}</button>}
  </Widget>;
}
function Merged({ f, now }: RW) {
  const month = sum(f.weekly.slice(8)); const before = sum(f.weekly.slice(4, 8)); const weeks = lastWeeks(now, 12);
  return <Widget title={t('center.merged.sprints_merged')}>
    <Figure name={t('center.figures.last_4_weeks')} value={month} was={month - before} than={t('repositories.trends.the_4_weeks_before')} />
    <Bars data={f.weekly.slice(4)} labels={weeks.slice(4)} from={4} last={t('center.figures.this_week')} unit="sprint" label={t('center.merged.sprints_merged_into_the_base_branch')} />
  </Widget>;
}
function UsageBy({ r, f }: RW) {
  const rows = [...f.rows.map(({ p, f: pf }) => ({ name: p.name, to: `/p/${p.id}/center`, value: sum(pf.agents.map((a) => a.tokens)) })), ...(f.agent ? [{ name: t('center.figures.repository_agent'), to: `/r/${r.id}`, value: f.agent.tokens }] : [])]
    .sort((a, b) => b.value - a.value).map((x) => ({ ...x, text: tokens(x.value) }));
  return <Widget title={t('center.usage_by.usage_by_project')} to="/usage">
    <Figure name={t('center.figures.tokens_used')} value={tokens(sum(rows.map((x) => x.value)))} />
    <Shares rows={rows} unit={t('center.figures.tokens_of_each_project')} />
  </Widget>;
}
function Base({ s, r, f, now }: RW) {
  const b = f.base; const c = b?.commits[0];
  return <Widget title={t('center.base.base_branch')} to={`/r/${r.id}/git`}>
    <p class="cc-line"><b class="mono">{r.main}</b>{b && <span class="muted truncate">{machineOf(s, b.machine)?.name}</span>}</p>
    <dl class="cc-pairs">
      <dt>{t('center.base.last_commit')}</dt><dd class="truncate" title={c?.subject}>{c ? <>{t('center.base.subject_ago', { subject: c.subject, span: (children) => <span class="muted">{children}</span>, ago: ago(c.ts, now) })}</> : <span class="muted">{t('center.base.none')}</span>}</dd>
      <dt>{t('center.base.full_run')}</dt><dd>{t('center.base.i_passed_7_796_tests', { i: <i class="dot working" />, span: (children) => <span class="muted">{children}</span> })}</dd>
    </dl>
  </Widget>;
}
function NoRepoRequests({ name }: { name: string }) {
  return <None>{t('center.no_repo_requests.nothing_waits_for_you_in_name', { name })}</None>;
}
function RepoNeeds({ s, r, f, now }: RW) {
  const n = f.reqs.length + sum(f.defs.map((x) => x.n)); const rows = f.reqs.slice(0, 5); const defs = f.defs.slice(0, Math.max(1, 6 - rows.length));
  const more = f.reqs.length - rows.length + f.defs.length - defs.length;
  return <Widget title={t('center.repo_needs.open_requests')} n={n} tone="warn" wide>
    {n === 0 ? <NoRepoRequests name={r.name} /> : <ul class="cc-rows">
      {rows.map((q) => <li key={q.id}>
        <a class="cc-row" href={href(routeForRequest(s, q))}>
          <Avatar agent={agentOf(s, q.agent)} s={s} size="sm" status={false} />
          <span class="who truncate">{byId(s.projects, q.project)?.name}</span>
          <span class="what"><WorkLabel title={requestLabel(q)} /></span>
          <span class="kind">{KIND_LABEL[q.kind] || q.kind}</span>
          <span class="age num">{(q.proposalNumber !== undefined || q.importRetry) ? t('chats.waiting') : ago(q.createdAt, now)}</span>
        </a>
      </li>)}
      {defs.map(({ p, n: k }) => <li key={'define:' + p.id}>
        <a class="cc-row" href={href(`/p/${p.id}/end-result`)}>
          <Avatar agent={leadOf(s, p)} s={s} size="sm" status={false} />
          <span class="who truncate">{p.name}</span>
          <span class="what truncate">{t('center.repo_needs.count_questions_about_the_end_result', { count: k })}</span>
          <span class="kind">{t('center.repo_needs.define')}</span>
        </a>
      </li>)}
    </ul>}
    {more > 0 && <a class="cc-more link" href={href('/home')}>{t('center.repo_needs.more', { more })}</a>}
  </Widget>;
}
function Runs({ f, now }: RW) {
  const all = sum(f.runs); const bad = sum(f.failed);
  return <Widget title={t('center.runs.full_runs')}>
    <Figure name={t('center.figures.passed_last_12_weeks')} value={Math.round((all - bad) / Math.max(1, all) * 100)} unit="%" />
    <Bars data={f.runs} labels={lastWeeks(now, 12)} last={t('center.figures.this_week')} unit="run" label={t('center.runs.full_runs_of_the_base_branch')} />
  </Widget>;
}

function ServerFullRuns({ repositoryId }: { repositoryId: string }) {
  const scope = captureSession();
  const [read, setRead] = useState<{ weeks?: FullRunWeek[]; error?: string }>({});
  useEffect(() => {
    if (!scope) return;
    const controller = new AbortController();
    const signal = AbortSignal.any([controller.signal, scope.signal]);
    void scope.clients.actions.getRepositoryFullRunTrend({ repositoryId }, { signal }).then(
      (reply) => { if (!signal.aborted) setRead({ weeks: reply.weeks }); },
      (error) => {
        if (!signal.aborted && !expireSession(scope, error)) setRead({ error: reason(error) });
      },
    );
    return () => controller.abort();
  }, [repositoryId, scope]);
  const weeks = read.weeks ?? [];
  const all = sum(weeks.map((week) => week.finished));
  const passed = sum(weeks.map((week) => week.passed));
  const labels = weeks.map((week) => {
    const start = week.start ? new Date(timestampMs(week.start)) : undefined;
    const short = start?.toLocaleDateString('en-US', { day: 'numeric', month: 'short', timeZone: 'UTC' }) ?? '';
    return t('center.last_weeks.week_of_short', { short });
  });
  return <Widget title={t('center.runs.full_runs')}>
    {read.error ? <p class="cc-none error-text" role="alert">{read.error}</p>
      : !read.weeks ? <p class="cc-none muted" role="status">{t('app.app.loading')}</p>
      : !all ? <None>{t('center.runs.no_full_runs')}</None>
      : <>
        <Figure name={t('center.figures.passed_last_12_weeks')} value={Math.round(passed / all * 100)} unit="%" />
        <Bars data={weeks.map((week) => week.finished)} labels={labels} last={t('center.figures.this_week')} unit="run" label={t('center.runs.full_runs_of_projects')} />
      </>}
  </Widget>;
}
/** The repository's remote and the folders where it lives, and on a server that runs agents, the worktrees of its agents. */
function Checkouts({ s, r }: { s: State; r: Repo }) {
  const repositoryMode = s.server.repositoryMode;
  const folders = repositoryMode ? r.folderRecords ?? [] : Object.entries(r.folders).map(([clientId, resolvedPath]) => ({ id: clientId, clientId, resolvedPath }));
  // The main checkout is the folder of the repository's own project, which its agent holds.
  const agent = s.server.agentMode ? repositoryAgentOf(s, r.id) : undefined;
  const mainFolder = agent ? projectRecord(agent.project)?.folderId : undefined;
  const worktrees = s.server.agentMode ? worktreesOf(s, (a) => a === agent || s.projects.some((p) => p.id === a.project && p.repo === r.id)) : [];
  const origin = r.remote || <span class="muted">{repositoryMode && r.remoteOmitted ? '—' : t('center.checkouts.none')}</span>;
  const valueClass = cx('mono', !repositoryMode && 'truncate');
  return <Widget title={t('center.checkouts.checkouts')} to="/machines" wide>
    <dl class="cc-pairs" style={repositoryMode ? { gridTemplateColumns: 'fit-content(40%) minmax(0, 1fr)', overflowWrap: 'anywhere' } : undefined}>
      <dt>{t('center.checkouts.remote')}</dt><dd class={valueClass}>{origin}</dd>
      {folders.map(({ id, clientId, resolvedPath }) => {
        const mc = machineOf(s, clientId);
        return [
          <dt key={id}>{mc?.name || clientId}</dt>,
          <dd key={id + 'f'}><span class={valueClass}>{resolvedPath}</span>{!repositoryMode && mc && mc.status !== 'online' && <span class="muted"> · {mc.status === 'offline' ? t('center.checkouts.offline') : t('center.checkouts.pairing')}</span>}
            {id === mainFolder && <> <span class="tag">{t('repositories.page.main_checkout')}</span></>}</dd>,
        ];
      })}
      {worktrees.map(({ agent: a, place, project }) => [
        <dt key={a.id} class="truncate" title={`${a.name} · ${project}`}>{a.name}<span class="muted"> · {project}</span></dt>,
        <dd key={a.id + 'w'}><span class="mono">{place.worktreePath}</span>{place.branch && <span class="muted mono"> · {place.branch}</span>}</dd>,
      ])}
    </dl>
  </Widget>;
}

/** The agents of the server that work in a worktree, with the name of their project. */
function worktreesOf(s: State, keep: (agent: Agent) => boolean) {
  return s.agents.filter(keep).flatMap((agent) => {
    const place = placeOf(agent);
    if (!place.worktreePath) return [];
    const project = agent.role === 'repository-agent' ? byId(s.repos, String(agent.repo))?.name ?? '' : byId(s.projects, agent.project)?.name ?? '';
    return [{ agent, place, project, machine: machineOf(s, place.clientId)?.name || place.clientId }];
  }).sort((a, b) => a.machine.localeCompare(b.machine) || a.place.worktreePath!.localeCompare(b.place.worktreePath!));
}

/** Settings → Machines on a server that runs agents: the worktree of every agent, leads and workers, by machine. */
export function MachineWorktrees({ s }: { s: State }) {
  const rows = worktreesOf(s, () => true);
  return <div class="view-body"><div class="page">
    <section aria-label={t('repositories.page.worktrees')}>
      <div class="page-head"><h2 class="page-title">{t('repositories.page.worktrees')}</h2></div>
      {rows.length === 0 ? <p class="muted" data-empty>{t('repositories.page.no_worktrees')}</p> : <div class="table-wrap"><table class="table">
        <thead><tr>
          <th>{t('repositories.page.machine')}</th><th>{t('repositories.page.agent')}</th><th>{t('repositories.page.project')}</th>
          <th>{t('repositories.page.branch')}</th><th>{t('repositories.page.worktree')}</th>
        </tr></thead>
        <tbody>{rows.map(({ agent: a, place, project, machine }) => <tr key={a.id}>
          <td>{machine}</td>
          <td><a class="link" href={href(a.role === 'repository-agent' ? `/r/${String(a.repo)}` : routeForAgent(s, a))}>{a.name}</a></td>
          <td>{project}</td>
          <td class="mono" style={{ overflowWrap: 'anywhere' }}>{place.branch}</td>
          <td class="mono" style={{ overflowWrap: 'anywhere' }}>{place.worktreePath}</td>
        </tr>)}</tbody>
      </table></div>}
    </section>
  </div></div>;
}

// The order below is the order on the grid: what to open, what waits, the plan, then the numbers.
const REPO_WIDGETS: { id: string; name: string }[] = [
  { id: 'projects', name: t('center.figures.projects') }, { id: 'needs', name: t('center.figures.open_requests') }, { id: 'plan', name: t('center.figures.plan') }, { id: 'merged', name: t('center.figures.sprints_merged') },
  { id: 'runs', name: t('center.figures.full_runs') }, { id: 'usage', name: t('center.figures.usage_by_project') }, { id: 'base', name: t('center.figures.base_branch') }, { id: 'about', name: t('center.figures.checkouts') },
];

function SampleRepoCenter({ s, repo: r }: { s: State; repo: Repo }) {
  const now = useNow(); const f = repoFacts(s, r, now); const w: RW = { s, r, f, now };
  return <Grid s={s} k={REPO_KEYS} all={REPO_WIDGETS} parts={{
    projects: <Projects r={r} rows={f.rows} />, needs: <RepoNeeds {...w} />, plan: <Plan {...w} />, merged: <Merged {...w} />,
    runs: <Runs {...w} />, usage: <UsageBy {...w} />, base: <Base {...w} />, about: <Checkouts s={s} r={r} />,
  }} />;
}

// ---- a repository's command center on a server that runs agents ------------------------
const MERGE_WORDS: Partial<Record<ProjectMergeState, string>> = {
  [ProjectMergeState.WAITING_FOR_OWNER]: t('repositories.merge.waiting'),
  [ProjectMergeState.MERGING]: t('repositories.merge.merging'),
  [ProjectMergeState.MERGED]: t('repositories.merge.merged'),
  [ProjectMergeState.REFUSED]: t('repositories.merge.refused'),
  [ProjectMergeState.DECLINED]: t('repositories.merge.declined'),
};
const workProjects = (s: State, r: Repo) => s.projects.filter((p) => p.repo === r.id && !p.archived);

/** The work projects of the repository, with the activity of each team, its branch and its merge. */
function RealProjects({ s, r, now }: { s: State; r: Repo; now: number }) {
  const { projects } = projectActivity(s);
  const list = workProjects(s, r);
  return <Widget title={t('center.projects.projects')} n={list.length} wide end={<button type="button" class="btn sm" onClick={() => act.openDialog({ type: 'new-project', repo: r.id })}><Icon name="plus" size={13} />{t('center.projects.new_project')}</button>}>
    {list.length === 0 ? <None>{t('center.projects.no_projects')}</None> : <ul class="cc-rows">
      {list.map((p) => {
        const lead = s.agents.find((a) => a.id === p.lead); const merge = projectRecord(p.id)?.merge;
        const word = merge ? MERGE_WORDS[merge.state] : undefined;
        const activity = projects.get(p.id);
        const wait = lead && agentWaitWord(s, lead);
        const proposal = pendingProposals(s, p)[0];
        const retry = importRetries(s, p).length > 0;
        return <li class="cc-project" key={p.id}>
          <div class="cc-row">
            {/* The link opens the End result itself, also on a phone where a project first shows its conversation. */}
            <a class="what truncate" href={href(`/p/${p.id}/end-result`)} onClick={showView} title={p.name}>{p.name}</a>
            {p.branch && <span class="kind mono truncate" title={p.branch}>{p.branch}</span>}
            {(retry || proposal !== undefined) && <a class="tag warn-text" href={href(proposal === undefined ? `/p/${p.id}/end-result` : proposalRoute(p.id, proposal))} onClick={showView}>{t('chats.waiting')}</a>}
            {lead && ((!activity && proposal === undefined && !retry) || wait || lead.state === 'failed') && <span class={cx('tag', lead.state === 'failed' && 'error-text', wait && 'warn-text')}>{wait ?? workerStateWord(lead)}</span>}
            {word && <span class={cx('tag', merge?.state === ProjectMergeState.WAITING_FOR_OWNER && 'warn-text')}>{word}</span>}
          </div>
          {activity && <ActivitySummary s={s} activity={activity} now={now} />}
        </li>;
      })}
    </ul>}
  </Widget>;
}

const noteBytes = (text: string) => new TextEncoder().encode(text.trim()).length;

/** True when the owner can still decline the merge: it waits, or the owner approved it and it was refused afterwards. */
const declinable = (merge: ProjectMerge) => (merge.state === ProjectMergeState.WAITING_FOR_OWNER && !merge.approved) || (merge.state === ProjectMergeState.REFUSED && merge.approved);

/** A merge into the base branch that waits for the owner, with Approve and Decline. An approved merge that was refused offers only Decline. */
function WaitingMerge({ p, merge, now }: { p: Project; merge: ProjectMerge; now: number }) {
  const refused = merge.state === ProjectMergeState.REFUSED;
  const [declining, setDeclining] = useState(false); const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false); const [error, setError] = useState('');
  const send = async (call: (scope: NonNullable<ReturnType<typeof captureSession>>) => Promise<unknown>, done: string) => {
    const scope = captureSession();
    if (!scope || busy) return;
    setBusy(true); setError('');
    try {
      await call(scope);
      if (!scope.isCurrent()) return;
      setDeclining(false);
      act.toast(done);
    } catch (e) {
      if (scope.isCurrent()) setError(reason(e));
    } finally {
      setBusy(false);
    }
  };
  const approve = () => send((scope) => approveMerge(scope, p.id), t('repositories.page.merge_approved'));
  const decline = () => send((scope) => declineMerge(scope, p.id, note), t('repositories.page.merge_declined'));
  const long = noteBytes(note) > DECLINE_NOTE_BYTES; const field = 'decline-note-' + p.id;
  return <li style="flex-wrap:wrap;column-gap:var(--space-2);padding-block:var(--space-1)">
    <div class="cc-row">
      <Icon name="git-merge" size={14} class="faint" />
      <span class="who truncate" title={p.name}>{p.name}</span>
      <span class="what truncate" title={`${p.branch} → ${merge.target}`}>{t('repositories.page.merge_into', { target: merge.target })}</span>
      {refused && <span class="tag error-text">{t('repositories.merge.refused')}</span>}
      {merge.requestedAt && <span class="age num">{ago(timestampMs(merge.requestedAt), now)}</span>}
    </div>
    <span class="row" style="gap:var(--space-2)">
      {!refused && (merge.deliveryPending || merge.delivery?.method.case === 'github'
        ? <button type="button" class="btn sm primary" onClick={() => act.openDialog({
            type: 'server-merge-review', projectId: p.id, branch: p.branch ?? '', target: merge.target, commits: 0,
          })}>{t('git.integrate.open_merge_review')}</button>
        : <button type="button" class="btn sm primary" disabled={busy} aria-label={t('repositories.page.approve_the_merge_of', { name: p.name })} onClick={approve}>{t('repositories.page.approve')}</button>)}
      <button type="button" class="btn sm" disabled={busy} aria-expanded={declining} aria-label={t('repositories.page.decline_the_merge_of', { name: p.name })} onClick={() => setDeclining(!declining)}>{t('repositories.page.decline')}</button>
    </span>
    {declining && <form class="col" style="flex-basis:100%;gap:var(--space-2);padding-block:var(--space-2)" onSubmit={(e) => { e.preventDefault(); if (!long) void decline(); }}>
      <label class="label" for={field}>{t('repositories.page.note')}</label>
      <textarea id={field} class="textarea" rows={2} value={note} aria-invalid={long} onInput={(e) => setNote(e.currentTarget.value)} />
      <span class="row" style="gap:var(--space-2)">
        <button type="submit" class="btn sm danger" disabled={busy || long} aria-busy={busy}>{t('repositories.page.decline_merge')}</button>
        <button type="button" class="btn sm" disabled={busy} onClick={() => setDeclining(false)}>{t('repositories.page.cancel')}</button>
      </span>
    </form>}
    {error && <p class="error-text" role="alert" style="flex-basis:100%;margin:0;overflow-wrap:anywhere">{error}</p>}
  </li>;
}

/** What waits for the owner in the repository: merges into the base branch first, then the requests of its agents. */
function RealNeeds({ s, r, now }: { s: State; r: Repo; now: number }) {
  const projects = workProjects(s, r);
  const merges = projects.flatMap((p) => {
    const merge = projectRecord(p.id)?.merge;
    return merge && declinable(merge) ? [{ p, merge }] : [];
  });
  // The repository's own project is no project of the list, and the requests of its agents wait here too.
  const own = repositoryAgentOf(s, r.id)?.project;
  const reqs = ownerDecisions(s).filter((q) => q.project === own || projects.some((p) => p.id === q.project));
  const statementCounts = new Map<Id, number>();
  for (const q of reqs) {
    if (q.kind === 'question' && q.statement !== undefined) statementCounts.set(q.project, (statementCounts.get(q.project) ?? 0) + 1);
  }
  const n = merges.length + reqs.length;
  return <Widget title={t('center.repo_center.open_requests')} n={n} tone="warn" wide>
    {n === 0 ? <NoRepoRequests name={r.name} /> : <ul class="cc-rows">
      {merges.map(({ p, merge }) => <WaitingMerge key={p.id} p={p} merge={merge} now={now} />)}
      {projects.filter((p) => statementCounts.has(p.id)).map((p) => <li key={'result:' + p.id}>
        <a class="cc-row" href={href(`/p/${p.id}/end-result`)}>
          <Avatar agent={leadOf(s, p)} s={s} size="sm" status={false} />
          <span class="who truncate">{p.name}</span>
          <span class="what truncate">{t('center.repo_needs.count_questions_about_the_end_result', { count: statementCounts.get(p.id)! })}</span>
        </a>
      </li>)}
      {reqs.map((q) => <li key={q.id}>
        <a class="cc-row" href={href(routeForRequest(s, q))}>
          <Avatar agent={agentOf(s, q.agent)} s={s} size="sm" status={false} />
          <span class="who truncate">{byId(s.projects, q.project)?.name ?? agentOf(s, q.agent)?.name}</span>
          <span class="what"><WorkLabel title={requestLabel(q)} /></span>
          <span class="kind">{q.kind === 'question' && q.statement !== undefined ? t('mission.question.statement', { statement: q.statement }) : KIND_LABEL[q.kind] || q.kind}</span>
          <span class="age num">{(q.proposalNumber !== undefined || q.importRetry) ? t('chats.waiting') : ago(q.createdAt, now)}</span>
        </a>
      </li>)}
    </ul>}
  </Widget>;
}

type BaseRead = { phase: 'reading' } | { phase: 'read'; branch: BaseBranch } | { phase: 'refused'; text: string };

/** The latest commits of the base branch, as the machine of the main checkout reads them. */
function BaseActivity({ s, r, now }: { s: State; r: Repo; now: number }) {
  const agent = repositoryAgentOf(s, r.id); const [read, setRead] = useState<BaseRead>({ phase: 'reading' }); const [round, setRound] = useState(0);
  // Only a repository with an agent has a main checkout to read.
  useEffect(() => {
    const scope = captureSession();
    if (!agent || !scope) return undefined;
    const controller = new AbortController();
    setRead({ phase: 'reading' });
    readBaseBranch(scope, r.id, controller.signal).then(
      (branch) => { if (!controller.signal.aborted) setRead({ phase: 'read', branch }); },
      (e) => { if (!controller.signal.aborted) setRead({ phase: 'refused', text: reason(e) }); },
    );
    return () => controller.abort();
  }, [r.id, !!agent, round]);
  const again = <button type="button" class="icon-btn" disabled={!agent || read.phase === 'reading'} aria-label={t('repositories.page.read_the_base_branch_again')} data-tip={t('repositories.page.read_again')} onClick={() => setRound(round + 1)}><Icon name="refresh-cw" size={14} /></button>;
  return <Widget title={t('center.repo_center.base_branch')} wide end={again}>
    <p class="cc-line"><MainBranch r={r} /></p>
    {!agent ? <None>{t('repositories.page.no_main_checkout')}</None>
      : read.phase === 'reading' ? <p class="cc-none muted" aria-busy="true">{t('repositories.page.reading_the_base_branch')}</p>
      : read.phase === 'refused' ? <p class="cc-none error-text" role="alert" style="overflow-wrap:anywhere">{read.text}</p>
      : read.branch.branchMissing ? <None>{t('repositories.page.branch_missing', { branch: r.main })}</None>
      : read.branch.commits.length === 0 ? <None>{t('repositories.page.no_commits')}</None>
      : <ul class="cc-rows">{read.branch.commits.map((c) => <li key={c.commit}>
        <div class="cc-row commit">
          <Icon name={/^Merge/.test(c.subject) ? 'git-merge' : 'git-commit-horizontal'} size={14} class="faint" />
          <span class="what truncate" title={c.subject}>{c.subject}</span>
          <span class="kind truncate" title={`${c.author} · ${c.commit}`}>{c.author}</span>
          {c.at > 0 && <span class="age num">{ago(c.at, now)}</span>}
        </div>
      </li>)}</ul>}
  </Widget>;
}

// ---- the trends of a repository on a server that runs agents -----------------------------
// The weeks start on Monday in the browser's time zone. A trend shows the last 8 weeks, and its figure
// compares the last 4 weeks with the 4 weeks before them.
const TREND_WEEKS = 8;
function weekStarts(now: number, n: number): number[] {
  const monday = new Date(periodBounds('week', now).from);
  return Array.from({ length: n }, (_, i) => new Date(monday.getFullYear(), monday.getMonth(), monday.getDate() - (n - 1 - i) * 7).getTime());
}
/** How many of the times fall into each week. A time before the first week is left out, and a later time counts in the last week. */
function byWeek(times: number[], starts: number[]): number[] {
  const counts = starts.map(() => 0);
  for (const at of times) {
    let i = starts.length - 1;
    while (i >= 0 && at < starts[i]!) i--;
    if (i >= 0) counts[i]! += 1;
  }
  return counts;
}
const weekLabel = (start: number) => t('center.last_weeks.week_of_short', { short: new Date(start).toLocaleDateString('en-US', { day: 'numeric', month: 'short' }) });

function WeeklyTrend({ times, now, unit, label }: { times: number[]; now: number; unit: keyof typeof BAR_TIPS; label: string }) {
  const starts = weekStarts(now, TREND_WEEKS); const weekly = byWeek(times, starts);
  const recent = sum(weekly.slice(4)); const before = sum(weekly.slice(0, 4));
  return <>
    <Figure name={t('repositories.trends.last_4_weeks')} value={recent} was={recent - before} than={t('repositories.trends.the_4_weeks_before')} />
    <Bars data={weekly} labels={starts.map(weekLabel)} from={4} last={t('repositories.trends.this_week')} unit={unit} label={label} />
  </>;
}

/** The projects of a repository that the website watches, archived ones included, and the repository agent's own project. */
function trendProjects(s: State, r: Repo): Id[] {
  const ids = s.projects.filter((p) => p.repo === r.id).map((p) => p.id);
  const agent = repositoryAgentOf(s, r.id);
  return agent ? [...ids, agent.project] : ids;
}

// Over HTTP/1.1 the browser keeps six connections to the server, and the repository page already holds five watches.
// A trend therefore reads the board's first list of sprints and closes the watch, and it gives up after this long.
const SPRINT_READ_MS = 3000;

/** The sprints of a repository's board, from the first list of the board's watch. The watch is closed after it. */
async function readRepositorySprints(scope: SessionScope, repositoryId: Id, signal: AbortSignal): Promise<work.WireSprint[]> {
  const controller = new AbortController(); let late = false;
  const stop = () => controller.abort();
  const timer = setTimeout(() => { late = true; stop(); }, SPRINT_READ_MS);
  signal.addEventListener('abort', stop, { once: true });
  try {
    const frames = work.workClient(scope).watchSprints({ scope: { case: 'repositoryId', value: repositoryId } }, { signal: controller.signal });
    for await (const frame of frames) {
      if (frame.change.case === 'all') return frame.change.value.sprints;
    }
    return [];
  } catch (error) {
    expireSession(scope, error);
    // A watch cut by the deadline becomes a plain error, which `reason` shows as a server that did not answer.
    throw late ? new Error(t('center.labels.the_first_list_of_sprints_did_not')) : error;
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', stop);
    stop();
  }
}

type SprintRead = { phase: 'reading' } | { phase: 'read'; sprints: work.WireSprint[] } | { phase: 'refused'; text: string };

/** The sprints of the repository's board that reached Done, by the week in which they entered it. The build loop merges a sprint on its way to Done. */
function SprintsMerged({ s, r, now }: { s: State; r: Repo; now: number }) {
  const offered = work.workOffered(); const [read, setRead] = useState<SprintRead>({ phase: 'reading' });
  useEffect(() => {
    const scope = captureSession();
    if (!offered || !scope) return undefined;
    const controller = new AbortController();
    setRead({ phase: 'reading' });
    readRepositorySprints(scope, r.id, controller.signal).then(
      (sprints) => { if (!controller.signal.aborted) setRead({ phase: 'read', sprints }); },
      (e) => { if (!controller.signal.aborted) setRead({ phase: 'refused', text: reason(e) }); },
    );
    return () => controller.abort();
  }, [r.id, offered]);
  const title = t('center.repo_center.sprints_merged');
  if (!offered) return <Widget title={title}><NotConnected what="This page" /></Widget>;
  if (read.phase === 'reading') return <Widget title={title}><p class="cc-none muted" aria-busy="true">{t('repositories.trends.reading')}</p></Widget>;
  if (read.phase === 'refused') return <Widget title={title}><p class="cc-none error-text" role="alert" style="overflow-wrap:anywhere">{read.text}</p></Widget>;
  const ids = new Set(trendProjects(s, r));
  const times = read.sprints.flatMap((sp) => (ids.has(sp.projectId) && sp.lane === SprintLane.DONE && sp.phaseEnteredAt ? [timestampMs(sp.phaseEnteredAt)] : []));
  return <Widget title={title}>
    <WeeklyTrend times={times} now={now} unit="sprint" label={t('repositories.trends.sprints_done_in_each_week')} />
  </Widget>;
}

/** The projects of the repository whose merge succeeded, by the week of the merge. */
function ProjectsMerged({ s, r, now }: { s: State; r: Repo; now: number }) {
  const times = trendProjects(s, r).flatMap((id) => {
    const merge = projectRecord(id)?.merge;
    return merge?.state === ProjectMergeState.MERGED && merge.mergedAt ? [timestampMs(merge.mergedAt)] : [];
  });
  return <Widget title={t('repositories.trends.projects_merged')}>
    <WeeklyTrend times={times} now={now} unit="project" label={t('repositories.trends.projects_merged_in_each_week')} />
  </Widget>;
}

type UsageRead = { phase: 'reading' } | { phase: 'read'; tokens: Map<string, bigint> } | { phase: 'refused'; text: string };
// The breakdown by project covers every repository, so the widget reads its pages until the last, up to this many.
const USAGE_PAGES = 10;

/** The recorded tokens of each project in the last 30 days, by the project's identifier. */
async function tokensByProject(scope: SessionScope, signal: AbortSignal): Promise<Map<string, bigint>> {
  const { from, until } = periodBounds('month', Date.now());
  const tokens = new Map<string, bigint>(); let pageToken = '';
  for (let page = 0; page < USAGE_PAGES && !signal.aborted; page++) {
    const reply = await readUsage(scope, { from, until, groupBy: UsageDimension.PROJECT, filters: [], pageSize: 100, pageToken });
    for (const group of reply.groups) {
      if (group.key) tokens.set(group.key, (tokens.get(group.key) ?? 0n) + (group.amount?.tokens ?? 0n));
    }
    pageToken = reply.nextPageToken;
    if (!pageToken) break;
  }
  return tokens;
}

/** The tokens that each project of the repository and its repository agent used in the last 30 days, from the Usage service. */
function UsageByProject({ s, r }: { s: State; r: Repo }) {
  const offered = usageOffered(); const [read, setRead] = useState<UsageRead>({ phase: 'reading' });
  useEffect(() => {
    const scope = captureSession();
    if (!offered || !scope) return undefined;
    const controller = new AbortController();
    setRead({ phase: 'reading' });
    tokensByProject(scope, controller.signal).then(
      (tokens) => { if (!controller.signal.aborted) setRead({ phase: 'read', tokens }); },
      (e) => { if (!controller.signal.aborted) setRead({ phase: 'refused', text: reason(e) }); },
    );
    return () => controller.abort();
  }, [r.id, offered]);
  const title = t('center.repo_center.usage_by_project');
  if (!offered) return <Widget title={title} to="/usage"><NotConnected what="This page" /></Widget>;
  if (read.phase !== 'read') {
    return <Widget title={title} to="/usage">{read.phase === 'reading'
      ? <p class="cc-none muted" aria-busy="true">{t('repositories.trends.reading')}</p>
      : <p class="cc-none error-text" role="alert" style="overflow-wrap:anywhere">{read.text}</p>}</Widget>;
  }
  const agent = repositoryAgentOf(s, r.id);
  const named = [
    ...s.projects.filter((p) => p.repo === r.id).map((p) => ({ id: p.id, name: p.name, to: `/p/${p.id}/center` })),
    ...(agent ? [{ id: agent.project, name: t('repositories.page.repository_agent'), to: `/r/${r.id}` }] : []),
  ];
  const used = named.flatMap((x) => { const tokens = read.tokens.get(x.id) ?? 0n; return tokens > 0n ? [{ ...x, tokens }] : []; })
    .sort((a, b) => (b.tokens > a.tokens ? 1 : b.tokens < a.tokens ? -1 : 0));
  const total = used.reduce((all, x) => all + x.tokens, 0n);
  const rows = used.map((x) => ({ name: x.name, to: x.to, value: Number(x.tokens), text: formatTokens(x.tokens) }));
  return <Widget title={title} to="/usage">
    {rows.length === 0 ? <None>{t('repositories.trends.no_recorded_usage')}</None> : <>
      <Figure name={t('repositories.trends.tokens_last_30_days')} value={formatTokens(total)} />
      <Shares rows={rows} unit={t('repositories.trends.tokens_of_each_project')} />
    </>}
  </Widget>;
}

// The real command center adds the projects merged to the sample's widgets, after the sprints merged.
const REAL_REPO_WIDGETS: { id: string; name: string }[] = [
  ...REPO_WIDGETS.slice(0, 2), { id: 'health', name: t('tests.health.title') }, { id: 'pulls', name: t('pulls.title') }, { id: 'recommendations', name: t('recommend.title') },
  ...REPO_WIDGETS.slice(2, 4), { id: 'projects-merged', name: t('repositories.trends.projects_merged') }, ...REPO_WIDGETS.slice(4),
];

function RepositoryHealth({ repo }: { repo: Repo }) {
  const { runs, ready } = checks.useTestRuns(captureSession(), repo.id);
  const latest = runs.find(run => !run.agentId && !run.projectId && run.scope === checks.TestScope.ALL);
  return <Widget title={t('tests.health.title')} to={`/r/${repo.id}/tests`}>
    {latest ? <>
      <p class="cc-line"><b>{checks.runWord(latest.state)}</b><span class="mono">{latest.commit?.slice(0, 8)}</span></p>
      <p class="muted">{t('tests.health.results', { count: latest.items, failed: latest.itemsFailed })}</p>
    </> : <None>{t(ready ? 'tests.health.none' : 'app.app.loading')}</None>}
  </Widget>;
}

function RealRepoCenter({ s, repo: r }: { s: State; repo: Repo }) {
  const now = useNow();
  return <Grid s={s} k={REPO_KEYS} all={REAL_REPO_WIDGETS} parts={{
    projects: <RealProjects s={s} r={r} now={now} />,
    health: <RepositoryHealth key={r.id} repo={r} />,
    pulls: <Widget title={t('pulls.title')}><PullRequests s={s} repo={r} key={r.id} /></Widget>,
    recommendations: <Widget title={t('recommend.title')} to="/home?view=recommendations" wide>
      <Recommendations key={r.id} s={s} repositoryId={r.id} />
    </Widget>,
    needs: <RealNeeds s={s} r={r} now={now} />,
    plan: <Plan s={s} r={r} />,
    merged: <SprintsMerged s={s} r={r} now={now} />,
    'projects-merged': <ProjectsMerged s={s} r={r} now={now} />,
    runs: actions.actionsOffered() ? <ServerFullRuns key={r.id} repositoryId={r.id} />
      : <Widget title={t('center.repo_center.full_runs')}><NotConnected what="This page" /></Widget>,
    usage: <UsageByProject s={s} r={r} />,
    base: <BaseActivity s={s} r={r} now={now} />,
    about: <Checkouts s={s} r={r} />,
  }} />;
}

// A repository that is not imported shows the Start importing panel in place of the widgets.
export function RepoCenter({ s, repo: r, start }: { s: State; repo: Repo; start: StartState }) {
  return <StartImportGate s={s} repo={r} state={start}><RepoWidgetGrid s={s} repo={r} /></StartImportGate>;
}

function RepoWidgetGrid({ s, repo: r }: { s: State; repo: Repo }) {
  if (!s.server.repositoryMode) return <SampleRepoCenter s={s} repo={r} />;
  if (s.server.agentMode) return <RealRepoCenter s={s} repo={r} />;
  return <Grid s={s} k={REPO_KEYS} all={REPO_WIDGETS} parts={{
    projects: <Projects r={r} real={s.projects.filter((p) => p.repo === r.id && !p.archived)} />,
    needs: <Widget title={t('center.repo_center.open_requests')} wide><NoRepoRequests name={r.name} /></Widget>,
    plan: <Widget title={t('center.repo_center.plan')} wide><NotConnected what="This page" /></Widget>,
    merged: <Widget title={t('center.repo_center.sprints_merged')}><NotConnected what="This page" /></Widget>,
    runs: <Widget title={t('center.repo_center.full_runs')}><NotConnected what="This page" /></Widget>,
    usage: <Widget title={t('center.repo_center.usage_by_project')} to="/usage"><NotConnected what="This page" /></Widget>,
    base: <Widget title={t('center.repo_center.base_branch')} to={`/r/${r.id}/git`}><NotConnected what="This page" /></Widget>,
    about: <Checkouts s={s} r={r} />,
  }} />;
}
