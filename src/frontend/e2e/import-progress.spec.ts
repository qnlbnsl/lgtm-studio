import { expect } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

// The Import step of the Import center, in sample mode. The sample project is the one the sample data marks as an import.
const PROJECT = 'console';

test('the Import step groups the work and pairs each percentage with the work it measures', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The Import center is designed for a laptop.');
  const web = await serveWebsite(website);
  try {
    await page.goto(web.origin + `/?sample=1#/p/${PROJECT}/center`);
    await page.getByRole('button', { name: 'Use sample data', exact: true }).click();
    const step = page.getByRole('region', { name: 'Import', exact: true });
    await expect(step).toBeVisible();

    for (const name of ['Needs you', 'Running', 'Done', 'Not in this import'])
      await expect(step.getByRole('list', { name, exact: true })).toBeVisible();

    // A percentage always sits in the sentence that names its work.
    const frontend = step.locator('[data-item="sprint:sp-fe-ui"]');
    await expect(frontend).toContainText('12 of 38 tasks done');
    await expect(frontend.locator('.measure')).toContainText('(32%)');
    await expect(step.getByRole('group', { name: 'Import progress' })).toContainText('tasks done');

    // Work that is not counted has no percentage.
    const kit = step.locator('[data-item="sprint:sp-sdk-tests"]');
    await expect(kit.locator('.measure')).toContainText('not counted');
    await expect(kit).not.toContainText('%');
    await expect(step.locator('[data-group="left"]')).not.toContainText('%');

    // An item in Needs you opens the request it belongs to.
    const blocked = step.locator('[data-item="sprint:sp-api-tests"]');
    await expect(blocked).toContainText('Blocked');
    await expect(blocked.getByRole('link', { name: 'Open the request' })).toHaveAttribute('href', /req=rq-db/);

    // No token counts, and no share of an allowance.
    await expect(step).not.toContainText(/tokens?\b/i);
    await page.screenshot({ path: info.outputPath('import-progress.png') });
  } finally {
    await web.stop();
  }
});
