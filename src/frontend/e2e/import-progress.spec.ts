import { create } from '@bufbuild/protobuf';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import { TestRunState } from '@lgtm/api/tests';
import { ImportProgressPart_TestingStage as TestingStage, ImportProgressPartSchema } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { checkImportLayout } from './support/import-layout';
import { serveWebsite, test } from './support/repository-server';

// The Import step of the Import center, in sample mode, on the sample import project of this repository.
const PROJECT = 'importlgtm';

test.beforeEach(({}, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is designed for a laptop.');
});

// The shared sample starts at Extras. These cases reopen an import whose lead has left Define.
async function openDiscovery(page: Page, origin: string) {
  await page.goto(origin + '/#/setup');
  await page.getByRole('button', { name: 'Use sample data', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Choose your agents', exact: true })).toBeVisible();
  await page.evaluate(id => {
    const { projects, agents, requests } = window.lgtm.store.state;
    const project = projects.find(p => p.id === id)!;
    project.phase = 'import';
    project.stage = 'Plan';
    const now = Date.now(), minute = 60_000;
    const previews = requests.find(r => r.project === id && r.importChoice === 'previews')!;
    previews.status = 'answered';
    previews.answer = 'Web app preview';
    previews.answeredAt = now - 10 * minute;
    const lead = agents.find(a => a.id === project.lead)!;
    lead.activity = 'Waiting on 2 requests';
    const question = { kind: 'question', agent: lead.id, project: id, status: 'open' };
    requests.push(
      { id: 'q-import-database', ...question, title: 'The server tests need a database.', body: 'The test runner has no database yet.', createdAt: now - 7 * minute,
        options: [{ id: 'temporary', label: 'A disposable database', primary: true }, { id: 'later', label: 'The tests can wait' }] },
      { id: 'q-import-font', ...question, title: 'The preview needs a font licence.', body: 'The original font is unavailable on this machine.', createdAt: now - 5 * minute,
        options: [{ id: 'fallback', label: 'A substitute font', primary: true }, { id: 'later', label: 'The preview can wait' }] },
    );
    window.lgtm.store.state.threads[lead.id].push({
      id: 'import-questions', type: 'agent', ts: now - 5 * minute,
      text: 'The server tests need a database and the preview needs a font. The other work can continue.',
      requests: ['q-import-database', 'q-import-font'],
    });
    location.hash = '#/p/' + id + '/center/discover';
  }, PROJECT);
  const stepper = page.getByRole('list', { name: 'Import steps', exact: true });
  await expect(stepper.getByRole('button', { name: /Discover$/ })).toHaveAttribute('aria-current', 'step');
  const open = stepper.getByRole('button', { name: /Import$/ });
  await expect(open).toBeEnabled();
  return open;
}

test('the Import step lists questions and discovery without inventing measurements', async ({ page, website }, info) => {
  const web = await serveWebsite(website);
  try {
    const open = await openDiscovery(page, web.origin);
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
  } finally {
    await web.stop();
  }
});

test('the desktop stepper opens a measured import with saved Extras and a deferred component', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const open = await openDiscovery(page, web.origin);
    await page.evaluate(({ project, extras, parts }) => {
      const sample = window.lgtm.store.state.projects.find(p => p.id === project)!;
      sample.importExtras = extras;
      sample.sampleImportParts = parts;
    }, {
      project: PROJECT,
      extras: { suites: ['web'], cells: [
        { component: 'apps/frontend', part: ImportPart.TESTS, timing: Timing.NOW },
        { component: 'client', part: ImportPart.TESTS, timing: Timing.AS_YOU_GO },
      ] },
      parts: [create(ImportProgressPartSchema, {
        capability: ImportPart.TESTS, component: 'apps/frontend', suite: 'web', directory: 'apps/frontend/tests',
        testingStage: TestingStage.BASELINE, runState: TestRunState.RUNNING,
        testsMapped: { count: 20 }, testsRun: { count: 12, total: 20, totalKnown: true },
      })],
    });
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    await expect(step.getByRole('group', { name: 'Import progress' }).getByRole('progressbar')).toHaveAttribute('aria-valuenow', '60');
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('60%');
    await expect(step.locator('.ip-row')).toContainText('0 of 1 extra done');
    const running = step.getByRole('list', { name: 'Running', exact: true });
    await page.locator('.mc-dock-head').click();
    await page.locator('.mc-dock').getByText('The server tests need a database.', { exact: true }).click();
    await expect(page.locator('.mc-dock').getByText('A disposable database')).toBeVisible();
    await checkImportLayout(page, test.info(), 'import');
    await expect(running).toContainText('Test suites · Frontend');
    await expect(running.locator('[data-measure="tests_mapped"]')).toContainText('20');
    await expect(running.locator('[data-measure="tests_run"]')).toContainText('12 of 20 (60%)');
    await expect(running.getByRole('progressbar', { name: /Tests run on at least one platform/ })).toHaveAttribute('aria-valuenow', '60');
    await expect(step.getByRole('list', { name: 'Not in this import' })).toContainText('Test suites · Runner');
    await expect(step.getByRole('list', { name: 'Not in this import' })).toContainText('Included as work reaches it.');
  } finally {
    await web.stop();
  }
});

test('a pending inventory withholds the percentage in the Import step and project tree', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const open = await openDiscovery(page, web.origin);
    const done = { count: 1, total: 1, totalKnown: true };
    await page.evaluate(({ project, extras, parts }) => {
      const state = window.lgtm.store.state;
      const sample = state.projects.find(p => p.id === project)!;
      sample.importExtras = extras;
      sample.sampleImportParts = parts;
      state.sprints.push({ id: 'login', project, name: 'Sign-in', phaseId: 'inventory', phase: 'Inventory',
        label: 'Login', goal: 'Sign-in', team: null, epic: '', priority: 'low', start: 0, end: 0, column: 'todo', dependsOn: [] });
    }, {
      project: PROJECT,
      extras: { suites: [], cells: [{ component: 'web', part: ImportPart.INTERFACE, timing: Timing.NOW }] },
      parts: [
        create(ImportProgressPartSchema, { capability: ImportPart.INTERFACE, component: 'web', componentId: 'button',
          componentsRecorded: done, componentsVerified: done }),
        create(ImportProgressPartSchema, { capability: ImportPart.INTERFACE, sprintId: 'login', inventoryPending: true,
          screensRecorded: {}, screensVerified: {} }),
        create(ImportProgressPartSchema, { capability: ImportPart.INTERFACE, screenId: 'outside',
          screensRecorded: done, screensVerified: done }),
      ],
    });
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    const overall = step.getByRole('group', { name: 'Import progress' });
    await expect(overall).toContainText('The total work is still unknown.');
    await expect(overall.getByRole('progressbar')).toHaveCount(0);
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('Import in progress');
    await expect(step.getByRole('listitem').filter({ hasText: 'Sign-in' })).toContainText('The assignment is waiting for a confirmed count.');
    await expect(step.getByRole('listitem').filter({ hasText: 'outside' })).toContainText('Unmapped');
  } finally {
    await web.stop();
  }
});

test('the completed library counts 46 verified components with no screens', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const open = await openDiscovery(page, web.origin);
    await page.evaluate(({ project, extras, parts }) => {
      const state = window.lgtm.store.state;
      const sample = state.projects.find(p => p.id === project)!;
      sample.importExtras = extras;
      sample.sampleImportParts = parts;
      state.sprints.push({ id: 'kit', project, name: 'User interface · Kit', phaseId: 'done', phase: 'Verified',
        label: 'Kit', goal: 'Library', team: null, epic: '', priority: 'low', start: 0, end: 0, column: 'done', dependsOn: [] });
    }, {
      project: PROJECT,
      extras: { suites: [], cells: [{ component: 'kit', part: ImportPart.INTERFACE, timing: Timing.NOW }] },
      parts: Array.from({ length: 46 }, (_, i) => create(ImportProgressPartSchema, {
        capability: ImportPart.INTERFACE, sprintId: 'kit', component: 'kit', componentId: 'control-' + i, directory: 'kit/src',
        componentsRecorded: { count: 1, total: 1, totalKnown: true }, componentsVerified: { count: 1, total: 1, totalKnown: true },
      })),
    });
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    const done = step.getByRole('list', { name: 'Done', exact: true });
    await expect(done.locator('[data-measure="components_recorded"]')).toContainText('Components drawn 46 of 46 (100%)');
    await expect(done.locator('[data-measure="components_verified"]')).toContainText('46 of 46 (100%)');
    await expect(step.locator('[data-measure^="screens_"]')).toHaveCount(0);
    await expect(step.getByRole('group', { name: 'Import progress' }).getByRole('progressbar')).toHaveAttribute('aria-valuenow', '100');
  } finally {
    await web.stop();
  }
});

test('a shared baseline shows both packages as done and the execution count only once', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const open = await openDiscovery(page, web.origin);
    const paths = ['apps/web', 'apps/server'];
    await page.evaluate(({ project, extras, parts }) => {
      const sample = window.lgtm.store.state.projects.find(p => p.id === project)!;
      sample.importExtras = extras;
      sample.sampleImportParts = parts;
    }, {
      project: PROJECT,
      extras: { suites: ['unit'],
        cells: paths.map(component => ({ component, part: ImportPart.TESTS, timing: Timing.NOW })) },
      parts: [create(ImportProgressPartSchema, {
        capability: ImportPart.TESTS, sharedComponents: paths, suite: 'unit',
        testingStage: TestingStage.BASELINE, runState: TestRunState.PASSED, testsMapped: {}, testsRun: { count: 2 },
      })],
    });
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
  } finally {
    await web.stop();
  }
});
