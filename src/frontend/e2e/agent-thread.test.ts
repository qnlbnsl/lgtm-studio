import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code } from '@connectrpc/connect';
import {
  AgentFailureReason, AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind,
  ToolStatus, type AgentSchema, type ThreadItemSchema, type WatchThreadResponseSchema,
} from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, test, type Page } from '@playwright/test';
import { controlledAgentWatch, holdDelivery, serveAgentProbe, serveAgentServer } from './support/agent-server';
import { controlledWatch } from './support/repository-server';
import type {} from './support/agent-thread.probe';

type AgentInput = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
type Frame = MessageInitShape<typeof WatchThreadResponseSchema>;

const entry = fileURLToPath(new URL('./support/agent-thread.probe.ts', import.meta.url));
const machine = { id: 'thread-machine', name: 'Thread machine', state: RunnerState.ONLINE };
const folder = { id: 'thread-folder', runnerId: machine.id, resolvedPath: '/fixture/thread' };
const repository = { id: 'thread-repo', name: 'Thread repository', mainBranch: 'main', folders: [folder] };
const lead = { id: 'thread-lead', projectId: 'thread-project', runnerId: machine.id, role: AgentRole.PROJECT_LEAD,
  harness: 'claude', name: 'Thread lead', holdsFolder: true };
const otherLead = { ...lead, id: 'other-lead', projectId: 'other-project' };
const projects = [lead, otherLead].map((agent) => ({
  id: agent.projectId, leadAgentId: agent.id, runnerId: machine.id, repositoryId: repository.id,
  folderId: folder.id, name: agent.name, goal: 'A fixture goal',
}));

const position = (value: bigint) => ({ value });
const snapshot = (threadRevision: bigint, items: Item[] = [], hasOlderItems = false, feedPosition = 500n): Frame =>
  ({ change: { case: 'all', value: { threadRevision, items, hasOlderItems } }, position: position(feedPosition) });
const saved = (item: Item, feedPosition: bigint): Frame =>
  ({ change: { case: 'saved', value: item }, position: position(feedPosition) });
const answer = (number: bigint, threadRevision: bigint, text: string, turn = 1n): Item =>
  ({ number, turn, threadRevision, kind: ThreadItemKind.AGENT, content: { case: 'text', value: text } });
const goal = { ...answer(1n, 9n, 'A fixture goal'), kind: ThreadItemKind.USER };
const tool = (threadRevision: bigint, status: ToolStatus, title: string): Item =>
  ({ number: 3n, turn: 1n, threadRevision, kind: ThreadItemKind.TOOLS, content: { case: 'tool', value: { title, status } } });
const note = (number: bigint, threadRevision: bigint, kind: ThreadNoteKind): Item =>
  ({ number, turn: 1n, threadRevision, kind: ThreadItemKind.NOTE, content: { case: 'note', value: { kind } } });

async function serveThreadPeer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const machines = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projectWatch = controlledAgentWatch(ProjectService.method.watchProjects);
  const choices = controlledAgentWatch(AgentService.method.watchHarnessChoices);
  const threads = controlledWatch<Frame>();
  const selected: string[] = [];
  const initialThreads = new Map<string, Frame>();
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const watch of [agents, machines, repositories, projectWatch, choices]) watch.register(router);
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
    },
  });

  return { ...server, agents, machines, repositories, projectWatch, choices, threads, selected, initialThreads };
}

type Peer = Awaited<ReturnType<typeof serveThreadPeer>>;
const threadTest = test.extend<{ withPeer: (scenario: (peer: Peer) => Promise<void>) => Promise<void> }>({
  withPeer: async ({ page }, use) => {
    const site = await serveAgentProbe(entry);
    try {
      await page.clock.install();
      await page.addInitScript({ content: `window.holdAgentThreadDelivery = (${holdDelivery.toString()});` });
      await use(async (scenario) => {
        const peer = await serveThreadPeer(site.origin);
        const route = '**/*';
        await page.route(route, (request) => [site.origin, peer.origin].includes(new URL(request.request().url()).origin)
          ? request.continue() : request.abort());
        try {
          await page.goto(site.origin);
          await page.evaluate((origin) => window.agentThreadProbe.connectTo(origin), peer.origin);
          await expect.poll(() => [peer.agents, peer.machines, peer.repositories, peer.projectWatch, peer.choices]
            .map(({ attempts }) => attempts.length)).toEqual([1, 1, 1, 1, 1]);
          peer.machines.attempts[0]!.send({ change: { case: 'all', value: { runners: [machine] } } });
          peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
          peer.projectWatch.attempts[0]!.send({ change: { case: 'all', value: { projects } } });
          peer.choices.attempts[0]!.send({ change: { case: 'all', value: { choices: [] } } });
          await scenario(peer);
        } finally {
          try {
            if (!page.isClosed()) await page.evaluate(() => window.agentThreadProbe?.stop());
          } finally {
            await page.unroute(route);
            await peer.stop();
          }
        }
      });
    } finally {
      await site.stop();
    }
  },
});

const read = (page: Page) => page.evaluate(() => window.agentThreadProbe.read());
const observations = (page: Page) => page.evaluate(() => window.agentThreadProbe.observations);
const currentAgent = (page: Page, id = lead.id) => page.evaluate((id) => window.agentThreadProbe.currentAgent(id), id);
const deliveryCount = (page: Page) => page.evaluate(() => window.agentThreadProbe.delivered());
const hold = (page: Page) => page.evaluate(() => window.agentThreadProbe.hold());
const release = (page: Page) => page.evaluate(() => window.agentThreadProbe.release());

async function openThread(page: Page, peer: Peer, frame: Frame, id = lead.id) {
  peer.initialThreads.set(id, frame);
  await page.evaluate((id) => window.agentThreadProbe.open(id), id);
}

async function sendThread(page: Page, peer: Peer, frame: Frame, attempt = 0) {
  const delivered = await deliveryCount(page);
  peer.threads.attempts[attempt]!.send(frame);
  await expect.poll(() => deliveryCount(page), { message: 'The decoded thread frame reached the delivery bridge.' })
    .toBe(delivered + 1);
}

async function sendAgent(page: Page, peer: Peer, agent: AgentInput, sequence: bigint, snapshot = false, attempt = 0) {
  peer.agents.attempts[attempt]!.send({
    change: snapshot ? { case: 'all', value: { agents: [agent] } } : { case: 'saved', value: agent },
    position: position(sequence),
  });
  await expect.poll(() => currentAgent(page), { message: 'The Agent record reached the current collection.' }).toMatchObject(agent);
}

async function retryThread(page: Page, peer: Peer, attempt: number) {
  peer.threads.attempts[attempt]!.send(Code.Aborted);
  await expect.poll(() => read(page)).toMatchObject({ ready: false });
  await page.clock.runFor(1000);
  await expect.poll(() => peer.threads.attempts.length).toBe(attempt + 2);
}

threadTest('thread projects ordered evidence', async ({ page, withPeer }) => {
  await test.step('Idle waits for the delivery stamp even when the answer already contains its final text', async () => {
    await withPeer(async (peer) => {
      const working = { ...lead, state: AgentState.WORKING, activeTurn: 1n, threadRevision: 10n };
      await sendAgent(page, peer, working, 800n, true);
      await openThread(page, peer, snapshot(10n, [goal, answer(2n, 10n, 'The')]));
      await expect.poll(() => read(page), { message: 'The initial thread publishes the eligible Working lead.' })
        .toMatchObject({ revision: 10n, ready: true, agent: working });
      expect(peer.selected).toEqual([lead.id]);

      const idle = { ...lead, state: AgentState.IDLE, threadRevision: 13n };
      await sendAgent(page, peer, idle, 990n);
      expect(await read(page)).toMatchObject({ revision: 10n, ready: false, agent: working });

      const complete = answer(2n, 11n, 'The complete answer.');
      await sendThread(page, peer, saved(complete, 900n));
      expect(await read(page)).toMatchObject({ revision: 11n, ready: false, agent: working, items: [goal, complete] });

      const call = tool(12n, ToolStatus.COMPLETED, 'Read the checkout');
      await sendThread(page, peer, saved(call, 930n));
      expect(await read(page)).toMatchObject({ revision: 12n, ready: false, agent: working, items: [goal, complete, call] });

      const ending = { ...complete, threadRevision: 13n };
      await sendThread(page, peer, saved(ending, 990n));
      expect(await read(page)).toMatchObject({
        revision: 13n, ready: true, agent: { ...idle, activeTurn: undefined }, items: [goal, ending, call],
      });

      const stoppedNote = note(4n, 14n, ThreadNoteKind.AGENT_STOPPED);
      const stopping = { ...idle, stopping: true };
      await sendAgent(page, peer, stopping, 991n);
      const stopped = { ...lead, state: AgentState.STOPPED, stopping: false, threadRevision: 14n };
      await sendAgent(page, peer, stopped, 992n);
      expect(await read(page)).toMatchObject({ revision: 13n, ready: false, agent: stopping });
      await sendThread(page, peer, saved(stoppedNote, 992n));
      expect(await read(page)).toMatchObject({ ready: true, agent: stopped, items: [goal, ending, call, stoppedNote] });
    });
  });

  await test.step('A fast first turn works in reverse delivery order and preserves adjacent large revisions', async () => {
    await withPeer(async (peer) => {
      const big = 9_007_199_254_740_992n;
      const starting = { ...lead, state: AgentState.STARTING, threadRevision: big };
      await sendAgent(page, peer, starting, 800n, true);
      await openThread(page, peer, snapshot(big));
      await expect.poll(() => read(page)).toMatchObject({ revision: big, ready: true, items: [], agent: starting });

      const working = { ...lead, state: AgentState.WORKING, activeTurn: big, threadRevision: big + 1n };
      await sendAgent(page, peer, working, 801n);
      expect(await read(page)).toMatchObject({ revision: big, ready: false, items: [], agent: starting });

      const bigGoal = { ...goal, number: big, turn: big, threadRevision: big + 1n };
      await sendThread(page, peer, saved(bigGoal, 801n));
      expect(await read(page)).toMatchObject({ revision: big + 1n, ready: true, agent: working });
      const quickAnswer = answer(big + 1n, big + 2n, 'The whole first answer.', big);
      await sendThread(page, peer, saved(quickAnswer, 802n));
      expect(await read(page)).toMatchObject({ revision: big + 2n, ready: true, agent: working, items: [bigGoal, quickAnswer] });

      const stillWorking = { ...working, threadRevision: big + 2n };
      await sendAgent(page, peer, stillWorking, 802n);
      expect(await read(page)).toMatchObject({ ready: true, agent: stillWorking });
      const idle = { ...lead, state: AgentState.IDLE, threadRevision: big + 2n };
      await sendAgent(page, peer, idle, 803n);
      expect(await read(page)).toMatchObject({ ready: true, agent: { ...idle, activeTurn: undefined }, items: [bigGoal, quickAnswer] });

      const failed = { ...lead, state: AgentState.FAILED, threadRevision: big + 3n,
        failure: { beforeStart: false, reason: AgentFailureReason.MACHINE_REMOVED } };
      await sendAgent(page, peer, failed, 804n);
      expect(await read(page)).toMatchObject({ ready: false, agent: { ...idle, failure: undefined } });
      const failureNote = { ...note(big + 2n, big + 3n, ThreadNoteKind.AGENT_FAILED), turn: big };
      await sendThread(page, peer, saved(failureNote, 804n));
      expect(await read(page)).toMatchObject({ revision: big + 3n, ready: true, agent: failed, items: [bigGoal, quickAnswer, failureNote] });
    });
  });
});

threadTest('thread replaces and fences attempts', async ({ page, withPeer }) => {
  await withPeer(async (peer) => {
    const lateNumber = 9_007_199_254_740_992n;
    const early = answer(2n, 17n, 'The first item in this window.');
    const before = tool(18n, ToolStatus.IN_PROGRESS, 'Preparing the call');
    const late = answer(lateNumber, 19n, 'A later numbered item.');
    const idle = { ...lead, state: AgentState.IDLE, threadRevision: 19n };
    await sendAgent(page, peer, idle, 800n, true);
    await openThread(page, peer, snapshot(19n, [early, before, late], true));
    await expect.poll(() => read(page), { message: 'The first capped window supplies its exact items and cut flag.' })
      .toMatchObject({ revision: 19n, hasOlderItems: true, items: [early, before, late], ready: true, agent: idle });

    const after = { ...tool(21n, ToolStatus.COMPLETED, 'The complete tool title'), beganAt: { seconds: 1n } };
    const adjacent = answer(lateNumber + 1n, 20n, 'The adjacent numbered item.');
    await sendThread(page, peer, saved(adjacent, 501n));
    await sendThread(page, peer, saved(after, 502n));
    expect(await read(page)).toMatchObject({ revision: 21n, items: [early, after, late, adjacent] });
    await sendThread(page, peer, saved(answer(2n, 20n, 'Obsolete lower delivery.'), 503n));
    expect(await read(page)).toMatchObject({ revision: 21n, items: [early, after, late, adjacent] });

    await hold(page);
    await sendThread(page, peer, saved(answer(77n, 22n, 'Retired attempt marker.'), 504n));
    expect(await page.evaluate(() => window.agentThreadProbe.captured())).toBe(true);
    await retryThread(page, peer, 0);
    await sendThread(page, peer, saved(answer(78n, 90n, 'Uninitialized delta marker.'), 505n), 1);
    expect((await read(page))?.ready).toBe(false);
    expect((await read(page))?.items.map(({ number }) => number)).not.toContain(78n);
    await sendThread(page, peer, snapshot(22n, [], false, 506n), 1);
    expect.soft(await read(page)).toMatchObject({ revision: 22n, items: [], hasOlderItems: false, ready: true, agent: idle });
    expect.soft(await release(page), 'The decoded callback of the retired attempt is rejected.').toBe(false);
    expect(await read(page)).toMatchObject({ revision: 22n, items: [], hasOlderItems: false });

    await sendThread(page, peer, { change: { case: 'removedId', value: '77' }, position: position(601n) }, 1);
    await page.clock.runFor(1000);
    await expect.poll(() => peer.threads.attempts.length, { message: 'A reserved removal asks for a replacement window.' }).toBe(3);
    await sendThread(page, peer, snapshot(23n, [], false, 601n), 2);

    await hold(page);
    await sendThread(page, peer, saved(answer(79n, 24n, 'Closed handle marker.'), 602n), 2);
    expect(await page.evaluate(() => window.agentThreadProbe.captured())).toBe(true);
    await page.evaluate(() => window.agentThreadProbe.close());
    await expect.poll(() => peer.threads.attempts[2]!.aborted).toBe(true);

    const other = { ...otherLead, state: AgentState.FAILED, threadRevision: 2n,
      failure: { beforeStart: true, reason: AgentFailureReason.HISTORY_RESTORED } };
    peer.agents.attempts[0]!.send({ change: { case: 'saved', value: other }, position: position(801n) });
    const otherItem = { ...answer(1n, 1n, 'The newly selected thread.'), kind: ThreadItemKind.USER };
    const otherItems = [otherItem, note(2n, 2n, ThreadNoteKind.AGENT_FAILED)];
    await openThread(page, peer, snapshot(2n, otherItems), other.id);
    await expect.poll(() => read(page)).toMatchObject({ agent: other, ready: true, items: otherItems });
    expect(peer.selected).toEqual([lead.id, lead.id, lead.id, other.id]);
    expect(await release(page), 'The decoded callback of the closed handle is rejected.').toBe(false);
    expect(await read(page)).toMatchObject({ revision: 2n, agent: other, items: otherItems });
  });
});

// A tool outside the window can be the last save before the turn ends (review rv-int, finding 5).
threadTest('a save outside the window advances the revision that a later state waits for', async ({ page, withPeer }) => {
  await withPeer(async (peer) => {
    const inside = answer(2n, 30n, 'The first item in this window.');
    const working = { ...lead, state: AgentState.WORKING, activeTurn: 2n, threadRevision: 30n };
    await sendAgent(page, peer, working, 800n, true);
    await openThread(page, peer, snapshot(30n, [inside], true));
    await expect.poll(() => read(page)).toMatchObject({ revision: 30n, items: [inside], ready: true });

    await sendThread(page, peer, saved({ ...tool(31n, ToolStatus.COMPLETED, 'A tool outside the window'), number: 1n }, 501n));
    const idle = { ...lead, state: AgentState.IDLE, threadRevision: 31n };
    await sendAgent(page, peer, idle, 502n);
    expect(await read(page)).toMatchObject({ revision: 31n, items: [inside], ready: true, agent: { ...idle, activeTurn: undefined } });
  });
});

threadTest('thread rollback retires the old presentation', async ({ page, withPeer }) => {
  for (const order of ['Agent first', 'thread first'] as const) {
    await test.step(order, async () => {
      await withPeer(async (peer) => {
        const idle = { ...lead, state: AgentState.IDLE, threadRevision: 21n };
        const completed = [goal, answer(2n, 21n, 'Completed before the restore.'), tool(20n, ToolStatus.COMPLETED, 'Read before the restore')];
        const working = { ...lead, state: AgentState.WORKING, activeTurn: 1n, threadRevision: 3n };
        const restored = [{ ...goal, threadRevision: 1n }, answer(2n, 3n, 'Only this prefix survived.')];
        await sendAgent(page, peer, idle, 800n, true);
        await openThread(page, peer, snapshot(21n, completed));
        await expect.poll(() => read(page), { message: 'Idle and the completed answer are eligible before the restore.' })
          .toMatchObject({ revision: 21n, ready: true, agent: idle, items: completed });
        await hold(page);
        await sendThread(page, peer, saved(answer(3n, 22n, 'Pre-restore callback marker.'), 801n));
        expect(await page.evaluate(() => window.agentThreadProbe.captured())).toBe(true);

        if (order === 'Agent first') {
          peer.agents.attempts[0]!.send(Code.Aborted);
          await expect.poll(() => currentAgent(page)).toBeUndefined();
          await page.clock.runFor(1000);
          await expect.poll(() => peer.agents.attempts.length).toBe(2);
          await sendAgent(page, peer, working, 60n, true, 1);
          const awaiting = await read(page);
          expect(awaiting).toMatchObject({ ready: false });
          expect(awaiting?.agent?.state).not.toBe(AgentState.WORKING);
        }

        await retryThread(page, peer, 0);
        await sendThread(page, peer, snapshot(3n, restored), 1);
        await expect.poll(async () => (await observations(page)).some((view) => view?.revision === 3n)).toBe(true);
        const replacementViews = (await observations(page)).filter((view) => view?.revision === 3n);
        for (const view of replacementViews) {
          expect(view).toMatchObject({ items: restored });
          expect(view?.agent?.state).not.toBe(AgentState.IDLE);
          if (order === 'thread first') expect(view).toMatchObject({ ready: false, agent: undefined });
        }

        if (order === 'thread first') {
          await expect.poll(() => peer.agents.attempts.length).toBe(2);
          await expect.poll(() => peer.agents.attempts[0]!.aborted).toBe(true);
          expect(await read(page)).toMatchObject({ revision: 3n, ready: false, agent: undefined, items: restored });
          await sendAgent(page, peer, working, 60n, true, 1);
        }
        expect(await read(page)).toMatchObject({ revision: 3n, ready: true, agent: working, items: restored });
        expect(await release(page), 'The callback from before the restore is rejected.').toBe(false);
        expect(await read(page)).toMatchObject({ revision: 3n, ready: true, agent: working, items: restored });
        await page.clock.runFor(1000);
        expect(peer.agents.attempts).toHaveLength(2);
      });
    });
  }
});

async function retryAgent(page: Page, peer: Peer) {
  peer.agents.attempts[0]!.send(Code.Aborted);
  await expect.poll(() => currentAgent(page)).toBeUndefined();
  await page.clock.runFor(1000);
  await expect.poll(() => peer.agents.attempts.length).toBe(2);
}

threadTest('thread rollback retires the Agent attempt that backed the unchanged window', async ({ page, withPeer }) => {
  await withPeer(async (peer) => {
    const working = { ...lead, state: AgentState.WORKING, activeTurn: 1n, threadRevision: 2n };
    const restoredGoal = { ...goal, threadRevision: 1n };
    const retained = [restoredGoal, answer(2n, 21n, 'The full answer before the restore.')];
    const restored = [restoredGoal, answer(2n, 3n, 'The retained answer prefix.')];
    await sendAgent(page, peer, working, 800n, true);
    await openThread(page, peer, snapshot(21n, retained));
    await expect.poll(() => read(page)).toMatchObject({ revision: 21n, items: retained, agent: working, ready: true });

    await retryAgent(page, peer);
    expect(await read(page)).toMatchObject({ ready: false });
    await sendAgent(page, peer, working, 801n, true, 1);
    expect(await read(page)).toMatchObject({ revision: 21n, items: retained, agent: working, ready: true });

    await retryThread(page, peer, 0);
    await sendThread(page, peer, snapshot(3n, restored, false, 60n), 1);
    const replacement = { revision: 3n, items: restored, agent: undefined, ready: false };
    expect(await read(page), 'The restored thread withdraws the Agent that last backed the old window.').toMatchObject(replacement);
    await expect.poll(async () => (await observations(page)).find((view) => view?.revision === 3n)).toMatchObject(replacement);
    await expect.poll(() => peer.agents.attempts.length).toBe(3);
    await expect.poll(() => peer.agents.attempts[1]!.aborted).toBe(true);
    expect(await read(page)).toMatchObject(replacement);

    await sendAgent(page, peer, working, 61n, true, 2);
    expect(await read(page)).toMatchObject({ revision: 3n, items: restored, agent: working, ready: true });
  });
});

threadTest('Agent-first restore waits for a thread replacement at an intermediate revision', async ({ page, withPeer }) => {
  await withPeer(async (peer) => {
    const working = { ...lead, state: AgentState.WORKING, activeTurn: 1n, threadRevision: 10n };
    const idle = { ...lead, state: AgentState.IDLE, threadRevision: 13n };
    const restored = [goal, answer(2n, 13n, 'The first reply survived the restore.')];
    const retained = [
      ...restored,
      { ...answer(3n, 14n, 'A later message lost in the restore.', 3n), kind: ThreadItemKind.USER },
      answer(4n, 21n, 'A later reply lost in the restore.', 3n),
    ];
    await sendAgent(page, peer, working, 800n, true);
    await openThread(page, peer, snapshot(21n, retained));
    await expect.poll(() => read(page)).toMatchObject({ revision: 21n, items: retained, agent: working, ready: true });

    await retryAgent(page, peer);
    const observationsBeforeIdle = (await observations(page)).length;
    await sendAgent(page, peer, idle, 60n, true, 1);
    const pending = await read(page);
    expect.soft(pending?.agent?.state, 'The new Idle record waits for the replacement thread.').not.toBe(AgentState.IDLE);
    expect(pending, 'Exact-turn readiness stays withdrawn while the replacement thread is pending.').toMatchObject({ ready: false });

    await page.clock.runFor(1000);
    await expect.poll(() => peer.threads.attempts.length, { message: 'The Agent snapshot prompts a fresh thread watch.' }).toBe(2);
    const waitingViews = (await observations(page)).slice(observationsBeforeIdle);
    expect(waitingViews.some((view) => view?.agent?.state === AgentState.IDLE || view?.ready)).toBe(false);
    await sendThread(page, peer, snapshot(13n, restored, false, 60n), 1);
    await expect.poll(async () => (await observations(page)).find((view) => view?.revision === 13n))
      .toMatchObject({ revision: 13n, items: restored, agent: idle, ready: true });
  });
});

threadTest('empty Agent replacement withdraws the eligible lead in the next update', async ({ page, withPeer }) => {
  await withPeer(async (peer) => {
    const idle = { ...lead, state: AgentState.IDLE, threadRevision: 21n };
    const items = [goal, answer(2n, 21n, 'The last answer before the Agent watch reopened.')];
    await sendAgent(page, peer, idle, 800n, true);
    await openThread(page, peer, snapshot(21n, items));
    await expect.poll(() => read(page)).toMatchObject({ revision: 21n, items, agent: idle, ready: true });

    await retryAgent(page, peer);
    const omitted = () => page.evaluate(() => window.agentThreadProbe.agentOmissions);
    expect(await omitted()).toHaveLength(0);
    peer.agents.attempts[1]!.send({ change: { case: 'all', value: { agents: [] } }, position: position(60n) });
    await expect.poll(async () => (await omitted()).length).toBeGreaterThan(0);
    expect((await omitted())[0], 'The first update observing the empty Agent snapshot withdraws the lead.')
      .toMatchObject({ agent: undefined, ready: false });
  });
});
