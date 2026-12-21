import { expect, type Page } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

// The Extras step of the Import center (unit 7 of the import wizard), in sample mode. The step offers three exclusive
// paths: Choose now, As you go, and Skip extras. Each cell shows elapsed time and complexity, never tokens or an allowance.
const exact = { exact: true };

async function openExtras(page: Page, origin: string) {
  await page.goto(origin + '/#/setup');
  await page.getByRole('button', { name: 'Use sample data', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  await page.evaluate(() => { location.hash = '#/p/importlgtm/center'; });
  const extras = page.locator('.ic-steps').getByRole('button', { name: /Extras/ });
  await expect(extras).toBeVisible();
  await expect(extras).toBeEnabled();
  await extras.click();
  await expect(page.getByRole('heading', { name: 'Import more', exact: true })).toBeVisible();
}

async function expectImport(page: Page) {
  await expect(page.locator('.ic-steps').getByRole('button', { name: /Import$/ })).toHaveAttribute('aria-current', 'step');
  await expect(page).toHaveURL(/#\/p\/importlgtm\/center\/import$/);
}

test.describe('Extras step', () => {
  test.beforeEach(({}, info) => { test.skip(info.project.name !== 'desktop', 'The Import center is designed for the laptop only.'); });

  test('Choose now shows the grid, with time and complexity and no token or allowance text', async ({ page, website }) => {
    const web = await serveWebsite(website);
    try {
      await openExtras(page, web.origin);
      await expect(page.getByRole('radio', { name: 'Choose now', ...exact })).toHaveAttribute('aria-checked', 'true');
      const grid = page.getByRole('table', { name: 'Extras for each component' });
      await expect(grid).toContainText('Frontend');
      await expect(grid).toContainText('No screens');
      await expect(grid.getByRole('checkbox')).toHaveCount(6);
      await expect(page.getByText(/\d+–\d+ (min|h)/).first()).toBeVisible();
      await expect(page.locator('.ex')).not.toContainText(/token|allowance|%/i);
      await expect(page.getByRole('button', { name: 'Import 6 extras and start work', ...exact })).toBeEnabled();
      await page.getByRole('checkbox', { name: 'Tests of Frontend', ...exact }).uncheck();
      await expect(page.getByRole('button', { name: 'Import 5 extras and start work', ...exact })).toBeVisible();
      await page.locator('.ex-cell-body').first().click();
      await expect(page.getByRole('complementary', { name: 'Details of an extra' })).toContainText('Not selected');
    } finally { await web.stop(); }
  });

  test('The panel describes prerequisites and a saved partial decision survives a return', async ({ page, website }) => {
    const web = await serveWebsite(website);
    try {
      await openExtras(page, web.origin);
      const panel = page.getByRole('complementary', { name: 'Details of an extra' });
      await page.getByRole('row').filter({ hasText: 'Frontend' }).locator('.ex-cell-body').last().click();
      await expect(panel).toContainText('OpenPencil');
      await expect(panel).toContainText('test account');
      await expect(panel).toContainText('sample data');
      await page.getByRole('row').filter({ hasText: 'API server' }).locator('.ex-cell-body').click();
      await expect(panel).toContainText('test database');
      const service = page.getByRole('checkbox', { name: 'Tests of API server', ...exact });
      await service.uncheck();
      await page.getByRole('button', { name: 'Import 5 extras and start work', ...exact }).click();
      await expectImport(page);
      await page.locator('.ic-steps').getByRole('button', { name: /Extras/ }).click();
      await expect(service).not.toBeChecked();
      await expect(service).toBeDisabled();
      await expect(page.getByRole('checkbox', { name: 'Tests of Frontend', ...exact })).toBeChecked();
    } finally { await web.stop(); }
  });

  test('An empty selection disables the start button', async ({ page, website }) => {
    const web = await serveWebsite(website);
    try {
      await openExtras(page, web.origin);
      for (const box of await page.getByRole('table').getByRole('checkbox').all()) await box.uncheck();
      await expect(page.getByRole('button', { name: 'Nothing selected', ...exact })).toBeDisabled();
      await expect(page.getByRole('button', { name: 'Skip extras', ...exact })).toBeEnabled();
    } finally { await web.stop(); }
  });

  test('As you go hides the grid and starts with nothing up front', async ({ page, website }) => {
    const web = await serveWebsite(website);
    try {
      await openExtras(page, web.origin);
      await page.getByRole('radio', { name: 'As you go', ...exact }).click();
      await expect(page.getByRole('table')).toHaveCount(0);
      await expect(page.getByRole('switch')).toHaveCount(2);
      await expect(page.locator('.ex-go')).toContainText('2–6 min per suite');
      await expect(page.locator('.ex-go')).toContainText('3–6 min per screen');
      await page.getByRole('switch', { name: 'Tests', ...exact }).click();
      await page.getByRole('switch', { name: 'User interface', ...exact }).click();
      await expect(page.getByRole('button', { name: 'Nothing turned on', ...exact })).toBeDisabled();
      await page.getByRole('switch', { name: 'Tests', ...exact }).click();
      await page.getByRole('button', { name: 'Start work and import as you go', ...exact }).click();
      await expectImport(page);
    } finally { await web.stop(); }
  });

  test('Skip extras leaves the step', async ({ page, website }) => {
    const web = await serveWebsite(website);
    try {
      await openExtras(page, web.origin);
      await page.getByRole('button', { name: 'Skip extras', ...exact }).click();
      await expectImport(page);
    } finally { await web.stop(); }
  });
});
