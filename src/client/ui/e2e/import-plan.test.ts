import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import { expect, test } from '@playwright/test';
import { planRows } from '../src/screens/import-center/plan-rows';
import type { Part, Scope } from '../src/screens/import-center/progress-scope';

const known = (count: number, total: number) => ({ count, total, totalKnown: true });
const sprint = (id: string, phaseId = 'execute', counts = { done: 1, total: 3 }) => ({ id, name: id, stage: '', phaseId, counts });
const review = (assignmentId: string, number: number, state = 'queued') => ({ assignmentId, number, title: 'Title of ' + assignmentId, reviewerId: '', state });
const component = 'apps/web';
const page: Part = { kind: 'interface', component, directory: component, sprintId: '', suite: '', screensBuilt: known(4, 6), screensRecorded: known(3, 6), screensVerified: known(1, 6) };
const scope = (more: Partial<Scope>): Scope => ({ decision: { suites: [] }, parts: [], estimates: [], cells: [{ component, kind: 'interface', timing: Timing.NOW }], leftOut: [], ...more });

test('deliverables use board numbers even with unrelated candidate assignments', () => {
  const rows = planRows([{ ...sprint('b'), number: 2 }, { ...sprint('a'), number: 1 }], scope({ reviews: [review('sources', 1)] }));
  expect(rows.map((x) => [x.number, x.title])).toEqual([[1, 'a'], [2, 'b']]);
  // Work without measured parts counts its tasks and has no automatic check.
  expect(rows[0]).toMatchObject({ built: [{ unit: 'tasks', done: 1, total: 3 }], checked: [], submitted: false });
});

test('the candidate review covers every completed deliverable', () => {
  const board = [sprint('guide', 'done'), sprint('screens', 'done')];
  expect(planRows(board, scope({})).map(x => x.review)).toEqual(['queued', 'queued']);
  const reviews = [review('links', 1, 'running'), review('sources', 2, 'blocked')];
  expect(planRows(board, scope({ reviews })).map(x => x.review)).toEqual(['blocked', 'blocked']);
});

test('one owner of an interface path has its screens, and several have their tasks and the shared checks', () => {
  const one = planRows([sprint('a')], scope({ parts: [page], reviews: [review('a', 1)], buildWork: [{ sprintId: 'a', component, tasks: known(2, 3) }] }));
  expect(one[0]).toMatchObject({ built: [{ unit: 'screens', done: 4, total: 6 }], checked: [{ unit: 'screens', done: 1, total: 6 }] });
  const two = planRows([sprint('a'), sprint('b')], scope({ parts: [page], reviews: [review('a', 1), review('b', 2)],
    buildWork: [{ sprintId: 'a', component, tasks: known(2, 3) }, { sprintId: 'b', component, tasks: known(5, 5) }] }));
  expect(two.map((x) => x.built)).toEqual([[{ unit: 'tasks', done: 2, total: 3 }], [{ unit: 'tasks', done: 5, total: 5 }]]);
  expect(two.map((x) => x.checked)).toEqual(Array(2).fill([{ unit: 'screens', done: 1, total: 6, shared: true }]));
});

test('a count without a known total stays without one, and an empty inventory has no count', () => {
  const tests: Part = { kind: 'tests', sprintId: 'a', directory: component, suite: 'web', testsMapped: { count: 20, total: 0, totalKnown: false }, testsRun: known(12, 20) };
  const rows = planRows([sprint('a')], scope({ parts: [tests], reviews: [review('a', 1)] }));
  expect(rows[0]).toMatchObject({ built: [{ unit: 'tests', done: 20 }], checked: [{ unit: 'tests', done: 12, total: 20 }] });
  expect(rows[0]!.built[0]).not.toHaveProperty('total');
  const none = planRows([{ ...sprint('a'), counts: { done: 0, total: 0 } }], scope({ parts: [{ ...tests, testsMapped: known(0, 0), testsRun: known(0, 0) }], reviews: [review('a', 1)] }));
  expect(none[0]).toMatchObject({ built: [], checked: [] });
});
