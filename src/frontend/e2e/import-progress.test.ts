import { expect, test } from '@playwright/test';
import { buildProgress, type ProgressInput } from '../src/screens/import-center/progress-model';
import { pollProgress } from '../src/screens/import-center/progress-poll';
import { SAMPLE_PROGRESS } from '../src/screens/import-center/progress-sample';

const model = buildProgress(SAMPLE_PROGRESS);
const group = (id: string) => model.groups.find(g => g.id === id)!.items;
const empty: ProgressInput = { discovery: [], sprints: [], requests: [], parts: [], estimates: [], cells: [], leftOut: [], agentsWorking: 0, loaded: true };

test('paused work keeps every question, and a finished sprint does not hide an open request', () => {
  expect(model.groups.map(g => g.id)).toEqual(['needs', 'running', 'unresolved', 'done', 'left']);
  const paused = group('needs').find(x => x.title === 'Api server')!;
  expect(paused).toMatchObject({ state: 'blocked', primary: 'tests_run', done: 0, total: 162, pct: 0 });
  expect(paused.requests?.map(x => x.id)).toEqual(['rq-db', 'rq-db2']);
  expect(group('needs').find(x => x.request)).toMatchObject({ id: 'request:rq-ui', route: '/p/sample/conversation/lead?req=rq-ui' });
  expect(group('running').map(x => x.title)).toEqual(['tests', 'Frontend', 'Frontend']);
  expect(group('unresolved')[0]).toMatchObject({ state: 'unresolved', detail: 'Two packages were not read.' });
  expect(group('done').map(x => x.title)).toEqual(['products', 'Ui kit']);
  const noRequest = buildProgress({ ...empty, sprints: ['paused', 'blocked'].map(phaseId => ({ id: phaseId, name: 'Guide', phaseId, stage: '' })) });
  expect(noRequest.groups.map(g => g.id)).toEqual(['needs']);
  expect(noRequest.groups[0].items).toHaveLength(2);
});

test('selected component rows use both stages and weight the overall bar by elapsed estimates', () => {
  const [discovery, screens, tests] = group('running');
  expect(discovery.estimate).toBeUndefined();
  expect(screens).toMatchObject({ primary: 'screens_verified', done: 12, total: 38, pct: 32, estimate: { low: 60, high: 120 } });
  expect(screens.measures).toEqual([
    { id: 'screens_recorded', count: 38, total: 38, pct: 100 },
    { id: 'screens_verified', count: 12, total: 38, pct: 32 },
  ]);
  expect(tests.measures).toEqual([{ id: 'tests_mapped', count: 232 }, { id: 'tests_run', count: 142, total: 232, pct: 61 }]);
  expect(model.overall).toMatchObject({ basis: 'estimated', pct: 50, deliverablesDone: 1, deliverables: 4, agents: 3 });
  const unweighted = buildProgress({ ...SAMPLE_PROGRESS, estimates: [] });
  expect(unweighted.overall).toMatchObject({ basis: 'selected', done: 200, total: 478, pct: 42 });
});

test('mixed selections and both defer paths retain products and exclude unchecked cells exactly once', () => {
  expect(group('left').map(x => x.title)).toEqual(['iOS app', 'SDK']);
  for (const asYouGo of [true, false]) {
    const skipped = buildProgress({ ...SAMPLE_PROGRESS, cells: SAMPLE_PROGRESS.cells.map(x => ({ ...x, selected: false, asYouGo })) });
    expect(skipped.overall).toBeNull();
    const left = skipped.groups.find(g => g.id === 'left')!.items;
    expect(left).toHaveLength(6);
    expect(left.filter(x => x.component).every(x => x.asYouGo === asYouGo)).toBe(true);
  }
});

test('pending inventories and unindexed executions have no percentage, and a complete zero stays zero', () => {
  const known = { count: 4, total: 4, totalKnown: true };
  const pending = { count: 0, total: 0, totalKnown: false };
  const part = { sprintId: 'web', directory: '', suite: '', screensRecorded: known, screensVerified: known };
  const sprints = ['web', 'phone'].map(id => ({ id, name: 'Screens · ' + id, stage: 'Inventory', phaseId: 'inventory' }));
  const partial = buildProgress({ ...empty, sprints, parts: [part, { ...part, sprintId: 'phone', screensRecorded: pending, screensVerified: pending }] });
  expect(partial.overall?.pct).toBeUndefined();
  const zero = { ...pending, totalKnown: true };
  const none = buildProgress({ ...empty, sprints: sprints.slice(0, 1), parts: [{ ...part, screensRecorded: zero, screensVerified: zero }] });
  expect(none.groups[0].items[0].measures?.[0]).toEqual({ id: 'screens_recorded', count: 0, total: 0 });
  expect(none.overall?.pct).toBeUndefined();
  const unindexed = buildProgress({ ...empty, parts: [{ sprintId: '', directory: '', suite: 'Smoke', testsMapped: pending, testsRun: { ...pending, count: 7 } }] });
  expect(unindexed.groups[0].items[0].measures?.at(-1)).toEqual({ id: 'tests_run', count: 7 });
  expect(unindexed.overall?.pct).toBeUndefined();
});

test('only work with no capability uses task counts, once the board loads', () => {
  const sprint = { id: 'one', name: 'Guide', stage: 'Writing', phaseId: 'execute', counts: { done: 1, total: 4 } };
  expect(buildProgress({ ...empty, sprints: [sprint] }).overall).toMatchObject({ basis: 'tasks', pct: 25 });
  expect(buildProgress({ ...empty, sprints: [{ ...sprint, counts: { done: 0, total: 0 } }] }).overall?.pct).toBeUndefined();
  const early = buildProgress({ ...SAMPLE_PROGRESS, loaded: false });
  expect(early.overall).toBeNull();
  expect(early.loading).toBe(true);
  expect(early.groups.flatMap(g => g.items).some(x => x.id.startsWith('sprint:'))).toBe(false);
  expect(buildProgress(empty)).toEqual({ groups: [], overall: null, loading: false });
});

test('the open step refreshes evidence without changing the board and stops on unmount', async () => {
  const snapshots: number[] = [];
  let reads = 0;
  const stop = pollProgress(async () => {
    const n = ++reads;
    if (n === 2) throw new Error('transient');
    return SAMPLE_PROGRESS.parts.map(p => p.screensVerified && p.sprintId === 'sp-fe-ui'
      ? { ...p, screensVerified: { ...p.screensVerified, count: n === 1 ? 12 : 38 } } : p);
  }, parts => {
    snapshots.push(buildProgress({ ...SAMPLE_PROGRESS, parts }).overall!.pct!);
    if (snapshots.length === 2) stop();
  }, 5);
  try {
    await expect.poll(() => snapshots).toEqual([50, 89]);
    expect(reads).toBe(3);
  } finally { stop(); }
});

test('a shared screen uses its linked source directory once and requires both reviews', () => {
  const measure = { count: 1, total: 1, totalKnown: true };
  const part = { sprintId: 'combined', screenId: 'home', directory: 'apps/web/src', suite: '', screensRecorded: measure, screensVerified: measure };
  const projected = buildProgress({
    ...empty,
    cells: [{ kind: 'interface', component: 'apps/web', selected: true }, { kind: 'interface', component: 'apps/mobile', selected: false }],
    parts: [part, { ...part, sprintId: 'second', screensVerified: { ...measure, count: 0 } },
      { ...part, screenId: 'mobile', directory: 'apps/mobile/src' }],
  });
  expect(projected.overall).toMatchObject({ done: 0, total: 1, pct: 0 });
  expect(projected.groups[0].items[0].title).toBe('Web');
});
