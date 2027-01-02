// The row of each deliverable: what is built and what an automatic check passed. See ./plan.tsx.
//
// A screen or a component state counts for the deliverable that owns it. The server does not say which of several
// deliverables owns a screen of one interface path, so their finished tasks stand for the built screens, and each of
// them shows the checks of all its screens as shared.
import { scopeWork, type Part, type Scope, type Work } from './progress-scope.ts';
import type { MeasureId, MeasureInput, SprintInput } from './progress-model';

export type Unit = 'screens' | 'components' | 'tests' | 'tasks';
/** A count without a total is one whose total is not known yet. */
export interface Count { done: number; total?: number; unit: Unit; shared?: true }
export interface PlanRow { sprintId: string; number: number; title: string; built: Count[]; checked: Count[]; review: string | undefined; submitted: boolean }

const count = (unit: Unit, m: MeasureInput | undefined, shared = false): Count[] =>
  !m || m.totalKnown && !m.total ? [] : [{ unit, done: m.count, ...(m.totalKnown && { total: m.total }), ...(shared && { shared: true as const }) }];

const FIELDS = {
  screens_built: 'screensBuilt', screens_recorded: 'screensRecorded', screens_verified: 'screensVerified',
  components_built: 'componentsBuilt', components_recorded: 'componentsRecorded', components_verified: 'componentsVerified',
  tests_mapped: 'testsMapped', tests_run: 'testsRun',
} as const satisfies Record<MeasureId, keyof Part>;

/** The measures of the parts that name this assignment themselves. */
function direct(parts: readonly Part[]): Work['measures'] {
  const sum: NonNullable<Work['measures']> = {};
  for (const part of parts) for (const [id, field] of Object.entries(FIELDS) as [MeasureId, (typeof FIELDS)[MeasureId]][]) {
    const found = part[field], old = sum[id];
    // Before its team lists the work, only the number of screens in the deliverable can be shown.
    if (!found || part.inventoryPending && !(part.agreedScreens && id.startsWith('screens_'))) continue;
    const m = part.inventoryPending ? { ...found, total: part.agreedScreens!, totalKnown: true } : found;
    const totalKnown = m.totalKnown && (old?.totalKnown ?? true);
    sum[id] = { count: m.count + (old?.count ?? 0), totalKnown, total: totalKnown ? m.total + (old?.total ?? 0) : 0 };
  }
  return sum;
}

const both = (built: Count[], checked: Count[]) => ({ built, checked });

function interfaceCounts(sprintId: string, row: Work, scope: Scope) {
  const owners = (scope.buildWork ?? []).filter(w => w.component === row.component);
  const out = both([], []);
  for (const unit of ['components', 'screens'] as const) {
    // Only an assignment with screens carries its tasks.
    const mine = owners.filter(w => (unit === 'screens') === !!w.tasks);
    const ids = owners.length ? mine.map(w => w.sprintId) : row.sprintIds ?? [];
    if (!ids.includes(sprintId)) continue;
    const shared = new Set(ids).size > 1;
    const tasks = mine.find(w => w.sprintId === sprintId)?.tasks;
    if (shared && tasks) out.built.push(...count('tasks', tasks));
    else out.built.push(...count(unit, row.measures?.[`${unit}_built`] ?? row.measures?.[`${unit}_recorded`], shared));
    out.checked.push(...count(unit, row.measures?.[`${unit}_verified`], shared));
  }
  return out;
}

function testCounts(row: Work) {
  const shared = (row.sprintIds?.length ?? 0) > 1;
  if (row.sharedSuites) {
    const known = [...row.sharedSuites.values()];
    const total = (key: 'mapped' | 'run') => known.some(x => x[key] !== undefined)
      ? { count: known.reduce((n, x) => n + (x[key] ?? 0), 0), total: 0, totalKnown: false } : undefined;
    return both(count('tests', total('mapped'), shared), count('tests', total('run'), shared));
  }
  return both(count('tests', row.measures?.tests_mapped, shared), count('tests', row.measures?.tests_run, shared));
}

/** One row for each deliverable, in the order of its number. */
export function planRows(sprints: SprintInput[], scope: Scope): PlanRow[] {
  const { rows } = scopeWork(sprints, scope);
  // Review assignments cover the complete candidate. They have their own
  // numbers and may span more than one deliverable.
  const reviews = scope.reviews ?? [];
  const review = scope.reviewBlocked || reviews.some(r => r.state === 'blocked') ? 'blocked'
    : reviews.length && reviews.every(r => r.state === 'done') ? (reviews.some(r => r.overridden) ? 'overridden' : 'done')
    : reviews.some(r => r.state === 'running') ? 'running'
    : reviews.some(r => r.state === 'answered') ? 'answered'
    : !reviews.length && scope.delivery === 'done' ? undefined : 'queued';
  return [...sprints].sort((a, b) => (a.number ?? 0) - (b.number ?? 0)).map((sprint, i) => {
    const { id: sprintId, number = i + 1, name: title } = sprint;
    const own = direct(scope.parts.filter(p => p.sprintId === sprintId)) ?? {};
    const attached = rows.filter(row => row.sprintIds?.includes(sprintId));
    const out = both([], []);
    const add = (more: typeof out) => { out.built.push(...more.built); out.checked.push(...more.checked); };
    if (own.components_recorded || own.screens_recorded) for (const unit of ['components', 'screens'] as const) {
      add(both(count(unit, own[`${unit}_built`] ?? own[`${unit}_recorded`]), count(unit, own[`${unit}_verified`])));
    } else for (const row of attached) if (row.kind === 'interface') add(interfaceCounts(sprintId, row, scope));
    if (own.tests_mapped || own.tests_run) add(both(count('tests', own.tests_mapped), count('tests', own.tests_run)));
    else for (const row of attached) if (row.kind === 'tests') add(testCounts(row));
    // Work without measured parts, such as the repository guide, counts its tasks.
    if (!out.built.length && sprint.counts?.total) out.built.push({ ...sprint.counts, unit: 'tasks' });
    return { sprintId, number, title, ...out, review, submitted: sprint.phaseId === 'done' };
  });
}
