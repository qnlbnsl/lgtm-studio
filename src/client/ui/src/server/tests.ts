// The testing runner on the website (stage 2, part 11, item s2-tests-web).
//
// A machine with the role "Tests" runs the tests of the server's runs
// and reports its processor type, its tools and whether a cap of memory holds there. The website reads the runs of a
// project through one watch for each project that a screen shows, and the bell's entries through one watch for the
// session. The approved test definition, its proposals and the budgets are read on the repository's Tests view.
import { useEffect, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import type { CallOptions } from '@connectrpc/connect';
import { PreviewService } from '@lgtm/api/preview';
import type { Runner } from '@lgtm/api/runners';
import {
  TestDefinitionSource, TestLegState, TestNeedKind, TestPartState, TestResultOutcome, TestRunState, TestScope, TestService,
  type GetTestRunResponse, type GetTestSettingsResponse, type ListTestResultsResponse, type TestBellEntry, type TestBudget, type TestLeg, type TestNeed,
  type TestBellEntryList, type TestResult, type TestRun, type TestRunList, type TestTrendPoint,
} from '@lgtm/api/tests';
import type { Machine } from '../types';
import { update } from '../lib';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { captureSession, expireSession, type SessionScope } from './sync';
import { t } from '../texts';

export { TestDefinitionSource, TestLegState, TestNeedKind, TestPartState, TestResultOutcome, TestRunState, TestScope };
export type { GetTestRunResponse, GetTestSettingsResponse, ListTestResultsResponse, TestBellEntry, TestBudget, TestLeg, TestNeed, TestResult, TestRun, TestTrendPoint };

/** True when the connected server runs tests on machines with the role "Tests". */
export const testsOffered = (): boolean => offers(TestService.typeName);

// ---- the roles of a machine ----------------------------------------------------------------------
/** A test tool that a runner found, with its version when it reported one. */
export interface TestTool { name: string; version: string | null }
/** What the server says of a machine's roles, and of a runner's facts (rules 2, 7, 8 and 66). */
export interface MachineRoles {
  runsAgents: boolean; runsTests: boolean; runsPreviews: boolean;
  /** The owner's number of test slots. Zero means the number of processors. */
  testSlots: number;
  arch: string | null; tools: TestTool[];
  /** Whether a cap of memory holds on the runner. Null until the runner reported it. */
  memoryCap: boolean | null;
}
/** The roles of a runner record, kept on its machine under `roles`. */
export const rolesOf = (c: Runner): MachineRoles => ({
  runsAgents: c.runsAgents, runsTests: c.runsTests, runsPreviews: c.runsPreviews, testSlots: c.testSlots, arch: c.arch ?? null,
  tools: c.testTools.map((x) => ({ name: x.harness, version: x.version ?? null })), memoryCap: c.testMemoryCap ?? null,
});
export const rolesOffered = (): boolean => testsOffered() || offers(PreviewService.typeName);
export function machineRoles(m: Machine): MachineRoles | undefined {
  if (!rolesOffered()) return undefined;
  return (m as Machine & { roles?: MachineRoles }).roles;
}
/** True unless the server says that the machine does not run agents (rule 5). */
export const runsAgents = (m: Machine): boolean => machineRoles(m)?.runsAgents ?? true;
/** The test slots that a runner uses: the owner's number, or the number of processors. */
export const slotsOf = (m: Machine, roles: MachineRoles): number => roles.testSlots || m.cores || 1;

// ---- words ---------------------------------------------------------------------------------------
/** The name of an operating system of a leg. */
export const osWord = (os: string): string => os === 'macos' ? 'macOS' : os === 'linux' ? t('server.tests.os_word.linux') : os;

const RUN_WORD: Record<number, string> = {
  [TestRunState.QUEUED]: t('tests.state.waiting_for_a_machine'), [TestRunState.RUNNING]: t('tests.state.running'),
  [TestRunState.PASSED]: t('tests.state.passed'), [TestRunState.FAILED]: t('tests.state.failed'),
  [TestRunState.OVER_BUDGET]: t('tests.state.over_budget'), [TestRunState.NO_MACHINE_FITS]: t('tests.state.no_machine_fits'),
  [TestRunState.STOPPED]: t('tests.state.stopped'), [TestRunState.ERRORED]: t('tests.state.errored'),
};
export const runWord = (state: TestRunState): string => RUN_WORD[state] ?? '';
const LEG_WORD: Record<number, string> = {
  [TestLegState.WAITING]: t('tests.state.waiting_for_a_machine'), [TestLegState.LISTING]: t('tests.state.listing'),
  [TestLegState.RUNNING]: t('tests.state.running'), [TestLegState.PASSED]: t('tests.state.passed'),
  [TestLegState.FAILED]: t('tests.state.failed'), [TestLegState.OVER_BUDGET]: t('tests.state.over_budget'),
  [TestLegState.NO_MACHINE_FITS]: t('tests.state.no_machine_fits'), [TestLegState.NOT_AFFECTED]: t('tests.state.not_affected'),
  [TestLegState.STOPPED]: t('tests.state.stopped'), [TestLegState.ERRORED]: t('tests.state.errored'),
};
export const legWord = (state: TestLegState): string => LEG_WORD[state] ?? '';
const PART_WORD: Record<number, string> = {
  [TestPartState.QUEUED]: t('tests.state.waiting_for_a_machine'), [TestPartState.PREPARING]: t('tests.state.preparing'),
  [TestPartState.RUNNING]: t('tests.state.running'), [TestPartState.FINISHED]: t('tests.state.finished'),
  [TestPartState.MOVED]: t('tests.state.moved'), [TestPartState.ERRORED]: t('tests.state.errored'),
};
export const partWord = (state: TestPartState): string => PART_WORD[state] ?? '';
const OUTCOME_WORD: Record<number, string> = {
  [TestResultOutcome.PASSED]: t('tests.state.passed'), [TestResultOutcome.FAILED]: t('tests.state.failed'),
  [TestResultOutcome.SKIPPED]: t('tests.outcome.skipped'), [TestResultOutcome.STOPPED_AT_LIMIT]: t('tests.outcome.stopped_at_the_limit'),
  [TestResultOutcome.MISSING]: t('tests.outcome.missing'), [TestResultOutcome.FAILS_BESIDE_OTHERS]: t('tests.outcome.fails_beside_other_tests'),
  [TestResultOutcome.MEMORY_CAP]: t('tests.outcome.ended_at_the_memory_cap'),
};
export const outcomeWord = (outcome: TestResultOutcome): string => OUTCOME_WORD[outcome] ?? '';
/** The words of one unmet need of a leg that no machine fits (rule 38). */
export function needWord(need: TestNeed): string {
  switch (need.kind) {
    case TestNeedKind.OS: return osWord(need.value);
    case TestNeedKind.MEMORY: return t('tests.need.memory', { value: need.value });
    case TestNeedKind.PROCESSORS: return t('tests.need.processors', { value: need.value });
    case TestNeedKind.ONLINE: return t('tests.need.online');
    default: return need.value;
  }
}
/** A run that has not ended yet. */
export const runOpen = (run: TestRun): boolean => run.state === TestRunState.QUEUED || run.state === TestRunState.RUNNING;
/** The tone of a run's or a leg's state, as the classes of the Actions view name it. */
export function tone(state: TestRunState | TestLegState, leg = false): 'run' | 'pass' | 'fail' | 'skip' | 'exp' {
  if (leg) {
    if (state === TestLegState.WAITING || state === TestLegState.LISTING || state === TestLegState.RUNNING) return 'run';
    if (state === TestLegState.PASSED || state === TestLegState.NOT_AFFECTED) return 'pass';
    if (state === TestLegState.STOPPED) return 'skip';
    if (state === TestLegState.OVER_BUDGET) return 'exp';
    return 'fail';
  }
  if (state === TestRunState.QUEUED || state === TestRunState.RUNNING) return 'run';
  if (state === TestRunState.PASSED) return 'pass';
  if (state === TestRunState.STOPPED) return 'skip';
  if (state === TestRunState.OVER_BUDGET) return 'exp';
  return 'fail';
}
/** A duration in milliseconds, as seconds with one decimal below a minute, and as minutes and seconds above. */
export function duration(ms: number | bigint): string {
  const n = Number(ms);
  if (n < 60_000) return t('tests.duration.seconds', { seconds: (Math.round(n / 100) / 10).toLocaleString('en-US') });
  const seconds = Math.round(n / 1000);
  return t('tests.duration.minutes', { minutes: Math.floor(seconds / 60), seconds: seconds % 60 });
}

// ---- the watches ---------------------------------------------------------------------------------
interface Feed<Row> {
  key: string; scope: SessionScope; controller: AbortController; rows: Map<string, Row>; ready: boolean; users: number;
}
type Frame<Row> = { change: { case: 'all'; value: Row[] } | { case: 'saved'; value: Row } | { case: 'removedId'; value: string } | { case: undefined } };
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

/** One kind of watch: its feeds by key, how a frame names its rows, and how a row names itself. */
export function feeds<Row>(open: (scope: SessionScope, key: string, signal: AbortSignal) => AsyncIterable<Frame<Row>>, idOf: (row: Row) => string, changed?: () => void, offered = testsOffered) {
  const all = new Map<string, Feed<Row>>();
  async function follow(f: Feed<Row>): Promise<void> {
    const signal = AbortSignal.any([f.scope.signal, f.controller.signal]);
    for (let wait = 500; !signal.aborted && f.scope.isCurrent(); wait = Math.min(wait * 2, 8000)) {
      try {
        for await (const frame of open(f.scope, f.key, signal)) {
          if (signal.aborted || all.get(f.key) !== f) return;
          const { change } = frame;
          // A reconnect waits for its snapshot, so a change never lands on an old list.
          if (change.case === 'all') { f.rows = new Map(change.value.map((row) => [idOf(row), row])); f.ready = true; }
          else if (!f.ready) continue;
          else if (change.case === 'saved') f.rows.set(idOf(change.value), change.value);
          else if (change.case === 'removedId') f.rows.delete(change.value);
          wait = 500;
          emit();
          changed?.();
        }
      } catch (error) {
        if (signal.aborted || expireSession(f.scope, error)) return;
      }
      if (all.get(f.key) !== f) return;
      f.ready = false;
      await pause(signal, wait);
    }
  }
  const acquire = (scope: SessionScope, key: string): void => {
    let f = all.get(key);
    if (f && f.scope !== scope) { f.controller.abort(); all.delete(key); f = undefined; }
    if (!f) {
      f = { key, scope, controller: new AbortController(), rows: new Map(), ready: false, users: 0 };
      all.set(key, f);
      void follow(f);
    }
    f.users++;
  };
  // A page that leaves and the page that follows it release and acquire a feed in turn. A watch stays open for a short
  // while after its last reader, so a change of page keeps the list instead of reopening it empty.
  const release = (scope: SessionScope, key: string): void => {
    const f = all.get(key);
    if (!f || f.scope !== scope || --f.users > 0) return;
    setTimeout(() => {
      if (all.get(key) !== f || f.users > 0) return;
      f.controller.abort();
      all.delete(key);
    }, 10_000);
  };
  /** Follows one feed while the calling component is mounted. */
  function use(scope: SessionScope | null, key: string | null): { rows: Row[]; ready: boolean } {
    const on = !!scope && !!key && offered();
    const [, redraw] = useState(0);
    useEffect(() => {
      if (!scope || !key || !on) return undefined;
      const listener = () => redraw((n) => n + 1);
      listeners.add(listener);
      acquire(scope, key);
      redraw((n) => n + 1);
      return () => { listeners.delete(listener); release(scope, key); };
    }, [scope, key, on]);
    const f = on ? all.get(key!) : undefined;
    return f && f.scope === scope ? { rows: [...f.rows.values()], ready: f.ready } : { rows: [], ready: false };
  }
  return { all, use };
}

const runFeeds = feeds<TestRun>((scope, key, signal) => {
  const [repositoryId, projectId] = JSON.parse(key) as [string, string];
  return mapFrames<TestRunList, TestRun>(scope.clients.tests.watchTestRuns({ repositoryId, ...(projectId && { projectId }) }, { signal }),
    (all) => all.runs);
}, (run) => run.id, redrawWaiting);
const bellFeeds = feeds<TestBellEntry>((scope, _key, signal) =>
  mapFrames<TestBellEntryList, TestBellEntry>(scope.clients.tests.watchTestBell({}, { signal }), (all) => all.entries), bellId);

export async function* mapFrames<All, Row>(
  source: AsyncIterable<{ change: { case: 'all'; value: All } | { case: 'saved'; value: Row } | { case: 'removedId'; value: string } | { case: undefined; value?: undefined } }>,
  rows: (all: All) => Row[],
): AsyncIterable<Frame<Row>> {
  for await (const frame of source) {
    const { change } = frame;
    yield { change: change.case === 'all' ? { case: 'all', value: rows(change.value) } : change };
  }
}

/** The identifier of a bell entry: the proposal's or the run's, which is what a removal names. */
export function bellId(entry: TestBellEntry): string {
  return entry.entry.case ? entry.entry.value.id : '';
}

/** The newest 50 runs of a project, newest first, while the calling component is mounted. A project without a repository names none. */
export function useTestRuns(scope: SessionScope | null, repositoryId: string | undefined, projectId?: string): { runs: TestRun[]; ready: boolean } {
  const { rows, ready } = runFeeds.use(scope, repositoryId || projectId ? JSON.stringify([repositoryId ?? '', projectId ?? '']) : null);
  return { runs: rows.sort(newestFirst), ready };
}
const created = (run: TestRun) => (run.createdAt ? timestampMs(run.createdAt) : 0);
const newestFirst = (a: TestRun, b: TestRun) => created(b) - created(a) || b.id.localeCompare(a.id);

// The agents that wait for tests show it in places that do not read the runs themselves, such as the tree of projects.
// A change of who waits redraws the page once.
let waitingShown = '';
function redrawWaiting(): void {
  const ids = new Set<string>();
  for (const f of runFeeds.all.values()) for (const run of f.rows.values()) if (run.agentId && runOpen(run)) ids.add(run.agentId);
  const next = [...ids].sort().join();
  if (next === waitingShown) return;
  waitingShown = next;
  update(() => {});
}

/**
 * True when an agent has an open run of its own in a watch that a screen holds (rule 50). The website derives "Waiting
 * for tests" from it and from the agent's own state, which must be idle.
 */
export function waitingForTests(agentId: string): boolean {
  for (const f of runFeeds.all.values()) {
    if (!f.scope.isCurrent() || !f.ready) continue;
    for (const run of f.rows.values()) if (run.agentId === agentId && runOpen(run)) return true;
  }
  return false;
}

/** The bell's entries of the session (rules 62 and 63) while the calling component is mounted. */
export function useTestBell(scope: SessionScope | null): TestBellEntry[] {
  return bellFeeds.use(scope, 'bell').rows;
}

// ---- calls ---------------------------------------------------------------------------------------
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

/** A run with its failed tests, its tests over budget and its slowest tests. */
export const getTestRun = (scope: SessionScope, runId: string): Promise<GetTestRunResponse> =>
  call(scope, () => scope.clients.tests.getTestRun({ runId }, { signal: scope.signal }));
/** One page of all the results of a run, in the order of suite, system and test. */
export const listTestResults = (scope: SessionScope, runId: string, pageToken: string): Promise<ListTestResultsResponse> =>
  call(scope, () => scope.clients.tests.listTestResults({ runId, pageToken }, { signal: scope.signal }));
/** Stops an open run. */
export async function stopTestRun(scope: SessionScope, runId: string): Promise<void> {
  await keyed(scope, JSON.stringify(['stop', runId]), (options) => scope.clients.tests.stopTestRun({ runId }, options));
}
/** The approved definition, the open proposals and the budgets of a repository. */
export const getTestSettings = (scope: SessionScope, repositoryId: string): Promise<GetTestSettingsResponse> =>
  call(scope, () => scope.clients.tests.getTestSettings({ repositoryId }, { signal: scope.signal }));
/** Approves or rejects a proposal of a test definition. */
export async function decideTestProposal(scope: SessionScope, proposalId: string, approve: boolean): Promise<void> {
  await keyed(scope, JSON.stringify(['decide', proposalId, approve]), (options) =>
    scope.clients.tests.decideTestProposal({ proposalId, approve }, options));
}
/** The budgets of one suite that the owner edits. A suite without a budget of its own has none. */
export interface BudgetEdit { suiteKey: string; testSeconds: number; suiteSeconds: number | null; exceptions: { item: string; seconds: number }[] }
/** Saves the budgets of one suite. Only an owner session sets them (rule 30). */
export async function setTestBudgets(scope: SessionScope, repositoryId: string, edit: BudgetEdit): Promise<void> {
  const budget = {
    suiteKey: edit.suiteKey, testBudgetSeconds: edit.testSeconds,
    ...(edit.suiteSeconds !== null && { suiteBudgetSeconds: edit.suiteSeconds }),
    exceptions: edit.exceptions.map((x) => ({ item: x.item, budgetSeconds: x.seconds })),
  };
  await keyed(scope, JSON.stringify(['budgets', repositoryId, budget]), (options) =>
    scope.clients.tests.setTestBudgets({ repositoryId, budget }, options));
}
/** The bounds of a budget (SetTestBudgets): a test 1 to 3,600 seconds, a suite 1 to 86,400 seconds, 200 exceptions. */
export const BUDGET_LIMITS = { test: 3600, suite: 86_400, exceptions: 200 } as const;

// ---- the pool (item s2-tests-web-pool) -----------------------------------------------------------
/**
 * Starts a run of every suite on the head of the repository's base branch (rule 60). The server refuses it with
 * `failed_precondition` while the machine of the main checkout is offline.
 */
export async function startTestRun(scope: SessionScope, repositoryId: string, projectId?: string): Promise<TestRun | undefined> {
  const reply = await keyed(scope, JSON.stringify(['start', repositoryId, projectId]), (options) =>
    scope.clients.tests.startTestRun({ repositoryId, suites: [], projectId }, options));
  return reply.run;
}
/** The last 30 finished full runs of one suite, oldest first. */
export async function getTestTrend(scope: SessionScope, repositoryId: string, suiteKey: string): Promise<TestTrendPoint[]> {
  const reply = await call(scope, () => scope.clients.tests.getTestTrend({ repositoryId, suiteKey }, { signal: scope.signal }));
  const at = (p: TestTrendPoint) => (p.finishedAt ? timestampMs(p.finishedAt) : 0);
  return [...reply.points].sort((a, b) => at(a) - at(b));
}

// A finished run does not change, so the website reads its times once in a session.
const runTimes = new Map<string, { scope: SessionScope; run: TestRun | null }>();
/**
 * The test time and wall time of a run, such as the run that let a build task complete (rule 58), or null while the
 * website reads it. A run that the server does not know stays null.
 */
export function useRunTimes(runId: string | undefined): { test: bigint; wall: bigint } | null {
  const scope = runId && testsOffered() ? captureSession() : null;
  const [, redraw] = useState(0);
  const held = runId ? runTimes.get(runId) : undefined;
  const known = held && held.scope === scope ? held : undefined;
  useEffect(() => {
    if (!scope || !runId || known) return undefined;
    let gone = false;
    const entry = { scope, run: null as TestRun | null };
    runTimes.set(runId, entry);
    void getTestRun(scope, runId).then((reply) => {
      entry.run = reply.run ?? null;
      if (!gone) redraw((n) => n + 1);
    }, () => { if (runTimes.get(runId) === entry) runTimes.delete(runId); });
    return () => { gone = true; };
  }, [scope, runId, !!known]);
  const run = known?.run;
  return run && !runOpen(run) ? { test: run.testMilliseconds, wall: run.wallMilliseconds } : null;
}
