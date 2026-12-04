import { fileURLToPath } from 'node:url';
import { ToolKind, ToolStatus } from '@lgtm/api/agents';
import { expect, test } from '@playwright/test';
import { serveAgentProbe } from './support/agent-server';
import type {} from './support/message-file-reference.probe';

test('file pointers keep their position among task and statement references', async ({ page }) => {
  const probe = await serveAgentProbe(fileURLToPath(new URL('./support/message-file-reference.probe.ts', import.meta.url)));
  try {
    await page.goto(probe.origin);
    await page.waitForFunction(() => !!window.readMessageReferences);
    expect(await page.evaluate(() => window.readMessageReferences({
      references: [
        { target: { case: 'taskId', value: 'task-1' } },
        { target: { case: 'file', value: { checkoutAgentId: 'lead', path: 'notes/MEMORY.md' } } },
        { target: { case: 'statementNumber', value: 2 } },
        { target: { case: 'file', value: { path: 'missing-checkout.md' } } },
      ],
    }))).toEqual([
      { kind: 'task', taskId: 'task-1' },
      { kind: 'file', checkoutAgentId: 'lead', path: 'notes/MEMORY.md' },
      { kind: 'statement', number: 2 },
    ]);
  } finally {
    await probe.stop();
  }
});

test('only a completed edit with a checkout-relative file receives a Files link', async ({ page }) => {
  const probe = await serveAgentProbe(fileURLToPath(new URL('./support/message-file-reference.probe.ts', import.meta.url)));
  try {
    await page.goto(probe.origin);
    await page.waitForFunction(() => !!window.readToolEditPath);
    const paths = await page.evaluate(({ kind, status, failed }) => {
      const edit = { kind, status, preview: 'File: notes/MEMORY.md\n@@ -1 +1 @@' };
      return [
        window.readToolEditPath(edit),
        window.readToolEditPath({ ...edit, status: failed }),
        window.readToolEditPath({ ...edit, preview: 'File: ../MEMORY.md' }),
        window.readToolEditPath({ ...edit, preview: 'File: /notes/MEMORY.md' }),
        window.readToolEditPath({ ...edit, preview: 'File: .GIT/config' }),
        window.readToolEditPath({ ...edit, preview: '\nFile: notes/MEMORY.md' }),
      ];
    }, { kind: ToolKind.EDIT, status: ToolStatus.COMPLETED, failed: ToolStatus.FAILED });
    expect(paths).toEqual(['notes/MEMORY.md', undefined, undefined, undefined, undefined, undefined]);
  } finally {
    await probe.stop();
  }
});
