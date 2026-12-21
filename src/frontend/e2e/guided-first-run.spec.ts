// The guided first run of 2026-12-07 (docs/specs/2026-12-07-guided-onboarding-design.md) on the sample, which
// answers folder scans, the folder tree and a GitHub sign-in in the page. Each case runs at the desk and on a phone.
//
// - The welcome shows before the connection screen, and "Pro, Team or Enterprise" is not offered yet.
// - Welcome, Agents, Repositories and Done, and repository chat from Done.
// - Folders: the Studio folder is scanned with nothing selected, each folder counts its picks, Select all and Select none,
//   a folder without repositories, and a folder of many repositories with a filter.
// - GitHub: the device sign-in until it is signed in, a repository already on the machine, and a pick.
// - Git link: the folder name follows the link until it is edited, a clash blocks the add, and another folder is hinted.
// - Agents lists the agents found on the machine, then the rest of the ACP registry, then a custom ACP agent.
// - A clone goes ahead without a signed-in agent, on the sample and on a server, and Done says that its agent starts later.
// - On a server, Agents shows what the server reports: each harness with its version or adapter and whether it is ready,
//   the agents that the server cannot run yet as "Coming soon", and no approval card for the computer that hosts it.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentService, HarnessDescriptionFailure } from '@lgtm/api/agents';
import { ClientService, ClientState, type ApproveClientRequest, type ClientSchema } from '@lgtm/api/clients';
import { ConnectionService, GithubAccountKind, GithubMode } from '@lgtm/api/connections';
import { HarnessSettingsService } from '@lgtm/api/harness_settings';
import { ProjectService, RepositorySetupState, CloneFailureReason, type SetUpRepositoryRequest } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { SignInAttemptState, SignInKind, SignInMachineState, SignInService } from '@lgtm/api/signins';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';
import { startSetup } from './support/welcome';

const exact = { exact: true };

async function continueModels(page: Page) {
  await expect(page.getByRole('heading', { name: 'Models for your work', ...exact })).toBeVisible();
  // Legacy fixtures refuse this watch. Let that response settle before its error shifts the footer.
  await expect(page.getByRole('alert').or(page.getByRole('table', { name: 'What runs for each kind of work', ...exact })).first()).toBeVisible();
  await page.getByRole('button', { name: /^(Keep defaults and continue|Continue without changing models)$/ }).first().click();
}

/** Leaves the add-on step without choosing one, so that Done follows. */
async function continueAddons(page: Page) {
  await expect(page.getByRole('heading', { name: 'Choose your add-ons', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Continue', ...exact }).click();
}

const guidedTest = test.extend<{ web: string }>({
  web: async ({ website }, use) => {
    const served = await serveWebsite(website);
    try { await use(served.origin); } finally { await served.stop(); }
  },
});
// The server of the clone without an agent answers over TLS with a certificate of its own.
const networkHost = 'studio.example.test';
guidedTest.use({ ignoreHTTPSErrors: true, launchOptions: { args: [`--host-resolver-rules=MAP ${networkHost} 127.0.0.1`] } });

/** Opens setup on the sample, past the welcome, at the repository step. */
async function repositories(page: Page, web: string) {
  await page.goto(web + '/#/setup');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await continueModels(page);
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

guidedTest('the sample walks from the welcome to Done and a choice of repository', async ({ page, web }, info) => {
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
    await expect(steps.getByRole('listitem')).toHaveText(['1Agents', '2Models', '3Repositories', '4Add-ons', '5Done']);
    await expect(steps.getByRole('listitem').first()).toHaveAttribute('aria-current', 'step');
  } else {
    await expect(page.getByText('Step 1 of 5 · Agents', exact)).toBeVisible();
  }
  const claude = page.getByRole('list', { name: 'Agents', ...exact }).locator('[data-installed]').first();
  await expect(claude).toContainText('Needs sign-in');
  await claude.getByRole('button', { name: 'Sign in', ...exact }).click();
  await expect(claude).toContainText('Ready', { timeout: 5000 });
  await expect(claude.getByRole('button')).toHaveCount(0);
  await page.getByRole('button', { name: 'Continue', ...exact }).click();
  await continueModels(page);

  await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
  await expect(row(page, /^atlas-web/)).toHaveAttribute('aria-checked', 'false');
  await row(page, /^atlas-web/).click();
  await page.getByRole('tab', { name: 'Git link', ...exact }).click();
  await page.getByRole('textbox', { name: 'Repository link', ...exact }).fill('https://github.com/acme/infra.git');
  await expect(primary(page)).toHaveText('Add 2 repositories');
  await primary(page).click();
  await continueAddons(page);

  await expect(page.getByRole('heading', { name: '2 repositories added', ...exact })).toBeVisible({ timeout: 5000 });
  const done = page.getByRole('list', { name: 'Repositories', ...exact });
  await expect(done.getByRole('listitem')).toHaveCount(2);
  await expect(done.getByRole('listitem').filter({ hasText: 'atlas-web' })).toContainText('Added');
  await expect(done.getByRole('listitem').filter({ hasText: 'infra' })).toContainText('~/studio-test/infra');
  await expect(done.getByRole('listitem').filter({ hasText: 'infra' })).toContainText('Cloned');
  await expect(page.getByText('On Workstation', exact)).toBeVisible();

  await expect(done.getByRole('button', { name: 'Talk to atlas-web', ...exact })).toBeVisible();
  await expect(done).toContainText('No agent yet');
  await done.getByRole('button', { name: 'Talk to infra', ...exact }).click();
  await expect(page).toHaveURL(/#\/r\/infra$/);
});

guidedTest('Folders scans the Studio folder with nothing selected, selects all or none, and refuses a folder without repositories', async ({ page, web }) => {
  await repositories(page, web);
  await expect(page.getByText('In ~/studio-test', exact)).toBeVisible();
  // The sample machine's folder holds two linked worktrees, which the scan leaves out.
  await expect(page.getByText('Left out 2 worktrees, because each is a second working tree of a repository.', exact)).toBeVisible();
  // A scanned folder selects nothing, so the person chooses each repository.
  await expect(row(page, /^atlas-web/)).toHaveAttribute('aria-checked', 'false');
  await expect(row(page, /^checkout-api/)).toHaveAttribute('aria-checked', 'false');
  await expect(page.getByText('0 of 2 selected', exact)).toBeVisible();
  await expect(primary(page)).toHaveText('Add repositories');
  await expect(primary(page)).toBeDisabled();
  // A repository that Studio already has stays unselected and cannot be picked.
  const added = row(page, /^lgtm-studio/);
  await expect(added).toHaveAttribute('aria-disabled', 'true');
  await expect(added).toHaveAttribute('aria-checked', 'false');
  await expect(added).toContainText('~/studio-test/lgtm-studio · master · clean');
  // A folder of three repositories shows no filter.
  await expect(page.getByRole('searchbox')).toHaveCount(0);

  await page.getByRole('button', { name: 'Select all', ...exact }).click();
  await expect(row(page, /^checkout-api/)).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByText('2 of 2 selected', exact)).toBeVisible();
  await expect(primary(page)).toHaveText('Add 2 repositories');
  await expect(page.getByRole('button', { name: 'Select all', ...exact })).toBeDisabled();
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
  await dialog.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(dialog.getByRole('button', { name: 'Add this folder', ...exact })).toBeEnabled();
  await dialog.getByRole('button', { name: 'Add this folder', ...exact }).click();
  await expect(dialog.getByRole('alert')).toHaveText('No .git folder in ~/Documents or the 3 levels below.');
  // A folder of worktrees alone says so, and points at the repositories' own folders.
  await dialog.getByLabel('Folder on Workstation', exact).fill('~/worktrees');
  await dialog.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(dialog.getByRole('button', { name: 'Add this folder', ...exact })).toBeEnabled();
  await dialog.getByRole('button', { name: 'Add this folder', ...exact }).click();
  await expect(dialog.getByRole('alert')).toHaveText('~/worktrees holds only 2 worktrees, second working trees of repositories. Add the folders of the repositories themselves.');
  await dialog.getByLabel('Folder on Workstation', exact).fill('~/nowhere');
  await dialog.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(dialog.getByRole('alert')).toHaveText('Nothing exists at ~/nowhere on Workstation.');
  await dialog.getByLabel('Folder on Workstation', exact).fill('~/code');
  await dialog.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(dialog.getByRole('button', { name: 'Add this folder', ...exact })).toBeEnabled();
  await dialog.getByRole('button', { name: 'Add this folder', ...exact }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText('In ~/code', exact)).toBeVisible();
  await expect(row(page, /^acme-portal/)).toContainText('~/code/clients/acme-portal');
  // The new folder selects nothing either, and keeps the pick of the Studio folder.
  await expect(row(page, /^mobile-app/)).toHaveAttribute('aria-checked', 'false');
  await expect(page.getByText('0 of 3 selected', exact)).toBeVisible();
  await expect(primary(page)).toHaveText('Add 1 repository');
});

guidedTest('Folders filters a folder of many repositories and adds the two that were picked', async ({ page, web }) => {
  await repositories(page, web);
  await page.getByRole('button', { name: 'Add folder', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Add folder', ...exact });
  await dialog.getByLabel('Folder on Workstation', exact).fill('~/archive');
  await dialog.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(dialog.getByRole('button', { name: 'Add this folder', ...exact })).toBeEnabled();
  await dialog.getByRole('button', { name: 'Add this folder', ...exact }).click();
  await expect(dialog).toBeHidden();
  const archive = page.getByRole('group', { name: '~/archive', ...exact });
  await expect(archive.getByRole('checkbox')).toHaveCount(12);
  await expect(archive.locator('[aria-checked="true"]')).toHaveCount(0);
  await expect(page.getByText('0 of 12 selected', exact)).toBeVisible();
  await expect(primary(page)).toBeDisabled();

  // The filter narrows the list by name or by path, and says when nothing matches.
  const filter = page.getByRole('searchbox', { name: 'Filter the repositories in ~/archive', ...exact });
  await filter.fill('site');
  await expect(archive.getByRole('checkbox')).toHaveCount(2);
  await filter.fill('~/archive/load');
  await expect(archive.getByRole('checkbox')).toHaveCount(1);
  await filter.fill('nothing-here');
  await expect(page.getByText('No repository matches “nothing-here”.', exact)).toBeVisible();
  // Select all takes only the repositories that the filter shows.
  await filter.fill('site');
  await page.getByRole('button', { name: 'Select all', ...exact }).last().click();
  await expect(page.getByText('2 of 12 selected', exact)).toBeVisible();
  await filter.fill('');
  await expect(archive.getByRole('checkbox')).toHaveCount(12);
  await expect(row(page, /^docs-site/)).toHaveAttribute('aria-checked', 'true');
  await expect(row(page, /^marketing-site/)).toHaveAttribute('aria-checked', 'true');
  await expect(row(page, /^billing-service/)).toHaveAttribute('aria-checked', 'false');
  await expect(primary(page)).toHaveText('Add 2 repositories');
  await primary(page).click();
  await continueAddons(page);

  await expect(page.getByRole('heading', { name: '2 repositories added', ...exact })).toBeVisible({ timeout: 5000 });
  const done = page.getByRole('list', { name: 'Repositories', ...exact });
  await expect(done.getByRole('listitem')).toHaveCount(2);
  await expect(done.getByRole('listitem').filter({ hasText: 'docs-site' })).toContainText('Added');
  await expect(done.getByRole('listitem').filter({ hasText: 'marketing-site' })).toContainText('Added');
});

guidedTest('copies the one-time code before opening GitHub without the Clipboard API', async ({ page, website }) => {
  const site = await serveWebsite(website, networkHost);
  try {
    await repositories(page, site.origin);
    await page.getByRole('tab', { name: 'GitHub', ...exact }).click();
    await page.getByRole('button', { name: 'Sign in', ...exact }).click();
    await expect(page.getByLabel('One-time code', exact)).toHaveText('WDJB-MJHT');
    expect(await page.evaluate(() => typeof navigator.clipboard)).toBe('undefined');
    await page.evaluate(() => {
      document.addEventListener('copy', (event) => {
        const field = event.target as HTMLTextAreaElement;
        document.body.dataset.copied = field.value.slice(field.selectionStart, field.selectionEnd);
      });
      window.open = (url) => {
        document.body.dataset.opened = [document.body.dataset.copied, url].join(' ');
        return null;
      };
    });
    await page.getByRole('button', { name: 'Copy code and open GitHub', ...exact }).click();
    await expect(page.locator('body')).toHaveAttribute('data-opened', 'WDJB-MJHT https://github.com/login/device');
    await expect(page.getByText('GitHub code copied.', exact)).toBeVisible();
    await page.evaluate(() => {
      const target = document.createElement('input');
      target.id = 'paste-test';
      document.body.append(target);
      target.focus();
    });
    await page.keyboard.press(process.platform === 'darwin' ? 'Meta+v' : 'Control+v');
    expect(await page.locator('#paste-test').evaluate((field) => (field as HTMLInputElement).value === 'WDJB-MJHT')).toBe(true);
  } finally { await site.stop(); }
});

guidedTest('a refused copy keeps the GitHub code and a manual link in Studio', async ({ page, web }) => {
  await repositories(page, web);
  await page.getByRole('tab', { name: 'GitHub', ...exact }).click();
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async () => { throw new Error('denied'); } } });
    window.open = () => { document.body.dataset.opened = 'yes'; return null; };
  });
  await page.getByRole('button', { name: 'Copy code and open GitHub', ...exact }).click();
  await expect(page.getByRole('alert')).toContainText('Studio couldn’t copy the code');
  await expect(page.getByLabel('One-time code', exact)).toHaveText('WDJB-MJHT');
  await expect(page.getByRole('link', { name: 'Open GitHub', ...exact })).toHaveAttribute('href', 'https://github.com/login/device');
  await expect(page.locator('body')).not.toHaveAttribute('data-opened', 'yes');
  await expect(page.getByText('GitHub code copied.', exact)).toHaveCount(0);
});

guidedTest('GitHub signs in with a device code and lists the repositories of each account', async ({ page, web }) => {
  await repositories(page, web);
  await page.getByRole('tab', { name: 'GitHub', ...exact }).click();
  await expect(page.getByText('Sign in to GitHub', exact)).toBeVisible();
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
  await expect(page.getByLabel('One-time code', exact)).toHaveText('WDJB-MJHT');
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', { value: {
      writeText: async (text: string) => {
        await new Promise((resolve) => setTimeout(resolve, 25));
        document.body.dataset.copied = text;
      },
    } });
    window.open = () => { document.body.dataset.opened = document.body.dataset.copied ?? ''; return null; };
  });
  await page.getByRole('button', { name: 'Copy code and open GitHub', ...exact }).click();
  await expect(page.locator('body')).toHaveAttribute('data-opened', 'WDJB-MJHT');
  await expect(page.getByText('Waiting for you to approve…', exact)).toBeVisible();

  await expect(page.getByText('Signed in as mayaokafor', exact)).toBeVisible({ timeout: 10_000 });
  const destination = page.getByText('Clones go to ~/studio-test on Workstation.', exact);
  await expect(destination).toBeVisible();
  await expect(destination.locator('.mono')).toHaveText('~/studio-test');
  await expect(page.getByRole('button', { name: 'Manage repository access', ...exact })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Install on GitHub', ...exact })).toHaveCount(0);
  const here = row(page, /^mayaokafor\/lgtm-studio/);
  await expect(here).toHaveAttribute('aria-disabled', 'true');
  await expect(here).toContainText('In ~/studio-test');
  await here.dispatchEvent('click');
  await expect(here).toHaveAttribute('aria-checked', 'false');
  await row(page, /^mayaokafor\/dotfiles/).click();
  await expect(row(page, /^mayaokafor\/dotfiles/)).toHaveAttribute('aria-checked', 'true');

  await page.getByRole('radio', { name: 'acme', ...exact }).click();
  await page.getByRole('searchbox', { name: 'Search repositories', ...exact }).fill('infra');
  await expect(page.locator('.gs-query [role="status"]')).toHaveCount(0);
  await expect(page.getByRole('checkbox')).toHaveCount(1);
  await row(page, /^acme\/infra/).click();
  const review = page.getByRole('complementary', { name: 'Selected repositories' });
  await expect(review).toContainText('acme/infra');
  await expect(review).toContainText('mayaokafor/dotfiles');
  await review.getByRole('button', { name: 'Remove acme/infra' }).click();
  await expect(row(page, /^acme\/infra/)).toHaveAttribute('aria-checked', 'false');
  await row(page, /^acme\/infra/).click();
  await expect(row(page, /^acme\/infra/)).toContainText('Private');
  // The two GitHub picks join the one repository picked in Folders, and the count follows Select none there.
  await page.getByRole('tab', { name: 'Folders', ...exact }).click();
  await row(page, /^atlas-web/).click();
  await expect(primary(page)).toHaveText('Add 3 repositories');
  await page.getByRole('button', { name: 'Select none', ...exact }).click();
  await expect(primary(page)).toHaveText('Add 2 repositories');
  await primary(page).click();
  await continueAddons(page);
  const done = page.getByRole('list', { name: 'Repositories', ...exact });
  await expect(done.getByRole('listitem').filter({ hasText: 'dotfiles' })).toContainText('~/studio-test/dotfiles');
  await expect(page.getByRole('heading', { name: '2 repositories added', ...exact })).toBeVisible({ timeout: 5000 });
});

guidedTest('Git link names the clone after the link until the name is edited, and blocks a clash', async ({ page, web }) => {
  await repositories(page, web);
  await page.getByRole('tab', { name: 'Git link', ...exact }).click();
  const destination = page.getByText('Clones go to ~/studio-test on Workstation.', exact);
  await expect(destination).toBeVisible();
  await expect(destination.locator('.mono')).toHaveText('~/studio-test');
  await expect(page.getByRole('button', { name: 'Choose…', ...exact })).toBeVisible();

  const link = page.getByRole('textbox', { name: 'Repository link', ...exact });
  const name = page.getByRole('textbox', { name: 'Folder name', ...exact });
  await link.fill('https://github.com/acme/billing.git');
  await expect(name).toHaveValue('billing');
  await expect(page.getByText('~/studio-test/billing', exact)).toBeVisible();

  await name.fill('test-not-repo-name');
  await expect(page.getByText('~/studio-test/test-not-repo-name', exact)).toBeVisible();
  // An edited name stays when the link changes.
  await link.fill('https://github.com/acme/infra.git');
  await expect(name).toHaveValue('test-not-repo-name');

  await name.fill('atlas-web');
  await expect(page.getByRole('alert')).toHaveText('~/studio-test already has a folder named atlas-web.');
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
  await dialog.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(dialog.getByRole('button', { name: 'Add this folder', ...exact })).toBeEnabled();
  await dialog.getByRole('button', { name: 'Add this folder', ...exact }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText('~/code/test-not-repo-name', exact)).toBeVisible();
  const changedDestination = page.getByText('Clones go to ~/code on Workstation.', exact);
  await expect(changedDestination).toBeVisible();
  await expect(changedDestination.locator('.mono')).toHaveText('~/code');
  await expect(destination).toBeHidden();
  await expect(page.getByText('Outside your Studio folder.', exact)).toBeVisible();

  // A clash is checked against the chosen folder.
  await name.fill('mobile-app');
  await expect(page.getByRole('alert')).toHaveText('~/code already has a folder named mobile-app.');
  await page.getByRole('button', { name: 'Choose…', ...exact }).click();
  await dialog.getByLabel('Folder on Workstation', exact).fill('~/studio-test');
  await dialog.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(dialog.getByRole('button', { name: 'Add this folder', ...exact })).toBeEnabled();
  await dialog.getByRole('button', { name: 'Add this folder', ...exact }).click();
  await expect(page.getByText('Outside your Studio folder.', exact)).toBeHidden();
  await expect(page.getByRole('alert')).toBeHidden();
});

guidedTest('Skip setup and Open Home leave the sample first run for Home', async ({ page, web }) => {
  await repositories(page, web);
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await continueAddons(page);
  await expect(page.getByRole('heading', { name: 'No repositories added', ...exact })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Talk to a repository', ...exact })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Add repositories', ...exact })).toBeEnabled();
  await page.getByRole('button', { name: 'Open Home', ...exact }).click();
  await expect(page).toHaveURL(/#\/home/);
});

guidedTest('Agents combines installed and available agents in a searchable directory', async ({ page, web }, info) => {
  await page.goto(web + '/#/setup');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  if (info.project.name === 'desktop') await expect(page.getByText('Sample · step 1 of 5', exact)).toBeVisible();
  await expect(page.getByText('On Workstation · 0 ready · 2 need a sign-in', exact)).toBeVisible();
  const step = page.locator('.gs-step');
  const directory = step.getByRole('list', { name: 'Agents', exact: true });
  await expect(directory).toHaveCount(1);
  await expect(directory.locator('li > span > b').first()).toHaveText('Amp');
  const search = step.getByRole('searchbox', { name: 'Search agents' });
  await search.fill('coDe');
  await expect(directory.locator('li > span > b')).toHaveText(['Claude Code', 'Codex', 'OpenCode']);
  await search.fill('missing-name');
  await step.getByRole('button', { name: 'Clear search' }).click();
  await step.getByLabel('Sort agents').selectOption('recommended');
  await expect(directory.locator('li').first()).toHaveAttribute('data-installed', 'true');
  await step.getByLabel('Sort agents').selectOption('name');
  await expect(page.getByRole('button', { name: 'Add harness', ...exact })).toHaveCount(0);

  const found = page.getByRole('list', { name: 'Agents', ...exact }).locator('[data-installed]');
  await expect(found).toHaveCount(2);
  await expect(found.nth(0)).toContainText('Claude Code');
  await expect(found.nth(0)).toContainText('Version 2.4.1');
  await expect(found.nth(0)).toContainText('Needs sign-in');
  await expect(found.nth(1)).toContainText('Codex');
  // Every agent of the registry that is not on the machine is listed, with how it installs and its licence, and the
  // sample can add each of them.
  const registry = page.getByRole('list', { name: 'Agents', ...exact }).locator('[data-available]');
  // The names are those of SUPPORTED in src/screens/harness-catalog.tsx, which "Add harness" offers too.
  await expect(registry.locator('b')).toHaveText(['Amp', 'Antigravity CLI', 'Cursor', 'GitHub Copilot', 'Grok Build', 'Kiro CLI', 'OpenCode', 'Pi']);
  await expect(registry.filter({ hasText: 'OpenCode' })).toContainText(/^OpenCodeDownload · [\d.]+Add$/);
  await expect(registry.filter({ hasText: 'OpenCode' }).getByTitle(/^Download · [\d.]+ · MIT$/)).toBeVisible();
  await expect(registry.filter({ hasText: 'GitHub Copilot' }).getByTitle(/^npm package · [\d.]+ · Proprietary$/)).toBeVisible();
  await expect(page.getByText('The list comes from the public registry of the Agent Client Protocol (ACP).', exact)).toBeVisible();
  await expect(registry.getByRole('button', { name: /^Add / })).toHaveCount(8);
  for (const button of await registry.getByRole('button').all()) await expect(button).toBeEnabled();
  await expect(page.getByText('Coming soon', exact)).toHaveCount(0);

  // Adding a registry agent installs it, and it moves to the agents on the machine.
  await page.getByRole('button', { name: 'Add OpenCode', ...exact }).click();
  const install = page.getByRole('dialog', { name: 'Install OpenCode', ...exact });
  await expect(install).toContainText('opencode acp');
  await install.getByRole('button', { name: 'Install on Workstation', ...exact }).click();
  await expect(found.filter({ hasText: 'OpenCode' })).toBeVisible();
  await expect(found.filter({ hasText: 'OpenCode' }).getByRole('button', { name: 'Sign in', ...exact })).toBeVisible({ timeout: 5000 });
  await expect(registry.filter({ hasText: 'OpenCode' })).toHaveCount(0);

  // A custom ACP agent asks for a name and a command, and needs no sign-in.
  await page.getByRole('button', { name: 'Custom ACP agent', ...exact }).click();
  const custom = page.getByRole('dialog', { name: 'Add a custom ACP agent', ...exact });
  await custom.getByRole('button', { name: 'Add agent', ...exact }).click();
  await expect(custom.getByRole('alert')).toHaveText(['Enter a name.', 'Enter a command.']);
  await custom.getByRole('textbox', { name: 'Name', ...exact }).fill('Atlas reviewer');
  await custom.getByRole('textbox', { name: 'Command on Workstation', ...exact }).fill('/opt/atlas/bin/review-agent');
  await custom.getByRole('textbox', { name: 'Arguments', ...exact }).fill('--acp');
  await custom.getByRole('button', { name: 'Add agent', ...exact }).click();
  await expect(custom).toBeHidden();
  const atlas = found.filter({ hasText: 'Atlas reviewer' });
  await expect(atlas).toContainText('Custom command · /opt/atlas/bin/review-agent --acp');
  await expect(atlas).toContainText('Ready');
  // A ready custom agent is enough to continue.
  await page.getByRole('button', { name: 'Continue', ...exact }).click();
  await continueModels(page);
  await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
});

guidedTest('the sample clones a link without an agent, and Done says that its agent starts later', async ({ page, web }) => {
  await repositories(page, web);
  await row(page, /^atlas-web/).click();
  await page.getByRole('tab', { name: 'Git link', ...exact }).click();
  await page.getByRole('textbox', { name: 'Repository link', ...exact }).fill('https://github.com/acme/infra.git');
  await primary(page).click();
  await continueAddons(page);
  await expect(page.getByRole('heading', { name: '2 repositories added', ...exact })).toBeVisible({ timeout: 5000 });
  const done = page.getByRole('list', { name: 'Repositories', ...exact });
  const infra = done.getByRole('listitem').filter({ hasText: 'infra' });
  await expect(infra).toContainText('Cloned');
  await expect(infra).toContainText('No agent yet. Choose one on the repository page to start it.');
  await expect(done.getByRole('listitem').filter({ hasText: 'atlas-web' })).not.toContainText('No agent yet');
  await expect(page.getByRole('alert')).toHaveCount(0);
});

for (const [tab, workspaceFolder] of [['Git link', ''], ['Git link', '/workspace/saved'], ['GitHub', ''], ['GitHub', '/workspace/saved']] as const) {
  guidedTest(`on a server, ${tab} clones without an agent into ${workspaceFolder || 'the machine workspace'}`, async ({ page, web }) => {
    const machine = { id: 'machine', name: 'Build machine', state: ClientState.ONLINE, workspace: '~/studio-test' };
    const destination = workspaceFolder || machine.workspace;
    const resolvedRoot = workspaceFolder || '/work/studio-test';
    const tracked = { id: 'infra', name: 'infra', mainBranch: '', tracked: true, cloneLink: 'https://github.com/acme/infra.git', folders: [], letters: 'IN' };
    const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
    const batch = tab === 'GitHub' && !!workspaceFolder;
    let completeSearch!: () => void;
    const reply = new Promise<void>(resolve => { completeSearch = resolve; });
    const choices = (batch ? ['infra', 'tools', 'site'] : ['infra']).map((name) =>
      ({ ...tracked, id: name, name, cloneLink: 'https://github.com/acme/' + name + '.git' }));
    const setUps: SetUpRepositoryRequest[] = [];
    const server = await serveAgentServer({ pageOrigin: web, tls: true, routes(router) {
      router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, SettingsService.typeName, ConnectionService.typeName] }));
      repositories.register(router);
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [] } } };
        await untilAborted(signal);
      });
      // Exercise the same clone with and without a usable sign-in.
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: workspaceFolder ? [{
          id: 'choice', clientId: machine.id, harness: 'codex', result: { case: 'description', value: { signedIn: true } },
        }] : [] } } };
        await untilAborted(signal);
      });
      router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: false, workspaceFolder } }] } } };
        await untilAborted(signal);
      });
      router.rpc(SettingsService.method.setServiceSettings, (body) => ({ settings: body.settings }));
      router.rpc(ProjectService.method.scanFolders, ({ folders }) => ({ folders: folders.map((path) => ({
        path, resolvedPath: resolvedRoot, repositories: [{ name: 'missing', path: resolvedRoot + '/missing', branch: 'main', clean: true }],
      })) }));
      router.rpc(ProjectService.method.addRepository, () => ({}));
      router.rpc(ProjectService.method.listFolders, ({ path }) => ({ resolvedPath: path, folders: path === '~' ? [{ name: 'studio-test' }] : [] }));
      router.rpc(ConnectionService.method.listGitHubAccounts, () => ({ accounts: [{ login: 'acme', kind: GithubAccountKind.ORGANIZATION, connectedBy: GithubMode.SIGN_IN }] }));
      router.rpc(ConnectionService.method.searchGitHubRepositories, async ({ query }) => {
        if (query) await reply;
        return { repositories: choices.map((r) => ({ fullName: 'acme/' + r.name, httpsLink: r.cloneLink })) };
      });
      router.rpc(ProjectService.method.trackRepository, ({ link }) => ({ repository: choices.find((r) => r.cloneLink === link)! }));
      router.rpc(ProjectService.method.setUpRepository, (body) => { setUps.push(body); return { operationId: 'clone-operation' }; });
    } });
    try {
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await page.goto(web + '/#/setup');
      await expect.poll(() => repositories.attempts.length).toBeGreaterThan(0);
      repositories.attempts.at(-1)!.send({ change: { case: 'all', value: { repositories: [] } }, position: { value: 1n } });
      await startSetup(page);
      if (workspaceFolder) await expect(page.getByRole('list', { name: 'Agents' })).toContainText('Ready');
      await page.getByRole('button', { name: workspaceFolder ? 'Continue' : 'Skip for now', ...exact }).click();
      await continueModels(page);
      await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
      // One rejected folder must not hide the progress or action for the good clone.
      if (workspaceFolder) await row(page, /^missing/).click();
      // Both clone tabs disclose the same effective default before a repository is selected.
      for (const cloneTab of ['GitHub', 'Git link']) {
        await page.getByRole('tab', { name: cloneTab, ...exact }).click();
        await expect(page.getByText(`Clones go to ${destination} on Build machine.`, exact)).toBeVisible();
      }
      await expect(page.getByRole('button', { name: 'Choose…', ...exact })).toBeVisible();
      await page.getByRole('tab', { name: tab, ...exact }).click();
      if (tab === 'Git link') await page.getByRole('textbox', { name: 'Repository link', ...exact }).fill(tracked.cloneLink);
      else {
        await expect(row(page, /^acme\/infra/)).toBeVisible();
        await expect(page.getByText('GitHub App access', exact)).toBeVisible();
        const loading = page.getByRole('status', { name: 'Loading repositories…' });
        await page.locator('.gs-query input').fill('acme');
        try {
          await expect(loading).toBeVisible();
          await expect(row(page, /^acme\/infra/)).toBeVisible();
        } finally {
          completeSearch();
        }
        await expect(loading).toHaveCount(0);
        await row(page, /^acme\/infra/).click();
        await expect(page.getByRole('complementary', { name: 'Selected repositories' })).toContainText('acme/infra');
      }
      if (batch) {
        await row(page, /^acme\/tools/).click();
        await row(page, /^acme\/site/).click();
      }
      await expect(primary(page)).toHaveText(batch ? 'Add 4 repositories' : workspaceFolder ? 'Add 2 repositories' : 'Add 1 repository');
      await primary(page).click();
      await continueAddons(page);

      const done = page.getByRole('list', { name: 'Repositories', ...exact });
      const infra = done.getByRole('listitem').filter({ hasText: 'infra' });
      if (workspaceFolder) {
        const rejected = done.getByRole('listitem').filter({ hasText: 'missing' });
        await expect(rejected.getByRole('alert')).toBeVisible();
        await expect(rejected.getByRole('button')).toHaveCount(0);
      }
      await expect(infra).toContainText('Cloning');
      await expect(page.getByRole('button', { name: /^Talk/ })).toHaveCount(0);
      await expect(infra).toContainText(`${destination}/infra`);
      await expect.poll(() => setUps.length).toBe(1);
      const [sent] = setUps;
      expect(sent!.parentFolder).toBeUndefined();
      expect({ repositoryId: sent!.repositoryId, clientId: sent!.clientId }).toEqual({ repositoryId: tracked.id, clientId: machine.id });
      expect({ harness: sent!.harness, modelId: sent!.modelId, effortId: sent!.effortId, permissionLevel: sent!.permissionLevel })
        .toEqual({ harness: undefined, modelId: undefined, effortId: undefined, permissionLevel: undefined });

      // The clone's folder arrives on the watch, and Done shows the repository cloned without an agent.
      repositories.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...tracked, mainBranch: 'main',
        folders: [{ id: 'infra-folder', clientId: machine.id, resolvedPath: `${resolvedRoot}/infra` }] } }, position: { value: 2n } });
      await expect(infra).toContainText('Cloned');
      if (batch) {
        await expect.poll(() => setUps.map((r) => r.repositoryId)).toEqual(['infra', 'tools']);
        await expect(done.getByRole('listitem').filter({ hasText: 'site' })).toContainText('Queued');
        for (const [index, repo] of choices.entries()) {
          if (!index) continue;
          await expect.poll(() => setUps[index]?.repositoryId).toBe(repo.id);
          repositories.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...repo,
            setup: { clientId: machine.id, state: RepositorySetupState.FAILED, failure: CloneFailureReason.CLONE_FAILED },
          } }, position: { value: BigInt(index + 2) } });
        }
        await expect(done.getByRole('alert')).toHaveCount(3);
      }
      await expect(infra).toContainText('No agent yet. Choose one on the repository page to start it.');
      await expect(page.getByRole('heading', { name: 'infra is ready', ...exact })).toBeVisible();
      await page.getByRole('button', { name: 'Talk to a repository', ...exact }).click();
      await expect(page).toHaveURL(/#\/r\/infra$/);
      await expect(page.getByRole('textbox', { name: 'First message', ...exact })).toBeVisible();
    } finally {
      await server.stop();
    }
  });
}

guidedTest('on a server, Agents shows the reported agents, approves the hosting computer and marks the rest as coming soon', async ({ page, web }, info) => {
  const pendingHost = { id: 'host', name: 'buildserver', state: ClientState.WAITING_FOR_APPROVAL, hostsServer: true, tokenId: 'token-host' };
  const laptop = { id: 'laptop', name: 'laptop', state: ClientState.WAITING_FOR_APPROVAL, tokenId: 'token-laptop' };
  const host: MessageInitShape<typeof ClientSchema> = {
    id: pendingHost.id, name: 'Buildserver', state: ClientState.ONLINE, hostsServer: true, workspace: '~/studio-test', os: 'Linux',
    agentLimit: 4, harnessesScanned: true, harnesses: [
      { harness: 'claude', version: '2.1.331', path: '/usr/local/bin/claude' },
      { harness: 'codex', version: '0.172.0', path: '/usr/local/bin/codex' },
      { harness: 'cursor', version: '2026.11.22', path: '/usr/local/bin/cursor-agent' },
    ],
  };
  const approvals: ApproveClientRequest[] = [];
  const clients = controlledAgentWatch(ClientService.method.watchClients);
  const server = await serveAgentServer({ pageOrigin: web, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, SettingsService.typeName, SignInService.typeName, HarnessSettingsService.typeName] }));
    clients.register(router);
    router.rpc(ClientService.method.approveClient, (body) => {
      approvals.push(body);
      const client = body.id === host.id ? { ...host, name: body.name }
        : { id: body.id, name: body.name, state: ClientState.OFFLINE, agentLimit: 4 };
      clients.attempts.at(-1)!.send({ change: { case: 'saved', value: client } });
      return { client };
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [] } } };
      await untilAborted(signal);
    });
    // Claude Code is signed in through its adapter. Codex has no sign-in of the server, and its description failed, as
    // on a computer without the isolation that a description needs. Cursor is not described yet, but a sign-in of the
    // server works for it on the hosting computer.
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [
        { id: 'host-claude', clientId: host.id, harness: 'claude', result: { case: 'description', value: { adapterVersion: '0.113.0', signedIn: true } } },
        { id: 'host-codex', clientId: host.id, harness: 'codex', result: { case: 'failure', value: HarnessDescriptionFailure.OTHER } },
      ] } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { signIns: [
        { id: 'cursor-work', harness: 'cursor', name: 'Cursor work', enabled: true, kind: SignInKind.KEY,
          machines: [{ clientId: host.id!, state: SignInMachineState.WORKS }] },
      ] } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.watchSignInMethods, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { harnesses: [] } } };
      await untilAborted(signal);
    });
    router.rpc(HarnessSettingsService.method.watchHarnessSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { settings: [] } } };
      await untilAborted(signal);
    });
    router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: false } }] } } };
      await untilAborted(signal);
    });
  } });
  try {
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
    await page.goto(web + '/#/setup');
    await expect.poll(() => clients.attempts.length).toBeGreaterThan(0);
    clients.attempts.at(-1)!.send({ change: { case: 'all', value: { clients: [pendingHost, laptop] } } });
    await startSetup(page);
    if (info.project.name === 'desktop') await expect(page.getByText('Personal · step 1 of 5', exact)).toBeVisible();
    else await expect(page.getByText('Step 1 of 5 · Agents', exact)).toBeVisible();

    // The computer that hosts the server is approved without a card, under the name that the card offers. The laptop,
    // which joined with a token from the Machines page, still waits for the owner.
    await expect.poll(() => approvals.map(({ id, name }) => ({ id, name }))).toEqual([{ id: 'host', name: 'Buildserver' }]);
    const waiting = page.getByRole('region', { name: 'Waiting for approval', ...exact });
    await expect(waiting.getByRole('listitem')).toHaveCount(1);
    await expect(waiting).toContainText('laptop');
    await expect(waiting).not.toContainText('buildserver');
    await expect(page.getByRole('button', { name: 'Approve as Buildserver', ...exact })).toHaveCount(0);
    // The laptop is approved through its card, as on the Machines page.
    await waiting.getByRole('button', { name: 'Approve as Laptop', ...exact }).click();
    await expect.poll(() => approvals.map(({ id, name }) => ({ id, name }))).toEqual([{ id: 'host', name: 'Buildserver' }, { id: 'laptop', name: 'Laptop' }]);
    await expect(waiting).toHaveCount(0);

    await expect(page.getByText('On this computer · 1 ready · 2 need a sign-in', exact)).toBeVisible();
    const found = page.getByRole('list', { name: 'Agents', ...exact }).locator('[data-installed]');
    await expect(found.locator('b')).toHaveText(['Claude Code', 'Codex', 'Cursor']);
    const claude = found.filter({ hasText: 'Claude Code' });
    await expect(claude).toContainText('Through the claude-agent-acp adapter 0.113.0');
    await expect(claude).toContainText('Needs sign-in');
    await expect(claude).toContainText('Signed in on this machine. Studio needs its own sign-in to run agents.');
    await expect(claude.getByRole('button')).toHaveText(['Sign in']);
    const codex = found.filter({ hasText: 'Codex' });
    await expect(codex).toContainText('Version 0.172.0');
    await expect(codex).toContainText('Needs sign-in');
    const cursor = found.filter({ hasText: 'Cursor' });
    await expect(cursor).toContainText('Ready');
    await expect(cursor.getByRole('button')).toHaveText(['Add account']);

    // The server installs Antigravity CLI. The other agents of the registry and a custom ACP agent are coming soon.
    const more = page.getByRole('list', { name: 'Agents', ...exact }).locator('[data-available]');
    await expect(more.locator('b')).toHaveText(['Amp', 'Antigravity CLI', 'GitHub Copilot', 'Grok Build', 'Kiro CLI', 'OpenCode', 'Pi']);
    await expect(page.getByRole('button', { name: 'Add Antigravity CLI', ...exact })).toBeEnabled();
    await expect(more.filter({ hasText: 'Antigravity CLI' })).not.toContainText('Coming soon');
    for (const name of ['OpenCode', 'GitHub Copilot', 'Pi', 'Kiro CLI', 'Grok Build', 'Amp']) {
      const card = more.filter({ has: page.getByText(name, exact) });
      await expect(card.getByRole('button', { name: `Add ${name}, coming soon`, ...exact })).toBeDisabled();
      await expect(card).toContainText('Coming soon');
    }

    // A locator click would auto-scroll even through a clipped body. Use a real
    // wheel gesture in a short window and check that the footer covers no card.
    const viewport = page.viewportSize()!;
    await page.setViewportSize({ ...viewport, height: 540 });
    const last = more.last();
    await expect(last).not.toBeInViewport();
    await page.mouse.move(viewport.width / 2, 280);
    await page.mouse.wheel(0, 2000);
    await expect(last).toBeInViewport({ ratio: 1 });
    const footer = page.locator('.gs-foot');
    await expect(footer).toBeInViewport({ ratio: 1 });
    expect(await last.evaluate(el => el.getBoundingClientRect().bottom))
      .toBeLessThanOrEqual(await footer.evaluate(el => el.getBoundingClientRect().top));
    await page.mouse.wheel(0, -2000);
    await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeInViewport();
    await page.setViewportSize(viewport);

    // A later scan without Cursor offers its verified install on this machine.
    clients.attempts.at(-1)!.send({ change: { case: 'saved', value: {
      ...host, harnesses: host.harnesses!.filter((harness) => harness.harness !== 'cursor'),
    } } });
    const addCursor = page.getByRole('button', { name: 'Add Cursor', ...exact });
    await expect(addCursor).toBeEnabled();
    await addCursor.click();
    const installCursor = page.getByRole('dialog', { name: 'Install Cursor', ...exact });
    await expect(installCursor).toContainText('Buildserver');
    await expect(installCursor).toContainText('2026.12.02-5c6ebdc');
    await expect(installCursor).toContainText('1c862771d9ca8e9a41c6837f72f442d829a3883b97432100b4615ea4495ee0a0');
    await expect(installCursor.getByRole('button', { name: 'Install', ...exact })).toBeEnabled();
    await installCursor.getByRole('button', { name: 'Cancel', ...exact }).click();
    clients.attempts.at(-1)!.send({ change: { case: 'saved', value: host } });
    await expect(cursor).toBeVisible();

    await expect(page.getByRole('button', { name: 'Custom ACP agent', ...exact })).toBeDisabled();
    await expect(page.locator('.gs-agents-foot')).toContainText('Coming soon');

    // Sign in signs the agent in on this computer, as the mock's screen does: no account name and no machine to pick.
    await codex.getByRole('button', { name: 'Sign in', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'Sign in to Codex', ...exact });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText('On this computer', exact)).toBeVisible();
    await expect(dialog.getByRole('combobox')).toHaveCount(0);
    await expect(dialog.getByRole('textbox')).toHaveCount(0);
    const ways = dialog.getByRole('list', { name: 'Ways to sign in', ...exact }).getByRole('listitem');
    await expect(ways.locator('b')).toHaveText(['Use the sign-in on this computer', 'Sign in with Codex']);
    // The Sign-ins page's dialog, with an API key and a choice of machine, is one link away.
    // Capture the first frame before Playwright's visibility checks can wait out a missed focus change.
    const firstFrame = await dialog.evaluateHandle(el => {
      const state = { focused: false };
      const observer = new MutationObserver(() => {
        const next = document.querySelector('[role="dialog"]');
        if (!next || next === el) return;
        state.focused = next.contains(document.activeElement);
        observer.disconnect();
      });
      observer.observe(document.body, { childList: true, subtree: true });
      return state;
    });
    await dialog.getByRole('button', { name: 'Other ways to sign in', ...exact }).click();
    const addAccount = page.getByRole('dialog', { name: 'Add account · Codex', ...exact });
    await expect(addAccount).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(addAccount).toBeHidden();
    expect(await firstFrame.evaluate(frame => frame.focused)).toBe(true);

    // The machine's own Claude login still needs a Studio sign-in.
    await claude.getByRole('button', { name: 'Sign in', ...exact }).click();
    const second = page.getByRole('dialog', { name: 'Sign in to Claude Code', ...exact });
    await expect(second).toBeVisible();
    await expect(second.getByRole('list', { name: 'Ways to sign in', ...exact }).getByRole('listitem').locator('b')).toHaveText(['Log in from the terminal']);
    await page.keyboard.press('Escape');
    await expect(second).toBeHidden();

    // Continuing from the end of the registry opens the next step at its heading.
    await expect(page.getByRole('button', { name: 'Skip for now', ...exact })).toHaveCount(0);
    await page.setViewportSize({ ...viewport, height: 540 });
    await page.getByRole('button', { name: 'Custom ACP agent', ...exact }).scrollIntoViewIfNeeded();
    await page.getByRole('button', { name: 'Continue', ...exact }).click();
    await expect(page.getByRole('heading', { name: 'Models for your work', ...exact })).toBeInViewport();
    await page.setViewportSize(viewport);
    await continueModels(page);
    await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
  } finally {
    await server.stop();
  }
});

guidedTest('onboarding retries the refused registry account on its original client', async ({ page, web }) => {
  const server = await serveAgentServer({ pageOrigin: web, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, SettingsService.typeName, SignInService.typeName] }));
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAborted(signal);
    });
    router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: false } }] } } };
      await untilAborted(signal);
    });
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [{ id: 'remote', name: 'Remote', state: ClientState.ONLINE,
        agentLimit: 1, harnessesScanned: true }] } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.listRegistryAgents, () => ({ agents: [{ id: 'cursor', name: 'Cursor', version: '1' }] }));
    router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { signIns: [{ id: 'first-account', registryId: 'cursor', harness: 'cursor',
        name: 'Cursor', enabled: true, kind: SignInKind.SUBSCRIPTION, attempt: { id: 'attempt', clientId: 'remote',
          state: SignInAttemptState.FAILED, errorMessage: 'The agent could not complete its login method.' } }] } } };
      await untilAborted(signal);
    });
  } });
  try {
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
    await page.goto(web + '/#/setup');
    await startSetup(page);
    const cursor = page.getByRole('list', { name: 'Agents' }).getByRole('listitem').filter({ hasText: 'Cursor' });
    await expect(cursor).toContainText('Refused');
    await expect(cursor).toContainText('The agent could not complete its login method.');
    await cursor.getByRole('button', { name: 'Sign in', ...exact }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toContainText('The agent could not complete its login method.');
    await expect(dialog.getByRole('textbox')).toHaveCount(0);
  } finally { await server.stop(); }
});
