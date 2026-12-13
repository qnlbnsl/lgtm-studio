// Stage 2, part 11, item s2-tests-web-pool: the pool of the testing client on the website, against a scripted server
// that offers the TestService and the WorkService. The parts of a leg with their machines and times, "Fails beside
// other tests", "Run all tests", the trend of the Tests view, the proposed suite budget with "Accept", and the test time
// and wall time beside a review's verdict of a build task.
import { fileURLToPath } from 'node:url';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, PermissionLevel, type AgentSchema } from '@lgtm/api/agents';
import { ClientService, ClientState, type ClientSchema } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  TestDefinitionSource, TestLegState, TestPartState, TestResultOutcome, TestRunState, TestScope, TestService,
  type GetTestRunResponseSchema, type GetTestSettingsResponseSchema, type GetTestTrendRequest, type SetTestBudgetsRequest,
  type StartTestRunRequest, type TestRunSchema, type TestTrendPointSchema, type WatchTestRunsResponseSchema,
} from '@lgtm/api/tests';
import {
  PhaseScope, ReviewRoundMode, ReviewSeriesKind, ReviewSeriesState, ReviewVerdict, SprintLane, SprintPriority, TaskKind, TaskState,
  WorkService, WorkerComplexity, type ReviewSeriesSchema, type SprintSchema, type TaskSchema, type WorkflowSchema,
} from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

type ClientInit = MessageInitShape<typeof ClientSchema>;
type Agent = MessageInitShape<typeof AgentSchema>;
type Run = MessageInitShape<typeof TestRunSchema>;
type Point = MessageInitShape<typeof TestTrendPointSchema>;
type Settings = MessageInitShape<typeof GetTestSettingsResponseSchema>;
const exact = { exact: true };
const NOW = Date.parse('2026-12-02T09:00:00Z');
const MIN = 60_000;
const HOUR = 60 * MIN;
const ts = (ms: number) => timestampFromMs(ms);

const REPO = '0193b000-0000-7000-8000-000000000001';
const PROJECT = '0193b000-0000-7000-8000-000000000002';
const FULL_RUN = '0193b000-0000-7000-8000-000000000003';
const CHECK_RUN = '0193b000-0000-7000-8000-000000000004';
const NEW_RUN = '0193b000-0000-7000-8000-000000000005';
const EARLIER_RUN = '0193b000-0000-7000-8000-000000000006';

const desk: ClientInit = {
  id: 'desk', name: 'Desk machine', state: ClientState.ONLINE, agentLimit: 4, os: 'linux', cores: 8, memoryGigabytes: 32,
  harnessesScanned: true, harnesses: [{ harness: 'claude', version: '2.4.1' }], runsAgents: true, runsTests: false,
};
const runnerOf = (id: string, name: string): ClientInit => ({
  id, name, state: ClientState.ONLINE, agentLimit: 4, os: 'linux', cores: 8, memoryGigabytes: 32, harnessesScanned: true,
  harnesses: [], runsAgents: false, runsTests: true, testSlots: 8, arch: 'amd64', testMemoryCap: true,
});
const runnerA = runnerOf('runner-a', 'Runner A');
const runnerB = runnerOf('runner-b', 'Runner B');
const runnerC = runnerOf('runner-c', 'Runner C');
const folder = { id: 'pool-folder', clientId: desk.id, resolvedPath: '/fixture/pool' };
const repository = { id: REPO, name: 'Pool repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: PROJECT, name: 'Pool project', goal: 'Run the tests on the pool.', leadAgentId: 'pool-lead',
  repositoryId: repository.id, folderId: folder.id, clientId: desk.id,
};
const lead: Agent = {
  id: project.leadAgentId, name: 'Pool lead', role: AgentRole.PROJECT_LEAD, projectId: project.id, clientId: desk.id,
  harness: 'claude', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, state: AgentState.IDLE, threadRevision: 1n, startedAt: ts(NOW - 30 * MIN),
};
const reviewer: Agent = { ...lead, id: 'pool-reviewer', name: 'Reviewer 1', role: AgentRole.REVIEWER, startedByAgentId: lead.id };

// A full run of the owner whose one leg ran in three parts. One part moved after its runner went away.
const fullRun: Run = {
  proofStatus: 'The test plugin could not prove that the selected tests can fail.',
  id: FULL_RUN, repositoryId: REPO, projectId: PROJECT, scope: TestScope.ALL, commit: 'c0ffee1234567', treeId: 'e'.repeat(40),
  withChanges: false, state: TestRunState.FAILED, createdAt: ts(NOW - 10 * MIN), finishedAt: ts(NOW - 8 * MIN),
  items: 60, itemsDone: 60, itemsFailed: 1, testMilliseconds: 95_000n, wallMilliseconds: 34_000n,
  legs: [{
    suiteKey: 'go', os: 'linux', state: TestLegState.FAILED, items: 60, itemsFailed: 1, testMilliseconds: 95_000n,
    parts: [
      { id: 'part-a', clientId: runnerA.id, state: TestPartState.FINISHED, items: 20, itemsDone: 20, plannedMilliseconds: 30_000n, prepareMilliseconds: 4_200, wallMilliseconds: 31_500n },
      { id: 'part-b', clientId: runnerB.id, state: TestPartState.MOVED, items: 20, itemsDone: 8, plannedMilliseconds: 30_000n, prepareMilliseconds: 3_900 },
      { id: 'part-c', clientId: runnerC.id, state: TestPartState.FINISHED, items: 32, itemsDone: 32, plannedMilliseconds: 31_000n, prepareMilliseconds: 4_000, wallMilliseconds: 33_000n },
    ],
  }],
};
const fullRunPage: MessageInitShape<typeof GetTestRunResponseSchema> = {
  run: fullRun,
  gaps: { items: [{ suiteKey: 'go', os: 'linux', item: 'example.com/pool/store TestSharedLock' }], merges: ['8f1d513126cd'], paths: ['store/lock.go'] },
  failed: [{ suiteKey: 'go', os: 'linux', item: 'example.com/pool/store TestSharedLock', outcome: TestResultOutcome.FAILS_BESIDE_OTHERS, durationMilliseconds: 2_100, output: 'lock is held', clientId: runnerA.id }],
  overBudget: [],
  slowest: [{ suiteKey: 'go', os: 'linux', item: 'example.com/pool/store TestSharedLock', outcome: TestResultOutcome.FAILS_BESIDE_OTHERS, durationMilliseconds: 2_100, clientId: runnerA.id }],
};
// The check of a builder that let a build task complete.
const checkRun: Run = {
  id: CHECK_RUN, repositoryId: REPO, projectId: PROJECT, agentId: 'pool-builder', scope: TestScope.CHANGED, commit: 'abc1234def', treeId: 'd'.repeat(40),
  withChanges: false, state: TestRunState.PASSED, createdAt: ts(NOW - 2 * HOUR), finishedAt: ts(NOW - 2 * HOUR + MIN),
  items: 40, itemsDone: 40, itemsFailed: 0, testMilliseconds: 72_300n, wallMilliseconds: 19_400n, legs: [],
};
const newRun: Run = {
  id: NEW_RUN, repositoryId: REPO, scope: TestScope.ALL, commit: 'f00dfeed99', treeId: 'a'.repeat(40), withChanges: false,
  state: TestRunState.QUEUED, createdAt: ts(NOW), items: 0, itemsDone: 0, itemsFailed: 0, legs: [],
};

const budgetGo = { suiteKey: 'go', testBudgetSeconds: 20, exceptions: [{ item: 'example.com/pool/web TestSlowPage', budgetSeconds: 45 }] };
const proposedSettings: Settings = {
  fullRun: 'scheduled', intervalHours: 12, mergesSincePass: 1,
  definition: '{"suites":[{"key":"go","kind":"go"},{"key":"web","kind":"command","command":{"whole":"pnpm test"}}]}',
  source: TestDefinitionSource.FILE, definitionSha256: 'a'.repeat(64), proposals: [],
  budgets: [
    { ...budgetGo, proposedSuiteBudgetSeconds: 150, proposedFromRunId: FULL_RUN },
    { suiteKey: 'web', testBudgetSeconds: 20, suiteBudgetSeconds: 120, exceptions: [] },
  ],
};
const acceptedSettings: Settings = {
  ...proposedSettings,
  budgets: [{ ...budgetGo, suiteBudgetSeconds: 160 }, proposedSettings.budgets![1]!],
};
const trend: Record<string, Point[]> = {
  go: [
    { runId: EARLIER_RUN, finishedAt: ts(NOW - 26 * HOUR), testMilliseconds: 88_000n, wallMilliseconds: 41_000n, state: TestLegState.PASSED },
    { runId: FULL_RUN, finishedAt: ts(NOW - 8 * MIN), testMilliseconds: 95_000n, wallMilliseconds: 34_000n, state: TestLegState.FAILED },
  ],
  web: [],
};

// The board of the project: a sprint with a finished build task and its review.
const workflow: MessageInitShape<typeof WorkflowSchema> = {
  version: 1, name: 'Build loop',
  phases: [
    { id: 'plan', name: '3 Plan', scope: PhaseScope.SPRINT, lane: SprintLane.PLANNED, first: true },
    { id: 'review', name: '6 Review', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW },
    { id: 'done', name: 'Done', scope: PhaseScope.SPRINT, lane: SprintLane.DONE },
  ],
  moves: [],
  settings: { planReview: true, agentReview: true, stuckPoints: 12, stuckSharePercent: 30, stuckRounds: 3, fullRounds: 3, approvalFromRound: 5, tests: true },
};
const sprint: MessageInitShape<typeof SprintSchema> = {
  id: 'pool-sprint', projectId: PROJECT, number: 2, label: '2', name: 'The pool', goal: 'Spread the tests.',
  phaseId: 'review', lane: SprintLane.REVIEW, priority: SprintPriority.NORMAL, rank: 1n, statements: [1],
  createdAt: ts(NOW - 5 * HOUR), phaseEnteredAt: ts(NOW - HOUR),
};
const SERIES = 'pool-series';
const tasks: MessageInitShape<typeof TaskSchema>[] = [
  {
    id: 'pool-build', projectId: PROJECT, sprintId: sprint.id!, number: 1, label: '2.1', title: 'Plan the parts', kind: TaskKind.BUILD,
    complexity: WorkerComplexity.MEDIUM, state: TaskState.DONE, holderAgentId: 'pool-builder', testRunId: CHECK_RUN,
  },
  {
    id: 'pool-review', projectId: PROJECT, sprintId: sprint.id!, number: 2, label: '2.2', title: 'Review round 1', kind: TaskKind.REVIEW,
    complexity: WorkerComplexity.MEDIUM, state: TaskState.DONE, holderAgentId: reviewer.id, holderVendor: 'Anthropic',
    seriesId: SERIES, round: 1, subjectTaskId: 'pool-build', verdict: ReviewVerdict.PASS, grade: 9,
  },
];
const series: MessageInitShape<typeof ReviewSeriesSchema> = {
  id: SERIES, projectId: PROJECT, sprintId: sprint.id!, kind: ReviewSeriesKind.PRODUCT, state: ReviewSeriesState.CLEAN,
  rounds: [{ number: 1, mode: ReviewRoundMode.FULL, openedAt: ts(NOW - 90 * MIN), closedAt: ts(NOW - 60 * MIN), findings: [], scores: [] }],
};

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const clients = controlledWatch<{ change: { case: 'all'; value: { clients: ClientInit[] } } }>();
  const runs = controlledWatch<MessageInitShape<typeof WatchTestRunsResponseSchema>>();
  const stages = controlledAgentWatch(WorkService.method.watchProjectStages);
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const taskWatch = controlledAgentWatch(WorkService.method.watchTasks);
  const reviews = controlledAgentWatch(WorkService.method.watchReviews);
  const state = { settings: proposedSettings };
  const calls = {
    getRun: [] as string[], settings: 0, trend: [] as GetTestTrendRequest[],
    start: [] as { body: StartTestRunRequest; key: string | null }[], budgets: [] as { body: SetTestBudgetsRequest; key: string | null }[],
  };
  const key = (header: Headers) => header.get('Lgtm-Request-Key');
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: 1, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, TestService.typeName, WorkService.typeName],
      }));
      router.rpc(ClientService.method.watchClients, (_, { signal }) => clients.read(signal));
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      agents.register(router);
      router.rpc(WorkService.method.getWorkflow, () => ({ workflow }));
      for (const endpoint of [stages, sprints, taskWatch, reviews]) endpoint.register(router);
      router.rpc(TestService.method.watchTestRuns, (_, { signal }) => runs.read(signal));
      router.rpc(TestService.method.watchTestBell, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { entries: [] } } };
        await untilAborted(signal);
      });
      router.rpc(TestService.method.getTestRun, (body) => {
        calls.getRun.push(body.runId);
        return body.runId === CHECK_RUN ? { run: checkRun } : fullRunPage;
      });
      router.rpc(TestService.method.getTestSettings, () => { calls.settings++; return state.settings; });
      router.rpc(TestService.method.getTestTrend, (body) => { calls.trend.push(body); return { points: trend[body.suiteKey] ?? [] }; });
      router.rpc(TestService.method.startTestRun, (body, context) => { calls.start.push({ body, key: key(context.requestHeader) }); return { run: newRun }; });
      router.rpc(TestService.method.setTestBudgets, (body, context) => {
        calls.budgets.push({ body, key: key(context.requestHeader) });
        state.settings = acceptedSettings;
        return {};
      });
    },
  });
  return { origin: server.origin, close: server.stop, agents, clients, runs, stages, sprints, tasks: taskWatch, reviews, calls };
}

type Rig = Awaited<ReturnType<typeof peer>> & { websiteOrigin: string };
const poolTest = test.extend<{ rig: Rig }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await page.clock.setFixedTime(NOW);
        await use({ ...server, websiteOrigin: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});
poolTest.use({ ignoreHTTPSErrors: true });

async function enter(page: Page, rig: Rig, path: string) {
  await page.goto(`${rig.websiteOrigin}/#${path}`);
  // The website is built and started for each test, which takes longer than the default poll on a loaded machine.
  await expect.poll(() => rig.clients.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.clients.attempts.at(-1)!.send({ change: { case: 'all', value: { clients: [desk, runnerA, runnerB, runnerC] } } });
  await expect.poll(() => rig.agents.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [lead, reviewer] } } });
}
async function recorded<T>(list: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => list.length, { message: label }).toBeGreaterThan(index);
  return list[index]!;
}
const sendRuns = async (rig: Rig, frame: MessageInitShape<typeof WatchTestRunsResponseSchema>) => {
  await expect.poll(() => rig.runs.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  for (const attempt of rig.runs.attempts) attempt.send(frame);
};

poolTest('a run\'s leg lists its parts with their machines and times, and a test that fails only beside others is named', async ({ page, rig }) => {
  await enter(page, rig, `/p/${PROJECT}/actions?run=${FULL_RUN}`);
  await sendRuns(rig, { change: { case: 'all', value: { runs: [fullRun] } } });
  const detail = page.getByRole('region', { name: 'Run', ...exact });
  await expect(detail).toContainText('Full run');

  const parts = detail.getByRole('list', { name: 'Machines', ...exact }).getByRole('listitem');
  await expect(parts).toHaveCount(3);
  const a = parts.filter({ hasText: 'Runner A' });
  await expect(a).toContainText('Finished');
  await expect(a).toContainText('20 of 20');
  await expect(a).toContainText('Planned 30 s');
  await expect(a).toContainText('Preparation 4.2 s');
  await expect(a).toContainText('Wall time 31.5 s');
  const b = parts.filter({ hasText: 'Runner B' });
  await expect(b).toContainText('Moved');
  await expect(b).toContainText('8 of 20');
  await expect(b).toContainText('Planned 30 s');
  await expect(b).not.toContainText('Wall time');
  await expect(parts.filter({ hasText: 'Runner C' })).toContainText('Wall time 33 s');

  await expect.poll(() => rig.calls.getRun).toContain(FULL_RUN);
  const failed = detail.getByRole('region', { name: 'Failed tests', ...exact });
  await expect(failed).toContainText('example.com/pool/store TestSharedLock');
  await expect(failed).toContainText('Fails beside other tests');
});

poolTest('the Tests view runs all tests, shows the trend of each suite, and accepts a proposed budget', async ({ page, rig }) => {
  await enter(page, rig, `/r/${REPO}/tests`);
  await sendRuns(rig, { change: { case: 'all', value: { runs: [fullRun] } } });
  const view = page.locator('[data-main]').filter({ hasText: 'Test definition' });
  await expect(view).toContainText('Full tests every 12 hours');
  await expect(view).toContainText('1 merge since the last passing full run');
  await expect(view).toContainText('The test plugin could not prove');
  await expect(view).toContainText('Failing tests missed by scoped runs');
  await expect(view).toContainText('8f1d513126cd');
  await expect(view).toContainText('store/lock.go');

  // The proposal stands beside the suite's budget, with the run it came from. The other suite has none.
  const budgets = view.getByRole('region', { name: 'Budgets', ...exact });
  const go = budgets.getByRole('group', { name: 'go', ...exact });
  const proposal = go.getByRole('group', { name: 'Proposed budget', ...exact });
  await expect(proposal.getByRole('spinbutton', { name: 'Proposed budget', ...exact })).toHaveValue('150');
  await expect(proposal.getByRole('link')).toHaveAttribute('href', `#/r/${REPO}/tests?run=${FULL_RUN}`);
  await expect(go.getByRole('spinbutton', { name: 'Budget of the suite', ...exact })).toHaveValue('');
  await expect(budgets.getByRole('group', { name: 'web', ...exact }).getByRole('group', { name: 'Proposed budget', ...exact })).toHaveCount(0);

  // The owner changes the number before saving. "Accept" keeps the saved budgets of a test and the exceptions.
  const before = rig.calls.settings;
  await proposal.getByRole('spinbutton', { name: 'Proposed budget', ...exact }).fill('160');
  await proposal.getByRole('button', { name: 'Accept', ...exact }).click();
  const saved = await recorded(rig.calls.budgets, 0, 'SetTestBudgets reached the server.');
  expect(saved.key, 'The change carries a request key.').toBeTruthy();
  expect(saved.body).toMatchObject({
    repositoryId: REPO,
    budget: { suiteKey: 'go', testBudgetSeconds: 20, suiteBudgetSeconds: 160, exceptions: [{ item: 'example.com/pool/web TestSlowPage', budgetSeconds: 45 }] },
  });
  await expect.poll(() => rig.calls.settings, { message: 'The view reads the settings again.' }).toBeGreaterThan(before);
  await expect(go.getByRole('group', { name: 'Proposed budget', ...exact })).toHaveCount(0);
  await expect(go.getByRole('spinbutton', { name: 'Budget of the suite', ...exact })).toHaveValue('160');

  // The trend of each suite: its last full runs with their test time and wall time.
  await expect.poll(() => rig.calls.trend.map((x) => x.suiteKey).sort()).toEqual(expect.arrayContaining(['go', 'web']));
  expect(rig.calls.trend[0]).toMatchObject({ repositoryId: REPO });
  const trendGo = view.getByRole('region', { name: 'Trend of go', ...exact });
  await expect(trendGo).toContainText('Test time 1 min 35 s');
  await expect(trendGo).toContainText('Wall time 34 s');
  await trendGo.getByRole('button', { name: 'Show the numbers', ...exact }).click();
  const rows = trendGo.getByRole('table').getByRole('row');
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(1)).toContainText('1 min 35 s');
  await expect(rows.nth(1)).toContainText('34 s');
  await expect(rows.nth(1)).toContainText('Failed');
  await expect(rows.nth(2)).toContainText('1 min 28 s');
  await expect(rows.nth(2)).toContainText('41 s');
  await expect(rows.nth(2)).toContainText('Passed');
  await expect(view.getByRole('region', { name: 'Trend of web', ...exact })).toContainText('No full runs');

  // "Run all tests" starts a run of the repository, and the new run opens.
  await view.getByRole('button', { name: 'Run all tests', ...exact }).click();
  const start = await recorded(rig.calls.start, 0, 'StartTestRun reached the server.');
  expect(start.body).toMatchObject({ repositoryId: REPO, suites: [] });
  expect(start.key, 'The change carries a request key.').toBeTruthy();
  await expect.poll(() => new URL(page.url()).hash).toContain(`run=${NEW_RUN}`);
});

poolTest('a review of a build task shows the test time and wall time of the run that let the task complete', async ({ page, rig }, info) => {
  poolTest.skip(info.project.name === 'phone', 'The phone shows the same table in one column; the desktop run covers the record.');
  await enter(page, rig, `/p/${PROJECT}/status/review`);
  await expect.poll(() => rig.reviews.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  for (const attempt of rig.reviews.attempts) attempt.send({ change: { case: 'all', value: { series: [series] } } });
  await expect.poll(() => rig.stages.attempts.length).toBeGreaterThan(0);
  for (const attempt of rig.stages.attempts) attempt.send({ change: { case: 'all', value: { stages: [{ id: PROJECT, phaseId: 'review', phaseEnteredAt: ts(NOW - HOUR) }] } } });
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.attempts.at(-1)!.send({ change: { case: 'all', value: { sprints: [sprint] } } });
  await expect.poll(() => rig.tasks.attempts.length).toBeGreaterThan(0);
  rig.tasks.attempts.at(-1)!.send({ change: { case: 'all', value: { tasks } } });

  const reviewers = page.getByRole('table', { name: 'Reviewers of round 1', ...exact });
  const row = reviewers.getByRole('row').filter({ hasText: 'Reviewer 1' });
  await expect(row).toContainText('Pass');
  await expect.poll(() => rig.calls.getRun).toContain(CHECK_RUN);
  await expect(row).toContainText('Test time 1 min 12 s');
  await expect(row).toContainText('Wall time 19.4 s');
});

poolTest('an automatic task review shows its verdict and both times without a round', async ({ page, rig }) => {
  const [build, roundReview] = tasks;
  const taskReview = {
    ...roundReview!, id: 'pool-task-review', number: 3, label: '2.3', title: 'Review 2.1', seriesId: undefined, round: undefined,
  };
  await enter(page, rig, `/p/${PROJECT}/status/review`);
  await expect.poll(() => rig.reviews.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  for (const attempt of rig.reviews.attempts) attempt.send({ change: { case: 'all', value: { series: [] } } });
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.attempts.at(-1)!.send({ change: { case: 'all', value: { sprints: [sprint] } } });
  await expect.poll(() => rig.tasks.attempts.length).toBeGreaterThan(0);
  rig.tasks.attempts.at(-1)!.send({ change: { case: 'all', value: { tasks: [build!, taskReview] } } });

  const row = page.getByRole('table', { name: 'Task reviews', ...exact }).getByRole('row').filter({
    has: page.getByRole('link', { name: taskReview.label, ...exact }),
  });
  await expect(row).toBeVisible();
  await expect(row.getByRole('cell', { name: /Pass.*Test time 1 min 12 s.*Wall time 19\.4 s/ })).toBeVisible();
});

test('task review verdict selection keeps both verdicts outside review rounds', async ({ page }) => {
  const entry = fileURLToPath(new URL('../src/server/work-records.ts', import.meta.url));
  const probe = await serveAgentProbe(entry, [{
    name: 'task-review-verdicts-probe',
    transform(code, id) {
      if (id === entry) return `${code}\nwindow.taskReviewVerdicts = taskReviewVerdicts;`;
    },
  }]);
  try {
    await page.goto(probe.origin);
    const review = { kind: TaskKind.REVIEW, subjectTaskId: 'build', verdict: ReviewVerdict.PASS };
    const ids = await page.evaluate((records) => {
      const { taskReviewVerdicts } = window as Window & { taskReviewVerdicts: (tasks: typeof records) => typeof records };
      return taskReviewVerdicts(records).map((task) => task.id);
    }, [
      { ...review, id: 'pass' },
      { ...review, id: 'changes', verdict: ReviewVerdict.CHANGES },
      { ...review, id: 'pending', verdict: undefined },
      { ...review, id: 'unspecified', verdict: ReviewVerdict.UNSPECIFIED },
      { ...review, id: 'round-review', seriesId: SERIES, round: 1 },
      { ...review, id: 'unrelated-review', subjectTaskId: undefined },
    ]);
    expect(ids).toEqual(['pass', 'changes']);
  } finally {
    await probe.stop();
  }
});
