import { expect, test } from 'vitest';
import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { ThreadItemSchema, ThreadToolSchema, ToolKind, ToolStatus } from '@lgtm/api/agents';
import { messageReferences } from '../src/server/agent-thread';
import { toolEditPath } from '../src/tool-output';

test('file pointers keep their position among task and statement references', () => {
  const item = create(ThreadItemSchema, {
    references: [
      { target: { case: 'taskId', value: 'task-1' } },
      { target: { case: 'file', value: { checkoutAgentId: 'lead', path: 'notes/MEMORY.md' } } },
      { target: { case: 'statementNumber', value: 2 } },
      { target: { case: 'file', value: { path: 'missing-checkout.md' } } },
    ],
  });
  expect(messageReferences(item)).toEqual([
    { kind: 'task', taskId: 'task-1' },
    { kind: 'file', checkoutAgentId: 'lead', path: 'notes/MEMORY.md' },
    { kind: 'statement', number: 2 },
  ]);
});

test('only a completed edit with a checkout-relative file receives a Files link', () => {
  const path = (patch: MessageInitShape<typeof ThreadToolSchema>) => toolEditPath(create(ThreadToolSchema, {
    kind: ToolKind.EDIT, status: ToolStatus.COMPLETED, preview: 'File: notes/MEMORY.md\n@@ -1 +1 @@', ...patch,
  }));
  expect(path({})).toBe('notes/MEMORY.md');
  expect(path({ status: ToolStatus.FAILED })).toBeUndefined();
  for (const preview of ['File: ../MEMORY.md', 'File: /notes/MEMORY.md', 'File: .GIT/config', '\nFile: notes/MEMORY.md']) {
    expect(path({ preview })).toBeUndefined();
  }
});
