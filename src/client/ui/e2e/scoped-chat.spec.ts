import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, ThreadItemKind, type AgentSchema, type WatchAgentsResponseSchema } from '@lgtm/api/agents';
import { ChatScope, ChatService, ChatState, type ChatSchema } from '@lgtm/api/chats';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService, type ProjectSchema, type WatchProjectsResponseSchema } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { RequestService, RequestState } from '@lgtm/api/requests';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

const client = { id: 'machine', name: 'Fixture', state: RunnerState.ONLINE };
const folder = { id: 'folder', runnerId: client.id, resolvedPath: '/fixture' };
const repo = { id: 'repo', name: 'Notebook', folders: [folder] };
const project = { id: 'work', name: 'Release notes', leadAgentId: 'lead', repositoryId: repo.id, runnerId: client.id, folderId: folder.id };
const main = { ...project, id: 'checkout', name: repo.name, kind: ProjectKind.REPOSITORY, leadAgentId: 'canonical' };
const lead = { id: 'lead', name: 'Project lead', runnerId: client.id, harness: 'codex', projectId: project.id,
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
  const projectRows: MessageInitShape<typeof ProjectSchema>[] = [main, project];
  const rows: Agent[] = [lead, canonical, worker, agent('one'), agent('sibling'), { ...agent('two'), state: AgentState.STOPPED, canResume: true },
    { ...agent('side', lead), role: AgentRole.UNSPECIFIED, state: AgentState.WORKING, activeTurn: 1n }];
  const chats: Chat[] = [repositoryChat, earlier, side, {
    ...repositoryChat, id: 'sibling', agentId: 'session-sibling', title: 'Other work',
  }].map((chat) => ({ ...chat }));
  const calls: unknown[] = [];
  let holdAgents = false;
  const sendAgents = () => agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: rows } } });
  let summary = '**Keep** fixtures isolated.';
  let fail = true;
  let promotionGate: Promise<void> | undefined;
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService, AgentService, ChatService, WorkService, RequestService].map((s) => s.typeName),
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [client] } } };
      await wait(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repo] } } };
      await wait(signal);
    });
    router.rpc(ProjectService.method.watchProjects, (_, { signal }) => {
      const stream = projects.read(signal);
      projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects: projectRows } } });
      return stream;
    });
    router.rpc(AgentService.method.watchAgents, (_, { signal }) => {
      const stream = agents.read(signal);
      if (!holdAgents) sendAgents();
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
    router.rpc(WorkService.method.watchReviews, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { series: [] } } };
      await wait(signal);
    });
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
      const record = projectId ? { ...agent('fresh', lead), role: AgentRole.UNSPECIFIED } : agent('fresh');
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
    router.rpc(ChatService.method.answerPromotion, async ({ chatId, promotionId, accept, goal }) => {
      calls.push(['answer', chatId, promotionId, accept, goal]);
      if (!accept) { delete chats.find((row) => row.id === chatId)!.promotion; return {}; }
      if (promotionGate) await promotionGate;
      else if (fail) { fail = false; throw new ConnectError('Overlapping edits', Code.FailedPrecondition); }
      const source = chats.find((row) => row.id === chatId);
      const retired = source?.agentId;
      const index = rows.findIndex((row) => row.id === retired);
      if (!source || !retired || index < 0) throw new ConnectError('Unknown chat', Code.NotFound);
      chats.splice(chats.indexOf(source), 1);
      rows.splice(index, 1);
      agents.attempts.at(-1)!.send({ change: { case: 'removedId', value: retired } });
      const record = { ...lead, id: 'promoted', projectId: 'new-project' };
      rows.push(record);
      agents.attempts.at(-1)!.send({ change: { case: 'saved', value: record } });
      const promoted = { ...project, id: record.projectId, name: 'Scoped tests', goal, leadAgentId: record.id };
      projectRows.push(promoted);
      projects.attempts.at(-1)!.send({ change: { case: 'saved', value: promoted } });
      return { projectId: record.projectId, agentId: record.id };
    });
  } });
  return {
    ...server, calls, chats,
    startTurn() {
      const record = rows.find((row) => row.id === repositoryChat.agentId)!;
      record.state = AgentState.WORKING;
      record.activeTurn = 1n;
    },
    changeReadUp(text: string) { summary = text; },
    holdPromotion() {
      let release!: () => void;
      promotionGate = new Promise<void>((resolve) => { release = resolve; });
      return release;
    },
    async interruptAgents() {
      holdAgents = true;
      const previous = agents.attempts.length;
      agents.attempts.at(-1)!.send(Code.Aborted);
      await expect.poll(() => agents.attempts.length).toBeGreaterThan(previous);
    },
    restoreAgents() { holdAgents = false; sendAgents(); },
  };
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

chatTest('Save warns when the read-up changed between polls and keeps the draft', async ({ page, rig }) => {
  await rig.open('/r/repo/chats/one');
  const nav = await list(page);
  await nav.getByRole('region', { name: 'Repository read-up' }).getByRole('button', { name: 'Edit' }).click();
  const dialog = page.getByRole('dialog');
  const save = dialog.getByRole('button', { name: 'Save' });
  await dialog.getByRole('textbox').fill('My edit');
  rig.changeReadUp('Agent edit');
  await save.click();
  await expect(dialog.getByRole('alert')).toContainText('read-up changed');
  await expect(dialog.getByRole('textbox')).toHaveValue('My edit');
  expect(rig.calls).not.toContainEqual(['read', 'repo', 'My edit']);
  await save.click();
  await expect(dialog).toBeHidden();
  expect(rig.calls).toContainEqual(['read', 'repo', 'My edit']);
});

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
  await expect(message(page)).toBeFocused();
  await page.getByRole('button', { name: 'Chat actions' }).click();
  await page.getByRole('menuitem', { name: 'Rename chat', exact: true }).click();
  await dialog.getByRole('textbox').fill('Folder structure');
  await dialog.getByRole('button', { name: 'Rename' }).click();
  await expect(dialog).toBeHidden();
  const renamed = page.getByRole('region', { name: 'Folder structure', exact: true });
  await expect(renamed.getByRole('heading', { name: 'Folder structure' })).toBeVisible();
  await expect(renamed.locator('[data-thread-layout]')).toContainText('Notes from session-fresh');
  const draft = renamed.getByRole('textbox', { name: 'Message', exact: true });
  const send = renamed.getByRole('button', { name: 'Send', exact: true });
  await expect(page.getByRole('button', { name: 'Connection: Live' })).toBeVisible();
  await draft.fill('Explain that.');
  await expect(draft).toHaveValue('Explain that.');
  await expect(send).toBeEnabled({ timeout: 15_000 });
  await draft.press('Enter');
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

chatTest('A renamed repository chat keeps its draft but cannot send on a stale agent', async ({ page, rig }) => {
  await rig.open('/r/repo/chats/one');
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-one');
  const draft = message(page);
  const send = page.getByRole('button', { name: 'Send', exact: true });
  await draft.fill('Which files?');
  await expect(send).toBeEnabled();
  await page.getByRole('button', { name: 'Chat actions' }).click();
  await page.getByRole('menuitem', { name: 'Rename chat' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').fill('Check index');
  await rig.interruptAgents();
  await dialog.getByRole('button', { name: 'Rename' }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole('heading', { name: 'Check index' })).toBeVisible();
  await expect(draft).toHaveValue('Which files?');
  await expect(send).toBeDisabled();
  await draft.press('Enter');
  rig.restoreAgents();
  await expect(send).toBeEnabled();
  await expect(draft).toHaveValue('Which files?');
  expect(rig.calls).toEqual([]);
  await draft.press('Enter');
  await expect.poll(() => rig.calls).toEqual([['send', 'session-one', 'Which files?']]);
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
  await expect(page.locator('[data-waiting-dock]')).toContainText('Which section needs an example?');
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
  // The create reply can arrive before the new agent is visible on the live stream.
  await rig.interruptAgents();
  await message(page).press('Enter');
  await expect(page).toHaveURL(/#\/p\/work\/chats\/fresh$/);
  await expect(page.getByRole('heading', { name: 'Fresh context' })).toBeVisible();
  await expect(message(page)).toHaveCount(0);
  rig.restoreAgents();
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-fresh');
  await expect(message(page)).toBeFocused();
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
  // A fresh project snapshot must also include the promoted thread.
  await rig.open('/p/new-project/conversation/promoted');
  await page.reload();
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-one');
});

chatTest('A promotion completed after switching chats offers a link without navigating away', async ({ page, rig }) => {
  rig.chats[0]!.promotion = { id: 'incoming', goal: 'Suggested goal' };
  const release = rig.holdPromotion();
  await rig.open('/r/repo/chats/one');
  await page.getByRole('button', { name: 'Accept', exact: true }).click();
  await expect.poll(() => rig.calls).toContainEqual(['answer', 'one', 'incoming', true, 'Suggested goal']);
  await (await list(page)).getByRole('link', { name: 'Other work' }).click();
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-sibling');
  release();
  const link = page.getByRole('status').getByRole('link', { name: 'Open project' });
  await expect(link).toHaveAttribute('href', '#/p/new-project/conversation/promoted');
  await expect(page).toHaveURL(/#\/r\/repo\/chats\/sibling$/);
  await link.click();
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-one');
});

chatTest('A proposal appears during an ongoing turn without taking focus from the draft', async ({ page, rig }) => {
  rig.startTurn();
  await rig.open('/r/repo/chats/one');
  await expect(page.locator('[data-thread-layout]')).toContainText('Notes from session-one');
  const goal = page.getByRole('textbox', { name: 'Project goal' });
  await expect(goal).toHaveCount(0);
  await message(page).fill('Follow up later');
  rig.chats[0]!.promotion = { id: 'incoming', goal: 'Suggested goal' };
  await expect(goal).toHaveValue('Suggested goal');
  await expect(page.getByRole('button', { name: 'Accept', exact: true })).toBeEnabled();
  await expect(page.getByRole('button', { name: 'Deny', exact: true })).toBeEnabled();
  await expect(message(page)).toHaveValue('Follow up later');
  await expect(message(page)).toBeFocused();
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
