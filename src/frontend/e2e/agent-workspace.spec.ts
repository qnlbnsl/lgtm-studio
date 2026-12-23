import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import type { DescMessage, DescMethodServerStreaming, MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentFailureReason, AgentRole, AgentService, AgentState, type AgentSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState, FailedRunnerRequestKind, type RunnerSchema } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService, SignInResult } from '@lgtm/api/session';
import { expect, test, type Page } from '@playwright/test';
import type { Plugin } from 'vite';
import { serveAgentProbe, serveAgentServer } from './support/agent-server';
import { controlledWatch, procedure } from './support/repository-server';
import type {} from './support/agent-records.probe';
import { passWelcome } from './support/welcome';

const entry = fileURLToPath(new URL('./support/agent-records.probe.ts', import.meta.url));
const exact = { exact: true };
const time = new Date('2026-11-28T12:00:00Z');
const worker = { id: 'worker', name: 'Watch worker', agentLimit: 7, state: RunnerState.ONLINE };
const folder = { id: 'checkout', runnerId: worker.id, resolvedPath: '/fixture/checkout' };
const repository = { id: 'repo', name: 'Watch repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'project', name: 'Watch project', goal: '  Preserve this goal.\n\nKeep this line.  ',
  repositoryId: repository.id, folderId: folder.id, runnerId: worker.id, leadAgentId: 'lead',
};
const lead = {
  id: project.leadAgentId, projectId: project.id, runnerId: worker.id, role: AgentRole.PROJECT_LEAD,
  harness: 'claude', name: 'Watch lead', state: AgentState.WORKING, holdsFolder: true,
};
const choice = {
  id: 'worker-claude', runnerId: worker.id, harness: 'claude',
  result: { case: 'description', value: { signedIn: true } } as const,
};
const { watchRunners } = RunnerService.method;
const { watchRepositories, watchProjects } = ProjectService.method;
const { watchAgents, watchHarnessChoices } = AgentService.method;

function workspaceWatch<I extends DescMessage, O extends DescMessage>(
  method: DescMethodServerStreaming<I, O>,
) {
  const watch = controlledWatch<MessageInitShape<O>>();
  const cookies: ('accepted' | 'missing')[] = [];
  const path = '/' + method.parent.typeName + '/' + method.name;
  return {
    ...watch, cookies, path,
    register(router: ConnectRouter, authorized: (context: HandlerContext) => boolean) {
      router.rpc(method, (_request, context) => {
        const accepted = authorized(context);
        cookies.push(accepted ? 'accepted' : 'missing');
        if (!accepted) throw new ConnectError('The scripted session is missing.', Code.Unauthenticated);
        return watch.read(context.signal);
      });
    },
  };
}

async function serveWorkspace(pageOrigin: string) {
  const watches = {
    machines: workspaceWatch(watchRunners),
    repositories: workspaceWatch(watchRepositories),
    projects: workspaceWatch(watchProjects),
    agents: workspaceWatch(watchAgents),
    choices: workspaceWatch(watchHarnessChoices),
  };
  const cookieName = 'lgtm-fixture-' + crypto.randomUUID();
  const cookie = cookieName + '=' + crypto.randomUUID();
  const flags = '; Path=/; HttpOnly; SameSite=Strict';
  let signedIn = false;
  const authorized = (context: HandlerContext) => signedIn
    && (context.requestHeader.get('cookie') ?? '').split(/; */).includes(cookie);
  const authorize = (context: HandlerContext) => {
    if (!authorized(context)) throw new ConnectError('The scripted session is missing.', Code.Unauthenticated);
  };
  const scans: string[] = [];
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.service(SessionService, {
        getServer(_request, context) {
          return {
            product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: authorized(context),
            services: [ProjectService.typeName, AgentService.typeName],
          };
        },
        signIn(_request, context) {
          signedIn = true;
          context.responseHeader.set('Set-Cookie', cookie + flags);
          return { result: SignInResult.SIGNED_IN };
        },
        signOut(_request, context) {
          authorize(context);
          signedIn = false;
          context.responseHeader.set('Set-Cookie', cookieName + '=' + flags + '; Max-Age=0');
          return {};
        },
      });
      for (const watch of Object.values(watches)) watch.register(router, authorized);
      router.rpc(RunnerService.method.scanRunnerHarnesses, ({ id }, context) => {
        authorize(context);
        scans.push(id);
        return {};
      });
    },
  });
  return { ...server, watches, scans };
}

type WorkspaceServer = Awaited<ReturnType<typeof serveWorkspace>>;
type FeedName = keyof WorkspaceServer['watches'];

type RawRecordSizes = Record<'projects' | 'agents' | 'choices' | 'machines', number>;

declare global {
  interface Window {
    captureRawRecordSizes?: () => (() => RawRecordSizes) | undefined;
  }
}

function observeRawRecordSizes(): Plugin {
  const recordModule = fileURLToPath(new URL('../src/server/agent-records.ts', import.meta.url));
  return {
    name: 'observe-raw-agent-record-sizes',
    transform(source, id) {
      if (id !== recordModule) return;
      // Keep inspecting the same binding after the session readers stop seeing it.
      return `${source}
        window.captureRawRecordSizes = () => {
          const records = binding;
          if (!records) return;
          return () => ({
            projects: records.projects.size,
            agents: records.agents.size,
            choices: records.choices.size,
            machines: records.machines.size,
          });
        };
      `;
    },
  };
}

const workspaceTest = test.extend<{
  rig: { web: string; first: WorkspaceServer; another(): Promise<WorkspaceServer> };
  observeRawRecords: boolean;
}>({
  observeRawRecords: [false, { option: true }],
  rig: async ({ page, observeRawRecords }, use) => {
    const web = await serveAgentProbe(entry, observeRawRecords ? [observeRawRecordSizes()] : []);
    const servers: WorkspaceServer[] = [];
    const allowed = new Set([web.origin]);
    const another = async () => {
      const server = await serveWorkspace(web.origin);
      servers.push(server);
      allowed.add(server.origin);
      return server;
    };
    try {
      await page.route('**/*', (route) => {
        const url = new URL(route.request().url());
        return allowed.has(url.origin) && url.port !== '8787' ? route.continue() : route.abort();
      });
      await page.clock.install({ time });
      await use({ web: web.origin + '/?workspace=1', first: await another(), another });
    } finally {
      await Promise.all([...servers.map((server) => server.stop()), web.stop()]);
    }
  },
});

function data(
  server: WorkspaceServer,
  marker = '',
  { clients = [worker], agents = [lead] }: {
    clients?: MessageInitShape<typeof RunnerSchema>[];
    agents?: MessageInitShape<typeof AgentSchema>[];
  } = {},
  index = 0,
) {
  const { machines, repositories, projects, agents: leads, choices } = server.watches;
  machines.attempts[index]!.send({ change: { case: 'all', value: { runners: clients } } });
  repositories.attempts[index]!.send({ change: { case: 'all', value: { repositories: [{ ...repository, name: repository.name + marker }] } } });
  projects.attempts[index]!.send({ change: { case: 'all', value: { projects: [{ ...project, name: project.name + marker }] } } });
  leads.attempts[index]!.send({ change: { case: 'all', value: { agents: agents.map((record) => ({ ...record, name: record.name + marker })) } } });
  choices.attempts[index]!.send({ change: { case: 'all', value: { choices: [{ ...choice, id: choice.id + marker }] } } });
}

function summary(page: Page) {
  return page.evaluate(({ machine, project, lead }) => window.agentRecordsProbe.workspace(machine, project, lead),
    { machine: worker.id, project: project.id, lead: lead.id });
}

async function connectAndSignIn(page: Page, origin: string) {
  await passWelcome(page);
  await page.getByLabel('Server address', exact).fill(origin);
  await page.getByRole('button', { name: 'Connect', ...exact }).click();
  await page.getByLabel('Password', exact).fill('browser fixture input');
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
}

async function expectWatches(server: WorkspaceServer) {
  await expect.poll(() => Object.values(server.watches).map(({ cookies }) => cookies),
    { message: 'The first request to each watch arrives with the session cookie before the fixture opens a stream.' })
    .toEqual(Array.from({ length: 5 }, () => ['accepted']));
}

async function show(page: Page, route: string) {
  await page.evaluate((route) => { location.hash = route; }, route);
}

const live = (page: Page) => page.getByRole('button', { name: 'Connection: Live', ...exact });

workspaceTest('workspace waits for the four snapshots and joins exact records', async ({ page, rig }) => {
  const { first, web } = rig;
  const { machines, repositories, projects, agents, choices } = first.watches;
  const address = '/p/' + project.id + '/end-result';

  // Install the session through the fixture's sign-in route, as for a returning browser opening a bookmark.
  const signedIn = await page.request.post(first.origin + procedure.signIn, {
    data: { password: 'browser fixture input' }, headers: { 'Connect-Protocol-Version': '1' },
  });
  expect(signedIn.ok()).toBe(true);
  await signedIn.dispose();
  await page.addInitScript((origin) => { localStorage.setItem('lgtm:server', origin); }, first.origin);
  await page.goto(web + '#' + address);

  await expect.poll(() => [machines.cookies[0], repositories.cookies[0]]).toEqual(['accepted', 'accepted']);
  repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  machines.attempts[0]!.send({ change: { case: 'all', value: { runners: [worker] } } });
  await expect.poll(() => summary(page)).toMatchObject({
    machines: [worker.name], repos: [{ name: repository.name, folders: [folder.id] }],
  });
  expect.soft((await summary(page)).sync, 'Machine and repository snapshots alone leave startup waiting.').toBe(false);
  await expect(page).toHaveURL(new RegExp('#' + address + '$'));
  await expectWatches(first);

  const projectsUrl = first.origin + projects.path;
  projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
  await expect.poll(() => page.evaluate((url) => window.agentRecordsProbe.reads(url), projectsUrl)).toBeGreaterThan(1);
  await page.clock.runFor(32);
  await expect.poll(() => summary(page)).toMatchObject({ sync: false, awaiting: true, projects: [] });
  await expect(page.locator('main[aria-busy="true"]')).toBeVisible();
  await expect(page).toHaveURL(new RegExp('#' + address + '$'));

  agents.attempts[0]!.send({ change: { case: 'saved', value: lead } });
  agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [{ ...lead, id: 'unrelated-lead' }] } } });
  await expect.poll(() => summary(page)).toMatchObject({ sync: true, leadInitialized: true, awaiting: true, projects: [], choices: null });

  // The project route body belongs to item 7. Use the existing list, search and tree to observe this join.
  await show(page, '/projects');
  await expect(live(page)).toBeVisible();
  await expect(page.getByText('No project matches.', exact)).toBeVisible();
  agents.attempts[0]!.send({ change: { case: 'saved', value: lead } });
  await expect.poll(() => summary(page)).toMatchObject({ ready: true, projects: [project.name], choices: null });
  await expect(page.locator('.main').getByRole('link', { name: project.name, ...exact })).toBeVisible();

  await page.keyboard.press('ControlOrMeta+k');
  const search = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  await search.getByRole('textbox').fill(project.name);
  await expect(search.getByRole('option', { name: new RegExp('^' + project.name + '\\b') })).toBeVisible();
  await search.getByRole('textbox').press('Escape');
  const nav = page.getByRole('button', { name: 'Open navigation', ...exact });
  if (await nav.isVisible()) await nav.click();
  const tree = page.getByRole('complementary', { name: 'Navigation', ...exact });
  const expand = tree.getByRole('button', { name: 'Expand ' + repository.name, ...exact });
  if (await expand.isVisible()) await expand.click();
  await expect(tree.getByRole('link', { name: project.name, ...exact })).toBeVisible();

  choices.attempts[0]!.send({ change: { case: 'all', value: { choices: [] } } });
  await expect.poll(() => summary(page)).toMatchObject({ sync: true, choices: [] });
});

workspaceTest('workspace refresh replaces collections and keeps historical projects', async ({ page, rig }) => {
  const { first } = rig;
  const watches = first.watches;
  await page.goto(rig.web + '#/projects');
  await connectAndSignIn(page, first.origin);
  await expectWatches(first);
  data(first);
  await expect.poll(() => summary(page)).toMatchObject({ ready: true, choices: [choice.id], machine: RunnerState.ONLINE });
  await show(page, '/machines');
  const nav = page.getByRole('button', { name: 'Open navigation', ...exact });
  if (await nav.isVisible()) await nav.click();
  const tree = page.getByRole('complementary', { name: 'Navigation', ...exact });
  const visibleProject = tree.getByRole('link', { name: project.name, ...exact });
  const showProject = async () => {
    const expand = tree.getByRole('button', { name: 'Expand ' + repository.name, ...exact });
    if (await expand.isVisible()) await expand.click();
    await expect(visibleProject).toBeVisible();
  };
  await showProject();

  for (const feed of ['machines', 'repositories', 'projects', 'agents', 'choices'] as const) {
    await test.step('Replace ' + feed + ' with an empty snapshot', async () => {
      const counts = Object.values(watches).map(({ attempts }) => attempts.length);
      watches[feed].attempts[0]!.send(Code.Aborted);
      await expect.poll(() => watches[feed].attempts.length).toBe(2);
      expect(Object.values(watches).map(({ attempts }, index) => attempts.length - counts[index]!))
        .toEqual(Object.keys(watches).map((name) => name === feed ? 1 : 0));
      await expect(page.getByRole('heading', { name: 'Machines', ...exact })).toBeVisible();
      expect((await summary(page)).sync).toBe(true);
      if (feed !== 'choices') {
        await expect.poll(() => summary(page)).toMatchObject({ connection: 'reconnecting', awaiting: true, ready: false });
      }

      if (feed === 'machines') {
        const attempt = watches.machines.attempts[1]!;
        attempt.send({ change: { case: 'all', value: { runners: [] } } });
        await expect.poll(() => summary(page)).toMatchObject({ machines: [], machine: null, ready: true });
        attempt.send({ change: { case: 'saved', value: worker } });
      } else if (feed === 'repositories') {
        const attempt = watches.repositories.attempts[1]!;
        attempt.send({ change: { case: 'all', value: { repositories: [] } } });
        await expect.poll(() => summary(page)).toMatchObject({ repos: [], projects: [], ready: false, awaiting: true });
        attempt.send({ change: { case: 'saved', value: repository } });
      } else if (feed === 'projects') {
        const attempt = watches.projects.attempts[1]!;
        attempt.send({ change: { case: 'all', value: { projects: [] } } });
        await expect.poll(() => summary(page)).toMatchObject({ projects: [], ready: false, awaiting: false });
        attempt.send({ change: { case: 'saved', value: project } });
      } else if (feed === 'agents') {
        const attempt = watches.agents.attempts[1]!;
        await expect.poll(() => summary(page)).toMatchObject({ leadInitialized: false, lead: null });
        attempt.send({ change: { case: 'all', value: { agents: [] } } });
        await expect.poll(() => summary(page)).toMatchObject({ agents: [], projects: [], lead: null, leadInitialized: true, ready: false });
        attempt.send({ change: { case: 'saved', value: lead } });
      } else {
        const attempt = watches.choices.attempts[1]!;
        await expect.poll(() => summary(page)).toMatchObject({ choices: null, ready: true });
        attempt.send({ change: { case: 'all', value: { choices: [] } } });
        await expect.poll(() => summary(page)).toMatchObject({ choices: [], ready: true });
        attempt.send({ change: { case: 'saved', value: choice } });
      }
      await expect.poll(() => summary(page)).toMatchObject({
        ready: true, projects: [project.name], machines: [worker.name],
        repos: [{ name: repository.name, folders: [folder.id] }], lead: lead.name, choices: [choice.id],
      });
      await showProject();
    });
  }

  await test.step('Refresh the current Agent attempt through the shared entry point', async () => {
    await page.evaluate(() => window.agentRecordsProbe.refresh());
    await expect.poll(() => watches.agents.attempts.length).toBe(3);
    await expect.poll(() => watches.agents.attempts[1]!.aborted).toBe(true);
    await expect.poll(() => summary(page)).toMatchObject({ leadInitialized: false, ready: false, awaiting: true });
    watches.agents.attempts[2]!.send({ change: { case: 'all', value: { agents: [lead] } } });
    await expect.poll(() => summary(page)).toMatchObject({ lead: lead.name, ready: true });
  });

  await test.step('Keep the project when the server removes its machine and folder', async () => {
    watches.machines.attempts[1]!.send({ change: { case: 'removedId', value: worker.id } });
    await expect.poll(() => summary(page)).toMatchObject({ machines: [], machine: null, projects: [project.name], ready: true });
    watches.repositories.attempts[1]!.send({ change: { case: 'saved', value: { ...repository, folders: [] } } });
    await expect.poll(() => summary(page)).toMatchObject({ repos: [{ name: repository.name, folders: [] }], projects: [project.name], ready: true });
    watches.choices.attempts[1]!.send({ change: { case: 'removedId', value: choice.id } });
    watches.agents.attempts[2]!.send({ change: { case: 'saved', value: {
      ...lead, state: AgentState.FAILED, holdsFolder: false, failure: { reason: AgentFailureReason.MACHINE_REMOVED },
    } } });
    await expect.poll(() => summary(page)).toMatchObject({
      machines: [], machine: null, repos: [{ name: repository.name, folders: [] }], projects: [project.name],
      lead: lead.name, leadFailure: AgentFailureReason.MACHINE_REMOVED, choices: [], ready: true,
    });
    await showProject();
  });
});

workspaceTest('current machine is absent until its replacement snapshot', async ({ page, rig }) => {
  const { first } = rig;
  const { machines, agents } = first.watches;
  await page.goto(rig.web + '#/machines');
  await connectAndSignIn(page, first.origin);
  await expectWatches(first);
  data(first);
  await expect.poll(() => summary(page)).toMatchObject({ connection: 'live', machine: RunnerState.ONLINE });

  machines.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => summary(page)).toMatchObject({ connection: 'reconnecting' });
  expect((await summary(page)).machine, 'The current machine is absent when the old watch ends.').toBeNull();
  await expect.poll(() => machines.attempts.length).toBe(2);

  const changedLead = { ...lead, name: 'Lead updated during the machine watch gap' };
  agents.attempts[0]!.send({ change: { case: 'saved', value: changedLead } });
  await expect.poll(() => summary(page)).toMatchObject({ lead: changedLead.name });
  expect(await summary(page), 'The open replacement watch still has no current machine before its snapshot.')
    .toMatchObject({ connection: 'reconnecting', machine: null });

  machines.attempts[1]!.send({ change: { case: 'all', value: { runners: [{ ...worker, state: RunnerState.OFFLINE }] } } });
  await expect.poll(() => summary(page)).toMatchObject({ connection: 'live', machine: RunnerState.OFFLINE });
});

workspaceTest('machine slots count unreleased leads', async ({ page, rig }) => {
  const { first } = rig;
  await page.goto(rig.web + '#/machines');
  await connectAndSignIn(page, first.origin);
  await expectWatches(first);
  const held = { ...lead, id: 'failed-held', projectId: 'cleanup', state: AgentState.FAILED,
    failure: { reason: AgentFailureReason.START_TIMED_OUT, beforeStart: true } };
  const extra = (id: string, state: AgentState) => ({ ...lead, id, projectId: 'project-' + id, state });
  data(first, '', { agents: [
    lead, extra('starting', AgentState.STARTING), extra('idle', AgentState.IDLE), held,
    { ...extra('stopped-free', AgentState.STOPPED), holdsFolder: false },
    { ...extra('another-worker', AgentState.WORKING), runnerId: 'unrelated-worker' },
  ] });
  await live(page).waitFor();
  await show(page, '/machines');
  const row = page.getByRole('row').filter({ has: page.getByText(worker.name, exact) });
  await expect(row.getByRole('cell', { name: '4 of 7', ...exact })).toBeVisible();
  const machines = first.watches.machines.attempts.length;

  first.watches.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...held, holdsFolder: false } } });
  await expect(row.getByRole('cell', { name: '3 of 7', ...exact })).toBeVisible();
  expect(first.watches.machines.attempts.length).toBe(machines);
  await row.getByRole('button', { name: 'Show details for ' + worker.name, ...exact }).click();
  const expanded = row.locator('+ tr');
  await expect(expanded.getByText(/\b\d+ worktrees?\b/i)).toHaveCount(0);
  await expect(expanded.getByRole('link', { name: new RegExp(lead.name) })).toBeVisible();
  await expanded.getByRole('link', { name: project.name, ...exact }).click();
  await expect(page).toHaveURL(new RegExp('#/p/' + project.id + '/[^?#]+$'));

  await show(page, '/machines');
  await row.getByRole('button', { name: 'Actions for ' + worker.name, ...exact }).click();
  await page.getByRole('menuitem', { name: 'Remove machine', ...exact }).click();
  const confirm = page.getByRole('dialog', { name: 'Remove ' + worker.name + '?', ...exact });
  const consequence = 'Agents on this machine end when it next reaches the server.';
  await expect(confirm.getByText(consequence)).toHaveCount(1);
  await expect(confirm.getByText(/pair it again to bring it back/i)).toHaveCount(0);
  expect(await confirm.ariaSnapshot()).not.toMatch(/pair it again to bring it back/i);
});

const empty = {
  projects: [], agents: [], repos: [], machines: [], drafts: [], threads: [], pending: [],
  lead: null, machine: null, choices: null, sync: false, leadInitialized: false, ready: false,
  retired: [false, false, false, false],
};
const login = (page: Page) => page.getByRole('button', { name: 'Sign in', ...exact });
const feeds = ['machines', 'repositories', 'projects', 'agents', 'choices'] as const;

async function seeded(page: Page, marker = '') {
  await expect.poll(() => summary(page)).toMatchObject({
    projects: [project.name + marker], lead: lead.name + marker, choices: [choice.id + marker],
    machine: RunnerState.ONLINE, ready: true,
  });
  await page.evaluate(() => {
    window.agentRecordsProbe.seedSessionData();
    window.agentRecordsProbe.rememberScope();
  });
  await expect.poll(() => summary(page)).toMatchObject({
    drafts: ['fixture-draft'], threads: ['fixture-thread'], pending: ['fixture-pending'],
    retired: [true, true, true, true],
  });
}

async function aborted(server: WorkspaceServer, index: number, except?: FeedName) {
  await expect.poll(() => feeds.filter((feed) => feed !== except)
    .every((feed) => server.watches[feed].attempts[index]?.aborted)).toBe(true);
}

workspaceTest.describe('raw record lifetime', () => {
  workspaceTest.use({ observeRawRecords: true });

  workspaceTest('expiry releases the retired binding raw records', async ({ page, rig }) => {
    const { first } = rig;
    await page.goto(rig.web + '#/machines');
    await connectAndSignIn(page, first.origin);
    await expectWatches(first);
    data(first);
    await seeded(page);

    const rawRecords = await page.evaluateHandle(() => window.captureRawRecordSizes?.());
    try {
      expect(await rawRecords.evaluate((sizes) => sizes?.())).toEqual({ projects: 1, agents: 1, choices: 1, machines: 1 });
      first.watches.agents.attempts[0]!.send(Code.Unauthenticated);
      await expect(login(page)).toBeVisible();
      await aborted(first, 0, 'agents');
      await expect.poll(() => summary(page)).toMatchObject({ ...empty, status: 'expired' });
      expect(await rawRecords.evaluate((sizes) => sizes?.()), 'Expiry releases each collection held by the retired binding.')
        .toEqual({ projects: 0, agents: 0, choices: 0, machines: 0 });
    } finally {
      await rawRecords.dispose();
    }
  });
});

workspaceTest.describe('workspace drops old sessions and late collection frames', () => {
  for (const expired of ['projects', 'agents', 'choices'] as const) {
    workspaceTest('current ' + expired + ' expiry closes the session', async ({ page, rig }) => {
      const { first } = rig;
      await page.goto(rig.web + '#/machines');
      await connectAndSignIn(page, first.origin);
      await expectWatches(first);
      data(first);
      await seeded(page);
      first.watches[expired].attempts[0]!.send(Code.Unauthenticated);
      await expect(login(page)).toBeVisible();
      await aborted(first, 0, expired);
      await expect.poll(() => summary(page)).toMatchObject({ ...empty, status: 'expired' });

      await page.getByLabel('Password', exact).fill('browser fixture input');
      await login(page).click();
      await expect.poll(() => Object.values(first.watches).map(({ attempts }) => attempts.length)).toEqual([2, 2, 2, 2, 2]);
      // The new session has the same record identifiers and no initialized snapshots yet.
      await expect.poll(() => summary(page)).toMatchObject({ ...empty, status: 'in' });
    });
  }

  workspaceTest('sign-out and server switch fence delayed snapshots and expiry', async ({ page, rig }) => {
    const { first } = rig;
    const second = await rig.another();
    await page.goto(rig.web + '#/machines');
    await connectAndSignIn(page, first.origin);
    await expectWatches(first);
    data(first);
    await seeded(page);
    await page.evaluate(() => window.lgtm.act.signOut());
    await expect(login(page)).toBeVisible();
    await aborted(first, 0);
    await expect.poll(() => summary(page)).toMatchObject({ ...empty, status: 'out' });

    await page.getByLabel('Password', exact).fill('browser fixture input');
    await login(page).click();
    await expect.poll(() => Object.values(first.watches).map(({ attempts }) => attempts.length)).toEqual([2, 2, 2, 2, 2]);
    data(first, ' from the first site', {}, 1);
    await seeded(page, ' from the first site');
    const { agents, projects } = first.watches;
    projects.attempts[1]!.send(Code.Aborted);
    await expect.poll(() => projects.attempts.length).toBe(3);
    const held = [first.origin + agents.path, first.origin + projects.path];
    await page.evaluate((urls) => {
      for (const url of urls) window.agentRecordsProbe.holdRead(url);
    }, held);
    projects.attempts[2]!.send({ change: { case: 'all', value: { projects: [{ ...project, name: 'Late project marker' }] } } });
    agents.attempts[1]!.send(Code.Unauthenticated);
    await expect.poll(() => page.evaluate((urls) => urls.every((url) => window.agentRecordsProbe.holds.get(url)?.captured), held)).toBe(true);

    // Change the server while the old session is still selected and active.
    await page.evaluate((origin) => window.agentRecordsProbe.connect(origin), second.origin);
    await expect.poll(() => projects.attempts[2]!.aborted).toBe(true);
    await expect.poll(() => (['machines', 'repositories', 'choices'] as const)
      .every((feed) => first.watches[feed].attempts[1]?.aborted)).toBe(true);
    await expect(login(page)).toBeVisible();
    await expect.poll(() => summary(page)).toMatchObject(empty);
    await page.getByLabel('Password', exact).fill('browser fixture input');
    await login(page).click();
    await expectWatches(second);
    data(second, ' from the replacement site');
    await expect.poll(() => summary(page)).toMatchObject({
      ready: true, projects: [project.name + ' from the replacement site'], lead: lead.name + ' from the replacement site',
      retired: [false, false, false, false], drafts: [], threads: [], pending: [],
    });
    await page.evaluate(() => window.agentRecordsProbe.seedSessionData('-replacement'));
    await show(page, '/projects');
    await page.evaluate((urls) => {
      for (const url of urls) window.agentRecordsProbe.holds.get(url)?.release();
    }, held);
    await expect.poll(() => page.evaluate((urls) => urls.every((url) => window.agentRecordsProbe.holds.get(url)?.released), held)).toBe(true);
    await page.clock.runFor(32);
    await expect(page.locator('.main').getByRole('link', { name: project.name + ' from the replacement site', ...exact })).toBeVisible();
    await expect(page).toHaveURL(/#\/projects$/);
    expect(await summary(page)).toMatchObject({
      status: 'in', projects: [project.name + ' from the replacement site'], lead: lead.name + ' from the replacement site',
      drafts: ['fixture-draft-replacement'], threads: ['fixture-thread-replacement'], pending: ['fixture-pending-replacement'],
    });

    await page.evaluate(() => window.agentRecordsProbe.rememberScope());
    await page.evaluate(() => window.agentRecordsProbe.unmount!());
    await aborted(second, 0);
    await expect.poll(() => summary(page)).toMatchObject(empty);
  });
});

workspaceTest('real agents keep the history bell limited to machine requests', async ({ page, rig }) => {
  const { first } = rig;
  const { SCAN_HARNESSES, RESTART } = FailedRunnerRequestKind;
  const scan = { id: 'failed-scan', kind: SCAN_HARNESSES, failedAt: timestampFromMs(time.getTime()) };
  const restart = { id: 'failed-restart', kind: RESTART, failedAt: timestampFromMs(time.getTime()) };
  const unrelated = { id: 'unrelated-request', kind: 99, failedAt: timestampFromMs(time.getTime()) };
  const other = { ...worker, id: 'offline', name: 'Offline worker', state: RunnerState.OFFLINE };
  await page.goto(rig.web + '#/machines');
  await connectAndSignIn(page, first.origin);
  await expectWatches(first);
  data(first, '', {
    clients: [{ ...worker, failedRequests: [scan, restart, unrelated] }, other],
    agents: [{ ...lead, state: AgentState.FAILED, holdsFolder: false, failure: { reason: AgentFailureReason.HISTORY_RESTORED } }],
  });
  await expect.poll(() => summary(page)).toMatchObject({ ready: true, leadFailure: AgentFailureReason.HISTORY_RESTORED });
  await show(page, '/machines');
  const status = (name: string, text: string) => page.getByRole('row').filter({ has: page.getByText(name, exact) })
    .getByRole('cell', { name: text, ...exact });
  await expect(status(worker.name, 'Online')).toBeVisible();
  await expect(status(other.name, 'Offline')).toBeVisible();
  await expect(page.getByText(/Out of sync|This machine's saved history is older than the server's\./i)).toHaveCount(0);
  const bell = page.locator('.topbar button.bell');
  await expect(bell).toHaveAccessibleName('2 · 2 errored requests, No open requests');
  await bell.click();
  const menu = page.getByRole('menu');
  const scanLabel = 'Scan harnesses on ' + worker.name + ' again';
  const restartLabel = 'Restart ' + worker.name + ' again';
  const row = (label: string) => menu.getByRole('menuitem').filter({ has: page.getByText(label, exact) });
  await expect(menu.getByRole('menuitem')).toHaveCount(3);
  await expect(menu.getByRole('menuitem', { name: 'Open Home', ...exact })).toBeVisible();
  await expect(row(restartLabel)).toBeVisible();
  await row(scanLabel).click();
  await expect.poll(() => first.scans).toEqual([worker.id]);
  await expect(bell).toHaveAccessibleName('2 · 2 errored requests, No open requests');

  const attempt = first.watches.machines.attempts[0]!;
  attempt.send({ change: { case: 'saved', value: { ...worker, failedRequests: [restart, unrelated] } } });
  await expect(bell).toHaveAccessibleName('1 · 1 errored request, No open requests');
  await bell.click();
  await expect(row(scanLabel)).toHaveCount(0);
  await expect(row(restartLabel)).toBeVisible();
  await page.clock.setSystemTime(new Date(time.getTime() + 11 * 60_000));
  await page.clock.runFor(60_000);
  await expect(row(restartLabel), 'The browser clock alone cannot expire a watched request.').toBeVisible();
  await expect(bell).toHaveAccessibleName('1 · 1 errored request, No open requests');

  attempt.send({ change: { case: 'saved', value: { ...worker, failedRequests: [unrelated] } } });
  await expect(bell).toHaveAccessibleName('No open requests');
  await expect(row(restartLabel)).toHaveCount(0);
});
