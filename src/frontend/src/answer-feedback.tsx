import { MessageDelivery, MessageOrigin, ThreadItemKind, type ThreadItem } from '@lgtm/api/agents';
import { requestAnswerPending } from './server/agent-actions';
import { openThreadView } from './server/agent-thread';
import { questionSubmission } from './server/requests';
import { captureSession } from './server/sync';
import { t } from './texts';
import type { Request } from './types';

export function ownerAnswerId(item: ThreadItem) {
  return item.kind === ThreadItemKind.USER && item.origin === MessageOrigin.OWNER ? item.answeredRequestId : undefined;
}

export function AnswerDelivery({ delivery }: { delivery: MessageDelivery }) {
  switch (delivery) {
    case MessageDelivery.NOT_DELIVERED:
      return <strong class="error-text" role="alert">{t('permissions.question.failed')}</strong>;
    case MessageDelivery.BEGAN_TURN:
      return <span role="status">{t('permissions.question.began')}</span>;
    case MessageDelivery.STEERED:
      return <span role="status">{t('permissions.question.steered')}</span>;
    case MessageDelivery.SENT:
      return <span role="status">{t('permissions.question.sending')}</span>;
    default:
      return <span role="status">{t('permissions.question.waiting')}</span>;
  }
}

// Native forms close without a chat message. Only a linked owner message can confirm delivery.
export function questionFeedback(r: Request, brief = false) {
  const scope = captureSession();
  if ('outcome' in r && r.outcome === 'not-delivered') {
    return { locked: true, feedback: <strong class="error-text" role="alert">{t('permissions.question.recover')}</strong> };
  }
  if (!scope || r.status === 'cancelled') return { locked: false, feedback: null };
  const item = openThreadView(r.agent)?.items.findLast((item) => ownerAnswerId(item) === r.id);
  if (item) return { locked: true, feedback: <AnswerDelivery delivery={item.delivery} /> };
  const result = questionSubmission(scope, r.id);
  if (r.status === 'answered' || result?.submitted) {
    return { locked: true, feedback: <span role="status">{brief ? t('permissions.question.waiting') : t('permissions.question.submitted')}</span> };
  }
  if (requestAnswerPending(scope, r.id)) {
    return { locked: true, pending: true, feedback: <span role="status">{t('permissions.question.submitting')}</span> };
  }
  return { locked: false, feedback: result && <span role="alert" class="error-text">{result.error}</span> };
}
