import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, ThreadItemKind, ToolKind, ToolStatus, type ThreadItemSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { RequestOutcome, RequestService, RequestState } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { expect, type Locator, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite } from './support/repository-server';
import { goTo, openStudio, studioTest, type StudioSite } from './support/studio/server';
import { workspace } from './support/studio/workspace';

type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const lead = 'console-lead';
const peer = 'threads-lead';
const chat = '/p/console/conversation/' + lead;
const leadColumn = '/p/console/center';
const side = '/p/console/conversation/' + peer;
const toggle = (page: Page) => page.getByRole('button', { name: /^(Show|Hide) the conversation with/i });
const layoutRoots = (page: Page) => page.locator('[data-thread-layout]');

const test = studioTest(() => workspace());
test.use({ ignoreHTTPSErrors: true });

async function allowOrigins(page: Page, origins: string[]) {
  await page.route('**/*', (route) => origins.includes(new URL(route.request().url()).origin) ? route.continue() : route.abort());
}

const textItem = (number: number, value: string): Item => ({
  id: String(number), number: BigInt(number), turn: BigInt(number), threadRevision: BigInt(number), beganAt: timestampFromMs(Date.now()),
  kind: number % 2 === 1 ? ThreadItemKind.USER : ThreadItemKind.AGENT, content: { case: 'text', value },
}) as Item;

function messages(from = 1, count = 44): Item[] {
  return Array.from({ length: count }, (_, index) =>
    textItem(from + index, 'Conversation message ' + (from + index) + '. This message gives the conversation enough height to scroll.'));
}

const textOf = (item: Item) => item.content!.value as string;

/** Opens a page whose thread watch holds these items. The agents start at revision zero, so any window is current. */
async function openThread(page: Page, studio: StudioSite, path: string, items: Item[]) {
  for (const id of [lead, peer]) studio.server.change(AgentService.method.watchAgents, id, { threadRevision: 0n });
  studio.server.set(AgentService.method.watchThread, items);
  await openStudio(page, studio, path);
  if (path === chat) return;
  await expect(toggle(page)).toBeVisible();
  const show = page.getByRole('button', { name: /^Show the conversation with/i });
  if (await show.isVisible()) await show.click();
}

async function checkLayout(page: Page, thread: Locator, layout: 'column' | 'page') {
  await expect(thread).toBeVisible();
  await expect.soft(layoutRoots(page), 'The screen has one thread root.').toHaveCount(1, { timeout: 2_000 });
  await expect.soft(thread, 'The root identifies its layout.').toHaveAttribute('data-thread-layout', layout, { timeout: 2_000 });
}

const gap = (thread: Locator) => thread.evaluate((box) => box.scrollHeight - box.clientHeight - box.scrollTop);
const top = (thread: Locator) => thread.evaluate((box) => box.scrollTop);

async function moveFromEnd(thread: Locator, pixels: number) {
  await thread.evaluate((box, distance) => {
    box.scrollTo({ top: box.scrollHeight - box.clientHeight - distance, behavior: 'instant' });
  }, pixels);
  await expect.poll(() => gap(thread)).toBeCloseTo(pixels, 0);
  await paint(thread);
}

async function paint(thread: Locator) {
  await thread.evaluate(async () => {
    for (let frame = 0; frame < 4; frame++) {
      await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
    }
  });
}

async function checkScroll(page: Page, thread: Locator, append: (item: Item) => Promise<void>) {
  const close = { timeout: 2_500 };
  const latest = page.getByRole('button', { name: 'Latest', ...exact });
  const atEnd = (message: string) => expect.poll(() => gap(thread), { message, ...close }).toBeLessThanOrEqual(1);
  const add = async (number: number) => {
    const item = messages(number, 1)[0]!;
    await append(item);
    await expect(thread.getByText(textOf(item), exact)).toBeVisible();
  };

  await atEnd('A new thread opens at the end.');
  await add(45);
  await atEnd('A new message is followed at the end.');
  await thread.hover();
  await page.mouse.wheel(0, -8);
  await expect.poll(() => gap(thread)).toBeGreaterThan(1);
  await paint(thread);
  const reading = await top(thread);
  await add(46);
  await paint(thread);
  expect(await top(thread), 'Small upward scrolls survive live updates.').toBe(reading);
  await expect(latest).toBeVisible(close);

  await moveFromEnd(thread, 70);
  const away = await top(thread);
  await add(47);
  await paint(thread);
  expect.soft(await top(thread), 'A new message leaves the reader at the same position beyond 60 pixels.').toBe(away);
  await moveFromEnd(thread, 240);
  await expect(latest, 'Latest appears when the reader is away.').toBeVisible(close);
  await latest.click();
  await atEnd('Latest returns the reader to the end.');
  await expect(latest).toBeHidden();

  const height = await thread.evaluate((box) => box.clientHeight);
  const viewport = page.viewportSize()!;
  await page.setViewportSize({ ...viewport, height: viewport.height - 150 });
  await expect.poll(() => thread.evaluate((box) => box.clientHeight)).toBeLessThan(height);
  await atEnd('The last message stays in view when the thread box gets shorter.');
}

test('thread unit 3 follows new items and stays at the end through a resize in the centred Chat screen', async ({ page, studio }) => {
  await openThread(page, studio, chat, messages());
  const thread = page.locator('.thread');
  await checkLayout(page, thread, 'page');
  await expect(thread).toHaveClass(/\bcenter\b/);
  await checkScroll(page, thread, async (item) => studio.server.save(AgentService.method.watchThread, item as { id: string }));
});

test('thread unit 3 opens exactly one page thread in the side panel', async ({ page, studio }) => {
  const items = messages();
  await openThread(page, studio, side, items);
  const thread = page.locator('.mc-talk .thread');
  await expect(thread.getByText(textOf(items[0]!), exact)).toBeVisible();
  await checkLayout(page, thread, 'page');
});

test('thread unit 3 focuses the request in the Chat address and resumes following after Latest', async ({ page, studio }) => {
  const title = 'The question from the address';
  studio.server.set(RequestService.method.watchRequests, [{
    id: 'chosen-question', projectId: 'console', agentId: lead, runnerId: 'studio', state: RequestState.CLOSED,
    outcome: RequestOutcome.ANSWERED, askedAt: timestampFromMs(Date.now()), closedAt: timestampFromMs(Date.now()), threadItem: 9n,
    body: { case: 'question', value: { message: title, questions: [] } },
  }]);
  const items = messages();
  items[8] = { id: '9', number: 9n, turn: 9n, threadRevision: 9n, kind: ThreadItemKind.REQUEST, requestId: 'chosen-question' } as Item;
  await openThread(page, studio, chat, items);
  await goTo(page, chat + '?req=chosen-question');
  const thread = page.locator('.thread');
  const request = thread.getByRole('region', { name: 'Answered: ' + title, ...exact });
  await expect(request).toBeFocused();
  await expect(request).toBeInViewport();
  await expect.poll(() => gap(thread)).toBeGreaterThan(200);
  const latest = page.getByRole('button', { name: 'Latest', ...exact });
  await expect(latest).toBeVisible();
  await latest.click();
  await expect.poll(() => gap(thread)).toBeLessThanOrEqual(1);
  await expect(latest).toBeHidden();
  const item = messages(45, 1)[0]!;
  studio.server.save(AgentService.method.watchThread, item as { id: string });
  await expect(thread.getByText(textOf(item), exact)).toBeVisible();
  await expect.poll(() => gap(thread), { message: 'After Latest, a new item is followed even with a request in the address.' })
    .toBeLessThanOrEqual(1);
});

test('thread unit 3 follows new items in a real lead column and offers Latest when away', async ({ page, website }) => {
  const web = await serveWebsite(website);
  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const watch = controlledAgentWatch(AgentService.method.watchThread);
  const peer = await serveAgentServer({
    pageOrigin: web.origin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const endpoint of [clients, repositories, projects, agents, watch]) endpoint.register(router);
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
    },
  });
  try {
    const leadId = 'thread-real-lead';
    const projectId = 'thread-real-project';
    const machineId = 'thread-real-machine';
    const repositoryId = 'thread-real-repository';
    const folderId = 'thread-real-folder';
    await allowOrigins(page, [web.origin, peer.origin]);
    await page.addInitScript((origin) => { localStorage.setItem('lgtm:server', origin); }, peer.origin);
    await page.goto(web.origin + '/#/p/' + projectId + '/end-result');
    await expect.poll(() => [clients, repositories, projects, agents].map(({ attempts }) => attempts.length)).toEqual([1, 1, 1, 1]);
    clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [{ id: machineId, name: 'Fixture machine', state: RunnerState.ONLINE }] } } });
    repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [{
      id: repositoryId, name: 'Fixture repository', mainBranch: 'main', folders: [{ id: folderId, runnerId: machineId, resolvedPath: '/fixture/thread' }],
    }] } } });
    projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [{
      id: projectId, name: 'Fixture project', leadAgentId: leadId, runnerId: machineId, repositoryId, folderId,
    }] } } });
    agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [{
      id: leadId, name: 'Transcript lead', state: AgentState.IDLE, role: AgentRole.PROJECT_LEAD, projectId,
      runnerId: machineId, harness: 'claude', threadRevision: 44n,
    }] } } });
    const button = toggle(page);
    await expect(button).toBeVisible();
    if (await button.getAttribute('aria-pressed') === 'false') await button.click();
    await expect.poll(() => watch.attempts.length).toBe(1);
        const items = messages();
    const attempt = watch.attempts[0]!;
    attempt.send({ change: { case: 'all', value: {
      threadRevision: 44n, items: items,
    } }, position: { value: 44n } });
    const thread = page.getByRole('region', { name: 'Transcript lead', ...exact }).locator('.mc-thread');
    await expect(thread.getByText(textOf(items.at(-1)!), exact)).toBeVisible();
    await checkLayout(page, thread, 'column');
    await checkScroll(page, thread, async (item) => {
      attempt.send({ change: { case: 'saved', value: item }, position: { value: item.number! } });
    });
  } finally {
    await Promise.all([peer.stop(), web.stop()]);
  }
});

function toolItems(): Item[] {
  const tool = (number: number, title: string, kind: ToolKind, preview?: string): Item => ({
    id: String(number), number: BigInt(number), turn: 1n, threadRevision: BigInt(number), kind: ThreadItemKind.TOOLS,
    content: { case: 'tool', value: { title, kind, status: ToolStatus.COMPLETED, preview } },
  }) as Item;
  return [
    tool(1, 'Read the fixture', ToolKind.EXECUTE, 'Fixture contents from the tool'),
    tool(2, 'Search the fixture', ToolKind.SEARCH),
  ];
}

async function checkFold(page: Page, thread: Locator, layout: 'column' | 'page') {
  await expect(thread).toBeVisible();
  const summaryText = '2 tool calls · Search the fixture';
  const summary = thread.getByText(summaryText, exact);
  await expect(summary, 'The fold names the latest call.').toBeVisible();
  const run = thread.locator(layout === 'column' ? '.mc-act' : '.tools')
    .filter({ has: page.getByText(summaryText, exact) });
  const rows = run.locator(layout === 'column' ? ':scope > ol li' : '.tool-line');
  const read = rows.filter({ has: page.getByText('Read the fixture', exact) });
  const search = rows.filter({ has: page.getByText('Search the fixture', exact) });
  await expect(read).toBeHidden();
  await summary.click();
  await expect(read.getByText('Completed', exact)).toBeVisible();
  await expect(search.getByText('Completed', exact)).toBeVisible();
  const searchTitle = search.getByText('Search the fixture', exact);
  expect(await searchTitle.evaluate((element) => element.closest('summary, button') !== null),
    'The call without command or details has no caret.').toBe(false);

  const output = run.getByText('Fixture contents from the tool', exact);
  await expect(output).toBeHidden();
  await read.getByText('Read the fixture', exact).first().click();
  await expect(output).toBeVisible();
  await expect(run.getByText('Read the fixture', exact), 'The open call also shows its whole command.').toHaveCount(2);
  await expect(search.getByText('Completed', exact)).toBeVisible();
}

for (const [where, path, layout] of [['the lead column', leadColumn, 'column'], ['Chat', chat, 'page'], ['the side panel', side, 'page']] as const) {
  test(`thread unit 4 folds tool calls and opens their details in ${where}`, async ({ page, studio }) => {
    await openThread(page, studio, path, toolItems());
    const thread = where === 'the side panel' ? page.locator('.mc-talk .thread')
      : page.locator(layout === 'column' ? '.mc-thread' : '.thread');
    await checkFold(page, thread, layout);
  });
}
