import { create } from '@bufbuild/protobuf';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing, ProjectSettingsSchema } from '@lgtm/api/projects';
import { decisionOf } from '../src/screens/import-center/progress-decision';
import { expect, test } from '@playwright/test';
import { buildProgress, type ProgressInput } from '../src/screens/import-center/progress-model';
import { GetImportExtrasInventoryResponseSchema } from '@lgtm/api/requests';
import { GetImportProgressResponseSchema } from '@lgtm/api/work';
import { planRows } from '../src/screens/import-center/plan-rows';
import { pollProgress, progressReader } from '../src/screens/import-center/progress-poll';
import { SAMPLE_PROGRESS } from './support/import-progress-data';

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

test('a failed preview pauses only its unfinished interface row and preserves the counts', () => {
  const blocked = buildProgress(SAMPLE_PROGRESS, ['sp-fe-ui']);
  const rows = (id: string) => blocked.groups.find(g => g.id === id)!.items;
  expect(rows('needs').find(x => x.capability === 'interface')).toMatchObject({ state: 'blocked', done: 12, total: 38 });
  expect(rows('running').filter(x => x.capability)).toEqual(group('running').filter(x => x.capability === 'tests'));
  expect(rows('done')).toEqual(group('done'));
  expect(rows('left')).toEqual(group('left'));
  expect(blocked.overall).toEqual(model.overall);
  expect(buildProgress(SAMPLE_PROGRESS, ['sp-ui-kit', 'sp-fe-tests', ''])).toEqual(model);
  const both = { ...SAMPLE_PROGRESS, requests: [], sprints: SAMPLE_PROGRESS.sprints.map(sp => sp.id === 'sp-ui-kit' ? { ...sp, phaseId: 'execute' } : sp) };
  const separate = buildProgress(both, ['sp-fe-ui']);
  expect(separate.groups.find(g => g.id === 'running')!.items.find(x => x.title === 'Ui kit')).toBeDefined();
});

test('selected component rows use every step and weight the overall bar by elapsed estimates', () => {
  const [discovery, screens, tests] = group('running');
  expect(discovery.estimate).toBeUndefined();
  expect(group('done')[1]).toMatchObject({ primary: 'interface', done: 46, total: 46, pct: 100, measures: [
    { id: 'components_built', count: 46, total: 46 },
    { id: 'components_verified', count: 46, total: 46 },
  ] });
  expect(screens).toMatchObject({ primary: 'interface', done: 12, total: 38, pct: 66, estimate: { low: 60, high: 120 } });
  expect(screens.measures).toEqual([
    { id: 'screens_built', asset: 'screens', count: 38, total: 38 },
    { id: 'screens_verified', asset: 'screens', count: 12, total: 38 },
  ]);
  expect(tests.measures).toEqual([{ id: 'tests_mapped', count: 232 }, { id: 'tests_run', count: 142, total: 232, pct: 61 }]);
  expect(model.overall).toMatchObject({ basis: 'estimated', workPct: 70, deliverablesDone: 1, deliverables: 4, agents: 3 });
  const unweighted = buildProgress({ ...SAMPLE_PROGRESS, estimates: [] });
  expect(unweighted.overall).toMatchObject({ basis: 'selected', done: 200, total: 478, workPct: 51, pct: 50 });
});

test('mixed selections and both defer paths retain products and exclude unchecked cells exactly once', () => {
  expect(group('left').map(x => x.title)).toEqual(['iOS app', 'SDK']);
  for (const asYouGo of [true, false]) {
    const skipped = buildProgress({ ...SAMPLE_PROGRESS, cells: SAMPLE_PROGRESS.cells.map(x => ({ ...x, timing: asYouGo ? Timing.AS_YOU_GO : Timing.SKIP })) });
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
  expect(none.groups[0].items[0].measures?.[0]).toEqual({ id: 'screens_built', asset: 'screens', count: 0, total: 0 });
  expect(none.overall?.pct).toBeUndefined();
  const unindexed = buildProgress({ ...empty, parts: [{ sprintId: '', directory: '', suite: 'Smoke', testsMapped: pending, testsRun: { ...pending, count: 7 } }] });
  expect(unindexed.groups[0].items[0].measures?.at(-1)).toEqual({ id: 'tests_run', count: 7 });
  expect(unindexed.overall?.pct).toBeUndefined();
});

test('only work with no capability uses task counts, once the board loads', () => {
  const sprint = { id: 'one', name: 'Guide', stage: 'Writing', phaseId: 'execute', counts: { done: 1, total: 4 } };
  expect(buildProgress({ ...empty, sprints: [sprint] }).overall).toMatchObject({ basis: 'tasks', workPct: 25 });
  expect(buildProgress({ ...empty, sprints: [{ ...sprint, counts: { done: 0, total: 0 } }] }).overall?.pct).toBeUndefined();
  const early = buildProgress({ ...SAMPLE_PROGRESS, loaded: false });
  expect(early.overall).toBeNull();
  expect(early.loading).toBe(true);
  expect(early.groups.flatMap(g => g.items).some(x => x.id.startsWith('sprint:'))).toBe(false);
  expect(buildProgress(empty)).toEqual({ groups: [], overall: null, loading: false, reviews: [], drawing: [], delivery: 'queued' });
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
    snapshots.push(buildProgress({ ...SAMPLE_PROGRESS, parts }).overall!.workPct!);
    if (snapshots.length === 2) stop();
  }, 5);
  try {
    await expect.poll(() => snapshots).toEqual([70, 89]);
    expect(reads).toBe(3);
  } finally { stop(); }
});

test('a shared screen uses its linked source directory once and requires both reviews', () => {
  const measure = { count: 1, total: 1, totalKnown: true };
  const part = { sprintId: 'combined', screenId: 'home', directory: 'apps/web/src', suite: '', screensRecorded: measure, screensVerified: measure };
  const projected = buildProgress({
    ...empty,
    cells: [{ kind: 'interface', component: 'apps/web', timing: Timing.NOW }, { kind: 'interface', component: 'apps/mobile', timing: Timing.SKIP }],
    parts: [part, { ...part, sprintId: 'second', screensVerified: { ...measure, count: 0 } },
      { ...part, screenId: 'mobile', directory: 'apps/mobile/src' }],
  });
  expect(projected.overall).toMatchObject({ done: 0, total: 1, workPct: 50 });
  expect(projected.groups[0].items[0].title).toBe('Web');
});

test('a confirmed empty grid settles Extras without adding work', () => {
  const settings = create(ProjectSettingsSchema, { importExtras: {} });
  const noCells = buildProgress({ ...empty, leftOut: SAMPLE_PROGRESS.leftOut, ...decisionOf(settings) });
  expect(noCells.decision).toEqual({ suites: [] });
  expect(noCells.groups[0].items.map(x => x.title)).toEqual(['iOS app']);
});

test('only Now contributes to the total for a mixed decision, even with recorded deferred work', () => {
  const settings = create(ProjectSettingsSchema, { importExtras: { suites: ['web'], cells: [
    { component: 'apps/frontend', part: ImportPart.TESTS, timing: Timing.NOW },
    { component: 'apps/frontend', part: ImportPart.INTERFACE, timing: Timing.AS_YOU_GO },
    { component: 'api-server', part: ImportPart.TESTS, timing: Timing.AS_YOU_GO },
    { component: 'ui-kit', part: ImportPart.INTERFACE, timing: Timing.SKIP },
    { component: 'SDK', part: ImportPart.TESTS, timing: Timing.SKIP },
  ] } });
  const result = buildProgress({ ...SAMPLE_PROGRESS, ...decisionOf(settings) });
  expect(result.overall).toMatchObject({ done: 142, total: 232, deliverables: 1 });
  const left = result.groups.find(g => g.id === 'left')!.items.filter(i => i.component);
  expect(left.filter(i => i.asYouGo)).toHaveLength(2);
  expect(left.filter(i => !i.asYouGo)).toHaveLength(2);
});

test('unmapped screens and demos gain weight only after their owner is mapped', () => {
  const done = { count: 1, totalKnown: true, total: 1 };
  const part = { kind: 'interface' as const, sprintId: '', suite: '', directory: '' };
  const input: ProgressInput = { ...empty, cells: [{ component: 'web', kind: 'interface', timing: Timing.NOW }],
    parts: [
      { ...part, screenId: 'inbox', component: 'web', screensRecorded: done, screensVerified: done },
      { ...part, screenId: 'settings', screensRecorded: done, screensVerified: { ...done, count: 0 } },
      { ...part, componentId: 'button', componentsRecorded: done, componentsVerified: done },
    ] };
  const result = buildProgress(input);
  expect(result.overall).toMatchObject({ done: 1, total: 1, workPct: 100, deliverables: 1 });
  expect(result.groups.find(g => g.id === 'unresolved')?.items.map(x => x.title)).toEqual(['settings', 'button']);
  const mapped = buildProgress({ ...input, parts: input.parts.map(p => ({ ...p, component: 'web' })) });
  expect(mapped.overall).toMatchObject({ done: 2, total: 3, workPct: 83 });
});

test('the agreed screens give a percentage that starts low and never falls while the teams list their work', () => {
  const unknown = { count: 0, total: 0, totalKnown: false };
  const m = (count: number) => ({ count, total: 1, totalKnown: true });
  const agreed: Record<string, number> = { entry: 33, repository: 22, project: 34, dialogs: 0 };
  const phases: Record<string, string> = { guide: 'execute', site: 'inventory', entry: 'queued', repository: 'queued', project: 'queued', dialogs: 'queued' };
  const guide = { done: 0, total: 4 };
  // Each listed assignment has its items, and the first ones of them passed every step.
  const listed = new Map<string, { items: number; passed: number }>();
  const ids = Object.keys(phases);
  const input = (): ProgressInput => ({ ...empty,
    cells: [{ component: 'src/client', kind: 'interface', timing: Timing.NOW }],
    sprints: ids.map(id => ({ id, name: id, stage: '', phaseId: phases[id]!, ...(id === 'guide' && { counts: guide }) })),
    parts: ids.filter(id => id !== 'guide').flatMap(id => {
      const own = listed.get(id);
      if (!own) return [{ kind: 'interface' as const, sprintId: id, suite: '', directory: '', inventoryPending: true, agreedScreens: agreed[id] ?? 0, screensRecorded: unknown, screensVerified: unknown }];
      return Array.from({ length: own.items }, (_, i) => ({ kind: 'interface' as const, sprintId: '', suite: '', component: 'src/client', directory: 'src/client', screenId: id + i,
        screensBuilt: m(i < own.passed ? 1 : 0), screensRecorded: m(i < own.passed ? 1 : 0), screensVerified: m(i < own.passed ? 1 : 0) }));
    }),
    buildWork: [...listed.keys()].map(sprintId => ({ sprintId, component: 'src/client', tasks: { count: 0, total: 0, totalKnown: true } })) });
  let last = 0;
  const pct = () => {
    const now = buildProgress(input());
    expect(now.groups.some(g => g.id === 'unresolved')).toBe(false);
    expect(now.overall!.pct).toBeGreaterThanOrEqual(last);
    return last = now.overall!.pct!;
  };
  expect(pct()).toBe(0);
  const built = () => planRows(input().sprints, input()).map(r => r.built);
  expect(built().slice(2, 5)).toEqual([33, 22, 34].map(total => [{ unit: 'screens', done: 0, total }]));
  guide.done = 4;
  phases.site = 'execute';
  listed.set('site', { items: 150, passed: 0 });
  pct();
  listed.set('site', { items: 150, passed: 150 });
  // The first team is one of five, and its work is a small part of the whole.
  expect(pct()).toBeLessThan(20);
  for (const [id, items] of [['entry', 300], ['repository', 240], ['project', 310], ['dialogs', 180]] as const) {
    phases[id] = 'execute';
    listed.set(id, { items, passed: 0 });
    pct();
  }
  for (const [id, own] of listed) { listed.set(id, { ...own, passed: own.items }); pct(); }
  expect(last).toBeGreaterThan(95);
  // A team that ended without a list is a problem again.
  listed.delete('dialogs');
  phases.dialogs = 'done';
  const ended = buildProgress(input());
  expect(ended.overall!.pct).toBeUndefined();
  expect(ended.groups.find(g => g.id === 'unresolved')!.items[0]).toMatchObject({ title: 'dialogs', reason: 'pending' });
});

test('unattributed work remains pending even alongside two finished cells and complete tasks', () => {
  const m = { count: 1, totalKnown: true, total: 1 };
  const pending = { count: 0, totalKnown: false, total: 0 };
  const selected = ['apps/web', 'apps/phone'];
  const sprints = [...selected, 'Sign-in'].map(id => ({ id, name: id, phaseId: 'done', stage: 'Verified', counts: { done: 2, total: 2 } }));
  const projected = buildProgress({ ...empty, sprints,
    cells: selected.map(component => ({ component, kind: 'interface', timing: Timing.NOW })),
    parts: [
      ...selected.map(component => ({ sprintId: component, suite: '', directory: '', component, screensRecorded: m, screensVerified: m })),
      { sprintId: 'Sign-in', suite: '', directory: '', inventoryPending: true, screensRecorded: pending, screensVerified: pending },
    ],
  });
  expect(projected.overall).toMatchObject({ deliverables: 3, deliverablesDone: 2 });
  expect(projected.overall?.pct).toBeUndefined();
  expect(projected.groups.find(g => g.id === 'unresolved')!.items[0]).toMatchObject({ title: 'Sign-in', reason: 'pending' });
  const testSprint = buildProgress({ ...empty, sprints: [{ ...sprints[0], name: 'Tests · Server' }] });
  expect(testSprint.overall?.pct).toBeUndefined();
  expect(testSprint.overall?.deliverablesDone).toBe(0);
});

test('a recorded screen without an owner stays unmapped even when its assignment is complete', () => {
  const done = { count: 1, totalKnown: true, total: 1 };
  const part = { suite: '', directory: '', screensRecorded: done, screensVerified: done };
  const projected = buildProgress({ ...empty,
    sprints: [{ id: 'login', name: 'Sign-in', phaseId: 'done', stage: 'Verified', counts: { done: 2, total: 2 } }],
    cells: [{ component: 'web', kind: 'interface', timing: Timing.NOW }],
    parts: [
      { ...part, sprintId: '', component: 'web', screenId: 'home' },
      { ...part, sprintId: 'login', screenId: 'sign-in', directory: 'outside' },
    ],
  });
  expect(projected.overall).toMatchObject({ deliverables: 1, done: 1, total: 1, workPct: 100 });
  expect(projected.groups.find(g => g.id === 'unresolved')!.items[0]).toMatchObject({ title: 'Sign-in', reason: 'unmapped' });
});

test('a standalone test row follows the authorized stage and run status independently of coverage', () => {
  const mapped = { count: 20, totalKnown: false, total: 0 };
  const common = { sprintId: '', directory: '', suite: 'web', testsMapped: mapped };
  const projected = (testingStage: string, runState: string, testsRun?: typeof mapped) =>
    buildProgress({ ...empty, parts: [{ ...common, testingStage, runState, testsRun }] }).groups[0].items[0];
  expect(projected('configure', '')).toMatchObject({ state: 'done' });
  expect(projected('baseline', 'passed', mapped)).toMatchObject({ state: 'done' });
  expect(projected('baseline', 'failed', { count: 12, totalKnown: true, total: 20 })).toMatchObject({ state: 'done', pct: 60 });
  expect(projected('baseline', 'running', { count: 20, totalKnown: true, total: 20 })).toMatchObject({ state: 'run', pct: 100 });
  expect(projected('baseline', 'stopped', mapped).state).toBe('unresolved');
});

test('a stale accepted screen leaves Done until its current evidence passes', () => {
  const measured = { count: 1, totalKnown: true, total: 1 };
  const result = buildProgress({ ...empty, sprints: [{ id: 's', name: 'Web', phaseId: 'done', stage: 'Verified' }],
    parts: [{ sprintId: 's', suite: '', directory: '', screensRecorded: measured, screensVerified: { ...measured, count: 0 }, acceptanceStale: true }] });
  expect(result.groups.map(g => g.id)).toEqual(['unresolved']);
  expect(result.groups[0].items[0]).toMatchObject({ reason: 'stale', done: 0, pct: 50 });
  expect(result.overall?.deliverablesDone).toBe(0);
});

test('documenting commands never adds executable work or blocks a mixed baseline percentage', () => {
  const docs: ProgressInput = {
    ...empty, decision: { suites: [] },
    cells: [{ component: 'web', kind: 'tests', timing: Timing.NOW }],
    estimates: [{ component: 'web', kind: 'tests', low: 5, high: 10 }],
    parts: [{ kind: 'tests', component: 'web', sprintId: '', directory: '', suite: '', testingStage: 'documentation' }],
  };
  const pending = buildProgress(docs);
  expect(pending.overall).toBeNull();
  expect(pending.groups[0].items[0]).toMatchObject({ title: 'Web', reason: 'documentation' });
  expect(pending.groups[0].items[0].estimate).toBeUndefined();
  const documented = { ...docs.parts[0], testingStage: 'documented' };
  const only = buildProgress({ ...docs, parts: [documented] });
  expect(only.overall).toBeNull();
  expect(only.groups).toMatchObject([{ id: 'done', items: [{ title: 'Web', reason: 'documented' }] }]);

  const guide = { id: 'g', name: 'Guide to web tests', phaseId: 'done', stage: 'Verified', counts: { done: 2, total: 2 } };
  const withGuide = buildProgress({ ...docs, parts: [documented], sprints: [guide] });
  expect(withGuide.overall).toMatchObject({ basis: 'tasks', workPct: 100, done: 2, total: 2, deliverables: 1 });

  const mixed = buildProgress({
    ...docs, decision: { ...docs.decision!, suites: ['server'] },
    cells: [...docs.cells, { component: 'api', kind: 'tests', timing: Timing.NOW }],
    parts: [documented, { kind: 'tests', component: 'api', sprintId: '', directory: '', suite: 'server',
      testingStage: 'baseline', runState: 'passed', testsRun: { count: 3, total: 3, totalKnown: true } }],
  });
  expect(mixed.groups.map(g => g.id)).toEqual(['done']);
  expect(mixed.overall).toMatchObject({ workPct: 100, total: 3, done: 3, deliverables: 1, deliverablesDone: 1 });
});

test('a standalone component and a screen with the same identifier count separately and shared demos count once', () => {
  const done = { count: 1, total: 1, totalKnown: true };
  const part = { sprintId: 'kit', component: 'kit', directory: 'kit/src', suite: '' };
  const demo = { ...part, componentId: 'search', componentsRecorded: done, componentsVerified: done };
  const input: ProgressInput = { ...empty, cells: [{ kind: 'interface', component: 'kit', timing: Timing.NOW }],
    sprints: ['kit', 'other'].map(id => ({ id, name: id, phaseId: 'collect', stage: 'Integration' })),
    parts: [demo, { ...demo, sprintId: 'other', componentsVerified: { ...done, count: 0 } },
      { ...part, screenId: 'search', screensRecorded: done, screensVerified: done }] };
  const result = buildProgress(input);
  expect(result.groups[0].items[0]).toMatchObject({ primary: 'interface', done: 1, total: 2, pct: 75 });
  expect(result.overall).toMatchObject({ done: 1, total: 2, workPct: 75 });
  expect(buildProgress({ ...input, parts: [demo, { ...demo, sprintId: 'other' }] }).overall)
    .toMatchObject({ done: 1, total: 1, workPct: 100 });
});

test('Skip previews leaves the agreed guide and any separate substitute in the total', () => {
  const guide = { id: 'guide', name: 'Guide to the web interface', phaseId: 'done', stage: 'Verified', counts: { done: 2, total: 2 } };
  const scope: ProgressInput = { ...empty, decision: { suites: [] },
    cells: [{ kind: 'interface', component: 'apps/web', timing: Timing.NOW }, { kind: 'interface', component: 'apps/admin', timing: Timing.SKIP }],
    leftOut: [{ kind: 'interface', label: 'apps/web', answer: 'Skip previews' }], sprints: [guide] };
  const result = buildProgress(scope);
  expect(result.overall).toMatchObject({ done: 2, total: 2, deliverables: 1, workPct: 100 });
  expect(result.groups.map(g => g.id)).toEqual(['done', 'left']);
  expect(result.groups[1].items).toMatchObject([
    { title: 'Web', component: true, answer: 'Skip previews' }, { title: 'Admin', component: true, answer: '' },
  ]);
  const substitute = { ...guide, id: 'alt', name: 'Static interface design for apps/web', phaseId: 'execute', counts: { done: 1, total: 2 } };
  const revised = buildProgress({ ...scope, sprints: [guide, substitute] });
  expect(revised.overall).toMatchObject({ done: 3, total: 4, deliverables: 2, workPct: 75 });
});

test('each assigned component shows its review of a shared page while overall counts the page once', () => {
  const measure = { count: 1, total: 1, totalKnown: true };
  const components = ['apps/web', 'packages/buttons'];
  const sprints = components.map(id => ({ id, name: id, phaseId: 'done', stage: 'Verified' }));
  const parts = components.map(component => ({ sprintId: component, component, screenId: 'home', directory: '', suite: '',
    screensRecorded: measure, screensVerified: measure }));
  const input: ProgressInput = { ...empty, sprints, cells: components.map(component => ({ kind: 'interface', component, timing: Timing.NOW })), parts };
  const result = buildProgress(input);
  expect(result.groups.map(g => g.id)).toEqual(['done']);
  expect(result.groups[0].items.map(x => x.pct)).toEqual([100, 100]);
  expect(result.overall).toMatchObject({ done: 1, total: 1, workPct: 100, deliverablesDone: 2 });
  parts[1].screensVerified = { ...measure, count: 0 };
  expect(buildProgress(input).overall).toMatchObject({ done: 0, total: 1, workPct: 50 });
});

test('one assignment shares Home between two selected paths and keeps the button demo separate', () => {
  const measure = { count: 1, total: 1, totalKnown: true };
  const part = { sprintId: 'combined', directory: '', suite: '' };
  const paths = ['apps/web', 'packages/buttons'];
  const home = paths.map(component => ({ ...part, component, screenId: 'home', screensRecorded: measure, screensVerified: measure }));
  const demo = { ...part, component: 'packages/buttons', componentId: 'button', componentsRecorded: measure, componentsVerified: measure };
  const input: ProgressInput = {
    ...empty,
    cells: paths.map(component => ({ kind: 'interface', component, timing: Timing.NOW })),
    sprints: [{ id: 'combined', name: 'Import apps/web and packages/buttons', phaseId: 'done', stage: 'Verified' }],
    parts: [demo, ...home],
  };
  const result = buildProgress(input);
  expect(result.groups.map(g => g.id)).toEqual(['done']);
  expect(result.groups[0].items).toMatchObject([
    { title: 'Web', done: 1, total: 1, pct: 100 },
    { title: 'Buttons', done: 2, total: 2, pct: 100 },
  ]);
  expect(result.overall).toMatchObject({ done: 2, total: 2, workPct: 100, deliverables: 2, deliverablesDone: 2 });
  const partial = buildProgress({ ...input, sprints: [{ ...input.sprints[0], phaseId: 'collect' }],
    parts: [demo, ...home.map(p => ({ ...p, screensVerified: { ...measure, count: 0 } }))] });
  expect(partial.overall).toMatchObject({ done: 1, total: 2, workPct: 75, deliverablesDone: 0 });
});

test('shared pages and library demos with the same identifier each contribute once across owners', () => {
  const measure = { count: 1, total: 1, totalKnown: true };
  const owners = ['apps/web', 'packages/kit'];
  const input: ProgressInput = {
    ...empty,
    cells: owners.map(component => ({ kind: 'interface', component, timing: Timing.NOW })),
    sprints: owners.map(id => ({ id, name: id, phaseId: 'collect', stage: 'Integration' })),
    parts: owners.flatMap((component, i) => {
      const part = { sprintId: component, component, directory: '', suite: '' };
      return [
        { ...part, screenId: 'search', screensRecorded: measure, screensVerified: measure },
        { ...part, componentId: 'search', componentsRecorded: measure, componentsVerified: { ...measure, count: 1 - i } },
      ];
    }),
  };
  const result = buildProgress(input);
  expect(result.groups[0].items.map(x => x.pct)).toEqual([75, 75]);
  expect(result.overall).toMatchObject({ done: 1, total: 2, workPct: 75 });
});

test('the selected drawing counts checked states even when several assignments share it', () => {
  const one = { count: 1, total: 1, totalKnown: true };
  const common = { sprintId: '', component: 'web', directory: 'web', suite: '' };
  const project = (count: number) => buildProgress({ ...empty,
    cells: [{ kind: 'interface', component: 'web', timing: Timing.NOW }],
    parts: [
      { ...common, componentId: 'button', componentsRecorded: one, componentsVerified: one },
      { ...common, screenId: 'home', screensRecorded: one, screensVerified: { ...one, count } },
    ] });
  expect(project(0).groups[0].items[0]).toMatchObject({ state: 'run', done: 1, total: 2, pct: 75 });
  expect(project(1).groups[0].items[0]).toMatchObject({ state: 'done', done: 2, total: 2, pct: 100 });
});

test('the combined drawing counts a shared state once across a blocked and an active assignment', () => {
  const one = { count: 1, total: 1, totalKnown: true };
  const screen = { component: 'web', directory: 'web', suite: '', screenId: 'home', screensRecorded: one, screensVerified: one };
  const input: ProgressInput = {
    ...empty,
    cells: ['web', 'kit', 'later'].map(component => ({ component, timing: Timing.NOW, kind: 'interface' })),
    leftOut: [{ kind: 'interface', label: 'later', answer: 'Skip previews' }],
    sprints: ['collect', 'blocked'].map(phaseId => ({ id: phaseId, phaseId, name: 'Screens of web', stage: 'Integration' })),
    parts: [
      { ...screen, sprintId: 'collect' }, { ...screen, sprintId: 'blocked', screensVerified: { ...one, count: 0 } },
      { ...screen, sprintId: '', component: 'later', screenId: 'deferred' },
      { component: 'kit', directory: 'kit', suite: '', sprintId: '', componentId: 'button', componentsRecorded: one, componentsVerified: one },
    ],
  };
  const result = buildProgress(input);
  expect(result.groups.map(group => group.id)).toEqual(['needs', 'done', 'left']);
  expect(result.groups[0].items[0]).toMatchObject({ title: 'Web', state: 'blocked', total: 1, done: 0 });
  expect(result.overall).toMatchObject({ done: 1, total: 2, workPct: 75, deliverables: 2 });
});

test('empty screen assignments keep their board status even when their titles name a selected interface', () => {
  const verified = { count: 1, total: 1, totalKnown: true };
  const input: ProgressInput = { ...empty,
    cells: [{ kind: 'interface', component: 'apps/web', timing: Timing.NOW }],
    sprints: [
      { id: 'web', name: 'Web', phaseId: 'done', stage: 'Verified' },
      { id: 'guide', name: 'Guide to the web interface', phaseId: 'done', stage: 'Verified', counts: { done: 2, total: 2 } },
      { id: 'register', name: 'Register retained screens', phaseId: 'collect', stage: 'Integration' },
    ],
    emptyScreenSprintIds: ['guide', 'register'],
    parts: [{ sprintId: 'web', component: 'apps/web', screenId: 'home', directory: '', suite: '', screensRecorded: verified, screensVerified: verified }],
  };
  const result = buildProgress(input);
  expect(result.groups).toMatchObject([
    { id: 'running', items: [{ title: 'Register retained screens', state: 'run' }] },
    { id: 'done', items: [{ title: 'Web', pct: 100 }, { title: 'Guide to the web interface', done: 2, total: 2 }] },
  ]);
  const finished = buildProgress({ ...input, sprints: input.sprints.map(s => ({ ...s, phaseId: 'done' })) });
  expect(finished.overall).toMatchObject({ workPct: 100, deliverables: 3, deliverablesDone: 3 });
});

test('a shared Go baseline completes both packages with one execution count and no invented denominator', () => {
  const paths = ['apps/web', 'apps/server'];
  const unknown = { count: 0, totalKnown: false, total: 0 };
  const part = { sprintId: '', suite: 'unit', directory: '', sharedComponents: paths,
    testingStage: 'baseline', runState: 'passed', testsMapped: unknown, testsRun: { ...unknown, count: 2 } };
  const input: ProgressInput = { ...empty, decision: { suites: ['unit'] },
    cells: paths.map(component => ({ component, kind: 'tests', timing: Timing.NOW })), parts: [part] };
  const result = buildProgress(input);
  expect(result.groups).toMatchObject([{ id: 'done', items: [{ title: 'Web' }, { title: 'Server' }] }]);
  expect(result.overall).toMatchObject({ deliverables: 2, deliverablesDone: 2 });
  expect(result.overall?.pct).toBeUndefined();
  const executions = (model: typeof result) => model.groups.flatMap(g => g.items.flatMap(i => i.measures ?? [])).filter(m => m.id === 'tests_run');
  expect(executions(result)).toEqual([{ id: 'tests_run', count: 2, suite: 'unit' }]);
  for (const [runState, group] of [['running', 'running'], ['stopped', 'unresolved'], ['failed', 'done']]) {
    const changed = buildProgress({ ...input, parts: [{ ...part, runState }] });
    expect(changed.groups).toMatchObject([{ id: group, items: [{ title: 'Web' }, { title: 'Server' }] }]);
  }
  const partial = buildProgress({ ...input, parts: [
    { ...part, testsRun: { ...unknown, count: 1 } },
    { ...part, sharedComponents: [], component: paths[0], testsMapped: { ...unknown, count: 1 }, testsRun: { ...unknown, count: 1 } },
  ] });
  expect(executions(partial)).toEqual([{ id: 'tests_run', count: 1 }, { id: 'tests_run', count: 1, suite: 'unit' }]);
  expect(partial.overall?.pct).toBeUndefined();
  const assigned = buildProgress({ ...input, parts: [{ ...part, sprintId: 'baseline' }],
    sprints: [{ id: 'baseline', name: 'Tests', phaseId: 'done', stage: 'Verified' }] });
  expect(assigned.overall).toMatchObject({ deliverables: 2, deliverablesDone: 2 });
  expect(assigned.groups[0].items[1].sharedSuites).toEqual(['unit']);
  const excluded = buildProgress({ ...input, decision: { ...input.decision!, suites: [] } });
  expect(executions(excluded)).toEqual([]);
  expect(excluded.overall?.deliverablesDone).toBe(0);
});

test('reopening Import uses the pinned Extras ranges for sibling folders after the checkout changes', async () => {
  const paths = ['clients/web', 'clients/mobile'];
  const part = ImportPart.INTERFACE;
  const pinned = create(GetImportExtrasInventoryResponseSchema, {
    allowedParts: [part], componentPaths: paths,
    inventory: { head: 'start', components: paths.map((name, i) => ({ name, screens: i ? 1 : 9 })),
      estimates: paths.map((component, i) => ({ component, part, minutesLow: i ? 3 : 27, minutesHigh: i ? 8 : 72 })) },
  });
  const requests: string[] = [];
  let checkout = pinned.inventory;
  const clients = {
    requests: { getImportExtrasInventory: async ({ projectId }: { projectId: string }) => {
      requests.push(projectId);
      return pinned;
    } },
    files: { repositorySetup: async () => ({ inventory: checkout }) },
    work: { getImportProgress: async () => create(GetImportProgressResponseSchema) },
  };
  const verified = { count: 1, total: 1, totalKnown: true };
  for (const head of ['start', 'changed']) {
    if (head === 'changed') checkout = create(GetImportExtrasInventoryResponseSchema, {
      inventory: { head, components: [{ name: 'clients', screens: 50 }],
        estimates: [{ component: 'clients', part, minutesLow: 150, minutesHigh: 400 }] },
    }).inventory;
    const read = progressReader('project', clients);
    const signal = new AbortController().signal;
    const { estimates } = await read(signal);
    expect((await read(signal)).estimates).toEqual(estimates);
    const result = buildProgress({ ...empty, estimates,
      cells: paths.map(component => ({ kind: 'interface', component, timing: Timing.NOW })),
      parts: paths.map((component, i) => ({ component, sprintId: '', directory: '', suite: '', screenId: String(i),
        screensRecorded: verified, screensVerified: { ...verified, count: 1 - i } })),
    });
    expect(result.groups).toMatchObject([
      { id: 'running', items: [{ estimate: { kind: 'interface', component: paths[1], low: 3, high: 8 } }] },
      { id: 'done', items: [{ estimate: { kind: 'interface', component: paths[0], low: 27, high: 72 } }] },
    ]);
    expect(result.overall).toMatchObject({ basis: 'estimated', workPct: 95 });
  }
  expect(requests).toEqual(['project', 'project']);
});

test('progress retries missing estimates and keeps partial and excluded cells unestimated', async () => {
  let attempts = 0;
  const read = progressReader('update', {
    work: { getImportProgress: async () => create(GetImportProgressResponseSchema) },
    requests: { getImportExtrasInventory: async () => {
      if (++attempts === 1) throw new Error('transient');
      if (attempts === 2) return create(GetImportExtrasInventoryResponseSchema, { productsPending: true });
      return create(GetImportExtrasInventoryResponseSchema, {
        componentPaths: ['web', 'kit'], allowedParts: [ImportPart.TESTS],
        inventory: { components: [{ name: 'web' }, { name: 'kit', testsPartial: true }],
          estimates: [
            { component: 'web', part: ImportPart.TESTS, minutesLow: 1, minutesHigh: 2 },
            { component: 'web', part: ImportPart.INTERFACE, minutesLow: 5, minutesHigh: 10 },
            { component: 'kit', part: ImportPart.TESTS, minutesLow: 10, minutesHigh: 20 },
          ] },
      });
    } },
  });
  const signal = new AbortController().signal;
  expect((await read(signal)).estimates).toEqual([]);
  expect((await read(signal)).estimates).toEqual([]);
  expect((await read(signal)).estimates).toEqual([{ kind: 'tests', component: 'web', low: 1, high: 2 }]);
});

// The numbers of issue 2718. The checks are paused, and no screen has a capture or a recorded page.
const paused = ((): ProgressInput => {
  const known = (count: number) => ({ count, total: 1, totalKnown: true });
  const unknown = { count: 0, total: 0, totalKnown: false };
  const part = { kind: 'interface' as const, component: 'src/client', directory: 'src/client', sprintId: '', suite: '' };
  return { ...empty,
    cells: [{ kind: 'interface', component: 'src/client', timing: Timing.NOW }],
    // No title names the interface. Only the server says which assignments own it.
    sprints: [{ id: 'website', name: 'Website', phaseId: 'execute', stage: 'Parallel import', counts: { done: 35, total: 41 } },
      { id: 'desktop', name: 'Desktop', phaseId: 'execute', stage: 'Parallel import', counts: { done: 18, total: 19 } }],
    parts: [
      ...Array.from({ length: 64 }, (_, i) => ({ ...part, componentId: 'state-' + i, componentsBuilt: known(1), componentsRecorded: known(1), componentsVerified: known(0) })),
      ...Array.from({ length: 45 }, (_, i) => ({ ...part, screenId: 'page-' + i, screensBuilt: unknown, screensRecorded: known(0), screensVerified: known(0) })),
    ],
    buildWork: [
      { sprintId: 'website', component: 'src/client', tasks: { count: 18, total: 21, totalKnown: true } },
      { sprintId: 'desktop', component: 'src/client', tasks: { count: 9, total: 9, totalKnown: true } },
    ],
  };
})();
const only = (input: ProgressInput) => {
  const result = buildProgress(input);
  return { item: result.groups.flatMap(g => g.items)[0]!, overall: result.overall!, group: result.groups[0]!.id };
};

test('captured components and built screens count before any check passes', () => {
  const { item, overall, group: where } = only(paused);
  expect(item.measures).toEqual([
    { id: 'components_built', asset: 'components', count: 64, total: 64 },
    { id: 'components_recorded', asset: 'components', count: 64, total: 64 },
    { id: 'components_verified', asset: 'components', count: 0, total: 64 },
    { id: 'screens_built', asset: 'screens', count: 27, total: 30, tasks: true },
    { id: 'screens_recorded', asset: 'screens', count: 0, total: 45 },
    { id: 'screens_verified', asset: 'screens', count: 0, total: 45 },
  ]);
  // Two thirds of 64 states, and 27/30 of a third of 45 screens, of 109.
  expect(item).toMatchObject({ primary: 'interface', state: 'run', done: 0, total: 109, pct: 52 });
  expect(overall).toMatchObject({ basis: 'selected', workPct: 52, deliverablesDone: 0 });
  expect(where).toBe('running');
});

test('the components alone are two thirds complete, and only the last check completes the row', () => {
  const checked = (count: number) => ({ ...paused, buildWork: [], sprints: [], parts: paused.parts.filter(p => p.componentId)
    .map((p, i) => ({ ...p, componentsVerified: { count: i < count ? 1 : 0, total: 1, totalKnown: true } })) });
  expect(only(checked(0)).item).toMatchObject({ pct: 67, state: 'run' });
  expect(only(checked(63)).item).toMatchObject({ pct: 99, state: 'run' });
  expect(only(checked(64))).toMatchObject({ item: { pct: 100, state: 'done' }, overall: { workPct: 100, deliverablesDone: 1 }, group: 'done' });
});

test('one finished step never rounds to zero, and neither does the first finished task', () => {
  const screens = paused.parts.filter(p => p.screenId);
  const silent = only({ ...paused, buildWork: [], parts: screens }).item;
  expect(silent.measures?.[0]).toEqual({ id: 'screens_built', asset: 'screens', count: 0, total: 45 });
  expect(silent.pct).toBe(0);
  expect(only(screensOf([{ sprint: 'website', count: 3, tasks: [1, 90] }])).item).toMatchObject({ pct: 1, measures: [{ count: 1, total: 90, tasks: true }, {}, {}] });
  const one = { count: 1, total: 1, totalKnown: true };
  const recorded = only({ ...paused, buildWork: [], parts: screens.map((p, i) => i ? p : { ...p, screensBuilt: one }) }).item;
  expect(recorded.measures?.[0]).toEqual({ id: 'screens_built', asset: 'screens', count: 1, total: 45 });
  expect(recorded.pct).toBe(1);
  const all = only({ ...paused, parts: screens.map(p => ({ ...p, screensBuilt: one })) }).item;
  expect(all.measures?.[0]).toEqual({ id: 'screens_built', asset: 'screens', count: 45, total: 45 });
  expect(all.pct).toBe(33);
});

const screenSteps = (input: ProgressInput) => only(input).item.measures!.filter(m => m.asset === 'screens').map(m => `${m.count}/${m.total}${m.tasks ? ' tasks' : ''}`);
/** The interface of `paused` without its components, with the given screens and finished tasks. */
const screensOf = (screens: { sprint: string; count: number; tasks: [number, number]; built?: number }[]): ProgressInput => {
  const [unknown] = paused.parts.filter(p => p.screenId);
  return { ...paused,
    sprints: screens.map(s => ({ id: s.sprint, name: s.sprint, phaseId: 'execute', stage: 'Parallel import', counts: { done: s.tasks[0], total: s.tasks[1] } })),
    parts: screens.flatMap(s => Array.from({ length: s.count }, (_, i) => ({ ...unknown!, screenId: s.sprint + '-' + i,
      ...(i < (s.built ?? 0) && { screensBuilt: { count: 1, total: 1, totalKnown: true } }) }))),
    buildWork: screens.map(s => ({ sprintId: s.sprint, component: 'src/client', tasks: { count: s.tasks[0], total: s.tasks[1], totalKnown: true } })) };
};

test('the title of a sprint never decides whether its tasks count as separate work', () => {
  for (const names of [['Website screens', 'Desktop screens'], ['Website', 'Desktop'], ['Unit tests of the website', 'Desktop']]) {
    const input = screensOf([{ sprint: 'website', count: 42, tasks: [18, 21] }, { sprint: 'desktop', count: 3, tasks: [9, 9] }]);
    const { item, overall } = only({ ...input, sprints: input.sprints.map((s, i) => ({ ...s, name: names[i]! })) });
    expect(item.pct).toBe(30);
    expect(overall).toMatchObject({ workPct: 30, deliverables: 1 });
  }
  // The states of a component have their own record. Its assignment brings no tasks, and still does not count beside them.
  const kit = { ...paused, sprints: [{ id: 'kit', name: 'Kit', phaseId: 'execute', stage: 'Parallel import', counts: { done: 26, total: 27 } }],
    parts: paused.parts.filter(p => p.componentId), buildWork: [{ sprintId: 'kit', component: 'src/client' }] };
  expect(only(kit)).toMatchObject({ item: { pct: 67 }, overall: { workPct: 67, deliverables: 1 } });
});

test('recording a page never moves the progress backwards', () => {
  const at = (built: number) => screensOf([{ sprint: 'website', count: 42, tasks: [18, 21] }, { sprint: 'desktop', count: 3, tasks: [9, 9], built }]);
  for (const built of [0, 1, 2, 3]) {
    expect(screenSteps(at(built))).toEqual(['27/30 tasks', '0/45', '0/45']);
    expect(only(at(built)).overall.workPct).toBe(30);
  }
  // Ten screens, where the recorded pages belong to the sprint that is finished.
  const ten = (built: number) => only(screensOf([{ sprint: 'website', count: 8, tasks: [0, 21] }, { sprint: 'desktop', count: 2, tasks: [9, 9], built }]));
  expect([0, 1, 2].map(n => ten(n).overall.workPct)).toEqual([10, 10, 10]);
});

test('the first step shows the larger share of the finished tasks and the recorded pages', () => {
  const at = (built: number, done: number) => screensOf([{ sprint: 'website', count: 10, tasks: [done, 21], built }]);
  expect(screenSteps(at(0, 0))).toEqual(['0/10', '0/10', '0/10']);
  expect(screenSteps(at(2, 0))).toEqual(['2/10', '0/10', '0/10']);
  expect(only(at(2, 0)).item.pct).toBe(7);
  // Never both added.
  expect(screenSteps(at(2, 7))).toEqual(['7/21 tasks', '0/10', '0/10']);
  expect(only(at(2, 7)).item.pct).toBe(11);
  expect(screenSteps(at(4, 7))).toEqual(['4/10', '0/10', '0/10']);
  expect(screenSteps(at(2, 21))).toEqual(['21/21 tasks', '0/10', '0/10']);
});

test('the progress never falls while an import runs in its normal order, and only its end is 100%', () => {
  type Step = 'built' | 'captured' | 'checked';
  const known = (count: number) => ({ count, total: 1, totalKnown: true });
  const states = Array.from({ length: 5 }, (_, i) => 'state-' + i);
  // The shared page belongs to both interface paths, and only the first one counts it for the whole import.
  const screens = [...Array.from({ length: 7 }, (_, i) => ({ id: 'page-' + i, sprint: 'website' })), ...Array.from({ length: 3 }, (_, i) => ({ id: 'window-' + i, sprint: 'desktop' })), { id: 'shared', sprint: 'desktop' }];
  const paths = (id: string) => id === 'shared' ? ['src/client', 'src/desktop'] : [id.startsWith('window') ? 'src/desktop' : 'src/client'];
  const total: Record<string, number> = { guide: 4, kit: 6, website: 11, desktop: 5 };
  const done: Record<string, number> = { guide: 0, kit: 0, website: 0, desktop: 0 };
  const reached: Record<Step, Set<string>> = { built: new Set(), captured: new Set(), checked: new Set() };
  let phaseId = 'execute', delivery = 'queued';
  const now = () => buildProgress({ ...empty, delivery,
    reviews: Object.keys(total).map((id, i) => ({ assignmentId: id, number: i + 1, title: id, state: phaseId === 'done' ? 'done' : 'queued', teamId: id, reviewerId: '' })),
    cells: ['src/client', 'src/desktop'].map(component => ({ kind: 'interface' as const, component, timing: Timing.NOW })),
    sprints: Object.keys(total).map(id => ({ id, name: id, stage: '', phaseId, counts: { done: done[id]!, total: total[id]! } })),
    parts: [...states, ...screens.map(s => s.id)].flatMap(id => paths(id).map(component => {
      const has = (step: Step) => reached[step].has(id) ? 1 : 0;
      const part = { kind: 'interface' as const, component, directory: component, sprintId: '', suite: '' };
      return states.includes(id) ? { ...part, componentId: id, componentsBuilt: known(has('built')), componentsRecorded: known(has('captured')), componentsVerified: known(has('checked')) }
        : { ...part, screenId: id, screensBuilt: has('built') ? known(1) : { count: 0, total: 0, totalKnown: false }, screensRecorded: known(has('captured')), screensVerified: known(has('checked')) };
    })),
    buildWork: [{ sprintId: 'kit', component: 'src/client' },
      ...[['website', 'src/client'], ['desktop', 'src/client'], ['desktop', 'src/desktop']].map(([sprintId, component]) => (
        { sprintId: sprintId!, component: component!, tasks: { count: done[sprintId!]!, total: total[sprintId!]!, totalKnown: true } }))] });
  let last = new Map<string, number>();
  const look = () => {
    const model = now();
    const seen = new Map<string, number>([['overall', model.overall!.pct!]]);
    for (const item of model.groups.flatMap(g => g.items)) {
      seen.set(item.id, item.pct!);
      for (const m of item.measures ?? []) seen.set(item.id + m.id, m.total ? m.count / m.total : m.count);
      if (item.primary !== 'interface') continue;
      // The visible counts are the percentage.
      const of = { components: 0, screens: 0 };
      for (const m of item.measures!) if (!m.tasks) of[m.asset!] = m.total!;
      const steps = item.measures!.reduce((n, m) => n + m.count / m.total! * of[m.asset!], 0) / 3 / item.total!;
      expect(Math.abs(item.pct! - steps * 100)).toBeLessThanOrEqual(1);
      if (item.state === 'done') expect(item.pct).toBe(100);
    }
    for (const [id, value] of last) expect(seen.get(id), id).toBeGreaterThanOrEqual(value);
    last = seen;
    return model.overall!.pct!;
  };
  expect(look()).toBe(0);
  const moves: (() => void)[] = [];
  const finish = (sprint: string, count: number) => { for (let i = 0; i < count; i++) moves.push(() => { done[sprint]!++; }); };
  const reach = (step: Step, ids: string[]) => { for (const id of ids) moves.push(() => { reached[step].add(id); if (step === 'captured') reached.built.add(id); }); };
  const pages = (sprint: string) => screens.filter(s => s.sprint === sprint).map(s => s.id);
  // The desktop finishes and records its pages while the website still builds. The components are captured without a record of a demo.
  finish('guide', 4); finish('desktop', 5); finish('website', 4); reach('built', pages('desktop')); finish('kit', 6); finish('website', 3);
  reach('captured', states); reach('built', pages('website').slice(0, 6)); finish('website', 4); reach('built', pages('website').slice(6));
  reach('captured', screens.map(s => s.id)); reach('checked', [...states, ...screens.map(s => s.id)]);
  moves.forEach((move, i) => {
    move();
    const pct = look();
    expect(pct).toBeLessThan(100);
    if (i === moves.length - 1) expect(now().overall!.workPct).toBe(100);
  });
  phaseId = 'done';
  expect(look()).toBeLessThan(100);
  expect(now().overall).toMatchObject({ deliverables: 3, deliverablesDone: 3, reviewsDone: 4, reviewsTotal: 4 });
  delivery = 'done';
  expect(look()).toBe(100);
  // Only new work may lower the progress: the lead adds a screen to the agreed inventory.
  screens.push({ id: 'page-7', sprint: 'website' });
  expect(now().overall!.pct).toBeLessThan(100);
});

test('a path with nothing to draw is done and leaves the percentage to the other paths', () => {
  const cell = (component: string) => ({ kind: 'interface' as const, component, timing: Timing.NOW });
  const known = (count: number, total: number) => ({ count, total, totalKnown: true });
  const page = { kind: 'interface' as const, component: 'web', sprintId: '', directory: 'web', suite: '', screenId: 'home',
    screensBuilt: known(1, 1), screensRecorded: known(1, 1), screensVerified: known(0, 1) };
  const nothing = { kind: 'interface' as const, component: 'lib', sprintId: '', directory: 'lib', suite: '',
    componentsRecorded: known(0, 0), componentsVerified: known(0, 0) };
  const at = (parts: ProgressInput['parts']) => buildProgress({ ...empty, cells: [cell('web'), cell('lib')], parts });
  const names = (m: ReturnType<typeof at>, id: string) => m.groups.find(g => g.id === id)?.items.map(x => x.title) ?? [];
  expect(names(at([page]), 'done')).toEqual([]);
  const open = at([page, nothing]);
  expect(names(open, 'done')).toEqual(['Lib']);
  expect(names(open, 'running')).toEqual(['Web']);
  expect(open.overall!.workPct).toBe(67);
  const finished = at([{ ...page, screensVerified: known(1, 1) }, nothing]);
  expect(names(finished, 'done')).toEqual(['Web', 'Lib']);
  expect(finished.overall).toMatchObject({ workPct: 100, deliverables: 2, deliverablesDone: 2 });
});

test('automatic checks, one independent review with parallel assignments and delivery are distinct steps', () => {
  const checked = { count: 1, total: 1, totalKnown: true };
  const page = { kind: 'interface' as const, component: 'web', directory: 'web', suite: '', screenId: 'home',
    screensBuilt: checked, screensRecorded: checked, screensVerified: checked };
  const reviews = ['running', 'queued'].map((state, i) => ({ state, assignmentId: 'area-' + i, title: 'Pages', number: i + 2, teamId: 'team' + i, reviewerId: 'agent' + i }));
  const at = (delivery: string, drawing: ProgressInput['drawing'] = []) => buildProgress({
    ...empty, reviews, delivery, drawing, cells: [{ kind: 'interface', component: 'web', timing: Timing.NOW }],
    parts: [{ ...page, sprintId: 'app' }],
    sprints: [{ id: 'app', name: 'Pages', stage: '', phaseId: 'done' }],
  });
  const start = at('queued');
  expect(start.reviews).toEqual(reviews);
  expect(start.delivery).toBe('queued');
  expect(start.overall).toMatchObject({ workPct: 100, checksDone: 1, checksTotal: 1, pct: 60, reviewsDone: 0, reviewsTotal: 2 });
  reviews[0]!.state = 'done';
  expect(at('queued').overall).toMatchObject({ pct: 70, reviewsDone: 1 });
  reviews[1]!.state = 'done';
  expect(at('running').overall).toMatchObject({ pct: 80, reviewsDone: 2 });
  expect(at('done').overall?.pct).toBe(100);
  const drawing = ['queued', 'running', 'finished'].map((state, i) => ({ teamId: 't' + i, agentId: 'a', key: 'home', tool: 'add_ui_flow', state, done: Number(i === 2), total: 1 }));
  const busy = at('done', drawing);
  expect(busy.drawing).toEqual(drawing);
  expect(busy.overall!.pct).toBeLessThan(100);
  reviews[1]!.state = 'blocked';
  expect(at('done').overall!.pct).toBeLessThan(100);
});

test('a large total never rounds up while delivery or a review is pending', () => {
  const guide = { id: 'g', name: 'Guide', phaseId: 'done', stage: '', counts: { done: 12000, total: 12000 } };
  const review = { assignmentId: 'sources', title: 'Sources', number: 1, reviewerId: 'r', state: 'done' };
  const input = { ...empty, sprints: [guide], reviews: [review], delivery: 'queued' };
  expect(buildProgress(input).overall?.pct).toBe(99);
  expect(buildProgress({ ...input, delivery: 'done' }).overall?.pct).toBe(100);
  expect(buildProgress({ ...input, delivery: 'done', requests: SAMPLE_PROGRESS.requests }).overall!.pct).toBeLessThan(100);
  expect(buildProgress({ ...input, delivery: 'done', paused: true }).overall!.pct).toBeLessThan(100);
  const reuse = { linkedOccurrences: 1, localOverrides: 0, unresolvedFamilies: [{ id: 'a', source: 'Button', reason: 'Ambiguous', screens: ['Orders'] }] };
  // An advisory remains visible after the independent reviewers clear it.
  expect(buildProgress({ ...input, delivery: 'done', reuse }).overall!.pct).toBe(100);
});

test('a waived explorer no longer blocks delivery', () => {
  const part = { part: 'architecture', state: 'blocked', detail: '', route: '' };
  const input = { ...empty, delivery: 'done', sprints: [{ id: 'g', name: 'Guide', phaseId: 'done', stage: '', counts: { done: 1, total: 1 } }],
    reviews: [{ assignmentId: 'sources', title: 'Sources', number: 1, reviewerId: 'r', state: 'done' }] };
  expect(buildProgress({ ...input, discovery: [part] }).overall?.pct).toBe(99);
  const waived = buildProgress({ ...input, discovery: [{ ...part, waived: true }] });
  expect(waived.groups.map(g => g.id)).toEqual(['done']);
  expect(waived.overall?.pct).toBe(100);
});

test('configuration and a shared baseline can finish without a package denominator', () => {
  const paths = ['apps/web', 'apps/server'];
  const part = { sprintId: '', suite: 'unit', directory: '', testsMapped: { count: 2, total: 0, totalKnown: false } };
  const input: ProgressInput = { ...empty, delivery: 'done', decision: { suites: ['unit'] },
    cells: paths.map(component => ({ component, kind: 'tests', timing: Timing.NOW })) };
  const configured = paths.map(component => ({ ...part, component, testingStage: 'configure' }));
  expect(buildProgress({ ...input, parts: configured }).overall?.pct).toBe(100);
  const shared = { ...part, sharedComponents: paths, testingStage: 'baseline', runState: 'passed',
    testsRun: { count: 2, total: 0, totalKnown: false } };
  expect(buildProgress({ ...input, parts: [shared] }).overall?.pct).toBe(100);
  const known = { ...shared, testsRun: { count: 2, total: 2, totalKnown: true } };
  expect(buildProgress({ ...input, parts: [known] }).overall).toMatchObject({ pct: 100, done: 2, total: 2 });
  const running = { ...known, runState: 'running', testsRun: { ...known.testsRun, count: 1 } };
  expect(buildProgress({ ...input, delivery: 'queued', parts: [running] }).overall).toMatchObject({ pct: 33, done: 1, total: 2 });
});

test('a running shared suite without counts withholds the whole percentage', () => {
  const paths = ['apps/web', 'apps/server'];
  const shared = { sprintId: '', suite: 'unit', directory: '', sharedComponents: paths,
    kind: 'tests' as const, testingStage: 'baseline', runState: 'running' };
  const measured = { count: 10, total: 10, totalKnown: true };
  const pages = { sprintId: 'site', suite: '', directory: 'site', component: 'site', kind: 'interface' as const,
    screensRecorded: measured, screensBuilt: measured, screensVerified: measured };
  const input: ProgressInput = { ...empty, decision: { suites: ['unit'] },
    sprints: [{ id: 'site', name: 'Screens', stage: '', phaseId: 'done' }],
    cells: [{ component: 'site', kind: 'interface', timing: Timing.NOW },
      ...paths.map(component => ({ component, kind: 'tests' as const, timing: Timing.NOW }))],
    parts: [shared, pages] };
  expect(buildProgress(input).overall?.pct).toBeUndefined();
  const counted = buildProgress({ ...input, parts: [{ ...shared, testsRun: measured }, pages] });
  expect(counted.overall).toMatchObject({ total: 20, done: 20, workPct: 100 });
  expect(counted.overall?.pct).toBeDefined();
});

test('parallel replies wait for the verdict without reverting the deliverable to queued', () => {
  const guide = { id: 'g', name: 'Guide', phaseId: 'done', stage: '', counts: { done: 1, total: 1 } };
  const answered = { assignmentId: 'sources', title: 'Sources', number: 1, reviewerId: 'r', state: 'answered' };
  const running = { assignmentId: 'flow', title: 'Integration', number: 2, reviewerId: 'q', state: 'running' };
  const input = { ...empty, sprints: [guide], reviews: [answered] };
  expect(planRows([guide], input)[0]?.review).toBe('answered');
  expect(planRows([guide], { ...input, reviews: [answered, running] })[0]?.review).toBe('running');
  expect(buildProgress({ ...input, delivery: 'done' }).overall!.pct).toBeLessThan(100);
});

test('completed delivery with no recorded assignments shows completion without inventing an approval', () => {
  const guide = { id: 'g', name: 'Guide', phaseId: 'done', stage: '', counts: { done: 3, total: 3 } };
  const input = { ...empty, delivery: 'done', sprints: [guide], reviews: [] };
  expect(buildProgress(input).overall).toMatchObject({ pct: 100, reviewsTotal: 0, reviewsDone: 0 });
  expect(planRows([guide], input)[0]?.review).toBeUndefined();
  expect(buildProgress({ ...input, delivery: 'queued' }).overall!.pct).toBeLessThan(100);
});

test('the candidate hold is independent of assignment states and the delivery message', () => {
  const guide = { id: 'g', name: 'Guide', phaseId: 'done', stage: '', counts: { done: 1, total: 1 } };
  const review = { assignmentId: 'sources', title: 'Sources', number: 1, reviewerId: 'r', state: 'done' };
  const input = { ...empty, sprints: [guide], delivery: 'blocked', reviewProblem: 'A problem.' };
  expect(planRows([guide], { ...input, reviewBlocked: true, reviews: [review] })[0]?.review).toBe('blocked');
  expect(planRows([guide], { ...input, reviewBlocked: false, reviews: [{ ...review, state: 'running' }] })[0]?.review).toBe('running');
});
