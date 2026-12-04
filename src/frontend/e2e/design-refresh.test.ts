import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { serveAgentProbe } from './support/agent-server';
import type {} from './support/design-refresh.probe';

test('a design refresh retains the previous snapshot until the new watch answers', async ({ page }) => {
  const entry = fileURLToPath(new URL('./support/design-refresh.probe.tsx', import.meta.url));
  const watchedModule = fileURLToPath(new URL('../src/server/mockups.ts', import.meta.url));
  const site = await serveAgentProbe(entry, [{
    name: 'design-watch-session',
    enforce: 'pre',
    resolveId(source, importer) {
      if (source === './sync' && importer === watchedModule) return '\0design-watch-session';
    },
    load(id) {
      if (id !== '\0design-watch-session') return;
      return `export const captureSession = () => window.designWatchScope;
        export const expireSession = () => false;
        export const reason = (error) => error.message;`;
    },
  }]);
  try {
    await page.goto(site.origin);
    const refresh = page.getByRole('button', { name: 'Refresh' });
    const snapshot = page.getByTestId('snapshot');
    await expect(snapshot).toHaveText('2');
    await refresh.click();
    await expect(page.getByRole('status')).toHaveText('Pending');
    await expect(snapshot).toHaveText('2');
    await expect.poll(() => page.evaluate(() => window.designWatch.firstAborted())).toBe(true);
    await page.evaluate(() => window.designWatch.fail());
    await expect(page.getByRole('alert')).toHaveText('The design read failed.');
    await expect(snapshot).toHaveText('2');
    await refresh.click();
    await expect(page.getByRole('alert')).toHaveCount(0);
    await page.evaluate(() => window.designWatch.record(3));
    await expect(snapshot).toHaveText('3');
    await expect(page.getByRole('status')).toHaveCount(0);
  } finally {
    await site.stop();
  }
});
