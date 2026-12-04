import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { serveAgentProbe } from './support/agent-server';
import type {} from './support/finished-page.probe';

test('Finished prefers delivery evidence on the recorded source head', async ({ page }) => {
  const site = await serveAgentProbe(fileURLToPath(new URL('./support/finished-page.probe.ts', import.meta.url)));
  try {
    await page.goto(site.origin);
    expect(await page.evaluate(() => {
      const select = () => window.finishedEvidence();
      return select && select();
    })).toEqual(['on-head', 'earlier', 'unverified', 'on-head']);
  } finally {
    await site.stop();
  }
});
