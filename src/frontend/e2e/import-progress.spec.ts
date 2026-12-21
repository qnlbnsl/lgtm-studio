import { expect } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

// The Import step of the Import center, in sample mode, on the sample import project of this repository.
// The stepper opens only steps that the import has reached. The Import step is reached by a click on the stepper,
// which waits until the shell's step logic (unit 5) makes the sample import project reach it.
const PROJECT = 'importlgtm';

// Unit 5 owns reachedStep(). Remove this annotation when its shell lands.
test('the Import step lists what needs the owner and what is done, and hides what the data does not offer', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is designed for a laptop.');
  test.fixme(true, 'The unit 5 shell must land before the desktop stepper can reach Import.');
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
