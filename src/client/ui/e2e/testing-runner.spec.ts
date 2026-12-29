// Stage 2, part 11, item s2-tests-web: the testing runner on the website, against a scripted server that offers the
// TestService. The roles and slots of a machine, an agent supervisor's facts, the project's Actions tab with real runs and a run's
// page, "Waiting for tests", the repository's Tests view with the approved definition, proposals and budgets, and the
// bell's entries of a proposal and of a failed run of the owner.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, PermissionLevel, type AgentSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState, type ApproveRunnerRequest, type RunnerSchema, type SetRunnerRolesRequest } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  TestLegState, TestNeedKind, TestPartState, TestResultOutcome, TestRunState, TestScope, TestService, TestDefinitionSource,
  type DecideTestProposalRequest, type GetTestRunResponseSchema, type GetTestSettingsResponseSchema, type SetTestBudgetsRequest,
  type StopTestRunRequest, type TestRunSchema, type WatchTestBellResponseSchema, type WatchTestRunsRequest, type WatchTestRunsResponseSchema,
} from '@lgtm/api/tests';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

type RunnerInit = MessageInitShape<typeof RunnerSchema>;
type Agent = MessageInitShape<typeof AgentSchema>;
type Run = MessageInitShape<typeof TestRunSchema>;
const exact = { exact: true };
const NOW = Date.parse('2026-12-02T09:00:00Z');
const MIN = 60_000;
const ts = (ms: number) => timestampFromMs(ms);

const REPO = '0193a000-0000-7000-8000-000000000001';
const PROJECT = '0193a000-0000-7000-8000-000000000002';
const RUN = '0193a000-0000-7000-8000-000000000003';
const OWNER_RUN = '0193a000-0000-7000-8000-000000000004';
const PROPOSAL = '0193a000-0000-7000-8000-000000000005';
const BROKEN = '0193a000-0000-7000-8000-000000000006';

const desk: RunnerInit = {
  id: 'desk', name: 'Desk machine', state: RunnerState.ONLINE, agentLimit: 4, os: 'linux', cores: 8, memoryGigabytes: 32,
  harnessesScanned: true, harnesses: [{ harness: 'claude', version: '2.4.1' }], runsAgents: true, runsTests: false,
};
const runner: RunnerInit = {
  id: 'runner', name: 'Test runner', state: RunnerState.ONLINE, agentLimit: 4, os: 'linux', cores: 12, memoryGigabytes: 64,
  harnessesScanned: true, harnesses: [], runsAgents: false, runsTests: true, testSlots: 6, arch: 'amd64',
  testTools: [{ harness: 'go', version: '1.25.4' }, { harness: 'node', version: '22.11.0' }], testMemoryCap: false,
};
const joiner: RunnerInit = {
  id: 'joiner', name: 'build-box.example', state: RunnerState.WAITING_FOR_APPROVAL, os: 'linux', cores: 16, memoryGigabytes: 64, tokenId: 'token-1',
};
const folder = { id: 'tests-folder', runnerId: desk.id, resolvedPath: '/fixture/tests' };
const repository = { id: REPO, name: 'Tests repository', mainBranch: 'main', folders: [folder] };
const project = {
  importRequestId: 'import-test-request', id: PROJECT, name: 'Tests project', goal: 'Run the tests.', leadAgentId: 'tests-lead',
  repositoryId: repository.id, folderId: folder.id, runnerId: desk.id,
};
const lead: Agent = {
  id: project.leadAgentId, name: 'Tests lead', role: AgentRole.PROJECT_LEAD, projectId: project.id, runnerId: desk.id,
  harness: 'claude', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, state: AgentState.WORKING, threadRevision: 1n, startedAt: ts(NOW - 30 * MIN),
};
const builder: Agent = {
  ...lead, id: 'tests-builder', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id, state: AgentState.IDLE,
};

const openRun: Run = {
  id: RUN, repositoryId: REPO, projectId: PROJECT, agentId: builder.id, scope: TestScope.CHANGED, commit: 'a1b2c3d4e5f6', treeId: 'f'.repeat(40),
  withChanges: true, state: TestRunState.RUNNING, createdAt: ts(NOW - 2 * MIN), items: 10, itemsDone: 3, itemsFailed: 0,
  legs: [
    { suiteKey: 'go', os: 'linux', state: TestLegState.RUNNING, items: 10, parts: [{ id: 'part-1', runnerId: runner.id, state: TestPartState.RUNNING, items: 10, itemsDone: 3 }] },
    { suiteKey: 'go', os: 'macos', state: TestLegState.NO_MACHINE_FITS, unmet: [{ kind: TestNeedKind.OS, value: 'macos' }, { kind: TestNeedKind.TOOL, value: 'cargo' }] },
  ],
};
const failedRun: Run = {
  ...openRun, state: TestRunState.FAILED, finishedAt: ts(NOW - MIN), itemsDone: 10, itemsFailed: 1, testMilliseconds: 12_400n, wallMilliseconds: 8_100n,
  legs: [
    { ...openRun.legs![0]!, state: TestLegState.FAILED, itemsFailed: 1, testMilliseconds: 12_400n, parts: [{ id: 'part-1', runnerId: runner.id, state: TestPartState.FINISHED, items: 10, itemsDone: 10, wallMilliseconds: 8_100n }] },
    openRun.legs![1]!,
  ],
};
const runPage: MessageInitShape<typeof GetTestRunResponseSchema> = {
  run: failedRun,
  failed: [{ suiteKey: 'go', os: 'linux', item: 'example.com/app/store TestSaveTwice', outcome: TestResultOutcome.FAILED, durationMilliseconds: 1_300, output: 'store_test.go:41: expected 2 rows, got 3', runnerId: runner.id }],
  overBudget: [{ suiteKey: 'go', os: 'linux', item: 'example.com/app/web TestSlowPage', outcome: TestResultOutcome.PASSED, durationMilliseconds: 24_500, budgetMilliseconds: 20_000, runnerId: runner.id }],
  slowest: [
    { suiteKey: 'go', os: 'linux', item: 'example.com/app/web TestSlowPage', outcome: TestResultOutcome.PASSED, durationMilliseconds: 24_500, runnerId: runner.id },
    { suiteKey: 'go', os: 'linux', item: 'example.com/app/store TestSaveTwice', outcome: TestResultOutcome.FAILED, durationMilliseconds: 1_300, runnerId: runner.id },
  ],
};
const approved = '{"suites":[{"key":"go","kind":"go","go":{"race":true}}]}';
const settings: MessageInitShape<typeof GetTestSettingsResponseSchema> = {
  definition: approved, source: TestDefinitionSource.FILE, definitionSha256: 'a'.repeat(64),
  proposals: [
    { id: PROPOSAL, definition: '{"suites":[{"key":"go","kind":"go","go":{"race":false}}]}', sha256: 'b'.repeat(64), seenAt: ts(NOW - 5 * MIN), runId: RUN },
    { id: BROKEN, definition: '{"suites":[{"key":"go","kind":"go","budget":5}]}', sha256: 'c'.repeat(64), error: 'The key "budget" is not allowed.', seenAt: ts(NOW - 4 * MIN), runId: RUN },
  ],
  budgets: [{ suiteKey: 'go', suiteBudgetSeconds: 600, testBudgetSeconds: 20, exceptions: [{ item: 'example.com/app/web TestSlowPage', budgetSeconds: 45 }] }],
  pending: [{ suiteKey: 'go', os: 'macos', needs: [{ kind: TestNeedKind.OS, value: 'macos' }, { kind: TestNeedKind.TOOL, value: 'cargo' }] }],
};

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const clients = controlledWatch<{ change: { case: 'all'; value: { runners: RunnerInit[] } } }>();
  const runs = controlledWatch<MessageInitShape<typeof WatchTestRunsResponseSchema>>();
  const bell = controlledWatch<MessageInitShape<typeof WatchTestBellResponseSchema>>();
  const calls = {
    approve: [] as ApproveRunnerRequest[], roles: [] as SetRunnerRolesRequest[], watchRuns: [] as WatchTestRunsRequest[],
    stop: [] as { body: StopTestRunRequest; key: string | null }[], getRun: [] as string[], results: [] as string[], settings: 0,
    decide: [] as { body: DecideTestProposalRequest; key: string | null }[], budgets: [] as { body: SetTestBudgetsRequest; key: string | null }[],
  };
  const key = (header: Headers) => header.get('Lgtm-Request-Key');
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, TestService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, (_, { signal }) => clients.read(signal));
      router.rpc(RunnerService.method.approveRunner, (body) => { calls.approve.push(body); return {}; });
      router.rpc(RunnerService.method.setRunnerRoles, (body) => { calls.roles.push(body); return {}; });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      agents.register(router);
      router.rpc(TestService.method.watchTestRuns, (body, { signal }) => { calls.watchRuns.push(body); return runs.read(signal); });
      router.rpc(TestService.method.watchTestBell, (_, { signal }) => bell.read(signal));
      router.rpc(TestService.method.getTestRun, (body) => { calls.getRun.push(body.runId); return runPage; });
      router.rpc(TestService.method.listTestResults, (body) => {
        calls.results.push(body.pageToken);
        const start = Number(body.pageToken || 0);
        return {
          results: Array.from({ length: Math.min(200, 250 - start) }, (_, i) => ({
            suiteKey: 'go', os: 'linux', item: `example.com/app/all Test${start + i + 1}`, outcome: TestResultOutcome.PASSED, durationMilliseconds: 10, runnerId: runner.id,
          })),
          nextPageToken: start === 0 ? '200' : '',
        };
      });
      router.rpc(TestService.method.stopTestRun, (body, context) => { calls.stop.push({ body, key: key(context.requestHeader) }); return {}; });
      router.rpc(TestService.method.getTestSettings, () => { calls.settings++; return settings; });
      router.rpc(TestService.method.decideTestProposal, (body, context) => { calls.decide.push({ body, key: key(context.requestHeader) }); return {}; });
      router.rpc(TestService.method.setTestBudgets, (body, context) => { calls.budgets.push({ body, key: key(context.requestHeader) }); return {}; });
    },
  });
  return { origin: server.origin, close: server.stop, agents, clients, runs, bell, calls };
}

type Rig = Awaited<ReturnType<typeof peer>> & { websiteOrigin: string };
const testingTest = test.extend<{ rig: Rig }>({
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
testingTest.use({ ignoreHTTPSErrors: true });

async function enter(page: Page, rig: Rig, path: string, agents: Agent[] = [lead, builder], machines: RunnerInit[] = [desk, runner]) {
  await page.goto(`${rig.websiteOrigin}/#${path}`);
  // The website is built and started for each test, which takes longer than the default poll on a loaded machine.
  await expect.poll(() => rig.clients.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.clients.attempts.at(-1)!.send({ change: { case: 'all', value: { runners: machines } } });
  await expect.poll(() => rig.agents.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents } } });
}
async function recorded<T>(list: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => list.length, { message: label }).toBeGreaterThan(index);
  return list[index]!;
}
const sendRuns = async (rig: Rig, frame: MessageInitShape<typeof WatchTestRunsResponseSchema>) => {
  await expect.poll(() => rig.runs.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.runs.attempts.at(-1)!.send(frame);
};
const sendBell = async (rig: Rig, frame: MessageInitShape<typeof WatchTestBellResponseSchema>) => {
  await expect.poll(() => rig.bell.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.bell.attempts.at(-1)!.send(frame);
};

testingTest('a machine joins for tests only, and a runner shows its processor type, slots, tools and the missing memory cap', async ({ page, rig }) => {
  await enter(page, rig, '/machines', [lead], [desk, runner, joiner]);

  // Approval requires at least one role.
  const waiting = page.getByRole('listitem').filter({ hasText: 'build-box.example' });
  const agentsSwitch = waiting.getByRole('switch', { name: 'Agents', ...exact });
  const testsSwitch = waiting.getByRole('switch', { name: 'Tests', ...exact });
  await expect(agentsSwitch).toHaveAttribute('aria-checked', 'true');
  await expect(testsSwitch).toHaveAttribute('aria-checked', 'true');
  const previewSwitch = waiting.getByRole('switch', { name: 'Preview', ...exact });
  await expect(previewSwitch).toHaveAttribute('aria-checked', 'true');
  await agentsSwitch.click();
  await expect(previewSwitch).toHaveAttribute('aria-checked', 'false');
  await testsSwitch.click();
  await expect(waiting.getByRole('button', { name: 'Approve as Build-box', ...exact })).toBeDisabled();
  await previewSwitch.click();
  await expect(waiting.getByRole('button', { name: 'Approve as Build-box', ...exact })).toBeEnabled();
  await previewSwitch.click();
  await agentsSwitch.click();
  await expect(previewSwitch).toHaveAttribute('aria-checked', 'false');
  await agentsSwitch.click();
  await testsSwitch.click();
  await waiting.getByRole('button', { name: 'Approve as Build-box', ...exact }).click();
  const approval = await recorded(rig.calls.approve, 0, 'ApproveRunner reached the server.');
  expect(approval).toMatchObject({ id: joiner.id, name: 'Build-box', runsAgents: false, runsTests: true, runsPreviews: false });

  // A runner's row says what it is. A machine for agents only says nothing of tests.
  const runnerRow = page.getByRole('row').filter({ hasText: 'Test runner' }).first();
  await expect(runnerRow).toContainText('linux · amd64 · 12 processors · 64 GB · 6 test slots');
  await expect(runnerRow).toContainText('No memory cap');
  await expect(runnerRow).not.toContainText('Claude Code');
  const deskRow = page.getByRole('row').filter({ hasText: 'Desk machine' }).first();
  await expect(deskRow).not.toContainText('test slots');
  await expect(deskRow).not.toContainText('No memory cap');

  // The details hold the two switches, the slots and the tools. A machine for tests only is not offered a repository.
  await page.getByRole('button', { name: 'Show details for Test runner', ...exact }).click();
  const details = page.locator('.svc-detail').filter({ hasText: 'Test slots' });
  await expect(details.getByRole('switch', { name: 'Agents', ...exact })).toHaveAttribute('aria-checked', 'false');
  await expect(details.getByRole('switch', { name: 'Tests', ...exact })).toHaveAttribute('aria-checked', 'true');
  await expect(details.getByText('amd64', exact)).toBeVisible();
  const tools = details.getByRole('list', { name: 'Tools', ...exact });
  await expect(tools.getByRole('listitem')).toHaveText(['go 1.25.4', 'node 22.11.0']);
  await expect(details.getByRole('button', { name: 'Add repository' })).toHaveCount(0);
  await expect(details.getByText('Claude Code')).toHaveCount(0);

  const slots = details.getByRole('spinbutton', { name: 'Test slots', ...exact });
  await expect(slots).toHaveValue('6');
  await slots.fill('4');
  await slots.blur();
  expect(await recorded(rig.calls.roles, 0, 'The slots reached the server.')).toMatchObject({ id: runner.id, runsAgents: false, runsTests: true, testSlots: 4 });
  await details.getByRole('switch', { name: 'Agents', ...exact }).click();
  expect(await recorded(rig.calls.roles, 1, 'The role reached the server.')).toMatchObject({ id: runner.id, runsAgents: true, runsTests: true, testSlots: 6 });

  await details.getByRole('switch', { name: 'Preview', ...exact }).click();
  expect(await recorded(rig.calls.roles, 2, 'The preview role reached the server.')).toMatchObject({ id: runner.id, runsPreviews: true, runsTests: true });

  // A machine for agents offers a repository and has no slots of tests.
  await page.getByRole('button', { name: 'Show details for Desk machine', ...exact }).click();
  const deskDetails = page.locator('.svc-detail').filter({ hasText: '/fixture/tests' });
  await expect(deskDetails.getByRole('button', { name: 'Add repository' })).toBeVisible();
  await expect(deskDetails.getByRole('spinbutton', { name: 'Test slots', ...exact })).toHaveCount(0);
});

testingTest('the Actions tab shows a builder\'s run as it runs, its builder waits for tests, and the run\'s page names the failures and the slowest tests', async ({ page, rig }, info) => {
  await enter(page, rig, `/p/${PROJECT}/actions`);
  await sendRuns(rig, { change: { case: 'all', value: { runs: [openRun] } } });
  expect(rig.calls.watchRuns[0], 'The watch asks for the project\'s runs.').toMatchObject({ repositoryId: REPO, projectId: PROJECT });

  const list = page.getByRole('list', { name: 'Runs', ...exact });
  await expect(list.getByRole('button')).toHaveCount(1);
  // The run's page has an address of its own.
  await list.getByRole('button').first().click();
  await expect.poll(() => new URL(page.url()).hash).toContain(`run=${RUN}`);
  await expect(list).toContainText('Builder 1');
  await expect(list).toContainText('With changes');
  await expect(list).toContainText('a1b2c3d');
  const detail = page.getByRole('region', { name: 'Run', ...exact });
  await expect(detail).toContainText('Running');
  await expect(detail).toContainText('3 of 10 tests');
  await expect(detail).toContainText('Changed');

  // Each leg is a suite on an operating system. A leg that no machine fits names what it lacks.
  const legs = detail.getByRole('navigation', { name: 'Suites', ...exact });
  await expect(legs.getByRole('button')).toHaveText(['go · Linux', 'go · macOS']);
  await expect(detail).toContainText('Test runner');
  await legs.getByRole('button', { name: 'go · macOS', ...exact }).click();
  await expect(detail).toContainText('No machine fits');
  await expect(detail.getByRole('list', { name: 'Unmet needs', ...exact }).getByRole('listitem')).toHaveText(['macOS', 'cargo']);

  // An idle agent with an open run of its own waits for tests. A phone shows no tree beside the page.
  const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
  const builderState = tree.locator('.tree-row.agent', { hasText: 'Builder 1' }).locator('.state');
  const phone = info.project.name === 'phone';
  if (!phone) {
    await tree.getByRole('button', { name: 'Expand Tests repository', ...exact }).click();
    await tree.getByRole('button', { name: 'Expand Tests project', ...exact }).click();
    await expect(builderState).toHaveText('Waiting for tests');
  }

  await detail.getByRole('button', { name: 'Stop', ...exact }).click();
  const stop = await recorded(rig.calls.stop, 0, 'StopTestRun reached the server.');
  expect(stop.body).toMatchObject({ runId: RUN });
  expect(stop.key, 'The change carries a request key.').toBeTruthy();

  // The run ends. Its page reads the failures, the tests over budget and the slowest tests.
  rig.runs.attempts.at(-1)!.send({ change: { case: 'saved', value: failedRun } });
  await expect(detail).toContainText('Failed');
  await expect(detail.getByRole('button', { name: 'Stop', ...exact })).toHaveCount(0);
  await expect.poll(() => rig.calls.getRun).toContain(RUN);
  await expect(detail).toContainText('Test time 12.4 s');
  await expect(detail).toContainText('Wall time 8.1 s');
  const failed = detail.getByRole('region', { name: 'Failed tests', ...exact });
  await expect(failed).toContainText('example.com/app/store TestSaveTwice');
  await expect(failed).toContainText('store_test.go:41: expected 2 rows, got 3');
  const over = detail.getByRole('region', { name: 'Over budget', ...exact });
  await expect(over).toContainText('example.com/app/web TestSlowPage');
  await expect(over).toContainText('24.5 s of 20 s');
  const slowest = detail.getByRole('region', { name: 'Slowest tests', ...exact });
  await expect(slowest.getByRole('listitem')).toHaveCount(2);
  await expect(slowest.getByRole('listitem').first()).toContainText('24.5 s');
  if (!phone) await expect(builderState).toHaveText('Idle');

  // All results are read page by page, and only after the owner opens them.
  expect(rig.calls.results).toEqual([]);
  await detail.getByText('All results', exact).click();
  await expect(detail.getByRole('region', { name: 'Page 1', ...exact }).getByRole('listitem')).toHaveCount(200);
  const pages = detail.getByRole('navigation', { name: 'Pages of results', ...exact });
  await expect(pages.getByRole('button', { name: 'Previous', ...exact })).toBeDisabled();
  await pages.getByRole('button', { name: 'Next', ...exact }).click();
  const second = detail.getByRole('region', { name: 'Page 2', ...exact });
  await expect(second.getByRole('listitem')).toHaveCount(50);
  await expect(second).toContainText('example.com/app/all Test250');
  await expect(pages.getByRole('button', { name: 'Next', ...exact })).toBeDisabled();
  await pages.getByRole('button', { name: 'Previous', ...exact }).click();
  await expect(detail.getByRole('region', { name: 'Page 1', ...exact })).toContainText('example.com/app/all Test1');
  expect(rig.calls.results).toEqual(['', '200', '']);
});

testingTest('the repository\'s Tests view shows the approved definition, decides proposals and saves budgets', async ({ page, rig }) => {
  await enter(page, rig, `/r/${REPO}/tests`);
  const view = page.locator('[data-main]').filter({ hasText: 'Test definition' });
  await expect(view.getByRole('region', { name: 'Test definition', ...exact })).toContainText('"race":true');
  await expect(view.getByRole('region', { name: 'Test definition', ...exact })).toContainText('From the file');

  await view.getByText('Machine roles', exact).click();
  const machine = view.getByRole('group', { name: 'Test runner', ...exact });
  await expect(machine.getByRole('switch', { name: 'Tests', ...exact })).toBeDisabled();
  await machine.getByRole('switch', { name: 'Preview', ...exact }).click();
  expect(await recorded(rig.calls.roles, 0, 'The Tests screen saved the roles.')).toMatchObject({
    id: runner.id, runsAgents: false, runsTests: true, runsPreviews: true, testSlots: 6,
  });
  await view.getByText('Machine roles', exact).click();

  const pending = view.getByRole('region', { name: 'Waiting for a machine', ...exact });
  await expect(pending.getByRole('listitem')).toHaveText(['gomacOSNo machine has macOS, cargo']);

  const proposals = view.getByRole('region', { name: 'Proposals', ...exact });
  const good = proposals.getByRole('group').filter({ hasText: '"race":false' });
  const broken = proposals.getByRole('group').filter({ hasText: 'budget' });
  await expect(broken).toContainText('The key "budget" is not allowed.');
  await expect(broken.getByRole('button', { name: 'Approve', ...exact })).toBeDisabled();
  const before = rig.calls.settings;
  await good.getByRole('button', { name: 'Approve', ...exact }).click();
  const approval = await recorded(rig.calls.decide, 0, 'The approval reached the server.');
  expect(approval.body).toMatchObject({ proposalId: PROPOSAL, approve: true });
  expect(approval.key, 'The change carries a request key.').toBeTruthy();
  await expect.poll(() => rig.calls.settings, { message: 'The view reads the settings again.' }).toBeGreaterThan(before);
  await broken.getByRole('button', { name: 'Reject', ...exact }).click();
  expect((await recorded(rig.calls.decide, 1, 'The rejection reached the server.')).body).toMatchObject({ proposalId: BROKEN, approve: false });

  const budgets = view.getByRole('region', { name: 'Budgets', ...exact });
  const suite = budgets.getByRole('group', { name: 'go', ...exact });
  await expect(suite.getByRole('spinbutton', { name: 'Budget of a test', ...exact })).toHaveValue('20');
  await expect(suite.getByRole('spinbutton', { name: 'Budget of the suite', ...exact })).toHaveValue('600');
  await expect(suite.getByRole('list', { name: 'Exceptions', ...exact })).toContainText('example.com/app/web TestSlowPage');
  await suite.getByRole('spinbutton', { name: 'Budget of a test', ...exact }).fill('30');
  await suite.getByRole('textbox', { name: 'Test of a new exception', ...exact }).fill('example.com/app/store TestSaveTwice');
  await suite.getByRole('spinbutton', { name: 'Budget of the new exception', ...exact }).fill('5');
  await suite.getByRole('button', { name: 'Add exception', ...exact }).click();
  await suite.getByRole('button', { name: 'Save budgets', ...exact }).click();
  const saved = await recorded(rig.calls.budgets, 0, 'SetTestBudgets reached the server.');
  expect(saved.key, 'The change carries a request key.').toBeTruthy();
  expect(saved.body).toMatchObject({
    repositoryId: REPO,
    budget: {
      suiteKey: 'go', testBudgetSeconds: 30, suiteBudgetSeconds: 600,
      exceptions: [{ item: 'example.com/app/web TestSlowPage', budgetSeconds: 45 }, { item: 'example.com/app/store TestSaveTwice', budgetSeconds: 5 }],
    },
  });
});

testingTest('the bell holds a proposal and a failed run of the owner, and each entry opens its page', async ({ page, rig }) => {
  await enter(page, rig, '/home');
  const ownerRun: Run = { ...failedRun, id: OWNER_RUN, agentId: undefined, projectId: undefined, scope: TestScope.ALL, withChanges: false };
  await sendBell(rig, { change: { case: 'all', value: { entries: [
    { repositoryId: REPO, entry: { case: 'proposal', value: settings.proposals![0]! } },
    { repositoryId: REPO, entry: { case: 'failedRun', value: ownerRun } },
  ] } } });
  const bell = page.getByRole('button', { name: /1 test proposal, 1 failed test run/ });
  await expect(bell).toBeVisible();
  await bell.click();
  await expect(page.getByRole('menuitem', { name: /Failed · full run of Tests repository/ })).toBeVisible();
  await page.getByRole('menuitem', { name: /Proposal for the tests of Tests repository/ }).click();
  await expect.poll(() => new URL(page.url()).hash).toBe(`#/r/${REPO}/tests`);

  // A decided proposal leaves the bell.
  rig.bell.attempts.at(-1)!.send({ change: { case: 'removedId', value: PROPOSAL } });
  await expect(page.getByRole('button', { name: /1 failed test run/ })).toBeVisible();
  await expect(page.getByRole('button', { name: /test proposal/ })).toHaveCount(0);

  // A run of a project opens in the tests of that project, also when the project has no repository.
  for (const repositoryId of [REPO, '']) {
    await sendBell(rig, { change: { case: 'all', value: { entries: [
      { repositoryId, projectId: repositoryId ? '' : PROJECT, entry: { case: 'failedRun', value: { ...failedRun, repositoryId, agentId: undefined, id: OWNER_RUN } } },
    ] } } });
    await page.getByRole('button', { name: /1 failed test run/ }).click();
    await page.getByRole('menuitem', { name: /^Failed · full run/ }).click();
    await expect.poll(() => new URL(page.url()).hash).toBe(`#/p/${PROJECT}/actions?view=tests&run=${OWNER_RUN}`);
    await page.goBack();
  }
});

testingTest('repository test proposals stay in Tests during an import', async ({ page, rig }) => {
  await enter(page, rig, '/p/' + PROJECT + '/conversation');
  await sendBell(rig, { change: { case: 'all', value: { entries: [
    { repositoryId: REPO, entry: { case: 'proposal', value: settings.proposals![0]! } },
  ] } } });
  await expect(page.getByRole('button', { name: /test proposal/ })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Approve the repository’s test commands?' })).toHaveCount(0);
});
