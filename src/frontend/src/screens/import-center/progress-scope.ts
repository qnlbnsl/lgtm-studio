// Match the scan and saved Extras cells by their repository path. A display
// name alone is ambiguous when two packages have the same last directory.
import type { LeftOutInput, MeasureId, MeasureInput, SprintInput } from './progress-model';

export type Capability = 'interface' | 'tests';
export interface Cell { kind: Capability; component: string; selected: boolean; asYouGo?: boolean }
export interface Estimate { kind: Capability; component: string; low: number; high: number }
export interface Part {
  kind?: Capability; component?: string; testingStage?: string; runState?: string; acceptanceStale?: boolean;
  sprintId: string; directory: string; suite: string; screenId?: string; componentId?: string;
  screensRecorded?: MeasureInput; screensVerified?: MeasureInput;
  componentsRecorded?: MeasureInput; componentsVerified?: MeasureInput;
  testsMapped?: MeasureInput; testsRun?: MeasureInput;
}
export interface Decision { path: 'go' | 'skip' | 'now'; tests: boolean; screens: boolean; suites: readonly string[] }
export interface Scope {
  decision?: Decision;
  parts: readonly Part[]; estimates: Estimate[]; cells: Cell[]; leftOut: LeftOutInput[];
}
export interface Work extends SprintInput {
  kind?: Capability; component?: string; estimate?: Estimate;
  pending?: boolean; stale?: boolean; testingStage?: string; runState?: string;
  measures?: Partial<Record<MeasureId, MeasureInput>>;
}

function display(path: string) {
  const words = (path.split('/').filter(Boolean).pop() ?? path).replace(/[-_]+/g, ' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
}

function merge(a: MeasureInput | undefined, b: MeasureInput) {
  if (!a) return b;
  const totalKnown = a.totalKnown && b.totalKnown;
  return { count: a.count + b.count, totalKnown, total: totalKnown ? a.total + b.total : 0 };
}

function add(work: Work, part: Part) {
  const measures = work.measures ??= {};
  const include = (id: MeasureId, m?: MeasureInput) => { if (m) measures[id] = merge(measures[id], m); };
  include('screens_recorded', part.screensRecorded);
  include('screens_verified', part.screensVerified);
  include('components_recorded', part.componentsRecorded);
  include('components_verified', part.componentsVerified);
  include('tests_mapped', part.testsMapped);
  include('tests_run', part.testsRun);
}

const unique = <T>(items: T[]) => items.length === 1 ? items[0] : undefined;
const norm = (s: string) => s.toLowerCase().replace(/[^\p{L}\p{N}/]+/gu, ' ').trim();
const names = (s: string, path: string) => [path, display(path)].some(p => !!norm(p) && (' ' + norm(s) + ' ').includes(' ' + norm(p) + ' '));
const interfacePart = (p: Part) => !!(p.screensRecorded || p.componentsRecorded);
const namedPart = (s: SprintInput): Capability | undefined => {
  if (/\b(tests?|testing|suites?)\b/i.test(s.name)) return 'tests';
  if (/\b(screens?|interface|ui|mockups?)\b/i.test(s.name)) return 'interface';
};

/** A saved grid replaces the two coarse exclusions. An absent cell was never offered. */
export function scopeWork(sprints: SprintInput[], scope: Scope) {
  const { cells, estimates, parts, decision } = scope;
  const saved = !!decision || cells.length > 0;
  const leftOut = scope.leftOut.filter(x => !saved || x.kind === 'product');
  const work = new Map<string, Work>();
  const accounted = new Set<string>();
  for (const kind of ['interface', 'tests'] as const) {
    const grid = cells.filter(x => x.kind === kind);
    const paths = [...new Set((saved ? grid : estimates.filter(e => e.kind === kind)).map(x => x.component))];
    const label = (path: string) => paths.filter(p => display(p) === display(path)).length > 1 ? path : display(path);
    const matches = (text: string) => unique(paths.filter(p => names(text, p)));
    const excluded = (component?: string) => saved && (!grid.some(c => c.selected) ||
      (component !== undefined && grid.some(c => !c.selected && c.component === component)));
    const ownerOf = (dir: string) => paths.filter(p => p === dir || dir.startsWith(p + '/')).sort((a,b) => b.length - a.length)[0];
    const skipped = leftOut.some(x => x.kind === kind);
    const candidates = sprints.filter(s => namedPart(s) === kind && !parts.some(p => p.sprintId === s.id && (kind === 'tests' ? interfacePart(p) : p.testsMapped)));
    const ofKind = parts.filter(p => p.kind ? p.kind === kind : kind === 'tests' ? !!p.testsMapped : interfacePart(p));
    const documentation = new Map(ofKind.filter(p => kind === 'tests' && p.component && !p.suite &&
      (p.testingStage === 'documentation' || p.testingStage === 'documented')).map(p => [p.component, p.testingStage]));
    const assets = new Map<string, { row: Work; part: Part }>();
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
      if (c.selected) ensure(c.component).testingStage = documentation.get(c.component);
      else leftOut.push({ kind, label: label(c.component), answer: '', component: true, asYouGo: c.asYouGo });
    }
    for (const part of ofKind) {
      if (documentation.has(part.component)) continue;
      const sp = sprints.find(s => s.id === part.sprintId);
      // A confirmed decision uses exact component paths. A title or suite
      // name cannot turn an unknown owner into a completed selected cell.
      const exact = part.component || ownerOf(part.directory);
      const component = saved ? exact : exact ?? matches(part.suite) ?? (sp && matches(sp.name)) ?? unique(paths);
      if (skipped || excluded(component) || (kind === 'tests' && decision && !decision.suites.includes(part.suite))) {
        if (sp) accounted.add(sp.id);
        continue;
      }
      if (saved && !grid.some(c => c.selected && c.component === component)) {
        const pending = ensure(undefined, sp, part.suite || part.sprintId);
        pending.pending = true;
        continue;
      }
      const asset = part.screenId ? 'screen:' + part.screenId : part.componentId && 'component:' + part.componentId;
      const previous = asset && assets.get(asset);
      if (previous) {
        // Shared inventories can require the same asset to pass two checks.
        // It has one unit of weight and needs evidence for both assignments.
        if (sp) attach(previous.row, sp);
        if (part.acceptanceStale) previous.row.stale = true;
        const measures = part.componentId ? ['componentsRecorded', 'componentsVerified'] as const : ['screensRecorded', 'screensVerified'] as const;
        for (const key of measures) {
          const a = previous.part[key]!, b = part[key]!;
          previous.part[key] = { count: Math.min(a.count, b.count), total: 1, totalKnown: a.totalKnown && b.totalKnown };
        }
      } else {
        const row = ensure(component, sp, part.suite || part.sprintId);
        if (part.acceptanceStale) row.stale = true;
        if (part.testingStage) {
          row.testingStage = part.testingStage;
          row.runState = part.runState;
        }
        if (asset) assets.set(asset, { row, part: { ...part } });
        else add(row, part);
      }
    }
    for (const { row, part } of assets.values()) add(row, part);
    for (const sp of candidates) {
      if (accounted.has(sp.id)) continue;
      const component = matches(sp.name) ?? unique(paths);
      // The guide has its own assignment and counts. Never absorb it into
      // a documentation row merely because the sprint title mentions tests.
      if (documentation.has(component) || (documentation.size && !component && !decision?.suites.length)) continue;
      if (skipped || excluded(component)) { accounted.add(sp.id); continue; }
      const row = ensure(component, sp);
      if (!row.measures || (saved && !component)) row.pending = true;
    }
  }
  const rows: Work[] = [...work.values()];
  for (const sp of sprints) if (!accounted.has(sp.id)) rows.push({ ...sp, sprintIds: [sp.id] });
  return { rows, leftOut };
}
