// The Message board from the server, the task references of the composer, and the routing of the
// Board in the real website (stage 1, part 3, item s1-loop-A-W2).
//
// The website is the real build. It connects to a fixture server through its own discovery and
// watches. The fixture answers WorkService and AgentService by hand, so each check sees the calls
// that the website makes and the records that it shows.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, MessageOrigin, ThreadItemKind } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ModelRejectionCode } from '@lgtm/api/model_defaults';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  ChannelKind, MoveActor, PhaseScope, PostKind, PostStatus, SprintLane, SprintPriority, TaskKind, TaskState, WorkService, WorkerComplexity,
  type ChannelSchema, type PostSchema, type SprintSchema, type TaskSchema, type WorkflowSchema,
} from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const minute = 60_000;
const now = Date.now();

const machine = { id: 'mb-machine', name: 'Message machine', state: RunnerState.ONLINE, agentLimit: 4 };
const folder = { id: 'mb-folder', runnerId: machine.id, resolvedPath: '/fixture/messages' };
const repository = { id: 'mb-repo', name: 'Message repository', folders: [folder] };
const project = { id: 'mb-project', name: 'Message project', leadAgentId: 'mb-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const builderBinding = { recipientAgentId: 'mb-builder', assignmentId: 'mb-assignment', classificationRevision: 2n, assignmentResolutionId: 'mb-resolution', activeLaunchId: 'mb-launch' };
const builder = { ...lead, modelSelection: { continuationBinding: builderBinding }, id: 'mb-builder', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id };
const root = `/p/${project.id}`;

const workflow: MessageInitShape<typeof WorkflowSchema> = {
  version: 1, name: 'Build loop',
  phases: [
    { id: 'plan', name: '3 Plan', lane: SprintLane.PLANNED, scope: PhaseScope.SPRINT, first: true },
    { id: 'build', name: '4 Build', lane: SprintLane.IN_PROGRESS, scope: PhaseScope.SPRINT },
  ],
  moves: [{ fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.LEAD, label: 'Plan agreed' }],
};
const sprint: MessageInitShape<typeof SprintSchema> = {
  id: 'mb-sprint', projectId: project.id, number: 1, label: '1', name: 'Message board from the server', goal: 'The owner answers on the board.',
  phaseId: 'plan', lane: SprintLane.PLANNED, priority: SprintPriority.NORMAL, rank: 1n, taskCounts: { queued: 1, claimed: 1 },
  createdAt: timestampFromMs(now - 60 * minute), phaseEnteredAt: timestampFromMs(now - 30 * minute),
};
type TaskInit = MessageInitShape<typeof TaskSchema>;
const task = (over: TaskInit): TaskInit => ({ projectId: project.id, sprintId: sprint.id, kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM, ...over });
const tasks: TaskInit[] = [
  task({ id: 'mb-task-1', number: 1, label: '1.1', title: 'Read the sprints', brief: 'Follow WatchSprints.', state: TaskState.CLAIMED, holderAgentId: builder.id }),
  task({ id: 'mb-task-2', number: 2, label: '1.2', title: 'Draw the cards', brief: 'Cards with points.', state: TaskState.QUEUED }),
];

type ChannelInit = MessageInitShape<typeof ChannelSchema>;
type PostInit = MessageInitShape<typeof PostSchema>;
const team: ChannelInit = {
  id: 'mb-team', projectId: project.id, kind: ChannelKind.TEAM, name: 'Message project', leadAgentId: lead.id,
  memberAgentIds: [lead.id, builder.id], ownerUnread: 1, waiting: 1,
};
const direct: ChannelInit = { id: 'mb-direct', projectId: project.id, kind: ChannelKind.DIRECT, name: '', memberAgentIds: [builder.id], ownerUnread: 1, waiting: 1 };
const post = (over: PostInit): PostInit => ({ projectId: project.id, status: PostStatus.NO_REPLY_NEEDED, ...over });
const planned = post({
  id: 'mb-p1', channelId: team.id, sequence: 1n, authorAgentId: lead.id, kind: PostKind.NOTE, text: 'Sprint 1 is planned.',
  sentAt: timestampFromMs(now - 90 * minute),
});
const question = post({
  id: 'mb-p2', channelId: team.id, sequence: 2n, authorAgentId: builder.id, kind: PostKind.QUESTION, toOwner: true, needsReply: true,
  status: PostStatus.OPEN, taskId: tasks[0]!.id, text: 'Should the lanes keep their order on a phone?', sentAt: timestampFromMs(now - 20 * minute),
});
const blocked = post({
  id: 'mb-p3', channelId: direct.id, sequence: 1n, authorAgentId: builder.id, kind: PostKind.BLOCKED, toOwner: true, needsReply: true,
  status: PostStatus.OPEN, text: 'The fixture lacks a second sprint.', sentAt: timestampFromMs(now - 10 * minute),
});

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const sprints = controlledAgentWatch(WorkService.method.watchSprints);
  const taskWatch = controlledAgentWatch(WorkService.method.watchTasks);
  const channels = controlledAgentWatch(WorkService.method.watchChannels);
  const posts = controlledAgentWatch(WorkService.method.watchPosts);
  const create = controlledAgentUnary(WorkService.method.createPost);
  const answered = controlledAgentUnary(WorkService.method.setPostAnswered);
  const read = controlledAgentUnary(WorkService.method.markChannelRead);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  // The page holds about ten watches, so the fixture speaks HTTP/2 as the stack does.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [lead, builder] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.getWorkflow, () => ({ workflow }));
      for (const endpoint of [sprints, taskWatch, channels, posts, create, answered, read, thread, send]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, sprints, tasks: taskWatch, channels, posts, create, answered, read, thread, send };
}

type Rig = Awaited<ReturnType<typeof peer>> & { site: string };
const messageTest = test.extend<{ rig: Rig }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, site: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});
messageTest.use({ ignoreHTTPSErrors: true });

/** Answers the board's watches of sprints and tasks, which give the posts their task labels. */
async function answerBoard(rig: Rig) {
  await expect.poll(() => rig.tasks.attempts.length).toBeGreaterThan(0);
  rig.tasks.attempts.at(-1)!.send({ change: { case: 'all', value: { tasks } } });
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.attempts.at(-1)!.send({ change: { case: 'all', value: { sprints: [sprint] } } });
}

async function openMessages(page: Page, rig: Rig, path: string, empty = false) {
  await page.goto(`${rig.site}/#${root}/${path}`);
  await answerMessages(rig, empty);
}

async function answerMessages(rig: Rig, empty = false) {
  await expect.poll(() => rig.channels.attempts.length).toBe(1);
  expect(rig.channels.calls[0]!.body.projectId).toBe(project.id);
  rig.channels.attempts[0]!.send({ change: { case: 'all', value: { channels: [team, direct] } } });
  await expect.poll(() => rig.posts.attempts.length).toBe(1);
  expect(rig.posts.calls[0]!.body.projectId).toBe(project.id);
  rig.posts.attempts[0]!.send({ change: { case: 'all', value: { posts: empty ? [] : [planned, question, blocked] } } });
  await answerBoard(rig);
}

messageTest('the empty channel centers its icon and label within the post area', async ({ page, rig }) => {
  await openMessages(page, rig, 'message-board/' + team.id, true);
  const feed = page.locator('.mb-scroll').first();
  await expect(feed.getByText('No posts', exact)).toBeVisible();
  const gap = await feed.evaluate(el => {
    const pane = el.getBoundingClientRect();
    const bounds = (selector: string) => el.querySelector(selector)!.getBoundingClientRect();
    const label = bounds('.empty strong');
    const icon = bounds('.empty svg');
    return Math.max(Math.abs(label.left + label.width / 2 - pane.left - pane.width / 2),
      Math.abs(icon.left + icon.width / 2 - pane.left - pane.width / 2),
      Math.abs((icon.top + label.bottom) / 2 - pane.top - pane.height / 2));
  });
  expect(gap).toBeLessThan(3);
});

messageTest('the phone Message board names its channel chooser', async ({ page, rig }, info) => {
  messageTest.skip(info.project.name !== 'phone', 'The channel chooser is shown on the phone.');
  await openMessages(page, rig, 'message-board/waiting');
  await page.getByRole('button', { name: 'Choose a channel', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^#Message project/ }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/message-board/${team.id}$`));
});

messageTest('the owner reads, answers and writes posts on the Message board', async ({ page, rig }, info) => {
  messageTest.skip(info.project.name === 'phone', 'The phone shows the same screen in one column; the desktop run covers the records and the calls.');
  await openMessages(page, rig, 'message-board/waiting');
  await expect(page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: 'Messages', ...exact })).toHaveAttribute('aria-current', 'page');

  // The channels carry the server's unread and waiting marks.
  const list = page.getByRole('navigation', { name: 'Channels', ...exact });
  await expect(list.getByRole('link', { name: /Waiting for a reply/ })).toContainText('2');
  const teamRow = list.locator('.ch-row').filter({ hasText: team.name! });
  await expect(teamRow.locator('.count')).toHaveText('1');
  const directRow = list.locator('.ch-row').filter({ hasText: builder.name });
  await expect(directRow).toBeVisible();

  // A worker's question to the owner waits for a reply, unread, with its recipient and its task.
  const asked = page.locator('#post-' + question.id);
  await expect(asked.getByText(question.text!, exact)).toBeVisible();
  await expect(asked.getByText('Question', exact)).toBeVisible();
  await expect(asked.locator('.to')).toHaveText('You');
  await expect(asked.getByText('New', exact)).toBeVisible();
  await expect(asked.locator('.delivery')).toContainText('Needs reply');
  await expect(asked.getByRole('link', { name: '1.1', ...exact })).toHaveAttribute('href', `#${root}/sprint/${sprint.id}/tasks/${tasks[0]!.id}`);
  await expect(page.locator('#post-' + blocked.id).getByText(blocked.text!, exact)).toBeVisible();
  await expect(page.locator('#post-' + planned.id)).toHaveCount(0);

  // The owner replies in the thread. The reply answers the question. A post shows its actions under the pointer.
  await asked.hover();
  await asked.getByRole('button', { name: 'Reply in thread', ...exact }).click();
  const thread = page.getByRole('complementary', { name: 'Thread', ...exact });
  const replyKind = thread.getByRole('button', { name: /\(Kind of post\)$/ });
  await expect(replyKind).toContainText('Note');
  await replyKind.click();
  await page.getByRole('menuitemradio', { name: 'Answer', ...exact }).click();
  await thread.getByRole('textbox', { name: /^Post to Message project\./ }).fill('Yes, keep the order.');
  await thread.getByRole('button', { name: 'Post', ...exact }).click();
  await expect.poll(() => rig.create.calls.length).toBe(1);
  const reply = rig.create.calls[0]!;
  expect(reply.requestKey).toBeTruthy();
  expect(reply.body).toMatchObject({
    projectId: project.id, channelId: team.id, toAgentIds: [builder.id], kind: PostKind.ANSWER, text: 'Yes, keep the order.', needsReply: false,
    replyToPostId: question.id,
  });
  expect(reply.body.taskId).toBeUndefined();
  const answer = post({
    id: 'mb-p4', channelId: team.id, sequence: 3n, fromOwner: true, kind: PostKind.ANSWER, text: 'Yes, keep the order.',
    replyToPostId: question.id, sentAt: timestampFromMs(Date.now()),
  });
  reply.reply({ post: answer });
  rig.posts.attempts[0]!.send({ change: { case: 'saved', value: { ...question, status: PostStatus.ANSWERED } } });
  await expect(thread.getByText('Yes, keep the order.', exact)).toBeVisible();
  await expect(thread.getByRole('button', { name: 'Answered', ...exact })).toBeDisabled();
  await expect(page.locator('.mb-stream #post-' + question.id)).toHaveCount(0);

  // The owner marks the blocked post answered, and reopens it in its channel.
  await list.getByRole('link', { name: /Waiting for a reply/ }).click();
  await expect(thread).toHaveCount(0);
  await page.locator('#post-' + blocked.id).hover();
  await page.locator('#post-' + blocked.id).getByRole('button', { name: 'Mark as answered', ...exact }).click();
  await expect.poll(() => rig.answered.calls.map(({ body }) => [body.postId, body.answered])).toEqual([[blocked.id, true]]);
  rig.answered.calls[0]!.reply({ post: { ...blocked, status: PostStatus.CLOSED_BY_OWNER } });
  await expect(page.getByText('No open posts', exact)).toBeVisible();
  await directRow.click();
  const closed = page.locator('#post-' + blocked.id);
  await expect(closed.locator('.delivery')).toHaveText('Closed');
  await closed.hover();
  await closed.getByRole('button', { name: 'Reopen', ...exact }).click();
  await expect.poll(() => rig.answered.calls.map(({ body }) => [body.postId, body.answered])).toEqual([[blocked.id, true], [blocked.id, false]]);
  rig.answered.calls[1]!.reply({ post: blocked });
  await expect(closed.locator('.delivery')).toContainText('Needs reply');

  // Reading a channel moves the owner's read mark to its newest post.
  await teamRow.click();
  await expect.poll(() => rig.read.calls.map(({ body }) => [body.channelId, body.sequence])).toContainEqual([team.id, 3n]);
  rig.read.calls.at(-1)!.reply({});

  // Search and the filter of kinds narrow the channel's posts.
  const stream = page.locator('.mb-stream');
  await stream.getByRole('searchbox', { name: 'Search posts', ...exact }).fill('planned');
  await expect(stream.locator('.post:not(.grouped)')).toHaveCount(1);
  await expect(stream.getByText(planned.text!, exact)).toBeVisible();
  await stream.getByRole('searchbox', { name: 'Search posts', ...exact }).fill('');
  await stream.getByRole('button', { name: 'Filter by kind', ...exact }).click();
  await page.getByRole('menuitemradio', { name: 'Question', ...exact }).click();
  await expect(stream.locator('.post')).toHaveCount(1);
  await expect(stream.getByText(question.text!, exact)).toBeVisible();
  await stream.getByRole('button', { name: 'Filter by kind', ...exact }).click();
  await page.getByRole('menuitemradio', { name: 'All kinds', ...exact }).click();

  // A new post with its kind, its recipient, its task and a reply needed.
  const composer = stream.locator('.mb-compose');
  await expect(composer.getByRole('button', { name: /\(Kind of post\)$/ })).toContainText('Note');
  await expect(composer.getByRole('button', { name: 'FYI', ...exact })).toHaveCount(0);
  await composer.getByRole('button', { name: /\(Kind of post\)$/ }).click();
  await expect(page.getByRole('menuitemradio', { name: 'Answer', ...exact })).toHaveCount(0);
  await page.getByRole('menuitemradio', { name: 'Request', ...exact }).click();
  await composer.getByRole('textbox').fill('Draw the cards next, please.');
  await expect(composer.getByRole('button', { name: 'Post', ...exact })).toBeDisabled();
  await composer.getByRole('button', { name: /\(Recipients\)$/ }).click();
  await page.getByRole('menuitemradio', { name: new RegExp('^' + builder.name) }).click();
  await composer.getByRole('button', { name: /\(Task of the post\)$/ }).click();
  await page.getByRole('menuitemradio', { name: '1.2 Draw the cards', ...exact }).click();

  await composer.getByRole('button', { name: 'Post', ...exact }).click();
  await expect.poll(() => rig.create.calls.length).toBe(2);
  expect(rig.create.calls[1]!.body).toMatchObject({
    projectId: project.id, channelId: team.id, toAgentIds: [builder.id], kind: PostKind.REQUEST, continuations: [builderBinding], text: 'Draw the cards next, please.',
    needsReply: true, taskId: tasks[1]!.id,
  });
  expect(rig.create.calls[1]!.body.replyToPostId).toBeUndefined();
  rig.create.calls[1]!.reply({ post: post({
    id: 'mb-p5', channelId: team.id, sequence: 4n, fromOwner: true, kind: PostKind.REQUEST, toAgentIds: [builder.id], needsReply: true,
    status: PostStatus.OPEN, taskId: tasks[1]!.id, text: 'Draw the cards next, please.', sentAt: timestampFromMs(Date.now()),
  }) });
  const written = page.locator('#post-mb-p5');
  await expect(written.getByRole('link', { name: '1.2', ...exact })).toBeVisible();
  await expect(composer.getByRole('textbox')).toHaveValue('');

  // A member of the channel opens its conversation.
  await stream.getByRole('button', { name: 'Members', ...exact }).click();
  await page.getByRole('menuitem', { name: new RegExp('^' + builder.name) }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/conversation/${builder.id}$`));
});

messageTest('a compact chat delivery opens the original post without exposing routing instructions', async ({ page, rig }, info) => {
  await page.goto(`${rig.site}/#${root}/conversation/${builder.id}`);
  if (info.project.name === 'phone') await page.getByRole('button', { name: /Show the conversation with the builder 1/i }).click();
  await expect.poll(() => rig.thread.calls.some(({ body }) => body.agentId === builder.id)).toBe(true);
  const watch = rig.thread.attempts[rig.thread.calls.findIndex(({ body }) => body.agentId === builder.id)]!;
  watch.send({ change: { case: 'all', value: { threadRevision: 1n, items: [{
    number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.USER, origin: MessageOrigin.AGENT,
    originAgentId: lead.id, postId: planned.id, content: { case: 'text', value: 'Internal delivery instructions: reply_to_post_id' },
  }] } } });
  const conversation = page.getByRole('region', { name: builder.name, ...exact });
  const link = conversation.getByRole('link', { name: 'Message from Project lead', ...exact });
  await expect(link).toBeVisible();
  await expect(page.getByText(/reply_to_post_id/)).toHaveCount(0);
  await link.click();
  await answerMessages(rig);
  await expect(page.locator('.mb-thread')).toContainText(planned.text!);
});

messageTest('a message to an agent names a task of its project', async ({ page, rig }, info) => {
  messageTest.skip(info.project.name === 'phone', 'The composer is the same on a phone; the desktop run covers the call.');
  await page.goto(`${rig.site}/#${root}/conversation/${builder.id}`);
  await expect.poll(() => rig.thread.calls.some(({ body }) => body.agentId === builder.id)).toBe(true);
  const watch = rig.thread.attempts[rig.thread.calls.findIndex(({ body }) => body.agentId === builder.id)]!;
  watch.send({ change: { case: 'all', value: { threadRevision: 1n, items: [] } } });

  const conversation = page.getByRole('region', { name: builder.name, ...exact });
  await conversation.getByRole('button', { name: 'Add a task', ...exact }).click();
  await answerBoard(rig);
  await conversation.getByRole('button', { name: '1.1 Read the sprints', ...exact }).click();
  await expect(conversation.locator('.ctx .chip')).toHaveText('1.1 Read the sprints');
  await conversation.getByRole('textbox', { name: 'Message', ...exact }).fill('Look at this task first.');
  await conversation.getByRole('button', { name: 'Send', ...exact }).click();
  await expect.poll(() => rig.send.calls.length).toBe(1);
  const sent = rig.send.calls[0]!;
  expect(sent.requestKey).toBeTruthy();
  expect(sent.body.agentId).toBe(builder.id);
  expect(sent.body.text).toBe('Look at this task first.');
  expect(sent.body.references.map((r) => r.target)).toEqual([{ case: 'taskId', value: tasks[0]!.id }]);
  sent.reply({ turn: 1n, item: 1n });
  await expect(conversation.locator('.ctx .chip')).toHaveCount(0);
  await expect(conversation.getByRole('textbox', { name: 'Message', ...exact })).toHaveValue('');
});

messageTest('the Board tab of a real project opens the board from the server', async ({ page, rig }, info) => {
  messageTest.skip(info.project.name === 'phone', 'The phone opens the same address; the desktop run covers the routing.');
  await page.goto(`${rig.site}/#${root}/end-result`);
  const tabs = page.getByRole('navigation', { name: 'Project views', ...exact });
  await tabs.getByRole('link', { name: 'Board', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/board$`));
  await expect.poll(() => rig.sprints.attempts.length).toBe(1);
  expect(rig.sprints.calls[0]!.body.scope).toEqual({ case: 'projectId', value: project.id });
  rig.sprints.attempts[0]!.send({ change: { case: 'all', value: { sprints: [sprint] } } });
  const lane = page.getByRole('region', { name: 'Planned', ...exact });
  await expect(lane.locator('.sprint-card h3')).toHaveText([sprint.name!]);
  await expect(page.getByText('Board is not connected yet', { exact: false })).toHaveCount(0);

  await lane.locator('.sprint-card').click();
  await expect(page).toHaveURL(new RegExp(`#${root}/sprint/${sprint.id}`));
  await expect(page.getByRole('heading', { name: sprint.name!, ...exact })).toBeVisible();
  await expect(tabs.getByRole('link', { name: 'Board', ...exact })).toHaveAttribute('aria-current', 'page');
});

messageTest('a late reply to Mark as answered does not replace the newer post that the watch delivered', async ({ page, rig }, info) => {
  messageTest.skip(info.project.name === 'phone', 'The records are the same on a phone.');
  await openMessages(page, rig, 'message-board/waiting');
  await page.getByRole('navigation', { name: 'Channels', ...exact }).locator('.ch-row').filter({ hasText: builder.name }).click();
  const shown = page.locator('#post-' + blocked.id);
  await shown.hover();
  await shown.getByRole('button', { name: 'Mark as answered', ...exact }).click();
  await expect.poll(() => rig.answered.calls.length).toBe(1);
  // Before the receipt arrives, the watch delivers the answered post.
  rig.posts.attempts[0]!.send({ change: { case: 'saved', value: { ...blocked, status: PostStatus.ANSWERED } } });
  await expect(shown.locator('.delivery')).toHaveText('Answered');
  rig.answered.calls[0]!.reply({ post: { ...blocked, status: PostStatus.CLOSED_BY_OWNER } });
  await expect(shown.getByRole('button', { name: 'Reopen', ...exact })).toHaveAttribute('aria-busy', 'false');
  await expect(shown.locator('.delivery')).toHaveText('Answered');
});

messageTest('a nested question accepts a passive note and an explicit answer to the selected post', async ({ page, rig }, info) => {
  messageTest.skip(info.project.name === 'phone', 'The desktop test checks the request body.');
  await openMessages(page, rig, 'message-board/' + team.id);
  const child = { ...question, id: 'mb-child', kind: PostKind.REQUEST, replyToPostId: question.id, sequence: 3n, text: 'Choose a font.' };
  rig.posts.attempts[0]!.send({ change: { case: 'saved', value: child } });
  const stream = page.locator('.mb-stream');
  await stream.getByRole('button', { name: 'Filter by kind', ...exact }).click();
  await expect(page.getByRole('menuitemradio', { name: 'Answer', ...exact })).toBeVisible();
  await page.getByRole('menuitemradio', { name: 'Request', ...exact }).click();
  const shown = stream.locator('#post-mb-child');
  await shown.hover();
  await shown.getByRole('button', { name: 'Reply in thread', ...exact }).click();
  const thread = page.locator('.mb-thread');
  const input = thread.getByRole('textbox');
  await input.fill('Checking.');
  await input.press('Enter');
  await expect.poll(() => rig.create.calls.length).toBe(1);
  expect(rig.create.calls[0]!.body).toMatchObject({
    kind: PostKind.NOTE, needsReply: false, actionRequired: false, toAgentIds: [builder.id], replyToPostId: child.id, continuations: [],
  });
  rig.create.calls[0]!.reply({ post: post({
    id: 'mb-passive', channelId: team.id, sequence: 4n, fromOwner: true, kind: PostKind.NOTE, text: 'Checking.', replyToPostId: child.id,
  }) });
  await expect(input).toHaveValue('');
  await thread.getByRole('button', { name: /\(Kind of post\)$/ }).click();
  await page.getByRole('menuitemradio', { name: 'Answer', ...exact }).click();
  await input.fill('Use the system font.');
  await input.press('Enter');
  await expect.poll(() => rig.create.calls.length).toBe(2);
  expect(rig.create.calls[1]!.body).toMatchObject({
    kind: PostKind.ANSWER, needsReply: false, actionRequired: false, toAgentIds: [builder.id], replyToPostId: child.id,
  });
  rig.create.calls[1]!.reply({ post: post({
    id: 'mb-answer', channelId: team.id, sequence: 5n, fromOwner: true, kind: PostKind.ANSWER, text: 'Use the system font.',
    toAgentIds: [builder.id], replyToPostId: child.id, wakeOutcomes: [{ refusal: ModelRejectionCode.ACCOUNT_BLOCKED }],
  }) });
  await expect(thread.locator('#post-mb-answer')).toContainText('Post saved. The recipient’s account is unavailable.');
  await expect(thread.locator('#post-mb-answer')).not.toContainText('FYI');
});

messageTest('a handoff in a thread addresses one worker without requesting an acknowledgment', async ({ page, rig }) => {
  await openMessages(page, rig, 'message-board/' + team.id + '?t=' + question.id);
  const thread = page.locator('.mb-thread');
  const target = { ...planned, id: 'mb-target', sequence: 3n, authorAgentId: builder.id, replyToPostId: question.id, text: 'Ready to review.' };
  rig.posts.attempts[0]!.send({ change: { case: 'saved', value: target } });
  const child = thread.locator('#post-mb-target');
  await child.hover();
  await child.getByRole('button', { name: 'Reply in thread', ...exact }).click();
  await expect(page).toHaveURL(/\?t=mb-target$/);
  await thread.getByRole('button', { name: /\(Kind of post\)$/ }).click();
  await expect(page.getByRole('menuitemradio', { name: 'Answer', ...exact })).toHaveCount(0);
  await page.getByRole('menuitemradio', { name: 'Handoff', ...exact }).click();
  await thread.getByRole('textbox').fill('Review the type changes.');
  await thread.getByRole('button', { name: 'Post', ...exact }).click();
  await expect.poll(() => rig.create.calls.length).toBe(1);
  expect(rig.create.calls[0]!.body).toMatchObject({
    kind: PostKind.HANDOFF, needsReply: false, actionRequired: true, toAgentIds: [builder.id], replyToPostId: target.id, continuations: [builderBinding],
  });
  rig.create.calls[0]!.reply({ post: post({
    id: 'mb-handoff', channelId: team.id, sequence: 4n, fromOwner: true, kind: PostKind.HANDOFF, text: 'Review the type changes.',
    toAgentIds: [builder.id], replyToPostId: target.id, actionRequired: true,
  }) });
  await expect(thread.locator('#post-mb-handoff')).toContainText('Action needed');
  await thread.getByRole('button', { name: 'View the previous post', ...exact }).click();
  await expect(page).toHaveURL(/\?t=mb-p2$/);
});
