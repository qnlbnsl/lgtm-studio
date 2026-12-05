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

export function agentInteractiveSupport(agent: Agent, choices: readonly HarnessChoice[]): InteractiveSupport | undefined {
  return choices.find((choice) => choice.clientId === agent.clientId && choice.harness === agent.harness)?.interactiveSupport;
}

export function canChangeRunMode(agent: Agent, choices: readonly HarnessChoice[]): boolean {
  return activeSession(agent) && !modeChanging(agent) && agentInteractiveSupport(agent, choices) === InteractiveSupport.AVAILABLE;
}

export function leadRunMode(support: InteractiveSupport | undefined, saved: RunMode | undefined, picked?: RunMode): RunMode | undefined {
  if (support !== InteractiveSupport.AVAILABLE) return RunMode.ACP;
  // If the settings have not arrived, the server can still use the harness's saved default.
  const mode = picked ?? saved;
  return mode === undefined || mode === RunMode.INTERACTIVE ? mode : RunMode.ACP;
}
