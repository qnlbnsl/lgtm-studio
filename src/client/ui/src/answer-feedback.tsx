import { MessageDelivery, MessageOrigin, MessageUndeliveredReason, ThreadItemKind, type ThreadItem } from '@lgtm/api/agents';
import { requestAnswerPending } from './server/agent-actions';
import { openThreadView } from './server/agent-thread';
import { currentRequest, questionSubmission } from './server/requests';
import { captureSession, type SessionScope } from './server/sync';
import { t } from './texts';
import type { Request } from './types';

export function ownerAnswerId(item: ThreadItem) {
  return item.kind === ThreadItemKind.USER && item.origin === MessageOrigin.OWNER ? item.answeredRequestId : undefined;
}

export interface OwnerReply {
  id: string;
  delivery: MessageDelivery;
  prompt?: { title: string; text: string; accepted: boolean; reply: string };
}

// ask_owner sends the agent a full prompt. Prefer the exact question from
// the linked record because both the question and answer can contain quotes.
// Older records can fall outside the request feed. Only split an unambiguous
// envelope then, otherwise keep the complete message available.
export function ownerReply(scope: SessionScope, agentId: string, item: ThreadItem): OwnerReply | undefined {
  const id = ownerAnswerId(item);
  if (!id || item.content.case !== 'text') return;
  const raw = item.content.value;
  const receipt = { id, delivery: item.delivery };
  const record = currentRequest(scope, id);
  if (record && (record.agentId !== agentId || record.body.case !== 'question')) return receipt;
  const question = record?.body.case === 'question' ? record.body.value.questions[0] : undefined;
  const accepted = 'The owner accepted your recommendation for "';
  const prefix = raw.startsWith(accepted) ? accepted : 'The owner answered "';
  if (!raw.startsWith(prefix)) return receipt;
  const separator = '": ';
  const end = question ? prefix.length + question.text.length : raw.indexOf(separator, prefix.length);
  if (end <= prefix.length || (!question && end !== raw.lastIndexOf(separator))) return receipt;
  const text = raw.slice(prefix.length, end);
  if ((question && question.text !== text) || !raw.startsWith(separator, end)) return receipt;
  return {
    ...receipt, prompt: { title: question?.header || text, text, accepted: prefix === accepted,
      reply: raw.slice(end + separator.length) },
  };
}

const UNDELIVERED: Record<MessageUndeliveredReason, string> = {
  [MessageUndeliveredReason.UNSPECIFIED]: t('mission.lead_note_text.message_not_delivered'),
  [MessageUndeliveredReason.AGENT_STOPPED]: t('thread.undelivered.agent_stopped'),
  [MessageUndeliveredReason.SEND_LIMIT]: t('thread.undelivered.send_limit'),
  [MessageUndeliveredReason.REPLACED]: t('thread.undelivered.replaced'),
  [MessageUndeliveredReason.MACHINE_REFUSED]: t('thread.undelivered.machine_refused'),
  [MessageUndeliveredReason.UNCONFIRMED]: t('thread.undelivered.unconfirmed'),
  [MessageUndeliveredReason.MACHINE_REMOVED]: t('thread.undelivered.machine_removed'),
};

/** Why a message of the owner did not reach its agent. Undefined for every other item. */
export function undeliveredText(item: ThreadItem): string | undefined {
  if (item.kind !== ThreadItemKind.USER || item.origin !== MessageOrigin.OWNER || item.postId ||
    item.delivery !== MessageDelivery.NOT_DELIVERED) return;
  return UNDELIVERED[item.undeliveredReason] ?? UNDELIVERED[MessageUndeliveredReason.UNSPECIFIED];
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
  const result = questionSubmission(scope, r.id);
  const answers = result?.submitted ? result.answers : undefined;
  if (item) return { locked: true, submitted: true, answers, feedback: <AnswerDelivery delivery={item.delivery} /> };
  if (r.status === 'answered' || result?.submitted) {
    return { locked: true, submitted: true, answers, feedback: <span role="status">{brief ? t('permissions.question.waiting') : t('permissions.question.submitted')}</span> };
  }
  if (requestAnswerPending(scope, r.id)) {
    return { locked: true, pending: true, feedback: <span role="status">{t('permissions.question.submitting')}</span> };
  }
  return { locked: false, feedback: result && <span role="alert" class="error-text">{result.error}</span> };
}
