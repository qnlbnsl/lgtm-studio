import { expect, test } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { AgentSchema } from '@lgtm/api/agents';
import { applyAgentPatch } from '../src/server/agent-patch';

test('agent changes clear defaults without losing unrelated work or mutating the prior snapshot', () => {
  const before = create(AgentSchema, { id: 'x', modelId: 'model', task: 'original', paused: true, name: 'one' });
  const change = create(AgentSchema, { id: 'x', name: 'two' });
  const next = applyAgentPatch(before, change, ['name', 'paused', 'modelId']);
  expect(next).toMatchObject({ id: 'x', name: 'two', paused: false, task: 'original' });
  expect(next.modelId).toBeUndefined();
  expect(before).toMatchObject({ paused: true, name: 'one', modelId: 'model' });
});
