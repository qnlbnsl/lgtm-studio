// The invented workspace of the browser tests: three machines, three repositories, five projects and one busy project
// with teams, sprints, tasks, posts and open questions. The identifiers are short, so a test can name them.
import type { DescService } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AddonService, HomeService } from '@lgtm/api/addons';
import { AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind } from '@lgtm/api/agents';
import { FileService } from '@lgtm/api/checkouts';
import { InteractiveSupport } from '@lgtm/api/harness_settings';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { RequestService, RequestState } from '@lgtm/api/requests';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { SettingsService } from '@lgtm/api/settings';
import { SignInService } from '@lgtm/api/signins';
import { TerminalService } from '@lgtm/api/terminals';
import { UsageService } from '@lgtm/api/usage';
import { ChannelKind, PostKind, PostStatus, SprintLane, SprintPriority, TaskKind, TaskState, WorkerComplexity, WorkService } from '@lgtm/api/work';
import { WorkflowService } from '@lgtm/api/workflows';
import { shipped } from '../workflow-server';
import { sampleAddonServices } from './addons';
import { sampleModels } from './models';
import { StudioServer } from './server';
import { sampleWorkflows } from './workflows';

const minute = 60_000, hour = 60 * minute, day = 24 * hour;

export function workspace({ now = Date.now(), freshAddons = false, services = [] as readonly DescService[] } = {}): StudioServer {
  const ago = (ms: number) => timestampFromMs(now - ms);
  const both = [{ harness: 'claude', version: '2.4.1' }, { harness: 'codex', version: '0.61.0' }];
  const machine = (id: string, name: string, fields: object) => ({ id, name, state: RunnerState.ONLINE, os: 'Linux', version: '0.9.0', agentLimit: 8,
    cores: 16, memoryGigabytes: 64, lastSeen: ago(0), connectedAt: ago(2 * day), harnessesScanned: true, harnesses: both, runsAgents: true, ...fields });
  const machines = [
    machine('studio', 'Workstation', { hostsServer: true, workspace: '~/studio-test', agentLimit: 16, cpuPercent: 46, memoryPercent: 62 }),
    machine('buildbox', 'Buildbox', { workspace: '~/Work', cpuPercent: 0, memoryPercent: 38 }),
    machine('laptop', 'Laptop', { state: RunnerState.OFFLINE, workspace: '~/code', agentLimit: 4, lastSeen: ago(2 * hour + 12 * minute), connectedAt: undefined }),
  ];

  const repository = (id: string, name: string, letters: string, mainBranch: string, runners: string[]) => ({ id, name, letters, mainBranch, tracked: true,
    folders: runners.map((runnerId) => ({ id: `${id}-${runnerId}`, runnerId, resolvedPath: `/work/${name}` })) });
  const repositories = [
    repository('lgtm', 'lgtm-studio', 'LS', 'master', ['studio', 'buildbox']),
    repository('atlas-docs', 'atlas-docs', 'AD', 'main', ['studio']),
    repository('billing-api', 'billing-api', 'BA', 'main', ['buildbox']),
  ];

  const project = (id: string, repositoryId: string, name: string, code: string, goal: string, runnerId = 'studio') => ({ id, repositoryId, name, code, goal, runnerId,
    folderId: `${repositoryId}-${runnerId}`, leadAgentId: `${id}-lead`, branch: `feature/${id}`, mergeTarget: 'master', kind: ProjectKind.WORK, archived: false, settings: {} });
  const projects = [
    project('console', 'lgtm', 'Agent console', 'A01', 'A workspace where I steer a project through its lead and see what every team is doing.'),
    project('rules', 'lgtm', 'Standing permission rules', 'A02', 'One rule answers the same question every time.'),
    project('phone', 'lgtm', 'Phone companion', 'A03', 'Answer a question away from the desk.'),
    project('apiref', 'atlas-docs', 'API reference', 'A02', 'Every endpoint has one page.'),
    project('exports', 'billing-api', 'Invoice exports', 'A01', 'Export the invoices of a month.', 'buildbox'),
  ];

  const agent = (id: string, projectId: string, role: AgentRole, name: string, fields: object = {}) => ({ id, projectId, role, name, runnerId: 'studio', harness: 'claude',
    modelId: 'sonnet', effortId: 'high', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, state: AgentState.IDLE, threadRevision: 1n, startedAt: ago(3 * hour), lastOutputAt: ago(minute), ...fields });
  const worker = { teamId: 'console-threads', startedByAgentId: 'threads-lead', state: AgentState.WORKING, activeTurn: 1n };
  const agents = [
    ...projects.map((one) => agent(one.leadAgentId, one.id, AgentRole.PROJECT_LEAD, 'Project lead', { runnerId: one.runnerId, holdsFolder: true, startedAt: ago(4 * day) })),
    agent('threads-lead', 'console', AgentRole.TEAM_LEAD, 'Build lead', { ...worker, startedByAgentId: 'console-lead', harness: 'codex', assignmentSprintId: 'sp2' }),
    agent('threads-b1', 'console', AgentRole.BUILDER, 'Builder 1', { ...worker, assignmentSprintId: 'sp2' }),
    agent('threads-tw', 'console', AgentRole.TEST_WRITER, 'Test writer', { ...worker, harness: 'codex', assignmentSprintId: 'sp2' }),
  ];

  const sprint = (id: string, number: number, name: string, goal: string, phaseId: string, lane: SprintLane, fields: object = {}) => ({ id, projectId: 'console', number, name, goal, phaseId, lane,
    label: `LS-A01-${number}`, projectCode: 'A01', repositoryLetters: 'LS', priority: SprintPriority.NORMAL, rank: BigInt(number), createdAt: ago(5 * day), phaseEnteredAt: ago(day), taskCounts: {}, ...fields });
  const sprints = [
    sprint('sp1', 1, 'Navigation foundation', 'Move between repositories, projects, teams and agents without losing your place.', 'done', SprintLane.DONE, { epic: 'Navigation' }),
    sprint('sp2', 2, 'Thread view', 'Keep long replies readable, keep the draft, and open at the latest message.', 'build', SprintLane.IN_PROGRESS,
      { epic: 'Threads', priority: SprintPriority.HIGH, teamId: 'console-threads', taskCounts: { queued: 1, claimed: 2, review: 1 } }),
    sprint('sp7', 7, 'Phone layout pass', 'Every project tab works at 390 pixels.', 'plan', SprintLane.PLANNED, { priority: SprintPriority.LOW, taskCounts: { queued: 1 } }),
  ];
  const task = (id: string, number: number, title: string, sprintId: string, state: TaskState, fields: object = {}) => ({ id, projectId: 'console', sprintId, number, title, state,
    label: `LS-A01-${number}`, projectCode: 'A01', repositoryLetters: 'LS', kind: TaskKind.BUILD, brief: title + '.', doneWhen: 'The behaviour has a test.', complexity: WorkerComplexity.MEDIUM, ...fields });
  const tasks = [
    task('t11', 11, 'Repository tree with independent disclosure', 'sp1', TaskState.DONE),
    task('t18', 18, 'Thread opens at the latest message', 'sp2', TaskState.CLAIMED, { holderAgentId: 'threads-b1', files: ['src/thread/Thread.tsx'] }),
    task('t19', 19, 'Tests for scroll position and the Latest button', 'sp2', TaskState.CLAIMED, { holderAgentId: 'threads-tw', kind: TaskKind.TESTS, complexity: WorkerComplexity.LOW }),
    task('t21', 21, 'Group tool calls under one disclosure', 'sp2', TaskState.REVIEW, { holderAgentId: 'threads-b1' }),
    task('t22', 22, 'Large items load on request', 'sp2', TaskState.QUEUED),
    task('t28', 28, 'Git keeps a phone gutter and one pane at a time', 'sp7', TaskState.QUEUED),
  ];

  const channels = [
    { id: 'ch-console-leads', projectId: 'console', kind: ChannelKind.LEADS, name: 'leads', memberAgentIds: ['console-lead', 'threads-lead'], lastPostAt: ago(12 * minute) },
    { id: 'ch-console-threads', projectId: 'console', kind: ChannelKind.TEAM, name: 'build-threads', leadAgentId: 'threads-lead', memberAgentIds: ['threads-lead', 'threads-b1', 'threads-tw'] },
  ];
  const post = (sequence: number, channelId: string, authorAgentId: string, kind: PostKind, text: string, ms: number) => ({ id: 'p' + sequence, projectId: 'console', channelId, sequence: BigInt(sequence),
    authorAgentId, kind, text, status: PostStatus.NO_REPLY_NEEDED, sentAt: ago(ms) });
  const posts = [
    post(1, 'ch-console-leads', 'console-lead', PostKind.NOTE, 'LS-A01-7 waits for the thread view.', 50 * minute),
    post(2, 'ch-console-threads', 'threads-b1', PostKind.HANDOFF, 'The thread opens at its latest message. The scroll tests are next.', 20 * minute),
    post(3, 'ch-console-leads', 'threads-lead', PostKind.NOTE, 'The next sprint is ready for review.', 12 * minute),
  ];

  const question = (id: string, projectId: string, agentId: string, text: string, ms: number) => ({ id, projectId, agentId, runnerId: 'studio', state: RequestState.OPEN, askedAt: ago(ms),
    body: { case: 'question', value: { message: text, questions: [{ header: 'Choice', text, ownText: true, options: [{ label: 'Yes', description: 'Use the plan.' }, { label: 'No', description: 'Change the plan.' }] }] } } });
  const requests = [
    question('q-open', 'console', 'console-lead', 'Should an agent thread open beside the page of the project or in place of it?', 18 * minute),
    question('q-large', 'console', 'threads-lead', 'From what size should a tool result load only on request?', 6 * minute),
  ];

  const levels = [PermissionLevel.READ_ONLY, PermissionLevel.EDIT_WITHOUT_ASKING, PermissionLevel.AUTOMATIC_REVIEW, PermissionLevel.FULL_ACCESS];
  const model = (id: string, label: string) => ({ id, label, efforts: [{ id: 'medium', label: 'Medium' }, { id: 'high', label: 'High' }] });
  const account = (harness: string) => harness + '-work';
  const choices = ['studio', 'buildbox'].flatMap((runnerId) => ['claude', 'codex'].map((harness) => ({ id: `${runnerId}-${harness}`, runnerId, harness, signInId: account(harness),
    interactiveSupport: InteractiveSupport.AVAILABLE,
    result: { case: 'description', value: { signedIn: true, levels, models: harness === 'claude' ? [model('sonnet', 'Sonnet'), model('opus', 'Opus')] : [model('sol', 'Sol')] } } })));
  const limits = [{ key: 'five_hour', windowMinutes: 300, usedBasisPoints: 4200, observedAt: ago(minute), resetsAt: timestampFromMs(now + 2 * hour) },
    { key: 'seven_day', windowMinutes: 10_080, usedBasisPoints: 6100, observedAt: ago(minute), resetsAt: timestampFromMs(now + 3 * day) }];
  const signIns = ['claude', 'codex'].map((harness, position) => ({ id: account(harness), harness, name: 'Work', enabled: true, position, addedAt: ago(20 * day), secretChangedAt: ago(20 * day), limits,
    machines: ['studio', 'buildbox'].map((runnerId) => ({ runnerId })) }));

  const settings = { revision: 1n, firstRunDone: true, phoneOfferDismissed: true };
  return new StudioServer([ProjectService, AgentService, WorkService, RequestService, SettingsService, FileService, TerminalService, SignInService, UsageService, HomeService, AddonService, WorkflowService, ...services])
    .set(RunnerService.method.watchRunners, machines)
    .set(ProjectService.method.watchRepositories, repositories)
    .set(ProjectService.method.watchProjects, projects)
    .set(AgentService.method.watchAgents, agents)
    .set(AgentService.method.watchHarnessChoices, choices)
    .set(AgentService.method.watchThread, [{ number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT, beganAt: ago(10 * minute), content: { case: 'text', value: 'The plan is ready for you.' } }])
    .set(WorkService.method.watchTeams, [{ id: 'console-threads', projectId: 'console', name: 'Threads', leadAgentId: 'threads-lead', branch: 'feature/console-threads', sprintIds: ['sp2'], createdAt: ago(day) }])
    .set(WorkService.method.watchSprints, sprints)
    .set(WorkService.method.watchTasks, tasks)
    .set(WorkService.method.watchChannels, channels)
    .set(WorkService.method.watchPosts, posts)
    .set(WorkService.method.watchProjectStages, projects.map(({ id }) => ({ id, phaseId: 'build', phaseEnteredAt: ago(day) })))
    .set(RequestService.method.watchRequests, requests)
    .set(RequestService.method.watchPermissionSettings, [{ leadLevel: PermissionLevel.AUTOMATIC_REVIEW, workerLevel: PermissionLevel.AUTOMATIC_REVIEW, rulesAnswer: true }])
    .set(SignInService.method.watchSignIns, signIns)
    .set(SettingsService.method.watchServiceSettings, [{ settings, effectiveSiteEnabled: true, effectiveSitePort: 8787, effectivePublicAddress: 'http://127.0.0.1:8787' }])
    .answer(WorkService.method.getWorkflow, () => ({ workflow: shipped }))
    .use((router) => {
      sampleAddonServices(freshAddons).register(router, () => {});
      sampleWorkflows().register(router, () => {});
      sampleModels().register(router, () => {});
      return [...AddonService.methods, ...HomeService.methods, ...WorkflowService.methods, SettingsService.method.watchModelDefaults, SettingsService.method.setModelDefaults];
    });
}
