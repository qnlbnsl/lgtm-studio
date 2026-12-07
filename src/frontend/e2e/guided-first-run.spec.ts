// The guided first run of 2026-12-07 (docs/specs/2026-12-07-guided-onboarding-design.md) on the sample, which
// answers folder scans, the folder tree and a GitHub sign-in in the page. Each case runs at the desk and on a phone.
//
// - The welcome shows before the connection screen, and "Pro, Team or Enterprise" is not offered yet.
// - Welcome, Agents, Repositories and Done, and the first project from Done.
// - Folders: the Studio folder is scanned, Select all and Select none, and a folder without repositories.
// - GitHub: the device sign-in until it is signed in, a repository already on the machine, and a pick.
// - Git link: the folder name follows the link until it is edited, a clash blocks the add, and another folder is hinted.
import { expect, type Page } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };

const guidedTest = test.extend<{ web: string }>({
  web: async ({ website }, use) => {
    const served = await serveWebsite(website);
    try { await use(served.origin); } finally { await served.stop(); }
  },
});

/** Opens setup on the sample, past the welcome, at the repository step. */
async function repositories(page: Page, web: string) {
  await page.goto(web + '/#/setup');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
}
const row = (page: Page, name: string | RegExp) => page.getByRole('checkbox', { name });
const primary = (page: Page) => page.getByRole('button', { name: /^Add (\d+ )?repositor/ });

guidedTest('the welcome shows before the connection screen and offers no hosted plan yet', async ({ page, web }) => {
  await page.goto(web + '/#/home');
  await expect(page.getByRole('heading', { name: 'How do you want to use Studio?', ...exact })).toBeVisible();
  const plans = page.getByRole('region', { name: 'Pro, Team or Enterprise', ...exact });
  await expect(plans.getByRole('button', { name: 'Coming soon', ...exact })).toBeDisabled();
  await expect(page.getByRole('region', { name: 'Personal', ...exact }).getByText('Free', exact)).toBeVisible();
  await page.getByRole('region', { name: 'Studio server', ...exact }).getByRole('button', { name: 'Connect', ...exact }).click();
  await expect(page.getByLabel('Server address', exact)).toBeVisible();
  // The tab remembers the choice, so a reload opens the connection screen at once.
  await page.reload();
  await expect(page.getByLabel('Server address', exact)).toBeVisible();
});

guidedTest('the sample walks from the welcome to Done and the first project', async ({ page, web }, info) => {
  await page.goto(web + '/#/setup');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  // Back opens the welcome as the step before Agents, and Personal starts the agent step again.
  await page.getByRole('button', { name: 'Back', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'How do you want to use Studio?', ...exact })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Coming soon', ...exact })).toBeDisabled();
  await page.getByRole('button', { name: 'Start', ...exact }).click();

  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  if (info.project.name === 'desktop') {
    const steps = page.getByRole('list', { name: 'Setup steps', ...exact });
    await expect(steps.getByRole('listitem')).toHaveText(['1Agents', '2Repositories', '3Done']);
    await expect(steps.getByRole('listitem').first()).toHaveAttribute('aria-current', 'step');
  } else {
    await expect(page.getByText('Step 1 of 3 · Agents', exact)).toBeVisible();
  }
  await page.getByRole('button', { name: 'Sign in', ...exact }).first().click();
  await expect(page.getByText(/Signed in/).first()).toBeVisible({ timeout: 5000 });
  await page.getByRole('button', { name: 'Continue', ...exact }).click();

  await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
  await expect(row(page, /^atlas-web/)).toHaveAttribute('aria-checked', 'true');
  await page.getByRole('tab', { name: 'Git link', ...exact }).click();
  await page.getByRole('textbox', { name: 'Repository link', ...exact }).fill('https://github.com/acme/infra.git');
  await expect(primary(page)).toHaveText('Add 3 repositories');
  await primary(page).click();

  await expect(page.getByRole('heading', { name: '3 repositories added', ...exact })).toBeVisible({ timeout: 5000 });
  const done = page.getByRole('list', { name: 'Repositories', ...exact });
  await expect(done.getByRole('listitem')).toHaveCount(3);
  await expect(done.getByRole('listitem').filter({ hasText: 'atlas-web' })).toContainText('Added');
  await expect(done.getByRole('listitem').filter({ hasText: 'infra' })).toContainText('~/projects/infra');
  await expect(done.getByRole('listitem').filter({ hasText: 'infra' })).toContainText('Cloned');
  await expect(page.getByText('On Workstation', exact)).toBeVisible();

  await page.getByRole('button', { name: 'Start your first project', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Start the first project', ...exact })).toBeVisible();
  await expect(page.getByLabel('Repository', exact)).toHaveValue('folder:/home/maya/projects/atlas-web');
  await page.getByLabel('Goal', exact).fill('Ship the onboarding.');
  await page.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\//);
});

guidedTest('Folders scans the Studio folder, selects all or none, and refuses a folder without repositories', async ({ page, web }) => {
  await repositories(page, web);
  await expect(page.getByText('In ~/projects', exact)).toBeVisible();
  await expect(row(page, /^atlas-web/)).toHaveAttribute('aria-checked', 'true');
  await expect(row(page, /^checkout-api/)).toHaveAttribute('aria-checked', 'true');
  // A repository that Studio already has stays unselected and cannot be picked.
  const added = row(page, /^lgtm-studio/);
  await expect(added).toHaveAttribute('aria-disabled', 'true');
  await expect(added).toHaveAttribute('aria-checked', 'false');
  await expect(added).toContainText('~/projects/lgtm-studio · master · clean');
  await expect(primary(page)).toHaveText('Add 2 repositories');

  await page.getByRole('button', { name: 'Select none', ...exact }).click();
  await expect(row(page, /^atlas-web/)).toHaveAttribute('aria-checked', 'false');
  await expect(primary(page)).toHaveText('Add repositories');
  await expect(primary(page)).toBeDisabled();
  await page.getByRole('button', { name: 'Select all', ...exact }).click();
  await expect(row(page, /^checkout-api/)).toHaveAttribute('aria-checked', 'true');
  await added.dispatchEvent('click');
  await expect(added).toHaveAttribute('aria-checked', 'false');
  await row(page, /^atlas-web/).click();
  await expect(primary(page)).toHaveText('Add 1 repository');

  await page.getByRole('button', { name: 'Add folder', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Add folder', ...exact });
  await dialog.getByLabel('Folder on Workstation', exact).fill('~/Documents');
  await dialog.getByRole('button', { name: 'Add', ...exact }).click();
  await expect(dialog.getByRole('alert')).toHaveText('No .git folder in ~/Documents or the 3 levels below.');
  await dialog.getByLabel('Folder on Workstation', exact).fill('~/nowhere');
  await dialog.getByRole('button', { name: 'Add', ...exact }).click();
  await expect(dialog.getByRole('alert')).toHaveText('~/nowhere is not a folder on Workstation.');
  await dialog.getByLabel('Folder on Workstation', exact).fill('~/code');
  await dialog.getByRole('button', { name: 'Add', ...exact }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText('In ~/code', exact)).toBeVisible();
  await expect(row(page, /^acme-portal/)).toContainText('~/code/clients/acme-portal');
  await expect(row(page, /^mobile-app/)).toHaveAttribute('aria-checked', 'true');
  await expect(primary(page)).toHaveText('Add 4 repositories');
});

guidedTest('GitHub signs in with a device code and lists the repositories of each account', async ({ page, web }) => {
  await repositories(page, web);
  await page.getByRole('tab', { name: 'GitHub', ...exact }).click();
  await expect(page.getByText('Sign in to GitHub', exact)).toBeVisible();
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
  await expect(page.getByLabel('One-time code', exact)).toHaveText('WDJB-MJHT');
  await expect(page.getByRole('button', { name: 'Copy code and open GitHub', ...exact })).toBeVisible();
  await expect(page.getByText('Waiting for you to approve…', exact)).toBeVisible();

  await expect(page.getByText('Signed in as mayaokafor', exact)).toBeVisible({ timeout: 10_000 });
  await expect(page.getByRole('button', { name: 'Install on GitHub', ...exact })).toBeVisible();
  const here = row(page, /^mayaokafor\/lgtm-studio/);
  await expect(here).toHaveAttribute('aria-disabled', 'true');
  await expect(here).toContainText('In ~/projects');
  await here.dispatchEvent('click');
  await expect(here).toHaveAttribute('aria-checked', 'false');
  await row(page, /^mayaokafor\/dotfiles/).click();
  await expect(row(page, /^mayaokafor\/dotfiles/)).toHaveAttribute('aria-checked', 'true');

  await page.getByRole('radio', { name: 'acme', ...exact }).click();
  await page.getByRole('searchbox', { name: 'Search repositories', ...exact }).fill('infra');
  await expect(page.getByRole('checkbox')).toHaveCount(1);
  await row(page, /^acme\/infra/).click();
  await expect(row(page, /^acme\/infra/)).toContainText('Private');
  // The two GitHub picks join the two repositories that Folders selected.
  await expect(primary(page)).toHaveText('Add 4 repositories');
  await page.getByRole('tab', { name: 'Folders', ...exact }).click();
  await page.getByRole('button', { name: 'Select none', ...exact }).click();
  await expect(primary(page)).toHaveText('Add 2 repositories');
  await primary(page).click();
  const done = page.getByRole('list', { name: 'Repositories', ...exact });
  await expect(done.getByRole('listitem').filter({ hasText: 'dotfiles' })).toContainText('~/projects/dotfiles');
  await expect(page.getByRole('heading', { name: '2 repositories added', ...exact })).toBeVisible({ timeout: 5000 });
});

guidedTest('Git link names the clone after the link until the name is edited, and blocks a clash', async ({ page, web }) => {
  await repositories(page, web);
  await page.getByRole('tab', { name: 'Git link', ...exact }).click();
  const tree = page.getByRole('tree', { name: 'Clone into', ...exact });
  await expect(tree.getByRole('treeitem', { name: /projects/ }).first()).toHaveAttribute('aria-selected', 'true');
  await expect(tree.getByText('atlas-web', exact)).toBeVisible();

  const link = page.getByRole('textbox', { name: 'Repository link', ...exact });
  const name = page.getByRole('textbox', { name: 'Folder name', ...exact });
  await link.fill('https://github.com/acme/billing.git');
  await expect(name).toHaveValue('billing');
  await expect(page.getByText('~/projects/billing', exact)).toBeVisible();

  await name.fill('test-not-repo-name');
  await expect(page.getByText('~/projects/test-not-repo-name', exact)).toBeVisible();
  // An edited name stays when the link changes.
  await link.fill('https://github.com/acme/infra.git');
  await expect(name).toHaveValue('test-not-repo-name');

  await name.fill('atlas-web');
  await expect(page.getByRole('alert')).toHaveText('~/projects already has a folder named atlas-web.');
  await expect(primary(page)).toBeDisabled();
  await name.fill('a/b');
  await expect(page.getByRole('alert')).toHaveText('Use a folder name, not a path. Choose… picks the location.');
  await expect(primary(page)).toBeDisabled();
  await name.fill('');
  await expect(page.getByRole('alert')).toHaveText('Enter a folder name.');
  await expect(primary(page)).toBeDisabled();
  await name.fill('test-not-repo-name');
  await expect(page.getByRole('alert')).toBeHidden();
  await expect(primary(page)).toBeEnabled();

  await expect(page.getByText('Outside your Studio folder.', exact)).toBeHidden();
  await page.getByRole('button', { name: 'Choose…', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Choose a folder', ...exact });
  await dialog.getByLabel('Folder on Workstation', exact).fill('~/code');
  await dialog.getByRole('button', { name: 'Choose', ...exact }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText('~/code/test-not-repo-name', exact)).toBeVisible();
  await expect(page.getByText('Outside your Studio folder.', exact)).toBeVisible();
  await expect(tree.getByText('design-system', exact)).toBeVisible();
  // A clash is checked against the chosen folder.
  await name.fill('mobile-app');
  await expect(page.getByRole('alert')).toHaveText('~/code already has a folder named mobile-app.');
  await tree.getByRole('treeitem', { name: /projects/ }).first().click();
  await expect(page.getByText('Outside your Studio folder.', exact)).toBeHidden();
  await expect(page.getByRole('alert')).toBeHidden();
});

guidedTest('Skip setup and Open Home leave the sample first run for Home', async ({ page, web }) => {
  await repositories(page, web);
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'No repositories added', ...exact })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Start your first project', ...exact })).toBeDisabled();
  await page.getByRole('button', { name: 'Open Home', ...exact }).click();
  await expect(page).toHaveURL(/#\/home/);
});
