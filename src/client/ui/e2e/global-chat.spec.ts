import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, PermissionLevel, AgentService, AgentState, ThreadItemKind, type WatchAgentsResponseSchema } from '@lgtm/api/agents';
import { ChatScope, ChatService, ChatState } from '@lgtm/api/chats';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { RequestService, RequestState } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { SignInMachineState, SignInService, type SignInSchema } from '@lgtm/api/signins';
import { expect } from '@playwright/test';
import { controlledAgentUnary, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

const scope = ChatScope.GLOBAL;
const runnerId = 'laptop';
const older = { id: 'earlier', title: 'Machine setup', scope, agentId: 'previous', state: ChatState.CLOSED, runnerId };
const current = { id: 'created', title: 'Available models', scope, agentId: 'current', state: ChatState.OPEN, runnerId };
const accounts = [
  { id: 'spare', harness: 'codex', name: 'Spare', enabled: true,
    description: { signedIn: true, models: [{ id: 'spare-model', label: 'Spare model', efforts: [{ id: 'deep', label: 'Deep' }] }] } },
  { id: 'work', harness: 'codex', name: 'Work', enabled: true },
  { id: 'off', harness: 'codex', name: 'Disabled', enabled: false },
  { id: 'other', harness: 'cursor', name: 'Other', enabled: true },
].map(({ description, ...account }) => ({ ...account, machines: [{ runnerId, description, state: SignInMachineState.WORKS, preferred: account.id === 'work' }] }));
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));

test.use({ ignoreHTTPSErrors: true });
async function studioPeer(pageOrigin: string, signIns: MessageInitShape<typeof SignInSchema>[], workspace = false) {
  const create = controlledAgentUnary(ChatService.method.createChat);
  const lists: { scope: ChatScope; repositoryId: string; projectId: string }[] = [];
  const chats = [older];
  const agents = controlledWatch<MessageInitShape<typeof WatchAgentsResponseSchema>>();
  const agentFor = (chat: typeof current) => ({
    id: chat.agentId, chatId: chat.id, runnerId, harness: 'codex', name: 'Studio', threadRevision: 1n, signInId: 'spare',
    state: chat === older ? AgentState.STOPPED : AgentState.IDLE,
    context: { usedTokens: chat === older ? 60000n : 12000n, windowTokens: 100000n },
  });
  const rows = [older, current].map(agentFor);
  const peer = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService, AgentService, ChatService, SignInService, RequestService].map((service) => service.typeName),
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [
          { id: 'desk', name: 'Desk', state: RunnerState.ONLINE },
          { id: runnerId, name: 'Laptop', state: RunnerState.ONLINE },
          { id: 'offline', name: 'Offline', state: RunnerState.OFFLINE },
        ] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [{ id: 'repo', name: 'Fixture repository',
          folders: [{ id: 'folder', runnerId: workspace ? runnerId : 'desk', resolvedPath: '/fixture/repo' }] }] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: workspace ? [{
          id: 'canonical-project', kind: ProjectKind.REPOSITORY, leadAgentId: 'canonical', repositoryId: 'repo',
          runnerId, folderId: 'folder', name: 'Fixture repository',
        }] : [] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, (_, { signal }) => {
        const stream = agents.read(signal);
        agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: workspace ? [{
          id: 'canonical', name: 'Repository agent', role: AgentRole.REPOSITORY_AGENT, permissionLevel: PermissionLevel.AUTOMATIC_REVIEW,
          state: AgentState.IDLE, projectId: 'canonical-project', runnerId, harness: 'claude', threadRevision: 1n,
        }, ...rows] : rows } } });
        return stream;
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: ['codex', 'cursor'].map((harness) => ({
          id: harness, runnerId, harness, signInId: harness === 'codex' ? 'work' : 'other',
          result: { case: 'description' as const, value: { signedIn: true,
            models: [{ id: 'sample', label: 'Sample', efforts: [{ id: 'deep', label: 'Deep' }] }] } },
        })) } } };
        await untilAborted(signal);
      });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns } } };
        await untilAborted(signal);
      });
      router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { requests: [{
          id: 'prompt', agentId: current.agentId, runnerId, threadItem: 2n, state: RequestState.OPEN,
          body: { case: 'question', value: { message: 'Which account should I check?' } },
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { settings: [] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchThread, async function* ({ agentId }, { signal }) {
        yield { change: { case: 'all', value: { threadRevision: 1n, items: [
          { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT,
            content: { case: 'text', value: agentId === older.agentId ? '**Earlier answer**' : '**Current answer**' } },
          ...(agentId === current.agentId ? [{ number: 2n, threadRevision: 1n, kind: ThreadItemKind.REQUEST, requestId: 'prompt' }] : []),
        ] } }, position: { value: 1n } };
        await untilAborted(signal);
      });
      router.rpc(ChatService.method.listChats, (request) => {
        if (request.scope !== scope) return {};
        lists.push(request);
        return { chats };
      });
      create.register(router);
    },
  });
  return { peer, create, lists, chats, agents, rows, agentFor };
}

test('Studio chat skips an unchecked preference without an exact report and restores the usable preference on a harness switch', async ({ page, website }) => {
  const site = await serveWebsite(website);
  const { peer, create } = await studioPeer(site.origin, [
    ...accounts,
    { id: 'unchecked', harness: 'claude', name: 'Unchecked', enabled: true,
      machines: [{ runnerId, state: SignInMachineState.NOT_CHECKED, preferred: true }] },
    { id: 'verified', harness: 'claude', name: 'Verified', enabled: true, position: 1,
      machines: [{ runnerId, state: SignInMachineState.WORKS, description: { signedIn: true, models: [{ id: 'verified-model', label: 'Verified model' }] } }] },
  ]);
  try {
    const allowed = new Set([site.origin, peer.origin]);
    await page.route((url) => !allowed.has(url.origin), (route) => route.abort());
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(site.origin + '/#/r/repo');
    await page.getByRole('button', { name: 'Open Studio chat' }).click();
    const panel = page.getByRole('dialog', { name: 'Studio chat' });
    const choice = (name: string) => panel.getByRole('combobox', { name, exact: true });
    const send = panel.getByRole('button', { name: 'Send', exact: true });
    await expect(choice('Harness')).toHaveValue('claude');
    await expect(choice('Account')).toHaveValue('verified');
    await expect(choice('Model').locator('option[value="verified-model"]')).toHaveCount(1);
    await panel.getByRole('textbox', { name: 'Message' }).fill('Check the account.');
    await expect(send).toBeEnabled();
    await choice('Account').selectOption('unchecked');
    await expect(choice('Account')).toHaveValue('unchecked');
    await expect(choice('Model').locator('option[value="verified-model"]')).toHaveCount(0);
    await expect(send).toBeDisabled();
    await choice('Harness').selectOption('codex');
    await expect(choice('Account')).toHaveValue('work');
    await expect(choice('Model').locator('option[value="sample"]')).toHaveCount(1);
    await choice('Harness').selectOption('claude');
    await expect(choice('Account')).toHaveValue('verified');
    await send.click();
    await expect.poll(() => create.calls.length).toBe(1);
    expect(create.calls[0]!.body).toMatchObject({ runnerId, harness: 'claude', signInId: 'verified' });
    create.calls[0]!.refuse(new ConnectError('At capacity.', Code.FailedPrecondition));
    await expect(panel.getByRole('alert')).toBeVisible();
  } finally {
    await peer.stop();
    await site.stop();
  }
});

test('Studio chat preserves an opening draft and switches between independent threads over a repository page.', async ({ page, website }) => {
  const site = await serveWebsite(website);
  const { peer, create, lists, chats, agents, rows, agentFor } = await studioPeer(site.origin, accounts);
  try {
    const allowed = new Set([site.origin, peer.origin]);
    await page.route((url) => !allowed.has(url.origin), (route) => route.abort());
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(site.origin + '/#/r/repo');
    const launch = page.getByRole('button', { name: 'Open Studio chat' });
    const panel = page.getByRole('dialog', { name: 'Studio chat' });
    const history = panel.getByRole('button', { name: 'Chat history' });
    const message = panel.getByRole('textbox', { name: 'Message' });
    const choice = (name: string) => panel.getByRole('combobox', { name, exact: true });
    await expect(launch).toBeVisible({ timeout: 20_000 });
    await launch.press('Enter');
    await expect(panel).toBeFocused();
    await expect(choice('Account')).toHaveValue('work');
    await expect(choice('Machine')).toHaveValue(runnerId);
    await expect(choice('Account').locator('option')).toHaveCount(2);
    await expect(choice('Harness').locator('option')).toHaveCount(1);
    await expect(choice('Machine').locator('[value="offline"]')).toHaveAttribute('disabled', '');
    await expect(choice('Model').locator('option[value="sample"]')).toHaveCount(1);
    await message.fill('Which models can I use?');
    await choice('Machine').selectOption('desk');
    const send = panel.getByRole('button', { name: 'Send', exact: true });
    await expect(send).toBeDisabled();
    await choice('Machine').selectOption(runnerId);
    await choice('Account').selectOption('spare');
    await expect(choice('Model').locator('option[value="sample"]')).toHaveCount(0);
    await choice('Model').selectOption('spare-model');
    await choice('Effort').selectOption('deep');
    await expect(choice('Account')).toHaveValue('spare');
    await history.click();
    await expect(panel.getByText('Machine setup')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(message).toHaveValue('Which models can I use?');
    await page.keyboard.press('Escape');
    await expect(launch).toBeFocused();
    await launch.click();
    await expect(choice('Effort')).toHaveValue('deep');
    await expect(choice('Account')).toHaveValue('spare');
    await expect(send).toBeEnabled();
    await message.press('Enter');
    await expect.poll(() => create.calls.length).toBe(1);
    await expect(history).toBeDisabled();
    await expect(choice('Account')).toBeDisabled();
    expect(create.calls[0]!.body).toMatchObject({ scope, repositoryId: '', projectId: '', runnerId, harness: 'codex',
      signInId: 'spare', modelId: 'spare-model', effortId: 'deep', text: 'Which models can I use?' });
    create.calls[0]!.refuse(new ConnectError('At capacity.', Code.FailedPrecondition));
    await expect(panel.getByRole('alert')).toBeVisible();
    await expect(message).toHaveValue('Which models can I use?');
    await send.click();
    await expect.poll(() => create.calls.length).toBe(2);
    chats.unshift(current);
    create.calls[1]!.commitReply({ chat: current });
    const account = panel.getByRole('button', { name: 'Spare (Subscription)', exact: true });
    await expect(account).toBeVisible();
    await expect(account).toBeDisabled();
    await expect(panel.locator('b').filter({ hasText: 'Current answer' })).toBeVisible();
    await expect(message).toBeFocused();
    const meter = panel.locator('.panel-head').getByRole('button', { name: 'Context usage' });
    await expect(meter).toBeVisible();
    await expect(meter).toContainText('12%');
    await history.click();
    await panel.getByText('Machine setup').click();
    await expect(panel.locator('b').filter({ hasText: 'Earlier answer' })).toBeVisible();
    await expect(meter).toContainText('60%');
    await expect(panel.getByText('Current answer')).toHaveCount(0);
    expect(await panel.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await panel.getByRole('button', { name: 'New chat' }).click();
    await expect(message).toHaveValue('');
    // Leave before this chat's agent arrives. Selecting it later is a history visit.
    const delayed = { ...current, id: 'late', agentId: 'late-agent', title: 'Delayed chat' };
    await message.fill('Check again');
    await expect(send).toBeEnabled();
    await message.press('Enter');
    await expect.poll(() => create.calls.length).toBe(3);
    chats.unshift(delayed);
    create.calls[2]!.commitReply({ chat: delayed });
    await expect(panel.getByRole('region', { name: delayed.title })).toBeVisible();
    await expect(message).toHaveCount(0);
    await history.click();
    await panel.getByText(older.title).click();
    await expect(panel.getByText('Earlier answer')).toBeVisible();
    const lateAgent = agentFor(delayed);
    rows.push(lateAgent);
    agents.attempts.at(-1)!.send({ change: { case: 'saved', value: lateAgent } });
    await history.click();
    await panel.getByText(delayed.title).click();
    await expect(message).toBeVisible();
    await expect(panel).toBeFocused();
    expect(lists.length).toBeGreaterThan(0);
    for (const request of lists) expect(request).toMatchObject({ scope, repositoryId: '', projectId: '' });
    await expect(page).toHaveURL(site.origin + '/#/r/repo');
    await panel.getByRole('button', { name: 'Close Studio chat' }).click();
    await page.goto(site.origin + '/#/r/repo?tab=one&studioChat=created&req=prompt');
    await expect(panel.getByText('Current answer')).toBeVisible();
    await expect(page).toHaveURL(site.origin + '/#/r/repo?tab=one');
    await expect(panel.locator('#req-prompt')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(launch).toBeFocused();
    await page.goto('about:blank');
    await page.goto(site.origin + '/#/r/repo?studioChat=earlier');
    await expect(panel.getByText('Earlier answer')).toBeVisible();
    await expect(page).toHaveURL(site.origin + '/#/r/repo');
  } finally {
    await peer.stop();
    await site.stop();
  }
});

test('Studio chat pins a writable checkout to its machine and sends the chosen account', async ({ page, website }) => {
  const site = await serveWebsite(website);
  const { peer, create } = await studioPeer(site.origin, accounts, true);
  try {
    const allowed = new Set([site.origin, peer.origin]);
    await page.route((url) => !allowed.has(url.origin), (route) => route.abort());
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(site.origin + '/#/r/repo');
    await page.getByRole('button', { name: 'Open Studio chat' }).click();
    const panel = page.getByRole('dialog', { name: 'Studio chat' });
    const workspace = panel.getByRole('combobox', { name: 'Workspace' });
    await expect(workspace).toHaveValue('');
    await workspace.selectOption('repo');
    await expect(panel.getByRole('combobox', { name: 'Machine' })).toHaveCount(0);
    await panel.getByRole('textbox', { name: 'Message' }).fill('Fix the build.');
    await panel.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => create.calls.length).toBe(1);
    expect(create.calls[0]!.body).toMatchObject({
      runnerId, harness: 'codex', signInId: 'work', scope: ChatScope.REPOSITORY, repositoryId: 'repo', studioWorkspace: true,
    });
    create.calls[0]!.commitReply({ chat: { ...current, scope: ChatScope.REPOSITORY, repositoryId: 'repo' } });
    await expect(panel.locator('.studio-workspace')).toContainText('Fixture repository');
  } finally {
    await peer.stop();
    await site.stop();
  }
});

test('The Studio conversation proposes a starter for review before creation', async ({ page, website }) => {
  const site = await serveWebsite(website);
  const { peer, create, chats } = await studioPeer(site.origin, accounts);
  try {
    const writes: string[] = [];
    page.on('request', request => { if (request.url().endsWith('/CreateRepository')) writes.push(request.url()); });
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(site.origin + '/#/r/repo');
    if (page.viewportSize()?.width === 390) await page.getByRole('button', { name: 'Open navigation' }).click();
    await page.getByRole('button', { name: 'Add a repository', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Create a new repository' }).click();
    const form = page.getByRole('dialog', { name: 'Create a new repository' });
    await form.getByLabel('Repository name').fill('demo');
    await form.getByLabel('Start with boilerplate').check();
    await form.getByLabel('What are you building?').fill('A calculator');
    await form.getByRole('button', { name: 'Discuss with the Studio agent' }).click();
    const panel = page.getByRole('dialog', { name: 'Discuss with the Studio agent' });
    await panel.getByRole('button', { name: 'Send', exact: true }).click();
    await expect.poll(() => create.calls.length).toBe(1);
    const request = create.calls[0]!;
    expect(request.body).toMatchObject({ starter: true, harness: 'codex', scope });
    expect(JSON.parse(request.body.text.split('\n').at(-1)!)).toEqual({
      name: 'demo', goal: 'A calculator', starter: 'web', files: ['README.md', 'index.html', '.gitignore'],
    });
    const answer = { ...current, starterFiles: { '.gitignore': 'bin/', 'src/main.py': 'print(4)' } };
    chats.unshift(answer);
    request.commitReply({ chat: current });
    await panel.getByRole('button', { name: 'Back to setup' }).click();
    for (const label of ['Add src/main.py', 'Change .gitignore', 'Remove index.html']) {
      await expect(form.locator('summary').filter({ hasText: label })).toBeVisible();
    }
    await expect(form.getByText('index.html', { exact: true })).toBeVisible();
    await form.getByRole('button', { name: 'Use proposed files' }).click();
    await expect(form.getByText('index.html', { exact: true })).toHaveCount(0);
    await form.getByText('src/main.py', { exact: true }).click();
    await expect(form.getByLabel('src/main.py', { exact: true })).toHaveValue('print(4)');
    expect(writes).toEqual([]);
  } finally {
    await peer.stop();
    await site.stop();
  }
});
