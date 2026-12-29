import type { RunMode } from '@lgtm/api/harness_settings';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import type { CallOptions } from '@connectrpc/connect';
import type { PermissionLevel } from '@lgtm/api/agents';
import {
  CloneFailureReason, PlanGoalState, ProjectKind, RepositorySetupState, type CreateProjectResponse, type Project as ProjectRecord, type Repository,
  type WatchRepositoriesResponse,
} from '@lgtm/api/projects';
import { store, update } from '../lib';
import type { Repo, RepoGoal, State } from '../types';
import { actionOptions, createProject, projectIntent, requestKey, type ProjectIntent } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { expireSession, type SessionScope } from './sync';

function toGoal({ id, title, state, projectId, note }: Repository['plan'][number]): RepoGoal {
  return {
    id, title, state: state === PlanGoalState.DONE ? 'done' : projectId ? 'project' : 'open',
    ...(projectId && { project: projectId }), ...(note && { note }),
  };
}

/** The set-up of a tracked repository while it clones, or after the clone failed. */
export interface RepoSetupRecord { runnerId: string; state: 'cloning' | 'failed'; failure: CloneFailureReason; startedAt: number }
/** What a repository carries when the owner tracks it by its link. */
export interface RepoTracking { tracked?: boolean; cloneLink?: string; setup?: RepoSetupRecord }

function trackingOf({ tracked, cloneLink, setup }: Repository): RepoTracking {
  const state = setup?.state === RepositorySetupState.CLONING ? 'cloning' : setup?.state === RepositorySetupState.FAILED ? 'failed' : undefined;
  return {
    ...(tracked && { tracked }), ...(cloneLink && { cloneLink }),
    ...(setup && state && { setup: { runnerId: setup.runnerId, state, failure: setup.failure, startedAt: setup.startedAt ? timestampMs(setup.startedAt) : 0 } }),
  };
}

/** The tracking fields of a display repository. */
export const repoTracking = (r: Repo): RepoTracking => r as RepoTracking;

function toRepo(repository: Repository, previous?: Repo): Repo {
  const folderRecords = repository.folders
    .map(({ id, runnerId, resolvedPath }) => ({ id, runnerId, resolvedPath }))
    .sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
  const folders = new Map<string, string>();
  for (const { runnerId, resolvedPath } of folderRecords) {
    if (!folders.has(runnerId)) folders.set(runnerId, resolvedPath);
  }
  return {
    id: repository.id,
    name: repository.name,
    prefix: repository.letters,
    main: repository.mainBranch,
    remote: repository.remote,
    remoteOmitted: repository.remoteOmitted,
    firstCommit: repository.firstCommit,
    folders: Object.fromEntries(folders),
    folderRecords,
    plan: repository.plan.map(toGoal),
    // Each record from the server can follow a setup that Studio applied, so an open page scans again.
    records: Number(previous?.records ?? 0) + 1,
    ...trackingOf(repository),
    // The agents watch names the repository agent. A change of the repository keeps it until that watch changes it.
    ...(previous?.agent && { agent: previous.agent }),
  };
}

// A reply of TrackRepository may arrive after the watch delivered a newer record of the same repository. The watch
// delivers every change in order, so a reply replaces the held repository only when the watch delivered neither that
// repository nor a snapshot after the call was sent.
let deliveries = 0;
const deliveredAt = new Map<string, number>();
const cloneWaiters = new Set<(state: State) => void>();

/** The client accepts one clone at a time. Wait for the actual result before
 * submitting the next command, even if the owner has already opened Home. */
export function waitForClone(scope: SessionScope, repository: Repository, runnerId: string): Promise<void> {
  const previous = trackingOf(repository).setup;
  return new Promise((resolve) => {
    const finish = () => {
      cloneWaiters.delete(check);
      scope.signal.removeEventListener('abort', finish);
      resolve();
    };
    const check = (state: State) => {
      const current = state.repos.find((r) => r.id === repository.id);
      if (!scope.isCurrent() || !current || current.folders[runnerId]) return finish();
      const setup = repoTracking(current).setup;
      if (setup?.runnerId === runnerId && setup.state === 'failed' &&
          (previous?.state !== 'failed' || previous.startedAt !== setup.startedAt)) finish();
    };
    scope.signal.addEventListener('abort', finish, { once: true });
    cloneWaiters.add(check);
    check(store.state);
  });
}

export function applyRepositoryChange(s: State, { change }: WatchRepositoriesResponse): void {
  const previous = (id: string) => s.repos.find((r) => r.id === id);
  deliveredAt.set(change.case === 'all' ? '*' : change.case === 'saved' ? change.value.id : change.case === 'removedId' ? change.value : '', ++deliveries);
  if (change.case === 'all') {
    s.repos = change.value.repositories.map((r) => toRepo(r, previous(r.id)));
  } else if (change.case === 'saved') {
    const repo = toRepo(change.value, previous(change.value.id));
    const index = s.repos.findIndex((r) => r.id === repo.id);
    s.repos = index === -1 ? [...s.repos, repo] : s.repos.map((r, i) => i === index ? repo : r);
  } else if (change.case === 'removedId') {
    s.repos = s.repos.filter((r) => r.id !== change.value);
  }
  for (const check of cloneWaiters) check(s);
}

// ---- the calls of the repository page ------------------------------------------------
// A call that got no answer keeps its request key, so a second click with the same request replays it.
// A definite answer or refusal drops the key.
const keys = new Map<string, string>();
async function keyedCall<T>(scope: SessionScope, retained: string, call: (options: CallOptions) => Promise<T>): Promise<T> {
  scope.signal.throwIfAborted();
  const key = keys.get(retained) ?? requestKey();
  keys.set(retained, key);
  try {
    const reply = await call(actionOptions(scope, key, scope.signal));
    keys.delete(retained);
    return reply;
  } catch (e) {
    if (!agentActionUnresolved(e)) keys.delete(retained);
    expireSession(scope, e);
    throw e;
  }
}

/** Approves the merge of a project into the repository's base branch. */
export async function approveMerge(scope: SessionScope, projectId: string, reviewedHead = ''): Promise<ProjectRecord | undefined> {
  const reply = await keyedCall(scope, 'approve:' + projectId + ':' + reviewedHead, (options) => scope.clients.projects.approveMerge({ projectId, reviewedHead }, options));
  return reply.project;
}

/** The longest note of a declined merge, in bytes. */
export const DECLINE_NOTE_BYTES = 1024;

/** Declines the merge of a project, with the owner's note when there is one. */
export async function declineMerge(scope: SessionScope, projectId: string, note: string): Promise<ProjectRecord | undefined> {
  const text = note.trim();
  const reply = await keyedCall(scope, `decline:${projectId}:${text}`,
    (options) => scope.clients.projects.declineMerge({ projectId, ...(text && { note: text }) }, options));
  return reply.project;
}

/** One commit of the base branch, as the page shows it. */
export interface BaseCommit { commit: string; subject: string; author: string; at: number }
export interface BaseBranch { commits: BaseCommit[]; branchMissing: boolean }

// The server waits at most 25 seconds for the machine. Five more seconds cover the transport.
const baseBranchTimeout = 30_000;

/** Asks the machine of the main checkout for the latest commits of the base branch. Each read is a new request. */
export async function readBaseBranch(scope: SessionScope, repositoryId: string, signal: AbortSignal): Promise<BaseBranch> {
  scope.signal.throwIfAborted();
  try {
    const reply = await scope.clients.projects.readBaseBranch({ repositoryId },
      { ...actionOptions(scope, requestKey(), signal), timeoutMs: baseBranchTimeout });
    return {
      branchMissing: reply.branchMissing,
      commits: reply.commits.map(({ commit, subject, author, committedAt }) => ({ commit, subject, author, at: committedAt ? timestampMs(committedAt) : 0 })),
    };
  } catch (e) {
    expireSession(scope, e);
    throw e;
  }
}

/** What the owner chose for the repository agent's start. */
export interface RepositoryAgentStart {
  ownerHarnessDefault?: boolean; signInId?: string; signInPreferred?: boolean;
  repositoryId: string; runnerId: string; goal: string; harness: string; modelId?: string; effortId?: string; permissionLevel: PermissionLevel; runMode?: RunMode;
}

/** The frozen request that starts a repository agent, with its key. */
export function repositoryAgentIntent(start: RepositoryAgentStart): ProjectIntent {
  return projectIntent({ ...start, kind: ProjectKind.REPOSITORY });
}

/** Sends the start of a repository agent. An obsolete reply or failure returns undefined. */
export function startRepositoryAgent(intent: ProjectIntent, attempt: { scope: SessionScope; signal: AbortSignal; isCurrent: () => boolean }): Promise<CreateProjectResponse | undefined> {
  return createProject(intent, attempt);
}

// ---- tracking a repository by its link, and setting it up ---------------------------

/** The longest link that the server takes, in bytes. */
export const LINK_BYTES = 2048;

/** Stores a repository from a reply before the repositories watch brings it, so its page opens at once. */
function keepRepository(repository: Repository, mark: number): void {
  if ((deliveredAt.get(repository.id) ?? 0) > mark || (deliveredAt.get('*') ?? 0) > mark) return;
  update((s) => {
    const previous = s.repos.find((r) => r.id === repository.id);
    const repo = toRepo(repository, previous);
    s.repos = previous ? s.repos.map((r) => r.id === repo.id ? repo : r) : [...s.repos, repo];
  });
}

/** Tracks a repository by its HTTPS or SSH link. The server returns a stored repository with an equal remote. */
export async function trackRepository(scope: SessionScope, link: string): Promise<Repository | undefined> {
  const mark = deliveries;
  const reply = await keyedCall(scope, 'track:' + link, (options) => scope.clients.projects.trackRepository({ link }, options));
  if (reply.repository && scope.isCurrent()) keepRepository(reply.repository, mark);
  return reply.repository;
}

/** Removes a repository and detaches its folders from the server. */
export async function untrackRepository(scope: SessionScope, repositoryId: string): Promise<void> {
  await keyedCall(scope, 'untrack:' + repositoryId, (options) => scope.clients.projects.untrackRepository({ repositoryId }, options));
  if (scope.isCurrent()) update((s) => { s.repos = s.repos.filter((r) => r.id !== repositoryId); });
}

/** Changes a repository's main branch. A merge into the new main branch waits for the owner. */
export async function setMainBranch(scope: SessionScope, repositoryId: string, mainBranch: string): Promise<Repository | undefined> {
  const mark = deliveries;
  const reply = await keyedCall(scope, `main-branch:${repositoryId}:${mainBranch}`,
    (options) => scope.clients.projects.updateRepository({ repositoryId, mainBranch }, options));
  if (reply.repository && scope.isCurrent()) keepRepository(reply.repository, mark);
  return reply.repository;
}

/**
 * What the owner chose for the set-up of a tracked repository. A set-up without a harness clones the repository and starts
 * no agent, as the owner decided on 2026-12-07, and the repository's agent starts later from the repository page.
 */
export interface RepositorySetUp {
  repositoryId: string; runnerId: string; harness?: string; modelId?: string; effortId?: string; permissionLevel?: PermissionLevel;
  /** The new folder's name, when it is not the repository's own name. */
  name?: string;
  /** The folder that holds the new folder, when it is not the machine's repository folder. */
  parentFolder?: string;
}

/** Clones a tracked repository on a machine, and the server starts its repository agent there when the set-up names one. */
export async function setUpRepository(scope: SessionScope, setUp: RepositorySetUp): Promise<string> {
  const retained = 'set-up:' + JSON.stringify(setUp);
  const reply = await keyedCall(scope, retained, (options) => scope.clients.projects.setUpRepository(setUp, options));
  return reply.operationId;
}
