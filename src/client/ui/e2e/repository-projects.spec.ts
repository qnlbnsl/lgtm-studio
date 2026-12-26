// Item s1-repo-W1 of stage 1: projects in worktrees on the website. New project sends the merge target and names the
// project's branch, All projects lists active, archived and waiting projects with their activity, "Archive" archives a
// finished project, and the Code dialog shows the branch, the worktree and the machine and changes the merge target.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, type AgentSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectMergeState, ProjectService, type ProjectSchema } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInService } from '@lgtm/api/signins';
import { DefinitionKind, DefinitionScope, DefinitionState, WorkflowService } from '@lgtm/api/workflows';
import { expect, type Page } from '@playwright/test';
import { verifiedClaude } from './fixtures/verified-claude';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type ProjectRecord = MessageInitShape<typeof ProjectSchema>;
type AgentRecord = MessageInitShape<typeof AgentSchema>;
const exact = { exact: true };
const machine = { id: 'worktree-machine', name: 'Worktree machine', state: RunnerState.ONLINE, agentLimit: 4, workspace: '/checkouts' };
const folder = { id: 'worktree-folder', runnerId: machine.id, resolvedPath: '/checkouts/shop' };
const repository = { id: 'worktree-repository', name: 'Shop', mainBranch: 'main', folders: [folder] };
const base = { repositoryId: repository.id, folderId: folder.id, runnerId: machine.id, kind: ProjectKind.WORK, mergeTarget: 'main' };
const waiting: ProjectRecord = {
  ...base, id: 'waiting-project', name: 'Search page', goal: 'Add a search page.', leadAgentId: 'waiting-lead',
  branch: 'lgtm/search-page-a1b2c3',
  merge: { state: ProjectMergeState.WAITING_FOR_OWNER, target: 'main', requestedAt: timestampFromMs(Date.UTC(2026, 11, 1, 9)) },
};
const finished: ProjectRecord = {
  ...base, id: 'finished-project', name: 'Checkout fix', goal: 'Fix the checkout.', leadAgentId: 'finished-lead',
  branch: 'lgtm/checkout-fix-d4e5f6',
};
const archived: ProjectRecord = {
  ...base, id: 'archived-project', name: 'Old docs', goal: 'Rewrite the docs.', leadAgentId: 'archived-lead',
  branch: 'lgtm/old-docs-0a0b0c', archived: true,
};
const lead = (project: ProjectRecord, state: AgentState, more: Partial<AgentRecord> = {}): AgentRecord => ({
  id: project.leadAgentId!, name: 'Project lead', role: AgentRole.PROJECT_LEAD, projectId: project.id!, runnerId: machine.id,
  harness: 'claude', state, threadRevision: 1n, startedAt: timestampFromMs(Date.UTC(2026, 11, 1, 8)), ...more,
});
const worktree = '/checkouts/worktrees/waiting-lead';
const agents = [
  lead(waiting, AgentState.IDLE, { branch: waiting.branch!, worktreePath: worktree, lastOutputAt: timestampFromMs(Date.now() - 5 * 60_000) }),
  lead(finished, AgentState.STOPPED),
  lead(archived, AgentState.STOPPED),
];
const claude = verifiedClaude(machine.id, 'Worktree Claude', { cut: true });

const workflows = [['build-loop', 'Build loop'], ['one-writer', 'One writer']].map(([id, name]) => ({
  ref: { kind: DefinitionKind.WORKFLOW, scope: DefinitionScope.SHIPPED, id: id! }, name: name!, state: DefinitionState.APPROVED,
}));

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function servePeer(pageOrigin: string) {
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agentWatch = controlledAgentWatch(AgentService.method.watchAgents);
  const archive = controlledAgentUnary(ProjectService.method.archiveProject);
  const updateProject = controlledAgentUnary(ProjectService.method.updateProject);
  const createProject = controlledAgentUnary(ProjectService.method.createProject);
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName, WorkflowService.typeName],
      }));
      router.rpc(WorkflowService.method.listDefinitions, () => ({ entries: workflows }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [claude.choice] } } };
        await untilAborted(signal);
      });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [claude.signIn] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.listSessionBackups, () => ({ backups: [] }));
      for (const endpoint of [projects, agentWatch, archive, updateProject, createProject]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, projects, agents: agentWatch, archive, updateProject, createProject };
}

type Peer = Awaited<ReturnType<typeof servePeer>>;
const projectsTest = test.extend<{ peer: Peer & { websiteOrigin: string } }>({
  peer: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const peer = await servePeer(web.origin);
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
projectsTest.use({ ignoreHTTPSErrors: true });

/** Opens a page of the website and sends the first snapshots of the projects and the agents. */
async function open(page: Page, peer: Peer, path: string, projects: ProjectRecord[], records: AgentRecord[] = agents) {
  await page.goto(`${peer.websiteOrigin}/#${path}`);
  await expect.poll(() => peer.projects.attempts.length).toBeGreaterThan(0);
  await expect.poll(() => peer.agents.attempts.length).toBeGreaterThan(0);
  peer.projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects } } });
  peer.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: records } } });
}
const saveProject = (peer: Peer, project: ProjectRecord) => peer.projects.attempts.at(-1)!.send({ change: { case: 'saved', value: project } });
const table = (page: Page) => page.locator('[data-main] table');
const row = (page: Page, name: string) => table(page).locator('tbody tr').filter({ has: page.getByRole('link', { name, ...exact }) });

projectsTest('All projects lists active projects, archives a finished one, and keeps archived projects under their filter', async ({ page, peer }, testInfo) => {
  await open(page, peer, '/projects', [waiting, finished, archived]);
  await expect(row(page, 'Search page')).toBeVisible();
  await expect(row(page, 'Checkout fix')).toBeVisible();
  await expect(row(page, 'Old docs'), 'An archived project is listed only under its filter.').toHaveCount(0);

  const searchRow = row(page, 'Search page');
  await expect(searchRow.getByText('Merge waiting', exact)).toBeVisible();
  await expect(searchRow.getByText(/Idle · last output 5 min ago/)).toBeVisible();
  await expect(searchRow.getByRole('button', { name: 'Archive Search page', ...exact }), 'A project with a living lead cannot be archived.').toHaveCount(0);
  await expect(page.getByRole('button', { name: /^Open requests/ }).locator('.seg-n')).toHaveText('1');

  await page.getByRole('button', { name: /^Archived/ }).click();
  await expect(row(page, 'Old docs')).toBeVisible();
  await expect(row(page, 'Search page')).toHaveCount(0);
  await expect(row(page, 'Old docs').getByRole('button', { name: /Restore/ }), 'Restoring an archived project waits for the owner.').toHaveCount(0);
  await page.getByRole('button', { name: /^All/ }).click();

  if (testInfo.project.name === 'desktop') {
    await page.getByRole('button', { name: 'Expand Shop', ...exact }).click();
    await expect(page.locator('.tree-row.project').getByText('Checkout fix', exact)).toBeVisible();
    await expect(page.locator('.tree-row.project').getByText('Old docs', exact)).toHaveCount(0);
  }

  await row(page, 'Checkout fix').getByRole('button', { name: 'Archive Checkout fix', ...exact }).click();
  const confirm = page.getByRole('dialog');
  await confirm.getByRole('button', { name: 'Archive project', ...exact }).click();
  await expect.poll(() => peer.archive.calls.length).toBe(1);
  const call = peer.archive.calls[0]!;
  expect(call.body.projectId).toBe(finished.id);
  expect(call.requestKey, 'An archive carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  call.reply({ project: { ...finished, archived: true } });
  saveProject(peer, { ...finished, archived: true });
  await expect(confirm).toHaveCount(0);
  await expect(row(page, 'Checkout fix')).toHaveCount(0);
  if (testInfo.project.name === 'desktop') {
    await expect(page.locator('.tree-row.project').getByText('Checkout fix', exact), 'An archived project leaves the tree.').toHaveCount(0);
  }
  await page.getByRole('button', { name: /^Archived/ }).click();
  await expect(row(page, 'Checkout fix')).toBeVisible();
});

projectsTest('All projects says that an errored lead errored (issue 1991)', async ({ page, peer }) => {
  await open(page, peer, '/projects', [finished], [lead(finished, AgentState.FAILED)]);
  const checkoutRow = row(page, 'Checkout fix');
  await expect(checkoutRow.getByText('Errored', exact)).toBeVisible();
  await expect(checkoutRow.getByText('Failed', exact)).toHaveCount(0);
});

projectsTest('a refused archive keeps the project and shows the server sentence', async ({ page, peer }) => {
  await open(page, peer, '/projects', [finished]);
  await row(page, 'Checkout fix').getByRole('button', { name: 'Archive Checkout fix', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Archive project', ...exact }).click();
  await expect.poll(() => peer.archive.calls.length).toBe(1);
  peer.archive.calls[0]!.refuse(new ConnectError('An agent of the project has not stopped.', Code.FailedPrecondition));
  await expect(page.getByText('An agent of the project has not stopped.', exact)).toBeVisible();
  await expect(row(page, 'Checkout fix')).toBeVisible();
});

projectsTest('the Code dialog shows the branch, the worktree and the machine, and changes the merge target', async ({ page, peer }) => {
  await open(page, peer, '/projects', [waiting]);
  await row(page, 'Search page').getByRole('button', { name: 'Code of Search page', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Code of Search page' });
  await expect(dialog.getByText(waiting.branch!, exact)).toBeVisible();
  await expect(dialog.getByText(worktree, exact)).toBeVisible();
  await expect(dialog.getByText(machine.name, exact)).toBeVisible();
  const target = dialog.getByLabel('Merge into', exact);
  await expect(target).toHaveValue('main');

  await target.fill('release/next');
  await dialog.getByRole('button', { name: 'Save', ...exact }).click();
  await expect.poll(() => peer.updateProject.calls.length).toBe(1);
  const call = peer.updateProject.calls[0]!;
  expect(call.body).toMatchObject({ projectId: waiting.id, mergeTarget: 'release/next' });
  expect(call.requestKey).toMatch(/^[0-9a-f]{32}$/);
  call.reply({ project: { ...waiting, mergeTarget: 'release/next' } });
  saveProject(peer, { ...waiting, mergeTarget: 'release/next' });
  await expect(page.getByText('Merge target saved.', exact)).toBeVisible();
  await expect(target).toHaveValue('release/next');
});

projectsTest('New project sends the merge target and names the branch of the new project', async ({ page, peer }) => {
  await open(page, peer, '/projects', [], []);
  await page.getByRole('button', { name: 'New project', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project' });
  await dialog.getByLabel('Goal', exact).fill('Ship the wishlist.');
  const target = dialog.getByLabel('Merge into', exact);
  await expect(target).toHaveAttribute('placeholder', 'main');
  await target.fill('release/next');
  await expect(dialog.getByRole('button', { name: `${claude.signIn.name} (Account)`, ...exact })).toBeVisible();
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();

  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  const call = peer.createProject.calls[0]!;
  expect(call.body).toMatchObject({
    runnerId: machine.id, repositoryId: repository.id, goal: 'Ship the wishlist.', mergeTarget: 'release/next', signInId: claude.signIn.id,
  });
  const project: ProjectRecord = {
    ...base, id: 'wishlist-project', name: 'Ship the wishlist', goal: 'Ship the wishlist.', leadAgentId: 'wishlist-lead',
    branch: 'lgtm/ship-the-wishlist-9f8e7d', mergeTarget: 'release/next',
  };
  call.reply({ projectId: project.id!, leadAgentId: project.leadAgentId! });
  saveProject(peer, project);
  peer.agents.attempts.at(-1)!.send({ change: { case: 'saved', value: lead(project, AgentState.STARTING) } });
  await expect(page).toHaveURL(new RegExp(`#/p/${project.id}/end-result$`));
  await expect(page.getByText('The project works on the branch lgtm/ship-the-wishlist-9f8e7d.', exact)).toBeVisible();
});

projectsTest('New project leaves the merge target out when the field is empty', async ({ page, peer }) => {
  await open(page, peer, '/projects', [], []);
  await page.getByRole('button', { name: 'New project', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project' });
  await dialog.getByLabel('Goal', exact).fill('Ship the wishlist.');
  await expect(dialog.getByRole('button', { name: `${claude.signIn.name} (Account)`, ...exact })).toBeVisible();
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  expect(peer.createProject.calls[0]!.body.signInId).toBe(claude.signIn.id);
  expect(peer.createProject.calls[0]!.body.mergeTarget, 'An empty field means the main branch.').toBeUndefined();
});

projectsTest('New project shows why the first step cannot begin, and who can change it', async ({ page, peer }) => {
  await open(page, peer, '/projects', [], []);
  await page.getByRole('button', { name: 'New project', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project' });
  await dialog.getByLabel('Goal', exact).fill('Write a report.');
  await expect(dialog.getByRole('button', { name: `${claude.signIn.name} (Account)`, ...exact })).toBeVisible();
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  const sentence = 'The step Read the map cannot begin: the profile Map reader needs map_find for project, and a project without a repository has no architecture map. The owner can start the project with a repository, or choose another workflow.';
  peer.createProject.calls[0]!.refuse(new ConnectError(sentence, Code.FailedPrecondition));
  await expect(dialog.getByText(sentence, exact)).toBeVisible();
  await expect(dialog.getByText('The server refused the request.', exact)).toHaveCount(0);
  const inside = await dialog.evaluate((element) => element.scrollWidth <= element.clientWidth);
  expect(inside, 'The sentence stays inside the dialog.').toBe(true);
});

projectsTest('New project without a repository asks for one writer and names no repository', async ({ page, peer }) => {
  await open(page, peer, '/projects', [], []);
  await page.getByRole('button', { name: 'New project', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project' });
  await dialog.getByLabel('Goal', exact).fill('Write a report.');
  const workflow = dialog.getByLabel('Workflow', exact);
  await expect(workflow).toHaveValue('build-loop');
  await dialog.getByLabel('Repository', exact).selectOption({ label: 'No repository' });
  await expect(workflow).toHaveValue('one-writer');
  await expect(dialog.getByLabel('Merge into', exact)).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: `${claude.signIn.name} (Account)`, ...exact })).toBeVisible();
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();

  await expect.poll(() => peer.createProject.calls.length).toBe(1);
  const call = peer.createProject.calls[0]!;
  expect(call.body).toMatchObject({ runnerId: machine.id, withoutRepository: true, workflowId: 'one-writer', goal: 'Write a report.' });
  expect(call.body.repositoryId, 'A project without a repository names none.').toBe('');
  const project: ProjectRecord = {
    ...base, id: 'report-project', repositoryId: '', folderId: '', mergeTarget: '', name: 'Write a report', goal: 'Write a report.',
    leadAgentId: 'report-lead', withoutRepository: true, workflowId: 'one-writer',
  };
  call.reply({ projectId: project.id!, leadAgentId: project.leadAgentId! });
  saveProject(peer, project);
  peer.agents.attempts.at(-1)!.send({ change: { case: 'saved', value: lead(project, AgentState.STARTING) } });
  await expect(dialog).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp(`#/p/${project.id}`));
  await expect(page.getByText('Write a report', exact).first()).toBeVisible();
});
