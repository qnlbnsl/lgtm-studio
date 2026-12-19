// Several repositories viewed together: a person chooses another repository on the Architecture page, sees the saved
// graph of each one as its own group, and sees the inferred link where a request of one meets an endpoint of the other.
//
// The website is the real build, and the server is the sample workspace of the mock server (see
// support/architecture-site.ts). `dockside` and `notices` hold saved graphs from the start, and approval in Dockside
// sends POST /notices, which only the Notices service answers. `fieldnotes` has no graph.
import { expect, type Page } from '@playwright/test';
import { architectureSample as sample, architectureTest as test, shot } from './support/architecture-site';

const exact = { exact: true };
const arch = (page: Page) => page.locator('section.arch');
const group = (page: Page, name: string) => page.getByRole('region', { name, ...exact });

test('a person views two repositories together, and the request of one is linked to the endpoint of the other', async ({ page, site }, info) => {
  await page.goto(site.page(sample.saved.id));
  await expect(page.locator('.archb-card[data-id="a:web"]')).toBeVisible();
  // Nothing is combined by default.
  expect(site.calls()).not.toContain('GetArchitectureSystem');

  await page.locator('.archb-tools').getByRole('button', { name: 'View with…', ...exact }).click();
  await page.getByRole('menuitemradio', { name: sample.notices.name }).click();

  // Both repositories are shown, each with its own system view.
  const dockside = group(page, sample.saved.name), notices = group(page, sample.notices.name);
  await expect(dockside.getByRole('button', { name: /^Website/ })).toBeVisible();
  await expect(dockside.getByRole('button', { name: /^Server/ })).toBeVisible();
  await expect(notices.getByRole('button', { name: /^Notice requests/ })).toBeVisible();
  await expect(notices.getByRole('button', { name: /^Mail sender/ })).toBeVisible();
  expect(new URL('http://page' + new URL(page.url()).hash.slice(1)).searchParams.get('with')).toBe(sample.notices.id);

  // The link between them is visible, names both ends and is inferred.
  const links = page.getByRole('region', { name: 'Between repositories', ...exact });
  const link = links.getByRole('listitem');
  await expect(link).toHaveCount(1);
  await expect(link).toContainText(`${sample.saved.name} · Server`);
  await expect(link).toContainText(`${sample.notices.name} · Notice requests`);
  await expect(link).toContainText('POST /notices');
  await expect(link).toContainText('Inferred');
  await expect(dockside.getByRole('button', { name: /^Server/ })).toHaveAttribute('data-linked', '');
  await expect(notices.getByRole('button', { name: /^Notice requests/ })).toHaveAttribute('data-linked', '');
  await shot(page, info, 'architecture-system');

  // A third repository without a graph is named as missing, and nothing is analysed for it.
  await arch(page).getByRole('button', { name: 'View with…', ...exact }).click();
  await page.getByRole('menuitemradio', { name: sample.small.name }).click();
  await expect(group(page, sample.small.name)).toContainText('No saved graph');
  expect(site.control.jobs()).toHaveLength(0);
  expect(site.calls()).not.toContain('StartArchitectureAnalysis');

  // Back to Dockside alone, its own board is as before: the request stays unanswered inside Dockside.
  await arch(page).getByRole('button', { name: `Show ${sample.saved.name} alone`, ...exact }).click();
  await expect(page.locator('.archb-card[data-id="a:web"]')).toBeVisible();
  await expect(page.locator('.archb-card[data-id="a:api"]')).toHaveCount(0);

  // A card of the combined view opens the board of its own repository.
  await page.goto(site.page(sample.saved.id, `with=${sample.notices.id}`));
  await group(page, sample.notices.name).getByRole('button', { name: /^Notice requests/ }).click();
  await expect(page).toHaveURL(new RegExp(`/r/${sample.notices.id}/design/architecture\\?at=a%3Aapi`));
  await expect(page.locator('.archb-crumbs, nav').getByText('Notice requests').first()).toBeVisible();
});
