// Item s1-repo-W2 of stage 1: the repository page on a real server. The owner starts the repository agent on a folder
// and talks to it in the column beside the views. The command center lists the work projects, the merges that wait for
// the owner with "Approve" and "Decline", the checkouts and worktrees, the latest commits of the base branch, and the
// plan, whose open line opens New project. The tree shows the repository agent, Settings → Machines lists the worktree of
// every agent, and the tab Board opens the repository's board.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind, type AgentSchema } from '@lgtm/api/agents';
import { FileService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import {
  CloneFailureReason, PlanGoalState, ProjectKind, ProjectMergeState, ProjectService, RepositorySetupState, type ProjectSchema, type RepositorySchema,
} from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInService } from '@lgtm/api/signins';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { verifiedClaude } from './fixtures/verified-claude';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type ProjectRecord = MessageInitShape<typeof ProjectSchema>;
type AgentRecord = MessageInitShape<typeof AgentSchema>;
type RepositoryRecord = MessageInitShape<typeof RepositorySchema>;
const exact = { exact: true };
const machine = { id: 'page-machine', name: 'Page machine', state: RunnerState.ONLINE, agentLimit: 6, workspace: '/checkouts' };
const other = { id: 'other-machine', name: 'Other machine', state: RunnerState.ONLINE, agentLimit: 6, workspace: '/work' };
const mainFolder = { id: 'folder-a', runnerId: machine.id, resolvedPath: '/checkouts/shop' };
const otherFolder = { id: 'folder-b', runnerId: other.id, resolvedPath: '/work/shop' };
const repository: RepositoryRecord = { id: 'page-repository', name: 'Shop', mainBranch: 'main', remote: 'github.com/acme/shop', folders: [mainFolder, otherFolder] };
const planned: RepositoryRecord = {
  ...repository,
  plan: [
    { id: 'goal-open', title: 'Add a wishlist', state: PlanGoalState.OPEN },
    { id: 'goal-carried', title: 'Search the catalog', state: PlanGoalState.OPEN, projectId: 'search-project' },
    { id: 'goal-done', title: 'Fix the cart', state: PlanGoalState.DONE, note: 'Merged on Monday' },
  ],
};
const repoProject: ProjectRecord = {
  id: 'repo-project', kind: ProjectKind.REPOSITORY, name: repository.name!, goal: 'Read the repository.', repositoryId: repository.id!,
  folderId: mainFolder.id, runnerId: machine.id, leadAgentId: 'repo-agent',
};
const work = { repositoryId: repository.id!, folderId: mainFolder.id, runnerId: machine.id, kind: ProjectKind.WORK, mergeTarget: 'main' };
const searchProject: ProjectRecord = {
  ...work, id: 'search-project', name: 'Search page', goal: 'Add a search page.', leadAgentId: 'search-lead', branch: 'lgtm/search-page-a1b2c3',
  startedByAgentId: 'repo-agent',
  merge: { state: ProjectMergeState.WAITING_FOR_OWNER, target: 'main', requestedAt: timestampFromMs(Date.UTC(2026, 11, 1, 9)) },
};
const cartProject: ProjectRecord = {
  ...work, id: 'cart-project', name: 'Cart totals', goal: 'Fix the cart totals.', leadAgentId: 'cart-lead', branch: 'lgtm/cart-totals-d4e5f6',
  merge: { state: ProjectMergeState.WAITING_FOR_OWNER, target: 'main', requestedAt: timestampFromMs(Date.UTC(2026, 11, 1, 10)) },
};
const docsProject: ProjectRecord = {
  ...work, id: 'docs-project', name: 'Docs pass', goal: 'Rewrite the docs.', leadAgentId: 'docs-lead', branch: 'lgtm/docs-pass-0a0b0c',
  mergeTarget: 'release/next', merge: { state: ProjectMergeState.MERGED, target: 'release/next', mergeCommit: 'f00dfeed' },
};
const started = timestampFromMs(Date.UTC(2026, 11, 1, 8));
const agent = (id: string, project: ProjectRecord, role: AgentRole, more: Partial<Omit<AgentRecord, '$typeName'>> = {}): AgentRecord => ({
  id, name: role === AgentRole.REPOSITORY_AGENT ? 'Repository agent' : 'Project lead', role, projectId: project.id!, runnerId: machine.id,
  harness: 'claude', state: AgentState.IDLE, threadRevision: 1n, startedAt: started, ...more,
});
const repoAgent = agent('repo-agent', repoProject, AgentRole.REPOSITORY_AGENT, { holdsFolder: true });
const searchWorktree = '/checkouts/worktrees/search-lead';
const builderWorktree = '/checkouts/worktrees/search-builder';
const searchLead = agent('search-lead', searchProject, AgentRole.PROJECT_LEAD, { branch: searchProject.branch!, worktreePath: searchWorktree, state: AgentState.WORKING });
const cartLead = agent('cart-lead', cartProject, AgentRole.PROJECT_LEAD, { branch: cartProject.branch!, worktreePath: '/checkouts/worktrees/cart-lead' });
const docsLead = agent('docs-lead', docsProject, AgentRole.PROJECT_LEAD, { state: AgentState.STOPPED });
const builder: AgentRecord = {
  ...agent('search-builder', searchProject, AgentRole.BUILDER), name: 'Builder 1', startedByAgentId: 'search-lead',
  branch: 'lgtm/search-builder', worktreePath: builderWorktree, state: AgentState.WORKING,
};
const projects = [repoProject, searchProject, cartProject, docsProject];
const agents = [repoAgent, searchLead, cartLead, docsLead, builder];
const pageClaude = verifiedClaude(machine.id, 'Page Claude', {
  cut: true, models: [{ id: 'sonnet', label: 'Sonnet' }],
});
const otherClaude = verifiedClaude(other.id, 'Other Claude', {
  cut: true, defaultModelEfforts: [{ id: 'high', label: 'High' }],
  models: [{ id: 'opus', label: 'Opus', efforts: [{ id: 'high', label: 'High' }, { id: 'low', label: 'Low' }] }],
});

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function servePeer(pageOrigin: string, repositories: RepositoryRecord[]) {
  const setup = { enabled: false, read: controlledAgentUnary(FileService.method.repositorySetup) };
  const projectWatch = controlledAgentWatch(ProjectService.method.watchProjects);
  const agentWatch = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const createProject = controlledAgentUnary(ProjectService.method.createProject);
  const approve = controlledAgentUnary(ProjectService.method.approveMerge);
  const decline = controlledAgentUnary(ProjectService.method.declineMerge);
  const baseBranch = controlledAgentUnary(ProjectService.method.readBaseBranch);
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      setup.read.register(router);
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, SignInService.typeName, ...(setup.enabled ? [FileService.typeName] : [])],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine, other] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [pageClaude.choice, otherClaude.choice] } } };
        await untilAborted(signal);
      });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [pageClaude.signIn, otherClaude.signIn] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.listSessionBackups, () => ({ backups: [] }));
      for (const endpoint of [projectWatch, agentWatch, thread, createProject, approve, decline, baseBranch, sprints]) endpoint.register(router);
    },
  });
  return { setup, origin: server.origin, close: server.stop, projects: projectWatch, agents: agentWatch, thread, createProject, approve, decline, baseBranch, sprints };
}

type Peer = Awaited<ReturnType<typeof servePeer>> & { websiteOrigin: string };
const pageTest = test.extend<{ repositories: RepositoryRecord[]; peer: Peer }>({
  repositories: [[repository], { option: true }],
  peer: async ({ page, website, repositories }, use) => {
    const web = await serveWebsite(website);
    try {
      const peer = await servePeer(web.origin, repositories);
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ ...peer, websiteOrigin: web.origin });
      } finally {
        await peer.close();
      }
    } finally {
      await web.stop();
    }
  },
});
pageTest.use({ ignoreHTTPSErrors: true });

/** Opens a page of the website and sends the first snapshots of the projects and the agents. */
async function open(page: Page, peer: Peer, path: string, projectList: ProjectRecord[] = projects, agentList: AgentRecord[] = agents) {
  await page.goto(`${peer.websiteOrigin}/#${path}`);
  await expect.poll(() => peer.projects.attempts.length).toBeGreaterThan(0);
  await expect.poll(() => peer.agents.attempts.length).toBeGreaterThan(0);
  peer.projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects: projectList } } });
  peer.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: agentList } } });
}
function announceImport(peer: Peer) {
  const project = { ...work, id: 'import-shop', name: 'Import Shop', kind: ProjectKind.IMPORT, leadAgentId: 'import-lead' };
  peer.projects.attempts.at(-1)!.send({ change: { case: 'saved', value: project } });
  peer.agents.attempts.at(-1)!.send({ change: { case: 'saved', value: agent(project.leadAgentId, project, AgentRole.PROJECT_LEAD) } });
  return project.id;
}
const widget = (page: Page, name: string) => page.getByRole('region', { name, ...exact });
/** The column of the repository agent. A phone shows it after the owner opens it. */
async function agentColumn(page: Page, phone: boolean) {
  if (phone) await page.getByRole('button', { name: 'Show the conversation with the repository agent', ...exact }).click();
  return page.locator('section.mc-talk[aria-label="Repository agent"]');
}

pageTest('the owner starts the repository agent on a folder, and its column and its row in the tree follow', async ({ page, peer }, info) => {
  const phone = info.project.name === 'phone';
  await open(page, peer, `/r/${repository.id}`, [], []);
  const column = await agentColumn(page, phone);
  await expect(column.getByLabel('Message', exact)).toBeVisible();
  await column.getByRole('button', { name: 'Settings', ...exact }).click();
  const subscription = column.getByLabel('Subscription', exact);
  const model = column.getByLabel('Model', exact);
  await expect(subscription).toHaveValue(pageClaude.signIn.id);
  await expect(model.getByRole('option', { name: 'Sonnet', ...exact })).toHaveCount(1);
  const first = column.getByLabel('Message', exact);
  const start = column.getByRole('button', { name: 'Send', ...exact });
  await expect(first).toHaveValue('');
  await first.fill('   ');
  await expect(start, 'The agent needs a first message.').toBeDisabled();
  await first.fill('What changed?');
  await first.press('Shift+Enter');
  await expect(first).toHaveValue('What changed?\n');
  expect(peer.createProject.calls).toHaveLength(0);
  await first.fill('Read the repository and tell me how it is tested.');
  await column.getByLabel('Run on', exact).selectOption(other.id);
  await expect(subscription).toHaveValue(otherClaude.signIn.id);
  await expect(model.getByRole('option', { name: 'Sonnet', ...exact })).toHaveCount(0);
  await model.selectOption('opus');
  await column.getByLabel('Effort', exact).selectOption('low');
  await start.click();
  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  const call = peer.createProject.calls[0]!;
  expect(call.body).toMatchObject({
    kind: ProjectKind.REPOSITORY, repositoryId: repository.id, runnerId: other.id, harness: 'claude', signInId: otherClaude.signIn.id,
    goal: 'Read the repository and tell me how it is tested.', modelId: 'opus', effortId: 'low', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW,
  });
  expect(call.requestKey, 'The start carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  call.reply({ projectId: repoProject.id!, leadAgentId: repoAgent.id! });
  const startedProject = { ...repoProject, runnerId: other.id, folderId: otherFolder.id };
  peer.projects.attempts.at(-1)!.send({ change: { case: 'saved', value: startedProject } });
  peer.agents.attempts.at(-1)!.send({ change: { case: 'saved', value: {
    ...repoAgent, runnerId: other.id, signInId: otherClaude.signIn.id, state: AgentState.WORKING,
  } } });

  await expect(column.getByLabel('Run on', exact), 'The start settings leave once the agent exists.').toHaveCount(0);
  await expect(column.locator('.panel-head').getByText('Repository agent', exact)).toBeVisible();
  await expect(column.getByRole('textbox')).toBeVisible();

  if (!phone) {
    await page.getByRole('button', { name: 'Expand Shop', ...exact }).click();
    const tree = page.locator('.tree-row.agent').filter({ hasText: 'Repository agent' });
    await expect(tree).toBeVisible();
    await expect(tree.getByText('Working', exact)).toBeVisible();
    await expect(page.locator('.tree-row.project'), 'The repository project is not a project of the tree.').toHaveCount(0);
  }
  await page.evaluate(() => { location.hash = '#/projects'; });
  await expect(page.getByRole('heading', { name: 'All projects', ...exact })).toBeVisible();
  await expect(page.locator('[data-main] table tbody td[data-empty]')).toBeVisible();
  await expect(page.locator('[data-main] table tbody').getByRole('link', { name: 'Shop', ...exact }), 'All projects does not list the repository project.').toHaveCount(0);
});

pageTest('a refused start keeps the form and shows the server sentence', async ({ page, peer }, info) => {
  await open(page, peer, `/r/${repository.id}`, [], []);
  const column = await agentColumn(page, info.project.name === 'phone');
  await column.getByLabel('Message', exact).fill('Read the repository.');
  await column.getByRole('button', { name: 'Send', ...exact }).click();
  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  peer.createProject.calls[0]!.refuse(new ConnectError('A lead already holds this folder.', Code.AlreadyExists));
  await expect(column.getByText('A lead already holds this folder.', exact)).toBeVisible();
  await expect(column.getByLabel('Message', exact)).toHaveValue('Read the repository.');
});

// m1 of the second conformance review of repositories in full: a set-up stores the clone's folder and keeps the reason
// "agent refused" when the repository agent cannot start, so the page shows the agent's start with that reason.
pageTest.describe('a set-up whose repository agent was refused', () => {
  pageTest.use({
    repositories: [{
      ...repository, folders: [mainFolder], tracked: true, cloneLink: 'git@github.com:acme/shop.git',
      setup: { runnerId: machine.id, state: RepositorySetupState.FAILED, failure: CloneFailureReason.AGENT_REFUSED, startedAt: started },
    }],
  });
  pageTest('shows its reason above the start of the repository agent', async ({ page, peer }, info) => {
    await open(page, peer, `/r/${repository.id}`, [], []);
    const column = await agentColumn(page, info.project.name === 'phone');
    await expect(column.getByText('The clone on Page machine is stored, but the repository agent could not start on it.', exact)).toBeVisible();
    await expect(column.getByLabel('Message', exact), 'The agent starts on the stored folder.').toBeVisible();
  });
});

pageTest('the command center lists the projects, approves and declines waiting merges, and shows checkouts and the base branch', async ({ page, peer }, info) => {
  await open(page, peer, `/r/${repository.id}/center`);
  // The page holds five watches over HTTP/1.1, so the read of the base branch is answered before the owner's calls.
  await expect.poll(() => peer.baseBranch.calls.length).toBe(1);
  expect(peer.baseBranch.calls[0]!.body.repositoryId).toBe(repository.id);
  peer.baseBranch.calls[0]!.reply({
    commits: [
      { commit: 'c0ffee1234', subject: 'Merge lgtm/fix-cart into main', author: 'Builder', committedAt: timestampFromMs(Date.now() - 3600_000) },
      { commit: 'beef5678', subject: 'Add the product page', author: 'Maya Okafor', committedAt: timestampFromMs(Date.now() - 86_400_000) },
    ],
    branchMissing: false,
  });
  const base = widget(page, 'Base branch');
  await expect(base.getByText('Merge lgtm/fix-cart into main', exact)).toBeVisible();
  await expect(base.getByText('Add the product page', exact)).toBeVisible();
  // A narrow widget hides the column of authors, as it hides the branches of the sample's commits.
  if (info.project.name === 'desktop') await expect(base.getByText('Maya Okafor', { exact: false })).toBeVisible();

  const list = widget(page, 'Projects');
  await expect(list.getByRole('link', { name: 'Search page', ...exact })).toBeVisible();
  await expect(list.getByRole('link', { name: 'Shop', ...exact }), 'The repository project is not listed.').toHaveCount(0);
  const searchRow = list.locator('li').filter({ has: page.getByRole('link', { name: 'Search page', ...exact }) });
  // A narrow widget hides the column of branches.
  if (info.project.name === 'desktop') await expect(searchRow.getByText(searchProject.branch!, exact)).toBeVisible();
  await expect(searchRow.getByText('Merge waiting', exact)).toBeVisible();
  await expect(searchRow.getByText('2 working', exact)).toBeVisible();
  const docsRow = list.locator('li').filter({ has: page.getByRole('link', { name: 'Docs pass', ...exact }) });
  await expect(docsRow.getByText('Merged', exact)).toBeVisible();

  const needs = widget(page, 'Open requests');
  await expect(needs.getByText('Docs pass', exact), 'A merged project waits for nobody.').toHaveCount(0);
  await needs.getByRole('button', { name: 'Approve the merge of Search page', ...exact }).click();
  await expect.poll(() => peer.approve.calls.length).toBe(1);
  const approval = peer.approve.calls[0]!;
  expect(approval.body.projectId).toBe(searchProject.id);
  expect(approval.requestKey, 'An approval carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  const approved = { ...searchProject, merge: { ...searchProject.merge!, state: ProjectMergeState.MERGING, approved: true } };
  approval.reply({ project: approved });
  peer.projects.attempts.at(-1)!.send({ change: { case: 'saved', value: approved } });
  await expect(page.getByText('Merge approved.', exact)).toBeVisible();
  await expect(needs.getByRole('button', { name: 'Approve the merge of Search page', ...exact })).toHaveCount(0);
  await expect(searchRow.getByText('Merging', exact)).toBeVisible();

  await needs.getByRole('button', { name: 'Decline the merge of Cart totals', ...exact }).click();
  await needs.getByLabel('Note', exact).fill('The totals still round down.');
  await needs.getByRole('button', { name: 'Decline merge', ...exact }).click();
  await expect.poll(() => peer.decline.calls.length).toBe(1);
  const refusal = peer.decline.calls[0]!;
  expect(refusal.body).toMatchObject({ projectId: cartProject.id, note: 'The totals still round down.' });
  expect(refusal.requestKey).toMatch(/^[0-9a-f]{32}$/);
  refusal.refuse(new ConnectError('No merge waits for the owner.', Code.FailedPrecondition));
  await expect(needs.getByText('No merge waits for the owner.', exact)).toBeVisible();

  const checkouts = widget(page, 'Checkouts');
  await expect(checkouts.getByText(mainFolder.resolvedPath, exact)).toBeVisible();
  await expect(checkouts.getByText('Main checkout', exact)).toBeVisible();
  await expect(checkouts.getByText(searchWorktree, exact)).toBeVisible();
  await expect(checkouts.getByText(builderWorktree, exact)).toBeVisible();

});

pageTest('the command center offers only Decline for an approved merge that was refused, and no row for an unapproved refusal', async ({ page, peer }) => {
  const refusedAt = timestampFromMs(Date.UTC(2026, 11, 1, 11));
  const approvedRefused = { ...searchProject, merge: { ...searchProject.merge!, state: ProjectMergeState.REFUSED, approved: true, decidedAt: refusedAt } };
  const plainRefused = { ...cartProject, merge: { ...cartProject.merge!, state: ProjectMergeState.REFUSED, approved: false } };
  await open(page, peer, `/r/${repository.id}/center`, [repoProject, approvedRefused, plainRefused, docsProject]);
  await expect.poll(() => peer.baseBranch.calls.length).toBe(1);
  peer.baseBranch.calls[0]!.reply({ commits: [], branchMissing: false });

  const needs = widget(page, 'Open requests');
  const row = needs.locator('li').filter({ hasText: 'Search page' });
  await expect(row.getByText('Merge refused', exact)).toBeVisible();
  await expect(row.getByRole('button', { name: 'Approve the merge of Search page', ...exact }), 'A refused merge cannot be approved again.').toHaveCount(0);
  await expect(needs.getByRole('button', { name: 'Decline the merge of Cart totals', ...exact }), 'A refusal without the approval waits for nobody.').toHaveCount(0);

  await row.getByRole('button', { name: 'Decline the merge of Search page', ...exact }).click();
  await row.getByRole('button', { name: 'Decline merge', ...exact }).click();
  await expect.poll(() => peer.decline.calls.length).toBe(1);
  const call = peer.decline.calls[0]!;
  expect(call.body.projectId).toBe(searchProject.id);
  const declined = { ...approvedRefused, merge: { ...approvedRefused.merge, state: ProjectMergeState.DECLINED, approved: false } };
  call.reply({ project: declined });
  peer.projects.attempts.at(-1)!.send({ change: { case: 'saved', value: declined } });
  await expect(page.getByText('Merge declined.', exact)).toBeVisible();
  await expect(needs.getByRole('button', { name: 'Decline the merge of Search page', ...exact })).toHaveCount(0);
});

pageTest.describe('with a plan', () => {
  pageTest.use({ repositories: [planned] });
  pageTest('the plan shows its lines, and an open line opens New project with the line as the goal', async ({ page, peer }, info) => {
    await open(page, peer, `/r/${repository.id}/center`);
    await expect.poll(() => peer.baseBranch.calls.length).toBe(1);
    peer.baseBranch.calls[0]!.reply({ commits: [], branchMissing: false });
    const plan = widget(page, 'Plan');
    await expect(plan.getByText('Add a wishlist', exact)).toBeVisible();
    await expect(plan.getByRole('link', { name: 'Search page', ...exact }), 'A carried line shows its project.').toBeVisible();
    // A narrow widget hides the notes of the lines, as it hides the kinds of the other rows.
    if (info.project.name === 'desktop') await expect(plan.getByText('Merged on Monday', exact)).toBeVisible();
    const line = plan.locator('li').filter({ hasText: 'Add a wishlist' });
    await line.getByRole('button', { name: 'New project', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'New project' });
    await expect(dialog.getByLabel('Goal', exact)).toHaveValue('Add a wishlist');
    await expect(dialog.getByRole('button', { name: `${pageClaude.signIn.name} (Account)`, ...exact })).toBeVisible();
    await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
    await expect.poll(() => peer.createProject.calls.length).toBe(1);
    expect(peer.createProject.calls[0]!.body).toMatchObject({
      goal: 'Add a wishlist', planGoalId: 'goal-open', repositoryId: repository.id, signInId: pageClaude.signIn.id,
    });
  });
});

pageTest('Settings → Machines lists the worktree of every agent of the machine', async ({ page, peer }) => {
  await open(page, peer, '/machines');
  const worktrees = page.getByRole('region', { name: 'Worktrees', ...exact });
  await expect(worktrees.getByText(searchWorktree, exact)).toBeVisible();
  await expect(worktrees.getByText(builderWorktree, exact)).toBeVisible();
  const builderRow = worktrees.locator('tr').filter({ hasText: builderWorktree });
  await expect(builderRow.getByText('Builder 1', exact)).toBeVisible();
  await expect(builderRow.getByText('Search page', exact)).toBeVisible();
  await expect(builderRow.getByText('lgtm/search-builder', exact)).toBeVisible();
  await expect(worktrees.getByText(machine.name, exact).first()).toBeVisible();
});

pageTest('the tab Board of a repository opens the board of the repository', async ({ page, peer }) => {
  await open(page, peer, `/r/${repository.id}/board`);
  await expect.poll(() => peer.sprints.calls.length).toBeGreaterThan(0);
  expect(peer.sprints.calls[0]!.body.scope).toEqual({ case: 'repositoryId', value: repository.id });
  await expect(page.getByRole('navigation', { name: 'Repository views', ...exact }).getByRole('link', { name: 'Board', ...exact })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByText('This page does not exist', exact)).toHaveCount(0);
});

pageTest('Project Settings → General shows the Code of a project with its branch, worktree, machine and merge target', async ({ page, peer }) => {
  await open(page, peer, `/p/${searchProject.id}/settings`);
  const code = page.getByRole('region', { name: 'Code', ...exact });
  await expect(code.getByText(searchProject.branch!, exact)).toBeVisible();
  await expect(code.getByText(searchWorktree, exact)).toBeVisible();
  await expect(code.getByText(machine.name, exact)).toBeVisible();
  await expect(code.getByLabel('Merge into', exact)).toHaveValue('main');
});

/** Answers every repository scan with `reply`, as the server would, until the test ends. */
function answerScans(peer: Peer, reply: (call: Peer['setup']['read']['calls'][number]) => void) {
  const answered = new Set<unknown>();
  const timer = setInterval(() => {
    for (const call of peer.setup.read.calls) if (!call.body.action && !answered.has(call)) { answered.add(call); reply(call); }
  }, 20);
  return () => clearInterval(timer);
}

pageTest.describe('repository import on a laptop', () => {
  pageTest.beforeEach(({}, info) => {
    pageTest.skip(info.project.name !== 'desktop', 'The repository and conversation are visible together on a laptop.');
  });

  pageTest('opening the Command center from Board waits for the file count and import leads', async ({ page, peer }) => {
    peer.setup.enabled = true;
    const calls = peer.setup.read.calls;
    const inventory = { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING };
    await open(page, peer, `/r/${repository.id}/board`, [], []);
    await expect.poll(() => calls.length).toBe(1);
    expect(calls[0]!.body.setupOnly).toBe(true);
    calls[0]!.reply({ directImport: true, inventory });
    await expect(await agentColumn(page, false)).toContainText('Nothing is imported yet');
    await page.getByRole('link', { name: 'Command center', ...exact }).click();
    await expect.poll(() => calls.length).toBe(2);
    expect(calls[1]!.body.setupOnly).toBe(false);
    await expect(page.getByText('Reading the repository', exact)).toBeVisible();
    const panel = page.locator('[data-start-import]');
    await expect(panel).toHaveCount(0);
    calls[1]!.reply({ directImport: true, inventory: { ...inventory, files: 42 }, importLeadHarnesses: ['claude'] });
    await expect(panel).toContainText('42 files');
    await expect(panel.getByLabel('Import lead', exact)).toHaveValue('claude');
    await expect(panel.getByRole('button', { name: 'Start importing', ...exact })).toBeEnabled();
  });

  pageTest('a failed full scan never reads as not imported, and the retry reads the checkout again', async ({ page, peer }) => {
    peer.setup.enabled = true;
    let failing = true;
    const head = 'a'.repeat(40);
    const stop = answerScans(peer, (call) => !call.body.setupOnly && failing
      ? call.refuse(new ConnectError('The scan stopped.', Code.Internal))
      : call.reply({ directImport: true, inventory: { head: call.body.setupOnly ? '0'.repeat(40) : head,
        branch: call.body.setupOnly ? 'old' : 'main', setupRead: RepositorySetupRead.MISSING } }));
    try {
      await open(page, peer, `/r/${repository.id}`, [], []);
      const column = await agentColumn(page, false);
      const panel = page.locator('[data-start-import]');
      await expect(panel.getByRole('alert')).toBeVisible();
      await expect(panel.locator('.si-title')).toContainText('is not known yet');
      await expect(panel.getByRole('button', { name: 'Start importing', ...exact })).toHaveCount(0);
      await expect(page.getByText('is not imported yet')).toHaveCount(0);
      await expect(column.getByText(/did not finish, so whether it is imported is not known/)).toBeVisible();
      const tabs = page.getByRole('navigation', { name: 'Repository views', ...exact });
      await tabs.getByRole('link', { name: 'Board', ...exact }).click();
      await expect(tabs.getByRole('link', { name: 'Board', ...exact })).toHaveAttribute('aria-current', 'page');
      await expect(column).toContainText('The scan of the checkout did not finish');
      await tabs.getByRole('link', { name: 'Command center', ...exact }).click();
      await expect(panel.getByRole('alert')).toBeVisible();
      expect(peer.setup.read.calls.filter(call => call.body.setupOnly)).toHaveLength(1);
      failing = false;
      await panel.getByRole('button', { name: 'Retry the scan', ...exact }).click();
      await expect(panel.locator('.si-title')).toContainText('is not imported yet');
      await expect(panel.getByRole('button', { name: 'Start importing', ...exact })).toBeEnabled();
      await expect(column.getByText(/Nothing is imported yet/)).toBeVisible();
      await expect(column).toContainText(head.slice(0, 7));
      await expect(panel).toContainText('Last commit ' + head.slice(0, 8));
      await expect(column).not.toContainText('0000000');
    } finally {
      stop();
    }
  });

  pageTest('Start importing sends the scanned checkout and delivery, and the Repository agent stays stopped', async ({ page, peer }) => {
    peer.setup.enabled = true;
    const head = 'b'.repeat(40);
    const inventory = { head, branch: 'main', importGithubRepository: 'acme/shop', setupRead: RepositorySetupRead.MISSING };
    let activeImportProjectId = '';
    const stop = answerScans(peer, (call) => call.reply({ directImport: true, inventory, activeImportProjectId }));
    try {
      await open(page, peer, `/r/${repository.id}`, [searchProject], [searchLead]);
      const column = await agentColumn(page, false);
      await column.getByRole('button', { name: 'Settings', ...exact }).click();
      const message = column.getByLabel('Message', exact);
      await message.fill('What does the checkout contain?');
      const panel = page.locator('[data-start-import]');
      await expect(panel.getByText('Delivers to main by pull request on GitHub (acme/shop)', exact)).toBeVisible();
      await panel.getByRole('button', { name: 'Start importing', ...exact }).click();
      await expect(panel.getByRole('button', { name: 'Starting the import', ...exact })).toBeDisabled();
      await expect(message).toBeDisabled();
      await expect(column.getByRole('button', { name: 'Send', ...exact })).toBeDisabled();
      await expect(column.getByLabel('Run on', exact)).toBeDisabled();
      await expect.poll(() => peer.setup.read.calls.filter((call) => call.body.action).length).toBe(1);
      const start = peer.setup.read.calls.find((call) => call.body.action)!;
      expect(start.body).toMatchObject({
        action: 'start_import', head, expectedBranch: 'main', expectedImportRepository: 'acme/shop', mergeLocalImport: false,
        checkout: { place: { case: 'folderId', value: mainFolder.id } },
      });
      activeImportProjectId = announceImport(peer);
      start.reply({ directImport: true, inventory, activeImportProjectId });
      await expect(page).toHaveURL(/#\/p\/import-shop\/center/);
      expect(peer.createProject.calls, 'The Repository agent is not started.').toHaveLength(0);
      await page.goBack();
      await expect(page.getByText('The import of Shop is running.')).toBeVisible();
      await expect(page.getByRole('link', { name: 'Open the import', ...exact })).toHaveAttribute('href', /#\/p\/import-shop\/center/);
      await expect(column.getByText(/Its import is running and is not finished/)).toBeVisible();
      await expect(message).toBeEnabled();
      await message.fill('Where are the tests?');
      await column.getByRole('button', { name: 'Send', ...exact }).click();
      await expect.poll(() => peer.createProject.calls.length).toBe(1);
    } finally {
      stop();
    }
  });

  pageTest('a successful restore updates the greeting and the Command center together', async ({ page, peer }) => {
    peer.setup.enabled = true;
    const head = 'c'.repeat(40);
    const inventory = { head, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Saved shop guide.' };
    let state = '';
    const stop = answerScans(peer, (call) => call.reply({ inventory, state, commit: state ? head : '' }));
    try {
      await open(page, peer, `/r/${repository.id}`, [searchProject], [searchLead]);
      const column = await agentColumn(page, false);
      const panel = page.locator('[data-start-import]');
      await expect(panel.locator('.si-title')).toContainText('has a saved setup');
      await expect(column.getByText(/A saved setup exists and is not restored/)).toBeVisible();
      await panel.getByRole('button', { name: 'Use saved setup', ...exact }).click();
      await expect.poll(() => peer.setup.read.calls.some((call) => call.body.action === 'restore')).toBe(true);
      const restore = peer.setup.read.calls.find((call) => call.body.action === 'restore')!;
      expect(restore.body).toMatchObject({ action: 'restore', head, expectedBranch: 'main', checkout: { place: { case: 'folderId', value: mainFolder.id } } });
      state = 'ready';
      restore.reply({ inventory, state, commit: head });
      await expect(column.getByText(/It is imported/)).toBeVisible();
      await expect(panel).toHaveCount(0);
      await expect(column.getByLabel('Message', exact)).toBeEnabled();
      expect(peer.createProject.calls).toHaveLength(0);
    } finally {
      stop();
    }
  });

  pageTest('changing the machine during a scan discards the old scan', async ({ page, peer }) => {
    peer.setup.enabled = true;
    const stale = 'e'.repeat(40);
    const fresh = 'f'.repeat(40);
    const held: Peer['setup']['read']['calls'] = [];
    const stop = answerScans(peer, (call) => {
      if (call.body.setupOnly) call.reply({ directImport: true, inventory: { head: stale, branch: 'old', setupRead: RepositorySetupRead.MISSING } });
      else if (call.body.checkout?.place.value === otherFolder.id) call.reply({ directImport: true, inventory: { head: fresh, branch: 'main', setupRead: RepositorySetupRead.MISSING } });
      else held.push(call);
    });
    try {
      await open(page, peer, `/r/${repository.id}`, [], []);
      const column = await agentColumn(page, false);
      const panel = page.locator('[data-start-import]');
      await expect.poll(() => held.length).toBe(1);
      await expect(page.getByText('Reading the repository', exact)).toBeVisible();
      await expect(column).toContainText('Studio is reading the checkout');
      await column.getByRole('button', { name: 'Settings', ...exact }).click();
      await column.getByLabel('Run on', exact).selectOption(other.id);
      await expect(panel.getByRole('button', { name: 'Start importing', ...exact })).toBeEnabled();
      for (const call of held) call.reply({ directImport: true, inventory: { head: stale, branch: 'main', setupRead: RepositorySetupRead.MISSING } });
      await panel.getByRole('button', { name: 'Start importing', ...exact }).click();
      await expect.poll(() => peer.setup.read.calls.some((call) => call.body.action)).toBe(true);
      const start = peer.setup.read.calls.find((call) => call.body.action)!;
      await expect(panel).toContainText('Last commit ' + fresh.slice(0, 8));
      await expect(column).toContainText(fresh.slice(0, 7));
      expect(start.body).toMatchObject({ expectedBranch: 'main', mergeLocalImport: false, expectedImportRepository: '' });
      expect(start.body.head, 'The request carries the scan of the machine that is shown.').toBe(fresh);
      expect(start.body.checkout).toMatchObject({ place: { case: 'folderId', value: otherFolder.id } });
      expect(peer.createProject.calls).toHaveLength(0);
    } finally {
      stop();
    }
  });

  pageTest('the greeting makes no import claim without the Files service', async ({ page, peer }) => {
    await open(page, peer, `/r/${repository.id}`, [], []);
    const column = await agentColumn(page, false);
    await expect(column).toContainText('The import state is unavailable');
    await expect(column).not.toContainText('Nothing is imported yet');
    await expect(page.locator('[data-start-import]')).toHaveCount(0);
    expect(peer.setup.read.calls).toHaveLength(0);
  });

  pageTest('finishing the saved setup in Settings refreshes the greeting and the center', async ({ page, peer }) => {
    peer.setup.enabled = true;
    const commit = 'd'.repeat(40);
    const inventory = { head: commit, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Shop guide.' };
    let state = 'committed';
    const stop = answerScans(peer, call => call.reply({ state, commit, inventory }));
    try {
      await open(page, peer, `/r/${repository.id}`, [], []);
      const column = await agentColumn(page, false);
      await expect(column).toContainText('waiting to be finished');
      await page.getByRole('link', { name: 'Review repository setup', ...exact }).click();
      const settings = page.getByRole('region', { name: 'Repository setup', ...exact });
      await settings.getByRole('button', { name: 'Finish locally without pushing', ...exact }).click();
      await expect.poll(() => peer.setup.read.calls.some(call => call.body.action === 'finish')).toBe(true);
      state = 'ready';
      peer.setup.read.calls.find(call => call.body.action === 'finish')!.reply({ state, commit, inventory });
      await expect(settings.getByText('Repository setup saved', exact)).toBeVisible();
      await expect(column).toContainText('It is imported');
      await page.getByRole('navigation', { name: 'Repository views', ...exact }).getByRole('link', { name: 'Command center', ...exact }).click();
      await expect(column).toContainText('It is imported');
      await expect(page.getByText(/waiting to be finished/)).toHaveCount(0);
      await expect(page.locator('[data-start-import]')).toHaveCount(0);
    } finally {
      stop();
    }
  });

  const localInventory = { head: '9'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING, localImportDelivery: true };

  pageTest('the Command center stays visible during the read after a turn and after a failed read', async ({ page, peer }) => {
    await page.emulateMedia({ colorScheme: 'dark' });
    peer.setup.enabled = true;
    await open(page, peer, `/r/${repository.id}`);
    const calls = peer.setup.read.calls;
    await expect.poll(() => calls.length).toBe(1);
    const ready = { state: 'ready', inventory: localInventory, summary: 'The shop.' };
    calls[0]!.reply(ready);
    await expect.poll(() => peer.baseBranch.calls.length).toBeGreaterThan(0);
    for (const call of peer.baseBranch.calls) call.reply({ commits: [], branchMissing: false });
    const projects = widget(page, 'Projects');
    await expect(projects.getByText('Search page', exact)).toBeVisible();
    const grid = await page.locator('.cc-grid').elementHandle();
    const watch = peer.agents.attempts.at(-1)!;
    watch.send({ change: { case: 'saved', value: { ...repoAgent, state: AgentState.WORKING } } });
    await expect(page.getByRole('img', { name: /working · Repository agent/ })).toBeVisible();
    await expect.poll(() => peer.thread.attempts.length).toBeGreaterThan(0);
    peer.thread.attempts.at(-1)!.send({ change: { case: 'all', value: { threadRevision: 1n, items: [
      { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.USER, content: { case: 'text', value: 'Which projects are waiting for a merge?' } },
      { number: 2n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT, content: { case: 'text', value: 'Search page and Cart totals are waiting for approval to merge into main.' } },
    ] } } });
    await expect(page.getByText(/waiting for approval to merge/)).toBeVisible();
    expect(calls).toHaveLength(1);
    watch.send({ change: { case: 'saved', value: repoAgent } });
    await expect.poll(() => calls.length).toBe(2);
    await expect(page.getByText('Reading the repository', exact)).toHaveCount(0);
    await expect(projects).toBeVisible();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    if (process.env.LGTM_SHOTS) await page.screenshot({ path: `${process.env.LGTM_SHOTS}/background-read.png`, animations: 'disabled' });
    calls[1]!.refuse(new ConnectError('Read interrupted.', Code.Internal));
    await expect(page.getByText(/Read interrupted/)).toBeVisible();
    await expect(projects).toBeVisible();
    await page.getByRole('button', { name: 'Retry the scan', ...exact }).click();
    await expect.poll(() => calls.length).toBe(3);
    expect(await grid.evaluate(element => element.isConnected)).toBe(true);
    calls[2]!.reply(ready);
    await expect(page.getByText(/Read interrupted/)).toHaveCount(0);
  });

  pageTest('an idle watch supersedes a busy scan and enables the fresh local merge', async ({ page, peer }) => {
    peer.setup.enabled = true;
    let head = localInventory.head;
    const stop = answerScans(peer, call => call.reply({ directImport: true, agentState: 'working', inventory: { ...localInventory, head } }));
    try {
      await open(page, peer, `/r/${repository.id}`, [repoProject], [{ ...repoAgent, state: AgentState.WORKING }]);
      const panel = page.locator('[data-start-import]');
      const start = panel.getByRole('button', { name: 'Start importing', ...exact });
      await expect(start).toBeDisabled();
      await expect(panel).toContainText('The Repository agent is working');
      head = '8'.repeat(40);
      peer.agents.attempts.at(-1)!.send({ change: { case: 'saved', value: repoAgent } });
      await expect(start).toBeEnabled();
      await expect(panel).toContainText('Last commit ' + head.slice(0, 8));
      await expect(panel).toContainText('Delivers to main by a local merge on Page machine');
      await start.click();
      await expect.poll(() => peer.setup.read.calls.some(call => call.body.action === 'start_import')).toBe(true);
      expect(peer.setup.read.calls.find(call => call.body.action)!.body).toMatchObject({
        head, expectedBranch: 'main', mergeLocalImport: true, expectedImportRepository: '',
      });
    } finally {
      stop();
    }
  });

  pageTest('an archived project releases both starts before the acknowledged agent arrives', async ({ page, peer }) => {
    peer.setup.enabled = true;
    const stop = answerScans(peer, call => call.reply({ directImport: true, inventory: localInventory }));
    try {
      await open(page, peer, `/r/${repository.id}`, [], []);
      const column = await agentColumn(page, false);
      const message = column.getByLabel('Message', exact);
      const start = page.getByRole('button', { name: 'Start importing', ...exact });
      await expect(start).toBeEnabled();
      await message.fill('Where are the tests?');
      await column.getByRole('button', { name: 'Send', ...exact }).click();
      await expect.poll(() => peer.createProject.calls.length).toBe(1);
      await expect(start).toBeDisabled();
      peer.createProject.calls[0]!.reply({ projectId: repoProject.id!, leadAgentId: repoAgent.id! });
      peer.projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects: [{ ...repoProject, archived: true }] } } });
      await expect(page.getByText(/could not confirm that the Repository agent is available/)).toBeVisible();
      await expect(start).toBeEnabled();
      await expect(message).toBeEnabled();
      await expect(column.getByRole('button', { name: 'Send', ...exact })).toBeEnabled();
    } finally {
      stop();
    }
  });

  pageTest('hiding the conversation keeps a pending first message exclusive until failure or watch handoff', async ({ page, peer }) => {
    peer.setup.enabled = true;
    const stop = answerScans(peer, call => call.reply({ directImport: true, inventory: localInventory }));
    try {
      await open(page, peer, `/r/${repository.id}`, [], []);
      const column = await agentColumn(page, false);
      const start = page.getByRole('button', { name: 'Start importing', ...exact });
      const hide = page.getByRole('button', { name: 'Hide the conversation with the repository agent', ...exact });
      const show = page.getByRole('button', { name: 'Show the conversation with the repository agent', ...exact });
      const message = column.getByLabel('Message', exact);
      await expect(start).toBeEnabled();
      for (const attempt of [0, 1]) {
        await message.fill('Where are the tests?');
        await column.getByRole('button', { name: 'Send', ...exact }).click();
        await expect.poll(() => peer.createProject.calls.length).toBe(attempt + 1);
        await hide.click();
        await expect(column).toHaveCount(0);
        await expect(start).toBeDisabled();
        await show.click();
        await expect(message).toBeDisabled();
        const call = peer.createProject.calls[attempt]!;
        if (!attempt) {
          call.refuse(new ConnectError('The machine went offline.', Code.FailedPrecondition));
          await expect(start).toBeEnabled();
          await expect(message).toBeEnabled();
        } else {
          call.reply({ projectId: repoProject.id!, leadAgentId: repoAgent.id! });
          peer.projects.attempts.at(-1)!.send({ change: { case: 'saved', value: repoProject } });
          await expect(start).toBeDisabled();
          await expect(message).toBeDisabled();
          peer.agents.attempts.at(-1)!.send({ change: { case: 'saved', value: repoAgent } });
          await expect(column.locator('.repo-first-message')).toHaveCount(0);
          await expect(start).toBeEnabled();
        }
      }
      expect(peer.setup.read.calls.filter(call => call.body.action)).toHaveLength(0);
    } finally {
      stop();
    }
  });
});
