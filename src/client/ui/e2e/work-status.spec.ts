// The Status view's Overview, the Team page and the Command center from the server
// (stage 1, part 3, item s1-loop-B-W2).
//
// The website is the real build. It connects to a fixture server through its own discovery and
// watches. The fixture answers WorkService and AgentService by hand, so each check sees the calls
// that the website makes and the records that it shows.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  MoveActor, PhaseScope, SprintLane, SprintPriority, TaskEventKind, TaskKind, TaskOutcome, TaskState, WorkService, WorkerComplexity,
  type ProjectStageSchema, type SprintSchema, type TaskSchema, type TeamSchema, type WorkflowSchema,
} from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;
const now = Date.now();

const machine = { id: 'st-machine', name: 'Status machine', state: RunnerState.ONLINE, agentLimit: 4 };
const folder = { id: 'st-folder', runnerId: machine.id, resolvedPath: '/fixture/status' };
const repository = { id: 'st-repo', name: 'Status repository', folders: [folder] };
const project = {
  id: 'st-project', name: 'Status project', goal: 'Follow the build loop.', leadAgentId: 'st-lead',
  repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const root = `/p/${project.id}`;
const agentBase = { projectId: project.id, runnerId: machine.id, harness: 'claude', threadRevision: 1n };
const lead = { ...agentBase, id: project.leadAgentId, name: 'Project lead', role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, teamId: 'st-team-0' };
const builder = { ...agentBase, id: 'st-builder', name: 'Builder 1', role: AgentRole.BUILDER, state: AgentState.WORKING, startedByAgentId: lead.id, teamId: 'st-team-0' };
const teamLead = { ...agentBase, id: 'st-team-lead', name: 'Team lead 1', role: AgentRole.TEAM_LEAD, state: AgentState.WORKING, startedByAgentId: lead.id, teamId: 'st-team-1' };

const workflow: MessageInitShape<typeof WorkflowSchema> = {
  version: 1, name: 'Build loop',
  phases: [
    { id: 'define', name: '1 Define', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED, first: true },
    { id: 'design', name: '2 Design and teams', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED },
    { id: 'running', name: '8 Keep running', scope: PhaseScope.PROJECT, lane: SprintLane.DONE },
    { id: 'plan', name: '3 Plan', scope: PhaseScope.SPRINT, lane: SprintLane.PLANNED, first: true },
    { id: 'build', name: '4 Build', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS },
    { id: 'verify', name: '5 Verify', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS },
    { id: 'review', name: '6 Review', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW },
    { id: 'handover', name: '7 Hand over', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW },
    { id: 'done', name: 'Done', scope: PhaseScope.SPRINT, lane: SprintLane.DONE },
  ],
  moves: [
    { fromPhaseId: 'define', toPhaseId: 'design', by: MoveActor.OWNER, gate: 'end_result_agreed', label: 'End result agreed' },
    { fromPhaseId: 'design', toPhaseId: 'define', by: MoveActor.OWNER, label: 'Big change' },
    { fromPhaseId: 'design', toPhaseId: 'running', by: MoveActor.LEAD, label: 'No more sprints' },
    { fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.LEAD, label: 'Plans agreed' },
    { fromPhaseId: 'build', toPhaseId: 'plan', by: MoveActor.LEAD, label: 'Plan wrong' },
    { fromPhaseId: 'build', toPhaseId: 'verify', by: MoveActor.LEAD, gate: 'tasks_done', label: 'All teams merged' },
    { fromPhaseId: 'review', toPhaseId: 'handover', by: MoveActor.LEAD, gate: 'review_closed', label: 'Review closed' },
    { fromPhaseId: 'handover', toPhaseId: 'done', by: MoveActor.OWNER, label: 'Release approved' },
    { fromPhaseId: 'handover', toPhaseId: 'done', by: MoveActor.LEAD, gate: 'fix_users_cannot_see', label: 'Fix users cannot see' },
  ],
};

type StageInit = MessageInitShape<typeof ProjectStageSchema>;
const stage: StageInit = {
  id: project.id, phaseId: 'design', phaseEnteredAt: timestampFromMs(now - 3 * hour),
  outputs: [{ phaseId: 'define', text: 'The owner agreed draft 2.', byOwner: true, at: timestampFromMs(now - 3 * hour) }],
  endResult: {
    goal: 'Follow the build loop.', revision: 2, agreed: true, agreedRevision: 2,
    statements: [{ number: 1, text: 'A sprint shows its phase.' }, { number: 2, text: 'A fix sprint shows its reason.' }],
  },
};

type SprintInit = MessageInitShape<typeof SprintSchema>;
const building: SprintInit = {
  id: 'st-sprint-1', projectId: project.id, number: 1, label: '1', name: 'Phases on the Status view', goal: 'Show the phases.',
  phaseId: 'build', lane: SprintLane.IN_PROGRESS, priority: SprintPriority.NORMAL, rank: 1n, teamId: 'st-team-1', statements: [1],
  taskCounts: { claimed: 1, done: 2 },
  outputs: [{ phaseId: 'plan', text: 'Three tasks are planned.', at: timestampFromMs(now - 2 * hour) }],
  createdAt: timestampFromMs(now - 3 * hour), phaseEnteredAt: timestampFromMs(now - 2 * hour),
  nextMoves: [
    { toPhaseId: 'plan', by: MoveActor.LEAD, met: true },
    { toPhaseId: 'verify', by: MoveActor.LEAD, gate: 'tasks_done', met: false, sentence: 'Task 1.3 is not done.' },
  ],
};
const fixing: SprintInit = {
  id: 'st-sprint-2', projectId: project.id, number: 2, label: '2', name: 'Banner wording', goal: 'Fix the banner.',
  phaseId: 'handover', lane: SprintLane.REVIEW, priority: SprintPriority.HIGH, rank: 2n, teamId: 'st-team-0', statements: [2],
  fix: true, fixReason: 'The banner said Offline too early.', taskCounts: { done: 1 },
  outputs: [{ phaseId: 'review', text: 'The review is closed.', url: 'https://example.com/pull/7', at: timestampFromMs(now - 20 * minute) }],
  createdAt: timestampFromMs(now - 2 * hour), phaseEnteredAt: timestampFromMs(now - 20 * minute),
  nextMoves: [
    { toPhaseId: 'done', by: MoveActor.OWNER, met: true },
    { toPhaseId: 'done', by: MoveActor.LEAD, gate: 'fix_users_cannot_see', met: false, sentence: 'The lead did not state that users cannot see the change.' },
  ],
};
const finished: SprintInit = {
  id: 'st-sprint-3', projectId: project.id, number: 3, label: '3', name: 'Old work', goal: 'Done long ago.',
  phaseId: 'done', lane: SprintLane.DONE, priority: SprintPriority.LOW, rank: 3n, teamId: 'st-team-2',
  taskCounts: { done: 1 }, createdAt: timestampFromMs(now - 5 * day), phaseEnteredAt: timestampFromMs(now - 4 * day),
};

type TaskInit = MessageInitShape<typeof TaskSchema>;
const finishedAt = (ms: number) => [{ at: timestampFromMs(now - ms), kind: TaskEventKind.FINISHED, outcome: TaskOutcome.COMPLETE }];
const tasks: TaskInit[] = [
  { id: 'st-task-1', projectId: project.id, sprintId: building.id, number: 1, label: '1.1', title: 'Draw the strip', kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM, state: TaskState.DONE, history: finishedAt(hour) },
  { id: 'st-task-2', projectId: project.id, sprintId: building.id, number: 2, label: '1.2', title: 'Name the gates', kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM, state: TaskState.DONE, history: finishedAt(2 * day) },
  { id: 'st-task-3', projectId: project.id, sprintId: building.id, number: 3, label: '1.3', title: 'Show the agents', kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM, state: TaskState.CLAIMED, holderAgentId: builder.id },
  { id: 'st-task-4', projectId: project.id, sprintId: fixing.id, number: 1, label: '2.1', title: 'Reword the banner', kind: TaskKind.BUILD, complexity: WorkerComplexity.LOW, state: TaskState.DONE, history: finishedAt(30 * minute) },
  { id: 'st-task-5', projectId: project.id, sprintId: finished.id, number: 1, label: '3.1', title: 'Old task', kind: TaskKind.OTHER, complexity: WorkerComplexity.LOW, state: TaskState.DONE, history: finishedAt(4 * day) },
];

type TeamInit = MessageInitShape<typeof TeamSchema>;
const leadTeam: TeamInit = { id: 'st-team-0', projectId: project.id, name: project.name, leadAgentId: lead.id, sprintIds: [fixing.id], createdAt: timestampFromMs(now - 3 * hour) };
const teamOne: TeamInit = { id: 'st-team-1', projectId: project.id, name: 'Team 1', leadAgentId: teamLead.id, branch: 'lgtm/team-1-a1b2c3', sprintIds: [building.id], createdAt: timestampFromMs(now - 2 * hour) };
const teamTwo: TeamInit = { id: 'st-team-2', projectId: project.id, name: 'Team 2', leadAgentId: 'st-gone-lead', branch: 'lgtm/team-2-d4e5f6', sprintIds: [finished.id], createdAt: timestampFromMs(now - 5 * day) };

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const stages = controlledAgentWatch(WorkService.method.watchProjectStages);
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const taskWatch = controlledAgentWatch(WorkService.method.watchTasks);
  const teams = controlledAgentWatch(WorkService.method.watchTeams);
  const moveSprint = controlledAgentUnary(WorkService.method.moveSprint);
  const moveProject = controlledAgentUnary(WorkService.method.moveProject);
  const deleteTeam = controlledAgentUnary(WorkService.method.deleteTeam);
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
        yield { change: { case: 'all', value: { agents: [lead, builder, teamLead] } } };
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
      for (const endpoint of [stages, sprints, taskWatch, teams, moveSprint, moveProject, deleteTeam, thread]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, stages, sprints, tasks: taskWatch, teams, moveSprint, moveProject, deleteTeam };
}

type Rig = Awaited<ReturnType<typeof peer>> & { site: string };
const statusTest = test.extend<{ rig: Rig }>({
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
statusTest.use({ ignoreHTTPSErrors: true });

/** Answers the watches that a screen of the project opens: its stage, its sprints, its tasks and its teams. */
async function answer(rig: Rig, { teams = false } = {}) {
  await expect.poll(() => rig.stages.attempts.length).toBeGreaterThan(0);
  expect(rig.stages.calls[0]!.body.projectId).toBeUndefined();
  for (const attempt of rig.stages.attempts) attempt.send({ change: { case: 'all', value: { stages: [stage] } } });
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.attempts.at(-1)!.send({ change: { case: 'all', value: { sprints: [building, fixing, finished] } } });
  await expect.poll(() => rig.tasks.attempts.length).toBeGreaterThan(0);
  rig.tasks.attempts.at(-1)!.send({ change: { case: 'all', value: { tasks } } });
  if (!teams) return;
  await expect.poll(() => rig.teams.attempts.length).toBeGreaterThan(0);
  expect(rig.teams.calls[0]!.body.projectId).toBe(project.id);
  rig.teams.attempts.at(-1)!.send({ change: { case: 'all', value: { teams: [leadTeam, teamOne, teamTwo] } } });
}

const open = async (page: Page, rig: Rig, path: string) => page.goto(`${rig.site}/#${root}/${path}`);

statusTest('the Overview shows the phases, the moves with their gates, the fix sprints and the agents, and the owner moves', async ({ page, rig }, info) => {
  statusTest.skip(info.project.name === 'phone', 'The phone shows the same Overview in one column; the desktop run covers the records and the calls.');
  await open(page, rig, 'status');
  await answer(rig);
  const view = page.locator('.wf');

  // The tab of Status carries the project's phase, and the End result is a view of Status after Define.
  await expect(page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: /^Status/ }).locator('.tab-word')).toHaveText('2 Design and teams');
  const nav = page.getByRole('navigation', { name: 'Status views', ...exact });
  await expect(nav.getByRole('link', { name: 'End result', ...exact })).toHaveAttribute('href', `#${root}/end-result`);

  // The project's phases: the one it is in, how long it has been there, and the outputs of the phases it left.
  const phases = view.getByRole('list', { name: 'Phases of the project', ...exact });
  await expect(phases.getByRole('listitem')).toHaveText([/1 Define/, /2 Design and teams/, /8 Keep running/]);
  await expect(phases.locator('[aria-current="step"]')).toContainText('2 Design and teams');
  await expect(view.getByText(/^In 2 Design and teams for 3 hr/)).toBeVisible();
  await expect(view.getByText('The owner agreed draft 2.', exact)).toBeVisible();

  // The project's next moves, with who makes each. The owner makes its own move from here.
  const moves = view.getByRole('list', { name: 'Next moves of the project', ...exact });
  await expect(moves.getByRole('listitem')).toHaveText([/1 Define.*Big change.*You/, /8 Keep running.*No more sprints.*Lead/]);
  await moves.getByRole('button', { name: 'Move to 1 Define', ...exact }).click();
  await expect.poll(() => rig.moveProject.calls.map(({ body }) => [body.projectId, body.toPhaseId])).toEqual([[project.id, 'define']]);
  expect(rig.moveProject.calls[0]!.requestKey).toBeTruthy();
  rig.moveProject.calls[0]!.reply({ stage });

  // Each sprint that is not done, with its phase, its time there and the gates of its next moves.
  const table = view.getByRole('table', { name: 'Sprints', ...exact });
  const first = table.getByRole('row').filter({ hasText: 'Phases on the Status view' });
  await expect(first).toContainText('4 Build');
  await expect(first).toContainText('2 hr');
  await expect(first).toContainText('Task 1.3 is not done.');
  await expect(table.getByRole('row').filter({ hasText: 'Old work' })).toHaveCount(0);

  // The hand-over link is the link that the move into 7 Hand over carried.
  const second = table.getByRole('row').filter({ hasText: 'Banner wording' });
  await expect(second.getByRole('link', { name: 'Hand-over link', ...exact })).toHaveAttribute('href', 'https://example.com/pull/7');

  // A move past an unmet gate asks the owner first, and then overrides the gate.
  await first.getByRole('button', { name: 'Move sprint 1', ...exact }).click();
  await page.getByRole('menuitem', { name: /5 Verify/ }).click();
  const confirm = view.getByRole('alertdialog', { name: 'Move sprint 1 to 5 Verify', ...exact });
  await expect(confirm).toContainText('Task 1.3 is not done.');
  expect(rig.moveSprint.calls).toHaveLength(0);
  await confirm.getByRole('button', { name: 'Move past the gate', ...exact }).click();
  await expect.poll(() => rig.moveSprint.calls.map(({ body }) => [body.sprintId, body.toPhaseId, body.overrideGate])).toEqual([[building.id, 'verify', true]]);
  expect(rig.moveSprint.calls[0]!.requestKey).toBeTruthy();
  rig.moveSprint.calls[0]!.reply({ sprint: { ...building, phaseId: 'verify' } });
  await expect(confirm).toHaveCount(0);

  // A move whose gate is met goes at once.
  await first.getByRole('button', { name: 'Move sprint 1', ...exact }).click();
  await page.getByRole('menuitem', { name: /3 Plan/ }).click();
  await expect.poll(() => rig.moveSprint.calls.map(({ body }) => [body.sprintId, body.toPhaseId, body.overrideGate])).toEqual([
    [building.id, 'verify', true], [building.id, 'plan', false],
  ]);
  rig.moveSprint.calls[1]!.reply({ sprint: { ...building, phaseId: 'plan' } });

  // The fix sprints, with their reasons.
  const fixes = view.getByRole('table', { name: 'Fix sprints', ...exact });
  await expect(fixes.getByRole('row').filter({ hasText: 'Banner wording' })).toContainText('The banner said Offline too early.');
  await expect(fixes.getByRole('row').filter({ hasText: 'Phases on the Status view' })).toHaveCount(0);

  // The agents that work, wait or idle, each a link to its conversation.
  const agents = view.getByRole('region', { name: 'Agents', ...exact });
  await expect(agents.locator('.wf-group.working').getByRole('link', { name: /Builder 1/ })).toHaveAttribute('href', `#${root}/conversation/${builder.id}`);

  // The End result opens inside Status.
  await nav.getByRole('link', { name: 'End result', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/end-result$`));
  await expect(nav.getByRole('link', { name: 'End result', ...exact })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: /^Status/ })).toHaveAttribute('aria-current', 'page');
});

statusTest('the Team page shows each team with its lead, branch, agents and tasks, and the owner deletes a team', async ({ page, rig }, info) => {
  statusTest.skip(info.project.name === 'phone', 'The phone shows the same tables; the desktop run covers the records and the call.');
  await open(page, rig, 'team');
  await answer(rig, { teams: true });

  const list = page.getByRole('table', { name: 'Teams', ...exact });
  await expect(list.getByRole('row').filter({ hasText: 'Team 1' })).toContainText('lgtm/team-1-a1b2c3');
  await expect(list.getByRole('row').filter({ hasText: 'Team 1' })).toContainText('Team lead 1');
  await expect(list.getByRole('row').filter({ hasText: project.name })).toContainText('Project lead');

  // A team's page: its lead, its branch, its sprints, its agents and its tasks.
  await list.getByRole('link', { name: 'Team 1', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/team/${teamOne.id}$`));
  const pageView = page.locator('.page').filter({ has: page.getByRole('heading', { name: 'Team 1', ...exact }) });
  await expect(pageView.getByText('lgtm/team-1-a1b2c3', exact)).toBeVisible();
  await expect(pageView.getByText('Team lead 1', exact).first()).toBeVisible();
  const sprintLink = pageView.getByRole('link', { name: /^Sprint 1 Phases on the Status view/ });
  await expect(sprintLink).toHaveAttribute('href', `#${root}/sprint/${building.id}`);
  await expect(sprintLink).toContainText('4 Build');
  const teamTasks = pageView.getByRole('table', { name: 'Tasks of the team', ...exact });
  await expect(teamTasks.getByRole('row').filter({ hasText: 'Show the agents' })).toContainText('1.3');
  await expect(teamTasks.getByRole('row').filter({ hasText: 'Reword the banner' })).toHaveCount(0);
  // A team with a claimed task cannot be deleted yet.
  await expect(pageView.getByRole('button', { name: 'Delete team', ...exact })).toBeDisabled();

  // The project lead's team lists the lead and its workers.
  await page.goto(`${rig.site}/#${root}/team/${leadTeam.id}`);
  const leadView = page.locator('.page').filter({ has: page.getByRole('heading', { name: project.name, ...exact }) });
  const members = leadView.getByRole('table', { name: 'Agents of the team', ...exact });
  await expect(members.getByRole('row').filter({ hasText: 'Builder 1' })).toContainText('Working');
  await expect(members.getByRole('row').filter({ hasText: 'Project lead' })).toHaveCount(1);
  await expect(leadView.getByRole('button', { name: 'Delete team', ...exact })).toHaveCount(0);

  // A team whose agents ended and whose tasks are done is deleted by the owner.
  await page.goto(`${rig.site}/#${root}/team/${teamTwo.id}`);
  const two = page.locator('.page').filter({ has: page.getByRole('heading', { name: 'Team 2', ...exact }) });
  await two.getByRole('button', { name: 'Delete team', ...exact }).click();
  await expect.poll(() => rig.deleteTeam.calls.map(({ body }) => body.teamId)).toEqual([teamTwo.id]);
  expect(rig.deleteTeam.calls[0]!.requestKey).toBeTruthy();
  rig.deleteTeam.calls[0]!.reply({});
  rig.teams.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...teamTwo, deleted: true } } });
  await expect(two.getByText('Deleted', exact)).toBeVisible();
  await expect(two.getByRole('button', { name: 'Delete team', ...exact })).toHaveCount(0);
});

statusTest('a project past Define opens on its Command center, with phase progress, active sprints and finished tasks', async ({ page, rig }) => {
  await page.goto(`${rig.site}/#${root}`);
  await answer(rig);
  await expect(page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: 'Command center', ...exact })).toHaveAttribute('aria-current', 'page');

  const progress = page.getByRole('region', { name: 'Progress', ...exact });
  await expect(progress.getByText('2 Design and teams', exact)).toBeVisible();
  await expect(progress).toContainText('1 of 3 sprints done');
  await expect(progress).toContainText('0 of 2 statements hold');

  const active = page.getByRole('region', { name: 'Active sprints', ...exact });
  const rows = active.locator('.cc-rows').getByRole('link');
  await expect(rows).toHaveCount(2);
  await expect(rows.filter({ hasText: 'Phases on the Status view' })).toContainText('2/3');
  await expect(rows.filter({ hasText: 'Phases on the Status view' })).toHaveAttribute('href', `#${root}/sprint/${building.id}`);

  // Four tasks finished in the last seven days: two today, one two days ago and one four days ago.
  const completed = page.getByRole('region', { name: 'Completed tasks', ...exact });
  await expect(completed.locator('.cc-fig b')).toHaveText('4');
});
