// Team leads in the website's agents, and the tasks and statements that a message names in a conversation
// (stage 1, item s1-web-after).
//
// The website is the real build. It connects to a fixture server through its own discovery and
// watches. The fixture answers WorkService and AgentService by hand, so each check sees the records
// that the website shows.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, ThreadItemKind, type ThreadItemSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  MoveActor, PhaseScope, SprintLane, SprintPriority, TaskKind, TaskState, WorkService, WorkerComplexity,
  type ProjectStageSchema, type SprintSchema, type TaskSchema, type TeamSchema, type WorkflowSchema,
} from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const hour = 60 * 60_000;
const now = Date.now();

const machine = { id: 'tl-machine', name: 'Leads machine', state: RunnerState.ONLINE, agentLimit: 6 };
const folder = { id: 'tl-folder', runnerId: machine.id, resolvedPath: '/fixture/leads' };
const repository = { id: 'tl-repo', name: 'Leads repository', folders: [folder] };
const project = {
  id: 'tl-project', name: 'Leads project', goal: 'Run two teams.', leadAgentId: 'tl-lead',
  repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const root = `/p/${project.id}`;
const agentBase = { projectId: project.id, runnerId: machine.id, harness: 'claude', threadRevision: 1n };
const lead = { ...agentBase, id: project.leadAgentId, name: 'Project lead', role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, teamId: 'tl-team-0' };
const builder = { ...agentBase, id: 'tl-builder', name: 'Builder 1', role: AgentRole.BUILDER, state: AgentState.WORKING, startedByAgentId: lead.id, teamId: 'tl-team-0' };
const teamLead = { ...agentBase, id: 'tl-team-lead', name: 'Team lead 1', role: AgentRole.TEAM_LEAD, state: AgentState.WORKING, startedByAgentId: lead.id, teamId: 'tl-team-1' };
// A worker of the team lead, and a reviewer that the project lead started for the team.
const teamBuilder = { ...agentBase, id: 'tl-team-builder', name: 'Builder 2', role: AgentRole.BUILDER, state: AgentState.WORKING, startedByAgentId: teamLead.id, teamId: 'tl-team-1' };
const teamReviewer = { ...agentBase, id: 'tl-team-reviewer', name: 'Reviewer 1', role: AgentRole.REVIEWER, state: AgentState.IDLE, startedByAgentId: lead.id, teamId: 'tl-team-1' };
// A worker of a team lead that is not in the project is no agent of the project.
const stray = { ...agentBase, id: 'tl-stray', name: 'Stray builder', role: AgentRole.BUILDER, state: AgentState.WORKING, startedByAgentId: 'tl-other-lead', teamId: 'tl-team-9' };

const workflow: MessageInitShape<typeof WorkflowSchema> = {
  version: 1, name: 'Build loop',
  phases: [
    { id: 'define', name: '1 Define', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED, first: true },
    { id: 'design', name: '2 Design and teams', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED },
    { id: 'plan', name: '3 Plan', scope: PhaseScope.SPRINT, lane: SprintLane.PLANNED, first: true },
    { id: 'build', name: '4 Build', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS },
    { id: 'done', name: 'Done', scope: PhaseScope.SPRINT, lane: SprintLane.DONE },
  ],
  moves: [
    { fromPhaseId: 'define', toPhaseId: 'design', by: MoveActor.OWNER, gate: 'end_result_agreed', label: 'End result agreed' },
    { fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.LEAD, label: 'Plans agreed' },
    { fromPhaseId: 'build', toPhaseId: 'done', by: MoveActor.LEAD, label: 'Built' },
  ],
};

const stage: MessageInitShape<typeof ProjectStageSchema> = {
  id: project.id, phaseId: 'design', phaseEnteredAt: timestampFromMs(now - 3 * hour),
  endResult: {
    goal: project.goal, revision: 1, agreed: true, agreedRevision: 1,
    statements: [{ number: 1, text: 'Each team has its own lead.' }, { number: 2, text: 'A message names its tasks.' }],
  },
};
const sprint: MessageInitShape<typeof SprintSchema> = {
  id: 'tl-sprint-1', projectId: project.id, number: 1, label: '1', name: 'Two teams', goal: 'Start two teams.',
  phaseId: 'build', lane: SprintLane.IN_PROGRESS, priority: SprintPriority.NORMAL, rank: 1n, teamId: 'tl-team-1', statements: [1, 2],
  taskCounts: { claimed: 1, queued: 1 }, createdAt: timestampFromMs(now - 3 * hour), phaseEnteredAt: timestampFromMs(now - 2 * hour),
};
const tasks: MessageInitShape<typeof TaskSchema>[] = [
  { id: 'tl-task-1', projectId: project.id, sprintId: sprint.id, number: 1, label: '1.1', title: 'Start the team lead', kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM, state: TaskState.CLAIMED, holderAgentId: teamBuilder.id },
  { id: 'tl-task-2', projectId: project.id, sprintId: sprint.id, number: 2, label: '1.2', title: 'Name the tasks in a message', kind: TaskKind.BUILD, complexity: WorkerComplexity.LOW, state: TaskState.QUEUED },
];
const teams: MessageInitShape<typeof TeamSchema>[] = [
  { id: 'tl-team-0', projectId: project.id, name: project.name, leadAgentId: lead.id, createdAt: timestampFromMs(now - 3 * hour) },
  { id: 'tl-team-1', projectId: project.id, name: 'Team 1', leadAgentId: teamLead.id, branch: 'lgtm/team-1-a1b2c3', sprintIds: [sprint.id], createdAt: timestampFromMs(now - 2 * hour) },
];

type Item = MessageInitShape<typeof ThreadItemSchema>;
type Reference = NonNullable<Item['references']>[number];
const taskRef = (id: string): Reference => ({ target: { case: 'taskId', value: id } });
const statementRef = (n: number): Reference => ({ target: { case: 'statementNumber', value: n } });
const message = (number: bigint, value: string, references: Reference[]): Item =>
  ({ number, turn: number, threadRevision: number, kind: ThreadItemKind.USER, content: { case: 'text', value }, references });

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const stages = controlledAgentWatch(WorkService.method.watchProjectStages);
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const taskWatch = controlledAgentWatch(WorkService.method.watchTasks);
  const teamWatch = controlledAgentWatch(WorkService.method.watchTeams);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  // The page holds several watches, so the fixture speaks HTTP/2 as the stack does.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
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
        yield { change: { case: 'all', value: { agents: [lead, builder, teamLead, teamBuilder, teamReviewer, stray] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      router.rpc(WorkService.method.getWorkflow, () => ({ workflow }));
      for (const endpoint of [stages, sprints, taskWatch, teamWatch, thread]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, stages, sprints, tasks: taskWatch, teams: teamWatch, thread };
}

type Rig = Awaited<ReturnType<typeof peer>> & { site: string };
const leadsTest = test.extend<{ rig: Rig }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, site: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});
leadsTest.use({ ignoreHTTPSErrors: true });

/** Answers every attempt of the project's stage, sprints and tasks that the page opened so far. */
async function answer(rig: Rig) {
  await expect.poll(() => rig.stages.attempts.length).toBeGreaterThan(0);
  for (const attempt of rig.stages.attempts) attempt.send({ change: { case: 'all', value: { stages: [stage] } } });
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  for (const attempt of rig.sprints.attempts) attempt.send({ change: { case: 'all', value: { sprints: [sprint] } } });
  await expect.poll(() => rig.tasks.attempts.length).toBeGreaterThan(0);
  for (const attempt of rig.tasks.attempts) attempt.send({ change: { case: 'all', value: { tasks } } });
}

async function threadOf(rig: Rig, agentId: string) {
  await expect.poll(() => rig.thread.calls.some(({ body }) => body.agentId === agentId), { message: `The thread watch of ${agentId}.` }).toBe(true);
  return rig.thread.attempts[rig.thread.calls.findIndex(({ body }) => body.agentId === agentId)]!;
}

/** Follows a link inside the website, so the open watches stay. */
const move = (page: Page, path: string) => page.evaluate((to) => { location.hash = '#' + to; }, path);

leadsTest('a team lead and its workers belong to their project, their team and the switch between leads', async ({ page, rig }, info) => {
  leadsTest.skip(info.project.name === 'phone', 'The phone shows the same widgets and tables in one column; the desktop run covers the records.');
  await page.goto(`${rig.site}/#${root}/center`);
  await answer(rig);

  // The Command center lists the team lead and the team lead's worker beside the project lead's workers. The stopped
  // reviewer comes after the workers that still run.
  const workers = page.getByRole('region', { name: 'Workers', ...exact });
  await expect(workers.locator('.cc-row strong')).toHaveText(['Builder 1', 'Team lead 1', 'Builder 2', 'Reviewer 1']);
  await expect(workers.getByRole('link', { name: /Builder 2/ })).toHaveAttribute('href', `#${root}/conversation/${teamBuilder.id}`);
  await expect(workers.getByRole('link', { name: /Team lead 1/ })).toContainText('Team lead');

  // The switch between leads offers the team lead, and the team lead takes the conversation's column.
  await page.getByRole('button', { name: 'Switch lead. Current: Project lead', ...exact }).click();
  await expect(page.getByRole('menuitemradio')).toHaveText(['Project lead', 'Team lead 1']);
  await page.getByRole('menuitemradio', { name: 'Team lead 1', ...exact }).click();
  await threadOf(rig, teamLead.id);
  await expect(page.getByRole('button', { name: 'Switch lead. Current: Team lead 1', ...exact })).toBeVisible();

  // The team's page lists its lead, the lead's worker and the agent that names the team, and opens the lead.
  await move(page, `${root}/team/tl-team-1`);
  await expect.poll(() => rig.teams.attempts.length).toBeGreaterThan(0);
  rig.teams.attempts.at(-1)!.send({ change: { case: 'all', value: { teams } } });
  const team = page.locator('.page').filter({ has: page.getByRole('heading', { name: 'Team 1', ...exact }) });
  const members = team.getByRole('table', { name: 'Agents of the team', ...exact });
  await expect(members.getByRole('row').filter({ hasText: 'Team lead 1' })).toHaveCount(1);
  await expect(members.getByRole('row').filter({ hasText: 'Builder 2' })).toHaveCount(1);
  await expect(members.getByRole('row').filter({ hasText: 'Reviewer 1' })).toHaveCount(1);
  await expect(members.getByRole('row').filter({ hasText: 'Builder 1' })).toHaveCount(0);
  await expect(team.getByRole('link', { name: 'Open the lead', ...exact })).toHaveAttribute('href', `#${root}/conversation/${teamLead.id}`);
  await expect(page.getByText('Stray builder')).toHaveCount(0);
});

leadsTest('a message shows the tasks and statements that it names, in the lead\'s column and on a worker\'s page', async ({ page, rig }, info) => {
  leadsTest.skip(info.project.name === 'phone', 'The phone draws the same rows; the desktop run covers both layouts.');
  await page.goto(`${rig.site}/#${root}/end-result`);
  await answer(rig);
  const toggle = page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
  await expect(toggle).toBeVisible();
  if (await toggle.getAttribute('aria-pressed') === 'false') await toggle.click();
  const column = page.getByRole('region', { name: lead.name, ...exact });
  await expect(column).toBeVisible();

  const leadThread = await threadOf(rig, lead.id);
  leadThread.send({ change: { case: 'all', value: { threadRevision: 1n, items: [
    message(1n, 'Start with these.', [taskRef('tl-task-2'), statementRef(2), taskRef('tl-gone-task')]),
  ] } } });
  const row = column.locator('.mc-msg.mine').filter({ hasText: 'Start with these.' });
  const refs = row.getByRole('link');
  await expect(refs).toHaveText(['1.2', 'Statement 2', 'Task']);
  await expect(refs.nth(0)).toHaveAttribute('href', `#${root}/sprint/${sprint.id}/tasks/tl-task-2`);
  await expect(refs.nth(0)).toHaveAttribute('title', 'Name the tasks in a message');
  await expect(refs.nth(1)).toHaveAttribute('href', `#${root}/end-result`);
  await expect(refs.nth(1)).toHaveAttribute('title', 'A message names its tasks.');
  await expect(refs.nth(2)).toHaveAttribute('href', `#${root}/task/tl-gone-task`);

  // The statement opens on the End result.
  await refs.nth(1).click();
  await expect(page.locator(`#mc-st-${project.id}-2`)).toHaveClass(/mc-flash/);

  // A worker's page draws the references under the message too.
  await move(page, `${root}/conversation/${teamBuilder.id}`);
  // The conversation column holds the worker's conversation, and both carry the worker's name; the inner one is the thread.
  const conversation = page.getByRole('region', { name: teamBuilder.name, ...exact }).last();
  await expect(conversation).toBeVisible();
  const workerThread = await threadOf(rig, teamBuilder.id);
  workerThread.send({ change: { case: 'all', value: { threadRevision: 1n, items: [
    message(1n, 'Take this task.', [taskRef('tl-task-1')]),
  ] } } });
  const workerRow = conversation.locator('.msg.mine').filter({ hasText: 'Take this task.' });
  await expect(workerRow.getByRole('link', { name: '1.1', ...exact })).toHaveAttribute('href', `#${root}/sprint/${sprint.id}/tasks/tl-task-1`);
});
