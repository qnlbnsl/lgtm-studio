// The guided first run of 2026-12-07 (docs/specs/2026-12-07-guided-onboarding-design.md) on the sample, which
// answers folder scans, the folder tree and a GitHub sign-in in the page. Each case runs at the desk and on a phone.
//
// - The welcome shows before the connection screen, and "Pro, Team or Enterprise" is not offered yet.
// - Welcome, Agents, Repositories and Done, and the first project from Done.
// - Folders: the Studio folder is scanned, Select all and Select none, and a folder without repositories.
// - GitHub: the device sign-in until it is signed in, a repository already on the machine, and a pick.
// - Git link: the folder name follows the link until it is edited, a clash blocks the add, and another folder is hinted.
// - Agents lists the agents found on the machine, then the rest of the ACP registry, then a custom ACP agent.
// - A clone goes ahead without a signed-in agent, on the sample and on a server, and Done says that its agent starts later.
import { AgentService } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService, type SetUpRepositoryRequest } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';
import { startSetup } from './support/welcome';

const exact = { exact: true };

const guidedTest = test.extend<{ web: string }>({
  web: async ({ website }, use) => {
    const served = await serveWebsite(website);
    try { await use(served.origin); } finally { await served.stop(); }
  },
});
// The server of the clone without an agent answers over TLS with a certificate of its own.
guidedTest.use({ ignoreHTTPSErrors: true });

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
  // The sample machine's folder holds two linked worktrees, which the scan leaves out.
  await expect(page.getByText('Left out 2 worktrees, because each is a second working tree of a repository.', exact)).toBeVisible();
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

guidedTest('Agents lists the agents on the machine, then the rest of the ACP registry, then a custom ACP agent', async ({ page, web }) => {
  await page.goto(web + '/#/setup');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  await expect(page.getByText('Found on Workstation', exact)).toBeVisible();
  // The step shows the three lists in this order, and no menu stands in for the registry.
  const step = page.locator('.gs-step');
  await expect(step.getByRole('list')).toHaveCount(3);
  expect(await step.getByRole('list').evaluateAll((lists) => lists.map((l) => l.getAttribute('aria-label'))))
    .toEqual(['Detected harnesses', 'More ACP agents', 'Your own agent']);
  await expect(page.getByRole('button', { name: 'Add harness', ...exact })).toHaveCount(0);

  const found = page.getByRole('list', { name: 'Detected harnesses', ...exact }).getByRole('listitem');
  await expect(found).toHaveCount(2);
  await expect(found.nth(0)).toContainText('Claude Code');
  await expect(found.nth(1)).toContainText('Codex');
  // Every agent of the registry that is not on the machine is listed, with how it installs and its licence.
  const registry = page.getByRole('list', { name: 'More ACP agents', ...exact }).getByRole('listitem');
  // The names are those of SUPPORTED in src/screens/harness-catalog.tsx, which "Add harness" offers too.
  await expect(registry.locator('b')).toHaveText(['Antigravity CLI', 'Cursor', 'OpenCode', 'GitHub Copilot', 'Pi', 'Kiro CLI', 'Grok Build', 'Amp']);
  await expect(registry.filter({ hasText: 'OpenCode' })).toContainText(/^OpenCodeDownload · [\d.]+ · MIT/);
  await expect(registry.filter({ hasText: 'GitHub Copilot' })).toContainText(/npm package · [\d.]+ · Proprietary/);
  await expect(page.getByText('The list comes from the public registry of the Agent Client Protocol (ACP).', exact)).toBeVisible();

  // Adding a registry agent installs it, and it moves to the agents on the machine.
  await page.getByRole('button', { name: 'Add OpenCode', ...exact }).click();
  const install = page.getByRole('dialog', { name: 'Install OpenCode', ...exact });
  await expect(install).toContainText('opencode acp');
  await install.getByRole('button', { name: 'Install on Workstation', ...exact }).click();
  await expect(found.filter({ hasText: 'OpenCode' })).toBeVisible();
  await expect(found.filter({ hasText: 'OpenCode' }).getByRole('button', { name: 'Sign in', ...exact })).toBeVisible({ timeout: 5000 });
  await expect(registry.filter({ hasText: 'OpenCode' })).toHaveCount(0);

  // A custom ACP agent asks for a name and a command, and needs no sign-in.
  await page.getByRole('list', { name: 'Your own agent', ...exact }).getByRole('button', { name: 'Add', ...exact }).click();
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
  await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
});

guidedTest('the sample clones a link without an agent, and Done says that its agent starts later', async ({ page, web }) => {
  await repositories(page, web);
  await page.getByRole('button', { name: 'Select none', ...exact }).click();
  await row(page, /^atlas-web/).click();
  await page.getByRole('tab', { name: 'Git link', ...exact }).click();
  await page.getByRole('textbox', { name: 'Repository link', ...exact }).fill('https://github.com/acme/infra.git');
  await primary(page).click();
  await expect(page.getByRole('heading', { name: '2 repositories added', ...exact })).toBeVisible({ timeout: 5000 });
  const done = page.getByRole('list', { name: 'Repositories', ...exact });
  const infra = done.getByRole('listitem').filter({ hasText: 'infra' });
  await expect(infra).toContainText('Cloned');
  await expect(infra).toContainText('No agent yet. Choose one on the repository page to start it.');
  await expect(done.getByRole('listitem').filter({ hasText: 'atlas-web' })).not.toContainText('No agent yet');
  await expect(page.getByRole('alert')).toHaveCount(0);
});

guidedTest('on a server, a clone without a signed-in agent sends no agent choice and is cloned', async ({ page, web }) => {
  const machine = { id: 'machine', name: 'Build machine', state: ClientState.ONLINE, workspace: '~/projects' };
  const tracked = { id: 'infra', name: 'infra', mainBranch: '', tracked: true, cloneLink: 'https://github.com/acme/infra.git', folders: [], letters: 'IN' };
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const setUps: SetUpRepositoryRequest[] = [];
  const server = await serveAgentServer({ pageOrigin: web, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: 1, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, SettingsService.typeName] }));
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
    // No harness of the machine is signed in.
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAborted(signal);
    });
    router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: false } }] } } };
      await untilAborted(signal);
    });
    router.rpc(SettingsService.method.setServiceSettings, (body) => ({ settings: body.settings }));
    router.rpc(ProjectService.method.scanFolders, ({ folders }) => ({ folders: folders.map((path) => ({ path, resolvedPath: '/work/projects' })) }));
    router.rpc(ProjectService.method.listFolders, ({ path }) => ({ resolvedPath: path, folders: path === '~' ? [{ name: 'projects' }] : [] }));
    router.rpc(ProjectService.method.trackRepository, () => ({ repository: tracked }));
    router.rpc(ProjectService.method.setUpRepository, (body) => { setUps.push(body); return { operationId: 'clone-operation' }; });
  } });
  try {
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
    await page.goto(web + '/#/setup');
    await expect.poll(() => repositories.attempts.length).toBeGreaterThan(0);
    repositories.attempts.at(-1)!.send({ change: { case: 'all', value: { repositories: [] } }, position: { value: 1n } });
    await startSetup(page);
    await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
    await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
    await page.getByRole('tab', { name: 'Git link', ...exact }).click();
    await page.getByRole('textbox', { name: 'Repository link', ...exact }).fill(tracked.cloneLink);
    await expect(primary(page)).toHaveText('Add 1 repository');
    await primary(page).click();

    const done = page.getByRole('list', { name: 'Repositories', ...exact });
    const infra = done.getByRole('listitem').filter({ hasText: 'infra' });
    await expect(infra).toContainText('Cloning');
    await expect.poll(() => setUps.length).toBe(1);
    const [sent] = setUps;
    expect({ repositoryId: sent!.repositoryId, clientId: sent!.clientId }).toEqual({ repositoryId: tracked.id, clientId: machine.id });
    expect({ harness: sent!.harness, modelId: sent!.modelId, effortId: sent!.effortId, permissionLevel: sent!.permissionLevel })
      .toEqual({ harness: undefined, modelId: undefined, effortId: undefined, permissionLevel: undefined });

    // The clone's folder arrives on the watch, and Done shows the repository cloned without an agent.
    repositories.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...tracked, mainBranch: 'main',
      folders: [{ id: 'infra-folder', clientId: machine.id, resolvedPath: '/work/projects/infra' }] } }, position: { value: 2n } });
    await expect(infra).toContainText('Cloned');
    await expect(infra).toContainText('No agent yet. Choose one on the repository page to start it.');
    await expect(page.getByRole('heading', { name: 'infra is ready', ...exact })).toBeVisible();
  } finally {
    await server.stop();
  }
});
