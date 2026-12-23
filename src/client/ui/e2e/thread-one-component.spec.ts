import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentRole, AgentService, AgentState, ThreadItemKind, type ThreadItemSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Locator, type Page } from '@playwright/test';
import type { Request, ThreadItem } from '../src/types';
import { controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const sampleLead = 'console-lead';
const samplePeer = 'shell-lead';
const chat = '/p/console/conversation/' + sampleLead;
const sampleColumn = '/p/console/center';
const sampleSide = '/p/console/conversation/' + samplePeer;
const toggle = (page: Page) => page.getByRole('button', { name: /^(Show|Hide) the conversation with/i });
const layoutRoots = (page: Page) => page.locator('[data-thread-layout]');

async function allowOrigins(page: Page, origins: string[]) {
  await page.route('**/*', (route) => origins.includes(new URL(route.request().url()).origin) ? route.continue() : route.abort());
}

declare global {
  interface Window {
    threadTestInput: { items: ThreadItem[]; requests: Request[] };
    appendThreadTestItem: (item: ThreadItem) => void;
  }
}

const componentTest = test.extend<{ sampleSite: string }, { embeddedSite: string }>({
  sampleSite: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      await allowOrigins(page, [web.origin]);
      await use(web.origin);
    } finally {
      await web.stop();
    }
  },
  embeddedSite: [async ({}, use) => {
    // The Chat screen belongs to the embedded website. Feed it the same sample records
    // as the standalone screens through the public connection used by the embedded entry.
    const source = (name: string) => JSON.stringify(fileURLToPath(new URL('../src/' + name, import.meta.url)));
    const site = await serveAgentProbe('thread-test-embed', [{
      name: 'thread-test-embed',
      enforce: 'pre',
      resolveId(id) { if (id === '/probe-entry.ts') return '\0thread-test-embed'; },
      load(id) {
        if (id !== '\0thread-test-embed') return;
        return `
          import { mount, unmount } from ${source('app.tsx')};
          import { seed } from ${source('data.ts')};
          const viewport = document.createElement('meta');
          viewport.name = 'viewport';
          viewport.content = 'width=device-width, initial-scale=1';
          document.head.append(viewport);
          const container = document.createElement('div');
          container.id = 'app';
          document.body.append(container);
          await import(${source('main.ts')});
          unmount(container);
          const input = window.threadTestInput;
          const agent = ${JSON.stringify(sampleLead)};
          const sample = seed();
          let items = input.items;
          const threads = () => ({ ...sample.threads, [agent]: items });
          window.lgtm = mount(container, { mode: 'live', connection: {
            call() {},
            push() {},
            open(write) {
              const { agents, projects, repos, sprints, subscriptions, tasks, teams } = sample;
              const machines = [['studio', 'Workstation'], ['buildbox', 'Buildbox']].map(([id, name]) => ({
                id, name, role: 'worker', status: 'online', slots: { used: 0, limit: 1 },
                address: '', workspace: '', lastSeen: Date.now(),
              }));
              write({ agents, machines, projects, repos, sprints, subscriptions, tasks, teams,
                session: { status: 'in', firstRun: false }, requests: input.requests, threads: threads() });
              window.appendThreadTestItem = (item) => {
                items = [...items, item];
                write({ threads: threads() });
              };
            },
          } });
        `;
      },
    }]);
    try { await use(site.origin); } finally { await site.stop(); }
  }, { scope: 'worker' }],
});

function messages(from = 1, count = 44): ThreadItem[] {
  const ts = Date.now();
  return Array.from({ length: count }, (_, index) => ({
    id: 'message-' + (from + index), ts, type: index % 2 === 0 ? 'user' : 'agent',
    text: 'Conversation message ' + (from + index) + '. This message gives the conversation enough height to scroll.',
  }));
}

async function openSample(page: Page, origin: string, path: string, agent?: string, items: ThreadItem[] = []) {
  await page.goto(origin + '/?sample=1#/home');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toBeVisible();
  if (agent) await page.evaluate(({ agent, items }) => {
    const { act, store } = window.lgtm;
    act.stopSimulation();
    store.state.threads[agent] = items;
    act.setPref('panelOpen', true);
  }, { agent, items });
  await page.evaluate((path) => { location.hash = path; }, path);
  const show = page.getByRole('button', { name: /^Show the conversation with/i });
  await expect(toggle(page)).toBeVisible();
  if (await show.isVisible()) await show.click();
}

async function openChat(page: Page, origin: string, items: ThreadItem[], requests: Request[] = []) {
  await allowOrigins(page, [origin]);
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));
  await page.addInitScript((input) => { window.threadTestInput = input; }, { items, requests });
  await page.goto(origin + '/#' + chat + (requests[0] ? '?req=' + requests[0].id : ''));
  await expect.poll(async () => ({
    errors,
    ready: await page.evaluate(() => typeof window.appendThreadTestItem === 'function'),
  }), { message: 'The embedded connection publishes the sample thread.' }).toEqual({ errors: [], ready: true });
}

function sampleAppend(page: Page, agent: string, item: ThreadItem) {
  return page.evaluate(({ agent, item }) => {
    const { act, store } = window.lgtm;
    store.state.threads[agent] = [...store.state.threads[agent]!, item];
    act.setPref('panelOpen', true);
  }, { agent, item });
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

async function checkScroll(page: Page, thread: Locator, append: (item: ThreadItem) => Promise<void>) {
  const close = { timeout: 2_500 };
  const latest = page.getByRole('button', { name: 'Latest', ...exact });
  const atEnd = (message: string) => expect.poll(() => gap(thread), { message, ...close }).toBeLessThanOrEqual(1);
  const add = async (number: number) => {
    const item = messages(number, 1)[0]!;
    await append(item);
    await expect(thread.getByText(item.text!, exact)).toBeVisible();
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

componentTest('thread unit 3 follows new items in the sample lead column and offers Latest when away', async ({ page, sampleSite }) => {
  await openSample(page, sampleSite, sampleColumn, sampleLead, messages());
  const thread = page.locator('.mc-thread');
  await checkLayout(page, thread, 'column');
  await checkScroll(page, thread, (item) => sampleAppend(page, sampleLead, item));
});

componentTest('thread unit 3 follows new items and stays at the end through a resize in the centred Chat screen', async ({ page, embeddedSite }) => {
  await openChat(page, embeddedSite, messages());
  const thread = page.locator('.thread');
  await checkLayout(page, thread, 'page');
  await expect(thread).toHaveClass(/\bcenter\b/);
  await checkScroll(page, thread, (item) => page.evaluate((item) => window.appendThreadTestItem(item), item));
});

componentTest('thread unit 3 opens exactly one page thread in the side panel', async ({ page, sampleSite }) => {
  const items = messages();
  await openSample(page, sampleSite, sampleSide, samplePeer, items);
  const thread = page.getByRole('region', { name: 'Agent thread', ...exact }).locator('.thread');
  await expect(thread.getByText(items[0]!.text!, exact)).toBeVisible();
  await checkLayout(page, thread, 'page');
});

componentTest('thread unit 3 focuses the request in the Chat address and resumes following after Latest', async ({ page, embeddedSite }) => {
  const items = messages();
  const requests: Request[] = [
    { id: 'chosen-question', title: 'The question from the address', kind: 'question', agent: sampleLead, project: 'console',
      status: 'answered', createdAt: Date.now(), answeredAt: Date.now(), answer: 'Use the shorter title.' },
    { id: 'unanswered-one', title: 'First open question', kind: 'question', agent: sampleLead, project: 'console',
      status: 'open', createdAt: Date.now() },
    { id: 'unanswered-two', title: 'Second open question', kind: 'question', agent: sampleLead, project: 'console',
      status: 'open', createdAt: Date.now() },
  ];
  for (const [index, request] of requests.entries()) {
    items.splice(8 + index * 8, 0, { id: 'row-' + request.id, type: 'request', ts: request.createdAt, requestId: request.id });
  }
  await openChat(page, embeddedSite, items, requests);
  const thread = page.locator('.thread');
  const request = thread.getByRole('region', { name: 'Answered: The question from the address', ...exact });
  await expect(request).toBeFocused();
  await expect(request).toBeInViewport();
  await expect.poll(() => gap(thread)).toBeGreaterThan(200);
  const latest = page.getByRole('button', { name: 'Latest · 2 requests below', ...exact });
  await expect(latest).toBeVisible();
  await latest.click();
  await expect.poll(() => gap(thread)).toBeLessThanOrEqual(1);
  await expect(latest).toBeHidden();
  const item = messages(45, 1)[0]!;
  await page.evaluate((item) => window.appendThreadTestItem(item), item);
  await expect(thread.getByText(item.text!, exact)).toBeVisible();
  await expect.poll(() => gap(thread), { message: 'After Latest, a new item is followed even with a request in the address.' })
    .toBeLessThanOrEqual(1);
});

componentTest('thread unit 3 follows new items in a real lead column and offers Latest when away', async ({ page, website }) => {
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
    const realItem = (item: ThreadItem, number: bigint): MessageInitShape<typeof ThreadItemSchema> => ({
      number, turn: number, threadRevision: number, kind: item.type === 'user' ? ThreadItemKind.USER : ThreadItemKind.AGENT,
      content: { case: 'text', value: item.text! },
    });
    const items = messages();
    const attempt = watch.attempts[0]!;
    attempt.send({ change: { case: 'all', value: {
      threadRevision: 44n, items: items.map((item, index) => realItem(item, BigInt(index + 1))),
    } }, position: { value: 44n } });
    const thread = page.getByRole('region', { name: 'Transcript lead', ...exact }).locator('.mc-thread');
    await expect(thread.getByText(items.at(-1)!.text!, exact)).toBeVisible();
    await checkLayout(page, thread, 'column');
    let number = 44n;
    await checkScroll(page, thread, async (item) => {
      number++;
      attempt.send({ change: { case: 'saved', value: realItem(item, number) }, position: { value: number } });
    });
  } finally {
    await Promise.all([peer.stop(), web.stop()]);
  }
});

function toolItems(): ThreadItem[] {
  const ts = Date.now();
  return [
    { id: 'read-tool', type: 'tools', ts, summary: 'Read the fixture', status: '8 lines', raw: 'cat fixture.txt',
      details: [{ label: 'Output', text: 'Fixture contents from the tool' }] },
    { id: 'search-tool', type: 'tools', ts, summary: 'Search the fixture', status: '2 matches' },
  ];
}

async function checkSampleFold(page: Page, thread: Locator, layout: 'column' | 'page') {
  await expect(thread).toBeVisible();
  const summaryText = '2 tool calls · Search the fixture';
  const summary = thread.getByText(summaryText, exact);
  await expect(summary, 'The same fold names the latest sample call.').toBeVisible();
  const run = thread.locator(layout === 'column' ? '.mc-act' : '.tools')
    .filter({ has: page.getByText(summaryText, exact) });
  const rows = run.locator(layout === 'column' ? ':scope > ol li' : '.tool-line');
  const read = rows.filter({ has: page.getByText('Read the fixture', exact) });
  const search = rows.filter({ has: page.getByText('Search the fixture', exact) });
  await expect(read).toBeHidden();
  await summary.click();
  await expect(read.getByText('8 lines', exact)).toBeVisible();
  await expect(search.getByText('2 matches', exact)).toBeVisible();
  const searchTitle = search.getByText('Search the fixture', exact);
  expect(await searchTitle.evaluate((element) => element.closest('summary, button') !== null),
    'The call without command or details has no caret.').toBe(false);

  const command = run.getByText('cat fixture.txt', exact);
  const output = run.getByText('Fixture contents from the tool', exact);
  await expect(command).toBeHidden();
  await expect(output).toBeHidden();
  await read.getByText('Read the fixture', exact).click();
  await expect(command).toBeVisible();
  await expect(output).toBeVisible();
  await expect(search.getByText('2 matches', exact)).toBeVisible();
}

componentTest('thread unit 4 folds sample calls and opens their details in the lead column', async ({ page, sampleSite }) => {
  await openSample(page, sampleSite, sampleColumn, sampleLead, toolItems());
  await checkSampleFold(page, page.locator('.mc-thread'), 'column');
});

componentTest('thread unit 4 folds sample calls and opens their details in Chat', async ({ page, embeddedSite }) => {
  await openChat(page, embeddedSite, toolItems());
  await checkSampleFold(page, page.locator('.thread'), 'page');
});

componentTest('thread unit 4 folds sample calls and opens their details in the side panel', async ({ page, sampleSite }) => {
  await openSample(page, sampleSite, sampleSide, samplePeer, toolItems());
  await checkSampleFold(page, page.getByRole('region', { name: 'Agent thread', ...exact }).locator('.thread'), 'page');
});

componentTest('thread unit 4 preserves the sample activity summary and seconds and shows an errored call', async ({ page, sampleSite }) => {
  await openSample(page, sampleSite, '/p/naming/end-result');
  const thread = page.locator('.mc-thread');
  const summaryText = 'Read 4 files, searched 3 times and ran 3 commands';
  const summary = thread.getByText(summaryText, exact);
  await expect(summary).toBeVisible();
  const run = thread.locator('.mc-act').filter({ has: page.getByText(summaryText, exact) });
  await expect(run.locator(':scope > summary')).toContainText('30 s');
  await summary.click();
  const rows = run.locator(':scope > ol li');
  await expect(rows).toHaveCount(11);
  await expect(rows.first().getByText('Ran', exact)).toBeVisible();
  await expect(rows.first().getByText(/cat README\.md/)).toBeVisible();
  await expect(rows.first().getByText('errored', { exact: false })).toBeVisible();
});
