// The testing runner on the website (stage 2, part 11, items s2-tests-web and s2-tests-web-pool).
//
// The roles of a machine and an agent supervisor's facts on the Machines page, the test runs of a project in its Actions tab and of
// a repository in its Tests view, the repository's approved test definition with its proposals and budgets, the bell's
// entries of a proposal and of a failed run of the owner, and "Waiting for tests" for an idle agent with an open run.
// The run views keep the classes of the mock's Actions view, so a run reads as the mock's run does.
import { useEffect, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { ProjectMergeState } from '@lgtm/api/projects';
import { Icon, ago, cx, go, href, swap, useNow } from '../lib';
import * as act from '../actions';
import type { Machine, Project, Repo, Route, State } from '../types';
import { t as tx } from '../texts';
import { captureSession, projectRecord, reason, setRunnerRoles, type RunnerRoles } from '../server/sync';
import * as tests from '../server/tests';
import type { GetTestRunResponse, GetTestSettingsResponse, ListTestResultsResponse, TestLeg, TestResult, TestRun } from '../server/tests';
import '../css/tests.css';

const said = (e: unknown) => act.toast(reason(e), 'error');

// ---- the roles of a machine ----------------------------------------------------------------------
/** A switch with its word beside it. */
function RoleSwitch({ on, label, onChange, disabled }: { on: boolean; label: string; onChange: (on: boolean) => void; disabled?: boolean }) {
  return <span class="ts-role">
    <button type="button" class="switch" role="switch" aria-checked={on} aria-label={label} disabled={disabled} onClick={() => onChange(!on)} />
    <span aria-hidden="true">{label}</span>
  </span>;
}

/** Approval requires at least one role. */
export function ApprovalRoles({ value, onChange }: { value: RunnerRoles; onChange: (roles: RunnerRoles) => void }) {
  const [previewChosen, setPreviewChosen] = useState(false);
  if (!tests.rolesOffered()) return null;
  return <span class="ts-roles" role="group" aria-label={tx('tests.roles.roles')}>
    <RoleSwitch on={value.runsAgents} label={tx('tests.roles.agents')} onChange={(runsAgents) => onChange({ ...value, runsAgents, runsPreviews: previewChosen ? value.runsPreviews : runsAgents })} />
    <RoleSwitch on={value.runsTests} label={tx('tests.roles.tests')} onChange={(runsTests) => onChange({ ...value, runsTests })} />
    <RoleSwitch on={value.runsPreviews} label={tx('tests.roles.preview')} onChange={(runsPreviews) => { setPreviewChosen(true); onChange({ ...value, runsPreviews }); }} />
  </span>;
}
/** Preview follows Agents until the owner chooses it independently. */
export const DEFAULT_ROLES: RunnerRoles = { runsAgents: true, runsTests: true, runsPreviews: true };
/** True when an approval may be sent with these roles. */
export const rolesChosen = (roles: RunnerRoles): boolean => !tests.rolesOffered() || roles.runsAgents || roles.runsTests || roles.runsPreviews;

/** The facts of a runner under its name on the Machines page, with "No memory cap" when no cap holds there (rule 66). */
export function RunnerFacts({ m }: { m: Machine }) {
  const roles = tests.machineRoles(m);
  if (!roles?.runsTests) return null;
  const facts = tx('tests.machine.facts', {
    os: m.os || '—', arch: roles.arch || '—', cores: m.cores ?? 0, ram: m.ram ?? 0, slots: tests.slotsOf(m, roles),
  });
  // Each fact stays on one line, so a narrow column wraps between facts.
  const pieces = facts.split(' · ');
  return <span class="ts-facts">
    <span class="muted">{pieces.map((piece, i) => <span key={i} class="ts-fact">{piece}{i < pieces.length - 1 ? ' · ' : ''}</span>)}</span>
    {roles.memoryCap === false && <span class="warn-text ts-fact">{tx('tests.machine.no_memory_cap')}</span>}
  </span>;
}

/** The test tools of a runner as tags, in the Harnesses column. */
export function RunnerTools({ m }: { m: Machine }) {
  const roles = tests.machineRoles(m);
  if (!roles?.runsTests) return null;
  return <>{roles.tools.map((x) => <span key={x.name} class="tag" style="margin-right:4px">{x.version ? `${x.name} ${x.version}` : x.name}</span>)}</>;
}

/** The roles, the slots, the processor type and the tools of a machine, in its details. */
export function MachineRolesDetail({ m, compact = false }: { m: Machine; compact?: boolean }) {
  const roles = tests.machineRoles(m);
  const [busy, setBusy] = useState(false);
  if (!roles) return null;
  const save = (next: RunnerRoles, slots: number) => {
    const scope = captureSession();
    if (!scope?.isCurrent() || busy) return;
    setBusy(true);
    void setRunnerRoles(scope, m.id, next, slots).then(() => setBusy(false), (e) => { if (scope.isCurrent()) { setBusy(false); said(e); } });
  };
  const current: RunnerRoles = { runsAgents: roles.runsAgents, runsTests: roles.runsTests, runsPreviews: roles.runsPreviews };
  // The last role on cannot be turned off: the server refuses a machine without a role.
  const flip = (key: keyof RunnerRoles) => (on: boolean) => save({ ...current, [key]: on }, roles.testSlots);
  const only = Object.values(current).filter(Boolean).length === 1;
  const most = m.cores || 4096;
  const switches = <div class="ts-roles">
    <RoleSwitch on={roles.runsAgents} label={tx('tests.roles.agents')} disabled={busy || roles.runsAgents && only} onChange={flip('runsAgents')} />
    <RoleSwitch on={roles.runsTests} label={tx('tests.roles.tests')} disabled={busy || roles.runsTests && only} onChange={flip('runsTests')} />
    <RoleSwitch on={roles.runsPreviews} label={tx('tests.roles.preview')} disabled={busy || roles.runsPreviews && only} onChange={flip('runsPreviews')} />
  </div>;
  if (compact) return <div class="ts-machine-row" role="group" aria-label={m.name}><strong>{m.name}</strong>{switches}</div>;
  return <div class="ts-machine">
    <h3>{tx('tests.roles.roles')}</h3>
    {switches}
    {roles.runsTests && <>
      <dl class="dl" style="margin-top:6px">
        <dt><label for={'slots-' + m.id}>{tx('tests.machine.test_slots')}</label></dt>
        <dd>
          <span class="row" style="gap:6px">
            <input id={'slots-' + m.id} key={roles.testSlots} class="input num-field ts-slots" type="number" inputmode="numeric" min={1} max={most}
              defaultValue={String(tests.slotsOf(m, roles))} disabled={busy}
              onChange={(e) => { const v = Number(e.currentTarget.value); if (Number.isInteger(v) && v >= 1 && v <= most) save(current, v); }} />
            <span class="muted" style="white-space:nowrap">{tx('tests.machine.at_once')}</span>
          </span>
        </dd>
        <dt>{tx('tests.machine.processor')}</dt>
        <dd class="mono">{roles.arch || '—'}</dd>
        {roles.memoryCap === false && <><dt>{tx('tests.machine.memory')}</dt><dd class="warn-text">{tx('tests.machine.no_memory_cap')}</dd></>}
      </dl>
      <h3 style="margin-top:var(--space-4)">{tx('tests.machine.tools')}</h3>
      <ul class="svc-lines" aria-label={tx('tests.machine.tools')}>
        {roles.tools.map((x) => <li key={x.name}><b>{x.name}</b>{' '}<span class="muted">{x.version ?? ''}</span></li>)}
        {roles.tools.length === 0 && <li class="muted">{tx('tests.machine.no_tools')}</li>}
      </ul>
    </>}
  </div>;
}

// ---- "Waiting for tests" -------------------------------------------------------------------------
/** "Waiting for tests" for an idle agent with an open run of its own (rule 50), or null. */
export function waitingWord(agent: { id: string; state: string }): string | null {
  return agent.state === 'idle' && tests.testsOffered() && tests.waitingForTests(agent.id) ? tx('tests.waiting_for_tests') : null;
}

// ---- runs ----------------------------------------------------------------------------------------
const commitOf = (run: TestRun) => (run.commit ?? run.treeId).slice(0, 7);
const timeOf = (run: TestRun) => (run.createdAt ? timestampMs(run.createdAt) : 0);
const legKey = (leg: Pick<TestLeg, 'suiteKey' | 'os'>) => leg.suiteKey + '/' + leg.os;
const legName = (leg: Pick<TestLeg, 'suiteKey' | 'os'>) => tx('tests.runs.leg', { suite: leg.suiteKey, os: tests.osWord(leg.os) });
const StateIcon = ({ tone }: { tone: string }) => <span class={cx('wf-res', tone)}>
  <Icon name={({ run: 'loader-circle', skip: 'minus', exp: 'circle-dot', fail: 'circle-x', pass: 'circle-check' } as Record<string, string>)[tone]!} size={14} class={tone === 'run' ? 'wf-spin' : ''} />
</span>;

function runTitle(s: State, run: TestRun): string {
  if (!run.agentId && run.projectId) return tx('tests.runs.before_merge', { project: s.projects.find((p) => p.id === run.projectId)?.name ?? run.projectId });
  if (!run.agentId) return tx('tests.runs.full_run');
  const agent = s.agents.find((a) => a.id === run.agentId);
  return tx('tests.runs.check_of', { agent: agent?.name ?? tx('tests.runs.ended_agent') });
}
const machineName = (s: State, id: string) => s.machines.find((m) => m.id === id)?.name ?? id;

/** The runs of a project or of a repository: the list on the left, and the open run beside it. */
function RunsView({ s, runs, ready, base, route, empty }: { s: State; runs: TestRun[]; ready: boolean; base: string; route: Route; empty: string }) {
  const now = useNow(5000);
  const rid = route.query.get('run');
  // A link can name a run that is older than the listed ones. It opens that run, and never another one in its place.
  const missing = ready && rid && !runs.some((r) => r.id === rid) ? rid : '';
  const [older, setOlder] = useState<TestRun>();
  const [error, setError] = useState('');
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    setError('');
    const scope = missing ? captureSession() : null;
    if (!scope) return undefined;
    let gone = false;
    void tests.getTestRun(scope, missing).then(({ run }) => { if (!gone) setOlder(run); }, (e) => { if (!gone && scope.isCurrent()) setError(reason(e)); });
    return () => { gone = true; };
  }, [missing, attempt]);
  const sel = missing ? older?.id === missing ? older : undefined : runs.find((r) => r.id === rid) ?? runs[0];
  const show = (id: string) => { const q = new URLSearchParams(route.query); q.set('run', id); swap(`${base}?${q}`); };
  if (!runs.length && !sel && !error) return <p class="muted ts-none" data-empty aria-busy={!ready}>{ready ? empty : ''}</p>;
  return <div class="wf-actions ts-runs">
    <ul class="wf-runlist" aria-label={tx('workflow.runs.runs')}>
      {runs.map((run) => { const tone = tests.tone(run.state); const at = timeOf(run);
        return <li key={run.id}>
          <button type="button" aria-current={sel?.id === run.id ? 'true' : undefined} onClick={() => show(run.id)}>
            <StateIcon tone={tone} />
            <span class="what">
              <b>{runTitle(s, run)}</b>
              <small class="muted">
                <span class={tone === 'fail' ? 'error-text' : undefined}>{tests.runWord(run.state)}</span>
                {' · '}<span class="mono">{commitOf(run)}</span>
                {run.withChanges && <> · {tx('tests.runs.with_changes')}</>}
                {at > 0 && <> · {ago(at, now) === 'now' ? tx('workflow.run_detail.just_now') : tx('workflow.run_detail.ago', { ago: ago(at, now) })}</>}
              </small>
            </span>
          </button>
        </li>; })}
    </ul>
    {sel ? <RunDetail key={sel.id + ':' + sel.state} s={s} run={sel} /> : <section class="wf-rundetail" aria-label={tx('workflow.run_detail.run')}>
      <header class="wf-runhead">{error ? <>
        <span class="error-text" role="alert">{error}</span>
        <button type="button" class="btn sm" onClick={() => setAttempt(attempt + 1)}>{tx('tests.runs.retry')}</button>
      </> : <span class="muted">{tx('workflow.run_detail.no_run_selected')}</span>}</header>
    </section>}
  </div>;
}

/** One run: its outcome, its suites with their machines, and once it ended, its failures and its slowest tests. */
function RunDetail({ s, run }: { s: State; run: TestRun }) {
  const open = tests.runOpen(run);
  const first = run.legs.findIndex((leg) => { const tone = tests.tone(leg.state, true); return tone === 'fail' || tone === 'run'; });
  const [pick, setPick] = useState(run.legs[Math.max(0, first)] ? legKey(run.legs[Math.max(0, first)]!) : '');
  const leg = run.legs.find((x) => legKey(x) === pick) ?? run.legs[0];
  const [page, setPage] = useState<GetTestRunResponse | null>(null);
  const [stopping, setStopping] = useState(false);
  useEffect(() => {
    if (open) return undefined;
    const scope = captureSession();
    if (!scope) return undefined;
    let gone = false;
    void tests.getTestRun(scope, run.id).then((reply) => { if (!gone) setPage(reply); }, () => {});
    return () => { gone = true; };
  }, [run.id, open]);
  const stop = () => {
    const scope = captureSession();
    if (!scope?.isCurrent() || stopping) return;
    setStopping(true);
    void tests.stopTestRun(scope, run.id).catch((e) => { if (scope.isCurrent()) { setStopping(false); said(e); } });
  };
  const tone = tests.tone(run.state);
  return <section class="wf-rundetail" aria-label={tx('workflow.run_detail.run')}>
    <header class="wf-runhead">
      <StateIcon tone={tone} />
      <b>{runTitle(s, run)}</b>
      <span class="grow" />
      {open && <button type="button" class="btn sm" disabled={stopping} onClick={stop}>{tx('tests.runs.stop')}</button>}
      <span class="tag commit" title={run.treeId}>{commitOf(run)}</span>
    </header>
    <div class="wf-runmeta">
      <span class={cx('wf-res', tone)}>{tests.runWord(run.state)}</span>
      <span class="num">{tx('tests.runs.done_of', { done: run.itemsDone, items: run.items })}</span>
      {run.itemsFailed > 0 && <span class="num error-text">{tx('tests.runs.failed_count', { count: run.itemsFailed })}</span>}
      <span class="muted">{run.scope === tests.TestScope.ALL ? tx('tests.runs.all') : tx('tests.runs.changed')}</span>
      {run.withChanges && <span class="muted">{tx('tests.runs.with_changes')}</span>}
      {!open && <span class="muted num">{tx('tests.runs.test_time', { time: tests.duration(run.testMilliseconds) })}</span>}
      {!open && <span class="muted num">{tx('tests.runs.wall_time', { time: tests.duration(run.wallMilliseconds) })}</span>}
      {run.proofStatus && <span>{run.proofStatus}</span>}
      {open && run.waitsFor && <span class="warn-text">{run.waitsFor}</span>}
    </div>
    <div class="wf-jobs">
      <nav class="wf-joblist" aria-label={tx('tests.runs.suites')}>
        <h3>{tx('tests.runs.suites')}</h3>
        {run.legs.length === 0 && <p class="muted wf-none" data-empty>{tx('tests.runs.no_suites')}</p>}
        {run.legs.map((x) => <button type="button" key={legKey(x)} aria-current={leg && legKey(leg) === legKey(x) ? 'true' : undefined} onClick={() => setPick(legKey(x))}>
          <StateIcon tone={tests.tone(x.state, true)} />
          <span class="truncate">{legName(x)}</span>
        </button>)}
      </nav>
      <div class="wf-steps">
        {leg && <LegDetail s={s} leg={leg} />}
      </div>
    </div>
    {page && <div class="ts-results">
      {page.gaps && <details open>
        <summary>{tx('tests.runs.index_gaps')}</summary>
        <ul>{page.gaps.items.map((item) => <li key={legKey(item) + item.item}>{legName(item)} · <code>{item.item}</code></li>)}</ul>
        {page.gaps.merges.length > 0 && <p>{tx('tests.runs.gap_merges', { commits: page.gaps.merges.map((commit) => commit.slice(0, 12)).join(', ') })}</p>}
        {page.gaps.paths.length > 0 && <pre class="wf-log">{page.gaps.paths.join('\n')}</pre>}
        {page.gaps.incomplete && <p class="muted">{tx('tests.runs.gaps_incomplete')}</p>}
      </details>}
      <Results label={tx('tests.runs.failed_tests')} rows={page.failed} output />
      <Results label={tx('tests.runs.over_budget')} rows={page.overBudget} budget />
      <Results label={tx('tests.runs.slowest_tests')} rows={page.slowest} ordered />
      <AllResults run={run} />
    </div>}
  </section>;
}

/** Every result of a run that ended, one page at a time. The first page is read when the owner opens the section. */
function AllResults({ run }: { run: TestRun }) {
  // The tokens of the pages up to the shown one. The first page has the empty token.
  const [tokens, setTokens] = useState<string[]>([]);
  const [page, setPage] = useState<ListTestResultsResponse | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const read = (next: string[]) => {
    const scope = captureSession();
    if (!scope?.isCurrent() || busy) return;
    setBusy(true);
    void tests.listTestResults(scope, run.id, next.at(-1)!).then((reply) => {
      setPage(reply); setTokens(next); setError(''); setBusy(false);
    }, (e) => { if (scope.isCurrent()) { setError(reason(e)); setBusy(false); } });
  };
  return <details class="ts-all" aria-busy={busy} onToggle={(e) => { if (e.currentTarget.open && !page) read(['']); }}>
    <summary>{tx('tests.runs.all_results')}</summary>
    {page && page.results.length === 0 && <p class="muted" data-empty>{tx('tests.runs.no_results')}</p>}
    {page && <Results label={tx('tests.runs.all_results_page', { page: tokens.length })} rows={page.results} output budget />}
    {error && <p class="row" role="alert"><span class="error-text">{error}</span>
      {!page && <button type="button" class="btn sm" disabled={busy} onClick={() => read([''])}>{tx('tests.runs.retry')}</button>}</p>}
    {page && (tokens.length > 1 || page.nextPageToken) && <nav class="row" aria-label={tx('tests.runs.pages')}>
      <button type="button" class="btn sm" disabled={busy || tokens.length < 2} onClick={() => read(tokens.slice(0, -1))}>{tx('tests.runs.previous')}</button>
      <button type="button" class="btn sm" disabled={busy || !page.nextPageToken} onClick={() => read([...tokens, page.nextPageToken])}>{tx('tests.runs.next')}</button>
    </nav>}
  </details>;
}

function LegDetail({ s, leg }: { s: State; leg: TestLeg }) {
  const tone = tests.tone(leg.state, true);
  return <div class="ts-leg">
    <h3>{legName(leg)}</h3>
    <p class="row" style="gap:8px;padding:0 8px">
      <span class={cx('wf-res', tone)}>{tests.legWord(leg.state)}</span>
      {leg.items > 0 && <span class="muted num">{tx('tests.runs.items', { count: leg.items })}</span>}
      {leg.itemsFailed > 0 && <span class="num error-text">{tx('tests.runs.failed_count', { count: leg.itemsFailed })}</span>}
      {leg.testMilliseconds > 0n && <span class="muted num">{tx('tests.runs.test_time', { time: tests.duration(leg.testMilliseconds) })}</span>}
      {leg.suiteBudgetMilliseconds !== undefined && <span class="muted num">{tx('tests.runs.suite_budget', { time: tests.duration(leg.suiteBudgetMilliseconds) })}</span>}
    </p>
    {leg.setupError && <pre class="wf-log ts-output">{leg.setupError}</pre>}
    {leg.unmet.length > 0 && <ul class="ts-needs" aria-label={tx('tests.runs.unmet_needs')}>
      {leg.unmet.map((need, i) => <li key={i}><Icon name="circle-x" size={13} class="error-text" />{tests.needWord(need)}</li>)}
    </ul>}
    {leg.parts.length > 0 && <ul class="svc-lines ts-parts" aria-label={tx('tests.runs.machines')}>
      {leg.parts.map((part) => <li key={part.id}>
        <Icon name="server" size={14} class="faint" />
        <b class="truncate">{machineName(s, part.runnerId)}</b>
        <span class="muted">{tests.partWord(part.state)}</span>
        <span class="muted num">{tx('tests.runs.part_done', { done: part.itemsDone, items: part.items })}</span>
        <span class="ts-part-times">
          {part.plannedMilliseconds > 0n && <span class="muted num">{tx('tests.runs.planned', { time: tests.duration(part.plannedMilliseconds) })}</span>}
          {part.prepareMilliseconds !== undefined && <span class="muted num">{tx('tests.runs.preparation', { time: tests.duration(part.prepareMilliseconds) })}</span>}
          {part.wallMilliseconds !== undefined && <span class="muted num">{tx('tests.runs.wall_time', { time: tests.duration(part.wallMilliseconds) })}</span>}
        </span>
      </li>)}
    </ul>}
  </div>;
}

function Results({ label, rows, output, budget, ordered }: { label: string; rows: TestResult[]; output?: boolean; budget?: boolean; ordered?: boolean }) {
  if (!rows.length) return null;
  const List = ordered ? 'ol' : 'ul';
  return <section class="ts-result" aria-label={label}>
    <h3>{label}</h3>
    <List>
      {rows.map((r, i) => <li key={i}>
        <span class="mono ts-item">{r.item}</span>
        <span class="num ts-time">{budget && r.budgetMilliseconds !== undefined
          ? tx('tests.runs.of_budget', { time: tests.duration(r.durationMilliseconds), budget: tests.duration(r.budgetMilliseconds) })
          : tests.duration(r.durationMilliseconds)}</span>
        <span class="muted ts-where">
          {legName(r)}
          {r.outcome !== tests.TestResultOutcome.PASSED && <> · <span class="error-text">{tests.outcomeWord(r.outcome)}</span></>}
        </span>
        {output && r.output && <pre class="wf-log ts-output">{r.output}</pre>}
      </li>)}
    </List>
  </section>;
}

/** The project's Actions tab on a server that runs tests: the project's runs, newest first. */
export function ServerActions({ s, project, route }: { s: State; project: Project; route: Route }) {
  const scope = captureSession();
  const { runs, ready } = tests.useTestRuns(scope, project.repo, project.id);
  return <div class="wf" data-main>
    <div class="wf-body wf-wide">
      <RunsView s={s} runs={runs} ready={ready} base={`/p/${project.id}/actions`} route={route} empty={tx('tests.runs.no_runs')} />
    </div>
  </div>;
}

/** Keeps the runs of the shown project open, so its idle agents can show "Waiting for tests". */
export function useProjectRuns(project: Project | null | undefined, on: boolean): void {
  tests.useTestRuns(on ? captureSession() : null, on ? project?.repo : undefined, project?.id);
}

// ---- the repository's Tests view ----------------------------------------------------------------
const shippedSettings = new Map([
  ['go', 'tests.view.shipped_settings_go'],
  ['playwright', 'tests.view.shipped_settings_node_playwright'],
  ['pytest', 'tests.view.shipped_settings_python'],
] as const);

function shippedSuites(definition: string | undefined) {
  if (!definition) return [];
  try {
    const { suites } = JSON.parse(definition);
    if (!Array.isArray(suites)) return [];
    return suites.flatMap((suite) => {
      const label = shippedSettings.get(suite?.kind);
      return label && typeof suite?.key === 'string' ? [{ key: suite.key, label }] : [];
    });
  } catch {
    return [];
  }
}

/** The approved test definition, its proposals, the budgets of its suites, and the repository's runs. */
export function RepoTests({ s, repo, route }: { s: State; repo: Repo; route: Route }) {
  const scope = captureSession();
  const now = useNow(30_000);
  const { runs, ready } = tests.useTestRuns(scope, repo.id);
  const bell = tests.useTestBell(scope);
  const [settings, setSettings] = useState<GetTestSettingsResponse | null>(null);
  // Each reply of the settings starts the budgets' forms again from the saved values.
  const [arrivals, setArrivals] = useState(0);
  const [failed, setFailed] = useState('');
  const [busy, setBusy] = useState('');
  // A new proposal reaches the bell, so the view reads the settings again when the repository's proposals change there.
  const proposalsOnBell = bell.filter((x) => x.repositoryId === repo.id && x.entry.case === 'proposal').map(tests.bellId).sort().join();
  const [reads, setReads] = useState(0);
  const fullRunsEnded = runs.filter((run) => run.scope === tests.TestScope.ALL && !tests.runOpen(run)).map((run) => run.id).sort().join();
  const projects = s.projects.filter((p) => p.repo === repo.id);
  const merges = projects.filter((p) => {
    const merge = projectRecord(p.id)?.merge;
    return merge?.state === ProjectMergeState.WAITING_FOR_OWNER && !merge.approved;
  });
  const merged = projects.map((p) => projectRecord(p.id)?.merge?.mergeCommit).filter(Boolean).sort().join();
  useEffect(() => {
    if (!scope) return undefined;
    let gone = false;
    void tests.getTestSettings(scope, repo.id).then((reply) => { if (!gone) { setSettings(reply); setArrivals((n) => n + 1); setFailed(''); } },
      (e) => { if (!gone) setFailed(reason(e)); });
    return () => { gone = true; };
  }, [scope, repo.id, proposalsOnBell, reads, fullRunsEnded, merged]);
  const decide = (id: string, approve: boolean) => {
    if (!scope?.isCurrent() || busy) return;
    setBusy(id);
    void tests.decideTestProposal(scope, id, approve).then(() => {
      setBusy(''); setReads((n) => n + 1);
      act.toast(approve ? tx('tests.view.approved') : tx('tests.view.rejected'));
    }, (e) => { if (scope.isCurrent()) { setBusy(''); said(e); } });
  };
  const usesPreset = settings?.source === tests.TestDefinitionSource.PRESET;
  const presets = usesPreset ? shippedSuites(settings?.definition) : [];
  const source = usesPreset ? tx(presets.length === 1 ? presets[0].label : 'tests.view.shipped_settings') : tx('tests.view.from_the_file');
  const [starting, setStarting] = useState(false);
  const runAll = (projectId?: string) => {
    if (!scope?.isCurrent() || starting) return;
    setStarting(true);
    void tests.startTestRun(scope, repo.id, projectId).then((run) => {
      setStarting(false);
      if (run) { const q = new URLSearchParams(route.query); q.set('run', run.id); swap(`/r/${repo.id}/tests?${q}`); }
    }, (e) => { if (scope.isCurrent()) { setStarting(false); said(e); } });
  };
  const machines = s.machines.filter((m) => m.status !== 'pairing' && tests.machineRoles(m));
  return <div class="wf ts-scroll" data-main>
    <div class="wf-body wf-wide ts-view">
      <div>
        <h2>{tx('tests.health.title')}</h2>
        <p class="muted">{tx(settings?.proposals.length && !settings.definition ? 'tests.health.review' : 'tests.health.hint')}</p>
      </div>
      <div class="wf-bar">
        {settings && <span class="muted">
          {settings.fullRun === 'scheduled' ? tx('tests.view.scheduled', { count: settings.intervalHours })
            : tx(settings.fullRun === 'before_merge' ? 'tests.view.before_merge' : 'tests.view.request_only')}
          {' · '}{tx('tests.view.merges_since_pass', { count: settings.mergesSincePass })}
        </span>}
        <span class="grow" />
        <button type="button" class="btn" disabled={starting || !settings || !!(settings.proposals.length && !settings.definition)} onClick={() => runAll()}><Icon name="play" size={13} />{tx('tests.view.run_all_tests')}</button>
      </div>
      {machines.length > 0 && <details class="ts-machine-roles">
        <summary>{tx('tests.roles.machines')}</summary>
        {machines.map((m) => <MachineRolesDetail key={m.id} m={m} compact />)}
      </details>}
      {settings?.fullRun === 'before_merge' && merges.map((p) =>
        <button key={p.id} type="button" class="btn sm" onClick={() => runAll(p.id)}
          disabled={starting || runs.some((run) => run.projectId === p.id && !run.agentId && tests.runOpen(run))}>
          {tx('tests.view.rerun_branch', { branch: p.branch })}
        </button>)}
      <RunsView s={s} runs={runs} ready={ready} base={`/r/${repo.id}/tests`} route={route} empty={tx('tests.runs.no_runs')} />
      {failed && <p class="error-text" role="alert">{failed}</p>}
      {settings && settings.pending.length > 0 && <section class="svc-section" aria-label={tx('tests.view.pending')} style="max-width:none">
        <div class="section-head"><h2>{tx('tests.view.pending')}</h2><span class="count">{settings.pending.length}</span></div>
        <ul class="svc-lines">
          {settings.pending.map((p) => <li key={p.suiteKey + ':' + p.os}>
            <span class="mono">{p.suiteKey}</span><span>{tests.osWord(p.os)}</span>
            <span class="muted">{tx('tests.view.pending_needs', { needs: p.needs.map(tests.needWord).join(', ') })}</span>
          </li>)}
        </ul>
      </section>}
      <section class="svc-section" aria-label={tx('tests.view.definition')} style="max-width:none">
        <div class="section-head">
          <h2>{tx('tests.view.definition')}</h2>
          {settings?.definition !== undefined && <span class="faint" style="font-size:var(--text-sm)">{source}</span>}
        </div>
        {presets.length > 1 && <ul class="svc-lines">
          {presets.map(({ key, label }) => <li key={key}><span class="mono">{key}</span><span>{tx(label)}</span></li>)}
        </ul>}
        {settings && (settings.definition !== undefined ? <pre class="wf-log ts-definition">{settings.definition}</pre>
          : <p class="muted" data-empty>{tx('tests.view.no_definition')}</p>)}
      </section>
      <section class="svc-section" aria-label={tx('tests.view.proposals')} style="max-width:none">
        <div class="section-head"><h2>{tx('tests.view.proposals')}</h2><span class="count">{settings?.proposals.length ?? 0}</span></div>
        {settings && settings.proposals.length === 0 && <p class="muted" data-empty>{tx('tests.view.no_proposals')}</p>}
        {settings?.proposals.map((p) => { const seen = p.seenAt ? timestampMs(p.seenAt) : 0;
          return <div key={p.id} class="ts-proposal" role="group" aria-label={tx('tests.view.proposal')}>
            <div class="row" style="gap:8px;flex-wrap:wrap">
              <b>{tx('tests.view.proposal')}</b>
              {seen > 0 && <span class="muted">{ago(seen, now) === 'now' ? tx('workflow.run_detail.just_now') : tx('workflow.run_detail.ago', { ago: ago(seen, now) })}</span>}
              <span class="grow" />
              <button type="button" class="btn sm primary" disabled={!!p.error || !!busy} onClick={() => decide(p.id, true)}>{tx('tests.view.approve')}</button>
              <button type="button" class="btn sm" disabled={!!busy} onClick={() => decide(p.id, false)}>{tx('tests.view.reject')}</button>
            </div>
            {p.error && <p class="error-text">{p.error}</p>}
            <pre class="wf-log ts-definition">{p.definition}</pre>
          </div>; })}
      </section>
      <section class="svc-section" aria-label={tx('tests.view.budgets')} style="max-width:none">
        <div class="section-head"><h2>{tx('tests.view.budgets')}</h2></div>
        {settings && settings.budgets.length === 0 && <p class="muted" data-empty>{tx('tests.view.no_suites')}</p>}
        {settings?.budgets.map((b) => <SuiteBudget key={b.suiteKey + ':' + arrivals} repoId={repo.id} budget={b} runs={runs} onSaved={() => setReads((n) => n + 1)} />)}
      </section>
      {settings && settings.budgets.length > 0 && <section class="svc-section" aria-label={tx('tests.trend.title')} style="max-width:none">
        <div class="section-head"><h2>{tx('tests.trend.title')}</h2></div>
        {settings.budgets.map((b) => <SuiteTrend key={b.suiteKey} repoId={repo.id} suiteKey={b.suiteKey} ended={fullRunsEnded} />)}
      </section>}
    </div>
  </div>;
}

/** The last 30 full runs of one suite: a bar of test time for each run, and the numbers on request. */
function SuiteTrend({ repoId, suiteKey, ended }: { repoId: string; suiteKey: string; ended: string }) {
  const [points, setPoints] = useState<tests.TestTrendPoint[] | null>(null);
  const [table, setTable] = useState(false);
  useEffect(() => {
    const scope = captureSession();
    if (!scope) return undefined;
    let gone = false;
    void tests.getTestTrend(scope, repoId, suiteKey).then((reply) => { if (!gone) setPoints(reply); }, () => {});
    return () => { gone = true; };
  }, [repoId, suiteKey, ended]);
  const label = tx('tests.trend.of_suite', { suite: suiteKey });
  const day = (p: tests.TestTrendPoint) => p.finishedAt
    ? new Date(timestampMs(p.finishedAt)).toLocaleString('en-US', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', hour12: false }) : '';
  const max = Math.max(1, ...(points ?? []).map((p) => Number(p.testMilliseconds)));
  const last = points?.at(-1);
  return <section class="ts-trend" aria-label={label} aria-busy={!points}>
    <h3 class="mono">{suiteKey}</h3>
    {points && points.length === 0 && <p class="muted" data-empty>{tx('tests.trend.no_full_runs')}</p>}
    {last && <p class="row ts-trend-last">
      <span class={cx('wf-res', tests.tone(last.state, true))}>{tests.legWord(last.state)}</span>
      <span class="muted num">{tx('tests.runs.test_time', { time: tests.duration(last.testMilliseconds) })}</span>
      <span class="muted num">{tx('tests.runs.wall_time', { time: tests.duration(last.wallMilliseconds) })}</span>
    </p>}
    {points && points.length > 0 && (table ? <div class="table-wrap"><table class="table">
      <thead><tr><th>{tx('tests.trend.finished')}</th><th class="num">{tx('tests.trend.test_time')}</th><th class="num">{tx('tests.trend.wall_time')}</th><th>{tx('tests.trend.outcome')}</th></tr></thead>
      <tbody>{[...points].reverse().map((p) => <tr key={p.runId}>
        <td>{day(p)}</td>
        <td class="num">{tests.duration(p.testMilliseconds)}</td>
        <td class="num">{tests.duration(p.wallMilliseconds)}</td>
        <td>{tests.legWord(p.state)}</td>
      </tr>)}</tbody>
    </table></div> : <div class="ts-trend-bars" role="img" aria-label={label}>
      {points.map((p) => <i key={p.runId} class={tests.tone(p.state, true)} style={{ height: Math.max(6, Number(p.testMilliseconds) / max * 100) + '%' }}
        data-tip={`${day(p)} · ${tx('tests.runs.test_time', { time: tests.duration(p.testMilliseconds) })} · ${tx('tests.runs.wall_time', { time: tests.duration(p.wallMilliseconds) })} · ${tests.legWord(p.state)}`} data-tip-side="top" />)}
    </div>)}
    {points && points.length > 0 && <button type="button" class="link ts-trend-as" aria-pressed={table} onClick={() => setTable(!table)}>
      {table ? tx('center.bars.show_the_bars') : tx('center.bars.show_the_numbers')}
    </button>}
  </section>;
}

/** The budgets of one suite: of a test, of the suite, and the exceptions for named tests (rules 30 to 33). */
function SuiteBudget({ repoId, budget, runs, onSaved }: { repoId: string; budget: tests.TestBudget; runs: TestRun[]; onSaved: () => void }) {
  const [testSeconds, setTestSeconds] = useState(String(budget.testBudgetSeconds));
  const [suiteSeconds, setSuiteSeconds] = useState(budget.suiteBudgetSeconds === undefined ? '' : String(budget.suiteBudgetSeconds));
  const [exceptions, setExceptions] = useState(budget.exceptions.map((x) => ({ item: x.item, seconds: x.budgetSeconds })));
  const [item, setItem] = useState(''); const [itemSeconds, setItemSeconds] = useState('');
  const [busy, setBusy] = useState(false);
  const whole = (text: string, most: number) => { const n = Number(text); return text.trim() !== '' && Number.isInteger(n) && n >= 1 && n <= most ? n : null; };
  const test = whole(testSeconds, tests.BUDGET_LIMITS.test);
  const suite = suiteSeconds.trim() === '' ? null : whole(suiteSeconds, tests.BUDGET_LIMITS.suite);
  const suiteValid = suiteSeconds.trim() === '' || suite !== null;
  const newSeconds = whole(itemSeconds, tests.BUDGET_LIMITS.test);
  const canAdd = !!item.trim() && newSeconds !== null && !exceptions.some((x) => x.item === item.trim()) && exceptions.length < tests.BUDGET_LIMITS.exceptions;
  const add = () => { if (!canAdd) return; setExceptions([...exceptions, { item: item.trim(), seconds: newSeconds! }]); setItem(''); setItemSeconds(''); };
  const save = () => {
    const scope = captureSession();
    if (!scope?.isCurrent() || busy || test === null || !suiteValid) return;
    setBusy(true);
    void tests.setTestBudgets(scope, repoId, { suiteKey: budget.suiteKey, testSeconds: test, suiteSeconds: suite, exceptions }).then(() => {
      setBusy(false); act.toast(tx('tests.view.budgets_saved')); onSaved();
    }, (e) => { if (scope.isCurrent()) { setBusy(false); said(e); } });
  };
  const id = (part: string) => `budget-${budget.suiteKey}-${part}`;
  return <fieldset class="ts-budget">
    <legend class="mono">{budget.suiteKey}</legend>
    {budget.proposedSuiteBudgetSeconds !== undefined && <ProposedBudget repoId={repoId} budget={budget} runs={runs} onSaved={onSaved} />}
    <div class="ts-budget-rows">
      <label for={id('test')}>{tx('tests.view.budget_of_a_test')}</label>
      <span class="row" style="gap:6px">
        <input id={id('test')} class="input num-field" type="number" inputmode="numeric" min={1} max={tests.BUDGET_LIMITS.test} value={testSeconds} onInput={(e) => setTestSeconds(e.currentTarget.value)} />
        <span class="muted">{tx('tests.view.seconds')}</span>
      </span>
      <label for={id('suite')}>{tx('tests.view.budget_of_the_suite')}</label>
      <span class="row" style="gap:6px">
        <input id={id('suite')} class="input num-field" type="number" inputmode="numeric" min={1} max={tests.BUDGET_LIMITS.suite} value={suiteSeconds} onInput={(e) => setSuiteSeconds(e.currentTarget.value)} />
        <span class="muted">{tx('tests.view.seconds')}</span>
      </span>
    </div>
    <h3>{tx('tests.view.exceptions')}</h3>
    <ul class="svc-lines" aria-label={tx('tests.view.exceptions')}>
      {exceptions.map((x) => <li key={x.item}>
        <span class="mono grow ts-item">{x.item}</span>
        <span class="num">{tests.duration(x.seconds * 1000)}</span>
        <button type="button" class="icon-btn sm" aria-label={tx('tests.view.remove_exception', { item: x.item })} onClick={() => setExceptions(exceptions.filter((y) => y.item !== x.item))}>
          <Icon name="x" size={13} />
        </button>
      </li>)}
      {exceptions.length === 0 && <li class="muted">{tx('tests.view.no_exceptions')}</li>}
    </ul>
    <div class="row ts-add" style="gap:6px;flex-wrap:wrap">
      <input class="input mono grow" aria-label={tx('tests.view.new_exception_item')} value={item} onInput={(e) => setItem(e.currentTarget.value)} />
      <input class="input num-field" type="number" inputmode="numeric" min={1} max={tests.BUDGET_LIMITS.test} aria-label={tx('tests.view.new_exception_seconds')} value={itemSeconds} onInput={(e) => setItemSeconds(e.currentTarget.value)} />
      <button type="button" class="btn sm" disabled={!canAdd} onClick={add}>{tx('tests.view.add_exception')}</button>
    </div>
    <div class="row" style="justify-content:flex-end">
      <button type="button" class="btn primary" disabled={busy || test === null || !suiteValid} onClick={save}>{tx('tests.view.save_budgets')}</button>
    </div>
  </fieldset>;
}

/**
 * The suite budget that the server proposed from a first full run (rules 32a to 32c), with the run it came from. "Accept"
 * saves it with the saved budget of a test and the saved exceptions, and the owner may change the number first.
 */
function ProposedBudget({ repoId, budget, runs, onSaved }: { repoId: string; budget: tests.TestBudget; runs: TestRun[]; onSaved: () => void }) {
  const [seconds, setSeconds] = useState(String(budget.proposedSuiteBudgetSeconds ?? ''));
  const [busy, setBusy] = useState(false);
  const n = Number(seconds);
  const valid = seconds.trim() !== '' && Number.isInteger(n) && n >= 1 && n <= tests.BUDGET_LIMITS.suite;
  const from = budget.proposedFromRunId ? runs.find((run) => run.id === budget.proposedFromRunId) : undefined;
  const accept = () => {
    const scope = captureSession();
    if (!scope?.isCurrent() || busy || !valid) return;
    setBusy(true);
    const exceptions = budget.exceptions.map((x) => ({ item: x.item, seconds: x.budgetSeconds }));
    void tests.setTestBudgets(scope, repoId, { suiteKey: budget.suiteKey, testSeconds: budget.testBudgetSeconds, suiteSeconds: n, exceptions }).then(() => {
      setBusy(false); act.toast(tx('tests.view.budget_accepted')); onSaved();
    }, (e) => { if (scope.isCurrent()) { setBusy(false); said(e); } });
  };
  const label = tx('tests.view.proposed_budget');
  return <div class="ts-proposed" role="group" aria-label={label}>
    <label for={`budget-${budget.suiteKey}-proposed`}>{label}</label>
    <span class="row" style="gap:6px">
      <input id={`budget-${budget.suiteKey}-proposed`} class="input num-field" type="number" inputmode="numeric" min={1} max={tests.BUDGET_LIMITS.suite}
        value={seconds} onInput={(e) => setSeconds(e.currentTarget.value)} />
      <span class="muted">{tx('tests.view.seconds')}</span>
      <button type="button" class="btn sm primary" disabled={busy || !valid} onClick={accept}>{tx('tests.view.accept')}</button>
    </span>
    {budget.proposedFromRunId && <a class="link ts-proposed-from" href={href(`/r/${repoId}/tests?run=${budget.proposedFromRunId}`)}>
      {from ? tx('tests.view.proposed_from_run', { commit: commitOf(from) }) : tx('tests.view.proposed_from_a_run')}
    </a>}
  </div>;
}

// ---- the bell ------------------------------------------------------------------------------------
export interface TestBellEntries { entries: { id: string; label: string; hint: string; onSelect: () => void }[]; proposals: number; failed: number }
/** The bell's entries of the testing runner: an open proposal (rule 62) and a failed run of the owner (rule 63). */
export function useTestBellEntries(s: State): TestBellEntries {
  const now = useNow(30_000);
  const rows = tests.useTestBell(tests.testsOffered() ? captureSession() : null);
  const entries: TestBellEntries['entries'] = [];
  let proposals = 0; let failed = 0;
  for (const row of rows) {
    const repo = s.repos.find((r) => r.id === row.repositoryId)?.name ?? s.projects.find((p) => p.id === row.projectId)?.name ?? tx('tests.bell.a_repository');
    const testsPage = row.repositoryId ? `/r/${row.repositoryId}/tests` : `/p/${row.projectId}/actions?view=tests`;
    const { entry } = row;
    if (entry.case === 'proposal') {
      proposals++;
      const seen = entry.value.seenAt ? timestampMs(entry.value.seenAt) : 0;
      entries.push({ id: 'test-proposal:' + entry.value.id, label: tx('tests.bell.proposal', { repo }),
        hint: seen ? tx('workflow.run_detail.ago', { ago: ago(seen, now) }) : '', onSelect: () => go(testsPage) });
    } else if (entry.case === 'failedRun') {
      failed++;
      const run = entry.value;
      entries.push({ id: 'test-run:' + run.id, label: tx('tests.bell.failed_run', { outcome: tests.runWord(run.state), repo }),
        hint: commitOf(run), onSelect: () => go(run.projectId || !row.repositoryId ? `/p/${run.projectId || row.projectId}/actions?view=tests&run=${run.id}` : `${testsPage}?run=${run.id}`) });
    }
  }
  return { entries, proposals, failed };
}
