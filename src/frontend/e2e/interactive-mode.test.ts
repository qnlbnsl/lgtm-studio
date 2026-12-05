import { create } from '@bufbuild/protobuf';
import { AgentSchema, AgentState, HarnessChoiceSchema, RunModeChangeState } from '@lgtm/api/agents';
import { InteractiveSupport, RunMode } from '@lgtm/api/harness_settings';
import { expect, test } from '@playwright/test';
import { canTakeAgent, agentInputFence, interactiveSupportText } from '../src/server/interactive';

test('only the agent’s own proven machine and harness enable agent takeover', () => {
  const agent = create(AgentSchema, { clientId: 'studio', harness: 'claude', state: AgentState.IDLE });
  const available = create(HarnessChoiceSchema, { clientId: agent.clientId, harness: agent.harness, interactiveSupport: InteractiveSupport.AVAILABLE });
  expect(canTakeAgent(agent, [available])).toBe(true);
  expect(canTakeAgent(agent, [{ ...available, clientId: 'field' }, { ...available, harness: 'codex' }])).toBe(false);
  expect(canTakeAgent(agent, [{ ...available, interactiveSupport: InteractiveSupport.MACHINE_UNSUPPORTED }])).toBe(false);
  expect(canTakeAgent({ ...agent, runMode: RunMode.INTERACTIVE }, [available])).toBe(false);
  expect(canTakeAgent({ ...agent, runModeChange: RunModeChangeState.CHANGING }, [available])).toBe(false);
  expect(canTakeAgent({ ...agent, runModeChange: RunModeChangeState.FAILED, runModeChangeCause: 'The program did not become idle.' }, [available])).toBe(true);
  expect(canTakeAgent({ ...agent, stopping: true }, [available])).toBe(false);
  expect(canTakeAgent({ ...agent, state: AgentState.STOPPED }, [available])).toBe(false);
});

test('an interactive agent’s terminal takes keys while no change of run mode runs', () => {
  const agent = create(AgentSchema, { state: AgentState.WORKING, runMode: RunMode.INTERACTIVE });
  expect(agentInputFence(agent)).toBeDefined();
  expect(agentInputFence({ ...agent, runModeChange: RunModeChangeState.FAILED })).toBeDefined();
  expect(agentInputFence({ ...agent, runMode: RunMode.ACP })).toBeUndefined();
  expect(agentInputFence({ ...agent, runModeChange: RunModeChangeState.CHANGING })).toBeUndefined();
  expect(agentInputFence({ ...agent, state: AgentState.FAILED })).toBeUndefined();
  expect(agentInputFence(undefined)).toBeUndefined();
});

test('interactive support supplies the reported capability reason', () => {
  expect(interactiveSupportText(undefined)).toBe(interactiveSupportText(InteractiveSupport.HARNESS_UNPROVEN));
  expect(interactiveSupportText(InteractiveSupport.MACHINE_UNSUPPORTED)).toBe('This machine does not support Interactive.');
  expect(interactiveSupportText(InteractiveSupport.NO_MACHINE)).toBe('No machine reports support for Interactive.');
});
