// The Actions of a project on a server (item s2-rest-F-W of docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The website is the real build. A fixture server answers the watches that the pages need, ActionService, the calls
// of Files and Git that "Open in Files" and the merge review use, and the project's settings, so each check sees what
// the website sent and what it drew. The paired checks F1 to F5 run the real server and runner; these checks cover the
// website's half of them.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { ActionRole, ActionService, RunState } from '@lgtm/api/actions';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { CheckoutKind, FileEntryKind, FileKind, FileService, GitService } from '@lgtm/api/checkouts';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectMergeState, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'ac-machine', name: 'Actions machine', state: RunnerState.ONLINE, agentLimit: 4, hostsServer: true };
const folder = { id: 'ac-folder', runnerId: machine.id, resolvedPath: '/fixture/ac' };
const repository = { id: 'ac-repo', name: 'Actions repository', mainBranch: 'main', folders: [folder] };
const branch = 'lgtm/actions-project';
const root = '/p/ac-project';
const lead = { id: 'ac-lead', name: 'Project lead', projectId: 'ac-project', runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const leadRef = { place: { case: 'agentId', value: lead.id } } as const;
const checkPath = '.github/workflows/check.yml';
const fullPath = '.github/workflows/full-run.yml';
const checkText = 'name: Check\non:\n  push:\n    branches-ignore: [main]\njobs:\n  check:\n    runs-on: self-hosted\n    steps:\n      - uses: actions/checkout@v4\n      - run: pnpm test\n';
const fullText = 'name: Full run\non:\n  pull_request:\n    branches: [main]\njobs:\n  tests:\n    steps:\n      - name: Run the full suite\n        run: pnpm check\n';
const actionFiles = [
  { path: checkPath, approved: true, workflowSha256: 'a'.repeat(64), name: 'Check', triggerLines: ['push:', '  branches-ignore: [main]'], unsupported: [],
    jobs: [{ id: 'check', name: 'Check', needs: [], steps: [{ name: 'Check out', uses: 'actions/checkout@v4', supported: true }, { name: 'Run the tests', run: 'pnpm test', supported: true }] }] },
  { path: fullPath, approved: true, workflowSha256: 'c'.repeat(64), name: 'Full run', triggerLines: ['pull_request:', '  branches: [main]'], unsupported: ['services'],
    jobs: [
      { id: 'tests', name: 'Tests', needs: [], steps: [{ name: 'Run the full suite', run: 'pnpm check', supported: true }] },
      { id: 'database', name: 'Database', needs: ['tests'], steps: [{ name: 'Migrate', run: 'pnpm migrate', supported: false }] },
    ] },
];

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

// A watch that sends its snapshot on open, then every frame that the fixture sends to all open watches.
function feed<F>() {
  const subscribers = new Set<(frame: F) => void>();
  return {
    send(frame: F) { for (const s of subscribers) s(frame); },
    async *open(first: () => F, signal: AbortSignal): AsyncGenerator<F> {
      const queue: F[] = [first()];
      let wake = () => {};
      const subscriber = (frame: F) => { queue.push(frame); wake(); };
      subscribers.add(subscriber);
      try {
        while (!signal.aborted) {
          while (queue.length) yield queue.shift()!;
          await Promise.race([new Promise<void>((done) => { wake = done; }), untilAborted(signal)]);
        }
      } finally { subscribers.delete(subscriber); }
    },
  };
}

const at = (minutesAgo: number) => timestampFromMs(Date.now() - minutesAgo * 60_000);
type Run = Record<string, unknown> & { id: string; state: RunState };
const step = (name: string, state: RunState, extra: Record<string, unknown> = {}) => ({ name, state, ...extra });
const passedCheck: Run = {
  id: 'run-check-1', projectId: 'ac-project', repositoryId: repository.id, path: checkPath, name: 'Check', commit: '1111111aaaaaaa', branch,
  state: RunState.PASSED, reason: '', createdAt: at(30), startedAt: at(30), endedAt: at(29), runnerId: machine.id, role: ActionRole.CHECK,
  tests: { passed: 12, failed: 0, skipped: 1, failures: [] },
  jobs: [{ id: 'check', name: 'Check', state: RunState.PASSED, steps: [step('Check out', RunState.PASSED, { exitCode: 0 }), step('Run the tests', RunState.PASSED, { exitCode: 0 })] }],
};
const failedFull: Run = {
  id: 'run-full-1', projectId: 'ac-project', repositoryId: repository.id, path: fullPath, name: 'Full run', commit: '2222222bbbbbbb', branch,
  state: RunState.FAILED, reason: '', createdAt: at(20), startedAt: at(20), endedAt: at(15), runnerId: machine.id, role: ActionRole.FULL_RUN,
  tests: { passed: 40, failed: 1, skipped: 0, failures: [{ name: 'adds two numbers', file: 'src/sum.test.ts', message: 'expected 4, received 5' }] },
  jobs: [{ id: 'tests', name: 'Tests', state: RunState.FAILED, steps: [step('Run the full suite', RunState.FAILED, { exitCode: 1 })] }],
};

interface Call { method: string; key: string | null; body: Record<string, unknown> }

function fixture() {
  const calls: Call[] = [];
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    calls.push({ method, key: context.requestHeader.get('Lgtm-Request-Key'), body });
  };
  const state = {
    runs: new Map<string, Run>([[passedCheck.id, passedCheck], [failedFull.id, failedFull]]),
    logs: new Map<string, string>([['run-full-1/0/0', 'FAIL src/sum.test.ts\n  ✕ adds two numbers\n']]),
    settings: { autoMergeFix: true, nightlyFullRun: true } as Record<string, unknown>,
    merge: { state: ProjectMergeState.WAITING_FOR_OWNER, target: 'main', approved: false },
  };
  const runsFeed = feed<object>();
  const projectsFeed = feed<object>();
  const project = () => ({
    id: 'ac-project', name: 'Actions project', goal: 'Run the actions.', leadAgentId: lead.id, repositoryId: repository.id, folderId: folder.id,
    runnerId: machine.id, branch, kind: ProjectKind.WORK, mergeTarget: 'main', archived: false, settings: state.settings, merge: state.merge,
  });
  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, FileService.typeName, GitService.typeName, SettingsService.typeName, ActionService.typeName, WorkService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, (_, { signal }) => projectsFeed.open(() => ({ change: { case: 'all', value: { projects: [project()] } } }), signal));
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [lead] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* () {
      yield { change: { case: 'all', value: { choices: [] } } };
    });
    router.rpc(AgentService.method.watchThread, async function* (_, { signal }) { await untilAborted(signal); });
    // The Status view waits for the project's stage and board. The board is empty here.
    router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) { yield { change: { case: 'all', value: { stages: [{ id: 'ac-project', phaseId: 'define' }] } } }; await untilAborted(signal); });
    router.rpc(WorkService.method.watchSprints, async function* (_, { signal }) { yield { change: { case: 'all', value: { sprints: [] } } }; await untilAborted(signal); });
    router.rpc(WorkService.method.watchTasks, async function* (_, { signal }) { yield { change: { case: 'all', value: { tasks: [] } } }; await untilAborted(signal); });
    router.rpc(WorkService.method.watchTeams, async function* (_, { signal }) { yield { change: { case: 'all', value: { teams: [] } } }; await untilAborted(signal); });
    router.rpc(WorkService.method.watchChannels, async function* (_, { signal }) { await untilAborted(signal); });
    router.rpc(WorkService.method.watchPosts, async function* (_, { signal }) { await untilAborted(signal); });
    router.rpc(WorkService.method.getWorkflow, () => ({ workflow: { version: 1, name: 'Build loop', settings: { agentReview: true, fullRounds: 3, stuckPoints: 9 } } }));
    router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n }, effectivePublicAddress: 'https://127.0.0.1:8443' }] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.setProjectSettings, (request, context) => {
      record('setProjectSettings', context, { settings: request.settings });
      state.settings = { ...request.settings };
      projectsFeed.send({ change: { case: 'saved', value: project() } });
      return { project: project() };
    });
    router.rpc(ProjectService.method.approveMerge, (request, context) => {
      record('approveMerge', context, { projectId: request.projectId });
      state.merge = { ...state.merge, state: ProjectMergeState.MERGING, approved: true };
      projectsFeed.send({ change: { case: 'saved', value: project() } });
      return { project: project() };
    });

    router.service(ActionService, {
      listActions: (request, context) => {
        record('listActions', context, { projectId: request.projectId });
        const text = request.reviewPath === checkPath ? checkText : request.reviewPath === fullPath ? fullText : '';
        return { actions: actionFiles, reviewContent: new TextEncoder().encode(text) };
      },
      runAction: (request, context) => {
        record('runAction', context, { projectId: request.projectId, path: request.path, workflowSha256: request.workflowSha256 });
        const run: Run = {
          id: 'run-check-2', projectId: 'ac-project', repositoryId: repository.id, path: request.path, name: 'Check', commit: '3333333ccccccc', branch,
          state: RunState.QUEUED, reason: '', createdAt: at(0), runnerId: machine.id, role: ActionRole.CHECK, jobs: [],
        };
        state.runs.set(run.id, run);
        runsFeed.send({ change: { case: 'saved', value: run } });
        return { run };
      },
      watchActionRuns: (_, { signal }) => runsFeed.open(() => ({ change: { case: 'all', value: { runs: [...state.runs.values()] } } }), signal),
      readActionLog: (request) => {
        const text = new TextEncoder().encode(state.logs.get(`${request.runId}/${request.job}/${request.step}`) ?? '');
        const data = text.slice(Number(request.offset));
        return { data, size: BigInt(text.length), gone: false };
      },
      getMergeEvidence: (request, context) => {
        record('getMergeEvidence', context, { projectId: request.projectId });
        return {
          branch, head: '2222222bbbbbbb', target: 'main', fullRun: failedFull, fullRunOnHead: true,
          review: { sprintId: 'sp-1', round: 2, verdict: 'pass', grade: 8 }, files: 7, added: 120n, deleted: 30n,
        };
      },
    });

    router.service(FileService, {
      listCheckouts: () => ({ checkouts: [{ ref: leadRef, label: branch, kind: CheckoutKind.PROJECT, branch, runnerId: machine.id, runnerName: machine.name,
        agentId: lead.id, parentRef: 'main', online: true, projectId: 'ac-project' }] }),
      listFolder: ({ path }) => ({ entries: path === '' ? [{ name: '.github', kind: FileEntryKind.FOLDER }]
        : path === '.github' ? [{ name: 'workflows', kind: FileEntryKind.FOLDER }]
        : [{ name: 'check.yml', kind: FileEntryKind.FILE, size: BigInt(checkText.length) }, { name: 'full-run.yml', kind: FileEntryKind.FILE, size: 10n }] }),
      readFile: ({ path }) => {
        if (path !== checkPath) throw new ConnectError('The file does not exist.', Code.NotFound);
        const data = new TextEncoder().encode(checkText);
        return { details: { size: BigInt(data.length), mediaType: 'text/yaml; charset=utf-8', kind: FileKind.TEXT, readOnly: false, modifiedAt: at(1) }, data, more: false };
      },
    });
    router.service(GitService, {
      getGitStatus: () => ({ status: { branch, head: '2'.repeat(40), ahead: 3, behind: 0, changes: [] } }),
      listCommits: () => ({ commits: [], more: false }),
      checkIntegration: () => ({ blockers: [] }),
    });
  }
  return {
    routes, calls, state,
    callsOf: (method: string) => calls.filter((c) => c.method === method),
    saveRun(run: Run) { state.runs.set(run.id, run); runsFeed.send({ change: { case: 'saved', value: run } }); },
  };
}

type Fixture = ReturnType<typeof fixture>;
const actionsTest = test.extend<{ site: { origin: string; server: Fixture } }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = fixture();
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ origin: web.origin, server });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
actionsTest.use({ ignoreHTTPSErrors: true });
actionsTest.beforeEach(({}, info) => {
  actionsTest.skip(info.project.name === 'phone', 'The phone draws the same view in one column; the desktop run covers the calls.');
});

const workflows = (page: Page) => page.getByRole('complementary', { name: 'Workflows', ...exact });
const runList = (page: Page) => page.getByRole('list', { name: 'Runs', ...exact });
const detail = (page: Page) => page.getByRole('region', { name: 'Run', ...exact });
const mark = (page: Page) => page.getByRole('img', { name: 'The last full run failed', ...exact });

actionsTest('Actions lists the workflows, shows the runs and the file of one, marks a failed full run and opens a file in Files', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/actions`);
  await expect(workflows(page).getByRole('list', { name: 'Approved', ...exact }).getByRole('button')).toHaveText([/^Check/, /^Full run/]);
  await expect(workflows(page)).toContainText('2 of 2 approved');
  await expect(runList(page).getByRole('button')).toHaveCount(2);
  await expect(mark(page), 'The newest finished full run on the branch failed.').toBeVisible();

  // A workflow with runs opens on its runs, with the keys that the machine does not run.
  await workflows(page).getByRole('button', { name: /^Full run/ }).click();
  await expect(page).toHaveURL(/actions\?action=full-run$/);
  await expect(runList(page).getByRole('button')).toHaveCount(1);
  const pane = page.getByRole('region', { name: 'Full run', ...exact });
  await expect(pane.getByRole('tab', { name: /^Runs/ })).toHaveAttribute('aria-selected', 'true');
  await expect(pane).toContainText('Not run here: services');
  // The failed run shows its counts and its failed test.
  await expect(detail(page)).toContainText('40 passed');
  await expect(detail(page)).toContainText('1 failed');
  await expect(detail(page).getByLabel('Failed tests', exact)).toContainText('src/sum.test.ts · adds two numbers');
  await expect(detail(page).getByRole('link', { name: fullPath, ...exact })).toBeVisible();
  // The File view shows the whole workflow.
  await pane.getByRole('tab', { name: 'File', ...exact }).click();
  await expect(page).toHaveURL(/actions\?action=full-run&tab=file$/);
  await expect(pane.getByRole('textbox', { name: /full-run\.yml/ })).toContainText('Run the full suite');

  // The file name opens the workflow in the project's checkout.
  await workflows(page).getByRole('button', { name: /^Check/ }).click();
  await page.getByRole('link', { name: `Open ${checkPath}`, ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`/files\\?f=${encodeURIComponent(checkPath)}$`));
  await expect(page.getByRole('textbox', { name: /check\.yml/ })).toContainText('runs-on: self-hosted');
  expect(site.server.callsOf('listActions').map((c) => c.body)).toContainEqual({ projectId: 'ac-project' });
});

actionsTest('a run whose command errored and failed no test says Errored, and a failing test result says Failed (issue 1991)', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/actions`);
  await expect(runList(page).getByRole('button')).toHaveCount(2);
  site.server.saveRun({
    ...passedCheck, id: 'run-build-1', commit: '3333333ccccccc', state: RunState.FAILED, reason: 'The job Check errored.', createdAt: at(0), endedAt: at(0),
    tests: undefined, jobs: [{ id: 'check', name: 'Check', state: RunState.FAILED, steps: [step('Build', RunState.FAILED, { exitCode: 7 })] }],
  });
  const build = runList(page).getByRole('button').filter({ hasText: '3333333' });
  await expect(build).toContainText('Errored');
  await expect(build).not.toContainText('Failed');
  await expect(runList(page).getByRole('button').filter({ hasText: '2222222' }), 'A failing test result still says Failed.').toContainText('Failed');
  await build.click();
  await expect(detail(page).locator('header')).toContainText('Errored');
  await expect(detail(page)).toContainText('The job Check errored.');
  await expect(detail(page)).not.toContainText('Failed');
});

actionsTest('Run action starts a run with a request key, and its steps and log grow until it ends', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/actions`);
  await page.getByRole('button', { name: 'Run an action', ...exact }).click();
  await page.getByRole('menuitem', { name: /^Check/ }).click();
  await expect.poll(() => site.server.callsOf('runAction').length).toBe(1);
  const call = site.server.callsOf('runAction')[0]!;
  expect(call.body).toEqual({ projectId: 'ac-project', path: checkPath, workflowSha256: 'a'.repeat(64) });
  expect(call.key, 'A run carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  await expect(page).toHaveURL(/actions\?run=run-check-2$/);
  await expect(detail(page)).toContainText('Queued');

  // The run starts: its job shows its steps, and the log of the running step grows.
  const running = site.server.state.runs.get('run-check-2')!;
  site.server.state.logs.set('run-check-2/0/1', 'line one\n');
  site.server.saveRun({ ...running, state: RunState.RUNNING, startedAt: at(0), jobs: [{ id: 'check', name: 'Check', state: RunState.RUNNING,
    steps: [step('Check out', RunState.PASSED, { exitCode: 0, startedAt: at(0), endedAt: at(0) }), step('Run the tests', RunState.RUNNING, { startedAt: at(0) })] }] });
  await expect(detail(page).locator('.wf-runmeta')).toContainText('Running');
  const log = detail(page).getByLabel('Log', exact);
  await expect(log).toContainText('line one');
  site.server.state.logs.set('run-check-2/0/1', 'line one\nline two\n');
  await expect(log, 'A running step’s log is read again while it grows.').toContainText('line two');

  // The run ends with the counts of its JUnit report.
  site.server.saveRun({ ...running, state: RunState.PASSED, startedAt: at(0), endedAt: at(0), tests: { passed: 13, failed: 0, skipped: 0, failures: [] },
    jobs: [{ id: 'check', name: 'Check', state: RunState.PASSED, steps: [step('Check out', RunState.PASSED, { exitCode: 0 }), step('Run the tests', RunState.PASSED, { exitCode: 0 })] }] });
  await expect(detail(page).locator('.wf-runmeta')).toContainText('Passed');
  await expect(detail(page).locator('.wf-runmeta')).toContainText('13 passed');
});

actionsTest('Status shows the newest check and full run, and a passing full run clears the mark', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/status`);
  const checks = page.getByRole('region', { name: 'Checks', ...exact });
  await expect(checks.getByRole('link', { name: /^Check/ })).toContainText('Passed · 12 passed · 1111111');
  await expect(checks.getByRole('link', { name: /^Full run/ })).toContainText('Failed · 1 failed · 2222222');
  await expect(mark(page)).toBeVisible();
  site.server.saveRun({ ...failedFull, id: 'run-full-2', commit: '4444444ddddddd', state: RunState.PASSED, createdAt: at(1), endedAt: at(0),
    tests: { passed: 41, failed: 0, skipped: 0, failures: [] } });
  await expect(checks.getByRole('link', { name: /^Full run/ })).toContainText('Passed · 41 passed · 4444444');
  await expect(mark(page)).toHaveCount(0);
  // A run of a full run on another branch does not change the mark.
  site.server.saveRun({ ...failedFull, id: 'run-full-3', branch: 'lgtm/other', createdAt: at(0) });
  await checks.getByRole('link', { name: /^Full run/ }).click();
  await expect(page).toHaveURL(/actions\?action=full-run&run=run-full-2$/);
  await expect(mark(page)).toHaveCount(0);
});

actionsTest('Settings → Workflow → Tests names the check and the full run among the action files', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/settings/workflow`);
  await page.getByRole('combobox', { name: 'Full run', ...exact }).selectOption(fullPath);
  await expect.poll(() => site.server.callsOf('setProjectSettings').length).toBe(1);
  await page.getByRole('combobox', { name: 'Check', ...exact }).selectOption(checkPath);
  await expect.poll(() => site.server.callsOf('setProjectSettings').length).toBe(2);
  await page.getByRole('switch', { name: 'Nightly full run', ...exact }).click();
  await expect.poll(() => site.server.callsOf('setProjectSettings').length).toBe(3);
  const sent = site.server.callsOf('setProjectSettings').map((c) => c.body.settings);
  expect(sent[0]).toMatchObject({ fullRunAction: fullPath, nightlyFullRun: true });
  expect(sent[1]).toMatchObject({ fullRunAction: fullPath, checkAction: checkPath });
  expect(sent[2]).toMatchObject({ fullRunAction: fullPath, checkAction: checkPath, nightlyFullRun: false });
  await expect(page.getByRole('combobox', { name: 'Check', ...exact })).toHaveValue(checkPath);
});

actionsTest('Git → Review merge shows the full run, the review and the size of the change, and approves the merge', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/git`);
  await page.getByRole('button', { name: 'Open merge review', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: `Merge ${branch} into main`, ...exact });
  const facts = dialog.locator('.mg-facts');
  await expect(facts).toContainText('Failed');
  await expect(facts).toContainText('On the latest commit 2222222');
  await expect(facts).toContainText('pass · 8 of 10');
  await expect(facts).toContainText('Round 2');
  await expect(facts).toContainText('7 files');
  await expect(facts).toContainText('+120');
  await expect(facts).toContainText('−30');
  await expect(dialog.getByLabel('Failed tests', exact)).toContainText('adds two numbers');
  // A failed full run is no evidence, so the owner approves without it.
  await dialog.getByRole('button', { name: 'Approve without evidence', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  expect(site.server.callsOf('getMergeEvidence').map((c) => c.body)).toEqual([{ projectId: 'ac-project' }]);
  expect(site.server.callsOf('approveMerge').map((c) => c.body)).toEqual([{ projectId: 'ac-project' }]);
});
