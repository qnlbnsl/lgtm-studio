import { timestampMs } from '@bufbuild/protobuf/wkt';
import { useState } from 'preact/hooks';
import { importActive } from '../../data';
import { overrideImportFinding, workBusy } from '../../server/work-records';
import { t } from '../../texts';
import type { Project } from '../../types';
import type { ProgressInput, Review } from './progress-model';

type FindingProps = { project: Project; input: ProgressInput; row: Review; index: number; finding: string };

export function Finding({ project, input, row, index, finding }: FindingProps) {
  const manifest = input.reviewManifest, assignmentId = row.assignmentId, findingId = row.findingIds?.[index];
  const recorded = input.findingOverrides?.some(o => o.manifest === manifest && o.assignmentId === assignmentId && o.findingId === findingId);
  const label = <><strong>{t('import_plan.finding')}</strong> {finding}</>;
  if (!manifest || !assignmentId || !findingId || recorded || row.overridden || !input.reviewBlocked ||
      row.state !== 'blocked' || !importActive(project)) {
    return <p class="pl-report">{label}{recorded && <strong>{t('import_plan.override_recorded')}</strong>}</p>;
  }
  // A poll may replace the candidate or reorder findings while the owner is typing.
  const request = { projectId: project.id, manifest, assignmentId, findingId };
  return <Override key={JSON.stringify([request, finding])} request={request} finding={finding} paused={!!project.pause} />;
}

function Override({ request, finding, paused }: {
  paused: boolean;
  request: { projectId: string; manifest: string; assignmentId: string; findingId: string }; finding: string;
}) {
  const [step, setStep] = useState<'closed' | 'edit' | 'confirm' | 'recorded'>('closed');
  const [text, setText] = useState('');
  const reason = text.trim(), tooLong = new TextEncoder().encode(reason).length > 1000;
  const busy = workBusy('project:' + request.projectId) || paused;
  const record = async () => {
    if (step !== 'confirm' || !reason || tooLong || busy) return;
    if (await overrideImportFinding({ ...request, reason })) setStep('recorded');
  };
  const editing = step === 'edit';
  return <div class="pl-report pl-finding" data-step={step}>
    <div><strong>{t('import_plan.finding')}</strong>{finding}</div>
    {step === 'closed' ? <button class="btn sm" type="button" disabled={busy} onClick={() => setStep('edit')}>{t('import_plan.override')}</button>
      : step === 'recorded' ? <span role="status">{t('import_plan.override_recorded')}</span>
      : <>
        {editing ? <label>{t('import_plan.reason')}
          <textarea class="textarea" autoFocus required rows={3} value={text} aria-invalid={tooLong}
            onInput={e => setText(e.currentTarget.value)} />
        </label> : <div><strong>{t('import_plan.reason')}</strong>{reason}</div>}
        {tooLong && <span role="alert" class="pl-attention">{t('import_plan.too_long')}</span>}
        {!editing && <div>{t('import_plan.record_override')}</div>}
        <div class="pl-actions">
          {editing ? <button class="btn sm primary" type="button" disabled={busy || !reason || tooLong} onClick={() => setStep('confirm')}>{t('import_plan.review_override')}</button>
            : <>
              <button class="btn sm warn" type="button" disabled={busy} onClick={() => void record()}>{t('import_plan.confirm_override')}</button>
              <button class="btn sm" type="button" disabled={busy} onClick={() => setStep('edit')}>{t('import_plan.edit_reason')}</button>
            </>}
          <button class="btn sm ghost" type="button" disabled={busy} onClick={() => { setText(''); setStep('closed'); }}>{t('import_plan.override_cancel')}</button>
        </div>
      </>}
  </div>;
}

export function OverrideHistory({ input }: { input: ProgressInput }) {
  if (!input.findingOverrides?.length) return null;
  return <section class="pl-overrides">
    <h4 class="ip-head">{t('import_plan.override_history')}</h4>
    {input.findingOverrides.map(o => {
      const time = o.recordedAt && new Date(timestampMs(o.recordedAt));
      return <article key={JSON.stringify([o.manifest, o.assignmentId, o.findingId])} class="pl-report">
        <header>
          <span title={o.manifest}>{t(o.manifest === input.reviewManifest ? 'import_plan.current_candidate' : 'import_plan.earlier_candidate')}</span>
          {time && <time dateTime={time.toISOString()}>{time.toLocaleString()}</time>}
        </header>
        <div title={o.assignmentId}>{t('import_plan.override_assignment', { id: o.assignmentId.slice(0, 12) })}</div>
        <div><strong>{t('import_plan.finding')}</strong>{o.finding}</div>
        <div><strong>{t('import_plan.reason')}</strong>{o.reason}</div>
      </article>;
    })}
  </section>;
}
