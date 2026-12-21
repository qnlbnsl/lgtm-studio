// What the Import step shows, as plain data. See ./progress.tsx and docs/specs/2026-12-20-import-wizard/mockups/progress.html.
//
// The work of an import project comes from four places that the server already provides:
// - the discovery parts of the project (`importDiscovery`),
// - the sprints of the project, which are its deliverables, with the counts of their tasks that are not dropped,
// - the open requests of the project, which are the owner's questions and decisions,
// - the counts that the server derives from its own records, and what the owner's answers left out.
// A percentage appears only beside a count whose total is known. A discovery part has no count.
import type { Id } from '../../types';

export type ItemState = 'blocked' | 'run' | 'queued' | 'found' | 'done' | 'deferred' | 'unresolved';
export type GroupId = 'needs' | 'running' | 'unresolved' | 'done' | 'left';
export type MeasureId = 'screens_recorded' | 'screens_verified' | 'tests_mapped' | 'tests_run';

/** A deliverable of the import. Its counts are the tasks that are not dropped, and are absent until the board has loaded. */
export interface SprintInput { id: Id; name: string; stage: string; phaseId: string; counts?: { done: number; total: number } }
/** An open request of the import project, with the page that answers it. */
export interface RequestInput { id: Id; title: string; route: string; who: string; sprintName?: string }
/** A discovery part. Its estimate is the elapsed-time range of the scan, when the scan gave one. */
export interface DiscoveryInput { part: string; state: string; detail: string; route: string; estimate?: { low: number; high: number } }
/** A piece of the repository that the owner's answers left out, as the server reports it. */
export interface LeftOutInput { kind: string; label: string; answer: string }
/** A count of the server, and the count that it is measured against when that count is known. */
export interface MeasureInput { count: number; total: number; totalKnown: boolean }
export interface ProgressInput {
  discovery: DiscoveryInput[]; sprints: SprintInput[]; requests: RequestInput[]; leftOut: LeftOutInput[];
  /** Absent while the server has not answered, or when it does not offer the counts. */
  measures?: Record<MeasureId, MeasureInput>;
  agentsWorking: number;
  /** Whether the project board has sent its first snapshots. Until then no total is computed. */
  loaded: boolean;
}

export interface ProgressItem {
  id: string; state: ItemState; title: string;
  /** What the item measures, and how much of it is finished. Only a sprint with tasks has both. */
  done?: number; total?: number; pct?: number;
  stage?: string; detail?: string; why?: string; who?: string;
  /** The page that opens the request, or the conversation of the part. */
  route?: string; request?: boolean;
  /** The discovery part, when the item is one. */
  part?: string; discoveryState?: string; estimate?: { low: number; high: number };
  /** The kind of a left-out item, and the answer that left it out. */
  leftKind?: string; answer?: string;
}
export interface ProgressGroup { id: GroupId; items: ProgressItem[] }
/** The tasks of the sprints that are not dropped. The percentage is absent when there are none. */
export interface Overall { pct?: number; done: number; total: number; deliverablesDone: number; deliverables: number; agents: number }
export interface MeasureRow { id: MeasureId; count: number; total?: number; pct?: number }
export interface ProgressModel { groups: ProgressGroup[]; overall: Overall | null; measures: MeasureRow[]; loading: boolean }

const OK = new Set(['reported', 'reused', 'mapped']);
const BAD = new Set(['failed', 'interrupted', 'blocked']);
const MEASURES: MeasureId[] = ['screens_recorded', 'screens_verified', 'tests_mapped', 'tests_run'];

export function buildProgress(input: ProgressInput): ProgressModel {
  const needs: ProgressItem[] = [], running: ProgressItem[] = [], unresolved: ProgressItem[] = [], done: ProgressItem[] = [];

  for (const d of input.discovery) {
    const base = { id: 'part:' + d.part, title: d.part, part: d.part, discoveryState: d.state, detail: d.detail, route: d.route || undefined, ...(d.estimate && { estimate: d.estimate }) };
    if (OK.has(d.state)) done.push({ ...base, state: 'done' });
    else if (d.state === 'partial') unresolved.push({ ...base, state: 'unresolved' });
    else if (BAD.has(d.state)) needs.push({ ...base, state: 'blocked' });
    else running.push({ ...base, state: d.state === 'working' ? 'found' : 'queued' });
  }

  // Every open request is one item of Needs you, whatever its sprint is doing.
  for (const r of input.requests) {
    needs.push({ id: 'request:' + r.id, state: 'blocked', title: r.title, who: r.who, route: r.route, request: true, ...(r.sprintName && { stage: r.sprintName }) });
  }

  if (input.loaded) {
    for (const sp of input.sprints) {
      const counted = !!sp.counts && sp.counts.total > 0;
      const item: ProgressItem = {
        id: 'sprint:' + sp.id, state: 'run', title: sp.name, stage: sp.stage,
        ...(counted && { done: sp.counts!.done, total: sp.counts!.total, pct: Math.round(sp.counts!.done / sp.counts!.total * 100) }),
      };
      if (sp.phaseId === 'done') done.push({ ...item, state: 'done' });
      else running.push({ ...item, state: sp.phaseId === 'queued' ? 'queued' : 'run' });
    }
  }

  const left: ProgressItem[] = input.leftOut.map((x, i) => ({ id: 'left:' + i, state: 'deferred', title: x.label, leftKind: x.kind, answer: x.answer }));
  const groups: ProgressGroup[] = ([['needs', needs], ['running', running], ['unresolved', unresolved], ['done', done], ['left', left]] as const)
    .filter(([, items]) => items.length).map(([id, items]) => ({ id, items }));

  let overall: Overall | null = null;
  if (input.loaded && input.sprints.length) {
    const counted = input.sprints.flatMap((x) => x.counts ? [x.counts] : []);
    const total = counted.reduce((n, x) => n + x.total, 0);
    const tasksDone = counted.reduce((n, x) => n + x.done, 0);
    overall = {
      ...(total > 0 && { pct: Math.round(tasksDone / total * 100) }), done: tasksDone, total, agents: input.agentsWorking,
      deliverablesDone: input.sprints.filter((x) => x.phaseId === 'done').length, deliverables: input.sprints.length,
    };
  }

  const measures: MeasureRow[] = [];
  for (const id of MEASURES) {
    const m = input.measures?.[id];
    if (!m || (m.count === 0 && !m.totalKnown)) continue;
    measures.push({ id, count: m.count, ...(m.totalKnown && m.total > 0 && { total: m.total, pct: Math.round(m.count / m.total * 100) }) });
  }
  return { groups, overall, measures, loading: !input.loaded };
}
