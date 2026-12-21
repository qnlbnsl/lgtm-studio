// Item s1-repo-W4 of stage 1: the trends of a repository's command center on a real server. The website counts the
// repository's merged projects by week from the projects it watches, its merged sprints by week from the repository's
// board, and its usage by project from the Usage service's breakdown of the last 30 days.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, type AgentSchema } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectKind, ProjectMergeState, ProjectService, type ProjectSchema, type RepositorySchema } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { UsageDimension, UsageService } from '@lgtm/api/usage';
import { SprintLane, WorkService, type SprintSchema } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type ProjectRecord = MessageInitShape<typeof ProjectSchema>;
type AgentRecord = MessageInitShape<typeof AgentSchema>;
type RepositoryRecord = MessageInitShape<typeof RepositorySchema>;
type SprintRecord = MessageInitShape<typeof SprintSchema>;
const exact = { exact: true };
const DAY = 86_400_000;
const machine = { id: 'trend-machine', name: 'Trend machine', state: ClientState.ONLINE, agentLimit: 6, workspace: '/checkouts' };
const folder = { id: 'trend-folder', clientId: machine.id, resolvedPath: '/checkouts/shop' };
const repository: RepositoryRecord = { id: 'trend-repository', name: 'Shop', mainBranch: 'main', remote: 'github.com/acme/shop', folders: [folder] };
const work = { repositoryId: repository.id!, folderId: folder.id, clientId: machine.id, kind: ProjectKind.WORK, mergeTarget: 'main' };
const repoProject: ProjectRecord = {
  id: 'repo-project', kind: ProjectKind.REPOSITORY, name: repository.name!, goal: 'Read the repository.', repositoryId: repository.id!,
  folderId: folder.id, clientId: machine.id, leadAgentId: 'repo-agent',
};

/** The projects of the repository, with their merges at times that the test sets relative to its own clock. */
function projectsAt(now: number): ProjectRecord[] {
  return [
    repoProject,
    {
      ...work, id: 'docs-project', name: 'Docs pass', goal: 'Rewrite the docs.', leadAgentId: 'docs-lead', branch: 'lgtm/docs-pass-0a0b0c',
      merge: { state: ProjectMergeState.MERGED, target: 'main', mergeCommit: 'f00dfeed', mergedAt: timestampFromMs(now - 60_000) },
    },
    {
      ...work, id: 'cart-project', name: 'Cart totals', goal: 'Fix the cart totals.', leadAgentId: 'cart-lead', branch: 'lgtm/cart-totals-d4e5f6',
      archived: true, merge: { state: ProjectMergeState.MERGED, target: 'main', mergeCommit: 'c0ffee12', mergedAt: timestampFromMs(now - 15 * DAY) },
    },
    {
      ...work, id: 'search-project', name: 'Search page', goal: 'Add a search page.', leadAgentId: 'search-lead', branch: 'lgtm/search-page-a1b2c3',
      merge: { state: ProjectMergeState.REFUSED, target: 'main' },
    },
  ];
}
const started = timestampFromMs(Date.UTC(2026, 11, 1, 8));
const agent = (id: string, projectId: string, role: AgentRole): AgentRecord => ({
  id, name: role === AgentRole.REPOSITORY_AGENT ? 'Repository agent' : 'Project lead', role, projectId, clientId: machine.id,
  harness: 'claude', state: AgentState.IDLE, threadRevision: 1n, startedAt: started,
});
const agents = [
  agent('repo-agent', 'repo-project', AgentRole.REPOSITORY_AGENT), agent('docs-lead', 'docs-project', AgentRole.PROJECT_LEAD),
  agent('cart-lead', 'cart-project', AgentRole.PROJECT_LEAD), agent('search-lead', 'search-project', AgentRole.PROJECT_LEAD),
];

/** The sprints of the repository's board. Three entered Done at different times, and one is still in progress. */
function sprintsAt(now: number): SprintRecord[] {
  const sprint = (id: string, projectId: string, number: number, lane: SprintLane, entered: number): SprintRecord => ({
    id, projectId, number, label: `S${number}`, name: `Sprint ${number}`, goal: 'A goal.', phaseId: lane === SprintLane.DONE ? 'done' : 'build',
    lane, createdAt: timestampFromMs(entered - DAY), phaseEnteredAt: timestampFromMs(entered),
  });
  return [
    sprint('sprint-1', 'docs-project', 1, SprintLane.DONE, now - 60_000),
    sprint('sprint-2', 'cart-project', 1, SprintLane.DONE, now - 15 * DAY),
    sprint('sprint-3', 'search-project', 1, SprintLane.DONE, now - 40 * DAY),
    sprint('sprint-4', 'search-project', 2, SprintLane.IN_PROGRESS, now - 60_000),
    sprint('sprint-5', 'docs-project', 2, SprintLane.DONE, now - 120 * DAY),
  ];
}

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function servePeer(pageOrigin: string) {
  const projectWatch = controlledAgentWatch(ProjectService.method.watchProjects);
  const agentWatch = controlledAgentWatch(AgentService.method.watchAgents);
  const baseBranch = controlledAgentUnary(ProjectService.method.readBaseBranch);
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const usage = controlledAgentUnary(UsageService.method.getUsage);
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, UsageService.typeName],
      }));
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      for (const endpoint of [projectWatch, agentWatch, baseBranch, sprints, usage]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, projects: projectWatch, agents: agentWatch, baseBranch, sprints, usage };
}

type Peer = Awaited<ReturnType<typeof servePeer>>;
const trendTest = test.extend<{ peer: Peer & { websiteOrigin: string } }>({
  peer: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const peer = await servePeer(web.origin);
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ ...peer, websiteOrigin: web.origin });
      } finally {
        await peer.close();
      }
    } finally {
      await web.stop();
    }
  },
});

/** Opens the command center, sends the projects and the agents, and answers the read of the base branch at once. */
async function openCenter(page: Page, peer: Peer, now: number) {
  await page.goto(`${peer.websiteOrigin}/#/r/${repository.id}/center`);
  await expect.poll(() => peer.projects.attempts.length).toBeGreaterThan(0);
  await expect.poll(() => peer.agents.attempts.length).toBeGreaterThan(0);
  peer.projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects: projectsAt(now) } } });
  peer.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents } } });
  await expect.poll(() => peer.baseBranch.calls.length).toBe(1);
  peer.baseBranch.calls[0]!.reply({ commits: [], branchMissing: false });
}
const widget = (page: Page, name: string) => page.getByRole('region', { name, ...exact });

trendTest('the command center counts merged sprints and merged projects of the last 4 weeks', async ({ page, peer }) => {
  const now = Date.now();
  await openCenter(page, peer, now);
  await expect.poll(() => peer.sprints.attempts.length).toBeGreaterThan(0);
  expect(peer.sprints.calls[0]!.body.scope).toEqual({ case: 'repositoryId', value: repository.id });
  peer.sprints.attempts.at(-1)!.send({ change: { case: 'all', value: { sprints: sprintsAt(now) } } });

  const sprints = widget(page, 'Sprints merged');
  await expect(sprints.locator('.cc-fig .k')).toHaveText('Last 4 weeks');
  await expect(sprints.locator('.cc-fig .v'), 'Two sprints entered Done in the last 4 weeks.').toHaveText('2');
  await expect(sprints.locator('.cc-fig .d'), 'One sprint entered Done in the 4 weeks before.').toHaveText('1 more than the 4 weeks before');
  await expect(sprints.locator('.cc-bars i'), 'The bars show the last 8 weeks.').toHaveCount(8);

  const merged = widget(page, 'Projects merged');
  await expect(merged.locator('.cc-fig .v'), 'An archived project still counts, and a refused merge does not.').toHaveText('2');
  await expect(merged.locator('.cc-fig .d')).toHaveText('2 more than the 4 weeks before');
  await expect(page.getByText('not connected', { exact: false }).filter({ visible: true }), 'Only full runs have no record yet.').toHaveCount(1);
});

trendTest('the command center shows the usage of each project of the repository in the last 30 days', async ({ page, peer }) => {
  const now = Date.now();
  await openCenter(page, peer, now);
  await expect.poll(() => peer.usage.calls.length).toBe(1);
  const first = peer.usage.calls[0]!;
  expect(first.body.groupBy).toBe(UsageDimension.PROJECT);
  expect(first.body.filters).toEqual([]);
  const from = Number(first.body.from!.seconds) * 1000; const until = Number(first.body.until!.seconds) * 1000;
  expect(until - from, 'The period is 30 calendar days.').toBeGreaterThanOrEqual(29 * DAY);
  expect(until - from).toBeLessThanOrEqual(31 * DAY);
  expect(until).toBeGreaterThan(now);
  first.reply({
    groups: [
      { key: 'other-project', label: 'Another repository', amount: { tokens: 9_000_000n } },
      { key: 'docs-project', label: 'Docs pass', amount: { tokens: 1_200_000n } },
      { key: '', label: '', amount: { tokens: 70_000n } },
    ],
    nextPageToken: 'page-2',
  });
  await expect.poll(() => peer.usage.calls.length, 'A second page is read.').toBe(2);
  expect(peer.usage.calls[1]!.body.pageToken).toBe('page-2');
  peer.usage.calls[1]!.reply({
    groups: [
      { key: 'cart-project', label: 'Cart totals', amount: { tokens: 300_000n } },
      { key: 'repo-project', label: 'Shop', amount: { tokens: 50_000n } },
    ],
    nextPageToken: '',
  });

  const usage = widget(page, 'Usage by project');
  await expect(usage.locator('.cc-fig .k')).toHaveText('Tokens, last 30 days');
  await expect(usage.locator('.cc-fig .v'), 'Only the projects of the repository count.').toHaveText('1.6M');
  const rows = usage.locator('.cc-shares li');
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(0).getByRole('link', { name: 'Docs pass', ...exact })).toHaveAttribute('href', '#/p/docs-project/center');
  await expect(rows.nth(0).locator('b')).toHaveText('1.2M');
  await expect(rows.nth(1).getByRole('link', { name: 'Cart totals', ...exact })).toBeVisible();
  await expect(rows.nth(1).locator('b')).toHaveText('300K');
  await expect(rows.nth(2).getByRole('link', { name: 'Repository agent', ...exact })).toHaveAttribute('href', `#/r/${repository.id}`);
  await expect(rows.nth(2).locator('b')).toHaveText('50K');
  await expect(usage.getByText('Another repository', exact)).toHaveCount(0);
});

trendTest('a refused read of the usage shows the server sentence', async ({ page, peer }) => {
  await openCenter(page, peer, Date.now());
  await expect.poll(() => peer.usage.calls.length).toBe(1);
  peer.usage.calls[0]!.refuse(new ConnectError('The usage of the period cannot be read.', Code.Unavailable));
  const usage = widget(page, 'Usage by project');
  await expect(usage.getByRole('alert')).toHaveText('The usage of the period cannot be read.');
});
