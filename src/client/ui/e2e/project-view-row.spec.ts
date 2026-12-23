// The row of views above a project (website batch 4 of the triage of 2026-12-01).
//
// - Issue 1592: on a server the row holds its views, and every view fits the window down to 1000 pixels. The Agents
//   roster joined the row on 2026-12-04 (final gaps design, rule 3), so a server with work records shows eleven views.
// - Issue 1619: the row is a navigation of links, with the open view as the current page, not a list of tabs.
// - Issue 1553: a tooltip of an element in the row is drawn whole, below the row, and not cut by the row.
// - Issue 1595: a page outside a project names itself in the browser's tab and history.
//
// The website is the real build. A fixture server answers the watches that a project needs.
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { ActionRole, ActionService, RunState } from '@lgtm/api/actions';
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';
import { openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

const exact = { exact: true };
const machine = { id: 'row-machine', name: 'Row machine', state: RunnerState.ONLINE, agentLimit: 4 };
const folder = { id: 'row-folder', runnerId: machine.id, resolvedPath: '/fixture/row' };
const repository = { id: 'row-repo', name: 'Row repository', letters: 'ZX', folders: [folder] };
const project = { id: 'row-project', name: 'Row project', code: 'B07', leadAgentId: 'row-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const root = `/p/${project.id}`;

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  // The board, the message board and the lead's thread are watched and stay quiet.
  const quiet = [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts, AgentService.method.watchThread]
    .map((method) => controlledAgentWatch(method));
  // The page holds about ten watches, so the fixture speaks HTTP/2 as the stack does.
  return serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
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
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [lead] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      for (const endpoint of quiet) endpoint.register(router);
    },
  });
}

const rowTest = test.extend<{ site: string }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use(web.origin);
      } finally {
        await server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
rowTest.use({ ignoreHTTPSErrors: true });

const views = (page: Page) => page.getByRole('navigation', { name: 'Project views', ...exact });
// The row and its views by their names and classes, so that a check of the row's width, its tooltips or the title
// does not depend on the row's role.
const row = (page: Page) => page.locator('[aria-label="Project views"]');
const view = (page: Page, name: string) => row(page).locator('.tab').filter({ hasText: new RegExp(`^${name}$`) });

async function openBoard(page: Page, site: string) {
  await page.goto(`${site}/#${root}/board`);
  await expect(view(page, 'Board')).toBeVisible();
}

rowTest('project settings show the repository letters and project code from the server', async ({ page, site }) => {
  await page.goto(`${site}/#${root}/settings`);
  await expect(page.getByText('ZX-B07', exact)).toBeVisible();
});

rowTest('every view of a project on a server fits the row from 1000 pixels up', async ({ page, site }, info) => {
  rowTest.skip(info.project.name === 'phone', 'A phone scrolls the row on purpose; the issue is about windows of 1000 pixels and wider.');
  await openBoard(page, site);
  await expect(row(page).locator('.tab')).toHaveCount(11);
  for (const width of [1000, 1100, 1180, 1280, 1440]) {
    await page.setViewportSize({ width, height: 800 });
    await expect.poll(() => row(page).evaluate((row) => row.scrollWidth - row.clientWidth),
      `At ${width} pixels the row holds every view without scrolling.`).toBeLessThanOrEqual(0);
  }
});

rowTest('the row of views is a navigation whose open view is the current page', async ({ page, site }, info) => {
  rowTest.skip(info.project.name === 'phone', 'The phone draws the same row; the desktop run covers its roles.');
  await openBoard(page, site);
  await expect(page.getByRole('tablist', { name: 'Project views', ...exact })).toHaveCount(0);
  await expect(views(page).getByRole('tab')).toHaveCount(0);
  await expect(views(page).getByRole('link', { name: 'Board', ...exact })).toHaveAttribute('aria-current', 'page');
  await expect(views(page).locator('[aria-current="page"]')).toHaveCount(1);
  // The row also holds the button that shows and hides the conversation.
  await expect(views(page).getByRole('button', { name: /the conversation with the project lead$/ })).toBeVisible();
  await views(page).getByRole('link', { name: 'Git', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/git$`));
  await expect(views(page).getByRole('link', { name: 'Git', ...exact })).toHaveAttribute('aria-current', 'page');
  await expect(views(page).getByRole('link', { name: 'Board', ...exact })).not.toHaveAttribute('aria-current', /./);
});

rowTest('a tooltip in the row of views shows whole, below the row and inside the window', async ({ page, site }, info) => {
  rowTest.skip(info.project.name === 'phone', 'A phone has no pointer that hovers.');
  // At 1180 pixels the Command center's tab shows only its icon, so its name is a tooltip.
  await page.setViewportSize({ width: 1180, height: 800 });
  await openBoard(page, site);
  const center = view(page, 'Command center');
  await center.hover();
  const tip = page.locator('.row-tip');
  await expect(tip).toBeVisible();
  await expect(tip).toHaveText('Command center');
  const bar = (await row(page).boundingBox())!;
  const box = (await tip.boundingBox())!;
  expect(box.height, 'The tooltip is not cut to a thin line.').toBeGreaterThan(14);
  expect(box.y, 'The tooltip opens below the row.').toBeGreaterThanOrEqual(bar.y + bar.height);
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(1180);
  // Moving away hides it.
  await page.mouse.move(600, 600);
  await expect(tip).toBeHidden();
  // A wide window shows the tab's name, so the tab needs no tooltip there.
  await page.setViewportSize({ width: 1440, height: 800 });
  await view(page, 'Board').hover();
  await center.hover();
  await page.waitForTimeout(500);
  await expect(tip).toBeHidden();
});

const failedRunTest = studioTest(() => workspace({ services: [ActionService] }).set(ActionService.method.watchActionRuns, [{
  id: 'full-run', path: '.github/workflows/full.yml', name: 'Full run', state: RunState.FAILED, role: ActionRole.FULL_RUN,
  branch: 'feature/console', runnerId: 'studio', createdAt: timestampFromMs(Date.now()), endedAt: timestampFromMs(Date.now()),
}]));
failedRunTest.use({ ignoreHTTPSErrors: true });

failedRunTest('a tooltip at the end of the row is drawn whole', async ({ page, studio }, info) => {
  failedRunTest.skip(info.project.name === 'phone', 'A phone has no pointer that hovers.');
  await openStudio(page, studio, '/p/console/board');
  await page.setViewportSize({ width: 880, height: 800 });
  await row(page).getByRole('img', { name: 'The last full run failed', ...exact }).hover();
  const tip = page.locator('.row-tip');
  await expect(tip).toBeVisible();
  await expect(tip).toHaveText('The last full run failed');
  const bar = (await row(page).boundingBox())!;
  const box = (await tip.boundingBox())!;
  const width = page.viewportSize()!.width;
  expect(box.height).toBeGreaterThan(14);
  expect(box.y).toBeGreaterThanOrEqual(bar.y + bar.height);
  expect(box.x + box.width, 'A tooltip at the end of the row stays inside the window.').toBeLessThanOrEqual(width);
});

rowTest('a page outside a project names itself in the browser', async ({ page, site }, info) => {
  rowTest.skip(info.project.name === 'phone', 'The title does not depend on the width.');
  await openBoard(page, site);
  await expect(page).toHaveTitle('Board · Row project · LGTM Studio');
  for (const [path, title] of [['/home', 'Home'], ['/projects', 'All projects'], ['/machines', 'Machines'], ['/harnesses', 'Harnesses'], ['/settings', 'Service settings']]) {
    await page.evaluate((to) => { location.hash = to; }, path);
    await expect(page, `The page at ${path} names itself.`).toHaveTitle(`${title} · LGTM Studio`);
  }
});
