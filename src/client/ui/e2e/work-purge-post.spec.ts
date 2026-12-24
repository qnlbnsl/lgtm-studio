import { WEB_CONTRACT } from '@lgtm/api/revision';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { ChannelKind, PostKind, PostStatus, WorkService } from '@lgtm/api/work';
import { expect } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const project = { id: 'purge-project', name: 'Sample project', leadAgentId: 'lead', repositoryId: 'repo', folderId: 'folder', runnerId: 'machine' };
const channel = { id: 'purge-channel', projectId: project.id, kind: ChannelKind.TEAM, name: 'Team', leadAgentId: 'lead', memberAgentIds: ['lead'] };
const first = {
  id: 'first', projectId: project.id, channelId: channel.id, authorAgentId: 'lead',
  sequence: 1n, kind: PostKind.NOTE, text: 'Sample text to erase.', status: PostStatus.NO_REPLY_NEEDED,
  sentAt: timestampFromMs(Date.now()),
};
const reply = { ...first, id: 'reply', sequence: 2n, replyToPostId: first.id, text: 'Keep this reply.' };
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

test.use({ ignoreHTTPSErrors: true });

test('the owner confirms the purge and the open thread keeps its reply', async ({ page, website }) => {
  const web = await serveWebsite(website);
  const posts = controlledAgentWatch(WorkService.method.watchPosts);
  const purge = controlledAgentUnary(WorkService.method.purgePost);
  const peer = await serveAgentServer({
    pageOrigin: web.origin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [{ id: project.runnerId, name: 'Machine', state: RunnerState.ONLINE }] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [{
          id: project.repositoryId, name: 'Repository', folders: [{ id: project.folderId, runnerId: project.runnerId, resolvedPath: '/fixture/board' }],
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [{
          id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: project.runnerId,
          role: AgentRole.PROJECT_LEAD, harness: 'codex', state: AgentState.IDLE, threadRevision: 1n,
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      router.rpc(WorkService.method.watchChannels, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { channels: [channel] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchSprints, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { sprints: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchTasks, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { tasks: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.getWorkflow, () => ({}));
      posts.register(router);
      purge.register(router);
    },
  });
  try {
    const allowed = new Set([web.origin, peer.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(`${web.origin}/#/p/${project.id}/message-board/${channel.id}?t=${first.id}`);
    await expect.poll(() => posts.attempts.length).toBe(1);
    const watch = posts.attempts[0]!;
    watch.send({ change: { case: 'all', value: { posts: [first, reply] } } });

    const thread = page.getByRole('complementary', { name: 'Thread' });
    const post = thread.locator('#post-first');
    const purgeButton = post.getByRole('button', { name: 'Purge post' });
    const dialog = page.getByRole('dialog', { name: 'Purge post?' });
    await expect(post.getByText(first.text)).toBeVisible();
    await purgeButton.click();
    await expect(dialog.getByText('The text cannot be brought back.')).toBeVisible();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    expect(purge.calls).toHaveLength(0);
    await expect(post.getByText(first.text)).toBeVisible();

    await purgeButton.click();
    await dialog.getByRole('button', { name: 'Purge post' }).click();
    await expect.poll(() => purge.calls.length).toBe(1);
    const call = purge.calls[0]!;
    expect(call.body.postId).toBe(first.id);
    expect(call.requestKey).toBeTruthy();

    // The reply alone replaces the text on this page, so the text is gone also while the watch is not connected.
    const statement = 'The owner purged this post.';
    call.reply({ post: { ...first, text: statement, purged: true } });
    await expect(dialog).toHaveCount(0);
    await expect(post.getByText(first.text)).toHaveCount(0);
    await expect(post.getByText(statement)).toBeVisible();
    await expect(purgeButton).toHaveCount(0);
    await expect(thread.getByText(reply.text)).toBeVisible();

    // A purge from another page reaches this page through the watch.
    const answer = thread.locator('#post-reply');
    await expect(answer.getByRole('button', { name: 'Purge post' })).toBeVisible();
    watch.send({ change: { case: 'saved', value: { ...reply, text: statement, purged: true } } });
    await expect(thread.getByText(reply.text)).toHaveCount(0);
    await expect(answer.getByText(statement)).toBeVisible();
    await expect(answer.getByRole('button', { name: 'Purge post' })).toHaveCount(0);
  } finally {
    await peer.stop();
    await web.stop();
  }
});
