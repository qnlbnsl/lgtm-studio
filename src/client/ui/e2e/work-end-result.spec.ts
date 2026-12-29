// The End result view from the server, and the statement references of the composer
// (stage 1, part 3, item s1-loop-B-W1).
//
// The website is the real build. It connects to a fixture server through its own discovery and
// watches. The fixture answers WorkService and AgentService by hand, so each check sees the calls
// that the website makes and the records that it shows.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  MoveActor, PhaseScope, SprintLane, SprintPriority, TaskKind, TaskState, WorkService, WorkerComplexity,
  type ProjectStageSchema, type SprintSchema, type TaskSchema, type WorkflowSchema,
} from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, serveAgentServer } from './support/agent-server';
import { planningWatches } from './support/planning-watch';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const minute = 60_000;
const now = Date.now();

const machine = { id: 'er-machine', name: 'End result machine', state: RunnerState.ONLINE, agentLimit: 4 };
const folder = { id: 'er-folder', runnerId: machine.id, resolvedPath: '/fixture/end-result' };
const repository = { id: 'er-repo', name: 'End result repository', folders: [folder] };
const project = {
  id: 'er-project', name: 'End result project', goal: 'The goal the owner typed.', leadAgentId: 'er-lead',
  repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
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

async function peer(pageOrigin: string, importing = false) {
  const { stages, sprints, tasks } = planningWatches();
  const retry = controlledAgentUnary(WorkService.method.moveSprint);
  const agree = controlledAgentUnary(WorkService.method.agreeEndResult);
  const reopen = controlledAgentUnary(WorkService.method.reopenEndResult);
  const threadRequests: string[] = [];
  const send = controlledAgentUnary(AgentService.method.sendMessage);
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
        yield { change: { case: 'all', value: { projects: [importing ? { ...project, kind: ProjectKind.IMPORT, importRequestId: 'import-1', importDeliverables: ['Cards'] } : project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [lead] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      // The phone closes the conversation while the owner reads the document.
      // Opening it again starts a new thread watch.
      router.rpc(AgentService.method.watchThread, async function* ({ agentId }, { signal }) {
        threadRequests.push(agentId);
        if (agentId === lead.id) yield { change: { case: 'all', value: { threadRevision: lead.threadRevision, items: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.getWorkflow, () => ({ workflow }));
      for (const endpoint of [stages, sprints, tasks, retry, agree, reopen, send]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, stages, sprints, tasks, retry, agree, reopen, threadRequests, send };
}

type Rig = Awaited<ReturnType<typeof peer>> & { site: string };
const endResultTest = test.extend<{ rig: Rig; importing: boolean }>({
  importing: [false, { option: true }],
  rig: async ({ page, website, importing }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin, importing);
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
  expect(rig.stages.calls[0]!.projectId).toBeUndefined();
  rig.stages.start([draft]);
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.start([sprint]);
  // Define opens the lead's conversation on narrow screens. Switch to the document.
  if (page.viewportSize()!.width <= 1100) await page.getByRole('button', { name: 'Hide the conversation with the project lead', ...exact }).click();
  return page.getByRole('complementary', { name: 'End result', ...exact });
}

endResultTest('the owner reads the draft, agrees it and reopens it', async ({ page, rig }) => {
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
  rig.agree.calls[0]!.reply({ stage: rig.stages.remember(agreedStage) });
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Agreed');
  // An agreed statement says how far its sprints delivered it.
  await expect(first.locator('.mc-st-state')).toHaveText('Being built');
  await expect(view.locator(`#mc-st-${project.id}-2`).locator('.mc-st-state')).toHaveText('Not started');

  // Reopen makes it a draft again. The watch's next frame wins over the reply.
  await view.getByRole('button', { name: 'Reopen', ...exact }).click();
  await expect.poll(() => rig.reopen.calls.length).toBe(1);
  expect(rig.reopen.calls[0]!.body.projectId).toBe(project.id);
  rig.reopen.calls[0]!.reply({ stage: rig.stages.remember({ ...draft, phaseId: 'design' }) });
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  rig.stages.save({ ...draft, endResult: { ...draft.endResult, revision: 3 } });
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 3');
  await expect(view.getByRole('button', { name: 'Agree and enter 2 Design and teams', ...exact })).toBeEnabled();
});

endResultTest('an owner decides every proposal on the revision they read and sees later additions separately', async ({ page, rig }) => {
  const view = await openEndResult(page, rig);
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  const requested = { number: 1, text: 'Show the board.' };
  const approval = { number: 2, text: 'Require approval to move each card.', proposed: true, pending: true,
    failurePrevented: 'A card could move by mistake.', ownerWork: 'Review every move.', canDefer: true };
  const undo = { number: 3, text: 'Allow an undo.', proposed: true, pending: true,
    failurePrevented: 'A move may be irreversible.', ownerWork: 'None.', canDefer: false };
  const propose = (revision: number) => rig.stages.save({
    ...draft, endResult: { ...draft.endResult, revision, statements: [requested, approval, undo], nextSteps: 'Check the completed work. '.repeat(180) },
  });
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
  const body = view.locator('.mc-doc-body');
  await body.evaluate(el => { el.scrollTop = el.scrollHeight; });
  await view.getByRole('button', { name: '2 decisions left' }).click();
  await expect(choose(2, 'Accept')).toBeFocused();
  await expect(choose(2, 'Accept')).toBeInViewport();
  await expect(view.getByRole('radio', { checked: true })).toHaveCount(0);
  await choose(2, 'Accept').check();
  await expect(agree).toBeDisabled();
  await body.evaluate(el => { el.scrollTop = el.scrollHeight; });
  await view.getByRole('button', { name: '1 decision left' }).click();
  await expect(choose(3, 'Accept')).toBeFocused();
  await expect(choose(3, 'Accept')).toBeInViewport();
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
  rig.agree.calls[0]!.reply({ stage: rig.stages.remember({ ...agreedStage, endResult: agreed }) });
  await expect(view.getByRole('radio')).toHaveCount(0);
  const exclusions = view.locator('section').filter({ has: page.getByRole('heading', { name: 'Out of scope', ...exact }) });
  await expect(exclusions).toContainText(approval.text);
  await expect(exclusions).toContainText(approval.ownerWork);
  await expect(exclusions).toContainText('Dropped by you');
  await expect(byNumber(3)).toContainText('Accepted by you');

  const later = { ...approval, number: 4, text: 'Add a weekly audit.', ownerWork: 'Read the report every week.' };
  rig.stages.save({ ...agreedStage, endResult: { ...agreed, revision: 5, statements: [...decided, later] } });
  const save = view.getByRole('button', { name: 'Save decisions', ...exact });
  await expect(save).toBeDisabled();
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Proposals in revision 5');
  // A replacement watch needs the full revision before the owner can decide.
  const opened = rig.stages.attempts.length;
  rig.stages.attempts.at(-1)!.send('end');
  await expect.poll(() => rig.stages.attempts.length).toBeGreaterThan(opened);
  expect(rig.stages.calls.at(-1)!.projectId).toBeUndefined();
  await expect(save).toBeDisabled();
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Proposals in revision 5');
  await expect(view.locator('.mc-tally')).toContainText('1 not started');
  await expect(byNumber(4)).toContainText(later.ownerWork);
  await choose(4, 'Drop').check();
  await save.click();
  await expect.poll(() => rig.agree.calls.length).toBe(2);
  expect(rig.agree.calls[1]!.body).toMatchObject({ revision: 5, acceptNumbers: [], dropNumbers: [4] });
  expect(rig.agree.calls[1]!.requestKey).not.toBe(rig.agree.calls[0]!.requestKey);
  rig.agree.calls[1]!.reply({ stage: rig.stages.remember({ ...agreedStage, endResult: { ...agreed, revision: 5, agreedRevision: 5,
    statements: [...decided, { ...later, pending: false, exclusion: true, droppedByOwner: true }] } }) });
  await expect(exclusions).toContainText(later.text);
  await expect(exclusions).toContainText(approval.text);
  expect(rig.reopen.calls).toHaveLength(0);
});

endResultTest('a message to the lead names statements of the end result', async ({ page, rig }) => {
  const view = await openEndResult(page, rig);

  // A statement's button puts it into the lead's composer as a chip.
  await view.locator(`#mc-st-${project.id}-2`).getByRole('button', { name: 'Write to the lead', ...exact }).click();
  await expect.poll(() => rig.threadRequests).toContain(lead.id);
  const box = page.locator('.mc-talk');
  await expect(box.locator('.ctx .chip')).toHaveText(['2. A phone shows one lane at a time.']);

  // The picker of a lead's composer offers statements beside tasks.
  await box.getByRole('button', { name: 'Add a task or a statement', ...exact }).click();
  await expect.poll(() => rig.tasks.attempts.length).toBeGreaterThan(0);
  rig.tasks.start([task]);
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

endResultTest('a late reply to Agree does not replace the newer stage that the watch delivered', async ({ page, rig }) => {
  const view = await openEndResult(page, rig);
  await view.getByRole('button', { name: 'Agree and enter 2 Design and teams', ...exact }).click();
  await expect.poll(() => rig.agree.calls.length).toBe(1);
  // Before the reply arrives, the lead writes the next steps of the agreed end result, and the watch delivers them.
  const newer: StageInit = { ...agreedStage, endResult: { ...agreedStage.endResult, nextSteps: 'Form the teams.' } };
  rig.stages.save(newer);
  await expect(view.getByText('Form the teams.', exact)).toBeVisible();
  const reopen = view.getByRole('button', { name: 'Reopen', ...exact });
  await expect(reopen).toBeDisabled();
  rig.agree.calls[0]!.reply({ stage: agreedStage });
  await expect(reopen).toBeEnabled();
  await expect(view.getByText('Plan the first sprint.', exact)).toHaveCount(0);
  await expect(view.getByText('Form the teams.', exact)).toBeVisible();
});

endResultTest('a project past Define reuses the decision watch when opened from Machines', async ({ page, rig }, info) => {
  await page.goto(`${rig.site}/#/machines`);
  if (info.project.name === 'phone') await page.getByRole('button', { name: 'Open navigation', ...exact }).click();
  await page.getByRole('button', { name: `Expand ${repository.name}`, ...exact }).click();
  const row = page.locator('.tree-row.project').filter({ hasText: project.name }).getByRole('link').first();
  await expect(row).toBeVisible();
  await expect.poll(() => rig.stages.attempts.length).toBe(1);
  await row.click();
  await expect.poll(() => rig.stages.attempts.length).toBe(1);
  rig.stages.start([agreedStage]);
  await expect.poll(() => new URL(page.url()).hash).toBe(`#${root}/center`);
});

endResultTest('a long replacement keeps the decision visible and discloses every check without changing a choice', async ({ page, rig }) => {
  const view = await openEndResult(page, rig);
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  const checks = [
    '[screens:37] Keep both screen inventories.',
    'Use the same dialog and panel hosts as the application.',
    'In the questions demo, Discuss opens a thread.',
    'In the changes demo, Discard opens a confirmation without changing files.',
    'Keep the previous tab fixes.',
    'Collect evidence for each control.',
    'Run the local page check.',
    'Record each field.',
    'Keep changes inside the mockups folder. ' + 'a'.repeat(240),
  ];
  const intro = 'Amend statement 2: Record sample pages for the project screens, built from the real components. This allows one more fix-and-review round and adds these checks:';
  const amendment = { number: 7, text: [intro, ...checks].join('\n- '), proposed: true, pending: true,
    failurePrevented: 'Two controls do nothing.', ownerWork: 'One decision.', canDefer: true };
  rig.stages.save({ ...agreedStage, endResult: { ...agreedStage.endResult, revision: 3, statements: [...draft.endResult.statements, amendment] } });
  const card = view.locator('.mc-proposals');
  await expect(card.getByRole('heading', { name: 'Record sample pages for the project screens, built from the real components.' })).toBeVisible();
  await expect(card).toContainText('Replaces statement 2');
  await expect(card.getByText(amendment.failurePrevented)).toBeVisible();
  await expect(card.getByText(amendment.ownerWork)).toBeVisible();
  await expect(card.locator('.mc-comparison summary')).toContainText('+10 −1');
  await expect(card.getByText('Accepting also allows another fix and review.')).toBeVisible();
  const details = card.locator('.mc-disclosure');
  await expect(details.locator('p')).toBeHidden();
  const accept = card.getByRole('radio', { name: 'Accept' });
  await expect(accept).not.toBeChecked();
  await expect(accept).toBeInViewport();
  await accept.check();
  await details.locator('summary').click();
  await expect(details.locator('p')).toHaveText(intro);
  await expect(details.locator('li')).toHaveText(checks);
  await expect(card.locator('dd')).toHaveText(['Two controls do nothing.', 'One decision.', 'Yes']);
  await card.locator('.mc-comparison summary').click();
  await expect(card.locator('.mc-comparison li.del span')).toHaveText(['A phone shows one lane at a time.']);
  await expect(card.locator('.mc-comparison li.add')).toHaveCount(10);
  expect(await card.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
  await details.locator('summary').click();
  await expect(accept).toBeChecked();
  expect(rig.agree.calls).toHaveLength(0);
});

endResultTest('long proposals keep the original terms and do not assume a review retry', async ({ page, rig }) => {
  const view = await openEndResult(page, rig);
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  const text = 'Publish a report, but only on the first weekday. ' + 'Keep all previous reports. '.repeat(8).trim();
  const proposal = { number: 7, text, proposed: true, pending: true, ownerWork: 'Read it each month.', canDefer: false };
  rig.stages.save({ ...draft, endResult: { ...draft.endResult, revision: 3, statements: [proposal] } });
  const card = view.locator('.mc-proposals');
  await expect(card.locator('h4')).toHaveText('Publish a report, but only on the first weekday.');
  await card.getByText('Read the full proposal').click();
  await expect(card.locator('details p')).toHaveText(text);
  await expect(card.getByText(proposal.ownerWork)).toBeVisible();
  await expect(card.getByRole('radio', { checked: true })).toHaveCount(0);
});

endResultTest('a replacement compares the last accepted wording and keeps the impact visible', async ({ page, rig }) => {
  const view = await openEndResult(page, rig);
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  const statements = [
    { number: 1, text: 'Original' },
    { number: 2, proposed: true, text: 'Amend statement 1: Responsive page\n- Keep keyboard support\n- Fit two panes' },
    { number: 3, proposed: true, text: 'Amend statement 1: Discarded', droppedByOwner: true, exclusion: true },
    { number: 4, proposed: true, pending: true, text: 'Amend statement 1: Responsive page\n- Keep keyboard support\n- Fit three panes',
      failurePrevented: 'The sidebar covers the text.', ownerWork: 'Check the new layout.', canDefer: false },
  ];
  rig.stages.save({ ...agreedStage, endResult: { ...agreedStage.endResult, revision: 5, statements } });
  const card = view.locator('.mc-proposals');
  await card.locator('.mc-comparison summary').filter({ hasText: 'Changes from statement 2' }).click();
  await expect(card.locator('.mc-comparison li span')).toHaveText(['Responsive page', '- Keep keyboard support', '- Fit two panes', '- Fit three panes']);
  await expect(card.locator('.mc-comparison .del mark')).toHaveText('two');
  await expect(card.locator('.mc-comparison .add mark')).toHaveText('three');
  await expect(card.getByText('The sidebar covers the text.')).toBeVisible();
  await expect(card.getByText('Check the new layout.')).toBeVisible();
  await expect(card.getByRole('radio', { checked: true })).toHaveCount(0);
  await card.getByRole('radio', { name: 'Accept' }).check();
  await view.getByRole('button', { name: 'Save decisions' }).click();
  await expect.poll(() => rig.agree.calls.length).toBe(1);
  expect(rig.agree.calls[0]!.body).toMatchObject({ revision: 5, acceptNumbers: [4] });
});

endResultTest('the goal, requirements and next steps render headings, lists and code', async ({ page, rig }) => {
  const view = await openEndResult(page, rig);
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  const goal = '## Make the board readable\n\nKeep **both** layouts.\n\n- Phone\n- Desktop';
  const statements = [{ number: 1, text: 'Check the pages\n- First page\n- Second page' }];
  rig.stages.save({ ...draft, endResult: { ...draft.endResult, revision: 3, goal, statements, nextSteps: '1. Open `Board`\n2. Check both tabs' } });
  const section = view.locator('.mc-goal');
  await expect(section.getByRole('heading', { name: 'Make the board readable' })).toBeVisible();
  await expect(section.locator('b')).toHaveText('both');
  await expect(section.locator('li')).toHaveText(['Phone', 'Desktop']);
  await expect(view.locator('.mc-st .mc-prose li')).toHaveText(['First page', 'Second page']);
  await expect(view.locator('.mc-prose ol li code')).toHaveText('Board');
});

endResultTest('a proposal without a chat question reaches Home, the lead composer and the exact decision', async ({ page, rig }) => {
  await page.goto(`${rig.site}/#/home`);
  await expect.poll(() => rig.stages.attempts.length).toBe(1);
  const proposal = { number: 8, text: 'Amend statement 1: Change: Check the board on phones and tablets.\nKeep the board. This allows one more fix-and-review round. A slow state can be redefined.',
    pending: true, proposed: true, failurePrevented: 'The board stays paused.', ownerWork: 'One decision.', canDefer: true };
  const result = { ...agreedStage.endResult, revision: 3, statements: [...agreedStage.endResult.statements, proposal] };
  rig.stages.start([{ ...agreedStage, endResult: result }]);
  const row = page.locator('.hc-attention .rq').filter({ hasText: 'Review proposal 8' });
  await expect(row).toBeVisible();
  await expect(page.locator('.bell').first()).toContainText('1');
  await row.click();
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.start([sprint]);
  const decision = page.locator(`#mc-st-${project.id}-8`);
  await expect(decision).toBeInViewport();
  await expect(decision.getByRole('radio', { checked: true })).toHaveCount(0);
  await page.evaluate(path => { location.hash = path; }, root + '/conversation/' + lead.id);
  const card = page.locator('.chat-decision:visible');
  await expect(card).toContainText('Waiting for you');
  await expect(card).toContainText('Check the board on phones and tablets.');
  await expect(card).toContainText('A slow state can be redefined.');
  await expect(card).not.toContainText('Keep the board');
  await expect(card.getByRole('button')).toHaveCount(0);
  await card.getByRole('link', { name: 'Details' }).click();
  await expect(decision).toBeInViewport();
  await expect(decision.getByRole('radio', { checked: true })).toHaveCount(0);
  await decision.getByRole('radio', { name: 'Drop' }).check();
  await page.getByRole('button', { name: 'Save decisions' }).click();
  await expect.poll(() => rig.agree.calls.length).toBe(1);
  rig.agree.calls[0]!.reply({ stage: rig.stages.remember({ ...agreedStage, endResult: { ...result, agreedRevision: 3,
    statements: [...agreedStage.endResult.statements, { ...proposal, pending: false, droppedByOwner: true, exclusion: true }] } }) });
  await expect(page.locator('.mc-proposals')).toHaveCount(0);
  await expect(page.locator('.chat-decision')).toHaveCount(0);
  await page.evaluate(() => { location.hash = '/home'; });
  await expect(page.locator('.hc-attention').first()).toBeVisible();
  await expect(row).toHaveCount(0);
  expect(rig.stages.attempts).toHaveLength(1);
});

endResultTest('an older import names the changed checks and keeps any permission to replace a state visible', async ({ page, rig }) => {
  const view = await openEndResult(page, rig);
  await expect(view.locator('.mc-doc-head .badge')).toHaveText('Draft 2');
  const text = [
    'Amend statement 1: Record the existing mockups. This allows one more fix-and-review round.',
    'Every recorded state finishes loading in a Studio saved preview. A broken state can be replaced.',
    'The click audit follows every tab and nested control.',
    'Every demo control fixed by the team is listed with its click path and result.',
    'The localhost page check exits successfully against the final committed pages.',
  ].join('\n- ');
  const amendment = { number: 8, text, proposed: true, pending: true, failurePrevented: 'Two previews were blank.' };
  rig.stages.save({ ...agreedStage, endResult: { ...agreedStage.endResult, revision: 4, statements: [...draft.endResult.statements, amendment] } });
  const card = view.locator('.mc-proposals');
  await expect(card.locator('h4')).toHaveText('Open every saved state in Studio, check every tab and its controls, show proof for each repaired control, and rerun the local page check on the final commit.');
  await expect(card.locator('.mc-condition')).toHaveText('A broken state can be replaced.');
  await expect(card.getByRole('button', { name: 'Discuss with the lead' })).toBeVisible();
  await expect(card.getByRole('radio', { checked: true })).toHaveCount(0);
});

const retryTest = endResultTest.extend({ importing: true });
retryTest('a paused import allows a single retry without editing its requirements', async ({ page, rig }) => {
  await page.goto(`${rig.site}/#/home`);
  await expect.poll(() => rig.stages.attempts.length).toBe(1);
  rig.stages.start([{ ...agreedStage, phaseId: 'import' }]);
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.start([{ ...sprint, phaseId: 'paused', outputs: [{ phaseId: 'verify', text: 'The account page is missing.' }] }]);
  rig.tasks.start([]);
  const row = page.locator('.hc-attention .rq').filter({ hasText: 'Retry review of 1 · Cards from the server?' });
  await expect(row).toBeVisible();
  await page.evaluate(path => { location.hash = path; }, root + '/conversation/' + lead.id);
  const card = page.locator('.chat-decision:visible');
  await expect(card).toContainText('Allow one more fix and review under the same requirements?');
  await card.getByText('Details').click();
  const panel = page.getByRole('region', { name: 'Review paused for Cards from the server' });
  await panel.getByText('Reviewer findings').click();
  await expect(panel).toContainText('The account page is missing.');
  await panel.getByRole('button', { name: 'Allow one more fix and review' }).click();
  await expect.poll(() => rig.retry.calls.map(c => [c.body.sprintId, c.body.toPhaseId, c.body.overrideGate])).toEqual([[sprint.id, 'execute', false]]);
  rig.retry.calls[0]!.reply({ sprint: { ...sprint, phaseId: 'execute' } });
  rig.sprints.start([{ ...sprint, phaseId: 'execute' }]);
  await expect(panel).toHaveCount(0);
  expect(rig.agree.calls).toHaveLength(0);
});
