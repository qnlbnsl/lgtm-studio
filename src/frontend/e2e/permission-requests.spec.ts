// Requests from the server: the watch, the records that the screens read, the answer and the level actions, and the
// request item in a thread (stage 1, part 2, item s1-perm-W1).
//
// The page is the probe in support/permission-requests.probe.tsx. It connects to a fixture server through the
// website's own discovery and watches, and draws the Questions view of a project by its address.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import {
  RequestAction, RequestAnswerer, RequestDecision, RequestOutcome, RequestService, RequestState, type RequestSchema,
} from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { expect, test, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import type {} from './support/permission-requests.probe';

type RequestInit = MessageInitShape<typeof RequestSchema>;

const entry = fileURLToPath(new URL('./support/permission-requests.probe.tsx', import.meta.url));
const exact = { exact: true };
const now = Date.now();
const minute = 60_000;

const machine = { id: 'perm-machine', name: 'Permission machine', state: ClientState.ONLINE, agentLimit: 4 };
const folder = { id: 'perm-folder', clientId: machine.id, resolvedPath: '/fixture/perm' };
const repository = { id: 'perm-repo', name: 'Permission repository', folders: [folder] };
const project = { id: 'perm-project', name: 'Permission project', leadAgentId: 'perm-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'codex', state: AgentState.WORKING };
const builder = { ...lead, id: 'perm-builder', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id, harness: 'claude' };

const request = (over: RequestInit): RequestInit => ({
  agentId: builder.id, projectId: project.id, clientId: machine.id, turn: 1n, state: RequestState.OPEN,
  askedAt: timestampFromMs(now - 5 * minute), ...over,
});
const command = request({
  id: 'req-command', threadItem: 7n,
  body: { case: 'permission', value: { action: RequestAction.EXECUTE, title: 'Run the tests', subject: { case: 'command', value: 'go test ./src/x' }, folder: '/fixture/perm/src' } },
  ruleOptions: [
    { id: 1, match: { action: RequestAction.EXECUTE, match: { case: 'command', value: 'go test ./src/x' } } },
    { id: 2, match: { action: RequestAction.EXECUTE, match: { case: 'commandPrefix', value: 'go test' } } },
  ],
});
const ruled = request({
  id: 'req-ruled', state: RequestState.CLOSED, askedAt: timestampFromMs(now - 60 * minute), closedAt: timestampFromMs(now - 60 * minute),
  body: { case: 'permission', value: { action: RequestAction.EDIT, title: 'Change the parser', subject: { case: 'files', value: { paths: ['/fixture/perm/src/parse.go'] } } } },
  outcome: RequestOutcome.ALLOWED_BY_RULE, answer: { by: RequestAnswerer.RULE, answer: { case: 'decision', value: RequestDecision.ALLOW } },
});
const withdrawn = request({
  id: 'req-withdrawn', state: RequestState.CLOSED, closedAt: timestampFromMs(now - 2 * minute),
  body: { case: 'permission', value: { action: RequestAction.FETCH, title: 'Fetch a page', subject: { case: 'host', value: 'example.com' } } },
  outcome: RequestOutcome.WITHDRAWN,
});
const mode = request({
  id: 'req-mode', agentId: lead.id,
  body: { case: 'permission', value: { action: RequestAction.MODE, title: 'Leave plan mode', choices: [
    { id: 3, label: 'No, keep planning', allows: false },
    { id: 1, label: 'Yes, and accept edits', allows: true, level: PermissionLevel.EDIT_WITHOUT_ASKING },
  ] } },
});
const colours = request({
  id: 'req-colour',
  body: { case: 'question', value: { message: '', questions: [{
    header: 'Colours', text: 'Which colours should the badge use?', multiple: true, ownText: true,
    options: [{ label: 'Red' }, { label: 'Green', description: 'The default of the theme.' }],
  }] } },
});
const form = request({
  id: 'req-form',
  body: { case: 'question', value: { message: 'Two questions about the release.', questions: [
    { header: 'Branch', text: 'Which branch?', options: [{ label: 'main' }, { label: 'next' }] },
    { header: 'Notes', text: 'What should the notes say?', ownText: true },
  ] } },
});
const otherProject = request({ id: 'req-other', projectId: 'other-project', agentId: 'other-lead' });

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string, offersRequests: boolean) {
  const requests = controlledAgentWatch(RequestService.method.watchRequests);
  const settings = controlledAgentWatch(RequestService.method.watchPermissionSettings);
  const answer = controlledAgentUnary(RequestService.method.answerRequest);
  const setSettings = controlledAgentUnary(RequestService.method.setPermissionSettings);
  const setLevel = controlledAgentUnary(AgentService.method.setAgentLevel);
  // The stack serves the website's calls over HTTPS with HTTP/2, so the two watches of requests and the owner's
  // answers do not wait behind the six connections that a browser opens to one address over HTTP/1.1.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, ...(offersRequests ? [RequestService.typeName] : [])],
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
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [lead, builder] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      for (const endpoint of [requests, settings, answer, setSettings, setLevel]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, requests, settings, answer, setSettings, setLevel };
}

type Rig = Awaited<ReturnType<typeof peer>> & { site: string };
function rigFor(offersRequests: boolean) {
  return test.extend<{ rig: Rig }>({
    rig: async ({ page }, use) => {
      const site = await serveAgentProbe(entry);
      try {
        const server = await peer(site.origin, offersRequests);
        try {
          const allowed = new Set([site.origin, server.origin]);
          await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
          await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
          await use({ ...server, site: site.origin });
        } finally {
          await server.close();
        }
      } finally {
        await site.stop();
      }
    },
  });
}
const requestTest = rigFor(true);
requestTest.use({ ignoreHTTPSErrors: true });
const plainTest = rigFor(false);
plainTest.use({ ignoreHTTPSErrors: true });

/** Opens an address of the probe and answers both watches of the request service. */
async function open(page: Page, rig: Rig, path: string, requests: RequestInit[]) {
  await page.goto(`${rig.site}/#${path}`);
  await expect.poll(() => [rig.requests.attempts.length, rig.settings.attempts.length]).toEqual([1, 1]);
  rig.requests.attempts[0]!.send({ change: { case: 'all', value: { requests } } });
  rig.settings.attempts[0]!.send({ change: { case: 'all', value: { settings: [
    { leadLevel: PermissionLevel.ASK_BEFORE_EVERY_CHANGE, workerLevel: PermissionLevel.READ_ONLY, rulesAnswer: false },
  ] } } });
  await expect.poll(() => page.evaluate(() => window.permissionProbe.ready())).toBe(true);
}

const answerBodies = (rig: Rig) => rig.answer.calls.map(({ body }) => ({
  requestId: body.requestId, answer: body.answer.case, value: body.answer.value, ruleOption: body.ruleOption,
}));

requestTest('a request from the server waits in Questions, and the owner allows it once and then always', async ({ page, rig }) => {
  await open(page, rig, `/p/${project.id}/questions/${command.id}`, [command, ruled, withdrawn, otherProject]);

  const doc = page.locator('article.qd');
  await expect(doc.getByRole('heading', { name: 'Run the tests', ...exact })).toBeVisible();
  await expect(doc.getByText('go test ./src/x', exact)).toBeVisible();
  await expect(doc.getByText('/fixture/perm/src', exact)).toBeVisible();
  expect(await page.evaluate(() => window.permissionProbe.settings())).toEqual({
    standingRules: false, defaultPermission: 'Ask before every change', defaultWorkerPermission: 'Read only',
  });
  const list = page.getByRole('navigation', { name: 'Questions and approvals of this project', ...exact });
  if (await list.isVisible()) {
    await expect(list.getByText('Allowed, always', exact)).toBeVisible();
    await expect(list.getByText('Cancelled', exact)).toBeVisible();
  }

  // A refusal of the server shows its own sentence, and a new answer is a new request with a new key.
  await doc.getByRole('button', { name: 'Allow', ...exact }).click();
  await expect.poll(() => answerBodies(rig)).toEqual([
    { requestId: command.id, answer: 'decision', value: RequestDecision.ALLOW, ruleOption: undefined },
  ]);
  expect(rig.answer.calls[0]!.requestKey).toBeTruthy();
  rig.answer.calls[0]!.refuse(new ConnectError('The request is no longer waiting.', Code.FailedPrecondition));
  await expect(page.getByText('The request is no longer waiting.', exact)).toBeVisible();

  await doc.getByRole('button', { name: 'More ways to allow', ...exact }).click();
  await page.getByRole('menuitem', { name: 'Always allow', ...exact }).click();
  await expect.poll(() => answerBodies(rig).at(1)).toEqual(
    { requestId: command.id, answer: 'decision', value: RequestDecision.ALLOW, ruleOption: 1 });
  expect(rig.answer.calls[1]!.requestKey).toBeTruthy();
  expect(rig.answer.calls[1]!.requestKey).not.toBe(rig.answer.calls[0]!.requestKey);
  const closed: RequestInit = {
    ...command, state: RequestState.CLOSED, outcome: RequestOutcome.ALLOWED_BY_RULE, closedAt: timestampFromMs(Date.now()),
    answer: { by: RequestAnswerer.OWNER, answer: { case: 'decision', value: RequestDecision.ALLOW } },
  };
  rig.answer.calls[1]!.reply({ request: closed });
  rig.requests.attempts[0]!.send({ change: { case: 'saved', value: closed } });
  await expect(doc.locator('.qd-decided')).toContainText('Allowed, always');
  expect(await page.evaluate(() => window.permissionProbe.requests())).toContainEqual(expect.objectContaining({
    id: command.id, status: 'answered', answerKind: 'allow_always', outcome: 'allowed-by-rule',
  }));
});

requestTest('the website reads choices, forms and levels for the server, and keeps a key while the outcome is open', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'These are calls without a screen of their own; the desktop run covers them.');
  await open(page, rig, `/p/${project.id}/questions`, [command, mode, colours, form, withdrawn]);
  const records = await page.evaluate(() => window.permissionProbe.requests());
  expect(records.map(({ id, kind, status, options }) => [id, kind, status, options])).toEqual([
    [command.id, 'approval', 'open', ['allow', 'always', 'deny', 'never']],
    [mode.id, 'approval', 'open', ['choice:3', 'choice:1']],
    [colours.id, 'question', 'open', ['option:0', 'option:1']],
    [form.id, 'question', 'open', undefined],
    [withdrawn.id, 'approval', 'cancelled', undefined],
  ]);
  expect(records.find(({ id }) => id === colours.id)).toMatchObject({ title: 'Colours', multi: true, ownText: true });
  expect(records.find(({ id }) => id === withdrawn.id)).toMatchObject({ outcome: 'withdrawn', answer: '' });

  // An answer that the request does not offer sends nothing.
  expect(await page.evaluate(() => window.permissionProbe.answer('req-mode', 'always'))).toBe(false);
  expect(await page.evaluate(() => window.permissionProbe.answer('req-withdrawn', 'allow'))).toBe(false);
  expect(await page.evaluate(() => window.permissionProbe.answer('req-command', 'always:9'))).toBe(false);

  expect(await page.evaluate(() => window.permissionProbe.answer('req-mode', 'allow'))).toBe(true);
  expect(await page.evaluate(() => window.permissionProbe.answer('req-command', 'never:2'))).toBe(true);
  expect(await page.evaluate(() => window.permissionProbe.answer('req-colour', null, 'Red, my own words'))).toBe(true);
  expect(await page.evaluate(() => window.permissionProbe.answerQuestions('req-form', [{ options: [1] }, { options: [], text: 'Fixes only.' }]))).toBe(true);
  await expect.poll(() => rig.answer.calls.length).toBe(4);
  const bodies = rig.answer.calls.map(({ body }) => body);
  expect(bodies.find((b) => b.requestId === mode.id)?.answer).toMatchObject({ case: 'choice', value: 1 });
  expect(bodies.find((b) => b.requestId === command.id)).toMatchObject({ answer: { case: 'decision', value: RequestDecision.DENY }, ruleOption: 2 });
  const colourAnswers = bodies.find((b) => b.requestId === colours.id)?.answer;
  expect(colourAnswers?.case === 'answers' && colourAnswers.value.answers.map(({ options, text }) => [options, text])).toEqual([[[0], 'my own words']]);
  const formAnswers = bodies.find((b) => b.requestId === form.id)?.answer;
  expect(formAnswers?.case === 'answers' && formAnswers.value.answers.map(({ options, text }) => [options, text])).toEqual([[[1], undefined], [[], 'Fixes only.']]);

  // A call whose outcome is open keeps its key, and the same answer again replays it.
  const colourCall = rig.answer.calls.find(({ body }) => body.requestId === colours.id)!;
  colourCall.refuse(new ConnectError('The fixture lost the reply.', Code.DeadlineExceeded));
  await expect(page.getByText('The server did not answer.', exact)).toBeVisible();
  expect(await page.evaluate(() => window.permissionProbe.answer('req-colour', null, 'Red, my own words'))).toBe(true);
  await expect.poll(() => rig.answer.calls.length).toBe(5);
  expect(rig.answer.calls[4]!.requestKey).toBe(colourCall.requestKey);

  // A level and the settings are changed by the server's calls, each with its own key.
  expect(await page.evaluate(() => window.permissionProbe.setLevel('perm-builder', 'Read only'))).toBe(true);
  await expect.poll(() => rig.setLevel.calls.map(({ body }) => [body.agentId, body.level])).toEqual([[builder.id, PermissionLevel.READ_ONLY]]);
  expect(rig.setLevel.calls[0]!.requestKey).toBeTruthy();
  rig.setLevel.calls[0]!.refuse(new ConnectError("The level is above the lead's.", Code.FailedPrecondition));
  await expect(page.getByText("The level is above the lead's.", exact)).toBeVisible();
  expect(await page.evaluate(() => window.permissionProbe.setSettings('Full access', 'Edit files without asking', true))).toBe(true);
  await expect.poll(() => rig.setSettings.calls.map(({ body }) => body.settings && [body.settings.leadLevel, body.settings.workerLevel, body.settings.rulesAnswer]))
    .toEqual([[PermissionLevel.FULL_ACCESS, PermissionLevel.EDIT_WITHOUT_ASKING, true]]);
  rig.settings.attempts[0]!.send({ change: { case: 'saved', value: { leadLevel: PermissionLevel.FULL_ACCESS, workerLevel: PermissionLevel.EDIT_WITHOUT_ASKING, rulesAnswer: true } } });
  await expect.poll(() => page.evaluate(() => window.permissionProbe.settings())).toEqual({
    standingRules: true, defaultPermission: 'Full access', defaultWorkerPermission: 'Edit files without asking',
  });

  // The item of a request in a thread holds its place, and the card reads the request from the records.
  expect(await page.evaluate(() => window.permissionProbe.threadItem(7, 'req-command'))).toMatchObject({ id: '7', type: 'request', requestId: command.id });
  expect(await page.evaluate((kind) => window.permissionProbe.threadItem(8, 'req-command', kind), ThreadItemKind.TOOLS)).toBeNull();
});

plainTest('a server without the request service gets no watch of requests', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The watches do not depend on the width of the page.');
  await page.goto(`${rig.site}/#/p/${project.id}/questions`);
  await expect(page.getByText('No questions', exact)).toBeVisible();
  expect([rig.requests.calls.length, rig.settings.calls.length]).toEqual([0, 0]);
});
