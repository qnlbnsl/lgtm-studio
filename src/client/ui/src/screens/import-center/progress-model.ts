// The Import dashboard is derived from the board, discovery and the selected
// capabilities. Unknown denominators never become zero percent.
import { scopeWork, type Capability, type Decision, type Estimate, type Measures, type Scope, type Work } from './progress-scope.ts';

export type ItemState = 'blocked' | 'run' | 'queued' | 'found' | 'done' | 'deferred' | 'unresolved' | 'documentation';
export type GroupId = 'needs' | 'running' | 'unresolved' | 'done' | 'left';
export type Asset = 'components' | 'screens';
export type Step = 'built' | 'recorded' | 'verified';
export type MeasureId = `${Asset}_${Step}` | 'tests_mapped' | 'tests_run';
export interface SprintInput {
  id: string; number?: number; name: string; stage: string; phaseId: string; sprintIds?: string[];
  counts?: { done: number; total: number };
}
export interface RequestInput { id: string; title: string; route: string; conversation?: boolean; who: string; sprintName?: string; sprintId?: string }
export interface DiscoveryInput { waived?: boolean; part: string; state: string; detail: string; route: string }
export interface LeftOutInput { kind: string; label: string; answer: string; component?: boolean; asYouGo?: boolean }
export interface MeasureInput { count: number; total: number; totalKnown: boolean }
export interface Review {
  assignmentId: string; number: number; title: string; reviewerId: string; state: string;
  findingIds?: readonly string[]; overridden?: boolean;
  notes?: readonly string[]; findings?: readonly string[]; fixes?: readonly string[];
}
export interface DrawingWork {
  teamId: string; agentId: string; tool: string; key: string; state: string; done: number; total: number;
}
export interface ProgressInput extends Scope {
  discovery: DiscoveryInput[]; sprints: SprintInput[]; requests: RequestInput[];
  agentsWorking: number; loaded: boolean; paused?: boolean;
}

export interface ProgressItem {
  id: string; state: ItemState; title: string; retryDelivery?: string;
  /** The items that passed every check, and the total. */
  done?: number; total?: number;
  /** The same in items, with a third for each finished step of an item. Equals `done` for tests and tasks. */
  progress?: number;
  pct?: number; measures?: MeasureRow[]; primary?: 'interface' | 'tests_mapped' | 'tests_run';
  sharedSuites?: string[];
  reason?: 'stale' | 'unmapped' | 'pending' | 'interrupted' | 'deferred' | 'documentation' | 'documented';
  stage?: string; detail?: string; who?: string; route?: string; request?: boolean; conversation?: boolean; requests?: RequestInput[];
  part?: string; discoveryState?: string; estimate?: Estimate; capability?: Capability;
  leftKind?: string; answer?: string; component?: boolean; asYouGo?: boolean;
  /** The work goes on, and its team has not listed the screens and components yet. */
  unlisted?: boolean;
}
export interface ProgressGroup { id: GroupId; items: ProgressItem[] }
export interface Overall {
  /** Work alone includes automatic checks. The import percentage also counts one review and delivery. */
  workPct?: number; checksDone: number; checksTotal?: number; reviewsDone: number; reviewsTotal: number;
  pct?: number; done: number; total: number; deliverablesDone: number; deliverables: number; agents: number;
  basis: 'tasks' | 'estimated' | 'selected' | 'mixed' | 'empty';
}
export interface MeasureRow { id: MeasureId; count: number; /** The count is of finished tasks, because they say more than the recorded pages. */ tasks?: true; total?: number; pct?: number; suite?: string; asset?: Asset }
export interface ProgressModel {
  decision?: Decision; groups: ProgressGroup[]; overall: Overall | null; loading: boolean;
  reviews: readonly Review[]; delivery: string; drawing: readonly DrawingWork[];
}

const OK = new Set(['reported', 'reused', 'mapped']);
const BAD = new Set(['failed', 'interrupted', 'blocked']);
const percent = (done: number, total: number) => done === total ? 100 : done > 1e-9 ? Math.min(99, Math.max(1, Math.round(done / total * 100))) : 0;

// A component state or a screen has three equal steps: built, captured and checked. It is complete only
// after the last one, and the row shows the same counts that its percentage uses. No task names its
// screen, so the finished tasks of the assignments stand for the screens that no page confirms. The larger
// share of the two decides the first step, so a page that is recorded later never lowers it.
function interfaceSteps(measures: Measures, tasks?: MeasureInput) {
  const rows: MeasureRow[] = [];
  let checked = 0, progress = 0, stepCount = 0, stepsDone = 0;
  let total: number | undefined = 0;
  for (const asset of ['components', 'screens'] as const) {
    const recorded = measures[`${asset}_recorded`], verified = measures[`${asset}_verified`];
    if (!recorded || !verified) continue;
    const of = verified.totalKnown ? { total: verified.total } : {};
    const row = (step: Step, count: number) => rows.push({ id: `${asset}_${step}`, asset, count, ...of });
    const built = measures[`${asset}_built`];
    let steps = [recorded.count, verified.count];
    if (!built) {
      // Without a saved Extras grid nothing is captured, and the recorded sample page is the built work.
      row('built', recorded.count);
    } else {
      const byTasks = asset === 'screens' && verified.totalKnown && tasks?.total && tasks.count * verified.total > built.count * tasks.total ? tasks : undefined;
      steps = [byTasks ? verified.total * byTasks.count / byTasks.total : built.count, ...steps];
      if (byTasks) rows.push({ id: 'screens_built', asset, count: byTasks.count, total: byTasks.total, tasks: true });
      else row('built', built.count);
      row('recorded', recorded.count);
    }
    row('verified', verified.count);
    stepCount += verified.total * steps.length;
    checked += verified.count;
    const earned = steps.reduce((n, x) => n + x, 0);
    stepsDone += earned;
    progress += earned / steps.length;
    total = total === undefined || !verified.totalKnown ? undefined : total + verified.total;
  }
  return rows.length ? { rows, checked, progress, total, stepCount, stepsDone } : undefined;
}

// The assets of a row that no earlier row counts already.
function own(measures: Measures, repeated: Measures) {
  const rest: Measures = {};
  for (const [id, m] of Object.entries(measures) as [MeasureId, MeasureInput][]) {
    const less = repeated[id];
    rest[id] = less ? { ...m, count: m.count - less.count, total: Math.max(0, m.total - less.total) } : m;
  }
  return rest;
}

function deliverable(row: Work, requests: RequestInput[], steps: ReturnType<typeof interfaceSteps>): ProgressItem {
  const finished = row.phaseId === 'done';
  const blocked = ['paused', 'blocked'].includes(row.phaseId) || requests.length > 0;
  const item: ProgressItem = {
    id: 'sprint:' + row.id, title: row.name, stage: row.stage, estimate: row.estimate,
    state: finished ? 'done' : blocked ? 'blocked' : row.phaseId === 'queued' ? 'queued' : 'run',
    requests, capability: row.kind, component: row.component !== undefined,
  };
  if (row.kind) {
    if (row.testingStage === 'documentation' || row.testingStage === 'documented') {
      item.reason = row.testingStage;
      item.state = row.testingStage === 'documented' ? 'done' : 'documentation';
      item.estimate = undefined;
      return item;
    }
    item.measures = steps?.rows ?? [];
    if (steps) {
      item.primary = 'interface';
      item.done = steps.checked;
      item.progress = steps.progress;
      item.total = steps.total;
      item.pct = steps.total ? percent(steps.progress, steps.total) : undefined;
    }
    if (row.kind === 'tests') for (const id of ['tests_mapped', 'tests_run'] as const) {
      const m = row.measures?.[id];
      if (!m) continue;
      item.measures.push({ id, count: m.count, ...(m.totalKnown && { total: m.total }),
        ...(m.totalKnown && m.total > 0 && { pct: percent(m.count, m.total) }) });
      if (row.sharedSuites) continue;
      // Mapping alone cannot complete an authorized run, so the last stage decides.
      const last = item.measures.at(-1)!;
      item.primary = id;
      item.done = item.progress = last.count;
      item.total = last.total;
      item.pct = last.pct;
    }
    if (row.sharedSuites) {
      // The suite's unmapped executions cannot supply a per-package percentage.
      for (const [suite, counts] of row.sharedSuites) {
        if (counts.mapped !== undefined) item.measures.push({ id: 'tests_mapped', count: counts.mapped, suite });
        if (counts.run !== undefined) item.measures.push({ id: 'tests_run', count: counts.run, suite });
        if (counts.mapped === undefined && counts.run === undefined) (item.sharedSuites ??= []).push(suite);
      }
    }
    // A repository drawing can span several assignments. Its state follows
    // the recorded checks when there is no single sprint to attach to it.
    // A known total of zero is a path that was declared with nothing to draw.
    if (!row.sprintIds && row.kind === 'interface' && !blocked && item.total !== undefined) {
      item.state = item.done === item.total ? 'done' : 'run';
    }
    if (!row.sprintIds && row.kind === 'tests') {
      if (row.testingStage === 'configure') item.state = 'done';
      if (row.testingStage === 'deferred') { item.state = 'deferred'; item.reason = 'deferred'; }
      if (row.testingStage === 'baseline') {
        if (row.runState === 'running') item.state = 'run';
        else if (row.runState === 'passed' || row.runState === 'failed') item.state = 'done';
        else if (row.runState && row.runState !== 'queued') { item.state = 'unresolved'; item.reason = 'interrupted'; }
      }
    }
    if (row.stale || (finished && row.kind === 'interface' && item.total !== undefined && item.done! < item.total)) {
      item.state = 'unresolved';
      item.reason = 'stale';
      item.stage = undefined;
    } else if (row.reason || (finished && !item.primary && !row.sharedSuites)) {
      // A team that has yet to list its work is no problem to resolve. Its deliverable shows it.
      item.unlisted = row.reason === 'pending' && !finished && !!row.sprintIds;
      if (!item.unlisted) item.state = blocked ? 'blocked' : 'unresolved';
      item.reason = row.reason ?? 'pending';
      item.total = item.pct = undefined;
    }
  } else if (row.counts && row.counts.total > 0) {
    item.done = item.progress = row.counts.done;
    item.total = row.counts.total;
    item.pct = percent(item.done, item.total);
  }
  return item;
}

// Each state and theme of a screen and each component counts as an item once a team has listed them. The
// first full import had 1,026 items for 86 screens. An agreed screen has this weight until then, so the
// percentage starts low and does not fall when the lists arrive.
const ITEMS_PER_SCREEN = 12;

type Counted = ProgressItem & { own?: ReturnType<typeof interfaceSteps>; settledTests?: boolean; agreedScreens?: number; assignments?: number };

/** The expected items of the assignments without a list. Undefined when too few of them have a size to go by. */
function expectedItems(items: readonly Counted[]): number | undefined {
  const waiting = items.filter(x => x.unlisted);
  const listed = items.filter(x => x.capability === 'interface' && !x.unlisted && x.total).map(x => ({ items: x.total!, of: x.assignments || 1 }));
  const agreed = waiting.filter(x => x.agreedScreens).map(x => ({ items: x.agreedScreens! * ITEMS_PER_SCREEN, of: 1 }));
  const open = waiting.length - agreed.length;
  const sized = [...listed, ...agreed], of = sized.reduce((n, x) => n + x.of, 0);
  if (waiting.some(x => x.capability !== 'interface') || open >= of) return undefined;
  const each = sized.reduce((n, x) => n + x.items, 0) / of;
  return agreed.reduce((n, x) => n + x.items, 0) + open * each;
}

function summary(all: Counted[], input: ProgressInput,
  reviews: readonly Review[], delivery: string, drawing: readonly DrawingWork[]): Overall | null {
  if (!all.length && !reviews.length) return null;
  const expected = all.some(x => x.unlisted) ? expectedItems(all) : 0;
  // A selected path without any item is what the waiting assignments will fill.
  const items = expected ? all.filter(x => !x.unlisted && !(x.capability === 'interface' && x.component && !x.own && x.state !== 'done')) : all;
  const reviewsDone = reviews.filter(r => r.state === 'done').length;
  // Each component displays its full inventory. Only the first assignment
  // contributes a shared screen to the overall counts and elapsed estimate.
  const counted = items.map(item => {
    if (!item.own || !item.total) return item;
    const { checked: done, progress, total = 0 } = item.own;
    const scale = total / item.total;
    const estimate = item.estimate && { ...item.estimate, low: item.estimate.low * scale, high: item.estimate.high * scale };
    return { ...item, done, progress, total, estimate };
  }).filter(x => x.total);
  const done = counted.reduce((n,x) => n + x.done!, 0);
  const total = counted.reduce((n,x) => n + x.total!, 0);
  const estimated = !expected && counted.length > 0 && counted.every(x => x.estimate);
  const hasCapability = items.some(x => x.capability);
  const basis = estimated ? 'estimated' : !hasCapability ? 'tasks' : items.every(x => x.capability) ? 'selected' : 'mixed';
  const visual = items.filter(item => item.capability === 'interface');
  const result: Overall = {
    basis, done, total, agents: input.agentsWorking, reviewsDone, reviewsTotal: reviews.length,
    checksDone: visual.reduce((n, x) => n + (x.own?.checked ?? 0), 0),
    checksTotal: visual.every(x => x.own?.total !== undefined) ? visual.reduce((n, x) => n + x.own!.total!, 0) : undefined,
    deliverables: all.length, deliverablesDone: items.filter(x => x.state === 'done').length,
  };
  if (!expected && items.every(x => x.total === 0)) result.basis = 'empty';
  // Configuration has no test denominator. A finished shared run may
  // likewise have no per-file index. Delivery confirms those settled rows
  // without making up a count of tests.
  if (items.some(x => x.capability && (x.total === undefined && !x.settledTests || x.reason === 'stale' && x.done === x.total))) return result;
  if (!total && !expected && !reviews.length && !(delivery === 'done' && items.some(x => x.settledTests))) return result;
  // A built page, its capture and its automatic check each contribute one step.
  // A task or a test contributes one. Keep the relative elapsed estimates
  // within that work, without assigning invented minute estimates to reviews.
  const steps = counted.reduce((n, x) => n + (x.own?.stepCount ?? x.total!), (expected ?? 0) * 3);
  const stepsDone = counted.reduce((n, x) => n + (x.own?.stepsDone ?? x.progress!), 0);
  let share = steps ? stepsDone / steps : 0;
  if (estimated) {
    // The midpoint weights work by estimated elapsed minutes. It does not
    // predict a finish time for concurrent assignments.
    const weight = (x: ProgressItem) => (x.estimate!.low + x.estimate!.high) / 2;
    const minutes = counted.reduce((n,x) => n + weight(x), 0);
    if (minutes > 0) share = counted.reduce((n,x) => n + weight(x) * (x.progress! / x.total!), 0) / minutes;
  }
  if (total) result.workPct = percent(share, 1);
  const complete = !input.paused && !expected && delivery === 'done' && reviewsDone === reviews.length && !input.requests.length &&
    drawing.every(x => x.state === 'finished') && items.every(x => x.state === 'done') &&
    input.sprints.every(s => s.phaseId === 'done') &&
    input.discovery.every(d => d.waived || OK.has(d.state) || d.state === 'partial') && stepsDone === steps && done === total;
  // Splitting a review among more agents does not change its weight.
  const reviewShare = reviews.length ? reviewsDone / reviews.length : 0;
  const earned = share * steps + reviewShare + Number(delivery === 'done');
  result.pct = complete ? 100 : Math.min(99, percent(earned, steps + Number(input.sprints.length > 0 || reviews.length > 0) + 1));
  return result;
}

export function buildProgress(input: ProgressInput, blockedSprints: readonly string[] = []): ProgressModel {
  const needs: ProgressItem[] = [], running: ProgressItem[] = [], unresolved: ProgressItem[] = [], done: ProgressItem[] = [];
  for (const d of input.discovery) {
    const base = { id: 'part:' + d.part, title: d.part, part: d.part, discoveryState: d.state, detail: d.detail, route: d.route || undefined };
    if (d.waived || OK.has(d.state)) done.push({ ...base, state: 'done' });
    else if (d.state === 'partial') unresolved.push({ ...base, state: 'unresolved' });
    else if (BAD.has(d.state)) needs.push({ ...base, state: 'blocked' });
    else running.push({ ...base, state: d.state === 'working' ? 'found' : 'queued' });
  }

  const { rows, leftOut } = scopeWork(input.sprints, input);
  const attached = new Set<string>(), deferred: ProgressItem[] = [];
  const items = input.loaded ? rows.map(row => {
    const asks = input.requests.filter(r => row.phaseId !== 'done' && r.sprintId && row.sprintIds?.includes(r.sprintId) && !attached.has(r.id));
    asks.forEach(r => attached.add(r.id));
    const steps = row.kind === 'interface' ? interfaceSteps(row.measures ?? {}, row.buildTasks) : undefined;
    const item = deliverable(row, asks, steps);
    if (row.kind === 'interface' && item.state !== 'done' && row.sprintIds?.some(id => blockedSprints.includes(id))) item.state = 'blocked';
    (item.state === 'deferred' ? deferred : item.state === 'done' ? done : item.state === 'blocked' ? needs : item.state === 'unresolved' ? unresolved : running).push(item);
    // Keep package rows free of suite-wide percentages. Count a shared
    // execution once, on the first owner, in the overall summary only.
    const settledTests = item.state === 'done' && (row.testingStage === 'configure' ||
      !!row.sharedSuites && (row.runState === 'passed' || row.runState === 'failed'));
    if (row.sharedSuites && row.testingStage === 'baseline' && !item.reason) {
      const runs = [row.measures?.tests_run, row.sharedRuns].filter((m): m is MeasureInput => !!m);
      if (runs.every(m => m.totalKnown)) {
        const done = runs.reduce((n, m) => n + m.count, 0);
        const total = runs.reduce((n, m) => n + m.total, 0);
        return { ...item, settledTests, done, progress: done, total };
      }
    }
    return { ...item, settledTests, agreedScreens: row.agreedScreens, assignments: row.sprintIds?.length, own: row.repeated ? interfaceSteps(own(row.measures ?? {}, row.repeated), row.buildTasks) : steps };
  }) : [];
  // Decisions for finished work, or with no matching assignment, remain actionable.
  for (const r of input.requests) {
    if (!attached.has(r.id)) needs.push({ id: 'request:' + r.id, state: 'blocked', title: r.title, who: r.who, route: r.route, request: true, conversation: r.conversation, stage: r.sprintName });
  }
  const left: ProgressItem[] = leftOut.map((x, i) => ({ id: 'left:' + i, state: 'deferred', title: x.label, leftKind: x.kind, answer: x.answer, component: x.component, asYouGo: x.asYouGo }));
  left.push(...deferred);
  const groups: ProgressGroup[] = ([['needs', needs], ['running', running], ['unresolved', unresolved], ['done', done], ['left', left]] as const)
    .filter(([, group]) => group.length).map(([id, group]) => ({ id, items: group }));
  const executable = items.filter(x => x.reason !== 'unmapped' && x.reason !== 'documentation' && x.reason !== 'documented' && x.reason !== 'deferred');
  const { reviews = [], drawing = [], delivery = 'queued' } = input;
  const overall = input.loaded ? summary(executable, input, reviews, delivery, drawing) : null;
  return { ...(input.decision && { decision: input.decision }), groups, reviews, delivery, drawing, overall, loading: !input.loaded };
}
