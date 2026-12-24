import { create } from '@bufbuild/protobuf';
import { AgentFailureReason, AgentSchema, AgentState } from '@lgtm/api/agents';
import { expect, test } from '@playwright/test';
import { emptyHarnessesText } from '../src/auth-copy';
import { refusedAgentSignIn } from '../src/server/agent-copy';

test('only an account refusal targets a sign-in', () => {
  const agent = { state: AgentState.FAILED, signInId: 'account' };
  expect(refusedAgentSignIn(create(AgentSchema, { ...agent, failure: { beforeStart: true, reason: AgentFailureReason.OTHER } }))).toBeUndefined();
  expect(refusedAgentSignIn(create(AgentSchema, { ...agent, failure: { beforeStart: true, reason: AgentFailureReason.SIGNED_OUT } }))).toBe('account');
});

test('an empty harness list defers to pending machine approval', () => {
  expect(emptyHarnessesText(0, true)).toBeUndefined();
  expect(emptyHarnessesText(0)).toBe('No harness detected');
  expect(emptyHarnessesText(1)).toBeUndefined();
});
