import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentService } from '@lgtm/api/agents';
import { ClientIsolationKind, ClientIsolationState, ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

// Stage 2, part 12, sprint B: a machine's details show "Private network" with the state of its
// last probe (rules 56 and 57). A probe that names no private network shows no row.
const exact = { exact: true };
const isolation = { kind: ClientIsolationKind.BUBBLEWRAP, state: ClientIsolationState.WORKS, version: '0.11.0' };
const studio = { id: 'net-studio', name: 'Studio', state: ClientState.ONLINE, agentLimit: 4, hostsServer: true,
  isolation: { ...isolation, privateNetwork: ClientIsolationState.WORKS } };
const mac = { ...studio, id: 'net-mac', name: 'Mac', hostsServer: false,
  isolation: { kind: ClientIsolationKind.SEATBELT, state: ClientIsolationState.WORKS } };

async function servePeer(pageOrigin: string) {
  const clients = controlledAgentWatch(ClientService.method.watchClients);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const server = await serveAgentServer({
    pageOrigin,
    tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const watch of [clients, projects, agents]) watch.register(router);
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [] } } };
        await new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [] } } };
        await new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));
      });
    },
  });
  return { ...server, clients, projects, agents };
}

test.use({ ignoreHTTPSErrors: true });

test('machine details show the private network of the last probe', async ({ page, website }) => {
  const web = await serveWebsite(website);
  const peer = await servePeer(web.origin);
  try {
    const allowed = new Set([web.origin, peer.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(`${web.origin}/#/machines`);
    await expect.poll(() => [peer.clients, peer.projects, peer.agents].every((watch) => watch.attempts.length > 0)).toBe(true);
    peer.clients.attempts[0]!.send({ change: { case: 'all', value: { clients: [studio, mac] } } });
    peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [] } } });
    peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [] } } });

    await page.getByRole('button', { name: 'Show details for Studio', ...exact }).click();
    const detail = page.locator('.svc-detail');
    const network = detail.locator('dt', { hasText: 'Private network' }).locator('xpath=following-sibling::dd[1]');
    await expect(network).toHaveText('Works');

    peer.clients.attempts[0]!.send({ change: { case: 'saved', value: { ...studio,
      isolation: { ...isolation, privateNetwork: ClientIsolationState.MISSING } } } });
    await expect(network).toHaveText('Missing');

    await page.getByRole('button', { name: 'Hide details for Studio', ...exact }).click();
    await page.getByRole('button', { name: 'Show details for Mac', ...exact }).click();
    await expect(detail.getByText(/Seatbelt.*Works/)).toBeVisible();
    await expect(detail.getByText('Private network', exact)).toHaveCount(0);
  } finally {
    await peer.stop();
    await web.stop();
  }
});
