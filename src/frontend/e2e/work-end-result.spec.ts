// The End result view from the server, and the statement references of the composer
// (stage 1, part 3, item s1-loop-B-W1).
//
// The website is the real build. It connects to a fixture server through its own discovery and
// watches. The fixture answers WorkService and AgentService by hand, so each check sees the calls
// that the website makes and the records that it shows.
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  MoveActor, PhaseScope, SprintLane, SprintPriority, TaskKind, TaskState, WorkService, WorkerComplexity,
  type ProjectStageSchema, type SprintSchema, type TaskSchema, type WorkflowSchema,
} from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const minute = 60_000;
const now = Date.now();

const machine = { id: 'er-machine', name: 'End result machine', state: ClientState.ONLINE, agentLimit: 4 };
const folder = { id: 'er-folder', clientId: machine.id, resolvedPath: '/fixture/end-result' };
const repository = { id: 'er-repo', name: 'End result repository', folders: [folder] };
const project = {
  id: 'er-project', name: 'End result project', goal: 'The goal the owner typed.', leadAgentId: 'er-lead',
  repositoryId: repository.id, folderId: folder.id, clientId: machine.id,
};
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const root = `/p/${project.id}`;

const workflow: MessageInitShape<typeof WorkflowSchema> = {
  version: 1, name: 'Build loop',
  phases: [
    { id: 'define', name: '1 Define', scope: PhaseScope.PROJECT, first: true },
    { id: 'design', name: '2 Design and teams', scope: PhaseScope.PROJECT },
    { id: 'plan', name: '3 Plan', lane: SprintLane.PLANNED, scope: PhaseScope.SPRINT, first: true },
    { id: 'build', name: '4 Build', lane: SprintLane.IN_PROGRESS, scope: PhaseScope.SPRINT },
  ],
  moves: [
    { fromPhaseId: 'define', toPhaseId: 'design', by: MoveActor.OWNER, gate: 'end_result_agreed', label: 'End result agreed' },
    { fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.LEAD, label: 'Plan agreed' },
  ],
};
const sprint: MessageInitShape<typeof SprintSchema> = {
  id: 'er-sprint', projectId: project.id, number: 1, label: '1', name: 'Cards from the server', goal: 'Cards show points.',
  phaseId: 'build', lane: SprintLane.IN_PROGRESS, priority: SprintPriority.NORMAL, rank: 1n, statements: [1], taskCounts: { claimed: 1 },
  outputs: [{ phaseId: 'plan', text: 'The plan names three tasks.', url: 'https://example.com/plan', at: timestampFromMs(now - 30 * minute) }],
  createdAt: timestampFromMs(now - 60 * minute), phaseEnteredAt: timestampFromMs(now - 30 * minute),
};
const task: MessageInitShape<typeof TaskSchema> = {
  id: 'er-task-1', projectId: project.id, sprintId: sprint.id, number: 1, label: '1.1', title: 'Draw the cards', brief: 'Cards with points.',
  kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM, state: TaskState.QUEUED,
};

type StageInit = MessageInitShape<typeof ProjectStageSchema>;
const draft = {
  id: project.id, phaseId: 'define', phaseEnteredAt: timestampFromMs(now - 90 * minute),
  endResult: {
    goal: 'Show the work of every sprint on one board.', revision: 2, agreed: false,
    statements: [
      { number: 1, text: 'A card shows its points and its phase.', earlier: [{ revision: 1, text: 'A card shows its points.', until: timestampFromMs(now - 10 * minute) }] },
      { number: 2, text: 'A phone shows one lane at a time.' },
      { number: 3, text: 'Printing the board.', exclusion: true },
      { number: 4, text: 'A dropped line.', removed: true },
    ],
    nextSteps: 'Plan the first sprint.',
  },
} satisfies StageInit;
const agreedStage = {
  ...draft, phaseId: 'design',
  endResult: { ...draft.endResult, agreed: true, agreedRevision: 2, agreedAt: timestampFromMs(Date.now()) },
} satisfies StageInit;

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const stages = controlledAgentWatch(WorkService.method.watchProjectStages);
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const tasks = controlledAgentWatch(WorkService.method.watchTasks);
  const agree = controlledAgentUnary(WorkService.method.agreeEndResult);
  const reopen = controlledAgentUnary(WorkService.method.reopenEndResult);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  // The page holds several watches, so the fixture speaks HTTP/2 as the stack does.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: 1, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName],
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
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      router.rpc(WorkService.method.getWorkflow, () => ({ workflow }));
      for (const endpoint of [stages, sprints, tasks, agree, reopen, thread, send]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, stages, sprints, tasks, agree, reopen, thread, send };
}

type Rig = Awaited<ReturnType<typeof peer>> & { site: string };
const endResultTest = test.extend<{ rig: Rig }>({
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
endResultTest.use({ ignoreHTTPSErrors: true });

/** Opens the End result view and answers its watches: the project's stage, then the board's sprints. */
async function openEndResult(page: Page, rig: Rig) {
  await page.goto(`${rig.site}/#${root}/end-result`);
  await expect.poll(() => rig.stages.attempts.length).toBe(1);
  expect(rig.stages.calls[0]!.body.projectId).toBe(project.id);
  rig.stages.attempts[0]!.send({ change: { case: 'all', value: { stages: [draft] } } });
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.attempts.at(-1)!.send({ change: { case: 'all', value: { sprints: [sprint] } } });
  return page.getByRole('complementary', { name: 'End result', ...exact });
}

endResultTest('the owner reads the draft, agrees it and reopens it', async ({ page, rig }, info) => {
  endResultTest.skip(info.project.name === 'phone', 'The phone shows the same view in one column; the desktop run covers the records and the calls.');
  const view = await openEndResult(page, rig);

  // The draft: its revision, its goal, its statements with their sprints, its exclusions and its next steps.
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  await expect(view.getByText(draft.endResult!.goal!, exact)).toBeVisible();
  const first = view.locator(`#mc-st-${project.id}-1`);
  await expect(first.getByText('A card shows its points and its phase.', exact)).toBeVisible();
  await expect(first.locator('.mc-st-state')).toHaveText('Changed');
  await expect(first.getByRole('link', { name: 'Sprint 1 Cards from the server · 4 Build', ...exact })).toHaveAttribute('href', `#${root}/sprint/${sprint.id}`);
  await expect(view.locator(`#mc-st-${project.id}-4`).locator('.mc-st-state')).toHaveText('Dropped');
  await expect(view.locator(`#mc-st-${project.id}-4`).getByRole('button', { name: 'Write to the lead', ...exact })).toHaveCount(0);
  const outOfScope = view.locator('section').filter({ has: page.getByRole('heading', { name: 'Out of scope', ...exact }) });
  await expect(outOfScope.getByText('Printing the board.', exact)).toBeVisible();
  await expect(view.getByText('Plan the first sprint.', exact)).toBeVisible();

  // The earlier wording and the evidence open under the statement.
  await first.getByRole('button', { name: 'Earlier wording', ...exact }).click();
  await expect(first.locator('.mc-was').filter({ hasText: 'Draft 1:' })).toContainText('A card shows its points.');
  await first.getByRole('button', { name: 'Evidence', ...exact }).click();
  const proof = first.locator('.mc-was').filter({ hasText: 'Sprint 1, 3 Plan:' });
  await expect(proof).toContainText('The plan names three tasks.');
  await expect(proof.getByRole('link', { name: 'Open', ...exact })).toHaveAttribute('href', 'https://example.com/plan');

  // Agree sends the revision that the owner read. The project enters its next phase.
  await view.getByRole('button', { name: 'Agree and enter 2 Design and teams', ...exact }).click();
  await expect.poll(() => rig.agree.calls.length).toBe(1);
  expect(rig.agree.calls[0]!.requestKey).toBeTruthy();
  expect(rig.agree.calls[0]!.body).toMatchObject({ projectId: project.id, revision: 2 });
  rig.agree.calls[0]!.reply({ stage: agreedStage });
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Agreed');
  // An agreed statement says how far its sprints delivered it.
  await expect(first.locator('.mc-st-state')).toHaveText('Being built');
  await expect(view.locator(`#mc-st-${project.id}-2`).locator('.mc-st-state')).toHaveText('Not started');

  // Reopen makes it a draft again. The watch's next frame wins over the reply.
  await view.getByRole('button', { name: 'Reopen', ...exact }).click();
  await expect.poll(() => rig.reopen.calls.length).toBe(1);
  expect(rig.reopen.calls[0]!.body.projectId).toBe(project.id);
  rig.reopen.calls[0]!.reply({ stage: { ...draft, phaseId: 'design' } });
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  rig.stages.attempts[0]!.send({ change: { case: 'saved', value: { ...draft, endResult: { ...draft.endResult, revision: 3 } } } });
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 3');
  await expect(view.getByRole('button', { name: 'Agree and enter 2 Design and teams', ...exact })).toBeEnabled();
});

endResultTest('an owner decides every proposal on the revision they read and sees later additions separately', async ({ page, rig }) => {
  const view = await openEndResult(page, rig);
  // Define opens the lead's conversation on narrow screens. Switch to the document.
  if (page.viewportSize()!.width <= 1100) await page.getByRole('button', { name: 'Hide the conversation with the project lead', ...exact }).click();
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  const requested = { number: 1, text: 'Show the board.' };
  const approval = { number: 2, text: 'Require approval to move each card.', proposed: true, pending: true,
    failurePrevented: 'A card could move by mistake.', ownerWork: 'Review every move.', canDefer: true };
  const undo = { number: 3, text: 'Allow an undo.', proposed: true, pending: true,
    failurePrevented: 'A move may be irreversible.', ownerWork: 'None.', canDefer: false };
  const propose = (revision: number) => rig.stages.attempts[0]!.send({ change: { case: 'saved', value: {
    ...draft, endResult: { ...draft.endResult, revision, statements: [requested, approval, undo] },
  } } });
  propose(3);
  const byNumber = (number: number) => view.locator(`#mc-st-${project.id}-${number}`);
  const choose = (number: number, name: string) => view.getByRole('radiogroup', { name: 'Proposal ' + number, ...exact }).getByRole('radio', { name, ...exact });
  const agree = view.getByRole('button', { name: 'Agree and enter 2 Design and teams', ...exact });
  await expect(byNumber(1)).toContainText('Requested by you');
  await expect(byNumber(1).getByRole('radio')).toHaveCount(0);
  await expect(byNumber(2)).toContainText('Proposed by an agent');
  await expect(byNumber(2).locator('dd')).toHaveText([approval.failurePrevented, approval.ownerWork, 'Yes']);
  await expect(byNumber(3).locator('dd')).toHaveText([undo.failurePrevented, undo.ownerWork, 'No']);
  await expect(view.getByRole('radio', { checked: true })).toHaveCount(0);
  await expect(agree).toBeDisabled();
  await choose(2, 'Accept').check();
  await expect(agree).toBeDisabled();
  await choose(3, 'Accept').check();
  await expect(agree).toBeEnabled();
  propose(4);
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 4');
  await expect(view.getByRole('radio', { checked: true })).toHaveCount(0);
  await expect(agree).toBeDisabled();
  await choose(2, 'Drop').check();
  await choose(3, 'Accept').check();
  await agree.click();
  await expect.poll(() => rig.agree.calls.length).toBe(1);
  expect(rig.agree.calls[0]!.body).toMatchObject({ revision: 4, acceptNumbers: [3], dropNumbers: [2] });
  await expect(choose(2, 'Accept')).toBeDisabled();
  const decided = [requested, { ...approval, pending: false, exclusion: true, droppedByOwner: true }, { ...undo, pending: false }];
  const agreed = { ...agreedStage.endResult, revision: 4, agreedRevision: 4, statements: decided };
  rig.agree.calls[0]!.reply({ stage: { ...agreedStage, endResult: agreed } });
  await expect(view.getByRole('radio')).toHaveCount(0);
  const exclusions = view.locator('section').filter({ has: page.getByRole('heading', { name: 'Out of scope', ...exact }) });
  await expect(exclusions).toContainText(approval.text);
  await expect(exclusions).toContainText(approval.ownerWork);
  await expect(exclusions).toContainText('Dropped by you');
  await expect(byNumber(3)).toContainText('Accepted by you');

  const later = { ...approval, number: 4, text: 'Add a weekly audit.', ownerWork: 'Read the report every week.' };
  rig.stages.attempts[0]!.send({ change: { case: 'saved', value: { ...agreedStage, endResult: { ...agreed, revision: 5, statements: [...decided, later] } } } });
  const save = view.getByRole('button', { name: 'Save decisions', ...exact });
  await expect(save).toBeDisabled();
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Proposals in revision 5');
  await expect(view.locator('.mc-tally')).toContainText('1 not started');
  await expect(byNumber(4)).toContainText(later.ownerWork);
  await choose(4, 'Drop').check();
  await save.click();
  await expect.poll(() => rig.agree.calls.length).toBe(2);
  expect(rig.agree.calls[1]!.body).toMatchObject({ revision: 5, acceptNumbers: [], dropNumbers: [4] });
  expect(rig.agree.calls[1]!.requestKey).not.toBe(rig.agree.calls[0]!.requestKey);
  rig.agree.calls[1]!.reply({ stage: { ...agreedStage, endResult: { ...agreed, revision: 5, agreedRevision: 5,
    statements: [...decided, { ...later, pending: false, exclusion: true, droppedByOwner: true }] } } });
  await expect(exclusions).toContainText(later.text);
  await expect(exclusions).toContainText(approval.text);
  expect(rig.reopen.calls).toHaveLength(0);
});

endResultTest('a message to the lead names statements of the end result', async ({ page, rig }, info) => {
  endResultTest.skip(info.project.name === 'phone', 'The composer is the same on a phone; the desktop run covers the call.');
  const view = await openEndResult(page, rig);

  // A statement's button puts it into the lead's composer as a chip.
  await view.locator(`#mc-st-${project.id}-2`).getByRole('button', { name: 'Write to the lead', ...exact }).click();
  await expect.poll(() => rig.thread.calls.some(({ body }) => body.agentId === lead.id)).toBe(true);
  rig.thread.attempts[rig.thread.calls.findIndex(({ body }) => body.agentId === lead.id)]!
    .send({ change: { case: 'all', value: { threadRevision: 1n, items: [] } } });
  const box = page.locator('.mc-talk');
  await expect(box.locator('.ctx .chip')).toHaveText(['2. A phone shows one lane at a time.']);

  // The picker of a lead's composer offers statements beside tasks.
  await box.getByRole('button', { name: 'Add a task or a statement', ...exact }).click();
  await expect.poll(() => rig.tasks.attempts.length).toBeGreaterThan(0);
  rig.tasks.attempts.at(-1)!.send({ change: { case: 'all', value: { tasks: [task] } } });
  await expect(box.getByRole('button', { name: '4. A dropped line.', ...exact })).toHaveCount(0);
  await box.getByRole('button', { name: '1. A card shows its points and its phase.', ...exact }).click();
  await box.getByRole('button', { name: 'Add a task or a statement', ...exact }).click();
  await box.getByRole('button', { name: '1.1 Draw the cards', ...exact }).click();
  await expect(box.locator('.ctx .chip')).toHaveCount(3);

  await box.getByRole('textbox', { name: 'Message', ...exact }).fill('Phones need a lane switch.');
  await box.getByRole('button', { name: 'Send', ...exact }).click();
  await expect.poll(() => rig.send.calls.length).toBe(1);
  const sent = rig.send.calls[0]!;
  expect(sent.requestKey).toBeTruthy();
  expect(sent.body.agentId).toBe(lead.id);
  expect(sent.body.text).toBe('Phones need a lane switch.');
  expect(sent.body.references.map((r) => r.target)).toEqual([
    { case: 'statementNumber', value: 2 }, { case: 'statementNumber', value: 1 }, { case: 'taskId', value: task.id },
  ]);
  sent.reply({ turn: 1n, item: 1n });
  await expect(box.locator('.ctx .chip')).toHaveCount(0);
});

endResultTest('a late reply to Agree does not replace the newer stage that the watch delivered', async ({ page, rig }, info) => {
  endResultTest.skip(info.project.name === 'phone', 'The records are the same on a phone.');
  const view = await openEndResult(page, rig);
  await view.getByRole('button', { name: 'Agree and enter 2 Design and teams', ...exact }).click();
  await expect.poll(() => rig.agree.calls.length).toBe(1);
  // Before the reply arrives, the lead writes the next steps of the agreed end result, and the watch delivers them.
  const newer: StageInit = { ...agreedStage, endResult: { ...agreedStage.endResult, nextSteps: 'Form the teams.' } };
  rig.stages.attempts[0]!.send({ change: { case: 'saved', value: newer } });
  await expect(view.getByText('Form the teams.', exact)).toBeVisible();
  const reopen = view.getByRole('button', { name: 'Reopen', ...exact });
  await expect(reopen).toBeDisabled();
  rig.agree.calls[0]!.reply({ stage: agreedStage });
  await expect(reopen).toBeEnabled();
  await expect(view.getByText('Plan the first sprint.', exact)).toHaveCount(0);
  await expect(view.getByText('Form the teams.', exact)).toBeVisible();
});

endResultTest('a project past Define opens on its Command center from a page that holds no stage', async ({ page, rig }, info) => {
  endResultTest.skip(info.project.name === 'phone', 'The phone hides the project tree; the desktop run covers the address.');
  await page.goto(`${rig.site}/#/machines`);
  await page.getByRole('button', { name: `Expand ${repository.name}`, ...exact }).click();
  const row = page.locator('.tree-row.project').filter({ hasText: project.name }).getByRole('link').first();
  await expect(row).toBeVisible();
  expect(rig.stages.attempts).toHaveLength(0);
  await row.click();
  await expect.poll(() => rig.stages.attempts.length).toBe(1);
  rig.stages.attempts[0]!.send({ change: { case: 'all', value: { stages: [agreedStage] } } });
  await expect.poll(() => new URL(page.url()).hash).toBe(`#${root}/center`);
});
