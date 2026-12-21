import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  AgentFailureReason, AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind,
  type AgentSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Locator, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveRepositoryRemount } from './support/repository-remount';
import { serveWebsite, test } from './support/repository-server';

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const machine = { id: 'view-machine', name: 'View machine', state: ClientState.ONLINE, agentLimit: 3 };
const folder = { id: 'view-folder', clientId: machine.id, resolvedPath: '/fixture/views' };
const repository = { id: 'view-repository', name: 'View repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'view-project', name: 'View project', goal: 'Review the route and preserve this goal.',
  leadAgentId: 'view-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id,
};
const lead = {
  id: project.leadAgentId, name: 'View lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  clientId: machine.id, harness: 'claude', holdsFolder: true,
  startedAt: timestampFromMs(Date.UTC(2026, 10, 28, 12)),
};
const projectRoot = '/p/' + project.id;
const endResult = projectRoot + '/end-result';
const repoRoot = '/r/' + repository.id;
const bottomTurn = 9_007_199_254_740_993n;
const unavailableBody = 'The service does not send this to the website yet.';
const unavailableAction = 'This is not connected to the service yet. Nothing was changed.';
const missingPage = 'This page does not exist';
const choice = {
  id: 'view-claude', clientId: machine.id, harness: lead.harness,
  result: { case: 'description', value: { signedIn: true } } as const,
};

const idle = (threadRevision: bigint): Agent => ({ ...lead, state: AgentState.IDLE, threadRevision });
const working = (threadRevision: bigint, activeTurn = 1n): Agent =>
  ({ ...lead, state: AgentState.WORKING, threadRevision, activeTurn });
const answer = (value: string, threadRevision: bigint, turn = 1n): Item => ({
  number: turn + 1n, turn, threadRevision, kind: ThreadItemKind.AGENT, content: { case: 'text', value },
});
const user = (value: string, threadRevision: bigint, turn = 1n): Item => ({
  number: turn, turn, threadRevision, kind: ThreadItemKind.USER, content: { case: 'text', value },
});
const watchedGoal = user(project.goal, 1n);
const immediateAnswer = 'The lead answered immediately.';
const firstThread = [watchedGoal, answer(immediateAnswer, 2n)];

async function serveViewPeer(pageOrigin: string, keepChoices: boolean) {
  const clients = controlledAgentWatch(ClientService.method.watchClients);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  const cancel = controlledAgentUnary(AgentService.method.cancelReply);
  const stop = controlledAgentUnary(AgentService.method.stopAgent);
  const remove = controlledAgentUnary(ClientService.method.removeClient);
  let choicesClosed = 0;
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const endpoint of [clients, repositories, projects, agents, thread, send, cancel, stop, remove]) {
        endpoint.register(router);
      }
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_request, { signal }) {
        yield { change: { case: 'all', value: { choices: [choice] } } };
        if (keepChoices && !signal.aborted) {
          // The routes case needs a usable choice for the repository form. Its writes happen off the lead.
          await new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));
        }
        // The action cases keep one connection free for writes beside the thread.
        choicesClosed++;
      });
    },
  });
  return {
    origin: server.origin, close: server.stop, clients, repositories, projects, agents, thread, send, cancel, stop, remove,
    choicesClosed: () => choicesClosed,
  };
}

type Peer = Awaited<ReturnType<typeof serveViewPeer>> & { bookmark: string };
const viewTest = test.extend<{
  rig: {
    web: string;
    freshPeer(keepChoices?: boolean): Promise<Peer>;
    calls: string[];
  };
}>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const peers: Peer[] = [];
    const allowed = new Set([web.origin]);
    const calls: string[] = [];
    page.on('request', (request) => {
      const url = new URL(request.url());
      if (request.method() !== 'OPTIONS' && url.pathname.startsWith('/lgtm.v1.')) {
        calls.push(url.pathname);
      }
    });
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    try {
      await use({
        web: web.origin,
        calls,
        async freshPeer(keepChoices = false) {
          const peer = {
            ...await serveViewPeer(web.origin, keepChoices),
            bookmark: web.origin + '/?visit=' + (peers.length + 1) + '#' + endResult,
          };
          allowed.add(peer.origin);
          peers.push(peer);
          await page.evaluate((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
          return peer;
        },
      });
    } finally {
      await Promise.all([...peers.map((peer) => peer.close()), web.stop()]);
    }
  },
});

const region = (page: Page) => page.getByRole('region', { name: lead.name, ...exact });
const toggle = (page: Page) => page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
const message = (page: Page) => region(page).getByRole('textbox', { name: 'Message', ...exact });
const sendButton = (page: Page) => region(page).getByRole('button', { name: 'Send', ...exact });
const cancelButton = (page: Page) => region(page).getByRole('button', { name: 'Stop this reply', ...exact });
// The lead's state word in the column's head; the working mark of the thread (web-one-thread unit 3) repeats the word.
const status = (page: Page, word: string) => region(page).getByText(word, exact).and(page.locator(':not(.mc-working > span)'));
const stopEntry = (page: Page) => region(page).getByRole('menuitem', { name: 'Stop agent', ...exact });

async function navigate(page: Page, path: string) {
  await page.evaluate(async (path) => {
    if (location.hash === '#' + path) return;
    const changed = new Promise<void>((done) => addEventListener('hashchange', () => done(), { once: true }));
    location.hash = path;
    await changed;
    await new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done())));
  }, path);
}

async function address(page: Page, path: string) {
  await expect.poll(() => new URL(page.url()).hash).toBe('#' + path);
}

async function waitForCollections(peer: Peer) {
  await expect.poll(() => [peer.clients, peer.repositories, peer.projects, peer.agents].map(({ attempts }) => attempts.length),
    { message: 'The returning browser opened the four workspace watches.' }).toEqual([1, 1, 1, 1]);
}

async function seed(peer: Peer, agent: Agent, index = 0) {
  await expect.poll(() => peer.choicesClosed()).toBeGreaterThan(index);
  peer.clients.attempts[index]!.send({ change: { case: 'all', value: { clients: [machine] } } });
  peer.repositories.attempts[index]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  peer.projects.attempts[index]!.send({ change: { case: 'all', value: { projects: [project] } } });
  saveAgent(peer, agent, index, true);
}

function saveAgent(peer: Peer, agent: Agent, index = 0, snapshot = false) {
  peer.agents.attempts[index]!.send(snapshot
    ? { change: { case: 'all', value: { agents: [agent] } } }
    : { change: { case: 'saved', value: agent } });
}

async function showLead(page: Page) {
  await expect(toggle(page)).toBeVisible();
  if (await toggle(page).getAttribute('aria-pressed') === 'false') await toggle(page).click();
  await expect(region(page)).toBeVisible();
}

async function showView(page: Page) {
  // From sprint 7 an agent's conversation page is the agent's own page and has no lead toggle.
  if ((page.viewportSize()?.width ?? 0) < 1100 && await toggle(page).count() > 0 &&
    await toggle(page).getAttribute('aria-pressed') === 'true') {
    await toggle(page).click();
  }
}

async function threadAttempt(peer: Peer, index: number) {
  await expect.poll(() => peer.thread.calls.length, { message: 'Exactly one watch opens for the shown lead.' }).toBe(index + 1);
  expect(peer.thread.calls[index]!.body.agentId).toBe(lead.id);
  return peer.thread.attempts[index]!;
}

async function threadSnapshot(peer: Peer, index: number, threadRevision: bigint, items: Item[]) {
  const attempt = await threadAttempt(peer, index);
  attempt.send({ change: { case: 'all', value: { threadRevision, items } }, position: { value: 500n } });
}

function threadChange(peer: Peer, index: number, item: Item, order: bigint) {
  peer.thread.attempts[index]!.send({ change: { case: 'saved', value: item }, position: { value: order } });
}

async function controlsClosed(page: Page) {
  await expect(region(page).locator('button:enabled').and(sendButton(page).or(cancelButton(page)))).toHaveCount(0);
}

async function noInstruction(scope: Locator, legacy: RegExp) {
  await expect(scope.getByText(legacy)).toHaveCount(0);
  expect(await scope.ariaSnapshot()).not.toMatch(legacy);
}

async function expectGoal(page: Page) {
  await showView(page);
  const result = page.getByRole('complementary', { name: 'End result', ...exact });
  await expect(result.getByRole('heading', { name: 'Goal', ...exact })).toBeVisible();
  await expect(result.getByText(project.goal, exact)).toBeVisible();
  await expect(result.getByText('Not written', exact)).toBeVisible();
  await expect(result.getByText('No statements', exact)).toBeVisible();
}

async function noSampleActions(page: Page) {
  const body = page.locator('.view-body');
  await expect(body).toBeVisible();
  const names = { name: /^(Set up|Stop tracking|New sprint|New task|Approve assignment|Add screen|Push|Commit|Run checks|Start .*)$/i };
  await expect(body.getByRole('button', names).or(body.getByRole('link', names))).toHaveCount(0);
}

async function noRpcYet(page: Page, peer: Peer, count: () => number, expected: number) {
  // Give DOM event handlers and their queued work a turn, then verify that the peer is reachable.
  const healthy = await page.evaluate(async (origin) => {
    await new Promise<void>((done) => requestAnimationFrame(() => done()));
    return (await fetch(origin + '/lgtm.v1.SessionService/GetServer', {
      method: 'POST', headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' }, body: '{}',
    })).ok;
  }, peer.origin);
  expect(healthy).toBe(true);
  expect(count()).toBe(expected);
}

async function sampleControls(page: Page, web: string, calls: string[]) {
  const before = calls.length;
  await page.goto(web + '/?sample=1#/home');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toBeVisible();
  await navigate(page, '/p/console');
  await expect(page.getByRole('navigation', { name: 'Where you are', ...exact }).getByText('Agent console', exact)).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Project views', ...exact })).toBeVisible();
  expect(calls.length, 'The in-page sample opens no network lead watch or action.').toBe(before);

  const embedded = await serveRepositoryRemount();
  try {
    await page.unroute('**/*');
    await page.route('**/*', (route) => new URL(route.request().url()).origin === embedded.origin ? route.continue() : route.abort());
    await page.goto(embedded.origin + '/#/home');
    await expect.poll(() => page.evaluate(() => typeof window.repositoryRemount?.mountLegacy)).toBe('function');
    await page.evaluate(() => window.repositoryRemount.mountLegacy());
    await expect(page.getByRole('navigation', { name: 'Where you are', ...exact }).getByText('Home', exact)).toBeVisible();
    expect(await page.evaluate(() => window.lgtm.store.state.projects.length),
      'The embedded connection owns its project snapshot.').toBe(0);
    expect(calls.length, 'The embedded engine opens no standalone lead watch or action.').toBe(before);
  } finally {
    await embedded.stop();
  }
}

viewTest('real routes join and mount one visible lead', async ({ page, rig }) => {
  test.setTimeout(90_000);
  // Visit the real bookmark in a fresh document after setting the ordinary remembered address.
  await page.goto(rig.web);
  const peer = await rig.freshPeer(true);
  await page.goto(peer.bookmark);
  await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
  await waitForCollections(peer);

  await test.step('Wait for a reciprocal join before opening the bookmarked project', async () => {
    peer.clients.attempts[0]!.send({ change: { case: 'all', value: { clients: [machine] } } });
    peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
    peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
    await expect.poll(() => page.evaluate(() => window.lgtm.store.state.repos.length)).toBe(1);
    await expect(page.locator('main[aria-busy="true"]')).toBeVisible();
    await address(page, endResult);
    expect(peer.thread.calls.length).toBe(0);
    saveAgent(peer, { ...idle(2n), projectId: 'a-different-project' }, 0, true);
    await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
    await expect(region(page)).toHaveCount(0);
    expect(peer.thread.calls.length).toBe(0);
    saveAgent(peer, idle(2n));
  });

  await test.step('Mount and unmount the visible lead through the existing toggle', async () => {
    await showLead(page);
    await threadSnapshot(peer, 0, 2n, firstThread);
    await expect(region(page).getByText(project.goal, exact)).toBeVisible();
    await expect(region(page).getByText(immediateAnswer, exact)).toBeVisible();
    await expect(status(page, 'Idle')).toBeVisible();
    if ((page.viewportSize()?.width ?? 0) < 1100) {
      await expect(page.getByRole('complementary', { name: 'End result', ...exact })).toBeHidden();
    }
    await toggle(page).click();
    await expect(region(page)).toHaveCount(0);
    await expect.poll(() => peer.thread.attempts[0]!.aborted, {
      message: 'Hiding the lead closes its thread stream.',
    }).toBe(true);
    await noRpcYet(page, peer, () => peer.thread.calls.length, 1);
    await expectGoal(page);
    await showLead(page);
    await threadSnapshot(peer, 1, 2n, firstThread);
    await expect(region(page).getByText(project.goal, exact)).toBeVisible();
    await expect(region(page).getByText(immediateAnswer, exact)).toHaveCount(1);
  });

  await test.step('Use the real project bodies and keep the existing navigation', async () => {
    await navigate(page, projectRoot);
    await expectGoal(page);
    // The project root may resolve to its real End result address.
    expect([projectRoot, endResult]).toContain(new URL(page.url()).hash.slice(1));
    const tabs = page.getByRole('navigation', { name: 'Project views', ...exact });
    for (const name of [/^End result$/, /^Questions$/, /^Status/, /^Actions$/, /^Design$/, /^Files$/, /^Git$/, /^Settings$/]) {
      await expect(tabs.getByRole('link', { name })).toBeVisible();
    }
    await expect(tabs.getByRole('img', { name: /model assignment waits for your approval/i })).toHaveCount(0);
    await navigate(page, projectRoot + '/questions');
    await showView(page);
    await expect(page.getByText('No questions', exact)).toBeVisible();

    const inventory = [
      'status', 'status/overview', 'status/review', 'status/messages', 'actions',
      'design', 'design/screens', 'design/file', 'design/browser', 'design/architecture',
      'files', 'git', 'settings', 'settings/general', 'settings/agents', 'settings/workflow', 'settings/previews',
      'board', 'sprint/fixture-sprint', 'task/fixture-task', 'team/fixture-team', 'agents',
      'conversation', 'conversation/' + lead.id, 'chat', 'message-board', 'terminal',
    ];
    for (const suffix of inventory) {
      const path = projectRoot + '/' + suffix;
      await test.step(path, async () => {
        await navigate(page, path);
        await showView(page);
        if (suffix === 'files') await expect(page.getByText(unavailableBody, exact)).toBeVisible();
        await noSampleActions(page);
        // A bookmarked Chat address resolves to the canonical conversation (final gaps design, rule 2).
        await address(page, suffix === 'chat' ? projectRoot + '/conversation' : path);
      });
    }
    await expect(toggle(page)).toBeVisible();

    await navigate(page, projectRoot + '/unknown-view');
    await showView(page);
    await expect(page.getByText(missingPage, exact)).toBeVisible();
    await navigate(page, '/p/unknown-project/end-result');
    await expect(page.getByText('This project does not exist', exact)).toBeVisible();
    await expect(region(page)).toHaveCount(0);
  });

  await test.step('Keep checkout facts and the tree link in the real repository', async () => {
    await navigate(page, repoRoot + '/center');
    const body = page.locator('.view-body');
    await expect(body.getByText(folder.resolvedPath, exact)).toBeVisible();
    await expect(body.getByText('No projects', exact)).toHaveCount(0);
    const projects = body.getByRole('region', { name: 'Projects', ...exact });
    await expect(projects.locator('ul.cc-rows').getByRole('link', { name: project.name, ...exact }),
      'The joined repository lists its project in the Projects widget.').toBeVisible();
    const newProject = body.getByRole('button', { name: 'New project', ...exact });
    await newProject.click();
    const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
    const create = dialog.getByRole('button', { name: 'Create project', ...exact });
    await expect(create).toBeDisabled();
    await noInstruction(dialog, /enter a goal|write a goal|describe what you want to build/i);
    await dialog.getByLabel('Goal', exact).fill('A valid goal for this fixture.');
    await dialog.getByLabel('Repository', exact).selectOption({ label: 'New repository…' });
    await expect(dialog.getByLabel('New repository name', exact)).toBeVisible();
    await expect(create).toBeDisabled();
    await noInstruction(dialog, /enter (?:a|the) (?:new )?repository name|name the new repository/i);
    await dialog.getByRole('button', { name: 'Close', ...exact }).click();

    const openNav = page.getByRole('button', { name: 'Open navigation', ...exact });
    if (await openNav.isVisible()) await openNav.click();
    const tree = page.getByRole('complementary', { name: 'Navigation', ...exact });
    const expand = tree.getByRole('button', { name: 'Expand ' + repository.name, ...exact });
    if (await expand.isVisible()) await expand.click();
    await tree.getByRole('link', { name: project.name, ...exact }).click();
    await expectGoal(page);
    for (const suffix of ['board', 'design', 'design/screens', 'design/file', 'design/browser', 'design/architecture', 'files', 'git', 'terminal']) {
      await navigate(page, repoRoot + '/' + suffix);
      await noSampleActions(page);
      await address(page, repoRoot + '/' + suffix);
    }
    await navigate(page, repoRoot + '/center');
    await page.keyboard.press('Control+`');
    await expect(page.getByText('The terminal is not connected yet', exact)).toBeVisible();
    await page.keyboard.press('Control+`');
  });

  await test.step('Remove the machine and reopen the retained project and thread', async () => {
    saveAgent(peer, working(3n, 4n));
    await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.agents.find((agent) => agent.id === id)?.state, lead.id)).toBe('working');
    await navigate(page, '/machines');
    const actions = page.getByRole('button', { name: 'Actions for ' + machine.name, ...exact });
    await actions.click();
    await page.getByRole('menuitem', { name: 'Add repository', ...exact }).click();
    const attach = page.getByRole('dialog', { name: 'Add repository', ...exact });
    await expect(attach).toBeVisible();
    await noInstruction(attach, /enter (?:a|the) (?:folder |absolute )?path|type (?:a|the) (?:folder )?path|give the folder of a git repository/i);
    await attach.getByRole('button', { name: 'Cancel', ...exact }).click();
    await actions.click();
    await page.getByRole('menuitem', { name: 'Remove machine', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'Remove ' + machine.name + '?', ...exact });
    await expect(dialog.getByText('Agents on this machine end when it next reaches the server.')).toBeVisible();
    await noInstruction(dialog, /pair it again to bring it back/i);
    await dialog.getByRole('button', { name: 'Remove machine', ...exact }).click();
    await expect.poll(() => peer.remove.calls.length).toBe(1);
    expect(peer.remove.calls[0]!.body.id).toBe(machine.id);
    expect(peer.remove.calls[0]!.reply({})).toBe(true);
    peer.clients.attempts[0]!.send({ change: { case: 'removedId', value: machine.id } });
    peer.repositories.attempts[0]!.send(Code.Aborted);
    peer.agents.attempts[0]!.send(Code.Aborted);
    await expect.poll(() => [peer.repositories.attempts.length, peer.agents.attempts.length]).toEqual([2, 2]);
    peer.repositories.attempts[1]!.send({ change: { case: 'all', value: { repositories: [{ ...repository, folders: [] }] } } });
    saveAgent(peer, {
      ...lead, state: AgentState.FAILED, holdsFolder: false, threadRevision: 4n,
      failure: { reason: AgentFailureReason.MACHINE_REMOVED, beforeStart: false },
    }, 1, true);
    await expect(actions).toHaveCount(0);
    await navigate(page, repoRoot + '/center');
    await expect(page.getByText(folder.resolvedPath, exact)).toHaveCount(0);
    await expect(page.getByText(unavailableBody, exact)).toBeVisible();
    await noSampleActions(page);

    const nextThread = peer.thread.calls.length;
    await navigate(page, endResult);
    await showLead(page);
    await threadSnapshot(peer, nextThread, 4n, firstThread);
    await expect(region(page).getByText(immediateAnswer, exact)).toHaveCount(1);
    await expect(region(page).getByText('The machine was removed.', exact)).toBeVisible();
    await address(page, endResult);
  });

  await test.step('Show declarative connection status, then return to Login on expiry', async () => {
    peer.agents.attempts[1]!.send(Code.Aborted);
    const connection = page.getByRole('button', { name: /^Connection: Reconnecting$/i });
    await connection.click();
    await noInstruction(page.getByRole('menu'), /you can read, and changes wait|reconnect now|the watch fell behind and must be reopened/i);
    await page.keyboard.press('Escape');

    peer.clients.attempts[0]!.send(Code.Unauthenticated);
    const main = page.getByRole('main');
    const signIn = main.getByRole('button', { name: 'Sign in', ...exact });
    await expect(signIn).toBeVisible();
    await expect(main.getByLabel('Password', exact)).toBeVisible();
    await expect(signIn).toBeDisabled();
    await noInstruction(main, /sign in again|sign in to continue|sign in to the (?:server|service)|enter the password|the one password set on the service/i);
    await expect(region(page)).toHaveCount(0);
    await expect.poll(() => peer.thread.attempts.every(({ aborted }) => aborted)).toBe(true);
  });

  await test.step('Use the same application in the sample and embedded engine', async () => {
    await page.evaluate(() => localStorage.removeItem('lgtm:server'));
    await sampleControls(page, rig.web, rig.calls);
  });
});

// Watch the rendered column at each DOM delivery. Separate assertions after the fact can miss an early Idle.
interface ColumnFrame { idle: boolean; working: boolean; answer: boolean; replacement: boolean; exactAction: boolean }
declare global {
  interface Window {
    leadViewFrames: { frames: ColumnFrame[]; stop(): void };
  }
}

async function recordColumn(page: Page, ending: string, restored: string) {
  await page.evaluate(({ leadName, ending, restored }) => {
    window.leadViewFrames?.stop();
    const frames: ColumnFrame[] = [];
    const read = () => {
      const column = Array.from(document.querySelectorAll('[aria-label]'))
        .find((element) => element.getAttribute('aria-label') === leadName && element.getClientRects().length);
      if (!column) return;
      const words = new Set(Array.from(column.querySelectorAll<HTMLElement>('*'))
        .filter((node) => node.getClientRects().length && node.children.length === 0)
        .map((node) => node.textContent?.trim()));
      const exactAction = Array.from(column.querySelectorAll('button:not([disabled]):not([aria-disabled="true"])'))
        .some((button) => ['Send', 'Stop this reply'].includes(button.getAttribute('aria-label') ?? button.textContent?.trim() ?? ''));
      frames.push({ idle: words.has('Idle'), working: words.has('Working'), answer: words.has(ending),
        replacement: words.has(restored), exactAction });
    };
    const watch = new MutationObserver(read);
    watch.observe(document.body, { childList: true, attributes: true, characterData: true, subtree: true });
    read();
    window.leadViewFrames = { frames, stop: () => watch.disconnect() };
  }, { leadName: lead.name, ending, restored });
}

async function openProject(page: Page, peer: Peer, agent: Agent) {
  // The peer address is already remembered. A reload starts a new browser document at the exact bookmark.
  await page.goto(peer.bookmark);
  await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
  await waitForCollections(peer);
  await seed(peer, agent);
  await showLead(page);
}

viewTest('Finding 2 shows the session expiry reason as a Login status', async ({ page, rig }) => {
  await page.goto(rig.web);
  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));

  peer.clients.attempts[0]!.send(Code.Unauthenticated);
  const main = page.getByRole('main');
  await expect(main.getByRole('button', { name: 'Sign in', ...exact })).toBeVisible();
  await noInstruction(main, /sign in again/i);
  const expiry = main.getByRole('status').filter({ hasText: /^You were signed out because the session expired\.$/ });
  await expect(expiry, 'Login shows the session expiry reason as a status after a protected watch expires.').toBeVisible();
});

viewTest('Sign in is enabled only while the password field has text', async ({ page, rig }) => {
  await page.goto(rig.web);
  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  peer.clients.attempts[0]!.send(Code.Unauthenticated);

  const main = page.getByRole('main');
  const password = main.getByLabel('Password', exact);
  const signIn = main.getByRole('button', { name: 'Sign in', ...exact });
  await expect(password).toHaveValue('');
  await expect.soft(signIn).toBeDisabled();
  await password.fill('browser fixture input');
  await expect(signIn).toBeEnabled();
  await password.clear();
  await expect(signIn).toBeDisabled();
});

viewTest('the real repository Projects widget links only to its own End results', async ({ page, rig }) => {
  await page.goto(rig.web);
  const peer = await rig.freshPeer();
  const other = { ...repository, id: 'other-repository', name: 'Other repository',
    folders: [{ ...folder, id: 'other-folder', resolvedPath: '/fixture/other' }] };
  const empty = { ...repository, id: 'empty-repository', name: 'Empty repository',
    folders: [{ ...folder, id: 'empty-folder', resolvedPath: '/fixture/empty' }] };
  const another = { ...project, id: 'another-project', name: 'Another project', leadAgentId: 'another-lead',
    goal: 'Read the second result for this repository.' };
  const elsewhere = { ...project, id: 'other-project', name: 'Other project', leadAgentId: 'other-lead',
    repositoryId: other.id, folderId: other.folders[0]!.id, goal: 'Read the result for the other repository.' };
  const records = [project, another, elsewhere];
  const agents = records.map((entry) => ({ ...idle(2n), id: entry.leadAgentId, projectId: entry.id }));

  await page.goto(peer.bookmark);
  await waitForCollections(peer);
  peer.clients.attempts[0]!.send({ change: { case: 'all', value: { clients: [machine] } } });
  peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository, other, empty] } } });
  peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: records } } });
  peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents } } });
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.projects.length)).toBe(3);

  const widget = page.locator('.view-body').getByRole('region', { name: 'Projects', ...exact });
  const list = widget.locator('ul.cc-rows');
  await navigate(page, repoRoot + '/center');
  await expect(list.getByRole('listitem')).toHaveCount(2);
  await expect(list.getByRole('link')).toHaveCount(2);
  await expect(widget.locator('header').getByText('2', exact)).toBeVisible();
  await expect(widget.getByText(unavailableBody, exact)).toHaveCount(0);
  for (const entry of [project, another]) {
    const link = list.getByRole('link', { name: entry.name, ...exact });
    const path = '/p/' + entry.id + '/end-result';
    await expect(link).toHaveAttribute('href', '#' + path);
    await link.click();
    await address(page, path);
    // The link opens the End result itself, also on a phone where the project's first view is the
    // conversation, and the lead's conversation stays one press away (issue 1849).
    const result = page.getByRole('complementary', { name: 'End result', ...exact });
    await expect(result.getByText(entry.goal, exact)).toBeVisible();
    await expect(toggle(page)).toBeVisible();
    await navigate(page, repoRoot + '/center');
  }

  await navigate(page, '/r/' + other.id + '/center');
  await expect(list.getByRole('listitem')).toHaveCount(1);
  await expect(list.getByRole('link')).toHaveCount(1);
  await expect(list.getByRole('link', { name: elsewhere.name, ...exact }))
    .toHaveAttribute('href', '#/p/' + elsewhere.id + '/end-result');
  await expect(widget.locator('header').getByText('1', exact)).toBeVisible();

  await navigate(page, '/r/' + empty.id + '/center');
  await expect(widget.getByText('No projects', exact)).toBeVisible();
  await expect(widget.getByRole('list')).toHaveCount(0);
});

async function openSample(page: Page, web: string) {
  await page.goto(web + '/?sample=1#/home');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toBeVisible();
}

viewTest('Finding 3 keeps Mock controls in the sample workspace only', async ({ page, rig }) => {
  const openNav = page.getByRole('button', { name: 'Open navigation', ...exact });
  const navigation = page.getByRole('complementary', { name: 'Navigation', ...exact });
  const mockControls = { name: 'Mock controls', ...exact };

  await openSample(page, rig.web);
  if (await openNav.isVisible()) await openNav.click();
  await navigation.getByRole('button', mockControls).click();
  await expect(navigation.getByRole('menu').getByRole('menuitemradio', { name: 'Connection: offline', ...exact })).toBeVisible();

  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  if (await openNav.isVisible()) await openNav.click();
  await expect(navigation).toBeVisible();
  await expect(page.getByRole('button', { ...mockControls, includeHidden: true }),
    'The real workspace has no Mock controls, including in its open sidebar.').toHaveCount(0);
});

for (const [suffix, text, reason] of [
  ['center', 'No workers yet', 'From sprint 7 the joined project Command center lists its workers, here none.'],
  ['status/bogus', missingPage, 'An unknown Status sub-address shows the existing missing-page body.'],
] as const) {
  viewTest('Finding 4 keeps the project address and classifies ' + suffix, async ({ page, rig }) => {
    await page.goto(rig.web);
    const peer = await rig.freshPeer();
    await openProject(page, peer, idle(2n));

    const body = page.locator('.view-body');
    if (suffix === 'status/bogus') {
      const review = projectRoot + '/status/review';
      await navigate(page, review);
      await showView(page);
      await address(page, review);
      await expect(body.getByText(unavailableBody, exact)).toBeVisible();
    }
    const path = projectRoot + '/' + suffix;
    await navigate(page, path);
    await showView(page);
    await address(page, path);
    const shown = suffix === 'center' ? body.getByRole('region', { name: 'Workers', ...exact }) : body;
    await expect(shown.getByText(text, exact), reason).toBeVisible();
  });
}

viewTest('Finding 6 keeps the lead separator name and limits its title to the sample', async ({ page, rig }) => {
  const separator = { name: 'Resize the conversation', ...exact };
  const wide = (page.viewportSize()?.width ?? 0) > 1100;
  if (wide) {
    await openSample(page, rig.web);
    await navigate(page, '/p/console');
    await expect(toggle(page)).toBeVisible();
    if (await toggle(page).getAttribute('aria-pressed') === 'false') await toggle(page).click();
    const sampleSeparator = page.getByRole('separator', separator);
    await expect(sampleSeparator).toBeVisible();
    await expect(sampleSeparator).toHaveAttribute('title', 'Drag to resize. Double-click to reset.');
  } else {
    await page.goto(rig.web);
  }

  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  const leadSeparator = region(page).getByRole('separator', separator);
  if (wide) {
    await expect(leadSeparator).toBeVisible();
    await expect(leadSeparator, 'The named separator of the real lead has no instructional title.')
      .not.toHaveAttribute('title', /\S/);
  } else {
    await expect(leadSeparator).toHaveCount(0);
  }
});

// The tests of the second repair of item 7, after the review in `attack/post-build-item-7r.md`.
const projectTabs = [/^End result$/, /^Questions$/, /^Status/, /^Actions$/, /^Design$/, /^Files$/, /^Git$/, /^Settings$/];

viewTest('Second review finding 1 shows the missing page at an inherited view name', async ({ page, rig }) => {
  test.setTimeout(90_000);
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.name + ': ' + error.message));
  await page.goto(rig.web);
  // The first name is an ordinary unknown view. It shows that the case reaches the missing page without inherited names.
  for (const view of ['unknown-view', 'constructor', 'toString', '__proto__', 'hasOwnProperty']) {
    await test.step(view, async () => {
      const path = projectRoot + '/' + view;
      const peer = await rig.freshPeer();
      // A fresh document opens the bookmarked address before the workspace joins the project.
      await page.goto(peer.bookmark.slice(0, peer.bookmark.indexOf('#')) + '#' + path);
      await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
      await waitForCollections(peer);
      await seed(peer, idle(2n));
      await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
      const tabs = page.getByRole('navigation', { name: 'Project views', ...exact });
      await expect(tabs, 'The joined project at ' + path + ' shows its project tabs.').toBeVisible();
      for (const name of projectTabs) await expect(tabs.getByRole('link', { name })).toBeVisible();
      await showView(page);
      await expect(page.locator('.view-body').getByText(missingPage, exact),
        'The joined project at ' + path + ' shows the existing missing-page body.').toBeVisible();
      await address(page, path);
      expect(errors, 'The bookmark to ' + path + ' raises no page error.').toEqual([]);
    });
  }
});

viewTest('Second review finding 2 keeps the named Status pages unavailable and connects Project Settings', async ({ page, rig }) => {
  test.setTimeout(90_000);
  await page.goto(rig.web);
  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  const body = page.locator('.view-body');
  // `status/review` and `settings/agents` are recognized at HEAD. They are the positive controls of the sweep.
  // `status/overview` and `settings/general` are the two addresses of the review. `status/messages` is the third
  // named page of the sample's Status views, and the plan's inventory names it among the Status subviews.
  for (const suffix of ['status/review', 'status/overview', 'status/messages']) {
    const path = projectRoot + '/' + suffix;
    await test.step(path, async () => {
      await navigate(page, path);
      await showView(page);
      await address(page, path);
      await expect(body.getByText(unavailableBody, exact),
        'The joined project keeps ' + path + ' and shows the existing unavailable body.').toBeVisible();
      await expect(body.getByText(missingPage, exact)).toHaveCount(0);
      await noSampleActions(page);
    });
  }
  // Stage 1 connects Project Settings: General shows the group Code (s1-repo-W2), and Agents shows the lead's
  // permission level (s1-perm-W3). Both addresses stay recognized and show no sample action.
  for (const suffix of ['settings/general', 'settings/agents']) {
    const path = projectRoot + '/' + suffix;
    await test.step(path, async () => {
      await navigate(page, path);
      await showView(page);
      await address(page, path);
      await expect(body.getByText(unavailableBody, exact)).toHaveCount(0);
      await expect(body.getByText(missingPage, exact)).toHaveCount(0);
      await noSampleActions(page);
    });
  }
});

viewTest('lead stays working until the answer is shown', async ({ page, rig }) => {
  test.setTimeout(90_000);
  await page.goto(rig.web);
  for (const order of ['thread first', 'agent first'] as const) {
    await test.step(order, async () => {
      const peer = await rig.freshPeer();
      await openProject(page, peer, working(2n));
      const prefix = 'The answer has started.';
      const ending = 'The answer has started. The final words are here.';
      const restored = 'Only this earlier answer survived.';
      await threadSnapshot(peer, 0, 2n, [watchedGoal, answer(prefix, 2n)]);
      await expect(status(page, 'Working')).toBeVisible();
      await expect(region(page).getByText(prefix, exact)).toBeVisible();
      await expect(cancelButton(page)).toBeEnabled();
      await message(page).fill('A draft that waits for the answer.');
      await recordColumn(page, ending, restored);

      // The different feed positions and item number cannot satisfy the delivery revision.
      saveAgent(peer, idle(21n));
      await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.agents.find((agent) => agent.id === id)?.state, lead.id)).toBe('idle');
      await expect(status(page, 'Working'), 'The visible lead stays Working after raw Idle arrives.').toBeVisible();
      await expect(status(page, 'Idle')).toHaveCount(0);
      await controlsClosed(page);
      await expect(region(page).getByText(ending, exact)).toHaveCount(0);

      threadChange(peer, 0, answer(ending, 21n), 901n);
      await expect(status(page, 'Idle')).toBeVisible();
      await expect(region(page).getByText(ending, exact)).toHaveCount(1);
      await expect(region(page).getByText(prefix, exact)).toHaveCount(0);
      await expect(sendButton(page)).toBeEnabled();
      const duringEnding = await page.evaluate(() => window.leadViewFrames.frames);
      expect(duringEnding.filter(({ idle, answer }) => idle || answer).length).toBeGreaterThan(0);
      expect(duringEnding.some(({ idle, answer }) => idle !== answer),
        'Idle and the ending text first appear in the same rendered update.').toBe(false);

      if (order === 'agent first') {
        peer.agents.attempts[0]!.send(Code.Aborted);
        await expect.poll(() => peer.agents.attempts.length).toBe(2);
        saveAgent(peer, working(3n), 1, true);
        await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.agents.find((agent) => agent.id === id)?.state, lead.id)).toBe('working');
      } else {
        peer.thread.attempts[0]!.send(Code.Aborted);
      }
      await threadSnapshot(peer, 1, 3n, [watchedGoal, answer(restored, 3n)]);
      await expect(region(page).getByText(restored, exact)).toBeVisible();
      await expect(region(page).getByText(ending, exact)).toHaveCount(0);
      const restoredFrames = (await page.evaluate(() => window.leadViewFrames.frames)).filter(({ replacement }) => replacement);
      expect(restoredFrames.length).toBeGreaterThan(0);
      expect(restoredFrames.some(({ idle, answer }) => idle || answer),
        'The lower snapshot withdraws old Idle and the old answer in its replacement render.').toBe(false);
      if (order === 'thread first') {
        expect(restoredFrames.some(({ exactAction }) => exactAction),
          'No exact-turn control is enabled before a fresh Agent snapshot.').toBe(false);
        await controlsClosed(page);
        await expect.poll(() => peer.agents.attempts.length).toBe(2);
        saveAgent(peer, working(3n), 1, true);
      }
      await expect(status(page, 'Working')).toBeVisible();
      await expect(cancelButton(page)).toBeEnabled();
      await expect(sendButton(page)).toBeVisible();
      await noRpcYet(page, peer, () => peer.agents.attempts.length, 2);
    });
  }
});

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

async function expectUnavailableAction(page: Page, act: () => Promise<void>) {
  const notices = () => page.evaluate((text) => window.lgtm.store.state.toasts.filter((toast) => toast.text === text)
    .map((toast) => toast.id), unavailableAction);
  const previous = new Set(await notices());
  await act();
  await expect.poll(async () => (await notices()).some((id) => !previous.has(id))).toBe(true);
  await expect(page.getByText(unavailableAction, exact).last()).toBeVisible();
}

async function attachmentsStayOut(page: Page) {
  const column = region(page);
  const attach = column.getByRole('button', { name: 'Attach files or images', ...exact });
  await expectUnavailableAction(page, () => attach.click());
  const data = await page.evaluateHandle(() => {
    const files = new DataTransfer();
    files.items.add(new File(['fixture'], 'unattached.txt', { type: 'text/plain' }));
    return files;
  });
  try {
    await message(page).dispatchEvent('dragover', { dataTransfer: data });
    await noInstruction(column, /drop to attach|add a task or a file/i);
    await expectUnavailableAction(page, () => message(page).dispatchEvent('drop', { dataTransfer: data }));
    await expectUnavailableAction(page, async () => {
      await message(page).evaluate((box, clipboardData) => {
        box.dispatchEvent(new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData }));
      }, data);
    });
    await expect(column.locator('input[type="file"]')).toHaveCount(0);
    await expect(column.getByText('unattached.txt', exact)).toHaveCount(0);
    await noInstruction(column, /enter sends|shift and enter adds a line/i);
  } finally {
    await data.dispose();
  }
}

viewTest('lead controls send the displayed turn and stop without the thread', async ({ page, rig }) => {
  test.setTimeout(90_000);
  await page.goto(rig.web);

  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  await threadSnapshot(peer, 0, 2n, [watchedGoal]);

  await test.step('Send and Enter use the real composer and preserve a refused draft', async () => {
    const draft = message(page);
    await expect(draft).toHaveAttribute('placeholder', 'Message');
    await expect(status(page, 'Idle')).toBeVisible();
    await attachmentsStayOut(page);

    const legal = '"\\'.repeat(16_382) + '🛠';
    const overLimit = legal + 'x';
    expect(Buffer.byteLength(legal)).toBe(32_768);
    expect(Buffer.byteLength(overLimit)).toBe(32_769);
    await draft.fill(overLimit);
    await sendButton(page).click();
    await expect.poll(() => peer.send.calls.length).toBe(1);
    expect(peer.send.calls[0]!.body.text === overLimit, 'The refused payload reaches the peer verbatim.').toBe(true);
    expect(peer.send.calls[0]!.refuse(new ConnectError('The goal or message is invalid.', Code.InvalidArgument))).toBe(true);
    await expect(page.getByText('The goal or message is invalid.', exact)).toBeVisible();
    expect(await draft.inputValue() === overLimit, 'A fixed refusal retains the draft.').toBe(true);
    expect(await region(page).evaluate((column, text) => column.textContent?.includes(text), overLimit),
      'A refusal adds no optimistic user row.').toBe(false);

    await draft.fill(legal);
    await sendButton(page).click();
    await expect.poll(() => peer.send.calls.length).toBe(2);
    const first = peer.send.calls[1]!;
    expect(first.body.agentId).toBe(lead.id);
    expect(first.body.text === legal, 'The accepted payload reaches the peer verbatim.').toBe(true);
    expect(first.commitReply({ turn: 4n })).toBe(true);
    threadChange(peer, 0, user(legal, 3n, 4n), 503n);
    saveAgent(peer, working(3n, 4n));
    await expect(cancelButton(page)).toBeEnabled();
    threadChange(peer, 0, answer('The next answer arrived.', 4n, 4n), 504n);
    saveAgent(peer, idle(4n));
    await expect(status(page, 'Idle')).toBeVisible();
    await expect(draft).toHaveValue('');

    await draft.fill('Keep a line break.');
    await draft.press('Shift+Enter');
    await expect(draft).toHaveValue('Keep a line break.\n');
    await draft.dispatchEvent('keydown', { key: 'Enter', isComposing: true, bubbles: true, cancelable: true });
    await noRpcYet(page, peer, () => peer.send.calls.length, 2);

    const text = 'Replay the next message.\nKeep this line.';
    // Lose the successful response at the browser boundary while preserving the server receipt.
    await page.route(peer.origin + '/lgtm.v1.AgentService/SendMessage', async (route) => {
      const response = await route.fetch({ maxRetries: 0 });
      await response.dispose();
      await route.abort('failed');
    }, { times: 1 });
    await draft.fill(text);
    await draft.press('Enter');
    await expect.poll(() => peer.send.calls.length).toBe(3);
    const lost = peer.send.calls[2]!;
    expect(lost.body.agentId).toBe(lead.id);
    expect(lost.body.text).toBe(text);
    expect(lost.commitReply({ turn: bottomTurn })).toBe(true);
    await expect(page.getByText('The server did not answer.', exact)).toBeVisible();
    await expect(draft).toHaveValue(text);
    // A retained request can be replayed through the same visible Send control while fresh Send is closed.
    saveAgent(peer, working(5n, bottomTurn));
    threadChange(peer, 0, user(text, 5n, bottomTurn), 505n);
    await expect(status(page, 'Working')).toBeVisible();
    await expect(cancelButton(page)).toBeEnabled();
    await sendButton(page).click();
    await expect.poll(() => peer.send.calls[3]?.replayed).toBe(true);
    const replay = peer.send.calls[3]!;
    expect(replay.body.agentId).toBe(lost.body.agentId);
    expect(replay.body.text).toBe(text);
    expect(!!lost.requestKey && replay.requestKey === lost.requestKey,
      'The retry uses the original request key.').toBe(true);
    await expect(region(page).getByText('Replay the next message.', { exact: false })).toHaveCount(1);
  });

  await test.step('Cancel the exact displayed turn and keep the lead alive', async () => {
    await cancelButton(page).click();
    await expect.poll(() => peer.cancel.calls.length).toBe(1);
    const cancel = peer.cancel.calls[0]!;
    expect(cancel.body.agentId).toBe(lead.id);
    expect(cancel.body.turn).toBe(bottomTurn);
    expect(cancel.commitReply({})).toBe(true);
    await expect(status(page, 'Working')).toBeVisible();
    const cancelled: Item = {
      number: bottomTurn + 1n, turn: bottomTurn, threadRevision: 6n, kind: ThreadItemKind.NOTE,
      content: { case: 'note', value: { kind: ThreadNoteKind.CANCELLED } },
    };
    threadChange(peer, 0, cancelled, 506n);
    saveAgent(peer, idle(6n));
    await expect(status(page, 'Idle')).toBeVisible();
    await expect(cancelButton(page)).toHaveCount(0);
    await message(page).fill('A draft for the next turn.');
    await expect(sendButton(page)).toBeEnabled();
    expect(peer.stop.calls.length).toBe(0);
  });

  const stops: { description: string; agent: Agent; offline?: boolean }[] = [
    { description: 'Stop idle and online', agent: idle(2n) },
    { description: 'Stop idle and offline', agent: idle(2n), offline: true },
    { description: 'Stop while starting', agent: { ...lead, startedAt: undefined, state: AgentState.STARTING, threadRevision: 2n } },
    { description: 'Stop while working', agent: working(2n) },
  ];
  for (const { description, agent, offline } of stops) {
    await test.step(description + ' with the thread withheld', async () => {
      const stoppedPeer = await rig.freshPeer();
      await openProject(page, stoppedPeer, agent);
      await threadAttempt(stoppedPeer, 0);
      if (offline) {
        stoppedPeer.clients.attempts[0]!.send({ change: { case: 'saved', value: { ...machine, state: ClientState.OFFLINE } } });
        await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.machines.find((candidate) => candidate.id === id)?.status, machine.id)).toBe('offline');
      }
      await controlsClosed(page);
      await openHeadStop(page);
      await expect(stopEntry(page), 'The head stop is enabled without the thread snapshot.').toBeEnabled();
      await stopEntry(page).click();
      await expect.poll(() => stoppedPeer.stop.calls.length).toBe(1);
      const stop = stoppedPeer.stop.calls[0]!;
      expect(stop.body.agentId).toBe(lead.id);
      expect(!!stop.requestKey, 'The lead-wide stop is protected by a request key.').toBe(true);
      expect(stop.commitReply({})).toBe(true);
      await expect(region(page).getByRole('button', { name: 'Resume', ...exact })).toHaveCount(0);
      await threadSnapshot(stoppedPeer, 0, 2n, [watchedGoal]);
      saveAgent(stoppedPeer, { ...agent, stopping: true });
      await expect(status(page, 'Stopping')).toBeVisible();
      await expect(region(page).locator('button:enabled').and(sendButton(page))).toHaveCount(0);
      const head = region(page).locator('button[aria-haspopup="menu"]').first();
      if (await head.isVisible() && await head.isEnabled()) {
        await head.click();
        await expect(stopEntry(page).and(region(page).locator('[role="menuitem"]:not([aria-disabled="true"]):not([disabled])'))).toHaveCount(0);
        await page.keyboard.press('Escape');
      }
      await expect(region(page).getByRole('button', { name: 'Resume', ...exact })).toHaveCount(0);

      saveAgent(stoppedPeer, { ...agent, activeTurn: undefined, state: AgentState.STOPPED, holdsFolder: false, threadRevision: 3n });
      await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.agents.find((agent) => agent.id === id)?.state, lead.id)).toBe('stopped');
      await expect(status(page, 'Stopping')).toBeVisible();
      await expect(region(page).getByRole('button', { name: 'Resume', ...exact })).toHaveCount(0);
      threadChange(stoppedPeer, 0, {
        number: 2n, turn: 1n, threadRevision: 3n, kind: ThreadItemKind.NOTE,
        content: { case: 'note', value: { kind: ThreadNoteKind.AGENT_STOPPED } },
      }, 503n);
      await expect(region(page).getByText(lead.name + ' is stopped.', exact)).toBeVisible();
      await expect(region(page).getByRole('button', { name: 'Resume', ...exact })).toBeDisabled();
      // From sprint 6 Resume continues the saved session, so the stopped composer states it.
      await expect(region(page).getByText('Resume continues from its last turn.', exact)).toBeVisible();
      await noRpcYet(page, stoppedPeer, () => stoppedPeer.stop.calls.length, 1);
    });
  }

  await test.step('Before-start failure keeps the future actions unavailable', async () => {
    const failedPeer = await rig.freshPeer();
    const { startedAt: _started, ...unstarted } = lead;
    await openProject(page, failedPeer, {
      ...unstarted, state: AgentState.FAILED, threadRevision: 1n, holdsFolder: false,
      failure: { beforeStart: true, reason: AgentFailureReason.SIGNED_OUT },
    });
    await threadSnapshot(failedPeer, 0, 1n, [watchedGoal]);
    await expect(region(page).getByText('The harness is signed out on this machine.', exact)).toBeVisible();
    await expectUnavailableAction(page, () => region(page).getByRole('button', { name: 'Sign in on ' + machine.name, ...exact }).click());
    await expect(region(page).getByRole('button', { name: 'Resume', ...exact })).toBeDisabled();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await noRpcYet(page, failedPeer, () => failedPeer.stop.calls.length + failedPeer.send.calls.length + failedPeer.cancel.calls.length, 0);
  });
});

// Issues 1752 and 1737: a project keeps its errored lead after the server removed its machine.
viewTest('a lead errored by the removal of its machine opens, while open and on a fresh visit', async ({ page, rig }) => {
  test.setTimeout(90_000);
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.name + ': ' + error.message));
  const removed = {
    ...lead, state: AgentState.FAILED, holdsFolder: false, threadRevision: 2n,
    failure: { reason: AgentFailureReason.MACHINE_REMOVED, beforeStart: false },
  };
  const projectRow = () => page.getByRole('row').filter({ has: page.getByRole('link', { name: project.name, ...exact }) });
  // The server stores the machine's name on the project when it removes the machine.
  const retired = { ...project, removedMachineName: machine.name };
  await page.goto(rig.web);

  await test.step('The open project keeps its lead and the name of the removed machine', async () => {
    const peer = await rig.freshPeer();
    await openProject(page, peer, idle(2n));
    await threadSnapshot(peer, 0, 2n, firstThread);
    await expect(region(page).getByText(immediateAnswer, exact)).toBeVisible();
    peer.clients.attempts[0]!.send({ change: { case: 'removedId', value: machine.id } });
    peer.repositories.attempts[0]!.send({ change: { case: 'saved', value: { ...repository, folders: [] } } });
    peer.projects.attempts[0]!.send({ change: { case: 'saved', value: retired } });
    saveAgent(peer, removed);
    await expect.poll(() => page.evaluate(() => window.lgtm.store.state.machines.length)).toBe(0);
    await expect(region(page).getByText('The machine was removed.', exact)).toBeVisible();
    await expect(region(page).getByText(immediateAnswer, exact)).toBeVisible();
    await address(page, endResult);
    await navigate(page, '/projects');
    await expect(projectRow()).toBeVisible();
    await expect(projectRow().getByRole('cell', { name: machine.name, ...exact })).toHaveClass(/\bmuted\b/);
    expect(errors, 'The project of the errored lead raises no page error.').toEqual([]);
  });

  await test.step('A fresh visit after the removal opens the project of the errored lead', async () => {
    const peer = await rig.freshPeer();
    await page.goto(peer.bookmark);
    await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
    await waitForCollections(peer);
    peer.clients.attempts[0]!.send({ change: { case: 'all', value: { clients: [] } } });
    peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [{ ...repository, folders: [] }] } } });
    peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [retired] } } });
    saveAgent(peer, removed, 0, true);
    await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
    await showLead(page);
    await threadSnapshot(peer, 0, 2n, firstThread);
    await expect(region(page).getByText('The machine was removed.', exact)).toBeVisible();
    await expect(region(page).getByText(immediateAnswer, exact)).toBeVisible();
    await expectGoal(page);
    await address(page, endResult);
    await navigate(page, '/projects');
    await expect(projectRow()).toBeVisible();
    await expect(projectRow().getByRole('cell', { name: machine.name, ...exact })).toHaveClass(/\bmuted\b/);
    expect(errors, 'The fresh visit raises no page error.').toEqual([]);
  });
});

viewTest('the thread shows vendor failures and names a refused adapter report', async ({ page, rig }) => {
  await page.goto(rig.web);
  const peer = await rig.freshPeer();
  await openProject(page, peer, {
    ...lead, state: AgentState.FAILED, threadRevision: 4n, holdsFolder: false,
    failure: { beforeStart: true, reason: AgentFailureReason.START_REPORT_REFUSED },
  });
  const turnError = 'The provider rejected the request for [redacted].';
  const startError = 'The provider rejected the start for [redacted].';
  await threadSnapshot(peer, 0, 4n, [watchedGoal, {
    number: 2n, turn: 1n, threadRevision: 2n, kind: ThreadItemKind.NOTE,
    content: { case: 'note', value: { kind: ThreadNoteKind.TURN_FAILED, subject: turnError } },
  }, {
    number: 3n, turn: 3n, threadRevision: 3n, kind: ThreadItemKind.USER,
    content: { case: 'text', value: 'Resume the agent.' },
  }, {
    number: 4n, turn: 3n, threadRevision: 4n, kind: ThreadItemKind.NOTE,
    content: { case: 'note', value: { kind: ThreadNoteKind.AGENT_FAILED, subject: startError } },
  }]);
  await expect(region(page).getByText('The adapter reported an unexpected tool server, plugin, or skill.', exact)).toBeVisible();
  await expect(region(page).getByText(turnError, exact)).toBeVisible();
  await expect(region(page).getByText(startError, exact)).toBeVisible();
});
