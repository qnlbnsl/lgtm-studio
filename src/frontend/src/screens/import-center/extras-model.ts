// What the Extras step of the Import center shows: one cell for each component and each kind of extra, and the estimate of
// a selection. Only elapsed time and complexity are estimated. The cells come from the scan of the repository
// (ImportPartEstimate in the contract), or from extras-sample.ts in sample mode.
import { ImportPart, type ArchitectureComponent, type ImportPartEstimate } from '@lgtm/api/checkouts';

/** The two kinds of extra. */
export type Cap = 'tests' | 'ui';
export const CAPS: Cap[] = ['tests', 'ui'];
export type Level = 1 | 2 | 3 | 4 | 5;

/** The range of elapsed time of one extra, in minutes, with its complexity and what it was counted from. */
export interface Estimate { level: Level; low: number; high: number; count: number }
/** A cell holds an estimate, or says why it has none: the component has nothing of that kind, or its count is partial. */
export type Cell = { estimate: Estimate } | { absent: 'none' | 'partial' };
export interface ExtrasComponent { name: string; path: string; shared: boolean; tests: Cell; ui: Cell }

export const keyOf = (component: ExtrasComponent, cap: Cap): string => component.path + ':' + cap;
export const estimateOf = (cell: Cell): Estimate | undefined => 'estimate' in cell ? cell.estimate : undefined;

const toLevel = (n: number): Level => (n >= 5 ? 5 : n <= 1 ? 1 : n) as Level;
const cellOf = (estimates: ImportPartEstimate[], part: ImportPart, component: ArchitectureComponent): Cell => {
  const found = estimates.find(e => e.part === part && e.component === component.name);
  return found
    ? { estimate: { level: toLevel(found.complexity), low: found.minutesLow, high: found.minutesHigh, count: found.count } }
    : { absent: component.countsPartial ? 'partial' : 'none' };
};

const humanize = (path: string): string => {
  const last = path.split('/').filter(Boolean).pop() ?? path;
  const words = last.replace(/[-_]+/g, ' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
};

/** The grid of a scan: a row for each component that has an estimate or a partial count of tests or screens. */
export function componentsOf(components: ArchitectureComponent[], estimates: ImportPartEstimate[]): ExtrasComponent[] {
  return components
    .map(c => ({ name: humanize(c.name), path: c.name, shared: false, tests: cellOf(estimates, ImportPart.TESTS, c), ui: cellOf(estimates, ImportPart.INTERFACE, c) }))
    .filter(c => estimateOf(c.tests) || estimateOf(c.ui) || 'absent' in c.tests && c.tests.absent === 'partial' || 'absent' in c.ui && c.ui.absent === 'partial');
}

/** One selected cell. */
export interface Item { component: ExtrasComponent; cap: Cap; estimate: Estimate }

/** The estimate of a selection. */
export interface Combined { items: Item[]; low: number; high: number; level: Level; agents: number; drivers: Item[] }

/** The selected cells in the order of the grid. */
export function itemsOf(components: ExtrasComponent[], selected: ReadonlySet<string>): Item[] {
  return components.flatMap(component => CAPS.flatMap(cap => {
    const estimate = estimateOf(component[cap]);
    return estimate && selected.has(keyOf(component, cap)) ? [{ component, cap, estimate }] : [];
  }));
}

/**
 * Agents work side by side, so the elapsed time is the longest piece plus a third of the rest, rounded to five minutes.
 * The complexity is the largest of the pieces, and one more when more than three are selected.
 */
export function combine(items: Item[]): Combined | null {
  if (!items.length) return null;
  const par = (values: number[]) => {
    const longest = Math.max(...values);
    return Math.round((longest + 0.3 * (values.reduce((a, b) => a + b, 0) - longest)) / 5) * 5;
  };
  const level = Math.min(5, Math.max(...items.map(i => i.estimate.level)) + (items.length > 3 ? 1 : 0)) as Level;
  return {
    items, level, agents: Math.min(items.length, 4),
    low: Math.max(1, par(items.map(i => i.estimate.low))), high: Math.max(par(items.map(i => i.estimate.high)), 1),
    drivers: items.slice().sort((a, b) => b.estimate.high - a.estimate.high).slice(0, 3),
  };
}

/** A time as the mockups write it: minutes up to an hour and a half, hours with one decimal above. */
export function duration(low: number, high: number): string {
  if (high <= 90) return `${low}–${high} min`;
  const hours = (minutes: number) => String(Math.round(minutes / 6) / 10).replace(/\.0$/, '');
  return `${hours(low)}–${hours(high)} h`;
}
