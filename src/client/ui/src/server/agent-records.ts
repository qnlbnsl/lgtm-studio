import { applyAgentPatch } from './agent-patch';
import { modelOptions } from '../model-options';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentState, type Agent, type ContextUse, type HarnessChoice } from '@lgtm/api/agents';
import type { Runner, WatchRunnersResponse } from '@lgtm/api/runners';
import { ProjectKind, type Project, type ProjectRun } from '@lgtm/api/projects';
import { WorkflowRunState, WorkflowStepState } from '@lgtm/api/workflows';
import { PERMISSION_MODES } from '../data';
import { store } from '../lib';
import { t } from '../texts';
import type { Agent as DisplayAgent, Machine, Project as DisplayProject, State } from '../types';
import { registrySignIn, verifiedAccountChoices } from './signins';
import { captureSession, followWatch, machineWatchReady, workspaceWatchReady, type SessionScope, type WatchFeed } from './sync';

export type WatchDelivery = <T>(apply: (frame: T) => boolean, frame: T) => void;

interface AgentRecords {
  scope: SessionScope;
  state: State;
  deliver?: WatchDelivery;
  projectFeed: WatchFeed;
  projectSnapshots: number;
  agentFeed: WatchFeed;
  choicesFeed: WatchFeed;
  projects: Map<string, Project>;
  agents: Map<string, Agent>;
  /** Whether an attempt of the agents watch has delivered a snapshot in this binding. */
  agentsSeen: boolean;
  choices: Map<string, HarnessChoice>;
  machines: Map<string, Runner>;
}

let binding: AgentRecords | undefined;

function currentRecords(scope = binding?.scope): AgentRecords | undefined {
  if (binding && scope === binding.scope && scope.isCurrent() && !scope.signal.aborted && binding.state === store.state) {
    return binding;
  }
}

type RecordChange<T, L> =
  | { case: 'all'; value: L }
  | { case: 'saved'; value: T }
  | { case: 'removedId'; value: string }
  | { case: undefined };

function applyRecordChange<T extends { id: string }, K extends string>(
  records: Map<string, T>, change: RecordChange<T, Record<K, readonly T[]>>, listKey: K,
): void {
  if (change.case === 'all') {
    records.clear();
    for (const record of change.value[listKey]) records.set(record.id, record);
  } else if (change.case === 'saved') {
    records.set(change.value.id, change.value);
  } else if (change.case === 'removedId') {
    records.delete(change.value);
  }
}

const displayStates: Partial<Record<AgentState, string>> = {
  [AgentState.STARTING]: 'starting',
  [AgentState.WORKING]: 'working',
  [AgentState.IDLE]: 'idle',
  [AgentState.STOPPED]: 'stopped',
  [AgentState.FAILED]: 'failed',
};

type WorkerRole = 'explorer' | 'builder' | 'test-writer' | 'reviewer' | 'team-lead';
const workerRoles: Partial<Record<AgentRole, WorkerRole>> = {
  [AgentRole.EXPLORER]: 'explorer',
  [AgentRole.BUILDER]: 'builder',
  [AgentRole.TEST_WRITER]: 'test-writer',
  [AgentRole.REVIEWER]: 'reviewer',
  [AgentRole.TEAM_LEAD]: 'team-lead',
};

export interface DisplayWorker extends DisplayAgent {
  role: WorkerRole;
  startedByAgentId: string;
  branch?: string;
  /** The worker's worktree. Absent without one, and after the runner removed it. */
  worktreePath?: string;
}

/**
 * The agents of a project below its lead, in the order of the project's display records: the project lead's
 * workers, then each team lead followed by its own workers.
 */
export function projectWorkers(s: State, project: DisplayProject): DisplayWorker[] {
  return s.agents.filter((agent): agent is DisplayWorker =>
    agent.project === project.id && agent.id !== project.lead && !!(agent as Partial<DisplayWorker>).startedByAgentId);
}

const stateWords: Record<string, string> = {
  starting: t('mission.state_word.starting'),
  working: t('mission.state_word.working'),
  idle: t('mission.state_word.idle'),
  stopping: t('mission.state_word.stopping'),
  stopped: t('mission.state_word.stopped'),
  // An agent that ended with an error errored (issue 1931, review round 2, finding 10).
  failed: t('mission.state_word.failed'),
};

export function workerStateWord(worker: Pick<DisplayAgent, 'state' | 'finished'>): string {
  if (worker.state === 'stopped' && worker.finished) return t('team_run.finished');
  return stateWords[worker.state] ?? t('server.agent_records.unknown');
}

/** The repository agent of a repository, which is the lead of the repository's own project. */
export interface RepositoryAgent extends DisplayAgent {
  role: 'repository-agent';
  /** The repository whose main checkout the agent works in. */
  repo: string;
}

/** The repository agent of a repository, when the server has one. */
export function repositoryAgentOf(s: State, repoId: string): RepositoryAgent | undefined {
  return s.agents.find((agent): agent is RepositoryAgent => agent.role === 'repository-agent' && agent.repo === repoId);
}

/** The machine and the worktree of an agent, as the agents watch last sent them. */
export interface AgentPlace { runnerId: string; branch?: string; worktreePath?: string }
export const placeOf = (agent: DisplayAgent): AgentPlace => agent as DisplayAgent & AgentPlace;

/**
 * The share of the launch target or smaller context window in use, as a whole percent capped at 100. It is null without a
 * reading, and the screens then show "—". Stage 2, part 8.
 */
export function contextPercent(use: ContextUse | undefined, target?: number): number | null {
  if (!use || use.windowTokens <= 0n) return null;
  const window = Number(use.windowTokens);
  return Math.min(100, Math.round(Number(use.usedTokens) * 100 / Math.min(window, target || window)));
}

function displayAgent(agent: Agent, role: DisplayAgent['role']): DisplayAgent {
  return {
    id: agent.id, project: agent.projectId, team: agent.teamId || null, role, name: agent.name,
    harness: agent.harness, subscription: JSON.stringify([agent.runnerId, agent.harness]),
    model: agent.modelId ?? '', effort: agent.effortId ?? null, permission: PERMISSION_MODES[agent.permissionLevel - 1] ?? '',
    // The screens read a null share as no reading, as they do in the live mode.
    state: displayStates[agent.state] ?? 'unknown', activity: '', task: null, context: contextPercent(agent.context, agent.contextTarget?.tokens) as number,
    ...(agent.context && { contextReading: { used: Number(agent.context.usedTokens), window: Number(agent.context.windowTokens) } }),
    ...(agent.contextTarget && { contextTarget: agent.contextTarget }),
    turns: 0, tokens: 0,
    workState: '', startedAt: agent.startedAt ? timestampMs(agent.startedAt) : 0,
    ...(agent.lastOutputAt && { lastOutputAt: timestampMs(agent.lastOutputAt) }),
    ...(agent.renewingSignIn && { renewingSignIn: true }),
    ...(agent.paused && { paused: true }),
    ...(agent.finished && { finished: true }),
    ...(agent.reviewTeamId && { reviewTeamId: agent.reviewTeamId }),
    ...(agent.terminalDialog !== undefined && agent.terminalDialogSince && { dialog: agent.terminalDialog, dialogSince: timestampMs(agent.terminalDialogSince) }),
    runnerId: agent.runnerId,
    ...(agent.branch && { branch: agent.branch }),
    ...(agent.worktreePath && { worktreePath: agent.worktreePath }),
  };
}

/** Where a project is whose workflow has steps and no phases: its step, or how its run ended. */
const runStage = (run: ProjectRun): string => run.state === WorkflowRunState.FINISHED ? t('workflows.run.finished')
  : run.state === WorkflowRunState.STOPPED ? t('workflows.run.stopped') : run.stepName;
/** The word of a run that no working agent shows: it ended, or its step stands still or waits for something. */
const runWord = (run: ProjectRun): DisplayProject['runWord'] => {
  if (run.state === WorkflowRunState.FINISHED) return { word: t('workflows.run.finished'), tone: 'ok' };
  if (run.state === WorkflowRunState.STOPPED) return { word: t('workflows.run.stopped'), tone: 'warn' };
  if (run.stepState === WorkflowStepState.DECISION) return { word: t('workflows.run.decision'), tone: 'warn' };
  if (run.stepState === WorkflowStepState.BLOCKED) return { word: t('workflows.run.blocked'), tone: 'warn' };
  if (run.stepState === WorkflowStepState.QUEUED) return { word: t('workflows.run.queued'), tone: null };
  return undefined;
};

/** Replaces the display records of active and archived projects and their agents together. */
export function projectAgentRecords(s: State): void {
  const records = currentRecords();
  if (!records) return;
  const repos = new Map(s.repos.map((repo) => [repo.id, repo]));
  const projects: DisplayProject[] = [];
  const agents: DisplayAgent[] = [];
  const chatAgents: NonNullable<State['chatAgents']> = new Map();
  const workersByLead = new Map<string, DisplayWorker[]>();
  for (const record of records.agents.values()) {
    if (record.chatId) {
      chatAgents.set(record.id, { ...displayAgent(record, 'chat'), chatId: record.chatId });
      continue;
    }
    const role = workerRoles[record.role];
    const startedByAgentId = record.startedByAgentId;
    if (!role || !startedByAgentId) continue;
    const worker: DisplayWorker = {
      ...displayAgent(record, role), role, startedByAgentId,
      assignmentLabel: record.assignmentLabel, assignmentSprintId: record.assignmentSprintId,
      assignmentTaskId: record.modelSelection?.requested?.taskId || undefined,
      reviewedSubjectId: record.modelSelection?.requested?.reviewedSubjectId || undefined,
      ...(record.branch && { branch: record.branch }),
      ...(record.worktreePath && { worktreePath: record.worktreePath }),
    };
    if (record.stopping && record.state !== AgentState.STOPPED && record.state !== AgentState.FAILED) worker.state = 'stopping';
    const siblings = workersByLead.get(startedByAgentId);
    if (siblings) siblings.push(worker);
    else workersByLead.set(startedByAgentId, [worker]);
  }
  const repositoryAgents = new Map<string, string>();
  for (const project of records.projects.values()) {
    const repo = repos.get(project.repositoryId);
    const lead = records.agents.get(project.leadAgentId);
    const { removedRepositoryName } = project;
    if ((!repo && !removedRepositoryName && !project.withoutRepository) || !lead || lead.chatId || lead.projectId !== project.id) continue;
    // The repository agent is the lead of the repository's own project. That project is no project of the
    // tree or of All projects: the agent shows under its repository, and its workers beside it.
    if (project.kind === ProjectKind.REPOSITORY && !removedRepositoryName) {
      // A machine's removal archives its repository project, and a set-up on another machine makes a new one. The
      // archived project's agent cannot be resumed, so the repository shows the agent of its project that is not archived.
      if (!repo || project.archived) continue;
      if (lead.role !== AgentRole.REPOSITORY_AGENT && lead.role !== AgentRole.PROJECT_LEAD) continue;
      if (repositoryAgents.has(repo.id)) continue;
      repositoryAgents.set(repo.id, lead.id);
      agents.push({ ...displayAgent(lead, 'repository-agent'), repo: repo.id });
      for (const worker of workersByLead.get(lead.id) ?? []) {
        if (worker.project === project.id) agents.push(worker);
      }
      continue;
    }
    if (lead.role !== AgentRole.PROJECT_LEAD && !(removedRepositoryName && lead.role === AgentRole.REPOSITORY_AGENT)) continue;
    const folder = repo?.folderRecords?.find((f) => f.id === project.folderId && f.runnerId === project.runnerId);
    projects.push({
      id: project.id, repo: project.repositoryId, lead: lead.id, machine: project.runnerId, name: project.name,
      ...(project.importRequestId && { importRequestId: project.importRequestId }),
      ...(project.kind === ProjectKind.IMPORT && { kind: 'import', importStatus: project.importStatus, importEndRequested: project.importEndRequested, importScopeReady: project.importScopeReady, importChoices: project.importChoices,
        importDeliverables: project.importDeliverables, importDiscovery: project.importDiscovery, importDiscoverySettled: project.importDiscoverySettled, importFinalized: project.importFinalized, localImportBase: project.localImportBase,
        importGithubRepository: project.importGithubRepository, importExtras: project.settings?.importExtras, workerMachine: project.settings?.newAgentsRunnerId }),
      goal: project.goal, branch: project.branch ?? '', stage: project.run ? runStage(project.run) : 'Define',
      ...(project.run && { byStep: true, runWord: runWord(project.run) }),
      folder: folder?.resolvedPath ?? '', prefix: project.code, phase: '', createdAt: 0,
      ...(project.archived && { archived: true }),
      ...(removedRepositoryName && { removedRepositoryName }),
      ...(project.withoutRepository && { withoutRepository: true }),
      ...(project.pause && { pause: project.pause }), ...(project.stall && { stall: project.stall }), waits: project.waits,
    });
    agents.push(displayAgent(lead, 'project-lead'));
    // A project has two levels below its lead: the project lead's workers and team leads, and each team lead's
    // workers. The project lead's own workers come first, then each team lead with its workers.
    const own = (workersByLead.get(lead.id) ?? []).filter((worker) => worker.project === project.id);
    agents.push(...own.filter((worker) => worker.role !== 'team-lead'));
    for (const teamLead of own.filter((worker) => worker.role === 'team-lead')) {
      agents.push(teamLead);
      for (const worker of workersByLead.get(teamLead.id) ?? []) {
        if (worker.project === project.id && worker.role !== 'team-lead') agents.push(worker);
      }
    }
  }
  s.projects = projects;
  s.agents = agents;
  s.chatAgents = chatAgents;
  // A repository names its agent, so the screens of the sample and of the server read it in one place.
  if (s.repos.some((repo) => repo.agent !== repositoryAgents.get(repo.id))) {
    s.repos = s.repos.map((repo) => {
      const agent = repositoryAgents.get(repo.id);
      if (repo.agent === agent) return repo;
      const { agent: _old, ...rest } = repo;
      return agent ? { ...rest, agent } : rest;
    });
  }
}

function usesSlot(agent: Agent): boolean {
  const final = agent.state === AgentState.STOPPED || agent.state === AgentState.FAILED;
  return !final || agent.holdsFolder;
}

function projectRunningAgents(s: State, records: AgentRecords): void {
  const counts = new Map<string, number>();
  for (const agent of records.agents.values()) {
    if (usesSlot(agent)) counts.set(agent.runnerId, (counts.get(agent.runnerId) ?? 0) + 1);
  }
  for (const machine of s.machines) machine.agentsRunning = counts.get(machine.id) ?? 0;
}

/** How long the bell names the agents that a restart ended and that were not resumed by the server itself. */
export const LOST_AGENTS_SHOWN_MS = 24 * 60 * 60_000;

/**
 * The agents of one project that a restart ended within the last 24 hours, and not resumed since. The server marks a
 * loss for a restart of the client, of the machine, and for an updated client that could not keep the agent. An
 * automatic resume clears the mark, so only an agent whose automatic resume was refused stays on the bell.
 */
export interface LostAgents {
  projectId: string;
  projectName: string;
  machineName: string;
  count: number;
  /** The server time of the latest loss in the project, in milliseconds. */
  lostAt: number;
  /** The repository whose own project this is. Its agents live on the repository's page. */
  repoId?: string;
}

/**
 * The bell's entries for agents lost in a restart, one for each shown project, newest loss first.
 * The server clears an agent's mark when the agent is resumed, so an entry leaves with the last mark of its project.
 */
export function lostAgents(s: State, now: number): LostAgents[] {
  const records = currentRecords();
  if (!records) return [];
  const groups = new Map<string, LostAgents>();
  for (const agent of records.agents.values()) {
    if (!agent.lostAt) continue;
    const lostAt = timestampMs(agent.lostAt);
    if (now - lostAt >= LOST_AGENTS_SHOWN_MS) continue;
    const group = groups.get(agent.projectId);
    if (group) {
      group.count++;
      group.lostAt = Math.max(group.lostAt, lostAt);
      continue;
    }
    // Only a project that the website shows can open its lead's column. The repository's own project opens the
    // repository's page, where its repository agent is.
    const project = s.projects.find((p) => p.id === agent.projectId);
    const record = records.projects.get(agent.projectId);
    const repo = !project && record?.kind === ProjectKind.REPOSITORY ? s.repos.find((r) => r.id === record.repositoryId) : undefined;
    const runnerId = project?.machine ?? (repo && record?.runnerId);
    if (!runnerId) continue;
    const machineName = s.machines.find((m) => m.id === runnerId)?.name || records.machines.get(runnerId)?.name || runnerId;
    groups.set(agent.projectId, {
      projectId: agent.projectId, projectName: project?.name ?? repo?.name ?? '', machineName, count: 1, lostAt, ...(repo && { repoId: repo.id }),
    });
  }
  return [...groups.values()].sort((a, b) => b.lostAt - a.lostAt);
}

export function applyAgentMachineChange(s: State, frame: WatchRunnersResponse): void {
  const records = currentRecords();
  if (!records) return;
  applyRecordChange(records.machines, frame.change, 'runners');
  projectRunningAgents(s, records);
}

function openAgentWatch(records: AgentRecords): void {
  const { scope, agentFeed, deliver } = records;
  void followWatch(scope, agentFeed, (signal) => scope.clients.agents.watchAgents({ changesOnly: true }, { signal }), (s, frame) => {
    if (frame.change.case === 'saved' && frame.changedFields?.length) {
      const delta = frame.change.value;
      const previous = records.agents.get(delta.id);
      if (!previous) { reopenAgentWatch(scope); return; }
      records.agents.set(delta.id, applyAgentPatch(previous, delta, frame.changedFields));
    } else applyRecordChange(records.agents, frame.change, 'agents');
    if (frame.change.case === 'all') records.agentsSeen = true;
    projectAgentRecords(s);
    projectRunningAgents(s, records);
  }, deliver);
}

export function startAgentRecords(scope: SessionScope, deliver?: WatchDelivery): () => void {
  const records: AgentRecords = {
    scope, state: store.state, ...(deliver && { deliver }),
    projectFeed: { controller: new AbortController() }, projectSnapshots: 0,
    agentFeed: { controller: new AbortController() },
    choicesFeed: { controller: new AbortController() },
    projects: new Map(), agents: new Map(), agentsSeen: false, choices: new Map(), machines: new Map(),
  };
  binding = records;
  void followWatch(scope, records.projectFeed, (signal) => scope.clients.projects.watchProjects({}, { signal }), (s, frame) => {
    if (frame.change.case === 'all') records.projectSnapshots++;
    applyRecordChange(records.projects, frame.change, 'projects');
    projectAgentRecords(s);
  }, deliver);
  openAgentWatch(records);
  void followWatch(scope, records.choicesFeed, (signal) => scope.clients.agents.watchHarnessChoices({}, { signal }), (_s, frame) => {
    applyRecordChange(records.choices, frame.change, 'choices');
  }, deliver);
  return () => {
    if (binding === records) binding = undefined;
    for (const feed of [records.projectFeed, records.agentFeed, records.choicesFeed]) feed.controller.abort();
    records.projects.clear();
    records.agents.clear();
    records.choices.clear();
    records.machines.clear();
  };
}

export function reopenAgentWatch(scope: SessionScope): void {
  const records = currentRecords(scope);
  if (!records) return;
  records.agentFeed.controller.abort();
  records.agentFeed = { controller: new AbortController() };
  openAgentWatch(records);
}

export function agentRecordsReady(scope: SessionScope): boolean {
  const records = currentRecords(scope);
  return !!(records?.projectFeed.attempt?.initialized && records.agentFeed.attempt?.initialized);
}

function joinFeedsReady(scope: SessionScope): boolean {
  // The records binding can run on its own with repositories already in its store.
  return agentRecordsReady(scope) && (captureSession() !== scope || workspaceWatchReady(scope));
}

export function projectReady(projectId: string, leadAgentId: string): boolean {
  const records = currentRecords();
  return !!records && joinFeedsReady(records.scope) &&
    records.state.projects.some((project) => project.id === projectId && project.lead === leadAgentId);
}

export function projectAwaitingJoin(projectId: string): boolean {
  const records = currentRecords();
  return !!records && (!joinFeedsReady(records.scope) ||
    (records.projects.has(projectId) && !records.state.projects.some((project) => project.id === projectId)));
}

/** The project watch can confirm an archive before the lead and project have joined in the display records. */
export function currentProjectSnapshot(scope: SessionScope, projectId: string) {
  const records = currentRecords(scope);
  const attempt = records?.projectFeed.attempt;
  if (records && attempt?.initialized) return { openedAt: attempt.openedAt, version: records.projectSnapshots, project: records.projects.get(projectId) };
}

export function currentLead(scope: SessionScope, agentId: string): { attempt: object; agent: Agent | undefined } | undefined {
  const records = currentRecords(scope);
  const attempt = records?.agentFeed.attempt;
  if (records && attempt?.initialized) return { attempt, agent: records.agents.get(agentId) };
}

/**
 * The last record of an agent that the agents watch accepted in this session, also while the watch reconnects.
 * Accepted changes and snapshots update it whether or not a screen shows the agent, and a snapshot without the
 * agent leaves it undefined. It is undefined as a whole until the first snapshot arrives.
 */
export function retainedAgent(scope: SessionScope, agentId: string): { agent: Agent | undefined } | undefined {
  const records = currentRecords(scope);
  if (records?.agentsSeen) return { agent: records.agents.get(agentId) };
}

export function currentMachine(scope: SessionScope, runnerId: string): Runner | undefined {
  if (machineWatchReady(scope)) return currentRecords(scope)?.machines.get(runnerId);
}

export function currentChoices(scope: SessionScope): readonly HarnessChoice[] | undefined {
  const records = currentRecords(scope);
  if (records?.choicesFeed.attempt?.initialized) return [...records.choices.values()];
}

/** A completed scan reports a missing program with no version. Older inventories may omit the entry. */
export function harnessMissing(machine: Machine, harness: string, described: boolean): boolean {
  const version = machine.harnesses?.[harness];
  return version === null || (machine.harnesses != null && version === undefined && !described);
}

/** One choice of a menu of the model or the effort. */
export interface ChoiceOption { id: string; label: string }

/** The model and effort menus of an agent, from the latest description of its harness on its machine. Stage 2, part 8. */
export interface AgentChoiceMenus {
  /** The server refuses SetAgentChoices for chats and governed assignments. */
  readOnly: boolean;
  /** The models that the machine offers, each with its efforts. */
  models: readonly (ChoiceOption & { efforts: readonly ChoiceOption[] })[];
  /** The model shown: the requested one while a change waits, otherwise the one in effect. Absent for the default. */
  model: ChoiceOption | undefined;
  /** The efforts of the shown model. */
  efforts: readonly ChoiceOption[];
  /** The effort shown, by the same rule as the model. Absent for the model's default. */
  effort: ChoiceOption | undefined;
  /** True while a change waits for the machine. */
  pending: boolean;
  /** The permission levels that the description offers, empty without a description (issue 272). */
  levels: readonly number[];
}

/** Use the same account evidence for the running agent's labels and its menus. */
export function agentHarnessDescription(scope: SessionScope, agentId: string, account?: string) {
  const records = currentRecords(scope);
  const agent = records?.agentsSeen ? records.agents.get(agentId) : undefined;
  if (!records || !agent) return undefined;
  const signInId = account ?? agent.signInId;
  const description = verifiedAccountChoices(scope, agent.runnerId)
    .find((entry) => entry.account === signInId && entry.harness === agent.harness)?.description;
  // Registry accounts need their own verified profile. A machine report can
  // describe a different account, even for the same harness on this runner.
  if (description || registrySignIn(scope, signInId)) return description;
  for (const choice of records.choices.values()) {
    if (choice.runnerId === agent.runnerId && choice.harness === agent.harness && choice.signInId === signInId &&
        choice.result.case === 'description' && choice.result.value.signedIn) {
      return choice.result.value;
    }
  }
}

/**
 * The menus of an agent's model and effort. They read the last records that the watches accepted, also while a watch
 * reconnects, because the server checks every choice again. Undefined until the agents watch knows the agent.
 */
export function agentChoiceMenus(scope: SessionScope, agentId: string, account?: string): AgentChoiceMenus | undefined {
  const agent = retainedAgent(scope, agentId)?.agent;
  if (!agent) return undefined;
  const switching = account !== undefined && account !== agent.signInId;
  const description = agentHarnessDescription(scope, agentId, account);
  const models = modelOptions(description?.models ?? []).map((model) => ({
    id: model.id, label: model.label || model.id,
    efforts: model.efforts.map((effort) => ({ id: effort.id, label: effort.label || effort.id })),
  }));
  const pending = agent.requestedModelId !== undefined || agent.requestedEffortId !== undefined;
  const modelId = pending ? agent.requestedModelId ?? agent.modelId : agent.modelId;
  const effortId = pending ? agent.requestedEffortId : agent.effortId;
  const offered = models.find((model) => model.id === modelId);
  const efforts = offered ? offered.efforts : modelId === undefined && !switching
    ? (description?.defaultModelEfforts ?? []).map((effort) => ({ id: effort.id, label: effort.label || effort.id })) : [];
  return {
    readOnly: !!agent.chatId || !!agent.modelSelection?.requested,
    models,
    model: offered ?? (switching || modelId === undefined ? undefined : { id: modelId, label: modelId }),
    efforts,
    effort: effortId === undefined ? undefined : efforts.find((effort) => effort.id === effortId) ?? (switching ? undefined : { id: effortId, label: effortId }),
    pending,
    levels: description?.levels ?? [],
  };
}
