import { create } from '@bufbuild/protobuf';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtras_Path } from '@lgtm/api/projects';
import { ImportProgressPartSchema } from '@lgtm/api/work';
import { expect } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

// The Import step of the Import center, in sample mode, on the sample import project of this repository.
// The stepper opens only steps that the import has reached. The Import step is reached by a click on the stepper,
// which waits until the shell's step logic (unit 5) makes the sample import project reach it.
const PROJECT = 'importlgtm';

// Unit 5 owns reachedStep(). Remove this annotation when its shell lands.
test.beforeEach(async ({}, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is designed for a laptop.');
  test.fixme(true, 'The unit 5 shell must land before the desktop stepper can reach Import.');
});

test('the Import step lists questions and discovery without inventing measurements', async ({ page, website }, info) => {
  const web = await serveWebsite(website);
  try {
    await page.goto(web.origin + `/?sample=1#/p/${PROJECT}/center/discover`);
    await page.getByRole('button', { name: 'Use sample data', exact: true }).click();
    const stepper = page.getByRole('list', { name: 'Import steps', exact: true });
    const open = stepper.getByRole('button', { name: /Import$/ });
    await expect(open).toBeEnabled();
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    await expect(step).toBeVisible();

    // The open questions of the project are the items that need the owner, and each opens its request.
    const needs = step.getByRole('list', { name: 'Needs you', exact: true });
    await expect(needs.getByRole('listitem')).toHaveCount(2);
    await expect(needs.getByRole('listitem').first()).toContainText('Blocked');
    for (const id of ['database', 'font']) {
      const row = needs.locator(`[data-item="request:q-import-${id}"]`);
      await expect(row.getByRole('link', { name: 'Request' })).toHaveAttribute('href', new RegExp(`/p/${PROJECT}/questions/q-import-${id}$`));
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
  } finally {
    await web.stop();
  }
});

test('the desktop stepper opens a measured import with saved Extras and a deferred component', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    await page.goto(web.origin + `/?sample=1#/p/${PROJECT}/center/discover`);
    await page.getByRole('button', { name: 'Use sample data', exact: true }).click();
    const open = page.getByRole('list', { name: 'Import steps', exact: true }).getByRole('button', { name: /Import$/ });
    // The sample has already reached Import. Only its saved decision and
    // measurements vary between fixtures. Navigation goes through the shell.
    await expect(open).toBeEnabled();
    await page.evaluate(({ project, extras, parts }) => {
      const sample = window.lgtm.store.state.projects.find(p => p.id === project)!;
      sample.importExtras = extras;
      sample.sampleImportParts = parts;
    }, {
      project: PROJECT,
      extras: { path: ImportExtras_Path.CHOOSE_NOW, suites: ['web'], cells: [
        { component: 'apps/frontend', part: ImportPart.TESTS, selected: true },
        { component: 'client', part: ImportPart.TESTS, selected: false },
      ] },
      parts: [create(ImportProgressPartSchema, {
        capability: ImportPart.TESTS, component: 'apps/frontend', suite: 'web', directory: 'apps/frontend/tests',
        testingStage: 'baseline', runState: 'running',
        testsMapped: { count: 20 }, testsRun: { count: 12, total: 20, totalKnown: true },
      })],
    });
    await open.click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    await expect(step.getByRole('group', { name: 'Import progress' }).getByRole('progressbar')).toHaveAttribute('aria-valuenow', '60');
    const running = step.getByRole('list', { name: 'Running', exact: true });
    await expect(running).toContainText('Test suites · Frontend');
    await expect(running.locator('[data-measure="tests_mapped"]')).toContainText('20');
    await expect(running.locator('[data-measure="tests_run"]')).toContainText('12 of 20 (60%)');
    await expect(running.getByRole('progressbar', { name: /Tests run on at least one platform/ })).toHaveAttribute('aria-valuenow', '60');
    await expect(step.getByRole('list', { name: 'Not in this import' })).toContainText('Test suites · Client');
  } finally {
    await web.stop();
  }
});
