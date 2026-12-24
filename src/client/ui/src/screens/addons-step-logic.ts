// The logic of the first-run Add-ons step, apart from the screen: what is chosen and what is offered, the search and the
// filters with their counts, six cards at a time, and the state word and the one action of a row.
// The spec is docs/specs/2026-12-14-addons-home-and-fonts-ui.md, section "The first-run step".
import type { Addon } from '@lgtm/api/addons';
import { addonAuthor } from './addons-shared';

/** The kinds of add-on, in the order of the filter. */
export const KINDS = ['control', 'voice', 'widget', 'dashboard'] as const;
export type Kind = (typeof KINDS)[number];
export type Filter = 'recommended' | 'all' | Kind;
export const FILTERS: readonly Filter[] = ['recommended', 'all', ...KINDS];
export type Counts = Record<Filter, number>;

/** The cards show six at a time, and "Show more" adds six. */
export const PAGE = 6;

/** The add-ons the person has chosen and those that come with Studio, in the order of the catalog. */
export const chosenAddons = (addons: readonly Addon[]): Addon[] => addons.filter((a) => a.installed);

/** The add-ons that are listed and not yet added. */
export const offeredAddons = (addons: readonly Addon[]): Addon[] => addons.filter((a) => a.listed && !a.installed);

/** The query as it is compared: trimmed and in lower case. */
export const searchWords = (query: string): string => query.trim().toLowerCase();

const haystacks = new WeakMap<Addon, string>();
/** The text a search reads: the name, the line, the author and the kind. */
function haystack(addon: Addon): string {
  let text = haystacks.get(addon);
  if (text === undefined) {
    const m = addon.manifest;
    text = [m?.name, m?.line, m?.by, m?.kind, addonAuthor(addon)].filter(Boolean).join('\n').toLowerCase();
    haystacks.set(addon, text);
  }
  return text;
}

const kindOf = (addon: Addon): string => addon.manifest?.kind ?? '';

/**
 * The recommended add-ons that the server still offers, in the order of the index. A recommended id that is installed, not
 * listed or repeated is skipped. When none is left, the first six of the whole list stand in.
 */
export function recommendedList(offered: readonly Addon[], order: readonly string[]): Addon[] {
  const byId = new Map(offered.map((a) => [a.id, a]));
  const seen = new Set<string>();
  const list: Addon[] = [];
  for (const id of order) {
    const addon = byId.get(id);
    if (addon && !seen.has(id)) { seen.add(id); list.push(addon); }
  }
  return list.length ? list : offered.slice(0, PAGE);
}

/**
 * The offered add-ons that the search and the filter keep. A search reaches the whole list, so "Recommended" holds every
 * hit while a search is typed. Without a search, "Recommended" follows the order of the index, and a kind or "All" keep
 * the order of the catalog.
 */
export function matching(offered: readonly Addon[], query: string, filter: Filter, recommended: readonly string[]): Addon[] {
  const words = searchWords(query);
  if (filter === 'recommended' && !words) return recommendedList(offered, recommended);
  return offered.filter((a) => (!words || haystack(a).includes(words)) && (filter === 'all' || filter === 'recommended' || kindOf(a) === filter));
}

/** The number of cards under each filter, taken over the offered add-ons after the search, in one pass. */
export function filterCounts(offered: readonly Addon[], query: string, recommended: readonly string[]): Counts {
  const words = searchWords(query);
  const counts: Counts = { recommended: 0, all: 0, control: 0, voice: 0, widget: 0, dashboard: 0 };
  for (const a of offered) {
    if (words && !haystack(a).includes(words)) continue;
    counts.all++;
    const kind = kindOf(a);
    if ((KINDS as readonly string[]).includes(kind)) counts[kind as Kind]++;
  }
  counts.recommended = words ? counts.all : recommendedList(offered, recommended).length;
  return counts;
}

/** The first `shown` items of a list. */
export const visible = <T>(items: readonly T[], shown: number): T[] => items.slice(0, Math.max(0, shown));

export type Word = 'on' | 'off' | 'needs_key' | 'needs' | 'errored' | 'blocked';
const WORDS: readonly string[] = ['on', 'off', 'needs_key', 'needs', 'errored', 'blocked'];

/** The state word of a row, and the ids of the add-ons it still needs. */
export function rowState(addon: Addon): { word: Word; needs: string[] } {
  const own = addon.installed?.effective ?? 'off';
  // This step shows the state on the server. The Add-ons page has the switch of this device.
  const effective = own === 'device_off' ? 'on' : own;
  const word = (WORDS.includes(effective) ? effective : 'off') as Word;
  return { word, needs: word === 'needs' ? (addon.installed?.missingNeeds ?? []).map((n) => n.id) : [] };
}

/** The names of the add-ons a row still needs. */
export const needNames = (addon: Addon): string[] => (addon.installed?.missingNeeds ?? []).map((n) => n.name || n.id);

export type RowAction = 'turn_on' | 'turn_off' | 'cancel' | 'turn_on_needed' | 'none';

/** The one action of a row. */
export function rowAction(addon: Addon): RowAction {
  switch (rowState(addon).word) {
    case 'on': case 'errored': return 'turn_off';
    case 'needs_key': return 'cancel';
    case 'needs': return 'turn_on_needed';
    case 'blocked': return addon.installed?.desired === 'on' ? 'turn_off' : 'none';
    default: return 'turn_on';
  }
}

/** The figures over the rows: how many are on, and how many wait for a key. */
export function summary(rows: readonly Addon[]): { on: number; needsKey: number } {
  let on = 0, needsKey = 0;
  for (const a of rows) {
    const word = rowState(a).word;
    if (word === 'on') on++;
    else if (word === 'needs_key') needsKey++;
  }
  return { on, needsKey };
}

/** What the add-on list of the server says about itself: usable, or a reason that stands in place of an empty list. */
export type IndexNote = 'stale' | 'missing' | 'off' | null;
export function indexNote(state: string | undefined): IndexNote {
  return state === 'stale' || state === 'missing' || state === 'off' ? state : null;
}

/** Whether a paging figure is useful: only when the list holds more than the cards that show. */
export const hasMore = (found: number, shown: number): boolean => found > shown;
