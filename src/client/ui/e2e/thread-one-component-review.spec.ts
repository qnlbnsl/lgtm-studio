import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import {
  AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind, ToolKind, ToolStatus,
  type AgentSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { RequestOutcome, RequestService, RequestState } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { expect, type Locator, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite } from './support/repository-server';
import { goTo, openStudio, studioTest, type StudioSite } from './support/studio/server';
import { workspace } from './support/studio/workspace';

// The tests of the repair of the review of web-one-thread group 2 (findings rv-web-g2 1 to 3 and 6).

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const leadId = 'console-lead';
const peerId = 'threads-lead';
const chat = '/p/console/conversation/' + leadId;
const leadColumn = '/p/console/center';
const side = '/p/console/conversation/' + peerId;
const toggle = (page: Page) => page.getByRole('button', { name: /^(Show|Hide) the conversation with/i });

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
  for (const id of [leadId, peerId]) studio.server.change(AgentService.method.watchAgents, id, { threadRevision: 0n });
  studio.server.set(AgentService.method.watchThread, items);
  await openStudio(page, studio, path);
  if (path === chat) return;
  await expect(toggle(page)).toBeVisible();
  const show = page.getByRole('button', { name: /^Show the conversation with/i });
  if (await show.isVisible()) await show.click();
}

const gap = (thread: Locator) => thread.evaluate((box) => box.scrollHeight - box.clientHeight - box.scrollTop);

// ---- finding 1: a failed call counts as errored in every fold ------------------------------

function failedToolItems(): Item[] {
  const tool = (number: number, title: string, status: ToolStatus): Item => ({
    id: String(number), number: BigInt(number), turn: 1n, threadRevision: BigInt(number), kind: ThreadItemKind.TOOLS,
    content: { case: 'tool', value: { title, status, kind: ToolKind.READ } },
  }) as Item;
  return [tool(1, 'Read the fixture', ToolStatus.FAILED), tool(2, 'Search the fixture', ToolStatus.COMPLETED)];
}

for (const [where, path, layout] of [['the lead column', leadColumn, 'column'], ['Chat', chat, 'page'], ['the side panel', side, 'page']] as const) {
  test(`review g2 finding 1 counts a failed call as errored in ${where}`, async ({ page, studio }) => {
    await openThread(page, studio, path, failedToolItems());
    const thread = page.locator(where === 'the side panel' ? '.mc-talk .thread' : layout === 'column' ? '.mc-thread' : '.thread');
    const summaryText = '2 tool calls · Search the fixture · 1 errored';
    const summary = thread.getByText(summaryText, exact);
    await expect(summary, 'A call with the status failed counts as errored on the closed line.').toBeVisible();
    const run = thread.locator(layout === 'column' ? '.mc-act' : '.tools').filter({ has: page.getByText(summaryText, exact) });
    await summary.click();
    const rows = run.locator(layout === 'column' ? ':scope > ol li' : '.tool-line');
    const read = rows.filter({ has: page.getByText('Read the fixture', exact) });
    await expect(read.getByText('Errored', exact), 'The errored call names its status with the engineering term.').toBeVisible();
    await expect(run.getByText(/failed/i)).toHaveCount(0);
  });
}

// ---- finding 2: the request in the address is reached when its row arrives late -------------

test('review g2 finding 2 lands on a requested row that arrives after the Chat thread opens', async ({ page, studio }) => {
  const title = 'The question that arrives late';
  studio.server.set(RequestService.method.watchRequests, [{
    id: 'late-question', projectId: 'console', agentId: leadId, runnerId: 'studio', state: RequestState.CLOSED,
    outcome: RequestOutcome.ANSWERED, askedAt: timestampFromMs(Date.now()), closedAt: timestampFromMs(Date.now()), threadItem: 45n,
    body: { case: 'question', value: { message: title, questions: [] } },
  }]);
  await openThread(page, studio, chat, messages());
  await goTo(page, chat + '?req=late-question');
  const thread = page.locator('.thread');
  await expect(thread.getByText(textOf(messages(44, 1)[0]!), exact)).toBeVisible();
  await expect.poll(() => gap(thread), { message: 'Without its row, the thread follows its end.' }).toBeLessThanOrEqual(1);

  const append = (item: Item) => studio.server.save(AgentService.method.watchThread, item as { id: string });
  // The messages after the card come first, so the card arrives in the middle of the thread.
  const later = messages(46, 12);
  for (const item of later) append(item);
  await expect(thread.getByText(textOf(later.at(-1)!), exact)).toBeVisible();
  append({ id: '45', number: 45n, turn: 45n, threadRevision: 58n, kind: ThreadItemKind.REQUEST, requestId: 'late-question' } as Item);
  const request = thread.getByRole('region', { name: 'Answered: ' + title, ...exact });
  await expect(request, 'The Chat screen lands on the requested card once it arrives.').toBeFocused();
  await expect(request).toBeInViewport();
  await expect.poll(() => gap(thread)).toBeGreaterThan(200);

  const latest = page.getByRole('button', { name: 'Latest', ...exact });
  await latest.click();
  await expect.poll(() => gap(thread)).toBeLessThanOrEqual(1);
  const item = messages(59, 1)[0]!;
  append(item);
  await expect(thread.getByText(textOf(item), exact)).toBeVisible();
  await expect.poll(() => gap(thread), { message: 'The landing happens once, and Latest resumes following.' }).toBeLessThanOrEqual(1);
  await expect(request).toBeVisible();
});

// ---- findings 3 and 6 ---------------------------------------------------------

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

test('review g2 finding 3 keeps a parent fence after an unfinished fence of a child bullet', async ({ page, website }) => {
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

test('review g2 finding 6 puts the older messages notice before the empty text', async ({ page, website }) => {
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
