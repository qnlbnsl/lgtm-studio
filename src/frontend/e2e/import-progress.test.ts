import { expect, test } from '@playwright/test';
import { buildProgress } from '../src/screens/import-center/progress-model';
import { SAMPLE_PROGRESS } from '../src/screens/import-center/progress-sample';

const model = buildProgress(SAMPLE_PROGRESS);
const group = (id: string) => model.groups.find((g) => g.id === id)!.items;

test('the work falls into the four groups', () => {
  expect(model.groups.map((g) => g.id)).toEqual(['needs', 'running', 'done', 'left']);
  expect(group('needs').map((x) => x.title)).toEqual(['dependencies', 'Tests · API server']);
  expect(group('running').map((x) => x.title)).toEqual(['tests', 'User interface · Frontend', 'Tests · Frontend', 'Tests · SDK']);
  expect(group('done').map((x) => x.title)).toEqual(['products', 'architecture', 'User interface · UI kit']);
  expect(group('left').map((x) => x.title)).toEqual(['Tests · UI kit', 'iOS app']);
});

test('a percentage comes only with the tasks it measures', () => {
  for (const x of model.groups.flatMap((g) => g.items)) {
    if (x.pct !== undefined) { expect(x.total).toBeGreaterThan(0); expect(x.pct).toBe(Math.round(x.done! / x.total! * 100)); }
  }
  expect(group('running')[3]).not.toHaveProperty('pct');
  expect(group('running')[1]).toMatchObject({ done: 12, total: 38, pct: 32 });
  expect(model.overall).toMatchObject({ done: 200, total: 328, pct: 61, deliverablesDone: 1, deliverables: 5, agents: 3 });
});

test('an item in Needs you carries the request it belongs to', () => {
  expect(group('needs')[1]).toMatchObject({ state: 'blocked', request: true, route: '/p/sample/conversation/lead?req=rq-db', why: 'The API server tests need a PostgreSQL database' });
});

test('a part the data does not offer leaves its group out', () => {
  const none = buildProgress({ discovery: [], sprints: [], requests: [], leftOut: [], agentsWorking: 0 });
  expect(none).toEqual({ groups: [], overall: null });
});
