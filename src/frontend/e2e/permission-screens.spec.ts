// The screens with real requests (stage 1, part 2, item s1-perm-W2): the card in a thread with allow once, deny once
// and always for this project with its rule choices; the choices of a Mode request and the form of a question; the
// bell; the Questions view; Needs attention; the Waiting dock; the open requests in the Command center; and the
// tree's counts and its filter.
//
// The whole website runs against a fixture server that offers the request service.
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, ThreadItemKind, type ThreadItemSchema } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import {
  RequestAction, RequestAnswerer, RequestDecision, RequestOutcome, RequestService, RequestState, type RequestSchema,
} from '@lgtm/api/requests';
import { PermissionLevel } from '@lgtm/api/agents';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type RequestInit = MessageInitShape<typeof RequestSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;

const exact = { exact: true };
const now = Date.now();
const minute = 60_000;

const machine = { id: 'card-machine', name: 'Card machine', state: ClientState.ONLINE, agentLimit: 4 };
const folder = { id: 'card-folder', clientId: machine.id, resolvedPath: '/fixture/card' };
const repository = { id: 'card-repo', name: 'Card repository', folders: [folder] };
const project = { id: 'card-project', name: 'Card project', leadAgentId: 'card-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id };
const quiet = { ...project, id: 'quiet-project', name: 'Quiet project', leadAgentId: 'quiet-lead' };
const lead = {
  id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id, role: AgentRole.PROJECT_LEAD,
  harness: 'codex', state: AgentState.WORKING, activeTurn: 1n, threadRevision: 4n,
};
const builder = { ...lead, id: 'card-builder', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id, harness: 'claude', threadRevision: 0n };
const quietLead = { ...lead, id: quiet.leadAgentId, projectId: quiet.id, state: AgentState.IDLE, activeTurn: undefined };
// The repository's own project, whose lead is the repository agent. It is no project of the tree.
const own = { ...project, id: 'card-repo-project', name: 'Card repository', kind: ProjectKind.REPOSITORY, leadAgentId: 'card-repo-agent' };
const repoAgent = {
  ...lead, id: own.leadAgentId, name: 'Repository agent', projectId: own.id, role: AgentRole.REPOSITORY_AGENT, state: AgentState.WORKING, threadRevision: 2n,
};

const request = (over: RequestInit): RequestInit => ({
  agentId: lead.id, projectId: project.id, clientId: machine.id, turn: 1n, state: RequestState.OPEN,
  askedAt: timestampFromMs(now - 5 * minute), ...over,
});
const command = request({
  id: 'req-command', threadItem: 3n,
  body: { case: 'permission', value: { action: RequestAction.EXECUTE, title: 'Run the tests', subject: { case: 'command', value: 'go test ./src/x' }, folder: '/fixture/card/src' } },
  ruleOptions: [
    { id: 1, match: { action: RequestAction.EXECUTE, match: { case: 'command', value: 'go test ./src/x' } } },
    { id: 2, match: { action: RequestAction.EXECUTE, match: { case: 'commandPrefix', value: 'go test' } } },
  ],
});
const edit = request({
  id: 'req-edit', agentId: builder.id, askedAt: timestampFromMs(now - 20 * minute),
  body: { case: 'permission', value: { action: RequestAction.EDIT, title: 'Change the parser', subject: { case: 'files', value: { paths: ['src/parse.go'] } } } },
  ruleOptions: [{ id: 1, match: { action: RequestAction.EDIT, match: { case: 'folder', value: 'src' } } }],
});
const mode = request({
  id: 'req-mode', askedAt: timestampFromMs(now - 3 * minute),
  body: { case: 'permission', value: { action: RequestAction.MODE, title: 'Leave plan mode', choices: [
    { id: 3, label: 'No, keep planning', allows: false },
    { id: 1, label: 'Yes, and accept edits', allows: true, level: PermissionLevel.EDIT_WITHOUT_ASKING },
  ] } },
});
const form = request({
  id: 'req-form', agentId: builder.id, askedAt: timestampFromMs(now - 2 * minute),
  body: { case: 'question', value: { message: 'Two questions about the release.', questions: [
    { header: 'Branch', text: 'Which branch?', options: [{ label: 'main' }, { label: 'next' }] },
    { header: 'Notes', text: 'What should the notes say?', ownText: true },
  ] } },
});
const refused = request({
  id: 'req-refused', agentId: builder.id, state: RequestState.CLOSED, closedAt: timestampFromMs(now - minute),
  body: { case: 'permission', value: { action: RequestAction.EXECUTE, title: 'Remove the cache', subject: { case: 'command', value: 'rm -rf cache' } } },
  outcome: RequestOutcome.REFUSED_BY_LEVEL, answer: { by: RequestAnswerer.LEVEL, answer: { case: 'decision', value: RequestDecision.DENY } },
});
// Issue 1904: the builder's lead answered this request.
const byLead = request({
  id: 'req-by-lead', agentId: builder.id, state: RequestState.CLOSED, closedAt: timestampFromMs(now - minute),
  body: { case: 'permission', value: { action: RequestAction.EDIT, title: 'Change the notes', subject: { case: 'files', value: { paths: ['notes.md'] } } } },
  outcome: RequestOutcome.ALLOWED, answer: { by: RequestAnswerer.LEAD, answer: { case: 'decision', value: RequestDecision.ALLOW } },
});

const pull = request({
  id: 'req-pull', agentId: repoAgent.id, projectId: own.id, threadItem: 2n,
  body: { case: 'permission', value: { action: RequestAction.EXECUTE, title: 'Pull the base branch', subject: { case: 'command', value: 'git pull' } } },
});

const text = (number: bigint, kind: ThreadItemKind, value: string): Item =>
  ({ number, turn: 1n, threadRevision: number, kind, content: { case: 'text', value } });
const leadItems: Item[] = [
  text(1n, ThreadItemKind.USER, 'Run the tests of the parser.'),
  { number: 2n, turn: 1n, threadRevision: 2n, kind: ThreadItemKind.TOOLS, content: { case: 'tool', value: { title: 'Read the parser' } } },
  { number: 3n, turn: 1n, threadRevision: 3n, kind: ThreadItemKind.REQUEST, requestId: command.id },
  text(4n, ThreadItemKind.AGENT, 'The tests wait for your answer.'),
];
const repoItems: Item[] = [
  text(1n, ThreadItemKind.USER, 'Keep the base branch current.'),
  { number: 2n, turn: 1n, threadRevision: 2n, kind: ThreadItemKind.REQUEST, requestId: pull.id },
];

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const requests = controlledAgentWatch(RequestService.method.watchRequests);
  const settings = controlledAgentWatch(RequestService.method.watchPermissionSettings);
  const answer = controlledAgentUnary(RequestService.method.answerRequest);
  // HTTPS with HTTP/2, so that the many watches of the website do not wait behind six connections of HTTP/1.1.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: 1, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, RequestService.typeName],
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
        yield { change: { case: 'all', value: { projects: [project, quiet, own] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [lead, builder, quietLead, repoAgent] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      for (const endpoint of [thread, requests, settings, answer]) endpoint.register(router);
    },
  });
  // Each thread watch gets its items as soon as it opens: the lead's thread holds the card of its request.
  let fed = 0;
  const feeder = setInterval(() => {
    for (; fed < thread.attempts.length; fed++) {
      const agentId = thread.calls[fed]!.body.agentId;
      thread.attempts[fed]!.send({ change: { case: 'all', value: agentId === lead.id
        ? { threadRevision: 4n, items: leadItems } : agentId === repoAgent.id ? { threadRevision: 2n, items: repoItems } : { threadRevision: 0n, items: [] } } });
    }
  }, 50);
  const close = async () => { clearInterval(feeder); await server.stop(); };
  return { origin: server.origin, close, thread, requests, settings, answer };
}

type Rig = Awaited<ReturnType<typeof peer>> & { web: string };
const cardTest = test.extend<{ rig: Rig }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, web: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});
cardTest.use({ ignoreHTTPSErrors: true });

/** Opens an address of the website and answers the request watches and every thread watch that opens. */
async function open(page: Page, rig: Rig, path: string, list: RequestInit[]) {
  await page.goto(`${rig.web}/#${path}`);
  await expect.poll(() => [rig.requests.attempts.length, rig.settings.attempts.length]).toEqual([1, 1]);
  rig.requests.attempts[0]!.send({ change: { case: 'all', value: { requests: list } } });
  rig.settings.attempts[0]!.send({ change: { case: 'all', value: { settings: [
    { leadLevel: PermissionLevel.AUTOMATIC_REVIEW, workerLevel: PermissionLevel.AUTOMATIC_REVIEW, rulesAnswer: true },
  ] } } });
}

const answerBodies = (rig: Rig) => rig.answer.calls.map(({ body }) => ({
  requestId: body.requestId, answer: body.answer.case, value: body.answer.value, ruleOption: body.ruleOption,
}));

cardTest('a request waits as a card in its thread and on the bell, and the owner answers it always with a chosen rule', async ({ page, rig }) => {
  await open(page, rig, '/home', [command, edit, refused]);

  // The bell lists the open requests with the longest wait first, and opens the request in its agent's thread.
  const bell = page.getByRole('button', { name: /2 open requests/ });
  await expect(bell).toBeVisible();
  await bell.click();
  const entries = page.getByRole('menuitem').filter({ hasText: /Change the parser|Run the tests/ });
  await expect(entries).toHaveText([/Change the parser/, /Run the tests/]);
  await entries.nth(1).click();
  await expect(page).toHaveURL(new RegExp(`conversation/${lead.id}\\?req=${command.id}$`));

  const card = page.getByRole('region', { name: 'Approval: Run the tests', ...exact });
  await expect(card).toBeVisible();
  await expect(card).toBeFocused();
  await expect(card.getByText('go test ./src/x', exact)).toBeVisible();
  await expect(card.getByText('/fixture/card/src', exact)).toBeVisible();
  await card.getByRole('button', { name: 'Copy the command', ...exact }).click();
  await expect(card.getByRole('button', { name: 'Copied the command', ...exact })).toBeVisible();
  await card.getByRole('button', { name: 'Copy the folder', ...exact }).click();
  await expect(card.getByRole('button', { name: 'Copied the folder', ...exact })).toBeVisible();
  // The card sits at its item: after the tool call that it is about, and before the agent's next message.
  const order = await page.evaluate(() => {
    const at = (el: Element | null | undefined) => el?.getBoundingClientRect().top ?? NaN;
    const thread = document.querySelector('[data-thread-layout]');
    const tool = [...(thread?.querySelectorAll('*') ?? [])].find((el) => el.children.length === 0 && el.textContent === 'Read the parser');
    const reply = [...(thread?.querySelectorAll('*') ?? [])].find((el) => el.children.length === 0 && el.textContent === 'The tests wait for your answer.');
    return [at(tool), at(document.getElementById('req-req-command')), at(reply)];
  });
  expect(order[0]).toBeLessThan(order[1]!);
  expect(order[1]).toBeLessThan(order[2]!);

  // "Always" answers with the rule that the owner chose among the request's rule options.
  await card.getByRole('radio', { name: 'Commands that start with go test', ...exact }).check();
  await card.getByRole('button', { name: 'More ways to allow', ...exact }).click();
  await page.getByRole('menuitem', { name: 'Always allow', ...exact }).click();
  await expect.poll(() => answerBodies(rig)).toEqual([
    { requestId: command.id, answer: 'decision', value: RequestDecision.ALLOW, ruleOption: 2 },
  ]);
  const closed: RequestInit = {
    ...command, state: RequestState.CLOSED, outcome: RequestOutcome.ALLOWED_BY_RULE, closedAt: timestampFromMs(Date.now()),
    answer: { by: RequestAnswerer.OWNER, answer: { case: 'decision', value: RequestDecision.ALLOW } },
    rule: { id: 'rule-1', projectId: project.id, allow: true, match: { action: RequestAction.EXECUTE, match: { case: 'commandPrefix', value: 'go test' } } },
  };
  rig.answer.calls[0]!.reply({ request: closed });
  rig.requests.attempts[0]!.send({ change: { case: 'saved', value: closed } });
  const answered = page.getByRole('region', { name: 'Answered: Run the tests', ...exact });
  await expect(answered.getByText('Allowed by you, always for this project.', exact)).toBeVisible();
  await expect(answered.getByText('Rule: Commands that start with go test', exact)).toBeVisible();
  await expect(answered.getByRole('button', { name: 'Allow', ...exact })).toHaveCount(0);
});

cardTest('the tree counts open requests and its filter keeps the projects that wait', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The tree is the same on a phone; the desktop run covers it.');
  await open(page, rig, '/home', [command, edit, refused]);
  const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
  await tree.getByRole('button', { name: 'Expand Card repository', ...exact }).click();
  const projectRow = tree.locator('.tree-row.project', { hasText: 'Card project' });
  await expect(projectRow.locator('.state')).toHaveText('2');
  await tree.getByRole('button', { name: 'Expand Card project', ...exact }).click();
  await expect(tree.locator('.tree-row.agent', { hasText: 'Builder 1' }).locator('.state')).toHaveText('1 request');
  await expect(tree.getByText('Quiet project', exact)).toBeVisible();

  await page.getByRole('button', { name: 'Only projects needing you', ...exact }).click();
  await expect(tree.getByText('Quiet project', exact)).toHaveCount(0);
  await expect(tree.getByText('Card project', exact)).toBeVisible();
});

cardTest('Questions, Needs attention, the Command center and the Waiting dock answer every kind of request', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The views are checked at the width where they stand side by side.');
  await open(page, rig, `/p/${project.id}/center`, [command, edit, mode, form, refused, byLead]);

  // The Command center lists the project's open requests, and the lead's column has the Waiting dock above its box.
  const widget = page.locator('.cc-grid').getByRole('link', { name: /Run the tests/ });
  await expect(widget).toBeVisible();
  await expect(page.locator('.cc-grid .cc-row .kind')).toHaveText(['Approval', 'Approval', 'Approval', 'Question']);
  const dock = page.locator('[data-waiting-dock]');
  await expect(dock.getByRole('button', { name: /Waiting on 4 answers/ })).toBeVisible();
  await dock.getByRole('button', { name: /Waiting on 4 answers/ }).click();
  await expect(dock.getByRole('region', { name: 'Approval: Change the parser', ...exact }).getByText('src/parse.go', exact)).toBeVisible();
  await dock.getByRole('region', { name: 'Approval: Change the parser', ...exact }).getByRole('button', { name: 'Allow', ...exact }).click();
  await expect.poll(() => answerBodies(rig).at(-1)).toEqual({ requestId: edit.id, answer: 'decision', value: RequestDecision.ALLOW, ruleOption: undefined });

  // A Mode request offers its choices, and a form answers every question.
  await page.goto(`${rig.web}/#/p/${project.id}/questions/${mode.id}`);
  const doc = page.locator('article.qd');
  await expect(doc.getByRole('button', { name: 'No, keep planning', ...exact })).toBeVisible();
  await doc.getByRole('button', { name: 'Yes, and accept edits', ...exact }).click();
  await expect.poll(() => answerBodies(rig).at(-1)).toEqual({ requestId: mode.id, answer: 'choice', value: 1, ruleOption: undefined });

  await page.goto(`${rig.web}/#/p/${project.id}/questions/${form.id}`);
  await doc.getByRole('radio', { name: 'next', ...exact }).check();
  await doc.getByRole('textbox', { name: 'Your own answer to Notes', ...exact }).fill('Fixes only.');
  await doc.getByRole('button', { name: 'Send answer', ...exact }).click();
  await expect.poll(() => rig.answer.calls.at(-1)?.body.requestId).toBe(form.id);
  const sent = rig.answer.calls.at(-1)!.body.answer;
  expect(sent.case === 'answers' && sent.value.answers.map(({ options, text }) => [options, text])).toEqual([[[1], undefined], [[], 'Fixes only.']]);

  // A refusal by the level is a closed card that says so.
  await page.goto(`${rig.web}/#/p/${project.id}/questions/${refused.id}`);
  await expect(doc.getByText("Refused by the agent's permission level.")).toBeVisible();
  // An answer of the builder's lead is a closed card that names the lead.
  await page.goto(`${rig.web}/#/p/${project.id}/questions/${byLead.id}`);
  await expect(doc.getByText('Allowed once by the lead.')).toBeVisible();

  // Needs attention opens a request's card in place, and Deny answers it once.
  await page.goto(`${rig.web}/#/home`);
  await page.getByRole('button', { name: 'Show Run the tests', ...exact }).click();
  const card = page.getByRole('region', { name: 'Approval: Run the tests', ...exact });
  await expect(card.getByText('go test ./src/x', exact)).toBeVisible();
  await card.getByRole('button', { name: 'Deny', ...exact }).click();
  await expect.poll(() => answerBodies(rig).at(-1)).toEqual({ requestId: command.id, answer: 'decision', value: RequestDecision.DENY, ruleOption: undefined });
});

// Issue 1549: each request on Needs attention opens and closes on its own, so opening a second one keeps the first open.
cardTest('Needs attention opens and closes each request on its own', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The rows are the same on a phone; the desktop run covers the toggles.');
  await open(page, rig, '/home', [command, edit]);
  const tests = page.getByRole('region', { name: 'Approval: Run the tests', ...exact });
  const parser = page.getByRole('region', { name: 'Approval: Change the parser', ...exact });
  await page.getByRole('button', { name: 'Show Run the tests', ...exact }).click();
  await expect(tests).toBeVisible();
  await page.getByRole('button', { name: 'Show Change the parser', ...exact }).click();
  await expect(parser).toBeVisible();
  await expect(tests).toBeVisible();
  await page.getByRole('button', { name: 'Hide Run the tests', ...exact }).click();
  await expect(tests).toHaveCount(0);
  await expect(parser).toBeVisible();
});

// Issue 1567: an answered row of the Questions list does not put the answer beside the asking agent's picture, and it
// gives the answer's time as the question's page gives it.
cardTest('an answered row of the Questions list marks the answer and gives the page time', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'A phone shows the list or the page, not both; the desktop run compares them.');
  await open(page, rig, `/p/${project.id}/questions/${refused.id}`, [command, refused]);
  const row = page.locator('nav.qv-list .qv-row').filter({ hasText: 'Remove the cache' });
  await expect(row).toBeVisible();
  await expect(row.locator('.avatar')).toHaveCount(0);
  await expect(row.locator('.qv-done')).toBeVisible();
  const waiting = page.locator('nav.qv-list .qv-row').filter({ hasText: 'Run the tests' });
  await expect(waiting.locator('.avatar')).toHaveCount(1);
  const fact = page.locator('article.qd .qd-meta span').filter({ hasText: /^Answered/ });
  await expect(fact).toHaveText(/^Answered\d{2}:\d{2}$/);
  const shown = (await fact.textContent())!.replace(/^Answered/, '');
  await expect(row.locator('time')).toHaveText(shown);
});

cardTest('a request of the repository agent opens on the repository page, and its Command center lists it', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The places are the same on a phone; the desktop run covers the addresses.');
  await open(page, rig, '/home', [pull]);
  const bell = page.getByRole('button', { name: /1 open request/ });
  await expect(bell).toBeVisible();
  await bell.click();
  await page.getByRole('menuitem').filter({ hasText: /Pull the base branch/ }).click();
  await expect(page).toHaveURL(new RegExp(`#/r/${repository.id}\\?req=${pull.id}$`));
  const card = page.getByRole('region', { name: 'Approval: Pull the base branch', ...exact });
  await expect(card).toBeVisible();
  await expect(card.getByText('git pull', exact)).toBeVisible();

  await page.goto(`${rig.web}/#/r/${repository.id}`);
  const row = page.locator('.cc-grid').getByRole('link', { name: /Pull the base branch/ });
  await expect(row).toBeVisible();
  await expect(row).toHaveAttribute('href', `#/r/${repository.id}?req=${pull.id}`);
});
