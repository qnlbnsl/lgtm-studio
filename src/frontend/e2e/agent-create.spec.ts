import { WEB_CONTRACT } from '@lgtm/api/revision';
import { create, equals, type MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, HarnessDescriptionFailure, PermissionLevel, type HarnessChoiceSchema } from '@lgtm/api/agents';
import { RunMode } from '@lgtm/api/harness_settings';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { CreateProjectRequestSchema, CreateRepositoryRequestSchema, ProjectService } from '@lgtm/api/projects';
import { RequestService } from '@lgtm/api/requests';
import { SessionService, SignInResult } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { observeRepositoryWatch, serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const promptly = { timeout: 2500 };
const machine = { id: 'build-machine', name: 'Build machine', state: ClientState.ONLINE, agentLimit: 3, workspace: '/checkouts' };
const second = { ...machine, id: 'second-machine', name: 'Second machine' };
const offline = { ...machine, id: 'offline-machine', name: 'Offline machine', state: ClientState.OFFLINE };
const folder = { id: 'existing-folder', clientId: machine.id, resolvedPath: '/checkouts/existing' };
const secondFolder = { ...folder, id: 'second-folder', clientId: second.id };
const existing = { id: 'existing-repo', name: 'Existing checkout', mainBranch: 'main', folders: [folder, secondFolder] };
const newName = 'new-checkout';
const createdFolder = { id: 'created-folder', clientId: machine.id, resolvedPath: '/checkouts/' + newName };
const created = { id: 'created-repo', name: newName, mainBranch: 'main', folders: [createdFolder] };
const sameName = { ...created, id: 'same-name-repo', folders: [{ ...createdFolder, id: 'same-name-folder', resolvedPath: '/checkouts/other' }] };
const repositoryReply = { repository: created, folder: createdFolder };
const projectReply = { projectId: 'receipt-project', leadAgentId: 'receipt-lead' };
const unrelatedLeadId = 'unrelated-lead';
const projectRoute = '/p/' + projectReply.projectId + '/end-result';
const initialRoute = '/machines';
const goalText = '  Keep this goal.\nUse "quotes" and a \\ path.  ';
const replacementGoal = '  Use the edited project goal.  ';
const model = { id: 'explicit-model', label: 'Fixture model', efforts: [{ id: 'explicit-effort', label: 'Fixture deep effort' }] };
const alternate = { id: 'alternate-model', label: 'Alternate model', efforts: [] };
const defaultEffort = { id: 'default-effort', label: 'Fixture default effort' };
const noAnswer = 'The server did not answer.';
const unknown = 'The outcome of the folder request is unknown.';
const invalidGoal = 'The goal or message is invalid.';
const invalidName = 'The repository name is invalid.';
const unauthenticated = new ConnectError('Sign in to continue.', Code.Unauthenticated);
const { createRepository, createProject, inspectFolder, addRepository } = ProjectService.method;

function choices(clientId: string, models = [model, alternate]): MessageInitShape<typeof HarnessChoiceSchema> {
  return {
    // Claude Code needs a Studio sign-in even when its machine login is active (issue 2099).
    id: clientId + '-claude', clientId, harness: 'claude', signInId: 'studio-claude',
    result: { case: 'description', value: { signedIn: true, cut: true, models, defaultModelEfforts: [defaultEffort] } },
  };
}

// A saved lead level adds the permission settings of the Requests service to the rig.
async function serveCreation(pageOrigin: string, savedLeadLevel?: PermissionLevel) {
  const machines = controlledAgentWatch(ClientService.method.watchClients);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const harnesses = controlledAgentWatch(AgentService.method.watchHarnessChoices);
  const makeRepo = controlledAgentUnary(createRepository);
  const makeProject = controlledAgentUnary(createProject);
  const inspect = controlledAgentUnary(inspectFolder);
  const attach = controlledAgentUnary(addRepository);
  const watches = { machines, repositories, projects, agents, harnesses };
  const cookie = 'lgtm-create-' + crypto.randomUUID() + '=' + crypto.randomUUID();
  const authorized = (context: HandlerContext) =>
    (context.requestHeader.get('cookie') ?? '').split(/; */).includes(cookie);
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.service(SessionService, {
        getServer(_request, context) {
          return { product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: authorized(context),
            services: [ProjectService.typeName, AgentService.typeName, ...(savedLeadLevel ? [RequestService.typeName] : [])] };
        },
        signIn(_request, context) {
          context.responseHeader.set('Set-Cookie', cookie + '; Path=/; HttpOnly; SameSite=Strict');
          return { result: SignInResult.SIGNED_IN };
        },
      });
      for (const watch of Object.values(watches)) watch.register(router);
      for (const unary of [makeRepo, makeProject, inspect, attach]) unary.register(router);
      if (!savedLeadLevel) return;
      // Both watches close after their snapshot: the page has six connections to this HTTP/1.1 rig, which the other watches
      // and the create calls need.
      router.rpc(RequestService.method.watchRequests, async function* () {
        yield { change: { case: 'all', value: { requests: [] } } };
      });
      router.rpc(RequestService.method.watchPermissionSettings, async function* () {
        yield { change: { case: 'all', value: { settings: [{
          leadLevel: savedLeadLevel, workerLevel: PermissionLevel.AUTOMATIC_REVIEW, rulesAnswer: true,
        }] } } };
      });
    },
  });
  return { ...server, ...watches, makeRepo, makeProject, inspect, attach, watches };
}

type Peer = Awaited<ReturnType<typeof serveCreation>>;
type RepositoryFixture = typeof existing;
type ProjectCall = Peer['makeProject']['calls'][number];
type RepositoryCall = Peer['makeRepo']['calls'][number];

const creationTest = test.extend<{ rig: { web: string; peer: Peer } }>({
  rig: async ({ website }, use) => {
    const web = await serveWebsite(website);
    try {
      const peer = await serveCreation(web.origin);
      try { await use({ web: web.origin, peer }); } finally { await peer.stop(); }
    } finally {
      await web.stop();
    }
  },
});

interface CreationObservation {
  paths: string[];
  reads: Record<string, number>;
  repositoryTimeouts: number[];
  projectTimeouts: number[];
  hold(path: string): void;
  drop(path: string): void;
  held(): boolean;
  release(): void;
}

declare global {
  interface Window { creationObservation: CreationObservation }
}

function procedurePath(method: { parent: { typeName: string }; name: string }) {
  return '/' + method.parent.typeName + '/' + method.name;
}

// The held response has already reached the browser. It can resume after its original signal is aborted.
async function observeCreation(page: Page) {
  await page.addInitScript(({ repositoryPath, projectPath }) => {
    const fetch = window.fetch.bind(window);
    const paths: string[] = [];
    const reads: Record<string, number> = {};
    const repositoryTimeouts: number[] = [];
    const projectTimeouts: number[] = [];
    let heldPath: string | undefined;
    let droppedPath: string | undefined;
    let release: (() => void) | undefined;
    const record = (path: string) => { paths.push(path); };
    const push = history.pushState.bind(history);
    const replace = history.replaceState.bind(history);
    history.pushState = (data, unused, url) => {
      const previous = location.hash;
      push(data, unused, url);
      if (location.hash !== previous) record(location.hash.slice(1));
    };
    history.replaceState = (data, unused, url) => {
      const previous = location.hash;
      replace(data, unused, url);
      if (location.hash !== previous) record(location.hash.slice(1));
    };
    addEventListener('hashchange', (event) => record(new URL(event.newURL).hash.slice(1)));
    window.creationObservation = {
      paths, reads, repositoryTimeouts, projectTimeouts,
      hold(path) { heldPath = path; },
      drop(path) { droppedPath = path; },
      held() { return release !== undefined; },
      release() { release?.(); },
    };
    window.fetch = async (input, init) => {
      const path = new URL(input instanceof Request ? input.url : String(input), location.href).pathname;
      if (path === repositoryPath) {
        repositoryTimeouts.push(Number(new Headers(init?.headers).get('Connect-Timeout-Ms')));
      }
      if (path === projectPath) {
        projectTimeouts.push(Number(new Headers(init?.headers).get('Connect-Timeout-Ms')));
      }
      const shouldHold = path === heldPath;
      if (shouldHold) heldPath = undefined;
      const response = await fetch(input, init);
      if (path === droppedPath) {
        droppedPath = undefined;
        // The peer committed before this response reached the browser. Drop it after HTTP
        // delivery to keep the browser from transparently retrying a broken connection.
        await response.arrayBuffer();
        throw new TypeError('The scripted reply was lost.');
      }
      if (shouldHold) {
        const body = await response.arrayBuffer();
        await new Promise<void>((done) => { release = done; });
        release = undefined;
        return new Response(body, { status: response.status, headers: response.headers });
      }
      if (!path.includes('/Watch') || !response.body) return response;
      const readBody = response.body.getReader.bind(response.body);
      response.body.getReader = ((...args: []) => {
        const reader = readBody(...args);
        const read = reader.read.bind(reader);
        reader.read = async () => {
          const next = await read();
          reads[path] = (reads[path] ?? 0) + 1;
          return next;
        };
        return reader;
      }) as typeof response.body.getReader;
      return response;
    };
  }, { repositoryPath: procedurePath(createRepository), projectPath: procedurePath(createProject) });
}

async function render(page: Page) {
  await page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))));
}

async function holdReply(page: Page, method: Parameters<typeof procedurePath>[0]) {
  await page.evaluate((path) => window.creationObservation.hold(path), procedurePath(method));
}

async function loseCommittedReply(page: Page, method: Parameters<typeof procedurePath>[0], commit: () => boolean) {
  await page.evaluate((path) => window.creationObservation.drop(path), procedurePath(method));
  expect(commit()).toBe(true);
  await feedback(page, noAnswer);
}

const replyHeld = (page: Page) => page.evaluate(() => window.creationObservation.held());

async function releaseReply(page: Page) {
  await expect.poll(() => replyHeld(page)).toBe(true);
  await page.evaluate(() => window.creationObservation.release());
  await expect.poll(() => replyHeld(page)).toBe(false);
  await render(page);
}

async function signIn(page: Page, peer: Peer) {
  const signedIn = await page.request.post(peer.origin + procedurePath(SessionService.method.signIn), {
    data: { password: 'browser fixture input' }, headers: { 'Connect-Protocol-Version': '1' },
  });
  expect(signedIn.ok()).toBe(true);
  await signedIn.dispose();
}

async function snapshots(page: Page, peer: Peer, repos: RepositoryFixture[], index = 0) {
  await expect.poll(() => Object.values(peer.watches).every((watch) => watch.attempts.length > index)).toBe(true);
  peer.machines.attempts[index]!.send({ change: { case: 'all', value: { clients: [offline, machine, second] } } });
  peer.repositories.attempts[index]!.send({ change: { case: 'all', value: { repositories: repos } } });
  peer.projects.attempts[index]!.send({ change: { case: 'all', value: { projects: [] } } });
  peer.agents.attempts[index]!.send({ change: { case: 'all', value: { agents: [] } } });
  peer.harnesses.attempts[index]!.send({ change: { case: 'all', value: { choices: [choices(machine.id), choices(second.id)] } } });
  await expect(page.getByRole('heading', { name: 'Machines', ...exact })).toBeVisible();
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
}

async function visit(page: Page, rig: { web: string; peer: Peer }, repos = [existing]) {
  await observeCreation(page);
  await signIn(page, rig.peer);
  await page.addInitScript((origin) => { localStorage.setItem('lgtm:server', origin); }, rig.peer.origin);
  await page.goto(rig.web + '/#' + initialRoute);
  await snapshots(page, rig.peer, repos);
}

const dialog = (page: Page) => page.getByRole('dialog', { name: 'New project', ...exact });
const goal = (page: Page) => dialog(page).getByRole('textbox', { name: 'Goal', ...exact });
const repo = (page: Page) => dialog(page).getByRole('combobox', { name: 'Repository', ...exact });
const runOn = (page: Page) => dialog(page).getByRole('combobox', { name: 'Run on', ...exact });
const name = (page: Page) => dialog(page).getByRole('textbox', { name: 'New repository name', ...exact });
const submit = (page: Page) => dialog(page).getByRole('button', { name: 'Create project', ...exact });
const close = (page: Page) => dialog(page).getByRole('button', { name: 'Close', ...exact });
const pick = (page: Page, label: 'Model' | 'Effort') => dialog(page).getByRole('button', { name: new RegExp('\\(' + label + '\\)$') });
const navigationCount = (page: Page) => page.evaluate((path) =>
  window.creationObservation.paths.filter((value) => value === path).length, projectRoute);

async function openProject(page: Page, options: { text?: string; newRepo?: boolean; opener?: string; repository?: string } = {}) {
  await page.evaluate(({ opener, repository }) =>
    window.lgtm.act.openDialog({ type: 'new-project', machine: opener, repo: repository }), options);
  await expect(dialog(page)).toBeVisible();
  await goal(page).fill(options.text ?? goalText);
  if (options.newRepo) {
    await repo(page).selectOption({ label: 'New repository…' });
    await name(page).fill(newName);
  }
}

async function choose(page: Page, field: 'Model' | 'Effort', label: string) {
  await expect(pick(page, field), 'The real dialog offers the current watched ' + field.toLowerCase() + '.').toBeEnabled(promptly);
  await pick(page, field).click();
  await page.getByRole('menuitemradio', { name: label, ...exact }).click();
}

async function chooseExplicit(page: Page) {
  await choose(page, 'Model', model.label);
  await choose(page, 'Effort', model.efforts[0]!.label);
}

async function clickCreate(page: Page) {
  await expect(submit(page), 'The current or retained submission is available for an explicit click.').toBeEnabled(promptly);
  await submit(page).click();
}

async function callAt<T>(calls: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => calls.length, { ...promptly, message: label + ' reached the decoded procedure.' }).toBeGreaterThan(index);
  return calls[index]!;
}

function keyed(call: { requestKey: string | null }) {
  expect(Boolean(call.requestKey), 'The procedure carried a nonempty request key.').toBe(true);
}

function sameKey(first: { requestKey: string | null }, later: { requestKey: string | null }) {
  keyed(first);
  keyed(later);
  expect(first.requestKey === later.requestKey, 'The deliberate replay used its original key.').toBe(true);
}

function differentKey(first: { requestKey: string | null }, later: { requestKey: string | null }) {
  keyed(first);
  keyed(later);
  expect(first.requestKey !== later.requestKey, 'Independent intents used different keys.').toBe(true);
}

function repositoryBody(call: RepositoryCall, clientId = machine.id, repoName = newName) {
  keyed(call);
  expect(call.body).toEqual(create(CreateRepositoryRequestSchema, { clientId, name: repoName }));
}

type ProjectInputs = MessageInitShape<typeof CreateProjectRequestSchema>;
const explicit = { modelId: model.id, effortId: model.efforts[0]!.id };
function projectBody(call: ProjectCall, inputs: ProjectInputs = {}) {
  keyed(call);
  const expected = create(CreateProjectRequestSchema, {
    clientId: machine.id, repositoryId: existing.id, goal: goalText, harness: 'claude',
    // The sample machine reports no support for Interactive, so the form shows and sends the ACP mode.
    permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, runMode: RunMode.ACP, ...inputs,
  });
  const { goal: actualGoal, ...actualFields } = call.body;
  const { goal: expectedGoal, ...expectedFields } = expected;
  expect(actualFields, 'The decoded optional fields and attachment identity are exact.').toEqual(expectedFields);
  expect(actualGoal === expectedGoal, 'The decoded goal was sent verbatim.').toBe(true);
}

async function feedback(page: Page, text: string) {
  await expect(page.getByText(text, exact)).toBeVisible();
  await expect(dialog(page)).toBeVisible();
}

async function machinePresence(page: Page, peer: Peer, state: ClientState) {
  peer.machines.attempts[0]!.send({ change: { case: 'saved', value: { ...machine, state } } });
  await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.machines.find((item) => item.id === id)?.status, machine.id))
    .toBe(state === ClientState.ONLINE ? 'online' : 'offline');
  await render(page);
}

async function withdrawModel(page: Page, peer: Peer) {
  await publishChoice(page, peer, choices(machine.id, [alternate]));
}

async function publishChoice(page: Page, peer: Peer, choice: MessageInitShape<typeof HarnessChoiceSchema>) {
  const path = procedurePath(AgentService.method.watchHarnessChoices);
  const previous = await page.evaluate((path) => window.creationObservation.reads[path] ?? 0, path);
  peer.harnesses.attempts[0]!.send({ change: { case: 'saved', value: choice } });
  await expect.poll(() => page.evaluate((path) => window.creationObservation.reads[path] ?? 0, path)).toBeGreaterThan(previous);
  await render(page);
}

function signedOutChoice(): MessageInitShape<typeof HarnessChoiceSchema> {
  return { ...choices(machine.id), result: { case: 'description', value: { signedIn: false } } };
}

async function publishRepository(page: Page, peer: Peer, repository: RepositoryFixture, index = 0) {
  peer.repositories.attempts[index]!.send({ change: { case: 'saved', value: repository } });
  await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.repos.some((item) => item.id === id), repository.id)).toBe(true);
  await render(page);
}

function records(repository = created, agentId = projectReply.leadAgentId, clientId = machine.id) {
  const project = {
    id: projectReply.projectId, leadAgentId: agentId, repositoryId: repository.id, clientId,
    folderId: repository.folders.find((item) => item.clientId === clientId)!.id,
    name: 'Fixture project', goal: goalText,
  };
  return {
    project,
    agent: { id: agentId, projectId: project.id, clientId, role: AgentRole.PROJECT_LEAD, name: 'Fixture lead',
      harness: 'claude', state: AgentState.STARTING, permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, holdsFolder: true },
  };
}

async function publishRecords(page: Page, peer: Peer, pair: ReturnType<typeof records>, index = 0) {
  peer.projects.attempts[index]!.send({ change: { case: 'saved', value: pair.project } });
  peer.agents.attempts[index]!.send({ change: { case: 'saved', value: pair.agent } });
  await expect.poll(() => page.evaluate(({ project, lead, repository }) => window.lgtm.store.state.projects.some(
    (item) => item.id === project && item.lead === lead && item.repo === repository,
  ), { project: pair.project.id, lead: pair.agent.id, repository: pair.project.repositoryId })).toBe(true);
  await render(page);
}

async function stillWaiting(page: Page) {
  expect(new URL(page.url()).hash, 'Creation waits on the original route for the exact receipt join.').toBe('#' + initialRoute);
  expect(await navigationCount(page)).toBe(0);
  await expect(dialog(page).getByRole('button', { name: 'Creating…', ...exact })).toBeDisabled();
  await expect(close(page)).toBeEnabled();
}

async function openedOnce(page: Page) {
  await expect(page).toHaveURL(new RegExp('#' + projectRoute + '$'));
  await expect(dialog(page)).toHaveCount(0);
  await expect.poll(() => navigationCount(page)).toBe(1);
}

creationTest('create sends the decoded goal boundary unchanged', async ({ page, rig }) => {
  await visit(page, rig);
  const prefix = '  "手" \\ tab\t\n';
  const suffix = '\n  ';
  const encoder = new TextEncoder();
  const legal = prefix + 'a'.repeat(32_768 - encoder.encode(prefix + suffix).length) + suffix;
  expect(encoder.encode(legal).length).toBe(32_768);

  await openProject(page, { text: legal });
  await expect(runOn(page)).toHaveValue(machine.id);
  await clickCreate(page);
  const accepted = await callAt(rig.peer.makeProject.calls, 0, 'CreateProject at the legal goal limit');
  projectBody(accepted, { goal: legal });
  expect(accepted.reply(projectReply)).toBe(true);
  const saved = records(existing);
  saved.project.goal = legal;
  saved.project.name = '手順の確認';
  await publishRecords(page, rig.peer, saved);
  await openedOnce(page);
  const joined = await page.evaluate((id) => window.lgtm.store.state.projects.find((project) => project.id === id), saved.project.id);
  expect(joined?.name).toBe(saved.project.name);
  expect(joined?.goal === legal, 'The saved title and complete goal stay separate.').toBe(true);

  await openProject(page, { text: legal + 'x' });
  await clickCreate(page);
  const refused = await callAt(rig.peer.makeProject.calls, 1, 'CreateProject one decoded byte over the limit');
  projectBody(refused, { goal: legal + 'x' });
  expect(refused.refuse(new ConnectError(invalidGoal, Code.InvalidArgument))).toBe(true);
  await feedback(page, invalidGoal);
  expect((await goal(page).inputValue()) === legal + 'x', 'The over-limit goal stayed in the form verbatim.').toBe(true);
  expect(rig.peer.makeRepo.calls).toHaveLength(0);
});

creationTest('create sends an explicit default-model effort without a model and uses the registered opener', async ({ page, rig }) => {
  await visit(page, rig);
  await openProject(page, { opener: second.id });
  await expect(runOn(page)).toHaveValue(second.id);
  await choose(page, 'Effort', defaultEffort.label);
  await clickCreate(page);
  projectBody(await callAt(rig.peer.makeProject.calls, 0, 'CreateProject with a default-model effort'),
    { clientId: second.id, effortId: defaultEffort.id });
});

creationTest('new repository and project replay their own receipts', async ({ page, rig }) => {
  await visit(page, rig, [existing, sameName]);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await chooseExplicit(page);
  await clickCreate(page);
  const firstRepository = await callAt(peer.makeRepo.calls, 0, 'CreateRepository');
  repositoryBody(firstRepository);
  await loseCommittedReply(page, createRepository, () => firstRepository.commitReply(repositoryReply));

  await machinePresence(page, peer, ClientState.OFFLINE);
  await clickCreate(page);
  const replayedRepository = await callAt(peer.makeRepo.calls, 1, 'Offline CreateRepository replay');
  sameKey(firstRepository, replayedRepository);
  expect(equals(CreateRepositoryRequestSchema, firstRepository.body, replayedRepository.body)).toBe(true);
  await expect.poll(() => replayedRepository.replayed).toBe(true);
  await expect(submit(page)).toBeVisible();
  expect(peer.makeProject.calls).toHaveLength(0);

  await machinePresence(page, peer, ClientState.ONLINE);
  expect(peer.makeProject.calls, 'Restored eligibility alone cannot start the lead.').toHaveLength(0);
  await clickCreate(page);
  const firstProject = await callAt(peer.makeProject.calls, 0, 'CreateProject using the confirmed repository before its watch');
  projectBody(firstProject, { repositoryId: created.id, ...explicit });
  differentKey(firstRepository, firstProject);
  await loseCommittedReply(page, createProject, () => firstProject.commitReply(projectReply));

  await withdrawModel(page, peer);
  await clickCreate(page);
  const replayedProject = await callAt(peer.makeProject.calls, 1, 'CreateProject replay after model withdrawal');
  sameKey(firstProject, replayedProject);
  expect(equals(CreateProjectRequestSchema, firstProject.body, replayedProject.body)).toBe(true);
  await expect.poll(() => replayedProject.replayed).toBe(true);
  await stillWaiting(page);

  await publishRepository(page, peer, created);
  await publishRecords(page, peer, records());
  await openedOnce(page);
  expect(peer.makeRepo.calls.map((call) => call.replayed)).toEqual([false, true]);
  expect(peer.makeProject.calls.map((call) => call.replayed)).toEqual([false, true]);
});

creationTest('editing a lost project submission replaces only the project intent', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await clickCreate(page);
  const repository = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before a lost project reply');
  repositoryBody(repository);
  expect(repository.reply(repositoryReply)).toBe(true);
  const original = await callAt(peer.makeProject.calls, 0, 'CreateProject before its goal is edited');
  projectBody(original, { repositoryId: created.id });
  await loseCommittedReply(page, createProject, () => original.commitReply(projectReply));

  await goal(page).fill(replacementGoal);
  await render(page);
  expect(peer.makeProject.calls, 'Editing the goal never triggers a write.').toHaveLength(1);
  await clickCreate(page);
  const edited = await callAt(peer.makeProject.calls, 1, 'CreateProject for the edited goal');
  projectBody(edited, { repositoryId: created.id, goal: replacementGoal });
  differentKey(original, edited);
  expect(peer.makeRepo.calls).toHaveLength(1);
});

// A lead whose harness does not offer the level, also the settings' default level, is refused with its own sentence,
// which the page takes from the text catalog (issue 272, review M8).
// The second review's m1: a saved default level that Codex does not offer gives way to the next lower level that it offers,
// so the form shows and sends a level that the picker offers.
const askByDefault = test.extend<{ rig: { web: string; peer: Peer } }>({
  rig: async ({ website }, use) => {
    const web = await serveWebsite(website);
    try {
      const peer = await serveCreation(web.origin, PermissionLevel.ASK_BEFORE_EVERY_CHANGE);
      try { await use({ web: web.origin, peer }); } finally { await peer.stop(); }
    } finally {
      await web.stop();
    }
  },
});

askByDefault('a saved default level that Codex does not offer gives way to the next lower offered level', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await publishChoice(page, peer, {
    id: machine.id + '-codex', clientId: machine.id, harness: 'codex',
    result: { case: 'description', value: { signedIn: true, models: [], defaultModelEfforts: [], levels: [
      PermissionLevel.READ_ONLY, PermissionLevel.EDIT_WITHOUT_ASKING, PermissionLevel.AUTOMATIC_REVIEW, PermissionLevel.FULL_ACCESS,
    ] } },
  });
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.settings.defaultPermission),
    'The saved default level reached the website.').toBe('Ask before every change');
  await openProject(page, { newRepo: true });
  const level = dialog(page).getByRole('combobox', { name: 'Permission', ...exact });
  await expect(level, 'Claude Code takes the saved default level.').toHaveValue('Ask before every change');
  const harness = dialog(page).getByRole('button', { name: /\(Harness\)$/ });
  await harness.click();
  await dialog(page).getByRole('menuitemradio', { name: 'Codex', ...exact }).click();
  await expect(harness).toHaveText('Codex');
  await expect(level, 'Codex takes the next lower level that it offers.').toHaveValue('Read only');
  await expect(level.getByRole('option', { name: 'Ask before every change', ...exact })).toHaveCount(0);
  await clickCreate(page);
  const repository = await callAt(peer.makeRepo.calls, 0, 'CreateRepository of the Codex project');
  expect(repository.reply(repositoryReply)).toBe(true);
  const project = await callAt(peer.makeProject.calls, 0, 'CreateProject of the Codex project');
  expect(project.body.harness).toBe('codex');
  expect(project.body.permissionLevel, 'The form sends the level that it shows.').toBe(PermissionLevel.READ_ONLY);
});

creationTest('a project whose lead level the harness does not offer shows the refusal\'s sentence', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await chooseExplicit(page);
  await clickCreate(page);
  const repository = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before the level refusal');
  expect(repository.reply(repositoryReply)).toBe(true);
  const refused = await callAt(peer.makeProject.calls, 0, 'CreateProject before the level refusal');
  expect(refused.refuse(new ConnectError('This harness does not offer that permission level.', Code.FailedPrecondition))).toBe(true);
  await feedback(page, 'This harness does not offer that permission level.');
  await expect(page.getByText('The server refused the request.', exact)).toHaveCount(0);
});

for (const [label, code, sentence] of [
  ['capacity', Code.ResourceExhausted, 'The machine has reached its agent limit.'],
  ['inventory', Code.Unavailable, 'The machine is checking its running agents.'],
  ['mismatched refusal code', Code.InvalidArgument, 'The machine is checking its running agents.'],
] as const) {
  creationTest(`new repository and project replay their own receipts after a ${label} refusal`, async ({ page, rig }) => {
    await visit(page, rig);
    const { peer } = rig;
    await openProject(page, { newRepo: true });
    await chooseExplicit(page);
    await clickCreate(page);
    const repository = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before refusal');
    repositoryBody(repository);
    expect(repository.reply(repositoryReply)).toBe(true);
    const first = await callAt(peer.makeProject.calls, 0, 'Chained CreateProject before refusal');
    projectBody(first, { repositoryId: created.id, ...explicit });
    differentKey(repository, first);
    expect(first.refuse(new ConnectError(sentence, code))).toBe(true);
    await feedback(page, label === 'mismatched refusal code' ? 'The server refused the request.' : sentence);
    if (label === 'mismatched refusal code') await expect(page.getByText(sentence, exact)).toHaveCount(0);
    await expect(goal(page)).toHaveValue(goalText);

    // Finding 5 requires current eligibility after a definitive capacity refusal.
    if (label === 'capacity') {
      await withdrawModel(page, peer);
      await goal(page).press('Enter');
      await render(page);
      expect(await page.evaluate(() => window.creationObservation.projectTimeouts.length),
        'A withdrawn model cannot send another CreateProject after a definitive refusal.').toBe(1);
      expect(peer.makeProject.calls).toHaveLength(1);
      await expect(submit(page)).toBeDisabled();
      await publishChoice(page, peer, choices(machine.id));
    }

    await clickCreate(page);
    const retry = await callAt(peer.makeProject.calls, 1, 'CreateProject after a fixed refusal');
    projectBody(retry, { repositoryId: created.id, ...explicit });
    if (label === 'capacity') differentKey(first, retry);
    expect(peer.makeRepo.calls).toHaveLength(1);
  });
}

for (const clock of ['wall clock', 'elapsed clock'] as const) {
  creationTest(`new repository and project replay their own receipts only within retention by ${clock}`, async ({ page, rig }) => {
    const wall = new Date('2026-11-28T12:00:00Z');
    await page.clock.install({ time: wall });
    await visit(page, rig);
    const { peer } = rig;
    await openProject(page);
    await clickCreate(page);
    const original = await callAt(peer.makeProject.calls, 0, 'CreateProject before retention expires');
    projectBody(original);
    await loseCommittedReply(page, createProject, () => original.commitReply(projectReply));
    await machinePresence(page, peer, ClientState.OFFLINE);

    const windowMs = 23 * 60 * 60 * 1000;
    if (clock === 'wall clock') {
      // The intent took its wall time at the click, seconds after the clock was installed under load, so the jump
      // starts from the page's clock now, which is no earlier than the intent. The elapsed clock does not move.
      const now = await page.evaluate(() => Date.now());
      await page.clock.setSystemTime(new Date(now + windowMs + 1000));
    } else {
      await page.clock.fastForward(windowMs + 1000);
      await page.clock.setSystemTime(wall);
    }

    // The goal's Enter shortcut exercises submit even when the visible button is disabled.
    await goal(page).press('Enter');
    await render(page);
    expect(peer.makeProject.calls, 'An expired intent cannot bypass fresh connectivity.').toHaveLength(1);
    await expect(goal(page)).toHaveValue(goalText);

    await machinePresence(page, peer, ClientState.ONLINE);
    await clickCreate(page);
    const fresh = await callAt(peer.makeProject.calls, 1, 'A fresh CreateProject after retention expires');
    projectBody(fresh);
    differentKey(original, fresh);
  });
}

creationTest('new repository and project replay their own receipts after the 30-second repository transport deadline', async ({ page, rig }) => {
  await page.clock.install();
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await clickCreate(page);
  const pending = await callAt(peer.makeRepo.calls, 0, 'CreateRepository at the start of the wait');
  repositoryBody(pending);
  expect(await page.evaluate(() => window.creationObservation.repositoryTimeouts)).toEqual([30_000]);
  await page.clock.runFor(25_000);
  expect(pending.aborted, 'The transport still allows the server to answer at its 25-second limit.').toBe(false);
  await stillWaiting(page);

  await page.clock.runFor(5500);
  await expect.poll(() => pending.aborted, promptly).toBe(true);
  await feedback(page, noAnswer);
  await expect(name(page)).toHaveValue(newName);
  await expect(goal(page)).toHaveValue(goalText);
  await clickCreate(page);
  const retry = await callAt(peer.makeRepo.calls, 1, 'CreateRepository after the browser deadline');
  sameKey(pending, retry);
  repositoryBody(retry);
  expect(peer.makeProject.calls).toHaveLength(0);
});

// Finding 1 requires a machine snapshot replacement to preserve the pending repository intent.
creationTest('a replacement machine snapshot preserves the lost repository receipt', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await chooseExplicit(page);
  await clickCreate(page);
  const first = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before the machine snapshot changes');
  repositoryBody(first);
  await loseCommittedReply(page, createRepository, () => first.commitReply(repositoryReply));

  peer.machines.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => peer.machines.attempts.length).toBe(2);
  peer.machines.attempts[1]!.send({ change: { case: 'all', value: { clients: [] } } });
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.machines.length)).toBe(0);
  await render(page);
  await expect(goal(page)).toHaveValue(goalText);
  await expect(name(page)).toHaveValue(newName);
  expect(peer.makeRepo.calls).toHaveLength(1);
  expect(peer.makeProject.calls).toHaveLength(0);

  // Lose this reply too, so the same receipt can still be recovered after the machine returns.
  await page.evaluate((path) => window.creationObservation.drop(path), procedurePath(createRepository));
  await clickCreate(page);
  const absent = await callAt(peer.makeRepo.calls, 1, 'CreateRepository replay while the machine is absent');
  repositoryBody(absent);
  sameKey(first, absent);
  await expect.poll(() => absent.replayed).toBe(true);
  await feedback(page, noAnswer);
  expect(peer.makeProject.calls).toHaveLength(0);

  peer.machines.attempts[1]!.send({ change: { case: 'saved', value: machine } });
  await expect(runOn(page)).toHaveValue(machine.id);
  await clickCreate(page);
  const retry = await callAt(peer.makeRepo.calls, 2, 'CreateRepository replay after the machine returns');
  repositoryBody(retry);
  sameKey(first, retry);
  await expect.poll(() => retry.replayed).toBe(true);
  projectBody(await callAt(peer.makeProject.calls, 0, 'CreateProject using the original repository receipt'),
    { repositoryId: created.id, ...explicit });
});

// Finding 1 requires a repository snapshot replacement to preserve the pending project intent.
creationTest('an empty replacement repository snapshot preserves a project replay and its selection', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page);
  await chooseExplicit(page);
  await clickCreate(page);
  const first = await callAt(peer.makeProject.calls, 0, 'CreateProject before the repository snapshot changes');
  projectBody(first, explicit);
  await loseCommittedReply(page, createProject, () => first.commitReply(projectReply));

  peer.repositories.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => peer.repositories.attempts.length).toBe(2);
  await expect(submit(page), 'A retired repository watch does not block a retained project replay.').toBeEnabled();
  peer.repositories.attempts[1]!.send({ change: { case: 'all', value: { repositories: [] } } });
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.repos.length)).toBe(0);
  await render(page);
  await expect(goal(page)).toHaveValue(goalText);
  expect(peer.makeProject.calls).toHaveLength(1);

  await clickCreate(page);
  const retry = await callAt(peer.makeProject.calls, 1, 'CreateProject replay while the repository is absent');
  projectBody(retry, explicit);
  sameKey(first, retry);
  await expect.poll(() => retry.replayed).toBe(true);
  await stillWaiting(page);
  await publishRepository(page, peer, existing, 1);
  await expect(repo(page)).toHaveValue(existing.id);
  await publishRecords(page, peer, records(existing));
  await openedOnce(page);
  expect(peer.makeRepo.calls).toHaveLength(0);
  expect(peer.makeProject.calls).toHaveLength(2);
});

// Finding 2 requires a current repository watch for a fresh project against a watched attachment.
creationTest('fresh project creation waits for the replacement repository snapshot', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page);
  await expect(submit(page)).toBeEnabled();

  peer.repositories.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => peer.repositories.attempts.length).toBe(2);
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.conn.status)).toBe('reconnecting');
  await expect(repo(page)).toHaveValue(existing.id);
  await expect(submit(page), 'A retained repository row cannot authorize a fresh project.').toBeDisabled();
  await goal(page).press('Enter');
  await render(page);
  expect(await page.evaluate(() => window.creationObservation.projectTimeouts.length)).toBe(0);
  expect(peer.makeProject.calls).toHaveLength(0);

  await repo(page).selectOption({ label: 'New repository…' });
  await name(page).fill(newName);
  await clickCreate(page);
  const repository = await callAt(peer.makeRepo.calls, 0, 'CreateRepository during the repository watch gap');
  repositoryBody(repository);
  expect(repository.reply(repositoryReply)).toBe(true);
  const chained = await callAt(peer.makeProject.calls, 0, 'CreateProject using the locally confirmed repository');
  projectBody(chained, { repositoryId: created.id });
  expect(chained.refuse(new ConnectError(invalidGoal, Code.InvalidArgument))).toBe(true);
  await feedback(page, invalidGoal);

  await repo(page).selectOption(existing.id);
  await expect(submit(page)).toBeDisabled();
  const unattached = { ...existing, folders: [secondFolder] };
  peer.repositories.attempts[1]!.send({ change: { case: 'all', value: { repositories: [unattached] } } });
  await expect(dialog(page).getByRole('button', { name: 'Add to ' + machine.name, ...exact })).toBeVisible();
  await expect(submit(page)).toBeDisabled();
  await publishRepository(page, peer, existing, 1);
  await clickCreate(page);
  projectBody(await callAt(peer.makeProject.calls, 1, 'CreateProject after the current attachment returns'));
  expect(peer.makeRepo.calls).toHaveLength(1);
});

// Finding 3 distinguishes a terminal folder refusal from an open folder wait with the same code.
creationTest('a terminal folder refusal retires the key while an open folder wait keeps it', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await clickCreate(page);
  const first = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before the open wait ends');
  repositoryBody(first);
  const waiting = 'The machine did not answer the folder request.';
  expect(first.refuse(new ConnectError(waiting, Code.DeadlineExceeded))).toBe(true);
  await feedback(page, waiting);

  await clickCreate(page);
  const replay = await callAt(peer.makeRepo.calls, 1, 'CreateRepository replay after the open wait');
  repositoryBody(replay);
  sameKey(first, replay);
  const terminal = 'The machine did not take the folder command.';
  expect(replay.refuse(new ConnectError(terminal, Code.DeadlineExceeded))).toBe(true);
  await feedback(page, terminal);
  await expect(name(page)).toHaveValue(newName);
  await expect(goal(page)).toHaveValue(goalText);

  await clickCreate(page);
  const fresh = await callAt(peer.makeRepo.calls, 2, 'Fresh CreateRepository after the terminal refusal');
  repositoryBody(fresh);
  differentKey(replay, fresh);
  expect(peer.makeProject.calls).toHaveLength(0);
  expect(fresh.reply(repositoryReply)).toBe(true);
  projectBody(await callAt(peer.makeProject.calls, 0, 'CreateProject using the fresh repository receipt'), { repositoryId: created.id });
});

for (const selectFirst of ['Run on', 'Repository'] as const) {
  creationTest(`selecting ${selectFirst} after a refusal preserves the other absent selection`, async ({ page, rig }) => {
    await visit(page, rig);
    const { peer } = rig;
    const replacement = { ...existing, id: 'replacement-repo', name: 'Replacement checkout', folders: [secondFolder] };
    await openProject(page);
    await clickCreate(page);
    const first = await callAt(peer.makeProject.calls, 0, 'CreateProject before both selections leave');
    projectBody(first);

    peer.machines.attempts[0]!.send(Code.Aborted);
    peer.repositories.attempts[0]!.send(Code.Aborted);
    await expect.poll(() => [peer.machines.attempts.length, peer.repositories.attempts.length]).toEqual([2, 2]);
    peer.machines.attempts[1]!.send({ change: { case: 'all', value: { clients: [second] } } });
    peer.repositories.attempts[1]!.send({ change: { case: 'all', value: { repositories: [replacement] } } });
    await expect.poll(() => page.evaluate(() => ({
      machines: window.lgtm.store.state.machines.map((item) => item.id),
      repositories: window.lgtm.store.state.repos.map((item) => item.id),
    }))).toEqual({ machines: [second.id], repositories: [replacement.id] });
    await render(page);
    const capacity = 'The machine has reached its agent limit.';
    expect(first.refuse(new ConnectError(capacity, Code.ResourceExhausted))).toBe(true);
    await feedback(page, capacity);

    const machineFirst = selectFirst === 'Run on';
    const chosen = machineFirst ? runOn(page) : repo(page);
    const untouched = machineFirst ? repo(page) : runOn(page);
    const chosenId = machineFirst ? second.id : replacement.id;
    const absentId = machineFirst ? existing.id : machine.id;
    await chosen.selectOption(chosenId);
    await expect(chosen).toHaveValue(chosenId);
    await render(page);
    const retainedValue = await untouched.inputValue();

    await submit(page).click({ force: true });
    await render(page);
    expect.soft(['', absentId], 'The untouched selector still represents its absent selection.').toContain(retainedValue);
    expect(await page.evaluate(() => window.creationObservation.projectTimeouts.length),
      'A click with an absent selection sends no new CreateProject.').toBe(1);
    expect(peer.makeProject.calls.length).toBe(1);
    expect(peer.makeRepo.calls.length).toBe(0);
    await expect(goal(page)).toHaveValue(goalText);
    await expect(submit(page)).toBeDisabled();

    if (machineFirst) {
      await publishRepository(page, peer, existing, 1);
    } else {
      peer.machines.attempts[1]!.send({ change: { case: 'saved', value: machine } });
    }
    await expect(untouched).toHaveValue(absentId);
    await untouched.selectOption(machineFirst ? replacement.id : second.id);
    await clickCreate(page);
    const fresh = await callAt(peer.makeProject.calls, 1, 'CreateProject after both selections are explicitly replaced');
    projectBody(fresh, { clientId: second.id, repositoryId: replacement.id });
    differentKey(first, fresh);
  });
}

creationTest('an open folder wait disables Create project at replay expiry while its machine is absent', async ({ page, rig }) => {
  await page.clock.install({ time: new Date('2026-11-28T12:00:00Z') });
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await clickCreate(page);
  const first = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before the replay window expires');
  repositoryBody(first);

  peer.machines.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => peer.machines.attempts.length).toBe(2);
  peer.machines.attempts[1]!.send({ change: { case: 'all', value: { clients: [second] } } });
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.machines.map((item) => item.id))).toEqual([second.id]);
  await render(page);
  const waiting = 'The machine did not answer the folder request.';
  expect(first.refuse(new ConnectError(waiting, Code.DeadlineExceeded))).toBe(true);
  await feedback(page, waiting);
  await expect(submit(page), 'The open folder request is still replayable before expiry.').toBeEnabled();

  const windowMs = 23 * 60 * 60 * 1000;
  await page.clock.fastForward(windowMs - 60_000);
  await expect(submit(page), 'Creation still offers replay in the last minute of retention.').toBeEnabled();
  await page.clock.fastForward(61_000);
  await expect(submit(page), 'Replay expiry disables creation without a form edit or watch update.').toBeDisabled(promptly);
  await submit(page).click({ force: true });
  await goal(page).press('Enter');
  await render(page);
  await expect(submit(page)).toBeDisabled();
  await expect(goal(page)).toHaveValue(goalText);
  await expect(name(page)).toHaveValue(newName);
  expect(['', machine.id], 'Expiry keeps the absent Run on selection.').toContain(await runOn(page).inputValue());
  expect(await page.evaluate(() => [window.creationObservation.repositoryTimeouts.length, window.creationObservation.projectTimeouts.length]))
    .toEqual([1, 0]);
  expect(peer.makeRepo.calls.length).toBe(1);
  expect(peer.makeProject.calls.length).toBe(0);
});

creationTest('a wall-clock jump expires an open folder wait with or without a click', async ({ page, rig }) => {
  await page.clock.install({ time: new Date('2026-11-28T12:00:00Z') });
  await visit(page, rig);
  const { peer } = rig;
  const windowMs = 23 * 60 * 60 * 1000;

  for (const [index, action] of ['Click before timers run', 'Advance timers without clicking'].entries()) {
    await creationTest.step(action, async () => {
      await openProject(page, { newRepo: true, opener: machine.id });
      await clickCreate(page);
      const pending = await callAt(peer.makeRepo.calls, index, 'CreateRepository before the wall-clock jump');
      repositoryBody(pending);
      peer.machines.attempts[0]!.send({ change: { case: 'removedId', value: machine.id } });
      await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.machines.some((item) => item.id === id), machine.id)).toBe(false);
      const waiting = 'The machine did not answer the folder request.';
      expect(pending.refuse(new ConnectError(waiting, Code.DeadlineExceeded))).toBe(true);
      await feedback(page, waiting);
      await expect(submit(page)).toBeEnabled();

      await page.clock.pauseAt(await page.evaluate(() => Date.now()) + 1000);
      const before = await page.evaluate(() => ({ wall: Date.now(), elapsed: performance.now() }));
      await page.clock.setSystemTime(before.wall + windowMs + 1000);
      if (index === 0) {
        const clicked = await submit(page).evaluate((button: HTMLButtonElement) => {
          if (button.disabled) return false;
          button.click();
          return true;
        });
        expect(clicked, 'The click reaches the still-enabled button before the clock runs a timer.').toBe(true);
      } else {
        await page.clock.runFor(5000);
      }
      expect(await page.evaluate(() => performance.now()) - before.elapsed).toBe(index === 0 ? 0 : 5000);
      await expect(submit(page), 'Create project is disabled after the wall-clock deadline.').toBeDisabled(promptly);
      expect(await page.evaluate(() => [window.creationObservation.repositoryTimeouts.length, window.creationObservation.projectTimeouts.length]))
        .toEqual([index + 1, 0]);
      expect(peer.makeRepo.calls.length).toBe(index + 1);
      expect(peer.makeProject.calls.length).toBe(0);

      if (index === 0) {
        await page.clock.resume();
        await close(page).click();
        peer.machines.attempts[0]!.send({ change: { case: 'saved', value: machine } });
        await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.machines.some((item) => item.id === id), machine.id)).toBe(true);
      }
    });
  }
});

creationTest('a terminal folder refusal keeps the selected machine when it leaves the snapshot', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await expect(runOn(page)).toHaveValue(machine.id);
  await clickCreate(page);
  const first = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before the selected machine leaves');
  repositoryBody(first);

  peer.machines.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => peer.machines.attempts.length).toBe(2);
  peer.machines.attempts[1]!.send({ change: { case: 'all', value: { clients: [second] } } });
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.machines.map((item) => item.id))).toEqual([second.id]);
  await render(page);
  const terminal = 'The machine did not take the folder command.';
  expect(first.refuse(new ConnectError(terminal, Code.DeadlineExceeded))).toBe(true);
  await feedback(page, terminal);
  expect(['', machine.id], 'Run on still represents the absent selection.').toContain(await runOn(page).inputValue());
  await expect(goal(page)).toHaveValue(goalText);
  await expect(name(page)).toHaveValue(newName);
  await submit(page).click({ force: true });
  await goal(page).press('Enter');
  await render(page);
  await feedback(page, terminal);
  expect(await page.evaluate(() => window.creationObservation.repositoryTimeouts.length)).toBe(1);
  expect(peer.makeRepo.calls.length).toBe(1);
  expect(peer.makeProject.calls.length).toBe(0);

  await goal(page).fill(replacementGoal);
  await render(page);
  expect(['', machine.id], 'Editing only Goal keeps the absent Run on selection.').toContain(await runOn(page).inputValue());
  await expect(submit(page)).toBeDisabled();
  await submit(page).click({ force: true });
  await goal(page).press('Enter');
  await render(page);
  expect(await page.evaluate(() => window.creationObservation.repositoryTimeouts.length)).toBe(1);
  expect(peer.makeRepo.calls.length).toBe(1);
  expect(peer.makeProject.calls.length).toBe(0);

  peer.machines.attempts[1]!.send({ change: { case: 'saved', value: machine } });
  await expect(runOn(page)).toHaveValue(machine.id);
  await expect(goal(page)).toHaveValue(replacementGoal);
  await clickCreate(page);
  const fresh = await callAt(peer.makeRepo.calls, 1, 'Fresh CreateRepository after the selected machine returns');
  repositoryBody(fresh);
  differentKey(first, fresh);
  expect(peer.makeProject.calls.length).toBe(0);
});

// Finding 4 requires silent project transport to settle in time for an explicit same-key retry.
creationTest('a silent project transport expires and replays the same project request', async ({ page, rig }) => {
  await page.clock.install();
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page);
  await chooseExplicit(page);
  await clickCreate(page);
  const first = await callAt(peer.makeProject.calls, 0, 'Silent CreateProject');
  projectBody(first, explicit);
  await stillWaiting(page);

  await page.clock.fastForward(119_999);
  await feedback(page, noAnswer);
  const [deadline] = await page.evaluate(() => window.creationObservation.projectTimeouts);
  expect(deadline, 'CreateProject carries a transport deadline.').toBeGreaterThan(0);
  expect(deadline).toBeLessThan(120_000);
  await expect.poll(() => first.aborted, promptly).toBe(true);
  await expect(goal(page)).toHaveValue(goalText);
  expect(peer.makeProject.calls).toHaveLength(1);

  await clickCreate(page);
  const retry = await callAt(peer.makeProject.calls, 1, 'CreateProject after its transport deadline');
  sameKey(first, retry);
  expect(equals(CreateProjectRequestSchema, first.body, retry.body)).toBe(true);
  expect(retry.reply(projectReply)).toBe(true);
  await stillWaiting(page);
  await publishRecords(page, peer, records(existing));
  await openedOnce(page);
  expect(peer.makeRepo.calls).toHaveLength(0);
  expect(peer.makeProject.calls).toHaveLength(2);
});

for (const [state, unavailableChoice] of [
  ['signed in only on the machine', { ...choices(machine.id), signInId: undefined }],
  ['signed out', signedOutChoice()],
  ['without a description', { ...choices(machine.id), result: { case: 'failure', value: HarnessDescriptionFailure.ADAPTER_MISSING } }],
] as const) {
  creationTest(`New project omits the unnamed subscription when the harness is ${state}`, async ({ page, rig }) => {
    await visit(page, rig);
    const { peer } = rig;
    await openProject(page);
    const subscription = dialog(page).getByRole('button', { name: /\(Subscription\)$/ });
    await expect(dialog(page).getByRole('button', { name: /\(Harness\)$/ })).toHaveText('Claude Code');
    await expect(subscription).toHaveCount(0);
    await expect(submit(page)).toBeEnabled();
    await publishChoice(page, peer, unavailableChoice);
    await expect(subscription).toHaveCount(0);
    await expect(submit(page)).toBeDisabled();
    expect(peer.makeProject.calls).toHaveLength(0);
  });
}

// Finding 8 requires the fixed sign-in sentence during an online machine's choice watch gap.
creationTest('the sign-in sentence stays visible while the replacement choice snapshot is withheld', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page);
  const noSubscription = 'No harness is signed in on this machine.';
  await publishChoice(page, peer, signedOutChoice());
  await feedback(page, noSubscription);

  peer.harnesses.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => peer.harnesses.attempts.length).toBe(2);
  await render(page);
  await expect(submit(page)).toBeDisabled();
  await feedback(page, noSubscription);
  expect(peer.makeProject.calls).toHaveLength(0);

  peer.harnesses.attempts[1]!.send({ change: { case: 'all', value: { choices: [choices(machine.id)] } } });
  await expect(submit(page)).toBeEnabled();
  await expect(dialog(page).getByText(noSubscription, exact)).toHaveCount(0);
});

// Finding 9 requires the selected model control to show its current watched label.
creationTest('the selected model shows a watched rename without changing the request choice', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page);
  await chooseExplicit(page);
  await expect(pick(page, 'Model')).toHaveText(model.label);
  const renamedModel = { ...model, label: 'Renamed fixture model' };
  await publishChoice(page, peer, choices(machine.id, [renamedModel, alternate]));
  await expect(pick(page, 'Model')).toHaveText(renamedModel.label);
  await expect(pick(page, 'Effort')).toHaveText(model.efforts[0]!.label);
  await clickCreate(page);
  projectBody(await callAt(peer.makeProject.calls, 0, 'CreateProject after a model label changes'), explicit);
});

for (const selection of ['explicit model', 'harness default'] as const) {
  // Finding 10 requires the selected effort control to show the current label for its model.
  creationTest(`the selected effort for the ${selection} shows a watched rename without changing the request choice`, async ({ page, rig }) => {
    await visit(page, rig);
    const { peer } = rig;
    await openProject(page);
    const isExplicit = selection === 'explicit model';
    const effort = isExplicit ? model.efforts[0]! : defaultEffort;
    if (isExplicit) await choose(page, 'Model', model.label);
    await choose(page, 'Effort', effort.label);
    await expect(pick(page, 'Effort')).toHaveText(effort.label);
    const renamedEffort = { ...effort, label: 'Renamed fixture effort' };
    const update: MessageInitShape<typeof HarnessChoiceSchema> = {
      ...choices(machine.id), result: { case: 'description', value: {
        signedIn: true, cut: true,
        models: isExplicit ? [{ ...model, efforts: [renamedEffort] }, alternate] : [model, alternate],
        defaultModelEfforts: isExplicit ? [defaultEffort] : [renamedEffort],
      } },
    };
    await publishChoice(page, peer, update);
    await expect(pick(page, 'Effort')).toHaveText(renamedEffort.label);
    await clickCreate(page);
    projectBody(await callAt(peer.makeProject.calls, 0, 'CreateProject after an effort label changes'),
      isExplicit ? explicit : { effortId: defaultEffort.id });
  });
}

for (const edit of ['goal', 'model withdrawal', 'machine', 'name'] as const) {
  creationTest(`chained creation rechecks the frozen submission after a ${edit} change`, async ({ page, rig }) => {
    await visit(page, rig);
    const { peer } = rig;
    await openProject(page, { newRepo: true });
    if (edit === 'model withdrawal') await chooseExplicit(page);
    await holdReply(page, createRepository);
    await clickCreate(page);
    const first = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before the form changes');
    repositoryBody(first);
    expect(first.reply(repositoryReply)).toBe(true);
    await expect.poll(() => replyHeld(page)).toBe(true);

    if (edit === 'goal') await goal(page).fill(replacementGoal);
    if (edit === 'model withdrawal') await withdrawModel(page, peer);
    if (edit === 'machine') await runOn(page).selectOption(second.id);
    if (edit === 'name') await name(page).fill('edited-checkout');
    await render(page);
    await releaseReply(page);
    await expect.poll(async () => {
      const calls = peer.makeProject.calls.length;
      return { calls, settled: calls > 0 || await submit(page).isVisible() };
    }, { message: 'Editing the submitted form cannot start a project without another click.' })
      .toEqual({ calls: 0, settled: true });

    if (edit === 'model withdrawal') {
      await expect(submit(page), 'A withdrawn explicit model cannot fall back to the default.').toBeDisabled();
      await choose(page, 'Model', alternate.label);
    }
    await clickCreate(page);
    if (edit === 'goal' || edit === 'model withdrawal') {
      const next = await callAt(peer.makeProject.calls, 0, 'CreateProject after a deliberate click using the saved identity');
      projectBody(next, { repositoryId: created.id, ...(edit === 'goal' ? { goal: replacementGoal } : { modelId: alternate.id }) });
      expect(peer.makeRepo.calls, 'A project-only edit preserves the confirmed repository.').toHaveLength(1);
    } else {
      const clientId = edit === 'machine' ? second.id : machine.id;
      const repoName = edit === 'name' ? 'edited-checkout' : newName;
      const next = await callAt(peer.makeRepo.calls, 1, 'CreateRepository for the edited identity');
      repositoryBody(next, clientId, repoName);
      differentKey(first, next);
      const folder = { ...createdFolder, id: 'edited-folder', clientId, resolvedPath: '/checkouts/' + repoName };
      const repository = { ...created, id: 'edited-repo', name: repoName, folders: [folder] };
      expect(next.reply({ repository, folder })).toBe(true);
      projectBody(await callAt(peer.makeProject.calls, 0, 'CreateProject for the edited repository'),
        { repositoryId: repository.id, clientId });
    }
  });
}

for (const mismatch of ['missing folder', 'wrong machine', 'folder missing from repository'] as const) {
  creationTest(`chained creation rechecks the frozen submission when the repository receipt has a ${mismatch}`, async ({ page, rig }) => {
    await visit(page, rig);
    const { peer } = rig;
    await openProject(page, { newRepo: true });
    await clickCreate(page);
    const pending = await callAt(peer.makeRepo.calls, 0, 'CreateRepository with a contradictory reply');
    repositoryBody(pending);
    const wrongMachine = { ...createdFolder, clientId: second.id };
    const reply = mismatch === 'missing folder' ? { repository: created }
      : mismatch === 'wrong machine' ? { repository: { ...created, folders: [wrongMachine] }, folder: wrongMachine }
        : { repository: { ...created, folders: [] }, folder: createdFolder };
    expect(pending.reply(reply)).toBe(true);
    await expect(submit(page)).toBeVisible();
    await expect(goal(page)).toHaveValue(goalText);
    expect(peer.makeProject.calls).toHaveLength(0);
    expect(await navigationCount(page)).toBe(0);
  });
}

async function verifiedAttachment(page: Page, peer: Peer, repository: RepositoryFixture, folder: typeof createdFolder, repositoryId?: string) {
  const title = repositoryId ? `Add ${repository.name} to a machine` : 'Add repository';
  const add = page.getByRole('dialog', { name: title, ...exact });
  await expect(add).toBeVisible();
  await expect(add.getByText('Give the folder of a git repository.', exact)).toHaveCount(0);
  await add.getByRole('textbox', { name: 'Folder on ' + machine.name, ...exact }).fill(folder.resolvedPath);
  const inspection = await callAt(peer.inspect.calls, 0, 'InspectFolder from the existing attachment dialog');
  keyed(inspection);
  expect(inspection.body).toMatchObject({ clientId: machine.id, path: folder.resolvedPath });
  expect(inspection.reply({ facts: { resolvedPath: folder.resolvedPath, mainBranch: 'main', clean: true } })).toBe(true);
  await add.getByRole('button', { name: 'Add repository', ...exact }).click();
  const save = await callAt(peer.attach.calls, 0, 'AddRepository for the verified folder');
  keyed(save);
  expect(save.body).toMatchObject({ clientId: machine.id, path: folder.resolvedPath });
  expect(save.body.repositoryId).toBe(repositoryId);
  expect(save.reply({ repository, folder })).toBe(true);
  return add;
}

creationTest.fixme('unknown creation recovers through Add repository in a second tab', {
  annotation: { type: 'issue', description: '1766' },
}, async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await chooseExplicit(page);
  await clickCreate(page);
  const original = await callAt(peer.makeRepo.calls, 0, 'CreateRepository with an unknown outcome');
  repositoryBody(original);
  expect(original.refuse(new ConnectError(unknown, Code.DeadlineExceeded))).toBe(true);
  await feedback(page, unknown);
  await expect(goal(page)).toHaveValue(goalText);
  await expect(name(page)).toHaveValue(newName);
  expect(peer.makeProject.calls).toHaveLength(0);

  const tab = await page.context().newPage();
  await tab.goto(rig.web + '/#' + initialRoute);
  await snapshots(tab, peer, [existing], 1);
  await tab.getByRole('button', { name: 'Actions for ' + machine.name, ...exact }).click();
  await tab.getByRole('menuitem', { name: 'Add repository', ...exact }).click();
  const attached = { ...created, id: 'manual-repo', folders: [{ ...createdFolder, id: 'manual-folder' }] };
  const add = await verifiedAttachment(tab, peer, attached, attached.folders[0]!);
  await publishRepository(tab, peer, attached, 1);
  await expect(add).toHaveCount(0);
  await publishRepository(page, peer, attached);

  await expect(dialog(page)).toBeVisible();
  await expect(name(page)).toHaveValue(newName);
  await expect(goal(page)).toHaveValue(goalText);
  expect(peer.makeProject.calls).toHaveLength(0);
  await repo(page).selectOption(attached.id);
  await clickCreate(page);
  projectBody(await callAt(peer.makeProject.calls, 0, 'CreateProject using the manually attached watch record'),
    { repositoryId: attached.id, ...explicit });
  expect(peer.makeRepo.calls).toHaveLength(1);
});

creationTest('unknown creation recovers through Add repository or replays an eligible late success under the original key', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await clickCreate(page);
  const original = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before its report is available');
  repositoryBody(original);
  expect(original.refuse(new ConnectError(unknown, Code.DeadlineExceeded))).toBe(true);
  await feedback(page, unknown);
  await expect(name(page)).toHaveValue(newName);
  await expect(goal(page)).toHaveValue(goalText);

  await clickCreate(page);
  const replay = await callAt(peer.makeRepo.calls, 1, 'CreateRepository after the late matching report');
  sameKey(original, replay);
  repositoryBody(replay);
  expect(replay.reply(repositoryReply)).toBe(true);
  projectBody(await callAt(peer.makeProject.calls, 0, 'CreateProject using the late confirmed repository'), { repositoryId: created.id });
  expect(peer.attach.calls).toHaveLength(0);
});

creationTest('known repositories retain the Add to round trip and the cancelled form', async ({ page, rig }) => {
  const unattached = { ...existing, folders: [secondFolder] };
  await visit(page, rig, [unattached]);
  const { peer } = rig;
  await openProject(page);
  await expect(goal(page)).toBeEditable();
  await expect(dialog(page).getByText('Write the goal.', exact)).toHaveCount(0);
  await chooseExplicit(page);
  const addTo = dialog(page).getByRole('button', { name: 'Add to ' + machine.name, ...exact });
  await addTo.click();
  const add = page.getByRole('dialog', { name: `Add ${existing.name} to a machine`, ...exact });
  await add.getByRole('button', { name: 'Close', ...exact }).click();
  await expect(goal(page)).toHaveValue(goalText);
  await expect(repo(page)).toHaveValue(existing.id);
  await expect(runOn(page)).toHaveValue(machine.id);
  await addTo.click();
  await verifiedAttachment(page, peer, existing, folder, existing.id);
  await publishRepository(page, peer, existing);
  await expect(goal(page)).toHaveValue(goalText);
  await expect(repo(page)).toHaveValue(existing.id);
  await clickCreate(page);
  projectBody(await callAt(peer.makeProject.calls, 0, 'CreateProject after returning from Add to'), explicit);
  expect(peer.makeRepo.calls).toHaveLength(0);
});

for (const absent of ['Repository', 'Run on'] as const) {
  creationTest(`Back from Add to preserves the submitted ${absent} when it leaves the snapshot`, async ({ page, rig }) => {
    await visit(page, rig);
    const { peer } = rig;
    await openProject(page);
    await chooseExplicit(page);
    await clickCreate(page);
    const first = await callAt(peer.makeProject.calls, 0, 'CreateProject before opening Add to');
    projectBody(first, explicit);
    const capacity = 'The machine has reached its agent limit.';
    expect(first.refuse(new ConnectError(capacity, Code.ResourceExhausted))).toBe(true);
    await feedback(page, capacity);

    await publishRepository(page, peer, { ...existing, folders: [secondFolder] });
    await dialog(page).getByRole('button', { name: 'Add to ' + machine.name, ...exact }).click();
    const add = page.getByRole('dialog', { name: `Add ${existing.name} to a machine`, ...exact });
    await expect(add).toBeVisible();
    if (absent === 'Repository') {
      const replacement = {
        ...existing, id: 'replacement-repo', name: 'Replacement checkout',
        folders: [{ ...folder, id: 'replacement-folder', resolvedPath: '/checkouts/replacement' }],
      };
      peer.repositories.attempts[0]!.send(Code.Aborted);
      await expect.poll(() => peer.repositories.attempts.length).toBe(2);
      peer.repositories.attempts[1]!.send({ change: { case: 'all', value: { repositories: [replacement] } } });
      await expect.poll(() => page.evaluate(() => window.lgtm.store.state.repos.map((item) => item.id))).toEqual([replacement.id]);
    } else {
      peer.machines.attempts[0]!.send(Code.Aborted);
      await expect.poll(() => peer.machines.attempts.length).toBe(2);
      peer.machines.attempts[1]!.send({ change: { case: 'all', value: { clients: [second] } } });
      await expect.poll(() => page.evaluate(() => window.lgtm.store.state.machines.map((item) => item.id))).toEqual([second.id]);
    }
    await page.getByRole('dialog').getByRole('button', { name: 'Back', ...exact }).click();
    await expect(dialog(page)).toBeVisible();
    await render(page);

    const selector = absent === 'Repository' ? repo(page) : runOn(page);
    const originalId = absent === 'Repository' ? existing.id : machine.id;
    expect.soft(['', originalId], `Back keeps the absent ${absent} selection.`).toContain(await selector.inputValue());
    await expect.soft(submit(page), 'Create project is disabled while the submitted selection is absent.').toBeDisabled(promptly);
    await submit(page).click({ force: true });
    await render(page);
    expect(await page.evaluate(() => [window.creationObservation.repositoryTimeouts.length, window.creationObservation.projectTimeouts.length]),
      'A click with the absent selection sends no new creation request.').toEqual([0, 1]);
    expect(peer.makeProject.calls.length).toBe(1);
    expect(peer.makeRepo.calls.length).toBe(0);
    await expect(goal(page)).toHaveValue(goalText);

    if (absent === 'Repository') {
      await publishRepository(page, peer, existing, 1);
    } else {
      peer.machines.attempts[1]!.send({ change: { case: 'saved', value: machine } });
      await publishRepository(page, peer, existing);
    }
    await expect(selector).toHaveValue(originalId);
    await clickCreate(page);
    const fresh = await callAt(peer.makeProject.calls, 1, 'CreateProject after the submitted selection returns');
    projectBody(fresh, explicit);
    differentKey(first, fresh);
    await render(page);
    expect(peer.makeProject.calls.length).toBe(2);
    expect(peer.makeRepo.calls.length).toBe(0);
  });
}

// The repair of the review post-build-item-4r4. Finding 1: the Add dialog can hand back another machine than the
// form's. Finding 2: the round trip carries the retained project request and its receipt. Each case stays in one tab.
const nowhere = { ...existing, folders: [] as RepositoryFixture['folders'] };
const addToDialog = (page: Page) => page.getByRole('dialog', { name: `Add ${existing.name} to a machine`, ...exact });

async function openAddTo(page: Page) {
  await dialog(page).getByRole('button', { name: 'Add to ' + machine.name, ...exact }).click();
  await expect(addToDialog(page)).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);
}

async function backFromAddTo(page: Page) {
  await addToDialog(page).getByRole('button', { name: 'Back', ...exact }).click();
  await expect(dialog(page)).toBeVisible();
  await render(page);
}

// Inside the Add dialog the person picks Second machine, gives its folder and adds. The watch then shows the folder,
// and the Add dialog hands back the second machine and the repository.
async function attachOnSecondMachine(page: Page, peer: Peer) {
  const add = addToDialog(page);
  await add.getByRole('combobox', { name: 'Machine', ...exact }).selectOption(second.id);
  await add.getByRole('textbox', { name: 'Folder on ' + second.name, ...exact }).fill(secondFolder.resolvedPath);
  const asked = (call: Peer['inspect']['calls'][number]) => call.body.clientId === second.id && call.body.path === secondFolder.resolvedPath;
  await expect.poll(() => peer.inspect.calls.some(asked), { ...promptly, message: 'InspectFolder ran on Second machine.' }).toBe(true);
  const inspection = peer.inspect.calls.find(asked)!;
  keyed(inspection);
  expect(inspection.reply({ facts: { resolvedPath: secondFolder.resolvedPath, mainBranch: 'main', clean: true } })).toBe(true);
  await add.getByRole('button', { name: 'Add repository', ...exact }).click();
  const save = await callAt(peer.attach.calls, 0, 'AddRepository on Second machine');
  keyed(save);
  expect(save.body).toMatchObject({ clientId: second.id, path: secondFolder.resolvedPath, repositoryId: existing.id });
  const attached = { ...existing, folders: [secondFolder] };
  expect(save.reply({ repository: attached, folder: secondFolder })).toBe(true);
  await publishRepository(page, peer, attached);
  await expect(page.getByText(`Added ${existing.name} on ${second.name}`, exact)).toBeVisible();
  await expect(add).toHaveCount(0);
  await expect(dialog(page)).toBeVisible();
  await render(page);
}

creationTest('Add to hand-back follows the machine chosen in the Add dialog before a submission', async ({ page, rig }) => {
  await visit(page, rig, [nowhere]);
  const { peer } = rig;
  await openProject(page);
  await chooseExplicit(page);
  await expect(runOn(page)).toHaveValue(machine.id);
  await expect(repo(page)).toHaveValue(existing.id);
  await openAddTo(page);
  await attachOnSecondMachine(page, peer);

  await expect(runOn(page), 'Run on follows the machine that the Add dialog handed back.').toHaveValue(second.id);
  await expect(repo(page), 'Repository follows the repository that the Add dialog handed back.').toHaveValue(existing.id);
  await expect(goal(page)).toHaveValue(goalText);
  await clickCreate(page);
  projectBody(await callAt(peer.makeProject.calls, 0, 'CreateProject on the handed-back machine'), { clientId: second.id, ...explicit });
  await render(page);
  expect(peer.makeProject.calls).toHaveLength(1);
  expect(peer.makeRepo.calls).toHaveLength(0);
});

// The orchestrator's ruling for the case that the review leaves open: a submitted form follows a handed-back pair
// that differs from its own as an explicit choice of the person, so the retained request is dropped as after an edit.
creationTest('Add to hand-back follows a different machine after a submission with a fresh request', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page);
  await chooseExplicit(page);
  await clickCreate(page);
  const first = await callAt(peer.makeProject.calls, 0, 'CreateProject on Build machine before Add to');
  projectBody(first, explicit);
  await loseCommittedReply(page, createProject, () => first.commitReply(projectReply));

  await publishRepository(page, peer, nowhere);
  await openAddTo(page);
  await attachOnSecondMachine(page, peer);

  await expect(runOn(page), 'A submitted form follows a handed-back machine that differs from its own.').toHaveValue(second.id);
  await expect(repo(page)).toHaveValue(existing.id);
  await expect(goal(page)).toHaveValue(goalText);
  await clickCreate(page);
  const fresh = await callAt(peer.makeProject.calls, 1, 'CreateProject on the handed-back machine after a submission');
  projectBody(fresh, { clientId: second.id, ...explicit });
  differentKey(first, fresh);
  await render(page);
  expect(fresh.replayed, 'The request on the handed-back machine is not a replay of the dropped one.').toBe(false);
  expect(peer.makeProject.calls).toHaveLength(2);
  expect(peer.makeRepo.calls).toHaveLength(0);
});

// Experiment E1 of the review: a lost reply, Add to, Back, then one replay under the original key.
creationTest('Add to hand-back replays a lost project reply under its original key', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page);
  await chooseExplicit(page);
  await clickCreate(page);
  const first = await callAt(peer.makeProject.calls, 0, 'CreateProject before its reply is lost');
  projectBody(first, explicit);
  await loseCommittedReply(page, createProject, () => first.commitReply(projectReply));

  await publishRepository(page, peer, nowhere);
  await openAddTo(page);
  await backFromAddTo(page);
  await expect(runOn(page)).toHaveValue(machine.id);
  await expect(repo(page)).toHaveValue(existing.id);
  await expect(goal(page)).toHaveValue(goalText);
  expect(peer.makeProject.calls, 'Back alone sends nothing.').toHaveLength(1);

  await clickCreate(page);
  const replay = await callAt(peer.makeProject.calls, 1, 'CreateProject replay after Add to and Back');
  sameKey(first, replay);
  expect(equals(CreateProjectRequestSchema, first.body, replay.body)).toBe(true);
  await expect.poll(() => replay.replayed).toBe(true);
  await stillWaiting(page);

  await publishRepository(page, peer, existing);
  await publishRecords(page, peer, records(existing));
  await openedOnce(page);
  expect(peer.makeProject.calls.map((call) => call.replayed)).toEqual([false, true]);
  expect(peer.makeRepo.calls).toHaveLength(0);
});

// Experiment E5 of the review: a receipt waiting for its records, Add to, Back, then one navigation and one CreateProject.
creationTest('Add to hand-back keeps a waiting receipt to one navigation and one CreateProject', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page);
  await chooseExplicit(page);
  await clickCreate(page);
  const first = await callAt(peer.makeProject.calls, 0, 'CreateProject before its records arrive');
  projectBody(first, explicit);
  expect(first.reply(projectReply)).toBe(true);
  await stillWaiting(page);

  await publishRepository(page, peer, nowhere);
  await openAddTo(page);
  await backFromAddTo(page);
  await stillWaiting(page);
  await goal(page).press('Enter');
  await render(page);
  expect(await page.evaluate(() => window.creationObservation.projectTimeouts.length),
    'The waiting receipt sends no second CreateProject after Back.').toBe(1);

  await publishRepository(page, peer, existing);
  await publishRecords(page, peer, records(existing));
  await openedOnce(page);
  expect(peer.makeProject.calls).toHaveLength(1);
  expect(peer.makeRepo.calls).toHaveLength(0);
});

// Experiment E7 of the review: a request in flight at Add to, Back, then a replay under the original key. The server
// commits before Add to, and the browser holds its reply until the Add dialog is open, so the reply arrives there.
creationTest('Add to hand-back replays a request in flight under its original key', async ({ page, rig }) => {
  await visit(page, rig);
  const { peer } = rig;
  await openProject(page);
  await chooseExplicit(page);
  await holdReply(page, createProject);
  await clickCreate(page);
  const first = await callAt(peer.makeProject.calls, 0, 'CreateProject in flight at Add to');
  projectBody(first, explicit);
  expect(first.commitReply(projectReply)).toBe(true);
  await expect.poll(() => replyHeld(page)).toBe(true);
  await expect(dialog(page).getByRole('button', { name: 'Creating…', ...exact })).toBeDisabled();

  await publishRepository(page, peer, nowhere);
  await openAddTo(page);
  await releaseReply(page);
  await expect(addToDialog(page), 'The reply that arrives during the Add dialog changes nothing.').toBeVisible();
  expect(await navigationCount(page)).toBe(0);
  await backFromAddTo(page);
  await expect(runOn(page)).toHaveValue(machine.id);
  await expect(repo(page)).toHaveValue(existing.id);
  await expect(goal(page)).toHaveValue(goalText);
  expect(peer.makeProject.calls, 'Back alone sends nothing.').toHaveLength(1);

  await clickCreate(page);
  const replay = await callAt(peer.makeProject.calls, 1, 'CreateProject replay of the request in flight');
  sameKey(first, replay);
  expect(equals(CreateProjectRequestSchema, first.body, replay.body)).toBe(true);
  await expect.poll(() => replay.replayed).toBe(true);
  await stillWaiting(page);

  await publishRepository(page, peer, existing);
  await publishRecords(page, peer, records(existing));
  await openedOnce(page);
  expect(peer.makeProject.calls.map((call) => call.replayed)).toEqual([false, true]);
  expect(peer.makeRepo.calls).toHaveLength(0);
});

creationTest('real creation leaves blank inputs without instructional sentences', async ({ page, rig }) => {
  await visit(page, rig);
  await openProject(page, { text: '   ', newRepo: true });
  await expect(dialog(page).getByText('Write the goal.', exact)).toHaveCount(0);
  await expect(submit(page)).toBeDisabled();
  await goal(page).fill(goalText);
  await name(page).clear();
  await expect(dialog(page).getByText('Name the new repository.', exact)).toHaveCount(0);
  await expect(submit(page)).toBeDisabled();
  expect(rig.peer.makeRepo.calls).toHaveLength(0);
  expect(rig.peer.makeProject.calls).toHaveLength(0);
});

async function expectBlankProjectFields(page: Page) {
  await repo(page).selectOption({ label: 'New repository…' });
  for (const field of [goal(page), name(page)]) {
    await expect(field).toBeVisible();
    await expect(field).toHaveValue('');
    await expect.soft(field, 'The blank field displays no example.').not.toHaveAttribute('placeholder', /./s);
  }
}

creationTest('real New project names Claude Code while harness choices reconnect', async ({ page, rig }) => {
  await visit(page, rig);
  await openProject(page, { text: '' });
  rig.peer.harnesses.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => rig.peer.harnesses.attempts.length).toBe(2);
  await render(page);
  await expect(dialog(page).getByRole('button', { name: /\(Harness\)$/ })).toHaveText('Claude Code');
  await expect(dialog(page).getByRole('button', { name: /\(Subscription\)$/ })).toHaveCount(0);
});

creationTest('real New project leaves Goal and repository name without examples', async ({ page, rig }) => {
  await visit(page, rig);
  await openProject(page, { text: '' });
  await expectBlankProjectFields(page);
});

test('sample New project names the selected harness and account and leaves both blank fields without examples', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    await page.route('**/*', (route) => new URL(route.request().url()).origin === web.origin ? route.continue() : route.abort());
    await page.goto(web.origin + '/?sample=1#/home');
    await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
    await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toBeVisible();
    await openProject(page, { text: '' });
    const harness = dialog(page).getByRole('button', { name: /\(Harness\)$/ });
    const subscription = dialog(page).getByRole('button', { name: /\(Subscription\)$/ });
    await expect.soft(harness, 'Harness displays Claude Code.').toHaveText('Claude Code');
    await expect.soft(subscription, 'Subscription displays the selected Claude Code account.').toHaveText('Max');

    await harness.click();
    await dialog(page).getByRole('menuitemradio', { name: 'Codex', ...exact }).click();
    await expect(harness).toHaveText('Codex');
    await expect.soft(subscription, 'Subscription displays the selected Codex account.').toHaveText('Pro');
    await expectBlankProjectFields(page);
  } finally {
    await web.stop();
  }
});

creationTest('create joins the exact receipt when watches arrive first', async ({ page, rig }) => {
  await visit(page, rig, [existing, sameName]);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await clickCreate(page);
  const repository = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before the repository watch');
  repositoryBody(repository);
  expect(repository.reply(repositoryReply)).toBe(true);
  const pending = await callAt(peer.makeProject.calls, 0, 'CreateProject for the returned repository identifier');
  projectBody(pending, { repositoryId: created.id });

  await publishRepository(page, peer, created);
  await publishRecords(page, peer, records());
  await stillWaiting(page);
  expect(pending.reply(projectReply)).toBe(true);
  await openedOnce(page);
  expect(peer.makeProject.calls).toHaveLength(1);
  expect(peer.makeRepo.calls).toHaveLength(1);
});

creationTest('create joins the exact receipt after a replacement snapshot omits the pair', async ({ page, rig }) => {
  await visit(page, rig, [existing, sameName]);
  const { peer } = rig;
  await openProject(page, { newRepo: true });
  await clickCreate(page);
  const repository = await callAt(peer.makeRepo.calls, 0, 'CreateRepository before receipt-first join');
  repositoryBody(repository);
  expect(repository.reply(repositoryReply)).toBe(true);
  const pending = await callAt(peer.makeProject.calls, 0, 'CreateProject before any matching records');
  projectBody(pending, { repositoryId: created.id });
  expect(pending.reply(projectReply)).toBe(true);

  await publishRepository(page, peer, created);
  await publishRecords(page, peer, records(created, unrelatedLeadId));
  await stillWaiting(page);

  peer.projects.attempts[0]!.send(Code.Aborted);
  peer.agents.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => peer.projects.attempts.length).toBe(2);
  await expect.poll(() => peer.agents.attempts.length).toBe(2);
  peer.projects.attempts[1]!.send({ change: { case: 'all', value: { projects: [] } } });
  peer.agents.attempts[1]!.send({ change: { case: 'all', value: { agents: [] } } });
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.projects.length)).toBe(0);
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.conn.status)).toBe('live');

  await stillWaiting(page);
  expect(peer.makeProject.calls).toHaveLength(1);
  expect(peer.makeRepo.calls).toHaveLength(1);

  const correct = records();
  peer.repositories.attempts[0]!.send({ change: { case: 'removedId', value: created.id } });
  await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.repos.some((item) => item.id === id), created.id)).toBe(false);
  peer.projects.attempts[1]!.send({ change: { case: 'saved', value: correct.project } });
  peer.agents.attempts[1]!.send({ change: { case: 'saved', value: correct.agent } });
  await render(page);
  await stillWaiting(page);

  await publishRepository(page, peer, created);
  await openedOnce(page);
  await page.evaluate((path) => { location.hash = path; }, initialRoute);
  await expect(page.getByRole('heading', { name: 'Machines', ...exact })).toBeVisible();
  await publishRecords(page, peer, correct, 1);
  expect(new URL(page.url()).hash).toBe('#' + initialRoute);
  expect(await navigationCount(page)).toBe(1);
  expect(peer.makeProject.calls).toHaveLength(1);
  expect(peer.makeRepo.calls).toHaveLength(1);
});

for (const stage of ['repository', 'project'] as const) {
  for (const reason of ['dialog replacement', 'expiry', 'server change'] as const) {
    for (const outcome of ['success', 'refusal'] as const) {
      creationTest(`obsolete create replies cannot navigate after ${reason} with a ${stage} ${outcome}`, async ({ page, rig }) => {
        const { peer } = rig;
        // The fixture aborts every origin outside this list, so the second server joins it when it starts.
        const origins = [rig.web, peer.origin];
        if (reason === 'server change') {
          await observeRepositoryWatch(page, origins);
          // This case waits for rendering without advancing the clock by hand.
          await page.clock.resume();
        }
        await visit(page, rig);
        await openProject(page, { newRepo: stage === 'repository' });
        await holdReply(page, stage === 'repository' ? createRepository : createProject);
        await clickCreate(page);
        if (stage === 'repository') {
          const pending = await callAt(peer.makeRepo.calls, 0, 'CreateRepository from the original form');
          repositoryBody(pending);
          expect(outcome === 'success' ? pending.reply(repositoryReply)
            : pending.refuse(new ConnectError(invalidName, Code.InvalidArgument))).toBe(true);
        } else {
          const pending = await callAt(peer.makeProject.calls, 0, 'CreateProject from the original form');
          projectBody(pending);
          expect(outcome === 'success' ? pending.reply(projectReply)
            : pending.refuse(new ConnectError(invalidGoal, Code.InvalidArgument))).toBe(true);
        }
        await expect.poll(() => replyHeld(page)).toBe(true);

        let current = peer;
        let index = 0;
        try {
          if (reason === 'dialog replacement') {
            await close(page).click();
            await expect(dialog(page)).toHaveCount(0);
          } else if (reason === 'expiry') {
            peer.machines.attempts[0]!.send(Code.Unauthenticated);
            await expect(page.getByLabel('Password', exact)).toBeVisible();
            await page.evaluate(() => { void window.lgtm.act.signIn('browser fixture input'); });
            await snapshots(page, peer, [existing], ++index);
          } else {
            current = await serveCreation(rig.web);
            origins.push(current.origin);
            await signIn(page, current);
            await page.evaluate((origin) => { void window.repositoryWatchProbe.bridge!.connect(origin); }, current.origin);
            await snapshots(page, current, [existing]);
          }

          // A stale project receipt could otherwise match this new workspace immediately.
          await publishRecords(page, current, records(existing), index);
          await openProject(page, { text: replacementGoal, newRepo: stage === 'repository' });
          const previous = await page.evaluate(() => window.lgtm.store.state.toasts.length);
          await releaseReply(page);
          await expect(goal(page)).toHaveValue(replacementGoal);
          if (stage === 'repository') await expect(name(page)).toHaveValue(newName);
          await expect(submit(page)).toBeEnabled();
          await expect(page.getByText(outcome === 'refusal' && stage === 'repository' ? invalidName : invalidGoal, exact)).toHaveCount(0);
          expect(await navigationCount(page)).toBe(0);
          expect(new URL(page.url()).hash).toBe('#' + initialRoute);
          expect(await page.evaluate(() => window.lgtm.store.state.toasts.length)).toBe(previous);
          expect(peer.makeRepo.calls).toHaveLength(stage === 'repository' ? 1 : 0);
          expect(peer.makeProject.calls).toHaveLength(stage === 'project' ? 1 : 0);
          if (current !== peer) {
            expect(current.makeRepo.calls).toHaveLength(0);
            expect(current.makeProject.calls).toHaveLength(0);
          }

          if (stage === 'repository') {
            await clickCreate(page);
            const fresh = await callAt(current.makeRepo.calls, current === peer ? 1 : 0, 'CreateRepository from the new form');
            repositoryBody(fresh);
            differentKey(peer.makeRepo.calls[0]!, fresh);
          }
        } finally {
          if (current !== peer) await current.stop();
        }
      });
    }
  }

  creationTest(`a current ${stage} create expiry returns to Login`, async ({ page, rig }) => {
    await visit(page, rig);
    const { peer } = rig;
    await openProject(page, { newRepo: stage === 'repository' });
    await clickCreate(page);
    const calls = stage === 'repository' ? peer.makeRepo.calls : peer.makeProject.calls;
    const pending = await callAt<RepositoryCall | ProjectCall>(calls, 0, 'Current create before its session expires');
    keyed(pending);
    expect(pending.refuse(unauthenticated)).toBe(true);
    await expect(page.getByLabel('Password', exact)).toBeVisible();
    await expect(dialog(page)).toHaveCount(0);
    expect(await navigationCount(page)).toBe(0);
    expect(calls).toHaveLength(1);
  });
}
