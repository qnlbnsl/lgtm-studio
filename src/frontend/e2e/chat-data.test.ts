import { WEB_CONTRACT } from '@lgtm/api/revision';
import { fileURLToPath } from 'node:url';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ChatScope, ChatService } from '@lgtm/api/chats';
import { ClientService } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, test, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentProbe, serveAgentServer } from './support/agent-server';
import type {} from './support/chat-data.probe';

const entry = fileURLToPath(new URL('./support/chat-data.probe.ts', import.meta.url));
const chat = { id: 'one', agentId: 'agent', scope: ChatScope.REPOSITORY, repositoryId: 'repo', title: 'First' };
const current = (page: Page) => page.evaluate(() => window.chatData.current());

let site: Awaited<ReturnType<typeof serveAgentProbe>>;
test.beforeAll(async () => { site = await serveAgentProbe(entry); });
test.afterAll(async () => { await site?.stop(); });

async function fixture(page: Page) {
  const list = controlledAgentUnary(ChatService.method.listChats);
  const create = controlledAgentUnary(ChatService.method.createChat);
  const rename = controlledAgentUnary(ChatService.method.renameChat);
  const summary = controlledAgentUnary(ChatService.method.getReadUp);
  const save = controlledAgentUnary(ChatService.method.setReadUp);
  const propose = controlledAgentUnary(ChatService.method.proposePromotion);
  const answer = controlledAgentUnary(ChatService.method.answerPromotion);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const machines = controlledAgentWatch(ClientService.method.watchClients);
  const repos = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const server = await serveAgentServer({
    pageOrigin: site.origin,
    routes(router) {
      router.service(SessionService, {
        getServer: () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
          services: [ProjectService.typeName, AgentService.typeName, ChatService.typeName] }),
      });
      for (const method of [list, create, rename, summary, save, propose, answer, agents, machines, repos, projects]) method.register(router);
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {});
    },
  });
  await page.clock.install();
  await page.goto(site.origin);
  await page.evaluate((address) => window.chatData.start(address), server.origin);
  await expect.poll(() => [list.calls.length, summary.calls.length]).toEqual([1, 1]);
  list.calls[0]!.reply({ chats: [chat] });
  summary.calls[0]!.reply({ text: 'Original' });
  await expect.poll(() => current(page)).toMatchObject({ first: ['First'], second: ['First'], summary: 'Original' });
  return {
    list, create, rename, summary, save, propose, answer, agents, machines, repos, projects, origin: server.origin,
    async close() {
      if (!page.isClosed()) await page.evaluate(() => window.chatData.stop());
      await server.stop();
    },
  };
}

test('The chat readers share one poll, isolate parents and refresh when their agent changes.', async ({ page }) => {
  const f = await fixture(page);
  try {
    await page.evaluate((scope) => window.chatData.mount({ scope, projectId: 'repo' }), ChatScope.PROJECT);
    await expect.poll(() => f.list.calls.length).toBe(2);
    expect(f.list.calls[1]!.body).toMatchObject({ scope: ChatScope.PROJECT, projectId: 'repo', repositoryId: '' });
    expect(await current(page)).toMatchObject({ first: ['First'], second: [], loading: true });
    f.list.calls[1]!.refuse(new ConnectError('This project is unavailable.', Code.NotFound));
    await expect.poll(() => current(page)).toMatchObject({ loading: false, error: 'This project is unavailable.' });
    await page.evaluate(() => window.chatData.mount());
    f.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [{ id: chat.agentId, chatId: chat.id, state: AgentState.STOPPED }] } } });
    await expect.poll(() => f.list.calls.length).toBe(3);
    f.list.calls[2]!.reply({ chats: [{ ...chat, title: 'Renamed elsewhere' }] });
    await expect.poll(() => current(page)).toMatchObject({ first: ['Renamed elsewhere'], second: ['Renamed elsewhere'], error: '' });
    await page.clock.fastForward(16_000);
    await expect.poll(() => f.list.calls.length).toBe(4);
  } finally { await f.close(); }
});

test('Streaming output updates history immediately and bounds list and read-up polls during a turn', async ({ page }) => {
  const f = await fixture(page);
  try {
    const agent = { id: chat.agentId, chatId: chat.id, state: AgentState.WORKING, threadRevision: 1n };
    const feed = f.agents.attempts[0]!;
    feed.send({ change: { case: 'all', value: { agents: [agent] } } });
    await expect.poll(() => [f.list.calls.length, f.summary.calls.length]).toEqual([2, 2]);
    await page.clock.pauseAt(new Date(await page.evaluate(() => Date.now()) + 1000));
    const other = { ...chat, id: 'other', agentId: 'other-agent', title: 'Other', updatedAt: { seconds: 10n } };
    f.list.calls[1]!.reply({ chats: [other, chat] });
    f.summary.calls[1]!.reply({ text: 'Updated' });
    await expect.poll(() => current(page)).toMatchObject({ first: ['Other', 'First'], summary: 'Updated' });
    for (const revision of [2n, 3n, 4n]) {
      const seconds = 10n + revision;
      feed.send({ change: { case: 'saved', value: { ...agent, threadRevision: revision, lastOutputAt: { seconds } } } });
      await expect.poll(() => current(page)).toMatchObject({ output: Number(seconds) * 1000 });
      await page.clock.fastForward(500);
    }
    expect([f.list.calls.length, f.summary.calls.length]).toEqual([2, 2]);
    expect(await current(page)).toMatchObject({ first: ['First', 'Other'] });
    await page.clock.fastForward(1100);
    await expect.poll(() => [f.list.calls.length, f.summary.calls.length]).toEqual([3, 3]);
    f.list.calls[2]!.reply({ chats: [other, { ...chat, promotion: { id: 'proposal', goal: 'Build it' } }] });
    f.summary.calls[2]!.reply({ text: 'Agent edit' });
    await expect.poll(() => current(page)).toMatchObject({ first: ['First', 'Other'], promotion: 'proposal', summary: 'Agent edit' });
    // Tools can write again without producing another output event.
    await page.clock.fastForward(2400);
    expect([f.list.calls.length, f.summary.calls.length]).toEqual([3, 3]);
    await page.clock.fastForward(200);
    await expect.poll(() => [f.list.calls.length, f.summary.calls.length]).toEqual([4, 4]);
    feed.send({ change: { case: 'saved', value: { ...agent, state: AgentState.IDLE } } });
    await expect.poll(async () => (await current(page)).output).toBeUndefined();
    f.list.calls[3]!.reply({ chats: [chat] });
    f.summary.calls[3]!.reply({ text: 'Finishing' });
    await expect.poll(() => current(page)).toMatchObject({ summary: 'Finishing', first: ['First'] });
    await page.clock.fastForward(500);
    await expect.poll(() => [f.list.calls.length, f.summary.calls.length]).toEqual([5, 5]);
    f.list.calls[4]!.reply({ chats: [{ ...chat, title: 'Done' }] });
    f.summary.calls[4]!.reply({ text: 'Done' });
    await expect.poll(() => current(page)).toMatchObject({ summary: 'Done', first: ['Done'] });
    await page.clock.fastForward(14_000);
    expect([f.list.calls.length, f.summary.calls.length]).toEqual([5, 5]);
    await page.clock.fastForward(1000);
    await expect.poll(() => [f.list.calls.length, f.summary.calls.length]).toEqual([6, 6]);
  } finally { await f.close(); }
});

test('A reconnect refreshes chat metadata even when the agent snapshot is unchanged', async ({ page }) => {
  const f = await fixture(page);
  try {
    const agents = [{ id: chat.agentId, chatId: chat.id, state: AgentState.IDLE }];
    f.agents.attempts[0]!.send({ change: { case: 'all', value: { agents } } });
    await expect.poll(() => [f.list.calls.length, f.summary.calls.length]).toEqual([2, 2]);
    f.list.calls[1]!.reply({ chats: [chat] });
    f.summary.calls[1]!.reply({ text: 'Before disconnect' });
    await expect.poll(() => current(page)).toMatchObject({ summary: 'Before disconnect' });
    f.agents.attempts[0]!.send(Code.Aborted);
    await expect.poll(() => f.agents.attempts.length).toBe(2);
    f.agents.attempts[1]!.send({ change: { case: 'all', value: { agents } } });
    await expect.poll(() => [f.list.calls.length, f.summary.calls.length]).toEqual([3, 3]);
    f.list.calls[2]!.reply({ chats: [{ ...chat, title: 'Changed elsewhere' }] });
    f.summary.calls[2]!.reply({ text: 'After reconnect' });
    await expect.poll(() => current(page)).toMatchObject({ first: ['Changed elsewhere'], summary: 'After reconnect' });
  } finally { await f.close(); }
});

test('A promotion conflict keeps one chat. Approval waits for the project and its new lead.', async ({ page }) => {
  const f = await fixture(page);
  try {
    const deadline = (method: string) => page.waitForRequest((request) =>
      request.method() === 'POST' && request.url().endsWith('/' + method))
      .then((request) => Number(request.headers()['connect-timeout-ms']));
    const proposalTimeout = deadline('ProposePromotion');
    const propose = page.evaluate(() => window.chatData.propose());
    await expect.poll(() => f.propose.calls.length).toBe(1);
    expect(await proposalTimeout).toBe(30_000);
    f.propose.calls[0]!.reply({ promotion: { id: 'proposal', goal: 'Build it' } });
    await propose;
    await expect.poll(() => current(page)).toMatchObject({ promotion: 'proposal' });
    const accept = () => page.evaluate(() => window.chatData.accept());
    const answerTimeout = deadline('AnswerPromotion');
    const conflict = accept();
    await expect.poll(() => f.answer.calls.length).toBe(1);
    expect(await answerTimeout).toBe(150_000);
    f.answer.calls[0]!.refuse(new ConnectError('The changes overlap.', Code.FailedPrecondition));
    expect(await conflict).toBeUndefined();
    expect(await current(page)).toMatchObject({ first: ['First'], promotion: 'proposal', toasts: ['The changes overlap.'] });
    const retry = accept();
    await expect.poll(() => f.answer.calls.length).toBe(2);
    expect(f.answer.calls[1]!.requestKey).not.toBe(f.answer.calls[0]!.requestKey);
    expect(f.answer.calls[1]!.body).toMatchObject({ promotionId: 'proposal', accept: true, goal: 'Build and verify it' });
    const projectId = 'new-project';
    const agentId = 'new-lead';
    f.answer.calls[1]!.reply({ projectId, agentId });
    await retry;
    await expect.poll(() => current(page)).toMatchObject({ first: [], second: [], waiting: true });
    await expect.poll(() => f.agents.attempts.length).toBe(2);
    f.machines.attempts[0]!.send({ change: { case: 'all', value: { clients: [] } } });
    f.repos.attempts[0]!.send({ change: { case: 'all', value: { repositories: [{ id: 'repo' }] } } });
    f.agents.attempts[1]!.send({ change: { case: 'all', value: { agents: [{ id: agentId, role: AgentRole.PROJECT_LEAD, projectId }] } } });
    f.projects.attempts[0]!.send({ change: { case: 'all', value: { projects: [{ id: projectId, leadAgentId: agentId, repositoryId: 'repo' }] } } });
    await expect.poll(() => current(page)).toMatchObject({ waiting: false });
  } finally { await f.close(); }
});

test('A read-up save supersedes an older poll and stops if the fresh read fails', async ({ page }) => {
  const f = await fixture(page);
  try {
    await page.clock.fastForward(15_000);
    await expect.poll(() => f.summary.calls.length).toBe(2);
    const save = page.evaluate(() => window.chatData.save('My draft'));
    await expect.poll(() => f.summary.calls.length).toBe(3);
    await expect.poll(() => f.summary.calls[1]!.aborted).toBe(true);
    f.summary.calls[2]!.refuse(new ConnectError('Cannot read this repository.', Code.NotFound));
    expect(await save).toBe(false);
    expect(f.save.calls).toHaveLength(0);
    await expect.poll(() => current(page)).toMatchObject({ summary: 'Original', toasts: ['Cannot read this repository.'] });
  } finally { await f.close(); }
});

test('A write replaces a stale read immediately and a new session forgets the old data.', async ({ page }) => {
  const f = await fixture(page);
  try {
    await page.evaluate(() => window.chatData.refresh());
    await expect.poll(() => f.list.calls.length).toBe(2);
    const rename = page.evaluate(() => window.chatData.rename('New title'));
    await expect.poll(() => f.rename.calls.length).toBe(1);
    expect(f.rename.calls[0]!.requestKey).toBeTruthy();
    f.rename.calls[0]!.reply({ chat: { ...chat, title: 'New title' } });
    expect(await rename).toBe(true);
    await expect.poll(() => f.list.calls[1]!.aborted).toBe(true);
    await expect.poll(() => current(page)).toMatchObject({ first: ['New title'], second: ['New title'] });
    const save = page.evaluate(() => window.chatData.save('Revised'));
    await expect.poll(() => f.summary.calls.length).toBe(2);
    f.summary.calls[1]!.reply({ text: 'Original' });
    await expect.poll(() => f.save.calls.length).toBe(1);
    expect(f.save.calls[0]!.body).toMatchObject({ repositoryId: 'repo', text: 'Revised' });
    f.save.calls[0]!.reply({});
    expect(await save).toBe(true);
    await expect.poll(() => current(page)).toMatchObject({ summary: 'Revised' });
    await expect.poll(() => f.list.calls.length).toBe(3);
    f.list.calls[2]!.reply({ chats: [{ ...chat, title: 'New title' }] });
    const obsolete = page.evaluate(() => window.chatData.rename('Another title'));
    await expect.poll(() => f.rename.calls.length).toBe(2);
    await page.evaluate((address) => window.chatData.connect(address), f.origin);
    expect(await obsolete).toBe(false);
    await expect.poll(() => current(page)).toMatchObject({ first: [], second: [], summary: '', loading: true, toasts: [] });
  } finally { await f.close(); }
});

test('A lost creation reply replays one chat. A new request gets a fresh key and reports a refusal.', async ({ page }) => {
  const f = await fixture(page);
  try {
    const attempt = () => page.evaluate(() => window.chatData.create('Check the release'));
    // Closing the socket alone can make the browser retry before it reports the lost response.
    await page.route('**/lgtm.v1.ChatService/CreateChat', async (route) => {
      await route.fetch();
      await route.abort();
    }, { times: 1 });
    const first = attempt();
    await expect.poll(() => f.create.calls.length).toBe(1);
    const key = f.create.calls[0]!.requestKey;
    expect(key).toBeTruthy();
    f.create.calls[0]!.commitReply({ chat: { ...chat, id: 'two', title: 'Release' } });
    expect(await first).toBeUndefined();
    expect(await attempt()).toBe('two');
    expect(f.create.calls[1]).toMatchObject({ replayed: true, requestKey: key });
    await expect.poll(() => current(page)).toMatchObject({ first: ['Release', 'First'], second: ['Release', 'First'] });
    const third = attempt();
    await expect.poll(() => f.create.calls.length).toBe(3);
    expect(f.create.calls[2]!.requestKey).not.toBe(key);
    f.create.calls[2]!.refuse(new ConnectError('The machine is at capacity.', Code.FailedPrecondition));
    expect(await third).toBeUndefined();
    expect((await current(page)).toasts).toContain('The machine is at capacity.');
  } finally { await f.close(); }
});
