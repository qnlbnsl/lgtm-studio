import { WEB_CONTRACT } from '@lgtm/api/revision';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectKind, ProjectService, type ProjectSettings } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService, SiteApplyState, type ServiceSettings } from '@lgtm/api/settings';
import { SignInMachineState, SignInService } from '@lgtm/api/signins';
import { WorkflowScope, WorkflowService } from '@lgtm/api/workflows';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const desk = { id: 'desk', name: 'Desk machine', state: ClientState.ONLINE, agentLimit: 4, runsAgents: true };
const other = { ...desk, id: 'studio', name: 'Studio machine' };
const folder = { id: 'desk-folder', clientId: desk.id, resolvedPath: '/work/repository' };
const repo = { id: 'settings-repo', name: 'Settings repository', mainBranch: 'main',
  folders: [folder, { id: 'studio-folder', clientId: other.id, resolvedPath: '/studio/repository' }] };
const project = { id: 'settings-project', name: 'Settings project', goal: 'Build the parser.', repositoryId: repo.id,
  folderId: folder.id, clientId: desk.id, leadAgentId: 'lead', kind: ProjectKind.WORK, branch: 'lgtm/parser', mergeTarget: 'main' };
const lead = { id: project.leadAgentId, projectId: project.id, clientId: desk.id, name: 'Project lead',
  role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, harness: 'claude', modelId: 'opus', effortId: 'high', threadRevision: 1n, worktreePath: '/work/parser' };
const works = SignInMachineState.WORKS;
const description = { signedIn: true, models: [{ id: 'opus', label: 'Opus', efforts: [{ id: 'high', label: 'High' }] }] };
const subscriptions = [
  { id: 'main', name: 'Main', harness: 'claude', enabled: true, machines: [{ clientId: desk.id, state: works }] },
  { id: 'spare', name: 'Spare', harness: 'claude', enabled: true, machines: [{ clientId: desk.id, state: works, description }] },
  { id: 'unknown', name: 'Unknown', harness: 'claude', enabled: true, machines: [{ clientId: desk.id, state: works }] },
  { id: 'expired', name: 'Expired', harness: 'claude', enabled: true, machines: [{ clientId: desk.id, state: SignInMachineState.SIGNED_OUT }] },
  { id: 'disabled', name: 'Disabled', harness: 'claude', enabled: false, machines: [{ clientId: desk.id, state: works }] },
  { id: 'codex', name: 'Other harness', harness: 'codex', enabled: true, machines: [{ clientId: desk.id, state: works }] },
];
const open = (signal: AbortSignal) => new Promise<void>((resolve) => {
  if (signal.aborted) resolve();
  else signal.addEventListener('abort', () => resolve(), { once: true });
});

async function peer(pageOrigin: string) {
  let activeFolder = '/initial/workflows';
  let revision = 1n;
  let settings: ServiceSettings | undefined;
  let projectSettings: ProjectSettings | undefined;
  let signInId = 'main';
  let websiteAddress: string | undefined;
  const folderChanges: unknown[] = [];
  const choiceChanges: unknown[] = [];
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName, SettingsService.typeName, WorkflowService.typeName],
      }));
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [desk, other] } } };
        await open(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repo] } } };
        await open(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [{ ...project, settings: projectSettings }] } } };
        await open(signal);
      });
      router.rpc(ProjectService.method.setProjectSettings, (req) => {
        projectSettings = req.settings;
        return { settings: projectSettings };
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [{ ...lead, signInId }] } } };
        await open(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [{ id: 'desk-claude', clientId: desk.id, harness: 'claude', signInId: 'main', result: {
          case: 'description', value: description,
        } }] } } };
        await open(signal);
      });
      router.rpc(AgentService.method.setAgentChoices, (req, context) => {
        choiceChanges.push({ agentId: req.agentId, modelId: req.modelId, effortId: req.effortId,
          signInId: req.signInId, key: context.requestHeader.get('Lgtm-Request-Key') });
        if (req.signInId) signInId = req.signInId;
        return {};
      });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: subscriptions } } };
        await open(signal);
      });
      router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { views: [{ settings: { ...settings, revision }, ...(websiteAddress && {
          effectiveSiteAddress: websiteAddress, effectiveSitePort: 18787, effectiveSiteEnabled: true,
          effectivePublicAddress: 'https://studio.example.test', siteApplyState: SiteApplyState.APPLIED,
        }) }] } } };
        await open(signal);
      });
      router.rpc(SettingsService.method.setServiceSettings, (req) => {
        if (req.baseRevision !== revision) throw new ConnectError('The settings changed since you opened them.', Code.Aborted);
        settings = { ...req.settings!, revision: ++revision };
        return { settings };
      });
      router.rpc(WorkflowService.method.listWorkflows, () => ({
        folder: activeFolder,
        entries: [
          { scope: WorkflowScope.SHIPPED, name: 'Build loop' },
          { scope: WorkflowScope.REPOSITORY, repositoryId: repo.id, name: 'Repository loop', version: 2 },
          ...(activeFolder === '/saved/workflows' ? [{ scope: WorkflowScope.SERVICE, name: 'Chosen loop', version: 1 }] : []),
        ],
      }));
      router.rpc(WorkflowService.method.getWorkflowDefinition, (req) => ({
        version: req.scope === WorkflowScope.SERVICE ? 1 : 0, workflow: { name: 'Build loop' },
      }));
      router.rpc(WorkflowService.method.setWorkflowFolder, (req, context) => {
        folderChanges.push({ folder: req.folder, baseFolder: req.baseFolder, key: context.requestHeader.get('Lgtm-Request-Key') });
        if (!req.folder.startsWith('/')) throw new ConnectError('The request is not valid.', Code.InvalidArgument);
        activeFolder = req.folder;
        return { folder: activeFolder };
      });
    },
  });
  return { ...server, folderChanges, choiceChanges, settings: () => settings, projectSettings: () => projectSettings,
    setWebsiteAddress: (address: string) => { websiteAddress = address; } };
}

const settingsTest = test.extend<{ site: Awaited<ReturnType<typeof peer>> & { website: string } }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, website: web.origin });
      } finally {
        await server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
settingsTest.use({ ignoreHTTPSErrors: true });

settingsTest('Remote access reports the website listener and the address in links', async ({ page, site }) => {
  for (const [binding, text] of [['127.0.0.1', 'This computer only'], ['0.0.0.0', 'Every address of this network']] as const) {
    site.setWebsiteAddress(binding);
    await page.goto(`${site.website}/#/settings?section=remote`);
    await page.reload();
    await expect(page.getByText(`${text} (port 18787).`, exact)).toBeVisible();
    await expect(page.getByText('https://studio.example.test', exact)).toBeVisible();
  }
});

settingsTest('project and service settings store the machine and workspace for new work', async ({ page, site }) => {
  await page.goto(`${site.website}/#/p/${project.id}/settings`);
  await expect(page.getByText('lgtm/parser', exact)).toBeVisible();
  await expect(page.getByText(lead.worktreePath, exact)).toBeVisible();
  const runs = page.getByRole('combobox', { name: 'Runs on', ...exact });
  await expect(runs).toHaveValue(desk.id);
  await runs.selectOption(other.id);
  await expect.poll(() => site.projectSettings()?.newAgentsClientId).toBe(other.id);
  await page.reload();
  await expect(runs).toHaveValue(other.id);
  await page.goto(`${site.website}/#/settings?section=defaults`);
  const workspace = page.getByRole('textbox', { name: 'Where is your workspace?', ...exact });
  await workspace.fill('/saved/workspace');
  await workspace.press('Tab');
  await expect.poll(() => site.settings()?.workspaceFolder).toBe('/saved/workspace');
  await page.reload();
  await expect(workspace).toHaveValue('/saved/workspace');
});

settingsTest('project agent settings choose an eligible subscription with the displayed model and effort', async ({ page, site }) => {
  await page.goto(`${site.website}/#/p/${project.id}/settings/agents`);
  const subscription = page.getByRole('combobox', { name: 'Lead subscription', ...exact });
  await expect(subscription).toHaveValue('main');
  await expect(subscription.locator('option[value="expired"]')).toBeDisabled();
  await expect(subscription.locator('option[value="unknown"]')).toBeDisabled();
  await expect(subscription.locator('option[value="disabled"]')).toBeDisabled();
  await expect(subscription.locator('option[value="codex"]')).toHaveCount(0);
  await subscription.selectOption('spare');
  await expect.poll(() => site.choiceChanges).toEqual([
    { agentId: lead.id, modelId: 'opus', effortId: 'high', signInId: 'spare', key: expect.stringMatching(/^[0-9a-f]{32}$/) },
  ]);
  await page.reload();
  await expect(subscription).toHaveValue('spare');
});

settingsTest('workflow settings retain their folder and Git messages links to Models', async ({ page, site }) => {
  await page.goto(`${site.website}/#/settings?section=workflow`);
  const workflowFolder = page.getByRole('textbox', { name: 'Your overrides', ...exact });
  await expect(workflowFolder).toHaveValue('/initial/workflows');
  await workflowFolder.fill('relative');
  await page.getByRole('button', { name: 'Check again', ...exact }).click();
  await expect(page.getByRole('alert')).toHaveText('The request is not valid.');
  await workflowFolder.fill('/saved/workflows');
  await workflowFolder.press('Enter');
  await expect.poll(() => site.folderChanges.at(-1)).toMatchObject({ folder: '/saved/workflows',
    baseFolder: '/initial/workflows', key: expect.stringMatching(/^[0-9a-f]{32}$/) });
  await expect(page.getByRole('list', { name: 'Your overrides', ...exact })).toContainText('Version 1');
  await expect(page.getByRole('list', { name: 'One repository', ...exact })).toContainText('.lgtm/build-loop.json');
  await page.reload();
  await expect(workflowFolder).toHaveValue('/saved/workflows');
  await page.goto(`${site.website}/#/settings?section=git`);
  await expect(page.getByRole('link', { name: 'Small jobs ladder', ...exact })).toHaveAttribute('href', '#/settings?section=models');
  await expect(page.getByRole('combobox', { name: 'Model', ...exact })).toHaveCount(0);
});
