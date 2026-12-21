// Match the scan and saved Extras cells by their repository path. A display
// name alone is ambiguous when two packages have the same last directory.
import type { LeftOutInput, MeasureId, MeasureInput, SprintInput } from './progress-model';

export type Capability = 'interface' | 'tests';
export interface Cell { kind: Capability; component: string; selected: boolean; asYouGo?: boolean }
export interface Estimate { kind: Capability; component: string; low: number; high: number }
export interface Part {
  sprintId: string; directory: string; suite: string; screenId?: string;
  screensRecorded?: MeasureInput; screensVerified?: MeasureInput;
  testsMapped?: MeasureInput; testsRun?: MeasureInput;
}
export interface Scope {
  parts: readonly Part[]; estimates: Estimate[]; cells: Cell[]; leftOut: LeftOutInput[];
}
export interface Work extends SprintInput {
  kind?: Capability; component?: string; estimate?: Estimate;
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
  include('tests_mapped', part.testsMapped);
  include('tests_run', part.testsRun);
}

const unique = <T>(items: T[]) => items.length === 1 ? items[0] : undefined;
const norm = (s: string) => s.toLowerCase().replace(/[^\p{L}\p{N}/]+/gu, ' ').trim();
const names = (s: string, path: string) => [path, display(path)].some(p => !!norm(p) && (' ' + norm(s) + ' ').includes(' ' + norm(p) + ' '));
const namedPart = (s: SprintInput): Capability | undefined => {
  if (/\b(tests?|testing|suites?)\b/i.test(s.name)) return 'tests';
  if (/\b(screens?|interface|ui|mockups?)\b/i.test(s.name)) return 'interface';
};

/** A saved grid replaces the two coarse exclusions. An absent cell was never offered. */
export function scopeWork(sprints: SprintInput[], scope: Scope) {
  const { cells, estimates, parts } = scope;
  const leftOut = scope.leftOut.filter(x => !cells.length || x.kind === 'product');
  const work = new Map<string, Work>();
  const accounted = new Set<string>();
  for (const kind of ['interface', 'tests'] as const) {
    const grid = cells.filter(x => x.kind === kind);
    const paths = [...new Set((cells.length ? grid : estimates.filter(e => e.kind === kind)).map(x => x.component))];
    const label = (path: string) => paths.filter(p => display(p) === display(path)).length > 1 ? path : display(path);
    const matches = (text: string) => unique(paths.filter(p => names(text, p)));
    const selected = (component?: string) => !cells.length || grid.some(c => c.selected && c.component === component);
    const ownerOf = (dir: string) => paths.filter(p => p === dir || dir.startsWith(p + '/')).sort((a,b) => b.length - a.length)[0];
    const skipped = leftOut.some(x => x.kind === kind);
    const candidates = sprints.filter(s => namedPart(s) === kind && !parts.some(p => p.sprintId === s.id && (kind === 'tests' ? p.screensRecorded : p.testsMapped)));
    const ofKind = parts.filter(p => kind === 'tests' ? !!p.testsMapped : !!p.screensRecorded);
    const screens = new Map<string, { row: Work; part: Part }>();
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
      if (c.selected) ensure(c.component);
      else leftOut.push({ kind, label: label(c.component), answer: '', component: true, asYouGo: c.asYouGo });
    }
    for (const part of ofKind) {
      let sp = sprints.find(s => s.id === part.sprintId);
      if (sp) accounted.add(sp.id);
      if (skipped) continue;
      // Use the deepest containing directory before trying an assignment name.
      const component = ownerOf(part.directory) ?? matches(part.suite) ?? (sp && matches(sp.name))
        ?? (part.screenId ? matches(part.screenId) : undefined)
        ?? (kind === 'interface' || !part.directory ? unique(paths) : undefined);
      if (!selected(component)) continue;
      sp ??= unique(candidates.filter(s => (component !== undefined && matches(s.name) === component) || (!!part.suite && names(s.name, part.suite))));
      sp ??= unique(candidates.filter(s => matches(s.name) === undefined));
      const previous = part.screenId && screens.get(part.screenId);
      if (previous) {
        // Shared inventories can require the same screen to pass two checks.
        // It has one unit of weight and needs evidence for both assignments.
        if (sp) attach(previous.row, sp);
        for (const key of ['screensRecorded', 'screensVerified'] as const) {
          const a = previous.part[key]!, b = part[key]!;
          previous.part[key] = { count: Math.min(a.count, b.count), total: 1, totalKnown: a.totalKnown && b.totalKnown };
        }
      } else {
        const row = ensure(component, sp, part.suite);
        if (part.screenId) screens.set(part.screenId, { row, part: { ...part } });
        else add(row, part);
      }
    }
    for (const { row, part } of screens.values()) add(row, part);
    for (const sp of candidates) {
      if (accounted.has(sp.id)) continue;
      const component = matches(sp.name) ?? unique(paths);
      if (skipped || !selected(component)) accounted.add(sp.id);
      else if (component !== undefined && (cells.length || kind === 'interface' || ofKind.length)) ensure(component, sp);
    }
  }
  const rows: Work[] = [...work.values()];
  for (const sp of sprints) if (!accounted.has(sp.id)) rows.push({ ...sp, sprintIds: [sp.id] });
  return { rows, leftOut };
}
