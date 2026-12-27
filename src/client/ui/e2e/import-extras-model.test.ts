import { expect, test } from '@playwright/test';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import { create } from '@bufbuild/protobuf';
import { ArchitectureComponentSchema, ImportPart, ImportPartEstimateSchema } from '@lgtm/api/checkouts';
import { combine, componentsOf, duration, eligible, estimateOf, rowsOf, sizeOf, CAPS, keyOf } from '../src/screens/import-center/extras-model';

test('Only the chosen product and one copy of its shared kit can enter Extras', () => {
  const web = create(ArchitectureComponentSchema, { name: 'apps/web', tests: 5, testsPartial: true });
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
  const draft = new Map([[keyOf(rows[0]!, 'tests'), Timing.NOW], [keyOf(rows[1]!, 'ui'), Timing.NOW]]);
  const picked = rowsOf(rows, CAPS, [], draft).filter(r => r.timing === Timing.NOW);
  expect(picked).toHaveLength(2);
  expect(combine(picked)).toBeNull();
});

test('A short suite keeps its bounds and a partial count suppresses the whole estimate', () => {
  const rows = componentsOf([
    create(ArchitectureComponentSchema, { name: 'a', tests: 1 }),
    create(ArchitectureComponentSchema, { name: 'b', tests: 1, testsPartial: true }),
  ], [create(ImportPartEstimateSchema, { component: 'a', part: ImportPart.TESTS, count: 1, minutesLow: 1, minutesHigh: 2 })]);
  // The size stays known: a partial scan gives a lower bound.
  expect(sizeOf(rows.map(component => ({ component, cap: 'tests' })), 'tests')).toEqual({ count: 2, least: true });
  expect(sizeOf([{ component: rows[0]!, cap: 'tests' }], 'tests')).toEqual({ count: 1, least: false });
  expect(duration(95, 96)).toBe('95–96 min');
  const draft = new Map<string, Timing>();
  // The cell without an estimate starts at Now too, so no total is known.
  expect(rowsOf(rows, ['tests'], [], draft).map(r => r.timing)).toEqual([Timing.NOW, Timing.NOW]);
  const total = () => combine(rowsOf(rows, ['tests'], [], draft).filter(r => r.timing === Timing.NOW)
    .map(r => ({ ...r, estimate: estimateOf(r.component[r.cap]) })));
  expect(total()).toBeNull();
  draft.set('b:tests', Timing.AS_YOU_GO);
  expect(total()).toMatchObject({ low: 1, high: 2 });
  draft.set('b:tests', Timing.NOW);
  expect(total()).toBeNull();
});

test('targeted updates offer only requested parts even with estimates or partial counts', () => {
  const web = create(ArchitectureComponentSchema, { name: 'web', tests: 1, screens: 2 });
  const partial = create(ArchitectureComponentSchema, { name: 'lib', testsPartial: true, screensPartial: true });
  const estimates = [ImportPart.TESTS, ImportPart.INTERFACE].map(part => create(ImportPartEstimateSchema, { component: 'web', part, count: 1 }));
  const rows = (allowedParts: ImportPart[]) => componentsOf([web, partial], estimates, {
    paths: new Set(['web', 'lib']), shared: new Set(), pending: false, allowedParts,
  });
  expect(rows([])).toEqual([]);
  for (const part of [ImportPart.TESTS, ImportPart.INTERFACE]) {
    const components = rows([part]);
    const cap = part === ImportPart.TESTS ? 'tests' : 'ui';
    const picked = rowsOf(components, CAPS, [], new Map()).filter(r => eligible(r.component[r.cap]));
    expect(picked.map(i => i.cap)).toEqual([cap, cap]);
    expect(estimateOf(picked[0].component[cap])).toBeDefined();
    expect(estimateOf(picked[1].component[cap])).toBeUndefined();
  }
});
