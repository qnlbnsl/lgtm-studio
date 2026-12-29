// The logic of the first-run Add-ons step: what is chosen and what is offered, the search and the filters with their
// counts, six cards at a time, the state words of a row, and the one action of a row.
import { create } from '@bufbuild/protobuf';
import { AddonSchema, type Addon } from '@lgtm/api/addons';
import { describe, expect, test } from 'vitest';
import {
  PAGE, chosenAddons, filterCounts, hasMore, indexNote, matching, needNames, offeredAddons, recommendedList, rowAction, rowState, searchWords, summary, visible,
} from '../src/screens/addons-step-logic.ts';

interface Spec {
  id: string; name?: string; kind?: string; line?: string; by?: string; needs?: string[];
  listed?: boolean; shipped?: boolean; installed?: boolean; effective?: string; desired?: string; madeByMe?: boolean;
  missing?: string[]; key?: boolean;
}

function addon(spec: Spec): Addon {
  return create(AddonSchema, {
    id: spec.id, listed: spec.listed ?? true, shipped: spec.shipped ?? false,
    manifest: {
      id: spec.id, name: spec.name ?? spec.id, kind: spec.kind ?? 'widget', line: spec.line ?? '', by: spec.by ?? 'LGTM Studio',
      needs: (spec.needs ?? []).map((id) => ({ id, version: '>=0.1.0' })),
    },
    ...(spec.installed && {
      installed: {
        desired: spec.desired ?? 'on', effective: spec.effective ?? 'on', madeByMe: spec.madeByMe ?? false,
        missingNeeds: (spec.missing ?? []).map((id) => ({ id, name: 'Name of ' + id })),
        ...(spec.key !== undefined && { key: { has: spec.key } }),
      },
    }),
  });
}

const list = [
  addon({ id: 'mcp', name: 'Studio MCP server', kind: 'control', line: 'Lets other agents read and drive Studio.', shipped: true, installed: true, effective: 'off', desired: 'off' }),
  addon({ id: 'voice', name: 'ChatGPT Live voice', kind: 'voice', line: 'Talk to a lead.', shipped: true, installed: true, effective: 'off', desired: 'off' }),
  addon({ id: 'release', name: 'Release watch', kind: 'dashboard', line: 'A command center for release week.', by: 'Author one' }),
  addon({ id: 'spend', name: 'Spend by repository', kind: 'widget', line: 'What each repository costs.', shipped: true }),
  addon({ id: 'queue', name: 'My queue', kind: 'widget', by: 'You', installed: true, madeByMe: true, effective: 'on' }),
  addon({ id: 'grok', name: 'Grok bot', kind: 'control', by: 'Author two', needs: ['mcp'] }),
  addon({ id: 'ci', name: 'CI runs', kind: 'widget', by: 'Author three' }),
  addon({ id: 'unlisted', name: 'Unlisted', listed: false }),
];
const recommended = ['mcp', 'voice', 'release', 'spend'];

describe('what is chosen and what is offered', () => {
  test('the chosen add-ons are the installed ones, in catalog order', () => {
    expect(chosenAddons(list).map((a) => a.id)).toEqual(['mcp', 'voice', 'queue']);
  });

  test('the offered add-ons are listed and not installed', () => {
    expect(offeredAddons(list).map((a) => a.id)).toEqual(['release', 'spend', 'grok', 'ci']);
  });
});

describe('search', () => {
  const offered = offeredAddons(list);

  test('an empty or blank search matches everything', () => {
    expect(matching(offered, '', 'all', recommended)).toHaveLength(4);
    expect(matching(offered, '   ', 'all', recommended)).toHaveLength(4);
    expect(searchWords('  Author One ')).toBe('author one');
  });

  test('a search covers the name, the line, the author and the kind, in any case', () => {
    const ids = (q: string) => matching(offered, q, 'all', recommended).map((a) => a.id);
    expect(ids('RELEASE')).toEqual(['release']);
    expect(ids('costs')).toEqual(['spend']);
    expect(ids('author three')).toEqual(['ci']);
    expect(ids('Built IN')).toEqual(['spend']);
    expect(ids('control')).toEqual(['grok']);
    expect(ids('nothing like it')).toEqual([]);
  });

  test('a search reaches the whole list even when Recommended is set', () => {
    expect(matching(offered, 'ci runs', 'recommended', recommended).map((a) => a.id)).toEqual(['ci']);
  });

  test('a kind still narrows a search', () => {
    expect(matching(offered, 'ci', 'dashboard', recommended)).toEqual([]);
    expect(matching(offered, 'ci', 'widget', recommended).map((a) => a.id)).toEqual(['ci']);
  });
});

describe('filters and counts', () => {
  const offered = offeredAddons(list);

  test('Recommended keeps the recommended ids that are still offered', () => {
    expect(matching(offered, '', 'recommended', recommended).map((a) => a.id)).toEqual(['release', 'spend']);
  });

  test('a kind keeps only that kind', () => {
    expect(matching(offered, '', 'widget', recommended).map((a) => a.id)).toEqual(['spend', 'ci']);
    expect(matching(offered, '', 'voice', recommended)).toEqual([]);
  });

  test('every count is taken over the offered add-ons after the search', () => {
    expect(filterCounts(offered, '', recommended)).toEqual({ recommended: 2, all: 4, control: 1, voice: 0, widget: 2, dashboard: 1 });
    expect(filterCounts(offered, 'author one', recommended)).toEqual({ recommended: 1, all: 1, control: 0, voice: 0, widget: 0, dashboard: 1 });
  });

  test('the count of a filter equals the number of its cards', () => {
    for (const q of ['', 'c', 'author three', 'zzz']) {
      const counts = filterCounts(offered, q, recommended);
      for (const filter of ['recommended', 'all', 'control', 'voice', 'widget', 'dashboard'] as const) {
        expect(counts[filter], `${filter} for "${q}"`).toBe(matching(offered, q, filter, recommended).length);
      }
    }
  });

  test('Recommended follows the order of the index, not the order of the catalog', () => {
    expect(matching(offered, '', 'recommended', ['spend', 'release']).map((a) => a.id)).toEqual(['spend', 'release']);
    expect(recommendedList(offered, ['ci', 'grok', 'release']).map((a) => a.id)).toEqual(['ci', 'grok', 'release']);
  });

  test('Recommended drops repeated, unknown and installed ids', () => {
    expect(recommendedList(offered, ['spend', 'nobody', 'spend', 'mcp', 'release']).map((a) => a.id)).toEqual(['spend', 'release']);
  });

  test('with no eligible recommendation Recommended falls back to the first six of All', () => {
    const many = Array.from({ length: 9 }, (_, i) => addon({ id: 'm' + i }));
    expect(recommendedList(many, []).map((a) => a.id)).toEqual(['m0', 'm1', 'm2', 'm3', 'm4', 'm5']);
    expect(recommendedList(many, ['gone', 'also-gone'])).toHaveLength(PAGE);
    expect(filterCounts(many, '', []).recommended).toBe(PAGE);
    expect(matching(many, '', 'recommended', ['gone'])).toHaveLength(PAGE);
  });

  test('a search reaches the whole pool whatever the filter says', () => {
    expect(matching(offered, 'ci', 'recommended', ['release']).map((a) => a.id)).toEqual(['ci']);
  });

  test('a kind the step does not know shows under All only', () => {
    const odd = [addon({ id: 'odd', kind: 'mystery' })];
    expect(filterCounts(odd, '', []).all).toBe(1);
    expect(matching(odd, '', 'all', [])).toHaveLength(1);
  });
});

describe('six at a time', () => {
  const many = Array.from({ length: 14 }, (_, i) => i);

  test('the first page holds six and "Show more" adds six', () => {
    expect(PAGE).toBe(6);
    expect(visible(many, PAGE)).toHaveLength(6);
    expect(visible(many, PAGE * 2)).toHaveLength(12);
    expect(visible(many, PAGE * 3)).toHaveLength(14);
  });

  test('a short list shows whole and a zero page shows nothing', () => {
    expect(visible([1, 2], PAGE)).toEqual([1, 2]);
    expect(visible(many, 0)).toEqual([]);
  });
});

describe('the state words of a row', () => {
  test('On, Off and Needs a key', () => {
    expect(rowState(addon({ id: 'a', installed: true, effective: 'on' }))).toEqual({ word: 'on', needs: [] });
    expect(rowState(addon({ id: 'a', installed: true, effective: 'off', desired: 'off' }))).toEqual({ word: 'off', needs: [] });
    expect(rowState(addon({ id: 'a', installed: true, effective: 'needs_key' }))).toEqual({ word: 'needs_key', needs: [] });
  });

  test('Needs names every add-on that is missing', () => {
    const row = addon({ id: 'a', installed: true, effective: 'needs', missing: ['x', 'y'] });
    expect(rowState(row)).toEqual({ word: 'needs', needs: ['x', 'y'] });
    expect(needNames(row)).toEqual(['Name of x', 'Name of y']);
  });

  test('Errored and Blocked are their own words', () => {
    expect(rowState(addon({ id: 'a', installed: true, effective: 'errored' })).word).toBe('errored');
    expect(rowState(addon({ id: 'a', installed: true, effective: 'blocked' })).word).toBe('blocked');
  });

  test('an unknown state reads as off, and an add-on that is not installed reads as off', () => {
    expect(rowState(addon({ id: 'a', installed: true, effective: 'strange' })).word).toBe('off');
    expect(rowState(addon({ id: 'a' })).word).toBe('off');
  });
});

describe('the one action of a row', () => {
  const row = (effective: string, desired = 'on') => addon({ id: 'a', installed: true, effective, desired });

  test('Turn off for an add-on that is on or errored', () => {
    expect(rowAction(row('on'))).toBe('turn_off');
    expect(rowAction(row('errored'))).toBe('turn_off');
  });

  test('Turn on for an add-on that is off', () => {
    expect(rowAction(row('off', 'off'))).toBe('turn_on');
  });

  test('Cancel while a key is wanted', () => {
    expect(rowAction(row('needs_key'))).toBe('cancel');
  });

  test('Turn on the missing add-on while one is missing', () => {
    expect(rowAction(addon({ id: 'a', installed: true, effective: 'needs', missing: ['x'] }))).toBe('turn_on_needed');
  });

  test('a blocked add-on offers nothing when it is off and Turn off when it was left on', () => {
    expect(rowAction(row('blocked', 'off'))).toBe('none');
    expect(rowAction(row('blocked', 'on'))).toBe('turn_off');
  });
});

describe('the line over the rows', () => {
  test('it counts what is on and what needs a key', () => {
    const rows = [
      addon({ id: 'a', installed: true, effective: 'on' }),
      addon({ id: 'b', installed: true, effective: 'on' }),
      addon({ id: 'c', installed: true, effective: 'needs_key' }),
      addon({ id: 'd', installed: true, effective: 'off', desired: 'off' }),
    ];
    expect(summary(rows)).toEqual({ on: 2, needsKey: 1 });
    expect(summary([])).toEqual({ on: 0, needsKey: 0 });
  });
});

describe('a thousand add-ons', () => {
  const thousand = Array.from({ length: 1000 }, (_, i) => addon({
    id: 'a' + i, name: `Add-on number ${i} with a very long name that goes on and on ${'x'.repeat(80)}`,
    kind: ['control', 'voice', 'widget', 'dashboard'][i % 4]!, by: 'author-' + (i % 37),
  }));

  test('searching, counting and paging stay fast', () => {
    const rec = thousand.slice(0, 40).map((a) => a.id);
    const started = performance.now();
    for (let i = 0; i < 20; i++) {
      const found = matching(thousand, 'number 9', 'all', rec);
      filterCounts(thousand, 'number 9', rec);
      visible(found, PAGE);
    }
    expect(performance.now() - started).toBeLessThan(500);
    expect(filterCounts(thousand, '', rec)).toEqual({ recommended: 40, all: 1000, control: 250, voice: 250, widget: 250, dashboard: 250 });
  });
});

describe('the list of add-ons that the server reads', () => {
  test('a current index has no note', () => {
    expect(indexNote('current')).toBeNull();
    expect(indexNote(undefined)).toBeNull();
  });

  test('a stale, missing or switched off index has a note of its own', () => {
    expect(indexNote('stale')).toBe('stale');
    expect(indexNote('missing')).toBe('missing');
    expect(indexNote('off')).toBe('off');
  });

  test('paging shows a figure only when more results exist', () => {
    expect(hasMore(6, 6)).toBe(false);
    expect(hasMore(7, 6)).toBe(true);
    expect(hasMore(0, 0)).toBe(false);
  });
});
