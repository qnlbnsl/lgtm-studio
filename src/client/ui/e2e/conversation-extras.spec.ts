// Item s2-extras-W1 of stage 2, part 8: the model and effort menus and the context share in the composer of a lead on
// the server, "Compact conversation" in the agent actions menu, the five note sentences, and the lead's model and
// effort in Project Settings → Agents. The paired checks E1 to E5 run these screens against the real server.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind, type AgentSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const machine = { id: 'extras-machine', name: 'Extras machine', state: RunnerState.ONLINE, agentLimit: 3 };
const folder = { id: 'extras-folder', runnerId: machine.id, resolvedPath: '/fixture/extras' };
const repository = { id: 'extras-repository', name: 'Extras repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'extras-project', name: 'Extras project', goal: 'Keep the conversation small.',
  leadAgentId: 'extras-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const lead = {
  id: project.leadAgentId, name: 'Extras lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  runnerId: machine.id, harness: 'claude', holdsFolder: true, modelId: 'opus', effortId: 'high',
  startedAt: timestampFromMs(Date.UTC(2026, 11, 2, 12)),
};
const choice = {
  id: 'extras-claude', runnerId: machine.id, harness: lead.harness,
  result: {
    case: 'description', value: {
      signedIn: true,
      models: [
        { id: 'opus', label: 'Opus 5.5', efforts: [{ id: 'high', label: 'High' }, { id: 'low', label: 'Low' }] },
        { id: 'haiku', label: 'Haiku 5.5', efforts: [] },
      ],
    },
  } as const,
};

const idle = (threadRevision: bigint, extra: Partial<Agent> = {}): Agent =>
  ({ ...lead, state: AgentState.IDLE, threadRevision, ...extra });
const working = (threadRevision: bigint, activeTurn: bigint, extra: Partial<Agent> = {}): Agent =>
  ({ ...lead, state: AgentState.WORKING, threadRevision, activeTurn, ...extra });
const stopped = (threadRevision: bigint, extra: Partial<Agent> = {}): Agent =>
  ({ ...lead, holdsFolder: false, state: AgentState.STOPPED, threadRevision, canResume: true, ...extra });
const context = (usedTokens: bigint, windowTokens: bigint) => ({ usedTokens, windowTokens });
const text = (number: bigint, turn: bigint, threadRevision: bigint, kind: ThreadItemKind, value: string): Item =>
  ({ number, turn, threadRevision, kind, content: { case: 'text', value } });
const note = (number: bigint, turn: bigint, threadRevision: bigint, kind: ThreadNoteKind, subject?: string): Item =>
  ({ number, turn, threadRevision, kind: ThreadItemKind.NOTE, content: { case: 'note', value: { kind, ...(subject && { subject }) } } });
const goal = text(1n, 1n, 1n, ThreadItemKind.USER, project.goal);
const answer = text(2n, 1n, 2n, ThreadItemKind.AGENT, 'The first answer of the lead.');

async function servePeer(pageOrigin: string) {
  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const choices = controlledAgentUnary(AgentService.method.setAgentChoices);
  const compact = controlledAgentUnary(AgentService.method.compactAgent);
  let choicesClosed = 0;
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const endpoint of [clients, repositories, projects, agents, thread, choices, compact]) endpoint.register(router);
      // The choice watch ends at once, so a browser's six connections leave one free for the writes beside the thread.
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [choice] } } };
        choicesClosed++;
      });
    },
  });
  return { origin: server.origin, close: server.stop, clients, repositories, projects, agents, thread, choices, compact,
    choicesClosed: () => choicesClosed };
}

type Peer = Awaited<ReturnType<typeof servePeer>>;
const extrasTest = test.extend<{ peer: Peer }>({
  peer: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const peer = await servePeer(web.origin);
    const allowed = new Set([web.origin, peer.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    try {
      await page.goto(web.origin);
      await page.evaluate((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
      await page.goto(web.origin + '/?visit=1#/p/' + project.id + '/end-result');
      await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
      await use(peer);
    } finally {
      await Promise.all([peer.close(), web.stop()]);
    }
  },
});

const region = (page: Page) => page.getByRole('region', { name: lead.name, ...exact });
const toggle = (page: Page) => page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
const modelMenu = (page: Page) => region(page).getByRole('button', { name: /\(Model\)$/ });
const effortMenu = (page: Page) => region(page).getByRole('button', { name: /\(Effort\)$/ });
const share = (page: Page) => region(page).locator('.ctxuse');
const actionsMenu = (page: Page) => region(page).getByRole('button', { name: 'Agent actions', ...exact });
const compactItem = (page: Page) => page.getByRole('menuitem', { name: 'Compact conversation', ...exact });
const option = (page: Page, name: string) => page.getByRole('menuitemradio', { name, ...exact });

function saveAgent(peer: Peer, agent: Agent, snapshot = false) {
  peer.agents.attempts[0]!.send(snapshot
    ? { change: { case: 'all', value: { agents: [agent] } } }
    : { change: { case: 'saved', value: agent } });
}

let order = 600n;
function saveItem(peer: Peer, item: Item) {
  peer.thread.attempts.at(-1)!.send({ change: { case: 'saved', value: item }, position: { value: order++ } });
}

/** Seeds the records and the harness choices, and returns once the browser opened the watches. */
async function seed(peer: Peer, agent: Agent) {
  await expect.poll(() => [peer.clients, peer.repositories, peer.projects, peer.agents].map(({ attempts }) => attempts.length),
    { message: 'The browser opened the four workspace watches.' }).toEqual([1, 1, 1, 1]);
  await expect.poll(() => peer.choicesClosed()).toBeGreaterThan(0);
  peer.clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [machine] } } });
  peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
  saveAgent(peer, agent, true);
}

/** Seeds the records, shows the lead's column and answers its thread watch with `items`. */
async function openLead(page: Page, peer: Peer, agent: Agent, items: Item[]) {
  await seed(peer, agent);
  await expect(toggle(page)).toBeVisible();
  if (await toggle(page).getAttribute('aria-pressed') === 'false') await toggle(page).click();
  await expect(region(page)).toBeVisible();
  await expect.poll(() => peer.thread.calls.length, { message: 'The shown lead opened its thread watch.' }).toBe(1);
  peer.thread.attempts[0]!.send({ change: { case: 'all', value: { threadRevision: agent.threadRevision!, items } }, position: { value: 500n } });
}

async function call<T>(calls: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => calls.length, { message: label }).toBeGreaterThan(index);
  return calls[index]!;
}

extrasTest('the chat header shows the share of the context window, and "—" without a reading', async ({ page, peer }) => {
  await openLead(page, peer, idle(2n, { context: context(50_000n, 200_000n) }), [goal, answer]);
  await expect(share(page)).toHaveText('25%');
  await expect(share(page)).not.toHaveClass(/warn-text/);

  saveAgent(peer, idle(2n, { context: context(170_000n, 200_000n) }));
  await expect(share(page)).toHaveText('85%');
  await expect(share(page), 'The share turns to the warning colour from 80 percent.').toHaveClass(/warn-text/);

  saveAgent(peer, idle(2n, { context: context(250_000n, 200_000n) }));
  await expect(share(page), 'The share is capped at 100 percent.').toHaveText('100%');

  saveAgent(peer, idle(2n));
  await expect(share(page), 'A new session without a reading shows a dash.').toHaveText('—');
});

extrasTest('a change of model and effort waits for the next turn and shows its notes', async ({ page, peer }) => {
  await openLead(page, peer, working(2n, 1n), [goal, answer]);
  await expect(region(page).getByRole('button', { name: 'Opus 5.5 (Model)', ...exact })).toBeVisible();
  await expect(region(page).getByRole('button', { name: 'High (Effort)', ...exact })).toBeVisible();

  await effortMenu(page).click();
  await expect(page.getByText('Effort, from the next turn', exact)).toBeVisible();
  await option(page, 'Low').click();
  const first = await call(peer.choices.calls, 0, 'SetAgentChoices with the new effort');
  expect(first.body).toMatchObject({ agentId: lead.id, modelId: 'opus', effortId: 'low' });
  expect(first.body.signInId, 'The composer keeps the sign-in.').toBeUndefined();
  expect(first.requestKey).toMatch(/\S/);
  expect(first.reply({})).toBe(true);

  saveAgent(peer, working(2n, 1n, { requestedModelId: 'opus', requestedEffortId: 'low' }));
  await expect(effortMenu(page), 'The menu shows the choice that waits for the next turn.').toHaveText('Low');
  await expect(effortMenu(page)).toHaveAttribute('data-tip', 'Model and effort apply from the next turn');

  saveAgent(peer, idle(3n, { effortId: 'low' }));
  saveItem(peer, note(3n, 1n, 3n, ThreadNoteKind.CHOICES_CHANGED, 'Opus 5.5 · Low'));
  await expect(region(page).getByText('Model and effort changed to Opus 5.5 · Low.', exact)).toBeVisible();
  await expect(effortMenu(page)).toHaveText('Low');
  await expect(effortMenu(page)).not.toHaveAttribute('data-tip', 'Model and effort apply from the next turn');

  await modelMenu(page).click();
  await expect(page.getByText('Model, from the next turn', exact)).toBeVisible();
  await option(page, 'Haiku 5.5').click();
  const second = await call(peer.choices.calls, 1, 'SetAgentChoices with a model without efforts');
  expect(second.body).toMatchObject({ agentId: lead.id, modelId: 'haiku' });
  expect(second.body.effortId, 'A model without efforts names no effort.').toBeUndefined();
  expect(second.requestKey).not.toBe(first.requestKey);
  expect(second.refuse(new ConnectError('The selected agent choice is not available on this machine.', Code.FailedPrecondition))).toBe(true);
  await expect(page.getByText('The selected agent choice is not available on this machine.', exact).last()).toBeVisible();
  await expect(modelMenu(page), 'A refused choice leaves the old one.').toHaveText('Opus 5.5');

  saveItem(peer, note(4n, 1n, 4n, ThreadNoteKind.CHOICES_NOT_CHANGED));
  await expect(region(page).getByText('The model and effort could not be changed.', exact)).toBeVisible();
});

extrasTest('Compact conversation is offered to an idle lead and shows the compaction notes', async ({ page, peer }) => {
  await openLead(page, peer, idle(2n, { context: context(150_000n, 200_000n) }), [goal, answer]);
  await actionsMenu(page).click();
  await expect(compactItem(page)).toBeEnabled();
  await compactItem(page).click();
  const first = await call(peer.compact.calls, 0, 'CompactAgent of the idle lead');
  expect(first.body).toMatchObject({ agentId: lead.id });
  expect(first.requestKey).toMatch(/\S/);
  expect(first.reply({ turn: 3n })).toBe(true);

  saveAgent(peer, working(3n, 3n, { context: context(150_000n, 200_000n) }));
  saveItem(peer, note(3n, 3n, 3n, ThreadNoteKind.COMPACTION_REQUESTED));
  await expect(region(page).getByText('Compaction requested.', exact)).toBeVisible();
  await expect(region(page).getByText('Working', exact).first()).toBeVisible();
  await actionsMenu(page).click();
  await expect(compactItem(page), 'A working lead cannot be compacted.').toBeDisabled();
  await page.keyboard.press('Escape');

  saveItem(peer, note(4n, 3n, 4n, ThreadNoteKind.COMPACTED));
  saveAgent(peer, idle(4n, { context: context(20_000n, 200_000n) }));
  await expect(region(page).getByText('The conversation was compacted.', exact)).toBeVisible();
  await expect(share(page), 'The share drops after the compaction.').toHaveText('10%');

  saveItem(peer, note(5n, 5n, 5n, ThreadNoteKind.COMPACTION_FAILED));
  saveAgent(peer, idle(5n));
  await expect(region(page).getByText('The compaction errored.', exact)).toBeVisible();

  await actionsMenu(page).click();
  await expect(compactItem(page)).toBeEnabled();
  await compactItem(page).click();
  const second = await call(peer.compact.calls, 1, 'A second CompactAgent');
  expect(second.requestKey).not.toBe(first.requestKey);
  expect(second.refuse(new ConnectError('The agent is already answering.', Code.FailedPrecondition))).toBe(true);
  await expect(page.getByText('The agent is already answering.', exact).last()).toBeVisible();
});

extrasTest('a stopped lead keeps the menus and stores a new choice for its next start', async ({ page, peer }) => {
  await openLead(page, peer, stopped(3n), [goal, answer, note(3n, 1n, 3n, ThreadNoteKind.AGENT_STOPPED)]);
  await expect(region(page).getByText(lead.name + ' is stopped.', exact)).toBeVisible();
  await expect(modelMenu(page)).toHaveText('Opus 5.5');
  await expect(share(page)).toHaveText('—');

  await modelMenu(page).click();
  await option(page, 'Haiku 5.5').click();
  const stored = await call(peer.choices.calls, 0, 'SetAgentChoices of a stopped lead');
  expect(stored.body).toMatchObject({ agentId: lead.id, modelId: 'haiku' });
  expect(stored.reply({})).toBe(true);
  saveAgent(peer, stopped(3n, { modelId: 'haiku', effortId: undefined }));
  await expect(modelMenu(page)).toHaveText('Haiku 5.5');
  await expect(effortMenu(page), 'A model without efforts offers no effort menu.').toHaveCount(0);
});

extrasTest('Project Settings sets the model and effort of the lead', async ({ page, peer }) => {
  await seed(peer, idle(2n));
  await page.evaluate((id) => { location.hash = '#/p/' + id + '/settings/agents'; }, project.id);
  const model = page.getByRole('combobox', { name: 'Lead model', ...exact });
  const effort = page.getByRole('combobox', { name: 'Lead effort', ...exact });
  await expect(model).toHaveValue('opus');
  await expect(effort).toHaveValue('high');

  await effort.selectOption('low');
  const first = await call(peer.choices.calls, 0, 'SetAgentChoices from Project Settings');
  expect(first.body).toMatchObject({ agentId: lead.id, modelId: 'opus', effortId: 'low' });
  expect(first.reply({})).toBe(true);
  saveAgent(peer, idle(2n, { requestedModelId: 'opus', requestedEffortId: 'low' }));
  await expect(effort).toHaveValue('low');
  await expect(page.getByRole('status').filter({ hasText: 'Model and effort apply from the next turn' })).toBeVisible();

  saveAgent(peer, idle(3n, { effortId: 'low' }));
  await expect(page.getByRole('status').filter({ hasText: 'Model and effort apply from the next turn' })).toHaveCount(0);

  await model.selectOption('haiku');
  const second = await call(peer.choices.calls, 1, 'SetAgentChoices with a model without efforts');
  expect(second.body).toMatchObject({ agentId: lead.id, modelId: 'haiku' });
  expect(second.body.effortId).toBeUndefined();
});

extrasTest('context meter uses the launch threshold and keeps the smaller native window', async ({ page, peer }) => {
  const contextTarget = { tokens: 400000, source: 'repository', modelId: 'opus', modelOverride: true };
  await openLead(page, peer, idle(2n, { context: context(120000n, 1000000n), contextTarget }), [goal, answer]);
  const meter = region(page).locator('.panel-head, .chat-head').getByRole('button', { name: 'Context usage' });
  await expect(meter).toBeVisible();
  await expect(share(page)).toHaveText('30%');
  await expect(meter).toHaveAttribute('title', /120,000.*400,000.*30%/);
  await meter.click();
  const usage = page.getByRole('dialog', { name: 'Context usage' });
  await expect(usage).toContainText('12% of model window');
  await expect(usage).toContainText('280,000 tokens until target');
  await usage.getByRole('button', { name: 'Close', exact: true }).last().click();
  saveAgent(peer, idle(2n, { context: context(120000n, 200000n), contextTarget }));
  await expect(share(page)).toHaveText('60%');
  await region(page).getByRole('button', { name: 'Context usage' }).click();
  const dialog = page.getByRole('dialog', { name: 'Context usage' });
  await expect(dialog).toContainText('Repository · Model override');
  await expect(dialog).toContainText('smaller window');
  await dialog.getByRole('button', { name: 'Compact now' }).click();
  const request = await call(peer.compact.calls, 0, 'Compact from meter');
  expect(request.body).toMatchObject({ agentId: lead.id });
  request.reply({ turn: 3n });
});
