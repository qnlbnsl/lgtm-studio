// Blueprints (parity work of 2026-12-18, after Floorplan): a map that the agent plans from a specification before the
// code exists. A blueprint starts only when a person presses the button of its form. It is kept apart from the scanned
// map: the scanned map stays the default view, and the blueprint shows dashed cards with a Planned badge. A design review
// of the shown version starts only from its own form, and its findings mark the planned cards until a new version.
//
// The website is the real build, and the server is the sample workspace of the mock server (see
// support/architecture-site.ts). A job stands still until the check moves it with `site.control.advance()`.
import { ArchitectureJobState as JobState } from '@lgtm/api/architecture';
import { expect, type Page } from '@playwright/test';
import { architectureSample as sample, architectureTest as test, shot } from './support/architecture-site';

const exact = { exact: true };
const arch = (page: Page) => page.locator('section.arch');
const form = (page: Page, name = 'Plan a blueprint') => page.getByRole('form', { name, ...exact });
const planned = (page: Page) => page.locator('.archb-card.planned');
const strip = (page: Page) => page.getByRole('group', { name: 'Blueprint', ...exact });
const SPECIFICATION = '# Corner bakery\nSells bread online.\n\n## Shop website\n## Order service\n## Order records\n';

/** Fills the form with pasted text and presses its button. The one online checkout is chosen already. */
async function planFrom(page: Page, specification: string) {
  await form(page).getByLabel('Specification', exact).fill(specification);
  await expect(form(page).getByRole('radio', { name: /^main · main/ })).toBeChecked();
  await expect(form(page).getByRole('combobox', { name: 'Account' })).toHaveValue(sample.account.signInId);
  await form(page).getByRole('button', { name: 'Plan the blueprint', ...exact }).click();
}

test('a blueprint starts only from its form, and its board shows dashed planned cards that can be changed and undone', async ({ page, site, context }, info) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  const repository = sample.fresh.id;
  await page.goto(site.page(repository));
  await expect(arch(page)).toHaveAttribute('data-phase', 'start');
  // Opening the form starts nothing.
  await page.getByRole('button', { name: 'Plan a blueprint', ...exact }).click();
  await expect(form(page)).toBeVisible();
  await expect(form(page).getByRole('button', { name: 'Plan the blueprint', ...exact })).toBeDisabled();
  await page.waitForTimeout(300);
  expect(site.control.jobs()).toEqual([]);

  await planFrom(page, SPECIFICATION);
  await expect(page.getByRole('region', { name: 'Planning the blueprint', ...exact })).toBeVisible();
  expect(site.control.jobs()).toHaveLength(1);
  expect(site.control.jobs()[0]).toMatchObject({ repositoryId: repository, blueprint: true, harness: sample.account.harness, signInId: sample.account.signInId });
  expect(site.calls().filter((method) => method === 'StartArchitectureBlueprint')).toHaveLength(1);
  expect(site.calls()).not.toContain('StartArchitectureAnalysis');

  site.control.advance(10);
  await expect(planned(page)).toHaveCount(3);
  await expect(page.locator('.arch-head h2')).toHaveText('Corner bakery');
  await expect(page.locator('.arch-head')).toContainText('Planned');
  for (const label of ['Shop website', 'Order service', 'Order records']) {
    const card = planned(page).filter({ hasText: label });
    await expect(card).toContainText('Planned');
    await expect(card).toHaveCSS('border-top-style', 'dashed');
  }
  await expect(strip(page)).toContainText('Version 1');
  await expect(strip(page).getByRole('button', { name: 'Undo', ...exact })).toHaveCount(0);
  // A blueprint has no code to ask about, so the page offers no question.
  await expect(page.getByRole('form', { name: 'Ask the Architecture agent', ...exact })).toHaveCount(0);
  await shot(page, info, 'blueprint');

  // Build this copies a request that names the part and what it is planned to do. It starts no task and no team.
  await planned(page).filter({ hasText: 'Order service' }).locator('.archb-card-main').click();
  const panel = page.getByRole('complementary', { name: /Order service/ });
  await expect(panel).toContainText('Planned');
  await expect(panel.getByRole('button', { name: 'Ask', ...exact })).toHaveCount(0);
  await panel.getByRole('button', { name: 'Copy build request', ...exact }).click();
  await expect(panel.getByRole('button', { name: 'Build request copied', ...exact })).toBeVisible();
  const request = await page.evaluate(() => navigator.clipboard.readText());
  expect(request).toContain('Build the planned part "Order service" of Corner bakery.');
  expect(request).toContain('Will be responsible for order service.');
  expect(site.control.jobs()).toHaveLength(1);

  // A change plans a new version. Undo returns to the version before.
  await strip(page).getByRole('button', { name: 'Change', ...exact }).click();
  const change = form(page, 'Change the blueprint');
  await change.getByLabel('Change', exact).fill('Add a card payments part.');
  await change.getByRole('button', { name: 'Plan the change', ...exact }).click();
  await expect(page.getByText('Planning the blueprint.', exact)).toBeVisible();
  expect(site.control.jobs()).toHaveLength(2);
  site.control.advance(10);
  await expect(planned(page)).toHaveCount(4);
  await expect(strip(page)).toContainText('Version 2');
  await expect(strip(page)).toContainText('Add a card payments part.');
  await strip(page).getByRole('button', { name: 'Undo', ...exact }).click();
  await expect(strip(page)).toContainText('Version 1');
  await expect(planned(page)).toHaveCount(3);
  expect(site.control.jobs().every((job) => job.blueprint && job.state === JobState.SUCCEEDED)).toBe(true);
});

test('beside a scanned map the blueprint is planned apart, and the scanned map stays the default view', async ({ page, site }) => {
  const repository = sample.saved.id;
  await page.goto(site.page(repository));
  await expect(arch(page)).toHaveAttribute('data-phase', 'graph');
  await expect(page.locator('.archb-card').first()).toBeVisible();
  await expect(planned(page)).toHaveCount(0);

  await page.getByRole('button', { name: 'Plan a blueprint', ...exact }).click();
  await planFrom(page, SPECIFICATION);
  await expect(page.getByText('Planning the blueprint.', exact)).toBeVisible();
  expect(site.control.jobs()).toHaveLength(1);
  site.control.advance(10);
  // The scanned map is still shown, with no planned card, and the toolbar now offers the blueprint.
  await expect(page.getByRole('button', { name: 'Blueprint', ...exact })).toBeVisible();
  await expect(page.locator('.arch-head h2')).toHaveText('Dockside');
  await expect(planned(page)).toHaveCount(0);
  await expect(page.getByRole('form', { name: 'Ask the Architecture agent', ...exact })).toBeVisible();

  await page.getByRole('button', { name: 'Blueprint', ...exact }).click();
  await expect(page).toHaveURL(/[?&]plan=1/);
  await expect(planned(page)).toHaveCount(3);
  await expect(page.locator('.arch-head h2')).toHaveText('Corner bakery');
  // A reload keeps the blueprint view.
  await page.reload();
  await expect(planned(page)).toHaveCount(3);

  await page.getByRole('button', { name: 'Code map', ...exact }).click();
  await expect(page).not.toHaveURL(/[?&]plan=1/);
  await expect(page.locator('.arch-head h2')).toHaveText('Dockside');
  await expect(planned(page)).toHaveCount(0);
  expect(site.calls()).not.toContain('StartArchitectureAnalysis');
});

test('a design review answers on the blueprint with findings on the planned cards, and turns stale with a new version', async ({ page, site, context }, info) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  const repository = sample.fresh.id;
  await page.goto(site.page(repository));
  await page.getByRole('button', { name: 'Plan a blueprint', ...exact }).click();
  // Card payments is a planned part inside the order service.
  await planFrom(page, '# Corner bakery\nSells bread online.\n\n## Shop website\n## Order service\n### Card payments\n## Order records\n');
  await expect(page.getByRole('region', { name: 'Planning the blueprint', ...exact })).toBeVisible();
  site.control.advance(10);
  await expect(planned(page)).toHaveCount(3);
  await expect(page.getByRole('group', { name: 'Design review', ...exact })).toHaveCount(0);

  // Opening the form starts nothing. The review names the shown version and runs as the one job of the repository.
  await strip(page).getByRole('button', { name: 'Review', ...exact }).click();
  const asked = form(page, 'Review the blueprint');
  await expect(asked).toBeVisible();
  await expect(asked.getByRole('textbox')).toHaveCount(0);
  await page.waitForTimeout(300);
  expect(site.control.jobs()).toHaveLength(1);
  await expect(asked.getByRole('radio', { name: /^main · main/ })).toBeChecked();
  await asked.getByRole('button', { name: 'Review the blueprint', ...exact }).click();
  await expect(page.getByText('Reviewing the blueprint.', exact)).toBeVisible();
  expect(site.control.jobs()).toHaveLength(2);
  expect(site.control.jobs()[1]).toMatchObject({ repositoryId: repository, review: true, blueprint: true, harness: sample.account.harness });
  expect(site.calls().filter((method) => method === 'StartArchitectureReview')).toHaveLength(1);
  expect(site.calls()).not.toContain('StartArchitectureAnalysis');
  // While the review runs, the strip offers no second review and no change.
  await expect(strip(page).getByRole('button', { name: 'Review', ...exact })).toBeDisabled();
  await expect(strip(page).getByRole('button', { name: 'Change', ...exact })).toBeDisabled();

  site.control.advance(10);
  const review = page.getByRole('group', { name: 'Design review', ...exact });
  await expect(review).toContainText('Design review of version 1');
  await expect(review).toContainText('4 findings');
  // The findings mark the planned cards that they name. A risky dependency marks both of its parts, and the open question
  // about Card payments marks the order service that holds it.
  const flag = (label: string) => planned(page).filter({ hasText: label }).locator('.archb-card-flag.review');
  await expect(flag('Shop website')).toHaveText('2');
  await expect(flag('Order service')).toHaveText('2');
  await expect(flag('Order records')).toHaveText('1');
  await shot(page, info, 'blueprint-review');

  // The detail panel of a part lists the findings about it.
  await planned(page).filter({ hasText: 'Order records' }).locator('.archb-card-main').click();
  const part = page.getByRole('complementary', { name: /Order records/ });
  await expect(part.getByRole('list', { name: 'Design review', ...exact })).toContainText('Missing part');
  await expect(part).toContainText('No notices to the person');
  // A finding of the review opens the part that it names.
  await review.locator('summary').click();
  await expect(review.getByRole('list', { name: 'Findings', ...exact })).toContainText('Risky dependency');
  await review.getByRole('button', { name: 'Order service', ...exact }).click();
  const service = page.getByRole('complementary', { name: /Order service/ });
  await expect(service).toBeVisible();
  // The card of the order service leads to the open question about the part inside it.
  const onService = service.getByRole('list', { name: 'Design review', ...exact });
  await expect(onService).toContainText('Open question');
  await expect(onService).toContainText('What card payments accepts');
  await expect(onService.getByRole('button', { name: 'Card payments', ...exact })).toBeVisible();

  // The build request names the part, its planned dependencies, the part inside it, the review's findings about them,
  // and the check of the prerequisites. It holds nothing of the findings about other parts.
  await service.getByRole('button', { name: 'Copy build request', ...exact }).click();
  await expect(service.getByRole('button', { name: 'Build request copied', ...exact })).toBeVisible();
  const request = await page.evaluate(() => navigator.clipboard.readText());
  expect(request).toContain('Build the planned part "Order service" of Corner bakery.');
  expect(request).toContain('Planned dependencies:');
  expect(request).toMatch(/It is planned to use:\n- Order records: /);
  expect(request).toMatch(/It is planned to be used by:\n- Shop website: /);
  expect(request).toMatch(/Planned parts inside it:\n- Card payments: Will be responsible for card payments\./);
  expect(request).toContain('design review of version 1 about this part or a part inside it:');
  expect(request).toContain('Risky dependency (Shop website → Order service): One path for every request.');
  expect(request).toContain('Open question (Card payments): What card payments accepts.');
  expect(request).toContain('Before you start, check that the planned parts it uses exist and work');
  expect(request).not.toContain('does too much');
  expect(request).not.toContain('No notices to the person');
  expect(request).not.toContain('stale');
  expect(request.length).toBeLessThan(4000);
  expect(site.control.jobs()).toHaveLength(2);

  // A new version makes the review stale. It stays readable, says which version it read, and marks no card.
  await strip(page).getByRole('button', { name: 'Change', ...exact }).click();
  const change = form(page, 'Change the blueprint');
  await change.getByLabel('Change', exact).fill('Add a delivery tracker.');
  await change.getByRole('button', { name: 'Plan the change', ...exact }).click();
  await expect(page.getByText('Planning the blueprint.', exact)).toBeVisible();
  site.control.advance(10);
  await expect(strip(page)).toContainText('Version 2');
  await expect(review).toContainText('This review read version 1. The blueprint is now version 2.');
  await expect(page.locator('.archb-card-flag.review')).toHaveCount(0);
  // The build request of the open part still carries the findings of the older review, marked as stale.
  const changed = page.getByRole('complementary', { name: /Order service/ });
  await changed.getByRole('button', { name: 'Copy build request', ...exact }).click();
  await expect(changed.getByRole('button', { name: 'Build request copied', ...exact })).toBeVisible();
  const stale = await page.evaluate(() => navigator.clipboard.readText());
  expect(stale).toContain('design review of version 1, which is stale because the blueprint is now version 2:');
  expect(stale).toContain('One path for every request');
  // Undo back to the reviewed version makes the review current again.
  await strip(page).getByRole('button', { name: 'Undo', ...exact }).click();
  await expect(strip(page)).toContainText('Version 1');
  await expect(review).not.toContainText('The blueprint is now version');
  await expect(flag('Shop website')).toHaveText('2');
  expect(site.control.jobs().every((job) => job.state === JobState.SUCCEEDED)).toBe(true);
});
