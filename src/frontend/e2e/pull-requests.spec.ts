import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentService, AgentState, ThreadItemKind } from '@lgtm/api/agents';
import { ChatScope, ChatService, ChatState, type CreateChatRequest } from '@lgtm/api/chats';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ConnectionService, type SubmitGitHubReviewRequest } from '@lgtm/api/connections';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInMachineState, SignInService } from '@lgtm/api/signins';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const wait = (signal: AbortSignal) => new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));

test.use({ ignoreHTTPSErrors: true });
test('Pull review keeps an isolated reviewer and requires the owner to preview and submit each GitHub action', async ({ page, website }) => {
  const web = await serveWebsite(website);
  const clientId = 'machine';
  const signInId = 'account';
  const scope = ChatScope.GLOBAL;
  const repositoryId = '0190a000-0000-7000-8000-000000000001';
  const target = { repositoryId, repository: 'octo/demo', head: 'a'.repeat(40), base: 'b'.repeat(40), number: 24 };
  const pullReview = [repositoryId, 24, target.head, target.base].join('/');
  const chat = { id: 'created', agentId: 'reviewer', title: 'Review #24', state: ChatState.OPEN, scope, clientId, pullReview };
  const history = [{ ...chat, id: 'earlier', agentId: 'other', pullReview: pullReview.replace('aaaa', 'cccc'), title: 'Earlier review' }];
  const launches: CreateChatRequest[] = [];
  const posts: SubmitGitHubReviewRequest[] = [];
  const reply = { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT, content: { case: 'text' as const, value: 'Fix the empty state.' } };
  const peer = await serveAgentServer({
    pageOrigin: web.origin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService, AgentService, ConnectionService, ChatService, SignInService].map((service) => service.typeName),
      }));
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [{ id: clientId, name: 'Desktop', state: ClientState.ONLINE }] } } };
        await wait(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [{ id: repositoryId, name: 'Demo', mainBranch: 'main',
          remote: 'https://github.com/octo/demo.git', folders: [{ id: 'folder', clientId, resolvedPath: '/fixture/demo' }] }] } } };
        await wait(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [] } } };
        await wait(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [{ id: chat.agentId, chatId: chat.id, clientId, harness: 'codex',
          signInId, name: 'Reviewer', state: AgentState.IDLE, threadRevision: 1n }] } } };
        await wait(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [{ id: 'codex', harness: 'codex', clientId, signInId,
          result: { case: 'description', value: { signedIn: true } } }] } } };
        await wait(signal);
      });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [{ id: signInId, harness: 'codex', name: 'Work', enabled: true,
          machines: [{ clientId, state: SignInMachineState.WORKS, preferred: true }] }] } } };
        await wait(signal);
      });
      router.rpc(ConnectionService.method.listGitHubPulls, () => ({
        pulls: [{ target, title: 'Handle missing data', author: 'octo', baseBranch: 'main' }],
      }));
      router.rpc(ConnectionService.method.prepareGitHubReview, () => ({
        totalFiles: 3, includedFiles: 2, checkedOutFiles: 1, evidence: '[{"filename":"demo.ts","patch":"+added line"}]',
      }));
      router.rpc(ConnectionService.method.submitGitHubReview, (body, ctx) => {
        if (!ctx.requestHeader.get('Lgtm-Request-Key')) throw Error('missing key');
        posts.push(body);
        return { reviewUrl: 'https://github.com/octo/demo/pull/24#pullrequestreview-123' };
      });
      router.rpc(ChatService.method.listChats, () => ({ chats: history }));
      router.rpc(ChatService.method.createChat, (body) => {
        launches.push(body);
        history.unshift(chat);
        return { chat };
      });
      router.rpc(AgentService.method.listThreadItems, () => ({ items: [reply] }));
      router.rpc(AgentService.method.watchThread, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { threadRevision: 1n, items: [reply] } }, position: { value: 1n } };
        await wait(signal);
      });
    },
  });
  try {
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(web.origin + '/#/r/' + repositoryId + '/center');
    const review = page.getByRole('region', { name: 'Pull requests', exact: true }).getByRole('button', { name: 'Review' });
    await review.click();
    const panel = page.getByRole('dialog', { name: '#24 Handle missing data' });
    const button = (name: string) => panel.getByRole('button', { name, exact: true });
    await expect(panel.getByText(/Partial review/)).toBeVisible();
    await expect(panel.getByText('Earlier review')).toHaveCount(0);
    expect(launches).toHaveLength(0);
    await button('Send').click();
    await expect(panel.getByText('Fix the empty state.')).toBeVisible();
    expect(launches[0]).toMatchObject({ scope, pullReview, skillsLevel: '', clientId, signInId, harness: 'codex', repositoryId: '', projectId: '' });
    expect(launches[0]?.text).toContain('+added line');
    await button('Use latest reply').click();
    const draft = panel.getByRole('textbox', { name: 'GitHub review draft' });
    await expect(draft).toHaveValue('Fix the empty state.');
    await draft.fill('Owner edit');
    await button('Preview comment').click();
    await expect(panel.getByText('Owner edit')).toBeVisible();
    await button('Back to edit').click();
    await button('Preview comment').click();
    expect(posts).toHaveLength(0);
    await button('Post comment').click();
    await expect(panel.getByRole('link', { name: /View posted review/ })).toBeVisible();
    expect(posts[0]).toMatchObject({ target, confirmed: true, event: 'COMMENT', body: 'Owner edit' });
    await button('Close').click();
    await review.click();
    await expect(panel.getByText('Fix the empty state.')).toBeVisible();
    await button('Preview approval').click();
    expect(posts).toHaveLength(1);
    await button('Approve pull request').click();
    await expect(panel.getByRole('link', { name: /View posted review/ })).toBeVisible();
    expect(posts[1]).toMatchObject({ target, confirmed: true, event: 'APPROVE', body: '' });
    expect(launches).toHaveLength(1);
  } finally {
    await peer.stop();
    await web.stop();
  }
});
