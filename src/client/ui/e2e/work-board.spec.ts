// The Board of a project and of a repository from the server (stage 1, part 3, item s1-loop-A-W1).
//
// The page is the probe in support/work-board.probe.tsx. It connects to a fixture server through the
// website's own discovery and watches, and draws the Board's screens by their addresses.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { RequestService, RequestState } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import {
  MoveActor, PhaseScope, SprintLane, SprintPriority, TaskEventKind, TaskKind, TaskOutcome, TaskState, WorkService, WorkerComplexity,
  type SprintSchema, type TaskSchema, type WorkflowSchema,
} from '@lgtm/api/work';
import { expect, test, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';

const entry = fileURLToPath(new URL('./support/work-board.probe.tsx', import.meta.url));
const exact = { exact: true };
const hour = 3_600_000;
const now = Date.now();

const machine = { id: 'board-machine', name: 'Board machine', state: RunnerState.ONLINE, agentLimit: 4 };
const folder = { id: 'board-folder', runnerId: machine.id, resolvedPath: '/fixture/board' };
const repository = { id: 'board-repo', name: 'Board repository', folders: [folder] };
const project = { id: 'board-project', name: 'Board project', leadAgentId: 'board-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const other = { ...project, id: 'other-project', name: 'Other project', leadAgentId: 'other-lead' };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE };
const otherLead = { ...lead, id: other.leadAgentId, projectId: other.id };
const builder = { ...lead, id: 'board-builder', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id, state: AgentState.WORKING };

const sprintPhases: [string, string, SprintLane][] = [
  ['plan', '3 Plan', SprintLane.PLANNED], ['build', '4 Build', SprintLane.IN_PROGRESS], ['verify', '5 Verify', SprintLane.IN_PROGRESS],
  ['review', '6 Review', SprintLane.REVIEW], ['handover', '7 Hand over', SprintLane.REVIEW], ['done', 'Done', SprintLane.DONE],
];
const workflow: MessageInitShape<typeof WorkflowSchema> = {
  version: 1, name: 'Build loop',
  phases: sprintPhases.map(([id, name, lane], i) => ({ id, name, lane, scope: PhaseScope.SPRINT, first: i === 0 })),
  moves: [
    { fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.LEAD, label: 'Plan agreed' },
    { fromPhaseId: 'build', toPhaseId: 'verify', by: MoveActor.LEAD, label: 'Built' },
    { fromPhaseId: 'build', toPhaseId: 'plan', by: MoveActor.LEAD, label: 'Plan wrong' },
    { fromPhaseId: 'verify', toPhaseId: 'review', by: MoveActor.LEAD, label: 'Verified' },
    { fromPhaseId: 'review', toPhaseId: 'handover', by: MoveActor.LEAD, label: 'Reviewed' },
    { fromPhaseId: 'handover', toPhaseId: 'done', by: MoveActor.OWNER, label: 'Approved' },
  ],
};

type SprintInit = MessageInitShape<typeof SprintSchema>;
type TaskInit = MessageInitShape<typeof TaskSchema>;
const sprint = (over: SprintInit): SprintInit => ({
  projectId: project.id, phaseId: 'plan', lane: SprintLane.PLANNED, priority: SprintPriority.NORMAL,
  createdAt: timestampFromMs(now - 30 * hour), phaseEnteredAt: timestampFromMs(now - 2 * hour), ...over,
});
const first = sprint({
  id: 'sprint-1', number: 1, label: '1', name: 'Board from the server', goal: 'The owner follows the work without Herdr Synapse.',
  epic: 'Website', priority: SprintPriority.HIGH, rank: 1n, plan: 'Read the sprints.\nDraw the lanes.', planPath: 'docs/plans/board.md',
  taskCounts: { queued: 1, claimed: 1, done: 1 },
});
const second = sprint({ id: 'sprint-2', number: 2, label: '2', name: 'Message board', goal: 'Posts between agents.', epic: 'Website', rank: 2n });
const third = sprint({
  id: 'sprint-3', number: 3, label: '3', name: 'Roadmap lanes', goal: 'A time line.', priority: SprintPriority.LOW,
  phaseId: 'build', lane: SprintLane.IN_PROGRESS, rank: 1n, taskCounts: { claimed: 2 },
});
const otherSprint = sprint({ id: 'sprint-9', projectId: other.id, number: 1, label: '1', name: 'Other work', goal: 'Elsewhere.', rank: 1n });

const task = (over: TaskInit): TaskInit => ({ projectId: project.id, sprintId: first.id, kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM, ...over });
const tasks: TaskInit[] = [
  task({
    id: 'task-1', number: 1, label: '1.1', title: 'Read the sprints', brief: 'Follow WatchSprints.', state: TaskState.CLAIMED,
    holderAgentId: builder.id, files: ['src/client/ui/src/server/work-records.ts'], doneWhen: 'The lanes show the sprints.',
    history: [
      { at: timestampFromMs(now - 3 * hour), kind: TaskEventKind.ADDED, agentId: lead.id },
      { at: timestampFromMs(now - 2 * hour), kind: TaskEventKind.CLAIMED, agentId: builder.id, harness: 'claude', modelId: 'claude-opus-5-5', effortId: 'high' },
    ],
  }),
  task({
    id: 'task-2', number: 2, label: '1.2', title: 'Draw the cards', brief: 'Cards with points.', state: TaskState.DONE,
    outcome: TaskOutcome.COMPLETE, summary: 'The cards show their priority and points.', commit: 'a'.repeat(40),
    filesChanged: ['src/client/ui/src/screens/project.tsx'],
    history: [{ at: timestampFromMs(now - hour), kind: TaskEventKind.FINISHED, agentId: builder.id, outcome: TaskOutcome.COMPLETE, commit: 'a'.repeat(40) }],
  }),
  task({ id: 'task-3', number: 3, label: '1.3', title: 'Order the cards', brief: 'Rank them.', state: TaskState.QUEUED, dependsOnTaskIds: ['task-1'] }),
];

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const stages = controlledAgentWatch(WorkService.method.watchProjectStages);
  const requests = controlledAgentWatch(RequestService.method.watchRequests);
  const taskWatch = controlledAgentWatch(WorkService.method.watchTasks);
  const move = controlledAgentUnary(WorkService.method.moveSprint);
  const rank = controlledAgentUnary(WorkService.method.rankSprint);
  const add = controlledAgentUnary(WorkService.method.addTask);
  // The reads of the workflow, and how many of the next reads fail.
  const workflowReads = { calls: 0, failures: 0 };
  // The stack serves the website's calls over HTTPS with HTTP/2, so the Board's two watches and the owner's
  // writes do not wait behind the six connections that a browser opens to one address over HTTP/1.1.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, RequestService.typeName],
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
        yield { change: { case: 'all', value: { projects: [project, other] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [lead, otherLead, builder] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [] } } };
        await untilAborted(signal);
      });
      router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { settings: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.getWorkflow, () => {
        workflowReads.calls++;
        if (workflowReads.failures > 0) {
          workflowReads.failures--;
          throw new ConnectError('The fixture server is unavailable.', Code.Unavailable);
        }
        return { workflow };
      });
      for (const endpoint of [sprints, taskWatch, move, rank, add, requests, stages]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, sprints, requests, stages, tasks: taskWatch, move, rank, add, workflowReads };
}

type Rig = Awaited<ReturnType<typeof peer>> & { site: string };
const boardTest = test.extend<{ rig: Rig }>({
  rig: async ({ page }, use) => {
    const site = await serveAgentProbe(entry);
    try {
      const server = await peer(site.origin);
      try {
        const allowed = new Set([site.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, site: site.origin });
      } finally {
        await server.close();
      }
    } finally {
      await site.stop();
    }
  },
});

boardTest.use({ ignoreHTTPSErrors: true });

/** Opens an address of the probe and answers the watch of sprints, and of tasks when the page asks for them. */
async function open(page: Page, rig: Rig, path: string, sprints: SprintInit[], withTasks = true) {
  await page.goto(`${rig.site}/#${path}`);
  await expect.poll(() => rig.sprints.attempts.length).toBe(1);
  rig.sprints.attempts[0]!.send({ change: { case: 'all', value: { sprints } } });
  if (!withTasks) return;
  await expect.poll(() => rig.tasks.attempts.length).toBe(1);
  rig.tasks.attempts[0]!.send({ change: { case: 'all', value: { tasks } } });
}

boardTest('the board shows the server sprints, and the owner moves and orders the cards', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'A phone moves a sprint from its own page, which the next test covers.');
  await open(page, rig, `/p/${project.id}/board`, [first, second, third]);
  expect(rig.sprints.calls.map(({ body }) => body.scope)).toEqual([{ case: 'projectId', value: project.id }]);

  const planned = page.getByRole('region', { name: 'Planned', ...exact });
  const inProgress = page.getByRole('region', { name: 'In progress', ...exact });
  const card = (lane: typeof planned, name: string) => lane.locator('.sprint-card').filter({ hasText: name });
  await expect(planned.locator('.sprint-card h3')).toHaveText([first.name!, second.name!]);
  await expect(inProgress.locator('.sprint-card h3')).toHaveText([third.name!]);
  const one = card(planned, first.name!);
  for (const text of ['3 Plan', '1/3', 'Website']) await expect(one.getByText(text, exact)).toBeVisible();
  // A sprint counts no points since the owner's decision of 2026-12-06 (issue 1635).
  await expect(one).not.toContainText('points');
  await expect(one.getByTitle('Priority: High', exact)).toBeVisible();
  await expect(card(inProgress, third.name!).getByText('4 Build', exact)).toBeVisible();
  await expect(card(inProgress, third.name!).getByTitle('Priority: Low', exact)).toBeVisible();

  const filter = page.getByRole('textbox', { name: 'Filter sprints', ...exact });
  await filter.fill('roadmap');
  await expect(page.locator('.sprint-card h3')).toHaveText([third.name!]);
  await filter.fill('');
  await expect(page.locator('.sprint-card')).toHaveCount(3);

  // Within its lane a card takes its new place. The server's order is what the lane shows.
  await card(planned, second.name!).dragTo(card(planned, first.name!), { targetPosition: { x: 20, y: 4 } });
  await expect.poll(() => rig.rank.calls.map(({ body }) => [body.sprintId, body.beforeSprintId])).toEqual([[second.id, first.id]]);
  expect(rig.rank.calls[0]!.requestKey).toBeTruthy();
  rig.rank.calls[0]!.reply({ sprint: { ...second, rank: 0n } });
  rig.sprints.attempts[0]!.send({ change: { case: 'saved', value: { ...second, rank: 0n } } });
  await expect(planned.locator('.sprint-card h3')).toHaveText([second.name!, first.name!]);

  // Into another lane a card makes the workflow's move into that lane.
  await card(planned, first.name!).dragTo(inProgress);
  await expect.poll(() => rig.move.calls.map(({ body }) => [body.sprintId, body.toPhaseId, body.overrideGate])).toEqual([[first.id, 'build', false]]);
  rig.move.calls[0]!.reply({ sprint: { ...first, phaseId: 'build', lane: SprintLane.IN_PROGRESS } });
  rig.sprints.attempts[0]!.send({ change: { case: 'saved', value: { ...first, phaseId: 'build', lane: SprintLane.IN_PROGRESS, rank: 2n } } });
  await expect(inProgress.locator('.sprint-card h3')).toHaveText([third.name!, first.name!]);
  await expect(card(inProgress, first.name!).getByText('4 Build', exact)).toBeVisible();

  // No move of the workflow leads from 3 Plan to Done, so the lane takes no card.
  await card(planned, second.name!).dragTo(page.getByRole('region', { name: 'Done', ...exact }));
  await expect(page.locator('.sprint-card')).toHaveCount(3);
  expect(rig.move.calls).toHaveLength(1);

  await page.getByRole('link', { name: 'Table', ...exact }).click();
  const table = page.getByRole('table');
  await expect(table.getByRole('columnheader')).toHaveText(['Title', 'Epic', 'Priority', 'Team', 'Phase', 'Status', 'Tasks']);
  const row = table.getByRole('row').filter({ hasText: first.name! });
  for (const text of ['Website', 'High', '4 Build', 'In progress']) await expect(row.getByText(text, exact)).toBeVisible();
  await expect(row.getByRole('cell').last()).toHaveText('1 of 3');

  await page.getByRole('link', { name: 'Roadmap', ...exact }).click();
  await expect(page.getByRole('link', { name: `${third.name}`, exact: false }).first()).toBeVisible();
  await expect(page.locator('.rm-cell.epic').filter({ hasText: 'Website' })).toBeVisible();
  await expect(page.locator('a.rm-bar')).toHaveCount(3);
});

boardTest('the sprint page shows the goal, plan and tasks, a task history, and adds a task', async ({ page, rig }) => {
  await open(page, rig, `/p/${project.id}/sprint/${first.id}`, [first, second, third]);
  await expect(page.getByRole('heading', { name: first.name!, ...exact })).toBeVisible();
  await expect(page.getByText(first.goal!, exact).filter({ visible: true })).toBeVisible();

  const rows = page.locator('table.tk-tasks tbody tr');
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(0)).toContainText('Claimed');
  await expect(rows.nth(0)).toContainText(builder.name);
  await expect(rows.nth(1)).toContainText('Done');
  await expect(rows.nth(2)).toContainText('Queued');

  await page.getByRole('tab', { name: 'Plan', ...exact }).click();
  await expect(page.getByText('Read the sprints.\nDraw the lanes.', exact)).toBeVisible();
  await page.getByRole('tab', { name: 'Tasks', ...exact }).click();

  await page.getByRole('link', { name: '1.2', ...exact }).click();
  const doc = page.getByRole('article', { name: 'Draw the cards', ...exact });
  await expect(doc.getByRole('heading', { name: 'Outcome: Complete', ...exact })).toBeVisible();
  await expect(doc.getByText('The cards show their priority and points.', exact)).toBeVisible();
  await expect(doc.getByText('a'.repeat(40), exact)).toBeVisible();
  await expect(doc.getByText('src/client/ui/src/screens/project.tsx', exact)).toBeVisible();
  await expect(doc.getByRole('list', { name: 'History', ...exact })).toContainText('Builder 1 finished this task: Complete');
  await doc.getByRole('button', { name: 'Close the task', ...exact }).click();

  await page.getByRole('link', { name: '1.1', ...exact }).click();
  const claimed = page.getByRole('article', { name: 'Read the sprints', ...exact });
  const history = claimed.getByRole('list', { name: 'History', ...exact });
  await expect(history).toContainText('Project lead added this task');
  await expect(history).toContainText('Builder 1 claimed this task on Claude Code · claude-opus-5-5 · high');
  await expect(claimed.getByText('The lanes show the sprints.', exact)).toBeVisible();
  await claimed.getByRole('button', { name: 'Close the task', ...exact }).click();

  await page.getByRole('button', { name: 'Add task', ...exact }).click();
  const form = page.getByRole('form', { name: 'New task', ...exact });
  const submit = form.getByRole('button', { name: 'Add', ...exact });
  await form.getByRole('textbox', { name: 'Task title', ...exact }).fill('Show the history');
  await expect(submit).toBeDisabled();
  await form.getByRole('textbox', { name: 'Brief', ...exact }).fill('List each claim with its harness.');
  await form.getByRole('combobox', { name: 'Kind', ...exact }).selectOption({ label: 'Tests' });
  // The size is the task's complexity, and the form has no points (issue 1635).
  await expect(form.getByRole('spinbutton')).toHaveCount(0);
  await form.getByRole('combobox', { name: 'Size', ...exact }).selectOption({ label: 'High' });
  await submit.click();
  await expect.poll(() => rig.add.calls.map(({ body }) => [body.sprintId, body.task?.title, body.task?.brief, body.task?.kind, body.task?.complexity]))
    .toEqual([[first.id, 'Show the history', 'List each claim with its harness.', TaskKind.TESTS, WorkerComplexity.HIGH]]);
  expect(rig.add.calls[0]!.requestKey).toBeTruthy();
  const added = task({ id: 'task-4', number: 4, label: '1.4', title: 'Show the history', brief: 'List each claim with its harness.', kind: TaskKind.TESTS, complexity: WorkerComplexity.HIGH, state: TaskState.QUEUED, addedByOwner: true });
  rig.add.calls[0]!.reply({ task: added });
  await expect(page.getByText('Task added. The project lead was told.', exact)).toBeVisible();
  rig.tasks.attempts[0]!.send({ change: { case: 'saved', value: added } });
  await expect(rows).toHaveCount(4);
  await expect(rows.nth(3)).toContainText('Show the history');
  await expect(rows.nth(3)).toContainText('High');
  await expect(page.locator('table.tk-tasks thead th').nth(4)).toHaveText('Size');

  // The owner moves the sprint by a move of its workflow, from the sprint's own page.
  await page.getByRole('button', { name: '3 Plan, move to another phase', ...exact }).first().click();
  await page.getByRole('menuitem', { name: /4 Build/ }).click();
  await expect.poll(() => rig.move.calls.map(({ body }) => [body.sprintId, body.toPhaseId])).toEqual([[first.id, 'build']]);
  rig.move.calls[0]!.refuse(new ConnectError('The sprint moved already.', Code.FailedPrecondition));
  await expect(page.getByText('The sprint moved already.', exact)).toBeVisible();
});

boardTest('a task whose reply was lost is added once when the owner presses Add again', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The form and its call are the same on a phone.');
  await open(page, rig, `/p/${project.id}/sprint/${first.id}`, [first, second, third]);
  await page.getByRole('button', { name: 'Add task', ...exact }).click();
  const form = page.getByRole('form', { name: 'New task', ...exact });
  await form.getByRole('textbox', { name: 'Task title', ...exact }).fill('Count the retries');
  await form.getByRole('textbox', { name: 'Brief', ...exact }).fill('One task for one press.');
  const submit = form.getByRole('button', { name: 'Add', ...exact });
  // The server stores the task, and its reply does not reach the page. The connection stays, so the watches stay open.
  let drop = true;
  await page.route(`${rig.origin}/${WorkService.typeName}/AddTask`, async (route) => {
    if (route.request().method() !== 'POST' || !drop) return route.fallback();
    drop = false;
    await route.fetch();
    await route.abort('connectionreset');
  });
  await submit.click();
  await expect.poll(() => rig.add.calls.length).toBe(1);
  const added = task({ id: 'task-5', number: 5, label: '1.5', title: 'Count the retries', brief: 'One task for one press.', state: TaskState.QUEUED, addedByOwner: true });
  expect(rig.add.calls[0]!.commitReply({ task: added })).toBe(true);
  await expect(submit).toBeEnabled();
  await expect(form.getByRole('textbox', { name: 'Task title', ...exact })).toHaveValue('Count the retries');

  await submit.click();
  await expect.poll(() => rig.add.calls.length).toBe(2);
  expect(rig.add.calls[1]!.requestKey).toBe(rig.add.calls[0]!.requestKey);
  await expect.poll(() => rig.add.calls[1]!.replayed).toBe(true);
  await expect(page.getByText('Task added. The project lead was told.', exact)).toBeVisible();

  // Another task after it gets a key of its own.
  await page.getByRole('button', { name: 'Add task', ...exact }).click();
  await form.getByRole('textbox', { name: 'Task title', ...exact }).fill('Count the retries');
  await form.getByRole('textbox', { name: 'Brief', ...exact }).fill('One task for one press.');
  await submit.click();
  await expect.poll(() => rig.add.calls.length).toBe(3);
  expect(rig.add.calls[2]!.requestKey).not.toBe(rig.add.calls[0]!.requestKey);
  rig.add.calls[2]!.reply({ task: { ...added, id: 'task-6', label: '1.6' } });
});

boardTest('a workflow read that failed is read again, and the phases get their names', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The phase names are the same on a phone.');
  rig.workflowReads.failures = 1;
  await page.goto(`${rig.site}/#/p/${project.id}/board`);
  await expect.poll(() => rig.sprints.attempts.length).toBe(1);
  await expect.poll(() => rig.workflowReads.calls).toBe(1);
  rig.sprints.attempts[0]!.send({ change: { case: 'all', value: { sprints: [first, third] } } });
  const inProgress = page.getByRole('region', { name: 'In progress', ...exact });
  // A frame that arrives after the failed read reads the workflow again.
  await expect.poll(() => {
    rig.sprints.attempts[0]!.send({ change: { case: 'saved', value: third } });
    return rig.workflowReads.calls;
  }, { timeout: 5000 }).toBe(2);
  await expect(inProgress.locator('.sprint-card').filter({ hasText: third.name! }).getByText('4 Build', exact)).toBeVisible();
});

boardTest('the repository board shows the sprints of every project of the repository', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The repository board draws the same cards as the project board.');
  await open(page, rig, `/r/${repository.id}/board`, [first, otherSprint], false);
  expect(rig.sprints.calls.map(({ body }) => body.scope)).toEqual([{ case: 'repositoryId', value: repository.id }]);
  expect(rig.tasks.calls).toHaveLength(0);
  const planned = page.getByRole('region', { name: 'Planned', ...exact });
  await expect(planned.locator('.sprint-card h3')).toHaveText([first.name!, otherSprint.name!]);
  await expect(planned.locator('.sprint-card').filter({ hasText: otherSprint.name! }).getByText(other.name, exact)).toBeVisible();
  await expect(planned.locator('.sprint-card').filter({ hasText: first.name! }).getByText(project.name, exact)).toBeVisible();
});

const ran = {
  id: 'suite-web', label: 'Run the website suite', state: 'verified', verifierAgentId: lead.id,
  expectedResult: 'Record all website test outcomes.', candidate: 'a'.repeat(40), evidence: 'Run 17 reported one failing test.',
};

boardTest('acceptance opens from a board count even with no tasks and follows new evidence', async ({ page, rig }) => {
  const pending = { id: 'suite-browser', label: 'Run the browser suite', state: 'pending' };
  await open(page, rig, `/p/${project.id}/board`, [{ ...second, acceptance: [ran, pending] }]);
  const card = page.locator('.sprint-card');
  await expect(card).toContainText('1 of 2 verified');
  await expect(card).not.toContainText(ran.evidence);
  await card.getByRole('link', { name: '1 of 2 verified' }).click();
  const panel = page.getByRole('tabpanel', { name: 'Acceptance' });
  for (const text of [ran.label, ran.expectedResult, ran.candidate, ran.evidence, lead.name, 'Waiting for evidence']) {
    await expect(panel.getByText(text, exact)).toBeVisible();
  }
  rig.sprints.attempts[0]!.send({ change: { case: 'saved', value: {
    ...second, acceptance: [ran, { ...pending, state: 'verified', evidence: 'Run 18.' }],
  } } });
  await expect(panel).toContainText('2 of 2 verified');
  await expect(panel).toContainText('Run 18.');
  await page.getByRole('tab', { name: 'Tasks', ...exact }).click();
  await expect(page.getByText('No tasks', exact)).toBeVisible();
});

boardTest('a check shows whether a Studio record or only the reviewer supports it', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The lines are the same on a phone.');
  const place = { machineId: machine.id, harness: 'claude', modelId: 'claude-opus-5-6', commit: ran.candidate };
  const runId = '019b6c1e-5d5f-7a41-9f0e-3c1f7d2a9b10';
  const checks = [
    { ...ran, evidence: 'Every suite ran.', observation: { ...place, method: 'test', runId, runResult: 'passed' } },
    { ...ran, id: 'known', label: 'Report known failures', evidence: 'One test fails.', observation: { ...place, method: 'test', runId, runResult: 'failed' } },
    { ...ran, id: 'dialog', label: 'Open the dialog', evidence: 'The dialog fits.', observation: { ...place, commit: 'b'.repeat(40), method: 'preview' } },
    { ...ran, id: 'home', label: 'Open Home', evidence: 'Home shows its cards.', observation: { ...place, method: 'preview', previewConfirmed: true } },
    { ...ran, id: 'repair', label: 'Save the value', state: 'repairing', evidence: 'The value is lost.', observation: place },
    { ...ran, id: 'older', label: 'An older check', evidence: 'Seen before this record.' },
  ];
  await open(page, rig, `/p/${project.id}/board`, [{ ...second, acceptance: checks }]);
  await page.locator('.sprint-card .acceptance-link').click();
  const row = (id: string) => page.locator(`[data-check-id="${id}"]`);
  const tested = row(ran.id);
  await expect(tested).toContainText('MethodTest run');
  await expect(tested).toContainText(`${machine.name} · Claude Code · claude-opus-5-6`);
  await expect(tested).toContainText('Studio test resultPassed');
  await expect(tested.getByRole('link', { name: runId, ...exact })).toHaveAttribute('href', `#/r/${repository.id}/tests?run=${runId}`);
  await expect(tested).not.toContainText('Agent report only');
  await expect(tested.getByText('Commit', exact)).toHaveCount(0);
  await expect(row('known')).toContainText('Studio test resultFailed');
  await expect(row('dialog')).toContainText('The dialog fits. Agent report only');
  await expect(row('dialog')).toContainText('MethodBrowser preview');
  await expect(row('dialog')).toContainText('Commit' + 'b'.repeat(40));
  await expect(row('home')).toContainText('Browser previewRecorded by Studio');
  await expect(row('home')).not.toContainText('Agent report only');
  await expect(row('repair')).toContainText('EvidenceThe value is lost.');
  await expect(row('repair')).toContainText('Reviewer environment');
  for (const id of ['repair', 'older']) await expect(row(id)).not.toContainText('Agent report only');
  await expect(row('older')).not.toContainText('Reviewer environment');
});

boardTest('project acceptance counts a shared outcome once and filters decisions by assignment', async ({ page, rig }) => {
  const repair = { ...ran, state: 'repairing', evidence: 'Run 17 used a different checkout.' };
  await open(page, rig, `/p/${project.id}/center`, [{ ...first, acceptance: [
    ran, { id: 'preserve', label: 'Preserve checkout', state: 'verifying' }, { id: 'old', label: 'Previous release', state: 'legacy' },
  ] }]);
  rig.tasks.attempts[0]!.send({ change: { case: 'saved', value: { ...tasks[0], acceptance: [repair] } } });
  const question = 'Which checkout should be used?';
  await expect.poll(() => rig.requests.attempts.length).toBe(1);
  rig.requests.attempts[0]!.send({ change: { case: 'all', value: { requests: [{
    id: 'decision', state: RequestState.OPEN, projectId: project.id, agentId: lead.id, sprintId: first.id, taskId: tasks[0]!.id,
    body: { case: 'question', value: { questions: [{ text: question }] } },
  }] } } });
  const widget = page.getByRole('region', { name: 'Acceptance' });
  await expect(widget).toContainText('0 of 2 verified');
  await expect(widget).toContainText('Legacy evidence');
  await expect(widget).toContainText('Under review');
  await expect(widget).toContainText(question);
  await widget.getByRole('checkbox', { name: 'Needs your decision' }).check();
  await expect(widget).not.toContainText('Under review');
  await widget.getByText(/Repairing 1/).click();
  await widget.getByText(ran.label, exact).click();
  await expect(widget.getByRole('link', { name: question })).toBeVisible();
  await expect(widget).toContainText(repair.evidence);
  await widget.getByRole('link', { name: /Read the sprints/ }).click();
  const doc = page.getByRole('article', { name: 'Read the sprints' });
  await expect(doc).toContainText('0 of 1 verified');
  await expect(doc).toContainText(repair.evidence);
  await doc.getByRole('button', { name: 'Close the task' }).click();
  await page.getByRole('link', { name: '0 of 1 verified' }).click();
  await expect(doc).toBeVisible();
});

boardTest('an agreed requirement without a sprint remains visible beside the checklist totals', async ({ page, rig }) => {
  await open(page, rig, `/p/${project.id}/center`, []);
  await expect.poll(() => rig.stages.attempts.length).toBeGreaterThan(0);
  rig.stages.attempts.at(-1)!.send({ change: { case: 'all', value: { stages: [{ id: project.id, endResult: {
    agreed: true, revision: 1, statements: [
      { number: 1, text: 'Show each board lane.' },
      { number: 2, text: 'Exclude editing.', exclusion: true },
      { number: 3, text: 'Optional board filters.', pending: true },
      { number: 4, text: 'Old lane names.', removed: true },
    ],
  } }] } } });
  const acceptance = page.getByRole('region', { name: 'Acceptance' });
  await acceptance.getByText(/Agreed requirements without a sprint 1/).click();
  await expect(acceptance.getByRole('link', { name: '1. Show each board lane.' })).toHaveAttribute('href', /end-result$/);
  await expect(acceptance).not.toContainText('verified');
  rig.sprints.attempts[0]!.send({ change: { case: 'saved', value: { ...first, statements: [1], acceptance: [ran] } } });
  await expect(acceptance).toContainText('1 of 1 verified');
  await expect(acceptance).not.toContainText('without a sprint');
});
