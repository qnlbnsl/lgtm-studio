import { AgentState, RunModeChangeState, type Agent, type HarnessChoice } from '@lgtm/api/agents';
import { InteractiveSupport, RunMode } from '@lgtm/api/harness_settings';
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

export const modeChanging = (agent: Agent): boolean => agent.runModeChange === RunModeChangeState.CHANGING;
export const modeChangeFailed = (agent: Agent): boolean => agent.runModeChange === RunModeChangeState.FAILED;

/** An ACP agent changes to the interactive mode where its machine proved the harness. */
export function canTakeAgent(agent: Agent, choices: readonly HarnessChoice[]): boolean {
  const { clientId, harness } = agent;
  return activeSession(agent) && agent.runMode !== RunMode.INTERACTIVE && !modeChanging(agent) &&
    choices.some((choice) => choice.clientId === clientId && choice.harness === harness &&
      choice.interactiveSupport === InteractiveSupport.AVAILABLE);
}

/** An interactive agent's terminal takes keys while no change of run mode runs. Item X3 owns the typing path. */
export function agentInputFence(agent: Agent | undefined): bigint | undefined {
  return agent && activeSession(agent) && agent.runMode === RunMode.INTERACTIVE && !modeChanging(agent) ? 1n : undefined;
}
