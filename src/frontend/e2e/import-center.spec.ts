// The Import center shell and its Discover step on the sample (docs/specs/2026-12-20-import-wizard/).
//
// - The center tab of an import project opens the Import center, and the step comes from the project's state.
// - Discovery running shows Discover, with the header, the discovery list and no way to the later steps.
// - A project with the products question open reaches Products, and one with the Extras questions open reaches Extras.
// - The step is in the address, so a reload and a deep link keep it, a reached step reopens, and a later one does not open.
import { expect, type Page } from '@playwright/test';
import { checkImportLayout } from './support/import-layout';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
// Pictures are written only when LGTM_IMPORT_SCREENSHOTS names a folder, so an ordinary run leaves no files.
const shots = process.env.LGTM_IMPORT_SCREENSHOTS;
const shoot = async (page: Page, name: string) => { if (shots) await page.screenshot({ path: `${shots}/${name}.png` }); };

const wizard = test.extend<{ web: string }>({
  web: async ({ website }, use) => {
    const served = await serveWebsite(website);
    try { await use(served.origin); } finally { await served.stop(); }
  },
});

async function sample(page: Page, web: string, path: string) {
  await page.goto(web + '/#/setup');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  await page.evaluate((to) => {
    const s = window.lgtm.store.state;
    const project = s.projects.find(p => to.startsWith('/p/' + p.id + '/'));
    if (project) s.expanded['repo:' + project.repo] = true;
    location.hash = '#' + to;
  }, path);
}

const steps = (page: Page) => page.getByRole('list', { name: 'Import steps', ...exact });
const step = (page: Page, name: string) => steps(page).getByRole('button', { name: new RegExp('^\\d?\\s*' + name) });

wizard.describe('Import center', () => {
  wizard('Start importing takes a new sample through discovery, product selection and Extras', async ({ page, web }, info) => {
    wizard.skip(info.project.name !== 'desktop', 'The Import center is designed for the laptop.');
    await sample(page, web, '/home');
    await page.evaluate(() => {
      window.lgtm.store.state.repos.push({
        id: 'fresh', name: 'Shop', prefix: 'SH', main: 'main', folders: { studio: 'shop' }, sampleImport: { state: 'new' },
      });
      location.hash = '#/r/fresh/center';
    });
    await page.getByRole('button', { name: 'Start importing', ...exact }).click();
    await expect(page).toHaveURL(/#\/p\/p-[^/]+\/center$/);
    const center = page.url();
    await expect(step(page, 'Discover')).toHaveAttribute('aria-current', 'step');
    await expect(page.locator('.dc-product .dc-tag')).toHaveText(['Reading', 'Reading']);
    await expect(step(page, 'Products')).toHaveAttribute('aria-current', 'step');
    await page.locator('.icp-head').getByText('Server', exact).click();
    await page.getByRole('button', { name: 'Continue with 1 product', ...exact }).click();
    await expect(page).toHaveURL(center + '/extras');
    await expect(page.locator('.ex-table')).toContainText('Frontend');
    await expect(page.locator('.ex-table')).not.toContainText('API server');
    await page.getByRole('button', { name: 'Skip all extras', ...exact }).click();
    await page.getByRole('button', { name: 'Start work without extras', ...exact }).click();
    await expect(page).toHaveURL(center + '/import');
    await expect(step(page, 'Import')).toHaveAttribute('aria-current', 'step');
  });

  wizard('the Import lead toggle preserves the Extras draft and Deliverables stays empty', async ({ page, web }, info) => {
    wizard.skip(info.project.name !== 'desktop', 'The Import center is designed for the laptop.');
    await sample(page, web, '/p/importlgtm/center');
    const lead = page.getByRole('button', { name: 'Import lead', ...exact });
    const choice = page.getByRole('radio', { name: 'Skip for Tests of apps/web', ...exact });
    await choice.check();
    await lead.click();
    await expect(page.locator('.mc-talk')).toBeVisible();
    await lead.click();
    await expect(page.locator('.mc-talk')).toHaveCount(0);
    await expect(choice).toBeChecked();
    const views = page.getByRole('navigation', { name: 'Project views', ...exact });
    await views.getByRole('link', { name: 'Deliverables', ...exact }).click();
    await expect(views.getByRole('link', { name: 'Deliverables' })).toHaveAttribute('aria-current', 'page');
    await expect(page.locator('.view-body [data-main]')).toBeEmpty();
    await views.getByRole('link', { name: 'Map', ...exact }).click();
    await expect(page).toHaveURL(/importlgtm\/design\/architecture$/);
    await expect(views.getByRole('link', { name: 'Map' })).toHaveAttribute('aria-current', 'page');
    await views.getByRole('link', { name: 'Import center', ...exact }).click();
    await expect(step(page, 'Extras')).toHaveAttribute('aria-current', 'step');
  });

  wizard('Discover shows the header, the live map area and the discovery list while the scouts read', async ({ page, web }) => {
    await sample(page, web, '/p/importbilling/center');
    await expect(page.getByRole('heading', { name: 'Mapping billing-api', ...exact })).toBeVisible();
    await expect(page).toHaveURL(/#\/p\/importbilling\/center/);
    await expect(step(page, 'Discover')).toHaveAttribute('aria-current', 'step');
    for (const later of ['Products', 'Extras', 'Import']) await expect(step(page, later)).toBeDisabled();
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('Discovering');
    await expect(page.locator('.dc-parts')).toBeHidden();
    const parts = page.locator('.dc-parts');
    await page.locator('.dc-panel summary').click();
    await expect(parts.getByRole('listitem')).toHaveCount(5);
    await expect(parts.getByRole('listitem').filter({ hasText: 'Dependencies' })).toContainText('Working');
    await expect(parts.getByRole('listitem').filter({ hasText: 'Test suites' })).toContainText('Errored');
    await expect(page.getByRole('region', { name: 'Not yet certain', ...exact }).or(page.getByRole('heading', { name: /Not yet certain/ }))).toBeVisible();
    await expect(page.getByRole('button', { name: 'Choose products', ...exact })).toHaveCount(0);
    await expect(page.locator('.tabrow .ic-steps')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Widgets', ...exact })).toHaveCount(0);
    await expect(page.locator('.dc-progress')).toContainText(/of 1,?180 files read/);
    await expect(page.locator('.dc-count b')).toHaveText(['2', '2', '3']);
    await expect(page.locator('.dc-map [data-card]')).toHaveCount(5);
    await expect(page.locator('.dc-product .dc-tag')).toHaveText(['Certain', 'Certain']);
    await page.locator('.dc-panel summary').click();
    if (test.info().project.name === 'desktop') await checkImportLayout(page, test.info(), 'discover');
    await page.locator('.dc-panel summary').click();
    await parts.getByRole('link', { name: 'Products', ...exact }).click();
    await expect(page).toHaveURL(/conversation\/importbilling-s1/);
    await expect(page.getByText('Explorer 1', exact).first()).toBeVisible();
  });

  wizard('a finished discovery offers Choose products and reaches the Products step', async ({ page, web }) => {
    await sample(page, web, '/p/importatlas/center');
    await expect(step(page, 'Products')).toHaveAttribute('aria-current', 'step');
    await expect(step(page, 'Extras')).toBeDisabled();
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('Choosing products');
    await expect(page.getByRole('heading', { name: 'Which products should Studio import?' })).toBeVisible();
    await expect(page.locator('.icp-left')).toContainText('docs/archive belongs to no product and stays out.');
    // Discover stays open as a completed step.
    await step(page, 'Discover').click();
    await expect(page).toHaveURL(/#\/p\/importatlas\/center\/discover/);
    await expect(page.getByRole('heading', { name: 'atlas-docs is mapped', ...exact })).toBeVisible();
    await shoot(page, 'discover-done');
    await page.getByRole('button', { name: 'Choose products', ...exact }).click();
    await expect(page).toHaveURL(/#\/p\/importatlas\/center\/products/);
  });

  wizard('an inaccessible sample step is replaced with the reached step', async ({ page, web }) => {
    await sample(page, web, '/p/importlgtm/center');
    await expect(step(page, 'Extras')).toHaveAttribute('aria-current', 'step');
    await step(page, 'Products').click();
    await expect(page).toHaveURL(/center\/products/);
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('Choosing extras');
    await expect(step(page, 'Products')).toHaveAttribute('aria-current', 'step');
    await step(page, 'Discover').click();
    await expect(page).toHaveURL(/center\/discover/);
    await expect(page.getByRole('heading', { name: 'lgtm-studio is mapped', ...exact })).toBeVisible();
    // A step that the import has not reached does not open from the address.
    await page.evaluate(() => { location.hash = '#/p/importlgtm/center/import'; });
    await expect(step(page, 'Extras')).toHaveAttribute('aria-current', 'step');
    await expect(step(page, 'Import')).toBeDisabled();
    await expect(page).toHaveURL(/center\/extras$/);
  });
});
