// The website findings of the conformance review of stage 1, part 5 (item s1-fix-conform-repos-web).
//
// - m7: the tree shows the repository agent of the repository project that is not archived, and never the agent of an
//   archived one, whatever the order of the records.
// - m8: an archived project's Board offers no "Restore" on a server, because a server has no restore.
// - m9: All projects names each project's phase from the server's stage records, and a dash while it is not known.
//
// The website is the real build. A fixture server stands in for the real server and answers the watches by hand.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, type AgentSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService, type ProjectSchema } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { MoveActor, PhaseScope, SprintLane, WorkService, type WorkflowSchema } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type ProjectRecord = MessageInitShape<typeof ProjectSchema>;
type AgentRecord = MessageInitShape<typeof AgentSchema>;
const exact = { exact: true };
const removedMachine = { id: 'conform-old-machine', name: 'Old machine', state: RunnerState.ONLINE, agentLimit: 4, workspace: '/old' };
const machine = { id: 'conform-machine', name: 'New machine', state: RunnerState.ONLINE, agentLimit: 4, workspace: '/checkouts' };
const folder = { id: 'conform-folder', runnerId: machine.id, resolvedPath: '/checkouts/shop' };
const repository = { id: 'conform-repository', name: 'Shop', mainBranch: 'main', folders: [folder] };
const base = { repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const started = timestampFromMs(Date.UTC(2026, 11, 1, 8));

// The repository project of a removed machine is archived, and its agent failed. The set-up on the new machine made a
// second repository project with a working agent.
const oldRepoProject: ProjectRecord = {
  ...base, id: 'old-repo-project', kind: ProjectKind.REPOSITORY, name: repository.name, goal: 'Read the repository.',
  runnerId: removedMachine.id, folderId: 'old-folder', leadAgentId: 'old-repo-agent', archived: true,
};
const newRepoProject: ProjectRecord = {
  ...base, id: 'new-repo-project', kind: ProjectKind.REPOSITORY, name: repository.name, goal: 'Read the repository.', leadAgentId: 'new-repo-agent',
};
const work = { ...base, kind: ProjectKind.WORK, mergeTarget: 'main' };
const defining: ProjectRecord = { ...work, id: 'defining-project', name: 'Search page', goal: 'Add a search page.', leadAgentId: 'defining-lead', branch: 'lgtm/search-page-a1b2c3' };
const designing: ProjectRecord = { ...work, id: 'designing-project', name: 'Cart totals', goal: 'Fix the cart totals.', leadAgentId: 'designing-lead', branch: 'lgtm/cart-totals-d4e5f6' };
const archived: ProjectRecord = { ...work, id: 'archived-project', name: 'Old docs', goal: 'Rewrite the docs.', leadAgentId: 'archived-lead', branch: 'lgtm/old-docs-0a0b0c', archived: true };

const agent = (project: ProjectRecord, role: AgentRole, state: AgentState): AgentRecord => ({
  id: project.leadAgentId!, name: role === AgentRole.REPOSITORY_AGENT ? 'Repository agent' : 'Project lead', role, projectId: project.id!,
  runnerId: project.runnerId!, harness: 'claude', state, threadRevision: 1n, startedAt: started,
});
const oldRepoAgent = agent(oldRepoProject, AgentRole.REPOSITORY_AGENT, AgentState.FAILED);
const newRepoAgent = agent(newRepoProject, AgentRole.REPOSITORY_AGENT, AgentState.WORKING);

const workflow: MessageInitShape<typeof WorkflowSchema> = {
  version: 1, name: 'Build loop',
  phases: [
    { id: 'define', name: '1 Define', scope: PhaseScope.PROJECT, first: true },
    { id: 'design', name: '2 Design and teams', scope: PhaseScope.PROJECT },
    { id: 'plan', name: '3 Plan', scope: PhaseScope.SPRINT, lane: SprintLane.PLANNED, first: true },
  ],
  moves: [{ fromPhaseId: 'define', toPhaseId: 'design', by: MoveActor.OWNER, label: 'End result agreed' }],
};

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function servePeer(pageOrigin: string) {
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const stages = controlledAgentWatch(WorkService.method.watchProjectStages);
  // A project's page watches its board, its teams, its reviews and its lead's thread. They stay quiet here.
  const quiet = [
    WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts,
    WorkService.method.watchTeams, WorkService.method.watchReviews, AgentService.method.watchThread,
  ].map((method) => controlledAgentWatch(method));
  const workflowReads: string[] = [];
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [removedMachine, machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      router.rpc(WorkService.method.getWorkflow, (body) => {
        workflowReads.push(body.projectId);
        return { workflow };
      });
      for (const endpoint of [projects, agents, stages, ...quiet]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, projects, agents, stages, workflowReads };
}

type Peer = Awaited<ReturnType<typeof servePeer>>;
const conformTest = test.extend<{ peer: Peer & { websiteOrigin: string } }>({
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

// The project's page holds about ten watches, so the fixture speaks HTTP/2 over HTTPS as the stack does.
conformTest.use({ ignoreHTTPSErrors: true });

/** Opens a page of the website and sends the first snapshots of the projects and the agents. */
async function open(page: Page, peer: Peer, path: string, projects: ProjectRecord[], agents: AgentRecord[]) {
  await page.goto(`${peer.websiteOrigin}/#${path}`);
  await expect.poll(() => peer.projects.attempts.length).toBeGreaterThan(0);
  await expect.poll(() => peer.agents.attempts.length).toBeGreaterThan(0);
  peer.projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects } } });
  peer.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents } } });
}
const row = (page: Page, name: string) => page.locator('[data-main] table tbody tr').filter({ has: page.getByRole('link', { name, ...exact }) });
// The columns of All projects are the project, the repository and the stage.
const stageCell = (page: Page, name: string) => row(page, name).locator('td').nth(2);

conformTest('m7: the tree shows the agent of the repository project that is not archived', async ({ page, peer }, info) => {
  test.skip(info.project.name === 'phone', 'A phone shows no tree beside the page.');
  // The archived project comes first in the records, as it does after a machine's removal and a new set-up.
  await open(page, peer, `/r/${repository.id}`, [oldRepoProject, newRepoProject], [oldRepoAgent, newRepoAgent]);
  await page.getByRole('button', { name: 'Expand Shop', ...exact }).click();
  const rows = page.locator('.tree-row.agent').filter({ hasText: 'Repository agent' });
  await expect(rows).toHaveCount(1);
  await expect(rows.getByText('Working', exact), 'The tree shows the new agent, which works.').toBeVisible();
  await expect(rows.getByText('Failed', exact), 'The archived agent failed when its machine was removed.').toHaveCount(0);
});

conformTest('m8: an archived project\'s Board offers no restore on a server', async ({ page, peer }) => {
  await open(page, peer, `/p/${archived.id}/board`, [defining, archived], [agent(defining, AgentRole.PROJECT_LEAD, AgentState.IDLE), agent(archived, AgentRole.PROJECT_LEAD, AgentState.STOPPED)]);
  await expect(page.getByText('This project is archived', exact)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Restore', ...exact })).toHaveCount(0);
});

conformTest('m9: All projects names each project\'s phase from its stage record, and a dash without one', async ({ page, peer }) => {
  await open(page, peer, '/projects', [defining, designing], [
    agent(defining, AgentRole.PROJECT_LEAD, AgentState.IDLE), agent(designing, AgentRole.PROJECT_LEAD, AgentState.WORKING),
  ]);
  await expect(row(page, 'Search page')).toBeVisible();
  await expect.poll(() => peer.stages.calls.length).toBeGreaterThan(0);
  expect(peer.stages.calls.at(-1)!.body.projectId, 'All projects watches the stage of every project.').toBeUndefined();
  // Before the server sends the stages, no row claims a phase.
  await expect(stageCell(page, 'Search page')).toHaveText('—');
  await expect(stageCell(page, 'Cart totals')).toHaveText('—');

  // A project has its stage from the write that created it (issue 1894), so a row names only the phase of a stage record.
  peer.stages.attempts.at(-1)!.send({ change: { case: 'all', value: { stages: [{ id: designing.id!, phaseId: 'design' }] } } });
  await expect(stageCell(page, 'Cart totals')).toHaveText('2 Design and teams');
  await expect(stageCell(page, 'Search page')).toHaveText('—');

  peer.stages.attempts.at(-1)!.send({ change: { case: 'saved', value: { id: defining.id!, phaseId: 'define' } } });
  await expect(stageCell(page, 'Search page')).toHaveText('1 Define');
  expect(peer.workflowReads, 'The phases get their names from each project\'s workflow.').toEqual(expect.arrayContaining([defining.id, designing.id]));

  peer.stages.attempts.at(-1)!.send({ change: { case: 'saved', value: { id: defining.id!, phaseId: 'design' } } });
  await expect(stageCell(page, 'Search page')).toHaveText('2 Design and teams');
});
