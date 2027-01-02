// The Board's records from the server: the sprints and tasks of a project or of a repository, the
// workflow that names their phases, and the owner's moves, orders and added tasks. The Message
// board's records too: the channels and posts of a project, and the owner's posts, answers and
// read marks.
//
// A board opens its watches while a screen shows it, and closes them a short while after the last
// screen leaves. The records stay as the server sent them. The store holds a projection of them in
// `sprints`, `tasks`, `channels` and `posts`, so the shared helpers of the screens keep working,
// and the screens read the full record of a sprint, task, channel or post here.
import { timestampMs } from '@bufbuild/protobuf/wkt';
import type { MessageInitShape } from '@bufbuild/protobuf';
import type { CallOptions, Client } from '@connectrpc/connect';
import { useEffect } from 'preact/hooks';
import {
  ChannelKind, MoveActor, PostKind, PostStatus, SprintLane, SprintPriority, TaskEventKind, TaskKind, TaskOutcome, TaskState, WorkService,
  WorkerComplexity,
  type Channel as WireChannel, type Post as WirePost, type Sprint as WireSprint, type Task as WireTask,
  type TaskEvent as WireTaskEvent, type TaskSpecSchema, type WatchChannelsResponse, type WatchPostsResponse,
  type WatchSprintsResponse, type WatchTasksResponse, type Workflow, type WorkflowMove,
  type ProjectStage, type Statement as WireStatement, type WatchProjectStagesResponse,
  PhaseScope, type GateState, type PhaseOutput, type Team as WireTeam, type WatchTeamsResponse, type WorkflowPhase,
  FindingSeverity, LedgerFlag, ReviewRoundMode, ReviewSeriesKind, ReviewSeriesState, ReviewVerdict, StatementDecision,
  type FindingRecord, type ReviewRound as WireReviewRound, type ReviewSeries as WireReviewSeries, type StuckStatement as WireStuckStatement,
  type WatchReviewsResponse,
} from '@lgtm/api/work';
import type { ThreadItem } from '@lgtm/api/agents';
import type { StalledWork } from '@lgtm/api/projects';
import { toast } from '../actions';
import { DAY, update } from '../lib';
import type { Agent, Channel, Deliverable, Id, Post, Sprint, State, Task, TaskSize, Team } from '../types';
import { actionOptions, requestKey, withinReplayWindow } from './agent-actions';
import { retainedAgent } from './agent-records';
import { agentActionFailure, agentActionUnresolved } from './agent-copy';
import { offers } from './api';
import { captureSession, followWatch, reason, type SessionScope, type WatchFeed } from './sync';
import { t } from '../texts';
import { ModelRejectionCode } from '@lgtm/api/model_defaults';

export { ChannelKind, MoveActor, PhaseScope, PostKind, PostStatus, SprintLane, SprintPriority, TaskEventKind, TaskKind, TaskOutcome, TaskState, WorkerComplexity };
export type { ProjectStage, WireChannel, WirePost, WireSprint, WireStatement, WireTask, WireTaskEvent };
export type { GateState, PhaseOutput, WireTeam, WorkflowPhase };
export { FindingSeverity, LedgerFlag, ReviewRoundMode, ReviewSeriesKind, ReviewSeriesState, ReviewVerdict, StatementDecision };
export type { FindingRecord, WireReviewRound, WireReviewSeries, WireStuckStatement };

/** A board is the sprints of one project with its tasks, or the sprints of every project of a repository. */
export type BoardTarget = { projectId: Id; repositoryId?: undefined } | { repositoryId: Id; projectId?: undefined };

/** The lanes of the server's Board, in the order of the columns. */
export const SERVER_LANES = ['Planned', 'In progress', 'Review', 'Done'] as const;
const LANE_COLUMN: Record<number, string> = {
  [SprintLane.PLANNED]: 'Planned', [SprintLane.IN_PROGRESS]: 'In progress', [SprintLane.REVIEW]: 'Review', [SprintLane.DONE]: 'Done',
};
// The display has three priority classes. Normal is drawn as Medium.
const PRIORITY_VALUE: Record<number, string> = { [SprintPriority.HIGH]: 'High', [SprintPriority.NORMAL]: 'Medium', [SprintPriority.LOW]: 'Low' };
const TASK_STATE_VALUE: Record<number, string> = {
  [TaskState.QUEUED]: 'queue', [TaskState.CLAIMED]: 'active', [TaskState.REVIEW]: 'review',
  [TaskState.BLOCKED]: 'blocked', [TaskState.DONE]: 'done', [TaskState.DROPPED]: 'dropped',
};

/** The column of a lane, or the empty string for a lane that the server did not name. */
export const laneColumn = (lane: SprintLane): string => LANE_COLUMN[lane] ?? '';

// ---- the client of WorkService ----------------------------------------------------------
/** The session's client of WorkService. */
export const workClient = (scope: SessionScope): Client<typeof WorkService> => scope.clients.work;

// ---- the open boards ---------------------------------------------------------------------
interface Board {
  key: string;
  target: BoardTarget;
  scope: SessionScope;
  users: number;
  linger: ReturnType<typeof setTimeout> | undefined;
  feeds: WatchFeed[];
  sprints: Map<Id, WireSprint>;
  tasks: Map<Id, WireTask>;
}
interface WorkflowRecord { state: 'loading' | 'ready'; workflow?: Workflow }

const boards = new Map<string, Board>();
const workflows = new Map<Id, WorkflowRecord>();
const pending = new Set<string>();
let workScope: SessionScope | null = null;
// A board stays open this long after its last screen leaves, so a step from the board to a sprint does not reload it.
const lingerMs = 30_000;

const boardKey = (target: BoardTarget) => (target.projectId !== undefined ? 'p:' + target.projectId : 'r:' + target.repositoryId);

/** Opens the board of a project or a repository for one screen. The returned function releases it. */
export function openBoard(scope: SessionScope, target: BoardTarget): () => void {
  if (workScope !== scope) stopWorkRecords();
  workScope = scope;
  const key = boardKey(target);
  let board = boards.get(key);
  if (!board) {
    board = { key, target, scope, users: 0, linger: undefined, feeds: [], sprints: new Map(), tasks: new Map() };
    boards.set(key, board);
    follow(board);
  }
  board.users++;
  clearTimeout(board.linger);
  board.linger = undefined;
  const opened = board;
  let released = false;
  return () => {
    if (released) return;
    released = true;
    opened.users--;
    if (opened.users > 0 || boards.get(key) !== opened) return;
    opened.linger = setTimeout(() => {
      if (opened.users > 0 || boards.get(key) !== opened) return;
      closeBoard(opened);
      update(project);
    }, lingerMs);
  };
}

function closeBoard(board: Board): void {
  clearTimeout(board.linger);
  for (const feed of board.feeds) feed.controller.abort();
  boards.delete(board.key);
}

/** Keeps a board open while the screen that calls it is shown. */
export function useBoard(s: State, target: BoardTarget | null): void {
  const scope = captureSession();
  const key = target ? boardKey(target) : '';
  useEffect(() => (scope && target ? openBoard(scope, target) : undefined), [scope, key]);
}

/** Keep retry decisions visible away from the import, sharing any existing watchers. */
export function useImportBoards(s: State): void {
  const scope = workOffered() ? captureSession() : null;
  const ids = s.projects.filter(p => p.kind === 'import' && !p.archived && !p.archiving && projectStage(p.id)?.phaseId === 'import').map(p => p.id);
  useEffect(() => {
    if (!scope || !ids.length) return;
    const close = ids.map(projectId => openBoard(scope, { projectId }));
    return () => close.forEach(release => release());
  }, [scope, ids.join(' ')]);
}

/** Whether the open board of a project or a repository holds the server's first list of sprints. */
export function boardLoaded(target: BoardTarget): boolean {
  return !!boards.get(boardKey(target))?.feeds[0]?.attempt?.initialized;
}

/** Project acceptance needs both snapshots before showing a total. */
export function projectBoardLoaded(projectId: Id): boolean {
  const feeds = boards.get(boardKey({ projectId }))?.feeds ?? [];
  return feeds.length === 2 && feeds.every(feed => !!feed.attempt?.initialized);
}

/** Closes every board and forgets every record. The session's end calls it. */
export function stopWorkRecords(): void {
  for (const board of [...boards.values()]) closeBoard(board);
  for (const room of [...rooms.values()]) closeRoom(room);
  if (everyStage) closeEveryStage(everyStage);
  for (const watch of [...teamWatches.values()]) closeTeams(watch);
  for (const watch of [...reviewWatches.values()]) closeReviews(watch);
  askedStatements.clear();
  returnedMessages.clear();
  workflows.clear();
  pending.clear();
  intents.clear();
  deliveredAt.clear();
  readMarks.clear();
  workScope = null;
}

function follow(board: Board): void {
  const { scope, target } = board;
  const client = workClient(scope);
  const sprintFeed: WatchFeed = { controller: new AbortController() };
  board.feeds.push(sprintFeed);
  const scopeOf = target.projectId !== undefined
    ? { case: 'projectId' as const, value: target.projectId }
    : { case: 'repositoryId' as const, value: target.repositoryId };
  void followWatch(scope, sprintFeed, (signal) => client.watchSprints({ scope: scopeOf }, { signal }), (s, frame: WatchSprintsResponse) => {
    if (boards.get(board.key) !== board) return;
    applyChange(board.sprints, frame.change, (x) => x.sprints);
    for (const sp of board.sprints.values()) ensureWorkflow(scope, sp.projectId);
    project(s);
  });
  if (target.projectId === undefined) return;
  ensureWorkflow(scope, target.projectId);
  const taskFeed: WatchFeed = { controller: new AbortController() };
  board.feeds.push(taskFeed);
  void followWatch(scope, taskFeed, (signal) => client.watchTasks({ projectId: target.projectId }, { signal }), (s, frame: WatchTasksResponse) => {
    if (boards.get(board.key) !== board) return;
    applyChange(board.tasks, frame.change, (x) => x.tasks);
    project(s);
  });
}

type Change<L, R> = { case: 'all'; value: L } | { case: 'saved'; value: R } | { case: 'removedId'; value: string } | { case: undefined; value?: undefined };
function applyChange<L, R extends { id: string }>(into: Map<Id, R>, change: Change<L, R>, list: (all: L) => R[]): void {
  if (change.case === 'all') {
    into.clear();
    for (const record of list(change.value)) into.set(record.id, record);
  } else if (change.case === 'saved') into.set(change.value.id, change.value);
  else if (change.case === 'removedId') into.delete(change.value);
}

// The reply of an owner's action carries the record as the server stored it, and a watch may deliver a newer one
// first. A watch delivers every change in order, the action's own change too. So a reply replaces the held record
// only when no watch delivered that record, or a snapshot of its kind, after the call was sent.
let deliveries = 0;
const deliveredAt = new Map<string, number>();
const markDelivered = (key: string) => { deliveredAt.set(key, ++deliveries); };
function noteDelivery<L, R extends { id: string }>(kind: string, change: Change<L, R>): void {
  if (change.case === 'all') markDelivered(kind + '*');
  else if (change.case === 'saved') markDelivered(kind + change.value.id);
  else if (change.case === 'removedId') markDelivered(kind + change.value);
}
/** The mark of a call that is about to be sent. */
const deliveryMark = (): number => deliveries;
/** Whether a reply sent at the mark is still the newest record of its kind and identifier. */
const replyIsNewest = (kind: string, id: Id, mark: number): boolean =>
  (deliveredAt.get(kind + id) ?? 0) <= mark && (deliveredAt.get(kind + '*') ?? 0) <= mark;

// ---- the workflow of a project -----------------------------------------------------------
// A read that failed keeps no record, so the board's next frame or its next opening reads the workflow again.
function ensureWorkflow(scope: SessionScope, projectId: Id): void {
  if (!projectId || workflows.has(projectId)) return;
  workflows.set(projectId, { state: 'loading' });
  void workClient(scope).getWorkflow({ projectId }, { signal: scope.signal }).then(
    (reply) => { if (workScope === scope) workflows.set(projectId, { state: 'ready', ...(reply.workflow && { workflow: reply.workflow }) }); },
    () => { if (workScope === scope) workflows.delete(projectId); },
  ).finally(() => { if (workScope === scope) update(project); });
}

/** The effective workflow of a project, once the server sent it. */
export const workflowOf = (projectId: Id): Workflow | undefined => workflows.get(projectId)?.workflow;

/** The name of a phase in the project's workflow, or its identifier until the workflow is known. */
export function phaseName(projectId: Id, phaseId: string): string {
  return workflowOf(projectId)?.phases.find((p) => p.id === phaseId)?.name || phaseId;
}

/**
 * A move that the owner may make from a sprint's phase, with the column that it enters, whether its
 * gate is met, and the server's sentence of a gate that is not.
 */
export interface SprintMove { to: string; name: string; label: string; column: string; met: boolean; sentence: string }

/**
 * The moves out of a sprint's present phase. The owner makes any move of the workflow. A sprint's
 * own list of next moves wins when the server sends one.
 */
export function movesOf(sp: Sprint): SprintMove[] {
  const wire = wireSprint(sp.id);
  if (!wire) return [];
  const workflow = workflowOf(wire.projectId);
  const phaseOf = (id: string) => workflow?.phases.find((p) => p.id === id);
  const listed: Pick<WorkflowMove, 'toPhaseId' | 'label'>[] = wire.nextMoves.length
    ? wire.nextMoves.map((m) => ({ toPhaseId: m.toPhaseId, label: '' }))
    : (workflow?.moves ?? []).filter((m) => m.fromPhaseId === wire.phaseId);
  const gates = new Map(ownerMovesOf(wire).map((m) => [m.to, m]));
  const seen = new Set<string>();
  return listed.flatMap((m) => {
    const phase = phaseOf(m.toPhaseId);
    if (!gates.has(m.toPhaseId) || seen.has(m.toPhaseId) || m.toPhaseId === wire.phaseId) return [];
    seen.add(m.toPhaseId);
    const gate = gates.get(m.toPhaseId);
    return [{
      to: m.toPhaseId, name: phase?.name || m.toPhaseId, label: m.label, column: phase ? laneColumn(phase.lane) : '',
      met: gate?.met ?? true, sentence: gate?.sentence ?? '',
    }];
  });
}

/**
 * The move that takes a sprint into a lane of the Board: a move whose gate is met first. A lane that
 * no move leads into has none.
 */
export function laneMove(sp: Sprint, column: string): SprintMove | undefined {
  const into = movesOf(sp).filter((m) => m.column === column);
  return into.find((m) => m.met) ?? into[0];
}

// ---- the projection into the store -------------------------------------------------------
function project(s: State): void {
  const sprints = new Map<Id, WireSprint>();
  const tasks = new Map<Id, WireTask>();
  for (const board of boards.values()) {
    for (const [id, sp] of board.sprints) sprints.set(id, sp);
    for (const [id, task] of board.tasks) tasks.set(id, task);
  }
  wire.sprints = sprints;
  wire.tasks = tasks;
  const today = new Date(); today.setHours(0, 0, 0, 0);
  const day = (ms: number) => (ms - today.getTime()) / DAY;
  s.sprints = [...sprints.values()].map((sp) => toSprint(sp, day));
  s.tasks = [...tasks.values()].map(toTask);
}
const wire = { sprints: new Map<Id, WireSprint>(), tasks: new Map<Id, WireTask>(), channels: new Map<Id, WireChannel>(), posts: new Map<Id, WirePost>() };

/** The server's record of a sprint that a board shows. */
export const wireSprint = (id: Id): WireSprint | undefined => wire.sprints.get(id);
/** The server's record of a task that a board shows. */
export const wireTask = (id: Id): WireTask | undefined => wire.tasks.get(id);

function toSprint(sp: WireSprint, day: (ms: number) => number): Sprint {
  const created = sp.createdAt ? timestampMs(sp.createdAt) : Date.now();
  const entered = sp.phaseEnteredAt ? timestampMs(sp.phaseEnteredAt) : Date.now();
  const done = sp.lane === SprintLane.DONE;
  return {
    id: sp.id, project: sp.projectId, label: sp.label, name: sp.name, goal: sp.goal,
    epic: sp.epic ?? '', priority: PRIORITY_VALUE[sp.priority] ?? 'Medium',
    number: sp.number, phaseId: sp.phaseId, phase: phaseName(sp.projectId, sp.phaseId), column: laneColumn(sp.lane), rank: Number(sp.rank),
    team: sp.teamId || null, dependsOn: [...sp.dependsOnSprintIds], statements: [...sp.statements], fix: sp.fix,
    start: day(created), end: Math.max(day(created) + 0.3, day(done ? entered : Date.now())),
  };
}

const SIZE_OF: Record<number, TaskSize> = { [WorkerComplexity.LOW]: 'low', [WorkerComplexity.MEDIUM]: 'medium', [WorkerComplexity.HIGH]: 'high' };

function toTask(task: WireTask): Task {
  return {
    id: task.id, project: task.projectId, label: task.label, title: task.title, sprint: task.sprintId, team: null,
    owner: task.holderAgentId ?? null, state: TASK_STATE_VALUE[task.state] ?? 'queue', size: SIZE_OF[task.complexity] ?? 'medium',
    files: [...task.files], history: [], ...(task.planSection && { sectionName: task.planSection }),
  };
}

/** The progress of a sprint: its tasks that are done of those not dropped. */
export function sprintCounts(id: Id): { done: number; total: number } | undefined {
  const sp = wire.sprints.get(id);
  if (!sp) return undefined;
  const c = sp.taskCounts;
  const total = c ? c.queued + c.claimed + c.review + c.blocked + c.done : 0;
  return { done: c?.done ?? 0, total };
}

// ---- the owner's actions -----------------------------------------------------------------
/** Whether an action of the owner on this subject waits for the server. */
export const workBusy = (subject: string): boolean => pending.has(subject);

// A write whose outcome is open keeps its request key, so a second press with the same request replays it and
// the server applies it once. A reply or a definite refusal drops the key. A request with another body, or of
// another procedure, gets a new key.
interface WorkIntent { scope: SessionScope; key: string; print: string; firstWall: number; firstElapsed: number; body: unknown }
const intents = new Map<string, WorkIntent>();
// A call of the Board or the Message board is one write on the server. A silent transport ends here.
const workAttemptTimeout = 30_000;

const fingerprint = (value: unknown) => JSON.stringify(value, (_key, v: unknown) => typeof v === 'bigint' ? String(v) : v);

/** A write of the owner: the procedure's name and the request that it sends. */
interface Write<B> { procedure: string; body: B; replayOriginal?: boolean }

function retainedWorkIntent(subject: string, scope: SessionScope | null): WorkIntent | undefined {
  const intent = intents.get(subject);
  return intent && intent.scope === scope && withinReplayWindow(intent) ? intent : undefined;
}

async function act<T, B = undefined>(
  subject: string, call: (client: Client<typeof WorkService>, scope: SessionScope, options: CallOptions, body: B) => Promise<T>, write?: Write<B>,
): Promise<T | undefined> {
  const scope = captureSession();
  if (!scope || pending.has(subject)) return undefined;
  let intent: WorkIntent | undefined;
  if (write) {
    const print = fingerprint([write.procedure, write.body]);
    const previous = retainedWorkIntent(subject, scope);
    intent = previous && (write.replayOriginal || previous.print === print)
      ? previous : { scope, key: requestKey(), print, body: write.body, firstWall: Date.now(), firstElapsed: performance.now() };
    intents.set(subject, intent);
  }
  const options: CallOptions = intent
    ? { ...actionOptions(scope, intent.key, new AbortController().signal), timeoutMs: workAttemptTimeout }
    : { signal: scope.signal, timeoutMs: workAttemptTimeout };
  pending.add(subject);
  update(() => {});
  try {
    const reply = await call(workClient(scope), scope, options, intent?.body as B);
    if (!scope.isCurrent()) return undefined;
    if (intents.get(subject) === intent) intents.delete(subject);
    return reply;
  } catch (error) {
    const unresolved = agentActionUnresolved(error);
    if (!unresolved && intents.get(subject) === intent) intents.delete(subject);
    if (scope.isCurrent()) toast(write?.replayOriginal && unresolved ? agentActionFailure(error) : reason(error), 'error');
    return undefined;
  } finally {
    pending.delete(subject);
    update(() => {});
  }
}

/** Moves a sprint into another phase of its workflow. `overrideGate` moves past an unmet gate, after the owner confirmed it. */
export function moveSprint(sprintId: Id, toPhaseId: string, overrideGate = false): Promise<boolean> {
  return act('sprint:' + sprintId, (client, _, options, body) => client.moveSprint(body, options),
    { procedure: 'MoveSprint', body: { sprintId, toPhaseId, overrideGate } }).then((reply) => !!reply);
}

/** Puts a sprint before another card of its lane, or last when no card is named. */
export function rankSprint(sprintId: Id, beforeSprintId: Id | null): Promise<boolean> {
  return act('sprint:' + sprintId, (client, _, options, body) => client.rankSprint(body, options),
    { procedure: 'RankSprint', body: { sprintId, ...(beforeSprintId && { beforeSprintId }) } }).then((reply) => !!reply);
}

/** What the owner gives for a new task. */
export type TaskDraft = Pick<MessageInitShape<typeof TaskSpecSchema>, 'title' | 'brief' | 'kind' | 'complexity' | 'doneWhen'>;

/** Adds a task to a sprint whose lane is not done. The reply is the new task's label. */
export function addTask(sprintId: Id, task: TaskDraft): Promise<string | undefined> {
  return act('add:' + sprintId, (client, _, options, body) => client.addTask(body, options),
    { procedure: 'AddTask', body: { sprintId, task } }).then((reply) => reply?.task?.label);
}

// ---- the Message board -------------------------------------------------------------------
// A room is the Message board of one project: its channels and its posts. It opens while a screen
// shows it, and closes a short while after the last screen leaves, as a board does.
interface Room {
  projectId: Id;
  scope: SessionScope;
  users: number;
  linger: ReturnType<typeof setTimeout> | undefined;
  feeds: WatchFeed[];
  channels: Map<Id, WireChannel>;
  posts: Map<Id, WirePost>;
  /** Posts that the owner loaded with ListPosts, or that left the watch's window. A new snapshot keeps them. */
  older: Map<Id, WirePost>;
  /** The channels whose oldest post is loaded. */
  complete: Set<Id>;
}
const rooms = new Map<Id, Room>();
// The sequence that the owner's last read mark of each channel named.
const readMarks = new Map<Id, bigint>();

/** Opens the Message board of a project for one screen. The returned function releases it. */
export function openMessages(scope: SessionScope, projectId: Id): () => void {
  if (workScope !== scope) stopWorkRecords();
  workScope = scope;
  let room = rooms.get(projectId);
  if (!room) {
    room = { projectId, scope, users: 0, linger: undefined, feeds: [], channels: new Map(), posts: new Map(), older: new Map(), complete: new Set() };
    rooms.set(projectId, room);
    followRoom(room);
  }
  room.users++;
  clearTimeout(room.linger);
  room.linger = undefined;
  const opened = room;
  let released = false;
  return () => {
    if (released) return;
    released = true;
    opened.users--;
    if (opened.users > 0 || rooms.get(projectId) !== opened) return;
    opened.linger = setTimeout(() => {
      if (opened.users > 0 || rooms.get(projectId) !== opened) return;
      closeRoom(opened);
      update(projectMessages);
    }, lingerMs);
  };
}

function closeRoom(room: Room): void {
  clearTimeout(room.linger);
  for (const feed of room.feeds) feed.controller.abort();
  rooms.delete(room.projectId);
}

/** Keeps the Message board of a project open while the screen that calls it is shown. */
export function useMessages(s: State, projectId: Id | null): void {
  const scope = captureSession();
  useEffect(() => (scope && projectId ? openMessages(scope, projectId) : undefined), [scope, projectId]);
}

/** Whether the open Message board of a project holds the server's first lists of channels and posts. */
export function messagesLoaded(projectId: Id): boolean {
  const feeds = rooms.get(projectId)?.feeds ?? [];
  return feeds.length === 2 && feeds.every((feed) => !!feed.attempt?.initialized);
}

function followRoom(room: Room): void {
  const { scope, projectId } = room;
  const client = workClient(scope);
  const current = () => rooms.get(projectId) === room;
  const channelFeed: WatchFeed = { controller: new AbortController() };
  const postFeed: WatchFeed = { controller: new AbortController() };
  room.feeds.push(channelFeed, postFeed);
  void followWatch(scope, channelFeed, (signal) => client.watchChannels({ projectId }, { signal }), (s, frame: WatchChannelsResponse) => {
    if (!current()) return;
    applyChange(room.channels, frame.change, (x) => x.channels);
    projectMessages(s);
  });
  void followWatch(scope, postFeed, (signal) => client.watchPosts({ projectId }, { signal }), (s, frame: WatchPostsResponse) => {
    if (!current()) return;
    // A post that leaves the window of the newest posts still exists, so the board keeps it with the older posts.
    const leaving = frame.change.case === 'removedId' ? room.posts.get(frame.change.value) : undefined;
    if (leaving) room.older.set(leaving.id, leaving);
    noteDelivery('post:', frame.change);
    applyChange(room.posts, frame.change, (x) => x.posts);
    projectMessages(s);
  });
}

const CHANNEL_KIND: Record<number, string> = { [ChannelKind.TEAM]: 'team', [ChannelKind.DIRECT]: 'dm', [ChannelKind.LEADS]: 'leads' };
/** The words of the post kinds, by the server's kind. */
export const POST_KIND_NAME: Record<number, string> = {
  [PostKind.NOTE]: 'note', [PostKind.QUESTION]: 'question', [PostKind.REQUEST]: 'request', [PostKind.HANDOFF]: 'handoff',
  [PostKind.BLOCKED]: 'blocked', [PostKind.DONE]: 'done', [PostKind.DECISION]: 'decision', [PostKind.ANSWER]: 'answer',
};
/** The server's kind of a post, by its word. */
export const postKindOf = (word: string): PostKind => Number(Object.entries(POST_KIND_NAME).find(([, name]) => name === word)?.[0] ?? PostKind.NOTE);
/** The author of a post that neither an agent nor the owner wrote. */
export const SERVER_AUTHOR = 'service:LGTM Studio';

function projectMessages(s: State): void {
  const channels = new Map<Id, WireChannel>();
  const posts = new Map<Id, WirePost>();
  for (const room of rooms.values()) {
    for (const [id, ch] of room.channels) channels.set(id, ch);
    for (const [id, post] of room.older) posts.set(id, post);
    for (const [id, post] of room.posts) posts.set(id, post);
  }
  wire.channels = channels;
  wire.posts = posts;
  s.channels = [...channels.values()].map(toChannel);
  s.posts = [...posts.values()].map(toPost);
}

function toChannel(ch: WireChannel): Channel {
  return { id: ch.id, project: ch.projectId, kind: CHANNEL_KIND[ch.kind] ?? 'team', name: ch.name || null, members: [...ch.memberAgentIds], archived: ch.archived };
}

export function wakeRefusal(post: WirePost): string | undefined {
  const code = post.wakeOutcomes.find((outcome) => outcome.refusal !== ModelRejectionCode.UNSPECIFIED)?.refusal;
  if (code === undefined) return;
  if (code === ModelRejectionCode.ACCOUNT_BLOCKED) return t('messages.reply_word.account_unavailable');
  if (code === ModelRejectionCode.STALE_BINDING) return t('messages.reply_word.invalid_assignment');
  return t('messages.reply_word.refused');
}

function toPost(p: WirePost): Post {
  const outcome = p.status === PostStatus.ANSWERED ? 'answered' : p.status === PostStatus.CLOSED_BY_OWNER ? 'closed' : undefined;
  return {
    id: p.id, channel: p.channelId, from: p.fromOwner ? 'owner' : p.authorAgentId ?? SERVER_AUTHOR,
    kind: POST_KIND_NAME[p.kind] ?? 'note', action: p.needsReply || outcome || p.status === PostStatus.OPEN ? 'needs-reply' : p.actionRequired ? 'action' : 'fyi', text: p.text,
    wakeRefusal: wakeRefusal(p),
    ts: p.sentAt ? timestampMs(p.sentAt) : 0, to: [...p.toAgentIds, ...(p.toOwner ? ['owner'] : [])],
    replyTo: p.replyToPostId ?? null, closed: p.status === PostStatus.CLOSED_BY_OWNER, sequence: Number(p.sequence),
    ...(outcome && { outcome }), ...(p.taskId && { task: p.taskId }),
  };
}

/** The server's record of a channel that a Message board shows. */
export const wireChannel = (id: Id): WireChannel | undefined => wire.channels.get(id);
/** The server's record of a post that a Message board shows. */
export const wirePost = (id: Id): WirePost | undefined => wire.posts.get(id);

/**
 * The posts of a channel that the owner has not read. The server counts them, and they are the
 * newest posts of the channel that the owner did not write.
 */
export function unreadPosts(channelId: Id): Set<Id> {
  const count = wire.channels.get(channelId)?.ownerUnread ?? 0;
  if (!count) return new Set();
  const theirs = [...wire.posts.values()].filter((p) => p.channelId === channelId && !p.fromOwner).sort((a, b) => Number(b.sequence - a.sequence));
  return new Set(theirs.slice(0, count).map((p) => p.id));
}

/** Whether a channel has posts older than those the board holds. */
export function hasOlderPosts(projectId: Id, channelId: Id): boolean {
  const room = rooms.get(projectId);
  if (!room || room.complete.has(channelId)) return false;
  return oldestSequence(room, channelId) > 1n;
}

function oldestSequence(room: Room, channelId: Id): bigint {
  let oldest: bigint | undefined;
  for (const map of [room.posts, room.older]) {
    for (const p of map.values()) if (p.channelId === channelId && (oldest === undefined || p.sequence < oldest)) oldest = p.sequence;
  }
  return oldest ?? 0n;
}

/** Loads the next page of older posts of a channel. */
export async function loadOlderPosts(projectId: Id, channelId: Id): Promise<void> {
  const room = rooms.get(projectId);
  if (!room) return;
  const before = oldestSequence(room, channelId);
  const reply = await act('older:' + channelId, (client, _, options) => client.listPosts({ projectId, channelId, beforeSequence: before, limit: 200 }, options));
  if (!reply || rooms.get(projectId) !== room) return;
  for (const p of reply.posts) if (!room.posts.has(p.id)) room.older.set(p.id, p);
  if (!reply.hasOlderPosts) room.complete.add(channelId);
  update(projectMessages);
}

function savePost(post: WirePost, mark: number): void {
  const room = rooms.get(post.projectId);
  if (!room || !replyIsNewest('post:', post.id, mark)) return;
  room.older.delete(post.id);
  room.posts.set(post.id, post);
  update(projectMessages);
}

/** What the owner writes on the Message board. A post names its channel, or the agents of a direct channel. */
export interface PostDraft {
  projectId: Id; channelId?: Id | undefined; toAgentIds: Id[]; kind: string; text: string; needsReply: boolean; actionRequired?: boolean;
  replyToPostId?: Id | undefined; taskId?: Id | undefined;
}

function storePost(subject: string, draft: PostDraft, replayOriginal = false) {
  const { kind, ...rest } = draft;
  const scope = captureSession();
  // A watched binding names the assignment and launch the owner is addressing.
  // Keep it in the retained request body so a retry cannot wake a replacement assignment.
  const continuations = scope && (draft.needsReply || draft.actionRequired) ? draft.toAgentIds.flatMap((id) => {
    const binding = retainedAgent(scope, id)?.agent?.modelSelection?.continuationBinding;
    return binding ? [binding] : [];
  }) : [];
  const mark = deliveryMark();
  return act(subject, (client, _, options, body) => client.createPost(body, options),
    { procedure: 'CreatePost', body: { ...rest, kind: postKindOf(kind), continuations }, replayOriginal }).then((reply) => {
    if (reply?.post) savePost(reply.post, mark);
    return reply;
  });
}

/** Writes the owner's post. The subject names the composer, so its button waits for the server. */
export function createPost(subject: string, draft: PostDraft): Promise<boolean> {
  return storePost(subject, draft).then((reply) => !!reply);
}

export const nudgeQuestion = t('server.work_records.nudge_question');
const nudgeSubject = (agent: Agent) => 'nudge:' + agent.id;
export const nudgePending = (agent: Agent): boolean => workBusy(nudgeSubject(agent));

function nudgeChannel(s: State, agent: Agent): Channel | undefined {
  const channels = s.channels.filter((c) => c.project === agent.project && !c.archived && c.members.includes(agent.id));
  const team = channels.find((c) => c.kind === 'team' && wireChannel(c.id)?.leadAgentId === agent.team);
  return team ?? channels.find((c) => c.kind === 'leads');
}

export function canNudge(s: State, agent: Agent): boolean {
  const subject = nudgeSubject(agent);
  return !nudgePending(agent) && !!(retainedWorkIntent(subject, captureSession()) || nudgeChannel(s, agent));
}

/** Retries an unsettled nudge with the original channel and request key. */
export async function nudgeAgent(s: State, agent: Agent): Promise<WirePost | undefined> {
  const subject = nudgeSubject(agent);
  const channelId = nudgeChannel(s, agent)?.id;
  if (!channelId && !retainedWorkIntent(subject, captureSession())) return;
  return (await storePost(subject, {
    projectId: agent.project, channelId, toAgentIds: [agent.id], kind: 'question', text: nudgeQuestion, needsReply: true,
  }, true))?.post;
}

/** Marks a post answered, or reopens a post that the owner closed. */
export function setPostAnswered(postId: Id, answered: boolean): Promise<boolean> {
  const mark = deliveryMark();
  return act('close-post:' + postId, (client, _, options, body) => client.setPostAnswered(body, options),
    { procedure: 'SetPostAnswered', body: { postId, answered } }).then((reply) => {
    if (reply?.post) savePost(reply.post, mark);
    return !!reply;
  });
}

/** Purges the text of a post. The reply replaces the post that the page holds, also while the watch is not connected. */
export function purgePost(postId: Id): Promise<boolean> {
  const mark = deliveryMark();
  return act('purge-post:' + postId, (client, _, options, body) => client.purgePost(body, options),
    { procedure: 'PurgePost', body: { postId } }).then((reply) => {
    if (reply?.post) savePost(reply.post, mark);
    return !!reply;
  });
}

/** Sets the owner's read mark of a channel to its newest post. A mark that names no newer post is not sent. */
export function markChannelRead(channelId: Id): void {
  const scope = captureSession();
  const ch = wire.channels.get(channelId);
  if (!scope || !ch?.ownerUnread) return;
  let newest = 0n;
  for (const p of wire.posts.values()) if (p.channelId === channelId && p.sequence > newest) newest = p.sequence;
  if (!newest || (readMarks.get(channelId) ?? 0n) >= newest) return;
  readMarks.set(channelId, newest);
  void workClient(scope).markChannelRead({ channelId, sequence: newest }, actionOptions(scope, requestKey(), new AbortController().signal))
    .catch(() => {
      // A mark that did not arrive is sent again the next time the owner reads the channel.
      if (readMarks.get(channelId) === newest) readMarks.delete(channelId);
    });
}



// ---- the end result ----------------------------------------------------------------------
// The shell, the project and its owner decisions use one snapshot and one ordered stream.
// An individual screen still loads only the workflow whose phase names it displays.
function openStage(scope: SessionScope, projectId: Id): () => void {
  const close = openEveryStage(scope);
  ensureWorkflow(scope, projectId);
  return close;
}

/** Whether the server offers the Board's service. A server without it has no sprints and no end result. */
export const workOffered = (): boolean => offers(WorkService.typeName);

/** Keeps the stage of a project open while the screen that calls it is shown. A server without the service opens nothing. */
export function useStage(s: State, projectId: Id | null): void {
  const scope = workOffered() ? captureSession() : null;
  useEffect(() => (scope && projectId ? openStage(scope, projectId) : undefined), [scope, projectId]);
}

/** Whether the open stage of a project holds the server's first snapshot. */
export const stageLoaded = (_projectId: Id): boolean => !!everyStage?.feed.attempt?.initialized;

/** The phase and end result of a project, once the server sent them. */
export const projectStage = (projectId: Id): ProjectStage | undefined => everyStage?.stages.get(projectId);

// ---- the phases of every project ---------------------------------------------------------
// All projects shows the phase of each project. One watch of every project's stage is open while a list of projects
// is shown, and it closes a short while after the last list leaves, as a project's own stage does.
interface EveryStageWatch {
  users: number;
  linger: ReturnType<typeof setTimeout> | undefined;
  feed: WatchFeed;
  stages: Map<Id, ProjectStage>;
}
let everyStage: EveryStageWatch | undefined;

function openEveryStage(scope: SessionScope): () => void {
  if (workScope !== scope) stopWorkRecords();
  workScope = scope;
  let watch = everyStage;
  if (!watch) {
    const created: EveryStageWatch = { users: 0, linger: undefined, feed: { controller: new AbortController() }, stages: new Map() };
    everyStage = watch = created;
    void followWatch(scope, created.feed, (signal) => workClient(scope).watchProjectStages({}, { signal }), (s, frame: WatchProjectStagesResponse) => {
      if (everyStage !== created) return;
      noteDelivery('stage:', frame.change);
      applyChange(created.stages, frame.change, (x) => x.stages);
      // The shell follows this same feed for owner decisions. Only a project list needs
      // the additional workflow lookups for phase names.
      if (frame.change.case === 'all') { s.pendingProposals = undefined; s.deliverables = undefined; s.stages = undefined; }
      if (frame.change.case === 'removedId') { s.pendingProposals?.delete(frame.change.value); s.deliverables?.delete(frame.change.value); s.stages?.delete(frame.change.value); }
      const changed = frame.change.case === 'saved' ? [frame.change.value]
        : frame.change.case === 'all' ? frame.change.value.stages : [];
      for (const stage of changed) projectDecisions(s, stage);
    });
  }
  watch.users++;
  clearTimeout(watch.linger);
  watch.linger = undefined;
  const opened = watch;
  let released = false;
  return () => {
    if (released) return;
    released = true;
    opened.users--;
    if (opened.users > 0 || everyStage !== opened) return;
    opened.linger = setTimeout(() => {
      if (opened.users > 0 || everyStage !== opened) return;
      closeEveryStage(opened);
      update(() => {});
    }, lingerMs);
  };
}

function closeEveryStage(watch: EveryStageWatch): void {
  clearTimeout(watch.linger);
  watch.feed.controller.abort();
  if (everyStage === watch) everyStage = undefined;
}

/**
 * Keeps the stage of every project open while a list of projects is shown, and reads the workflow of each listed
 * project, which names its phases. A server without the service opens nothing.
 */
export function useEveryStage(s: State, projectIds: readonly Id[] = []): void {
  const scope = workOffered() ? captureSession() : null;
  useEffect(() => (scope ? openEveryStage(scope) : undefined), [scope]);
  const key = projectIds.join(' ');
  useEffect(() => {
    if (scope) for (const id of projectIds) ensureWorkflow(scope, id);
  }, [scope, key]);
}

/**
 * The name of the phase that a project is in, or undefined while it is not known. A project has its stage from the
 * write that created it, so a project without one has no phase of the project in its workflow.
 */
export function projectPhaseName(projectId: Id): string | undefined {
  const stage = projectStage(projectId);
  return stage ? phaseName(projectId, stage.phaseId) : undefined;
}

/** The deliverable that a statement of an import names. An amendment names the deliverable that it changes. */
export const deliverableOf = (x: WireStatement | undefined): Deliverable | undefined =>
  x?.deliverableTitle ? { number: x.deliverableNumber, title: x.deliverableTitle } : undefined;

function projectDecisions(s: State, stage: ProjectStage): void {
  const pending = s.pendingProposals ??= new Map();
  const statements = stage.endResult?.statements ?? [];
  const waiting = statements.filter(x => x.pending && !x.removed && !x.droppedByOwner);
  (s.deliverables ??= new Map()).set(stage.id, Object.fromEntries(statements.flatMap(x => { const d = deliverableOf(x); return d ? [[x.number, d]] : []; })));
  (s.stages ??= new Map()).set(stage.id, { phaseId: stage.phaseId, unagreed: !!stage.endResult?.revision && !stage.endResult.agreed });
  if (waiting.length) pending.set(stage.id, { phaseId: stage.phaseId, numbers: waiting.map(x => x.number).sort((a, b) => a - b) });
  else pending.delete(stage.id);
}

function saveStage(stage: ProjectStage | undefined, mark: number): void {
  if (!everyStage || !stage || !replyIsNewest('stage:', stage.id, mark)) return;
  everyStage.stages.set(stage.id, stage);
  update(s => projectDecisions(s, stage));
}

/** Agrees the revision the owner read, or settles its new proposals after agreement. */
export function agreeEndResult(projectId: Id, revision: number, acceptNumbers: number[], dropNumbers: number[]): Promise<boolean> {
  const mark = deliveryMark();
  return act('end-result:' + projectId, (client, _, options, body) => client.agreeEndResult(body, options),
    { procedure: 'AgreeEndResult', body: { projectId, revision, acceptNumbers, dropNumbers } }).then((reply) => {
    saveStage(reply?.stage, mark);
    return !!reply;
  });
}

/** Makes an agreed end result a draft again. */
export function reopenEndResult(projectId: Id): Promise<boolean> {
  const mark = deliveryMark();
  return act('end-result:' + projectId, (client, _, options, body) => client.reopenEndResult(body, options),
    { procedure: 'ReopenEndResult', body: { projectId } }).then((reply) => {
    saveStage(reply?.stage, mark);
    return !!reply;
  });
}

/** The name of the phase that the owner's agreement enters, from the project's workflow. */
export function agreementPhase(projectId: Id): string | undefined {
  const stage = projectStage(projectId);
  const workflow = workflowOf(projectId);
  const move = stage && workflow?.moves.find((m) => m.fromPhaseId === stage.phaseId && m.gate === 'end_result_agreed');
  return move && phaseName(projectId, move.toPhaseId);
}

/** The sprints of a project's board that deliver a statement, by their numbers. */
export function sprintsOfStatement(projectId: Id, n: number): WireSprint[] {
  return [...wire.sprints.values()].filter((sp) => sp.projectId === projectId && sp.statements.includes(n)).sort((a, b) => a.number - b.number);
}

/**
 * How far a statement is delivered, in the words of the end result: it holds when every sprint that
 * delivers it is done, it is in review or being built while one is, and it is not started otherwise.
 */
export function statementDelivery(sprints: readonly WireSprint[]): 'holds' | 'review' | 'building' | 'open' {
  if (sprints.length && sprints.every((sp) => sp.lane === SprintLane.DONE)) return 'holds';
  if (sprints.some((sp) => sp.lane === SprintLane.REVIEW)) return 'review';
  if (sprints.some((sp) => sp.lane === SprintLane.IN_PROGRESS || sp.lane === SprintLane.DONE)) return 'building';
  return 'open';
}

/** A proposed addition counts towards delivery only after the owner accepts it. */
export function statementProgress(projectId: Id) {
  const all = projectStage(projectId)?.endResult?.statements ?? [];
  const active = all.filter((x) => !x.removed && !x.exclusion && !x.pending);
  const holds = active.filter((x) => statementDelivery(sprintsOfStatement(projectId, x.number)) === 'holds').length;
  return { holds, count: active.length, pending: all.filter((x) => x.pending).length };
}

// A statement that the owner asked about waits here until the composer of its agent takes it as a reference.
const askedStatements = new Map<Id, number[]>();

/** Puts a statement into the composer of an agent as a reference. */
export function askAboutStatement(agentId: Id, n: number): void {
  update(() => {
    const list = askedStatements.get(agentId) ?? [];
    if (!list.includes(n)) askedStatements.set(agentId, [...list, n]);
  });
}

/** The statements that wait for the composer of an agent. */
export const askedStatementsOf = (agentId: Id): readonly number[] => askedStatements.get(agentId) ?? [];

/** Takes the statements that wait for the composer of an agent. */
export function takeAskedStatements(agentId: Id): number[] {
  const list = askedStatements.get(agentId) ?? [];
  askedStatements.delete(agentId);
  return list;
}

// ---- a message that goes back into a composer ---------------------------------------------------
const returnedMessages = new Map<Id, ThreadItem>();

/** Puts a message that did not reach an agent back into its composer. */
export const returnMessage = (agentId: Id, item: ThreadItem): void => update(() => { returnedMessages.set(agentId, item); });

/** The message that waits for the composer of an agent. */
export const returnedMessageOf = (agentId: Id): ThreadItem | undefined => returnedMessages.get(agentId);

/** Takes the message that waits for the composer of an agent. */
export const takeReturnedMessage = (agentId: Id): void => { returnedMessages.delete(agentId); };

// ---- the phases of a project and of its sprints ----------------------------------------------
/** The phases of a project's workflow of one scope, in the order of their numbers. Done comes last. */
export function phasesOf(projectId: Id, scope: PhaseScope): WorkflowPhase[] {
  const number = (p: WorkflowPhase) => { const n = /^(\d+)\s/.exec(p.name); return n ? Number(n[1]) : Number.MAX_SAFE_INTEGER; };
  return (workflowOf(projectId)?.phases ?? []).filter((p) => p.scope === scope).sort((a, b) => number(a) - number(b));
}

/**
 * Whether a project is in its first phase, 1 Define. A project whose stage the server has not sent
 * counts as in Define, as every project starts there.
 */
export function inDefine(projectId: Id): boolean {
  const stage = projectStage(projectId);
  if (!stage) return true;
  const first = workflowOf(projectId)?.phases.find((p) => p.scope === PhaseScope.PROJECT && p.first);
  return stage.phaseId === (first?.id ?? 'define');
}

/** A move out of the project's present phase, with whether its gate is met. The server sends no gates of a project, so the website reads the one it knows. */
export interface ProjectMove { to: string; name: string; label: string; by: MoveActor; gate: string; met: boolean }

/** The moves out of a project's present phase, from its workflow. */
export function projectMoves(projectId: Id): ProjectMove[] {
  const stage = projectStage(projectId);
  const workflow = workflowOf(projectId);
  if (!stage || !workflow) return [];
  return workflow.moves.filter((m) => m.fromPhaseId === stage.phaseId).map((m) => ({
    to: m.toPhaseId, name: phaseName(projectId, m.toPhaseId), label: m.label, by: m.by, gate: m.gate,
    met: !m.gate || (m.gate === 'end_result_agreed' && !!stage.endResult?.agreed),
  }));
}

/** A separate keyed confirmation spends only the displayed session preview. */
export function endImport(projectId: Id, confirmation = '') {
  return act('project:' + projectId, (client, _, options, body) => client.endImport(body, options),
    { procedure: 'EndImport', body: { projectId, confirmation } });
}

export function overrideImportFinding(request: { projectId: Id; manifest: string; assignmentId: string; findingId: string; reason: string }): Promise<boolean> {
  return act('project:' + request.projectId, (client, _, options, body) => client.overrideImportFinding(body, options),
    { procedure: WorkService.method.overrideImportFinding.name, body: request }).then(Boolean);
}

/** Moves a project into another of the project's phases, by a move of its workflow. */
export function moveProject(projectId: Id, toPhaseId: string): Promise<boolean> {
  const mark = deliveryMark();
  return act('project:' + projectId, (client, _, options, body) => client.moveProject(body, options),
    { procedure: 'MoveProject', body: { projectId, toPhaseId } }).then((reply) => {
    saveStage(reply?.stage, mark);
    return !!reply;
  });
}

/** A move that the owner may make from a sprint's phase. The gate is met when any move into that phase is met. */
export interface OwnerMove { to: string; name: string; met: boolean; sentence: string }

/** The phases that the owner may move a sprint into, with their gates, from the sprint's list of next moves. */
export function ownerMovesOf(sp: WireSprint): OwnerMove[] {
  const byPhase = new Map<string, OwnerMove>();
  const listed: Pick<GateState, 'toPhaseId' | 'by' | 'gate' | 'met' | 'sentence'>[] = sp.nextMoves.length ? sp.nextMoves
    : (workflowOf(sp.projectId)?.moves ?? []).filter((m) => m.fromPhaseId === sp.phaseId)
      .map((m) => ({ toPhaseId: m.toPhaseId, by: m.by, gate: m.gate, met: !m.gate, sentence: '' }));
  // The team has to supply evidence on each import move. Only the retry belongs to the owner.
  const workflow = workflowOf(sp.projectId);
  const staged = workflow?.phases.some(p => p.id === 'import') && workflow.phases.some(p => p.id === 'inventory');
  for (const m of listed) {
    if (m.toPhaseId === sp.phaseId || (staged && m.by !== MoveActor.OWNER)) continue;
    const known = byPhase.get(m.toPhaseId) ?? { to: m.toPhaseId, name: phaseName(sp.projectId, m.toPhaseId), met: false, sentence: '' };
    known.met ||= m.met;
    // With no move met, the sentence of the owner's own move wins, as the server's refusal names it.
    if (!m.met && (!known.sentence || m.by === MoveActor.OWNER)) known.sentence = m.sentence;
    byPhase.set(m.toPhaseId, known);
  }
  for (const move of byPhase.values()) if (move.met) move.sentence = '';
  return [...byPhase.values()];
}

/** The phase of a sprint's workflow that the build loop calls 7 Hand over: the phase that the move with the gate `review_closed` enters. */
function handoverPhase(projectId: Id): string {
  return workflowOf(projectId)?.moves.find((m) => m.gate === 'review_closed')?.toPhaseId ?? 'handover';
}

/**
 * The link of a sprint's hand-over: the finished page or the pull request that the move into
 * 7 Hand over carried. Such a move leaves a phase from which the workflow moves into Hand over.
 */
export function handoverLink(sp: WireSprint): string | undefined {
  const into = handoverPhase(sp.projectId);
  const from = new Set((workflowOf(sp.projectId)?.moves ?? []).filter((m) => m.toPhaseId === into).map((m) => m.fromPhaseId));
  return [...sp.outputs].reverse().find((o) => o.url && from.has(o.phaseId))?.url;
}

/** The sprints of a project that a board shows, in the order of their numbers. */
export const sprintsOfProject = (projectId: Id): WireSprint[] =>
  [...wire.sprints.values()].filter((sp) => sp.projectId === projectId).sort((a, b) => a.number - b.number);

/** The tasks of a project that a board shows. */
export const tasksOfProject = (projectId: Id): WireTask[] => [...wire.tasks.values()].filter((t) => t.projectId === projectId);

/** When a done task finished: the time of its newest event, or nothing for a task that is not done. */
export function finishedAt(task: WireTask): number | undefined {
  if (task.state !== TaskState.DONE) return undefined;
  const last = task.history.at(-1)?.at;
  return last ? timestampMs(last) : undefined;
}

// ---- the teams of a project --------------------------------------------------------------
// The teams of a project open while a screen shows them, and close a short while after the last
// screen leaves, as a board does.
interface TeamWatch {
  projectId: Id;
  users: number;
  linger: ReturnType<typeof setTimeout> | undefined;
  feed: WatchFeed;
  teams: Map<Id, WireTeam>;
}
const teamWatches = new Map<Id, TeamWatch>();

/** Opens the teams of a project for one screen. The returned function releases them. */
export function openTeams(scope: SessionScope, projectId: Id): () => void {
  if (workScope !== scope) stopWorkRecords();
  workScope = scope;
  let watch = teamWatches.get(projectId);
  if (!watch) {
    watch = { projectId, users: 0, linger: undefined, feed: { controller: new AbortController() }, teams: new Map() };
    teamWatches.set(projectId, watch);
    const opened = watch;
    void followWatch(scope, watch.feed, (signal) => workClient(scope).watchTeams({ projectId }, { signal }), (s, frame: WatchTeamsResponse) => {
      if (teamWatches.get(projectId) !== opened) return;
      applyChange(opened.teams, frame.change, (x) => x.teams);
      projectTeams(s);
    });
  }
  watch.users++;
  clearTimeout(watch.linger);
  watch.linger = undefined;
  const opened = watch;
  let released = false;
  return () => {
    if (released) return;
    released = true;
    opened.users--;
    if (opened.users > 0 || teamWatches.get(projectId) !== opened) return;
    opened.linger = setTimeout(() => {
      if (opened.users > 0 || teamWatches.get(projectId) !== opened) return;
      closeTeams(opened);
      update(projectTeams);
    }, lingerMs);
  };
}

function closeTeams(watch: TeamWatch): void {
  clearTimeout(watch.linger);
  watch.feed.controller.abort();
  teamWatches.delete(watch.projectId);
}

/** Keeps the teams of a project open while the screen that calls it is shown. A server without the service opens nothing. */
export function useTeams(s: State, projectId: Id | null): void {
  const scope = workOffered() ? captureSession() : null;
  useEffect(() => (scope && projectId ? openTeams(scope, projectId) : undefined), [scope, projectId]);
}

/** Whether the open teams of a project hold the server's first list. */
export const teamsLoaded = (projectId: Id): boolean => !!teamWatches.get(projectId)?.feed.attempt?.initialized;

/** The teams of a project, the project lead's team first, then by the time they were made. */
export function teamsOfProject(projectId: Id): WireTeam[] {
  const watch = teamWatches.get(projectId);
  if (!watch) return [];
  const made = (t: WireTeam) => (t.createdAt ? timestampMs(t.createdAt) : 0);
  return [...watch.teams.values()].sort((a, b) => Number(!!a.branch) - Number(!!b.branch) || made(a) - made(b));
}

/** A team of a project whose teams are open. */
export const wireTeam = (projectId: Id, teamId: Id): WireTeam | undefined => teamWatches.get(projectId)?.teams.get(teamId);

/**
 * Keeps the teams of every project that is not archived open, so that each screen that reads a
 * team through the store names it: the Board, a sprint's page, the End result and the tree.
 */
export function useWorkspaceTeams(s: State): void {
  const scope = workOffered() ? captureSession() : null;
  const key = s.projects.filter((p) => !p.archived).map((p) => p.id).sort().join('\n');
  useEffect(() => {
    if (!scope || !key) return undefined;
    const releases = key.split('\n').map((id) => openTeams(scope, id));
    return () => { for (const release of releases) release(); };
  }, [scope, key]);
}

/**
 * The store's teams from the open team watches. A deleted team is left out, as its sprints went
 * back to the project lead's team. The project lead's team has no branch of its own.
 */
function projectTeams(s: State): void {
  const teams: Team[] = [];
  for (const watch of teamWatches.values()) {
    for (const team of teamsOfProject(watch.projectId)) {
      if (team.deleted) continue;
      teams.push({ id: team.id, project: team.projectId, stage: '', area: null, branch: team.branch ?? '', name: team.name, lead: team.leadAgentId, sprintIds: team.sprintIds,
        finished: team.finished, ...(team.pause && { pause: team.pause }) });
    }
  }
  s.teams = teams;
}

// ---- the pause and the stalled work of a project ------------------------------------------
/** Stops every agent of a project, or starts again those that its pause stopped. */
export function pauseProject(projectId: Id): Promise<boolean> {
  return act('pause:' + projectId, (_, scope, options, body) => scope.clients.projects.pauseProject(body, options),
    { procedure: 'PauseProject', body: { projectId } }).then((reply) => !!reply);
}
export function resumeProject(projectId: Id): Promise<boolean> {
  return act('pause:' + projectId, (_, scope, options, body) => scope.clients.projects.resumeProject(body, options),
    { procedure: 'ResumeProject', body: { projectId } }).then((reply) => !!reply);
}

/** A later notice can name the same work again, so the call belongs to the notice and the work together. */
export const stalledSubject = (stallId: string, workId: string): string => `stalled:${stallId}:${workId}`;

/** Carries out the action of one piece of stalled work, as the person saw it. A start that waits for a place says why. */
export async function actOnStalledWork(projectId: Id, stallId: string, work: Pick<StalledWork, 'id' | 'action' | 'revision'>): Promise<void> {
  const reply = await act(stalledSubject(stallId, work.id), (_, scope, options, body) => scope.clients.projects.actOnStalledWork(body, options),
    { procedure: 'ActOnStalledWork', body: { projectId, stallId, workId: work.id, action: work.action, revision: work.revision } });
  if (reply?.waitsBecause) toast(reply.waitsBecause);
}

/** Deletes a team whose agents ended and none of whose tasks is queued or claimed. */
export function deleteTeam(teamId: Id): Promise<boolean> {
  return act('team:' + teamId, (client, _, options, body) => client.deleteTeam(body, options),
    { procedure: 'DeleteTeam', body: { teamId } }).then((reply) => !!reply);
}

// ---- the reviews of a project ------------------------------------------------------------
// A project's review series open while a screen or the bell shows them, and close a short while
// after the last one leaves, as a board does. The bell keeps the series of every open project.
interface ReviewWatch {
  projectId: Id;
  users: number;
  linger: ReturnType<typeof setTimeout> | undefined;
  feed: WatchFeed;
  series: Map<Id, WireReviewSeries>;
}
const reviewWatches = new Map<Id, ReviewWatch>();

/** Opens the review series of a project for one screen. The returned function releases them. */
export function openReviews(scope: SessionScope, projectId: Id): () => void {
  if (workScope !== scope) stopWorkRecords();
  workScope = scope;
  let watch = reviewWatches.get(projectId);
  if (!watch) {
    watch = { projectId, users: 0, linger: undefined, feed: { controller: new AbortController() }, series: new Map() };
    reviewWatches.set(projectId, watch);
    const opened = watch;
    void followWatch(scope, watch.feed, (signal) => workClient(scope).watchReviews({ projectId }, { signal }), (_, frame: WatchReviewsResponse) => {
      if (reviewWatches.get(projectId) !== opened) return;
      noteDelivery('series:', frame.change);
      applyChange(opened.series, frame.change, (x) => x.series);
    });
  }
  watch.users++;
  clearTimeout(watch.linger);
  watch.linger = undefined;
  const opened = watch;
  let released = false;
  return () => {
    if (released) return;
    released = true;
    opened.users--;
    if (opened.users > 0 || reviewWatches.get(projectId) !== opened) return;
    opened.linger = setTimeout(() => {
      if (opened.users > 0 || reviewWatches.get(projectId) !== opened) return;
      closeReviews(opened);
      update(() => {});
    }, lingerMs);
  };
}

function closeReviews(watch: ReviewWatch): void {
  clearTimeout(watch.linger);
  watch.feed.controller.abort();
  reviewWatches.delete(watch.projectId);
}

/** Keeps the review series of a project open while the screen that calls it is shown. A server without the service opens nothing. */
export function useReviews(s: State, projectId: Id | null): void {
  const scope = workOffered() ? captureSession() : null;
  useEffect(() => (scope && projectId ? openReviews(scope, projectId) : undefined), [scope, projectId]);
}

/**
 * Keeps the review series of every project that is not archived open, for the bell. A project
 * whose review waits for the owner also keeps its sprints open, so the bell names the sprint.
 */
export function useReviewBell(s: State): void {
  const scope = workOffered() ? captureSession() : null;
  const ids = s.projects.filter((p) => !p.archived).map((p) => p.id).sort();
  const key = ids.join('\n');
  useEffect(() => {
    if (!scope || !key) return undefined;
    const releases = key.split('\n').map((id) => openReviews(scope, id));
    return () => { for (const release of releases) release(); };
  }, [scope, key]);
  const waiting = ids.filter((id) => reviewsWaiting(id).length > 0).join('\n');
  useEffect(() => {
    if (!scope || !waiting) return undefined;
    const releases = waiting.split('\n').map((projectId) => openBoard(scope, { projectId }));
    return () => { for (const release of releases) release(); };
  }, [scope, waiting]);
}

/** Whether the open review series of a project hold the server's first list. */
export const reviewsLoaded = (projectId: Id): boolean => !!reviewWatches.get(projectId)?.feed.attempt?.initialized;

const sprintNumber = (sprintId: Id) => wire.sprints.get(sprintId)?.number ?? Number.MAX_SAFE_INTEGER;

/** The review series of a project, in the order of their sprints, the plan review before the product review. */
export function reviewsOfProject(projectId: Id): WireReviewSeries[] {
  const watch = reviewWatches.get(projectId);
  if (!watch) return [];
  return [...watch.series.values()].sort((a, b) => sprintNumber(a.sprintId) - sprintNumber(b.sprintId) || a.sprintId.localeCompare(b.sprintId) || a.kind - b.kind);
}

/** The points of a finding's settled severity, as the build loop counts them. */
export const SEVERITY_POINTS: Record<number, number> = { [FindingSeverity.MINOR]: 1, [FindingSeverity.MAJOR]: 3, [FindingSeverity.BLOCKER]: 9 };

/** The points that a finding counts: none for a finding that repeats another. */
export const findingPoints = (f: FindingRecord): number => (f.repeatsFindingId ? 0 : SEVERITY_POINTS[f.settled] ?? 0);

/** Whether the owner has decided a stuck statement. */
export const decided = (x: WireStuckStatement): boolean => x.decision !== undefined && x.decision !== StatementDecision.UNSPECIFIED;

/** The stuck statements of a series that wait for the owner's decision. */
export const stuckWaiting = (series: WireReviewSeries): WireStuckStatement[] => series.stuck.filter((x) => !decided(x));

/**
 * The round that waits for the owner's approval, or nothing. It is an open round that the owner
 * has not approved, and otherwise the round after the last one.
 */
export function roundWaiting(series: WireReviewSeries): number | undefined {
  if (series.state !== ReviewSeriesState.WAITING_FOR_APPROVAL) return undefined;
  const last = series.rounds.at(-1);
  if (last && !last.closedAt && !last.approvedByOwner) return last.number;
  return (last?.number ?? 0) + 1;
}

/** The series of a project that wait for the owner: a stuck statement to decide, or a round to approve. */
export const reviewsWaiting = (projectId: Id): WireReviewSeries[] =>
  reviewsOfProject(projectId).filter((x) => stuckWaiting(x).length > 0 || roundWaiting(x) !== undefined);

/** The points and share of a statement in one round of a series. */
export function scoreOf(series: WireReviewSeries, statement: string, round: number): { points: number; share: number; stuck: boolean } | undefined {
  const score = series.rounds.find((r) => r.number === round)?.scores.find((x) => x.statement === statement);
  return score && { points: score.points, share: score.sharePercent, stuck: score.stuck };
}

/** The review tasks of one round of a series, in the order of their numbers. */
export const reviewTasksOf = (series: WireReviewSeries, round: number): WireTask[] =>
  [...wire.tasks.values()].filter((t) => t.seriesId === series.id && t.round === round).sort((a, b) => a.number - b.number);

/** The verdicts of the reviews that the server added for individual tasks. */
export function taskReviewVerdicts(tasks: readonly WireTask[]): WireTask[] {
  return tasks.filter((t) => t.kind === TaskKind.REVIEW && t.subjectTaskId && t.seriesId === undefined && t.round === undefined &&
    (t.verdict === ReviewVerdict.PASS || t.verdict === ReviewVerdict.CHANGES));
}

/** The test run that let the build task of a review task complete (testing runner, rule 58), or undefined. */
export const testRunOfReview = (review: WireTask): string | undefined =>
  review.subjectTaskId ? wire.tasks.get(review.subjectTaskId)?.testRunId : undefined;

function saveSeries(series: WireReviewSeries | undefined, mark: number): void {
  const watch = series && reviewWatches.get(series.projectId);
  if (watch && series && replyIsNewest('series:', series.id, mark)) watch.series.set(series.id, series);
}

/** Keeps, changes or drops a stuck statement. A change carries the statement's new text. */
export function decideStatement(seriesId: Id, statement: string, decision: StatementDecision, note: string, text?: string): Promise<boolean> {
  const mark = deliveryMark();
  return act('stuck:' + seriesId + ':' + statement, (client, _, options, body) => client.decideStatement(body, options),
    { procedure: 'DecideStatement', body: { seriesId, statement, decision, note, ...(text !== undefined && { text }) } }).then((reply) => {
    saveSeries(reply?.series, mark);
    return !!reply;
  });
}

/** Approves the round that waits, or tells the lead to stop reviewing and go on, which ends the series as accepted. */
export function approveReviewRound(seriesId: Id, round: number, approve: boolean, note: string): Promise<boolean> {
  const mark = deliveryMark();
  return act('approve:' + seriesId, (client, _, options, body) => client.approveReviewRound(body, options),
    { procedure: 'ApproveReviewRound', body: { seriesId, round, approve, note } }).then((reply) => {
    saveSeries(reply?.series, mark);
    return !!reply;
  });
}
