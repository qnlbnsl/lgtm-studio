// The Extras step of the Import center: one choice of timing for each component and kind of extra, then Save.
import { ImportPart, type ArchitectureComponent } from '@lgtm/api/checkouts';
import { ImportStatus, ProjectService } from '@lgtm/api/projects';
import { RunnerService } from '@lgtm/api/runners';
import { RequestService } from '@lgtm/api/requests';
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

/** One row of the Import summary: the numbers for Now, As you go and Skip. */
const row = (page: Page, name: string) => page.getByRole('table', { name: 'Import summary', ...exact })
  .getByRole('row').filter({ has: page.getByRole('rowheader', { name, ...exact }) }).getByRole('cell');
const foot = (page: Page) => page.locator('.ex-foot');
const shots = process.env.LGTM_IMPORT_SCREENSHOTS;
const shoot = async (page: Page, name: string) => { if (shots) await page.screenshot({ path: `${shots}/extras-${name}.png`, animations: 'disabled' }); };

async function expectImport(page: Page) {
  await expect(page.locator('.ic-steps').getByRole('button', { name: /Import$/ })).toHaveAttribute('aria-current', 'step');
  await expect(page).toHaveURL(/#\/p\/importlgtm\/center\/import$/);
}

test.describe('Extras step', () => {
  test.beforeEach(({}, info) => { test.skip(info.project.name !== 'desktop', 'The Import center is designed for the laptop only.'); });

  test('the machine for new agents sets the choices before and after saving Extras', async ({ page, studio }) => {
    const id = 'importlgtm';
    studio.server.change(RunnerService.method.watchRunners, 'studio', { resourceUsage: 'low' });
    studio.server.change(RunnerService.method.watchRunners, 'buildbox', { resourceUsage: 'high' });
    studio.server.change(ProjectService.method.watchProjects, id, { importStatus: ImportStatus.IN_PROGRESS, settings: { newAgentsRunnerId: 'buildbox' } });
    await openExtras(page, studio);
    const level = page.getByRole('combobox', { name: 'Resource usage for this import', ...exact });
    await expect(level.locator('option')).toHaveText(['Use machine (High)', 'Low', 'Balanced']);
    await level.selectOption('balanced');
    await page.getByRole('button', { name: 'Save and start import', ...exact }).click();
    await expectImport(page);
    await expect(level).toHaveValue('balanced');
    await level.selectOption('low');
    await expect.poll(() => studio.server.callsOf(RunnerService.method.setResourceUsage).length).toBe(1);
    expect(studio.server.callsOf(RunnerService.method.setResourceUsage)[0].request).toMatchObject({ id: 'buildbox', projectId: id, level: 'low' });
  });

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
      await expect(row(page, 'Extras')).toHaveText(['6', '0', '0']);
      await chooseMix(page);
      await expect(row(page, 'Extras')).toHaveText(['3', '1', '2']);
      await checkImportLayout(page, test.info(), 'extras');
      await expect(grid).toContainText('No screens');
      await expect(grid.getByRole('radio')).toHaveCount(18);
      await expect(grid.locator('input:checked')).toHaveCount(6);
      await expect(grid.getByRole('radio', { name: 'Now for Tests of apps/web', ...exact })).toBeChecked();
      await expect(grid.getByRole('radio', { name: 'As you go for User interface of apps/web', ...exact })).toBeChecked();
      await expect(grid.getByRole('radio', { name: 'Skip for Tests of packages/ui', ...exact })).toBeChecked();
      await expect(grid.locator('.ex-time')).toHaveCount(6);
      await expect(page.locator('.ex')).not.toContainText(/token|allowance|remaining|%/i, { useInnerText: true });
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
        await expect(row(page, 'Extras')).toHaveText(skip ? ['0', '0', '6'] : ['0', '6', '0']);
        await expect(foot(page)).not.toContainText('Estimated time');
        await shoot(page, skip ? 'nothing-skip' : 'nothing-as-you-go');
        await page.getByRole('button', { name: 'Save and start import', ...exact }).click();
        await expectImport(page);
        const left = page.locator('[data-group="left"] li');
        await expect(left).toHaveCount(6);
        await expect(left.filter({ hasText: skip ? 'Skipped.' : 'Included as work reaches it.' })).toHaveCount(6);
    });
  }

  for (const scheme of ['light', 'dark'] as const) {
    test(`the import budget follows choices through progress and pause in ${scheme} mode`, async ({ page, studio }) => {
      await page.emulateMedia({ colorScheme: scheme });
      await page.setViewportSize({ width: 1440, height: 900 });
      await openExtras(page, studio);
      await expect(page.locator('html')).toHaveAttribute('data-theme', scheme);
      await expect(row(page, 'Extras')).toHaveText(['6', '0', '0']);
      await expect(row(page, 'Screens')).toHaveText([/^[1-9]\d*$/, '0', '0']);
      await expect(row(page, 'Tests')).toHaveText([/^[\d,]+$/, '0', '0']);
      // The complexity of a selection has left the page. The one of a single extra stays in its details.
      await expect(foot(page).locator('.ex-cx')).toHaveCount(0);
      await expect(page.locator('.ex-side-body .ex-cx')).toHaveCount(1);
      await expect(page.locator('.ex-main')).not.toContainText('What drives it');
      const projects = ProjectService.method.watchProjects;
      const projectId = 'importlgtm';
      studio.server.change(projects, projectId, { importStatus: ImportStatus.IN_PROGRESS });
      const level = page.getByRole('combobox', { name: 'Resource usage for this import', ...exact });
      await expect(level.locator('option')).toHaveText(['Use machine (Balanced)', 'Low']);
      await shoot(page, `all-${scheme}`);
      await level.selectOption('low');
      expect(studio.server.callsOf(RunnerService.method.setResourceUsage)).toHaveLength(0);
      await expect(level).toHaveValue('low');
      await chooseMix(page);
      await expect(row(page, 'Extras')).toHaveText(['3', '1', '2']);
      await expect(row(page, 'Screens').nth(1)).toHaveText(/^[1-9]/);
      await shoot(page, `mixed-${scheme}`);
      await page.getByRole('button', { name: 'Save and start import', ...exact }).click();
      await expectImport(page);
      expect(studio.server.callsOf(RequestService.method.finishImportExtras).at(-1)!.request).toMatchObject({ extras: { resourceUsage: 'low' } });
      await expect(level).toHaveValue('low');
      studio.server.change(projects, projectId, { pause: { agents: 2 } });
      await expect(page.locator('.ic-status')).toContainText(/paused/i);
      await level.selectOption('');
      await expect.poll(() => studio.server.callsOf(RunnerService.method.setResourceUsage).length).toBe(1);
      expect(studio.server.callsOf(RunnerService.method.setResourceUsage)[0].request).toMatchObject({ id: 'studio', level: '', projectId });
      await page.locator('.ic-steps').getByRole('button', { name: /Extras/ }).click();
      await expect(level).toHaveValue('');
      await shoot(page, `saved-${scheme}`);
    });
  }

  test('a partial count is a lower bound, and a part that is not offered has no row', async ({ page, studio }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const components = [{ name: 'apps/web', tests: 1240, testsPartial: true, screens: 53 }, { name: 'packages/ui', tests: 0, hasInterfaceComponents: true }] as ArchitectureComponent[];
    let allowedParts = [ImportPart.TESTS, ImportPart.INTERFACE];
    studio.server.answer(RequestService.method.getImportExtrasInventory, () => ({
      inventory: { components }, componentPaths: components.map((c) => c.name), allowedParts,
    }));
    await openExtras(page, studio);
    await expect(row(page, 'Tests')).toHaveText(['≥ 1,240', '0', '0']);
    await expect(foot(page).getByTitle('At least 1240 tests')).toBeVisible();
    // Nobody counted the screens.
    await expect(row(page, 'Screens').first()).toHaveText('—');
    await expect(foot(page)).toContainText('A time estimate is unavailable.');
    await expect(foot(page).getByRole('combobox', { name: 'Resource usage for this import' })).toHaveValue('');
    const info = foot(page).getByRole('button', { name: 'About resource usage' });
    await info.focus();
    await expect(page.getByRole('tooltip')).toBeInViewport({ ratio: 1 });
    await info.press('Escape');
    await shoot(page, 'partial');
    allowedParts = [ImportPart.INTERFACE];
    await page.reload();
    await expect(row(page, 'Extras')).toHaveText(['2', '0', '0']);
    await expect(row(page, 'Tests')).toHaveCount(0);
    await shoot(page, 'interface-only');
  });
});
