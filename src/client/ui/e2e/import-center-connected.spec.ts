// These cases use the connected project router. They deliberately supply no import request identifier.
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ArchitectureItemKind, ArchitectureJobStage, ArchitectureJobState, ArchitectureService } from '@lgtm/api/architecture';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { RequestService } from '@lgtm/api/requests';
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { SessionService } from '@lgtm/api/session';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const step = (page: Page, name: string) => page.getByRole('list', { name: 'Import steps' })
  .getByRole('button', { name: new RegExp('^\\d?\\s*' + name) });
const untilClosed = (signal: AbortSignal) => new Promise<void>(resolve => {
  if (signal.aborted) resolve();
  else signal.addEventListener('abort', () => resolve(), { once: true });
});

const scenarios = [
  { id: 'delivered', phase: 'handover', products: true },
  { id: 'single', phase: 'import' },
  { id: 'recovering', phase: 'import' },
  { id: 'headless', phase: 'define' },
  { id: 'finished', phase: 'define', products: true },
  { id: 'confirmed', phase: 'define', products: true },
  { id: 'report-only', phase: 'define' },
  { id: 'cancelled', phase: 'define', products: false },
  { id: 'gap', phase: 'define', products: true, extra: true },
  { id: 'interrupted', phase: 'define', products: true, extra: false },
  { id: 'failed', phase: 'define' },
  { id: 'stopped', phase: 'define' },
  { id: 'renewing', phase: 'define' },
  ...['partial', 'blocked', 'interrupted', 'failed'].map(state => ({ id: 'map-' + state, phase: 'define', products: true })),
  { id: 'live', phase: 'define', products: false },
  { id: 'saved', phase: 'define', products: true },
];
const fixture = test.extend<{ connected: { origin: string; architecture: ReturnType<typeof architectureWatch>; reconnect: () => void } }>({
  connected: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const architecture = architectureWatch();
    const online = Promise.withResolvers<void>();
    // The project and board watches can occupy every HTTP/1.1 connection
    // before the Architecture watch starts. Multiplex them as the stack does.
    const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, ArchitectureService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        const host = { id: 'client', name: 'Machine', state: RunnerState.ONLINE };
        const recovering = { id: 'drawing', name: 'Drawing runner', state: RunnerState.OFFLINE };
        yield { change: { case: 'all', value: { runners: [host, recovering] } } };
        await Promise.race([untilClosed(signal), online.promise]);
        if (signal.aborted) return;
        yield { change: { case: 'all', value: { runners: [host, { ...recovering, state: RunnerState.ONLINE }] } } };
        await untilClosed(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [{
          id: 'repo', name: 'Demo', mainBranch: 'main', folders: [{ id: 'folder', runnerId: 'client', resolvedPath: '/fixture' }],
        }] } } };
        await untilClosed(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        const projects = scenarios.map(({ id, products, extra }) => ({
          id, name: 'Import ' + id, runnerId: id === 'recovering' ? 'drawing' : 'client', repositoryId: 'repo', folderId: 'folder', leadAgentId: 'lead-' + id,
          kind: ProjectKind.IMPORT, importScopeReady: id === 'confirmed',
          ...(['finished', 'confirmed'].includes(id) && { settings: { importExtras: {} } }),
          importDiscoverySettled: id !== 'failed' && id !== 'live' && !id.startsWith('map-'),
          importFinalized: id !== 'failed' && id !== 'live' && !id.startsWith('map-'),
          importDiscovery: [
            { part: 'products', state: id === 'failed' ? 'pending' : 'reported', singleProduct: id === 'headless' },
            ...(id === 'live' ? [{ part: 'dependencies', state: 'working' }, { part: 'interface', state: 'reported' }, { part: 'tests', state: 'working' }] : []),
            { part: 'architecture', state: id === 'live' ? 'working' : id.startsWith('map-') ? id.slice(4) : 'mapped', jobId: id === 'live' || id === 'saved' ? 'scan' : '' },
          ],
          importChoices: [
            ...(products === undefined ? [] : [{ kind: 'products', answered: products, productLabels: ['Shop', 'Admin'] }]),
            ...(extra === undefined ? [] : [{ kind: 'coverage', answered: extra }]),
          ],
        }));
        yield { change: { case: 'all', value: { projects } } };
        await untilClosed(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        const agents = scenarios.map(({ id }) => ({
          id: 'lead-' + id, projectId: id, name: 'Import lead', runnerId: 'client', role: AgentRole.PROJECT_LEAD,
          harness: 'claude', state: id === 'failed' ? AgentState.FAILED : ['stopped', 'renewing'].includes(id) ? AgentState.STOPPED : AgentState.IDLE, threadRevision: 1n,
          renewingSignIn: id === 'renewing',
        }));
        yield { change: { case: 'all', value: { agents } } };
        await untilClosed(signal);
      });
      router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) {
        const stages = scenarios.map(({ id, phase }) => ({ id, phaseId: phase }));
        yield { change: { case: 'all', value: { stages } } };
        await untilClosed(signal);
      });
      controlledAgentWatch(WorkService.method.watchSprints).register(router);
      controlledAgentWatch(WorkService.method.watchTasks).register(router);
      controlledAgentWatch(WorkService.method.watchTeams).register(router);
      controlledAgentWatch(WorkService.method.watchChannels).register(router);
      controlledAgentWatch(WorkService.method.watchPosts).register(router);
      controlledAgentWatch(AgentService.method.watchThread).register(router);
      controlledAgentWatch(AgentService.method.watchHarnessChoices).register(router);
      router.rpc(RequestService.method.getImportExtrasInventory, ({ projectId }) => ({
        inventory: { repositoryGuide: projectId === 'confirmed' ? 'The committed guide.' : '' },
      }));
      router.rpc(WorkService.method.getWorkflow, () => ({ workflow: { phases: [{ id: 'define', first: true }] } }));
      architecture.register(router);
      let summaries = 0;
      let boards = 0;
      router.rpc(ArchitectureService.method.getArchitectureGraph, ({ graphId }) => {
        if (graphId === 'retry' && ++summaries === 1) throw new Error('Summary still publishing');
        return { graph: { info: { id: graphId }, packageCount: 37, toolchains: ['Go', 'pnpm'] } };
      });
      router.rpc(ArchitectureService.method.getArchitectureBoard, ({ graphId }) => {
        if (graphId === 'lost' || (graphId === 'retry' && ++boards < 3)) throw new Error('Scan unavailable');
        return { board: { graphId, focus: { id: 'sys', label: 'Demo', kind: ArchitectureItemKind.SYSTEM },
          cards: [{ id: 'a:api', label: graphId === 'manual' ? 'Unrelated map' : 'Checkout server', kind: ArchitectureItemKind.AREA }] } };
      });
    } });
    try {
      await page.addInitScript(origin => localStorage.setItem('lgtm:server', origin), peer.origin);
      await use({ origin: web.origin, architecture, reconnect: online.resolve });
    } finally {
      await peer.stop();
      await web.stop();
    }
  },
});
fixture.use({ ignoreHTTPSErrors: true });

function architectureWatch() { return controlledAgentWatch(ArchitectureService.method.watchArchitecture); }

fixture('a delivered import reopens from its phase and keeps every reached address in browser history', async ({ page, connected }) => {
  const base = connected.origin + '/#/p/delivered/center';
  await page.goto(base);
  await expect(step(page, 'Import')).toHaveAttribute('aria-current', 'step');
  await expect(page.locator('.mc-talk')).toBeVisible();
  await step(page, 'Discover').click();
  await expect(page.locator('.mc-talk')).toHaveCount(0);
  await expect(page.locator('.ic-nav .tab').first()).toHaveText('Import center');
  await expect(page.locator('.ic-nav .tab')).toHaveCount(8);
  await expect(page).toHaveURL(base + '/discover');
  await page.getByRole('button', { name: 'Choose products', exact: true }).click();
  await expect(page).toHaveURL(base + '/products');
  await page.reload();
  await expect(step(page, 'Products')).toHaveAttribute('aria-current', 'step');
  await step(page, 'Extras').click();
  await expect(page).toHaveURL(base + '/extras');
  await step(page, 'Import').click();
  await expect(page).toHaveURL(base + '/import');
  await page.goBack();
  await expect(step(page, 'Extras')).toHaveAttribute('aria-current', 'step');
  await page.goForward();
  await expect(step(page, 'Import')).toHaveAttribute('aria-current', 'step');
  await page.goto('about:blank');
  await page.goto(base + '/extras');
  await expect(step(page, 'Extras')).toHaveAttribute('aria-current', 'step');
  await expect(page).toHaveURL(base + '/extras');
});

fixture('skips, cancellations and gaps use the project snapshot after old requests expire', async ({ page, connected }) => {
  const base = connected.origin + '/#/p/';
  await page.goto(base + 'single/center/products');
  await expect(page).toHaveURL(base + 'single/center/import');
  await expect(step(page, 'Products')).toBeDisabled();
  await page.goto(base + 'report-only/center/products');
  await expect(step(page, 'Discover')).toHaveAttribute('aria-current', 'step');
  await expect(step(page, 'Extras')).toBeDisabled();
  await expect(step(page, 'Products')).not.toContainText('Skipped');
  await expect(page).toHaveURL(base + 'report-only/center/products');
  await page.goto(base + 'headless/center/discover');
  await expect(step(page, 'Products')).toBeDisabled();
  await expect(page.locator('.dc-next .primary')).toHaveText('Extras');
  await page.locator('.dc-next').getByRole('button', { name: 'Extras' }).click();
  await expect(page).toHaveURL(base + 'headless/center/extras');
  for (const id of ['finished', 'confirmed']) {
    // The saved choice opens the Import step, where the lead writes the deliverables.
    await page.goto(base + id + '/center');
    await expect(step(page, 'Import')).toHaveAttribute('aria-current', 'step');
    await page.goto(base + id + '/center/extras');
    await expect(page.locator('.ex-foot')).toContainText(id === 'finished' ? 'Import requirements saved.' : 'The requirements are ready for approval.');
    // The expired request leaves only candidate names. The inventory confirms the guide independently.
    const items = page.locator('.ex-done li');
    await expect(items).toHaveText(id === 'confirmed' ? ['Architecture map', 'Repository guide', 'Workspace on Machine']
      : ['Architecture map', 'Workspace on Machine']);
    const review = page.locator('.ex-foot').getByRole('button', { name: 'Review deliverables', exact: true });
    if (id === 'confirmed') {
      await expect(review).toBeEnabled();
      await review.click();
      await expect(page).toHaveURL(base + id + '/deliverables');
    } else {
      await expect(review).toHaveCount(0);
    }
  }
  for (const id of ['cancelled', 'gap', 'interrupted']) {
    await page.goto(base + id + '/center/import');
    await expect(page).toHaveURL(base + id + '/center/' + (id === 'cancelled' ? 'products' : 'extras'));
    await expect(step(page, 'Import')).toBeDisabled();
  }
  for (const state of ['partial', 'failed', 'blocked', 'interrupted']) {
    // The products question of an earlier order was answered, and the import still waits for its map.
    await page.goto(base + 'map-' + state + '/center/extras');
    await expect(page).toHaveURL(base + 'map-' + state + '/center/discover');
    for (const later of ['Products', 'Extras', 'Import']) await expect(step(page, later)).toBeDisabled();
    const open = page.locator('.dc-panel [data-part="architecture"]');
    await expect(open.getByRole('button')).toHaveText(['Restart', 'Skip']);
    await expect(page.getByRole('heading', { name: 'The map of Demo is incomplete' })).toBeVisible();
    await expect(open).toHaveAttribute('data-state', state);
    await expect(page.getByText('Basic import complete')).toHaveCount(0);
  }
  await page.goto(base + 'stopped/center');
  await expect(page.getByRole('heading', { name: 'Discovery stopped for Demo' })).toBeVisible();
  await page.goto(base + 'failed/center/unknown');
  await expect(page).toHaveURL(base + 'failed/center/discover');
  await expect(page.getByRole('heading', { name: 'Discovery stopped for Demo' })).toBeVisible();
  await expect(page.locator('.dc-head').getByRole('progressbar')).toHaveCount(0);
  await expect(page.locator('.ic-status')).toContainText('Import stopped · Machine: The agent errored.');
  await expect(page.locator('.ic-status').getByRole('button', { name: 'Resume', exact: true })).toBeVisible();
  // The lead's conversation opens where both halves fit, and the owner can close it.
  const wide = page.viewportSize()!.width > 1100;
  await expect(page.locator('.mc-talk')).toHaveCount(wide ? 1 : 0);
  await page.getByRole('button', { name: 'Import lead', exact: true }).click();
  await expect(page.locator('.mc-talk')).toHaveCount(wide ? 0 : 1);
  // A lead that waits for the check of its new sign-in starts again by itself.
  await page.goto(base + 'renewing/center/discover');
  await expect(page.locator('.ic-status')).toHaveText('Import in progress');
  await expect(page.getByRole('heading', { name: 'Discovery stopped for Demo' })).toHaveCount(0);
  await expect(page.locator('.mc-talk')).toHaveCount(0);
});

fixture('the live board follows the assignment through publication and a newer manual run', async ({ page, connected }) => {
  await page.goto(connected.origin + '/#/p/live/center');
  await expect.poll(() => connected.architecture.attempts.length).toBeGreaterThan(0);
  const watch = connected.architecture.attempts.at(-1)!;
  const graph = { id: 'manual', jobId: 'other', rootId: 'sys', repositoryId: 'repo' };
  const own = { ...graph, id: 'own', jobId: 'scan' };
  const job = { id: 'scan', state: ArchitectureJobState.RUNNING, filesDone: 42, filesTotal: 99 };
  watch.send({ change: { case: 'all', value: { states: [{ repositoryId: 'repo', graph, job }] } } });
  const part = page.locator('.dc-part[data-part="architecture"]');
  await expect(part).toContainText('Working');
  await expect(part.getByRole('progressbar')).toHaveCount(0);
  await expect(page.locator('.dc-map [data-card]')).toHaveCount(2);
  await expect(page.locator('.dc-map')).not.toContainText('Unrelated map');
  const files = [{ path: 'cmd/main.go', entryPoint: true, imports: ['net/http'] }];
  watch.send({ change: { case: 'saved', value: { repositoryId: 'repo', graph, job: { ...job, preview: { files } } } } });
  await expect(page.locator('.dc-map')).toContainText('cmd/main.go');
  await expect(page.locator('.dc-map [data-link]')).toHaveCount(1);
  await expect(page.locator('.dc-parts a', { hasText: 'Architecture' })).toHaveCount(0);
  const more = [...files, { path: 'api/router.go', imports: ['encoding/json'] }];
  watch.send({ change: { case: 'saved', value: { repositoryId: 'repo', graph, job: { ...job, preview: { files: more } } } } });
  await expect(page.locator('.dc-map [data-card]')).toHaveCount(4);
  await expect(page.locator('.dc-map [data-link]')).toHaveCount(2);
  const describing = { ...job, filesDone: 99, stage: ArchitectureJobStage.DESCRIBING, descriptionsDone: 21, descriptionsRequired: 300 };
  watch.send({ change: { case: 'saved', value: { repositoryId: 'repo', graph: own, job: describing } } });
  await expect(page.locator('.dc-map')).toContainText('Checkout server');
  await expect(part).toContainText('21 of 300');
  await expect(part).toContainText('Describing important files and routes');
  await expect(part.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '21');
  await expect(part.getByRole('progressbar')).toHaveAttribute('aria-valuemax', '300');
  const progress = page.getByRole('region', { name: 'Progress', exact: true });
  await expect(progress).toContainText('2 of 6 done');
  await expect(progress.getByRole('listitem')).toHaveText([
    'ProductsReport ready', 'Screens and designReport ready', 'DependenciesWorking', 'Test suitesWorking',
    'Architecture21 of 300Describing important files and routes', 'FinalizeWaiting',
  ]);
  await expect(progress.getByRole('progressbar')).toHaveCount(2);
  await expect(page.locator('.dc-next')).not.toContainText('Basic import complete');
  if (page.viewportSize()!.width === 1440) {
    for (const colorScheme of ['dark', 'light'] as const) {
      await page.emulateMedia({ colorScheme });
      await expect(page.locator('html')).toHaveAttribute('data-theme', colorScheme);
      await expect(progress).toBeInViewport({ ratio: 0.99 });
      expect(await progress.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    }
  }
  watch.send({ change: { case: 'saved', value: { repositoryId: 'repo', graph, history: [own], job: { ...describing, id: 'other' } } } });
  await expect(part.getByRole('progressbar')).toHaveCount(0);
  await expect(part).toContainText('Working');
  await expect(page.locator('.dc-map')).toContainText('Checkout server');
});

fixture('Discover retries the same board and summary and retires the link when history expires', async ({ page, connected }) => {
  await page.goto(connected.origin + '/#/p/saved/center/discover');
  await expect.poll(() => connected.architecture.attempts.length).toBeGreaterThan(0);
  const watch = connected.architecture.attempts.at(-1)!;
  const graph = { id: 'manual', jobId: 'other', rootId: 'sys', repositoryId: 'repo' };
  const own = { ...graph, id: 'retry', jobId: 'scan' };
  const saved = page.getByText('Basic import complete', { exact: true });
  const link = page.locator('.dc-parts').getByRole('link', { name: 'Architecture', exact: true });
  watch.send({ change: { case: 'all', value: { states: [{ repositoryId: 'repo', graph, history: [own] }] } } });
  await expect(page.locator('.dc-map')).toContainText('Checkout server');
  await expect(saved).toBeVisible();
  await expect(link).toHaveAttribute('href', /graph=retry/);
  await expect(page.locator('.dc-count', { hasText: 'Packages' })).toContainText('37');
  await expect(page.locator('.dc-tools .dc-tag')).toHaveText(['Go', 'pnpm']);
  watch.send({ change: { case: 'saved', value: { repositoryId: 'repo', graph, history: [{ ...own, id: 'lost' }] } } });
  await expect(page.locator('.dc-map')).toContainText('The map is unavailable.');
  await expect(saved).toHaveCount(0);
  await expect(link).toHaveCount(0);
  watch.send({ change: { case: 'saved', value: { repositoryId: 'repo', graph } } });
  await expect(page.locator('.dc-map')).not.toContainText('Unrelated map');
  await expect(link).toHaveCount(0);
});

fixture('a disconnected runner resumes without changing the active import step', async ({ page, connected }) => {
  await page.goto(connected.origin + '/#/p/recovering/center/import');
  await expect(page.locator('.ic-status')).toContainText('Drawing runner is disconnected.');
  await expect(step(page, 'Import')).toHaveAttribute('aria-current', 'step');
  connected.reconnect();
  await expect(page.locator('.ic-status')).toHaveText('Import in progress');
  await expect(step(page, 'Import')).toHaveAttribute('aria-current', 'step');
});
