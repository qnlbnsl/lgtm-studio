import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import type { MessageInitShape } from '@bufbuild/protobuf';
import {
  AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind,
  type AgentSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Locator, type Page } from '@playwright/test';
import type { Request, ThreadItem } from '../src/types';
import { controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

// The tests of the repair of the review of web-one-thread group 2 (findings rv-web-g2 1 to 6).
// The sample screens, the embedded Chat screen and the real lead are opened as in
// `thread-one-component.spec.ts` and `agent-transcript.spec.ts`, whose helpers are not exported.

const exact = { exact: true };
const sampleLead = 'console-lead';
const samplePeer = 'shell-lead';
const chat = '/p/console/conversation/' + sampleLead;
const sampleColumn = '/p/console/center';
const sampleSide = '/p/console/conversation/' + samplePeer;
const toggle = (page: Page) => page.getByRole('button', { name: /^(Show|Hide) the conversation with/i });

async function allowOrigins(page: Page, origins: string[]) {
  await page.route('**/*', (route) => origins.includes(new URL(route.request().url()).origin) ? route.continue() : route.abort());
}

declare global {
  interface Window {
    threadTestInput: { items: ThreadItem[]; requests: Request[] };
    appendThreadTestItem: (item: ThreadItem) => void;
  }
}

const reviewTest = test.extend<{ sampleSite: string }, { embeddedSite: string }>({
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
    // The Chat screen of the embedded website, fed the sample records through its public connection.
    const source = (name: string) => JSON.stringify(fileURLToPath(new URL('../src/' + name, import.meta.url)));
    const site = await serveAgentProbe('thread-review-embed', [{
      name: 'thread-review-embed',
      enforce: 'pre',
      resolveId(id) { if (id === '/probe-entry.ts') return '\0thread-review-embed'; },
      load(id) {
        if (id !== '\0thread-review-embed') return;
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

function messages(from = 1, count = 44, type?: 'user' | 'agent'): ThreadItem[] {
  const ts = Date.now();
  return Array.from({ length: count }, (_, index) => ({
    id: 'message-' + (from + index), ts, type: type ?? (index % 2 === 0 ? 'user' : 'agent'),
    text: 'Conversation message ' + (from + index) + '. This message gives the conversation enough height to scroll.',
  }));
}

async function openSample(page: Page, origin: string, path: string, agent?: string, items: ThreadItem[] = []) {
  await page.goto(origin + '/?sample=1#/home');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toBeVisible();
  await page.evaluate(({ agent, items }) => {
    const { act, store } = window.lgtm;
    act.stopSimulation();
    if (agent) store.state.threads[agent] = items;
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

const gap = (thread: Locator) => thread.evaluate((box) => box.scrollHeight - box.clientHeight - box.scrollTop);

// ---- finding 1: a failed call counts as errored in every sample fold -----------------------

function failedToolItems(): ThreadItem[] {
  const ts = Date.now();
  return [
    { id: 'read-tool', type: 'tools', ts, summary: 'Read the fixture', status: 'failed', raw: 'cat fixture.txt',
      details: [{ label: 'Output', text: 'Fixture contents from the tool' }] },
    { id: 'search-tool', type: 'tools', ts, summary: 'Search the fixture', status: '2 matches' },
  ];
}

async function checkFailedFold(page: Page, thread: Locator, layout: 'column' | 'page') {
  const summaryText = '2 tool calls · Search the fixture · 1 errored';
  const summary = thread.getByText(summaryText, exact);
  await expect(summary, 'A call with the status failed counts as errored on the closed line.').toBeVisible();
  const run = thread.locator(layout === 'column' ? '.mc-act' : '.tools').filter({ has: page.getByText(summaryText, exact) });
  await summary.click();
  const rows = run.locator(layout === 'column' ? ':scope > ol li' : '.tool-line');
  const read = rows.filter({ has: page.getByText('Read the fixture', exact) });
  await expect(read.getByText('errored', exact), 'The errored call names its status with the engineering term.').toBeVisible();
  await expect(run.getByText('failed', exact)).toHaveCount(0);
}

reviewTest('review g2 finding 1 counts a failed sample call as errored in the lead column', async ({ page, sampleSite }) => {
  await openSample(page, sampleSite, sampleColumn, sampleLead, failedToolItems());
  await checkFailedFold(page, page.locator('.mc-thread'), 'column');
});

reviewTest('review g2 finding 1 counts a failed call as errored in Chat', async ({ page, embeddedSite }) => {
  await openChat(page, embeddedSite, failedToolItems());
  await checkFailedFold(page, page.locator('.thread'), 'page');
});

reviewTest('review g2 finding 1 counts a failed call as errored in the side panel', async ({ page, sampleSite }) => {
  await openSample(page, sampleSite, sampleSide, samplePeer, failedToolItems());
  await checkFailedFold(page, page.getByRole('region', { name: 'Agent thread', ...exact }).locator('.thread'), 'page');
});

// ---- finding 2: the request in the address is reached when its row arrives late -------------

reviewTest('review g2 finding 2 lands on a requested row that arrives after the Chat thread opens', async ({ page, embeddedSite }) => {
  const requests: Request[] = [
    { id: 'late-question', title: 'The question that arrives late', kind: 'question', agent: sampleLead, project: 'console',
      status: 'answered', createdAt: Date.now(), answeredAt: Date.now(), answer: 'Use the shorter title.' },
  ];
  await openChat(page, embeddedSite, messages(), requests);
  const thread = page.locator('.thread');
  await expect(thread.getByText(messages(44, 1)[0]!.text!, exact)).toBeVisible();
  await expect.poll(() => gap(thread), { message: 'Without its row, the thread follows its end.' }).toBeLessThanOrEqual(1);

  const later = messages(45, 12);
  await page.evaluate(({ row, later }) => {
    window.appendThreadTestItem(row);
    for (const item of later) window.appendThreadTestItem(item);
  }, { row: { id: 'row-late-question', type: 'request', ts: Date.now(), requestId: requests[0]!.id } as ThreadItem, later });
  const request = thread.getByRole('region', { name: 'Answered: The question that arrives late', ...exact });
  await expect(request, 'The Chat screen lands on the requested card once it arrives.').toBeFocused();
  await expect(request).toBeInViewport();
  await expect.poll(() => gap(thread)).toBeGreaterThan(200);

  const latest = page.getByRole('button', { name: 'Latest', ...exact });
  await latest.click();
  await expect.poll(() => gap(thread)).toBeLessThanOrEqual(1);
  const item = messages(57, 1)[0]!;
  await page.evaluate((item) => window.appendThreadTestItem(item), item);
  await expect(thread.getByText(item.text!, exact)).toBeVisible();
  await expect.poll(() => gap(thread), { message: 'The landing happens once, and Latest resumes following.' }).toBeLessThanOrEqual(1);
  await expect(request).toBeVisible();
});

// ---- re-review finding 1: a held question in the address takes keyboard focus ---------------

reviewTest('review g2r finding 1 focuses a held question that arrives after the Chat thread opens', async ({ page, embeddedSite }) => {
  const requests: Request[] = [
    { id: 'late-held-question', title: 'The held question that arrives late', kind: 'question', agent: sampleLead, project: 'console',
      status: 'open', heldBy: samplePeer, createdAt: Date.now() },
  ];
  await openChat(page, embeddedSite, messages(), requests);
  const thread = page.locator('.thread');
  await expect(thread.getByText(messages(44, 1)[0]!.text!, exact)).toBeVisible();
  await expect.poll(() => gap(thread), { message: 'Without its row, the thread follows its end.' }).toBeLessThanOrEqual(1);

  await page.evaluate(({ row, later }) => {
    window.appendThreadTestItem(row);
    for (const item of later) window.appendThreadTestItem(item);
  }, { row: { id: 'row-late-held-question', type: 'request', ts: Date.now(), requestId: requests[0]!.id } as ThreadItem, later: messages(45, 12) });
  const request = thread.locator('#req-' + requests[0]!.id);
  await expect(request.getByText('Waiting on Build lead', exact), 'The card is the one held by an agent.').toBeVisible();
  await expect(request).toBeInViewport();
  await expect.poll(() => gap(thread)).toBeGreaterThan(200);
  await expect(request, 'The held card takes keyboard focus like every other request card.').toBeFocused();
  await expect(thread.getByRole('region', { name: 'Held: The held question that arrives late', ...exact })).toBeFocused();
});

// ---- finding 4: the stock sample carries its verb into the first column ---------------------

reviewTest('review g2 finding 4 shows the verb of a stock sample call in the first column', async ({ page, sampleSite }) => {
  await openSample(page, sampleSite, sampleColumn);
  const thread = page.locator('.mc-thread');
  const run = thread.locator('.mc-act').filter({ hasText: /tool calls/ }).first();
  await expect(run).toBeAttached();
  await run.locator(':scope > summary').click();
  const row = run.locator(':scope > ol li').filter({ hasText: 'app.tsx' });
  await expect(row).toHaveCount(1);
  await expect(row.locator(':scope > b'), 'The first column holds the verb of the sample call.').toHaveText('Read');
  await expect(row.getByText('app.tsx', exact)).toBeVisible();
  await expect(row.getByText('completed', exact)).toBeVisible();
  const input = row.getByText('packages/web/src/app.tsx', exact);
  await expect(input).toBeHidden();
  await row.getByText('app.tsx', exact).click();
  await expect(input, 'The call keeps its details under its own caret.').toBeVisible();
  await expect(row.getByText('212 lines', exact)).toBeVisible();
});

// ---- re-review finding 2: the calls of a new sample project carry their verbs -----------------

reviewTest('review g2r finding 2 shows the verbs of the calls of a newly created sample project', async ({ page, sampleSite }) => {
  const goal = 'Draft a verb column guide';
  await page.goto(sampleSite + '/?sample=1#/home');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toBeVisible();
  await page.evaluate(() => { window.lgtm.act.stopSimulation(); location.hash = '/projects'; });
  await page.locator('.main').getByRole('button', { name: 'New project', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await dialog.getByLabel('Goal', exact).fill(goal);
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\/end-result$/);
  const button = page.locator('.tab-start');
  if (await button.getAttribute('aria-pressed') === 'false') await button.click();

  const thread = page.locator('.mc-thread');
  await expect(thread.getByText(goal, exact)).toBeVisible();
  const run = thread.locator('.mc-act').filter({ hasText: /2 tool calls/ });
  await expect(run, 'The lead names the project and creates its worktree.').toHaveCount(1, { timeout: 10_000 });
  await run.locator(':scope > summary').click();
  const rows = run.locator(':scope > ol li');
  await expect(rows).toHaveCount(2);
  const named = rows.nth(0);
  const created = rows.nth(1);
  await expect(named.locator(':scope > b'), 'The first column holds the verb of the naming call.').toHaveText('Named');
  await expect(named.getByText('the project', exact)).toBeVisible();
  await expect(named.getByText('completed', exact)).toBeVisible();
  await expect(created.locator(':scope > b'), 'The first column holds the verb of the worktree call.').toHaveText('Created');
  await expect(created.getByText('worktree', exact)).toBeVisible();
  await expect(created.getByText('completed', exact)).toBeVisible();

  await created.getByText('worktree', exact).click();
  await expect(created.getByText('Branch', exact), 'The call keeps its detail body.').toBeVisible();
  await expect(created.getByText(/^feat\//)).toBeVisible();
  const titles = await page.evaluate((goal) => {
    const { state } = window.lgtm.store;
    const lead = Object.values(state.threads).find((items) => items.some((item) => item.type === 'user' && item.text === goal))!;
    return lead.filter((item) => item.type === 'tools').map((item) => item.summary);
  }, goal);
  expect(titles, 'The two calls keep their titles.').toEqual(['Named the project', 'Created worktree']);
});

// ---- finding 5: the sample column keeps its clocks in the speaker heads ----------------------

reviewTest('review g2 finding 5 shows no clock under a second sample reply of the same speaker', async ({ page, sampleSite }) => {
  const replies = messages(1, 2, 'agent');
  await openSample(page, sampleSite, sampleColumn, sampleLead, replies);
  const thread = page.locator('.mc-thread');
  const row = (item: ThreadItem) => thread.locator('.mc-msg').filter({ has: page.getByText(item.text!, exact) });
  await expect(row(replies[1]!)).toBeVisible();
  await expect(row(replies[0]!).locator('.mc-who time'), 'The speaker head carries the clock.').toHaveCount(1);
  await expect(row(replies[0]!).locator('time')).toHaveCount(1);
  await expect(row(replies[1]!).locator('.mc-who')).toHaveCount(0);
  await expect(row(replies[1]!).locator('time'), 'A reply without a head has no clock in the sample column.').toHaveCount(0);
});

// ---- the real lead: findings 3 and 6 ---------------------------------------------------------

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const machine = { id: 'review-machine', name: 'Review machine', state: RunnerState.ONLINE, agentLimit: 3 };
const folder = { id: 'review-folder', runnerId: machine.id, resolvedPath: '/fixture/review' };
const repository = { id: 'review-repository', name: 'Review repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'review-project', name: 'Review project', goal: 'Check the repaired thread.',
  leadAgentId: 'review-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const lead: Agent = {
  id: project.leadAgentId, name: 'Review lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  runnerId: machine.id, harness: 'claude', state: AgentState.IDLE, threadRevision: 3n,
};
const region = (page: Page) => page.getByRole('region', { name: lead.name!, ...exact });

async function openRealLead(page: Page, website: string, snapshot: { items: Item[]; hasOlderItems?: boolean }) {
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
  const stop = () => Promise.all([peer.stop(), web.stop()]);
  try {
    await allowOrigins(page, [web.origin, peer.origin]);
    await page.addInitScript((origin) => { localStorage.setItem('lgtm:server', origin); }, peer.origin);
    await page.goto(web.origin + '/#/p/' + project.id + '/end-result');
    await expect.poll(() => [clients, repositories, projects, agents].map(({ attempts }) => attempts.length)).toEqual([1, 1, 1, 1]);
    clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [machine] } } });
    repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
    projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
    agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [lead] } } });
    const button = toggle(page);
    await expect(button).toBeVisible();
    if (await button.getAttribute('aria-pressed') === 'false') await button.click();
    await expect(region(page)).toBeVisible();
    await expect.poll(() => watch.attempts.length).toBe(1);
    watch.attempts[0]!.send({ change: { case: 'all', value: {
      threadRevision: 3n, items: snapshot.items, hasOlderItems: snapshot.hasOlderItems ?? false,
    } }, position: { value: 3n } });
    return stop;
  } catch (error) {
    await stop();
    throw error;
  }
}

const said = (kind: ThreadItemKind, number: bigint, value: string): Item =>
  ({ number, turn: 1n, threadRevision: number, kind, content: { case: 'text', value } });

reviewTest('review g2 finding 3 keeps a parent fence after an unfinished fence of a child bullet', async ({ page, website }) => {
  const answer = [
    '- Parent',
    '  - Child',
    '    ```sh',
    '    child command',
    '  ```',
    '  parent command',
    '  ```',
    '- Sibling',
    '  ```sh',
    '  sibling command',
  ].join('\n');
  const stop = await openRealLead(page, website, {
    items: [said(ThreadItemKind.USER, 1n, project.goal), said(ThreadItemKind.AGENT, 2n, answer)],
  });
  try {
    const prose = region(page).locator('.mc-msg:not(.mine) .mc-prose');
    const top = prose.locator(':scope > ul > li');
    await expect(top, 'Parent and Sibling are the two items of the outer list.').toHaveCount(2);
    const parent = top.nth(0);
    const child = parent.locator(':scope > ul > li');
    await expect(child).toHaveCount(1);
    await expect(child.locator(':scope > pre > code'), 'The unfinished fence of the child ends where the child ends.').toHaveText('child command');
    await expect(parent.locator(':scope > pre > code'), 'The fence indented under the parent is the parent\'s own code block.')
      .toHaveText('parent command');
    await expect(top.nth(1).locator(':scope > pre > code')).toHaveText('sibling command');
    await expect(prose.locator('pre')).toHaveCount(3);
  } finally {
    await stop();
  }
});

reviewTest('review g2 finding 6 puts the older messages notice before the empty text', async ({ page, website }) => {
  const unknown: Item = {
    number: 3n, turn: 1n, threadRevision: 3n, kind: ThreadItemKind.NOTE,
    content: { case: 'note', value: { kind: ThreadNoteKind.UNSPECIFIED, subject: 'Unknown note subject' } },
  };
  const stop = await openRealLead(page, website, { items: [unknown], hasOlderItems: true });
  try {
    const rows = region(page).locator('.mc-thread .mc-col > *');
    await expect(rows, 'The notice comes first and the empty text follows it.')
      .toHaveText(['Earlier messages are outside this view.', 'No messages']);
  } finally {
    await stop();
  }
});
