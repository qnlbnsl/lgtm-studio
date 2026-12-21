import { WEB_CONTRACT } from '@lgtm/api/revision';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentFailureReason, AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ClientIsolationKind, ClientIsolationState, ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInService } from '@lgtm/api/signins';
import { expect } from '@playwright/test';
import { verifiedClaude } from './fixtures/verified-claude';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const gibibyte = 1024n ** 3n;
const machine = { id: 'iso-studio', name: 'Studio', state: ClientState.ONLINE, agentLimit: 4, hostsServer: true };
const claude = verifiedClaude(machine.id, 'Studio Claude', { models: [{ id: 'model', label: 'Fixture model' }] });
const bubblewrap = { kind: ClientIsolationKind.BUBBLEWRAP, state: ClientIsolationState.WORKS, version: '0.11.0' };
const mac = { ...machine, id: 'iso-mac', name: 'Mac', hostsServer: false,
  isolation: { kind: ClientIsolationKind.SEATBELT, state: ClientIsolationState.MISSING } };
const folder = { id: 'iso-folder', clientId: machine.id, resolvedPath: '/fixture/work' };
const repository = { id: 'iso-repo', name: 'Workspace', mainBranch: 'main', folders: [folder] };
const project = { id: 'iso-project', name: 'Isolated work', kind: ProjectKind.WORK, goal: 'Build the file view.',
  leadAgentId: 'iso-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id,
  readOnlyFolders: ['~/.cargo'] };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id,
  role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const worker = { ...lead, id: 'iso-worker', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id,
  state: AgentState.FAILED, canResume: true, failure: { beforeStart: true, reason: AgentFailureReason.ISOLATION_UNAVAILABLE } };

async function servePeer(pageOrigin: string) {
  const clients = controlledAgentWatch(ClientService.method.watchClients);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const updates: { paths?: string[]; key: string | null }[] = [];
  const starts: { clientId: string | undefined; signInId: string | undefined }[] = [];
  const server = await serveAgentServer({
    pageOrigin,
    tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName],
      }));
      for (const watch of [clients, projects, agents, thread]) watch.register(router);
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [claude.choice] } } };
        await new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));
      });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [claude.signIn] } } };
        await new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));
      });
      router.rpc(ProjectService.method.listSessionBackups, () => ({ backups: [] }));
      router.rpc(ProjectService.method.updateProject, ({ readOnlyFolders }, context) => {
        const paths = readOnlyFolders?.paths;
        updates.push({ paths, key: context.requestHeader.get('Lgtm-Request-Key') });
        if (paths?.includes('/')) throw new ConnectError('The read-only folder is not allowed: /', Code.InvalidArgument);
        const saved = { ...project, readOnlyFolders: paths?.map((path) => path.replace(/\/$/, '')) ?? project.readOnlyFolders };
        projects.attempts[0]!.send({ change: { case: 'saved', value: saved } });
        return { project: saved };
      });
      router.rpc(ProjectService.method.createProject, ({ clientId, signInId }) => {
        starts.push({ clientId, signInId });
        throw new ConnectError('Isolation unavailable on Studio', Code.FailedPrecondition);
      });
    },
  });
  return { ...server, clients, projects, agents, thread, updates, starts };
}

type Peer = Awaited<ReturnType<typeof servePeer>>;
const isolationTest = test.extend<{ rig: { peer: Peer; open(path: string): Promise<void> } }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const peer = await servePeer(web.origin);
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        const open = async (path: string) => {
          await page.goto(`${web.origin}/#${path}`);
          await expect.poll(() => [peer.clients, peer.projects, peer.agents].every((watch) => watch.attempts.length > 0)).toBe(true);
          peer.clients.attempts[0]!.send({ change: { case: 'all', value: { clients: [{ ...machine, isolation: {
            ...bubblewrap, limits: { memoryHigh: 4n * gibibyte, memoryMax: 8n * gibibyte, cpuQuotaPercent: 300 },
          } }, mac] } } });
          peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
          peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [lead, worker] } } });
        };
        await use({ peer, open });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
isolationTest.use({ ignoreHTTPSErrors: true });

isolationTest('machine details follow the isolation probe and the current memory share', async ({ page, rig }) => {
  await rig.open('/machines');
  await page.getByRole('button', { name: 'Show details for Studio', ...exact }).click();
  const detail = page.locator('.svc-detail');
  await expect(detail.getByText('Isolation', exact)).toBeVisible();
  await expect(detail.getByText(/Bubblewrap 0\.11\.0.*Works/)).toBeVisible();
  await expect(detail.getByText('Limits', exact)).toBeVisible();
  await expect(detail.getByText('4 GiB', exact)).toBeVisible();

  rig.peer.clients.attempts[0]!.send({ change: { case: 'saved', value: { ...machine, isolation: {
    ...bubblewrap, limits: { memoryHigh: 2n * gibibyte, memoryMax: 8n * gibibyte, cpuQuotaPercent: 300 },
  } } } });
  await expect(detail.getByText('2 GiB', exact)).toBeVisible();
  await expect(detail.getByText('4 GiB', exact)).toHaveCount(0);
  await page.getByRole('button', { name: 'Hide details for Studio', ...exact }).click();
  await page.getByRole('button', { name: 'Show details for Mac', ...exact }).click();
  await expect(detail.getByText(/Seatbelt.*Missing/)).toBeVisible();
  await expect(detail.getByText('No limits', exact)).toBeVisible();
  rig.peer.clients.attempts[0]!.send({ change: { case: 'saved', value: { ...mac, isolation: {
    ...mac.isolation, state: ClientIsolationState.REFUSED,
  } } } });
  await expect(detail.getByText(/Seatbelt.*Refused/)).toBeVisible();
});

isolationTest('a failed thread shows the isolation and memory reasons with Resume', async ({ page, rig }) => {
  await rig.open(`/p/${project.id}/conversation/${worker.id}`);
  await expect.poll(() => rig.peer.thread.attempts.length).toBe(1);
  rig.peer.thread.attempts[0]!.send({ change: { case: 'all', value: { items: [], threadRevision: 1n } } });
  const thread = page.getByRole('region', { name: worker.name, ...exact });
  await expect(thread.getByText('Isolation unavailable on this machine.', exact)).toBeVisible();
  await expect(thread.getByRole('button', { name: 'Resume', ...exact })).toBeVisible();
  rig.peer.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...worker,
    failure: { beforeStart: false, reason: AgentFailureReason.MEMORY_LIMIT },
  } } });
  await expect(thread.getByText('Ended at the memory limit.', exact)).toBeVisible();
  await expect(thread.getByRole('button', { name: 'Resume', ...exact })).toBeVisible();
});

isolationTest('Project Settings saves, keeps a rejected draft, and clears read-only folders', async ({ page, rig }) => {
  await rig.open(`/p/${project.id}/settings`);
  const folders = page.getByRole('textbox', { name: 'Read-only folders', ...exact });
  const save = page.getByRole('button', { name: 'Save read-only folders', ...exact });
  await expect(folders).toHaveValue('~/.cargo');
  await folders.fill('~/.cargo\n/opt/toolchain/');
  await save.click();
  await expect(folders).toHaveValue('~/.cargo\n/opt/toolchain');
  await folders.fill('/');
  await save.click();
  await expect(page.getByText('The read-only folder is not allowed: /', exact)).toBeVisible();
  await expect(folders).toHaveValue('/');
  await folders.fill('');
  await save.click();
  await expect.poll(() => rig.peer.updates.map(({ paths }) => paths)).toEqual([['~/.cargo', '/opt/toolchain/'], ['/'], []]);
  expect(rig.peer.updates.every(({ key }) => !!key)).toBe(true);
  await expect(save).toHaveCount(0);
});

isolationTest('New project shows the server refusal with the machine name', async ({ page, rig }) => {
  await rig.open('/machines');
  await expect(page.getByRole('button', { name: 'Show details for Studio', ...exact })).toBeVisible();
  rig.peer.clients.attempts[0]!.send({ change: { case: 'saved', value: { ...machine, isolation: {
    ...bubblewrap, state: ClientIsolationState.REFUSED,
  } } } });
  await page.evaluate(({ clientId, repo }) => window.lgtm.act.openDialog({ type: 'new-project', machine: clientId, repo }),
    { clientId: machine.id, repo: repository.id });
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Start a project.');
  await expect(dialog.getByRole('button', { name: `${claude.signIn.name} (Account)`, ...exact })).toBeVisible();
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect.poll(() => rig.peer.starts).toEqual([{ clientId: machine.id, signInId: claude.signIn.id }]);
  await expect(dialog.getByText('Isolation unavailable on Studio', exact)).toBeVisible();
});
