// A project's command center is its repository's command center, filtered to the project. The chip "Filtering for" names
// the project, its cross shows the whole repository, and the filter returns when the owner comes back to the project.
// The list of workers has a ceiling, with the workers that run first.
import { HomeService } from '@lgtm/api/addons';
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { RequestService, RequestState } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { UsageDimension, UsageService } from '@lgtm/api/usage';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';
import { desktopAddons } from './support/studio/server';

const exact = { exact: true };
const machine = { id: 'cc-machine', name: 'Center machine', state: RunnerState.ONLINE, agentLimit: 6 };
const folder = { id: 'cc-folder', runnerId: machine.id, resolvedPath: '/fixture/center-alpha' };
const otherFolder = { id: 'cc-other-folder', runnerId: machine.id, resolvedPath: '/fixture/center-beta' };
const repository = { id: 'cc-repo', name: 'Center repository', folders: [folder, otherFolder] };
const project = { id: 'cc-project', name: 'Center project', leadAgentId: 'cc-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
// A second project of the repository has its own folder, lead and workers, and the repository has an agent with a worker.
const other = { id: 'cc-other', name: 'Second project', leadAgentId: 'cc-other-lead', repositoryId: repository.id, folderId: otherFolder.id, runnerId: machine.id };
const archived = { id: 'cc-archived', name: 'Archived project', leadAgentId: 'cc-archived-lead', runnerId: machine.id,
  repositoryId: 'cc-removed', removedRepositoryName: 'Former repository', folderId: 'former-folder', archived: true, kind: ProjectKind.WORK };
const repositoryProject = { id: 'cc-repo-project', name: 'Center repository', leadAgentId: 'cc-repo-agent', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id, kind: ProjectKind.REPOSITORY };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
// Sixty workers: one works, two are idle, and the rest have stopped. The one at work is far down the server's order.
const workers = Array.from({ length: 60 }, (_, i) => ({
  ...lead, id: `cc-worker-${i + 1}`, name: `Builder ${i + 1}`, role: AgentRole.BUILDER, startedByAgentId: lead.id,
  state: i === 41 ? AgentState.WORKING : i === 7 || i === 30 ? AgentState.IDLE : AgentState.STOPPED,
  teamId: lead.id, assignmentLabel: `Build part ${i + 1}`, branch: i === 7 ? '' : `build/part-${i + 1}`,
}));
const archivedLead = { ...lead, id: archived.leadAgentId, name: 'Former lead', projectId: archived.id, state: AgentState.STOPPED };
const otherLead = { ...lead, id: other.leadAgentId, name: 'Second lead', projectId: other.id };
const otherWorkers = [1, 2].map((i) => ({ ...otherLead, id: `cc-other-worker-${i}`, name: `Beta builder ${i}`, role: AgentRole.BUILDER, startedByAgentId: otherLead.id,
  teamId: otherLead.id, state: i === 1 ? AgentState.WORKING : AgentState.IDLE, assignmentLabel: `Beta part ${i}`, branch: `beta/part-${i}` }));
const teams = [lead, otherLead].map((agent, i) => ({
  id: agent.id, leadAgentId: agent.id, projectId: agent.projectId, name: i === 0 ? 'Alpha team' : 'Beta team',
}));
const requests = [workers[7]!, otherWorkers[1]!].map((agent, i) => ({
  id: `cc-question-${i}`, agentId: agent.id, projectId: agent.projectId, runnerId: machine.id, state: RequestState.OPEN,
  body: { case: 'question' as const, value: { message: i === 0 ? 'Alpha release date' : 'Beta rollout region' } },
}));
const usageGroups = [{ key: project.id, amount: { tokens: 12000n } }, { key: other.id, amount: { tokens: 40000n } }];
const repositoryAgent = { ...lead, id: repositoryProject.leadAgentId, name: 'Repository agent', projectId: repositoryProject.id, role: AgentRole.REPOSITORY_AGENT };
const repositoryWorker = { ...repositoryAgent, id: 'cc-repo-worker', name: 'Repository builder', role: AgentRole.BUILDER, startedByAgentId: repositoryAgent.id,
  state: AgentState.WORKING, assignmentLabel: 'Repository part', branch: 'repo/part' };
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
centerTest.use({ ignoreHTTPSErrors: true });

async function peer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, RequestService.typeName, WorkService.typeName, UsageService.typeName, HomeService.typeName],
      }));
      router.rpc(HomeService.method.watchCommandCenters, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { widgets: [
          { key: 'board/projects', addonId: 'board', name: 'Repository roster', available: true, sizes: ['L'],
            view: { from: 'projects', large: { drawing: { case: 'list', value: { text: '{name}', limit: 10 } } } } },
          { key: 'board/off', name: 'Unavailable widget', available: false },
          { key: 'studio/needs-attention', name: 'Home requests', available: true },
        ] } } };
        await untilAborted(signal);
      });
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project, other, repositoryProject, archived] } } };
        await untilAborted(signal);
      });
      router.rpc(UsageService.method.getUsage, ({ filters }) => {
        const selected = filters.find((f) => f.dimension === UsageDimension.PROJECT);
        const groups = selected ? usageGroups.filter((g) => g.key === selected.key) : usageGroups;
        return { groups, periodTotal: { tokens: 52000n }, parentTotal: { tokens: groups.reduce((sum, g) => sum + g.amount.tokens, 0n) } };
      });
      router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { requests } } };
        await untilAborted(signal);
      });
      router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { settings: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchTeams, async function* ({ projectId }, { signal }) {
        yield { change: { case: 'all', value: { teams: teams.filter((team) => team.projectId === projectId) } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.getWorkflow, () => ({}));
      router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { stages: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchSprints, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { sprints: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchTasks, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { tasks: [] } } };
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
  rig.agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [lead, ...workers, otherLead, ...otherWorkers, repositoryAgent, repositoryWorker, archivedLead] } } });
}

centerTest('the workers list has a ceiling and puts the running workers first', async ({ page, rig }) => {
  await openCenter(page, rig);
  const tile = page.getByRole('region', { name: 'Workers', ...exact });
  await expect(tile.locator('.cc-row strong').first()).toHaveText('Builder 42');
  await expect(tile.locator('.cc-row strong').nth(1)).toHaveText('Builder 8');
  // The second worker has no branch. Both states still end at the same edge of the grid.
  const states = tile.locator('.cc-workers .state');
  const edges = await states.evaluateAll((items) => items.slice(0, 2).map((el) => el.getBoundingClientRect().right));
  expect(edges[1]).toBeCloseTo(edges[0]!, 0);
  await expect(tile.locator('.cc-group')).toHaveText(['Running · 3', 'Stopped · 57']);
  const list = tile.getByRole('region', { name: '60 workers', ...exact });
  const { client, scroll } = await list.evaluate((el) => ({ client: el.clientHeight, scroll: el.scrollHeight }));
  expect(client, 'The list stops at its ceiling.').toBeLessThanOrEqual(336);
  expect(scroll, 'The other workers scroll inside the widget.').toBeGreaterThan(client * 3);
  await expect(tile.getByRole('link', { name: 'All workers in Agents', ...exact })).toHaveAttribute('href', `#${root}/agents`);
  await page.screenshot({ path: test.info().outputPath('center.png') });
});

const region = (page: Page, name: string) => page.getByRole('region', { name, ...exact });
const chipOf = (page: Page) => page.getByTestId('center-filter');
const closeFilter = (page: Page) => chipOf(page).getByRole('button', { name: 'Show the whole repository', ...exact }).click();
const goTo = (page: Page, path: string) => page.evaluate((hash) => { location.hash = hash; }, `#${path}`);
const grid = (page: Page) => page.locator('.cc-grid > section');
const widgetMenu = async (page: Page, item: string) => {
  await page.getByRole('button', { name: /^Widgets/ }).click();
  await page.getByRole('menuitem', { name: item, exact: true }).or(page.getByRole('menuitemradio', { name: item, exact: true })).first().click();
};

centerTest('the chip filters the command center to the project, with no record of the other projects or the repository agent', async ({ page, rig }, info) => {
  centerTest.skip(info.project.name === 'phone', 'The chip stands in the row of views, which the phone does not show.');
  await openCenter(page, rig);
  await expect(chipOf(page)).toContainText('Filtering for');
  await expect(chipOf(page)).toContainText(project.name);
  const workersOf = region(page, 'Workers').locator('.cc-row strong');
  await expect(workersOf.first()).toHaveText('Builder 42');
  await expect(region(page, 'Workers').getByText('Beta builder 1')).toHaveCount(0);
  await expect(region(page, 'Workers').getByText('Repository builder')).toHaveCount(0);
  const projects = region(page, 'Projects');
  await expect(projects.getByRole('listitem')).toHaveCount(1);
  await expect(projects).toContainText(project.name);
  await expect(projects).not.toContainText(other.name);
  await expect(projects.getByRole('button', { name: 'New project', ...exact })).toHaveCount(0);
  // The checkouts list the folder of the project alone, and the active agents the project's own.
  await expect(region(page, 'Checkouts')).toContainText('/fixture/center-alpha');
  await expect(region(page, 'Checkouts')).not.toContainText('/fixture/center-beta');
  await expect(region(page, 'Active agents')).toContainText('Builder 42');
  await expect(region(page, 'Active agents')).not.toContainText('Beta builder 1');
  await expect(region(page, 'Active agents')).not.toContainText('Repository builder');
  await expect(region(page, 'Full runs')).toHaveCount(0);
  await page.screenshot({ path: test.info().outputPath('filtered.png') });
});

centerTest('usage and open requests follow the project filter and the whole repository', async ({ page, rig }, info) => {
  centerTest.skip(info.project.name === 'phone', 'The chip stands in the row of views, which the phone does not show.');
  await openCenter(page, rig);
  const usage = region(page, 'Usage by project');
  const total = usage.locator('.cc-fig .num');
  const names = usage.locator('.cc-shares a');
  const amounts = usage.locator('.cc-shares .num');
  const open = region(page, 'Open requests');
  await expect(total).toHaveText('12K');
  await expect(names).toHaveText([project.name]);
  await expect(amounts).toHaveText(['12K']);
  await expect(open.locator('.what')).toHaveText(['Alpha release date']);
  await expect(open.locator('.who')).toHaveText(['Builder 8 · Alpha team']);

  await closeFilter(page);
  await expect(total).toHaveText('52K');
  await expect(names).toHaveText([other.name, project.name]);
  await expect(amounts).toHaveText(['40K', '12K']);
  await expect(open.getByRole('listitem')).toHaveCount(2);
  await expect(open.getByRole('listitem').filter({ hasText: 'Alpha release date' })).toContainText(project.name);
  await expect(open.getByRole('listitem').filter({ hasText: 'Beta rollout region' })).toContainText(other.name);

  await goTo(page, `/p/${other.id}/center`);
  await expect(total).toHaveText('40K');
  await expect(names).toHaveText([other.name]);
  await expect(amounts).toHaveText(['40K']);
  await expect(open.locator('.what')).toHaveText(['Beta rollout region']);
  await expect(open.locator('.who')).toHaveText(['Beta builder 2 · Beta team']);

  await goTo(page, `/p/${archived.id}/center`);
  await expect(chipOf(page)).toContainText(archived.name);
  await expect(chipOf(page).getByRole('button')).toHaveCount(0);
  await expect(usage).toContainText('No recorded usage in the last 30 days');
  await expect(total).toHaveCount(0);
  await expect(names).toHaveCount(0);
  await expect(open.getByRole('listitem')).toHaveCount(0);
});

centerTest('closing the chip shows the whole repository with the repository agent, and the owner goes directly between projects', async ({ page, rig }, info) => {
  centerTest.skip(info.project.name === 'phone', 'The chip stands in the row of views, which the phone does not show.');
  await openCenter(page, rig);
  await closeFilter(page);
  await expect(chipOf(page)).toContainText('All of');
  await expect(chipOf(page)).toContainText(repository.name);
  await expect(region(page, 'Projects').getByRole('listitem')).toHaveCount(2);
  await expect(region(page, 'Projects').getByRole('button', { name: 'New project', ...exact })).toBeVisible();
  await expect(region(page, 'Workers').getByText('Beta builder 1')).toHaveCount(1);
  await expect(region(page, 'Workers').getByText('Repository builder')).toHaveCount(1);
  await expect(region(page, 'Active agents')).toContainText('Builder 42');
  await expect(region(page, 'Active agents')).toContainText('Beta builder 1');
  await expect(region(page, 'Active agents')).toContainText('Repository builder');
  await expect(region(page, 'Checkouts')).toContainText('/fixture/center-alpha');
  await expect(region(page, 'Checkouts')).toContainText('/fixture/center-beta');
  await expect(region(page, 'Full runs')).toBeVisible();
  await page.screenshot({ path: test.info().outputPath('whole.png') });

  // The whole repository stays while the owner looks at the project's other views, and the filter comes back with the chip.
  await page.goto(`${rig.websiteOrigin}/#${root}/agents`);
  await page.goto(`${rig.websiteOrigin}/#${root}/center`);
  await expect(chipOf(page)).toContainText('All of');
  await chipOf(page).click();
  await expect(chipOf(page)).toContainText('Filtering for');

  // Moving straight to another project ends arrangement and starts that project filtered.
  await closeFilter(page);
  await widgetMenu(page, 'Arrange widgets');
  await expect(page.getByRole('button', { name: 'Done', ...exact })).toBeVisible();
  await expect(chipOf(page)).toHaveCount(0);
  await goTo(page, `/p/${other.id}/center`);
  await expect(chipOf(page)).toContainText('Filtering for');
  await expect(chipOf(page)).toContainText(other.name);
  await expect(page.getByRole('button', { name: /^Widgets/ })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Done', ...exact })).toHaveCount(0);
  await expect(region(page, 'Projects').getByRole('listitem')).toHaveCount(1);
  await expect(region(page, 'Workers').locator('.cc-row strong')).toHaveText(['Beta builder 1', 'Beta builder 2']);
  await expect(region(page, 'Checkouts')).toContainText('/fixture/center-beta');
  await expect(region(page, 'Checkouts')).not.toContainText('/fixture/center-alpha');
  await expect(region(page, 'Active agents')).not.toContainText('Builder 42');
  await goTo(page, `${root}/center`);
  await expect(chipOf(page)).toContainText(project.name);
  await expect(region(page, 'Workers').getByText('Beta builder 1')).toHaveCount(0);

  // Leaving the repository's projects and coming back restores the filter.
  await closeFilter(page);
  await page.goto(`${rig.websiteOrigin}/#/r/${repository.id}`);
  await expect(chipOf(page)).toHaveCount(0);
  await page.goto(`${rig.websiteOrigin}/#${root}/center`);
  await expect(chipOf(page)).toContainText('Filtering for');
});

centerTest('hiding, restoring and arranging widgets holds in both scopes and after a reload', async ({ page, rig }, info) => {
  centerTest.skip(info.project.name === 'phone', 'The widget menu stands in the row of views, which the phone does not show.');
  await openCenter(page, rig);

  // Hide a widget while filtered: it stays hidden on the whole repository and after a reload.
  await widgetMenu(page, 'Checkouts');
  await expect(region(page, 'Checkouts')).toHaveCount(0);
  await closeFilter(page);
  await expect(region(page, 'Checkouts')).toHaveCount(0);
  await openCenter(page, rig, true);
  await expect(region(page, 'Checkouts')).toHaveCount(0);
  await expect(chipOf(page)).toContainText('Filtering for');

  // Restore it from the whole repository: it is back when filtered.
  await closeFilter(page);
  await widgetMenu(page, 'Checkouts');
  await expect(region(page, 'Checkouts')).toBeVisible();
  await chipOf(page).click();
  await expect(region(page, 'Checkouts')).toBeVisible();

  // Arrange: move the first widget later. The order holds in the whole repository and after a reload.
  const first = await grid(page).first().getAttribute('aria-label');
  await widgetMenu(page, 'Arrange widgets');
  await page.getByRole('button', { name: `Move ${first} later`, ...exact }).click();
  await page.getByRole('button', { name: 'Done', ...exact }).click();
  await expect(grid(page).first()).not.toHaveAttribute('aria-label', first!);
  const moved = await grid(page).first().getAttribute('aria-label');
  await closeFilter(page);
  await expect(grid(page).first()).toHaveAttribute('aria-label', moved!);
  await openCenter(page, rig, true);
  await expect(grid(page).first()).toHaveAttribute('aria-label', moved!);
  await closeFilter(page);
  await expect(grid(page).first()).toHaveAttribute('aria-label', moved!);

  // Reset the layout: the first widget is the first again, in both scopes.
  await widgetMenu(page, 'Reset layout');
  await expect(grid(page).first()).toHaveAttribute('aria-label', first!);
  await chipOf(page).click();
  await expect(grid(page).first()).toHaveAttribute('aria-label', first!);
});

centerTest('a placed add-on keeps its size and repository scope with the project filter on and off', async ({ page, rig }, info) => {
  centerTest.skip(info.project.name === 'phone', 'The filter stands in the desktop tab row.');
  await desktopAddons(page);
  await page.addInitScript(() => localStorage.setItem('lgtm-mock:projectCenter', JSON.stringify([
    { widget: 'board/projects', size: 'L', columns: 9, height: 260 },
  ])));
  await openCenter(page, rig);
  const roster = region(page, 'Repository roster');
  for (const filtered of [true, false]) {
    if (!filtered) await closeFilter(page);
    await expect(grid(page).first()).toHaveAttribute('aria-label', 'Repository roster');
    await expect(roster).toHaveCSS('height', '260px');
    await expect(roster.locator('.hc-list')).toContainText(project.name);
    await expect(roster.locator('.hc-list')).toContainText(other.name);
    await expect(roster).not.toContainText(archived.name);
    await page.getByRole('button', { name: /^Widgets/ }).click();
    await expect(page.getByText('Unavailable widget', exact)).toHaveCount(0);
    await expect(page.getByText('Home requests', exact)).toHaveCount(0);
    await page.getByRole('menuitemradio', { name: 'Repository roster', ...exact }).click();
    await expect(roster).toHaveCount(0);
    await widgetMenu(page, 'Repository roster');
    await expect(roster).toBeVisible();
  }
  await widgetMenu(page, 'Reset layout');
  await expect(roster).toHaveCount(0);
  await widgetMenu(page, 'Repository roster');
  await expect(roster.locator('.hc-list')).toContainText(project.name);
});
