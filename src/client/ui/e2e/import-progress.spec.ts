import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing, ProjectService, type ImportExtrasSchema } from '@lgtm/api/projects';
import { RequestOutcome, RequestService, RequestState } from '@lgtm/api/requests';
import { TestRunState } from '@lgtm/api/tests';
import { ImportProgressPart_TestingStage as TestingStage, ImportProgressPartSchema, SprintLane, WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { checkImportLayout } from './support/import-layout';
import { goTo, openStudio, studioTest, type StudioSite } from './support/studio/server';
import { importWorkspace } from './support/studio/import-projects';

// The Import step of the Import center, on the import project of this repository after its lead has left Define.
const PROJECT = 'importlgtm';
const test = studioTest(importWorkspace);
test.use({ ignoreHTTPSErrors: true });

test.beforeEach(({}, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is designed for a laptop.');
});

const question = (id: string, text: string, options: string[]) => ({
  id, agentId: PROJECT + '-lead', projectId: PROJECT, runnerId: 'studio', state: RequestState.OPEN, askedAt: timestampFromMs(Date.now() - 5 * 60_000),
  body: { case: 'question' as const, value: { message: text, questions: [{ header: 'Choice', text, ownText: true, options: options.map((label) => ({ label })) }] } },
});

async function openDiscovery(page: Page, studio: StudioSite, asked = true) {
  studio.server.save(WorkService.method.watchProjectStages, { id: PROJECT, phaseId: 'import' } as { id: string });
  for (const request of !asked ? [] : [
    question('q-import-database', 'The server tests need a database.', ['A disposable database', 'The tests can wait']),
    question('q-import-font', 'The preview needs a font licence.', ['A substitute font', 'The preview can wait']),
  ]) studio.server.save(RequestService.method.watchRequests, request);
  await openStudio(page, studio);
  await page.evaluate(() => { window.lgtm.store.state.expanded['repo:lgtm'] = true; });
  await goTo(page, `/p/${PROJECT}/center/discover`);
  const stepper = page.getByRole('list', { name: 'Import steps', exact: true });
  await expect(stepper.getByRole('button', { name: /Discover$/ })).toHaveAttribute('aria-current', 'step');
  const open = stepper.getByRole('button', { name: /Import$/ });
  await expect(open).toBeEnabled();
  return open;
}

/** Saves the Extras choice on the project and answers the progress counts of the server. */
function measure(studio: StudioSite, extras: MessageInitShape<typeof ImportExtrasSchema>, parts: MessageInitShape<typeof ImportProgressPartSchema>[], delivery = 'queued') {
  studio.server.change(ProjectService.method.watchProjects, PROJECT, { settings: { importExtras: extras } });
  studio.server.answer(WorkService.method.getImportProgress, () => ({ delivery, parts: parts.map((part) => create(ImportProgressPartSchema, part)) }));
}

const sprint = (id: string, name: string, phaseId: string, lane: SprintLane) => ({ id, projectId: PROJECT, number: 1, name, goal: name, phaseId, lane,
  label: 'LS-A04-1', projectCode: 'A04', repositoryLetters: 'LS', taskCounts: {} });

test('the Import step lists questions and discovery without inventing measurements', async ({ page, studio }, info) => {
    const open = await openDiscovery(page, studio);
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    await expect(step).toBeVisible();

    // The open questions of the project are the items that need the owner, and each opens its conversation.
    const needs = step.getByRole('list', { name: 'Needs you', exact: true });
    await expect(needs.getByRole('listitem')).toHaveCount(2);
    await expect(needs.getByRole('listitem').first()).toContainText('Blocked');
    for (const id of ['database', 'font']) {
      const row = needs.locator(`[data-item="request:q-import-${id}"]`);
      await expect(row.getByRole('link', { name: 'Answer in the conversation' })).toHaveAttribute('href', new RegExp(`/p/${PROJECT}/center/import[?]req=q-import-${id}$`));
    }

    // The discovery parts that reported are done, and a group without items is not drawn.
    const done = step.getByRole('list', { name: 'Done', exact: true });
    await expect(done.getByRole('listitem')).toHaveCount(5);
    await expect(done.getByRole('link', { name: 'Products' })).toHaveAttribute('href', new RegExp(`/p/${PROJECT}/conversation/`));
    await expect(step.getByRole('list', { name: 'Running', exact: true })).toHaveCount(0);
    await expect(step.getByRole('list', { name: 'Not in this import', exact: true })).toHaveCount(0);

    // A part has no count, so no percentage appears, and there are no token counts.
    await expect(step).not.toContainText('%');
    await expect(step).not.toContainText(/tokens?\b/i);
    await page.screenshot({ path: info.outputPath('import-progress.png') });
    await needs.locator('[data-item="request:q-import-database"]').getByRole('link').click();
    await expect(page.locator('.mc-dock').getByText('A disposable database', { exact: true })).toBeVisible();
    await expect(step).toBeVisible();
});

test('the desktop stepper opens a measured import with saved Extras and a deferred component', async ({ page, studio }) => {
    measure(studio, { suites: ['web'], cells: [
      { component: 'apps/frontend', part: ImportPart.TESTS, timing: Timing.NOW },
      { component: 'client', part: ImportPart.TESTS, timing: Timing.AS_YOU_GO },
    ] }, [{
      capability: ImportPart.TESTS, component: 'apps/frontend', suite: 'web', directory: 'apps/frontend/tests',
      testingStage: TestingStage.BASELINE, runState: TestRunState.RUNNING,
      testsMapped: { count: 20 }, testsRun: { count: 12, total: 20, totalKnown: true },
    }]);
    const open = await openDiscovery(page, studio);
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    // Twelve executions out of twenty tests and one delivery.
    await expect(step.getByRole('group', { name: 'Import progress' }).getByRole('progressbar')).toHaveAttribute('aria-valuenow', '57');
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('57%');
    await expect(step.locator('.ip-row')).toContainText('0 of 1 extra done');
    const running = step.getByRole('list', { name: 'Running', exact: true });
    await expect(page.locator('.mc-dock').getByText('A disposable database')).toBeVisible();
    await checkImportLayout(page, test.info(), 'import');
    await expect(running).toContainText('Test suites · Frontend');
    await expect(running.locator('[data-measure="tests_mapped"]')).toContainText('20');
    await expect(running.locator('[data-measure="tests_run"]')).toContainText('12 of 20 (60%)');
    await expect(running.getByRole('progressbar', { name: /Tests run on at least one platform/ })).toHaveAttribute('aria-valuenow', '60');
    await expect(step.getByRole('list', { name: 'Not in this import' })).toContainText('Test suites · Client');
    await expect(step.getByRole('list', { name: 'Not in this import' })).toContainText('Included as work reaches it.');
});

test('a pending inventory withholds the percentage in the Import step and project tree', async ({ page, studio }) => {
    const done = { count: 1, total: 1, totalKnown: true };
    studio.server.save(WorkService.method.watchSprints, sprint('login', 'Sign-in', 'inventory', SprintLane.PLANNED));
    measure(studio, { suites: [], cells: [{ component: 'web', part: ImportPart.INTERFACE, timing: Timing.NOW }] }, [
      { capability: ImportPart.INTERFACE, component: 'web', componentId: 'button', componentsRecorded: done, componentsVerified: done },
      { capability: ImportPart.INTERFACE, sprintId: 'login', inventoryPending: true, screensRecorded: {}, screensVerified: {} },
      { capability: ImportPart.INTERFACE, screenId: 'outside', screensRecorded: done, screensVerified: done },
    ]);
    const open = await openDiscovery(page, studio);
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    const overall = step.getByRole('group', { name: 'Import progress' });
    await expect(overall).toContainText('The total work is still unknown.');
    await expect(overall.getByRole('progressbar')).toHaveCount(0);
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('Waiting for you');
    await expect(step.getByRole('listitem').filter({ hasText: 'Sign-in' })).toContainText('The assignment is waiting for a confirmed count.');
    await expect(step.getByRole('listitem').filter({ hasText: 'outside' })).toContainText('Unmapped');
});

test('the completed library counts 46 verified components with no screens', async ({ page, studio }) => {
    studio.server.save(WorkService.method.watchSprints, sprint('kit', 'User interface · Kit', 'done', SprintLane.DONE));
    measure(studio, { suites: [], cells: [{ component: 'kit', part: ImportPart.INTERFACE, timing: Timing.NOW }] },
      Array.from({ length: 46 }, (_, i) => ({
        capability: ImportPart.INTERFACE, sprintId: 'kit', component: 'kit', componentId: 'control-' + i, directory: 'kit/src',
        componentsRecorded: { count: 1, total: 1, totalKnown: true }, componentsVerified: { count: 1, total: 1, totalKnown: true },
      })));
    const open = await openDiscovery(page, studio);
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    const done = step.getByRole('list', { name: 'Done', exact: true });
    await expect(done.locator('[data-asset="components"]')).toHaveText('Components46/4646/46');
    // Nothing is captured without a drawing, so the table has no such column.
    await expect(done.getByRole('columnheader')).toHaveText(['Built', 'Checked']);
    await expect(step.locator('[data-asset="screens"]')).toHaveCount(0);
    // All 92 build and check steps are done. Delivery is still pending.
    await expect(step.getByRole('group', { name: 'Import progress' }).getByRole('progressbar')).toHaveAttribute('aria-valuenow', '99');
});

/** The import of issue 2718: 64 captured component states, 45 built screens without a capture, and no passed check. */
function unfinishedInterface(studio: StudioSite, recorded = 0, captured = 0) {
  const component = 'src/client', capability = ImportPart.INTERFACE;
  const known = (count: number, total = 1) => ({ count, total, totalKnown: true });
  const phases = [{ id: 'execute', name: 'Parallel import' }, { id: 'done', name: 'Verified' }];
  studio.server.answer(WorkService.method.getWorkflow, () => ({ workflow: { phases } }));
  studio.server.answer(RequestService.method.getImportExtrasInventory, () => ({ componentPaths: [component], allowedParts: [capability],
    inventory: { components: [{ name: component, screens: 45 }], estimates: [{ component, part: capability, count: 45, minutesLow: 135, minutesHigh: 360 }] } }));
  const board = [
    { id: 'guide', name: 'Repository guide', phaseId: 'done', lane: SprintLane.DONE, taskCounts: { done: 8 } },
    { id: 'design', name: 'Existing design', phaseId: 'done', lane: SprintLane.DONE, taskCounts: { done: 4 } },
    { id: 'components', name: 'Components of the client', phaseId: 'execute', lane: SprintLane.IN_PROGRESS, taskCounts: { queued: 1, done: 26 } },
    { id: 'website', name: 'Website of the client', phaseId: 'execute', lane: SprintLane.IN_PROGRESS, taskCounts: { queued: 5, claimed: 1, done: 35 } },
    { id: 'desktop', name: 'Desktop of the client', phaseId: 'execute', lane: SprintLane.IN_PROGRESS, taskCounts: { queued: 1, done: 18 } },
  ];
  for (const [i, one] of board.entries()) studio.server.save(WorkService.method.watchSprints, { ...sprint(one.id, one.name, one.phaseId, one.lane), ...one, number: i + 1, label: 'LS-A04-' + (i + 1), rank: BigInt(i + 1) });
  studio.server.change(ProjectService.method.watchProjects, PROJECT, { settings: { importExtras: { suites: [], cells: [{ component, part: capability, timing: Timing.NOW }] } } });
  const screens = [...Array.from({ length: 42 }, (_, i) => 'page-' + i), ...Array.from({ length: 3 }, (_, i) => 'window-' + i)];
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    parts: [
      ...Array.from({ length: 64 }, (_, i) => ({ capability, component, directory: component, componentId: 'state-' + i,
        componentsBuilt: known(1), componentsRecorded: known(1), componentsVerified: known(0) })),
      ...screens.map((screenId, i) => ({ capability, component, directory: component, screenId,
        screensBuilt: i < recorded ? known(1) : { count: 0 }, screensRecorded: known(i < captured ? 1 : 0), screensVerified: known(0) })),
    ].map((part) => create(ImportProgressPartSchema, part)),
    buildWork: [{ sprintId: 'components', component }, { sprintId: 'website', component, tasks: known(18, 21) }, { sprintId: 'desktop', component, tasks: known(9, 9) }],
  }));
}

// 109 assets at three steps each, 12 guide and design tasks and one delivery.
// The first snapshot earns 128 + 40.5 + 12 steps. The second earns 128 + 54 + 12.
for (const [moment, recorded, captured, screens, row, whole] of [
  ['before any page is recorded', 0, 0, ['27/30 tasks', '0/45', '0/45'], 52, 53],
  ['with a part of the pages recorded', 42, 12, ['42/45', '12/45', '0/45'], 56, 57],
] as const) test(`an interface row shows its built and captured work ${moment}`, async ({ page, studio }, info) => {
    await page.emulateMedia({ colorScheme: 'dark' });
    unfinishedInterface(studio, recorded, captured);
    const open = await openDiscovery(page, studio, false);
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    await expect(step).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    const item = step.getByRole('listitem').filter({ hasText: 'Screens and design · Client' });
    await expect(item.getByRole('table')).toBeVisible();
    await page.screenshot({ path: info.outputPath('import-step.png'), animations: 'disabled' });
    await expect(item.getByRole('columnheader')).toHaveText(['Built', 'Captured', 'Checked']);
    const cells = (name: string) => item.getByRole('row', { name }).getByRole('cell');
    await expect(cells('Components')).toHaveText(['64/64', '64/64', '0/64']);
    await expect(cells('Screens')).toHaveText([...screens]);
    // Only a complete step has a tick.
    await expect(item.getByRole('table').locator('svg')).toHaveCount(2);
    await expect(item).toHaveText(new RegExp(`^Screens and design · ClientRunning${row}%BuiltCapturedChecked`));
    await expect(item.getByRole('progressbar')).toHaveAttribute('aria-valuenow', String(row));
    await expect(item).toContainText('Running');
    // The finished guide and design records add their own tasks to the whole import. The interface adds only its row.
    await expect(step.getByRole('group', { name: 'Import progress' }).getByRole('progressbar')).toHaveAttribute('aria-valuenow', String(whole));
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText(whole + '%');

    // The smallest laptop, first as it opens and then with the conversation at its widest.
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.emulateMedia({ colorScheme: 'light' });
    await page.screenshot({ path: info.outputPath('light-1280.png'), animations: 'disabled' });
    for (const widest of [false, true]) {
      if (widest) await page.locator('.mc-cols').evaluate((el) => { el.style.setProperty('--talk-w', '2000px'); });
      await expect.poll(() => item.evaluate((el) => {
        const table = el.querySelector('table')!, box = el.getBoundingClientRect();
        const cut = [el, ...el.querySelectorAll('*')].filter((x) => x.scrollWidth - x.clientWidth > 1 && getComputedStyle(x).display !== 'inline').length;
        return { cut, inside: table.getBoundingClientRect().right <= box.right, wrapped: [...table.querySelectorAll('th, td')].filter((x) => x.getBoundingClientRect().height > 40).length };
      })).toEqual({ cut: 0, inside: true, wrapped: 0 });
    }
    await page.screenshot({ path: info.outputPath('light-narrow.png'), animations: 'disabled' });
});

test('a blocked and an unresolved interface row keep the table and their reason', async ({ page, studio }, info) => {
    await page.emulateMedia({ colorScheme: 'dark' });
    unfinishedInterface(studio);
    const open = await openDiscovery(page, studio, false);
    await open.click();
    const row = page.getByRole('region', { name: 'Import', exact: true }).getByRole('listitem').filter({ hasText: 'Screens and design · Client' });
    const table = /52%BuiltCapturedCheckedComponents64\/6464\/640\/64Screens27\/30 tasks0\/450\/45/;
    studio.server.change(WorkService.method.watchSprints, 'website', { phaseId: 'blocked' });
    await expect(row).toHaveText(new RegExp('^Screens and design · ClientBlocked' + table.source + '$'));
    await page.screenshot({ path: info.outputPath('blocked.png'), animations: 'disabled' });
    for (const id of ['components', 'website', 'desktop']) studio.server.change(WorkService.method.watchSprints, id, { phaseId: 'done' });
    await expect(row).toHaveText(new RegExp(table.source + 'The current screens need a fresh review[.]$'));
    await page.screenshot({ path: info.outputPath('unresolved.png'), animations: 'disabled' });
});

test('a shared baseline shows both packages as done and the execution count only once', async ({ page, studio }) => {
    const paths = ['apps/web', 'apps/server'];
    measure(studio, { suites: ['unit'], cells: paths.map(component => ({ component, part: ImportPart.TESTS, timing: Timing.NOW })) }, [{
      capability: ImportPart.TESTS, sharedComponents: paths, suite: 'unit',
      testingStage: TestingStage.BASELINE, runState: TestRunState.PASSED, testsMapped: {}, testsRun: { count: 2 },
    }]);
    const open = await openDiscovery(page, studio);
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    const done = step.getByRole('list', { name: 'Done', exact: true });
    for (const name of ['Web', 'Server']) {
      const row = done.getByRole('listitem').filter({ hasText: 'Test suites · ' + name });
      await expect(row).toContainText('Shared suite · unit');
      await expect(row).not.toContainText('waiting for a confirmed count');
    }
    await expect(step.locator('[data-measure="tests_run"]')).toHaveCount(1);
    await expect(step.locator('[data-measure="tests_run"]')).toContainText('Tests run on at least one platform 2');
    await expect(step.getByRole('progressbar')).toHaveCount(0);
});

test('delivery settles configured tests when the owner waived a blocked explorer', async ({ page, studio }) => {
  studio.server.change(ProjectService.method.watchProjects, PROJECT, {
    importDiscovery: [{ part: 'interface', state: 'blocked', waived: true }],
  });
  measure(studio, { suites: ['unit'], cells: [{ component: 'apps/web', part: ImportPart.TESTS, timing: Timing.NOW }] }, [{
    capability: ImportPart.TESTS, component: 'apps/web', suite: 'unit', testingStage: TestingStage.CONFIGURE, testsMapped: { count: 2 },
  }], 'done');
  const open = await openDiscovery(page, studio, false);
  await open.click();
  const step = page.getByRole('region', { name: 'Import', exact: true });
  await expect(step.getByRole('list', { name: 'Needs you' })).toHaveCount(0);
  await expect(step.getByRole('group', { name: 'Import progress' }).getByRole('progressbar')).toHaveAttribute('aria-valuenow', '100');
});
