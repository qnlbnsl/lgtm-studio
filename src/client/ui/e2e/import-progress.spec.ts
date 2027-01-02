import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentService } from '@lgtm/api/agents';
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
const test = studioTest(() => importWorkspace().answer(WorkService.method.moveProject, () => ({})).answer(WorkService.method.overrideImportFinding, () => ({})));
test.use({ ignoreHTTPSErrors: true });

test.beforeEach(({}, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is designed for a laptop.');
});

const question = (id: string, text: string, options: string[]) => ({
  id, agentId: PROJECT + '-lead', projectId: PROJECT, runnerId: 'studio', state: RequestState.OPEN, askedAt: timestampFromMs(Date.now() - 5 * 60_000),
  body: { case: 'question' as const, value: { message: text, questions: [{ header: 'Choice', text, ownText: true, options: options.map((label) => ({ label })) }] } },
});

async function openDiscovery(page: Page, studio: StudioSite, asked = true, agreed = false) {
  studio.server.save(WorkService.method.watchProjectStages, { id: PROJECT, phaseId: 'import', ...(agreed && { endResult: { revision: 1, agreed: true } }) } as { id: string });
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
function measure(studio: StudioSite, extras: MessageInitShape<typeof ImportExtrasSchema>, parts: MessageInitShape<typeof ImportProgressPartSchema>[], delivery = 'queued', ...deliverables: [sprintId: string, title: string][]) {
  studio.server.change(ProjectService.method.watchProjects, PROJECT, { settings: { importExtras: extras } });
  studio.server.answer(WorkService.method.getImportProgress, () => ({ delivery, parts: parts.map((part) => create(ImportProgressPartSchema, part)), reviews: reviews(deliverables) }));
}
const reviews = (deliverables: [string, string][]) => deliverables.map(([, title], i) => ({ assignmentId: 'scope-' + i, title, number: i + 1, state: 'queued' }));
/** The cells of a deliverable: built, checked automatically, reviewed and delivered. */
const cells = (page: Page, title: string) => page.locator('.pl-table tbody tr').filter({ hasText: title }).getByRole('cell');
const share = (page: Page) => page.locator('.pl-pct');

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

    // The discovery parts that reported have no row, and a group without items is not drawn.
    await expect(step.getByRole('listitem')).toHaveCount(2);
    await expect(step.getByRole('region', { name: 'Running now', exact: true })).toHaveCount(0);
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
    studio.server.save(WorkService.method.watchSprints, sprint('suites', 'Test suites', 'execute', SprintLane.IN_PROGRESS));
    measure(studio, { suites: ['web'], cells: [
      { component: 'apps/frontend', part: ImportPart.TESTS, timing: Timing.NOW },
      { component: 'client', part: ImportPart.TESTS, timing: Timing.AS_YOU_GO },
    ] }, [{
      capability: ImportPart.TESTS, sprintId: 'suites', component: 'apps/frontend', suite: 'web', directory: 'apps/frontend/tests',
      testingStage: TestingStage.BASELINE, runState: TestRunState.RUNNING,
      testsMapped: { count: 20 }, testsRun: { count: 12, total: 20, totalKnown: true },
    }], 'queued', ['suites', 'Test suites']);
    const open = await openDiscovery(page, studio);
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    // Twelve executions out of twenty tests, one review and one delivery.
    await expect(share(page)).toHaveText('55%');
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('55%');
    await expect(page.locator('.mc-dock').getByText('A disposable database')).toBeVisible();
    await checkImportLayout(page, test.info(), 'import');
    await expect(step.getByRole('region', { name: 'Running now', exact: true }).getByRole('listitem')).toHaveText(['Run the tests of Frontend']);
    await expect(cells(page, 'Test suites')).toHaveText(['20 tests', '12/20 tests', '—', '—']);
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
    await expect(share(page)).toHaveCount(0);
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('Waiting for you');
    // The team has yet to list its work, and nobody has to resolve that.
    await expect(step.getByRole('list', { name: 'Unresolved' })).not.toContainText('Sign-in');
    await expect(step.getByRole('listitem').filter({ hasText: 'outside' })).toContainText('Unmapped');
});

test('the agreed screens stand as totals before any team lists its work', async ({ page, studio }) => {
    const names: [string, string][] = [['guide', 'Repository guide'], ['kit', 'Sample site and components'], ['entry', 'Entry, first-run and global screens'],
      ['repository', 'Repository and import screens'], ['project', 'Project screens'], ['dialogs', 'Dialogs and panels']];
    const agreed: Record<string, number> = { entry: 33, repository: 22, project: 34 };
    names.forEach(([id, name], i) => studio.server.save(WorkService.method.watchSprints, sprint(id, name, i < 2 ? 'execute' : 'queued', i < 2 ? SprintLane.IN_PROGRESS : SprintLane.PLANNED)));
    measure(studio, { suites: [], cells: [{ component: 'src/client', part: ImportPart.INTERFACE, timing: Timing.NOW }] },
      names.slice(1).map(([sprintId]) => ({ capability: ImportPart.INTERFACE, sprintId, inventoryPending: true, agreedScreens: agreed[sprintId] ?? 0, screensRecorded: {}, screensVerified: {} })),
      'queued', ...names);
    const open = await openDiscovery(page, studio);
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    await expect(share(page)).toHaveText('0%');
    await expect(step).not.toContainText('The total work is still unknown.');
    await expect(step).not.toContainText('Unresolved');
    for (const [id, name] of names) if (agreed[id]) await expect(cells(page, name).first()).toHaveText(`0/${agreed[id]} screens`);
    for (const name of ['Sample site and components', 'Dialogs and panels']) await expect(cells(page, name)).toHaveText(['—', '—', '—', '—']);
    if (process.env.LGTM_IMPORT_SCREENSHOTS) await page.screenshot({ path: process.env.LGTM_IMPORT_SCREENSHOTS + '/agreed-totals.png' });
});

test('the completed library counts 46 verified components with no screens', async ({ page, studio }) => {
    studio.server.save(WorkService.method.watchSprints, sprint('kit', 'Component library', 'done', SprintLane.DONE));
    measure(studio, { suites: [], cells: [{ component: 'kit', part: ImportPart.INTERFACE, timing: Timing.NOW }] },
      Array.from({ length: 46 }, (_, i) => ({
        capability: ImportPart.INTERFACE, sprintId: 'kit', component: 'kit', componentId: 'control-' + i, directory: 'kit/src',
        componentsRecorded: { count: 1, total: 1, totalKnown: true }, componentsVerified: { count: 1, total: 1, totalKnown: true },
      })), 'queued', ['kit', 'Component library']);
    const open = await openDiscovery(page, studio);
    await open.click();
    await expect(cells(page, 'Component library')).toHaveText(['46/46 states', '46/46 states', 'Queued', '—']);
    await expect(page.locator('[data-unit="screens"]')).toHaveCount(0);
    // All 92 build and check steps are done. The review and the delivery are still pending.
    await expect(share(page)).toHaveText('98%');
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
    reviews: reviews(board.map(({ id, name }) => [id, name])),
  }));
}

// 109 assets at three steps each, 12 guide and design tasks, one review with five assignments and one delivery.
// The first snapshot earns 128 + 40.5 + 12 steps. The second earns 128 + 54 + 12.
for (const [moment, recorded, captured, whole] of [
  ['before any page is recorded', 0, 0, 53],
  ['with a part of the pages recorded', 42, 12, 57],
] as const) test(`the deliverables of an interface show their built and checked work ${moment}`, async ({ page, studio }) => {
    unfinishedInterface(studio, recorded, captured);
    const open = await openDiscovery(page, studio, false);
    await open.click();
    await expect(cells(page, 'Components of the client')).toHaveText(['64/64 states', '0/64 states', '—', '—']);
    // The server cannot tell which deliverable owns a screen, so each shows its own tasks and the shared checks.
    await expect(cells(page, 'Website of the client')).toHaveText(['18/21 tasks', '0/45 screens · shared', '—', '—']);
    await expect(cells(page, 'Desktop of the client')).toHaveText(['9/9 tasks', '0/45 screens · shared', '—', '—']);
    await expect(cells(page, 'Repository guide')).toHaveText(['8/8 tasks', '—', 'Queued', '—']);
    // The finished guide and design records add their own tasks to the whole import. The interface adds only its row.
    await expect(share(page)).toHaveText(whole + '%');
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText(whole + '%');

    // The smallest laptop, first as it opens and then with the conversation at its widest.
    await page.setViewportSize({ width: 1280, height: 800 });
    const card = page.locator('.pl-card');
    for (const widest of [false, true]) {
      if (widest) await page.locator('.mc-cols').evaluate((el) => { el.style.setProperty('--talk-w', '2000px'); });
      // The table scrolls inside its card, and no cell cuts its text.
      await expect.poll(() => card.evaluate((el) => el.scrollWidth - el.clientWidth <= 1
        && [...el.querySelectorAll('th, td, .pl-head')].every((x) => x.scrollWidth - x.clientWidth <= 1))).toBe(true);
    }
});

test('a blocked and an unresolved interface row show their reason', async ({ page, studio }) => {
    unfinishedInterface(studio);
    const open = await openDiscovery(page, studio, false);
    await open.click();
    const row = page.getByRole('region', { name: 'Import', exact: true }).getByRole('listitem').filter({ hasText: 'Screens and design · Client' });
    // Work that goes on stands in its deliverables.
    await expect(share(page)).toBeVisible();
    await expect(row).toHaveCount(0);
    studio.server.change(WorkService.method.watchSprints, 'website', { phaseId: 'blocked' });
    await expect(row).toContainText('Blocked');
    for (const id of ['components', 'website', 'desktop']) studio.server.change(WorkService.method.watchSprints, id, { phaseId: 'done' });
    await expect(row).toContainText('The current screens need a fresh review.');
});

test('a shared baseline shows its execution count only once', async ({ page, studio }) => {
    const paths = ['apps/web', 'apps/server'];
    studio.server.save(WorkService.method.watchSprints, sprint('suites', 'Test suites', 'done', SprintLane.DONE));
    measure(studio, { suites: ['unit'], cells: paths.map(component => ({ component, part: ImportPart.TESTS, timing: Timing.NOW })) }, [{
      capability: ImportPart.TESTS, sprintId: 'suites', sharedComponents: paths, suite: 'unit',
      testingStage: TestingStage.BASELINE, runState: TestRunState.PASSED, testsMapped: {}, testsRun: { count: 2 },
    }], 'queued', ['suites', 'Test suites']);
    const open = await openDiscovery(page, studio);
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    await expect(cells(page, 'Test suites')).toHaveText(['0 tests', '2 tests', 'Queued', '—']);
    await expect(step).not.toContainText('waiting for a confirmed count');
    // The run has no count of its own. The review and the delivery are open.
    await expect(share(page)).toHaveText('0%');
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
  await expect(share(page)).toHaveText('100%');
});

test('one parallel review and the drawing evidence stay usable in a narrow column', async ({ page, studio }, info) => {
  const reviewers = [
    { assignmentId: 'controls', number: 1, title: 'Button states', reviewerId: PROJECT + '-s1', state: 'running' },
    { assignmentId: 'navigation', number: 2, title: 'Navigation', reviewerId: PROJECT + '-s2', state: 'running' },
  ];
  let repaired = false;
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    linkedOccurrences: repaired ? 38 : 35, localOverrides: 3,
    reviewBlocked: repaired, reviewProblem: repaired ? 'Resolve the findings.\n\nThe back button is hidden.\n\nShow the back button.' : '',
    unresolvedFamilies: [{ id: 'button', reason: 'Two definitions share this source.', source: 'controls/Button.tsx', screens: ['Orders', 'Invoices'] }],
    parts: repaired ? [{ sprintId: 'site', acceptanceStale: true, capability: ImportPart.INTERFACE }] : [],
    reviews: repaired ? [{ ...reviewers[0]!, state: 'done' }, { ...reviewers[1]!, state: 'blocked', findings: ['The back button is hidden.'], fixes: ['Show the back button.'] }] : reviewers,
  }));
  const open = await openDiscovery(page, studio, false);
  await open.click();
  const review = page.getByRole('region', { name: 'Independent review', exact: true });
  await expect(review.getByRole('listitem')).toHaveCount(2);
  await expect(review.getByRole('listitem').first()).toContainText('Explorer 1');
  await expect(review.getByRole('listitem').last()).toContainText('Explorer 2');
  await expect(review.getByText('Reviewing', { exact: true })).toHaveCount(2);
  const reuse = page.getByRole('region', { name: 'Component reuse' });
  await expect(reuse).toContainText('35 linked instances');
  await expect(reuse).toContainText('3 local overrides');
  await expect(reuse).toContainText('1 unresolved family');
  await page.setViewportSize({ width: 390, height: 844 });
  const family = reuse.locator('summary');
  await family.focus();
  await page.keyboard.press('Enter');
  await expect(reuse.getByText('controls/Button.tsx')).toBeVisible();
  await expect(reuse).toContainText('Two definitions share this source.');
  await expect(reuse).toContainText('Orders');
  await expect(reuse).toContainText('Invoices');
  repaired = true;
  await expect(reuse).toContainText('38 linked instances', { timeout: 12000 });
  await expect(family).toBeFocused();
  await expect(review).toContainText('Accepted');
  await expect(review).toContainText('Blocked');
  await expect(review.getByText('Resolve the findings.', { exact: true })).toBeVisible();
  await expect(review.getByText('Show the back button.').filter({ visible: true })).toHaveCount(0);
  const navigation = review.getByRole('listitem').last();
  await expect(navigation).toContainText('The back button is hidden.');
  await expect(review.getByRole('listitem').first()).not.toContainText('The back button is hidden.');
  await expect(review).toContainText('The drawing changed and needs a fresh check.');
  await expect(reuse.getByText('controls/Button.tsx')).toBeVisible();
  await expect.poll(() => page.locator('.ic-progress').evaluate(el =>
    [...el.querySelectorAll('.pl-scroll, .ip-card, summary')].every(card => card.scrollWidth <= card.clientWidth + 1))).toBe(true);
  await page.screenshot({ path: info.outputPath('component-review.png') });
  await page.keyboard.press('Space');
  await expect(reuse.getByText('controls/Button.tsx')).toBeHidden();
  await navigation.getByText('Proposed fix').click();
  await expect(navigation.getByText('Show the back button.')).toBeVisible();
});

test('an answered reviewer waits for the verdict and the owner can read the findings', async ({ page, studio }) => {
  studio.server.save(WorkService.method.watchSprints, sprint('guide', 'Guide', 'execute', SprintLane.IN_PROGRESS));
  const problem = 'The setup still points to the previous guide.';
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    reviewProblem: problem,
    reviews: [{ assignmentId: 'guide', title: 'sources', number: 1, state: 'answered' }],
  }));
  await (await openDiscovery(page, studio, false)).click();
  const card = page.getByRole('region', { name: 'Independent review' });
  await expect(card.getByText(problem)).toBeVisible();
  await expect(card.getByText('Guide and sources')).toBeVisible();
  await expect(card.getByText('Answered')).toBeVisible();
  await expect(card.getByText('0 of 1 accepted')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Retry delivery' })).toHaveCount(0);
});

test('expanding the review team shows replies while another assignment is running', async ({ page, studio }) => {
  studio.server.change(AgentService.method.watchAgents, PROJECT + '-s1', { reviewTeamId: 'guide' });
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    reviews: [
      { assignmentId: 'guide', title: 'sources', reviewerId: PROJECT + '-s1', number: 1, state: 'answered' },
      { assignmentId: 'flow', title: 'integration', reviewerId: PROJECT + '-s2', number: 2, state: 'running' },
    ],
  }));
  await (await openDiscovery(page, studio, false)).click();
  const expand = page.getByRole('button', { name: 'Expand Import lgtm-studio' });
  if (await expand.isVisible()) await expand.click();
  await page.getByRole('button', { name: 'Expand Reviews' }).click();
  const team = page.locator('.tree-row.review');
  await expect(team.getByRole('img', { name: 'Answered' })).toBeVisible();
  await expect(team.getByRole('img', { name: 'Reviewing' })).toBeVisible();
});

test('a held review blocks delivery and keeps the individual reply visible', async ({ page, studio }, info) => {
  studio.server.save(WorkService.method.watchSprints, sprint('guide', 'Guide', 'done', SprintLane.DONE));
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    delivery: 'blocked', reviewBlocked: true, reviewRetryable: true, reviewProblem: 'Automatic retry exhausted.',
    reviews: [{ assignmentId: 'guide', title: 'sources', number: 1, state: 'blocked', notes: ['A known baseline failure.'] }],
  }));
  await (await openDiscovery(page, studio, false, true)).click();
  const review = page.getByRole('region', { name: 'Independent review' });
  await expect(review.getByText('Blocked')).toBeVisible();
  await expect(review.getByText(/A known baseline failure/)).toBeVisible();
  await expect(review.getByText('Automatic retry exhausted.')).toBeVisible();
  await expect(review.getByRole('heading', { name: 'Repairs' })).toHaveCount(0);
  await expect(cells(page, 'Guide').nth(2)).toHaveText('Blocked');
  await expect(cells(page, 'Guide').nth(3)).toHaveText('Blocked');
  await expect(page.getByText('Deliver 1 deliverable')).toHaveCount(0);
  await review.scrollIntoViewIfNeeded();
  await page.screenshot({ path: info.outputPath('retry-delivery.png') });
  await review.getByRole('button', { name: 'Retry delivery' }).click();
  await expect.poll(() => studio.server.callsOf(WorkService.method.moveProject).map(c => c.request)).toMatchObject([{ projectId: PROJECT, toPhaseId: 'delivery' }]);
});

test('a delivery failure after approval preserves the accepted review and the delivery action', async ({ page, studio }) => {
  studio.server.save(WorkService.method.watchSprints, sprint('guide', 'Guide', 'done', SprintLane.DONE));
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    delivery: 'blocked', reviewProblem: 'The delivery base changed.',
    reviews: [{ assignmentId: 'guide', title: 'sources', number: 1, state: 'done' }],
  }));
  await (await openDiscovery(page, studio, false)).click();
  await expect(cells(page, 'Guide').nth(2)).toHaveText('Accepted');
  await expect(cells(page, 'Guide').nth(3)).toHaveText('Blocked');
  await expect(page.getByRole('list', { name: 'Needs you' })).toContainText('Deliver 1 deliverable');
  await expect(page.getByRole('region', { name: 'Next' }).getByText('Deliver 1 deliverable')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Retry delivery' })).toHaveCount(0);
});

test('a failed delivery before review keeps the retry action and identifies the delivery failure', async ({ page, studio }) => {
  studio.server.save(WorkService.method.watchSprints, sprint('guide', 'Guide', 'done', SprintLane.DONE));
  const problem = 'Automatic delivery stopped. Retry delivery.';
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    delivery: 'blocked', reviewBlocked: false, reviewProblem: problem, reviews: [],
  }));
  await (await openDiscovery(page, studio, false, true)).click();
  await expect(cells(page, 'Guide').nth(2)).toHaveText('Queued');
  await expect(cells(page, 'Guide').nth(3)).toHaveText('Blocked');
  const needs = page.getByRole('list', { name: 'Needs you' });
  await expect(needs).toContainText(problem);
  await expect(needs.getByRole('link', { name: 'Deliverables' })).toHaveAttribute('href', '#/p/' + PROJECT + '/deliverables');
  await expect(page.getByRole('region', { name: 'Independent review' })).toHaveCount(0);
  await needs.getByRole('button', { name: 'Retry delivery' }).click();
  await expect.poll(() => studio.server.callsOf(WorkService.method.moveProject).map(c => c.request)).toMatchObject([{ projectId: PROJECT, toPhaseId: 'delivery' }]);
});

test('a capacity wait on an agreed import does not expose a delivery retry', async ({ page, studio }) => {
  studio.server.save(WorkService.method.watchSprints, sprint('guide', 'Guide', 'done', SprintLane.DONE));
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    delivery: 'queued', reviewProblem: 'Waiting for a reviewer slot.', reviews: [],
  }));
  await (await openDiscovery(page, studio, false, true)).click();
  await expect(page.getByText('Waiting for a reviewer slot.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Retry delivery' })).toHaveCount(0);
  await expect(page.getByText('Deliver 1 deliverable')).toHaveCount(0);
});

test('the owner confirms one finding and its reason stays visible across candidates', async ({ page, studio }, info) => {
  const finding = 'The component guide omits the experimental color picker.';
  const reason = 'The picker is behind a disabled feature flag. This import covers the released controls only.';
  let recorded = false, changed = false;
  studio.server.save(WorkService.method.watchSprints, sprint('guide', 'Component guide', 'done', SprintLane.DONE));
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    delivery: recorded ? 'queued' : 'blocked', reviewBlocked: !recorded, reviewManifest: changed ? 'candidate-b' : 'candidate-a',
    reviewProblem: recorded ? '' : 'One finding needs your attention.',
    reviews: changed ? [] : [
      { assignmentId: 'guide', title: 'sources', reviewerId: PROJECT + '-s1', number: 1, state: recorded ? 'done' : 'blocked',
        findings: [finding], findingIds: ['picker'], overridden: recorded },
      { assignmentId: 'flow', title: 'integration', reviewerId: PROJECT + '-s2', number: 2, state: 'done' },
    ],
    findingOverrides: recorded ? [{ manifest: 'candidate-a', assignmentId: 'guide', findingId: 'picker', finding, reason, recordedAt: timestampFromMs(Date.now()) }] : [],
  }));
  const method = WorkService.method.overrideImportFinding;
  studio.server.answer(method, () => { recorded = true; return {}; });
  await (await openDiscovery(page, studio, false, true)).click();
  const card = page.getByRole('region', { name: 'Independent review' });
  const start = card.getByRole('button', { name: 'Override finding' });
  await expect(start).toBeVisible();
  await card.scrollIntoViewIfNeeded();
  await page.screenshot({ path: info.outputPath('override-finding.png') });
  await start.click();
  const field = card.getByRole('textbox', { name: 'Reason for override' });
  const next = card.getByRole('button', { name: 'Review override' });
  await field.fill('   ');
  await expect(next).toBeDisabled();
  await field.fill('é'.repeat(501));
  await expect(next).toBeDisabled();
  await field.fill('é'.repeat(500));
  await expect(next).toBeEnabled();
  await field.fill(reason);
  await next.click();
  const confirm = card.getByRole('button', { name: 'Confirm override' });
  await expect(confirm).toBeVisible();
  await card.getByRole('button', { name: 'Cancel' }).click();
  expect(studio.server.callsOf(method)).toHaveLength(0);
  await start.click();
  await field.fill(reason);
  await next.click();
  await expect(card.getByText(reason)).toBeVisible();
  await card.scrollIntoViewIfNeeded();
  await page.screenshot({ path: info.outputPath('confirm-override.png') });
  expect(studio.server.callsOf(method)).toHaveLength(0);
  await confirm.click();
  await expect.poll(() => studio.server.callsOf(method).map(c => c.request)).toMatchObject([
    { projectId: PROJECT, manifest: 'candidate-a', assignmentId: 'guide', findingId: 'picker', reason },
  ]);
  expect(studio.server.callsOf(method)[0]?.key).toBeTruthy();
  await expect(card.getByText('Overridden', { exact: true })).toBeVisible({ timeout: 12000 });
  await expect(card).toContainText('1 of 2 accepted');
  await expect(start).toHaveCount(0);
  await expect(cells(page, 'Component guide').nth(2)).toHaveText('Overridden');
  changed = true;
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(card.getByText('Earlier candidate')).toBeVisible({ timeout: 12000 });
  await expect(card.getByText('Review assignment guide')).toBeVisible();
  await expect(card.getByText(reason)).toBeVisible();
  await expect(card.getByText(finding)).toBeVisible();
  expect(await card.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
});

test('a changed candidate invalidates an open override, even for the same finding ID', async ({ page, studio }) => {
  let manifest = 'first';
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    delivery: 'blocked', reviewBlocked: true, reviewManifest: manifest, reviewProblem: 'Findings remain.',
    reviews: [{ assignmentId: 'ui', title: 'interface', number: 1, state: 'blocked', findings: ['Missing label.', 'No ID.', 'Already waived.'], findingIds: ['label', '', 'waived'] }],
    findingOverrides: [{ manifest, assignmentId: 'ui', findingId: 'waived', finding: 'Already waived.', reason: 'This button is hidden.' }],
  }));
  await (await openDiscovery(page, studio, false, true)).click();
  const card = page.getByRole('region', { name: 'Independent review' });
  const action = card.getByRole('button', { name: 'Override finding' });
  await action.click();
  await card.getByRole('textbox').fill('A reason for this candidate.');
  await card.getByRole('button', { name: 'Review override' }).click();
  const confirm = card.getByRole('button', { name: 'Confirm override' });
  await expect(confirm).toBeVisible();
  manifest = 'second';
  await expect(confirm).toHaveCount(0, { timeout: 12000 });
  await expect(action).toHaveCount(1);
  expect(studio.server.callsOf(WorkService.method.overrideImportFinding)).toHaveLength(0);
});

test('parallel repairs keep the finding open and reports distinct from reviewer acceptance', async ({ page, studio }) => {
  const branch = 'repair/' + 'a'.repeat(84);
  studio.server.answer(WorkService.method.getImportProgress, () => ({
    delivery: 'blocked', reviewBlocked: true, reviewProblem: 'Resolve the findings.',
    reviews: [{ assignmentId: 'guide', title: 'sources', number: 1, state: 'blocked', findings: ['The guide lacks sources.'] }],
    repairs: [
      { assignmentId: 'ui', area: 'interface', state: 'queued' },
      { assignmentId: 'scope', area: 'scope', workerId: PROJECT + '-s1', state: 'running', branch: 'repair/scope' },
      { assignmentId: 'guide', area: 'sources', workerId: PROJECT + '-s2', state: 'reported', branch, summary: 'Added missing links.' },
      { assignmentId: 'tests', area: 'tests', state: 'blocked', summary: 'Launch failed.' },
    ],
  }));
  await (await openDiscovery(page, studio, false)).click();
  const card = page.getByRole('region', { name: 'Independent review' });
  const repairs = card.getByRole('list', { name: 'Repairs' });
  const rows = repairs.getByRole('listitem');
  await expect(rows).toHaveCount(4);
  await expect(rows.nth(0)).toContainText('Screens and components');
  await expect(rows.nth(0)).toContainText('Queued');
  await expect(rows.nth(1)).toContainText('Explorer 1');
  await expect(rows.nth(1)).toContainText('Repairing');
  await expect(rows.nth(2)).toContainText('Explorer 2');
  await expect(rows.nth(2)).toContainText('Reported');
  await expect(rows.nth(3)).toContainText('Blocked');
  await expect(rows.nth(3).getByText('Launch failed.')).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await repairs.getByText('Repair report').click();
  await expect(repairs.getByText('Added missing links.')).toBeVisible();
  await expect(repairs.getByText(branch)).toBeVisible();
  await expect(card).toContainText('The guide lacks sources.');
  await expect(card).toContainText('0 of 1 accepted');
  await expect(card.getByText('Accepted', { exact: true })).toHaveCount(0);
  expect(await card.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
});
