import { AgentControl, AgentState, type Agent, type HarnessChoice } from '@lgtm/api/agents';
import { InteractiveSupport } from '@lgtm/api/harness_settings';
import { t } from '../texts';

export function interactiveSupportText(support: InteractiveSupport | undefined): string {
  switch (support) {
    case InteractiveSupport.AVAILABLE: return t('interactive.available');
    case InteractiveSupport.MACHINE_UNSUPPORTED: return t('interactive.machine_unsupported');
    case InteractiveSupport.NO_MACHINE: return t('interactive.no_machine');
    default: return t('interactive.harness_unproven');
  }
}

export const activeSession = ({ state, stopping }: Agent): boolean =>
  !stopping && (state === AgentState.IDLE || state === AgentState.WORKING);

export function canTakeAgent(agent: Agent, choices: readonly HarnessChoice[]): boolean {
  const { control, clientId, harness } = agent;
  return activeSession(agent) && (control === AgentControl.UNSPECIFIED || control === AgentControl.AGENT ||
    control === AgentControl.TAKE_OVER_FAILED || control === AgentControl.GIVE_BACK_FAILED) &&
    choices.some((choice) => choice.clientId === clientId && choice.harness === harness &&
      choice.interactiveSupport === InteractiveSupport.AVAILABLE);
}

export function agentInputFence(agent: Agent | undefined): bigint | undefined {
  return agent && activeSession(agent) && agent.control === AgentControl.OWNER ? agent.controlRevision : undefined;
}
