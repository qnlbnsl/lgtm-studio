// The run of a project's workflow: its steps with the workflows that they started, its agents and the limits, and the
// starts that wait.
import { useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { ago, href, Icon, useNow } from '../../lib';
import { toast } from '../../actions';
import { Dialog } from '../../ui';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import type { Project } from '../../types';
import * as wf from '../../server/workflows';
import { placePath } from './shared';

const states: Record<number, [icon: string, word: () => string, tone: string]> = {
  [wf.WorkflowStepState.WAITING]: ['circle', () => t('workflows.run.waiting'), 'muted'], [wf.WorkflowStepState.QUEUED]: ['clock', () => t('workflows.run.queued'), 'warn-text'],
  [wf.WorkflowStepState.WORKING]: ['loader-circle', () => t('workflows.run.working'), ''], [wf.WorkflowStepState.DECISION]: ['circle-help', () => t('workflows.run.decision'), 'warn-text'],
  [wf.WorkflowStepState.DONE]: ['circle-check', () => t('workflows.run.done'), 'success-text'], [wf.WorkflowStepState.BLOCKED]: ['triangle-alert', () => t('workflows.run.blocked'), 'warn-text'],
  [wf.WorkflowStepState.FAILED]: ['circle-x', () => t('workflows.run.failed'), 'error-text'],
};

type Step = wf.WorkflowRun['steps'][number];
/** What the buttons of every level share: one call at a time, and the step whose refusal needs a reason. */
interface Calls { project: Project; busy: string; act: (id: string, call: () => Promise<void>) => void; refuse: (run: wf.WorkflowRun, step: Step) => void }
const version = (n: number) => n ? ' · ' + t('workflows.list.short_version', { version: n }) : '';
const limits: Record<number, (now: number, limit: number) => string> = {
  [wf.WorkflowLimitKind.TEST]: (now, limit) => t('workflows.run.tests_now', { now, limit }), [wf.WorkflowLimitKind.ACTION]: (now, limit) => t('workflows.run.actions_now', { now, limit }),
  [wf.WorkflowLimitKind.RUNNER_REQUEST]: (now, limit) => t('workflows.run.requests_now', { now, limit }),
};

/** One run: what it is, its steps with the runs that they started, the starts that wait and its agents. */
function Run({ run, level, calls }: { run: wf.WorkflowRun; level: number; calls: Calls }) {
  const now = useNow(30_000), Title = level ? 'h3' : 'h2';
  const { project, busy, act } = calls, open = run.state === wf.WorkflowRunState.OPEN;
  return <section class="wfb-run" aria-label={level ? run.workflowName : t('workflows.run.title')}>
    <header><Title><a href={href(placePath(wf.refOf({ ref: run.workflow })) + (run.workflowVersion ? '?version=' + run.workflowVersion : ''))}>{run.workflowName}</a></Title><span class="muted">{level ? version(run.workflowVersion).slice(3) : t('workflows.run.number', { number: run.number }) + version(run.workflowVersion)}</span>
      <span class="badge outline">{open ? t('workflows.run.open') : run.state === wf.WorkflowRunState.FINISHED ? t('workflows.run.finished') : t('workflows.run.stopped')}</span><span class="grow" />
      {open && <span class="muted num">{[t('workflows.run.agents_now', { now: run.agentsNow, limit: run.agentLimit }), ...run.limits.map((l) => limits[l.kind]?.(l.now, l.limit) ?? '')].filter(Boolean).join(' · ')}</span>}</header>
    {run.diagnostics.map((d) => <p class="callout warn" role="alert" key={d.stepId + d.sentence}><Icon name="triangle-alert" size={15} /><span>{d.sentence}</span></p>)}
    {run.steps.length > 0 && <ol class="wfb-run-steps">{run.steps.map((x) => { const [icon, word, tone] = states[x.state] ?? ['circle', () => '', '']; const at = busy === run.id + x.id;
      return <li key={x.id} aria-label={x.name}><Icon name={icon} size={15} class={tone} /><div><strong>{x.name}</strong> <span class={tone}>{word()}</span>{x.attempt > 1 && <span class="muted"> · {t('workflows.run.attempt', { attempt: x.attempt })}</span>}{x.agentId && <> · <a class="link" href={href(`/p/${project.id}/conversation/${x.agentId}`)}>{t('workflows.run.agent')}</a></>}{x.workflowName && !x.run && <span class="muted"> · {x.workflowName}</span>}
        {x.result && x.result !== x.waitsFor && <p class="wfb-step-text">{x.result}</p>}
        {x.waitsFor && x.state !== wf.WorkflowStepState.DECISION && <p class="wfb-run-wait">{x.state !== wf.WorkflowStepState.BLOCKED && <span class="muted">{t('workflows.run.waits_for')} </span>}{x.waitsFor}{x.resolver && <span class="badge outline">{t('workflows.run.resolver', { who: x.resolver })}</span>}</p>}</div>
        <span class="row">{open && x.state === wf.WorkflowStepState.DECISION && x.ownerDecides && <><button type="button" class="btn" disabled={!!busy} onClick={() => calls.refuse(run, x)}>{t('workflows.run.refuse')}</button><button type="button" class="btn primary" disabled={!!busy} aria-busy={at} onClick={() => act(run.id + x.id, () => wf.decideStep(run.id, x.id, x.attempt, true, ''))}>{t('workflows.run.accept')}</button></>}
          {x.canStartAgain && <button type="button" class="btn" disabled={!!busy} aria-busy={at} onClick={() => act(run.id + x.id, () => wf.retryStep(run.id, x.id, x.attempt))}>{t('workflows.run.retry')}</button>}</span>
        {x.run && <Run run={x.run} level={level + 1} calls={calls} />}</li>; })}</ol>}
    {run.queue.length > 0 && <div><h3>{t('workflows.run.queue')}</h3><ul class="wfb-run-steps" aria-label={t('workflows.run.queue')}>{run.queue.map((q) => <li key={q.id}><Icon name="clock" size={15} class="warn-text" /><div><strong>{q.profileName}</strong>{q.work && <> · {q.work}</>}<p>{q.reason}</p>{q.queuedAt && <small class="muted">{ago(timestampMs(q.queuedAt), now)}</small>}</div>
      <button type="button" class="btn" disabled={!!busy} aria-busy={busy === q.id} onClick={() => act(q.id, () => wf.cancelQueuedStart(q.id))}>{t('workflows.run.cancel')}</button></li>)}</ul></div>}
    <ul class="wfb-run-agents" aria-label={t('workflows.editor.agents')}>{run.agents.map((a) => <li key={a.id}><a href={href(placePath(wf.refOf({ ref: a.profile })) + `?run=${encodeURIComponent(run.id)}&agent=${encodeURIComponent(a.id)}`)}>{a.profileName}</a>{version(a.profileVersion)} <span class="muted num">{a.now}/{a.limit}</span>{a.revoked && <span class="badge error">{t('workflows.state.revoked')}</span>}</li>)}</ul>
  </section>;
}

export function RunView({ project }: { project: Project }) {
  const [scope] = useState(captureSession);
  const { run } = wf.useRun(scope, project.id);
  const [busy, setBusy] = useState(''), [refusing, setRefusing] = useState<{ runId: string; step: Step } | null>(null), [why, setWhy] = useState('');
  if (!run) return null;
  const act = async (id: string, call: () => Promise<void>): Promise<boolean> => {
    if (busy) return false;
    setBusy(id);
    try { await call(); return true; } catch (e) { if (scope?.isCurrent()) toast(wf.failure(e), 'error'); return false; } finally { if (scope?.isCurrent()) setBusy(''); }
  };
  const refuse = async () => {
    if (!refusing || !why.trim()) return;
    const { runId, step } = refusing;
    if (await act(runId + step.id, () => wf.decideStep(runId, step.id, step.attempt, false, why.trim()))) { setRefusing(null); setWhy(''); }
  };
  return <>
    <Run run={run} level={0} calls={{ project, busy, act: (id, call) => void act(id, call), refuse: (of, step) => setRefusing({ runId: of.id, step }) }} />
    {refusing && <Dialog title={t('workflows.run.refuse_title', { name: refusing.step.name })} onClose={() => !busy && setRefusing(null)} onSubmit={() => void refuse()} foot={<><button type="button" class="btn" disabled={!!busy} onClick={() => setRefusing(null)}>{t('workflows.common.cancel')}</button><button type="submit" class="btn primary" disabled={!!busy || !why.trim()}>{t('workflows.run.refuse')}</button></>}>
      <label class="field"><span>{t('workflows.run.reason')}</span><textarea class="input" rows={4} value={why} onInput={(e) => setWhy(e.currentTarget.value)} /></label></Dialog>}
  </>;
}
