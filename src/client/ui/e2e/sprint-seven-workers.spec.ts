import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentRole, AgentService, AgentState, MessageOrigin, ThreadItemKind, ThreadNoteKind, type ThreadItemSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const machine = { id: 'team-machine', name: 'Team machine', state: RunnerState.ONLINE, agentLimit: 6 };
const folder = { id: 'team-folder', runnerId: machine.id, resolvedPath: '/fixture/team' };
const repository = { id: 'team-repo', name: 'Team repository', folders: [folder] };
const project = { id: 'team-project', name: 'Team project', leadAgentId: 'team-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const lead = { id: project.leadAgentId, name: 'Team lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 2n };
const worker = { ...lead, id: 'team-worker', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id, state: AgentState.WORKING,
  activeTurn: 1n, threadRevision: 1n, assignmentLabel: 'Build the file view', task: 'Apply the operating rules.\n\nBuild the file view.', branch: 'build/file-view' };
const reviewer = { ...lead, id: 'team-reviewer', name: 'Reviewer 1', role: AgentRole.REVIEWER, startedByAgentId: lead.id, state: AgentState.STOPPED, task: 'Review the file view.' };
const root = `/p/${project.id}`;
const workerPath = `${root}/conversation/${worker.id}`;

function message(number: bigint, kind: ThreadItemKind, value: string, origin = MessageOrigin.UNSPECIFIED, originAgentId?: string): Item {
  return { number, turn: 1n, threadRevision: number, kind, content: { case: 'text', value }, origin, ...(originAgentId && { originAgentId }) };
}

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

const workerTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> & { websiteOrigin: string } }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, websiteOrigin: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});

async function peer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const send = controlledAgentUnary(AgentService.method.sendMessage);
  const cancel = controlledAgentUnary(AgentService.method.cancelReply);
  const stop = controlledAgentUnary(AgentService.method.stopAgent);
  const resume = controlledAgentUnary(AgentService.method.resumeAgent);
  const server = await serveAgentServer({
    pageOrigin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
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
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      for (const endpoint of [agents, thread, send, cancel, stop, resume]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, agents, thread, send, cancel, stop, resume };
}

async function openProject(page: Page, rig: Awaited<ReturnType<typeof peer>> & { websiteOrigin: string }, suffix: string) {
  await page.goto(`${rig.websiteOrigin}/#${root}/${suffix}`);
  await expect.poll(() => rig.agents.attempts.length).toBe(1);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [reviewer, worker, lead] } } });
}

workerTest('workers appear under their lead and in the command center and answer the owner', async ({ page, rig }) => {
  await openProject(page, rig, 'center');
  const workers = page.getByRole('region', { name: 'Workers', ...exact });
  await expect(workers).toBeVisible();
  const builder = workers.getByRole('listitem').filter({ hasText: worker.name });
  await expect(builder.getByRole('link', { name: /Builder 1/ })).toHaveAttribute('href', `#${workerPath}`);
  for (const word of ['Builder', 'Working', worker.assignmentLabel, worker.branch]) await expect(builder.getByText(word, exact)).toBeVisible();
  await expect(builder.locator('.work-label')).toHaveAttribute('title', worker.assignmentLabel);
  const review = workers.getByRole('listitem').filter({ has: page.getByRole('link', { name: /Reviewer 1/ }) });
  for (const word of ['Reviewer', 'Stopped']) await expect(review.getByText(word, exact)).toBeVisible();
  expect(await workers.innerHTML()).not.toContain('Apply the operating rules');
  expect(await workers.innerHTML()).not.toContain(reviewer.task);

  const navigation = page.getByRole('button', { name: 'Open navigation', ...exact });
  if (await navigation.isVisible()) await navigation.click();
  for (const name of [repository.name, project.name]) {
    const expand = page.getByRole('button', { name: `Expand ${name}`, ...exact });
    if (await expand.isVisible()) await expand.click();
  }
  const tree = page.getByRole('complementary', { name: 'Navigation', ...exact });
  const row = tree.locator('.tree-row.agent');
  await expect(row).toHaveCount(3);
  await expect(row.first()).toContainText('Project lead');
  await expect(row.filter({ hasText: worker.name })).toContainText('Working');
  await expect(row.filter({ hasText: reviewer.name })).toContainText('Stopped');
  await tree.getByRole('link', { name: worker.name, ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`${workerPath}$`));
  await expect(page.getByRole('heading', { name: worker.name, ...exact })).toBeVisible();

  await expect.poll(() => rig.thread.calls.some(({ body }) => body.agentId === worker.id)).toBe(true);
  const workerWatch = rig.thread.attempts[rig.thread.calls.findIndex(({ body }) => body.agentId === worker.id)]!;
  workerWatch.send({ change: { case: 'all', value: { threadRevision: 1n, items: [message(1n, ThreadItemKind.USER, worker.task, MessageOrigin.AGENT, lead.id)] } } });
  const conversation = page.getByRole('region', { name: worker.name, ...exact });
  await expect(conversation.getByText(lead.name, exact)).toBeVisible();
  await expect(conversation.getByText('Apply the operating rules.', exact)).toBeVisible();
  await expect(conversation.getByText('Build the file view.', exact)).toBeVisible();
  const current = page.locator('.agp-now');
  if (await current.isVisible()) await expect(current).toHaveText(worker.assignmentLabel);
  const box = conversation.getByRole('textbox', { name: 'Message', ...exact });
  const sender = conversation.getByRole('button', { name: 'Send', ...exact });
  const cancelReply = conversation.getByRole('button', { name: 'Stop this reply', ...exact });
  await expect(cancelReply).toBeEnabled();
  await box.fill('Please include the empty state.');
  await sender.click();
  await expect.poll(() => rig.send.calls.map(({ body }) => [body.agentId, body.text])).toEqual([[worker.id, 'Please include the empty state.']]);
  rig.send.calls[0]!.reply({ turn: 1n, item: 2n });
  workerWatch.send({ change: { case: 'saved', value: message(2n, ThreadItemKind.USER, 'Please include the empty state.', MessageOrigin.OWNER) } });
  workerWatch.send({ change: { case: 'saved', value: message(3n, ThreadItemKind.AGENT, 'The empty state is ready.') } });
  await expect(conversation.getByText('The empty state is ready.', exact)).toBeVisible();
  await expect(box).toHaveValue('');

  await cancelReply.click();
  await expect.poll(() => rig.cancel.calls.map(({ body }) => [body.agentId, body.turn])).toEqual([[worker.id, 1n]]);
  rig.cancel.calls[0]!.reply({});
  await conversation.getByRole('button', { name: 'Agent actions', ...exact }).click();
  await conversation.getByRole('menuitem', { name: 'Stop agent', ...exact }).click();
  await expect.poll(() => rig.stop.calls.map(({ body }) => body.agentId)).toEqual([worker.id]);
  rig.stop.calls[0]!.reply({});
  rig.agents.attempts[0]!.send({ change: { case: 'saved', value: { ...worker, state: AgentState.STOPPED, activeTurn: undefined, canResume: true, threadRevision: 4n } } });
  workerWatch.send({ change: { case: 'saved', value: { number: 4n, turn: 1n, threadRevision: 4n, kind: ThreadItemKind.NOTE,
    content: { case: 'note', value: { kind: ThreadNoteKind.AGENT_STOPPED } } } } });
  const resume = conversation.getByRole('button', { name: 'Resume', ...exact });
  await expect(resume).toBeEnabled();
  await resume.click();
  await expect.poll(() => rig.resume.calls.map(({ body }) => body.agentId)).toEqual([worker.id]);
  rig.resume.calls[0]!.reply({ turn: 5n });
});

workerTest('the lead can still read archived notices, and new board deliveries link to their posts', async ({ page, rig }) => {
  await openProject(page, rig, 'end-result');
  const toggle = page.getByRole('button', { name: /^(Show|Hide) the conversation with the project lead$/i });
  await expect(toggle).toBeVisible();
  if (await toggle.getAttribute('aria-pressed') === 'false') await toggle.click();
  await expect.poll(() => rig.thread.calls.map(({ body }) => body.agentId)).toEqual([lead.id]);
  // These are historical thread items from before board-only delivery.
  const completed = 'Builder 1 finished its turn.';
  const stopped = 'Reviewer 1 stopped.';
  const asked = 'Should the file view show hidden files?';
  const answer = 'The worker added the file view.\n\nThe empty state is ready.';
  rig.thread.attempts[0]!.send({ change: { case: 'all', value: { threadRevision: 3n, items: [
    message(1n, ThreadItemKind.USER, `${completed}\n\n${answer}`, MessageOrigin.NOTICE, worker.id),
    message(2n, ThreadItemKind.USER, stopped, MessageOrigin.NOTICE, reviewer.id),
    message(3n, ThreadItemKind.USER, asked, MessageOrigin.AGENT, worker.id),
  ] } } });
  const column = page.getByRole('region', { name: lead.name, ...exact });
  rig.thread.attempts[0]!.send({ change: { case: 'saved', value: {
    ...message(4n, ThreadItemKind.USER, 'Internal delivery instructions: reply_to_post_id', MessageOrigin.AGENT, worker.id),
    postId: 'worker-post',
  } } });
  const boardMessage = column.getByRole('link', { name: 'Message from Builder 1', ...exact });
  await expect(boardMessage).toBeVisible();
  await expect(boardMessage).toHaveAttribute('href', `#${root}/message-board/post/worker-post`);
  await expect(column).not.toContainText('reply_to_post_id');
  // The lead's column draws a notice and another agent's message with the agent page's rules, never as the owner's own message.
  await expect(column.getByText(asked, exact)).toBeVisible();
  await expect(column.locator('.mc-msg').filter({ hasText: asked }).getByText(worker.name, exact)).toBeVisible();
  await expect(column.locator('.mc-msg.mine')).toHaveCount(0);
  const summary = column.locator('summary').filter({ hasText: completed });
  const plain = column.getByText(stopped, exact);
  await expect(plain).toBeVisible();
  await expect(column.locator('details').filter({ hasText: stopped })).toHaveCount(0);
  await expect(summary).toBeVisible();
  const answerText = column.getByText('The worker added the file view.', { exact: false });
  await expect(answerText).toBeHidden();
  await summary.focus();
  await page.keyboard.press('Enter');
  await expect(answerText).toBeVisible();
  await expect(column.getByText('The empty state is ready.', { exact: false })).toBeVisible();
});
