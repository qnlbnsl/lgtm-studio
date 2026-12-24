// Settings uses the real website and a loopback server for both the connection calls and GitHub navigation.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ConnectionService, GithubAccountKind, GithubMode } from '@lgtm/api/connections';
import { GithubAs, ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { expect } from '@playwright/test';
import { serveAgentProbe, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const connectionSection = '/#/settings?section=connections';
const identity = 'Pushes and pull requests appear as';
const projectIdentity = 'On GitHub, appear as';
const manifest = '{"name":"fixture-app","description":"One & two + three","public":false}';
const accountApp = {
  login: 'studio', connectedBy: GithubMode.APP, kind: GithubAccountKind.ORGANIZATION,
  botName: 'studio-app[bot]', repositoryCount: 3, ownerAuthorized: false,
};
const accountToken = { login: 'studio', connectedBy: GithubMode.TOKEN, kind: GithubAccountKind.PERSONAL };
const accountPersonalApp = {
  login: 'owner', connectedBy: GithubMode.APP, kind: GithubAccountKind.PERSONAL,
  botName: 'owner-app[bot]', allRepositories: true, ownerAuthorized: true,
};
const accountSignIn = { login: 'octo', connectedBy: GithubMode.SIGN_IN, kind: GithubAccountKind.PERSONAL };
const machine = { id: 'host', name: 'Fixture host', state: RunnerState.ONLINE };
const repositories = [
  { id: 'github', remote: 'github.com/Studio/tool' },
  { id: 'other', remote: 'gitlab.example/studio/tool' },
].map((repo) => ({
  ...repo, name: repo.id, mainBranch: 'main', folders: [{ id: repo.id, runnerId: machine.id, resolvedPath: '/work/' + repo.id }],
}));
const projects = repositories.map((repo) => ({
  id: repo.id, name: repo.name, repositoryId: repo.id, folderId: repo.id, runnerId: machine.id,
  leadAgentId: 'lead-' + repo.id, branch: 'topic', kind: ProjectKind.WORK, settings: { githubAs: GithubAs.BOT },
}));

async function* snapshot<T>(value: T, signal: AbortSignal) {
  yield value;
  if (!signal.aborted) await new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));
}

async function fixture(pageOrigin: string) {
  const accounts: { login: string; connectedBy: GithubMode; kind: GithubAccountKind }[] = [accountApp, accountToken, accountPersonalApp];
  let settings = { githubMode: GithubMode.APP, githubAs: GithubAs.OWNER, revision: 1n };
  const starts: (string | undefined)[] = [];
  const authorizations: string[] = [];
  const removals: { login: string; connectedBy: GithubMode }[] = [];
  const saves: typeof settings[] = [];
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [AgentService.typeName, ProjectService.typeName, ConnectionService.typeName, SettingsService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, (_, { signal }) =>
        snapshot({ change: { case: 'all', value: { runners: [machine] } } } as const, signal));
      router.rpc(ProjectService.method.watchRepositories, (_, { signal }) =>
        snapshot({ change: { case: 'all', value: { repositories } } } as const, signal));
      router.rpc(ProjectService.method.watchProjects, (_, { signal }) =>
        snapshot({ change: { case: 'all', value: { projects } } } as const, signal));
      router.rpc(AgentService.method.watchAgents, (_, { signal }) => snapshot({
        change: { case: 'all', value: { agents: projects.map((project) => ({
          id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id,
          role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.STOPPED,
        })) } },
      } as const, signal));
      router.rpc(SettingsService.method.watchServiceSettings, (_, { signal }) =>
        snapshot({ change: { case: 'all', value: { views: [{ settings }] } } } as const, signal));
      router.rpc(SettingsService.method.setServiceSettings, ({ settings: next }) => {
        saves.push({ githubMode: next!.githubMode, githubAs: next!.githubAs, revision: next!.revision });
        settings = { ...saves.at(-1)!, revision: settings.revision + 1n };
        return { settings };
      });
      router.service(ConnectionService, {
        listGitHubAccounts: () => ({
          accounts: accounts.map((account) => account.connectedBy === GithubMode.APP ? {
            ...account, appLink: pageOrigin + '/apps/' + account.login,
            installationLink: pageOrigin + '/installations/' + account.login,
          } : account),
          modeInUse: settings.githubMode,
        }),
        startGitHubApp: ({ organization }) => {
          starts.push(organization);
          const prefix = organization ? '/organizations/' + organization : '';
          return { postAddress: pageOrigin + prefix + '/settings/apps/new?state=fixture-state', manifest };
        },
        authorizeGitHubApp: ({ login }) => {
          authorizations.push(login);
          return { address: pageOrigin + '/login/oauth/authorize?state=fixture-authorization' };
        },
        disconnectGitHub: ({ login, connectedBy }) => {
          removals.push({ login, connectedBy });
          const i = accounts.findIndex((a) => a.login === login && a.connectedBy === connectedBy);
          if (i >= 0) accounts.splice(i, 1);
          if (!accounts.some((a) => a.connectedBy === settings.githubMode)) {
            settings = { ...settings, githubMode: accounts[0]?.connectedBy ?? GithubMode.UNSPECIFIED };
          }
          return {};
        },
      });
    },
  });
  return { ...server, accounts, starts, authorizations, removals, saves };
}

const githubTest = test.extend<{ site: Awaited<ReturnType<typeof fixture>> & { web: string } }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const peer = await fixture(web.origin);
      try {
        await page.route('**/*', (route) => {
          const origin = new URL(route.request().url()).origin;
          return origin === web.origin || origin === peer.origin ? route.continue() : route.abort();
        });
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ ...peer, web: web.origin });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});

for (const organization of [undefined, 'studio']) {
  githubTest(`the Connect dialog posts the App manifest for ${organization ?? 'my account'}`, async ({ page, site }) => {
    const path = (organization ? '/organizations/studio' : '') + '/settings/apps/new?state=fixture-state';
    await page.route(site.web + path, (route) => route.fulfill({ body: 'GitHub App setup' }));
    await page.goto(site.web + connectionSection);
    await page.getByRole('button', { name: 'Connect another account' }).click();
    const dialog = page.getByRole('dialog', { name: 'Connect GitHub' });
    await expect(dialog.getByText('Use a personal token')).toBeVisible();
    await expect(dialog.getByLabel('Personal access token')).toHaveAttribute('type', 'password');
    await expect(dialog.getByRole('radio', { name: 'My account' })).toBeChecked();
    if (organization) {
      await dialog.getByRole('radio', { name: 'Organization', exact: true }).check();
      await expect(dialog.getByRole('button', { name: 'Create a GitHub App' })).toBeDisabled();
      await dialog.getByRole('textbox', { name: 'Organization name' }).fill(' studio ');
    }
    const posted = page.waitForRequest(site.web + path);
    await dialog.getByRole('button', { name: 'Create a GitHub App' }).click();
    const request = await posted;
    expect(request.method()).toBe('POST');
    expect([...new URLSearchParams(request.postData()!)]).toEqual([['manifest', manifest]]);
    expect(site.starts).toEqual([organization]);
  });
}

githubTest('the connection rows identify each App and authorize the selected account', async ({ page, site }) => {
  const authorization = site.web + '/login/oauth/authorize?state=fixture-authorization';
  await page.route(authorization, (route) => route.fulfill({ body: 'GitHub authorization' }));
  await page.goto(site.web + connectionSection);
  const studioApp = page.getByRole('row').filter({ hasText: 'studio-app[bot]' });
  await expect(studioApp.getByText('Organization', { exact: true })).toBeVisible();
  await expect(studioApp.getByText('3 repositories', { exact: true })).toBeVisible();
  await expect(studioApp.getByRole('cell', { name: '1', exact: true })).toBeVisible();
  await expect(studioApp.getByText('Not authorized', { exact: true })).toBeVisible();
  await expect(studioApp.getByRole('link', { name: 'App on GitHub', exact: true })).toHaveAttribute('href', site.web + '/apps/studio');
  await expect(studioApp.getByRole('link', { name: 'Installation on GitHub', exact: true })).toHaveAttribute('href', site.web + '/installations/studio');
  const ownerApp = page.getByRole('row').filter({ hasText: 'owner-app[bot]' });
  await expect(ownerApp.getByText('Personal', { exact: true })).toBeVisible();
  await expect(ownerApp.getByText('All repositories', { exact: true })).toBeVisible();
  await expect(ownerApp.getByText('Authorized', { exact: true })).toBeVisible();
  await expect(ownerApp.getByRole('button', { name: 'Authorize on GitHub' })).toHaveCount(0);
  const token = page.getByRole('row').filter({ has: page.getByText('Personal token', { exact: true }) });
  await expect(token).toContainText('studio');
  await expect(token.getByRole('button', { name: 'Authorize on GitHub' })).toHaveCount(0);

  await studioApp.getByRole('button', { name: 'Authorize on GitHub' }).click();
  await expect(page).toHaveURL(authorization);
  expect(site.authorizations).toEqual(['studio']);
});

githubTest('the server mode hides both identity choices and preserves their values', async ({ page, site }) => {
  await page.goto(site.web + connectionSection);
  const picker = page.getByRole('group', { name: 'GitHub uses' });
  const service = page.getByRole('group', { name: identity });
  const chooseApp = picker.getByRole('button', { name: 'GitHub App' });
  const chooseToken = picker.getByRole('button', { name: 'Personal token' });
  const project = page.getByRole('combobox', { name: projectIdentity });
  await expect(chooseApp).toHaveAttribute('aria-pressed', 'true');
  await expect(service.getByRole('button', { name: 'Me' })).toHaveAttribute('aria-pressed', 'true');
  await chooseToken.click();
  await expect(chooseToken).toHaveAttribute('aria-pressed', 'true');
  await expect(service).toHaveCount(0);
  await page.goto(site.web + '/#/p/github/settings');
  await expect(page.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('github');
  await expect(project).toHaveCount(0);

  await page.goto(site.web + connectionSection);
  await chooseApp.click();
  await expect(service.getByRole('button', { name: 'Me' })).toHaveAttribute('aria-pressed', 'true');
  expect(site.saves.map(({ githubMode, githubAs }) => ({ githubMode, githubAs }))).toEqual([
    { githubMode: GithubMode.TOKEN, githubAs: GithubAs.OWNER },
    { githubMode: GithubMode.APP, githubAs: GithubAs.OWNER },
  ]);
  await page.goto(site.web + '/#/p/github/settings');
  await expect(project).toHaveValue('bot');
  await page.goto(site.web + '/#/p/other/settings');
  await expect(page.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('other');
  await expect(project).toHaveCount(0);

  await page.goto(site.web + connectionSection);
  await chooseToken.click();
  await expect(chooseToken).toHaveAttribute('aria-pressed', 'true');
  const token = page.getByRole('row').filter({ has: page.getByText('Personal token', { exact: true }) });
  await token.getByRole('button', { name: 'Remove studio' }).click();
  await page.getByRole('dialog', { name: 'Remove studio?' }).getByRole('button', { name: 'Remove', exact: true }).click();
  await expect(token).toHaveCount(0);
  await expect(page.getByRole('row').filter({ hasText: 'studio-app[bot]' })).toBeVisible();
  await expect(picker).toHaveCount(0);
  await expect(service.getByRole('button', { name: 'Me' })).toHaveAttribute('aria-pressed', 'true');
  expect(site.removals).toEqual([{ login: 'studio', connectedBy: GithubMode.TOKEN }]);
});

githubTest('the owner can choose the GitHub sign-in as the mode', async ({ page, site }) => {
  site.accounts.push(accountSignIn);
  await page.goto(site.web + connectionSection);
  const picker = page.getByRole('group', { name: 'GitHub uses' });
  const chooseSignIn = picker.getByRole('button', { name: 'GitHub sign-in' });
  await expect(picker.getByRole('button')).toHaveText(['GitHub App', 'Personal token', 'GitHub sign-in']);
  await expect(picker.getByRole('button', { name: 'GitHub App' })).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByText('Your GitHub sign-in answers first for the repositories that it covers.')).toBeVisible();
  const signIn = page.getByRole('row').filter({ hasText: 'octo' });
  await expect(signIn.getByText('GitHub sign-in', { exact: true })).toBeVisible();
  await chooseSignIn.click();
  await expect(chooseSignIn).toHaveAttribute('aria-pressed', 'true');
  await expect(page.getByText("Other repositories use each machine's own Git credentials.", { exact: false })).toBeVisible();
  await expect(page.getByRole('group', { name: identity })).toHaveCount(0);
  expect(site.saves.map(({ githubMode, githubAs }) => ({ githubMode, githubAs }))).toEqual([
    { githubMode: GithubMode.SIGN_IN, githubAs: GithubAs.OWNER },
  ]);
});

githubTest('Connections displays an error from the App callback', async ({ page, site }) => {
  const query = new URLSearchParams({ section: 'connections', github_app_error: "GitHub's answer expired." }).toString();
  await page.route(site.web + '/settings?' + query, (route) =>
    route.fulfill({ status: 302, headers: { location: '/#/settings?' + query } }));
  await page.goto(site.web + '/settings?' + query);
  await expect(page).toHaveURL(site.web + '/#/settings?' + query);
  await expect(page.getByRole('alert')).toHaveText("GitHub's answer expired.");
});

test('GitHub remotes and browser destinations are classified at the connection boundary', async ({ page }) => {
  const entry = fileURLToPath(new URL('./github-app-values.probe.ts', import.meta.url));
  const probe = await serveAgentProbe(entry, [{
    name: 'github-app-values',
    load(id) {
      if (id === entry) return `
        import { githubRepositoryOwner, githubWebAddress } from '../src/server/connections';
        window.githubValues = { githubRepositoryOwner, githubWebAddress };
      `;
    },
  }]);
  try {
    await page.goto(probe.origin);
    const result = await page.evaluate(() => {
      const { githubRepositoryOwner: owner, githubWebAddress: address } =
        (window as Window & { githubValues: { githubRepositoryOwner(s?: string): string | undefined; githubWebAddress(s: string): string | undefined } }).githubValues;
      return {
        owners: ['github.com/Studio/tool', 'git@github.com:Studio/tool.git', 'ssh://git@github.com:2222/Studio/tool.git',
          'https://github.com.other.test/Studio/tool', 'https://github.com/Studio/..', undefined].map(owner),
        addresses: ['https://github.com/settings/apps/new?state=fixture', 'http://127.0.0.1/authorize',
          'javascript:void(0)', 'https://name@github.com/authorize', '/relative'].map(address),
      };
    });
    expect(result).toEqual({
      owners: ['studio', 'studio', 'studio', undefined, undefined, undefined],
      addresses: ['https://github.com/settings/apps/new?state=fixture', 'http://127.0.0.1/authorize', undefined, undefined, undefined],
    });
  } finally {
    await probe.stop();
  }
});
