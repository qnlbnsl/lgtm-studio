import { timestampMs } from '@bufbuild/protobuf/wkt';
import type { CallOptions } from '@connectrpc/connect';
import type { PermissionLevel } from '@lgtm/api/agents';
import {
  PlanGoalState, ProjectKind, type CreateProjectResponse, type Project as ProjectRecord, type Repository, type WatchRepositoriesResponse,
} from '@lgtm/api/projects';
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

function toRepo(repository: Repository, previous?: Repo): Repo {
  const folderRecords = repository.folders
    .map(({ id, clientId, resolvedPath }) => ({ id, clientId, resolvedPath }))
    .sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
  const folders = new Map<string, string>();
  for (const { clientId, resolvedPath } of folderRecords) {
    if (!folders.has(clientId)) folders.set(clientId, resolvedPath);
  }
  return {
    id: repository.id,
    name: repository.name,
    main: repository.mainBranch,
    remote: repository.remote,
    remoteOmitted: repository.remoteOmitted,
    firstCommit: repository.firstCommit,
    folders: Object.fromEntries(folders),
    folderRecords,
    plan: repository.plan.map(toGoal),
    // The agents watch names the repository agent. A change of the repository keeps it until that watch changes it.
    ...(previous?.agent && { agent: previous.agent }),
  };
}

export function applyRepositoryChange(s: State, { change }: WatchRepositoriesResponse): void {
  const previous = (id: string) => s.repos.find((r) => r.id === id);
  if (change.case === 'all') {
    s.repos = change.value.repositories.map((r) => toRepo(r, previous(r.id)));
  } else if (change.case === 'saved') {
    const repo = toRepo(change.value, previous(change.value.id));
    const index = s.repos.findIndex((r) => r.id === repo.id);
    s.repos = index === -1 ? [...s.repos, repo] : s.repos.map((r, i) => i === index ? repo : r);
  } else if (change.case === 'removedId') {
    s.repos = s.repos.filter((r) => r.id !== change.value);
  }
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
export async function approveMerge(scope: SessionScope, projectId: string): Promise<ProjectRecord | undefined> {
  const reply = await keyedCall(scope, 'approve:' + projectId, (options) => scope.clients.projects.approveMerge({ projectId }, options));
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
  repositoryId: string; clientId: string; goal: string; harness: string; modelId?: string; effortId?: string; permissionLevel: PermissionLevel;
}

/** The frozen request that starts a repository agent, with its key. */
export function repositoryAgentIntent(start: RepositoryAgentStart): ProjectIntent {
  return projectIntent({ ...start, kind: ProjectKind.REPOSITORY });
}

/** Sends the start of a repository agent. An obsolete reply or failure returns undefined. */
export function startRepositoryAgent(intent: ProjectIntent, attempt: { scope: SessionScope; signal: AbortSignal; isCurrent: () => boolean }): Promise<CreateProjectResponse | undefined> {
  return createProject(intent, attempt);
}
