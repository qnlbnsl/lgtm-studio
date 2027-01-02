// Match the scan and saved Extras cells by their repository path. A display
// name alone is ambiguous when two packages have the same last directory.
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import type { ImportFindingOverride, ImportRepairProgress } from '@lgtm/api/work';
import type { DrawingWork, Review, LeftOutInput, MeasureId, MeasureInput, SprintInput } from './progress-model';

export type Capability = 'interface' | 'tests';
export interface Cell { kind: Capability; component: string; timing: Timing }
export interface Estimate { kind: Capability; component: string; low: number; high: number }
export interface Part {
  kind?: Capability; component?: string; testingStage?: string; runState?: string; acceptanceStale?: boolean;
  sharedComponents?: readonly string[]; inventoryPending?: boolean; agreedScreens?: number;
  sprintId: string; directory: string; suite: string; screenId?: string; componentId?: string;
  screensBuilt?: MeasureInput; screensRecorded?: MeasureInput; screensVerified?: MeasureInput;
  componentsBuilt?: MeasureInput; componentsRecorded?: MeasureInput; componentsVerified?: MeasureInput;
  testsMapped?: MeasureInput; testsRun?: MeasureInput;
}
/** An assignment that owns a part of an interface path. Its finished tasks, without the reviews, stand for its built screens. */
export interface BuildWork { sprintId: string; component: string; tasks?: MeasureInput }
export interface Decision { suites: readonly string[] }
export interface ComponentReuse {
  linkedOccurrences: number;
  localOverrides: number;
  unresolvedFamilies: readonly { id: string; reason: string; source: string; screens: readonly string[] }[];
}
export interface Scope {
  reuse?: ComponentReuse;
  reviewBlocked?: boolean | undefined; reviewRetryable?: boolean | undefined; reviewProblem?: string | undefined;
  reviewManifest?: string | undefined; findingOverrides?: readonly ImportFindingOverride[] | undefined;
  reviews?: readonly Review[]; repairs?: readonly ImportRepairProgress[]; delivery?: string; drawing?: readonly DrawingWork[];
  decision?: Decision;
  emptyScreenSprintIds?: readonly string[];
  parts: readonly Part[]; buildWork?: readonly BuildWork[]; estimates: Estimate[]; cells: Cell[]; leftOut: LeftOutInput[];
}
export interface Work extends SprintInput {
  kind?: Capability; component?: string; estimate?: Estimate;
  reason?: 'pending' | 'unmapped'; stale?: boolean; testingStage?: string; runState?: string;
  sharedRuns?: MeasureInput;
  sharedSuites?: Map<string, { mapped?: number; run?: number }>;
  /** The assets that an earlier row already counts. */
  repeated?: Measures;
  measures?: Measures;
  buildTasks?: MeasureInput;
  /** The screens that the deliverable agrees to, while its team has not listed them. */
  agreedScreens?: number;
}
export type Measures = Partial<Record<MeasureId, MeasureInput>>;

function display(path: string) {
  const words = (path.split('/').filter(Boolean).pop() ?? path).replace(/[-_]+/g, ' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
}

function merge(a: MeasureInput | undefined, b: MeasureInput) {
  if (!a) return b;
  const totalKnown = a.totalKnown && b.totalKnown;
  return { count: a.count + b.count, totalKnown, total: totalKnown ? a.total + b.total : 0 };
}

function add(measures: Measures, part: Part) {
  const include = (id: MeasureId, m?: MeasureInput) => { if (m) measures[id] = merge(measures[id], m); };
  include('screens_built', part.screensBuilt);
  include('screens_recorded', part.screensRecorded);
  include('screens_verified', part.screensVerified);
  include('components_built', part.componentsBuilt);
  include('components_recorded', part.componentsRecorded);
  include('components_verified', part.componentsVerified);
  include('tests_mapped', part.testsMapped);
  include('tests_run', part.testsRun);
}

// Each package shows the suite's status. Its first selected row also shows
// the shared counts, separate from any executions mapped to individual files.
function addSharedSuite(row: Work, part: Part, showCounts: boolean) {
  row.testingStage = part.testingStage;
  row.runState = part.runState;
  row.sharedSuites ??= new Map();
  const counts = row.sharedSuites.get(part.suite) ?? {};
  if (showCounts) {
    if (part.testsMapped) counts.mapped = (counts.mapped ?? 0) + part.testsMapped.count;
    if (part.testsRun) {
      counts.run = (counts.run ?? 0) + part.testsRun.count;
    }
    // Only the first owner contributes this run to the whole import.
    // Missing measurements keep its total unknown until the runner reports.
    row.sharedRuns = merge(row.sharedRuns, part.testsRun ?? { count: 0, total: 0, totalKnown: false });
  }
  row.sharedSuites.set(part.suite, counts);
}

const unique = <T>(items: T[]) => items.length === 1 ? items[0] : undefined;
const norm = (s: string) => s.toLowerCase().replace(/[^\p{L}\p{N}/]+/gu, ' ').trim();
const names = (s: string, path: string) => [path, display(path)].some(p => !!norm(p) && (' ' + norm(s) + ' ').includes(' ' + norm(p) + ' '));
const interfacePart = (p: Part) => !!(p.screensRecorded || p.componentsRecorded);
const namedPart = (s: SprintInput): Capability | undefined => {
  if (/\b(tests?|testing|suites?)\b/i.test(s.name)) return 'tests';
  if (/\b(screens?|interface|ui|mockups?)\b/i.test(s.name)) return 'interface';
};

/** A saved grid replaces the coarse exclusions. Preview permission follows the grid. */
export function scopeWork(sprints: SprintInput[], scope: Scope) {
  const { cells, estimates, parts, decision } = scope;
  const saved = !!decision || cells.length > 0;
  const leftOut = scope.leftOut.filter(x => !saved || x.kind === 'product');
  const deferred = new Map(scope.leftOut.filter(x => x.kind === 'interface').map(x => [x.label, x.answer]));
  const work = new Map<string, Work>();
  const accounted = new Set<string>();
  for (const kind of ['interface', 'tests'] as const) {
    const grid = cells.filter(x => x.kind === kind);
    const paths = [...new Set((saved ? grid : estimates.filter(e => e.kind === kind)).map(x => x.component))];
    const label = (path: string) => paths.filter(p => display(p) === display(path)).length > 1 ? path : display(path);
    const matches = (text: string) => unique(paths.filter(p => names(text, p)));
    const now = new Set(grid.filter(c => c.timing === Timing.NOW).map(c => c.component));
    const excluded = (component?: string) => saved && (!now.size ||
      (component !== undefined && paths.includes(component) && !now.has(component)));
    const ownerOf = (dir: string) => paths.filter(p => p === dir || dir.startsWith(p + '/')).sort((a,b) => b.length - a.length)[0];
    const skipped = leftOut.some(x => x.kind === kind);
    const candidates = sprints.filter(s => namedPart(s) === kind && !parts.some(p => p.sprintId === s.id && (kind === 'tests' ? interfacePart(p) : p.testsMapped)));
    const ofKind = parts.filter(p => p.kind ? p.kind === kind : kind === 'tests' ? !!p.testsMapped : interfacePart(p));
    const documentation = new Map(ofKind.filter(p => kind === 'tests' && p.component && !p.suite &&
      (p.testingStage === 'documentation' || p.testingStage === 'documented')).map(p => [p.component, p.testingStage]));
    const assets = new Map<string, { rows: Work[]; part: Part }>();
    // A named assignment can establish ownership for another review of
    // the same page whose combined inventory has no path of its own.
    const assigned = new Map<string, string>();
    for (const part of ofKind) {
      if (part.screenId && part.component && !excluded(part.component) && !assigned.has(part.screenId)) assigned.set(part.screenId, part.component);
    }
    const attach = (row: Work, sp: SprintInput) => {
      if (row.sprintIds?.includes(sp.id)) return;
      accounted.add(sp.id);
      // A paused assignment takes precedence over activity in the same cell.
      const priority = (phase: string) => ['paused', 'blocked'].includes(phase) ? 3 : phase === 'done' ? 0 : phase === 'queued' ? 1 : 2;
      if (!row.sprintIds || priority(sp.phaseId) > priority(row.phaseId)) {
        row.phaseId = sp.phaseId;
        row.stage = sp.stage;
      }
      (row.sprintIds ??= []).push(sp.id);
    };
    const ensure = (component?: string, sp?: SprintInput, suite = '') => {
      const key = kind + ':' + (component !== undefined ? 'component:' + component : sp ? 'sprint:' + sp.id : 'suite:' + suite);
      let row = work.get(key);
      if (!row) {
        row = {
          id: key, name: component !== undefined ? label(component) : sp?.name ?? suite,
          stage: '', phaseId: 'queued', kind, component,
          estimate: estimates.find(e => e.kind === kind && e.component === component),
        };
        work.set(key, row);
      }
      if (sp) attach(row, sp);
      return row;
    };
    for (const c of grid) {
      const answer = kind === 'interface' && c.timing === Timing.NOW ? deferred.get(c.component) : undefined;
      if (c.timing === Timing.NOW && !answer) ensure(c.component).testingStage = documentation.get(c.component);
      else leftOut.push({ kind, label: label(c.component), answer: answer ?? '', component: true, asYouGo: c.timing === Timing.AS_YOU_GO });
    }
    for (const part of ofKind) {
      if (documentation.has(part.component)) continue;
      const sp = sprints.find(s => s.id === part.sprintId);
      // A confirmed decision uses exact component paths. A title or suite
      // name cannot turn an unknown owner into a completed selected cell.
      const shared = kind === 'tests' && part.sharedComponents?.length ? part.sharedComponents : undefined;
      const exact = shared ? undefined : part.component || ownerOf(part.directory) || (part.screenId ? assigned.get(part.screenId) : undefined);
      const component = saved ? exact : exact ?? matches(part.suite) ?? (sp && matches(sp.name)) ?? unique(paths);
      if (skipped || excluded(component) || (kind === 'interface' && component && deferred.has(component)) || (kind === 'tests' && decision && !decision.suites.includes(part.suite))) {
        if (sp) accounted.add(sp.id);
        continue;
      }
      if (shared) {
        const owners = grid.filter(c => now.has(c.component) && shared.includes(c.component));
        owners.forEach((owner, index) => addSharedSuite(ensure(owner.component, sp), part, index === 0));
        continue;
      }
      if (part.inventoryPending) {
        // An unfinished inventory keeps the assignment pending even if
        // another part of the same assignment has no mapped owner.
        const row = ensure(undefined, sp, part.sprintId);
        row.reason = 'pending';
        if (part.agreedScreens) row.agreedScreens = part.agreedScreens;
        continue;
      }
      if (saved && (!component || !now.has(component))) {
        const row = ensure(undefined, sp, part.suite || part.sprintId || part.screenId || part.componentId);
        row.reason ??= kind === 'interface' ? 'unmapped' : 'pending';
        continue;
      }
      const asset = part.screenId ? 'screen:' + part.screenId : part.componentId && 'component:' + part.componentId;
      const previous = asset && assets.get(asset);
      const row = previous && !component ? previous.rows[0]! : ensure(component, sp, part.suite || part.sprintId);
      if (part.acceptanceStale) row.stale = true;
      if (previous) {
        // Shared inventories can require the same asset to pass two checks.
        // It has one unit of weight and needs evidence for both assignments.
        if (sp) attach(row, sp);
        if (!previous.rows.includes(row)) previous.rows.push(row);
        const measures = part.componentId ? ['componentsBuilt', 'componentsRecorded', 'componentsVerified'] as const : ['screensBuilt', 'screensRecorded', 'screensVerified'] as const;
        for (const key of measures) {
          const a = previous.part[key], b = part[key];
          if (!a || !b) continue;
          previous.part[key] = { count: Math.min(a.count, b.count), total: 1, totalKnown: a.totalKnown && b.totalKnown };
        }
      } else {
        if (part.testingStage) {
          row.testingStage = part.testingStage;
          row.runState = part.runState;
        }
        if (asset) assets.set(asset, { rows: [row], part: { ...part } });
        else add(row.measures ??= {}, part);
      }
    }
    for (const { rows, part } of assets.values()) {
      for (const [index, row] of rows.entries()) {
        add(row.measures ??= {}, part);
        if (index > 0) add(row.repeated ??= {}, part);
      }
    }
    // The server names the assignments of a row, so their tasks never count again as separate work.
    if (kind === 'interface') for (const { sprintId, component, tasks } of scope.buildWork ?? []) {
      const row = work.get(kind + ':component:' + component);
      if (!row) continue;
      const sp = sprints.find(s => s.id === sprintId);
      if (sp) attach(row, sp);
      if (tasks) row.buildTasks = merge(row.buildTasks, tasks);
    }
    for (const sp of candidates) {
      // A title mentioning screens or tests cannot override an explicit empty inventory.
      if (accounted.has(sp.id) || scope.emptyScreenSprintIds?.includes(sp.id)) continue;
      // A separately approved design or guide keeps its own task counts.
      // Only actual screen assignments can add measures after Skip previews.
      if (saved && deferred.size && (kind === 'interface' || !now.size)) continue;
      const component = matches(sp.name) ?? unique(paths);
      // The guide has its own assignment and counts. Never absorb it into
      // a documentation row merely because the sprint title mentions tests.
      if (documentation.has(component) || (documentation.size && !component && !decision?.suites.length)) continue;
      if (skipped || excluded(component)) { accounted.add(sp.id); continue; }
      const row = ensure(component, sp);
      if (!row.measures || (saved && !component)) row.reason = 'pending';
    }
  }
  const rows: Work[] = [...work.values()];
  for (const sp of sprints) if (!accounted.has(sp.id)) rows.push({ ...sp, sprintIds: [sp.id] });
  return { rows, leftOut };
}
