// The Workflow tab: where a project is in the default build loop, its review rounds,
// its test runs, its end-result page, and the settings of the loop.
import { useEffect, useState } from 'preact/hooks';
import { Icon, cx, href, go, swap, useQuery, ago, useNow } from '../lib';
import { agentsOfProject, routeForAgent, agentLabel } from '../data';
import * as act from '../actions';
import { Avatar, Back, Dialog, Menu } from '../ui';
import { ProjectSettingRow, Section, ServerWorkflowSettings, Switch, markSaved } from './service';
import type { Agent, Id, Project, Route, State } from '../types';
import { t as tx } from '../texts';
import { timestampMs, type Timestamp } from '@bufbuild/protobuf/wkt';
import { ProjectMergeState } from '@lgtm/api/projects';
import * as work from '../server/work-records';
import { MoveActor, PhaseScope, SprintLane, type OwnerMove, type PhaseOutput, type WireSprint } from '../server/work-records';
import * as actions from '../server/actions';
import { dispatchDefault, dispatchValues, type DispatchValues } from '../server/action-inputs';
import { stripActionLogEscapes } from '../server/action-log';
import * as checkouts from '../server/checkouts';
import { captureSession, projectRecord, reason } from '../server/sync';
import { failure as settingsFailure, projectSettings, setProjectSettings, type ProjectSettings } from '../server/settings';
import { duration as testDuration, testsOffered, useRunTimes } from '../server/tests';
import { StudioTriggers } from './studio-triggers';
import { useInventory } from './repository-import';
import { ServerActions } from './tests';
import { CodeEditor } from '../editor';
import { WorkLabel } from '../work-label';

// ---- the workflow slice: one record for each project ---------------------------------
export type Severity = 'minor' | 'major' | 'blocker';
export interface WorkflowSettings { fullRun: string; check: string; maxRounds: number; stuckPoints: number; autoMergeFix: boolean; nightly: boolean }

const SEV_LABEL: Record<Severity, string> = { minor: tx('workflow.sev_label.minor'), major: tx('workflow.sev_label.major'), blocker: tx('workflow.sev_label.blocker') };
const fmt = (n: number) => n.toLocaleString('en-US');
// ---- phases ----------------------------------------------------------------------


// The project's agents in three groups. Waiting hides when empty. Working and Idle show
// whenever the project has agents, and one hides only when it is empty and another shows.
export interface AgentGroup { id: string; label: string; agents: Agent[] }
export function agentGroups(s: State, p: Project): AgentGroup[] {
  const all = agentsOfProject(s, p.id);
  if (!all.length) return [{ id: 'all', label: tx('workflow.agent_labels.agents'), agents: [] }];
  const g: AgentGroup[] = [
    { id: 'waiting', label: tx('workflow.agent_labels.waiting'), agents: all.filter((a) => a.crashed || a.state === 'waiting' || a.state === 'failed') },
    { id: 'working', label: tx('workflow.agent_labels.working'), agents: all.filter((a) => a.state === 'working') },
    { id: 'idle', label: tx('workflow.agent_labels.idle'), agents: all.filter((a) => !a.crashed && (a.state === 'idle' || a.state === 'stopped')) },
  ];
  const shown = (x: AgentGroup) => x.agents.length > 0;
  return g.filter((x) => x.id === 'waiting' ? shown(x) : shown(x) || !g.some((y) => y !== x && shown(y)));
}
function Agents({ s, p }: { s: State; p: Project }) {
  const groups = agentGroups(s, p);
  return <section class="wf-agents" aria-label={tx('workflow.agents.agents')}>
    {groups.map((g) => <div key={g.id} class={cx('wf-group', g.id)}>
      <div class="wf-group-head"><h3>{g.label}</h3>{g.id !== 'all' && <span class="count">{g.agents.length}</span>}</div>
      {g.agents.length === 0 ? <p class="muted wf-none" data-empty>{tx('workflow.agents.no_agents_running')}</p>
      : <ul class="wf-made">
        {g.agents.map((a) => <li key={a.id}>
        <a class={cx('wf-item', g.id === 'waiting' && 'warn')} href={href(routeForAgent(s, a))}>
          <Avatar agent={a} s={s} size="sm" />
          <span class="lbl">{agentLabel(s, a, { withTeam: true })}</span>
          <span class="sub truncate">{a.activity}</span>
          <Icon name="chevron-right" size={14} class="go" />
        </a>
      </li>)}
      </ul>}
    </div>)}
  </section>;
}



// ---- review rounds -----------------------------------------------------------------

// ---- actions -----------------------------------------------------------------------
const TONE_ICON: Record<string, string> = { run: 'loader-circle', skip: 'minus', cancel: 'circle-x', exp: 'circle-dot', fail: 'circle-x', pass: 'circle-check' };
const StepIcon = ({ tone, size = 14 }: { tone: string; size?: number }) => tone === 'queued' ? <span class="wf-res queued"><Icon name="circle" size={size} /></span>
  : <span class={cx('wf-res', tone)}><Icon name={TONE_ICON[tone]} size={size} class={tone === 'run' ? 'wf-spin' : ''} /></span>;

// ---- end-result page ---------------------------------------------------------------

// ---- settings --------------------------------------------------------------------

// ---- the tab ---------------------------------------------------------------------
// The workflow's settings, as a page of the project's Settings.
// On a server, the page reads and writes the project's settings there.
export function WorkflowSettings({ s, project }: { s: State; project: Project }) {
  return <>
    <ServerWorkflowSettings s={s} project={project} />
    {actions.actionsOffered() && <ServerTestSettings project={project} />}
  </>;
}
export function ActionsTab({ s, project, route }: { s: State; project: Project; route: Route }) {
  return <ServerActionsTab s={s} route={route} place={{ projectId: project.id }} project={project} />;
}
/** True when the newest finished full run on a server project's branch failed, while the project is shown. */
export function useFailedFullRun(project: Project, on: boolean): boolean {
  const { runs } = actions.useActionRuns(on ? captureSession() : null, on ? { projectId: project.id } : null);
  return on && actions.fullRunFailed(runs, project.branch);
}

// ---- the Actions view on a server --------------------------------------------------------------
const runTone = (state: actions.RunState) => actions.tone(state);
/** The action files of a project, read when a page that shows them opens. */
function useActionFiles(place: actions.Place, revision = 0): { files: actions.ActionFile[] | null; error: string } {
  const scope = captureSession();
  const key = checkouts.placeKey(place);
  const [got, setGot] = useState<{ files: actions.ActionFile[] | null; error: string }>({ files: null, error: '' });
  useEffect(() => {
    if (!scope) return undefined;
    let current = true;
    actions.listActions(scope, place).then((files) => { if (current) setGot({ files, error: '' }); },
      (e: unknown) => { if (current) setGot((g) => ({ files: g.files, error: reason(e) })); });
    return () => { current = false; };
  }, [scope, key, revision]);
  return got;
}
type ServerActionsProps = {
  s: State; route: Route; place: actions.Place; project?: Project; folderId?: string;
};

export function ServerActionsTab(props: ServerActionsProps) {
  return <ServerRuns key={checkouts.placeKey(props.place)} {...props} />;
}

// The workflows on the left, grouped by approval, and on the right either every run or the chosen workflow: its file in
// colour, Approve and Run, and its runs. The chosen workflow, its view and the open run are in the address.
function ServerRuns({ s, place, project, folderId, route }: ServerActionsProps) {
  const base = 'repositoryId' in place ? `/r/${place.repositoryId}` : `/p/${place.projectId}`;
  const openFile = (path: string) => folderId
    ? checkouts.filePath(base, 'f:' + folderId, path)
    : `${base}/files?f=${encodeURIComponent(path)}`;
  const scope = captureSession();
  const now = useNow(5000);
  const { runs, ready } = actions.useActionRuns(scope, place);
  const [revision, refresh] = useState(0);
  const { files, error } = useActionFiles(place, revision);
  const [triggers, showTriggers] = useState(false);
  const scan = useInventory(triggers ? folderId ?? '' : '', true, String(revision));
  const [starting, setStarting] = useState(false);
  const [approving, setApproving] = useState(false);
  const [withdrawing, setWithdrawing] = useState<actions.ActionFile>();
  const [dispatch, setDispatch] = useState<actions.ActionFile>();
  // The file as the owner last read it on the File view, so an approval is of the text that was shown.
  const [reviewed, setReviewed] = useState<actions.ActionFile>();
  const rid = route.query.get('run');
  const view = route.query.get('view');
  const testsView = !!project && view === 'tests' && testsOffered();
  const show = (q: Record<string, string | null | undefined>) => { const n = new URLSearchParams(); for (const [k, v] of Object.entries(q)) if (v) n.set(k, v); swap(`${base}/actions${n.size ? '?' + n : ''}`); };
  // Every action file, and the file of a run whose file is no longer listed.
  const paths = [...new Set([...(files ?? []).map((f) => f.path), ...runs.map((r) => r.path)])];
  const fileOf = (path: string) => files?.find((f) => f.path === path);
  const name = (path: string) => { const f = fileOf(path); return f ? actions.nameOf(f) : runs.find((r) => r.path === path)?.name || actions.slugOf(path); };
  const runsOf = (path: string) => runs.filter((r) => r.path === path);
  const waiting = (files ?? []).filter((f) => !f.approved);
  const approved = (files ?? []).filter((f) => f.approved);
  const removed = paths.filter((path) => !fileOf(path));
  // Right after an import nothing has run, so the page opens on the first workflow that waits for approval.
  const first = !rid && !view && files && ready && runs.length === 0 ? waiting[0] : undefined;
  const chosen = route.query.get('action') ?? (first ? actions.slugOf(first.path) : null);
  const path = chosen ? paths.find((p) => actions.slugOf(p) === chosen) : undefined;
  const file = path ? fileOf(path) : undefined;
  const shown = path ? runsOf(path) : runs;
  const sel = shown.find((r) => r.id === rid) ?? shown[0];
  const original = sel?.retryOfRunId ? runs.find((r) => r.id === sel.retryOfRunId) : undefined;
  const retryLink = original && {
    to: href(base + '/actions?' + new URLSearchParams(chosen ? { action: chosen, run: original.id } : { run: original.id })),
    name: original.name || name(original.path),
  };
  const canRun = (f: actions.ActionFile) => f.approved && !!f.workflowSha256 && !f.manualUnavailable;
  const runnable = (files ?? []).filter(canRun);
  const tab = path && (route.query.get('tab') ?? (rid ? 'runs' : file && !file.approved ? 'file' : runsOf(path).length ? 'runs' : 'file'));
  const start = async (f: actions.ActionFile, values?: DispatchValues) => {
    if (!scope || starting) return;
    setStarting(true);
    try {
      const run = await actions.runAction(scope, place, f, values);
      if (scope.isCurrent()) {
        setDispatch(undefined);
        if (run) show(chosen ? { action: chosen, run: run.id } : { run: run.id });
      }
    } catch (e) {
      if (scope.isCurrent()) act.toast(reason(e), 'error');
    } finally {
      setStarting(false);
    }
  };
  const run = (f: actions.ActionFile) => { if (f.dispatchInputs.length) setDispatch(f); else void start(f); };
  const approve = async (targets: actions.ActionFile[], on: boolean) => {
    if (!scope || approving || !targets.length) return;
    setApproving(true);
    try {
      for (const f of targets) await actions.setActionApproval(scope, place, f, on);
      if (scope.isCurrent() && targets.length > 1) act.toast(tx('action_runs.approval.approved_many', { count: targets.length }));
    } catch (e) {
      if (scope.isCurrent()) act.toast(reason(e), 'error');
    } finally {
      setApproving(false);
      setWithdrawing(undefined);
      if (scope.isCurrent()) refresh((n) => n + 1);
    }
  };
  const item = (p: string) => {
    const f = fileOf(p); const last = runsOf(p)[0];
    return <li key={p}>
      <button type="button" aria-current={path === p ? 'true' : undefined} onClick={() => show({ action: actions.slugOf(p) })}>
        {f && !f.approved ? <span class="dot waiting" aria-hidden="true" /> : last ? <StepIcon tone={runTone(last.state)} /> : <span class="ac-mark" aria-hidden="true" />}
        <span class="what">
          <b>{name(p)}</b>
          <small class="mono muted">{p.split('/').pop()}</small>
        </span>
      </button>
    </li>;
  };
  const group = (label: string, list: string[]) => list.length > 0 && <>
    <h4 class={cx('ac-group', label === tx('action_runs.group.waiting') && 'warn-text')}><span>{label}</span><span class="num">{list.length}</span></h4>
    <ul aria-label={label}>{list.map(item)}</ul>
  </>;
  const runsSplit = <div class="wf-actions">
    <ul class="wf-runlist" aria-label={tx('workflow.runs.runs')} aria-busy={!ready}>
      {ready && shown.length === 0 && <li class="muted wf-none" data-empty>{tx('workflow.runs.no_runs')}</li>}
      {shown.map((r) => { const t = runTone(r.state); const at = actions.createdMs(r);
        const values = { tone_word: <span class={t === 'fail' ? 'error-text' : undefined}>{actions.runStateWord(r)}</span>, kind: <span class="mono">{r.branch}</span>, commit: <span class="mono">{actions.shortCommit(r.commit)}</span> };
        return <li key={r.id}>
          <button type="button" aria-current={sel?.id === r.id ? 'true' : undefined} onClick={() => show({ action: chosen, run: r.id })}>
            <StepIcon tone={t} />
            <span class="what">
              <b title={r.path}>{r.name || name(r.path)}</b>
              <small class="muted">
                {ago(at, now) === 'now' ? tx('workflow.runs.tone_word_kind_commit_just_now', values) : tx('workflow.runs.tone_word_kind_commit_ago', { ...values, ago: ago(at, now) })}
                {r.retryOfRunId && <> · {tx('action_runs.retry')}</>}
                {(r.state === actions.RunState.SKIPPED || r.state === actions.RunState.QUEUED) && r.reason && <> · {r.reason}</>}
              </small>
            </span>
          </button>
        </li>; })}
    </ul>
    {/* The open job and step are chosen again when the run gets its jobs and when it ends. */}
    <ServerRunDetail key={sel ? `${sel.id}:${sel.jobs.length}:${actions.open(sel.state)}` : 'none'} r={sel} now={now}
      openFile={openFile} file={sel && fileOf(sel.path)} retryLink={retryLink} />
  </div>;
  const total = files?.length ?? 0;
  const list = <aside class="ac-list" aria-label={tx('action_runs.workflows')}>
    <div class="ac-list-head">
      <Back path={route.path} />
      <h3>{tx('action_runs.workflows')}</h3>
      <span class="grow" />
      {waiting.length > 0 && <button type="button" class="btn sm" disabled={approving || project?.archived} aria-busy={approving}
        onClick={() => void approve(waiting.filter((f) => f.workflowSha256), true)}>
        <Icon name="check" size={13} />{tx('action_runs.approval.approve_all')}
      </button>}
    </div>
    {total > 0 && <div class="ac-progress">
      <div class="progress" aria-hidden="true"><i style={{ width: `${(approved.length / total) * 100}%` }} /></div>
      <span class="muted num">{tx('action_runs.approval.approved_count', { approved: approved.length, total })}</span>
    </div>}
    <ul class="ac-top">
      {folderId && <li><button type="button" onClick={() => showTriggers(true)}>
        <Icon name="play" size={14} /><span class="what"><b>{tx('triggers.title')}</b></span>
      </button></li>}
      <li><button type="button" aria-current={!path && !testsView ? 'true' : undefined} onClick={() => show({ view: 'runs' })}>
        <Icon name="history" size={14} /><span class="what"><b>{tx('action_runs.all_runs')}</b></span><span class="muted num">{runs.length}</span>
      </button></li>
      {project && testsOffered() && <li><button type="button" aria-current={testsView ? 'true' : undefined} onClick={() => show({ view: 'tests' })}>
        <Icon name="test-tube-diagonal" size={14} /><span class="what"><b>{tx('action_runs.test_runs')}</b></span>
      </button></li>}
    </ul>
    {error && <p class="error-text ac-note" role="alert">{error}</p>}
    {files?.length === 0 && <p class="muted ac-note" data-empty>{tx('action_runs.no_action_files')}</p>}
    {group(tx('action_runs.group.waiting'), waiting.map((f) => f.path))}
    {group(tx('action_runs.group.approved'), approved.map((f) => f.path))}
    {group(tx('action_runs.group.removed'), removed)}
  </aside>;
  const heading = path ? name(path) : tx('action_runs.all_runs');
  const pane = testsView ? <section class="ac-pane ac-tests" aria-label={tx('action_runs.test_runs')}>
    <ServerActions s={s} project={project} route={route} />
  </section> : <section class="ac-pane" aria-label={heading}>
    <header class="ac-head">
      <h2 class="truncate" title={heading}>{heading}</h2>
      <span class="grow" />
      {!path && <Menu class="btn" label={tx('workflow.runs.run_an_action')} align="end" width={248} disabled={project?.archived || starting || !runnable.length}
        trigger={<><Icon name="play" size={13} />{tx('workflow.runs.run_action')}<Icon name="chevron-down" size={13} /></>}
        items={runnable.map((f) => ({ label: actions.nameOf(f), hint: f.path.split('/').pop(), onSelect: () => run(f) }))} />}
      {file && <button type="button" class="btn" disabled={!canRun(file) || starting || project?.archived} aria-busy={starting}
        data-tip={file.approved ? null : tx('action_runs.approval.runs_after')} onClick={() => run(file)}>
        <Icon name="play" size={13} />{tx('action_runs.run')}
      </button>}
      {file?.approved && <button type="button" class="btn" disabled={approving} onClick={() => setWithdrawing(file)}>{tx('action_runs.approval.withdraw')}</button>}
      {file && !file.approved && file.workflowSha256 && <button type="button" class="btn primary" disabled={approving || project?.archived} aria-busy={approving}
        onClick={() => void approve([reviewed?.path === file.path ? reviewed : file], true)}>
        <Icon name="check" size={13} />{tx('action_runs.approval.approve')}
      </button>}
    </header>
    {path && <div class="ac-meta muted">
      <a class="link mono" href={href(openFile(path))} aria-label={tx('workflow.runs.open_action_path', { action_path: path })}>{path.split('/').pop()}</a>
      {file && <span>{tx('action_runs.jobs', { count: file.jobs.length })}</span>}
    </div>}
    {file && (!file.approved || file.unsupported.length > 0) && <div class="ac-notes">
      {!file.approved && <p class="muted">{tx('action_runs.approval.hint')}</p>}
      {file.unsupported.length > 0 && <p class="warn-text">{tx('action_runs.not_run_here', { keys: file.unsupported.join(', ') })}</p>}
    </div>}
    {path && <div class="tabrow ac-tabs" role="tablist" aria-label={tx('action_runs.views', { name: name(path) })}>
      <button type="button" role="tab" class="tab" aria-selected={tab === 'file'} disabled={!file} onClick={() => show({ action: chosen, tab: 'file' })}>
        <span>{tx('action_runs.tab.file')}</span>
      </button>
      <button type="button" role="tab" class="tab" aria-selected={tab === 'runs'} onClick={() => show({ action: chosen, tab: 'runs' })}>
        <span>{tx('action_runs.tab.runs')}</span><span class="count muted num">{runsOf(path).length}</span>
      </button>
    </div>}
    {path && tab === 'file' && file ? <WorkflowFile key={path + ':' + revision} place={place} path={path} onRead={setReviewed} /> : runsSplit}
  </section>;
  return <div class="ac-c" data-main>
    {list}
    {pane}
    {triggers && folderId && <Dialog title={tx('triggers.title')} onClose={() => showTriggers(false)}>
      {scan.loading && <p role="status">{tx('triggers.reading')}</p>}
      {scan.error && <p role="alert">{scan.error}</p>}
      {scan.data && <StudioTriggers data={scan.data} folder={folderId} disabled={false} refresh={() => refresh(n => n + 1)} />}
    </Dialog>}
    {dispatch && <DispatchDialog file={dispatch} pending={starting}
      close={() => { if (!starting) setDispatch(undefined); }}
      start={(values) => void start(dispatch, values)} />}
    {withdrawing && <Dialog title={tx('action_runs.approval.withdraw')} size="narrow" onClose={() => { if (!approving) setWithdrawing(undefined); }} foot={<>
      <button type="button" class="btn" disabled={approving} onClick={() => setWithdrawing(undefined)}>{tx('action_runs.dispatch.cancel')}</button>
      <button type="button" class="btn danger" disabled={approving} aria-busy={approving} onClick={() => void approve([withdrawing], false)}>{tx('action_runs.approval.withdraw')}</button>
    </>}>
      <p>{tx('action_runs.approval.withdraw_hint')}</p>
    </Dialog>}
  </div>;
}
/** The full text of one workflow, read for review, in the read-only editor with its colours. */
function WorkflowFile({ place, path, onRead }: { place: actions.Place; path: string; onRead: (file: actions.ActionFile) => void }) {
  const scope = captureSession();
  const [got, setGot] = useState<{ text?: string; error: string }>({ error: '' });
  useEffect(() => {
    if (!scope) return undefined;
    let current = true;
    actions.reviewAction(scope, place, path).then(({ file, text }) => { if (current) { setGot({ text, error: '' }); onRead(file); } },
      (e: unknown) => { if (current) setGot({ error: reason(e) }); });
    return () => { current = false; };
  }, [scope, path]);
  if (got.error) return <p class="error-text ac-note" role="alert">{got.error}</p>;
  if (got.text === undefined) return <p class="muted ac-note" aria-busy="true">{tx('action_runs.file_loading')}</p>;
  return <div class="ac-code"><CodeEditor doc={got.text} path={path} readOnly scrollLabel={path} /></div>;
}
function DispatchDialog({ file, pending, close, start }: {
  file: actions.ActionFile; pending: boolean; close: () => void; start: (values: DispatchValues) => void;
}) {
  return <Dialog title={tx('action_runs.dispatch.title', { name: actions.nameOf(file) })} size="narrow" onClose={close}
    onSubmit={(e) => { if (!pending) start(dispatchValues(file.dispatchInputs, new FormData(e.currentTarget as HTMLFormElement))); }} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{tx('action_runs.dispatch.cancel')}</button>
      <button type="submit" class="btn primary" disabled={pending} aria-busy={pending}>{tx('workflow.runs.run_action')}</button>
    </>}>
    {file.dispatchInputs.map((field, index) => {
      const id = `dispatch-input-${index}`;
      const descriptionId = field.description.trim() ? id + '-description' : undefined;
      const initial = dispatchDefault(field);
      const attributes = { id, name: field.name, required: field.required, disabled: pending, class: 'input', 'aria-describedby': descriptionId };
      return <div class="field" key={field.name}>
        <label for={id}>{field.name}{field.required && <span aria-hidden="true"> *</span>}</label>
        {field.type === 'boolean' || field.type === 'choice' ? <select {...attributes}>
          <option value=""></option>
          {field.type === 'boolean' ? <>
            <option value="true" selected={initial === 'true'}>{tx('action_runs.dispatch.true')}</option>
            <option value="false" selected={initial === 'false'}>{tx('action_runs.dispatch.false')}</option>
          </> : field.options.map((option) => <option key={option} value={option} selected={initial === option}>{option}</option>)}
        </select> : field.type === 'number'
          ? <input {...attributes} defaultValue={initial} type="number" step="any" />
          : <input {...attributes} defaultValue={initial} type="text" />}
        {descriptionId && <p class="hint ac-input-description" id={descriptionId}>{field.description}</p>}
      </div>;
    })}
  </Dialog>;
}
/** The triggers of an action file, and its jobs with their steps. */
/** One run: its outcome, counts, commit, branch and times, its jobs with their steps and logs, and its failed tests. */
function ServerRunDetail({ r, now, file, openFile, retryLink }: {
  r: actions.ActionRun | undefined; now: number; file: actions.ActionFile | undefined; openFile: (path: string) => string;
  retryLink?: { to: string; name: string };
}) {
  const [stopping, setStopping] = useState(false);
  const stop = async (runId: string) => {
    const scope = captureSession();
    if (!scope || stopping) return;
    setStopping(true);
    try {
      await actions.cancelActionRun(scope, runId);
    } catch (e) {
      setStopping(false);
      if (scope.isCurrent()) act.toast(reason(e), 'error');
    }
  };
  const jobs = r?.jobs ?? [];
  const pick = (items: readonly { state: actions.RunState }[], state?: actions.RunState) => {
    if (state === actions.RunState.CANCELLED) {
      const interrupted = items.findIndex((item) => item.state === actions.RunState.CANCELLED);
      if (interrupted >= 0) return interrupted;
    }
    return items.findIndex((item) => { const tone = runTone(item.state); return tone === 'fail' || tone === 'run'; });
  };
  const [ji, setJi] = useState(() => Math.max(0, pick(jobs, r?.state)));
  const job = jobs[ji] ?? jobs[0];
  const [open, setOpen] = useState(() => pick(job?.steps ?? [], job?.state));
  const t = r ? runTone(r.state) : 'queued';
  const stateInTitle = t === 'fail' || t === 'cancel';
  const state = r && <span class={cx('wf-res', t)}>{actions.runStateWord(r)}</span>;
  const took = r ? actions.elapsed(r.startedAt, r.endedAt, now) : undefined;
  const at = r ? actions.createdMs(r) : 0;
  const counts = r?.tests;
  return <section class="wf-rundetail" aria-label={tx('workflow.run_detail.run')}>
    <header class="wf-runhead">
      {r ? <>
        <StepIcon tone={t} size={16} />
        <b class="truncate">{r.name || actions.slugOf(r.path)}</b>
        {stateInTitle && state}
        <span class="truncate muted">{r.role === actions.ActionRole.CHECK ? tx('action_runs.role.check') : r.role === actions.ActionRole.FULL_RUN ? tx('action_runs.role.full_run') : ''}</span>
        <span class="grow" />
        {r.commit && <span class="tag commit" title={r.commit}>{actions.shortCommit(r.commit)}</span>}
      </> : <span class="muted">{tx('workflow.run_detail.no_run_selected')}</span>}
    </header>
    {r && <div class="wf-runmeta">
      {!stateInTitle && state}
      {retryLink ? <a class="link" href={retryLink.to}>{tx('action_runs.retry_of', { name: retryLink.name })}</a>
        : r.retryOfRunId && <span class="muted">{tx('action_runs.retry')}</span>}
      {counts && <>
        <span class="num">{tx('workflow.run_detail.fmt_passed', { fmt: fmt(counts.passed) })}</span>
        {counts.failed > 0 && <span class="num error-text">{tx('workflow.run_detail.fmt_failed', { fmt: fmt(counts.failed) })}</span>}
        {counts.skipped > 0 && <span class="num muted">{tx('workflow.run_detail.fmt_skipped', { fmt: fmt(counts.skipped) })}</span>}
      </>}
      <span class="muted"><span class="mono">{r.branch}</span></span>
      <span class="muted num">
        {took !== undefined && !actions.open(r.state) ? actions.span(took) + ' ·' : r.state === actions.RunState.RUNNING ? tx('workflow.run_detail.started') : ''}
        {' '}
        {ago(at, now) === 'now' ? tx('workflow.run_detail.just_now') : tx('workflow.run_detail.ago', { ago: ago(at, now) })}
      </span>
      <a class="link mono" href={href(openFile(r.path))}>{r.path}</a>
      {(r.state === actions.RunState.QUEUED || r.state === actions.RunState.RUNNING) &&
        <button type="button" class="btn sm" disabled={stopping} aria-busy={stopping} onClick={() => void stop(r.id)}>
          <Icon name="square" size={12} />{tx(stopping ? 'action_runs.stopping' : 'action_runs.stop')}
        </button>}
      {r.reason && <span class={cx(t === 'fail' ? 'error-text' : 'muted')}>{r.reason}</span>}
    </div>}
    <div class="wf-jobs">
      <nav class="wf-joblist" aria-label={tx('workflow.run_detail.jobs')}>
        <h3>{tx('workflow.run_detail.jobs')}</h3>
        {jobs.length === 0 && <p class="muted wf-none" data-empty>{tx('workflow.run_detail.no_jobs')}</p>}
        {jobs.map((j, k) => <button type="button" key={j.id || k} aria-current={k === ji ? 'true' : undefined} onClick={() => { setJi(k); setOpen(pick(j.steps, j.state)); }}>
          <StepIcon tone={runTone(j.state)} />
          <span class="truncate">{j.name || j.id}</span>
          {j.state === actions.RunState.CANCELLED && <small class="wf-res cancel">{actions.stateWord(j.state, undefined)}</small>}
        </button>)}
      </nav>
      <div class="wf-steps">
        <h3>{job ? job.name || job.id : tx('workflow.run_detail.steps')}</h3>
        {(!job || job.steps.length === 0) && <p class="muted wf-none" data-empty>{tx('workflow.run_detail.no_steps')}</p>}
        {r && job && job.steps.map((x, k) => { const step = actions.elapsed(x.startedAt, x.endedAt, now);
          return <div key={k} class={cx('wf-step-row', open === k && 'open')}>
            <button type="button" aria-expanded={open === k} onClick={() => setOpen(open === k ? -1 : k)}>
              <Icon name="chevron-right" size={13} class="twist" />
              <StepIcon tone={runTone(x.state)} />
              <span class="grow truncate">{x.name}</span>
              <span class="muted num">{step === undefined ? '' : actions.span(step)}</span>
            </button>
            {open === k && <StepLog runId={r.id} job={jobs.indexOf(job)} step={k} growing={actions.open(x.state)} />}
          </div>; })}
      </div>
    </div>
    {counts && counts.failures.length > 0 && <div class="wf-steps" aria-label={tx('action_runs.failed_tests')}>
      <h3>{tx('action_runs.failed_tests')}</h3>
      <pre class="wf-log">
        {counts.failures.flatMap((f, n) => [
          <span key={n + 'f'} class="bad"><i>{n + 1}</i>{f.file ? `${f.file} · ${f.name}` : f.name}</span>,
          ...(f.message ? [<span key={n + 'm'}><i />{f.message}</span>] : []),
        ])}
      </pre>
    </div>}
    {file && file.unsupported.length > 0 && <p class="warn-text" style="padding:0 var(--space-4) var(--space-3)">{tx('action_runs.not_run_here', { keys: file.unsupported.join(', ') })}</p>}
  </section>;
}
// The log of a step stays on its machine. The page reads it in parts, and again every two seconds while the step runs.
const LOG_SHOWN = 1 << 20;
function StepLog({ runId, job, step, growing }: { runId: string; job: number; step: number; growing: boolean }) {
  const [log, setLog] = useState<{ text: string; gone: boolean; error: string; read: boolean }>({ text: '', gone: false, error: '', read: false });
  useEffect(() => {
    const scope = captureSession();
    if (!scope) return undefined;
    let current = true; let offset = 0n; let timer: ReturnType<typeof setTimeout> | undefined;
    const decoder = new TextDecoder();
    const strip = stripActionLogEscapes();
    setLog({ text: '', gone: false, error: '', read: false });
    const read = async (): Promise<void> => {
      try {
        const part = await actions.readActionLog(scope, runId, job, step, offset);
        if (!current) return;
        offset += BigInt(part.data.length);
        const more = strip(decoder.decode(part.data, { stream: growing || offset < part.size }));
        setLog((l) => { const text = l.text + more; return { text: text.length > LOG_SHOWN ? text.slice(text.length - LOG_SHOWN) : text, gone: part.gone, error: '', read: true }; });
        if (part.gone) return;
        if (part.data.length > 0 && offset < part.size) { void read(); return; }
        if (growing) timer = setTimeout(() => void read(), 2000);
      } catch (e) {
        if (current) setLog((l) => ({ ...l, error: reason(e), read: true }));
      }
    };
    void read();
    return () => { current = false; if (timer) clearTimeout(timer); };
  }, [runId, job, step, growing]);
  if (log.error) return <p class="error-text wf-none" role="alert">{log.error}</p>;
  if (log.gone) return <p class="muted wf-none">{tx('action_runs.log_gone')}</p>;
  const lines = log.text ? log.text.replace(/\n$/, '').split('\n') : [];
  return <pre class="wf-log" aria-busy={!log.read} aria-label={tx('action_runs.log')}>
    {lines.length === 0 && log.read ? <span class="muted"><i />{tx('action_runs.no_output')}</span>
      : lines.map((line, n) => <span key={n} class={cx(/^(FAIL|\s*✕|Error|##\[error\])/.test(line) && 'bad')}><i>{n + 1}</i>{line}</span>)}
  </pre>;
}

// ---- the tests of a project's Workflow settings on a server ----------------------------------------
// A project names its check and its full run among the action files. A run of one of them carries that role.
function ServerTestSettings({ project: p }: { project: Project }) {
  const Row = ProjectSettingRow;
  const { files, error } = useActionFiles({ projectId: p.id });
  const record = projectSettings(p.id);
  const [busy, setBusy] = useState(false);
  const save = async (edit: (n: ProjectSettings) => void) => {
    if (busy) return;
    setBusy(true);
    const scope = captureSession();
    try {
      await setProjectSettings(p.id, edit);
      if (scope?.isCurrent()) markSaved();
    } catch (e) {
      if (scope?.isCurrent()) act.toast(settingsFailure(e), 'error');
    } finally {
      setBusy(false);
    }
  };
  const choose = (value: string | undefined, id: string, label: string, set: (n: ProjectSettings, v: string | undefined) => void) => {
    const paths = [...new Set([...(files ?? []).map((f) => f.path), ...(value ? [value] : [])])];
    return <select id={id} class="select mono" aria-label={label} disabled={busy || files === null} value={value ?? ''}
      onChange={(e) => { const v = e.currentTarget.value || undefined; if (v !== value) void save((n) => set(n, v)); }}>
      <option value="">{tx('action_runs.settings.none')}</option>
      {paths.map((path) => { const f = files?.find((x) => x.path === path); return <option key={path} value={path}>{f ? `${actions.nameOf(f)} · ${path.split('/').pop()}` : path}</option>; })}
    </select>;
  };
  return <div class="page svc-project" style="padding-top:0" aria-busy={busy}>
    <Section title={tx('workflow.settings.tests')}>
      <div class="svc-rows">
        <Row label={tx('action_runs.role.full_run')} id="wf-full-run-action" hint={tx('workflow.settings.runs_the_whole_suite_on_a')}>
          {choose(record.fullRunAction, 'wf-full-run-action', tx('action_runs.role.full_run'), (n, v) => { n.fullRunAction = v; })}
        </Row>
        <Row label={tx('action_runs.role.check')} id="wf-check-action" hint={tx('workflow.settings.runs_the_tests_of_one_task')}>
          {choose(record.checkAction, 'wf-check-action', tx('action_runs.role.check'), (n, v) => { n.checkAction = v; })}
        </Row>
        <Row label={tx('workflow.settings.nightly_full_run')} hint={tx('workflow.settings.runs_when_the_code_changed_that')}>
          <Switch on={record.nightlyFullRun} disabled={busy} onChange={(v) => void save((n) => { n.nightlyFullRun = v; })} label={tx('workflow.settings.nightly_full_run')} />
        </Row>
      </div>
      {error && <p class="error-text" role="alert">{error}</p>}
    </Section>
  </div>;
}

// ---- the current checks on Status, on a server ----------------------------------------------------
/** The newest run of the project's check and of its full run on the project's branch. */
function ServerChecks({ p }: { p: Project }) {
  const now = useNow();
  const { runs, ready } = actions.useActionRuns(captureSession(), { projectId: p.id });
  const line = (role: actions.ActionRole, label: string) => {
    const run = actions.newestOf(runs, role, p.branch);
    const t = run ? runTone(run.state) : 'queued';
    const to = run ? `/p/${p.id}/actions?action=${encodeURIComponent(actions.slugOf(run.path))}&run=${encodeURIComponent(run.id)}` : `/p/${p.id}/actions`;
    const counts = run?.tests;
    const parts = run ? [
      actions.stateWord(run.state, run.tests),
      ...(counts ? [counts.failed ? tx('workflow.run_detail.fmt_failed', { fmt: fmt(counts.failed) }) : tx('workflow.run_detail.fmt_passed', { fmt: fmt(counts.passed) })] : []),
      actions.shortCommit(run.commit),
      ago(actions.createdMs(run), now) === 'now' ? tx('workflow.run_detail.just_now') : tx('workflow.run_detail.ago', { ago: ago(actions.createdMs(run), now) }),
    ] : [ready ? tx('workflow.checks.no_run') : ''];
    return <li key={role}>
      <a class={cx('wf-item', t === 'fail' && 'error')} href={href(to)}>
        <Icon name="test-tube-diagonal" size={15} />
        <span class="lbl">{label}</span>
        <span class="sub truncate">{parts.join(' · ')}</span>
        <Icon name="chevron-right" size={14} class="go" />
      </a>
    </li>;
  };
  return <section class="wf-agents" aria-label={tx('workflow.checks.checks')} aria-busy={!ready}>
    <div class="wf-group">
      <div class="wf-group-head"><h3>{tx('workflow.checks.checks')}</h3></div>
      <ul class="wf-made">
        {line(actions.ActionRole.CHECK, tx('action_runs.role.check'))}
        {line(actions.ActionRole.FULL_RUN, tx('action_runs.role.full_run'))}
      </ul>
    </div>
  </section>;
}
// ---- the Status view of a project on a server ----------------------------------------------
// The server sends the project's phase, its sprints with the gates of their next moves, and its
// agents. The Reviews of the Status view come with sprint C. The End result is a view of Status
// once the project left 1 Define.
const GATE_WORD: Record<string, string> = {
  end_result_agreed: tx('board.status.gate.end_result_agreed'), tasks_done: tx('board.status.gate.tasks_done'),
  review_closed: tx('board.status.gate.review_closed'), fix_users_cannot_see: tx('board.status.gate.fix_users_cannot_see'),
};
const gateWord = (gate: string) => GATE_WORD[gate] ?? gate;
const timeOf = (t: Timestamp | undefined) => (t ? timestampMs(t) : undefined);

export function isFinishedPhase(phaseId?: string): boolean {
  return phaseId === 'handover' || phaseId === 'running';
}

/** The views of Status on a server. Finished is available from Hand over onward. */
export function ServerStatusNav({ project, current }: { project: Project; current: 'overview' | 'review' | 'result' | 'finished' }) {
  // The Reviews say in a word when a stuck statement or a round waits for the owner.
  const waiting = work.reviewsWaiting(project.id);
  const mark = waiting.some((x) => work.stuckWaiting(x).length > 0) ? tx('board.reviews.nav.stuck')
    : waiting.length ? tx('board.reviews.nav.waits') : '';
  const views = [
    { id: 'overview', label: tx('board.status.nav.overview'), to: `/p/${project.id}/status` },
    ...(work.workOffered() ? [{ id: 'review', label: tx('board.reviews.nav.reviews'), to: `/p/${project.id}/status/review`, mark }] : []),
    { id: 'result', label: tx('board.status.nav.end_result'), to: `/p/${project.id}/end-result` },
    ...(isFinishedPhase(work.projectStage(project.id)?.phaseId)
      ? [{ id: 'finished', label: tx('workflow.finished.title'), to: `/p/${project.id}/status/result` }] : []),
    { id: 'messages', label: tx('board.status.nav.message_board'), to: `/p/${project.id}/message-board` },
  ];
  return <nav class="wf-nav" aria-label={tx('workflow.status_nav.status_views')}>
    {views.map((v) => <a key={v.id} class="wf-tab" aria-current={current === v.id ? 'page' : undefined} href={href(v.to)}>
      {v.label}
      {'mark' in v && v.mark && <span class="warn-text">{v.mark}</span>}
    </a>)}
  </nav>;
}

/** One output of a move: what the phase that it left produced. */
function OutputLine({ projectId, o, now }: { projectId: Id; o: PhaseOutput; now: number }) {
  const at = timeOf(o.at);
  return <li>
    <div class="wf-item">
      <Icon name={o.gateOverridden ? 'triangle-alert' : 'file-text'} size={15} class={o.gateOverridden ? 'warn-text' : undefined} />
      <span class="lbl">{o.text || tx('board.status.no_text')}</span>
      <span class="sub truncate">
        {tx('board.status.output_of', { phase: work.phaseName(projectId, o.phaseId), by: o.byOwner ? tx('board.status.by_you') : tx('board.status.by_lead') })}
        {at != null && ' · ' + tx('board.status.ago', { ago: ago(at, now) })}
        {o.gateOverridden && ' · ' + tx('board.status.gate_overridden')}
      </span>
      {o.url && <a class="link" href={o.url} target="_blank" rel="noreferrer">{tx('board.status.open_link')}</a>}
    </div>
  </li>;
}

/** The gates of a sprint's next moves, each with the server's sentence when it is not met. */
function GateList({ sp }: { sp: WireSprint }) {
  const moves = work.ownerMovesOf(sp);
  if (!moves.length) return <span class="faint">—</span>;
  return <ul class="wf-gates">
    {moves.map((m) => <li key={m.to}>
      <b>{m.name}</b>
      {' · '}
      {m.met ? <span class="success-text">{tx('board.status.gate_met')}</span> : <span class="warn-text">{m.sentence || tx('board.status.gate_not_met')}</span>}
    </li>)}
  </ul>;
}

/** The Overview of Status for a project on a server. */
export function ServerOverview({ s, p }: { s: State; p: Project }) {
  // A server without the Board's service has no phases and no sprints, so the Overview shows its agents only.
  const offered = work.workOffered();
  work.useStage(s, p.id);
  work.useBoard(s, offered ? { projectId: p.id } : null);
  const now = useNow();
  const [confirm, setConfirm] = useState<{ sp: WireSprint; move: OwnerMove } | null>(null);
  if (offered && (!work.stageLoaded(p.id) || !work.boardLoaded({ projectId: p.id }))) return <div class="wf-body" aria-busy="true" />;
  const stage = work.projectStage(p.id);
  const phases = work.phasesOf(p.id, PhaseScope.PROJECT);
  const cur = phases.findIndex((x) => x.id === stage?.phaseId);
  const entered = timeOf(stage?.phaseEnteredAt);
  const sprints = work.sprintsOfProject(p.id);
  const open = sprints.filter((sp) => sp.lane !== SprintLane.DONE);
  const done = sprints.length - open.length;
  const fixes = sprints.filter((sp) => sp.fix);
  const { holds, count, pending } = work.statementProgress(p.id);
  const moves = work.projectMoves(p.id);
  const choose = (sp: WireSprint, move: OwnerMove) => { if (move.met) void work.moveSprint(sp.id, move.to); else setConfirm({ sp, move }); };
  const override = async () => { if (confirm && await work.moveSprint(confirm.sp.id, confirm.move.to, true)) setConfirm(null); };
  return <div class="wf-body">
    <ReviewsWaiting s={s} p={p} />
    <ol class="wf-strip" style={{ gridTemplateColumns: `repeat(${Math.max(1, phases.length)}, minmax(0, 1fr))` }} aria-label={tx('board.status.phases_of_the_project')}>
      {phases.map((x, n) => { const st = n < cur ? 'done' : n === cur ? 'now' : 'next';
        return <li key={x.id} class={st}>
          <button type="button" aria-current={st === 'now' ? 'step' : undefined}>
            <span class="mark">{st === 'done' ? <Icon name="check" size={11} /> : st === 'now' ? <i /> : (/^\d+/.exec(x.name)?.[0] ?? '')}</span>
            <span class="name">{x.name}</span>
          </button>
        </li>; })}
    </ol>
    <p class="wf-status">
      {stage && <span>{entered != null ? tx('board.status.in_phase_for', { phase: work.phaseName(p.id, stage.phaseId), ago: ago(entered, now) }) : work.phaseName(p.id, stage.phaseId)}</span>}
      <span>{sprints.length ? tx('board.status.sprints_done', { done, count: sprints.length }) : tx('workflow.overview.no_sprints')}</span>
      {count > 0 && <a class="link" href={href(`/p/${p.id}/end-result`)}>{tx('board.status.statements_hold', { holds, count })}</a>}
      {pending > 0 && <a class="link" href={href(`/p/${p.id}/end-result`)}>{tx('board.end_result.pending', { count: pending })}</a>}
    </p>
    <section class="wf-detail wf-open" aria-label={tx('board.status.the_project')}>
      <dl class="wf-parts">
        <dt>{tx('board.status.next_moves')}</dt>
        <dd>
          {moves.length === 0 ? <span class="muted">{tx('board.status.no_moves')}</span> : <ul class="wf-made" aria-label={tx('board.status.next_moves_of_the_project')}>
            {moves.map((m) => <li key={m.to + m.by}>
              <div class="wf-item">
                <Icon name="arrow-right" size={15} />
                <span class="lbl">{m.name}</span>
                <span class="sub truncate">
                  {m.label}
                  {' · '}
                  {m.by === MoveActor.OWNER ? tx('board.status.by_you_word') : tx('board.status.by_lead_word')}
                  {m.gate && <>{' · '}{m.met ? tx('board.status.gate_met') : gateWord(m.gate)}</>}
                </span>
                {m.by === MoveActor.OWNER && m.met && <button type="button" class="btn sm" disabled={work.workBusy('project:' + p.id)} onClick={() => void work.moveProject(p.id, m.to)}>
                  {tx('board.status.move_to', { phase: m.name })}
                </button>}
              </div>
            </li>)}
          </ul>}
        </dd>
        <dt>{tx('workflow.overview.outputs')}</dt>
        <dd>
          {(stage?.outputs.length ?? 0) === 0 ? <span class="muted">{tx('board.status.no_outputs')}</span> : <ul class="wf-made" aria-label={tx('board.status.outputs_of_the_project')}>
            {[...stage!.outputs].reverse().map((o, i) => <OutputLine key={i} projectId={p.id} o={o} now={now} />)}
          </ul>}
        </dd>
      </dl>
    </section>
    <div class="section-head wf-sec"><h2>{tx('board.status.sprints')}</h2><span class="count">{open.length}</span></div>
    <div class="table-wrap">
      <table class="table" aria-label={tx('board.status.sprints')}>
        <thead><tr>
          <th>{tx('workflow.overview.sprint')}</th><th>{tx('board.status.phase')}</th><th>{tx('board.status.in_phase')}</th>
          <th>{tx('board.status.next_moves')}</th><th>{tx('board.status.hand_over')}</th><th aria-label={tx('board.status.move')} />
        </tr></thead>
        <tbody>
          {open.length === 0 ? <tr><td colspan={6} class="muted" data-empty>{tx('board.status.no_open_sprints')}</td></tr>
          : open.map((sp) => { const since = timeOf(sp.phaseEnteredAt); const link = work.handoverLink(sp); const own = work.ownerMovesOf(sp);
            return <tr key={sp.id}>
              <td class="wrap">
                <span class="tag">{sp.label}</span>{' '}
                <a class="wf-strong" href={href(`/p/${p.id}/sprint/${sp.id}`)}>{sp.name}</a>
                {sp.fix && <span class="badge warn" style="margin-left:6px">{tx('board.status.fix')}</span>}
              </td>
              <td class="wrap">{work.phaseName(p.id, sp.phaseId)}</td>
              <td class="muted num">{since != null ? ago(since, now) : '—'}</td>
              <td class="wrap"><GateList sp={sp} /></td>
              <td class="wrap">{link ? <a class="link" href={link} target="_blank" rel="noreferrer">{tx('board.status.hand_over_link')}</a> : <span class="faint">—</span>}</td>
              <td>
                <Menu class="btn sm" align="end" width={260} label={tx('board.status.move_sprint', { label: sp.label })} disabled={!own.length || work.workBusy('sprint:' + sp.id)}
                  trigger={<>{tx('board.status.move')}<Icon name="chevron-down" size={13} /></>}
                  items={own.map((m) => ({ label: m.name, hint: m.met ? undefined : tx('board.status.gate_not_met'), onSelect: () => choose(sp, m) }))} />
              </td>
            </tr>; })}
        </tbody>
      </table>
    </div>
    {confirm && <section class="wf-detail wf-open" role="alertdialog" aria-label={tx('board.status.move_sprint_to', { label: confirm.sp.label, phase: confirm.move.name })}>
      <header><h2>{tx('board.status.move_sprint_to', { label: confirm.sp.label, phase: confirm.move.name })}</h2></header>
      <p><Icon name="triangle-alert" size={14} class="warn-text" /> {confirm.move.sentence || tx('board.status.gate_not_met')}</p>
      <div class="row" style="gap:8px">
        <button type="button" class="btn primary" disabled={work.workBusy('sprint:' + confirm.sp.id)} onClick={() => void override()}>{tx('board.status.move_past_the_gate')}</button>
        <button type="button" class="btn" onClick={() => setConfirm(null)}>{tx('board.status.cancel')}</button>
      </div>
    </section>}
    <Agents s={s} p={p} />
    {actions.actionsOffered() && <ServerChecks p={p} />}
    <div class="section-head wf-sec"><h2>{tx('workflow.overview.fix_sprints')}</h2><span class="count">{fixes.length}</span></div>
    <div class="table-wrap">
      <table class="table wf-fixes" aria-label={tx('workflow.overview.fix_sprints')}>
        <thead><tr><th>{tx('workflow.overview.sprint')}</th><th>{tx('workflow.overview.name')}</th><th>{tx('workflow.overview.reason')}</th><th>{tx('board.status.phase')}</th></tr></thead>
        <tbody>
          {fixes.length === 0 ? <tr><td colspan={4} class="muted" data-empty>{tx('workflow.overview.no_fix_sprints')}</td></tr>
          : fixes.map((sp) => <tr key={sp.id}>
            <td class="wrap"><span class="tag">{sp.label}</span></td>
            <td class="wrap"><a class="wf-strong" href={href(`/p/${p.id}/sprint/${sp.id}`)}>{sp.name}</a></td>
            <td class="wrap muted">{sp.fixReason ?? ''}</td>
            <td class="wrap muted">{work.phaseName(p.id, sp.phaseId)}</td>
          </tr>)}
        </tbody>
      </table>
    </div>
  </div>;
}

// ---- the Reviews of a project on a server ------------------------------------------------
// The server keeps each review series of a sprint: its rounds, findings and points, its stuck
// statements and the owner's decisions. The owner decides a stuck statement and approves a late
// round here, on the Overview, and from the bell.
const KIND_WORD: Record<number, string> = { [work.ReviewSeriesKind.PLAN]: tx('board.reviews.kind.plan'), [work.ReviewSeriesKind.PRODUCT]: tx('board.reviews.kind.product') };
const KIND_LOWER: Record<number, string> = { [work.ReviewSeriesKind.PLAN]: tx('board.reviews.kind_lower.plan'), [work.ReviewSeriesKind.PRODUCT]: tx('board.reviews.kind_lower.product') };
const SERIES_STATE: Record<number, [string, string]> = {
  [work.ReviewSeriesState.OPEN]: ['info', tx('board.reviews.state.open')], [work.ReviewSeriesState.CLEAN]: ['success', tx('board.reviews.state.clean')],
  [work.ReviewSeriesState.STUCK]: ['warn', tx('board.reviews.state.stuck')], [work.ReviewSeriesState.WAITING_FOR_APPROVAL]: ['warn', tx('board.reviews.state.waiting')],
  [work.ReviewSeriesState.ACCEPTED]: ['success', tx('board.reviews.state.accepted')],
};
const SEVERITY_WORD: Record<number, [Severity, string]> = {
  [work.FindingSeverity.MINOR]: ['minor', SEV_LABEL.minor], [work.FindingSeverity.MAJOR]: ['major', SEV_LABEL.major], [work.FindingSeverity.BLOCKER]: ['blocker', SEV_LABEL.blocker],
};
const VERDICT_WORD: Record<number, string> = { [work.ReviewVerdict.PASS]: tx('board.reviews.verdict.pass'), [work.ReviewVerdict.CHANGES]: tx('board.reviews.verdict.changes') };

/** Uses the published source commit when the merge record supplies it. */
export function finishedFullRun(runs: readonly actions.ActionRun[], branch: string, head: string): actions.ActionRun | undefined {
  if (!branch) return undefined;
  const fullRuns = runs.filter((run) => run.role === actions.ActionRole.FULL_RUN && run.branch === branch)
    .sort((a, b) => actions.createdMs(b) - actions.createdMs(a) || b.id.localeCompare(a.id));
  if (!head) return fullRuns[0];
  return fullRuns.find((run) => run.commit === head) ?? fullRuns.find((run) => run.commit) ?? fullRuns[0];
}

const FINISHED_MERGE_WORD: Partial<Record<ProjectMergeState, string>> = {
  [ProjectMergeState.WAITING_FOR_OWNER]: tx('repositories.merge.waiting'),
  [ProjectMergeState.MERGING]: tx('repositories.merge.merging'),
  [ProjectMergeState.MERGED]: tx('repositories.merge.merged'),
  [ProjectMergeState.REFUSED]: tx('repositories.merge.refused'),
  [ProjectMergeState.DECLINED]: tx('repositories.merge.declined'),
};

export function ServerFinished({ s, p }: { s: State; p: Project }) {
  const offered = work.workOffered();
  const scope = captureSession();
  work.useStage(s, p.id);
  work.useBoard(s, offered ? { projectId: p.id } : null);
  work.useReviews(s, p.id);
  const { runs, ready: runsReady } = actions.useActionRuns(scope, { projectId: p.id });
  const base = `/p/${p.id}`;
  const record = projectRecord(p.id);
  const merge = record?.merge;
  const delivery = merge?.delivery?.method;
  const pr = delivery?.case === 'github' ? delivery.value : undefined;
  const prLink = pr && /^https?:\/\//i.test(pr.url) ? pr.url : undefined;
  const merged = merge?.state === ProjectMergeState.MERGED;
  const head = merge?.publishedHead ?? '';
  const run = finishedFullRun(runs, record?.branch ?? p.branch, head);
  const runCommit = run?.commit && <span class="mono" title={run.commit}>{actions.shortCommit(run.commit)}</span>;
  const runHead = runCommit && tx(head ? (run?.commit === head ? 'workflow.finished.delivered_head' : 'workflow.finished.earlier_commit') : 'workflow.finished.commit', { commit: runCommit });
  const boardReady = offered && work.boardLoaded({ projectId: p.id });
  const reviewsReady = offered && work.reviewsLoaded(p.id);
  const sprints = work.sprintsOfProject(p.id);
  const done = sprints.filter((sp) => sp.lane === SprintLane.DONE);
  const unfinished = sprints.filter((sp) => sp.lane !== SprintLane.DONE);
  const tasks = work.tasksOfProject(p.id).filter((task) => task.state !== work.TaskState.DONE && task.state !== work.TaskState.DROPPED);
  const reviews = work.reviewsOfProject(p.id);
  const latestProduct = reviews.filter((series) => series.kind === work.ReviewSeriesKind.PRODUCT && series.rounds.length > 0)
    .sort((a, b) => (timeOf(b.rounds.at(-1)?.openedAt) ?? 0) - (timeOf(a.rounds.at(-1)?.openedAt) ?? 0))[0];
  const round = latestProduct?.rounds.at(-1);
  const statements = (work.projectStage(p.id)?.endResult?.statements ?? []).filter((statement) => !statement.removed && !statement.exclusion && !statement.pending);
  const stuck = reviews.flatMap((series) => work.stuckWaiting(series).map((item) => ({ series, item })));
  const unresolved = statements.filter((statement) => work.statementDelivery(work.sprintsOfStatement(p.id, statement.number)) !== 'holds' ||
    stuck.some(({ item }) => item.statement === `E${statement.number}`));
  const otherStuck = stuck.filter(({ item }) => !statements.some((statement) => item.statement === `E${statement.number}`));
  const reviewLink = (series: work.WireReviewSeries, number?: number) =>
    href(`${base}/status/review?series=${encodeURIComponent(series.id)}${number ? '&round=' + number : ''}`);
  const sprintLink = (sp: WireSprint) => <WorkLabel number={sp.label} title={sp.name} to={`${base}/sprint/${sp.id}`} />;
  return <div class="wf-body">
    <div class="section-head wf-sec"><h2>{tx('workflow.finished.title')}</h2></div>
    <section class={cx('wf-pr', merged ? 'merged' : 'wait')} aria-label={tx('workflow.finished.integration')}>
      <Icon name={merged ? 'git-merge' : 'git-pull-request'} size={18} />
      <div class="grow">
        <b>{prLink && pr ? <a class="link" href={prLink} target="_blank" rel="noreferrer">{pr.title || tx('workflow.finished.pull_request')} #{pr.number.toString()}</a>
          : pr ? <>{pr.title || tx('workflow.finished.pull_request')} #{pr.number.toString()}</> : tx('workflow.finished.integration')}</b>
        <p class="muted">
          {merge?.target && <span class="mono">{merge.target}</span>}
          {pr?.state && <> · {pr.state}</>}
          {delivery?.case === 'localReason' && <>{merge?.target && ' · '}{delivery.value}</>}
          {merge?.deliveryPending && <> · {tx('dialogs.merge_review.preparing_github')}</>}
          {merge?.localSync && <> · {merge.localSync}</>}
          {merge?.mergeCommit && <> · <span class="mono" title={merge.mergeCommit}>{actions.shortCommit(merge.mergeCommit)}</span></>}
        </p>
        {merge?.deliveryError && <p class="warn-text">{merge.deliveryError}</p>}
      </div>
      <span class={cx('badge', merged && 'success')}>{merge && FINISHED_MERGE_WORD[merge.state] || tx('workflow.finished.no_merge')}</span>
    </section>
    <div class="wf-two">
      <section aria-label={tx('workflow.result.deliverables')} aria-busy={offered && !boardReady}>
        <h3>{tx('workflow.result.deliverables')}</h3>
        <ul class="wf-built">
          {done.map((sp) => <li key={sp.id}>{sprintLink(sp)}</li>)}
        </ul>
        {!done.length && <p class="muted">{tx(!offered ? 'workflow.finished.unavailable' : boardReady ? 'workflow.finished.no_deliverables' : 'app.app.loading')}</p>}
      </section>
      <section aria-label={tx('workflow.result.evidence')}>
        <h3>{tx('workflow.result.evidence')}</h3>
        <ul class="wf-ev">
          <li>
            {run ? <><StepIcon tone={actions.tone(run.state)} />
              <span>{tx('workflow.finished.full_run', { state: actions.stateWord(run.state, run.tests) })}{runHead && <> · {runHead}</>}</span>
              <a class="link" href={href(`${base}/actions?run=${encodeURIComponent(run.id)}`)}>{tx('workflow.result.runs')}</a>
            </> : <span class="muted">{tx(!actions.actionsOffered() ? 'workflow.finished.run_unavailable' : runsReady ? 'action_runs.merge.no_full_run' : 'app.app.loading')}</span>}
          </li>
          <li>
            {latestProduct && round ? <><Icon name="file-check" size={14} />
              <span>{KIND_WORD[latestProduct.kind]} · {tx('action_runs.merge.round', { round: round.number })} · {SERIES_STATE[latestProduct.state]?.[1] || tx('workflow.finished.unavailable')}</span>
              <a class="link" href={reviewLink(latestProduct, round.number)}>{tx('workflow.result.rounds')}</a>
            </> : <span class="muted">{tx(!offered ? 'workflow.finished.review_unavailable' : reviewsReady ? 'workflow.checks.no_review' : 'app.app.loading')}</span>}
          </li>
        </ul>
        <section aria-label={tx('workflow.result.open_items')} style="margin-top:var(--space-4)">
          <h3>{tx('workflow.result.open_items')}</h3>
          {unresolved.length + otherStuck.length + unfinished.length + tasks.length > 0 ? <ul class="wf-open">
            {unresolved.map((statement) => <li key={statement.number}>
              {tx('workflow.server_finished.e_statement_text', { a: (children) => <a class="link" href={href(`${base}/end-result`)}>{children}</a>, statement: statement.number, text: statement.text })}
            </li>)}
            {otherStuck.map(({ series, item }) => <li key={`${series.id}/${item.statement}`}><a class="link" href={reviewLink(series)}>{item.statement}</a>{' '}{item.text}</li>)}
            {unfinished.map((sp) => <li key={sp.id}>{sprintLink(sp)}</li>)}
            {tasks.map((task) => <li key={task.id}><WorkLabel number={task.label} title={task.title} to={`${base}/sprint/${task.sprintId}/tasks/${task.id}`} /></li>)}
          </ul> : <p class="muted">{tx(!offered ? 'workflow.finished.unavailable' : boardReady && reviewsReady ? 'workflow.result.none' : 'app.app.loading')}</p>}
        </section>
      </section>
    </div>
  </div>;
}

const FLAG_WORD: Record<number, string> = {
  [work.LedgerFlag.UNVERIFIED_CLAIM]: tx('board.reviews.flag.unverified_claim'), [work.LedgerFlag.INSTRUCTION_BREACH]: tx('board.reviews.flag.instruction_breach'),
  [work.LedgerFlag.TEST_GAMING]: tx('board.reviews.flag.test_gaming'), [work.LedgerFlag.SCOPE_CREEP]: tx('board.reviews.flag.scope_creep'), [work.LedgerFlag.STUB]: tx('board.reviews.flag.stub'),
};
/** A review's verdict, with the test time and wall time of the run that let its build task complete. */
function VerdictCell({ t }: { t: work.WireTask }) {
  const times = useRunTimes(work.testRunOfReview(t));
  return <td class="wrap">
    {VERDICT_WORD[t.verdict ?? 0] ?? '—'}
    {times && <span class="muted num">
      {' · '}{tx('tests.runs.test_time', { time: testDuration(times.test) })}{' · '}{tx('tests.runs.wall_time', { time: testDuration(times.wall) })}
    </span>}
  </td>;
}

function TaskReviewTable({ projectId, tasks }: { projectId: Id; tasks: work.WireTask[] }) {
  const title = tx('board.reviews.task_reviews');
  return <>
    <div class="section-head wf-sec"><h2>{title}</h2><span class="count">{tasks.length}</span></div>
    <div class="table-wrap">
      <table class="table" aria-label={title}>
        <thead><tr><th>{tx('board.reviews.col.task')}</th><th>{tx('board.reviews.col.verdict')}</th></tr></thead>
        <tbody>{tasks.map((t) => <tr key={t.id}>
          <td class="work-cell"><WorkLabel number={t.label} title={t.title} to={`/p/${projectId}/sprint/${t.sprintId}/tasks/${t.id}`} /></td>
          <VerdictCell t={t} />
        </tr>)}</tbody>
      </table>
    </div>
  </>;
}

/** "You kept E2", "You changed E2" or "You dropped E2". */
function decisionWords(x: work.WireStuckStatement): string {
  const values = { statement: x.statement };
  if (x.decision === work.StatementDecision.CHANGE) return tx('board.reviews.stuck.changed', values);
  if (x.decision === work.StatementDecision.DROP) return tx('board.reviews.stuck.dropped', values);
  return tx('board.reviews.stuck.kept', values);
}

/** "sprint 3", or "a sprint" while the board has not sent the sprint. */
const sprintWords = (sprintId: Id) => { const sp = work.wireSprint(sprintId); return sp ? tx('board.reviews.sprint_label', { label: sp.label }) : tx('board.reviews.a_sprint'); };
const agentName = (s: State, id: Id | undefined) => (id && s.agents.find((a) => a.id === id)?.name) || tx('board.reviews.ended_agent');
/** The number of an end-result statement such as E3, or nothing for a statement of the plan or of the owner. */
const endResultNumber = (statement: string) => { const m = /^E(\d+)$/.exec(statement); return m ? Number(m[1]) : undefined; };

/** A statement that a finding names: an end-result statement links to the End result. */
function StatementRef({ p, statement }: { p: Project; statement: string }) {
  if (!statement) return <span class="faint">—</span>;
  const n = endResultNumber(statement);
  const text = n === undefined ? undefined : work.projectStage(p.id)?.endResult?.statements.find((x) => x.number === n)?.text;
  return n === undefined ? <span class="mono">{statement}</span> : <a class="link mono" href={href(`/p/${p.id}/end-result`)} title={text}>{statement}</a>;
}

function reviewMode(mode: work.ReviewRoundMode): string {
  if (mode === work.ReviewRoundMode.BLOCKERS_ONLY) return tx('board.reviews.mode.blockers_only');
  if (mode === work.ReviewRoundMode.BLOCKERS_AND_MAJORS) return tx('board.reviews.mode.blockers');
  return tx('board.reviews.mode.full');
}

/** Keep the round and the server's duplicate mark with every report about the same end result. */
function PlanFindings({ series, select }: { series: work.WireReviewSeries; select: (round: number) => void }) {
  const groups = new Map<string, { round: number; record: work.FindingRecord }[]>();
  for (const round of series.rounds) {
    for (const record of round.findings) {
      const statement = record.finding?.statement ?? '';
      if (endResultNumber(statement) === undefined) continue;
      const group = groups.get(statement) ?? [];
      group.push({ round: round.number, record });
      groups.set(statement, group);
    }
  }
  const repeated = [...groups].filter(([, findings]) => findings.length > 1);
  if (!repeated.length) return null;
  return <section class="wf-plan-findings" aria-label={tx('board.reviews.by_result')}>
    <h2>{tx('board.reviews.by_result')}</h2>
    {repeated.map(([statement, findings]) => <details key={statement}>
      <summary>{tx('board.reviews.reports', { statement, count: findings.length })}</summary>
      <ul>{findings.map(({ round, record }) => <li key={record.id}>
        <button type="button" class="link" onClick={() => select(round)}>{tx('workflow.review.round_k', { k: round })}</button>
        {' · '}{SEVERITY_WORD[record.settled]?.[1]}
        {record.repeatsFindingId && <> · <span class="muted">{tx('board.reviews.outcome.repeats')}</span></>}
        <p>{record.finding?.text}</p>
      </li>)}</ul>
    </details>)}
  </section>;
}

/** One stuck statement that waits for the owner: its text, its points, and keep, change and drop. */
function StuckChoice({ series, x }: { series: work.WireReviewSeries; x: work.WireStuckStatement }) {
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState(x.text);
  const [note, setNote] = useState('');
  const busy = work.workBusy('stuck:' + series.id + ':' + x.statement);
  const score = work.scoreOf(series, x.statement, x.round);
  const decide = (decision: work.StatementDecision, newText?: string) => void work.decideStatement(series.id, x.statement, decision, note.trim(), newText);
  return <div class="wf-stuck-one">
    <p class="row" style="gap:8px">
      <span class="tag mono">{x.statement}</span>
      {score && <span>{tx('board.reviews.stuck.points', { b: (children) => <b class="num">{children}</b>, points: score.points, share: score.share, round: x.round })}</span>}
    </p>
    <blockquote class="wf-quote">{x.text}</blockquote>
    {x.reason && <p class="muted">{x.reason}</p>}
    {editing ? <div class="col" style="gap:8px">
      <textarea class="textarea" rows={3} aria-label={tx('board.reviews.stuck.new_text', { statement: x.statement })} value={text} onInput={(e) => setText(e.currentTarget.value)} />
      <textarea class="textarea" rows={2} aria-label={tx('board.reviews.stuck.note', { statement: x.statement })} value={note} onInput={(e) => setNote(e.currentTarget.value)} />
      <div class="row" style="gap:8px">
        <button type="button" class="btn primary" disabled={busy || !text.trim() || text.trim() === x.text} onClick={() => decide(work.StatementDecision.CHANGE, text.trim())}>
          {tx('board.reviews.stuck.save', { statement: x.statement })}
        </button>
        <button type="button" class="btn" onClick={() => { setEditing(false); setText(x.text); }}>{tx('board.status.cancel')}</button>
      </div>
    </div> : <>
      <textarea class="textarea" rows={1} aria-label={tx('board.reviews.stuck.note', { statement: x.statement })} value={note} onInput={(e) => setNote(e.currentTarget.value)} />
      <div class="wf-choices">
        <button type="button" class="wf-choice primary" disabled={busy} onClick={() => setEditing(true)}><b>{tx('board.reviews.stuck.change', { statement: x.statement })}</b></button>
        <button type="button" class="wf-choice" disabled={busy} onClick={() => decide(work.StatementDecision.KEEP)}><b>{tx('board.reviews.stuck.keep', { statement: x.statement })}</b></button>
        <button type="button" class="wf-choice" disabled={busy} onClick={() => decide(work.StatementDecision.DROP)}><b>{tx('board.reviews.stuck.drop', { statement: x.statement })}</b></button>
      </div>
    </>}
  </div>;
}

/** The stuck statements of one series: each one that waits, with its choices, and each one the owner decided. */
function ServerStuckCard({ series, all = false }: { series: work.WireReviewSeries; all?: boolean }) {
  const now = useNow();
  const waiting = work.stuckWaiting(series);
  if (!waiting.length && !(all && series.stuck.length)) return null;
  const round = series.rounds.find((r) => r.number === waiting[0]?.round);
  const closed = round?.closedAt ? timestampMs(round.closedAt) : undefined;
  const title = tx('board.reviews.stuck.title', { kind: KIND_LOWER[series.kind] ?? '', sprint: sprintWords(series.sprintId) });
  return <section class={cx('req wf-stuck', !waiting.length && 'closed')} aria-label={title}>
    <div class="req-head">
      <span class={cx('kind', waiting.length ? 'question' : 'closed')}>{tx('workflow.stuck_card.stuck_statement')}</span>
      <span class="tag">{title}</span>
      {closed != null && waiting.length > 0 && <span class="age">{tx('workflow.stuck_card.waiting_ago', { ago: ago(closed, now) })}</span>}
    </div>
    {waiting.map((x) => <StuckChoice key={x.statement + ':' + x.round} series={series} x={x} />)}
    {all && series.stuck.filter(work.decided).map((x) => <div key={x.statement + ':' + x.round} class="answer">
      <Icon name="check" size={14} />
      <span>
        {decisionWords(x)}
        {x.newText && <> · <q>{x.newText}</q></>}
        {x.note && <span class="muted"> · {x.note}</span>}
      </span>
    </div>)}
  </section>;
}

/** A plan can continue for blockers. A product review can also continue for majors. */
function openAfter(series: work.WireReviewSeries): string {
  const last = series.rounds.filter((r) => r.closedAt).at(-1);
  if (!last) return '';
  const counted = last.findings.filter((f) => !f.repeatsFindingId);
  const blockers = counted.filter((f) => f.settled === work.FindingSeverity.BLOCKER).length;
  const majors = series.kind === work.ReviewSeriesKind.PLAN ? 0 : counted.filter((f) => f.settled === work.FindingSeverity.MAJOR).length;
  const parts = [blockers && tx('board.reviews.approval.blockers', { count: blockers }), majors && tx('board.reviews.approval.majors', { count: majors })].filter(Boolean);
  return parts.length ? tx('board.reviews.approval.open_after', { open: parts.join(', '), round: last.number }) : tx('board.reviews.approval.closed', { round: last.number });
}

/** A round that waits for the owner's approval, with approve and stop. */
function ServerApprovalCard({ series }: { series: work.WireReviewSeries }) {
  const [note, setNote] = useState('');
  const round = work.roundWaiting(series);
  if (round === undefined) return null;
  const busy = work.workBusy('approve:' + series.id);
  const last = series.rounds.at(-1);
  const title = tx('board.reviews.approval.title', { round, kind: KIND_LOWER[series.kind] ?? '', sprint: sprintWords(series.sprintId) });
  return <section class="req wf-stuck" aria-label={title}>
    <div class="req-head">
      <span class="kind question">{tx('board.reviews.approval.kind')}</span>
      <span class="tag">{title}</span>
    </div>
    <p>{openAfter(series)}</p>
    {series.kind === work.ReviewSeriesKind.PLAN && last?.planGrowthWarning && <p class="warn-text">{tx('board.reviews.plan_growth', { round: last.number })}</p>}
    <textarea class="textarea" rows={1} aria-label={tx('board.reviews.approval.note')} value={note} onInput={(e) => setNote(e.currentTarget.value)} />
    <div class="row" style="gap:8px;flex-wrap:wrap">
      <button type="button" class="btn primary" disabled={busy} onClick={() => void work.approveReviewRound(series.id, round, true, note.trim())}>
        {tx('board.reviews.approval.approve', { round })}
      </button>
      <button type="button" class="btn" disabled={busy} onClick={() => void work.approveReviewRound(series.id, round, false, note.trim())}>
        {tx('board.reviews.approval.stop')}
      </button>
    </div>
  </section>;
}

/** Every review of a project that waits for the owner, on the Overview. */
function ReviewsWaiting({ s, p }: { s: State; p: Project }) {
  work.useReviews(s, p.id);
  const waiting = work.reviewsWaiting(p.id);
  if (!waiting.length) return null;
  return <>
    {waiting.map((x) => <div key={x.id} class="col" style="gap:var(--space-3)">
      <ServerStuckCard series={x} />
      <ServerApprovalCard key={x.id + ':' + (work.roundWaiting(x) ?? 0)} series={x} />
    </div>)}
  </>;
}

/** The bell's entries: one for each round with stuck statements that wait, and one for each round that waits for approval. */
export function useReviewBellEntries(s: State): { entries: { id: string; label: string; hint: string; onSelect: () => void }[]; stuck: number; rounds: number } {
  work.useReviewBell(s);
  const entries: { id: string; label: string; hint: string; onSelect: () => void }[] = [];
  let stuck = 0; let rounds = 0;
  for (const p of s.projects) {
    if (p.archived) continue;
    for (const series of work.reviewsWaiting(p.id)) {
      const kind = KIND_LOWER[series.kind] ?? '';
      const sprint = sprintWords(series.sprintId);
      const open = () => go(`/p/${p.id}/status`);
      const waiting = work.stuckWaiting(series);
      if (waiting.length) {
        stuck++;
        const points = waiting.map((x) => { const score = work.scoreOf(series, x.statement, x.round); return score ? tx('board.reviews.bell.points', { statement: x.statement, points: score.points }) : x.statement; });
        entries.push({
          id: 'stuck:' + series.id, onSelect: open,
          label: tx('board.reviews.bell.stuck', { statements: waiting.map((x) => x.statement).join(', '), kind, sprint }),
          hint: points.join(', ') + ' · ' + p.name,
        });
      }
      const round = work.roundWaiting(series);
      if (round !== undefined) {
        rounds++;
        entries.push({ id: 'approve:' + series.id, onSelect: open, label: tx('board.reviews.bell.round', { round, kind, sprint }), hint: p.name });
      }
    }
  }
  return { entries, stuck, rounds };
}

/** The Reviews of Status for a project on a server: each series with its rounds, points, reviewers and findings. */
export function ServerReviews({ s, p }: { s: State; p: Project }) {
  work.useStage(s, p.id);
  work.useBoard(s, { projectId: p.id });
  work.useReviews(s, p.id);
  const [sid, setSid] = useQuery('series'); const [rq, setRq] = useQuery('round');
  if (!work.reviewsLoaded(p.id) || !work.boardLoaded({ projectId: p.id })) return <div class="wf-body" aria-busy="true" />;
  const all = work.reviewsOfProject(p.id);
  const taskReviews = work.taskReviewVerdicts(work.tasksOfProject(p.id));
  const verdicts = taskReviews.length ? <TaskReviewTable projectId={p.id} tasks={taskReviews} /> : null;
  if (!all.length) return <div class="wf-body">
    {verdicts ?? <>
      <p class="wf-status"><span>{tx('workflow.review.no_review')}</span></p>
      <p class="muted wf-none" data-empty>{tx('workflow.review.no_findings')}</p>
    </>}
  </div>;
  const series = all.find((x) => x.id === sid) ?? all[0]!;
  const importing = p.kind === 'import';
  const plan = series.kind === work.ReviewSeriesKind.PLAN;
  const sprint = work.wireSprint(series.sprintId);
  const last = series.rounds.at(-1);
  const n = Math.min(Number(rq) || last?.number || 0, last?.number ?? 0);
  const round = series.rounds.find((r) => r.number === n);
  const state = SERIES_STATE[series.state] ?? ['', ''];
  // The statements of the series, the most points first, then by their names.
  const total = (statement: string) => series.rounds.reduce((sum, r) => sum + (r.scores.find((x) => x.statement === statement)?.points ?? 0), 0);
  const statements = [...new Set(series.rounds.flatMap((r) => r.scores.map((x) => x.statement)))].sort((a, b) => total(b) - total(a) || a.localeCompare(b));
  const top = Math.max(1, ...series.rounds.map((r) => r.scores.reduce((sum, x) => sum + x.points, 0)));
  const reviewers = round ? work.reviewTasksOf(series, round.number) : [];
  const reviewerName = (task?: work.WireTask) => agentName(s, task?.holderAgentId ?? task?.history.at(-1)?.agentId);
  const passedWithNotes = importing && series.state === work.ReviewSeriesState.CLEAN && !!last?.findings.length;
  const stuckIn = new Set(series.stuck.filter((x) => x.round === n).map((x) => x.statement));
  if (importing) for (const score of round?.scores ?? []) if (score.stuck) stuckIn.add(score.statement);
  const findings = round ? [...round.findings].sort((a, b) => work.findingPoints(b) - work.findingPoints(a) || a.finding!.statement.localeCompare(b.finding!.statement)) : [];
  return <div class="wf-body">
    {all.length > 1 && <div class="seg" role="group" aria-label={tx('board.reviews.series')} style="justify-self:start">
      {all.map((x) => <button type="button" key={x.id} aria-pressed={x.id === series.id} onClick={() => { setSid(x.id); setRq(null); }}>
        {importing ? tx('board.reviews.import_series', { label: work.wireSprint(x.sprintId)?.number ?? '?' }) : tx('board.reviews.series_button', { label: work.wireSprint(x.sprintId)?.label ?? '?', kind: KIND_WORD[x.kind] ?? '' })}
      </button>)}
    </div>}
    <header class="wf-rvhead">
      <div class="grow">
        <h2>
          {importing ? tx('board.reviews.import_heading', { label: sprint?.number ?? '?' }) : tx('board.reviews.heading', { kind: KIND_WORD[series.kind] ?? '', label: sprint?.label ?? '?' })}
          {sprint && <>{' '}<a class="link" href={href(`/p/${p.id}/sprint/${sprint.id}`)}>{sprint.name}</a></>}
        </h2>
        <p class="muted">
          {last ? tx('board.reviews.round_of', { round: last.number, mode: reviewMode(last.mode) }) : tx('board.reviews.no_rounds')}
        </p>
      </div>
      <span class={cx('badge', state[0])}>{passedWithNotes ? tx('board.reviews.with_notes') : state[1]}</span>
    </header>
    {importing && series.state === work.ReviewSeriesState.STUCK && <p>
      <a class="link" href={href(`/p/${p.id}/end-result`)}>{tx('board.reviews.import_pause')}</a>
    </p>}
    <ServerStuckCard series={series} all />
    <ServerApprovalCard key={series.id + ':' + (work.roundWaiting(series) ?? 0)} series={series} />
    {series.rounds.length > 0 && <div class="wf-rounds" role="tablist" aria-label={tx('workflow.review.review_rounds')}>
      {series.rounds.map((r) => { const pts = r.scores.reduce((sum, x) => sum + x.points, 0);
        return <button type="button" key={r.number} role="tab" class="wf-round" aria-selected={n === r.number} onClick={() => setRq(String(r.number))}>
          <div class="bar" aria-hidden="true">
            {pts === 0 ? <Icon name="check" size={14} class="success-text" /> : <span class="wf-col"><span class="num">{pts}</span><i class="by0" style={{ height: Math.max(3, pts / top * 100) + '%' }} /></span>}
          </div>
          <b>{tx('workflow.review.round_k', { k: r.number })}</b>
          <span class="num">{pts === 0 ? tx('workflow.review.clean') : tx('workflow.review.count_points', { count: pts })}</span>
          <span class="muted">
            {reviewMode(r.mode)}
            {r.approvedByOwner && ' · ' + tx('board.reviews.approved_by_you')}
            {!r.closedAt && ' · ' + tx('board.reviews.round_open')}
          </span>
          {plan && <span class="wf-plan-size">
            {r.planBytes === undefined ? tx('board.reviews.unmeasured') : tx('board.reviews.plan_bytes', { count: r.planBytes })}
            {r.planGrowthWarning && <b class="warn-text">{tx('board.reviews.doubled')}</b>}
          </span>}
        </button>; })}
    </div>}
    {plan && round?.planGrowthWarning && (round !== last || work.roundWaiting(series) === undefined) &&
      <p class="warn-text">{tx('board.reviews.plan_growth', { round: round.number })}</p>}
    {round?.scopeChange && <p class="muted">{tx('board.reviews.scope_change', { reason: round.scopeChange })}</p>}
    {plan && <PlanFindings key={series.id} series={series} select={(number) => setRq(String(number))} />}
    <div class="section-head wf-sec"><h2>{tx('board.reviews.points_title')}</h2><span class="count">{statements.length}</span></div>
    <div class="table-wrap">
      <table class="table" aria-label={tx('board.reviews.points_title')}>
        <thead><tr>
          <th>{tx('board.reviews.col.statement')}</th>
          {series.rounds.map((r) => <th key={r.number} class="num">{tx('workflow.review.round_k', { k: r.number })}</th>)}
        </tr></thead>
        <tbody>
          {statements.length === 0 ? <tr><td colspan={series.rounds.length + 1} class="muted" data-empty>{tx('workflow.review.no_findings')}</td></tr>
          : statements.map((statement) => <tr key={statement}>
            <td><StatementRef p={p} statement={statement} /></td>
            {series.rounds.map((r) => { const score = r.scores.find((x) => x.statement === statement);
              return <td key={r.number} class="num">
                {score ? score.points : '—'}
                {score?.stuck && <> <span class="warn-text">{tx('board.reviews.stuck_mark')}</span></>}
              </td>; })}
          </tr>)}
        </tbody>
      </table>
    </div>
    {round && <>
      <div class="section-head wf-sec"><h2>{tx('board.reviews.reviewers_of_round', { n: round.number })}</h2><span class="count">{reviewers.length}</span></div>
      <div class="table-wrap">
        <table class="table" aria-label={tx('board.reviews.reviewers_of_round', { n: round.number })}>
          <thead><tr>
            <th>{tx('board.reviews.col.task')}</th><th>{tx('board.reviews.col.reviewer')}</th><th>{tx('board.reviews.col.verdict')}</th>
            <th>{tx('board.reviews.col.grade')}</th><th>{tx('board.reviews.col.flags')}</th>
          </tr></thead>
          <tbody>
            {reviewers.length === 0 ? <tr><td colspan={5} class="muted" data-empty>{tx('board.reviews.no_reviewers')}</td></tr>
            : reviewers.map((t) => <tr key={t.id}>
              <td class="work-cell"><WorkLabel number={t.label} title={t.title} to={`/p/${p.id}/sprint/${t.sprintId}/tasks/${t.id}`} /></td>
              <td class="wrap">
                {reviewerName(t)}
                {t.holderVendor && <span class="muted"> · {t.holderVendor}</span>}
                {t.sameVendor && <span class="badge warn" style="margin-left:6px">{tx('board.reviews.same_vendor')}</span>}
              </td>
              <VerdictCell t={t} />
              <td class="num">{t.grade !== undefined ? tx('board.reviews.grade', { grade: t.grade }) : '—'}</td>
              <td class="wrap">{t.flags.length ? t.flags.map((f) => FLAG_WORD[f] ?? '').filter(Boolean).join(', ') : <span class="faint">—</span>}</td>
            </tr>)}
          </tbody>
        </table>
      </div>
      <div class="section-head wf-sec"><h2>{tx('board.reviews.findings_of_round', { n: round.number })}</h2><span class="count">{round.findings.length}</span></div>
      <div class="table-wrap">
        <table class="table" aria-label={tx('board.reviews.findings_of_round', { n: round.number })}>
          <thead><tr>
            <th>{tx('board.reviews.col.severity')}</th><th class="num">{tx('board.reviews.col.points')}</th><th>{tx('board.reviews.col.statement')}</th>
            <th>{tx('board.reviews.col.finding')}</th><th>{tx('board.reviews.col.reviewer')}</th><th>{tx('board.reviews.col.outcome')}</th>
          </tr></thead>
          <tbody>
            {findings.length === 0 ? <tr><td colspan={6} class="muted" data-empty>{tx('workflow.review.no_findings_the_review_is_clean')}</td></tr>
            : findings.map((f) => { const sev = SEVERITY_WORD[f.settled]; const statement = f.finding?.statement ?? ''; const pts = work.findingPoints(f);
              const decision = series.stuck.find((x) => x.round === n && x.statement === statement && work.decided(x));
              return <tr key={f.id}>
                <td class="wrap">
                  {sev ? <span class={cx('wf-sev', sev[0])}><i />{sev[1]}</span> : '—'}
                  {f.finding?.riskScore !== undefined && <span class="muted"> · {tx('board.reviews.risk', { score: f.finding.riskScore })}</span>}
                </td>
                <td class="num">{f.repeatsFindingId ? '—' : pts}</td>
                <td><StatementRef p={p} statement={statement} /></td>
                <td class="wrap">{f.finding?.text}</td>
                <td class="wrap">{reviewerName(work.wireTask(f.reviewTaskId))}</td>
                <td class="wrap">
                  {f.repeatsFindingId ? tx('board.reviews.outcome.repeats') : importing && f.settled === work.FindingSeverity.MINOR ? tx('board.reviews.note') : tx('board.reviews.outcome.counted')}
                  {!f.repeatsFindingId && statement && stuckIn.has(statement) && <> · <span class="warn-text">{decision ? decisionWords(decision) : tx('board.reviews.stuck_mark')}</span></>}
                </td>
              </tr>; })}
          </tbody>
        </table>
      </div>
    </>}
    {verdicts}
  </div>;
}

