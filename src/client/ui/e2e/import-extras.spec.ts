// The Extras step of the Import center: one choice of timing for each component and kind of extra, then Save.
import { expect, type Page } from '@playwright/test';
import { checkImportLayout } from './support/import-layout';
import { openStudio, studioTest, type StudioSite } from './support/studio/server';
import { importWorkspace } from './support/studio/import-projects';

const exact = { exact: true };
const test = studioTest(importWorkspace);
test.use({ ignoreHTTPSErrors: true });

async function openExtras(page: Page, studio: StudioSite) {
  await openStudio(page, studio, '/p/importlgtm/center');
  await page.locator('.ic-steps').getByRole('button', { name: /Extras/ }).click();
  await expect(page).toHaveURL(/#\/p\/importlgtm\/center\/extras$/);
  await expect(page.getByRole('heading', { name: 'Import more', exact: true })).toBeVisible();
}

/** Makes a mix of three extras now, one as work reaches it and two left out. */
async function chooseMix(page: Page) {
  const grid = page.getByRole('table', { name: 'Extras for each component' });
  await grid.getByRole('radio', { name: 'As you go for User interface of apps/web', ...exact }).check();
  await grid.getByRole('radio', { name: 'Skip for Tests of packages/ui', ...exact }).check();
  await grid.getByRole('radio', { name: 'Skip for Tests of packages/sdk', ...exact }).check();
}

async function expectImport(page: Page) {
  await expect(page.locator('.ic-steps').getByRole('button', { name: /Import$/ })).toHaveAttribute('aria-current', 'step');
  await expect(page).toHaveURL(/#\/p\/importlgtm\/center\/import$/);
}

test.describe('Extras step', () => {
  test.beforeEach(({}, info) => { test.skip(info.project.name !== 'desktop', 'The Import center is designed for the laptop only.'); });

  test('mixed choices and elapsed estimates fit a 1280 px laptop', async ({ page, studio }) => {
      await page.setViewportSize({ width: 1280, height: 800 });
      await openExtras(page, studio);
      const grid = page.getByRole('table', { name: 'Extras for each component' });
      const tabs = page.locator('.tabrow').filter({ has: page.locator('.ic-steps') });
      for (const region of [tabs, grid, page.locator('.ic-body')]) {
        await expect(region).toBeVisible();
        expect(await region.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
      }
      await expect(page.locator('.ex-done li')).toHaveText(['Architecture map', 'Repository guide', /Workspace on .+/, 'Web app, Server, and Runner']);
      // Every offered extra starts as Now.
      await expect(page.locator('.ex-foot .ex-chip')).toHaveText(['Now 6', 'As you go 0', 'Skip 0']);
      await chooseMix(page);
      await expect(page.locator('.ex-foot .ex-chip')).toHaveText(['Now 3', 'As you go 1', 'Skip 2']);
      await checkImportLayout(page, test.info(), 'extras');
      await expect(grid).toContainText('No screens');
      await expect(grid.getByRole('radio')).toHaveCount(18);
      await expect(grid.locator('input:checked')).toHaveCount(6);
      await expect(grid.getByRole('radio', { name: 'Now for Tests of apps/web', ...exact })).toBeChecked();
      await expect(grid.getByRole('radio', { name: 'As you go for User interface of apps/web', ...exact })).toBeChecked();
      await expect(grid.getByRole('radio', { name: 'Skip for Tests of packages/ui', ...exact })).toBeChecked();
      await expect(grid.locator('.ex-time')).toHaveCount(6);
      await expect(page.locator('.ex')).not.toContainText(/token|allowance|remaining|%/i);
      await expect(page.getByRole('button', { name: 'Save and start import', ...exact })).toBeEnabled();
  });

  test('the detail panel and grid share one choice and the saved mix survives a return', async ({ page, studio }) => {
      await openExtras(page, studio);
      await chooseMix(page);
      const panel = page.getByRole('complementary', { name: 'Details of an extra' });
      const grid = page.getByRole('table');
      await grid.getByRole('button', { name: 'User interface of apps/web', ...exact }).click();
      await expect(panel).toContainText('OpenPencil');
      await expect(panel).toContainText('test account');
      await expect(panel).toContainText('sample data');
      await panel.getByRole('radio', { name: /^Now/ }).check();
      await expect(grid.getByRole('radio', { name: 'Now for User interface of apps/web' })).toBeChecked();
      const service = grid.getByRole('radio', { name: 'As you go for Tests of services/api' });
      await service.check();
      await expect(panel).toContainText('test database');
      await expect(panel.getByRole('radio', { name: /^As you go/ })).toBeChecked();
      await page.getByRole('button', { name: 'Save and start import', ...exact }).click();
      await expectImport(page);
      await expect(page.locator('.ic-progress')).not.toContainText('Now 3 · As you go 1 · Skip 2');
      await expect(page.locator('[data-group="left"] li')).toHaveCount(3);
      await page.locator('.ic-steps').getByRole('button', { name: /Extras/ }).click();
      await expect(service).toBeChecked();
      await expect(service).toBeDisabled();
      await expect(grid.getByRole('radio', { name: 'Now for User interface of apps/web' })).toBeChecked();
      await expect(grid.getByRole('button', { name: 'Now for every extra' })).toBeDisabled();
  });

  test('column and group actions affect only available rows and survive regrouping', async ({ page, studio }) => {
      await openExtras(page, studio);
      const grid = page.getByRole('table');
      const set = (name: string) => grid.getByRole('button', { name, ...exact });
      await chooseMix(page);
      await expect(set('Now for apps/web')).toHaveAttribute('aria-pressed', 'mixed');
      await set('Skip for every extra').click();
      await set('As you go for apps/web').click();
      await expect(set('As you go for apps/web')).toHaveAttribute('aria-pressed', 'true');
      await page.getByRole('button', { name: 'By extra', ...exact }).click();
      await expect(set('As you go for Tests')).toHaveAttribute('aria-pressed', 'mixed');
      await set('Now for User interface').click();
      await expect(grid.getByRole('radio', { name: /^Now for/, checked: true })).toHaveCount(2);
      await page.getByRole('button', { name: 'By component', ...exact }).click();
      await expect(grid.getByRole('radio', { name: 'As you go for Tests of apps/web' })).toBeChecked();
      await expect(grid.getByRole('radio', { name: 'Skip for Tests of services/api' })).toBeChecked();
      await expect(grid.getByRole('radio')).toHaveCount(18);
  });

  for (const skip of [false, true]) {
    test(skip ? 'Skip all changes the draft before Finish' : 'As you go starts with nothing up front', async ({ page, studio }) => {
        await openExtras(page, studio);
        await page.getByRole('button', { name: skip ? 'Skip all extras' : 'As you go for every extra', ...exact }).click();
        await expect(page.locator('.ex-foot')).toContainText('Nothing up front');
        await page.getByRole('button', { name: 'Save and start import', ...exact }).click();
        await expectImport(page);
        const left = page.locator('[data-group="left"] li');
        await expect(left).toHaveCount(6);
        await expect(left.filter({ hasText: skip ? 'Skipped.' : 'Included as work reaches it.' })).toHaveCount(6);
    });
  }
});
