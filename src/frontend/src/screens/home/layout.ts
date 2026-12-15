// The rules of Home's command centers that do not draw anything: sizes, order, scope and the columns of
// "Needs attention". The screen in centers.tsx and the tests in test/home-centers.test.ts both read them.

/** The three widget sizes, in the manifest's codes. */
export type Size = 'S' | 'M' | 'L';
export const SIZES: readonly Size[] = ['S', 'M', 'L'];
/** The columns of twelve that each size takes on a desk. */
export const SPAN: Readonly<Record<Size, number>> = { S: 3, M: 6, L: 12 };

export const isSize = (value: string): value is Size => (SIZES as readonly string[]).includes(value);

/** The sizes a widget offers, in the order S, M, L. A widget that names none offers Medium. */
export function offeredSizes(sizes: readonly string[]): Size[] {
  const offered = SIZES.filter((size) => sizes.includes(size));
  return offered.length ? offered : ['M'];
}

/** The offered size nearest to the wanted one. A tie goes to the smaller size. */
export function nearestSize(want: Size, offered: readonly Size[]): Size {
  if (offered.includes(want)) return want;
  const at = SIZES.indexOf(want);
  let best = offered[0] ?? 'M';
  for (const size of offered) if (Math.abs(SIZES.indexOf(size) - at) < Math.abs(SIZES.indexOf(best) - at)) best = size;
  return best;
}

export interface Dimensions { key: string; size: Size; columns: number; height: number }
export const span = (size: Size) => SPAN[size];

export function dimensions(tile: Dimensions & { sizes: readonly string[] }, horizontal: number, vertical: number, actualHeight: number): Dimensions {
  const offered = offeredSizes(tile.sizes);
  const min = span(offered[0]!);
  const columns = horizontal ? Math.max(min, Math.min(12, (tile.columns || span(tile.size)) + horizontal)) : tile.columns;
  const size = columns ? offered.filter(s => span(s) <= columns).pop() ?? offered[0]! : tile.size;
  const height = vertical ? Math.max(152, Math.min(1200, actualHeight + vertical)) : tile.height;
  return { key: tile.key, size, columns, height };
}

/** A CSS duration such as "120ms" or ".12s", in milliseconds. */
export function durationMs(text: string, fallback = 120): number {
  const match = /^\s*(-?[\d.]+)\s*(ms|s)?\s*$/.exec(text);
  if (!match) return fallback;
  const value = parseFloat(match[1]!);
  if (!Number.isFinite(value)) return fallback;
  return match[2] === 's' ? value * 1000 : value;
}

/** Moves one item to a new index, as a drag or "Move earlier" and "Move later" do. */
export function moveTo<T>(list: readonly T[], from: number, to: number): T[] {
  const next = [...list];
  if (from < 0 || from >= next.length) return next;
  const [item] = next.splice(from, 1);
  next.splice(Math.max(0, Math.min(next.length, to)), 0, item!);
  return next;
}

/** The index an item lands at when it is dropped before or after the item at `target`. */
export function landingIndex(from: number, target: number, after: boolean): number {
  const slot = target + (after ? 1 : 0);
  return slot > from ? slot - 1 : slot;
}

/**
 * Writes a new order of the shown placements back into the whole list. A placement that is not shown, because its
 * add-on is off, keeps its place, so turning the add-on on again brings the widget back where it was.
 */
export function mergeShown<T>(all: readonly T[], shown: (item: T) => boolean, next: readonly T[]): T[] {
  const queue = [...next];
  const merged: T[] = [];
  for (const item of all) {
    if (!shown(item)) merged.push(item);
    else if (queue.length) merged.push(queue.shift()!);
  }
  return [...merged, ...queue];
}

// ---- command centers --------------------------------------------------------------------------------------------

export interface CenterLike { key: string; name: string; by: string; origin: string; shown: boolean }

/** The tabs: "Default" first, then each Dashboard add-on that is on, then the command centers the person made. */
export function centerTabs<C extends CenterLike>(centers: readonly C[]): C[] {
  const rank = (center: C) => (center.key === 'default' ? 0 : center.origin === 'person' ? 2 : 1);
  return centers.filter((center) => center.shown).map((center, index) => ({ center, index }))
    .sort((a, b) => rank(a.center) - rank(b.center) || a.index - b.index).map(({ center }) => center);
}

/** The command center a tab address asks for, or the first tab. None when no command center is shown. */
export function pickCenter<C extends { key: string }>(tabs: readonly C[], wanted: string): C | undefined {
  return tabs.find((center) => center.key === wanted) ?? tabs[0];
}

/** A name for a new command center that no other one has. The server takes 1 to 24 characters. */
export function newCenterName(base: string, taken: readonly string[]): string {
  const used = new Set(taken.map(name => name.toLowerCase()));
  if (!used.has(base.toLowerCase())) return base;
  for (let n = 2; ; n++) {
    const suffix = ' ' + n;
    const name = base.slice(0, 24 - suffix.length) + suffix;
    if (!used.has(name.toLowerCase())) return name;
  }
}

// ---- scope -------------------------------------------------------------------------------------------------------

export interface ScopeLike { repositoryIds: readonly string[]; kinds: readonly string[] }

/** Whether a request of a repository and a kind is inside a command center's scope. Empty means every one. */
export function inScope(scope: ScopeLike | undefined, repositoryId: string | undefined, kind: string): boolean {
  if (!scope) return true;
  if (scope.repositoryIds.length && !(repositoryId && scope.repositoryIds.includes(repositoryId))) return false;
  return !scope.kinds.length || scope.kinds.includes(kind);
}

/** Joins words as a sentence does: "A", "A and B", "A, B and C". */
export function joinWords(words: readonly string[], and: string): string {
  if (words.length <= 1) return words[0] ?? '';
  return words.slice(0, -1).join(', ') + ' ' + and + ' ' + words[words.length - 1];
}

// ---- Needs attention --------------------------------------------------------------------------------------------

export type ColumnId = 'title' | 'type' | 'repo' | 'project' | 'stage' | 'agent' | 'waiting';
export const COLUMN_IDS: readonly ColumnId[] = ['title', 'type', 'repo', 'project', 'stage', 'agent', 'waiting'];

/**
 * The columns "Needs attention" shows. Medium is a short list of title, type and wait. While the "Widgets" panel is
 * open, the table loses its Repository, Project and Agent columns.
 */
export function shownColumns(size: Size, panelOpen: boolean): ColumnId[] {
  if (size !== 'L') return ['title', 'type', 'waiting'];
  if (panelOpen) return COLUMN_IDS.filter((id) => id !== 'repo' && id !== 'project' && id !== 'agent');
  return [...COLUMN_IDS];
}

export interface Sort { col: string; dir: 'asc' | 'desc' }
/** The table opens with the longest wait first. */
export const FIRST_SORT: Sort = { col: 'waiting', dir: 'desc' };

/** A click on a column title: the same column turns around, another starts ascending, or descending for a number. */
export function nextSort(sort: Sort, col: string, numeric: boolean): Sort {
  if (sort.col === col) return { col, dir: sort.dir === 'asc' ? 'desc' : 'asc' };
  return { col, dir: numeric ? 'desc' : 'asc' };
}

export function compareBy(dir: Sort['dir']) {
  return (x: string | number, y: string | number) => (x < y ? -1 : x > y ? 1 : 0) * (dir === 'asc' ? 1 : -1);
}

// ---- drawings of add-on views ------------------------------------------------------------------------------------

export interface SampleRowLike { tone: string; text: string; end: string }
export interface ConditionLike { field: string; operator: string; value?: { kind: { case?: string | undefined; value?: unknown } } | undefined }

function conditionValues(condition: ConditionLike): string[] {
  const kind = condition.value?.kind;
  if (kind?.case === 'stringValue') return [String(kind.value)];
  if (kind?.case === 'listValue') {
    const list = kind.value as { values?: { kind: { case?: string; value?: unknown } }[] };
    return (list.values ?? []).filter((v) => v.kind.case === 'stringValue').map((v) => String(v.kind.value));
  }
  return [];
}

/**
 * Counts the sample rows a figure counts. Sample rows carry only a tone, so a condition on the view's tone field is
 * read through the tone map, and every other condition is left out.
 */
export function countRows(rows: readonly SampleRowLike[], where: readonly ConditionLike[], tone?: { field: string; map: Record<string, string> }): number {
  const toned = where.filter((condition) => tone && condition.field === tone.field && (condition.operator === '=' || condition.operator === 'in'));
  return rows.filter((row) => toned.every((condition) => conditionValues(condition).some((value) => tone!.map[value] === row.tone))).length;
}
