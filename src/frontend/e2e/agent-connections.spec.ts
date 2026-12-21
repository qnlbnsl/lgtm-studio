import { WEB_CONTRACT } from '@lgtm/api/revision';
import { setTimeout as wait } from 'node:timers/promises';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, ThreadItemKind, type AgentSchema, type ThreadItemSchema } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page, type Request } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

// Decision 30 of the stack plan of sprint 5 (issue 1788): one tab with a visible lead holds six watches.
// A browser opens at most six HTTP/1.1 connections to one address, so the lead's writes wait there.
// Over HTTPS with HTTP/2, every call shares one connection, and the writes reach the server at once.

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const machine = { id: 'connections-machine', name: 'Connections machine', state: ClientState.ONLINE, agentLimit: 3 };
const folder = { id: 'connections-folder', clientId: machine.id, resolvedPath: '/fixture/connections' };
const repository = { id: 'connections-repository', name: 'Connections repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'connections-project', name: 'Connections project', goal: 'Keep every watch open and still write.',
  leadAgentId: 'connections-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id,
};
const lead = {
  id: project.leadAgentId, name: 'Connections lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  clientId: machine.id, harness: 'claude', holdsFolder: true, startedAt: timestampFromMs(Date.UTC(2026, 10, 29, 12)),
};
const choice = {
  id: 'connections-claude', clientId: machine.id, harness: lead.harness,
  result: { case: 'description', value: { signedIn: true } } as const,
};
const endResult = '/p/' + project.id + '/end-result';
// A call over HTTP/2 reaches the peer in milliseconds. The bound stays below the two seconds of the plain control.
const reachBound = 1_500;
const queuedFor = 2_000;

const idle = (threadRevision: bigint): Agent => ({ ...lead, state: AgentState.IDLE, threadRevision });
const working = (threadRevision: bigint, activeTurn: bigint): Agent =>
  ({ ...lead, state: AgentState.WORKING, threadRevision, activeTurn });
const user = (value: string, threadRevision: bigint, turn: bigint): Item => ({
  number: turn, turn, threadRevision, kind: ThreadItemKind.USER, content: { case: 'text', value },
});
const watchedGoal = user(project.goal, 1n, 1n);

async function serveConnectionPeer(pageOrigin: string, tls: boolean) {
  const machines = controlledAgentWatch(ClientService.method.watchClients);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const choices = controlledAgentWatch(AgentService.method.watchHarnessChoices);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  const cancel = controlledAgentUnary(AgentService.method.cancelReply);
  const halt = controlledAgentUnary(AgentService.method.stopAgent);
  const server = await serveAgentServer({
    pageOrigin,
    tls,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName],
      }));
      // Unlike the other agent fixtures, the harness choice watch stays open as the website's sixth watch.
      for (const endpoint of [machines, repositories, projects, agents, choices, thread, send, cancel, halt]) {
        endpoint.register(router);
      }
    },
  });
  const watches = { machines, repositories, projects, agents, 'harness choices': choices, 'lead thread': thread };
  return { ...server, ...watches, watches, send, cancel, halt };
}

type Peer = Awaited<ReturnType<typeof serveConnectionPeer>> & { bookmark: string };
const connectionTest = test.extend<{
  rig: { web: string; freshPeer(tls: boolean): Promise<Peer> };
}>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const peers: Peer[] = [];
    const allowed = new Set([web.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    try {
      await use({
        web: web.origin,
        async freshPeer(tls) {
          const peer = {
            ...await serveConnectionPeer(web.origin, tls),
            // The query makes the visit a new document that reads the remembered address.
            bookmark: web.origin + '/?visit=' + (peers.length + 1) + '#' + endResult,
          };
          allowed.add(peer.origin);
          peers.push(peer);
          await page.evaluate((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
          return peer;
        },
      });
    } finally {
      await Promise.all([...peers.map((peer) => peer.stop()), web.stop()]);
    }
  },
});
// The HTTPS peer signs its own certificate, as the stack's local authority is not trusted either.
connectionTest.use({ ignoreHTTPSErrors: true });

const region = (page: Page) => page.getByRole('region', { name: lead.name, ...exact });
const toggle = (page: Page) => page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
const message = (page: Page) => region(page).getByRole('textbox', { name: 'Message', ...exact });
const sendButton = (page: Page) => region(page).getByRole('button', { name: 'Send', ...exact });
const cancelButton = (page: Page) => region(page).getByRole('button', { name: 'Stop this reply', ...exact });
const stopEntry = (page: Page) => region(page).getByRole('menuitem', { name: 'Stop agent', ...exact });
const status = (page: Page, word: string) => region(page).getByText(word, exact);

/** Names each watch that was opened exactly once and is still open at the peer. */
function openWatches(peer: Peer) {
  return Object.entries(peer.watches)
    .filter(([, watch]) => watch.calls.length === 1 && watch.attempts.length === 1 && !watch.attempts[0]!.aborted)
    .map(([name]) => name);
}

const everyWatch = ['machines', 'repositories', 'projects', 'agents', 'harness choices', 'lead thread'];

async function everyWatchOpen(peer: Peer, when: string) {
  expect(openWatches(peer), when + ', every watch of the tab is still its first open attempt.').toEqual(everyWatch);
}

async function openLead(page: Page, peer: Peer) {
  await page.goto(peer.bookmark);
  await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
  await expect.poll(() => [peer.machines, peer.repositories, peer.projects, peer.agents, peer['harness choices']]
    .map(({ attempts }) => attempts.length), { message: 'The tab opened its five workspace watches.' }).toEqual([1, 1, 1, 1, 1]);
  peer['harness choices'].attempts[0]!.send({ change: { case: 'all', value: { choices: [choice] } } });
  peer.machines.attempts[0]!.send({ change: { case: 'all', value: { clients: [machine] } } });
  peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
  peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [idle(2n)] } } });
  await expect(toggle(page)).toBeVisible();
  if (await toggle(page).getAttribute('aria-pressed') === 'false') await toggle(page).click();
  await expect(region(page)).toBeVisible();
  await expect.poll(() => peer['lead thread'].calls.length, { message: 'The visible lead opened its thread watch.' }).toBe(1);
  expect(peer['lead thread'].calls[0]!.body.agentId).toBe(lead.id);
  peer['lead thread'].attempts[0]!.send({
    change: { case: 'all', value: { threadRevision: 2n, items: [watchedGoal] } }, position: { value: 500n },
  });
  await expect(status(page, 'Idle')).toBeVisible();
  await expect.poll(() => openWatches(peer), { message: 'The tab holds all six watches open.' }).toEqual(everyWatch);
}

async function openHeadStop(page: Page) {
  const menu = region(page).locator('button[aria-haspopup="menu"]');
  await expect(menu.first(), 'The real lead has a head menu.').toBeVisible();
  for (const trigger of await menu.all()) {
    await trigger.click();
    if (await stopEntry(page).isVisible()) return;
    await page.keyboard.press('Escape');
  }
  await expect(stopEntry(page), 'The lead head menu offers Stop agent.').toBeVisible();
}

/**
 * Follows the calls of one procedure that the page itself sent, without the preflight.
 * Chromium fails a request that still waits for a connection when this computer's network changes,
 * for example when a container starts. Such a request is counted as dropped, and any other failure is kept.
 */
function pageCalls(page: Page, procedure: string) {
  let sent = 0;
  let dropped = 0;
  const failures: string[] = [];
  const ours = (request: Request) => request.method() === 'POST' && new URL(request.url()).pathname === procedure;
  page.on('request', (request) => { if (ours(request)) sent++; });
  page.on('requestfailed', (request) => {
    if (!ours(request)) return;
    const reason = request.failure()?.errorText ?? 'unknown';
    if (reason === 'net::ERR_NETWORK_CHANGED') dropped++;
    else failures.push(reason);
  });
  return { sent: () => sent, dropped: () => dropped, failures };
}

const reached = { timeout: reachBound, intervals: [50] };

/**
 * Counts the page's requests, preflights included, that Chromium failed because this computer's network changed.
 * Playwright does not report a failed preflight, so the count reads Chromium's own network events.
 */
async function networkChanges(page: Page) {
  let changes = 0;
  const session = await page.context().newCDPSession(page);
  session.on('Network.loadingFailed', ({ errorText }) => { if (errorText === 'net::ERR_NETWORK_CHANGED') changes++; });
  await session.send('Network.enable');
  return () => changes;
}

/** True when a watch ended or was opened again, so the tab no longer holds its first six attempts. */
function watchesDisturbed(peer: Peer) {
  return Object.values(peer.watches).some((watch) => watch.calls.length > 1 || watch.attempts.some(({ aborted }) => aborted));
}

/** One clean attempt of the HTTPS case: a fresh document and a fresh peer. */
async function writeOverHttp2(page: Page, peer: Peer) {
  expect(new URL(peer.origin).protocol).toBe('https:');
  await openLead(page, peer);

  await test.step('Send', async () => {
    const text = 'Reach the server beside six open watches.';
    await message(page).fill(text);
    await sendButton(page).click();
    await expect.poll(() => peer.send.calls.length, { ...reached, message: 'Send reached the peer within the bound.' }).toBe(1);
    await everyWatchOpen(peer, 'When Send reached the peer');
    const sent = peer.send.calls[0]!;
    expect(sent.body.agentId).toBe(lead.id);
    expect(sent.body.text).toBe(text);
    expect(sent.commitReply({ turn: 4n })).toBe(true);
    peer['lead thread'].attempts[0]!.send({ change: { case: 'saved', value: user(text, 3n, 4n) }, position: { value: 503n } });
    peer.agents.attempts[0]!.send({ change: { case: 'saved', value: working(3n, 4n) } });
    await expect(cancelButton(page)).toBeEnabled();
  });

  await test.step('Stop this reply', async () => {
    await cancelButton(page).click();
    await expect.poll(() => peer.cancel.calls.length, { ...reached, message: 'Stop this reply reached the peer within the bound.' }).toBe(1);
    await everyWatchOpen(peer, 'When Stop this reply reached the peer');
    const cancel = peer.cancel.calls[0]!;
    expect(cancel.body.agentId).toBe(lead.id);
    expect(cancel.body.turn).toBe(4n);
    expect(cancel.commitReply({})).toBe(true);
  });

  await test.step('Stop agent', async () => {
    await openHeadStop(page);
    await expect(stopEntry(page)).toBeEnabled();
    await stopEntry(page).click();
    await expect.poll(() => peer.halt.calls.length, { ...reached, message: 'Stop agent reached the peer within the bound.' }).toBe(1);
    await everyWatchOpen(peer, 'When Stop agent reached the peer');
    const halt = peer.halt.calls[0]!;
    expect(halt.body.agentId).toBe(lead.id);
    expect(halt.commitReply({})).toBe(true);
  });

  expect([...new Set(peer.versions)], 'Every call of the tab reached the HTTPS peer over HTTP/2.').toEqual(['2.0']);
}

// The one reason line of a control that a busy host could not observe.
const unobservable = 'Network changed in every attempt: the network of this computer changed in all five attempts, so the plain control could not be observed.';

/**
 * Runs one case from a clean page and a fresh peer, at most five times.
 * A change of this computer's network, for example a container that starts, makes Chromium fail the requests
 * that wait for a connection and end the tab's HTTP/2 connection, so the watches reconnect and the lead's head menu
 * is withdrawn. Only an attempt with such evidence starts again: a request failed with exactly
 * net::ERR_NETWORK_CHANGED, or a watch is no longer its first open attempt. Every other failure fails the case,
 * and a passing attempt proves the whole claim by itself.
 * After five disturbed attempts the gate fails. A control may instead end as skipped, with the line `unobservable`,
 * when a request failed with exactly net::ERR_NETWORK_CHANGED in every one of its five attempts.
 * The final gate record needs the control to have passed on a quiet host.
 */
async function cleanAttempts(page: Page, rig: { web: string; freshPeer(tls: boolean): Promise<Peer> }, tls: boolean,
  run: (peer: Peer) => Promise<void>, { skipWhenUnobservable = false } = {}) {
  const changes = await networkChanges(page);
  let everyAttemptChanged = true;
  for (let attempt = 1; ; attempt++) {
    // A page of the website's origin that does not run the website, so no earlier document reconnects
    // to the previous peer and remembers its address over the fresh one.
    await page.goto(rig.web + '/no-website');
    const peer = await rig.freshPeer(tls);
    const before = changes();
    try {
      await run(peer);
      test.info().annotations.push({ type: 'attempts', description: String(attempt) });
      return;
    } catch (error) {
      const evidence = [
        changes() > before && (changes() - before) + ' requests failed with net::ERR_NETWORK_CHANGED',
        watchesDisturbed(peer) && 'a watch is no longer its first open attempt',
      ].filter(Boolean).join(' and ');
      const first = (error instanceof Error ? error.message : String(error)).split('\n')[0];
      test.info().annotations.push({ type: 'attempt ' + attempt, description: (evidence || 'no network change') + ': ' + first });
      if (!evidence) throw error;
      if (changes() === before) everyAttemptChanged = false;
      if (attempt < 5) continue;
      // Only a control may end unobserved, and only when every attempt saw a request fail with net::ERR_NETWORK_CHANGED.
      test.skip(skipWhenUnobservable && everyAttemptChanged, unobservable);
      throw error;
    }
  }
}

connectionTest('over HTTPS with HTTP/2 Send, Stop this reply and Stop agent reach the peer while every watch is open', async ({ page, rig }) => {
  test.setTimeout(150_000);
  await cleanAttempts(page, rig, true, (peer) => writeOverHttp2(page, peer));
});

connectionTest('over the plain peer Send waits behind six open watches until one ends', async ({ page, rig }) => {
  test.setTimeout(150_000);
  await cleanAttempts(page, rig, false, async (peer) => {
    expect(new URL(peer.origin).protocol).toBe('http:');
    await openLead(page, peer);
    const sends = pageCalls(page, '/' + AgentService.typeName + '/' + AgentService.method.sendMessage.name);

    const text = 'Wait behind six open watches.';
    await message(page).fill(text);
    await sendButton(page).click();
    await expect.poll(sends.sent, { message: 'The page sent Send.' }).toBe(1);
    // The browser's connection queue has no clock that a test controls, so the control waits in real time.
    await wait(queuedFor);
    expect(peer.send.calls.length, 'Send is not at the plain peer after two seconds.').toBe(0);
    await everyWatchOpen(peer, 'While Send waits');
    expect(sends.failures, 'Send failed only by a change of this computer\'s network.').toEqual([]);
    // A dropped Send never had a connection either, but it can no longer show the arrival.
    expect(sends.dropped(), 'No network change dropped the waiting Send.').toBe(0);

    peer['harness choices'].attempts[0]!.send('end');
    await expect.poll(() => peer.send.calls.length, { message: 'Send arrives once one watch ended.' }).toBe(1);
    expect(peer.send.calls[0]!.body.text).toBe(text);
    expect([...new Set(peer.versions)], 'Every call of the tab reached the plain peer over HTTP/1.1.').toEqual(['1.1']);
  }, { skipWhenUnobservable: true });
});
