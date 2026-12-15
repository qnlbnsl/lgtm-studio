import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  AgentFailureReason, AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind, ToolKind, ToolStatus,
  type AgentSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

// The tests of item 8 of the plan `go-s5-web-agents`: the transcript of a real lead.
// Every case runs in one browser tab. Each fresh peer is a new loopback server, as in `agent-views.spec.ts`.

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const machine = { id: 'transcript-machine', name: 'Transcript machine', state: ClientState.ONLINE, agentLimit: 3 };
const folder = { id: 'transcript-folder', clientId: machine.id, resolvedPath: '/fixture/transcript' };
const repository = { id: 'transcript-repository', name: 'Transcript repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'transcript-project', name: 'Transcript project', goal: 'Show the whole transcript of the lead.',
  leadAgentId: 'transcript-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id,
};
const lead = {
  id: project.leadAgentId, name: 'Transcript lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  clientId: machine.id, harness: 'claude', holdsFolder: true,
  startedAt: timestampFromMs(Date.UTC(2026, 10, 29, 9)),
};
const endResult = '/p/' + project.id + '/end-result';

// The fixed sentences that the contract and the plan's copy table name for the notes and reasons of item 8.
const promptRestored = "The machine's history was restored. This message may not have reached the agent.";
const cancelUnconfirmed = "The machine's history was restored before cancellation could be confirmed.";
const turnFailed = 'The agent errored before this turn could finish.';
const agentStopped = 'The agent stopped. Some output may be missing.';
const permissionRefused = "The agent's permission request was refused.";
const startRestored = "The machine's history was restored before the start could be confirmed.";
const notReported = 'The machine no longer reports this agent running.';

const idle = (threadRevision: bigint): Agent => ({ ...lead, state: AgentState.IDLE, threadRevision });
const working = (threadRevision: bigint, activeTurn: bigint): Agent =>
  ({ ...lead, state: AgentState.WORKING, threadRevision, activeTurn });
const said = (kind: ThreadItemKind, number: bigint, turn: bigint, value: string, threadRevision: bigint): Item =>
  ({ number, turn, threadRevision, kind, content: { case: 'text', value } });
const user = (number: bigint, turn: bigint, value: string, threadRevision: bigint) =>
  said(ThreadItemKind.USER, number, turn, value, threadRevision);
const answer = (number: bigint, turn: bigint, value: string, threadRevision: bigint) =>
  said(ThreadItemKind.AGENT, number, turn, value, threadRevision);
const tool = (number: bigint, turn: bigint, title: string, status: ToolStatus, threadRevision: bigint): Item =>
  ({ number, turn, threadRevision, kind: ThreadItemKind.TOOLS, content: { case: 'tool', value: { title, status } } });
const note = (number: bigint, turn: bigint, kind: ThreadNoteKind, threadRevision: bigint, subject?: string): Item => ({
  number, turn, threadRevision, kind: ThreadItemKind.NOTE,
  content: { case: 'note', value: subject === undefined ? { kind } : { kind, subject } },
});
const goal = user(1n, 1n, project.goal, 1n);

async function serveTranscriptPeer(pageOrigin: string) {
  const clients = controlledAgentWatch(ClientService.method.watchClients);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  const cancel = controlledAgentUnary(AgentService.method.cancelReply);
  const stop = controlledAgentUnary(AgentService.method.stopAgent);
  let choicesClosed = 0;
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: 1, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const endpoint of [clients, repositories, projects, agents, thread, send, cancel, stop]) endpoint.register(router);
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
        // The choices stream ends, so one loopback connection stays free for a write beside the five watches.
        choicesClosed++;
      });
    },
  });
  return {
    origin: server.origin, close: server.stop, clients, repositories, projects, agents, thread, send, cancel, stop,
    choicesClosed: () => choicesClosed,
  };
}

type Peer = Awaited<ReturnType<typeof serveTranscriptPeer>> & { bookmark: string };
const transcriptTest = test.extend<{ rig: { freshPeer(): Promise<Peer> } }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const peers: Peer[] = [];
    const allowed = new Set([web.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    try {
      await use({
        async freshPeer() {
          const peer = {
            ...await serveTranscriptPeer(web.origin),
            bookmark: web.origin + '/?visit=' + (peers.length + 1) + '#' + endResult,
          };
          allowed.add(peer.origin);
          peers.push(peer);
          // Seed the remembered server only in the document that opens this peer's bookmark.
          await page.addInitScript(({ bookmark, origin }) => {
            if (location.href === bookmark) localStorage.setItem('lgtm:server', origin);
          }, { bookmark: peer.bookmark, origin: peer.origin });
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
const sendButton = (page: Page) => region(page).getByRole('button', { name: 'Send', ...exact });
const cancelButton = (page: Page) => region(page).getByRole('button', { name: 'Stop this reply', ...exact });
const status = (page: Page, word: string) => region(page).getByText(word, exact);
const shows = (page: Page, word: string) => status(page, word).first();
const bell = (page: Page) => page.locator('.topbar button.bell');

async function openProject(page: Page, peer: Peer, agent: Agent) {
  // A new browser document opens the exact bookmark of the remembered peer.
  await page.goto(peer.bookmark);
  await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
  await expect.poll(() => [peer.clients, peer.repositories, peer.projects, peer.agents].map(({ attempts }) => attempts.length))
    .toEqual([1, 1, 1, 1]);
  await expect.poll(() => peer.choicesClosed()).toBeGreaterThan(0);
  peer.clients.attempts[0]!.send({ change: { case: 'all', value: { clients: [machine] } } });
  peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
  peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [agent] } } });
  await expect(toggle(page)).toBeVisible();
  if (await toggle(page).getAttribute('aria-pressed') === 'false') await toggle(page).click();
  await expect(region(page)).toBeVisible();
}

function saveAgent(peer: Peer, agent: Agent, attempt = 0) {
  peer.agents.attempts[attempt]!.send({ change: { case: 'saved', value: agent } });
}

async function threadAttempt(peer: Peer, index: number) {
  await expect.poll(() => peer.thread.calls.length, { message: 'One thread watch opens for the shown lead.' }).toBe(index + 1);
  expect(peer.thread.calls[index]!.body.agentId).toBe(lead.id);
  return peer.thread.attempts[index]!;
}

let feed = 1000n;
async function threadSnapshot(peer: Peer, index: number, threadRevision: bigint, items: Item[], hasOlderItems = false) {
  const attempt = await threadAttempt(peer, index);
  attempt.send({ change: { case: 'all', value: { threadRevision, items, hasOlderItems } }, position: { value: feed++ } });
}

function threadChange(peer: Peer, index: number, item: Item) {
  peer.thread.attempts[index]!.send({ change: { case: 'saved', value: item }, position: { value: feed++ } });
}

/** The text of the lead's column in document order, and where each given text starts in it. */
async function columnText(page: Page, texts: string[]) {
  return region(page).evaluate((column, texts) => {
    const all = column.textContent ?? '';
    return texts.map((text) => {
      const first = all.indexOf(text);
      return { text, at: first, count: first < 0 ? 0 : all.split(text).length - 1 };
    });
  }, texts);
}

/** Requires each text exactly once in the column, in the given order. */
async function inOrder(page: Page, texts: string[], message: string) {
  const found = await columnText(page, texts);
  for (const { text, count } of found) expect(count, message + ' The text appears once: ' + text).toBe(1);
  const positions = found.map(({ at }) => at);
  expect(positions, message).toEqual([...positions].sort((a, b) => a - b));
}

async function frames(page: Page, count = 4) {
  await page.evaluate((count) => new Promise<void>((done) => {
    const next = (left: number) => left ? requestAnimationFrame(() => next(left - 1)) : done();
    next(count);
  }), count);
}

interface Reading {
  found: boolean; top: number; height: number; client: number; fromEnd: number;
  scrollWidth: number; clientWidth: number; textInside: boolean; pageInside: boolean;
}

/** Reads the scrolling box of the transcript: the outermost vertical scroller in the column that holds the marker. */
async function reading(page: Page, marker: string, wide?: string): Promise<Reading> {
  return region(page).evaluate((column, { marker, wide }) => {
    const box = [column, ...Array.from(column.querySelectorAll<HTMLElement>('*'))].find((element) => {
      const style = getComputedStyle(element);
      return /(auto|scroll)/.test(style.overflowY) && element.scrollHeight > element.clientHeight + 1
        && (element.textContent ?? '').includes(marker);
    });
    if (!box) {
      return { found: false, top: 0, height: 0, client: 0, fromEnd: 0, scrollWidth: 0, clientWidth: 0, textInside: false, pageInside: false };
    }
    let textInside = true;
    if (wide) {
      const walker = document.createTreeWalker(box, NodeFilter.SHOW_TEXT);
      const outer = box.getBoundingClientRect();
      let seen = false;
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        if (!(node.nodeValue ?? '').includes(wide)) continue;
        seen = true;
        const range = document.createRange();
        range.selectNodeContents(node);
        for (const rect of Array.from(range.getClientRects())) {
          if (rect.left < outer.left - 1 || rect.right > outer.left + box.clientWidth + 1) textInside = false;
        }
      }
      textInside &&= seen;
    }
    return {
      found: true, top: box.scrollTop, height: box.scrollHeight, client: box.clientHeight,
      fromEnd: box.scrollHeight - box.scrollTop - box.clientHeight,
      scrollWidth: box.scrollWidth, clientWidth: box.clientWidth, textInside,
      pageInside: document.documentElement.scrollWidth <= innerWidth + 1,
    };
  }, { marker, wide });
}

/** Moves the transcript as a reader does, without the smooth animation, and lets the page see the scroll. */
async function scrollTranscript(page: Page, marker: string, where: 'middle' | 'end') {
  await region(page).evaluate((column, { marker, where }) => new Promise<void>((done) => {
    const box = [column, ...Array.from(column.querySelectorAll<HTMLElement>('*'))].find((element) =>
      /(auto|scroll)/.test(getComputedStyle(element).overflowY) && element.scrollHeight > element.clientHeight + 1
      && (element.textContent ?? '').includes(marker))!;
    const top = where === 'end' ? box.scrollHeight : Math.round((box.scrollHeight - box.clientHeight) / 2);
    box.addEventListener('scroll', () => requestAnimationFrame(() => done()), { once: true });
    box.scrollTo({ top, behavior: 'instant' });
  }), { marker, where });
  await frames(page);
}

async function atEnd(page: Page, marker: string, message: string) {
  await expect.poll(async () => {
    const now = await reading(page, marker);
    return now.found && now.fromEnd <= 2;
  }, { message }).toBe(true);
}

/** Marks the innermost element that holds the text, so a later read can tell whether the row was rebuilt. */
async function markText(page: Page, text: string) {
  await region(page).evaluate((column, text) => {
    const holders = Array.from(column.querySelectorAll<HTMLElement>('*')).filter((element) => (element.textContent ?? '').includes(text));
    const inner = holders.find((element) => !Array.from(element.children).some((child) => (child.textContent ?? '').includes(text)));
    if (inner) (inner as HTMLElement & { transcriptMark?: true }).transcriptMark = true;
  }, text);
}

async function stillMarked(page: Page, text: string) {
  return region(page).evaluate((column, text) => {
    const holders = Array.from(column.querySelectorAll<HTMLElement>('*')).filter((element) => (element.textContent ?? '').includes(text));
    return holders.some((element) => (element as HTMLElement & { transcriptMark?: true }).transcriptMark === true);
  }, text);
}

/**
 * What a reader and a screen reader get from one tool row: its text, labels and titles. The row is the largest
 * element around the title that holds no text of the neighbouring items, so times elsewhere cannot change it.
 */
async function toolRow(page: Page, title: string, neighbours: string[]) {
  return region(page).evaluate((column, { title, neighbours }) => {
    const holders = Array.from(column.querySelectorAll<HTMLElement>('*')).filter((element) => (element.textContent ?? '').includes(title));
    let row = holders.find((element) => !Array.from(element.children).some((child) => (child.textContent ?? '').includes(title)));
    if (!row) return '';
    while (row.parentElement && row.parentElement !== column
      && !neighbours.some((text) => (row!.parentElement!.textContent ?? '').includes(text))) row = row.parentElement;
    const named = [row, ...Array.from(row.querySelectorAll<HTMLElement>('*'))]
      .flatMap((element) => ['aria-label', 'title', 'alt', 'aria-description'].map((name) => element.getAttribute(name) ?? ''))
      .filter(Boolean);
    return [row.textContent ?? '', ...named].join(' | ');
  }, { title, neighbours });
}

async function controlsClosed(page: Page) {
  await expect(region(page).locator('button:enabled').and(sendButton(page).or(cancelButton(page)))).toHaveCount(0);
}

transcriptTest('lead follows growth at the end', async ({ page, rig }) => {
  test.setTimeout(90_000);
  const peer = await rig.freshPeer();
  const items: Item[] = [];
  for (let index = 0n; index < 24n; index++) {
    const turn = 2n * index + 1n;
    items.push(user(turn, turn, 'Question ' + (index + 1n) + ' about the fixture.', 2n));
    items.push(answer(turn + 1n, turn, 'Answer ' + (index + 1n) + ' explains one part of the fixture. '
      + 'It has a second sentence so that the row takes some room. A third sentence keeps the thread tall.', 2n));
  }
  const toolTitle = 'Read fixture/transcript/notes.txt';
  const start = 'The growing answer starts.';
  const neighbours = ['Read the notes and report.', start];
  items.push(user(49n, 49n, 'Read the notes and report.', 3n));
  items.push(tool(50n, 49n, toolTitle, ToolStatus.IN_PROGRESS, 4n));
  items.push(answer(51n, 49n, start, 5n));
  await openProject(page, peer, working(5n, 49n));
  await threadSnapshot(peer, 0, 5n, items);
  await expect(region(page).getByText(start, exact)).toBeVisible();
  await expect(shows(page, 'Working')).toBeVisible();
  await atEnd(page, start, 'The transcript opens at its end.');

  const longToken = 'unbroken' + '0123456789abcdef'.repeat(40);
  const grown = start + ' ' + 'It adds a sentence that makes the answer longer. '.repeat(12) + longToken;
  await test.step('Grow the last item while the reader is at the end', async () => {
    const before = await reading(page, start);
    await markText(page, start);
    threadChange(peer, 0, answer(51n, 49n, grown, 6n));
    await expect(region(page).getByText(longToken, { exact: false })).toBeVisible();
    const after = await reading(page, start, longToken);
    expect(after.height, 'The grown item makes the transcript taller.').toBeGreaterThan(before.height + 100);
    await atEnd(page, longToken, 'A reader at the end follows the growth of the last item.');
    expect((await columnText(page, [start]))[0]!.count, 'The growth replaces the item and appends no row.').toBe(1);
    expect(await stillMarked(page, longToken), 'The grown item keeps its rendered row.').toBe(true);
    expect(after.scrollWidth, 'The transcript does not scroll sideways.').toBeLessThanOrEqual(after.clientWidth + 1);
    expect(after.textInside, 'The long unbroken text stays inside the transcript.').toBe(true);
    expect(after.pageInside, 'The page does not scroll sideways.').toBe(true);
  });

  await test.step('Update the tool and stay at the end', async () => {
    const title = region(page).getByText(toolTitle, { exact: false });
    await expect(title, 'The tool row shows its title.').toHaveCount(1);
    const running = await toolRow(page, toolTitle, neighbours);
    expect(running, 'The tool row stands apart from its neighbours.').not.toBe('');
    threadChange(peer, 0, tool(50n, 49n, toolTitle, ToolStatus.COMPLETED, 7n));
    await expect.poll(() => toolRow(page, toolTitle, neighbours), { message: 'The tool row shows its new status.' }).not.toBe(running);
    const completed = await toolRow(page, toolTitle, neighbours);
    threadChange(peer, 0, tool(50n, 49n, toolTitle, ToolStatus.FAILED, 8n));
    await expect.poll(() => toolRow(page, toolTitle, neighbours), { message: 'A failed tool reads differently from a completed one.' })
      .not.toBe(completed);
    await expect(title).toHaveCount(1);
    await atEnd(page, longToken, 'The reader stays at the end through the tool update.');
  });

  const above = grown + ' Words that arrive while the reader is above. ' + 'More text arrives below the reader. '.repeat(10);
  await test.step('Grow the last item while the reader is above the end', async () => {
    await scrollTranscript(page, start, 'middle');
    const away = await reading(page, start);
    expect(away.fromEnd, 'The reader has left the end.').toBeGreaterThan(200);
    threadChange(peer, 0, answer(51n, 49n, above, 9n));
    await expect(region(page).getByText('Words that arrive while the reader is above.', { exact: false })).toHaveCount(1);
    await frames(page, 8);
    const after = await reading(page, start, longToken);
    expect(after.height, 'The item grew below the reader.').toBeGreaterThan(away.height);
    expect(Math.abs(after.top - away.top), 'The reader keeps their position above the end.').toBeLessThanOrEqual(1);
    const failed = await toolRow(page, toolTitle, neighbours);
    threadChange(peer, 0, tool(50n, 49n, toolTitle, ToolStatus.COMPLETED, 10n));
    await expect.poll(() => toolRow(page, toolTitle, neighbours)).not.toBe(failed);
    await frames(page, 8);
    expect(Math.abs((await reading(page, start)).top - away.top), 'A tool update keeps the reader in place.').toBeLessThanOrEqual(1);
    expect(after.scrollWidth).toBeLessThanOrEqual(after.clientWidth + 1);
    expect(after.textInside).toBe(true);
  });

  await test.step('Return to the end and follow the next growth', async () => {
    await scrollTranscript(page, start, 'end');
    await atEnd(page, start, 'The reader is back at the end.');
    const final = 'The final words reach the end.';
    threadChange(peer, 0, answer(51n, 49n, above + final, 11n));
    await expect(region(page).getByText(final, { exact: false })).toBeVisible();
    await atEnd(page, final, 'A reader who returned to the end follows the growth again.');
    expect(await stillMarked(page, final), 'The item keeps its rendered row through every growth.').toBe(true);
    const done = await reading(page, start, longToken);
    expect(done.scrollWidth).toBeLessThanOrEqual(done.clientWidth + 1);
    expect(done.pageInside).toBe(true);
  });
});

/** Records whether the column shows Stopping at each DOM delivery. A later assertion alone could miss a gap. */
async function recordStopping(page: Page) {
  await page.evaluate((leadName) => {
    const record = window as unknown as { stoppingFrames?: { frames: boolean[]; stop(): void } };
    record.stoppingFrames?.stop();
    const frames: boolean[] = [];
    const read = () => {
      const column = Array.from(document.querySelectorAll('[aria-label]'))
        .find((element) => element.getAttribute('aria-label') === leadName && element.getClientRects().length);
      if (!column) return;
      frames.push(Array.from(column.querySelectorAll<HTMLElement>('*'))
        .some((node) => node.getClientRects().length && node.children.length === 0 && node.textContent?.trim() === 'Stopping'));
    };
    const watch = new MutationObserver(read);
    watch.observe(document.body, { childList: true, attributes: true, characterData: true, subtree: true });
    read();
    record.stoppingFrames = { frames, stop: () => watch.disconnect() };
  }, lead.name);
}

transcriptTest('restore effects stay with their action', async ({ page, rig }) => {
  test.setTimeout(120_000);

  await test.step('The prompt and cancellation notes stay at their own turns', async () => {
    const peer = await rig.freshPeer();
    const earlier = 'Send the earlier message whose delivery is unknown.';
    const later = 'Send the later message that is answered now.';
    const reply = 'The current reply is under way.';
    await openProject(page, peer, working(4n, 5n));
    await threadSnapshot(peer, 0, 4n, [
      goal, answer(2n, 1n, 'The goal was read.', 2n), user(3n, 3n, earlier, 3n), user(5n, 5n, later, 4n), answer(6n, 5n, reply, 4n),
    ]);
    await expect(region(page).getByText(reply, exact)).toBeVisible();
    threadChange(peer, 0, note(7n, 3n, ThreadNoteKind.HISTORY_RESTORED, 5n));
    threadChange(peer, 0, note(8n, 5n, ThreadNoteKind.CANCELLATION_UNCONFIRMED, 6n));
    await expect(region(page).getByText(promptRestored, exact)).toBeVisible();
    await expect(region(page).getByText(cancelUnconfirmed, exact)).toBeVisible();
    await inOrder(page, [earlier, promptRestored, later, reply, cancelUnconfirmed],
      'The prompt note sits beside its own earlier message, and the cancellation note on its reply.');
    await expect(region(page).getByText(earlier, exact), 'The send is not recreated.').toHaveCount(1);
    expect(peer.send.calls.length, 'No message is sent again.').toBe(0);

    // The reply grows after the note. The note stays once, on its reply.
    threadChange(peer, 0, answer(6n, 5n, reply + ' More words of the same reply.', 7n));
    await expect(region(page).getByText('More words of the same reply.', { exact: false })).toBeVisible();
    await inOrder(page, [earlier, promptRestored, later, reply, cancelUnconfirmed],
      'Growth of the reply keeps both notes at their turns.');
    await expect(cancelButton(page), 'Stop this reply stays while the same turn is active and connected.').toBeEnabled();
    await cancelButton(page).click();
    await expect.poll(() => peer.cancel.calls.length).toBe(1);
    expect(peer.cancel.calls[0]!.body.agentId).toBe(lead.id);
    expect(peer.cancel.calls[0]!.body.turn).toBe(5n);
    expect(peer.cancel.calls[0]!.commitReply({})).toBe(true);
    await expect(bell(page), 'The restore adds no bell entry.').toHaveAccessibleName('No open requests');
  });

  await test.step('A note whose turn is outside the window keeps its place in time', async () => {
    const peer = await rig.freshPeer();
    const inside = 'A message inside the window.';
    const insideAnswer = 'An answer inside the window.';
    const next = 'A later message after the note.';
    const nextAnswer = 'A later answer after the note.';
    await openProject(page, peer, idle(9n));
    await threadSnapshot(peer, 0, 9n, [
      user(40n, 40n, inside, 5n), answer(41n, 40n, insideAnswer, 6n),
      note(42n, 12n, ThreadNoteKind.HISTORY_RESTORED, 7n),
      user(43n, 43n, next, 8n), answer(44n, 43n, nextAnswer, 9n),
    ], true);
    await expect(region(page).getByText(nextAnswer, exact)).toBeVisible();
    await expect(shows(page, 'Idle')).toBeVisible();
    await inOrder(page, [inside, insideAnswer, promptRestored, next, nextAnswer],
      'A note whose turn is outside the window sits at its own place in the thread, once.');
    await expect(bell(page)).toHaveAccessibleName('No open requests');
  });

  await test.step('A start that failed before it was confirmed keeps the project readable', async () => {
    const peer = await rig.freshPeer();
    const { startedAt: _started, ...unstarted } = lead;
    await openProject(page, peer, {
      ...unstarted, state: AgentState.FAILED, threadRevision: 2n, holdsFolder: false,
      failure: { beforeStart: true, reason: AgentFailureReason.HISTORY_RESTORED },
    });
    await threadSnapshot(peer, 0, 2n, [goal, note(2n, 1n, ThreadNoteKind.AGENT_FAILED, 2n)]);
    await expect(region(page).getByText(startRestored, exact), 'The failed composer gives the reason.').toBeVisible();
    await expect(region(page).getByText(lead.name + ' errored while starting.', exact)).toBeVisible();
    await expect(shows(page, 'Errored')).toBeVisible();
    await inOrder(page, [project.goal, turnFailed], 'The failure note sits on the goal that began the turn.');
    await controlsClosed(page);
    if ((page.viewportSize()?.width ?? 0) < 1100) await toggle(page).click();
    const result = page.getByRole('complementary', { name: 'End result', ...exact });
    await expect(result.getByText(project.goal, exact), 'The project stays readable.').toBeVisible();
    await expect(bell(page)).toHaveAccessibleName('No open requests');
  });

  await test.step('A lead that is no longer reported fails after its start and keeps late output', async () => {
    const peer = await rig.freshPeer();
    const asked = 'Check the folder again.';
    const partial = 'Checking the folder now.';
    await openProject(page, peer, working(3n, 3n));
    await threadSnapshot(peer, 0, 3n, [goal, answer(2n, 1n, 'The goal was read.', 2n), user(3n, 3n, asked, 3n), answer(4n, 3n, partial, 3n)]);
    await expect(shows(page, 'Working')).toBeVisible();
    threadChange(peer, 0, note(5n, 3n, ThreadNoteKind.AGENT_FAILED, 4n));
    saveAgent(peer, { ...lead, state: AgentState.FAILED, threadRevision: 4n, failure: { beforeStart: false, reason: AgentFailureReason.PROCESS_NOT_REPORTED } });
    await expect(region(page).getByText(notReported, exact), 'The stopped composer gives the reason.').toBeVisible();
    await expect(region(page).getByText(lead.name + ' is stopped.', exact)).toBeVisible();
    await expect(shows(page, 'Errored')).toBeVisible();
    await inOrder(page, [asked, partial, turnFailed], 'The failure note sits on the turn that it ended.');

    const late = 'Late words after the end.';
    threadChange(peer, 0, answer(4n, 3n, partial + ' ' + late, 5n));
    threadChange(peer, 0, answer(6n, 3n, 'A late line after the failure.', 6n));
    await expect(region(page).getByText(late, { exact: false }), 'Late watched output is shown.').toBeVisible();
    await expect(region(page).getByText('A late line after the failure.', exact)).toBeVisible();
    await expect(shows(page, 'Errored'), 'Late output does not revive the final lead.').toBeVisible();
    await expect(status(page, 'Working')).toHaveCount(0);
    await expect(region(page).getByText(lead.name + ' is stopped.', exact)).toBeVisible();
    await controlsClosed(page);
    await expect(region(page).getByText(turnFailed, exact)).toHaveCount(1);
    await expect(bell(page)).toHaveAccessibleName('No open requests');
  });

  await test.step('A refused permission shows its masked subject as data', async () => {
    const peer = await rig.freshPeer();
    const asked = 'Edit the settings file.';
    const subject = 'Edit **/fixture/transcript/settings.json** as `owner` [[task:fixture-task|a task]]';
    await openProject(page, peer, idle(4n));
    await threadSnapshot(peer, 0, 3n, [goal, answer(2n, 1n, 'The goal was read.', 2n), user(3n, 3n, asked, 3n)]);
    await expect(region(page).getByText(asked, exact)).toBeVisible();
    threadChange(peer, 0, note(4n, 3n, ThreadNoteKind.PERMISSION_REFUSED, 4n, subject));
    await expect(region(page).getByText(permissionRefused, exact)).toBeVisible();
    await expect(shows(page, 'Idle')).toBeVisible();
    await inOrder(page, [asked, permissionRefused], 'The refusal note follows the message of its turn.');
    const [sentence, masked] = await columnText(page, [permissionRefused, subject]);
    expect(masked!.count, 'The masked subject appears once, character for character.').toBe(1);
    expect(Math.abs(masked!.at - (sentence!.at + permissionRefused.length)) <= 40
      || Math.abs(sentence!.at - (masked!.at + subject.length)) <= 40, 'The subject belongs to the refusal note.').toBe(true);
    await expect(region(page).getByRole('link'), 'The subject is not a link.').toHaveCount(0);
    await expect(bell(page)).toHaveAccessibleName('No open requests');
  });

  await test.step('A watched stop stays Stopping through a replacement', async () => {
    const peer = await rig.freshPeer();
    const asked = 'Keep working until the stop.';
    const words = 'Words before the stop.';
    const stopping: Agent = { ...working(3n, 3n), stopping: true };
    await openProject(page, peer, stopping);
    const items = [goal, answer(2n, 1n, 'The goal was read.', 2n), user(3n, 3n, asked, 3n), answer(4n, 3n, words, 3n)];
    await threadSnapshot(peer, 0, 3n, items);
    await expect(shows(page, 'Stopping')).toBeVisible();
    await recordStopping(page);

    peer.thread.attempts[0]!.send(Code.Aborted);
    await threadSnapshot(peer, 1, 3n, items);
    peer.agents.attempts[0]!.send(Code.Aborted);
    await expect.poll(() => peer.agents.attempts.length).toBe(2);
    peer.agents.attempts[1]!.send({ change: { case: 'all', value: { agents: [stopping] } } });
    await expect(region(page).getByText(words, exact)).toHaveCount(1);
    await expect(shows(page, 'Stopping')).toBeVisible();
    await frames(page);
    const seen = await page.evaluate(() => (window as unknown as { stoppingFrames: { frames: boolean[] } }).stoppingFrames.frames);
    expect(seen.length).toBeGreaterThan(0);
    expect(seen.every(Boolean), 'The line says Stopping in every render across the replacement.').toBe(true);
    await page.evaluate(() => (window as unknown as { stoppingFrames: { stop(): void } }).stoppingFrames.stop());

    threadChange(peer, 1, note(5n, 3n, ThreadNoteKind.AGENT_STOPPED_DURING_TURN, 4n));
    saveAgent(peer, { ...lead, state: AgentState.STOPPED, holdsFolder: false, threadRevision: 4n }, 1);
    await expect(region(page).getByText(lead.name + ' is stopped.', exact), 'The final state comes from the watch.').toBeVisible();
    await expect(status(page, 'Stopping')).toHaveCount(0);
    await expect(region(page).getByText(agentStopped, exact)).toHaveCount(1);
    await inOrder(page, [asked, words, agentStopped], 'The stop note sits on the turn that it ended.');
    expect(peer.stop.calls.length, 'The browser sends no stop of its own.').toBe(0);
    await expect(bell(page)).toHaveAccessibleName('No open requests');
  });
});

transcriptTest('an idle stop has no missing-output warning', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  await threadSnapshot(peer, 0, 2n, [goal, answer(2n, 1n, 'The goal was read.', 2n)]);
  await expect(shows(page, 'Idle')).toBeVisible();

  threadChange(peer, 0, note(3n, 1n, ThreadNoteKind.AGENT_STOPPED, 3n));
  saveAgent(peer, { ...lead, state: AgentState.STOPPED, holdsFolder: false, threadRevision: 3n });
  await expect(region(page).getByText('The agent stopped.', exact)).toBeVisible();
  await expect(region(page).getByText(agentStopped, exact)).toHaveCount(0);
});

/** The links, buttons and other controls of the column, by name, in document order. */
async function columnActions(page: Page) {
  return region(page).evaluate((column) => Array.from(column.querySelectorAll<HTMLElement>(
    'a[href], button, input, select, textarea, [role="button"], [role="link"], [role="menuitem"], [onclick], [contenteditable="true"]',
  )).map((element) => element.tagName.toLowerCase() + ':' + (element.getAttribute('aria-label') ?? element.textContent?.trim() ?? '')));
}

transcriptTest('real thread text has no application actions', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  await threadSnapshot(peer, 0, 2n, [goal, answer(2n, 1n, 'The goal was read.', 2n)]);
  await expect(region(page).getByText('The goal was read.', exact)).toBeVisible();
  await expect(shows(page, 'Idle')).toBeVisible();
  const before = await columnActions(page);

  const command = 'pnpm --filter @lgtm/frontend build';
  const references = [
    '[[task:fixture-task|the fixture task]]', '[[tab:files|Files]]', '[[agent:transcript-lead|the lead]]',
    '[[sprint:fixture-sprint|the sprint]]', 'https://example.invalid/report', '[the notes](https://example.invalid/notes)',
  ];
  const asked = 'Compare with ' + references[2] + ' please.';
  const said = 'Open ' + references[0] + ' or ' + references[1] + ' next.\n'
    + 'The report is at ' + references[4] + ' and ' + references[5] + '.\n\n'
    + '```sh\n' + command + '\n```\n\nThat is the build command.';
  const toolTitle = 'Open ' + references[3];
  threadChange(peer, 0, user(3n, 3n, asked, 3n));
  threadChange(peer, 0, tool(4n, 3n, toolTitle, ToolStatus.COMPLETED, 4n));
  threadChange(peer, 0, answer(5n, 3n, said, 5n));
  saveAgent(peer, idle(5n));
  await expect(region(page).getByText('That is the build command.', { exact: false })).toBeVisible();

  await expect(page.getByText(/paste in terminal/i), 'Shell text offers no terminal action.').toHaveCount(0);
  await expect(page.getByRole('button', { name: /paste in terminal/i })).toHaveCount(0);
  await expect(region(page).getByRole('link'), 'Agent text supplies no link.').toHaveCount(0);
  expect(await columnActions(page), 'The thread text adds no control to the column.').toEqual(before);
  await expect(region(page).locator('pre, code').filter({ hasText: command }).first(),
    'The fenced shell text is shown as code.').toBeVisible();
  const found = await columnText(page, [...references, command]);
  for (const { text, count } of found) expect(count, 'The text is shown as plain text: ' + text).toBeGreaterThan(0);
  await expect(region(page).getByText(toolTitle, { exact: false }), 'The tool title is shown as plain text.').toHaveCount(1);

  await region(page).getByText(references[0]!, { exact: false }).first().click();
  await region(page).getByText(command, { exact: false }).first().click();
  await frames(page);
  expect(new URL(page.url()).hash, 'A click on agent text does not navigate.').toBe('#' + endResult);
});

async function openLeadMenu(page: Page) {
  await expect(shows(page, 'Idle')).toBeVisible();
  await region(page).getByRole('button', { name: 'Agent actions', ...exact }).click();
  const menu = region(page).getByRole('menu');
  await expect(menu).toBeVisible();
  return menu;
}

transcriptTest('the lead menu stays open during an agents watch reconnect', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const agent = idle(2n);
  await openProject(page, peer, agent);
  await threadSnapshot(peer, 0, 2n, [goal]);
  const menu = await openLeadMenu(page);
  const stop = menu.getByRole('menuitem', { name: 'Stop agent', ...exact });
  await expect(stop).toBeEnabled();
  const original = await menu.elementHandle();

  peer.agents.attempts[0]!.send(Code.Aborted);
  await expect(page.getByRole('button', { name: 'Connection: Reconnecting', ...exact })).toBeVisible();
  await expect.poll(() => peer.agents.attempts.length).toBe(2);
  await expect(menu, 'The menu remains open while the replacement snapshot is withheld.').toBeVisible();
  await expect(stop, 'The last idle record still allows a stop.').toBeEnabled();

  peer.agents.attempts[1]!.send({ change: { case: 'all', value: { agents: [agent] } } });
  await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
  await expect(menu).toBeVisible();
  await expect(stop).toBeEnabled();
  expect(await menu.evaluate((element, original) => element === original, original),
    'The same open menu survives the replacement.').toBe(true);
});

transcriptTest('the lead menu survives an agents reconnect before the first thread snapshot', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const agent = idle(2n);
  await openProject(page, peer, agent);
  await threadAttempt(peer, 0);
  await region(page).getByRole('button', { name: 'Agent actions', ...exact }).click();
  const menu = region(page).getByRole('menu');
  const stop = menu.getByRole('menuitem', { name: 'Stop agent', ...exact });
  await expect(menu).toBeVisible();
  await expect(stop).toBeEnabled();
  const original = await menu.elementHandle();

  peer.agents.attempts[0]!.send(Code.Aborted);
  await expect(page.getByRole('button', { name: 'Connection: Reconnecting', ...exact })).toBeVisible();
  await expect.poll(() => peer.agents.attempts.length).toBe(2);
  await expect(menu, 'The menu stays open while both snapshots are withheld.').toBeVisible();
  await expect(stop, 'The last idle agents record still allows a stop.').toBeEnabled();

  peer.agents.attempts[1]!.send({ change: { case: 'all', value: { agents: [agent] } } });
  await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
  await expect(menu).toBeVisible();
  await expect(stop).toBeEnabled();
  expect(await menu.evaluate((element, original) => element === original, original),
    'The same open menu survives the replacement without a thread snapshot.').toBe(true);
});

transcriptTest('an agents reconnect keeps Stop agent disabled when the last agents record was stopping', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  await threadSnapshot(peer, 0, 2n, [goal]);
  const menu = await openLeadMenu(page);
  const stop = menu.getByRole('menuitem', { name: 'Stop agent', ...exact });
  await expect(stop).toBeEnabled();

  const stopping = { ...idle(3n), stopping: true };
  saveAgent(peer, stopping);
  await expect(stop).toBeDisabled();
  await expect(shows(page, 'Idle'), 'The thread is still showing its earlier idle record.').toBeVisible();

  peer.agents.attempts[0]!.send(Code.Aborted);
  await expect(page.getByRole('button', { name: 'Connection: Reconnecting', ...exact })).toBeVisible();
  await expect.poll(() => peer.agents.attempts.length).toBe(2);
  await expect(menu).toBeVisible();
  await expect(stop, 'The last stopping agents record still prevents a stop.').toBeDisabled();

  peer.agents.attempts[1]!.send({ change: { case: 'all', value: { agents: [stopping] } } });
  await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
  await expect(menu).toBeVisible();
  await expect(stop).toBeDisabled();
});

transcriptTest('a fresh agents snapshot without the lead removes the retained menu', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  await threadAttempt(peer, 0);
  const trigger = region(page).getByRole('button', { name: 'Agent actions', ...exact });
  await trigger.click();
  const menu = region(page).getByRole('menu');
  await expect(menu).toBeVisible();

  peer.agents.attempts[0]!.send(Code.Aborted);
  await expect(page.getByRole('button', { name: 'Connection: Reconnecting', ...exact })).toBeVisible();
  await expect.poll(() => peer.agents.attempts.length).toBe(2);
  await expect.soft(menu, 'The menu stays open until the fresh agents snapshot arrives.').toBeVisible();

  peer.agents.attempts[1]!.send({ change: { case: 'all', value: { agents: [] } } });
  await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
  await expect(menu, 'The fresh snapshot removes the open menu.').toHaveCount(0);
  await expect(trigger).toHaveCount(0);
});

transcriptTest('an undelivered lead stop during a reconnect shows the usual error', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  await threadSnapshot(peer, 0, 2n, [goal]);
  const menu = await openLeadMenu(page);
  const stop = menu.getByRole('menuitem', { name: 'Stop agent', ...exact });

  peer.agents.attempts[0]!.send(Code.Aborted);
  await expect(page.getByRole('button', { name: 'Connection: Reconnecting', ...exact })).toBeVisible();
  await expect(stop, 'Stop agent can still be sent while the agents watch is down.').toBeEnabled();
  await stop.click();
  await expect.poll(() => peer.stop.calls.length).toBe(1);
  const request = peer.stop.calls[0]!;
  expect(request.body.agentId).toBe(lead.id);
  expect(request.refuse(new ConnectError('The fixture did not deliver the stop.', Code.Unavailable))).toBe(true);
  await expect(page.getByText('The server did not answer.', exact)).toBeVisible();
});

transcriptTest('a real lead formats lists, bold, inline code and a growing fence', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const command = 'echo transcript';
  const text = '- A **bold result**\n- The `fixture.txt` file\n\n```sh\n' + command;
  await openProject(page, peer, working(2n, 1n));
  await threadSnapshot(peer, 0, 2n, [goal, answer(2n, 1n, text, 2n)]);

  const prose = region(page).locator('.mc-msg:not(.mine) .mc-prose');
  await expect(prose.getByRole('listitem')).toHaveText(['A bold result', 'The fixture.txt file']);
  await expect(prose.locator('b, strong')).toHaveText('bold result');
  await expect(prose.getByRole('listitem').locator('code')).toHaveText('fixture.txt');
  const fence = prose.locator('pre > code');
  await expect(fence, 'The unfinished fence is already code.').toHaveText(command);

  threadChange(peer, 0, answer(2n, 1n, text + '\n```\n\nThe fence is complete.', 3n));
  await expect(prose.getByText('The fence is complete.', exact)).toBeVisible();
  await expect(fence).toHaveText(command);
});

transcriptTest('a real lead formats an indented fence under a bullet as it grows and closes', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const bullet = 'Run the transcript command:';
  const text = ['- ' + bullet, '  ```sh', '  if true; then', '    echo transcript', '  fi'].join('\n');
  // A shared left margin may be removed, but the middle line keeps two extra spaces.
  const codeText = /^( *)if true; then\n\1  echo transcript\n\1fi\n?$/;
  await openProject(page, peer, working(2n, 1n));
  await threadSnapshot(peer, 0, 2n, [goal, answer(2n, 1n, text, 2n)]);

  const prose = region(page).locator('.mc-msg:not(.mine) .mc-prose');
  const item = prose.getByRole('listitem').filter({ hasText: bullet });
  const fence = prose.locator('pre > code');
  await expect(item).toBeVisible();
  await expect.soft(fence, 'The unfinished fence is code and preserves relative indentation.').toHaveText(codeText);

  threadChange(peer, 0, answer(2n, 1n, text + '\n  ```\n\nThe fence is complete.', 3n));
  await expect(prose.getByText('The fence is complete.', exact)).toBeVisible();
  await expect(item).toBeVisible();
  await expect(fence, 'The closed fence is code and preserves relative indentation.').toHaveText(codeText);
});

transcriptTest('rich text in both real thread messages keeps references and shell text inert', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const taskRef = '[[task:x|label]]';
  const agentRef = '[[agent:y|label]]';
  const markdownLink = '[notes](https://example.invalid/notes)';
  const address = 'https://example.invalid/report';
  const tag = '<em>raw markup</em>';
  const command = 'echo fixture';
  const content = ['- ' + taskRef, '- ' + agentRef, '', markdownLink + ' ' + address + ' ' + tag,
    '', '```sh', command, '```'].join('\n');
  await openProject(page, peer, idle(3n));
  await threadSnapshot(peer, 0, 3n, [user(1n, 1n, content, 2n), answer(2n, 1n, content, 3n)]);

  for (const kind of ['.mine', ':not(.mine)']) {
    const prose = region(page).locator('.mc-msg' + kind + ' .mc-prose');
    await expect(prose.locator('pre > code')).toHaveText(command);
    await expect(prose.locator('a, button, em'), 'The message creates no links, buttons or raw markup.').toHaveCount(0);
    await expect(prose.getByRole('listitem'), 'Both formatted references keep their exact source text.').toHaveText([taskRef, agentRef]);
    await expect(prose.getByText(markdownLink + ' ' + address + ' ' + tag, exact)).toBeVisible();
  }
});

transcriptTest('the older messages notice is the first row only for a truncated thread', async ({ page, rig }) => {
  const older = 'Earlier messages are outside this view.';
  const newest = 'The visible reply in this window.';
  const thread = region(page).locator('.mc-thread');

  const complete = await rig.freshPeer();
  await openProject(page, complete, idle(2n));
  await threadSnapshot(complete, 0, 2n, [goal, answer(2n, 1n, newest, 2n)]);
  await expect(thread.getByText(newest, exact)).toBeVisible();
  await expect(thread.getByText(older, exact)).toHaveCount(0);

  const truncated = await rig.freshPeer();
  await openProject(page, truncated, idle(4n));
  await threadSnapshot(truncated, 0, 4n, [answer(4n, 3n, newest, 4n)], true);
  await expect(thread.getByText(newest, exact)).toBeVisible();
  await expect(thread.getByText(older, exact)).toBeVisible();
  await expect(thread.locator('.mc-col > *').first()).toHaveText(older);
});

transcriptTest('thread finding 1 retains the stopping record received while the conversation is hidden', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  await openProject(page, peer, idle(2n));
  await threadSnapshot(peer, 0, 2n, [goal]);
  const menu = await openLeadMenu(page);
  const stop = menu.getByRole('menuitem', { name: 'Stop agent', ...exact });
  await expect(stop).toBeEnabled();

  await page.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
  await toggle(page).click();
  await expect(region(page)).toHaveCount(0);
  const model = 'fixture-stopping-model';
  saveAgent(peer, { ...idle(2n), stopping: true, modelId: model });
  await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.agents.find((agent) => agent.id === id)?.model, lead.id),
    { message: 'The browser has applied the newer agents record while the conversation is hidden.' }).toBe(model);

  peer.agents.attempts[0]!.send(Code.Aborted);
  await expect(page.getByRole('button', { name: 'Connection: Reconnecting', ...exact })).toBeVisible();
  await expect.poll(() => peer.agents.attempts.length).toBe(2);
  await toggle(page).click();
  await region(page).getByRole('button', { name: 'Agent actions', ...exact }).click();
  await expect(menu).toBeVisible();
  await expect(stop, 'The stopping record keeps Stop agent disabled before the replacement snapshot.').toBeDisabled();
});

transcriptTest('thread finding 2 keeps the next bullet outside an unfinished list fence', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const command = 'printf transcript';
  const unfinished = ['- Build', '  ```sh', '  ' + command].join('\n');
  await openProject(page, peer, working(2n, 1n));
  await threadSnapshot(peer, 0, 2n, [goal, answer(2n, 1n, unfinished, 2n)]);
  const prose = region(page).locator('.mc-msg:not(.mine) .mc-prose');
  const bullets = prose.getByRole('listitem');
  const code = bullets.filter({ hasText: 'Build' }).locator('pre > code');
  await expect(code).toHaveText(command);
  await expect(bullets).toHaveCount(1);

  threadChange(peer, 0, answer(2n, 1n, unfinished + '\n- Verify', 3n));
  await expect.soft(bullets, 'Verify remains a sibling while the fence is unfinished.')
    .toHaveText([/^Build\s*printf transcript$/, 'Verify'], { timeout: 2_000 });
  await expect(code, 'The code stays in the Build bullet and excludes the next bullet.').toHaveText(command);
});

transcriptTest('thread unit 3 shows dates, message clocks, and the working mark on a real lead', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const times = await page.evaluate(() => [new Date(2020, 3, 6, 9, 12), new Date(2020, 3, 7, 10, 23),
    new Date(2020, 3, 7, 10, 34)].map((date) => date.getTime()));
  await openProject(page, peer, idle(0n));
  const thread = region(page).locator('.mc-thread');
  await expect(thread.getByText('Loading thread…', exact)).toBeVisible();
  await threadSnapshot(peer, 0, 0n, []);
  await expect(thread.getByText('No messages', exact)).toBeVisible();

  const firstReply = 'The first reply arrived the next day.';
  const nextReply = 'The lead added another message.';
  const subject = 'fixture/config.txt';
  const unknown = 'Unknown note subject';
  saveAgent(peer, working(5n, 1n));
  for (const item of [
    { ...goal, beganAt: timestampFromMs(times[0]!) },
    { ...answer(2n, 1n, firstReply, 2n), beganAt: timestampFromMs(times[1]!) },
    { ...answer(3n, 1n, nextReply, 3n), beganAt: timestampFromMs(times[2]!) },
    { ...note(4n, 1n, ThreadNoteKind.PERMISSION_REFUSED, 4n, subject), beganAt: timestampFromMs(times[2]!) },
    { ...note(5n, 1n, ThreadNoteKind.UNSPECIFIED, 5n, unknown), beganAt: timestampFromMs(times[2]!) },
  ]) threadChange(peer, 0, item);
  await expect(thread.getByText(nextReply, exact)).toBeVisible();
  await expect(shows(page, 'Working')).toBeVisible();
  const knownNote = thread.locator('.mc-note');
  await expect(knownNote).toHaveCount(1);
  await expect(knownNote.getByText(permissionRefused, exact)).toBeVisible();
  await expect(knownNote.locator('.mc-lead-subject')).toHaveText(subject);
  await expect(knownNote.getByRole('link')).toHaveCount(0);
  await expect(thread.getByText(unknown, exact)).toHaveCount(0);

  const dates = thread.locator('.day');
  const soon = { timeout: 2_000 };
  await expect.soft(dates).toHaveText(['6 Apr', '7 Apr'], soon);
  for (const [message, time] of [[project.goal, '09:12'], [firstReply, '10:23'], [nextReply, '10:34']] as const) {
    const row = thread.locator('.mc-msg').filter({ has: page.getByText(message, exact) });
    await expect.soft(row.getByText(time, exact)).toBeVisible(soon);
  }
  await expect.soft(thread.locator('.mc-working').getByText('Working', exact)).toBeVisible(soon);
  if (await dates.count() === 2) {
    await inOrder(page, ['6 Apr', project.goal, '7 Apr', firstReply, nextReply, permissionRefused],
      'Each day heading precedes its own messages, using the items’ beginning timestamps.');
  }
});

transcriptTest('thread unit 4 summarizes five real calls by item number and counts errored calls', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const titles = ['Read the brief', 'Read the plan', 'Search the tree', 'Check the settings', 'Read the report'];
  const single = 'Read the appendix';
  const divider = 'The run ended here.';
  const after = 'The appendix is open.';
  await openProject(page, peer, working(9n, 1n));
  await threadSnapshot(peer, 0, 9n, [
    goal,
    ...titles.map((title, index) => tool(BigInt(index + 2), 1n, title, ToolStatus.COMPLETED, BigInt(index + 2))),
    answer(7n, 1n, divider, 7n), tool(8n, 1n, single, ToolStatus.IN_PROGRESS, 8n), answer(9n, 1n, after, 9n),
  ]);
  const thread = region(page).locator('.mc-thread');
  await expect(thread.getByText(after, exact)).toBeVisible();
  await expect.poll(() => toolRow(page, single, [divider, after])).toContain('In progress');
  expect(await toolRow(page, single, [divider, after])).not.toContain('tool calls');
  await inOrder(page, [divider, single, after], 'The text rows keep the single call outside the earlier run.');

  const summary = '5 tool calls · Read the report';
  const header = thread.getByText(summary, exact);
  await expect.soft(header, 'Five consecutive calls share the line that names item six.').toBeVisible();
  if (await header.isVisible()) {
    const run = thread.locator('.mc-act').filter({ has: page.getByText(summary, exact) });
    const calls = run.locator(':scope > ol li');
    await expect(calls.first()).toBeHidden();
    await header.click();
    await expect(calls).toHaveCount(5);
    for (const [index, title] of titles.entries()) {
      await expect(calls.nth(index).getByText(title, exact)).toBeVisible();
      await expect(calls.nth(index).getByText('Completed', exact)).toBeVisible();
    }
    await header.click();
  }

  threadChange(peer, 0, tool(2n, 1n, titles[0]!, ToolStatus.FAILED, 10n));
  await expect.soft(thread.getByText('5 tool calls · Read the report · 1 errored', exact),
    'Updating the first call changes the count and leaves item six as the latest title.').toBeVisible();
  threadChange(peer, 0, tool(3n, 1n, titles[1]!, ToolStatus.FAILED, 11n));
  await expect(thread.getByText('5 tool calls · Read the report · 2 errored', exact)).toBeVisible();
});

transcriptTest('thread unit 4 starts a new fold closed and appends a literal title to the same open fold', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const first = 'Read notes';
  const second = 'Search notes';
  const third = 'Read <b>work log</b>';
  await openProject(page, peer, working(2n, 1n));
  await threadSnapshot(peer, 0, 2n, [goal, tool(2n, 1n, first, ToolStatus.IN_PROGRESS, 2n)]);
  const thread = region(page).locator('.mc-thread');
  const single = () => toolRow(page, first, [project.goal]);
  await expect.poll(single).toContain('In progress');
  expect(await thread.getByText(first, exact).evaluate((title) => Boolean(title.closest('summary, button')))).toBe(false);
  threadChange(peer, 0, tool(2n, 1n, first, ToolStatus.COMPLETED, 3n));
  await expect.poll(single).toContain('Completed');
  threadChange(peer, 0, tool(2n, 1n, first, ToolStatus.FAILED, 4n));
  await expect.poll(single).toContain('Errored');

  threadChange(peer, 0, tool(3n, 1n, second, ToolStatus.COMPLETED, 5n));
  const summary = '2 tool calls · Search notes · 1 errored';
  const header = thread.getByText(summary, exact);
  await expect(header, 'A singleton becomes a fold when its second call arrives.').toBeVisible();
  const run = thread.locator('.mc-act').filter({ has: page.getByText(summary, exact) });
  const calls = run.locator(':scope > ol li');
  await expect(calls.first(), 'The new fold starts closed.').toBeHidden();
  await header.click();
  await expect(calls.first().getByText('Errored', exact)).toBeVisible();
  const original = await run.elementHandle();

  threadChange(peer, 0, tool(4n, 1n, third, ToolStatus.COMPLETED, 6n));
  const updatedSummary = '3 tool calls · Read <b>work log</b> · 1 errored';
  const updated = thread.getByText(updatedSummary, exact);
  await expect(updated).toBeVisible();
  await expect(updated.locator('b')).toHaveCount(0);
  const sameRun = thread.locator('.mc-act').filter({ has: page.getByText(updatedSummary, exact) });
  expect(await sameRun.evaluate((element, before) => element === before, original),
    'The first call keeps the same fold element when a call arrives.').toBe(true);
  const openCalls = sameRun.locator(':scope > ol li');
  await expect(openCalls).toHaveCount(3);
  await expect(openCalls.last().getByText(third, exact), 'The appended call is visible without reopening.').toBeVisible();
  await expect(openCalls.last().getByText('Completed', exact)).toBeVisible();
  await expect(openCalls.locator('summary, button'), 'Calls without detail have no caret of their own.').toHaveCount(0);
});

// Issue 1795: the rules of the shared thread view and of the lead's rows that no case above fixes.

/** A tall transcript of a working lead whose last answer can grow. */
function tallTranscript(last: string): Item[] {
  const items: Item[] = [];
  for (let index = 0n; index < 24n; index++) {
    const turn = 2n * index + 1n;
    items.push(user(turn, turn, 'Question ' + (index + 1n) + ' about the fixture.', 2n));
    items.push(answer(turn + 1n, turn, 'Answer ' + (index + 1n) + ' explains one part of the fixture. '
      + 'It has a second sentence so that the row takes some room. A third sentence keeps the thread tall.', 2n));
  }
  items.push(user(49n, 49n, 'Report on the fixture.', 3n));
  items.push(answer(50n, 49n, last, 4n));
  return items;
}

/** Moves the transcript to the given distance above its end, as a reader does, and lets the page see the scroll. */
async function scrollAboveEnd(page: Page, marker: string, distance: number) {
  await region(page).evaluate((column, { marker, distance }) => new Promise<void>((done) => {
    const box = [column, ...Array.from(column.querySelectorAll<HTMLElement>('*'))].find((element) =>
      /(auto|scroll)/.test(getComputedStyle(element).overflowY) && element.scrollHeight > element.clientHeight + 1
      && (element.textContent ?? '').includes(marker))!;
    box.addEventListener('scroll', () => requestAnimationFrame(() => done()), { once: true });
    box.scrollTo({ top: box.scrollHeight - box.clientHeight - distance, behavior: 'instant' });
  }), { marker, distance });
  await frames(page);
}

/** What the page did around a change of the transcript that brings the given text. */
interface Arrival {
  /** The distance from the end when the case armed the record. */
  start: number;
  /** The page moved the transcript before the text arrived, so the reader was no longer where the case put them. */
  moved: boolean;
  /** The distance from the end at the first change of the column that shows the text, before any frame. */
  arrival?: number;
}

/**
 * Records the distance from the end when the text arrives, and every move of the transcript by the page before it.
 * Any render of the thread view while the reader is within the follow distance moves the reader to the end, and a
 * page on a loaded host can render late for reasons of its own, so a case needs to know that no such move came first.
 */
async function armArrival(page: Page, text: string): Promise<() => Promise<Arrival>> {
  await region(page).evaluate((column, text) => {
    const box = [column, ...Array.from(column.querySelectorAll<HTMLElement>('*'))].find((element) =>
      /(auto|scroll)/.test(getComputedStyle(element).overflowY) && element.scrollHeight > element.clientHeight + 1)!;
    const fromEnd = () => box.scrollHeight - box.scrollTop - box.clientHeight;
    const record: { start: number; moved: boolean; arrival?: number } = { start: fromEnd(), moved: false };
    (window as unknown as { transcriptArrival?: typeof record }).transcriptArrival = record;
    const scrollable = box as HTMLElement & { transcriptScroll?: HTMLElement['scrollTo'] };
    const original = scrollable.transcriptScroll ??= box.scrollTo.bind(box);
    box.scrollTo = ((...args: Parameters<HTMLElement['scrollTo']>) => {
      if (!(column.textContent ?? '').includes(text)) record.moved = true;
      return (original as (...rest: unknown[]) => void)(...args);
    }) as HTMLElement['scrollTo'];
    const observer = new MutationObserver(() => {
      if (!(column.textContent ?? '').includes(text)) return;
      observer.disconnect();
      record.arrival = fromEnd();
    });
    observer.observe(column, { childList: true, characterData: true, subtree: true });
  }, text);
  return () => page.evaluate(() => ({ ...(window as unknown as { transcriptArrival: Arrival }).transcriptArrival }));
}

transcriptTest('issue 1795: the reader follows within 60 pixels of the end, holds beyond them, and moves without animation',
  async ({ page, rig }) => {
    const peer = await rig.freshPeer();
    const start = 'The growing answer starts.';
    await openProject(page, peer, working(4n, 49n));
    await threadSnapshot(peer, 0, 4n, tallTranscript(start));
    await expect(region(page).getByText(start, exact)).toBeVisible();
    await atEnd(page, start, 'The transcript opens at its end.');
    const growth = ' It adds a sentence that makes the answer longer.'.repeat(8);
    let revision = 4n;

    await test.step('A reader 30 pixels above the end follows the growth at once', async () => {
      // The page may render late on a loaded host, and that render alone takes a reader within 60 pixels to
      // the end. Only an attempt in which nothing moved the reader before the growth judges the follow; an
      // attempt that a late render spoiled grows the answer again. The verdict does not depend on timing.
      const deadline = Date.now() + 30_000;
      let judged: Arrival | undefined;
      for (let attempt = 1; !judged; attempt++) {
        expect(Date.now(), 'An attempt kept the reader 30 pixels above the end until the growth arrived.')
          .toBeLessThan(deadline);
        await scrollAboveEnd(page, start, 30);
        const marker = 'Near the end, attempt ' + attempt + '.';
        const arrival = await armArrival(page, marker);
        threadChange(peer, 0, answer(50n, 49n, start + growth + ' ' + marker, ++revision));
        await expect(region(page).getByText(marker, { exact: false })).toBeVisible();
        const seen = await arrival();
        if (!seen.moved && seen.start > 20 && seen.arrival !== undefined) judged = seen;
      }
      expect(judged!.start, 'The reader was 30 pixels above the end when the growth arrived.').toBeLessThanOrEqual(32);
      expect(judged!.arrival, 'The transcript reaches the end in the change that grows it, without an animation.')
        .toBeLessThanOrEqual(2);
      await atEnd(page, start, 'A reader near the end follows the growth.');
    });

    await test.step('A reader 100 pixels above the end keeps their position', async () => {
      await scrollAboveEnd(page, start, 100);
      const away = await reading(page, start);
      expect(away.fromEnd).toBeGreaterThan(90);
      threadChange(peer, 0, answer(50n, 49n, start + growth + ' Near the end.' + growth + ' Above the follow distance.', ++revision));
      await expect(region(page).getByText('Above the follow distance.', { exact: false })).toBeVisible();
      await frames(page, 8);
      const after = await reading(page, start);
      expect(after.height, 'The item grew below the reader.').toBeGreaterThan(away.height);
      expect(Math.abs(after.top - away.top), 'The reader keeps their position beyond the follow distance.').toBeLessThanOrEqual(1);
    });
  });

// The box of the transcript gets shorter with no new row and no render of the page, as when a part of the
// column above it grows, so only the size observer can keep the reader at the end.
transcriptTest('issue 1795: a shorter transcript box keeps the reader at the end', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const last = 'The last answer of the transcript.';
  await openProject(page, peer, idle(4n));
  await threadSnapshot(peer, 0, 4n, tallTranscript(last));
  await expect(region(page).getByText(last, exact)).toBeVisible();
  await atEnd(page, last, 'The transcript opens at its end.');
  const before = await reading(page, last);
  await region(page).evaluate((column, { marker, client }) => {
    const box = [column, ...Array.from(column.querySelectorAll<HTMLElement>('*'))].find((element) =>
      /(auto|scroll)/.test(getComputedStyle(element).overflowY) && element.scrollHeight > element.clientHeight + 1
      && (element.textContent ?? '').includes(marker))!;
    box.style.maxHeight = (client - 150) + 'px';
  }, { marker: last, client: before.client });
  // The size observer answers before the next paint, while a later render of the page would also reach the end.
  await frames(page, 2);
  const after = await reading(page, last);
  expect(after.client, 'The box of the transcript is shorter.').toBeLessThan(before.client - 100);
  expect(after.fromEnd, 'The reader stays at the end when the box gets shorter.').toBeLessThanOrEqual(2);
});

transcriptTest('issue 1795: a cancellation note follows the last reply of its turn, and the speaker head shows once per run',
  async ({ page, rig }) => {
    const peer = await rig.freshPeer();
    const asked = 'Look at the fixture twice.';
    const first = 'The first reply of the turn.';
    const firstTool = 'Read fixture/transcript/once.txt';
    const second = 'The second reply of the same turn.';
    const lastTool = 'Read fixture/transcript/twice.txt';
    const next = 'A message of the next turn.';
    const nextReply = 'The reply of the next turn.';
    await openProject(page, peer, idle(8n));
    await threadSnapshot(peer, 0, 8n, [
      user(5n, 5n, asked, 2n), answer(6n, 5n, first, 3n), tool(7n, 5n, firstTool, ToolStatus.COMPLETED, 4n),
      answer(8n, 5n, second, 5n), tool(9n, 5n, lastTool, ToolStatus.COMPLETED, 6n),
      user(10n, 10n, next, 7n), answer(11n, 10n, nextReply, 8n),
    ]);
    await expect(region(page).getByText(nextReply, exact)).toBeVisible();
    threadChange(peer, 0, note(12n, 5n, ThreadNoteKind.CANCELLATION_UNCONFIRMED, 9n));
    await expect(region(page).getByText(cancelUnconfirmed, exact)).toBeVisible();
    await inOrder(page, [asked, first, firstTool, second, lastTool, cancelUnconfirmed, next, nextReply],
      'The cancellation note follows the last reply or tool row of its own turn.');

    // The head names the lead on the first reply after a message. A reply after a tool row of the same run has none.
    const heads = await region(page).evaluate((column, texts) => texts.map((text) => {
      const message = Array.from(column.querySelectorAll<HTMLElement>('.mc-msg'))
        .find((element) => (element.querySelector('.mc-prose')?.textContent ?? '').includes(text));
      return message ? Boolean(message.querySelector('.mc-who')) : null;
    }), [first, second, nextReply]);
    expect(heads, 'The speaker head shows on the first reply after each message only.').toEqual([true, false, true]);
  });

transcriptTest('issue 1795: a change of lead opens the new transcript at its end', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const secondProject = { ...project, id: 'second-transcript-project', name: 'Second transcript project', leadAgentId: 'second-transcript-lead' };
  const secondLead = { ...lead, id: secondProject.leadAgentId, name: 'Second transcript lead', projectId: secondProject.id };
  const start = 'The end of the first transcript.';
  await openProject(page, peer, idle(4n));
  peer.projects.attempts[0]!.send({ change: { case: 'saved', value: secondProject } });
  peer.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...secondLead, state: AgentState.IDLE, threadRevision: 4n } } });
  await threadSnapshot(peer, 0, 4n, tallTranscript(start));
  await expect(region(page).getByText(start, exact)).toBeVisible();
  await scrollTranscript(page, start, 'middle');
  expect((await reading(page, start)).fromEnd, 'The reader has left the end of the first transcript.').toBeGreaterThan(200);

  await page.evaluate((route) => { location.hash = route; }, '/p/' + secondProject.id + '/end-result');
  await expect(page.getByText(secondProject.name, exact).first()).toBeVisible();
  if (await toggle(page).getAttribute('aria-pressed') === 'false') await toggle(page).click();
  const column = page.getByRole('region', { name: secondLead.name, ...exact });
  await expect(column).toBeVisible();
  await frames(page, 8);
  // The column of a phone can open the watch more than once while it settles; the latest one is the shown one.
  const opened = () => peer.thread.calls.findLastIndex((call) => call.body.agentId === secondLead.id);
  await expect.poll(opened, { message: 'The second lead opens its thread watch.' }).toBeGreaterThan(0);
  const otherEnd = 'The end of the second transcript.';
  peer.thread.attempts[opened()]!.send({
    change: { case: 'all', value: { threadRevision: 4n, items: tallTranscript(otherEnd), hasOlderItems: false } },
    position: { value: feed++ },
  });
  await expect(column.getByText(otherEnd, exact)).toBeVisible();
  await expect.poll(() => column.evaluate((element, marker) => {
    const box = [element, ...Array.from(element.querySelectorAll<HTMLElement>('*'))].find((candidate) =>
      /(auto|scroll)/.test(getComputedStyle(candidate).overflowY) && candidate.scrollHeight > candidate.clientHeight + 1
      && (candidate.textContent ?? '').includes(marker));
    return box ? box.scrollHeight - box.scrollTop - box.clientHeight : null;
  }, otherEnd), { message: 'The transcript of the new lead opens at its end.' }).toBeLessThanOrEqual(2);
});

transcriptTest('grouped commands stay one line and expand to the full command and output', async ({ page, rig }) => {
  const peer = await rig.freshPeer();
  const command = 'pnpm start ' + '--some-long-argument '.repeat(22) + '\necho done';
  const execute = (number: bigint, title: string): Item => ({
    number, turn: 1n, threadRevision: number, kind: ThreadItemKind.TOOLS,
    content: { case: 'tool', value: { kind: ToolKind.EXECUTE, title, status: ToolStatus.COMPLETED, preview: 'sample output' } },
  });
  await openProject(page, peer, working(4n, 1n));
  await threadSnapshot(peer, 0, 4n, [goal, execute(2n, 'pwd'), execute(3n, command), execute(4n, 'echo ready')]);
  const group = region(page).locator('.mc-thread .mc-act').first();
  await group.locator(':scope > summary').click();
  const lines = group.locator('ol > li');
  const row = lines.nth(1);
  await expect(row.getByText('Completed', exact)).toBeVisible();
  const heights = await lines.evaluateAll(els => els.map(el => el.getBoundingClientRect().height));
  expect(heights[1]!).toBeLessThanOrEqual(heights[0]! + 1);
  await row.locator('summary').click();
  await expect(row.locator('pre').first()).toHaveText(command);
  await expect(row.getByText('sample output', exact)).toBeVisible();
  await row.locator('summary').click();
  await expect(row.locator('pre').first()).toBeHidden();
});
