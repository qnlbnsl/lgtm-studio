// The lines of the mock that no design owned, on a server (item s2-rest-I-W of
// docs/specs/2026-12-02-rest-of-the-website-design.md): Settings → Defaults, a team's need-to-know, a project's machine
// for new agents, the lead's grants, and the request card's recommendation and "Accept".
//
// The website is the real build. A fixture server answers the watches that the pages need and records each changing
// call with its request key, so each check sees what the website sent and what it drew.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, PermissionLevel } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { GithubAs, LeadGrantSchema, LeadGrantSetting, ProjectKind, ProjectService } from '@lgtm/api/projects';
import {
  LeadGrantKind, RequestAnswerer, RequestOutcome, RequestService, RequestState, type RequestSchema,
} from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import {
  ChannelKind, PostKind, PostStatus, SprintLane, SprintPriority, TaskKind, TaskState, WorkService, WorkerComplexity,
  type ChannelSchema, type TaskSchema, type TeamSchema,
} from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

type RequestInit = MessageInitShape<typeof RequestSchema>;
type TeamInit = MessageInitShape<typeof TeamSchema>;

const exact = { exact: true };
const now = Date.now();
const minute = 60_000;

const machine = { id: 'mi-machine', name: 'Studio host', state: RunnerState.ONLINE, agentLimit: 4, hostsServer: true };
const laptop = { id: 'mi-laptop', name: 'Laptop', state: RunnerState.ONLINE, agentLimit: 2 };
const folder = { id: 'mi-folder', runnerId: machine.id, resolvedPath: '/fixture/mi' };
const laptopFolder = { id: 'mi-laptop-folder', runnerId: laptop.id, resolvedPath: '/fixture/mi-laptop' };
const repository = { id: 'mi-repo', name: 'Mock lines repository', mainBranch: 'main', folders: [folder, laptopFolder] };
const projectId = 'mi-project';
const agent = (id: string, name: string, role: AgentRole, over: Record<string, unknown> = {}) => ({
  id, name, projectId, runnerId: machine.id, role, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n, ...over,
});
const lead = agent('mi-lead', 'Project lead', AgentRole.PROJECT_LEAD);
const teamLead = agent('mi-team-lead', 'API lead', AgentRole.TEAM_LEAD, { startedByAgentId: lead.id, teamId: 'mi-team-api' });
const builder = agent('mi-builder', 'Builder 1', AgentRole.BUILDER, { startedByAgentId: teamLead.id, teamId: 'mi-team-api' });
const testWriter = agent('mi-tester', 'Test writer 1', AgentRole.TEST_WRITER, { startedByAgentId: teamLead.id, teamId: 'mi-team-api' });

const leadTeam: TeamInit = { id: 'mi-team-lead', projectId, name: 'Project lead', leadAgentId: lead.id, createdAt: timestampFromMs(now - 90 * minute), needToKnow: false };
const apiTeam: TeamInit = {
  id: 'mi-team-api', projectId, name: 'API', leadAgentId: teamLead.id, branch: 'lgtm/mock-lines/api', createdAt: timestampFromMs(now - 60 * minute), needToKnow: true,
};

const sprint = {
  id: 'mi-sprint', projectId, number: 1, label: '1', name: 'Lanes on a phone', goal: 'The lanes read well on a phone.', phaseId: 'build',
  lane: SprintLane.IN_PROGRESS, priority: SprintPriority.NORMAL, rank: 1n, createdAt: timestampFromMs(now - 60 * minute), phaseEnteredAt: timestampFromMs(now - 30 * minute),
};
const task: MessageInitShape<typeof TaskSchema> = {
  id: 'mi-task', projectId, sprintId: sprint.id, number: 1, label: '1.1', title: 'Order the lanes', kind: TaskKind.BUILD, complexity: WorkerComplexity.MEDIUM,
  state: TaskState.CLAIMED, holderAgentId: builder.id,
};

type ChannelInit = MessageInitShape<typeof ChannelSchema>;
const apiChannel: ChannelInit = { id: 'mi-ch-api', projectId, kind: ChannelKind.TEAM, name: 'API', leadAgentId: teamLead.id, memberAgentIds: [teamLead.id, builder.id, testWriter.id] };
const pairChannel: ChannelInit = { id: 'mi-ch-pair', projectId, kind: ChannelKind.DIRECT, name: '', memberAgentIds: [builder.id, testWriter.id] };
const pairPost = {
  id: 'mi-post', projectId, channelId: pairChannel.id, sequence: 1n, authorAgentId: builder.id, kind: PostKind.NOTE, status: PostStatus.NO_REPLY_NEEDED,
  text: 'The test for the order is written.', sentAt: timestampFromMs(now - 5 * minute),
};

const request = (over: RequestInit): RequestInit => ({
  projectId, runnerId: machine.id, turn: 1n, state: RequestState.OPEN, askedAt: timestampFromMs(now - 5 * minute), ...over,
});
const recommended = request({
  id: 'mi-req-lanes', agentId: builder.id,
  body: { case: 'question', value: { message: '', questions: [{
    header: 'Lanes', text: 'Should the lanes keep their order on a phone?', options: [{ label: 'Keep the order' }, { label: 'Sort by size' }],
  }] } },
  recommendation: 'Keep the order', rationale: 'The owner reads the lanes from left to right on every screen.',
  references: ['docs/specs/lanes.md'], taskId: task.id, sprintId: sprint.id, statement: 2,
});
const grant = request({
  id: 'mi-req-grant', agentId: lead.id,
  body: { case: 'question', value: { message: '', questions: [{ text: 'May I plan the next sprint?', options: [] }] } },
  grant: LeadGrantKind.PLAN,
});
const sameVendor = request({
  id: 'mi-req-vendor', agentId: lead.id,
  body: { case: 'question', value: { message: '', questions: [{ header: 'Review', text: 'May the same vendor review task 1.1?', options: [] }] } },
  taskId: task.id, sprintId: sprint.id, sameVendorReviewer: { harness: 'claude', modelId: 'claude-opus-5-5', effortId: 'high', signInId: 'account' },
});

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

// A watch that sends its snapshot on open, then every frame that the fixture sends to all open watches.
function feed<F>() {
  const subscribers = new Set<(frame: F) => void>();
  return {
    send(frame: F) { for (const s of subscribers) s(frame); },
    async *open(first: () => F, signal: AbortSignal): AsyncGenerator<F> {
      const queue: F[] = [first()];
      let wake = () => {};
      const subscriber = (frame: F) => { queue.push(frame); wake(); };
      subscribers.add(subscriber);
      try {
        while (!signal.aborted) {
          while (queue.length) yield queue.shift()!;
          await Promise.race([new Promise<void>((done) => { wake = done; }), untilAborted(signal)]);
        }
      } finally { subscribers.delete(subscriber); }
    },
  };
}
// A watch that sends one snapshot and stays open.
const still = <F>(frame: F) => async function* (_: unknown, { signal }: { signal: AbortSignal }) { yield frame; await untilAborted(signal); };

interface Call { method: string; key: string | null; body: Record<string, unknown> }

function fixture() {
  const calls: Call[] = [];
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    calls.push({ method, key: context.requestHeader.get('Lgtm-Request-Key'), body });
  };
  const state = {
    settings: { revision: 5n, removeAgentCredits: false, publicAddress: '', githubAs: GithubAs.UNSPECIFIED, workspaceFolder: '', needToKnow: false } as Record<string, unknown> & { revision: bigint },
    project: {
      id: projectId, name: 'Mock lines project', goal: 'Make the lines of the mock real.', leadAgentId: lead.id, repositoryId: repository.id, folderId: folder.id,
      runnerId: machine.id, branch: 'lgtm/mock-lines', kind: ProjectKind.WORK, archived: false, settings: { autoMergeFix: true, nightlyFullRun: true } as Record<string, unknown>,
    },
    teams: new Map([[leadTeam.id!, leadTeam], [apiTeam.id!, apiTeam]]),
    requests: new Map([[recommended.id!, recommended], [grant.id!, grant], [sameVendor.id!, sameVendor]]),
  };
  const settingsFeed = feed<object>();
  const projectsFeed = feed<object>();
  const teamsFeed = feed<object>();
  const requestsFeed = feed<object>();
  const view = () => ({ settings: state.settings, effectivePublicAddress: 'https://127.0.0.1:8443' });
  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, SettingsService.typeName, RequestService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, still({ change: { case: 'all', value: { runners: [machine, laptop] } } }));
    router.rpc(ProjectService.method.watchRepositories, still({ change: { case: 'all', value: { repositories: [repository] } } }));
    router.rpc(ProjectService.method.watchProjects, (_, { signal }) => projectsFeed.open(() => ({ change: { case: 'all', value: { projects: [state.project] } } }), signal));
    router.rpc(AgentService.method.watchAgents, still({ change: { case: 'all', value: { agents: [lead, teamLead, builder, testWriter] } } }));
    router.rpc(AgentService.method.watchHarnessChoices, still({ change: { case: 'all', value: { choices: [] } } }));
    router.rpc(AgentService.method.watchThread, still({ change: { case: 'all', value: { threadRevision: 1n, items: [] } } }));
    router.rpc(WorkService.method.getWorkflow, () => ({ workflow: { version: 1, name: 'Build loop', settings: { agentReview: true, fullRounds: 3, stuckPoints: 9 } } }));
    router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) { await untilAborted(signal); });
    router.rpc(WorkService.method.watchSprints, still({ change: { case: 'all', value: { sprints: [sprint] } } }));
    router.rpc(WorkService.method.watchTasks, still({ change: { case: 'all', value: { tasks: [task] } } }));
    router.rpc(WorkService.method.watchChannels, still({ change: { case: 'all', value: { channels: [apiChannel, pairChannel] } } }));
    router.rpc(WorkService.method.watchPosts, still({ change: { case: 'all', value: { posts: [pairPost] } } }));
    router.rpc(WorkService.method.watchTeams, (request, { signal }) => teamsFeed.open(
      () => ({ change: { case: 'all', value: { teams: [...state.teams.values()].filter((t) => t.projectId === request.projectId) } } }), signal));
    router.rpc(WorkService.method.setTeamNeedToKnow, (request, context) => {
      record('setTeamNeedToKnow', context, { teamId: request.teamId, on: request.on });
      const team = { ...state.teams.get(request.teamId)!, needToKnow: request.on };
      state.teams.set(request.teamId, team);
      teamsFeed.send({ change: { case: 'saved', value: team } });
      return { team };
    });
    router.service(SettingsService, {
      watchServiceSettings: (_, { signal }) => settingsFeed.open(() => ({ change: { case: 'all', value: { views: [view()] } } }), signal),
      setServiceSettings: (request, context) => {
        record('setServiceSettings', context, { baseRevision: request.baseRevision, settings: request.settings });
        state.settings = { ...request.settings, revision: state.settings.revision + 1n } as typeof state.settings;
        settingsFeed.send({ change: { case: 'saved', value: view() } });
        return { settings: state.settings };
      },
    });
    router.rpc(ProjectService.method.setProjectSettings, (request, context) => {
      record('setProjectSettings', context, { projectId: request.projectId, settings: request.settings });
      state.project = { ...state.project, settings: { ...request.settings } };
      projectsFeed.send({ change: { case: 'saved', value: state.project } });
      return { project: state.project };
    });
    router.rpc(RequestService.method.watchRequests, (_, { signal }) => requestsFeed.open(() => ({ change: { case: 'all', value: { requests: [...state.requests.values()] } } }), signal));
    router.rpc(RequestService.method.watchPermissionSettings, still({ change: { case: 'all', value: { settings: [
      { leadLevel: PermissionLevel.AUTOMATIC_REVIEW, workerLevel: PermissionLevel.AUTOMATIC_REVIEW, rulesAnswer: true },
    ] } } }));
    router.rpc(RequestService.method.answerRequest, (request, context) => {
      record('answerRequest', context, { requestId: request.requestId, answer: request.answer.case, value: request.answer.value });
      const closed: RequestInit = {
        ...state.requests.get(request.requestId)!, state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: timestampFromMs(Date.now()),
        answer: { by: RequestAnswerer.OWNER, answer: { case: 'accepted', value: true } },
      };
      state.requests.set(request.requestId, closed);
      requestsFeed.send({ change: { case: 'saved', value: closed } });
      return { request: closed };
    });
  }
  return {
    routes, state,
    callsOf: (method: string) => calls.filter((c) => c.method === method),
    saveProject(settings: Record<string, unknown>) {
      state.project = { ...state.project, settings: { ...state.project.settings, ...settings } };
      projectsFeed.send({ change: { case: 'saved', value: state.project } });
    },
  };
}

type Fixture = ReturnType<typeof fixture>;
const linesTest = test.extend<{ site: { origin: string; server: Fixture } }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = fixture();
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ origin: web.origin, server });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
linesTest.use({ ignoreHTTPSErrors: true });
linesTest.beforeEach(({}, info) => {
  linesTest.skip(info.project.name === 'phone', 'The phone draws the same pages in one column; the desktop run covers the calls.');
});

const savedSettings = (server: Fixture) => server.callsOf('setServiceSettings').map((c) => c.body.settings as Record<string, unknown>);
const savedProject = (server: Fixture) => server.callsOf('setProjectSettings').map((c) => c.body.settings as Record<string, unknown>);
const open = (page: Page, origin: string, path: string) => page.goto(`${origin}/#${path}`);

linesTest('Settings → Defaults keeps the workspace folder and the need-to-know of new teams', async ({ page, site }) => {
  await open(page, site.origin, '/settings?section=defaults');
  const workspace = page.getByRole('textbox', { name: 'Where is your workspace?', ...exact });
  await expect(workspace).toHaveValue('');

  // A relative folder is refused on the page and nothing is sent.
  await workspace.fill('projects');
  await workspace.press('Enter');
  await expect(page.getByText('The workspace folder is an absolute path.', exact)).toBeVisible();
  expect(site.server.callsOf('setServiceSettings')).toEqual([]);

  await workspace.fill('/srv/work');
  await workspace.press('Enter');
  await expect.poll(() => savedSettings(site.server).length).toBe(1);
  const first = site.server.callsOf('setServiceSettings')[0]!;
  expect(first.body.baseRevision).toBe(5n);
  expect(first.key, 'A change carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  expect(savedSettings(site.server)[0]).toMatchObject({ workspaceFolder: '/srv/work', needToKnow: false });
  await expect(workspace).toHaveValue('/srv/work');

  const needToKnow = page.getByRole('switch', { name: 'Need-to-know messages', ...exact });
  await expect(needToKnow).toHaveAttribute('aria-checked', 'false');
  await needToKnow.click();
  await expect(needToKnow).toHaveAttribute('aria-checked', 'true');
  expect(savedSettings(site.server).at(-1)).toMatchObject({ workspaceFolder: '/srv/work', needToKnow: true });
});

linesTest('a project sets its machine for new agents, the grants of its leads and the need-to-know of each team', async ({ page, site }) => {
  // "Runs on" names the lead's machine until the owner chooses another one.
  await open(page, site.origin, `/p/${projectId}/settings`);
  const runsOn = page.getByRole('combobox', { name: 'Runs on', ...exact });
  await expect(runsOn).toHaveValue(machine.id);
  await runsOn.selectOption(laptop.id);
  await expect.poll(() => savedProject(site.server).length).toBe(1);
  expect(site.server.callsOf('setProjectSettings')[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  expect(savedProject(site.server)[0]).toMatchObject({ newAgentsRunnerId: laptop.id, autoMergeFix: true });
  await expect(runsOn).toHaveValue(laptop.id);
  // The lead's machine again is no machine of its own.
  await runsOn.selectOption(machine.id);
  await expect.poll(() => savedProject(site.server).length).toBe(2);
  expect(savedProject(site.server)[1]!.newAgentsRunnerId).toBeUndefined();

  // The grants: a setting of "ask" is not granted until the owner accepts the lead's request, and the owner withdraws it.
  await open(page, site.origin, `/p/${projectId}/settings/agents`);
  const planning = page.getByRole('combobox', { name: 'Project planning permission', ...exact });
  await expect(planning).toHaveValue('allowed');
  await planning.selectOption('ask');
  await expect.poll(() => savedProject(site.server).length).toBe(3);
  expect(savedProject(site.server)[2]).toMatchObject({ leadMayPlan: { setting: LeadGrantSetting.ASK, granted: false } });
  await expect(page.getByRole('status', { name: 'Project planning grant', ...exact })).toHaveText('Not granted');
  site.server.saveProject({ leadMayPlan: create(LeadGrantSchema, { setting: LeadGrantSetting.ASK, granted: true }) });
  await expect(page.getByRole('status', { name: 'Project planning grant', ...exact })).toHaveText('Granted');
  await page.getByRole('button', { name: 'Withdraw Project planning', ...exact }).click();
  await expect.poll(() => savedProject(site.server).length).toBe(4);
  expect(savedProject(site.server)[3]).toMatchObject({ leadMayPlan: { setting: LeadGrantSetting.ASK, granted: false } });
  const starting = page.getByRole('combobox', { name: 'Starting work permission', ...exact });
  await starting.selectOption('denied');
  await expect.poll(() => savedProject(site.server).length).toBe(5);
  expect(savedProject(site.server)[4]).toMatchObject({ leadMayStart: { setting: LeadGrantSetting.DENIED, granted: false } });

  // Each team has its own need-to-know switch.
  const api = page.getByRole('switch', { name: 'Need-to-know for API', ...exact });
  const own = page.getByRole('switch', { name: 'Need-to-know for Project lead', ...exact });
  await expect(api).toHaveAttribute('aria-checked', 'true');
  await expect(own).toHaveAttribute('aria-checked', 'false');
  await own.click();
  await expect(own).toHaveAttribute('aria-checked', 'true');
  const set = site.server.callsOf('setTeamNeedToKnow');
  expect(set.map((c) => c.body)).toEqual([{ teamId: leadTeam.id, on: true }]);
  expect(set[0]!.key).toMatch(/^[0-9a-f]{32}$/);
});

linesTest('a request card offers explicit answers beside the recommendation and evidence', async ({ page, site }) => {
  await open(page, site.origin, '/home');
  await page.getByRole('button', { name: 'Show Lanes', ...exact }).click();
  const card = page.getByRole('region', { name: 'Question: Lanes', ...exact });
  const recommendedOption = card.getByRole('radio', { name: /Keep the order.*Recommended/ });
  await expect(recommendedOption).not.toBeChecked();
  await expect(card.getByRole('radio', { name: 'Sort by size' })).toBeVisible();
  await expect(card.getByRole('button', { name: /^(Accept|Deny)$/ })).toHaveCount(0);
  await card.getByRole('button', { name: 'Details', ...exact }).click();
  await expect(card.getByText('The owner reads the lanes from left to right on every screen.', exact)).toBeVisible();
  await expect(card.getByText('docs/specs/lanes.md', exact)).toBeVisible();
  await expect(card.getByRole('link', { name: '1.1 Order the lanes', ...exact })).toHaveAttribute('href', `#/p/${projectId}/sprint/${sprint.id}/tasks/${task.id}`);
  await expect(card.getByRole('link', { name: 'Sprint 1, Lanes on a phone', ...exact })).toHaveAttribute('href', `#/p/${projectId}/sprint/${sprint.id}`);
  await expect(card.getByRole('link', { name: 'Statement 2 of the end result', ...exact })).toHaveAttribute('href', `#/p/${projectId}/end-result`);
  await recommendedOption.check();
  await card.getByRole('button', { name: 'Send answer', ...exact }).click();
  await expect.poll(() => site.server.callsOf('answerRequest').map((c) => c.body)).toEqual([{ requestId: recommended.id, answer: 'accept', value: true }]);
  expect(site.server.callsOf('answerRequest')[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  // The accepted request leaves the open requests, and its answered card says that the owner accepted it.
  await expect(card).toHaveCount(0);
  await page.getByRole('checkbox', { name: 'Show answered', ...exact }).check();
  const toggle = page.getByRole('button', { name: /^(Show|Hide) Lanes$/ });
  if (await toggle.getAttribute('aria-expanded') !== 'true') await toggle.click();
  await expect(page.getByRole('region', { name: 'Answered: Lanes', ...exact }).locator('.qc-outcome')).toContainText('Keep the order');

  // A lead's request for a grant shows the grant, and Accept records it.
  await page.getByRole('button', { name: 'Show May I plan the next sprint?', ...exact }).click();
  // A question whose title is its whole text is headed "Question", as the mock's card is.
  const asked = page.getByRole('region', { name: 'Question: Question', ...exact });
  await expect(asked.locator('.qc-sum')).toHaveText('May I plan the next sprint?');
  await asked.getByRole('radio', { name: 'Grant: the leads of this project may plan', ...exact }).check();
  await asked.getByRole('button', { name: 'Send answer', ...exact }).click();
  await expect.poll(() => site.server.callsOf('answerRequest').map((c) => c.body).at(-1)).toEqual({ requestId: grant.id, answer: 'accept', value: true });

  // A lead that found no reviewer of another vendor asks for one review by the author's vendor.
  await page.getByRole('button', { name: 'Show Review', ...exact }).click();
  const vendor = page.getByRole('region', { name: 'Question: Review', ...exact });
  await vendor.getByRole('radio', { name: 'Allow one review by Opus 5.5, high effort, from the author\'s vendor', ...exact }).check();
  await vendor.getByRole('button', { name: 'Send answer', ...exact }).click();
  await expect.poll(() => site.server.callsOf('answerRequest').map((c) => c.body).at(-1)).toEqual({ requestId: sameVendor.id, answer: 'accept', value: true });
});

linesTest('the Message board marks a need-to-know team and the private messages of its agents', async ({ page, site }) => {
  await open(page, site.origin, `/p/${projectId}/message-board/${apiChannel.id}`);
  const stream = page.getByRole('region', { name: 'API', ...exact });
  await expect(stream.locator('.mb-head .badge')).toHaveText('Need to know');
  const pairRow = page.getByRole('navigation', { name: 'Channels', ...exact }).locator('.ch-row').filter({ hasText: 'Builder 1' });
  await expect(pairRow).toHaveAttribute('title', /Need to know: readable by these two and by you$/);
  await expect(pairRow.locator('svg.icon.faint')).toHaveCount(1);
  await open(page, site.origin, `/p/${projectId}/message-board/${pairChannel.id}`);
  await expect(page.locator('.mb-head .about')).toHaveText('Need to know: readable by these two and by you');
  // The owner reads every agent's conversation from the members of the channel.
  await page.getByRole('button', { name: 'Members', ...exact }).click();
  await expect(page.getByRole('menuitem', { name: /Test writer 1/ })).toBeEnabled();
});
