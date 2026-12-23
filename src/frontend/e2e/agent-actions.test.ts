import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  AgentRole, AgentService, AgentState, ThreadItemKind,
  type AgentSchema, type ThreadItemSchema, type WatchThreadResponseSchema,
} from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService, SignInResult } from '@lgtm/api/session';
import { expect, test, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import { controlledWatch } from './support/repository-server';
import type {} from './support/agent-actions.probe';

type AgentInput = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
type Frame = MessageInitShape<typeof WatchThreadResponseSchema>;
type Method = { parent: { typeName: string }; name: string };

const entry = fileURLToPath(new URL('./support/agent-actions.probe.ts', import.meta.url));
const machine = { id: 'actions-machine', name: 'Actions machine', state: RunnerState.ONLINE, agentLimit: 3 };
const folder = { id: 'actions-folder', runnerId: machine.id, resolvedPath: '/fixture/actions' };
const repository = { id: 'actions-repo', name: 'Actions repository', mainBranch: 'main', folders: [folder] };
const lead = { id: 'actions-lead', projectId: 'actions-project', runnerId: machine.id, role: AgentRole.PROJECT_LEAD,
  harness: 'claude', name: 'Actions lead', holdsFolder: true };
const otherLead = { ...lead, id: 'other-actions-lead', projectId: 'other-actions-project', name: 'Other lead' };
const projects = [lead, otherLead].map((agent) => ({
  id: agent.projectId, leadAgentId: agent.id, runnerId: machine.id, repositoryId: repository.id,
  folderId: folder.id, name: agent.name, goal: 'A fixture goal',
}));
const { sendMessage, cancelReply, stopAgent } = AgentService.method;
const noAnswer = 'The server did not answer.';
const invalidMessage = 'The goal or message is invalid.';
const signInAgain = 'Sign in to continue.';

const position = (value: bigint) => ({ value });
const snapshot = (threadRevision: bigint, items: Item[] = []): Frame =>
  ({ change: { case: 'all', value: { threadRevision, items, hasOlderItems: false } }, position: position(500n) });
const saved = (item: Item): Frame => ({ change: { case: 'saved', value: item }, position: position(501n) });
const answer = (number: bigint, threadRevision: bigint, text: string, turn = 1n): Item =>
  ({ number, turn, threadRevision, kind: ThreadItemKind.AGENT, content: { case: 'text', value: text } });
const user = (number: bigint, threadRevision: bigint, text: string): Item =>
  ({ ...answer(number, threadRevision, text, number), kind: ThreadItemKind.USER });
const goal = user(1n, 9n, 'A fixture goal');
const firstAnswer = answer(2n, 10n, 'The first answer.');
const idle = (threadRevision: bigint, agent = lead): AgentInput => ({ ...agent, state: AgentState.IDLE, threadRevision });
const working = (turn: bigint, threadRevision: bigint): AgentInput =>
  ({ ...lead, state: AgentState.WORKING, activeTurn: turn, threadRevision });
const path = (method: Method) => '/' + method.parent.typeName + '/' + method.name;

async function serveActionPeer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const machines = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projectWatch = controlledAgentWatch(ProjectService.method.watchProjects);
  const threads = controlledWatch<Frame>();
  const send = controlledAgentUnary(sendMessage);
  const cancel = controlledAgentUnary(cancelReply);
  const halt = controlledAgentUnary(stopAgent);
  const selected: string[] = [];
  const initialThreads = new Map<string, Frame>();
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.service(SessionService, {
        getServer: () => ({
          product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
        }),
        signIn: () => ({ result: SignInResult.SIGNED_IN }),
        signOut: () => ({}),
      });
      for (const watch of [agents, machines, repositories, projectWatch]) watch.register(router);
      // A browser opens six connections to one address over HTTP/1.1 (issue 1766). Five watches and the
      // lead's thread would hold all six, so this fixture ends each harness choice watch at once.
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {});
      router.rpc(AgentService.method.watchThread, ({ agentId }, context) => {
        selected.push(agentId);
        const stream = threads.read(context.signal);
        const initial = initialThreads.get(agentId);
        if (initial) {
          initialThreads.delete(agentId);
          threads.attempts.at(-1)!.send(initial);
        }
        return stream;
      });
      for (const unary of [send, cancel, halt]) unary.register(router);
    },
  });
  return { ...server, agents, machines, repositories, projectWatch, threads, send, cancel, halt, selected, initialThreads };
}

type Peer = Awaited<ReturnType<typeof serveActionPeer>>;
type Scenario = (peer: Peer, rig: { secondPeer(): Promise<Peer> }) => Promise<void>;

async function prime(peer: Peer, attempt: number, state = RunnerState.ONLINE) {
  await expect.poll(() => [peer.agents, peer.machines, peer.repositories, peer.projectWatch]
    .map(({ attempts }) => attempts.length), { message: 'The session opened its four record watches.' })
    .toEqual([attempt + 1, attempt + 1, attempt + 1, attempt + 1]);
  peer.machines.attempts[attempt]!.send({ change: { case: 'all', value: { runners: [{ ...machine, state }] } } });
  peer.repositories.attempts[attempt]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  peer.projectWatch.attempts[attempt]!.send({ change: { case: 'all', value: { projects } } });
}

const actionTest = test.extend<{
  withPeer: (scenario: Scenario, options?: { machineState?: RunnerState }) => Promise<void>;
}>({
  withPeer: async ({ page }, use) => {
    const site = await serveAgentProbe(entry);
    try {
      await page.clock.install();
      await use(async (scenario, options) => {
        const peer = await serveActionPeer(site.origin);
        const allowed = [site.origin, peer.origin];
        const others: Peer[] = [];
        const route = '**/*';
        await page.route(route, (request) => allowed.includes(new URL(request.request().url()).origin)
          ? request.continue() : request.abort());
        try {
          await page.goto(site.origin);
          await page.evaluate((origin) => window.agentActionsProbe.connectTo(origin), peer.origin);
          await prime(peer, 0, options?.machineState);
          await scenario(peer, {
            async secondPeer() {
              const other = await serveActionPeer(site.origin);
              others.push(other);
              allowed.push(other.origin);
              return other;
            },
          });
        } finally {
          try {
            if (!page.isClosed()) await page.evaluate(() => window.agentActionsProbe?.stop());
          } finally {
            await page.unroute(route);
            await peer.stop();
            for (const other of others) await other.stop();
          }
        }
      });
    } finally {
      await site.stop();
    }
  },
});

const state = (page: Page) => page.evaluate(() => window.agentActionsProbe.state());
const view = (page: Page) => page.evaluate(() => window.agentActionsProbe.view());
const toasts = (page: Page) => page.evaluate(() => window.agentActionsProbe.toasts());
const heldCount = (page: Page) => page.evaluate(() => window.agentActionsProbe.heldCount());
const currentAgent = (page: Page, id = lead.id) => page.evaluate((id) => window.agentActionsProbe.currentAgent(id), id);
const machineState = (page: Page) => page.evaluate((id) => window.agentActionsProbe.machineState(id), machine.id);
const draftIs = (page: Page, text: string) => page.evaluate((text) => window.agentActionsProbe.draftIs(text), text);
const hash = (page: Page) => page.evaluate(() => window.agentActionsProbe.hash());

async function act(page: Page, method: 'setDraft' | 'send' | 'cancel' | 'stop' | 'replay', argument?: string | bigint, times = 1) {
  await page.evaluate(([method, argument, times]) => window.agentActionsProbe.act(method, argument, times),
    [method, argument, times] as const);
}

async function setDraft(page: Page, text: string) {
  await act(page, 'setDraft', text);
  await expect.poll(() => draftIs(page, text), { message: 'The draft holds the latest edit.' }).toBe(true);
}

async function bind(page: Page, id = lead.id) {
  await page.evaluate((id) => window.agentActionsProbe.bind(id), id);
}

async function mount(page: Page, id = lead.id) {
  await page.evaluate((id) => window.agentActionsProbe.mount(id), id);
  // A mounted composer lives past at least one frame, so its effects have run.
  await page.clock.runFor(100);
}

async function openThread(page: Page, peer: Peer, frame: Frame | undefined, id = lead.id) {
  if (frame) peer.initialThreads.set(id, frame);
  const opened = peer.threads.attempts.length;
  await page.evaluate((id) => window.agentActionsProbe.open(id), id);
  await expect.poll(() => peer.threads.attempts.length, { message: 'The lead opened its thread watch.' }).toBe(opened + 1);
  if (frame) await expect.poll(() => view(page), { message: 'The thread received its first window.' }).toMatchObject({ ready: true });
}

async function sendThread(page: Page, peer: Peer, frame: Frame, revision: bigint) {
  peer.threads.attempts.at(-1)!.send(frame);
  await expect.poll(() => view(page), { message: 'The thread reached its delivery revision.' })
    .toMatchObject({ revision });
}

async function sendAgent(page: Page, peer: Peer, agent: AgentInput, sequence: bigint, snapshot = false, others: AgentInput[] = []) {
  peer.agents.attempts.at(-1)!.send({
    change: snapshot ? { case: 'all', value: { agents: [agent, ...others] } } : { case: 'saved', value: agent },
    position: position(sequence),
  });
  await expect.poll(() => currentAgent(page, agent.id), { message: 'The Agent record reached the current collection.' })
    .toMatchObject(agent);
}

async function sendMachine(page: Page, peer: Peer, state: RunnerState) {
  peer.machines.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...machine, state } } });
  await expect.poll(() => machineState(page), { message: 'The machine record reached the current collection.' }).toBe(state);
}

async function callAt<T>(calls: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => calls.length, { message: label }).toBeGreaterThan(index);
  return calls[index]!;
}

/** Arms the browser to hold the next reply of this procedure after the server sent it. */
async function hold(page: Page, method: Method, drop = false) {
  await page.evaluate(([path, drop]) => window.agentActionsProbe.hold(path, drop), [path(method), drop] as const);
}

async function release(page: Page) {
  await expect.poll(() => heldCount(page), { message: 'The held reply reached the browser.' }).toBeGreaterThan(0);
  expect(await page.evaluate(() => window.agentActionsProbe.release()), 'A held reply was released.').toBe(true);
}

/** Lets the page finish its pending tasks and waits for an ordinary call to pass through the same server. */
async function settle(page: Page, peer: Peer) {
  await page.evaluate((origin) => window.agentActionsProbe.settle(origin), peer.origin);
}

async function replied(page: Page, peer: Peer, method: Method, count: number) {
  await expect.poll(() => page.evaluate((path) => window.agentActionsProbe.delivered(path), path(method)),
    { message: 'The reply reached the action binding.' }).toBe(count);
  await settle(page, peer);
}

async function lost(page: Page, peer: Peer, method: Method) {
  await expect.poll(() => page.evaluate((path) => window.agentActionsProbe.dropped(path), path(method)),
    { message: 'The committed reply was lost on its way to the browser.' }).toBe(1);
  await settle(page, peer);
  await expect.poll(() => toasts(page), { message: 'The lost reply shows the generic no-answer feedback.' }).toContain(noAnswer);
}

async function noFresh(page: Page, peer: Peer, calls: readonly unknown[], method: 'send' | 'cancel' | 'stop', argument: bigint | undefined, message: string) {
  const before = calls.length;
  await act(page, method, argument);
  await settle(page, peer);
  expect(calls, message).toHaveLength(before);
}

type Gap = 'Agent' | 'thread' | 'machine' | 'offline machine';

/** Reopens one evidence source, runs `during` while it is missing, then restores the same records. */
async function withGap(page: Page, peer: Peer, gap: Gap, records: { agent: AgentInput; thread: Frame }, during: () => Promise<void>) {
  if (gap === 'Agent') {
    const attempt = peer.agents.attempts.length - 1;
    peer.agents.attempts[attempt]!.send(Code.Aborted);
    await expect.poll(() => currentAgent(page)).toBeUndefined();
    await during();
    await page.clock.runFor(1000);
    await expect.poll(() => peer.agents.attempts.length).toBe(attempt + 2);
    await sendAgent(page, peer, records.agent, 900n + BigInt(attempt), true);
  } else if (gap === 'thread') {
    const attempt = peer.threads.attempts.length - 1;
    peer.threads.attempts[attempt]!.send(Code.Aborted);
    await expect.poll(() => view(page)).toMatchObject({ ready: false });
    await during();
    await page.clock.runFor(1000);
    await expect.poll(() => peer.threads.attempts.length).toBe(attempt + 2);
    peer.threads.attempts[attempt + 1]!.send(records.thread);
  } else if (gap === 'machine') {
    const attempt = peer.machines.attempts.length - 1;
    peer.machines.attempts[attempt]!.send(Code.Aborted);
    await expect.poll(() => machineState(page)).toBeNull();
    await during();
    await page.clock.runFor(1000);
    await expect.poll(() => peer.machines.attempts.length).toBe(attempt + 2);
    peer.machines.attempts[attempt + 1]!.send({ change: { case: 'all', value: { runners: [machine] } } });
  } else {
    await sendMachine(page, peer, RunnerState.OFFLINE);
    await during();
    await sendMachine(page, peer, RunnerState.ONLINE);
  }
  await expect.poll(() => view(page), { message: `The ${gap} gap closed.` }).toMatchObject({ ready: true });
  await expect.poll(() => machineState(page)).toBe(RunnerState.ONLINE);
}

const gaps: readonly Gap[] = ['Agent', 'thread', 'machine', 'offline machine'];

for (const stopping of [false, true]) {
  actionTest('lead stop readiness retains the last record during an agents watch gap with stopping ' + stopping,
    async ({ page, withPeer }) => {
      await withPeer(async (peer) => {
        const agent = { ...idle(10n), stopping };
        const window = snapshot(10n, [goal, firstAnswer]);
        await sendAgent(page, peer, agent, 800n, true);
        await openThread(page, peer, window);
        await bind(page);
        await expect.poll(() => state(page)).toMatchObject({ showStop: true, canStop: !stopping });

        await withGap(page, peer, 'Agent', { agent, thread: window }, async () => {
          await expect.poll(() => view(page)).toMatchObject({ ready: false, revision: 10n });
          expect(await state(page), 'Stop readiness comes from the last record while the current lead is missing.')
            .toMatchObject({ showStop: true, canStop: !stopping });
        });
      });
    });
}

actionTest('lead actions use independent readiness', async ({ page, withPeer }) => {
  await test.step('Send and Cancel use current Agent, thread and machine evidence', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, idle(10n), 800n, true);
      const idleWindow = snapshot(10n, [goal, firstAnswer]);
      await openThread(page, peer, idleWindow);
      await bind(page);
      await expect.poll(() => state(page), { message: 'The idle lead has no draft and no turn to cancel.' })
        .toMatchObject({ draft: '', canSend: false, cancelTurn: undefined, canCancel: false, canStop: true });

      await setDraft(page, 'First message.');
      await expect.poll(() => state(page), { message: 'A nonblank draft on a current idle lead can be sent.' })
        .toMatchObject({ canSend: true });
      await hold(page, sendMessage);
      await act(page, 'send', undefined, 2);
      const first = await callAt(peer.send.calls, 0, 'SendMessage from the idle lead');
      expect(first.body).toMatchObject({ agentId: lead.id, text: 'First message.' });
      expect(first.requestKey, 'The send carries a request key.').toMatch(/\S/);
      expect(first.reply({ turn: 3n })).toBe(true);
      await settle(page, peer);
      expect(peer.send.calls, 'Two submits in one task send one message.').toHaveLength(1);
      expect(await state(page)).toMatchObject({ canSend: false });
      await release(page);
      await replied(page, peer, sendMessage, 1);

      const turnWindow = [goal, firstAnswer, user(3n, 11n, 'First message.')];
      await sendThread(page, peer, saved(turnWindow[2]!), 11n);
      await sendAgent(page, peer, working(3n, 11n), 801n);
      await expect.poll(() => state(page), { message: 'The watched turn clears the sent draft and offers its cancellation.' })
        .toMatchObject({ draft: '', canSend: false, cancelTurn: 3n, canCancel: true, canStop: true });

      for (const gap of gaps) {
        await withGap(page, peer, gap, { agent: working(3n, 11n), thread: snapshot(11n, turnWindow) }, async () => {
          await expect.poll(() => state(page), { message: `Cancel closes during the ${gap} gap.` }).toMatchObject({ canCancel: false });
          await noFresh(page, peer, peer.cancel.calls, 'cancel', 3n, `No fresh CancelReply during the ${gap} gap.`);
        });
        await expect.poll(() => state(page), { message: `Cancel opens again after the ${gap} gap.` })
          .toMatchObject({ cancelTurn: 3n, canCancel: true });
      }

      await hold(page, cancelReply);
      await act(page, 'cancel', 3n, 2);
      const cancel = await callAt(peer.cancel.calls, 0, 'CancelReply of the displayed turn');
      expect(cancel.body).toMatchObject({ agentId: lead.id, turn: 3n });
      expect(cancel.requestKey).toMatch(/\S/);
      expect(cancel.requestKey).not.toBe(first.requestKey);
      expect(cancel.reply({})).toBe(true);
      await settle(page, peer);
      expect(peer.cancel.calls, 'Two cancellations of one turn in one task send one call.').toHaveLength(1);
      expect(await state(page)).toMatchObject({ canCancel: false });
      await release(page);
      await replied(page, peer, cancelReply, 1);

      const idleAgain = [...turnWindow, answer(4n, 12n, 'The reply was cancelled.', 3n)];
      await sendThread(page, peer, saved(idleAgain[3]!), 12n);
      await sendAgent(page, peer, idle(12n), 802n);
      await setDraft(page, 'Gap message.');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true, cancelTurn: undefined, canCancel: false });
      for (const gap of gaps) {
        await withGap(page, peer, gap, { agent: idle(12n), thread: snapshot(12n, idleAgain) }, async () => {
          await expect.poll(() => state(page), { message: `Send closes during the ${gap} gap.` }).toMatchObject({ canSend: false });
          await noFresh(page, peer, peer.send.calls, 'send', undefined, `No fresh SendMessage during the ${gap} gap.`);
        });
        await expect.poll(() => state(page), { message: `Send opens again after the ${gap} gap.` })
          .toMatchObject({ draft: 'Gap message.', canSend: true });
      }

      await hold(page, sendMessage);
      await act(page, 'send');
      const second = await callAt(peer.send.calls, 1, 'SendMessage after the gaps');
      expect(second.body).toMatchObject({ agentId: lead.id, text: 'Gap message.' });
      expect(second.requestKey).not.toBe(first.requestKey);
      expect(second.reply({ turn: 5n })).toBe(true);
      await release(page);
      await replied(page, peer, sendMessage, 2);
      await setDraft(page, 'Edited after the acknowledgement.');
      expect(await state(page), 'The latch holds after the acknowledgement until the watch shows the turn.')
        .toMatchObject({ canSend: false });
      await noFresh(page, peer, peer.send.calls, 'send', undefined, 'No second send before the watch shows the accepted turn.');

      await sendThread(page, peer, saved(user(5n, 13n, 'Gap message.')), 13n);
      await sendAgent(page, peer, working(5n, 13n), 803n);
      await expect.poll(() => state(page)).toMatchObject({
        draft: 'Edited after the acknowledgement.', canSend: true, cancelTurn: 5n, canCancel: true,
      });
      await sendThread(page, peer, saved(answer(6n, 14n, 'The second answer.', 5n)), 14n);
      await sendAgent(page, peer, idle(14n), 804n);
      await expect.poll(() => state(page), { message: 'The latch ends once the watch has shown the accepted turn.' })
        .toMatchObject({ canSend: true, cancelTurn: undefined });
      expect(peer.halt.calls).toHaveLength(0);
    });
  });

  for (const presence of ['online', 'offline'] as const) {
    await test.step(`Stop agent records the exact lead while its thread is withheld and its machine is ${presence}`, async () => {
      await withPeer(async (peer) => {
        const active = working(3n, 10n);
        await sendAgent(page, peer, active, 800n, true, [idle(4n, otherLead)]);
        await openThread(page, peer, undefined);
        await bind(page);
        await setDraft(page, 'A draft beside a withheld thread.');
        await expect.poll(() => state(page), { message: 'Only Stop agent is available without the thread.' })
          .toMatchObject({ canStop: true, canSend: false, canCancel: false });
        expect(await view(page)).toMatchObject({ ready: false });
        expect(await machineState(page)).toBe(presence === 'online' ? RunnerState.ONLINE : RunnerState.OFFLINE);

        await hold(page, stopAgent);
        await act(page, 'stop', undefined, 2);
        const stop = await callAt(peer.halt.calls, 0, 'StopAgent of the selected lead');
        expect(stop.body).toMatchObject({ agentId: lead.id });
        expect(stop.requestKey).toMatch(/\S/);
        expect(stop.reply({})).toBe(true);
        await settle(page, peer);
        expect(peer.halt.calls, 'Two stops in one task send one call.').toHaveLength(1);
        expect(await state(page)).toMatchObject({ canStop: false });
        await release(page);
        await replied(page, peer, stopAgent, 1);

        expect(await state(page), 'The acknowledged stop keeps its latch.').toMatchObject({ canStop: false });
        await noFresh(page, peer, peer.halt.calls, 'stop', undefined, 'The acknowledged stop is not sent again.');
        expect(await currentAgent(page), 'The website writes no local finality.').toMatchObject(active);
        expect(await page.evaluate((id) => window.agentActionsProbe.shownState(id), lead.id)).toBe('working');

        await sendAgent(page, peer, { ...active, stopping: true }, 801n);
        expect(await state(page), 'A watched stopping lead offers no second stop.').toMatchObject({ canStop: false });
        await noFresh(page, peer, peer.halt.calls, 'stop', undefined, 'The watched stopping lead is not stopped again.');
        await sendAgent(page, peer, { ...lead, state: AgentState.STOPPED, stopping: false, threadRevision: 11n }, 802n);
        await expect.poll(() => state(page)).toMatchObject({ canStop: false, canSend: false, canCancel: false });
        expect(peer.send.calls).toHaveLength(0);
        expect(peer.cancel.calls).toHaveLength(0);
      }, { machineState: presence === 'online' ? RunnerState.ONLINE : RunnerState.OFFLINE });
    });
  }

  await test.step('Send stays closed while a stop is pending, acknowledged and watched as idle and stopping', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, idle(10n), 800n, true);
      await openThread(page, peer, snapshot(10n, [goal, firstAnswer]));
      await bind(page);
      await setDraft(page, 'Written before the stop.');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true, canStop: true });

      await hold(page, stopAgent);
      await act(page, 'stop');
      const stop = await callAt(peer.halt.calls, 0, 'StopAgent of the idle lead');
      expect(stop.reply({})).toBe(true);
      await expect.poll(() => heldCount(page)).toBe(1);
      expect(await state(page)).toMatchObject({ canSend: false });
      await noFresh(page, peer, peer.send.calls, 'send', undefined, 'No send while the stop reply is pending.');

      await release(page);
      await replied(page, peer, stopAgent, 1);
      expect(await state(page)).toMatchObject({ canSend: false });
      await noFresh(page, peer, peer.send.calls, 'send', undefined, 'No send after the stop is acknowledged.');

      await sendAgent(page, peer, { ...idle(10n), stopping: true }, 801n);
      expect(await view(page)).toMatchObject({ ready: true });
      expect(await state(page)).toMatchObject({ canSend: false });
      await noFresh(page, peer, peer.send.calls, 'send', undefined, 'No send to an idle lead watched as stopping.');
      expect(await draftIs(page, 'Written before the stop.'), 'The draft stays while the lead stops.').toBe(true);
    });
  });
});

actionTest('lead actions replay the original requests', async ({ page, withPeer }) => {
  const encoder = new TextEncoder();
  const prefix = '  "手" \\ tab\t\n';
  const suffix = '\n  ';
  const legal = prefix + 'a'.repeat(32_768 - encoder.encode(prefix + suffix).length) + suffix;
  expect(encoder.encode(legal).length).toBe(32_768);

  await test.step('A lost send replays its original body and key while the lead is busy and its machine is offline', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, idle(10n), 800n, true);
      await openThread(page, peer, snapshot(10n, [goal, firstAnswer]));
      await bind(page);
      await setDraft(page, legal);
      await expect.poll(() => state(page)).toMatchObject({ canSend: true });
      await hold(page, sendMessage, true);
      await act(page, 'send');
      const original = await callAt(peer.send.calls, 0, 'SendMessage at the decoded byte limit');
      expect(original.body.agentId).toBe(lead.id);
      expect(original.body.text === legal, 'The 32,768-byte message reached the server verbatim.').toBe(true);
      expect(original.commitReply({ turn: 3n })).toBe(true);
      await expect.poll(() => heldCount(page)).toBe(1);

      await sendThread(page, peer, saved(user(3n, 11n, 'The accepted message.')), 11n);
      await sendAgent(page, peer, working(3n, 11n), 801n);
      await sendMachine(page, peer, RunnerState.OFFLINE);
      await release(page);
      await lost(page, peer, sendMessage);
      await expect.poll(() => state(page), { message: 'The unresolved send can be replayed but not sent fresh.' })
        .toMatchObject({ canSend: false, replay: { send: true, cancel: false, stop: false } });

      await act(page, 'replay', 'send');
      const replay = await callAt(peer.send.calls, 1, 'Replay of the lost SendMessage');
      expect(replay.requestKey, 'The replay reuses the original key.').toBe(original.requestKey);
      expect(replay.body.agentId).toBe(lead.id);
      expect(replay.body.text === legal, 'The replay sends the original text.').toBe(true);
      await expect.poll(() => replay.replayed, { message: 'The server answered the replay from its receipt.' }).toBe(true);
      await replied(page, peer, sendMessage, 1);
      await expect.poll(() => state(page), { message: 'The original receipt resolves the send.' })
        .toMatchObject({ replay: { send: false } });
      expect(peer.send.calls).toHaveLength(2);

      await sendMachine(page, peer, RunnerState.ONLINE);
      await sendThread(page, peer, saved(answer(4n, 12n, 'The answer to the long message.', 3n)), 12n);
      await sendAgent(page, peer, idle(12n), 802n);
      await setDraft(page, legal + 'x');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true });
      await act(page, 'send');
      const over = await callAt(peer.send.calls, 2, 'SendMessage one decoded byte over the limit');
      expect(over.body.text === legal + 'x', 'The over-limit message reached the server verbatim.').toBe(true);
      expect(over.requestKey).not.toBe(original.requestKey);
      expect(over.refuse(new ConnectError(invalidMessage, Code.InvalidArgument))).toBe(true);
      await expect.poll(() => toasts(page), { message: 'The fixed refusal is shown.' }).toContain(invalidMessage);
      expect(await draftIs(page, legal + 'x'), 'The refused draft is kept verbatim.').toBe(true);
      expect(await state(page)).toMatchObject({ replay: { send: false } });
    });
  });

  await test.step('A lost cancellation replays its own turn beyond the safe Number range', async () => {
    await withPeer(async (peer) => {
      const turn = 9_007_199_254_740_993n;
      const successor = turn + 1n;
      await sendAgent(page, peer, working(turn, 20n), 800n, true);
      await openThread(page, peer, snapshot(20n, [goal, user(turn, 20n, 'A long turn.')]));
      await bind(page);
      await expect.poll(() => state(page)).toMatchObject({ cancelTurn: turn, canCancel: true });

      await hold(page, cancelReply, true);
      await act(page, 'cancel', turn);
      const original = await callAt(peer.cancel.calls, 0, 'CancelReply of the displayed turn');
      expect(original.body.agentId).toBe(lead.id);
      expect(original.body.turn, 'The cancellation names the exact displayed turn.').toBe(turn);
      expect(original.commitReply({})).toBe(true);
      await expect.poll(() => heldCount(page)).toBe(1);

      await sendThread(page, peer, saved(user(successor, 21n, 'The successor turn.')), 21n);
      await sendAgent(page, peer, working(successor, 21n), 801n);
      await expect.poll(() => state(page)).toMatchObject({ cancelTurn: successor });
      await release(page);
      await lost(page, peer, cancelReply);
      await expect.poll(() => state(page)).toMatchObject({ replay: { cancel: true } });

      await act(page, 'replay', 'cancel');
      const replay = await callAt(peer.cancel.calls, 1, 'Replay of the lost CancelReply');
      expect(replay.requestKey, 'The replay reuses the original key.').toBe(original.requestKey);
      expect(replay.body.agentId).toBe(lead.id);
      expect(replay.body.turn, 'The replay keeps the turn captured at the click.').toBe(turn);
      await expect.poll(() => replay.replayed).toBe(true);
      await replied(page, peer, cancelReply, 1);
      await expect.poll(() => state(page)).toMatchObject({ replay: { cancel: false }, cancelTurn: successor, canCancel: true });

      await act(page, 'cancel', successor);
      const fresh = await callAt(peer.cancel.calls, 2, 'CancelReply of the successor turn');
      expect(fresh.body.turn, 'A fresh cancellation names its own displayed turn.').toBe(successor);
      expect(fresh.requestKey, 'A fresh cancellation uses a new key.').not.toBe(original.requestKey);
      expect(fresh.reply({})).toBe(true);
      expect(fresh.replayed).toBe(false);
      await replied(page, peer, cancelReply, 2);
    });
  });

  await test.step('A lost stop replays after the lead became final and its machine went offline', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, idle(10n), 800n, true);
      await openThread(page, peer, snapshot(10n, [goal, firstAnswer]));
      await bind(page);
      await expect.poll(() => state(page)).toMatchObject({ canStop: true });

      await hold(page, stopAgent, true);
      await act(page, 'stop');
      const original = await callAt(peer.halt.calls, 0, 'StopAgent of the idle lead');
      expect(original.body).toMatchObject({ agentId: lead.id });
      expect(original.commitReply({})).toBe(true);
      await expect.poll(() => heldCount(page)).toBe(1);

      await sendAgent(page, peer, { ...idle(10n), stopping: true }, 801n);
      await sendAgent(page, peer, { ...lead, state: AgentState.STOPPED, stopping: false, threadRevision: 11n }, 802n);
      await sendMachine(page, peer, RunnerState.OFFLINE);
      await release(page);
      await lost(page, peer, stopAgent);
      await expect.poll(() => state(page)).toMatchObject({ canStop: false, replay: { stop: true } });

      await act(page, 'replay', 'stop');
      const replay = await callAt(peer.halt.calls, 1, 'Replay of the lost StopAgent');
      expect(replay.requestKey, 'The replay reuses the original key.').toBe(original.requestKey);
      expect(replay.body).toMatchObject({ agentId: lead.id });
      await expect.poll(() => replay.replayed).toBe(true);
      await replied(page, peer, stopAgent, 1);
      await expect.poll(() => state(page)).toMatchObject({ replay: { stop: false } });
      expect(peer.halt.calls).toHaveLength(2);
    });
  });
});

actionTest('reply handling preserves newer drafts', async ({ page, withPeer }) => {
  const others = [idle(10n, otherLead)];

  await test.step('An accepted send keeps a draft edited from A to B and back to A', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, idle(10n), 800n, true, others);
      await openThread(page, peer, snapshot(10n, [goal, firstAnswer]));
      await bind(page);
      await setDraft(page, 'Draft A.');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true });
      await hold(page, sendMessage);
      await act(page, 'send');
      const call = await callAt(peer.send.calls, 0, 'SendMessage of draft A');
      expect(call.reply({ turn: 3n })).toBe(true);
      await expect.poll(() => heldCount(page)).toBe(1);
      await setDraft(page, 'Draft B.');
      await setDraft(page, 'Draft A.');
      await release(page);
      await replied(page, peer, sendMessage, 1);
      expect(await draftIs(page, 'Draft A.'), 'The success leaves the newer edit, although its text is equal.').toBe(true);
      await sendThread(page, peer, saved(user(3n, 11n, 'Draft A.')), 11n);
      await sendAgent(page, peer, working(3n, 11n), 801n);
      await expect.poll(() => state(page)).toMatchObject({ draft: 'Draft A.', cancelTurn: 3n });
      expect(await toasts(page)).toEqual([]);
      expect(await hash(page)).toBe('');
    });
  });

  await test.step('A refusal held across a remount of the same lead leaves the new draft and shows nothing', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, idle(10n), 800n, true, others);
      await openThread(page, peer, snapshot(10n, [goal, firstAnswer]));
      await mount(page);
      await setDraft(page, 'Refused while mounted.');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true });
      await act(page, 'send');
      const current = await callAt(peer.send.calls, 0, 'SendMessage from the mounted composer');
      expect(current.refuse(new ConnectError(invalidMessage, Code.InvalidArgument))).toBe(true);
      await expect.poll(() => toasts(page), { message: 'A current refusal shows its fixed sentence.' }).toContain(invalidMessage);
      expect(await draftIs(page, 'Refused while mounted.'), 'A current refusal keeps the draft.').toBe(true);
      await page.clock.runFor(4000);
      await expect.poll(() => toasts(page)).toEqual([]);

      await setDraft(page, 'Refused after the remount.');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true });
      await hold(page, sendMessage);
      await act(page, 'send');
      const held = await callAt(peer.send.calls, 1, 'SendMessage before the remount');
      expect(held.refuse(new ConnectError(invalidMessage, Code.InvalidArgument))).toBe(true);
      await expect.poll(() => heldCount(page)).toBe(1);
      await page.evaluate(() => window.agentActionsProbe.unmount());
      await mount(page);
      await setDraft(page, 'Written after the remount.');
      await release(page);
      await replied(page, peer, sendMessage, 2);
      expect(await draftIs(page, 'Written after the remount.'), 'The obsolete refusal leaves the new draft.').toBe(true);
      expect(await toasts(page), 'The obsolete refusal shows no feedback.').toEqual([]);
      expect(await hash(page)).toBe('');
      expect(peer.send.calls).toHaveLength(2);
    });
  });

  for (const change of ['lead', 'session', 'server'] as const) {
    for (const outcome of ['success', 'refusal'] as const) {
      await test.step(`A ${outcome} held across a ${change} change leaves the new draft and shows nothing`, async () => {
        await withPeer(async (peer, rig) => {
          await sendAgent(page, peer, idle(10n), 800n, true, others);
          await openThread(page, peer, snapshot(10n, [goal, firstAnswer]));
          await mount(page);
          await setDraft(page, 'The original draft.');
          await expect.poll(() => state(page)).toMatchObject({ canSend: true });
          await hold(page, sendMessage);
          await act(page, 'send');
          const call = await callAt(peer.send.calls, 0, 'SendMessage before the ' + change + ' change');
          expect(outcome === 'success' ? call.reply({ turn: 3n })
            : call.refuse(new ConnectError(invalidMessage, Code.InvalidArgument))).toBe(true);
          await expect.poll(() => heldCount(page)).toBe(1);

          let current = peer;
          let selectedLead = lead.id;
          await page.evaluate(() => {
            window.agentActionsProbe.unmount();
            window.agentActionsProbe.closeThread();
          });
          if (change === 'lead') {
            selectedLead = otherLead.id;
          } else if (change === 'session') {
            await page.evaluate(() => window.agentActionsProbe.signOut());
            expect(await page.evaluate(() => window.agentActionsProbe.signIn())).toBe('in');
            await prime(peer, 1);
            await sendAgent(page, peer, idle(10n), 900n, true, others);
          } else {
            current = await rig.secondPeer();
            await page.evaluate((origin) => window.agentActionsProbe.reconnect(origin), current.origin);
            await prime(current, 0);
            await sendAgent(page, current, idle(10n), 800n, true, others);
          }
          await openThread(page, current, snapshot(10n, [goal, firstAnswer]), selectedLead);
          await mount(page, selectedLead);
          await setDraft(page, 'The newer draft.');
          const shown = await toasts(page);
          await release(page);
          await expect.poll(() => page.evaluate((path) => window.agentActionsProbe.delivered(path), path(sendMessage)))
            .toBe(1);
          await settle(page, current);
          expect(await draftIs(page, 'The newer draft.'), 'The obsolete reply leaves the new draft.').toBe(true);
          expect(await toasts(page), 'The obsolete reply shows no feedback.').toEqual(shown);
          expect(await hash(page), 'The obsolete reply does not navigate.').toBe('');
          expect(peer.send.calls).toHaveLength(1);
          if (current !== peer) expect(current.send.calls).toHaveLength(0);
        });
      });
    }
  }

  await test.step('A current expired action returns to Login', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, idle(10n), 800n, true, others);
      await openThread(page, peer, snapshot(10n, [goal, firstAnswer]));
      await mount(page);
      await setDraft(page, 'Sent as the session ends.');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true });
      await act(page, 'send');
      const call = await callAt(peer.send.calls, 0, 'SendMessage when the session has expired');
      expect(call.refuse(new ConnectError(signInAgain, Code.Unauthenticated))).toBe(true);
      await expect.poll(() => page.evaluate(() => window.agentActionsProbe.session()),
        { message: 'The expired action ends the session through the shared expiry boundary.' })
        .toEqual({ status: 'expired', current: false });
      expect(await toasts(page), 'The sign-in reply causes a transition, not feedback.').not.toContain(signInAgain);
      expect(peer.send.calls).toHaveLength(1);
    });
  });
});

// Issue 1784: a latch also ends when the server's history goes back below the action it waits for.
actionTest('lead latches end after a restore without their evidence', async ({ page, withPeer }) => {
  await test.step('An accepted send ends its latch when a new thread snapshot replaces the one it was set on', async () => {
    await withPeer(async (peer) => {
      const window = snapshot(10n, [goal, firstAnswer]);
      await sendAgent(page, peer, idle(10n), 800n, true);
      await openThread(page, peer, window);
      await bind(page);
      await setDraft(page, 'Sent before the restore.');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true });
      await act(page, 'send');
      const call = await callAt(peer.send.calls, 0, 'SendMessage before the restore');
      expect(call.reply({ turn: 3n })).toBe(true);
      await replied(page, peer, sendMessage, 1);
      await setDraft(page, 'Written after the acknowledgement.');
      expect(await state(page), 'The latch holds until the watches show the accepted turn.').toMatchObject({ canSend: false });

      // The restored server has no turn 3: its thread and its lead are as they were before the send.
      const attempt = peer.threads.attempts.length - 1;
      peer.threads.attempts[attempt]!.send(Code.Unavailable);
      await expect.poll(() => view(page)).toMatchObject({ ready: false });
      await page.clock.runFor(1000);
      await expect.poll(() => peer.threads.attempts.length).toBe(attempt + 2);
      peer.threads.attempts[attempt + 1]!.send(window);
      await expect.poll(() => view(page)).toMatchObject({ ready: true, revision: 10n });
      await expect.poll(() => state(page), { message: 'The replaced thread ends the latch of the send.' })
        .toMatchObject({ draft: 'Written after the acknowledgement.', canSend: true });
    });
  });

  await test.step('An acknowledged stop ends its latch when the lead falls below the revision of the stop', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, working(3n, 12n), 800n, true);
      await openThread(page, peer, snapshot(12n, [goal, firstAnswer, user(3n, 12n, 'A working turn.')]));
      await bind(page);
      await expect.poll(() => state(page)).toMatchObject({ canStop: true });
      await act(page, 'stop');
      const call = await callAt(peer.halt.calls, 0, 'StopAgent before the restore');
      expect(call.reply({})).toBe(true);
      await replied(page, peer, stopAgent, 1);
      expect(await state(page), 'The acknowledged stop keeps its latch.').toMatchObject({ canStop: false });

      await sendAgent(page, peer, idle(11n), 801n);
      await expect.poll(() => state(page), { message: 'A lead below the revision of the stop ends its latch.' })
        .toMatchObject({ showStop: true, canStop: true });
    });
  });
});

// Review today-website, finding m1: another view of the lead opens its own thread, and that thread's snapshot is
// not a restore of the thread on which a latch was set.
actionTest('lead latches survive a change of view', async ({ page, withPeer }) => {
  // As on a screen, the new view binds its actions before its thread's first snapshot arrives.
  const reopen = async (peer: Peer, frame: Frame, revision: bigint) => {
    await page.evaluate(() => window.agentActionsProbe.closeThread());
    await openThread(page, peer, undefined);
    await bind(page);
    await sendThread(page, peer, frame, revision);
    await expect.poll(() => view(page)).toMatchObject({ ready: true });
    // The latches are released on a watch's delivery: a frame about another lead runs that release on the new view.
    await sendAgent(page, peer, idle(4n, otherLead), 850n);
  };

  await test.step('A stop acknowledged after another view of the lead opened keeps its latch', async () => {
    await withPeer(async (peer) => {
      const window = snapshot(12n, [goal, firstAnswer, user(3n, 12n, 'A working turn.')]);
      await sendAgent(page, peer, working(3n, 12n), 800n, true);
      await openThread(page, peer, window);
      await bind(page);
      await expect.poll(() => state(page)).toMatchObject({ canStop: true });
      await hold(page, stopAgent);
      await act(page, 'stop');
      const call = await callAt(peer.halt.calls, 0, 'StopAgent from the first view');
      expect(call.reply({})).toBe(true);

      await reopen(peer, window, 12n);
      await release(page);
      await replied(page, peer, stopAgent, 1);
      expect(await state(page), 'The stop keeps its latch in the view opened before the reply.').toMatchObject({ canStop: false });
      await noFresh(page, peer, peer.halt.calls, 'stop', undefined, 'The acknowledged stop is not sent again.');
      await sendAgent(page, peer, { ...working(3n, 12n), stopping: true }, 801n);
      expect(await state(page)).toMatchObject({ canStop: false });
    });
  });

  await test.step('An accepted send keeps its latch when another view of the lead opens before the turn shows', async () => {
    await withPeer(async (peer) => {
      const window = snapshot(10n, [goal, firstAnswer]);
      await sendAgent(page, peer, idle(10n), 800n, true);
      await openThread(page, peer, window);
      await bind(page);
      await setDraft(page, 'Sent before the change of view.');
      await act(page, 'send');
      const call = await callAt(peer.send.calls, 0, 'SendMessage from the first view');
      expect(call.reply({ turn: 3n })).toBe(true);
      await replied(page, peer, sendMessage, 1);

      await reopen(peer, window, 10n);
      await setDraft(page, 'Written in the second view.');
      await settle(page, peer);
      expect(await state(page), 'The second view keeps the latch of the accepted send.').toMatchObject({ canSend: false });
      await noFresh(page, peer, peer.send.calls, 'send', undefined, 'No second send before the watch shows the accepted turn.');

      await sendThread(page, peer, saved(user(3n, 11n, 'Sent before the change of view.')), 11n);
      await expect.poll(() => state(page), { message: 'The latch ends once the second view shows the accepted turn.' })
        .toMatchObject({ draft: 'Written in the second view.', canSend: true });
    });
  });
});

actionTest('issue 1785: two guards of the lead actions', async ({ page, withPeer }) => {
  await test.step('An agent record ahead of the shown thread opens no fresh send and no cancel', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, idle(10n), 800n, true);
      const window = [goal, firstAnswer];
      await openThread(page, peer, snapshot(10n, window));
      await bind(page);
      await setDraft(page, 'Message for the shown record.');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true });

      // The agents watch moves to a working turn that the thread has not shown yet.
      await sendAgent(page, peer, working(3n, 11n), 801n);
      await expect.poll(() => state(page), { message: 'Send and Cancel close while the thread lags the agent record.' })
        .toMatchObject({ canSend: false, canCancel: false });
      await noFresh(page, peer, peer.send.calls, 'send', undefined, 'No fresh SendMessage while the thread lags.');
      await noFresh(page, peer, peer.cancel.calls, 'cancel', 3n, 'No fresh CancelReply while the thread lags.');

      await sendThread(page, peer, saved(user(3n, 11n, 'The turn the agent record named.')), 11n);
      await expect.poll(() => state(page), { message: 'The thread that shows the current record opens both again.' })
        .toMatchObject({ canSend: true, cancelTurn: 3n, canCancel: true });
    });
  });

  await test.step('A lost send whose first attempt is more than 23 hours old offers no replay and makes no call', async () => {
    await withPeer(async (peer) => {
      await sendAgent(page, peer, idle(10n), 800n, true);
      await openThread(page, peer, snapshot(10n, [goal, firstAnswer]));
      await bind(page);
      await setDraft(page, 'A message whose reply is lost.');
      await expect.poll(() => state(page)).toMatchObject({ canSend: true });
      await hold(page, sendMessage, true);
      await act(page, 'send');
      const original = await callAt(peer.send.calls, 0, 'SendMessage whose reply is lost');
      expect(original.commitReply({ turn: 3n })).toBe(true);
      await expect.poll(() => heldCount(page)).toBe(1);
      await sendThread(page, peer, saved(user(3n, 11n, 'The accepted message.')), 11n);
      await sendAgent(page, peer, working(3n, 11n), 801n);
      await release(page);
      await lost(page, peer, sendMessage);
      await expect.poll(() => state(page), { message: 'Inside the window the lost send can be replayed.' })
        .toMatchObject({ replay: { send: true } });

      const pageNow = await page.evaluate(() => Date.now());
      await page.clock.setSystemTime(pageNow + 23 * 60 * 60 * 1000 + 60_000);
      expect(await state(page), 'Beyond 23 hours the lost send offers no replay.').toMatchObject({ replay: { send: false } });
      await act(page, 'replay', 'send');
      await settle(page, peer);
      expect(peer.send.calls, 'Beyond 23 hours a replay makes no call.').toHaveLength(1);
    });
  });
});
