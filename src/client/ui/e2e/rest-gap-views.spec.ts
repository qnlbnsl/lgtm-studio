import { WEB_CONTRACT } from '@lgtm/api/revision';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter } from '@connectrpc/connect';
import { ActionRole, ActionService, RunState } from '@lgtm/api/actions';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { CheckoutKind, FileKind, FileService, GitService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { MockupService } from '@lgtm/api/mockups';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { UsageDimension, UsageService } from '@lgtm/api/usage';
import { SprintLane, TaskEventKind, TaskKind, TaskOutcome, TaskState, WorkService } from '@lgtm/api/work';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const branch = 'lgtm/live-project';
const machine = { id: 'live-machine', name: 'Work machine', state: RunnerState.ONLINE };
const folder = { id: 'live-folder', runnerId: machine.id, resolvedPath: '/fixture/live' };
const repository = { id: 'live-repo', name: 'Live repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'live-project', name: 'Live project', leadAgentId: 'live-lead', branch, repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE };
const worker = { ...lead, id: 'live-worker', name: 'Live worker', role: AgentRole.BUILDER, startedByAgentId: lead.id, branch: branch + '-worker', task: 'Read the current task.' };
const checkouts = [lead, worker].map((agent) => ({
  ref: { place: { case: 'agentId' as const, value: agent.id } },
  agentId: agent.id, label: agent.id, branch: agent.id === lead.id ? branch : worker.branch,
  runnerId: machine.id, runnerName: machine.name, online: true, projectId: project.id,
  kind: agent.id === lead.id ? CheckoutKind.PROJECT : CheckoutKind.WORKER,
}));
const root = '/p/' + project.id;
const design = '/r/' + repository.id + '/design/screens';
const display = 'https://127.0.0.1:18446';
const at = timestampFromMs(Date.now());
const oldHash = 'a'.repeat(40);
const commit = (hash: string, subject: string) => ({ hash, subject, authorName: 'Fixture Author', authorTime: at });
const sprint = { id: 'live-sprint', projectId: project.id, name: 'Website', phaseId: 'build', number: 1, label: '1', lane: SprintLane.IN_PROGRESS };
const finished = {
  id: 'live-task', sprintId: sprint.id, projectId: project.id, number: 1, label: '1.1', title: 'Deliver a file', kind: TaskKind.BUILD,
  state: TaskState.QUEUED, outcome: TaskOutcome.HANDOFF, commit: oldHash, filesChanged: ['src/has space.ts'], handoffNote: 'Continue with the second file.',
  history: [{ at, kind: TaskEventKind.FINISHED, agentId: worker.id, outcome: TaskOutcome.HANDOFF, commit: oldHash }],
};
const claimed = { id: 'live-task-2', sprintId: sprint.id, projectId: project.id, number: 2, label: '1.2', title: 'Current task', kind: TaskKind.BUILD, state: TaskState.CLAIMED, holderAgentId: worker.id };
const untilAbort = (signal: AbortSignal) => new Promise<void>((resolve) => {
  if (signal.aborted) resolve();
  else signal.addEventListener('abort', () => resolve(), { once: true });
});

function fixture() {
  const releases: string[] = [];
  const flowRequests: string[] = [];
  const week = new Date();
  week.setUTCHours(0, 0, 0, 0);
  week.setUTCDate(week.getUTCDate() - (week.getUTCDay() + 6) % 7);
  return { releases, flowRequests, routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [
      AgentService.typeName, ProjectService.typeName, WorkService.typeName, FileService.typeName, GitService.typeName,
      MockupService.typeName, ActionService.typeName, UsageService.typeName,
    ] }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine] } } };
      await untilAbort(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await untilAbort(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [project] } } };
      await untilAbort(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [lead, worker] } } };
      await untilAbort(signal);
    });
    router.rpc(WorkService.method.watchSprints, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { sprints: [sprint] } } };
      await untilAbort(signal);
    });
    router.rpc(WorkService.method.watchTasks, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { tasks: [finished, claimed] } } };
      await untilAbort(signal);
    });
    router.rpc(FileService.method.listCheckouts, () => ({ checkouts }));
    router.rpc(FileService.method.repositorySetup, ({ checkout, action }) => {
      if (action || checkout?.place.value !== folder.id) throw new ConnectError('Expected a scan of the live repository.', Code.InvalidArgument);
      const summary = 'Live repository guide.';
      return { state: 'ready', commit: oldHash, summary,
        inventory: { head: oldHash, branch: repository.mainBranch, setupRead: RepositorySetupRead.VALID, summary } };
    });
    router.rpc(FileService.method.listFolder, () => ({ entries: [] }));
    router.rpc(FileService.method.readFile, ({ checkout, path }) => {
      if (checkout?.place.value !== worker.id || path !== 'src/has space.ts') throw new ConnectError('Wrong file or checkout.', Code.NotFound);
      const data = new TextEncoder().encode('Contents of the worker file.');
      return { details: { kind: FileKind.TEXT, size: BigInt(data.length) }, data };
    });
    router.rpc(GitService.method.getGitStatus, ({ checkout }) => ({ status: {
      branch: checkout?.place.value === worker.id ? worker.branch : branch, head: 'b'.repeat(40), ahead: 1,
      changes: checkout?.place.value === worker.id ? [{ path: 'src/dirty.ts', index: ' ', worktree: 'M', added: 1 }] : [],
    } }));
    router.rpc(GitService.method.getGitDiff, () => ({ patch: '@@ -0,0 +1 @@\n+One local line\n' }));
    router.rpc(GitService.method.listCommits, ({ checkout }) => ({ commits: checkout?.place.value === worker.id
      ? [commit('b'.repeat(40), 'Worker live commit')] : [commit('c'.repeat(40), 'Project live commit')] }));
    router.rpc(GitService.method.getCommit, ({ checkout, commit: hash }) => {
      const id = checkout?.place.value;
      if (hash === oldHash && id === worker.id) return { commit: commit(hash, 'Older handoff commit') };
      if (hash === 'c'.repeat(40) && id === lead.id) return { commit: commit(hash, 'Project live commit') };
      throw new ConnectError('Wrong commit or checkout.', Code.NotFound);
    });
    router.rpc(ActionService.method.watchActionRuns, async function* ({ projectId }, { signal }) {
      yield { change: { case: 'all', value: { runs: projectId === project.id ? [
        { id: 'live-run', projectId, path: '.github/workflows/full.yml', branch, role: ActionRole.FULL_RUN, state: RunState.FAILED, createdAt: at, tests: { failed: 2, passed: 4 } },
        { id: 'other-branch', projectId, path: '.github/workflows/full.yml', branch: 'other', role: ActionRole.FULL_RUN, state: RunState.PASSED, createdAt: at },
      ] : [] } } };
      await untilAbort(signal);
    });
    router.rpc(ActionService.method.getRepositoryFullRunTrend, ({ repositoryId }) => {
      if (repositoryId !== repository.id) throw new ConnectError('Wrong repository.', Code.NotFound);
      return { weeks: Array.from({ length: 12 }, (_, index) => ({
        start: timestampFromMs(week.getTime() - (11 - index) * 7 * 86_400_000),
        finished: index === 11 ? 4 : 0, passed: index === 11 ? 3 : 0,
      })) };
    });
    router.rpc(UsageService.method.getUsage, ({ filters }) => ({
      periodTotal: { tokens: 90000n },
      parentTotal: { tokens: filters.some((f) => f.dimension === UsageDimension.PROJECT && f.key === project.id) ? 12345n : 0n },
    }));
    router.rpc(MockupService.method.watchMockups, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { states: [] } } };
      await untilAbort(signal);
    });
    router.rpc(MockupService.method.watchDesignFile, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { files: [{ exists: true, path: 'design/main.pen', commit: oldHash, flows: [
        { screen: 'Inbox', state: 'Empty', path: 'design/empty.html' },
        { screen: 'Inbox', state: 'Filled', path: 'design/filled.html' },
      ] }] } } };
      await untilAbort(signal);
    });
    router.rpc(MockupService.method.openDesignFlowFrame, ({ repositoryId, commit, screen, state, path }) => {
      if (repositoryId !== repository.id || commit !== oldHash || screen !== 'Inbox' || path !== `design/${state.toLowerCase()}.html`) {
        throw new ConnectError('Wrong recorded flow.', Code.NotFound);
      }
      flowRequests.push(state);
      return { frame: { id: state, url: display + '/' + state } };
    });
    router.rpc(MockupService.method.releaseMockFrame, ({ id }) => { releases.push(id); return {}; });
  } };
}

const check = test.extend<{ live: { origin: string; server: ReturnType<typeof fixture> } }>({
  live: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const server = fixture();
    try {
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
      try {
        await page.route('**/*', (route) => {
          const url = new URL(route.request().url());
          if (url.origin === display) return route.fulfill({ contentType: 'text/html', body: `<h1>${url.pathname.slice(1)} inbox page</h1>` });
          return (url.origin === web.origin || url.origin === peer.origin) ? route.continue() : route.abort();
        });
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ origin: web.origin, server });
      } finally { await peer.stop(); }
    } finally { await web.stop(); }
  },
});
check.use({ ignoreHTTPSErrors: true });
check.beforeEach(({}, info) => check.skip(info.project.name === 'phone', 'The desktop checks cover the server calls and linked destinations.'));

check('the agent checkout and the last handoff open their real files and commits', async ({ page, live }) => {
  await page.goto(`${live.origin}/#${root}/conversation/${worker.id}`);
  await expect(page.locator('.agp').getByText('Current task', exact).first()).toBeVisible();
  await page.getByRole('button', { name: /dirty\.ts/ }).click();
  await expect(page.getByText('One local line', { exact: false })).toBeVisible();
  await expect(page.getByRole('link', { name: /Worker live commit/ })).toBeVisible();

  await page.goto(`${live.origin}/#${root}/sprint/${sprint.id}/tasks/${finished.id}`);
  const task = page.locator('article.tkd');
  await expect(task).toContainText('Continue with the second file.');
  await task.getByRole('link', { name: 'src/has space.ts', ...exact }).click();
  await expect(page.getByRole('textbox', { name: /has space\.ts/ })).toHaveText('Contents of the worker file.');
  await page.goBack();
  await task.getByRole('link', { name: oldHash, ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Older handoff commit', ...exact })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Older handoff commit', ...exact })).toBeVisible();
});

check('the design flow displays only the selected recorded state', async ({ page, live }) => {
  await page.goto(`${live.origin}/#${design}`);
  const canvas = page.getByRole('region', { name: 'Recorded flows', ...exact });
  await canvas.getByRole('button', { name: 'Inbox / Empty', ...exact }).click();
  const empty = canvas.locator('iframe[title="Inbox / Empty"]');
  await expect(empty).toHaveAttribute('sandbox', 'allow-scripts allow-popups');
  await expect(empty.contentFrame().getByRole('heading', { name: 'Empty inbox page' })).toBeVisible();
  await canvas.getByRole('button', { name: 'Inbox / Filled', ...exact }).click();
  await expect(empty).toHaveCount(0);
  await expect(canvas.locator('iframe').contentFrame().getByRole('heading', { name: 'Filled inbox page' })).toBeVisible();
  expect(live.server.flowRequests).toEqual(['Empty', 'Filled']);
  await expect.poll(() => live.server.releases).toContain('Empty');
});

check('the two Command centers show project checks, usage, recent commits and the weekly rollup', async ({ page, live }) => {
  await page.goto(`${live.origin}/#${root}/center`);
  await expect(page.getByRole('region', { name: 'Checks', ...exact })).toContainText('Failed · 2 failures of 6');
  await expect(page.getByRole('region', { name: 'Usage by project', ...exact })).toContainText('12K');
  await page.getByRole('region', { name: 'Recent commits', ...exact }).getByRole('link', { name: /Project live commit/ }).click();
  await expect(page.getByRole('heading', { name: 'Project live commit', ...exact })).toBeVisible();

  await page.goto(`${live.origin}/#/r/${repository.id}/center`);
  const full = page.getByRole('region', { name: 'Full runs', ...exact });
  await expect(full).toContainText('75%');
  await full.getByRole('button', { name: 'Show the numbers', ...exact }).click();
  await expect(full.getByRole('row')).toHaveCount(12);
  await expect(full.getByRole('row').first().getByRole('cell')).toHaveText('4');
});
