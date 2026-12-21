// The permission settings (stage 1, part 2, item s1-perm-W3): the default levels of a new lead and of a worker in
// Settings → Defaults, the switch of standing rules in Settings → Stall watch, the default level in New project, and
// the level of a project's lead in Project Settings.
//
// Settings and New project run in the whole website against a fixture server that offers the request service.
// Project Settings runs in the probe in support/permission-settings.probe.tsx, because the website's shell does not
// route the settings of a real project yet.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, PermissionLevel } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { RequestService } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { SignInMachineState, SignInService } from '@lgtm/api/signins';
import { expect, test as plain, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const entry = fileURLToPath(new URL('./support/permission-settings.probe.tsx', import.meta.url));

const machine = { id: 'set-machine', name: 'Settings machine', state: ClientState.ONLINE, agentLimit: 4, workspace: '/fixture' };
const folder = { id: 'set-folder', clientId: machine.id, resolvedPath: '/fixture/set' };
const repository = { id: 'set-repo', name: 'Settings repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'set-project', name: 'Settings project', leadAgentId: 'set-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id };
const lead = {
  id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id, role: AgentRole.PROJECT_LEAD,
  harness: 'claude', state: AgentState.IDLE, permissionLevel: PermissionLevel.ASK_BEFORE_EVERY_CHANGE,
};
const choice = {
  id: machine.id + '-claude', clientId: machine.id, harness: 'claude',
  signInId: '11111111-1111-4111-8111-111111111111',
  result: { case: 'description' as const, value: { signedIn: true, cut: true, models: [], defaultModelEfforts: [] } },
};

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const requests = controlledAgentWatch(RequestService.method.watchRequests);
  const settings = controlledAgentWatch(RequestService.method.watchPermissionSettings);
  const setSettings = controlledAgentUnary(RequestService.method.setPermissionSettings);
  const setLevel = controlledAgentUnary(AgentService.method.setAgentLevel);
  const makeProject = controlledAgentUnary(ProjectService.method.createProject);
  // HTTPS with HTTP/2, so that the many watches of the website do not wait behind six connections of HTTP/1.1.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, RequestService.typeName, SignInService.typeName],
      }));
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [{
          id: choice.signInId, harness: 'claude', name: 'Personal', enabled: true, hasToken: true,
          machines: [{ clientId: machine.id, state: SignInMachineState.WORKS, preferred: true }],
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [choice] } } };
        await untilAborted(signal);
      });
      for (const endpoint of [agents, requests, settings, setSettings, setLevel, makeProject]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, agents, requests, settings, setSettings, setLevel, makeProject };
}

type Peer = Awaited<ReturnType<typeof peer>>;
type Rig = Peer & { web: string };

async function guard(page: Page, origins: string[], server: string) {
  const allowed = new Set(origins);
  await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
  await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server);
}

const siteTest = test.extend<{ rig: Rig }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        await guard(page, [web.origin, server.origin], server.origin);
        await use({ ...server, web: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});
siteTest.use({ ignoreHTTPSErrors: true });

const probeTest = plain.extend<{ rig: Rig }>({
  rig: async ({ page }, use) => {
    const site = await serveAgentProbe(entry);
    try {
      const server = await peer(site.origin);
      try {
        await guard(page, [site.origin, server.origin], server.origin);
        await use({ ...server, web: site.origin });
      } finally {
        await server.close();
      }
    } finally {
      await site.stop();
    }
  },
});
probeTest.use({ ignoreHTTPSErrors: true });

const settingsOf = (leadLevel: PermissionLevel, workerLevel: PermissionLevel, rulesAnswer: boolean) => ({ leadLevel, workerLevel, rulesAnswer });

/** Opens an address and answers the watches of agents, requests and the permission settings. */
async function open(page: Page, rig: Rig, path: string, settings: ReturnType<typeof settingsOf>) {
  await page.goto(`${rig.web}/#${path}`);
  await expect.poll(() => [rig.agents.attempts.length, rig.requests.attempts.length, rig.settings.attempts.length]).toEqual([1, 1, 1]);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [lead] } } });
  rig.requests.attempts[0]!.send({ change: { case: 'all', value: { requests: [] } } });
  rig.settings.attempts[0]!.send({ change: { case: 'all', value: { settings: [settings] } } });
}

const sentSettings = (rig: Rig) => rig.setSettings.calls.map(({ body }) => body.settings && settingsOf(body.settings.leadLevel, body.settings.workerLevel, body.settings.rulesAnswer));
// A level's radio is named by the level and its explanation.
const level = (group: ReturnType<Page['getByRole']>, name: string) => group.getByRole('radio', { name: new RegExp('^' + name) });

siteTest('Settings sets the default levels and the switch of standing rules on the server', async ({ page, rig }) => {
  await open(page, rig, '/settings?section=defaults', settingsOf(PermissionLevel.ASK_BEFORE_EVERY_CHANGE, PermissionLevel.READ_ONLY, true));
  const leads = page.getByRole('radiogroup', { name: 'Level of a new project lead', ...exact });
  const workers = page.getByRole('radiogroup', { name: 'Level of a worker', ...exact });
  await expect(level(leads, 'Ask before every change')).toBeChecked();
  await expect(level(workers, 'Read only')).toBeChecked();

  // A new default of a lead is sent with the other settings unchanged, and the watch confirms it.
  await level(leads, 'Full access').check();
  await expect.poll(() => sentSettings(rig)).toEqual([settingsOf(PermissionLevel.FULL_ACCESS, PermissionLevel.READ_ONLY, true)]);
  const stored = settingsOf(PermissionLevel.FULL_ACCESS, PermissionLevel.READ_ONLY, true);
  rig.setSettings.calls[0]!.reply({ settings: stored });
  rig.settings.attempts[0]!.send({ change: { case: 'saved', value: stored } });
  await expect(level(leads, 'Full access')).toBeChecked();
  await expect(leads.getByRole('radio', { checked: true })).toHaveCount(1);

  // A refused change of the worker's default shows the server's level again.
  await expect(level(workers, 'Edit files without asking')).toBeEnabled();
  await level(workers, 'Edit files without asking').check();
  await expect.poll(() => sentSettings(rig).at(-1)).toEqual(settingsOf(PermissionLevel.FULL_ACCESS, PermissionLevel.EDIT_WITHOUT_ASKING, true));
  rig.setSettings.calls[1]!.refuse(new ConnectError('The fixture lost the reply.', Code.DeadlineExceeded));
  await expect(page.getByText('The server did not answer.', exact)).toBeVisible();
  await expect(level(workers, 'Read only')).toBeChecked();
  await expect(level(workers, 'Edit files without asking')).not.toBeChecked();

  // Stall watch holds the switch of standing rules.
  await page.goto(`${rig.web}/#/settings?section=stall-watch`);
  const rules = page.getByRole('switch', { name: 'Standing rules answer requests', ...exact });
  await expect(rules).toHaveAttribute('aria-checked', 'true');
  await rules.click();
  await expect.poll(() => sentSettings(rig).at(-1)).toEqual(settingsOf(PermissionLevel.FULL_ACCESS, PermissionLevel.READ_ONLY, false));
  const off = settingsOf(PermissionLevel.FULL_ACCESS, PermissionLevel.READ_ONLY, false);
  rig.setSettings.calls[2]!.reply({ settings: off });
  rig.settings.attempts[0]!.send({ change: { case: 'saved', value: off } });
  await expect(rules).toHaveAttribute('aria-checked', 'false');
});

siteTest("New project chooses the owner's default level of a new lead first and sends it", async ({ page, rig }) => {
  await open(page, rig, '/machines', settingsOf(PermissionLevel.EDIT_WITHOUT_ASKING, PermissionLevel.READ_ONLY, true));
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.settings.defaultPermission)).toBe('Edit files without asking');
  await page.evaluate(() => window.lgtm.act.openDialog({ type: 'new-project' }));
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await expect(dialog.getByRole('combobox', { name: 'Permission', ...exact })).toHaveValue('Edit files without asking');
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Build the defaults.');
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect.poll(() => rig.makeProject.calls.length).toBe(1);
  expect(rig.makeProject.calls[0]!.body.permissionLevel).toBe(PermissionLevel.EDIT_WITHOUT_ASKING);
});

probeTest('Project Settings sets the level of the project lead', async ({ page, rig }) => {
  await open(page, rig, `/p/${project.id}/settings`, settingsOf(PermissionLevel.AUTOMATIC_REVIEW, PermissionLevel.AUTOMATIC_REVIEW, true));
  const select = page.getByRole('combobox', { name: 'Project lead', ...exact });
  await expect(select).toHaveValue('Ask before every change');

  // The server stores the level, the agent's record names it as requested, and then as its level.
  await select.selectOption('Read only');
  await expect.poll(() => rig.setLevel.calls.map(({ body }) => [body.agentId, body.level])).toEqual([[lead.id, PermissionLevel.READ_ONLY]]);
  expect(rig.setLevel.calls[0]!.requestKey).toBeTruthy();
  rig.setLevel.calls[0]!.reply({});
  rig.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...lead, requestedLevel: PermissionLevel.READ_ONLY } } });
  await expect(page.getByRole('status').filter({ hasText: 'The lead takes Read only when its session confirms it.' })).toBeVisible();
  await expect(select).toHaveValue('Read only');
  rig.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...lead, permissionLevel: PermissionLevel.READ_ONLY } } });
  await expect(page.getByText('The lead takes Read only when its session confirms it.', exact)).toHaveCount(0);
  await expect(select).toHaveValue('Read only');

  // A refused level shows the refusal, and the select shows the lead's level again.
  await select.selectOption('Full access');
  await expect.poll(() => rig.setLevel.calls.length).toBe(2);
  rig.setLevel.calls[1]!.refuse(new ConnectError("The level is above the lead's.", Code.FailedPrecondition));
  await expect(page.getByText("The level is above the lead's.", exact)).toBeVisible();
  await expect(select).toHaveValue('Read only');
});
