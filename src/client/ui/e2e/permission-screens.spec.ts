// The screens with real requests (stage 1, part 2, item s1-perm-W2): the card in a thread with allow once, deny once
// and always for this project with its rule choices; the choices of a Mode request and the form of a question; the
// bell; the Questions view; Needs attention; the Waiting dock; the open requests in the Command center; and the
// tree's counts and its filter.
//
// The whole website runs against a fixture server that offers the request service.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, MessageDelivery, MessageOrigin, MessageUndeliveredReason, ThreadItemKind, type ThreadItemSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import {
  RequestAction, RequestAnswerer, RequestDecision, RequestOutcome, RequestService, RequestState,
  type Request as RequestRecord, type RequestSchema, type WatchRequestsResponseSchema,
} from '@lgtm/api/requests';
import { PermissionLevel } from '@lgtm/api/agents';
import { SessionService } from '@lgtm/api/session';
import { TestRunState, TestService } from '@lgtm/api/tests';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

// The fixture builds plain initializers, including when it adds an answer to an open request.
type RequestInit = Exclude<MessageInitShape<typeof RequestSchema>, RequestRecord>;
type Item = MessageInitShape<typeof ThreadItemSchema>;

const exact = { exact: true };
const now = Date.now();
const minute = 60_000;

const machine = { id: 'card-machine', name: 'Card machine', state: RunnerState.ONLINE, agentLimit: 4 };
const folder = { id: 'card-folder', runnerId: machine.id, resolvedPath: '/fixture/card' };
const repository = { id: 'card-repo', name: 'Card repository', folders: [folder] };
const project = { id: 'card-project', name: 'Card project', leadAgentId: 'card-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const quiet = { ...project, id: 'quiet-project', name: 'Quiet project', leadAgentId: 'quiet-lead' };
const lead = {
  id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD,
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
  agentId: lead.id, projectId: project.id, runnerId: machine.id, turn: 1n, state: RequestState.OPEN,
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
  const fixture = { olderQuestion: false, tests: false, requests: [] as RequestInit[] };
  const repoWindow = [text(3n, ThreadItemKind.AGENT, 'Waiting for your choice.')];
  const history: { agentId: string; before: bigint; signal: AbortSignal }[] = [];
  let releaseHistory!: (items: Item[]) => void;
  const olderPage = new Promise<Item[]>(resolve => { releaseHistory = resolve; });
  const runs = controlledAgentWatch(TestService.method.watchTestRuns);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const repoWatch = () => thread.attempts[thread.calls.findLastIndex(({ body }) => body.agentId === repoAgent.id)]!;
  const saveRepoItem = (value: Item) => {
    repoWindow.push(value);
    repoWatch().send({ change: { case: 'saved', value } });
  };
  const requests = controlledWatch<MessageInitShape<typeof WatchRequestsResponseSchema>>();
  const saveRequest = (value: RequestInit) => {
    fixture.requests = fixture.requests.map(r => r.id === value.id ? value : r);
    requests.attempts.at(-1)?.send({ change: { case: 'saved', value } });
  };
  const answer = controlledAgentUnary(RequestService.method.answerRequest);
  // HTTPS with HTTP/2, so that the many watches of the website do not wait behind six connections of HTTP/1.1.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, RequestService.typeName, ...(fixture.tests ? [TestService.typeName] : [])],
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
        yield { change: { case: 'all', value: { projects: [project, quiet, own] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [lead, builder, quietLead, fixture.tests
          ? { ...repoAgent, state: AgentState.IDLE, activeTurn: undefined }
          : fixture.olderQuestion ? { ...repoAgent, threadRevision: repoWindow.at(-1)!.threadRevision } : repoAgent] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [] } } };
        await untilAborted(signal);
      });
      // Every reconnect starts with the latest state, including answers
      // committed while the previous watch was disconnected.
      router.rpc(RequestService.method.watchRequests, (_, { signal }) => {
        const frames = requests.read(signal);
        requests.attempts.at(-1)!.send({ change: { case: 'all', value: { requests: fixture.requests } } });
        return frames;
      });
      router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { settings: [
          { leadLevel: PermissionLevel.AUTOMATIC_REVIEW, workerLevel: PermissionLevel.AUTOMATIC_REVIEW, rulesAnswer: true },
        ] } } };
        await untilAborted(signal);
      });
      // The older page stays available to replacement watches once released.
      router.rpc(AgentService.method.listThreadItems, async ({ agentId, before }, { signal }) => {
        history.push({ agentId, before, signal });
        if (!fixture.olderQuestion || agentId !== repoAgent.id || before !== 3n) {
          throw new ConnectError('Unexpected thread history cursor.', Code.InvalidArgument);
        }
        const items = await Promise.race([olderPage, untilAborted(signal)]);
        if (!items) throw new ConnectError('The history read ended.', Code.Canceled);
        return { items };
      });
      for (const endpoint of [thread, answer, runs]) endpoint.register(router);
    },
  });
  // Each thread watch gets its items as soon as it opens: the lead's thread holds the card of its request.
  let fed = 0;
  const feeder = setInterval(() => {
    for (; fed < thread.attempts.length; fed++) {
      const agentId = thread.calls[fed]!.body.agentId;
      if (fixture.olderQuestion && agentId === repoAgent.id) {
        thread.attempts[fed]!.send({ change: { case: 'all', value: {
          threadRevision: repoWindow.at(-1)!.threadRevision, items: [...repoWindow], hasOlderItems: true,
        } } });
        continue;
      }
      thread.attempts[fed]!.send({ change: { case: 'all', value: agentId === lead.id
        ? { threadRevision: 4n, items: leadItems } : agentId === repoAgent.id ? { threadRevision: 2n, items: repoItems } : { threadRevision: 0n, items: [] } } });
    }
  }, 50);
  const close = async () => { clearInterval(feeder); await server.stop(); };
  return { origin: server.origin, close, thread, requests, saveRequest, answer, fixture, history, releaseHistory, repoWatch, saveRepoItem, runs };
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
  rig.fixture.requests = list;
  await page.goto(`${rig.web}/#${path}`);
  await expect.poll(() => rig.requests.attempts.length).toBeGreaterThan(0);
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
  rig.saveRequest(closed);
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

  // The Command center lists the project's open requests. The lead's column has the Waiting dock above its box.
  const requests = page.getByRole('region', { name: 'Open requests', ...exact });
  const widget = requests.getByRole('link', { name: /Run the tests/ });
  await expect(widget).toBeVisible();
  await expect(requests.locator('.cc-row .kind')).toHaveText(['Approval', 'Approval', 'Approval', 'Question']);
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

cardTest('an owner answer follows its request identifier through sending and delivery', async ({ page, rig }) => {
  const question = request({
    id: command.id, threadItem: 3n, recommendation: 'Blue',
    body: { case: 'question', value: { questions: [{ text: 'Which colour?', options: [{ label: 'Blue' }] }] } },
  });
  await open(page, rig, `/p/${project.id}/conversation/${lead.id}`, [question]);
  const card = page.locator('#req-' + question.id);
  await expect(card.getByRole('button', { name: /^(Accept|Deny)$/ })).toHaveCount(0);
  const accept = card.getByRole('button', { name: 'Send answer', ...exact });
  await expect(accept).toBeDisabled();
  await card.getByRole('radio', { name: /Blue/ }).check();
  await accept.click();
  await expect(card.getByRole('status')).toHaveText('Submitting your answer…');
  await expect(accept).toBeDisabled();
  await expect.poll(() => rig.answer.calls.length).toBe(1);
  const closed: RequestInit = {
    ...question, state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: timestampFromMs(now),
    answer: { by: RequestAnswerer.OWNER, answer: { case: 'accepted', value: true } },
  };
  rig.answer.calls[0]!.reply({ request: closed });
  await expect(card.getByRole('status')).toHaveText(/Delivery to the agent is unconfirmed/);
  await expect(accept).toBeDisabled();
  rig.saveRequest(closed);
  await expect(card.getByText('Accepted', exact)).toBeVisible();

  const thread = rig.thread.attempts[rig.thread.calls.findLastIndex(({ body }) => body.agentId === lead.id)]!;
  let revision = 4n;
  const save = (number: bigint, answeredRequestId: string | undefined, delivery: MessageDelivery, origin = MessageOrigin.OWNER, undeliveredReason = MessageUndeliveredReason.UNSPECIFIED) =>
    thread.send({ change: { case: 'saved', value: {
      ...text(number, ThreadItemKind.USER, 'Blue'), threadRevision: ++revision, origin, answeredRequestId, delivery, undeliveredReason,
    } } });
  save(5n, undefined, MessageDelivery.NOT_DELIVERED, MessageOrigin.OWNER, MessageUndeliveredReason.AGENT_STOPPED);
  save(6n, question.id, MessageDelivery.NOT_DELIVERED, MessageOrigin.AGENT);
  save(7n, 'another-question', MessageDelivery.BEGAN_TURN);
  await expect(page.locator('.mine').getByText('Your answer started a new turn.', exact)).toBeVisible();
  await expect(card.getByRole('status')).toHaveText(/unconfirmed/);
  // An ordinary message says too that it did not reach the agent, and it goes back into the message box.
  const alerts = page.locator('[data-thread-layout]').getByRole('alert');
  await expect(alerts).toHaveText(['Not delivered. The agent stopped before it read this message.']);
  const box = page.getByRole('textbox', { name: 'Message', ...exact });
  await box.fill('First, check this.');
  await page.locator('[data-message-item="5"]').getByRole('button', { name: 'Put back in the message box' }).click();
  await expect(box).toHaveValue('First, check this.\n\nBlue');
  await expect(box).toBeFocused();
  save(8n, question.id, MessageDelivery.SENT);
  await expect(card.getByRole('status')).toHaveText('Sending your answer to the agent…');
  save(8n, question.id, MessageDelivery.STEERED);
  await expect(card.getByRole('status')).toHaveText('The agent received your answer in the current turn.');
  save(9n, 'another-question-2', MessageDelivery.NOT_DELIVERED, MessageOrigin.OWNER, MessageUndeliveredReason.SEND_LIMIT);
  const answer = page.locator('[data-message-item="9"]');
  await expect(answer.getByRole('alert')).toHaveText('Not delivered. The agent’s process died each time it received this message.');
  await expect(answer.getByRole('button', { name: 'Put back in the message box' })).toBeVisible();
  await expect(card.getByRole('status')).toHaveText(/current turn/);
  expect(rig.answer.calls).toHaveLength(1);
});

cardTest('an answered question keeps the owner reply separate and compact', async ({ page, rig }) => {
  const title = 'Verify the preview entry point';
  const prompt = 'Two checks remain. Check 2, "Render the icon": the toolbar is correct. ' +
    'The embedded preview is blocked by the browser. '.repeat(10) + 'How should these checks be judged?';
  const reply = 'Independent verification passed both checks across all nine routes, including the embedded frames. ' +
    'There were no console errors and no external requests. Both desktop and phone sizes passed in light and dark themes. ' +
    'Accept the verification evidence and continue the import without changing the project scope.';
  const question = request({
    id: command.id, threadItem: 3n, state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: timestampFromMs(now),
    body: { case: 'question', value: { questions: [{ header: title, text: prompt, ownText: true }] } },
    answer: { by: RequestAnswerer.OWNER, answer: { case: 'answers', value: { answers: [{ text: reply }] } } },
  });
  await open(page, rig, `/p/${project.id}/conversation/${lead.id}`, [question]);
  await expect(page.locator('#req-' + question.id)).toBeVisible();
  const thread = rig.thread.attempts[rig.thread.calls.findLastIndex(({ body }) => body.agentId === lead.id)]!;
  const message = `The owner answered "${prompt}": ${reply}`;
  thread.send({ change: { case: 'saved', value: {
    ...text(5n, ThreadItemKind.USER, message), origin: MessageOrigin.OWNER, answeredRequestId: question.id, delivery: MessageDelivery.BEGAN_TURN,
  } } });
  const bubble = page.locator('[data-message-item="5"] .thread-answer');
  await expect(bubble.locator('summary')).toHaveText(title);
  await expect(bubble).not.toContainText('The owner answered');
  await expect(bubble.locator('.thread-answer-question')).toBeHidden();
  await expect(bubble.locator('.thread-answer-text')).toHaveText(reply);
  await expect(bubble.getByRole('status')).toHaveText('Your answer started a new turn.');
  await expect(bubble.getByRole('button', { name: 'Show more' })).toBeVisible();
  expect(await bubble.evaluate(el => el.scrollWidth <= el.clientWidth && el.clientHeight < 185)).toBe(true);
  const original = page.locator('.thread-answered');
  await expect(original.locator('summary')).toContainText(title);
  await expect(original.locator('#req-' + question.id)).toBeHidden();
  await bubble.getByRole('button', { name: 'Show more' }).click();
  await expect(bubble.locator('.thread-answer-question')).toBeHidden();
  expect(await bubble.locator('.thread-answer-text').evaluate(el => el.clientHeight >= el.scrollHeight)).toBe(true);
  await bubble.getByRole('button', { name: 'Show less' }).click();
  await bubble.locator('summary').press('Enter');
  await expect(bubble.locator('.thread-answer-question')).toBeVisible();
  await expect(bubble.locator('.thread-answer-question')).toHaveText(prompt);
  await original.locator('summary').click();
  await expect(original.locator('#req-' + question.id)).toBeVisible();
  thread.send({ change: { case: 'saved', value: { ...text(6n, ThreadItemKind.USER, message), origin: MessageOrigin.OWNER } } });
  await expect(page.locator('[data-message-item="6"]')).toContainText(message);
  // An earlier question may have aged out of the request feed.
  const accepted = 'The owner accepted your recommendation for "Which branch?": Release';
  thread.send({ change: { case: 'saved', value: {
    ...text(7n, ThreadItemKind.USER, accepted), origin: MessageOrigin.OWNER, answeredRequestId: 'older', delivery: MessageDelivery.NOT_DELIVERED,
  } } });
  const older = page.locator('[data-message-item="7"]');
  await expect(older.locator('summary')).toHaveText('Which branch?');
  await expect(older.locator('.thread-answer-text')).toHaveText('Release');
  await expect(older.getByRole('alert')).toBeVisible();
});

cardTest('a native form retains a refused answer and closes without claiming chat delivery', async ({ page, rig }) => {
  await open(page, rig, `/p/${project.id}/questions/${form.id}`, [form]);
  const doc = page.locator('article.qd');
  const notes = doc.getByRole('textbox', { name: 'Your own answer to Notes', ...exact });
  const next = doc.getByRole('radio', { name: 'next', ...exact });
  const send = doc.getByRole('button', { name: 'Send answer', ...exact });
  await next.check();
  await notes.fill('Fixes only.');
  await send.click();
  await expect(notes).toBeDisabled();
  await expect.poll(() => rig.answer.calls.length).toBe(1);
  const error = 'The answer is not one the request offers.';
  rig.answer.calls[0]!.refuse(new ConnectError(error, Code.InvalidArgument));
  await expect(doc.getByRole('alert')).toHaveText(error);
  await expect(notes).toHaveValue('Fixes only.');
  await expect(next).toBeChecked();
  await notes.fill('All changes.');
  await send.click();
  await expect.poll(() => rig.answer.calls.length).toBe(2);
  const closed: RequestInit = {
    ...form, state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: timestampFromMs(now),
    answer: { by: RequestAnswerer.OWNER, answer: { case: 'answers', value: { answers: [{ options: [1] }, { text: 'All changes.' }] } } },
  };
  rig.answer.calls[1]!.reply({ request: closed });
  await expect(doc.getByRole('status')).toHaveText('Answer submitted.');
  await expect(send).toBeDisabled();
  rig.saveRequest(closed);
  await expect(send).toHaveCount(0);
  await expect(doc.getByRole('status')).toHaveText('Answer submitted.');
  await expect(doc.getByRole('alert')).toHaveCount(0);
});

cardTest('a native delivery failure points to manual recovery without reopening the form', async ({ page, rig }) => {
  await open(page, rig, `/p/${project.id}/questions/${form.id}`, [{
    ...form, state: RequestState.CLOSED, outcome: RequestOutcome.NOT_DELIVERED, closedAt: timestampFromMs(now),
  }]);
  const doc = page.locator('article.qd');
  await expect(doc.getByRole('alert')).toHaveText(/Delivery failed.*reopen the question/);
  await expect(doc.getByRole('button', { name: 'Send answer' })).toHaveCount(0);
  expect(rig.answer.calls).toHaveLength(0);
});

cardTest('a repository question outside the loaded thread stays answerable and follows only its own receipt', async ({ page, rig }, info) => {
  rig.fixture.olderQuestion = true;
  const question = request({
    id: 'repo-older-question', agentId: repoAgent.id, projectId: own.id, threadItem: 2n,
    body: { case: 'question', value: { questions: [{ text: 'Which test?', options: [{ label: 'Parser' }] }] } },
  });
  await open(page, rig, `/r/${repository.id}`, [question]);
  if (info.project.name === 'phone') await page.getByRole('button', { name: 'Show the conversation with the repository agent' }).click();
  const card = page.locator('[data-waiting-dock] #req-' + question.id);
  await expect(card).toBeInViewport();
  await expect(page.locator('.panel-head').getByText('Question', exact)).toHaveCount(0);
  await expect(page.locator('[data-agent-activity]')).toContainText('Waiting for you');
  await card.getByLabel('Parser').check();
  const activePages = () => rig.history.filter(call => !call.signal.aborted);
  const cursor = { agentId: repoAgent.id, before: 3n };
  await expect.poll(activePages).toMatchObject([cursor]);
  const first = activePages()[0]!;
  // Replace the watch while its page is still pending. The marker stays
  // visible at the same cursor, but only the replacement can supply history.
  rig.repoWatch().send('end');
  await expect.poll(() => first.signal.aborted).toBe(true);
  await expect.poll(activePages).toMatchObject([cursor]);
  rig.releaseHistory([repoItems[0]!, { ...repoItems[1]!, requestId: question.id }]);
  await expect(page.getByText('Keep the base branch current.', exact)).toBeVisible();
  await expect(card).toHaveCount(1);
  await expect(card.getByLabel('Parser')).toBeChecked();
  await card.getByRole('button', { name: 'Send answer' }).click();
  await expect.poll(() => rig.answer.calls.length).toBe(1);
  expect(rig.answer.calls[0]!.body.requestId).toBe(question.id);
  const closed: RequestInit = {
    ...question, state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: timestampFromMs(now),
    answer: { by: RequestAnswerer.OWNER, answer: { case: 'answers', value: { answers: [{ options: [0] }] } } },
  };
  rig.answer.calls[0]!.reply({ request: closed });
  // The original stream ends before the request update. The replacement
  // snapshot must remove the form without sending the answer again.
  const watches = rig.requests.attempts.length;
  rig.requests.attempts.at(-1)!.send('end');
  rig.saveRequest(closed);
  await expect.poll(() => rig.requests.attempts.length).toBeGreaterThan(watches);
  rig.saveRepoItem({
    ...text(4n, ThreadItemKind.USER, 'The owner answered "Which test?": Parser'), turn: 4n, origin: MessageOrigin.OWNER,
    answeredRequestId: question.id, delivery: MessageDelivery.BEGAN_TURN,
  });
  const receipt = page.locator('[data-thread-layout] .mine').getByText('Your answer started a new turn.', exact);
  await expect(receipt).toBeVisible();
  await expect(page.locator('.mine .thread-answer-text')).toHaveText('Parser');
  await expect(page.locator('.mine summary')).toHaveText('Which test?');
  await expect(page.locator('.mine .thread-answer .link')).toHaveCount(0);
  // Reopening the thread must restore both the receipt and the older page.
  const reads = rig.history.length;
  rig.repoWatch().send('end');
  await expect.poll(() => rig.history.length).toBeGreaterThan(reads);
  await expect(page.getByText('Keep the base branch current.', exact)).toBeVisible();
  await expect(receipt).toBeVisible();
  await expect(page.getByRole('button', { name: 'Go to question', exact: true })).toHaveCount(0);
  expect(rig.answer.calls).toHaveLength(1);
});

cardTest('the idle repository agent waits only for its own unfinished tests', async ({ page, rig }, info) => {
  rig.fixture.tests = true;
  await open(page, rig, `/r/${repository.id}`, []);
  if (info.project.name === 'phone') await page.getByRole('button', { name: 'Show the conversation with the repository agent' }).click();
  await expect.poll(() => rig.runs.calls.length).toBe(1);
  expect(rig.runs.calls[0]!.body.repositoryId).toBe(repository.id);
  const ownRun = { id: 'own', repositoryId: repository.id, agentId: repoAgent.id, state: TestRunState.QUEUED };
  const other = { ...ownRun, id: 'other', agentId: builder.id, state: TestRunState.RUNNING };
  const watch = rig.runs.attempts[0]!;
  watch.send({ change: { case: 'all', value: { runs: [ownRun, other] } } });
  const waiting = page.getByText('Waiting for tests', exact);
  await expect(waiting.first()).toBeVisible();
  watch.send({ change: { case: 'saved', value: { ...ownRun, state: TestRunState.FAILED } } });
  await expect(waiting).toHaveCount(0);
  await expect(page.getByText('Idle', exact).first()).toBeVisible();
});

cardTest('a new question is pinned below later output and a recommendation never becomes a yes or no', async ({ page, rig }) => {
  const figma = request({
    id: command.id, threadItem: 3n, recommendation: 'Recreate screens from the running app',
    body: { case: 'question', value: { questions: [{
      header: 'Figma source', text: 'Do you have a Figma file?', ownText: true,
      options: [{ label: 'I have a Figma link' }, { label: 'Keep the existing file' }],
    }] } },
  });
  const second = request({
    id: 'second', threadItem: 5n,
    body: { case: 'question', value: { questions: [{ text: 'Which mockups should I use?', ownText: true }] } },
  });
  await open(page, rig, `/p/${project.id}/conversation/${lead.id}?req=${figma.id}`, [figma, second]);
  const dock = page.locator('[data-waiting-dock]');
  const card = dock.locator('#req-' + figma.id);
  await expect(card).toBeFocused();
  await expect(page.locator('#req-' + figma.id)).toHaveCount(1);
  await expect(dock.getByRole('button', { name: /Waiting on 2 answers/ })).toBeVisible();
  const current = rig.thread.attempts[rig.thread.calls.findLastIndex(({ body }) => body.agentId === lead.id)]!;
  current.send({ change: { case: 'saved', value: text(5n, ThreadItemKind.AGENT, 'The import report. '.repeat(800)) } });
  await expect(page.locator('[data-thread-layout]')).toContainText('The import report.');
  await expect(card).toBeInViewport();
  await expect(card.getByText('Recommended', exact)).toBeVisible();
  await expect(card.getByRole('radio')).toHaveCount(3);
  await expect(card.getByRole('button', { name: 'Send answer' })).toBeDisabled();
  await card.getByRole('radio', { name: 'I have a Figma link' }).check();
  const toggle = dock.getByRole('button', { name: /Waiting on 2 answers/ });
  await toggle.click();
  await expect(card).toBeHidden();
  await toggle.click();
  await expect(card.getByRole('radio', { name: 'I have a Figma link' })).toBeChecked();
  await card.getByRole('button', { name: 'Send answer' }).click();
  await expect.poll(() => rig.answer.calls.length).toBe(1);
  const sent = rig.answer.calls[0]!.body.answer;
  expect(sent.case === 'answers' && sent.value.answers[0]?.options).toEqual([0]);
});

for (const choice of ['Start import project', 'Not now', 'Only import mockups.']) {
  cardTest('a project question sends only the explicit answer ' + choice, async ({ page, rig }, info) => {
    const options = [{ label: 'Start import project' }, { label: 'Not now' }];
    const proposal = request({
      id: pull.id, agentId: repoAgent.id, projectId: own.id, threadItem: 2n,
      body: { case: 'question', value: { questions: [{
        header: 'Import project', text: 'Would you like to start the project?', ownText: true, options,
      }] } },
    });
    await open(page, rig, `/r/${repository.id}`, [proposal]);
    if (info.project.name === 'phone') await page.getByRole('button', { name: 'Show the conversation with the repository agent' }).click();
    const card = page.locator('[data-waiting-dock] #req-' + proposal.id);
    const send = card.getByRole('button', { name: 'Send answer' });
    await expect(send).toBeDisabled();
    await expect(card.locator('input:checked')).toHaveCount(0);
    const index = options.findIndex(o => o.label === choice);
    if (index < 0) await card.getByRole('textbox').fill(choice);
    else await card.getByRole('radio', { name: choice }).check();
    await send.click();
    await expect.poll(() => rig.answer.calls.length).toBe(1);
    const sent = rig.answer.calls[0]!.body.answer;
    expect(sent.case === 'answers' && sent.value.answers.map(({ options, text }) => [options, text])).toEqual(
      index < 0 ? [[[], choice]] : [[[index], undefined]]);
  });
}

cardTest('a long question stays in the answer form and has one short navigation line', async ({ page, rig }) => {
  const text = 'Which branch should receive the remaining changes after all tests pass on the current checkout?';
  const choice = request({
    id: 'req-long', agentId: builder.id, askedAt: timestampFromMs(now - minute),
    body: { case: 'question', value: { questions: [{ text, options: [{ label: 'Release branch' }] }] } },
  });
  await open(page, rig, `/p/${project.id}/center`, [choice]);
  const link = page.getByRole('region', { name: 'Open requests', exact: true }).getByRole('link', { name: /Which branch should receive/ });
  await expect(link).toBeVisible();
  expect(await link.innerHTML()).not.toContain('current checkout');
  await page.goto(`${rig.web}/#/p/${project.id}/questions/${choice.id}`);
  const doc = page.locator('article.qd');
  await expect(doc).toContainText(text);
  await expect(doc).toContainText('Release branch');
});
