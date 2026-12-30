// What the Extras step of the Import center shows: one cell for each component and each kind of extra, and the estimate of
// a selection. Only elapsed time and complexity are estimated. The cells come from the scan of the repository
// (ImportPartEstimate in the contract).
import { ImportExtraChoice_Timing as Timing, type ImportExtraChoice } from '@lgtm/api/projects';
import { t } from '../../texts';
import { ImportPart, type ArchitectureComponent, type ImportPartEstimate } from '@lgtm/api/checkouts';
import type { GetImportExtrasInventoryResponse } from '@lgtm/api/requests';

/** The two kinds of extra. */
export type Cap = 'tests' | 'ui';
export const CAPS: Cap[] = ['tests', 'ui'];
export type Level = 1 | 2 | 3 | 4 | 5;

/** The range of elapsed time of one extra, in minutes, with its complexity and what it was counted from. */
export interface Estimate { level: Level; low: number; high: number; count: number }
/** Only a measured absence removes a cell. A partial count or a missing estimate leaves the choice available. `least` is what a partial scan found. */
export type Cell = { estimate: Estimate } | { absent: 'none' | 'partial' | 'unknown'; least?: number };
export interface ExtrasComponent { name: string; path: string; shared: boolean; database?: boolean; signIn?: boolean; tests: Cell; ui: Cell }

export const keyOf = (component: ExtrasComponent, cap: Cap): string => component.path + ':' + cap;
export const estimateOf = (cell: Cell): Estimate | undefined => 'estimate' in cell ? cell.estimate : undefined;

export interface ProductScope { paths: Set<string>; shared: Set<string>; pending: boolean; allowedParts?: ImportPart[] }
export const partOf = (cap: Cap) => cap === 'tests' ? ImportPart.TESTS : ImportPart.INTERFACE;
export const allowedCaps = (parts?: ImportPart[]) => parts ? CAPS.filter(cap => parts.includes(partOf(cap))) : CAPS;
export const eligible = (cell: Cell) => 'estimate' in cell || cell.absent !== 'none';

const toLevel = (n: number): Level => (n >= 5 ? 5 : n <= 1 ? 1 : n) as Level;
const cellOf = (estimates: ImportPartEstimate[], part: ImportPart, component: ArchitectureComponent): Cell => {
  const found = estimates.find(e => e.part === part && e.component === component.name);
  const tests = part === ImportPart.TESTS;
  if (tests ? component.testsPartial : component.screensPartial) return { absent: 'partial', least: tests ? component.tests : component.screens };
  if (found) return { estimate: { level: toLevel(found.complexity), low: found.minutesLow, high: found.minutesHigh, count: found.count } };
  const available = tests ? component.tests > 0 : component.screens > 0 || component.hasInterfaceComponents;
  return { absent: available ? 'unknown' : 'none' };
};

const humanize = (path: string): string => {
  const last = path.split('/').filter(Boolean).pop() ?? path;
  const words = last.replace(/[-_]+/g, ' ');
  return words.charAt(0).toUpperCase() + words.slice(1);
};

/** Extras and Import use the same selected folders and parts from the starting commit. */
export function offeredComponents(result: GetImportExtrasInventoryResponse) {
  if (result.productsPending || !result.inventory) return undefined;
  return componentsOf(result.inventory.components, result.inventory.estimates, {
    paths: new Set(result.componentPaths), shared: new Set(result.sharedPaths), pending: false,
    allowedParts: result.allowedParts,
  });
}

/** Products names shared paths on each card. A path is counted only once. */
export function componentsOf(components: ArchitectureComponent[], estimates: ImportPartEstimate[], scope?: ProductScope): ExtrasComponent[] {
  const rows = new Map<string, ExtrasComponent>();
  const caps = allowedCaps(scope?.allowedParts);
  const cell = (cap: Cap, c: ArchitectureComponent): Cell =>
    caps.includes(cap) ? cellOf(estimates, partOf(cap), c) : { absent: 'none' };
  for (const c of components) {
    if (scope && !scope.paths.has(c.name)) continue;
    const tests = cell('tests', c), ui = cell('ui', c);
    if (!eligible(tests) && !eligible(ui)) continue;
    rows.set(c.name, {
      name: humanize(c.name), path: c.name, shared: scope?.shared.has(c.name) ?? false, tests, ui,
      signIn: c.examples.some(path => /sign[-_]?in|login/i.test(path)),
      database: c.dependencies.some(d => /postgres|mysql|mariadb/i.test(d)),
    });
  }
  return [...rows.values()];
}

export interface ExtraRow { component: ExtrasComponent; cap: Cap; key: string; timing: Timing }

/** Every offered cell starts at Now. A saved grid has no draft, and a missing saved cell must never acquire permission. */
export function rowsOf(components: ExtrasComponent[], caps: Cap[], initial: Pick<ImportExtraChoice, 'component' | 'part' | 'timing'>[],
  draft?: ReadonlyMap<string, Timing>): ExtraRow[] {
  const choices = new Map(initial.map(c => [c.component + ':' + (c.part === ImportPart.TESTS ? 'tests' : 'ui'), c.timing]));
  return components.flatMap(component => caps.map(cap => {
    const key = keyOf(component, cap);
    const fallback = eligible(component[cap]) ? Timing.NOW : Timing.SKIP;
    const timing = draft?.get(key) ?? choices.get(key) ?? (draft ? fallback : Timing.SKIP);
    return { component, cap, key, timing };
  }));
}

/** One selected cell. */
export interface Item { component: ExtrasComponent; cap: Cap; estimate?: Estimate }

/** How many screens or tests a selection holds. A partial scan gives a lower bound, and a missing count gives none. */
export function sizeOf(items: Pick<Item, 'component' | 'cap'>[], cap: Cap): { count: number; least: boolean } {
  const cells = items.filter(i => i.cap === cap).map(i => i.component[cap]);
  return {
    count: cells.reduce((sum, cell) => sum + ('estimate' in cell ? cell.estimate.count : cell.least ?? 0), 0),
    least: cells.some(cell => !('estimate' in cell)),
  };
}

/** How many agents work side by side when the owner chose no number, as the server decides it. */
export const DEFAULT_AGENTS = 4;

/**
 * The elapsed time of a selection. Agents share the work beside the longest extra, and a fifth is added for the hand-over
 * between them. More agents than extras make it no faster. The result is rounded to five minutes.
 */
export function combine(items: Item[], agents: number): { low: number; high: number } | null {
  const estimates = items.flatMap(i => i.estimate ? [i.estimate] : []);
  if (!items.length || estimates.length !== items.length) return null;
  if (estimates.length === 1) return { low: estimates[0]!.low, high: estimates[0]!.high };
  const share = 1.2 / Math.min(agents, items.length);
  const elapsed = (values: number[]) => {
    const longest = Math.max(...values);
    return Math.max(longest, Math.round((longest + share * (values.reduce((a, b) => a + b, 0) - longest)) / 5) * 5);
  };
  const low = Math.max(1, elapsed(estimates.map(e => e.low)));
  return { low, high: Math.max(low + 1, elapsed(estimates.map(e => e.high))) };
}

/** A time as the mockups write it: minutes up to an hour and a half, hours with one decimal above. */
export function duration(low: number, high: number): string {
  const minutes = () => t('import_center.extras.duration_minutes', { low, high });
  if (high <= 90) return minutes();
  const hours = (minutes: number) => String(Math.round(minutes / 6) / 10).replace(/\.0$/, '');
  return hours(low) === hours(high) ? minutes() : t('import_center.extras.duration_hours', { low: hours(low), high: hours(high) });
}
