import { create } from '@bufbuild/protobuf';
import { AgentControl, AgentSchema, AgentState, HarnessChoiceSchema } from '@lgtm/api/agents';
import { InteractiveSupport } from '@lgtm/api/harness_settings';
import { expect, test } from '@playwright/test';
import { canTakeAgent, agentInputFence, interactiveSupportText } from '../src/server/interactive';

test('only the agent’s own proven machine and harness enable agent takeover', () => {
  const agent = create(AgentSchema, { clientId: 'studio', harness: 'claude', state: AgentState.IDLE });
  const available = create(HarnessChoiceSchema, { clientId: agent.clientId, harness: agent.harness, interactiveSupport: InteractiveSupport.AVAILABLE });
  expect(canTakeAgent(agent, [available])).toBe(true);
  expect(canTakeAgent(agent, [{ ...available, clientId: 'field' }, { ...available, harness: 'codex' }])).toBe(false);
  expect(canTakeAgent(agent, [{ ...available, interactiveSupport: InteractiveSupport.MACHINE_UNSUPPORTED }])).toBe(false);
  for (const control of [AgentControl.TAKING_OVER, AgentControl.OWNER, AgentControl.GIVING_BACK]) {
    expect(canTakeAgent({ ...agent, control }, [available])).toBe(false);
  }
  for (const control of [AgentControl.TAKE_OVER_FAILED, AgentControl.GIVE_BACK_FAILED]) {
    expect(canTakeAgent({ ...agent, control }, [available])).toBe(true);
  }
  expect(canTakeAgent({ ...agent, stopping: true }, [available])).toBe(false);
  expect(canTakeAgent({ ...agent, state: AgentState.STOPPED }, [available])).toBe(false);
});

test('terminal input is fenced by the owner control revision', () => {
  const agent = create(AgentSchema, { state: AgentState.WORKING, controlRevision: 4n });
  for (const control of [AgentControl.AGENT, AgentControl.TAKING_OVER, AgentControl.GIVING_BACK, AgentControl.GIVE_BACK_FAILED, AgentControl.TAKE_OVER_FAILED]) {
    expect(agentInputFence({ ...agent, control })).toBeUndefined();
  }
  const owner = { ...agent, control: AgentControl.OWNER };
  expect(agentInputFence(owner)).toBe(4n);
  expect(agentInputFence({ ...owner, state: AgentState.FAILED })).toBeUndefined();
  expect(agentInputFence(undefined)).toBeUndefined();
});

test('interactive support supplies the reported capability reason', () => {
  expect(interactiveSupportText(undefined)).toBe(interactiveSupportText(InteractiveSupport.HARNESS_UNPROVEN));
  expect(interactiveSupportText(InteractiveSupport.MACHINE_UNSUPPORTED)).toBe('This machine does not support Interactive.');
  expect(interactiveSupportText(InteractiveSupport.NO_MACHINE)).toBe('No machine reports support for Interactive.');
});
