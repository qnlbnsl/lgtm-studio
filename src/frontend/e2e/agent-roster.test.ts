import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { serveAgentProbe } from './support/agent-server';
import type {} from './support/agent-roster.probe';

test('Agent links use the conversation route and encode the agent identifier', async ({ page }) => {
  const site = await serveAgentProbe(fileURLToPath(new URL('./support/agent-roster.probe.ts', import.meta.url)));
  try {
    await page.goto(site.origin);
    const path = await page.evaluate(() => window.agentRosterProbe.workerLink('worker/1'));
    expect(path).toBe('/p/project/conversation/worker%2F1');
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
