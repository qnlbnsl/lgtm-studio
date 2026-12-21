// A project's command center is its repository's command center, filtered to the project. The chip "Filtering for" names
// the project, its cross shows the whole repository, and the filter returns when the owner comes back to the project.
// The list of workers has a ceiling, with the workers that run first.
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'cc-machine', name: 'Center machine', state: ClientState.ONLINE, agentLimit: 6 };
const folder = { id: 'cc-folder', clientId: machine.id, resolvedPath: '/fixture/center' };
const repository = { id: 'cc-repo', name: 'Center repository', folders: [folder] };
const project = { id: 'cc-project', name: 'Center project', leadAgentId: 'cc-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
// Sixty workers: one works, two are idle, and the rest have stopped. The one at work is far down the server's order.
const workers = Array.from({ length: 60 }, (_, i) => ({
  ...lead, id: `cc-worker-${i + 1}`, name: `Builder ${i + 1}`, role: AgentRole.BUILDER, startedByAgentId: lead.id,
  state: i === 41 ? AgentState.WORKING : i === 7 || i === 30 ? AgentState.IDLE : AgentState.STOPPED,
  assignmentLabel: `Build part ${i + 1}`, branch: `build/part-${i + 1}`,
}));
const root = `/p/${project.id}`;

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

const centerTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> & { websiteOrigin: string } }>({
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
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: 1, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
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
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      agents.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, agents };
}

type Rig = Awaited<ReturnType<typeof peer>> & { websiteOrigin: string };
async function openCenter(page: Page, rig: Rig, reload = false) {
  const before = rig.agents.attempts.length;
  if (reload) await page.reload(); else await page.goto(`${rig.websiteOrigin}/#${root}/center`);
  await expect.poll(() => rig.agents.attempts.length).toBeGreaterThan(before);
  rig.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [lead, ...workers] } } });
}

centerTest('the workers list has a ceiling and puts the running workers first', async ({ page, rig }) => {
  await openCenter(page, rig);
  const tile = page.getByRole('region', { name: 'Workers', ...exact });
  await expect(tile.locator('.cc-row strong').first()).toHaveText('Builder 42');
  await expect(tile.locator('.cc-row strong').nth(1)).toHaveText('Builder 8');
  await expect(tile.locator('.cc-group')).toHaveText(['Running · 3', 'Stopped · 57']);
  const list = tile.getByRole('region', { name: '60 workers', ...exact });
  const { client, scroll } = await list.evaluate((el) => ({ client: el.clientHeight, scroll: el.scrollHeight }));
  expect(client, 'The list stops at its ceiling.').toBeLessThanOrEqual(336);
  expect(scroll, 'The other workers scroll inside the widget.').toBeGreaterThan(client * 3);
  await expect(tile.getByRole('link', { name: 'All workers in Agents', ...exact })).toHaveAttribute('href', `#${root}/agents`);
  await page.screenshot({ path: test.info().outputPath('center.png') });
});

centerTest('the chip filters the command center to the project, and closing it shows the whole repository until the project is left', async ({ page, rig }, info) => {
  centerTest.skip(info.project.name === 'phone', 'The chip stands in the row of views, which the phone does not show.');
  await openCenter(page, rig);
  const chip = page.getByTestId('center-filter');
  await expect(chip).toContainText('Filtering for');
  await expect(chip).toContainText(project.name);
  // The filtered view has the widgets of the project, and the list of projects holds only this one.
  await expect(page.getByRole('region', { name: 'Workers', ...exact })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Projects', ...exact }).getByRole('listitem')).toHaveCount(1);
  await expect(page.getByRole('region', { name: 'Projects', ...exact }).getByRole('button', { name: 'New project', ...exact })).toHaveCount(0);
  await expect(page.getByRole('region', { name: 'Full runs', ...exact })).toHaveCount(0);
  await page.screenshot({ path: test.info().outputPath('filtered.png') });

  await chip.getByRole('button', { name: 'Show the whole repository', ...exact }).click();
  await expect(chip).toContainText('All of');
  await expect(chip).toContainText(repository.name);
  await expect(page.getByRole('region', { name: 'Projects', ...exact }).getByRole('button', { name: 'New project', ...exact })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Workers', ...exact })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Full runs', ...exact })).toBeVisible();
  await page.screenshot({ path: test.info().outputPath('whole.png') });

  // The whole repository stays while the owner looks at the project's other views.
  await page.goto(`${rig.websiteOrigin}/#${root}/agents`);
  await page.goto(`${rig.websiteOrigin}/#${root}/center`);
  await expect(page.getByTestId('center-filter')).toContainText('All of');
  await page.getByTestId('center-filter').click();
  await expect(page.getByTestId('center-filter')).toContainText('Filtering for');

  // Leaving the project and coming back restores the filter.
  await page.getByTestId('center-filter').getByRole('button', { name: 'Show the whole repository', ...exact }).click();
  await page.goto(`${rig.websiteOrigin}/#/r/${repository.id}`);
  await page.goto(`${rig.websiteOrigin}/#${root}/center`);
  await expect(page.getByTestId('center-filter')).toContainText('Filtering for');
});
