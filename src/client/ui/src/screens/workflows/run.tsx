// The run of a project's workflow: its steps, its agents and their limits, and the starts that wait.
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
  [wf.WorkflowStepState.WORKING]: ['loader', () => t('workflows.run.working'), ''], [wf.WorkflowStepState.DECISION]: ['circle-help', () => t('workflows.run.decision'), 'warn-text'],
  [wf.WorkflowStepState.DONE]: ['circle-check', () => t('workflows.run.done'), 'success-text'], [wf.WorkflowStepState.BLOCKED]: ['triangle-alert', () => t('workflows.run.blocked'), 'warn-text'],
  [wf.WorkflowStepState.FAILED]: ['circle-x', () => t('workflows.run.failed'), 'error-text'],
};

export function RunView({ project }: { project: Project }) {
  const [scope] = useState(captureSession);
  const { run } = wf.useRun(scope, project.id);
  const [busy, setBusy] = useState(''), [refusing, setRefusing] = useState<wf.WorkflowRun['steps'][number] | null>(null), [why, setWhy] = useState('');
  const now = useNow(30_000);
  if (!run) return null;
  const act = async (id: string, call: () => Promise<void>): Promise<boolean> => {
    if (busy) return false;
    setBusy(id);
    try { await call(); return true; } catch (e) { if (scope?.isCurrent()) toast(wf.failure(e), 'error'); return false; } finally { if (scope?.isCurrent()) setBusy(''); }
  };
  const open = run.state === wf.WorkflowRunState.OPEN;
  const version = (n: number) => n ? ' · ' + t('workflows.list.short_version', { version: n }) : '';
  const refuse = async () => { if (refusing && why.trim() && await act(refusing.id, () => wf.decideStep(run.id, refusing.id, refusing.attempt, false, why.trim()))) { setRefusing(null); setWhy(''); } };
  return <section class="wfb-run" aria-label={t('workflows.run.title')}>
    <header><h2><a href={href(placePath(wf.refOf({ ref: run.workflow })) + (run.workflowVersion ? '?version=' + run.workflowVersion : ''))}>{run.workflowName}</a></h2><span class="muted">{t('workflows.run.number', { number: run.number })}{version(run.workflowVersion)}</span>
      <span class="badge outline">{open ? t('workflows.run.open') : run.state === wf.WorkflowRunState.FINISHED ? t('workflows.run.finished') : t('workflows.run.stopped')}</span><span class="grow" />
      {open && <span class="muted num">{t('workflows.run.agents_now', { now: run.agentsNow, limit: run.agentLimit })}</span>}</header>
    {run.diagnostics.map((d) => <p class="callout warn" role="alert" key={d.stepId + d.action + d.target}><Icon name="triangle-alert" size={15} /><span>{d.sentence}</span></p>)}
    {run.steps.length > 0 && <ol class="wfb-run-steps">{run.steps.map((x) => { const [icon, word, tone] = states[x.state] ?? ['circle', () => '', '']; const at = (id: string) => busy === id;
      return <li key={x.id}><Icon name={icon} size={15} class={tone} /><div><strong>{x.name}</strong> <span class={tone}>{word()}</span>{x.attempt > 1 && <span class="muted"> · {t('workflows.run.attempt', { attempt: x.attempt })}</span>}{x.agentId && <> · <a class="link" href={href(`/p/${project.id}/conversation/${x.agentId}`)}>{t('workflows.run.agent')}</a></>}{x.result && <p class="wfb-step-text">{x.result}</p>}</div>
        <span class="row">{open && x.state === wf.WorkflowStepState.DECISION && x.ownerDecides && <><button type="button" class="btn" disabled={!!busy} onClick={() => setRefusing(x)}>{t('workflows.run.refuse')}</button><button type="button" class="btn primary" disabled={!!busy} aria-busy={at(x.id)} onClick={() => void act(x.id, () => wf.decideStep(run.id, x.id, x.attempt, true, ''))}>{t('workflows.run.accept')}</button></>}
          {open && (x.state === wf.WorkflowStepState.BLOCKED || x.state === wf.WorkflowStepState.FAILED) && <button type="button" class="btn" disabled={!!busy} aria-busy={at(x.id)} onClick={() => void act(x.id, () => wf.retryStep(run.id, x.id, x.attempt))}>{t('workflows.run.retry')}</button>}</span></li>; })}</ol>}
    {run.queue.length > 0 && <div><h3>{t('workflows.run.queue')}</h3><ul class="wfb-run-steps" aria-label={t('workflows.run.queue')}>{run.queue.map((q) => <li key={q.id}><Icon name="clock" size={15} class="warn-text" /><div><strong>{q.profileName}</strong>{q.work && <> · {q.work}</>}<p>{q.reason}</p>{q.queuedAt && <small class="muted">{ago(timestampMs(q.queuedAt), now)}</small>}</div>
      <button type="button" class="btn" disabled={!!busy} aria-busy={busy === q.id} onClick={() => void act(q.id, () => wf.cancelQueuedStart(q.id))}>{t('workflows.run.cancel')}</button></li>)}</ul></div>}
    <ul class="wfb-run-agents" aria-label={t('workflows.editor.agents')}>{run.agents.map((a) => <li key={a.id}><a href={href(placePath(wf.refOf({ ref: a.profile })) + (a.profileVersion ? '?version=' + a.profileVersion : ''))}>{a.profileName}</a>{version(a.profileVersion)} <span class="muted num">{a.now}/{a.limit}</span>{a.revoked && <span class="badge error">{t('workflows.state.revoked')}</span>}</li>)}</ul>
    {refusing && <Dialog title={t('workflows.run.refuse_title', { name: refusing.name })} onClose={() => !busy && setRefusing(null)} onSubmit={() => void refuse()} foot={<><button type="button" class="btn" disabled={!!busy} onClick={() => setRefusing(null)}>{t('workflows.common.cancel')}</button><button type="submit" class="btn primary" disabled={!!busy || !why.trim()}>{t('workflows.run.refuse')}</button></>}>
      <label class="field"><span>{t('workflows.run.reason')}</span><textarea class="input" rows={4} value={why} onInput={(e) => setWhy(e.currentTarget.value)} /></label></Dialog>}
  </section>;
}
