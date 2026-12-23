import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import {
  AgentRole, AgentService, AgentState, ThreadItemKind, ThreadNoteKind, ToolKind, ToolStatus, type AgentSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

// The text of a real lead's thread: issues 1034, 1796, 1798 and 1789 of `docs/issues.md`.
// The fixture is the one of `agent-transcript.spec.ts`: a loopback peer whose watches the test feeds by hand.

type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const machine = { id: 'text-machine', name: 'Text machine', state: RunnerState.ONLINE, agentLimit: 3 };
const folder = { id: 'text-folder', runnerId: machine.id, resolvedPath: '/fixture/text' };
const repository = { id: 'text-repository', name: 'Text repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'text-project', name: 'Text project', goal: 'Show every character of the thread.',
  leadAgentId: 'text-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const lead = {
  id: project.leadAgentId, name: 'Text lead', role: AgentRole.PROJECT_LEAD, projectId: project.id,
  runnerId: machine.id, harness: 'claude', holdsFolder: true, startedAt: timestampFromMs(Date.UTC(2026, 11, 2, 9)),
};
const endResult = '/p/' + project.id + '/end-result';

const idle = (threadRevision: bigint): Agent => ({ ...lead, state: AgentState.IDLE, threadRevision });
const working = (threadRevision: bigint): Agent => ({ ...lead, state: AgentState.WORKING, threadRevision, activeTurn: 1n });
const answer = (number: bigint, value: string, threadRevision: bigint): Item =>
  ({ number, turn: 1n, threadRevision, kind: ThreadItemKind.AGENT, content: { case: 'text', value } });
const note = (number: bigint, kind: ThreadNoteKind, threadRevision: bigint): Item =>
  ({ number, turn: 1n, threadRevision, kind: ThreadItemKind.NOTE, content: { case: 'note', value: { kind } } });
const goal: Item = { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.USER, content: { case: 'text', value: project.goal } };

async function servePeer(pageOrigin: string) {
  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const history = controlledAgentUnary(AgentService.method.listThreadItems);
  const output = controlledAgentUnary(AgentService.method.getToolOutput);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  let choicesClosed = 0;
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
      }));
      for (const endpoint of [clients, repositories, projects, agents, thread, send, history, output]) endpoint.register(router);
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
        choicesClosed++;
      });
    },
  });
  return { origin: server.origin, close: server.stop, clients, repositories, projects, agents, thread, history, output, choicesClosed: () => choicesClosed };
}

type Peer = Awaited<ReturnType<typeof servePeer>> & { bookmark: string };
const textTest = test.extend<{ rig: { web: string; freshPeer(): Promise<Peer> } }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const peers: Peer[] = [];
    const allowed = new Set([web.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    try {
      await use({
        web: web.origin,
        async freshPeer() {
          const peer = { ...await servePeer(web.origin), bookmark: web.origin + '/?visit=' + (peers.length + 1) + '#' + endResult };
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
const prose = (page: Page) => region(page).locator('.mc-msg:not(.mine) .mc-prose');

async function openLead(page: Page, rig: { web: string; freshPeer(): Promise<Peer> }, agent: Agent, items: Item[], revision: bigint, hasOlderItems = false) {
  await page.goto(rig.web);
  const peer = await rig.freshPeer();
  await page.goto(peer.bookmark);
  await expect.poll(() => page.evaluate(() => Boolean(window.lgtm))).toBe(true);
  await expect.poll(() => [peer.clients, peer.repositories, peer.projects, peer.agents].map(({ attempts }) => attempts.length))
    .toEqual([1, 1, 1, 1]);
  await expect.poll(() => peer.choicesClosed()).toBeGreaterThan(0);
  peer.clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [machine] } } });
  peer.repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } } });
  peer.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [project] } } });
  peer.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [agent] } } });
  await expect(toggle(page)).toBeVisible();
  if (await toggle(page).getAttribute('aria-pressed') === 'false') await toggle(page).click();
  await expect(region(page)).toBeVisible();
  await expect.poll(() => peer.thread.calls.length).toBe(1);
  peer.thread.attempts[0]!.send({ change: { case: 'all', value: { threadRevision: revision, items, hasOlderItems } }, position: { value: 1n } });
  return peer;
}

textTest('1034: a Markdown link to a local file shows its label and opens nothing', async ({ page, rig }) => {
  const text = [
    'The fault is in [keeper_client.go:228](/fixture/text/src/client/internal/runner/keeper_client.go:228).',
    'See [the notes](docs/notes.md#L4) and [README.md](./README.md).',
    'An index stays as written: f[0](x).',
    'The address stays as written: [notes](https://example.invalid/notes)',
  ].join('\n');
  await openLead(page, rig, idle(2n), [goal, answer(2n, text, 2n)], 2n);

  const body = prose(page);
  await expect(body).toContainText('The fault is in keeper_client.go:228.');
  await expect(body).toContainText('See the notes (notes.md#L4) and README.md.');
  await expect(body, 'A bracket before a word that is not a path stays text.').toContainText('An index stays as written: f[0](x).');
  await expect(body, 'A link of the web keeps its source text in the inert mode.').toContainText('[notes](https://example.invalid/notes)');
  const shown = await body.textContent();
  expect(shown, 'No local path is printed in full.').not.toContain('/fixture/text/src');
  expect(shown?.split('An index')[0], 'No local link keeps its brackets.').not.toContain('](');
  await expect(body.locator('a, button'), 'A local file opens nothing.').toHaveCount(0);
  await expect(body.locator('[title="/fixture/text/src/client/internal/runner/keeper_client.go:228"]')).toHaveText('keeper_client.go:228');
});

textTest('1796: text on a fence line stays visible and a closing line with text ends the block', async ({ page, rig }) => {
  const text = [
    '```sh run this first',
    'echo one',
    '```',
    '',
    '```bash',
    'echo two',
    '``` and then the prose goes on.',
    'After the block.',
  ].join('\n');
  await openLead(page, rig, idle(2n), [goal, answer(2n, text, 2n)], 2n);

  const body = prose(page);
  const code = body.locator('pre > code');
  await expect(code).toHaveText(['echo one', 'echo two']);
  await expect(body.getByText('sh run this first', exact), 'An opening line with more than a language word is shown.').toBeVisible();
  await expect(body.locator('pre').getByText('and then the prose goes on.')).toHaveCount(0);
  await expect(body.getByText(/and then the prose goes on\.\s*After the block\./)).toBeVisible();
  await expect(body, 'A single language word is the label of its block and is not shown as text.').not.toContainText('bash');
});

textTest('1798: every note kind of the contract has a sentence and an unknown kind has a neutral one', async ({ page, rig }) => {
  const kinds = Object.values(ThreadNoteKind).filter((kind): kind is ThreadNoteKind => typeof kind === 'number' && kind !== ThreadNoteKind.UNSPECIFIED);
  const unknown = 999 as ThreadNoteKind;
  const items = [goal, ...[...kinds, unknown].map((kind, n) => note(BigInt(n + 2), kind, BigInt(n + 2)))];
  const revision = BigInt(items.length);
  await openLead(page, rig, idle(revision), items, revision);

  const notes = region(page).locator('.mc-note');
  await expect(notes, 'Each stored note draws one row.').toHaveCount(kinds.length + 1);
  for (const row of await notes.allTextContents()) expect(row.trim(), 'No note row is empty.').not.toBe('');
  await expect(notes.last()).toHaveText('The thread holds a note that this page cannot show.');
  await expect(notes.filter({ hasText: 'The level could not be lowered, and the agent was stopped.' })).toHaveCount(1);
});

textTest('1798: direction and control characters of a message are shown as marks', async ({ page, rig }) => {
  const text = 'Safe \u202Edesrever\u202C text\u0007 and `co\u2066de\u2069`, next\u0085line \u009B1m';
  await openLead(page, rig, idle(2n), [goal, answer(2n, text, 2n)], 2n);

  const body = prose(page);
  await expect(body).toContainText('Safe');
  const shown = (await body.textContent()) ?? '';
  expect(shown, 'No direction control reaches the page as a character.').not.toMatch(/[\u202A-\u202E\u2066-\u2069\u200E\u200F\u061C]/);
  expect(shown, 'No control character reaches the page as a character.').not.toMatch(/[\u0000-\u0008\u000B-\u001F\u007F-\u009F]/);
  for (const mark of ['RLO', 'PDF', 'LRI', 'PDI', 'U+0085', 'U+009B']) await expect(body.locator('.ctl', { hasText: mark })).toHaveCount(1);
  await expect(body.getByText('\u2407')).toBeVisible();
});

textTest('1789: the sidebar shows the lead in the state of its column', async ({ page, rig }, info) => {
  test.skip(info.project.name === 'phone', 'The sidebar is folded away at the phone width.');
  const started = 'The answer has started.';
  const peer = await openLead(page, rig, working(2n), [goal, answer(2n, started, 2n)], 2n);
  await expect(region(page).getByText(started, exact)).toBeVisible();
  await page.getByRole('button', { name: 'Expand ' + repository.name, ...exact }).click();
  await page.getByRole('button', { name: 'Expand ' + project.name, ...exact }).click();
  const row = page.locator('.tree-row.agent').filter({ hasText: 'Project lead' });
  await expect(row.locator('.dot')).toHaveClass(/working/);

  // A raw Idle at a later revision than the thread holds is not shown by the column yet.
  peer.agents.attempts[0]!.send({ change: { case: 'saved', value: idle(9n) } });
  await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.agents.find((agent) => agent.id === id)?.state, lead.id)).toBe('idle');
  await expect(region(page).getByText('Working', exact).first()).toBeVisible();
  await expect(row.locator('.dot'), 'The sidebar follows the column, not the raw record.').toHaveClass(/working/);

  peer.thread.attempts[0]!.send({ change: { case: 'saved', value: answer(2n, started + ' It ended.', 9n) }, position: { value: 2n } });
  await expect(region(page).getByText(started + ' It ended.', exact)).toBeVisible();
  await expect(row.locator('.dot')).toHaveClass(/idle/);
});

textTest('1967: the opening message shows the goal, and the steps of its phase open on demand', async ({ page, rig }) => {
  const steps = 'The project entered 1 Define.\n\nThe steps of 1 Define:\nAgree on the end result with the owner.';
  const opening: Item = { ...goal, phaseSteps: { phaseName: '1 Define', text: steps } };
  await openLead(page, rig, idle(2n), [opening, answer(2n, 'Agreed.', 2n)], 2n);

  const mine = region(page).locator('.mc-msg.mine');
  await expect(mine).toContainText(project.goal);
  await expect(mine, 'The steps stay folded.').not.toContainText('Agree on the end result');
  const fold = mine.getByRole('button', { name: 'Steps of 1 Define', ...exact });
  await expect(fold).toHaveAttribute('aria-expanded', 'false');
  await fold.click();
  await expect(fold).toHaveAttribute('aria-expanded', 'true');
  await expect(mine).toContainText('Agree on the end result with the owner.');
  await fold.click();
  await expect(mine).not.toContainText('Agree on the end result');
});

textTest('chat renders a Markdown report with headings, aligned columns and literal snippets', async ({ page, rig }) => {
  const snippet = 'const ready = left || right;\n  console.log("<b>ok</b>");';
  const text = [
    '## Test **results**', 'Two clients reported.',
    '| Client | Status | Time |', '| :--- | :---: | ---: |',
    '| **Local** | *Passed* | 3 s |',
    '| Remote \\| test | `a | b` | 11 s |',
    'After the table.', '> See `run.ts` for details.', '---',
    '```ts', snippet, '```',
    'Name | Value', '--- | ---', 'Source | <em>literal</em>',
    'Link | [site](https://example.invalid)',
  ].join('\n');
  await openLead(page, rig, idle(2n), [goal, answer(2n, text, 2n)], 2n);
  const body = prose(page);
  await expect(body.getByRole('heading', { name: 'Test results' })).toBeVisible();
  await expect(body.getByRole('table')).toHaveCount(2);
  const table = body.getByRole('table').first();
  await expect(table.getByRole('columnheader')).toHaveText(['Client', 'Status', 'Time']);
  await expect(table.getByRole('cell')).toHaveText(['Local', 'Passed', '3 s', 'Remote | test', 'a | b', '11 s']);
  await expect(table.locator('td b')).toHaveText('Local');
  await expect(table.locator('td em')).toHaveText('Passed');
  await expect(table.locator('td code')).toHaveText('a | b');
  await expect(table.locator('td').nth(1)).toHaveCSS('text-align', 'center');
  await expect(table.locator('td').nth(2)).toHaveCSS('text-align', 'right');
  await expect(body.locator('blockquote code')).toHaveText('run.ts');
  await expect(body.getByRole('separator')).toHaveCount(1);
  expect(await body.locator('pre > code').textContent()).toBe(snippet);
  await expect(body.getByRole('table').last().locator('a, em')).toHaveCount(0);
  await expect(body.getByRole('table').last()).toContainText('<em>literal</em>');
  await expect(body.getByText('After the table.', exact)).toBeVisible();
});

textTest('wide Markdown and an unfinished code block stay inside the chat', async ({ page, rig }) => {
  const header = Array.from({ length: 12 }, (_, i) => 'Column ' + i).join(' | ');
  const literal = '| one | two |\n| --- | --- |\n' + 'x'.repeat(240);
  const text = ['A | B', '--- | --- | ---', '', header, Array(12).fill('---').join(' | '),
    Array(12).fill('Value').join(' | '), '', '```text', literal].join('\n');
  await openLead(page, rig, working(2n), [goal, answer(2n, text, 2n)], 2n);
  const body = prose(page);
  await expect(body.getByRole('table')).toHaveCount(1);
  await expect(body.locator('p')).toContainText('--- | --- | ---');
  expect(await body.locator('pre code').textContent()).toBe(literal);
  for (const box of [body.getByRole('table').locator('..'), body.locator('pre')]) {
    expect(await box.evaluate(el => el.scrollWidth > el.clientWidth && getComputedStyle(el).overflowX === 'auto')).toBe(true);
  }
  expect(await body.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
});

textTest('a streaming reply turns into a table when its divider arrives', async ({ page, rig }) => {
  const header = '| Test | Result |';
  const peer = await openLead(page, rig, working(2n), [goal, answer(2n, header, 2n)], 2n);
  const body = prose(page);
  await expect(body.locator('p')).toHaveText(header);
  const partial = header + '\n| --- | --- |\n| `run.ts` | Pa';
  const update = (text: string, revision: bigint) => peer.thread.attempts[0]!.send({
    change: { case: 'saved', value: answer(2n, text, revision) }, position: { value: revision },
  });
  update(partial, 3n);
  await expect(body.getByRole('cell')).toHaveText(['run.ts', 'Pa']);
  update(partial + 'ssed |\n\n```js\nif (a || b) {\n  run();\n}\n```', 4n);
  await expect(body.getByRole('cell')).toHaveText(['run.ts', 'Passed']);
  await expect(body.locator('pre[data-language="js"] > code')).toHaveText('if (a || b) { run(); }');
});

textTest('a long command stays visible after a follow-up until the tool reports its result', async ({ page, rig }) => {
  const command = (status: ToolStatus, threadRevision: bigint): Item => ({
    number: 2n, turn: 1n, threadRevision, beganAt: timestampFromMs(Date.now() - 390_000),
    kind: ThreadItemKind.TOOLS, content: { case: 'tool', value: { title: 'Run tests', kind: ToolKind.EXECUTE, status } },
  });
  const followUp = { ...goal, number: 3n, threadRevision: 3n };
  const peer = await openLead(page, rig, working(3n), [goal, command(ToolStatus.PENDING, 2n), followUp], 3n);
  const status = region(page).locator('.mc-working');
  await expect(status).toHaveText('Waiting for command result · 6 min elapsed');
  const update = (value: Item, revision: bigint) => peer.thread.attempts[0]!.send({
    change: { case: 'saved', value }, position: { value: revision },
  });
  update(command(ToolStatus.IN_PROGRESS, 4n), 4n);
  await expect(status).toHaveText('Waiting for command result · 6 min elapsed');
  update(command(ToolStatus.COMPLETED, 5n), 5n);
  await expect(status).toHaveText('Working');
});

textTest('an earlier turn cannot leave a stale command timer in the next turn', async ({ page, rig }) => {
  const previous: Item = {
    number: 2n, turn: 1n, threadRevision: 2n, beganAt: timestampFromMs(Date.now() - 390_000),
    kind: ThreadItemKind.TOOLS, content: { case: 'tool', value: { title: 'Run tests', kind: ToolKind.EXECUTE, status: ToolStatus.PENDING } },
  };
  await openLead(page, rig, { ...working(3n), activeTurn: 3n }, [goal, previous, { ...goal, number: 3n, turn: 3n, threadRevision: 3n }], 3n);
  await expect(region(page).locator('.mc-working')).toHaveText('Working');
});

textTest('a quiet tool gains an elapsed time without another chat event and loses it on failure', async ({ page, rig }) => {
  const time = Date.now();
  await page.clock.install({ time });
  const tool = (status: ToolStatus, threadRevision: bigint): Item => ({
    number: 2n, turn: 1n, threadRevision, beganAt: timestampFromMs(time),
    kind: ThreadItemKind.TOOLS, content: { case: 'tool', value: { title: 'Read file', kind: ToolKind.READ, status } },
  });
  const peer = await openLead(page, rig, working(2n), [goal, tool(ToolStatus.IN_PROGRESS, 2n)], 2n);
  const status = region(page).locator('.mc-working');
  await expect(status).toHaveText('Working');
  await page.clock.fastForward(90_000);
  await expect(status).toHaveText('Waiting for tool result · 1 min elapsed');
  await page.clock.fastForward(60_000);
  await expect(status).toHaveText('Waiting for tool result · 2 min elapsed');
  peer.thread.attempts[0]!.send({
    change: { case: 'saved', value: tool(ToolStatus.FAILED, 3n) }, position: { value: 3n },
  });
  await expect(status).toHaveText('Working');
});

textTest('a late tool result updates its own row and leaves the current turn alone', async ({ page, rig }) => {
  const tool = (number: bigint, turn: bigint, title: string, status: ToolStatus, threadRevision = number): Item => ({
    number, turn, threadRevision, beganAt: timestampFromMs(Date.now() - 390_000),
    kind: ThreadItemKind.TOOLS, content: { case: 'tool', value: { title, kind: ToolKind.EXECUTE, status, preview: 'Running a check' } },
  });
  const peer = await openLead(page, rig, { ...working(5n), activeTurn: 3n }, [
    goal, tool(2n, 1n, 'Earlier check', ToolStatus.IN_PROGRESS),
    { ...goal, number: 3n, turn: 3n, threadRevision: 3n },
    tool(4n, 3n, 'Current check', ToolStatus.PENDING), tool(5n, 3n, 'Other check', ToolStatus.COMPLETED),
  ], 5n);
  const chat = region(page);
  await expect(chat.getByText('No result reported', exact)).toBeVisible();
  const save = (value: Item) => peer.thread.attempts[0]!.send({
    change: { case: 'saved', value }, position: { value: value.threadRevision! },
  });
  save(tool(2n, 1n, 'Earlier check', ToolStatus.FAILED, 6n));
  await expect(chat.getByText('Errored', exact)).toBeVisible();
  await expect(chat.locator('.mc-working')).toHaveText('Waiting for command result · 6 min elapsed');
  await chat.getByRole('button', { name: 'Show pending tool' }).click();
  const current = chat.locator('li[data-tool-item="4"]');
  await expect(current.locator('pre').filter({ hasText: /^Current check$/ })).toBeVisible();
  await expect(current.getByText('Running a check', exact)).toBeVisible();
  peer.agents.attempts[0]!.send({ change: { case: 'saved', value: idle(6n) } });
  await expect(chat.locator('.mc-working')).toHaveCount(0);
  await expect(chat.getByText('No result reported', exact)).toBeVisible();
  await expect(chat.getByRole('button', { name: 'Show unconfirmed tool' })).toBeVisible();
  save(tool(4n, 3n, 'Current check', ToolStatus.COMPLETED, 7n));
  await expect(chat.getByText('No result reported', exact)).toHaveCount(0);
  await expect(chat.getByRole('button', { name: 'Show unconfirmed tool' })).toHaveCount(0);
  await expect(chat.getByText('Idle', exact)).toBeVisible();
});

textTest('a quiet turn counts from its own start, ignores follow-ups and clears on fresh progress', async ({ page, rig }) => {
  const time = Date.now();
  await page.clock.install({ time });
  const agent = { ...working(4n), activeTurn: 3n, lastOutputAt: timestampFromMs(time - 90 * 60_000) };
  const peer = await openLead(page, rig, agent, [
    goal, answer(2n, 'I finished everything.', 2n),
    { ...goal, number: 3n, turn: 3n, threadRevision: 3n, beganAt: timestampFromMs(time - 21 * 60_000) },
    { ...goal, number: 4n, turn: 3n, threadRevision: 4n, beganAt: timestampFromMs(time) },
  ], 4n);
  const status = region(page).locator('.mc-working');
  await expect(status).toContainText('No output for 21 min');
  await page.clock.fastForward(60_000);
  await expect(status).toContainText('No output for 22 min');
  await region(page).getByRole('button', { name: 'Show the message that started this turn' }).click();
  await expect(region(page).locator('[data-message-item="3"]')).toBeFocused();
  peer.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...agent, lastOutputAt: timestampFromMs(time + 60_000) } } });
  await expect(status).toHaveText('Working');
  peer.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...agent, stopping: true } } });
  await expect(status).toHaveText('Stopping');
});

textTest('an idle agent with a usage hold shows that messages are queued', async ({ page, rig }) => {
  await openLead(page, rig, { ...idle(1n), hasUsageHeldMessages: true }, [goal], 1n);
  await expect(region(page).getByText('Messages queued until usage resets', exact)).toBeVisible();
});

textTest('a tool loaded from history updates the open output once when its result arrives', async ({ page, rig }) => {
  const tool = (status: ToolStatus, threadRevision: bigint, outputBytes: bigint): Item => ({
    number: 2n, turn: 1n, threadRevision, kind: ThreadItemKind.TOOLS,
    content: { case: 'tool', value: { title: 'Background check', kind: ToolKind.EXECUTE, status, outputBytes } },
  });
  const peer = await openLead(page, rig, working(3n), [answer(3n, 'Still working.', 3n)], 3n, true);
  await expect.poll(() => peer.history.calls.length).toBe(1);
  peer.history.calls[0]!.reply({ items: [goal, tool(ToolStatus.IN_PROGRESS, 2n, 5n)] });
  const chat = region(page);
  await chat.locator('summary').getByText('Background check', exact).click();
  await chat.getByRole('button', { name: 'Open whole output' }).click();
  await expect.poll(() => peer.output.calls.length).toBe(1);
  peer.output.calls[0]!.reply({ text: 'start' });
  const panel = page.getByRole('dialog', { name: 'Whole output' });
  await expect(panel.locator('pre')).toHaveText('start');
  peer.thread.attempts[0]!.send({ change: { case: 'saved', value: tool(ToolStatus.IN_PROGRESS, 4n, 9n) }, position: { value: 2n } });
  peer.thread.attempts[0]!.send({ change: { case: 'saved', value: tool(ToolStatus.FAILED, 5n, 9n) }, position: { value: 3n } });
  await expect.poll(() => peer.output.calls.length).toBe(2);
  expect(peer.output.calls[1]!.body).toMatchObject({ agentId: lead.id, item: 2n });
  peer.output.calls[1]!.reply({ text: 'start\nerr' });
  await expect(panel.locator('pre')).toHaveText('start\nerr');
  await page.keyboard.press('Escape');
  await expect(chat.getByText('Errored', exact)).toBeVisible();
});

textTest('each pending tool keeps its own timer through concurrent results', async ({ page, rig }) => {
  const tool = (number: bigint, elapsed: number, status: ToolStatus, threadRevision = number): Item => ({
    number, turn: 1n, threadRevision, beganAt: timestampFromMs(Date.now() - elapsed),
    kind: ThreadItemKind.TOOLS, content: { case: 'tool', value: { title: 'Check', kind: ToolKind.READ, status } },
  });
  const peer = await openLead(page, rig, working(3n), [goal, tool(2n, 390_000, ToolStatus.PENDING), tool(3n, 150_000, ToolStatus.IN_PROGRESS)], 3n);
  const status = region(page).locator('.mc-working');
  await expect(status).toHaveText('Waiting for 2 tool results · 6 min elapsed');
  peer.thread.attempts[0]!.send({ change: { case: 'saved', value: tool(2n, 390_000, ToolStatus.COMPLETED, 4n) }, position: { value: 2n } });
  await expect(status).toHaveText('Waiting for tool result · 2 min elapsed');
});

textTest('time spent queued is excluded from silence even when an earlier message opens a later turn', async ({ page, rig }) => {
  const now = Date.now();
  await page.clock.install({ time: now });
  const queued = { ...goal, number: 2n, turn: 2n, threadRevision: 4n,
    beganAt: timestampFromMs(now - 70 * 60_000), turnOpenedAt: timestampFromMs(now - 60_000) };
  const later = { ...goal, number: 3n, turn: 3n, threadRevision: 3n, beganAt: timestampFromMs(now - 30 * 60_000) };
  await openLead(page, rig, { ...working(4n), activeTurn: 2n, lastOutputAt: timestampFromMs(now - 25 * 60_000) }, [goal, queued, later], 4n);
  const status = region(page).locator('.mc-working');
  await expect(status).toHaveText('Working');
  await page.clock.fastForward(20 * 60_000);
  await expect(status).toContainText('No output for 21 min');
});
