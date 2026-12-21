// Issue 1864: a browser keeps at most six HTTP/1.1 connections to one server, and each open watch holds one. The
// shell holds seven watches on a server that offers requests, and the bell adds the account usage and one watch of
// reviews for each project, so the owner's calls waited without end. A server that offers StreamService carries
// every watch of the page on one shared stream, and the calls are answered. The fixture holds every watch open, as
// the real server does, because a watch that fails at once frees its connection and hides the count.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import type { ConnectRouter } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, PermissionLevel, type AgentSchema } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectKind, ProjectMergeState, ProjectService, type ProjectSchema, type RepositorySchema } from '@lgtm/api/projects';
import { RequestService } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { StreamService } from '@lgtm/api/streams';
import { UsageService } from '@lgtm/api/usage';
import { WorkService } from '@lgtm/api/work';
import { expect, type Request } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';
import { sharedStreams } from './support/shared-streams';

type ProjectRecord = MessageInitShape<typeof ProjectSchema>;
type AgentRecord = MessageInitShape<typeof AgentSchema>;
const exact = { exact: true };
const machine = { id: 'shared-machine', name: 'Shared machine', state: ClientState.ONLINE, agentLimit: 6, workspace: '/checkouts' };
const folder = { id: 'shared-folder', clientId: machine.id, resolvedPath: '/checkouts/shop' };
const repository: MessageInitShape<typeof RepositorySchema> = { id: 'shared-repository', name: 'Shop', mainBranch: 'main', folders: [folder] };
const repoProject: ProjectRecord = {
  id: 'shared-repo-project', kind: ProjectKind.REPOSITORY, name: 'Shop', goal: 'Read the repository.', repositoryId: repository.id!,
  folderId: folder.id, clientId: machine.id, leadAgentId: 'shared-repo-agent',
};
const searchProject: ProjectRecord = {
  id: 'shared-search', kind: ProjectKind.WORK, name: 'Search page', goal: 'Add a search page.', repositoryId: repository.id!,
  folderId: folder.id, clientId: machine.id, leadAgentId: 'shared-search-lead', branch: 'lgtm/search-page', mergeTarget: 'main',
  merge: { state: ProjectMergeState.WAITING_FOR_OWNER, target: 'main', requestedAt: timestampFromMs(Date.UTC(2026, 11, 1, 9)) },
};
const agent = (id: string, project: ProjectRecord, role: AgentRole): AgentRecord => ({
  id, name: role === AgentRole.REPOSITORY_AGENT ? 'Repository agent' : 'Project lead', role, projectId: project.id!, clientId: machine.id,
  harness: 'claude', state: AgentState.IDLE, threadRevision: 1n, startedAt: timestampFromMs(Date.UTC(2026, 11, 1, 8)),
});

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function servePeer(pageOrigin: string) {
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const approve = controlledAgentUnary(ProjectService.method.approveMerge);
  const baseBranch = controlledAgentUnary(ProjectService.method.readBaseBranch);
  const watches = (router: ConnectRouter) => {
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [machine] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAborted(signal);
    });
    router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { requests: [] } } };
      await untilAborted(signal);
    });
    router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { settings: [{ leadLevel: PermissionLevel.AUTOMATIC_REVIEW, workerLevel: PermissionLevel.AUTOMATIC_REVIEW }] } } };
      await untilAborted(signal);
    });
    router.rpc(UsageService.method.watchAccountUsage, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { accounts: [] } } };
      await untilAborted(signal);
    });
    // The bell's reviews, a project's stages and a lead's thread stay open without a first answer.
    router.rpc(WorkService.method.watchReviews, async function* (_, { signal }) { await untilAborted(signal); });
    router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) { await untilAborted(signal); });
    router.rpc(AgentService.method.watchThread, async function* (_, { signal }) { await untilAborted(signal); });
    for (const endpoint of [projects, agents, sprints]) endpoint.register(router);
  };
  const shared = sharedStreams(watches, [ClientService, ProjectService, AgentService, RequestService, WorkService, UsageService]);
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, RequestService.typeName, UsageService.typeName, StreamService.typeName],
      }));
      watches(router);
      shared.register(router);
      for (const endpoint of [approve, baseBranch]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, projects, agents, approve, baseBranch, shared };
}

test('every page shares one stream among the watches of the shell, the bell and the page, so the owner\'s calls are answered', async ({ page, website }) => {
  const web = await serveWebsite(website);
  const peer = await servePeer(web.origin);
  try {
    const allowed = new Set([web.origin, peer.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    // The calls of the page to the server that have not finished. A watch stays here while it is open.
    const open = new Set<Request>();
    let most = 0;
    page.on('request', (request) => {
      if (request.method() !== 'POST' || !request.url().startsWith(peer.origin + '/')) return;
      open.add(request);
      most = Math.max(most, open.size);
    });
    const finish = (request: Request) => { open.delete(request); };
    page.on('requestfinished', finish);
    page.on('requestfailed', finish);

    await page.goto(`${web.origin}/#/r/${repository.id}/center`);
    await expect.poll(() => peer.projects.attempts.length).toBeGreaterThan(0);
    await expect.poll(() => peer.agents.attempts.length).toBeGreaterThan(0);
    peer.projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects: [repoProject, searchProject] } } });
    peer.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [agent('shared-repo-agent', repoProject, AgentRole.REPOSITORY_AGENT), agent('shared-search-lead', searchProject, AgentRole.PROJECT_LEAD)] } } });

    await expect.poll(() => peer.baseBranch.calls.length, 'The read of the base branch reaches the server.').toBe(1);
    peer.baseBranch.calls[0]!.reply({ commits: [], branchMissing: false });
    const needs = page.getByRole('region', { name: 'Open requests', ...exact });
    await needs.getByRole('button', { name: 'Approve the merge of Search page', ...exact }).click();
    await expect.poll(() => peer.approve.calls.length, 'The approval reaches the server beside the watches of the shell and the bell.').toBe(1);
    peer.approve.calls[0]!.reply({ project: { ...searchProject, merge: { ...searchProject.merge!, state: ProjectMergeState.MERGING, approved: true } } });
    await expect(page.getByText('Merge approved.', exact)).toBeVisible();

    for (const watch of [ClientService.method.watchClients, ProjectService.method.watchRepositories, ProjectService.method.watchProjects,
      AgentService.method.watchAgents, AgentService.method.watchHarnessChoices, RequestService.method.watchRequests, RequestService.method.watchPermissionSettings,
      UsageService.method.watchAccountUsage, WorkService.method.watchReviews]) {
      expect(peer.shared.started, `${watch.name} runs on the shared stream.`).toContain(`/${watch.parent.typeName}/${watch.name}`);
    }
    expect(peer.shared.open(), 'The page holds one shared stream.').toBe(1);
    // Starting the watches sends a short burst of calls, so the count that matters is what stays open.
    await expect.poll(() => open.size, `The repository page holds few connections; at most ${most} calls were open at once.`).toBeLessThanOrEqual(2);

    // A project page adds its stages and its lead's thread, and still holds one stream.
    await page.evaluate((id) => { location.hash = '#/p/' + id; }, searchProject.id!);
    await expect.poll(() => peer.shared.started, 'The project page watches its stages on the shared stream.').toContain(`/${WorkService.typeName}/${WorkService.method.watchProjectStages.name}`);
    expect(peer.shared.open(), 'The project page holds one shared stream.').toBe(1);
    await expect.poll(() => open.size, 'The project page holds few connections.').toBeLessThanOrEqual(2);
  } finally {
    await peer.close();
    await web.stop();
  }
});
