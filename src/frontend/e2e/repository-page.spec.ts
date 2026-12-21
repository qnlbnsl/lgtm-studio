// Item s1-repo-W2 of stage 1: the repository page on a real server. The owner starts the repository agent on a folder
// and talks to it in the column beside the views. The command center lists the work projects, the merges that wait for
// the owner with "Approve" and "Decline", the checkouts and worktrees, the latest commits of the base branch, and the
// plan, whose open line opens New project. The tree shows the repository agent, Settings → Machines lists the worktree of
// every agent, and the tab Board opens the repository's board.
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, PermissionLevel, type AgentSchema } from '@lgtm/api/agents';
import { FileService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { ClientService, ClientState } from '@lgtm/api/clients';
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
const machine = { id: 'page-machine', name: 'Page machine', state: ClientState.ONLINE, agentLimit: 6, workspace: '/checkouts' };
const other = { id: 'other-machine', name: 'Other machine', state: ClientState.ONLINE, agentLimit: 6, workspace: '/work' };
const mainFolder = { id: 'folder-a', clientId: machine.id, resolvedPath: '/checkouts/shop' };
const otherFolder = { id: 'folder-b', clientId: other.id, resolvedPath: '/work/shop' };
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
  folderId: mainFolder.id, clientId: machine.id, leadAgentId: 'repo-agent',
};
const work = { repositoryId: repository.id!, folderId: mainFolder.id, clientId: machine.id, kind: ProjectKind.WORK, mergeTarget: 'main' };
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
  id, name: role === AgentRole.REPOSITORY_AGENT ? 'Repository agent' : 'Project lead', role, projectId: project.id!, clientId: machine.id,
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
        product: 'lgtm-studio', contract: 1, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, SignInService.typeName, ...(setup.enabled ? [FileService.typeName] : [])],
      }));
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [machine, other] } } };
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
      for (const endpoint of [projectWatch, agentWatch, createProject, approve, decline, baseBranch, sprints]) endpoint.register(router);
    },
  });
  return { setup, origin: server.origin, close: server.stop, projects: projectWatch, agents: agentWatch, createProject, approve, decline, baseBranch, sprints };
}

type Peer = Awaited<ReturnType<typeof servePeer>>;
const pageTest = test.extend<{ repositories: RepositoryRecord[]; peer: Peer & { websiteOrigin: string } }>({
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
async function open(page: Page, peer: Peer & { websiteOrigin: string }, path: string, projectList: ProjectRecord[] = projects, agentList: AgentRecord[] = agents) {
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

pageTest('recovering a setup never starts a survey or spends an agent turn', async ({ page, peer }, info) => {
  peer.setup.enabled = true;
  const calls = peer.setup.read.calls;
  const head = 'a'.repeat(40);
  const inventory = { head, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Saved shop guide.' };
  await open(page, peer, `/r/${repository.id}`, [], []);
  const column = await agentColumn(page, info.project.name === 'phone');
  await expect.poll(() => calls.length).toBe(1);
  expect(calls[0]!.body.setupOnly).toBe(true);
  calls[0]!.reply({ inventory: { head, setupRead: RepositorySetupRead.UNREADABLE, invalid: true } });
  await expect(column.getByRole('alert')).toContainText('could not read');
  await expect(column.getByLabel('First message', exact)).toHaveCount(0);
  await column.getByRole('button', { name: 'Retry scan' }).click();
  await expect.poll(() => calls.length).toBe(2);
  calls[1]!.reply({ inventory });
  await column.getByRole('button', { name: 'Use saved setup' }).click();
  await expect.poll(() => calls.length).toBe(3);
  expect(calls[2]!.body).toMatchObject({ action: 'restore', head, expectedBranch: 'main' });
  calls[2]!.reply({ inventory, state: 'ready', commit: head });
  await expect.poll(() => calls.length).toBe(4);
  calls[3]!.reply({ inventory, state: 'ready', commit: head });
  const first = column.getByLabel('Message', exact);
  await expect(first).toHaveValue('');
  const start = column.getByRole('button', { name: 'Send', ...exact });
  await expect(start).toBeDisabled();
  expect(peer.createProject.calls).toHaveLength(0);
  await first.fill('Where is the shopping cart?');
  await start.click();
  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  expect(peer.createProject.calls[0]!.body).toMatchObject({ goal: 'Where is the shopping cart?' });
  peer.createProject.calls[0]!.reply({ projectId: repoProject.id!, leadAgentId: repoAgent.id! });
  expect(calls.map(c => c.body.action)).toEqual(['', '', 'restore', '']);
});

pageTest('switching machines discards an import invitation while the new check runs', async ({ page, peer }, info) => {
  peer.setup.enabled = true;
  const calls = peer.setup.read.calls;
  await open(page, peer, `/r/${repository.id}`, [], []);
  const column = await agentColumn(page, info.project.name === 'phone');
  await expect.poll(() => calls.length).toBe(1);
  expect(calls[0]!.body).toMatchObject({ setupOnly: true, checkout: { place: { case: 'folderId', value: mainFolder.id } } });
  calls[0]!.reply({ directImport: true, inventory: {
    head: 'a'.repeat(40), branch: 'main', partial: true, isolatedSetup: true, setupRead: RepositorySetupRead.MISSING,
  } });
  const start = column.getByRole('button', { name: 'Start import', ...exact });
  await expect(start).toBeEnabled();
  await expect(column.getByLabel('First message', exact)).toBeHidden();
  await column.getByRole('button', { name: 'Choose the import lead', ...exact }).click();
  const resetLead = column.getByRole('button', { name: 'Use the default lead', ...exact });
  await expect(resetLead).toHaveAttribute('aria-pressed', 'true');
  await column.getByLabel('Run on', exact).selectOption(other.id);
  await expect.poll(() => calls.length).toBe(2);
  expect(calls[1]!.body).toMatchObject({ setupOnly: true, checkout: { place: { case: 'folderId', value: otherFolder.id } } });
  await expect(column.getByText('Checking checkout…', exact)).toBeVisible();
  await expect(start).toHaveCount(0);
  await expect(resetLead).toHaveCount(0);
  calls[1]!.reply({ directImport: true, activeImportProjectId: 'existing' });
  await expect(column.getByRole('link', { name: 'View active import' })).toHaveCount(0);
  await expect(column.getByText('Stopped', exact)).toBeVisible();
  await expect(column.getByText('No messages', exact)).toBeVisible();
  await expect(column.getByLabel('Run on', exact)).toBeHidden();
  const settings = column.getByRole('button', { name: 'Settings', ...exact });
  await settings.click();
  await expect(column.getByLabel('Run on', exact)).toHaveValue(other.id);
  await settings.click();
  const message = column.getByRole('textbox', { name: 'Message', ...exact });
  const send = column.getByRole('button', { name: 'Send', ...exact });
  await expect(message).toHaveValue('');
  await expect(send).toBeDisabled();
  await message.fill('What changed?');
  await message.press('Shift+Enter');
  await expect(message).toHaveValue('What changed?\n');
  expect(peer.createProject.calls).toHaveLength(0);
  await message.fill('What changed?');
  await message.press('Enter');
  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  await expect(send).toBeDisabled();
  const chat = peer.createProject.calls[0]!;
  expect(chat.body).toMatchObject({
    kind: ProjectKind.REPOSITORY, repositoryId: repository.id, clientId: other.id,
    goal: 'What changed?',
  });
  chat.reply({ projectId: repoProject.id!, leadAgentId: repoAgent.id! });
  expect(calls.map(call => call.body.action)).toEqual(['', '']);
  expect(new URL(page.url()).hash).toBe(`#/r/${repository.id}`);
});

pageTest('the owner starts the repository agent on a folder, and its column and its row in the tree follow', async ({ page, peer }, info) => {
  const phone = info.project.name === 'phone';
  await open(page, peer, `/r/${repository.id}`, [], []);
  const column = await agentColumn(page, phone);
  await expect(column.getByRole('heading', { name: 'Repository agent', ...exact })).toBeVisible();
  const start = column.getByRole('button', { name: 'Start repository agent', ...exact });
  const subscription = column.getByLabel('Subscription', exact);
  const model = column.getByLabel('Model', exact);
  await expect(subscription).toHaveValue(pageClaude.signIn.id);
  await expect(model.getByRole('option', { name: 'Sonnet', ...exact })).toHaveCount(1);
  const first = column.getByLabel('First message', exact);
  await expect(first).toHaveValue(/^Survey this repository/);
  for (const term of ['.lgtm/', 'set_read_up', 'Figma', 'OpenPencil', 'sample data', 'Do not install', 'import_deliverables', 'ask_owner', 'No UI', 'Include design or UI', 'wait for my answer']) {
    expect(await first.inputValue()).toContain(term);
  }
  await expect(start).toBeEnabled();
  await column.getByLabel('First message', exact).fill('   ');
  await expect(start, 'The agent needs a first message.').toBeDisabled();

  await column.getByLabel('First message', exact).fill('Read the repository and tell me how it is tested.');
  await column.getByLabel('Run on', exact).selectOption(other.id);
  await expect(subscription).toHaveValue(otherClaude.signIn.id);
  await expect(model.getByRole('option', { name: 'Sonnet', ...exact })).toHaveCount(0);
  await model.selectOption('opus');
  await column.getByLabel('Effort', exact).selectOption('low');
  await start.click();
  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  const call = peer.createProject.calls[0]!;
  expect(call.body).toMatchObject({
    kind: ProjectKind.REPOSITORY, repositoryId: repository.id, clientId: other.id, harness: 'claude', signInId: otherClaude.signIn.id,
    goal: 'Read the repository and tell me how it is tested.', modelId: 'opus', effortId: 'low', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW,
  });
  expect(call.requestKey, 'The start carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  call.reply({ projectId: repoProject.id!, leadAgentId: repoAgent.id! });
  const startedProject = { ...repoProject, clientId: other.id, folderId: otherFolder.id };
  peer.projects.attempts.at(-1)!.send({ change: { case: 'saved', value: startedProject } });
  peer.agents.attempts.at(-1)!.send({ change: { case: 'saved', value: {
    ...repoAgent, clientId: other.id, signInId: otherClaude.signIn.id, state: AgentState.WORKING,
  } } });

  await expect(column.getByLabel('First message', exact), 'The start form leaves once the agent exists.').toHaveCount(0);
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
  await column.getByLabel('First message', exact).fill('Read the repository.');
  await expect(column.getByLabel('Subscription', exact)).toHaveValue(pageClaude.signIn.id);
  await column.getByRole('button', { name: 'Start repository agent', ...exact }).click();
  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  peer.createProject.calls[0]!.refuse(new ConnectError('A lead already holds this folder.', Code.AlreadyExists));
  await expect(column.getByText('A lead already holds this folder.', exact)).toBeVisible();
  await expect(column.getByLabel('First message', exact)).toHaveValue('Read the repository.');
});

// m1 of the second conformance review of repositories in full: a set-up stores the clone's folder and keeps the reason
// "agent refused" when the repository agent cannot start, so the page shows the agent's start with that reason.
pageTest.describe('a set-up whose repository agent was refused', () => {
  pageTest.use({
    repositories: [{
      ...repository, folders: [mainFolder], tracked: true, cloneLink: 'git@github.com:acme/shop.git',
      setup: { clientId: machine.id, state: RepositorySetupState.FAILED, failure: CloneFailureReason.AGENT_REFUSED, startedAt: started },
    }],
  });
  pageTest('shows its reason above the start of the repository agent', async ({ page, peer }, info) => {
    await open(page, peer, `/r/${repository.id}`, [], []);
    const column = await agentColumn(page, info.project.name === 'phone');
    await expect(column.getByText('The clone on Page machine is stored, but the repository agent could not start on it.', exact)).toBeVisible();
    await expect(column.getByLabel('First message', exact), 'The agent starts on the stored folder.').toBeVisible();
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

pageTest('skip creates basic setup and later starts the project without a repository session', async ({ page, peer }, info) => {
  peer.setup.enabled = true;
  const calls = peer.setup.read.calls;
  const head = 'd'.repeat(40);
  const inventory = { head, branch: 'main', isolatedSetup: true, importGithubRepository: 'acme/shop', setupRead: RepositorySetupRead.MISSING };
  await open(page, peer, `/r/${repository.id}`, [], []);
  const column = await agentColumn(page, info.project.name === 'phone');
  await expect.poll(() => calls.length).toBe(1);
  calls[0]!.reply({ directImport: true, inventory });
  await expect(column.getByLabel('First message', exact)).toHaveCount(0);
  await expect(column.getByText(/Pushes the full import to acme\/shop on GitHub/)).toBeVisible();
  await column.getByRole('button', { name: 'Skip for now' }).click();
  await expect.poll(() => calls.length).toBe(2);
  expect(calls[1]!.body).toMatchObject({ action: 'skip_import', head, expectedBranch: 'main', basicDestination: 'acme/shop' });
  expect(calls[1]!.body.expectedImportRepository).toBeFalsy();
  const saved = { directImport: true, inventory, basicPublication: 'published', basicDestination: 'acme/shop',
    basicRemote: 'c'.repeat(40), basicBase: head, basicBranch: 'main', state: 'ready', commit: 'b'.repeat(40) };
  calls[1]!.reply(saved);
  await expect.poll(() => calls.length).toBe(3);
  calls[2]!.reply(saved);
  await expect(column.getByRole('button', { name: 'Merge for me' })).toBeVisible();
  await expect(column.getByRole('link', { name: 'View changes' })).toHaveAttribute('href', 'https://github.com/acme/shop/compare/' + head + '...' + saved.basicRemote);
  await column.getByRole('button', { name: 'I’ll merge it' }).click();
  await expect.poll(() => calls.length).toBe(4);
  expect(calls[3]!.body).toMatchObject({ action: 'own_basic_merge', expectedBasicCommit: saved.commit, expectedBasicRemote: saved.basicRemote, basicDestination: 'acme/shop' });
  const manual = { ...saved, basicPublication: 'manual' };
  calls[3]!.reply(manual);
  await expect.poll(() => calls.length).toBe(5);
  calls[4]!.reply(manual);
  await expect(column.getByText('You’re handling the merge.')).toBeVisible();
  await expect(column.getByLabel('First message', exact)).toHaveValue('');
  await column.getByRole('button', { name: 'Start import', ...exact }).click();
  await expect.poll(() => calls.length).toBe(6);
  expect(calls[5]!.body).toMatchObject({ action: 'start_import', head, expectedBranch: 'main', expectedBasicCommit: saved.commit, expectedImportRepository: 'acme/shop' });
  expect(calls[5]!.body.importLead).toBeUndefined();
  calls[5]!.reply({ directImport: true, inventory, activeImportProjectId: announceImport(peer) });
  await expect(page).toHaveURL(/import-shop\/center$/);
  expect(peer.createProject.calls).toHaveLength(0);
});

pageTest('a skipped import can start from the repository conversation after checking the destination', async ({ page, peer }, info) => {
  peer.setup.enabled = true;
  const calls = peer.setup.read.calls;
  const head = 'd'.repeat(40);
  const saved = { directImport: true, state: 'ready', commit: 'b'.repeat(40), basicBase: head, basicBranch: 'main',
    inventory: { head, branch: 'main', isolatedSetup: true, importGithubRepository: 'acme/shop', setupRead: RepositorySetupRead.MISSING } };
  await open(page, peer, `/r/${repository.id}`);
  const column = await agentColumn(page, info.project.name === 'phone');
  await expect.poll(() => calls.some(c => c.body.setupOnly)).toBe(true);
  for (const call of calls) call.reply(saved);
  const link = column.getByRole('link', { name: 'Start import', ...exact });
  await expect(link).toBeVisible();
  const before = calls.length;
  await link.click();
  await expect(page).toHaveURL(/settings\/import/);
  await expect.poll(() => calls.slice(before).some(c => !c.body.setupOnly)).toBe(true);
  for (const call of calls.slice(before)) call.reply(saved);
  const setup = page.getByRole('region', { name: 'Repository setup', ...exact });
  await expect(setup.getByText(/push the full import to acme\/shop/)).toBeVisible();
  expect(calls.filter(c => c.body.action)).toHaveLength(0);
  await setup.getByRole('button', { name: 'Start import', ...exact }).click();
  await expect.poll(() => calls.filter(c => c.body.action).length).toBe(1);
  const start = calls.find(c => c.body.action)!;
  expect(start.body).toMatchObject({ action: 'start_import', head, expectedBranch: 'main', expectedBasicCommit: saved.commit,
    expectedImportRepository: 'acme/shop', checkout: { place: { case: 'folderId', value: mainFolder.id } } });
  start.reply({ ...saved, activeImportProjectId: announceImport(peer) });
  await expect(page).toHaveURL(/import-shop\/center$/);
  expect(peer.createProject.calls).toHaveLength(0);
});
