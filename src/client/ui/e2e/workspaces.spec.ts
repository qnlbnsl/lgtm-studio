// Workspaces: the owner's groups of repositories in Settings, and New project from one of them.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentService } from '@lgtm/api/agents';
import { ProjectService, type CreateProjectRequest } from '@lgtm/api/projects';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { SessionService } from '@lgtm/api/session';
import { SignInMachineState, SignInService } from '@lgtm/api/signins';
import { WorkspaceService, type DeleteWorkspaceRequest, type SaveWorkspaceRequest } from '@lgtm/api/workspaces';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'ws-machine', name: 'Build machine', state: RunnerState.ONLINE, agentLimit: 4, workspace: '/fixture' };
const repositories = ['Site', 'Service', 'Notes'].map((name) => {
  const id = 'ws-' + name.toLowerCase();
  return { id, name, mainBranch: 'main', folders: [{ id: id + '-folder', runnerId: machine.id, resolvedPath: '/fixture/' + id }] };
});
const signIn = '11111111-1111-4111-8111-111111111111';
const choice = {
  id: machine.id + '-claude', runnerId: machine.id, harness: 'claude', signInId: signIn,
  result: { case: 'description' as const, value: { signedIn: true, cut: true, models: [], defaultModelEfforts: [] } },
};
const shop = { id: 'ws-shop', name: 'Shop', repositoryIds: ['ws-service', 'ws-notes'], instructions: 'One contract.', revision: 3n };

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string, offered: boolean) {
  const workspaces = controlledAgentWatch(WorkspaceService.method.watchWorkspaces);
  const saves: { body: SaveWorkspaceRequest; key: string | null }[] = [];
  const deletes: DeleteWorkspaceRequest[] = [];
  const created: CreateProjectRequest[] = [];
  const refusals: ConnectError[] = [];
  const once = <T>(value: T) => async function* (_: unknown, { signal }: { signal: AbortSignal }) { yield value; await untilAborted(signal); };
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName, ...(offered ? [WorkspaceService.typeName] : [])],
      }));
      router.rpc(SignInService.method.watchSignIns, once({ change: { case: 'all' as const, value: { signIns: [{
        id: signIn, harness: 'claude', name: 'Personal', enabled: true, hasToken: true,
        machines: [{ runnerId: machine.id, state: SignInMachineState.WORKS, preferred: true }],
      }] } } }));
      router.rpc(RunnerService.method.watchRunners, once({ change: { case: 'all' as const, value: { runners: [machine] } } }));
      router.rpc(ProjectService.method.watchRepositories, once({ change: { case: 'all' as const, value: { repositories } } }));
      router.rpc(ProjectService.method.watchProjects, once({ change: { case: 'all' as const, value: { projects: [] } } }));
      router.rpc(AgentService.method.watchAgents, once({ change: { case: 'all' as const, value: { agents: [] } } }));
      router.rpc(AgentService.method.watchHarnessChoices, once({ change: { case: 'all' as const, value: { choices: [choice] } } }));
      router.rpc(ProjectService.method.createProject, (body) => { created.push(body); throw new ConnectError('The repository has no usable folder on this machine.', Code.FailedPrecondition); });
      workspaces.register(router);
      router.rpc(WorkspaceService.method.saveWorkspace, (body, { requestHeader }) => {
        saves.push({ body, key: requestHeader.get('Lgtm-Request-Key') });
        const refusal = refusals.shift();
        if (refusal) throw refusal;
        return { workspace: { ...body, id: body.workspaceId || 'ws-new', revision: body.baseRevision + 1n } };
      });
      router.rpc(WorkspaceService.method.deleteWorkspace, (body) => { deletes.push(body); return {}; });
    },
  });
  return { origin: server.origin, close: server.stop, workspaces, saves, deletes, created, refusals };
}
type Peer = Awaited<ReturnType<typeof peer>>;

const site = test.extend<{ offered: boolean; rig: Peer & { web: string } }>({
  offered: [true, { option: true }],
  rig: async ({ page, website, offered }, use) => {
    const web = await serveWebsite(website);
    const server = await peer(web.origin, offered);
    try {
      const allowed = new Set([web.origin, server.origin]);
      await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await use({ ...server, web: web.origin });
    } finally {
      await server.close();
      await web.stop();
    }
  },
});
site.use({ ignoreHTTPSErrors: true });

const send = async (rig: Peer, workspaces: (typeof shop)[]) => {
  await expect.poll(() => rig.workspaces.attempts.length).toBeGreaterThan(0);
  rig.workspaces.attempts.at(-1)!.send({ change: { case: 'all', value: { workspaces } } });
};
const newProject = (page: Page) => page.getByRole('dialog', { name: 'New project', ...exact });

site('the owner makes, changes and deletes a workspace', async ({ page, rig }) => {
  await page.goto(`${rig.web}/#/settings?section=workspaces`);
  await send(rig, []);
  await expect(page.getByText('No workspaces', exact)).toBeVisible();
  await page.getByRole('button', { name: 'New workspace', ...exact }).click();
  const make = page.getByRole('dialog', { name: 'New workspace', ...exact });
  const create = make.getByRole('button', { name: 'Create workspace', ...exact });
  await make.getByRole('textbox', { name: 'Name', ...exact }).fill('Shop');
  await expect(create).toBeDisabled();
  await make.getByRole('checkbox', { name: 'Service', ...exact }).check();
  await make.getByRole('checkbox', { name: 'Site', ...exact }).check();
  await make.getByRole('textbox', { name: 'Shared instructions', ...exact }).fill('One contract.');
  await create.click();
  await expect(make).toHaveCount(0);
  expect(rig.saves[0]).toMatchObject({ body: { workspaceId: '', baseRevision: 0n, name: 'Shop', repositoryIds: ['ws-service', 'ws-site'], instructions: 'One contract.' } });
  expect(rig.saves[0]!.key).toMatch(/^[0-9a-f]{32}$/);

  rig.workspaces.attempts.at(-1)!.send({ change: { case: 'saved', value: shop } });
  const row = page.getByRole('group', { name: 'Shop', ...exact });
  await expect(row).toContainText('Service, Notes');
  await row.getByRole('button', { name: 'Change', ...exact }).click();
  const change = page.getByRole('dialog', { name: 'Workspace Shop', ...exact });
  await expect(change.getByRole('textbox', { name: 'Shared instructions', ...exact })).toHaveValue('One contract.');
  await change.getByRole('checkbox', { name: 'Notes', ...exact }).uncheck();
  rig.refusals.push(new ConnectError('The workspace changed since it was read.', Code.Aborted));
  await change.getByRole('button', { name: 'Save workspace', ...exact }).click();
  await expect(change.getByRole('alert')).toHaveText('The workspace changed since it was opened.');
  await change.getByRole('button', { name: 'Save workspace', ...exact }).click();
  await expect(change).toHaveCount(0);
  expect(rig.saves[2]).toMatchObject({ body: { workspaceId: shop.id, baseRevision: 3n, repositoryIds: ['ws-service'] } });
  expect(rig.saves[2]!.key).not.toBe(rig.saves[1]!.key);

  await row.getByRole('button', { name: 'Delete', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete', ...exact }).click();
  await expect.poll(() => rig.deletes).toMatchObject([{ workspaceId: shop.id, baseRevision: 3n }]);
  rig.workspaces.attempts.at(-1)!.send({ change: { case: 'removedId', value: shop.id } });
  await expect(row).toHaveCount(0);
});

site('New project from a workspace offers one of its repositories', async ({ page, rig }) => {
  await page.goto(`${rig.web}/#/settings?section=workspaces`);
  await send(rig, [shop]);
  await page.getByRole('group', { name: 'Shop', ...exact }).getByRole('button', { name: 'New project', ...exact }).click();
  const dialog = newProject(page);
  const repository = dialog.getByRole('combobox', { name: 'Repository', ...exact });
  const workspace = dialog.getByRole('combobox', { name: 'Workspace', ...exact });
  await expect(workspace).toHaveValue(shop.id);
  await expect(repository.locator('option')).toHaveText(['Service', 'Notes']);
  await expect(repository).toHaveValue('ws-service');
  await repository.selectOption('ws-notes');
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Write the notes.');
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect.poll(() => rig.created).toMatchObject([{ workspaceId: shop.id, repositoryId: 'ws-notes', goal: 'Write the notes.' }]);

  // Without the workspace every repository is offered again, and the request names none.
  await workspace.selectOption('');
  await expect(repository.locator('option')).toHaveCount(5);
  await repository.selectOption('ws-site');
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect.poll(() => rig.created.length).toBe(2);
  expect(rig.created[1]).toMatchObject({ workspaceId: '', repositoryId: 'ws-site' });

  // A choice of the workspace moves the repository into it.
  await workspace.selectOption(shop.id);
  await expect(repository).toHaveValue('ws-service');
});

site('a workspace that is deleted leaves New project', async ({ page, rig }) => {
  await page.goto(`${rig.web}/#/settings?section=workspaces`);
  await send(rig, [shop]);
  await page.getByRole('group', { name: 'Shop', ...exact }).getByRole('button', { name: 'New project', ...exact }).click();
  const dialog = newProject(page);
  await expect(dialog.getByRole('combobox', { name: 'Workspace', ...exact })).toHaveValue(shop.id);
  rig.workspaces.attempts.at(-1)!.send({ change: { case: 'removedId', value: shop.id } });
  await expect(dialog.getByRole('combobox', { name: 'Workspace', ...exact })).toHaveCount(0);
  await expect(dialog.getByRole('combobox', { name: 'Repository', ...exact }).locator('option')).toHaveCount(5);
});

site('without a workspace New project is unchanged', async ({ page, rig }) => {
  await page.goto(`${rig.web}/#/projects`);
  await page.getByRole('main').getByRole('button', { name: 'New project', ...exact }).click();
  const dialog = newProject(page);
  await send(rig, []);
  await expect(dialog.getByRole('combobox', { name: 'Repository', ...exact })).toBeVisible();
  await expect(dialog.getByRole('combobox', { name: 'Workspace', ...exact })).toHaveCount(0);
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Plain work.');
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect.poll(() => rig.created).toMatchObject([{ workspaceId: '', repositoryId: 'ws-site' }]);
});

site.describe('a server without workspaces', () => {
  site.use({ offered: false });
  site('Settings shows no section', async ({ page, rig }) => {
    await page.goto(`${rig.web}/#/settings?section=workspaces`);
    await expect(page.getByRole('navigation', { name: 'Settings', ...exact })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Workspaces', ...exact })).toHaveCount(0);
  });
});
