// The Import center shell and its Discover step (docs/specs/2026-12-20-import-wizard/).
//
// - The center tab of an import project opens the Import center, and the step comes from the project's state.
// - Discovery running shows Discover, with the header, the discovery list and no way to the later steps.
// - A project with the products question open reaches Products, and one with the Extras questions open reaches Extras.
// - The step is in the address, so a reload and a deep link keep it, a reached step reopens, and a later one does not open.
import { RequestService } from '@lgtm/api/requests';
import { expect, type Page } from '@playwright/test';
import { checkImportLayout } from './support/import-layout';
import { goTo, openStudio, studioTest, type StudioSite } from './support/studio/server';
import { billingProducts, importWorkspace, productsQuestion } from './support/studio/import-projects';

const exact = { exact: true };
// Pictures are written only when LGTM_IMPORT_SCREENSHOTS names a folder, so an ordinary run leaves no files.
const shots = process.env.LGTM_IMPORT_SCREENSHOTS;
const shoot = async (page: Page, name: string) => { if (shots) await page.screenshot({ path: `${shots}/${name}.png` }); };

const wizard = studioTest(importWorkspace);
wizard.use({ ignoreHTTPSErrors: true });

/** Opens one import project with its repository unfolded in the tree. */
async function open(page: Page, studio: StudioSite, path: string, repository: string) {
  await openStudio(page, studio);
  await page.evaluate((id) => { window.lgtm.store.state.expanded['repo:' + id] = true; }, repository);
  await goTo(page, path);
}

const steps = (page: Page) => page.getByRole('list', { name: 'Import steps', ...exact });
const step = (page: Page, name: string) => steps(page).getByRole('button', { name: new RegExp('^\\d?\\s*' + name) });

wizard.describe('Import center', () => {
  wizard('the Import lead toggle preserves the Extras draft and Deliverables opens the requirements', async ({ page, studio }, info) => {
    wizard.skip(info.project.name !== 'desktop', 'The Import center is designed for the laptop.');
    await open(page, studio, '/p/importlgtm/center', 'lgtm');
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
    await expect(page.getByRole('complementary', { name: 'Import requirements', ...exact })).toBeVisible();
    await views.getByRole('link', { name: 'Map', ...exact }).click();
    await expect(page).toHaveURL(/importlgtm\/design\/architecture$/);
    await expect(views.getByRole('link', { name: 'Map' })).toHaveAttribute('aria-current', 'page');
    await views.getByRole('link', { name: 'Import center', ...exact }).click();
    await expect(step(page, 'Extras')).toHaveAttribute('aria-current', 'step');
  });

  // On a narrow screen the conversation takes the whole width.
  for (const width of [1440, 900]) wizard(`the conversation keeps the unsaved choices of Products and Extras at ${width} pixels`, async ({ page, studio }, info) => {
    wizard.skip(info.project.name !== 'desktop', 'The case sets its own widths.');
    await page.setViewportSize({ width, height: 900 });
    const lead = page.getByRole('button', { name: 'Import lead', ...exact });
    const talk = page.locator('.mc-talk');
    const pane = page.locator('.mc-pane');
    const through = async () => {
      await lead.click();
      await expect(talk).toBeVisible();
      await expect(pane).toBeVisible({ visible: width > 1100 });
      await lead.click();
      await expect(talk).toHaveCount(0);
    };
    await open(page, studio, '/p/importlgtm/center/extras', 'lgtm');
    const skip = page.getByRole('radio', { name: 'Skip for Tests of apps/web', ...exact });
    await expect(skip).not.toBeChecked();
    await skip.check();
    await through();
    await expect(skip).toBeChecked();
    await goTo(page, '/p/importatlas/center/products');
    const card = page.locator('.icp-cards > li').last();
    const product = card.getByRole('checkbox');
    await expect(product).toBeChecked();
    await card.locator('b').click();
    await expect(product).not.toBeChecked();
    await through();
    await expect(product).not.toBeChecked();
  });

  wizard('Discover shows the header, the live map area and the discovery list while the scouts read', async ({ page, studio }) => {
    await open(page, studio, '/p/importbilling/center', 'billing-api');
    await expect(page.getByRole('heading', { name: 'Mapping billing-api', ...exact })).toBeVisible();
    await expect(page).toHaveURL(/#\/p\/importbilling\/center/);
    await expect(step(page, 'Discover')).toHaveAttribute('aria-current', 'step');
    for (const later of ['Products', 'Extras', 'Import']) await expect(step(page, later)).toBeDisabled();
    // No product is named before the lead asks about them.
    await expect(page.locator('.dc-product')).toHaveCount(0);
    await expect(page.locator('.dc-count b')).toHaveText(['0', '2', '–']);
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('Discovering');
    const progress = page.getByRole('region', { name: 'Progress', ...exact });
    await expect(progress).toContainText('1 of 5 done');
    await expect(progress.getByRole('progressbar')).toHaveCount(1);
    await expect(progress.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '1');
    await expect(progress.getByRole('progressbar')).toHaveAttribute('aria-valuemax', '5');
    await expect(page.locator('.dc-head').getByRole('progressbar')).toHaveCount(0);
    await expect(page.locator('.dc-panel')).not.toContainText('Reading services/payments');
    await expect(page.getByRole('heading', { name: 'Found so far', ...exact })).toBeVisible();
    const parts = page.locator('.dc-parts');
    await expect(parts.getByRole('listitem')).toHaveCount(5);
    await expect(parts.getByRole('listitem').filter({ hasText: 'Dependencies' })).toContainText('Working');
    await expect(parts.getByRole('listitem').filter({ hasText: 'Test suites' })).toContainText('Errored');
    await expect(page.getByRole('region', { name: 'Not yet certain', ...exact }).or(page.getByRole('heading', { name: /Not yet certain/ }))).toBeVisible();
    await expect(page.getByRole('button', { name: 'Choose products', ...exact })).toHaveCount(0);
    await expect(page.locator('.tabrow .ic-steps')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Widgets', ...exact })).toHaveCount(0);
    const review = page.getByRole('button', { name: 'Review deliverables', ...exact });
    await expect(review).toBeDisabled();
    await expect(review).toHaveAccessibleDescription('Scan in progress.');
    await review.hover();
    await expect(page.getByRole('tooltip')).toHaveText('Scan in progress.');
    await page.mouse.move(0, 0);
    await review.focus();
    await expect(review).toBeFocused();
    await expect(page.getByRole('tooltip')).toHaveText('Scan in progress.');
    await review.press('Enter');
    await expect(page).toHaveURL(/#\/p\/importbilling\/center/);
    await review.blur();
    await expect(page.locator('.dc-map [data-card]')).toHaveCount(5);
    // A products question opens no step while the other scouts still read. The center stays on Discover.
    studio.server.save(RequestService.method.watchRequests, productsQuestion('importbilling', billingProducts));
    await expect(step(page, 'Discover')).toHaveAttribute('aria-current', 'step');
    await expect(page.locator('.dc-count b')).toHaveText(['2', '2', '–']);
    await expect(page.locator('.dc-product .dc-tag')).toHaveText(['Certain', 'Certain']);
    for (const later of ['Products', 'Extras', 'Import']) await expect(step(page, later)).toBeDisabled();
    if (wizard.info().project.name === 'desktop') await checkImportLayout(page, wizard.info(), 'discover');
    await parts.getByRole('link', { name: 'Products', ...exact }).click();
    await expect(page).toHaveURL(/conversation\/importbilling-s1/);
    await expect(page.getByText('Explorer 1', exact).first()).toBeVisible();
  });

  wizard('a finished discovery offers Choose products and reaches the Products step', async ({ page, studio }) => {
    await open(page, studio, '/p/importatlas/center', 'atlas-docs');
    await expect(step(page, 'Products')).toHaveAttribute('aria-current', 'step');
    await expect(step(page, 'Extras')).toBeDisabled();
    await expect(page.locator('.tree-row.project[aria-current="page"] .state')).toHaveText('Choosing products');
    await expect(page.getByRole('heading', { name: 'Which products should Studio import?' })).toBeVisible();
    await expect(page.locator('.icp-left')).toContainText('docs/archive belongs to no product and stays out.');
    // Discover stays open as a completed step.
    await step(page, 'Discover').click();
    await expect(page).toHaveURL(/#\/p\/importatlas\/center\/discover/);
    await expect(page.getByRole('heading', { name: 'atlas-docs is mapped', ...exact })).toBeVisible();
    const review = page.getByRole('button', { name: 'Review deliverables', ...exact });
    await expect(review).toBeDisabled();
    await expect(review).toHaveAccessibleDescription('Deliverables not ready.');
    await expect(page.locator('.dc-next .primary')).toHaveText('Choose products');
    await shoot(page, 'discover-done');
    await page.getByRole('button', { name: 'Choose products', ...exact }).click();
    await expect(page).toHaveURL(/#\/p\/importatlas\/center\/products/);
  });

  wizard('an inaccessible step is replaced with the reached step', async ({ page, studio }) => {
    await open(page, studio, '/p/importlgtm/center', 'lgtm');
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
