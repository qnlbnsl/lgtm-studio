import { create } from '@bufbuild/protobuf';
import { AgentSchema, AgentState, HarnessChoiceSchema, RunModeChangeState } from '@lgtm/api/agents';
import { InteractiveSupport, RunMode } from '@lgtm/api/harness_settings';
import { expect, test } from '@playwright/test';
import * as interactive from '../src/server/interactive';

test('only the agent’s own proven machine and harness enable a run mode change', () => {
  expect(typeof interactive.canChangeRunMode).toBe('function');
  const agent = create(AgentSchema, { clientId: 'studio', harness: 'claude', state: AgentState.IDLE });
  const available = create(HarnessChoiceSchema, { clientId: agent.clientId, harness: agent.harness, interactiveSupport: InteractiveSupport.AVAILABLE });
  expect(interactive.canChangeRunMode(agent, [available])).toBe(true);
  expect(interactive.canChangeRunMode(agent, [{ ...available, clientId: 'field' }, { ...available, harness: 'codex' }])).toBe(false);
  expect(interactive.canChangeRunMode(agent, [{ ...available, interactiveSupport: InteractiveSupport.MACHINE_UNSUPPORTED }])).toBe(false);
  expect(interactive.canChangeRunMode({ ...agent, runMode: RunMode.INTERACTIVE }, [available])).toBe(true);
  expect(interactive.canChangeRunMode({ ...agent, runModeChange: RunModeChangeState.CHANGING }, [available])).toBe(false);
  expect(interactive.canChangeRunMode({ ...agent, runModeChange: RunModeChangeState.FAILED, runModeChangeCause: 'The program did not become idle.' }, [available])).toBe(true);
  expect(interactive.canChangeRunMode({ ...agent, stopping: true }, [available])).toBe(false);
  expect(interactive.canChangeRunMode({ ...agent, state: AgentState.STOPPED }, [available])).toBe(false);
});

test('the chosen lead mode overrides the harness default when the machine supports it', () => {
  expect(typeof interactive.leadRunMode).toBe('function');
  expect(interactive.leadRunMode(InteractiveSupport.AVAILABLE, RunMode.INTERACTIVE)).toBe(RunMode.INTERACTIVE);
  expect(interactive.leadRunMode(InteractiveSupport.AVAILABLE, RunMode.INTERACTIVE, RunMode.ACP)).toBe(RunMode.ACP);
  expect(interactive.leadRunMode(InteractiveSupport.AVAILABLE, undefined, RunMode.INTERACTIVE)).toBe(RunMode.INTERACTIVE);
  expect(interactive.leadRunMode(InteractiveSupport.AVAILABLE, undefined)).toBeUndefined();
  expect(interactive.leadRunMode(InteractiveSupport.AVAILABLE, RunMode.UNSPECIFIED)).toBe(RunMode.ACP);
  expect(interactive.leadRunMode(InteractiveSupport.MACHINE_UNSUPPORTED, RunMode.INTERACTIVE, RunMode.INTERACTIVE)).toBe(RunMode.ACP);
  expect(interactive.leadRunMode(undefined, undefined)).toBe(RunMode.ACP);
});

test('interactive support supplies the reported capability reason', () => {
  expect(interactive.interactiveSupportText(undefined)).toBe(interactive.interactiveSupportText(InteractiveSupport.HARNESS_UNPROVEN));
  expect(interactive.interactiveSupportText(InteractiveSupport.MACHINE_UNSUPPORTED)).toBe('This machine does not support Interactive.');
  expect(interactive.interactiveSupportText(InteractiveSupport.NO_MACHINE)).toBe('No machine reports support for Interactive.');
});
