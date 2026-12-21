import { expect, test } from '@playwright/test';
import { create } from '@bufbuild/protobuf';
import { ArchitectureComponentSchema, ImportPart, ImportPartEstimateSchema } from '@lgtm/api/checkouts';
import { combine, componentsOf, duration, eligible, estimateOf, itemsOf, keyOf } from '../src/screens/import-center/extras-model';

test('Only the chosen product and one copy of its shared kit can enter Extras', () => {
  const web = create(ArchitectureComponentSchema, { name: 'apps/web', tests: 5, countsPartial: true });
  const kit = create(ArchitectureComponentSchema, { name: 'packages/widgets', examples: ['a.ts', 'b.ts', 'c.ts', 'd.ts'], hasInterfaceComponents: true });
  const service = create(ArchitectureComponentSchema, { name: 'services/api', tests: 4 });
  const rows = componentsOf([web, service, kit, kit], [], {
    paths: new Set([web.name, kit.name]), shared: new Set([kit.name]), pending: false,
  });
  expect(rows.map(c => c.path)).toEqual([web.name, kit.name]);
  expect(rows[1]!.shared).toBe(true);
  expect(eligible(rows[0]!.tests)).toBe(true);
  expect(eligible(rows[1]!.ui)).toBe(true);
  expect(estimateOf(rows[1]!.ui)).toBeUndefined();
  const picked = itemsOf(rows, new Set([keyOf(rows[0]!, 'tests'), keyOf(rows[1]!, 'ui')]));
  expect(picked).toHaveLength(2);
  expect(combine(picked)).toBeNull();
});

test('A short suite keeps its bounds and a partial count suppresses the whole estimate', () => {
  const rows = componentsOf([
    create(ArchitectureComponentSchema, { name: 'a', tests: 1 }),
    create(ArchitectureComponentSchema, { name: 'b', tests: 1, countsPartial: true }),
  ], [create(ImportPartEstimateSchema, { component: 'a', part: ImportPart.TESTS, count: 1, minutesLow: 1, minutesHigh: 2 })]);
  expect(duration(95, 96)).toBe('95–96 min');
  const picked = new Set(['a:tests']);
  expect(combine(itemsOf(rows, picked))).toMatchObject({ low: 1, high: 2 });
  picked.add('b:tests');
  expect(combine(itemsOf(rows, picked))).toBeNull();
});

test('targeted updates offer only requested parts even with estimates or partial counts', () => {
  const web = create(ArchitectureComponentSchema, { name: 'web', tests: 1, screens: 2 });
  const partial = create(ArchitectureComponentSchema, { name: 'lib', countsPartial: true });
  const estimates = [ImportPart.TESTS, ImportPart.INTERFACE].map(part => create(ImportPartEstimateSchema, { component: 'web', part, count: 1 }));
  const rows = (allowedParts: ImportPart[]) => componentsOf([web, partial], estimates, {
    paths: new Set(['web', 'lib']), shared: new Set(), pending: false, allowedParts,
  });
  expect(rows([])).toEqual([]);
  for (const part of [ImportPart.TESTS, ImportPart.INTERFACE]) {
    const components = rows([part]);
    const cap = part === ImportPart.TESTS ? 'tests' : 'ui';
    const picked = itemsOf(components, new Set(['web:tests', 'web:ui', 'lib:tests', 'lib:ui']));
    expect(picked.map(i => i.cap)).toEqual([cap, cap]);
    expect(picked[0].estimate).toBeDefined();
    expect(picked[1].estimate).toBeUndefined();
  }
});
