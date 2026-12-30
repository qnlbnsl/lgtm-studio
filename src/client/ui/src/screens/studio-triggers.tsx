import { useState } from 'preact/hooks';
import type { RepositorySetupResponse, StudioActionTrigger } from '@lgtm/api/checkouts';
import { actionOptions, requestKey } from '../server/agent-actions';
import { captureSession, reason } from '../server/sync';
import { t } from '../texts';

export type Mapping = Pick<StudioActionTrigger, 'event' | 'workflow'>;

const events = [
  ['studio:task_completed', t('triggers.task')],
  ['studio:review_finished', t('triggers.review')],
  ['studio:merge_finished', t('triggers.merge')],
] as const;

function contains(rows: Mapping[], item: Mapping) {
  return rows.some(row => row.event === item.event && row.workflow === item.workflow);
}

export function mappingDiff(before: Mapping[], after: Mapping[]) {
  const lines = (items: Mapping[], other: Mapping[], sign: string) => items
    .filter(item => !contains(other, item))
    .map(({ event, workflow }) => sign + ' ' + JSON.stringify({ event, workflow }));
  return [...lines(before, after, '-'), ...lines(after, before, '+')].join('\n');
}

interface Props {
  data: RepositorySetupResponse;
  disabled: boolean;
  // A new import stages these choices with its other options, and `staged` are the ones that it has.
  stage?: (items: Mapping[]) => void;
  staged?: Mapping[] | undefined;
  /** Only a fresh scan supplies the write target, including for withdrawals. */
  folder?: string;
  refresh?: () => void;
}

export function StudioTriggers({ data, disabled, stage, staged, folder, refresh }: Props) {
  const inv = data.inventory;
  const saved = inv?.actionTriggers ?? [];
  const [draft, edit] = useState<Mapping[]>(staged ?? saved);
  const [busy, pending] = useState(false);
  const [error, report] = useState('');
  const paths = (inv?.studioWorkflows ?? []).map(f => f.path);
  if (!inv) return null;
  const diff = mappingDiff(saved, draft);
  const locked = disabled || busy || (!stage && (!data.mainCheckout || inv.changed));
  const update = (items: Mapping[]) => { edit(items); stage?.(items); };
  const change = (index: number, item: Mapping) => update(draft.map((row, i) => i === index ? item : row));
  const available = events.flatMap(([event]) => paths.map(workflow => ({ event, workflow }))).find(pair => !contains(draft, pair));
  const send = async (action: string, items: Mapping[]) => {
    const scope = captureSession();
    if (!scope || busy || (locked && action !== 'withdraw_trigger') || !folder) return;
    pending(true);
    report('');
    try {
      await scope.clients.files.repositorySetup({
        checkout: { place: { case: 'folderId', value: folder } }, head: inv.head, expectedBranch: inv.branch,
        action, actionTriggers: items,
      }, actionOptions(scope, requestKey(), scope.signal));
      if (scope.isCurrent()) refresh?.();
    } catch (e) { report(reason(e)); }
    finally { pending(false); }
  };
  const approvals = !stage && data.approvedTriggers?.map(({ trigger, revision, setupChanged }) => trigger &&
    <div class="row wrap" key={trigger.event + trigger.workflow} style="overflow-wrap:anywhere">
      <b>{events.find(([event]) => event === trigger.event)?.[1]}</b>
      <span class="mono">{trigger.workflow}</span>
      <span>{setupChanged ? t('triggers.changed') : t('triggers.active', { revision: revision.slice(0, 12) })}</span>
      <button type="button" class="btn sm" disabled={!folder || busy} onClick={() => void send('withdraw_trigger', [trigger])}>
        {t('triggers.withdraw')}
      </button>
    </div>);
  const failure = error && <p role="alert" class="error-text">{error}</p>;
  if (!paths.length && !saved.length || !inv.summary && !stage) {
    return stage ? null : <>{approvals}<p>{inv.summary ? t('triggers.none') : t('triggers.no_setup')}</p>{failure}</>;
  }
  return <>{approvals}<fieldset class="col" disabled={locked} style="min-width:0;gap:var(--space-2);overflow-wrap:anywhere">
    <legend>{t('triggers.title')}</legend>
    <span class="mono">{inv.branch} · {inv.head.slice(0, 12)}</span>
    {!stage && (!data.mainCheckout || inv.changed) && <span role="status">{t('triggers.locked')}</span>}
    {draft.map((item, i) => {
      const missing = !paths.includes(item.workflow);
      const approved = data.approvedTriggers?.find(a => a.trigger?.event === item.event && a.trigger.workflow === item.workflow);
      return <div class="row wrap" key={i}>
        <select class="select" aria-label={t('triggers.event')} value={item.event}
          onChange={e => change(i, { ...item, event: e.currentTarget.value })}>
          {events.map(([event, name]) => <option value={event} disabled={event !== item.event && contains(draft, { ...item, event })}>{name}</option>)}
        </select>
        <select class="select" style="max-width:100%" aria-label={t('triggers.file')} value={item.workflow}
          onChange={e => change(i, { ...item, workflow: e.currentTarget.value })}>
          {missing && <option value={item.workflow}>{item.workflow}</option>}
          {paths.map(workflow => <option value={workflow} disabled={workflow !== item.workflow && contains(draft, { ...item, workflow })}>{workflow}</option>)}
        </select>
        <button type="button" class="btn sm" onClick={() => update(draft.filter((_, j) => j !== i))}>{t('triggers.remove')}</button>
        {missing ? <span class="warn-text">{t('triggers.missing')}</span>
          : !approved && !diff && <>
            <span>{t('triggers.inactive')}</span>
            {!stage && data.state === 'ready' && <button type="button" class="btn sm" onClick={() => void send('approve_trigger', [item])}>
              {t('triggers.approve')}
            </button>}
          </>}
      </div>;
    })}
    <div><button type="button" class="btn sm" disabled={!available || draft.length >= 64}
      onClick={() => available && update([...draft, available])}>{t('triggers.add')}</button></div>
    {diff && <>
      <b>{t('triggers.diff')}</b>
      <pre style="white-space:pre-wrap">{diff}</pre>
      {!stage && <div><button type="button" class="btn primary" onClick={() => void send('save_triggers', draft)}>{t('triggers.save')}</button></div>}
    </>}
  </fieldset>{failure}</>;
}
