import { useState } from 'preact/hooks';
import { Dialog } from '../ui';
import { t } from '../texts';
import { captureSession, reason } from '../server/sync';
import { reviewAction, setActionApproval, type ActionFile, type Place } from '../server/actions';

export function ActionApproval({ file, place, refresh }: {
  file: ActionFile; place: Place; refresh: () => void;
}) {
  const [review, setReview] = useState<{ file: ActionFile; text: string }>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const scope = captureSession();
  if (!scope || !file.workflowSha256) return null;

  const change = async () => {
    if (pending) return;
    setPending(true);
    setError('');
    try {
      if (!review) {
        const current = await reviewAction(scope, place, file.path);
        if (scope.isCurrent()) setReview(current);
      } else {
        await setActionApproval(scope, place, review.file, !review.file.approved);
        if (scope.isCurrent()) { setReview(undefined); refresh(); }
      }
    } catch (e) {
      if (scope.isCurrent()) setError(reason(e));
    } finally {
      setPending(false);
    }
  };
  const close = () => { if (!pending) { setReview(undefined); setError(''); } };
  const failure = error && <p class="error-text" role="alert">{error}</p>;
  return <>
    <button type="button" class="link" disabled={pending} onClick={() => void change()}>
      {t(file.approved ? 'action_runs.approval.approved' : 'action_runs.approval.review')}
    </button>
    {!review && failure}
    {review && <Dialog title={t('action_runs.approval.title')} size="wide" onClose={close} closeOnNavigation foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{t('action_runs.dispatch.cancel')}</button>
      <button type="button" class={review.file.approved ? 'btn danger' : 'btn primary'} disabled={pending} onClick={() => void change()}>
        {t(review.file.approved ? 'action_runs.approval.withdraw' : 'action_runs.approval.approve')}
      </button>
    </>}>
      <p class="mono" style="overflow-wrap:anywhere">{review.file.path}</p>
      <p>{t(review.file.approved ? 'action_runs.approval.withdraw_hint' : 'action_runs.approval.hint')}</p>
      <pre class="mono" style="overflow:auto;max-height:48vh;tab-size:2">{review.text}</pre>
      {failure}
    </Dialog>}
  </>;
}
