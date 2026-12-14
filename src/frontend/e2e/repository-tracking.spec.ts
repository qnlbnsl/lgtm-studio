// Item s1-repo-W3 of stage 1: tracking a repository on a server. "Add a repository" tracks a pasted HTTPS or SSH link,
// and tracks a repository of a connected GitHub account by its SSH link. Settings → Connections connects a GitHub
// account with a personal access token and removes it. "Repository setup" sets a tracked repository up on a machine,
// shows the clone and its failure, and stops the tracking.
//
// "Add a repository" and Settings run in the whole website against a fixture server. The probe in
// support/repository-setup.probe.tsx exercises "Repository setup" directly with the same server feeds.
import { fileURLToPath } from 'node:url';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentService, PermissionLevel, type HarnessChoiceSchema } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ConnectionService } from '@lgtm/api/connections';
import { CloneFailureReason, ProjectService, RepositorySetupState, type RepositorySchema } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInService } from '@lgtm/api/signins';
import { expect, test as plain, type Page } from '@playwright/test';
import { verifiedClaude } from './fixtures/verified-claude';
import { controlledAgentUnary, controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type RepositoryRecord = MessageInitShape<typeof RepositorySchema>;
const exact = { exact: true };
const entry = fileURLToPath(new URL('./support/repository-setup.probe.tsx', import.meta.url));
const machine = { id: 'track-machine', name: 'Track machine', state: ClientState.ONLINE, agentLimit: 4, workspace: '/checkouts' };
const offline = { id: 'off-machine', name: 'Off machine', state: ClientState.OFFLINE, agentLimit: 4, workspace: '/off' };
const known: RepositoryRecord = {
  id: 'known-repo', name: 'docs', mainBranch: 'main', remote: 'github.com/acme/docs',
  folders: [{ id: 'known-folder', clientId: machine.id, resolvedPath: '/checkouts/docs' }],
};
const tracked: RepositoryRecord = {
  id: 'tracked-repo', name: 'shop', mainBranch: 'main', remote: 'github.com/acme/shop', tracked: true,
  cloneLink: 'git@github.com:acme/shop.git', folders: [],
};
const claude = verifiedClaude(machine.id, 'Tracking Claude', {
  cut: true, defaultModelEfforts: [{ id: 'high', label: 'High' }],
  models: [{ id: 'opus', label: 'Opus', efforts: [{ id: 'high', label: 'High' }, { id: 'low', label: 'Low' }] }],
});

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string, { github, repositories }: { github: boolean; repositories: RepositoryRecord[] }) {
  const repositoryWatch = controlledAgentWatch(ProjectService.method.watchRepositories);
  const choiceWatch = controlledAgentWatch(AgentService.method.watchHarnessChoices);
  const track = controlledAgentUnary(ProjectService.method.trackRepository);
  const untrack = controlledAgentUnary(ProjectService.method.untrackRepository);
  const setUp = controlledAgentUnary(ProjectService.method.setUpRepository);
  const mainBranch = controlledAgentUnary(ProjectService.method.updateRepository);
  const accounts = controlledAgentUnary(ConnectionService.method.listGitHubAccounts);
  const connect = controlledAgentUnary(ConnectionService.method.connectGitHub);
  const disconnect = controlledAgentUnary(ConnectionService.method.disconnectGitHub);
  const search = controlledAgentUnary(ConnectionService.method.searchGitHubRepositories);
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: 1, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName, ...github ? [ConnectionService.typeName] : []],
      }));
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [machine, offline] } } };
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
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [claude.signIn] } } };
        await untilAborted(signal);
      });
      for (const endpoint of [repositoryWatch, choiceWatch, track, untrack, setUp, mainBranch, accounts, connect, disconnect, search]) endpoint.register(router);
    },
  });
  const repositoriesSent = async () => {
    await expect.poll(() => repositoryWatch.attempts.length).toBeGreaterThan(0);
    repositoryWatch.attempts.at(-1)!.send({ change: { case: 'all', value: { repositories } } });
  };
  return { origin: server.origin, close: server.stop, repositoryWatch, choiceWatch, repositoriesSent, track, untrack, setUp, mainBranch, accounts, connect, disconnect, search };
}

type Peer = Awaited<ReturnType<typeof peer>>;
type Rig = Peer & { web: string };
interface Options { github: boolean; repositories: RepositoryRecord[] }

async function guard(page: Page, origins: string[], server: string) {
  const allowed = new Set(origins);
  await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
  await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server);
}

const siteTest = test.extend<{ options: Options; rig: Rig }>({
  options: [{ github: false, repositories: [known] }, { option: true }],
  rig: async ({ page, website, options }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin, options);
      try {
        await guard(page, [web.origin, server.origin], server.origin);
        await use({ ...server, web: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});
siteTest.use({ ignoreHTTPSErrors: true });

const probeTest = plain.extend<{ rig: Rig }>({
  rig: async ({ page }, use) => {
    const site = await serveAgentProbe(entry);
    try {
      const server = await peer(site.origin, { github: false, repositories: [tracked] });
      try {
        await guard(page, [site.origin, server.origin], server.origin);
        await use({ ...server, web: site.origin });
      } finally {
        await server.close();
      }
    } finally {
      await site.stop();
    }
  },
});
probeTest.use({ ignoreHTTPSErrors: true });

async function open(page: Page, rig: Rig, path: string, choice: MessageInitShape<typeof HarnessChoiceSchema> = claude.choice) {
  await page.goto(`${rig.web}/#${path}`);
  await rig.repositoriesSent();
  await expect.poll(() => rig.choiceWatch.attempts.length).toBeGreaterThan(0);
  rig.choiceWatch.attempts.at(-1)!.send({ change: { case: 'all', value: { choices: [choice] } } });
}

/** Opens "Add a repository" by link: the plus of the sidebar opens the dialog of a folder, which leads to tracking. */
async function openTracking(page: Page) {
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
  await page.evaluate(() => window.lgtm.act.openDialog({ type: 'add-repository' }));
  await page.getByRole('dialog').getByRole('button', { name: 'Track by link', ...exact }).click();
  return page.getByRole('dialog', { name: 'Add a repository', ...exact });
}

siteTest('Add a repository tracks a pasted link and opens the tracked repository', async ({ page, rig }) => {
  await open(page, rig, '/machines');
  const dialog = await openTracking(page);
  await expect(dialog.getByText('GitHub is not connected', exact), 'A server without connections offers no GitHub list.').toHaveCount(0);
  const field = dialog.getByRole('textbox', { name: 'Search the repositories, or paste an HTTPS or SSH link', ...exact });

  // A refused link shows the server's sentence, and the dialog stays.
  await field.fill('https://owner:secret@github.com/acme/shop.git');
  await dialog.getByRole('button', { name: 'Track', ...exact }).click();
  await expect.poll(() => rig.track.calls.length).toBe(1);
  expect(rig.track.calls[0]!.body.link).toBe('https://owner:secret@github.com/acme/shop.git');
  expect(rig.track.calls[0]!.requestKey, 'Tracking carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  rig.track.calls[0]!.refuse(new ConnectError('The link holds a password.', Code.InvalidArgument));
  await expect(dialog.getByText('The link holds a password.', exact)).toBeVisible();

  await field.fill('git@github.com:acme/shop.git');
  await dialog.getByRole('button', { name: 'Track', ...exact }).click();
  await expect.poll(() => rig.track.calls.length).toBe(2);
  expect(rig.track.calls[1]!.body.link).toBe('git@github.com:acme/shop.git');
  rig.track.calls[1]!.reply({ repository: tracked });
  await expect(dialog).toHaveCount(0);
  await expect.poll(() => new URL(page.url()).hash).toBe(`#/r/${tracked.id}`);
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.repos.map((r) => [r.id, r.tracked, r.cloneLink])))
    .toContainEqual([tracked.id, true, tracked.cloneLink]);
});

siteTest('a late reply to Track does not replace the newer repository that the watch delivered', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The records are the same on a phone.');
  await open(page, rig, '/machines');
  const dialog = await openTracking(page);
  await dialog.getByRole('textbox', { name: 'Search the repositories, or paste an HTTPS or SSH link', ...exact }).fill('git@github.com:acme/shop.git');
  await dialog.getByRole('button', { name: 'Track', ...exact }).click();
  await expect.poll(() => rig.track.calls.length).toBe(1);
  // Before the reply arrives, the repository starts to clone, and the watch delivers it.
  const cloning: RepositoryRecord = { ...tracked, setup: { clientId: machine.id, state: RepositorySetupState.CLONING, startedAt: timestampFromMs(Date.now()) } };
  rig.repositoryWatch.attempts.at(-1)!.send({ change: { case: 'saved', value: cloning } });
  await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.repos.some((r) => r.id === id), tracked.id)).toBe(true);
  rig.track.calls[0]!.reply({ repository: tracked });
  await expect(dialog).toHaveCount(0);
  await expect.poll(() => new URL(page.url()).hash).toBe(`#/r/${tracked.id}`);
  const setup = await page.evaluate((id) => (window.lgtm.store.state.repos.find((r) => r.id === id) as { setup?: { state: string } } | undefined)?.setup?.state, tracked.id);
  expect(setup).toBe('cloning');
});

siteTest.describe('with GitHub connections', () => {
  siteTest.use({ options: { github: true, repositories: [known] } });

  siteTest('Add a repository searches a connected GitHub account and tracks a repository by its SSH link', async ({ page, rig }) => {
    await open(page, rig, '/machines');
    const dialog = await openTracking(page);
    await expect.poll(() => rig.accounts.calls.length).toBe(1);
    rig.accounts.calls[0]!.reply({ accounts: [{ login: 'acme', connectedAt: timestampFromMs(Date.now() - 86_400_000) }] });
    await expect(dialog.getByRole('button', { name: 'acme', ...exact })).toBeVisible();

    await expect.poll(() => rig.search.calls.length).toBeGreaterThan(0);
    rig.search.calls.at(-1)!.reply({ repositories: [] });
    await dialog.getByRole('textbox', { name: 'Search the repositories, or paste an HTTPS or SSH link', ...exact }).fill('sh');
    await expect.poll(() => rig.search.calls.at(-1)?.body.query).toBe('sh');
    const searched = rig.search.calls.at(-1)!;
    expect(searched.body.login).toBe('acme');
    const pushedAt = timestampFromMs(Date.now() - 2 * 86_400_000);
    searched.reply({
      repositories: [
        {
          login: 'acme', fullName: 'acme/shop', private: true, description: 'The shop.', defaultBranch: 'main', pushedAt,
          httpsLink: 'https://github.com/acme/shop.git', sshLink: 'git@github.com:acme/shop.git',
        },
        {
          login: 'acme', fullName: 'acme/docs', private: false, defaultBranch: 'main', pushedAt, repositoryId: known.id,
          httpsLink: 'https://github.com/acme/docs.git', sshLink: 'git@github.com:acme/docs.git',
        },
      ],
    });
    await expect(dialog.getByRole('link', { name: 'Open', ...exact }), 'A stored repository opens instead of tracking again.').toHaveAttribute('href', `#/r/${known.id}`);
    await dialog.getByRole('button', { name: 'Add acme/shop', ...exact }).click();
    await expect.poll(() => rig.track.calls.length).toBe(1);
    expect(rig.track.calls[0]!.body.link, 'A repository from the list is tracked by its SSH link.').toBe('git@github.com:acme/shop.git');
    rig.track.calls[0]!.reply({ repository: tracked });
    await expect(dialog).toHaveCount(0);
    await expect.poll(() => new URL(page.url()).hash).toBe(`#/r/${tracked.id}`);
  });

  siteTest('Settings → Connections connects a GitHub account by its token and removes it', async ({ page, rig }) => {
    await open(page, rig, '/settings?section=connections');
    await expect.poll(() => rig.accounts.calls.length).toBe(1);
    rig.accounts.calls[0]!.reply({ accounts: [] });
    const pane = page.locator('.svc-pane');
    await expect(pane.getByText('Not connected', exact)).toBeVisible();

    await pane.getByRole('button', { name: 'Connect GitHub', ...exact }).click();
    const token = pane.getByLabel('Personal access token', exact);
    await expect(token).toHaveAttribute('type', 'password');
    await token.fill('ghp_fixture_token');
    await pane.getByRole('button', { name: 'Connect', ...exact }).click();
    await expect.poll(() => rig.connect.calls.length).toBe(1);
    expect(rig.connect.calls[0]!.body.token).toBe('ghp_fixture_token');
    expect(rig.connect.calls[0]!.requestKey).toMatch(/^[0-9a-f]{32}$/);
    rig.connect.calls[0]!.refuse(new ConnectError('GitHub refused the token.', Code.InvalidArgument));
    await expect(pane.getByText('GitHub refused the token.', exact)).toBeVisible();

    await token.fill('ghp_second_token');
    await pane.getByRole('button', { name: 'Connect', ...exact }).click();
    await expect.poll(() => rig.connect.calls.length).toBe(2);
    rig.connect.calls[1]!.reply({ account: { login: 'acme', connectedAt: timestampFromMs(Date.now()) } });
    const row = pane.getByRole('row').filter({ hasText: 'acme' });
    await expect(row).toBeVisible();
    await expect(row.getByRole('cell', { name: '1', ...exact }), 'The stored repository of the account counts.').toBeVisible();
    await expect(pane.getByLabel('Personal access token', exact), 'The token field closes once the account is connected.').toHaveCount(0);
    await expect(page.getByText('ghp_second_token')).toHaveCount(0);

    await row.getByRole('button', { name: 'Remove acme', ...exact }).click();
    await page.getByRole('dialog', { name: 'Remove acme?', ...exact }).getByRole('button', { name: 'Remove', ...exact }).click();
    await expect.poll(() => rig.disconnect.calls.length).toBe(1);
    expect(rig.disconnect.calls[0]!.body.login).toBe('acme');
    expect(rig.disconnect.calls[0]!.requestKey).toMatch(/^[0-9a-f]{32}$/);
    rig.disconnect.calls[0]!.reply({});
    await expect(row).toHaveCount(0);
    await expect(pane.getByText('Not connected', exact)).toBeVisible();
  });

  siteTest('a connect without an answer keeps no copy of the token, and the same token replays its key', async ({ page, rig }, info) => {
    test.skip(info.project.name === 'phone', 'The call and the memory are the same on a phone.');
    await open(page, rig, '/settings?section=connections');
    await expect.poll(() => rig.accounts.calls.length).toBe(1);
    rig.accounts.calls[0]!.reply({ accounts: [] });
    const pane = page.locator('.svc-pane');
    // The reply of the first connect does not reach the page, so its outcome is open.
    let drop = true;
    let firstKey: string | undefined;
    await page.route(`${rig.origin}/${ConnectionService.typeName}/ConnectGitHub`, async (route) => {
      if (route.request().method() !== 'POST' || !drop) return route.fallback();
      drop = false;
      firstKey = route.request().headers()['lgtm-request-key'];
      await route.abort('connectionreset');
    });
    // The token is typed key by key, so no script of the test holds it in the page's memory.
    const secret = 'ghp_kept_nowhere_in_the_page_4f1c';
    await pane.getByRole('button', { name: 'Connect GitHub', ...exact }).click();
    await pane.getByLabel('Personal access token', exact).pressSequentially(secret);
    await pane.getByRole('button', { name: 'Connect', ...exact }).click();
    await expect(pane.getByRole('alert')).toBeVisible();
    await pane.getByRole('button', { name: 'Cancel', ...exact }).click();
    await expect(pane.getByLabel('Personal access token', exact)).toHaveCount(0);

    // A heap snapshot collects the garbage first, so only a string that something still holds is in it.
    const cdp = await page.context().newCDPSession(page);
    const chunks: string[] = [];
    cdp.on('HeapProfiler.addHeapSnapshotChunk', ({ chunk }) => { chunks.push(chunk); });
    await cdp.send('HeapProfiler.enable');
    await cdp.send('HeapProfiler.takeHeapSnapshot', { reportProgress: false });
    await cdp.detach();
    expect(chunks.length).toBeGreaterThan(0);
    expect(chunks.join('').includes(secret), 'The page holds the token after the connect ended.').toBe(false);

    await pane.getByRole('button', { name: 'Connect GitHub', ...exact }).click();
    await pane.getByLabel('Personal access token', exact).pressSequentially(secret);
    await pane.getByRole('button', { name: 'Connect', ...exact }).click();
    await expect.poll(() => rig.connect.calls.length).toBe(1);
    expect(firstKey).toMatch(/^[0-9a-f]{32}$/);
    expect(rig.connect.calls[0]!.requestKey).toBe(firstKey);
    rig.connect.calls[0]!.reply({ account: { login: 'acme', connectedAt: timestampFromMs(Date.now()) } });
    await expect(pane.getByRole('row').filter({ hasText: 'acme' })).toBeVisible();
  });
});

probeTest('Repository setup sets up a tracked repository, shows the clone and its failure, and stops the tracking', async ({ page, rig }) => {
  const { id, clientId, harness, result } = claude.choice;
  await open(page, rig, `/r/${tracked.id}`, { id, clientId, harness, result });
  await expect(page.getByRole('heading', { name: 'shop', ...exact })).toBeVisible();
  await expect(page.getByText(tracked.cloneLink!, exact)).toBeVisible();
  await expect(page.getByText('Tracked. On no machine.', exact)).toBeVisible();
  await expect(page.getByText('No harness is signed in on this machine.', exact)).toBeVisible();
  const setUp = page.getByRole('button', { name: 'Set up on Track machine', ...exact });
  await expect(setUp, 'A Claude Code machine login cannot start a repository agent.').toBeDisabled();
  expect(rig.setUp.calls).toHaveLength(0);

  rig.choiceWatch.attempts.at(-1)!.send({ change: { case: 'saved', value: claude.choice } });
  await page.getByLabel('Model', exact).selectOption('opus');
  await page.getByLabel('Effort', exact).selectOption('low');
  await setUp.click();
  await expect.poll(() => rig.setUp.calls.length).toBe(1);
  const call = rig.setUp.calls[0]!;
  expect(call.body).toMatchObject({
    repositoryId: tracked.id, clientId: machine.id, harness: 'claude', modelId: 'opus', effortId: 'low',
    permissionLevel: PermissionLevel.AUTOMATIC_REVIEW,
  });
  expect(call.requestKey).toMatch(/^[0-9a-f]{32}$/);
  call.reply({ operationId: 'clone-operation' });

  const setupAt = timestampFromMs(Date.now());
  const watch = rig.repositoryWatch.attempts.at(-1)!;
  watch.send({ change: { case: 'saved', value: { ...tracked, setup: { clientId: machine.id, state: RepositorySetupState.CLONING, startedAt: setupAt } } } });
  await expect(page.getByText('Cloning on Track machine…', exact)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Stop tracking', ...exact }), 'A clone that runs cannot be untracked.').toBeDisabled();

  watch.send({ change: { case: 'saved', value: {
    ...tracked, setup: { clientId: machine.id, state: RepositorySetupState.FAILED, failure: CloneFailureReason.NAME_EXISTS, startedAt: setupAt },
  } } });
  await expect(page.getByText('A folder named shop already exists on Track machine.', exact)).toBeVisible();
  // A refused repository agent leaves the clone's folder stored, so its reason shows on the repository page instead
  // (repository-page.spec.ts).
  await expect(setUp, 'A failed clone can be set up again.').toBeEnabled();

  await page.getByRole('button', { name: 'Stop tracking', ...exact }).click();
  await page.getByRole('dialog', { name: 'Stop tracking shop?', ...exact }).getByRole('button', { name: 'Stop tracking', ...exact }).click();
  await expect.poll(() => rig.untrack.calls.length).toBe(1);
  expect(rig.untrack.calls[0]!.body.repositoryId).toBe(tracked.id);
  expect(rig.untrack.calls[0]!.requestKey).toMatch(/^[0-9a-f]{32}$/);
  rig.untrack.calls[0]!.reply({});
  await expect(page.locator('[data-gone]'), 'The untracked repository leaves the list at once.').toBeVisible();
});

// Issue 1885: a checkout added while a working branch was checked out can report that branch as the main branch. The
// owner changes it on Repository setup, the server stores it, and the page shows the stored branch.
probeTest('Repository setup shows the main branch and changes it on the server', async ({ page, rig }) => {
  await open(page, rig, `/r/${tracked.id}`);
  const facts = page.locator('.rs-facts');
  await expect(facts.getByText('Main branch', exact)).toBeVisible();
  await expect(facts.getByText('main', exact)).toBeVisible();

  await facts.getByRole('button', { name: 'Change the main branch', ...exact }).click();
  const field = facts.getByLabel('New main branch', exact);
  await expect(field).toHaveValue('main');
  await expect(facts.getByRole('button', { name: 'Make main the main branch', ...exact }), 'The same branch is no change.').toBeDisabled();
  await field.fill('dev..x');
  await facts.getByRole('button', { name: 'Make dev..x the main branch', ...exact }).click();
  await expect.poll(() => rig.mainBranch.calls.length).toBe(1);
  rig.mainBranch.calls[0]!.refuse(new ConnectError('The branch name is invalid.', Code.InvalidArgument));
  await expect(facts.getByRole('alert')).toHaveText('The branch name is invalid.');
  await expect(rig.setUp.calls, 'The change does not submit the set-up around it.').toHaveLength(0);

  await field.fill('dev');
  await field.press('Enter');
  await expect.poll(() => rig.mainBranch.calls.length).toBe(2);
  const call = rig.mainBranch.calls[1]!;
  expect(call.body).toMatchObject({ repositoryId: tracked.id, mainBranch: 'dev' });
  expect(call.requestKey).toMatch(/^[0-9a-f]{32}$/);
  expect(rig.setUp.calls, 'Enter in the field does not submit the set-up.').toHaveLength(0);
  call.reply({ repository: { ...tracked, mainBranch: 'dev' } });
  await expect(page.getByText('The main branch is dev.', exact)).toBeVisible();
  await expect(facts.getByLabel('New main branch', exact)).toHaveCount(0);
  await expect(facts.getByText('dev', exact), 'The reply shows the stored branch at once.').toBeVisible();
});
