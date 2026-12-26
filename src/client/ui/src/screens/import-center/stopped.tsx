// Why an import stopped, in the status of its screen: the reason, the machine, the sign-in and Resume.
//
// Resume belongs to the lead, so it uses the actions of the lead's conversation: a message that the owner typed there
// is sent with it and is never lost.
import { useState } from 'preact/hooks';
import { AgentFailureReason, AgentState } from '@lgtm/api/agents';
import { HARNESSES } from '../../data';
import { cx, Icon } from '../../lib';
import { currentLead, retainedAgent } from '../../server/agent-records';
import { isRefusal, useStanding } from '../../server/sign-in-standing';
import { captureSession, type SessionScope } from '../../server/sync';
import { StandingActions, standingText, standingWord } from '../../sign-in-notice';
import { t } from '../../texts';
import type { Agent, Project, State } from '../../types';
import { useRealLeadActions } from '../../ui';
import { agentFailure } from '../chat';

const SIGN_IN_FAILURES: readonly AgentFailureReason[] = [AgentFailureReason.SIGNED_OUT, AgentFailureReason.ACCOUNT_CHANGED, AgentFailureReason.ACCOUNT_UNREADABLE];

/** The lead's record, the machine it ran on, and what is known about its sign-in there. */
function useStop(s: State, scope: SessionScope | null, lead: Agent) {
  const record = scope ? currentLead(scope, lead.id)?.agent ?? retainedAgent(scope, lead.id)?.agent : undefined;
  const failed = record?.state === AgentState.FAILED;
  const bySignIn = failed && !!record.failure && SIGN_IN_FAILURES.includes(record.failure.reason);
  const runnerId = record?.runnerId ?? '';
  const standing = useStanding(scope, s, 'lead:' + lead.id, record?.harness, runnerId);
  const machine = s.machines.find((m) => m.id === runnerId)?.name ?? '';
  const refused = isRefusal(standing?.kind);
  // A lead that failed for its sign-in names the harness even before the sign-ins arrive.
  const reason = !record || !scope ? ''
    : record.state === AgentState.STOPPED ? t('import_center.stopped.by_owner', { machine })
    : !failed ? t('import_center.stopped.stopping', { machine })
    : standing && (refused || bySignIn) ? [!bySignIn && t('import_center.stopped.reason', { machine, reason: agentFailure(record) }), standingText(s, standing)].filter(Boolean).join(' ')
    : bySignIn && record.failure!.reason === AgentFailureReason.SIGNED_OUT
      ? t('signins.standing.signed_out', { harness: HARNESSES[record.harness]?.name ?? record.harness })
    : t('import_center.stopped.reason', { machine, reason: agentFailure(record) });
  return { failed, bySignIn, refused, standing, reason };
}

/** The state of a stopped import in the project tree. */
export function StopWord({ s, project }: { s: State; project: Project }) {
  const [scope] = useState(captureSession);
  const lead = s.agents.find((a) => a.id === project.lead);
  return lead ? <Word s={s} scope={scope} lead={lead} /> : <>{t('mission.state_word.stopped')}</>;
}
function Word({ s, scope, lead }: { s: State; scope: SessionScope | null; lead: Agent }) {
  const { refused, standing, reason } = useStop(s, scope, lead);
  return <span title={reason}>{refused ? standingWord(standing!.kind) : t('mission.state_word.stopped')}</span>;
}

export function ImportStopped({ s, project }: { s: State; project: Project }) {
  const [scope] = useState(captureSession);
  const lead = s.agents.find((a) => a.id === project.lead);
  if (!scope || !lead) return <div class="ic-status" role="status">{t('import_center.status.stopped')}</div>;
  return <StoppedLead key={lead.id} s={s} scope={scope} lead={lead} />;
}

function StoppedLead({ s, scope, lead }: { s: State; scope: SessionScope; lead: Agent }) {
  const { failed, bySignIn, refused, standing, reason } = useStop(s, scope, lead);
  const actions = useRealLeadActions(scope, lead.id, undefined);
  const signIn = standing && (refused || bySignIn && standing.kind !== 'works');
  const again = bySignIn && standing?.kind === 'works';
  return <div class={cx('ic-status ic-stopped', failed && !again && 'errored')} role="status" data-stopped={again ? 'ready' : refused ? 'sign-in' : 'other'}>
    <Icon name={again ? 'circle-check' : failed ? 'circle-alert' : 'circle-stop'} size={15} class={again ? 'success-text' : failed ? 'error-text' : 'muted'} />
    <span class="grow"><b>{t('import_center.status.stopped')}</b>{reason && <> · <span>{reason}</span></>}</span>
    <span class="ic-stopped-actions">
      {signIn && <StandingActions s={s} scope={scope} standing={standing} primary={refused} />}
      {actions.showResume && <button type="button" class={cx('btn sm', !refused && 'primary')} disabled={!actions.canResume} aria-busy={actions.resuming} onClick={() => actions.resume()}>
        <Icon name="play" size={12} />{t('ui.composer.resume')}
      </button>}
    </span>
  </div>;
}

/**
 * The sign-in of the lead that a start continues, on the machine of the import. The server decides with `canResume` whether
 * the lead can start, because it knows which sign-ins and harnesses the lead can use. The page only names the refusal.
 */
export function useResumedLead(s: State, scope: SessionScope | null, projectId: string | undefined) {
  const lead = projectId ? s.projects.find((p) => p.id === projectId)?.lead : undefined;
  const record = scope && lead ? currentLead(scope, lead)?.agent ?? retainedAgent(scope, lead)?.agent : undefined;
  const standing = useStanding(scope, s, 'lead:' + (lead ?? ''), record?.harness, record?.runnerId ?? '');
  return { standing, held: isRefusal(standing?.kind) && !record?.canResume };
}
