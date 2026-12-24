// The Actions of a project or repository on the Go server (stage 2, part 9, sprint F, item s2-rest-F-W).
//
// The website lists the checkout's GitHub Actions files with ListActions, follows runs with one watch per scope, reads a step's log in parts while it
// grows, starts a run with a request key, and reads the evidence of a merge that waits for the owner.
// The failed-full-run mark and the current checks of Status are derived here from the runs and their roles.
import { useEffect, useState } from 'preact/hooks';
import { fromJson } from '@bufbuild/protobuf';
import { timestampMs, ValueSchema, type Timestamp } from '@bufbuild/protobuf/wkt';
import type { CallOptions } from '@connectrpc/connect';
import {
  ActionRole, ActionService, RunState,
  type ActionFile, type ActionRun, type GetMergeEvidenceResponse, type ReadActionLogResponse, type RunStep, type TestFailure,
} from '@lgtm/api/actions';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { expireSession, type SessionScope } from './sync';
import { t } from '../texts';
import { placeKey, type Place } from './checkouts';
import type { DispatchValues } from './action-inputs';

export type { Place };

export { ActionRole, RunState };
export type { ActionFile, ActionRun, GetMergeEvidenceResponse, ReadActionLogResponse, RunStep, TestFailure };

/** True when the connected server runs the repository's action files. */
export const actionsOffered = (): boolean => offers(ActionService.typeName);

// ---- words and tones -------------------------------------------------------------------------------
/** The tone of a state in the page's icons. */
export function tone(state: RunState): 'run' | 'pass' | 'fail' | 'skip' | 'cancel' | 'queued' {
  switch (state) {
    case RunState.RUNNING: return 'run';
    case RunState.PASSED: return 'pass';
    case RunState.FAILED: case RunState.ERRORED: return 'fail';
    case RunState.CANCELLED: return 'cancel';
    case RunState.SKIPPED: return 'skip';
    default: return 'queued';
  }
}
const STATE_WORD: Record<RunState, string> = {
  [RunState.UNSPECIFIED]: '', [RunState.QUEUED]: t('action_runs.state.queued'), [RunState.RUNNING]: t('action_runs.state.running'),
  [RunState.PASSED]: t('action_runs.state.passed'), [RunState.FAILED]: t('action_runs.state.failed'), [RunState.CANCELLED]: t('action_runs.state.cancelled'),
  [RunState.ERRORED]: t('action_runs.state.errored'), [RunState.SKIPPED]: t('action_runs.state.skipped'),
};
/** The word of a state. "Failed" is kept for a failing test result; a command that ended with an error and failed
 * no test errored. A job or a step passes no counts. */
export const stateWord = (state: RunState, tests: { failed: number } | undefined): string =>
  STATE_WORD[state === RunState.FAILED && !(tests && tests.failed > 0) ? RunState.ERRORED : state] ?? '';
/** True while a run, a job or a step has not ended. */
export const runStateWord = (run: Pick<ActionRun, 'state' | 'tests'>): string =>
  run.state === RunState.SKIPPED ? t('action_runs.state.not_run') : stateWord(run.state, run.tests);

export const open = (state: RunState): boolean => state === RunState.QUEUED || state === RunState.RUNNING || state === RunState.UNSPECIFIED;

/** The file's name without its folder and its ending, which names the action in an address. */
export const slugOf = (path: string): string => (path.split('/').pop() ?? path).replace(/\.ya?ml$/, '');
/** The name of an action file, or its file name when it has none. */
export const nameOf = (file: ActionFile): string => file.name || (file.path.split('/').pop() ?? file.path);
/** The first seven characters of a commit. */
export const shortCommit = (commit: string): string => commit.slice(0, 7);

const ms = (at: Timestamp | undefined): number | undefined => (at ? timestampMs(at) : undefined);
/** When a run was made, in milliseconds. */
export const createdMs = (run: ActionRun): number => ms(run.createdAt) ?? 0;
/** The time from a start to an end, or to now while it runs. Undefined before the start. */
export function elapsed(start: Timestamp | undefined, end: Timestamp | undefined, now: number): number | undefined {
  const from = ms(start);
  if (from === undefined) return undefined;
  return Math.max(0, (ms(end) ?? now) - from);
}
/** A time span as the page writes it: "42 s" or "3 min 2 s". */
export function span(n: number): string {
  const seconds = Math.max(1, Math.round(n / 1000));
  return seconds >= 60 ? t('action_runs.span.minutes', { minutes: Math.floor(seconds / 60), seconds: seconds % 60 }) : t('action_runs.span.seconds', { seconds });
}

// ---- what the runs say about a project -------------------------------------------------------------
/** The newest run of a role on a branch, open or ended. */
export function newestOf(runs: ActionRun[], role: ActionRole, branch: string): ActionRun | undefined {
  return runs.filter((r) => r.role === role && r.branch === branch).sort(newestFirst)[0];
}
// A cancelled run says nothing about the product, so the mark looks past it.
const finished = (r: ActionRun) => r.state === RunState.PASSED || r.state === RunState.FAILED || r.state === RunState.ERRORED;
/** True when the newest finished full run on the project's branch failed (the failed-full-run mark). */
export function fullRunFailed(runs: ActionRun[], branch: string): boolean {
  const last = runs.filter((r) => r.role === ActionRole.FULL_RUN && r.branch === branch && finished(r)).sort(newestFirst)[0];
  return last?.state === RunState.FAILED;
}
const newestFirst = (a: ActionRun, b: ActionRun) => createdMs(b) - createdMs(a) || b.id.localeCompare(a.id);

// ---- the watch of a project's runs -----------------------------------------------------------------
interface Feed { key: string; place: Place; scope: SessionScope; controller: AbortController; rows: Map<string, ActionRun>; ready: boolean; users: number }
const feeds = new Map<string, Feed>();
const listeners = new Set<() => void>();
const emit = () => { for (const listener of listeners) listener(); };

function pause(signal: AbortSignal, delay: number): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) { done(); return; }
    const finish = () => { clearTimeout(timer); signal.removeEventListener('abort', finish); done(); };
    const timer = setTimeout(finish, delay);
    signal.addEventListener('abort', finish, { once: true });
  });
}

async function follow(f: Feed): Promise<void> {
  const signal = AbortSignal.any([f.scope.signal, f.controller.signal]);
  for (let wait = 500; !signal.aborted && f.scope.isCurrent(); wait = Math.min(wait * 2, 8000)) {
    try {
      for await (const frame of f.scope.clients.actions.watchActionRuns(f.place, { signal })) {
        if (signal.aborted || feeds.get(f.key) !== f) return;
        const { change } = frame;
        // A reconnect waits for its snapshot, so a change never lands on an old list.
        if (change.case === 'all') { f.rows = new Map(change.value.runs.map((run) => [run.id, run])); f.ready = true; }
        else if (!f.ready) continue;
        else if (change.case === 'saved') f.rows.set(change.value.id, change.value);
        else if (change.case === 'removedId') f.rows.delete(change.value);
        wait = 500;
        emit();
      }
    } catch (error) {
      if (signal.aborted || expireSession(f.scope, error)) return;
    }
    if (feeds.get(f.key) !== f) return;
    f.ready = false;
    await pause(signal, wait);
  }
}
function acquire(scope: SessionScope, key: string, place: Place): void {
  let f = feeds.get(key);
  if (f && f.scope !== scope) { f.controller.abort(); feeds.delete(key); f = undefined; }
  if (!f) {
    f = { key, place, scope, controller: new AbortController(), rows: new Map(), ready: false, users: 0 };
    feeds.set(key, f);
    void follow(f);
  }
  f.users++;
}
// A page that leaves and the page that follows it release and acquire a watch in turn, so a watch stays open for a
// short while after its last reader.
function release(scope: SessionScope, key: string): void {
  const f = feeds.get(key);
  if (!f || f.scope !== scope || --f.users > 0) return;
  setTimeout(() => {
    if (feeds.get(key) !== f || f.users > 0) return;
    f.controller.abort();
    feeds.delete(key);
  }, 10_000);
}

/** The runs of a project or repository, newest first, while the calling component is mounted. */
export function useActionRuns(scope: SessionScope | null, place: Place | null): { runs: ActionRun[]; ready: boolean } {
  return useCombinedRuns(scope, place ? [place] : []);
}

/** Multiple Home widgets, and the Actions page, share one feed per checkout. */
export function useCombinedRuns(scope: SessionScope | null, places: Place[]): { runs: ActionRun[]; ready: boolean } {
  const keys = places.map(placeKey);
  const active = !!scope && actionsOffered() && keys.length > 0;
  const [, redraw] = useState(0);
  useEffect(() => {
    if (!active || !scope) return;
    const listener = () => redraw((n) => n + 1);
    listeners.add(listener);
    places.forEach(place => acquire(scope, placeKey(place), place));
    redraw((n) => n + 1);
    return () => {
      listeners.delete(listener);
      for (const key of keys) release(scope, key);
    };
  }, [scope, JSON.stringify(keys), active]);
  const runs: ActionRun[] = [];
  let ready = active;
  if (active) for (const key of keys) {
    const feed = feeds.get(key);
    if (!feed || feed.scope !== scope || !feed.ready) ready = false;
    if (feed && feed.scope === scope) runs.push(...feed.rows.values());
  }
  return { runs: runs.sort(newestFirst), ready };
}

// ---- calls -------------------------------------------------------------------------------------------
async function call<T>(scope: SessionScope, run: () => Promise<T>): Promise<T> {
  scope.signal.throwIfAborted();
  try {
    return await run();
  } catch (e) {
    expireSession(scope, e);
    throw e;
  }
}
// A change whose outcome is open keeps its request key, so a second click with the same intent replays it. A reply or
// a definite refusal drops the key, and the next click is a new request.
const keys = new Map<string, string>();
async function keyed<T>(scope: SessionScope, intent: string, run: (options: CallOptions) => Promise<T>): Promise<T> {
  const key = keys.get(intent) ?? requestKey();
  keys.set(intent, key);
  try {
    const reply = await call(scope, () => run(actionOptions(scope, key, scope.signal)));
    keys.delete(intent);
    return reply;
  } catch (e) {
    if (!agentActionUnresolved(e)) keys.delete(intent);
    throw e;
  }
}

/** The action files of the selected checkout. */
export async function listActions(scope: SessionScope, place: Place): Promise<ActionFile[]> {
  const reply = await call(scope, () => scope.clients.actions.listActions(place, { signal: scope.signal }));
  return reply.actions;
}
/** Read the complete source, including steps that the listing had to truncate. */
export async function reviewAction(scope: SessionScope, place: Place, path: string) {
  const response = await call(scope, () => scope.clients.actions.listActions({ ...place, reviewPath: path }, { signal: scope.signal }));
  const file = response.actions.find((item) => item.path === path);
  if (!file?.workflowSha256 || !response.reviewContent.length) throw new Error(t('action_runs.approval.unavailable'));
  return { file, text: new TextDecoder('utf-8', { fatal: true }).decode(response.reviewContent) };
}

export async function setActionApproval(scope: SessionScope, place: Place, file: ActionFile, approved: boolean) {
  const { path, workflowSha256 } = file;
  await keyed(scope, JSON.stringify(['approve', placeKey(place), path, workflowSha256, approved]),
    (options) => scope.clients.actions.setActionApproval({ ...place, path, workflowSha256, approved }, options));
}

/** Runs one action file of a project or repository. The run is the server's record of it. */
export async function runAction(scope: SessionScope, place: Place, file: ActionFile, values: DispatchValues = {}): Promise<ActionRun | undefined> {
  const { path, workflowSha256 } = file;
  const entries = Object.entries(values).sort(([a], [b]) => a.localeCompare(b));
  const inputs = Object.fromEntries(entries.map(([name, value]) => [name, fromJson(ValueSchema, value)]));
  const reply = await keyed(scope, JSON.stringify(['run', placeKey(place), path, workflowSha256, entries]),
    (options) => scope.clients.actions.runAction({ ...place, path, workflowSha256, inputs }, options));
  return reply.run;
}
/** Requests a stop. The run watch reports when the run has ended. */
export async function cancelActionRun(scope: SessionScope, runId: string): Promise<void> {
  await keyed(scope, JSON.stringify(['cancel', runId]),
    (options) => scope.clients.actions.cancelActionRun({ runId }, options));
}
/** Reads the log of one step from an offset. */
export const readActionLog = (scope: SessionScope, runId: string, job: number, step: number, offset: bigint): Promise<ReadActionLogResponse> =>
  call(scope, () => scope.clients.actions.readActionLog({ runId, job, step, offset }, { signal: scope.signal }));
/** The evidence of a project's merge that waits for the owner. */
export const getMergeEvidence = (scope: SessionScope, projectId: string): Promise<GetMergeEvidenceResponse> =>
  call(scope, () => scope.clients.actions.getMergeEvidence({ projectId }, { signal: scope.signal }));
