// G6 drives the Git controls against typed checkout replies. The paired Go check owns the disposable remote.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import { Code, ConnectError, type ConnectRouter } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { CheckoutKind, FileService, GitRemoteOperation, GitRemoteState, GitService, type OperateGitRemoteRequest } from '@lgtm/api/checkouts';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';
import type {} from './support/git-remote.probe';

const branch = 'lgtm/remote';
const upstream = { remote: 'origin', ref: 'refs/heads/topic' };
const machine = { id: 'git-machine', name: 'Git machine', state: ClientState.ONLINE };
const folder = { id: 'git-folder', clientId: machine.id, resolvedPath: '/fixture/git' };
const repository = { id: 'git-repo', name: 'Git repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'git-project', name: 'Git project', repositoryId: repository.id, folderId: folder.id, leadAgentId: 'git-lead', clientId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id, role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE };
const leadRef = { place: { case: 'agentId', value: lead.id } } as const;
const mainRef = { place: { case: 'folderId', value: folder.id } } as const;

function untilAborted(signal: AbortSignal): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) done();
    else signal.addEventListener('abort', () => done(), { once: true });
  });
}

function fixture() {
  const state = {
    hasUpstream: true, head: 'a'.repeat(40), contents: 'before refresh', historyReads: 0, statusReads: 0,
    holdStatus: undefined as Promise<void> | undefined,
    outcomes: [] as (GitRemoteState | ConnectError)[],
    calls: [] as { body: OperateGitRemoteRequest; key: string | null }[],
  };
  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, FileService.typeName, GitService.typeName],
    }));
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [machine] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [project] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [lead] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAborted(signal);
    });
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts, AgentService.method.watchThread]) {
      controlledAgentWatch(method).register(router);
    }
    router.rpc(FileService.method.listCheckouts, () => ({
      checkouts: [
        { ref: leadRef, label: branch, branch, kind: CheckoutKind.PROJECT, clientId: machine.id, agentId: lead.id, projectId: project.id, online: true },
        { ref: mainRef, label: 'main', branch: 'main', kind: CheckoutKind.MAIN, clientId: machine.id, online: true, readOnly: true },
      ],
    }));
    router.service(GitService, {
      getGitStatus: async ({ checkout }) => {
        const head = state.head;
        state.statusReads++;
        await state.holdStatus;
        const main = checkout?.place.case === 'folderId';
        return { status: {
          branch: main ? 'main' : branch, head, ...(state.hasUpstream && { upstream }),
          changes: [{ path: 'local.txt', index: ' ', worktree: 'M', added: 1, deleted: 1 }],
        } };
      },
      getGitDiff: () => ({ patch: '@@ -1 +1 @@\n-old\n+' + state.contents + '\n' }),
      listCommits: () => {
        state.historyReads++;
        return { commits: [{ hash: state.head, subject: 'Latest change' }] };
      },
      operateGitRemote: (body, context) => {
        state.calls.push({ body, key: context.requestHeader.get('Lgtm-Request-Key') });
        const outcome = state.outcomes.shift();
        if (outcome instanceof ConnectError) throw outcome;
        return { operationId: 'git-operation', state: outcome ?? GitRemoteState.SUCCEEDED, head: body.expectedHead };
      },
    });
  }
  return { state, routes };
}

const gitTest = test.extend<{ gitProbe: boolean; gitSite: { origin: string; state: ReturnType<typeof fixture>['state'] } }>({
  gitProbe: [false, { option: true }],
  gitSite: async ({ page, website, gitProbe }, use) => {
    const web = gitProbe
      ? await serveAgentProbe(fileURLToPath(new URL('./support/git-remote.probe.ts', import.meta.url)))
      : await serveWebsite(website);
    try {
      const { state, routes } = fixture();
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes });
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ origin: web.origin, state });
      } finally {
        try {
          if (gitProbe && !page.isClosed()) await page.evaluate(() => window.gitRemoteProbe?.stop());
        } finally { await peer.stop(); }
      }
    } finally { await web.stop(); }
  },
});

gitTest.use({ ignoreHTTPSErrors: true });

const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });

gitTest('Refresh Git reloads status, history and the selected diff with the same change list', async ({ page, gitSite }) => {
  const { origin, state } = gitSite;
  await page.goto(`${origin}/#/p/${project.id}/git`);
  await button(page, 'local.txt').click();
  await expect(page.locator('table.diff')).toContainText('before refresh');
  const before = state.statusReads;
  state.contents = 'after refresh';
  await button(page, 'Refresh Git').click();
  await expect(page.locator('table.diff')).toContainText('after refresh');
  expect(state.statusReads).toBeGreaterThan(before);
  expect(state.historyReads).toBeGreaterThan(0);
  expect(state.calls).toHaveLength(0);
});

gitTest('Remote Git retains the shown request after a lost response and refreshes after settlement', async ({ page, gitSite }) => {
  const { origin, state } = gitSite;
  await page.goto(`${origin}/#/p/${project.id}/git`);
  await expect(page.getByText(upstream.ref, { exact: false })).toBeVisible();
  const head = state.head;
  state.outcomes.push(
    new ConnectError('Fixture timed out.', Code.DeadlineExceeded),
    new ConnectError('The machine cannot check the receipt yet.', Code.FailedPrecondition),
    GitRemoteState.PENDING,
    GitRemoteState.PROTECTED,
  );
  await button(page, 'Push').click();
  const recheck = button(page, 'Check result');
  await expect(recheck).toBeEnabled();
  await expect(button(page, 'Fetch')).toBeDisabled();
  state.head = 'b'.repeat(40);
  await button(page, 'Refresh Git').click();
  await expect(recheck).toBeEnabled();
  const reads = state.historyReads;
  await recheck.click();
  await expect.poll(() => state.calls.length).toBe(2);
  await expect(recheck).toBeEnabled();
  await recheck.click();
  await expect(page.getByRole('alert').filter({ hasText: 'protected' })).toBeVisible();
  expect(state.calls).toHaveLength(4);
  expect(state.calls[0]?.key).toBeTruthy();
  expect(state.calls[0]?.body).toMatchObject({
    checkout: leadRef, operation: GitRemoteOperation.PUSH, expectedBranch: branch, expectedHead: head, upstream,
  });
  expect(state.calls[1]).toEqual(state.calls[0]);
  expect(state.calls[2]).toEqual(state.calls[0]);
  expect(state.calls[3]).toEqual(state.calls[0]);
  await expect.poll(() => state.historyReads).toBeGreaterThan(reads);
  await expect(button(page, 'Pull')).toBeEnabled();
  await button(page, 'Pull').click();
  await expect.poll(() => state.calls.length).toBe(5);
  expect(state.calls[4]?.key).not.toBe(state.calls[0]?.key);
  expect(state.calls[4]?.body).toMatchObject({ operation: GitRemoteOperation.PULL, expectedHead: state.head });
});

gitTest('Main checkout offers local refresh and a branch without upstream shows the reason', async ({ page, gitSite }) => {
  const { origin, state } = gitSite;
  state.hasUpstream = false;
  await page.goto(`${origin}/#/p/${project.id}/git`);
  await expect(page.getByText('No configured upstream.', { exact: true })).toBeVisible();
  await expect(button(page, 'Fetch')).toBeDisabled();
  await page.getByRole('button', { name: 'Choose a worktree' }).click();
  await page.getByRole('menuitemradio', { name: /^main\b/ }).click();
  await expect(button(page, 'Refresh Git')).toBeEnabled();
  await expect(button(page, 'Fetch')).toHaveCount(0);
  expect(state.calls).toHaveLength(0);
});

gitTest.describe('Checkout reads', () => {
  gitTest.use({ gitProbe: true });
  gitTest('refresh reads again after an earlier status request settles', async ({ page, gitSite }) => {
    const { origin, state } = gitSite;
    const key = 'a:' + lead.id;
    await page.goto(origin);
    await expect.poll(() => page.evaluate(() => window.gitRemoteProbe?.ready())).toBe(true);

    let release!: () => void;
    state.holdStatus = new Promise<void>((done) => { release = done; });
    try {
      await page.evaluate((key) => { void window.gitRemoteProbe.loadStatus(key); }, key);
      await expect.poll(() => state.statusReads).toBe(1);
      state.head = 'b'.repeat(40);
      await page.evaluate((key) => { void window.gitRemoteProbe.refreshGit(key); }, key);
    } finally {
      state.holdStatus = undefined;
      release();
    }
    await expect.poll(() => page.evaluate((key) => window.gitRemoteProbe.head(key), key)).toBe(state.head);
    expect(state.statusReads).toBe(2);
    expect(state.historyReads).toBe(1);
    expect(state.calls).toHaveLength(0);
  });
});
