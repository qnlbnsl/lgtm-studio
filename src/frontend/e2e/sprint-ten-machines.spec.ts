import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentService } from '@lgtm/api/agents';
import { ClientService, ClientState, type WatchClientsResponseSchema } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

// Sprint 10, item W10-1: a machine that waits for approval is on the Machines page, whatever made its
// token, and the Go server's sidebar links Machines and leaves out Terminal and Usage.
const exact = { exact: true };
const host = { id: 'host', name: 'Service host', state: ClientState.ONLINE, hostsServer: true, agentLimit: 4 };
// The installer made this machine's token, so no dialog of the website knows it.
const joined = {
  id: 'joined', name: 'build-box.example', state: ClientState.WAITING_FOR_APPROVAL, tokenId: 'installer-token',
  address: '127.0.0.1', os: 'linux', cores: 8, memoryGigabytes: 16,
};
const spare = { id: 'spare', name: 'spare-box', state: ClientState.WAITING_FOR_APPROVAL, tokenId: 'installer-token-2' };

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

const machineTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> & { websiteOrigin: string } }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, websiteOrigin: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});

async function peer(pageOrigin: string) {
  const clients = controlledWatch<MessageInitShape<typeof WatchClientsResponseSchema>>();
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const approved: { id: string; name: string }[] = [];
  const removed: string[] = [];
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      router.rpc(ClientService.method.watchClients, (_, { signal }) => clients.read(signal));
      router.rpc(ClientService.method.approveClient, ({ id, name }) => {
        approved.push({ id, name });
        return {};
      });
      router.rpc(ClientService.method.removeClient, ({ id }) => {
        removed.push(id);
        return {};
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      for (const endpoint of [agents, thread]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, clients, agents, approved, removed };
}

async function enter(page: Page, rig: Awaited<ReturnType<typeof peer>> & { websiteOrigin: string }, path: string) {
  await page.goto(`${rig.websiteOrigin}/#${path}`);
  await expect.poll(() => rig.clients.attempts.length).toBe(1);
  await expect.poll(() => rig.agents.attempts.length).toBe(1);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [] } } });
  return rig.clients.attempts[0]!;
}

async function openNavigation(page: Page) {
  const open = page.getByRole('button', { name: 'Open navigation', ...exact });
  if (await open.isVisible() && !await page.locator('.drawer-open').count()) await open.click();
}

machineTest('a machine that the installer joined is approved under a name, and another is removed', async ({ page, rig }) => {
  const watch = await enter(page, rig, '/machines');
  watch.send({ change: { case: 'all', value: { clients: [host, joined, spare] } } });
  await expect(page.getByRole('heading', { name: 'Machines', ...exact })).toBeVisible();

  const waiting = page.getByRole('region', { name: 'Waiting for approval', ...exact });
  await expect(waiting.getByText(joined.name, exact)).toBeVisible();
  await expect(waiting.getByText(spare.name, exact)).toBeVisible();
  await expect(waiting.getByText('127.0.0.1 · linux · 8 cores · 16 GB', exact)).toBeVisible();
  // On a phone, the approval and the removal fit the screen.
  for (const button of [waiting.getByRole('button', { name: 'Approve as Build-box', ...exact }), waiting.getByRole('button', { name: `Remove ${spare.name}`, ...exact })]) {
    const box = (await button.boundingBox())!;
    expect(box.x + box.width).toBeLessThanOrEqual(page.viewportSize()!.width);
  }

  // The first part of the host's name is offered, and a name that another machine has is refused.
  const name = waiting.getByRole('textbox', { name: `Name for ${joined.name}`, ...exact });
  await expect(name).toHaveValue('Build-box');
  await name.fill(host.name);
  await expect(waiting.getByRole('button', { name: `Approve as ${host.name}`, ...exact })).toBeDisabled();
  await expect(waiting.getByText('A machine already has that name.', exact)).toBeVisible();
  await name.fill('Builder');
  await waiting.getByRole('button', { name: 'Approve as Builder', ...exact }).click();
  await expect.poll(() => rig.approved).toEqual([{ id: joined.id, name: 'Builder' }]);

  watch.send({ change: { case: 'saved', value: { ...joined, name: 'Builder', state: ClientState.ONLINE } } });
  await expect(waiting.getByText(joined.name, exact)).toHaveCount(0);
  await expect(page.getByRole('row').filter({ has: page.getByText('Builder', exact) }).getByRole('cell', { name: 'Online', ...exact })).toBeVisible();

  await waiting.getByRole('button', { name: `Remove ${spare.name}`, ...exact }).click();
  const removal = page.getByRole('dialog', { name: `Remove ${spare.name}?`, ...exact });
  await removal.getByRole('button', { name: 'Remove machine', ...exact }).click();
  await expect.poll(() => rig.removed).toEqual([spare.id]);
  watch.send({ change: { case: 'removedId', value: spare.id } });
  await expect(waiting).toHaveCount(0);
});

machineTest('the sidebar of the Go server links Machines and shows neither Terminal nor Usage', async ({ page, rig }) => {
  const watch = await enter(page, rig, '/home');
  watch.send({ change: { case: 'all', value: { clients: [host] } } });
  await openNavigation(page);
  const sidebar = page.getByRole('complementary', { name: 'Navigation', ...exact });
  await expect(sidebar.getByRole('link', { name: /^Machines/ })).toBeVisible();
  // Hidden copies count as well: the folded sidebar's rail holds the same items.
  await expect(sidebar.locator('[aria-label="Terminal"], a[href$="/usage"]')).toHaveCount(0);
  await expect(sidebar.getByRole('button', { name: /^Terminal/ })).toHaveCount(0);
  await sidebar.getByRole('link', { name: /^Machines/ }).click();
  await expect(page).toHaveURL(/#\/machines$/);
  await expect(page.getByRole('heading', { name: 'Machines', ...exact })).toBeVisible();
});
