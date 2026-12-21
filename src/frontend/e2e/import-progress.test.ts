import { expect, test } from '@playwright/test';
import { buildProgress } from '../src/screens/import-center/progress-model';
import { SAMPLE_PROGRESS } from '../src/screens/import-center/progress-sample';

const model = buildProgress(SAMPLE_PROGRESS);
const group = (id: string) => model.groups.find((g) => g.id === id)!.items;

test('the work falls into the groups, and a partial part is not done', () => {
  expect(model.groups.map((g) => g.id)).toEqual(['needs', 'running', 'unresolved', 'done', 'left']);
  expect(group('running').map((x) => x.title)).toEqual(['tests', 'Tests · API server', 'User interface · Frontend', 'Tests · Frontend', 'Tests · SDK']);
  expect(group('unresolved').map((x) => x.part)).toEqual(['architecture']);
  expect(group('unresolved')[0]).toMatchObject({ state: 'unresolved', detail: 'Two packages were not read.' });
  expect(group('done').map((x) => x.title)).toEqual(['products', 'User interface · UI kit']);
  expect(group('left').map((x) => x.title)).toEqual(['iOS app', 'tests']);
});

test('every open request is one item, several for one sprint, and a done sprint does not hide them', () => {
  const asks = group('needs').filter((x) => x.request);
  expect(asks.map((x) => x.id)).toEqual(['request:rq-db', 'request:rq-db2', 'request:rq-ui']);
  expect(asks[2]).toMatchObject({ stage: 'User interface · UI kit', route: '/p/sample/conversation/lead?req=rq-ui' });
  expect(group('done').map((x) => x.id)).toContain('sprint:sp-ui-kit');
});

test('a percentage comes only with a total that is known, and dropped tasks are not in it', () => {
  for (const x of model.groups.flatMap((g) => g.items)) {
    if (x.pct !== undefined) { expect(x.total).toBeGreaterThan(0); expect(x.pct).toBe(Math.round(x.done! / x.total! * 100)); }
  }
  expect(group('running')[4]).not.toHaveProperty('pct');
  expect(group('running')[2]).toMatchObject({ done: 12, total: 38, pct: 32 });
  expect(model.overall).toMatchObject({ done: 200, total: 328, pct: 61, deliverablesDone: 1, deliverables: 5, agents: 3 });
  expect(model.measures).toEqual([
    { id: 'screens_recorded', count: 20, total: 31, pct: 65 }, { id: 'screens_verified', count: 5, total: 20, pct: 25 }, { id: 'tests_mapped', count: 410 },
  ]);
  const none = buildProgress({ ...SAMPLE_PROGRESS, sprints: [{ id: 'a', name: 'A', stage: 'Inventory', phaseId: 'inventory', counts: { done: 0, total: 0 } }] });
  expect(none.overall).not.toHaveProperty('pct');
});

test('no total is computed before the board has loaded', () => {
  const early = buildProgress({ ...SAMPLE_PROGRESS, loaded: false });
  expect(early.overall).toBeNull();
  expect(early.loading).toBe(true);
  expect(early.groups.flatMap((g) => g.items).some((x) => x.id.startsWith('sprint:'))).toBe(false);
});

test('an estimate stays on its part, and a part the data does not offer leaves its group out', () => {
  expect(group('running')[0]!.estimate).toEqual({ low: 8, high: 14 });
  const none = buildProgress({ discovery: [], sprints: [], requests: [], leftOut: [], agentsWorking: 0, loaded: true });
  expect(none).toEqual({ groups: [], overall: null, measures: [], loading: false });
});
