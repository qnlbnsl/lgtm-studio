// The Import dashboard is derived from the board, discovery and the selected
// capabilities. Unknown denominators never become zero percent.
import { scopeWork, type Capability, type Decision, type Estimate, type Scope, type Work } from './progress-scope.ts';

export type ItemState = 'blocked' | 'run' | 'queued' | 'found' | 'done' | 'deferred' | 'unresolved' | 'documentation';
export type GroupId = 'needs' | 'running' | 'unresolved' | 'done' | 'left';
export type MeasureId = 'screens_recorded' | 'screens_verified' | 'components_recorded' | 'components_verified' | 'interface_verified' | 'tests_mapped' | 'tests_run';
export interface SprintInput {
  id: string; name: string; stage: string; phaseId: string; sprintIds?: string[];
  counts?: { done: number; total: number };
}
export interface RequestInput { id: string; title: string; route: string; conversation?: boolean; who: string; sprintName?: string; sprintId?: string }
export interface DiscoveryInput { part: string; state: string; detail: string; route: string }
export interface LeftOutInput { kind: string; label: string; answer: string; component?: boolean; asYouGo?: boolean }
export interface MeasureInput { count: number; total: number; totalKnown: boolean }
export interface ProgressInput extends Scope {
  discovery: DiscoveryInput[]; sprints: SprintInput[]; requests: RequestInput[];
  agentsWorking: number; loaded: boolean;
}

export interface ProgressItem {
  id: string; state: ItemState; title: string;
  done?: number; total?: number; pct?: number; measures?: MeasureRow[]; primary?: MeasureId;
  sharedSuites?: string[];
  reason?: 'stale' | 'unmapped' | 'pending' | 'interrupted' | 'deferred' | 'documentation' | 'documented';
  stage?: string; detail?: string; who?: string; route?: string; request?: boolean; conversation?: boolean; requests?: RequestInput[];
  part?: string; discoveryState?: string; estimate?: Estimate; capability?: Capability;
  leftKind?: string; answer?: string; component?: boolean; asYouGo?: boolean;
}
export interface ProgressGroup { id: GroupId; items: ProgressItem[] }
export interface Overall {
  pct?: number; done: number; total: number; deliverablesDone: number; deliverables: number; agents: number;
  basis: 'tasks' | 'estimated' | 'selected' | 'mixed' | 'empty';
}
export interface MeasureRow { id: MeasureId; count: number; total?: number; pct?: number; suite?: string }
export interface ProgressModel { decision?: Decision; groups: ProgressGroup[]; overall: Overall | null; loading: boolean }

const OK = new Set(['reported', 'reused', 'mapped']);
const BAD = new Set(['failed', 'interrupted', 'blocked']);
const MEASURES: MeasureId[] = ['screens_recorded', 'screens_verified', 'components_recorded', 'components_verified', 'tests_mapped', 'tests_run'];
const percent = (done: number, total: number) => done === total ? 100 : Math.min(99, Math.round(done / total * 100));

function deliverable(row: Work, requests: RequestInput[]): ProgressItem {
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
    item.measures = [];
    for (const id of MEASURES) {
      const m = row.measures?.[id];
      if (!m) continue;
      item.measures.push({ id, count: m.count, ...(m.totalKnown && { total: m.total }),
        ...(m.totalKnown && m.total > 0 && { pct: percent(m.count, m.total) }) });
    }
    // Recording alone cannot complete verification. Mapping alone cannot
    // complete an authorized run. Both stages remain visible in the row.
    let primary = item.measures.at(-1);
    const screens = row.measures?.screens_verified, components = row.measures?.components_verified;
    if (screens && components) {
      const count = screens.count + components.count;
      const total = screens.totalKnown && components.totalKnown ? screens.total + components.total : undefined;
      primary = { id: 'interface_verified', count, total, pct: total ? percent(count, total) : undefined };
    }
    if (row.sharedSuites) {
      // The suite's unmapped executions cannot supply a per-package percentage.
      for (const [suite, counts] of row.sharedSuites) {
        if (counts.mapped !== undefined) item.measures.push({ id: 'tests_mapped', count: counts.mapped, suite });
        if (counts.run !== undefined) item.measures.push({ id: 'tests_run', count: counts.run, suite });
        if (counts.mapped === undefined && counts.run === undefined) (item.sharedSuites ??= []).push(suite);
      }
    } else if (primary) {
      item.primary = primary.id;
      item.done = primary.count;
      item.total = primary.total;
      item.pct = primary.pct;
    }
    // A repository drawing can span several assignments. Its state follows
    // the recorded checks when there is no single sprint to attach to it.
    if (!row.sprintIds && row.kind === 'interface' && !blocked && primary?.total) {
      item.state = primary.count === primary.total ? 'done' : 'run';
    }
    if (!row.sprintIds && row.kind === 'tests') {
      if (row.testingStage === 'configure') item.state = 'done';
      if (row.testingStage === 'deferred') { item.state = 'done'; item.reason = 'deferred'; }
      if (row.testingStage === 'baseline') {
        if (row.runState === 'running') item.state = 'run';
        else if (row.runState === 'passed' || row.runState === 'failed') item.state = 'done';
        else if (row.runState && row.runState !== 'queued') { item.state = 'unresolved'; item.reason = 'interrupted'; }
      }
    }
    if (row.stale || (finished && row.kind === 'interface' && primary?.total !== undefined && primary.count < primary.total)) {
      item.state = 'unresolved';
      item.reason = 'stale';
      item.stage = undefined;
    } else if (row.pending || (finished && !primary && !row.sharedSuites)) {
      item.state = blocked ? 'blocked' : 'unresolved';
      item.reason = row.unmapped ? 'unmapped' : 'pending';
      item.total = item.pct = undefined;
    }
  } else if (row.counts && row.counts.total > 0) {
    item.done = row.counts.done;
    item.total = row.counts.total;
    item.pct = percent(item.done, item.total);
  }
  return item;
}

function summary(items: (ProgressItem & { repeated?: MeasureInput })[], agents: number): Overall | null {
  if (!items.length) return null;
  // Each component displays its full inventory. Only the first assignment
  // contributes a shared screen to the overall counts and elapsed estimate.
  const counted = items.map(item => {
    if (!item.repeated || !item.total) return item;
    const total = item.total - item.repeated.total;
    const done = item.done! - item.repeated.count;
    const scale = total / item.total;
    const estimate = item.estimate && { ...item.estimate, low: item.estimate.low * scale, high: item.estimate.high * scale };
    return { ...item, done, total, estimate };
  }).filter(x => x.total);
  const done = counted.reduce((n,x) => n + x.done!, 0);
  const total = counted.reduce((n,x) => n + x.total!, 0);
  const estimated = counted.length > 0 && counted.every(x => x.estimate);
  const hasCapability = items.some(x => x.capability);
  const basis = estimated ? 'estimated' : !hasCapability ? 'tasks' : items.every(x => x.capability) ? 'selected' : 'mixed';
  const result: Overall = { basis, done, total, agents, deliverables: items.length, deliverablesDone: items.filter(x => x.state === 'done').length };
  if (items.every(x => x.total === 0)) result.basis = 'empty';
  if (!total || items.some(x => x.capability && (x.total === undefined || x.reason === 'stale' && x.done === x.total))) return result;
  if (estimated) {
    // The midpoint weights work by estimated elapsed minutes. It does not
    // predict a finish time for concurrent assignments.
    const weight = (x: ProgressItem) => (x.estimate!.low + x.estimate!.high) / 2;
    result.pct = percent(counted.reduce((n,x) => n + weight(x) * x.done! / x.total!, 0),
      counted.reduce((n,x) => n + weight(x), 0));
  } else result.pct = percent(done, total);
  return result;
}

export function buildProgress(input: ProgressInput, blockedSprints: readonly string[] = []): ProgressModel {
  const needs: ProgressItem[] = [], running: ProgressItem[] = [], unresolved: ProgressItem[] = [], done: ProgressItem[] = [];
  for (const d of input.discovery) {
    const base = { id: 'part:' + d.part, title: d.part, part: d.part, discoveryState: d.state, detail: d.detail, route: d.route || undefined };
    if (OK.has(d.state)) done.push({ ...base, state: 'done' });
    else if (d.state === 'partial') unresolved.push({ ...base, state: 'unresolved' });
    else if (BAD.has(d.state)) needs.push({ ...base, state: 'blocked' });
    else running.push({ ...base, state: d.state === 'working' ? 'found' : 'queued' });
  }

  const { rows, leftOut } = scopeWork(input.sprints, input);
  const attached = new Set<string>();
  const items = input.loaded ? rows.map(row => {
    const asks = input.requests.filter(r => row.phaseId !== 'done' && r.sprintId && row.sprintIds?.includes(r.sprintId) && !attached.has(r.id));
    asks.forEach(r => attached.add(r.id));
    const item = deliverable(row, asks);
    if (row.kind === 'interface' && item.state !== 'done' && row.sprintIds?.some(id => blockedSprints.includes(id))) item.state = 'blocked';
    (item.state === 'done' ? done : item.state === 'blocked' ? needs : item.state === 'unresolved' ? unresolved : running).push(item);
    return { ...item, repeated: row.repeated };
  }) : [];
  // Decisions for finished work, or with no matching assignment, remain actionable.
  for (const r of input.requests) {
    if (!attached.has(r.id)) needs.push({ id: 'request:' + r.id, state: 'blocked', title: r.title, who: r.who, route: r.route, request: true, conversation: r.conversation, stage: r.sprintName });
  }
  const left: ProgressItem[] = leftOut.map((x, i) => ({ id: 'left:' + i, state: 'deferred', title: x.label, leftKind: x.kind, answer: x.answer, component: x.component, asYouGo: x.asYouGo }));
  const groups: ProgressGroup[] = ([['needs', needs], ['running', running], ['unresolved', unresolved], ['done', done], ['left', left]] as const)
    .filter(([, group]) => group.length).map(([id, group]) => ({ id, items: group }));
  const executable = items.filter(x => x.reason !== 'unmapped' && x.reason !== 'documentation' && x.reason !== 'documented' && x.reason !== 'deferred');
  return { ...(input.decision && { decision: input.decision }), groups, overall: summary(executable, input.agentsWorking), loading: !input.loaded };
}
