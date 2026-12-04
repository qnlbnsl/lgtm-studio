import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { serveAgentProbe } from './support/agent-server';
import type {} from './support/agent-roster.probe';

test('Chat bookmarks preserve their agent and query', async ({ page }) => {
  const site = await serveAgentProbe(fileURLToPath(new URL('./support/agent-roster.probe.ts', import.meta.url)));
  try {
    await page.goto(site.origin);
    const paths = await page.evaluate(() => [
      window.agentRosterProbe.alias(['p', 'project', 'chat', 'worker']),
      window.agentRosterProbe.alias(['p', 'project', 'chat']),
      window.agentRosterProbe.alias(['p', 'project', 'chat', 'worker', 'other']),
    ]);
    expect(paths).toEqual(['/p/project/conversation/worker?req=request+1', '/p/project/conversation?req=request+1', undefined]);
  } finally {
    await site.stop();
  }
});

test('the live situation uses the held task and gives failure precedence', async ({ page }) => {
  const site = await serveAgentProbe(fileURLToPath(new URL('./support/agent-roster.probe.ts', import.meta.url)));
  try {
    await page.goto(site.origin);
    const situations = await page.evaluate(() => [
      window.agentRosterProbe.snapshot(),
      window.agentRosterProbe.snapshot({ state: 'failed', failure: { reason: 'Could not start' } }),
      window.agentRosterProbe.snapshot({ state: 'stopped' }),
    ]);
    expect(situations.map((row) => row.lane)).toEqual(['blocked', 'blocked', 'idle']);
    expect(situations[1]?.why).toBe('Could not start');
  } finally {
    await site.stop();
  }
});
