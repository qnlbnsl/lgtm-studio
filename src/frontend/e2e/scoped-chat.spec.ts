import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, ThreadItemKind, type AgentSchema, type WatchAgentsResponseSchema } from '@lgtm/api/agents';
import { ChatScope, ChatService, ChatState, type ChatSchema } from '@lgtm/api/chats';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectKind, ProjectService, type WatchProjectsResponseSchema } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { RequestService, RequestState } from '@lgtm/api/requests';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

const client = { id: 'machine', name: 'Fixture', state: ClientState.ONLINE };
const folder = { id: 'folder', clientId: client.id, resolvedPath: '/fixture' };
const repo = { id: 'repo', name: 'Notebook', folders: [folder] };
const project = { id: 'work', name: 'Release notes', leadAgentId: 'lead', repositoryId: repo.id, clientId: client.id, folderId: folder.id };
const main = { ...project, id: 'checkout', name: repo.name, kind: ProjectKind.REPOSITORY, leadAgentId: 'canonical' };
const lead = { id: 'lead', name: 'Project lead', clientId: client.id, harness: 'codex', projectId: project.id,
  role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, threadRevision: 1n };
const canonical = { ...lead, id: 'canonical', name: 'Repository agent', role: AgentRole.REPOSITORY_AGENT, projectId: main.id };
const agent = (chatId: string, parent = canonical) => ({ ...parent, id: 'session-' + chatId, chatId, name: 'Chat agent' });
const repositoryChat = { id: 'one', scope: ChatScope.REPOSITORY, repositoryId: repo.id, agentId: 'session-one', title: 'Index files', state: ChatState.OPEN };
const earlier = { ...repositoryChat, id: 'two', agentId: 'session-two', title: 'Old notes', state: ChatState.CLOSED };
const side = { id: 'side', scope: ChatScope.PROJECT, projectId: project.id, agentId: 'session-side', title: 'Side question', state: ChatState.OPEN };
const worker = { ...lead, id: 'worker', name: 'Build worker', teamId: 'build', startedByAgentId: lead.id, role: AgentRole.BUILDER };
type Agent = MessageInitShape<typeof AgentSchema>;
type Chat = MessageInitShape<typeof ChatSchema>;
const wait = (signal: AbortSignal) => new Promise<void>((resolve) => {
  if (signal.aborted) resolve();
  else signal.addEventListener('abort', () => resolve(), { once: true });
});

async function serveChats(pageOrigin: string) {
  const agents = controlledWatch<MessageInitShape<typeof WatchAgentsResponseSchema>>();
  const projects = controlledWatch<MessageInitShape<typeof WatchProjectsResponseSchema>>();
  const rows: Agent[] = [lead, canonical, worker, agent('one'), agent('sibling'), { ...agent('two'), state: AgentState.STOPPED, canResume: true },
    { ...agent('side', lead), role: AgentRole.UNSPECIFIED, state: AgentState.WORKING, activeTurn: 1n }];
  const chats: Chat[] = [repositoryChat, earlier, side, {
    ...repositoryChat, id: 'sibling', agentId: 'session-sibling', title: 'Other work',
  }].map((chat) => ({ ...chat }));
  const calls: unknown[] = [];
  let summary = '**Keep** fixtures isolated.';
  let fail = true;
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: 1, signedIn: true,
      services: [ProjectService, AgentService, ChatService, WorkService, RequestService].map((s) => s.typeName),
    }));
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [client] } } };
      await wait(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repo] } } };
      await wait(signal);
    });
    router.rpc(ProjectService.method.watchProjects, (_, { signal }) => {
      const stream = projects.read(signal);
      projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects: [main, project] } } });
      return stream;
    });
    router.rpc(AgentService.method.watchAgents, (_, { signal }) => {
      const stream = agents.read(signal);
      agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: rows } } });
      return stream;
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await wait(signal);
    });
    router.rpc(WorkService.method.watchTeams, async function* ({ projectId }, { signal }) {
      yield { change: { case: 'all', value: { teams: [{ id: 'build', projectId, name: 'Build team', leadAgentId: lead.id }] } } };
      await wait(signal);
    });
    router.rpc(WorkService.method.getWorkflow, () => ({}));
    router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { stages: [] } } };
      await wait(signal);
    });
    router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { requests: [{
        id: 'question', agentId: 'session-side', projectId: project.id, state: RequestState.OPEN,
        body: { case: 'question', value: { message: 'Which section needs an example?' } },
      }] } } };
      await wait(signal);
    });
    router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { settings: [] } } };
      await wait(signal);
    });
    router.rpc(AgentService.method.watchThread, async function* ({ agentId }, { signal }) {
      yield { change: { case: 'all', value: { threadRevision: 1n, items: [{
        number: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT,
        content: { case: 'text', value: 'Notes from **' + (agentId === 'promoted' ? 'session-one' : agentId) + '**' },
      }, ...(agentId === 'session-side' ? [{ number: 2n, threadRevision: 1n, kind: ThreadItemKind.REQUEST, requestId: 'question' }] : [])] } } };
      await wait(signal);
    });
    router.rpc(AgentService.method.sendMessage, ({ agentId, text }) => { calls.push(['send', agentId, text]); return { turn: 2n }; });
    router.rpc(AgentService.method.resumeAgent, ({ agentId, text }) => {
      calls.push(['resume', agentId, text]);
      const chat = chats.find((row) => row.agentId === agentId)!;
      chat.state = ChatState.OPEN;
      const record = rows.find((row) => row.id === agentId)!;
      record.state = AgentState.IDLE;
      agents.attempts.at(-1)!.send({ change: { case: 'saved', value: record } });
      return {};
    });
    router.rpc(ChatService.method.listChats, ({ scope, repositoryId, projectId }) => ({
      chats: chats.filter((row) => row.scope === scope && (row.repositoryId ?? '') === repositoryId && (row.projectId ?? '') === projectId),
    }));
    router.rpc(ChatService.method.getReadUp, () => ({ text: summary }));
    router.rpc(ChatService.method.setReadUp, ({ repositoryId, text }) => { calls.push(['read', repositoryId, text]); summary = text; return {}; });
    router.rpc(ChatService.method.createChat, ({ scope, repositoryId, projectId, text }) => {
      calls.push(['create', scope, repositoryId, projectId, text]);
      if (fail) { fail = false; throw new ConnectError('Try again', Code.FailedPrecondition); }
      const record = agent('fresh', projectId ? lead : canonical);
      rows.push(record);
      agents.attempts.at(-1)!.send({ change: { case: 'saved', value: record } });
      const chat = { id: 'fresh', title: 'Fresh context', scope, repositoryId, projectId, agentId: record.id, state: ChatState.OPEN };
      chats.unshift(chat);
      return { chat };
    });
    router.rpc(ChatService.method.renameChat, ({ chatId, title }) => {
      const chat = chats.find((row) => row.id === chatId)!;
      chat.title = title;
      return { chat };
    });
    router.rpc(ChatService.method.proposePromotion, ({ chatId, goal }) => {
      const promotion = { id: 'proposal', goal };
      chats.find((row) => row.id === chatId)!.promotion = promotion;
      return { promotion };
    });
    router.rpc(ChatService.method.answerPromotion, ({ chatId, promotionId, accept, goal }) => {
      calls.push(['answer', chatId, promotionId, accept, goal]);
      if (!accept) { delete chats.find((row) => row.id === chatId)!.promotion; return {}; }
      if (fail) { fail = false; throw new ConnectError('Overlapping edits', Code.FailedPrecondition); }
      chats.splice(chats.findIndex((row) => row.id === chatId), 1);
      const record = { ...lead, id: 'promoted', projectId: 'new-project' };
      rows.push(record);
      agents.attempts.at(-1)!.send({ change: { case: 'saved', value: record } });
      projects.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...project, id: record.projectId, name: 'Scoped tests', goal, leadAgentId: record.id } } });
      return { projectId: record.projectId, agentId: record.id };
    });
  } });
  return { ...server, calls, chats };
}

type Rig = Awaited<ReturnType<typeof serveChats>> & { open(path: string): Promise<void> };
const chatTest = test.extend<{ rig: Rig }>({
  rig: async ({ website, page }, use) => {
    const web = await serveWebsite(website);
    const server = await serveChats(web.origin);
    const errors: Error[] = [];
    page.on('pageerror', (error) => errors.push(error));
    try {
      const allowed = new Set([web.origin, server.origin]);
      await page.route((url) => !allowed.has(url.origin), (route) => route.abort());
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await use({ ...server, open: async (path) => { await page.goto(web.origin + '/#' + path); } });
      expect(errors).toEqual([]);
    } finally { await Promise.all([web.stop(), server.stop()]); }
  },
});
chatTest.use({ ignoreHTTPSErrors: true });
const message = (page: Page) => page.getByRole('textbox', { name: 'Message', exact: true });
async function list(page: Page) {
  if (page.viewportSize()!.width < 760) await page.getByRole('button', { name: 'Switch chat' }).click();
  return page.getByRole('navigation', { name: 'Chats', exact: true });
}

chatTest('Repository chat edits its read-up, retries creation, renames and resumes an earlier thread', async ({ page, rig }) => {
  await rig.open('/r/repo/chats');
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from canonical');
  const nav = await list(page);
  const read = nav.getByRole('region', { name: 'Repository read-up' });
  await read.getByRole('button', { name: 'Repository read-up' }).click();
  await expect(read).toContainText('Keep fixtures isolated.');
  await read.getByRole('button', { name: 'Edit' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').fill('Preserve the fixtures.');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(read).toContainText('Preserve the fixtures.');
  expect(rig.calls).toContainEqual(['read', 'repo', 'Preserve the fixtures.']);
  await nav.getByRole('link', { name: 'New chat' }).click();
  await expect(page.getByRole('heading', { name: 'New chat' })).toBeVisible();
  await message(page).fill('Inspect folders.');
  await message(page).press('Enter');
  await expect(page.getByRole('alert')).toContainText('retry');
  await expect(message(page)).toHaveValue('Inspect folders.');
  await message(page).press('Enter');
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-fresh');
  expect(rig.calls).toContainEqual(['create', ChatScope.REPOSITORY, 'repo', '', 'Inspect folders.']);
  await page.getByRole('button', { name: 'Chat actions' }).click();
  await page.getByText('Rename chat', { exact: true }).click();
  await dialog.getByRole('textbox').fill('Folder structure');
  await dialog.getByRole('button', { name: 'Rename' }).click();
  await expect(page.getByRole('heading', { name: 'Folder structure' })).toBeVisible();
  await message(page).fill('Explain that.');
  await expect(page.getByRole('button', { name: 'Send', exact: true })).toBeEnabled({ timeout: 15_000 });
  await message(page).press('Enter');
  await expect.poll(() => rig.calls).toContainEqual(['send', 'session-fresh', 'Explain that.']);
  const reopened = await list(page);
  await reopened.getByText(/Earlier chats/).click();
  await reopened.getByRole('link', { name: /Old notes/ }).click();
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-two');
  await message(page).fill('Continue.');
  await expect(page.getByRole('button', { name: 'Resume', exact: true })).toBeEnabled({ timeout: 15_000 });
  await message(page).press('Enter');
  await expect.poll(() => rig.calls).toContainEqual(['resume', 'session-two', 'Continue.']);
  await expect(page.getByRole('button', { name: 'Resume' })).toHaveCount(0);
  await expect((await list(page)).getByRole('link', { name: /Folder structure/ })).toBeVisible();
});

chatTest('Project lead, side thread, questions and team stay separate', async ({ page, rig }) => {
  await rig.open('/home');
  const question = page.getByText('Which section needs an example?', { exact: true }).first();
  await question.click();
  await page.getByRole('link', { name: 'Open thread' }).click();
  await expect(page).toHaveURL(/#\/p\/work\/chats\/side\?req=question$/);
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-side');
  await (await list(page)).getByRole('link', { name: /Project lead/ }).click();
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from lead');
  const nav = await list(page);
  await nav.getByText('Build team').click();
  await expect(nav.getByRole('link', { name: /Build worker/ })).toHaveAttribute('href', '#/p/work/conversation/worker');
  await nav.getByRole('link', { name: /Side question/ }).click();
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-side');
  await expect(page.locator('[data-thread-layout]')).toContainText('Which section needs an example?');
  await expect(page.locator('.sidebar')).not.toContainText('Side question');
  await message(page).fill('Hold this draft.');
  await (await list(page)).getByRole('link', { name: /Project lead/ }).click();
  await expect(message(page)).toHaveValue('');
  await (await list(page)).getByRole('link', { name: /Side question/ }).click();
  await expect(message(page)).toHaveValue('Hold this draft.');
  await (await list(page)).getByRole('link', { name: 'New chat' }).click();
  await expect(page.getByRole('heading', { name: 'New chat' })).toBeVisible();
  await message(page).fill('Other question.');
  await message(page).press('Enter');
  await expect.poll(() => rig.calls).toContainEqual(['create', ChatScope.PROJECT, '', 'work', 'Other question.']);
  await expect(page.getByRole('alert')).toContainText('retry');
  await message(page).press('Enter');
  await expect(page).toHaveURL(/#\/p\/work\/chats\/fresh$/);
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-fresh');
  await expect(page.locator('.sidebar')).not.toContainText('Fresh context');
});

chatTest('A refused promotion preserves the chat until the edited goal succeeds', async ({ page, rig }) => {
  await rig.open('/r/repo/chats');
  const desktop = page.viewportSize()!.width > 760;
  const tree = page.locator('.sidebar');
  if (desktop) {
    await tree.getByRole('button', { name: 'Expand Notebook' }).click();
    await expect(tree.getByRole('link', { name: 'Old notes' })).toHaveCount(0);
    await tree.getByRole('link', { name: 'Index files' }).click();
  } else await (await list(page)).getByRole('link', { name: 'Index files' }).click();
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-one');
  await page.getByRole('button', { name: 'Chat actions' }).click();
  await page.getByText('Promote to project', { exact: true }).click();
  const goal = page.getByRole('textbox', { name: 'Project goal' });
  await goal.fill('Test only changed files.');
  await page.getByRole('button', { name: 'Create project', exact: true }).click();
  await expect(page.getByText('Overlapping edits')).toBeVisible();
  await expect(goal).toHaveValue('Test only changed files.');
  if (desktop) await expect(tree.getByRole('link', { name: 'Index files' })).toBeVisible();
  await goal.fill('Test only changed files. Keep the complete report.');
  await page.getByRole('button', { name: 'Accept', exact: true }).click();
  await expect(page).toHaveURL(/#\/p\/new-project\/conversation\/promoted$/);
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-one');
  if (desktop) {
    await expect(tree.getByRole('link', { name: 'Scoped tests' })).toBeVisible();
    await expect(tree.getByRole('link', { name: 'Index files' })).toHaveCount(0);
    await tree.getByRole('link', { name: 'Other work' }).click();
    await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-sibling');
  }
  expect(rig.calls).toContainEqual(['answer', 'one', 'proposal', true, 'Test only changed files. Keep the complete report.']);
});

chatTest('Denying an incoming request leaves the original thread in place', async ({ page, rig }) => {
  rig.chats[0]!.promotion = { id: 'incoming', goal: 'Suggested goal' };
  await rig.open('/r/repo/chats/one');
  await expect(page.getByRole('textbox', { name: 'Project goal' })).toHaveValue('Suggested goal');
  await page.getByRole('button', { name: 'Deny', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Project goal' })).toHaveCount(0);
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-one');
  expect(rig.calls).toContainEqual(['answer', 'one', 'incoming', false, '']);
});
