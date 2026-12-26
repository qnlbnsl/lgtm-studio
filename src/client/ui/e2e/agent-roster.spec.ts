import { WEB_CONTRACT } from '@lgtm/api/revision';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind, type AgentSchema, type WatchAgentsResponseSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ModelRejectionCode } from '@lgtm/api/model_defaults';
import { ProjectService } from '@lgtm/api/projects';
import { RequestService, RequestState } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { ChannelKind, PostKind, PostStatus, SprintLane, TaskState, WorkService } from '@lgtm/api/work';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { expect } from '@playwright/test';
import { controlledAgentUnary, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

const siteMachine = { id: 'roster-machine', name: 'Project machine', state: RunnerState.ONLINE };
const workerMachine = { id: 'roster-worker-machine', name: 'Worker machine', state: RunnerState.ONLINE };
const folder = { id: 'roster-folder', runnerId: siteMachine.id, resolvedPath: '/fixture/roster' };
const repository = { id: 'roster-repo', name: 'Roster repository', folders: [folder] };
const project = { id: 'roster-project', name: 'Roster project', leadAgentId: 'roster-lead', repositoryId: repository.id, folderId: folder.id, runnerId: siteMachine.id };
const root = '/p/' + project.id;
const lead = {
  id: project.leadAgentId, projectId: project.id, runnerId: siteMachine.id, role: AgentRole.PROJECT_LEAD, teamId: project.leadAgentId,
  name: 'Project lead', state: AgentState.IDLE, harness: 'claude', threadRevision: 1n, permissionLevel: PermissionLevel.AUTOMATIC_REVIEW,
};
const teamLead = (id: string, name: string) => ({
  ...lead, id, name, teamId: id, startedByAgentId: lead.id, role: AgentRole.TEAM_LEAD,
  permissionLevel: PermissionLevel.ASK_BEFORE_EVERY_CHANGE,
});
const alpha = teamLead('roster-alpha', 'Alpha lead');
const beta = teamLead('roster-beta', 'Beta lead');
const workerBinding = { recipientAgentId: 'roster-worker', assignmentId: 'roster-assignment',
  classificationRevision: 3n, assignmentResolutionId: 'roster-resolution', activeLaunchId: 'roster-launch' };
const worker = {
  ...alpha, modelSelection: { continuationBinding: workerBinding }, id: 'roster-worker', name: 'Waiting worker', startedByAgentId: alpha.id, role: AgentRole.BUILDER,
  runnerId: workerMachine.id, state: AgentState.WORKING, modelId: 'quick', effortId: 'low', permissionLevel: PermissionLevel.ASK_BEFORE_EVERY_CHANGE,
};
const stopped = { ...worker, modelSelection: undefined, id: 'roster-stopped', name: 'Stopped worker', state: AgentState.STOPPED };
const sprint = { id: 'roster-sprint', projectId: project.id, label: '1', name: 'Roster sprint', number: 1, lane: SprintLane.IN_PROGRESS, teamId: alpha.id };
const task = { id: 'roster-task', projectId: project.id, sprintId: sprint.id, label: '1.1', number: 1, title: 'Draw the roster', state: TaskState.CLAIMED, holderAgentId: worker.id };
const alphaChannel = {
  id: 'roster-alpha-channel', projectId: project.id, kind: ChannelKind.TEAM, leadAgentId: alpha.id, name: 'Alpha room',
  memberAgentIds: [alpha.id, worker.id, stopped.id],
};
const leadChannel = { id: 'roster-lead-channel', projectId: project.id, kind: ChannelKind.LEADS, name: 'Leads', memberAgentIds: [lead.id, alpha.id, beta.id] };
const question = 'Status check: what are you on, and is anything in your way?';
const taskPath = `${root}/sprint/${sprint.id}/tasks/${task.id}`;
const exact = { exact: true };

function untilAborted(signal: AbortSignal) {
  return new Promise<void>((resolve) => {
    if (signal.aborted) resolve();
    else signal.addEventListener('abort', () => resolve(), { once: true });
  });
}

async function peer(pageOrigin: string) {
  const agents = controlledWatch<MessageInitShape<typeof WatchAgentsResponseSchema>>();
  const records = new Map<string, MessageInitShape<typeof AgentSchema>>([lead, alpha, beta, worker, stopped].map((agent) => [agent.id, agent]));
  const nudge = controlledAgentUnary(WorkService.method.createPost);
  const level = controlledAgentUnary(AgentService.method.setAgentLevel);
  const choices = controlledAgentUnary(AgentService.method.setAgentChoices);
  const threadAgents: string[] = [];
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, RequestService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [siteMachine, workerMachine] } } };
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
      router.rpc(AgentService.method.watchAgents, (_, { signal }) => {
        const stream = agents.read(signal);
        agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [...records.values()] } } });
        return stream;
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [{
          id: 'roster-choices', runnerId: workerMachine.id, harness: worker.harness,
          result: { case: 'description', value: { signedIn: true, models: [
            { id: 'quick', label: 'Quick', efforts: [{ id: 'low', label: 'Low' }] },
            { id: 'careful', label: 'Careful', efforts: [{ id: 'high', label: 'High' }] },
          ] } },
        }, {
          // The levels come from the runner's profile of Codex, which offers no "Ask before every change" (issue 272).
          id: 'roster-codex-choices', runnerId: workerMachine.id, harness: 'codex',
          result: { case: 'description', value: { signedIn: true, levels: [
            PermissionLevel.READ_ONLY, PermissionLevel.EDIT_WITHOUT_ASKING, PermissionLevel.AUTOMATIC_REVIEW, PermissionLevel.FULL_ACCESS,
          ] } },
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchThread, async function* ({ agentId }, { signal }) {
        threadAgents.push(agentId);
        yield { change: { case: 'all', value: { threadRevision: 1n, items: [{
          number: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT, content: { case: 'text', value: 'Thread for ' + agentId },
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.getWorkflow, () => ({}));
      router.rpc(WorkService.method.watchTeams, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { teams: [
          { id: lead.id, projectId: project.id, name: project.name, leadAgentId: lead.id },
          { id: alpha.id, projectId: project.id, name: 'Alpha', leadAgentId: alpha.id, branch: 'alpha' },
          { id: beta.id, projectId: project.id, name: 'Beta', leadAgentId: beta.id, branch: 'beta' },
        ] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchSprints, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { sprints: [sprint] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchTasks, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { tasks: [task] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchChannels, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { channels: [alphaChannel, leadChannel] } } };
        await untilAborted(signal);
      });
      router.rpc(WorkService.method.watchPosts, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { posts: [] } } };
        await untilAborted(signal);
      });
      router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { requests: [{
          id: 'roster-request', agentId: worker.id, projectId: project.id, runnerId: workerMachine.id, state: RequestState.OPEN,
          body: { case: 'question', value: { message: 'Which roster layout should ship?' } },
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { settings: [{
          leadLevel: PermissionLevel.AUTOMATIC_REVIEW,
          workerLevel: PermissionLevel.ASK_BEFORE_EVERY_CHANGE,
          rulesAnswer: true,
        }] } } };
        await untilAborted(signal);
      });
      for (const endpoint of [nudge, level, choices]) endpoint.register(router);
    },
  });
  return {
    ...server, nudge, level, choices, threadAgents,
    agentSaved(agent: MessageInitShape<typeof AgentSchema>) {
      records.set(agent.id!, agent);
      for (const attempt of agents.attempts) {
        if (!attempt.aborted) attempt.send({ change: { case: 'saved', value: agent } });
      }
    },
  };
}

type Rig = Awaited<ReturnType<typeof peer>> & { open(path: string): Promise<void> };
const rosterTest = test.extend<{ rig: Rig }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({
          ...server,
          open: async (path) => { await page.goto(web.origin + '/#' + path); },
        });
      } finally {
        await server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
rosterTest.use({ ignoreHTTPSErrors: true });

rosterTest('G2 opens a conversation link and applies one team filter to both roster layouts', async ({ page, rig }, info) => {
  rosterTest.skip(info.project.name === 'phone', 'This check follows links across both desktop columns.');
  await rig.open(`${root}/conversation/${worker.id}?req=roster-request`);
  await expect(page).toHaveURL(new RegExp(`#${root}/conversation/${worker.id}\\?req=roster-request$`));
  await expect(page.getByRole('heading', { name: worker.name, ...exact })).toBeVisible();
  await expect.poll(() => rig.threadAgents.includes(worker.id)).toBe(true);
  await expect(page.getByRole('link', { name: '1.1', ...exact }).first()).toHaveAttribute('href', '#' + taskPath);

  await page.getByRole('navigation', { name: 'Project views' }).getByRole('link', { name: 'Agents', ...exact }).click();
  const roster = page.locator('.agents-page');
  const filter = async (name: string) => {
    await roster.getByRole('button', { name: 'Filter by team' }).click();
    await page.getByRole('menuitemradio', { name, ...exact }).click();
  };
  await expect(roster.getByRole('region', { name: 'Waiting for input' }).getByRole('link', { name: worker.name, ...exact })).toBeVisible();
  for (const layout of ['Lanes', 'Table']) {
    await roster.getByRole('button', { name: layout, ...exact }).click();
    if (layout === 'Table') await expect(roster.getByRole('button', { name: 'More for Beta lead' })).toHaveCount(0);
    await filter('Beta');
    await expect(roster.getByRole('button', { name: 'More for Beta lead' })).toBeVisible();
    await expect(roster.getByRole('button', { name: 'More for Waiting worker' })).toHaveCount(0);
    await filter('No team');
    await expect(roster.getByRole('button', { name: 'More for Project lead' })).toBeVisible();
    await expect(roster.getByRole('button', { name: 'More for Beta lead' })).toHaveCount(0);
    await filter('Alpha');
    await expect(roster.getByRole('button', { name: 'More for Waiting worker' })).toBeVisible();
  }
  const row = roster.getByRole('row', { name: /Waiting worker/ });
  await expect(row).toContainText('Worker machine');
  await expect(row.getByRole('link', { name: 'Open chat with Waiting worker' })).toHaveAttribute('href', `#${root}/conversation/${worker.id}`);
  await row.getByRole('link', { name: '1.1 Draw the roster', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#${taskPath}$`));
  await page.goBack();
  await roster.getByRole('row', { name: /Waiting worker/ }).getByRole('link', { name: 'Alpha', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/team/${alpha.id}$`));
  await expect(page.getByRole('heading', { name: 'Alpha', ...exact })).toBeVisible();
});

rosterTest('G3 replays a lost nudge receipt and reflects only watched configuration', async ({ page, rig }, info) => {
  rosterTest.skip(info.project.name === 'phone', 'This check reads all columns of the desktop roster.');
  await rig.open(root + '/agents');
  const roster = page.locator('.agents-page');
  await roster.getByRole('button', { name: 'Table', ...exact }).click();
  const menu = async (label: string, agent = worker) => {
    await roster.getByRole('button', { name: 'More for ' + agent.name, ...exact }).click();
    const menuItems = page.getByRole('menu');
    await menuItems.getByRole('menuitem', { name: label, ...exact })
      .or(menuItems.getByRole('menuitemradio', { name: label, ...exact })).click();
  };
  const row = roster.getByRole('row', { name: /Waiting worker/ });

  await menu('Nudge');
  await expect.poll(() => rig.nudge.calls.length).toBe(1);
  const first = rig.nudge.calls[0]!;
  expect(first.body).toMatchObject({ projectId: project.id, channelId: alphaChannel.id, toAgentIds: [worker.id], kind: PostKind.QUESTION, text: question, needsReply: true, continuations: [workerBinding] });
  const post = { id: 'roster-nudged', projectId: project.id, channelId: alphaChannel.id, sequence: 1n,
    fromOwner: true, toAgentIds: [worker.id], kind: PostKind.QUESTION, text: question, needsReply: true, status: PostStatus.OPEN };
  expect(first.loseReply({ post })).toBe(true);
  await expect(page.getByRole('status').getByText('The server did not answer.', exact)).toBeVisible();
  await menu('Nudge');
  await expect.poll(() => rig.nudge.calls[1]?.replayed).toBe(true);
  expect(rig.nudge.calls[1]?.requestKey).toBe(first.requestKey);
  await expect(roster.getByRole('link', { name: 'Question queued for Waiting worker' })).toHaveAttribute('href', `#${root}/message-board/post/${post.id}`);
  await expect(row.locator('.ws')).toHaveText('Waiting');

  const archive = roster.getByRole('button', { name: 'Archived workers (1)' });
  await expect(roster.getByRole('row', { name: /Stopped worker/ })).toHaveCount(0);
  await archive.click();
  await expect(row).toHaveCount(0);
  await expect(roster.getByRole('link', { name: 'Open chat with Stopped worker' })).toHaveAttribute('href', '#' + root + '/conversation/' + stopped.id);
  await menu('Nudge', stopped);
  await expect.poll(() => rig.nudge.calls.length).toBe(3);
  expect(rig.nudge.calls[2]?.body.toAgentIds).toEqual([stopped.id]);
  expect(rig.nudge.calls[2]?.reply({ post: { ...post, id: 'roster-stopped-post', sequence: 2n, toAgentIds: [stopped.id], wakeOutcomes: [{ refusal: ModelRejectionCode.STALE_BINDING }] } })).toBe(true);
  await expect(roster.getByRole('link', { name: 'Post saved. The original assignment is no longer valid.' })).toBeVisible();
  await expect(roster.getByRole('row', { name: /Stopped worker/ })).toContainText('Stopped');
  await archive.click();

  await menu('Full access');
  await expect.poll(() => rig.level.calls.length).toBe(1);
  expect(rig.level.calls[0]?.body).toMatchObject({ agentId: worker.id, level: PermissionLevel.FULL_ACCESS });
  expect(rig.level.calls[0]?.refuse(new ConnectError("The level is above the lead's.", Code.FailedPrecondition))).toBe(true);
  await expect(page.getByText("The level is above the lead's.", exact)).toBeVisible();
  await expect(row).toContainText('Ask before every change');

  await menu('Read only');
  await expect.poll(() => rig.level.calls.length).toBe(2);
  expect(rig.level.calls[1]?.body.level).toBe(PermissionLevel.READ_ONLY);
  expect(rig.level.calls[1]?.reply({})).toBe(true);
  rig.agentSaved({ ...worker, requestedLevel: PermissionLevel.READ_ONLY });
  await expect(row).toContainText('Permission pending · Read only');
  await expect(row).toContainText('Ask before every change');
  const lowered = { ...worker, permissionLevel: PermissionLevel.READ_ONLY };
  rig.agentSaved(lowered);
  await expect(row).toContainText('Read only');
  await expect(row).not.toContainText('Ask before every change');

  await menu('Careful');
  await expect.poll(() => rig.choices.calls.length).toBe(1);
  expect(rig.choices.calls[0]?.body).toMatchObject({ agentId: worker.id, modelId: 'careful' });
  expect(rig.choices.calls[0]?.body.effortId).toBeUndefined();
  expect(rig.choices.calls[0]?.reply({})).toBe(true);
  rig.agentSaved({ ...lowered, requestedModelId: 'careful' });
  await expect(row).toContainText('Model and effort apply from the next turn');
  await expect(row).toContainText('quick');
  const changed = { ...lowered, modelId: 'careful', effortId: undefined };
  rig.agentSaved(changed);
  await expect(row).toContainText('careful');
  await menu('High');
  await expect.poll(() => rig.choices.calls.length).toBe(2);
  expect(rig.choices.calls[1]?.body).toMatchObject({ agentId: worker.id, modelId: 'careful', effortId: 'high' });
  expect(rig.choices.calls[1]?.reply({})).toBe(true);
  rig.agentSaved({ ...changed, effortId: 'high' });
  await expect(row).toContainText('high');
});

rosterTest('G4 leaves Ask before every change out of the level menu of a Codex agent', async ({ page, rig }, info) => {
  rosterTest.skip(info.project.name === 'phone', 'This check reads all columns of the desktop roster.');
  await rig.open(root + '/agents');
  const roster = page.locator('.agents-page');
  await roster.getByRole('button', { name: 'Table', ...exact }).click();
  const codex = { ...worker, id: 'roster-codex', name: 'Codex worker', harness: 'codex', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW };
  rig.agentSaved(codex);
  const levels = async (agent: { name: string }) => {
    await roster.getByRole('button', { name: 'More for ' + agent.name, ...exact }).click();
    const menu = page.getByRole('menu');
    await expect(menu.getByRole('menuitemradio', { name: 'Read only', ...exact })).toBeVisible();
    const names = await menu.getByRole('menuitemradio').allTextContents();
    await page.keyboard.press('Escape');
    await expect(menu).toHaveCount(0);
    return names.map((name) => name.trim());
  };
  const codexLevels = await levels(codex);
  expect(codexLevels).toEqual(expect.arrayContaining(['Read only', 'Edit files without asking', 'Automatic review', 'Full access']));
  expect(codexLevels).not.toContain('Ask before every change');
  expect(await levels(worker)).toContain('Ask before every change');
  // The levels come from the description of the harness on the agent's machine, not from the harness's name (review
  // M5). Without a description every level shows, and the server or the runner refuses one that is not offered.
  const elsewhere = { ...codex, id: 'roster-codex-elsewhere', name: 'Codex elsewhere', runnerId: siteMachine.id };
  rig.agentSaved(elsewhere);
  expect(await levels(elsewhere)).toContain('Ask before every change');
  // The profile and the workflow of this agent let it read only.
  const reader = { ...codex, id: 'roster-reader', name: 'Reader', permissionLevel: PermissionLevel.READ_ONLY, highestLevel: PermissionLevel.READ_ONLY };
  rig.agentSaved(reader);
  expect(await levels(reader)).toEqual(['Read only']);
});
