// The teams and the gates of a project on a server, on every screen that reads them (issue 1881).
//
// The website is the real build. It connects to a fixture server through its own discovery and
// watches. The fixture answers WorkService and AgentService by hand. The website keeps the teams of
// every project open, so the Board, a sprint's page, the End result and the tree name a sprint's team
// without the Team page. A sprint's page lists the gates of its next moves, and offers the owner's
// override of an unmet gate. A task opens the part of the plan whose heading names its section.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, type AgentSchema } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  MoveActor, PhaseScope, SprintLane, SprintPriority, TaskKind, TaskState, WorkService, WorkerComplexity,
  type ProjectStageSchema, type SprintSchema, type TaskSchema, type TeamSchema, type WorkflowSchema,
} from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const hour = 3_600_000;
const now = Date.now();

const machine = { id: 'tg-machine', name: 'Gate machine', state: ClientState.ONLINE, agentLimit: 4 };
const folder = { id: 'tg-folder', clientId: machine.id, resolvedPath: '/fixture/gates' };
const repository = { id: 'tg-repo', name: 'Gate repository', folders: [folder] };
const project = {
  id: 'tg-project', name: 'Gate project', goal: 'Name the teams and the gates.', leadAgentId: 'tg-lead',
  repositoryId: repository.id, folderId: folder.id, clientId: machine.id,
};
const root = `/p/${project.id}`;
const agentBase = { projectId: project.id, clientId: machine.id, harness: 'claude', threadRevision: 1n };
// The server names a lead's team by the lead, and a worker's team by the lead that started it.
const lead = { ...agentBase, id: project.leadAgentId, name: 'Project lead', role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, teamId: project.leadAgentId };
const builder = { ...agentBase, id: 'tg-builder', name: 'Builder 1', role: AgentRole.BUILDER, state: AgentState.WORKING, startedByAgentId: lead.id, teamId: lead.id };
const teamLead = { ...agentBase, id: 'tg-team-lead', name: 'Team lead 1', role: AgentRole.TEAM_LEAD, state: AgentState.WORKING, startedByAgentId: lead.id, teamId: 'tg-team-lead' };
const teamBuilder = { ...agentBase, id: 'tg-team-builder', name: 'Builder 2', role: AgentRole.BUILDER, state: AgentState.IDLE, startedByAgentId: teamLead.id, teamId: teamLead.id };

const workflow: MessageInitShape<typeof WorkflowSchema> = {
  version: 1, name: 'Build loop',
  phases: [
    { id: 'define', name: '1 Define', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED, first: true },
    { id: 'design', name: '2 Design and teams', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED },
    { id: 'plan', name: '3 Plan', scope: PhaseScope.SPRINT, lane: SprintLane.PLANNED, first: true },
    { id: 'build', name: '4 Build', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS },
    { id: 'verify', name: '5 Verify', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW },
    { id: 'done', name: 'Done', scope: PhaseScope.SPRINT, lane: SprintLane.DONE },
  ],
  moves: [
    { fromPhaseId: 'define', toPhaseId: 'design', by: MoveActor.OWNER, gate: 'end_result_agreed', label: 'End result agreed' },
    { fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.LEAD, label: 'Plans agreed' },
    { fromPhaseId: 'build', toPhaseId: 'plan', by: MoveActor.LEAD, label: 'Plan wrong' },
    { fromPhaseId: 'build', toPhaseId: 'verify', by: MoveActor.LEAD, gate: 'tasks_done', label: 'All teams merged' },
  ],
};

const stage: MessageInitShape<typeof ProjectStageSchema> = {
  id: project.id, phaseId: 'design', phaseEnteredAt: timestampFromMs(now - 3 * hour),
  endResult: { goal: project.goal, revision: 1, agreed: true, agreedRevision: 1, statements: [{ number: 1, text: 'Each screen names the team.' }] },
};

type SprintInit = MessageInitShape<typeof SprintSchema>;
const plan = '# Gates\nThe page lists the gates.\n\n## Name the gates\nEach unmet gate shows its sentence.\n\n## Offer the override\nThe owner moves past an unmet gate.';
const building: SprintInit = {
  id: 'tg-sprint-1', projectId: project.id, number: 1, label: '1', name: 'Gates on the sprint page', goal: 'Show the gates.',
  phaseId: 'build', lane: SprintLane.IN_PROGRESS, priority: SprintPriority.NORMAL, rank: 1n, teamId: 'tg-team-lead', statements: [1],
  taskCounts: { claimed: 1, done: 1 }, plan,
  createdAt: timestampFromMs(now - 3 * hour), phaseEnteredAt: timestampFromMs(now - 2 * hour),
  nextMoves: [
    { toPhaseId: 'plan', by: MoveActor.LEAD, met: true },
    { toPhaseId: 'verify', by: MoveActor.LEAD, gate: 'tasks_done', met: false, sentence: 'Task 1.2 is not done.' },
  ],
};
const planning: SprintInit = {
  id: 'tg-sprint-2', projectId: project.id, number: 2, label: '2', name: 'The lead plans this', goal: 'Plan the next part.',
  phaseId: 'plan', lane: SprintLane.PLANNED, priority: SprintPriority.LOW, rank: 2n, teamId: lead.id,
  createdAt: timestampFromMs(now - hour), phaseEnteredAt: timestampFromMs(now - hour),
  nextMoves: [{ toPhaseId: 'build', by: MoveActor.LEAD, met: true }],
};

type TaskInit = MessageInitShape<typeof TaskSchema>;
const tasks: TaskInit[] = [
  { id: 'tg-task-1', projectId: project.id, sprintId: building.id, number: 1, label: '1.1', title: 'List the gates', kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM, state: TaskState.DONE, planSection: 'Name the gates' },
  { id: 'tg-task-2', projectId: project.id, sprintId: building.id, number: 2, label: '1.2', title: 'Ask before the override', kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM, state: TaskState.CLAIMED, holderAgentId: teamBuilder.id, planSection: 'A section that the plan does not have' },
];

type TeamInit = MessageInitShape<typeof TeamSchema>;
const leadTeam: TeamInit = { id: lead.id, projectId: project.id, name: project.name, leadAgentId: lead.id, sprintIds: [planning.id], createdAt: timestampFromMs(now - 3 * hour) };
const teamOne: TeamInit = { id: teamLead.id, projectId: project.id, name: 'Team 1', leadAgentId: teamLead.id, branch: 'lgtm/team-1-a1b2c3', sprintIds: [building.id], createdAt: timestampFromMs(now - 2 * hour) };
const gone: TeamInit = { id: 'tg-gone-lead', projectId: project.id, name: 'Team 2', leadAgentId: 'tg-gone-lead', branch: 'lgtm/team-2-d4e5f6', deleted: true, createdAt: timestampFromMs(now - 4 * hour) };

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const agents: MessageInitShape<typeof AgentSchema>[] = [lead, builder, teamLead, teamBuilder];
  const stages = controlledAgentWatch(WorkService.method.watchProjectStages);
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const taskWatch = controlledAgentWatch(WorkService.method.watchTasks);
  const teams = controlledAgentWatch(WorkService.method.watchTeams);
  const moveSprint = controlledAgentUnary(WorkService.method.moveSprint);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  // The page holds several watches, so the fixture speaks HTTP/2 as the stack does.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName],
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
        yield { change: { case: 'all', value: { agents } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchReviews, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { series: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.getWorkflow, () => ({ workflow }));
      for (const endpoint of [stages, sprints, taskWatch, teams, moveSprint, thread]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, agents, stages, sprints, tasks: taskWatch, teams, thread, moveSprint };
}

type Rig = Awaited<ReturnType<typeof peer>> & { site: string };
const gateTest = test.extend<{ rig: Rig }>({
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
gateTest.use({ ignoreHTTPSErrors: true });

/** Answers the teams, which the website opens for every project at once, and then the watches of the screen. */
async function answer(rig: Rig, { board = true, sprints = [building, planning], team = teamOne, items = tasks } = {}) {
  await expect.poll(() => rig.teams.attempts.length).toBeGreaterThan(0);
  expect(rig.teams.calls.map(({ body }) => body.projectId)).toEqual([project.id]);
  rig.teams.attempts.at(-1)!.send({ change: { case: 'all', value: { teams: [leadTeam, team, gone] } } });
  if (!board) return;
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.attempts.at(-1)!.send({ change: { case: 'all', value: { sprints } } });
  await expect.poll(() => rig.tasks.attempts.length).toBeGreaterThan(0);
  rig.tasks.attempts.at(-1)!.send({ change: { case: 'all', value: { tasks: items } } });
}

const open = async (page: Page, rig: Rig, path: string) => page.goto(`${rig.site}/#${root}/${path}`);

gateTest('the Board names each sprint\'s team, and a lane names the gate that keeps a card out', async ({ page, rig }, info) => {
  gateTest.skip(info.project.name === 'phone', 'A phone moves a sprint from its own page, which the next test covers.');
  await open(page, rig, 'board');
  await answer(rig);

  const inProgress = page.getByRole('region', { name: 'In progress', ...exact });
  const planned = page.getByRole('region', { name: 'Planned', ...exact });
  const card = inProgress.locator('.sprint-card').filter({ hasText: building.name! });
  await expect(card.locator('.card-foot')).toContainText('Team 1');
  await expect(planned.locator('.sprint-card').filter({ hasText: planning.name! }).locator('.card-foot')).toContainText(project.name);

  // The move into Review waits for its gate. While the card is dragged, the lane says what the move still needs.
  const review = page.getByRole('region', { name: 'Review', ...exact });
  await card.hover();
  await page.mouse.down();
  await review.hover({ position: { x: 40, y: 60 } });
  await review.hover({ position: { x: 50, y: 80 } });
  await expect(review.locator('.lane-why')).toHaveText('Task 1.2 is not done.');
  await expect(planned.locator('.lane-why')).toHaveCount(0);
  await page.mouse.up();
  expect(rig.moveSprint.calls).toHaveLength(0);

  // The table has a column of teams.
  await page.getByRole('link', { name: 'Table', ...exact }).click();
  const table = page.getByRole('table');
  await expect(table.getByRole('columnheader')).toHaveText(['Title', 'Epic', 'Priority', 'Team', 'Phase', 'Status', 'Tasks']);
  await expect(table.getByRole('row').filter({ hasText: building.name! }).getByRole('cell').nth(3)).toHaveText('Team 1');
  await expect(table.getByRole('row').filter({ hasText: planning.name! }).getByRole('cell').nth(3)).toHaveText(project.name);
});

gateTest('a sprint\'s page names its team and the gates of its moves, and the owner overrides an unmet gate', async ({ page, rig }) => {
  await open(page, rig, `sprint/${building.id}`);
  await answer(rig);
  await expect(page.getByRole('heading', { name: building.name!, ...exact })).toBeVisible();

  // The team links to its page.
  const team = page.getByRole('link', { name: 'Team 1', ...exact }).filter({ visible: true }).first();
  await expect(team).toHaveAttribute('href', `#${root}/team/${teamOne.id}`);

  // Each next move with its gate: met, or the server's sentence.
  const gates = page.getByRole('list', { name: 'Next moves', ...exact }).filter({ visible: true });
  await expect(gates.getByRole('listitem')).toHaveText(['3 Plan Met', '5 Verify Task 1.2 is not done.']);

  // A move past an unmet gate asks first, names the gate, and then overrides it.
  await page.getByRole('button', { name: '4 Build, move to another phase', ...exact }).filter({ visible: true }).first().click();
  await page.getByRole('menuitem', { name: /5 Verify/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Move sprint 1 to 5 Verify', ...exact });
  await expect(dialog).toContainText('Task 1.2 is not done.');
  expect(rig.moveSprint.calls).toHaveLength(0);
  await dialog.getByRole('button', { name: 'Move past the gate', ...exact }).click();
  await expect.poll(() => rig.moveSprint.calls.map(({ body }) => [body.sprintId, body.toPhaseId, body.overrideGate])).toEqual([[building.id, 'verify', true]]);
  expect(rig.moveSprint.calls[0]!.requestKey).toBeTruthy();
  rig.moveSprint.calls[0]!.reply({ sprint: building });

  // A move whose gate is met goes at once.
  await page.getByRole('button', { name: '4 Build, move to another phase', ...exact }).filter({ visible: true }).first().click();
  await page.getByRole('menuitem', { name: /3 Plan/ }).click();
  await expect.poll(() => rig.moveSprint.calls.map(({ body }) => [body.sprintId, body.toPhaseId, body.overrideGate])).toEqual([
    [building.id, 'verify', true], [building.id, 'plan', false],
  ]);
  rig.moveSprint.calls[1]!.reply({ sprint: building });
});

gateTest('a task opens the part of the plan whose heading names its section', async ({ page, rig }) => {
  await open(page, rig, `sprint/${building.id}/tasks`);
  await answer(rig);
  const rows = page.locator('table.tk-tasks tbody tr');
  await expect(rows).toHaveCount(2);
  const height = await rows.nth(1).evaluate(el => el.clientHeight);
  const title = 'Ünicode🧪'.repeat(32);
  rig.tasks.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...tasks[1]!, title } } });
  const link = rows.nth(1).locator('.work-label');
  await expect(link).toHaveText(title);
  expect(await link.locator('.truncate').evaluate(el => el.scrollWidth > el.clientWidth)).toBe(true);
  expect(await rows.nth(1).evaluate(el => el.clientHeight)).toBe(height);
  // A section that no heading of the plan names opens nothing.
  await expect(rows.nth(1).getByRole('button', { name: /^Show 1\.2 in the plan/ })).toHaveCount(0);

  await rows.nth(0).getByRole('button', { name: /^Show 1\.1 in the plan/ }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/sprint/${building.id}/plan$`));
  const part = page.getByRole('heading', { name: 'Name the gates', ...exact });
  await expect(part).toBeInViewport();
  await expect(part).toHaveClass(/mc-flash/);
  await expect(page.getByText('Each unmet gate shows its sentence.', exact)).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Offer the override', ...exact })).toBeVisible();
});

gateTest('the End result and the tree name the teams of team leads, and the tree keeps a team\'s agents under it', async ({ page, rig }, info) => {
  gateTest.skip(info.project.name === 'phone', 'The tree is in the drawer on a phone; the desktop run covers both.');
  await open(page, rig, 'end-result');
  await expect.poll(() => rig.stages.attempts.length).toBeGreaterThan(0);
  for (const attempt of rig.stages.attempts) attempt.send({ change: { case: 'all', value: { stages: [stage] } } });
  await answer(rig);

  // The End result lists the team of the team lead with the lead's state. The project lead's team is the conversation beside it.
  const teams = page.getByRole('list', { name: 'Teams', ...exact });
  await expect(teams.getByRole('link')).toHaveCount(1);
  await expect(teams.getByRole('link', { name: /Team 1/ })).toHaveAttribute('href', `#${root}/team/${teamOne.id}`);
  await expect(teams.getByRole('link', { name: /Team 1/ })).toContainText('Working');

  // The tree: the project lead and its own worker, then a row for Team 1 with its lead and the lead's worker. A deleted team has no row.
  const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
  await tree.getByRole('button', { name: 'Expand ' + repository.name, ...exact }).click();
  await tree.getByRole('button', { name: 'Expand ' + project.name, ...exact }).click();
  await expect(tree.locator('.tree-row.agent .label')).toHaveText(['Project lead', 'Builder 1']);
  const teamRow = tree.locator('.tree-row.team');
  await expect(teamRow.locator('.label')).toHaveText(['Team 1']);
  await expect(teamRow.getByRole('link')).toHaveAttribute('href', `#${root}/end-result?lead=${teamLead.id}`);
  await tree.getByRole('button', { name: 'Expand Team 1', ...exact }).click();
  await expect(tree.locator('.tree-row.agent .label')).toHaveText(['Project lead', 'Builder 1', 'Team lead 1', 'Builder 2']);
  await expect(tree.locator('.tree-row.agent', { hasText: 'Team lead 1' })).toHaveAttribute('style', /padding-left: 46px/);
  const pick = page.getByRole('button', { name: /Switch lead/ });
  const teamLink = teamRow.getByRole('link');
  const main = tree.getByRole('link', { name: 'Project lead', ...exact });
  await teamLink.click();
  await expect(pick).toHaveAccessibleName(/Team lead 1/);
  await expect(page).toHaveURL(`${rig.site}/#${root}/end-result?lead=${teamLead.id}`);
  await main.click();
  await expect(pick).toHaveAccessibleName(/Project lead/);
  await expect(page).toHaveURL(`${rig.site}/#${root}/end-result`);

  // A view and its filters must survive both directions of a switch.
  await page.evaluate((hash) => { location.hash = hash; }, `${root}/status?filter=open`);
  await tree.getByRole('link', { name: teamLead.name, ...exact }).click();
  await expect(pick).toHaveAccessibleName(/Team lead 1/);
  await expect(page).toHaveURL(`${rig.site}/#${root}/status?filter=open&lead=${teamLead.id}`);
  await tree.locator('.tree-row.project').getByRole('link').click();
  await expect(pick).toHaveAccessibleName(/Project lead/);
  await expect(page).toHaveURL(`${rig.site}/#${root}/status?filter=open`);
});

gateTest('choosing a team opens its lead beside Questions and returns to the same project view', async ({ page, rig }, info) => {
  await open(page, rig, 'questions');
  await answer(rig, { board: false });
  const navigation = page.getByRole('button', { name: 'Open navigation', ...exact });
  const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
  if (info.project.name === 'phone') await navigation.click();
  await tree.getByRole('button', { name: 'Expand ' + repository.name, ...exact }).click();
  await tree.getByRole('button', { name: 'Expand ' + project.name, ...exact }).click();
  await tree.locator('.tree-row.team').getByRole('link').click();
  await expect(page.locator('.mc-talk')).toHaveAccessibleName(teamLead.name);
  await expect(page.locator('.mc .tab-start')).toContainText(teamLead.name);
  await expect.poll(() => rig.thread.calls.some(({ body }) => body.agentId === teamLead.id)).toBe(true);
  await expect(page).toHaveURL(`${rig.site}/#${root}/questions?lead=${teamLead.id}`);
  if (info.project.name === 'phone') await navigation.click();
  await tree.getByRole('link', { name: 'Project lead', ...exact }).click();
  await expect(page.locator('.mc-talk')).toHaveAccessibleName(lead.name);
  await expect(page).toHaveURL(`${rig.site}/#${root}/questions`);
  if (info.project.name === 'phone') await page.locator('.mc .tab-start').click();
  await expect(page.locator('.mc-pane')).toBeVisible();
});

const instructions = 'Act as team lead.\n\nsprint_id: tg-sprint-1\n\nRead fixtures/internal.txt.\n'.repeat(200);
const verify = { ...building, name: 'Verify configured test suites', goal: 'Check every configured suite on the checkout.', taskCounts: {} };

gateTest('a single lead with no tasks links to the named sprint on an older server', async ({ page, rig }) => {
  rig.agents.splice(1, 3, { ...teamLead, task: instructions });
  await open(page, rig, `team/${teamOne.id}`);
  await answer(rig, { sprints: [verify], items: [] });
  const agents = page.getByRole('table', { name: 'Agents of the team' });
  const row = agents.locator('tbody tr');
  await expect(row).toHaveCount(1);
  const task = row.getByRole('cell').nth(2);
  await expect(task).toHaveText(verify.name);
  const link = task.getByRole('link', { name: verify.name, exact: true });
  await expect(link).toHaveAttribute('title', verify.name);
  await expect(link).toHaveAttribute('href', `#${root}/sprint/${verify.id}`);
  expect(await row.innerHTML()).not.toMatch(/Act as team lead|sprint_id|internal\.txt/);
  await expect(row).toHaveAccessibleName(`Team lead 1 Working ${verify.name} Claude Code`);
  await link.press('Enter');
  await expect(page).toHaveURL(new RegExp(`#${root}/sprint/${verify.id}$`));
  await expect(page.getByText(verify.goal).filter({ visible: true }).first()).toBeVisible();
});

gateTest('mixed assignments follow the current holder and sprint identity in compact rows', async ({ page, rig }) => {
  const long = 'Ünicode🧪'.repeat(32);
  const duplicate = { ...planning, teamId: teamLead.id, name: verify.name };
  const workers = Array.from({ length: 18 }, (_, n) => ({
    ...teamBuilder, id: 'extra-' + n, name: n === 17 ? long : 'Writer ' + n, role: AgentRole.TEST_WRITER,
    task: n % 2 ? instructions : 'Write tests.', state: AgentState.WORKING,
  }));
  rig.agents.splice(1, 3, { ...teamLead, task: instructions, assignmentSprintId: verify.id },
    { ...teamBuilder, role: AgentRole.REVIEWER, assignmentSprintId: verify.id, name: 'Reviewer', task: instructions }, ...workers);
  await open(page, rig, `team/${teamOne.id}`);
  await answer(rig, { sprints: [duplicate, verify], team: { ...teamOne, sprintIds: [duplicate.id, verify.id] }, items: [] });
  const agents = page.getByRole('table', { name: 'Agents of the team' });
  const rows = agents.locator('tbody tr');
  await expect(rows).toHaveCount(20);
  const sprintLink = rows.first().getByRole('link', { name: verify.name, exact: true });
  await expect(sprintLink).toHaveAttribute('href', `#${root}/sprint/${verify.id}`);
  const reviewer = rows.nth(1).locator('.work-label');
  await expect(reviewer).toHaveText('Review ' + verify.name);
  await expect(rows.nth(3).locator('.work-label')).toHaveText('Write tests');
  expect(await agents.innerHTML()).not.toContain('internal.txt');
  const height = (n: number) => rows.nth(n).evaluate(el => el.getBoundingClientRect().height);
  for (const size of ['100%', '150%']) {
    await page.evaluate(size => { document.documentElement.style.fontSize = size; }, size);
    expect(await height(3)).toBe(await height(2));
    expect(await height(19)).toBe(await height(2));
  }
  rig.sprints.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...verify, name: long } } });
  await expect(reviewer).toHaveText('Review ' + long);
  const title = rows.first().locator('.work-label');
  await title.scrollIntoViewIfNeeded();
  expect(await title.locator('.truncate').evaluate(el => el.scrollWidth > el.clientWidth)).toBe(true);
  await rows.first().getByRole('link', { name: teamLead.name }).press('Tab');
  await expect(title).toBeFocused();
  await expect(page.locator('.row-tip')).toHaveText(long);
  await expect(page.locator('.row-tip')).toBeVisible();
  const item = { ...tasks[1]!, title: long, holderAgentId: workers[0]!.id, state: TaskState.BLOCKED };
  const watch = rig.tasks.attempts.at(-1)!;
  watch.send({ change: { case: 'saved', value: item } });
  const first = rows.nth(2).locator('.work-label');
  const second = rows.nth(3).locator('.work-label');
  await expect(first).toHaveAttribute('href', `#${root}/sprint/${verify.id}/tasks/${item.id}`);
  await expect(first).toContainText(item.label!);
  expect(await height(2)).toBe(await height(3));
  watch.send({ change: { case: 'saved', value: { ...item, holderAgentId: workers[1]!.id, state: TaskState.CLAIMED } } });
  await expect(first).toHaveText('Write tests');
  await expect(second).toContainText(long);
  watch.send({ change: { case: 'saved', value: { ...item, state: TaskState.DONE } } });
  await expect(second).toHaveText('Write tests');
  await expect(first).toHaveText('Write tests');
  watch.send({ change: { case: 'removedId', value: item.id! } });
  await expect(agents).not.toContainText(item.label!);
});
