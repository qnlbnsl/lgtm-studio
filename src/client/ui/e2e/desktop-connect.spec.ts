import { expect, test } from '@playwright/test';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { build } from 'vite';
import { serveWebsite } from './support/repository-server';

// The desktop ships the same fixed-origin website as Compose. The usual
// website fixture clears VITE_LGTM_SERVER and cannot reproduce that build.
test('Connect retries the typed server without opening Personal in a packaged app', async ({ page }) => {
  test.slow();
  const directory = await mkdtemp(join(tmpdir(), 'studio-connect-'));
  try {
    const web = process.env.STUDIO_TEST_WEB;
    if (!web) await build({
      root: resolve(import.meta.dirname, '..'),
      define: { 'import.meta.env.VITE_LGTM_SERVER': JSON.stringify('/') },
      build: { outDir: directory }, logLevel: 'error',
    });
    const site = await serveWebsite(web || directory);
    try {
      const personal: string[] = [];
      const opened: string[] = [];
      await page.route('**/lgtm.v1.SessionService/GetServer', route => {
        personal.push(route.request().url());
        return route.abort();
      });
      await page.exposeFunction('openStudioServer', (address: string) => { opened.push(address); return false; });
      // Ordinary and connected windows must continue to use their own server.
      await page.goto(site.origin);
      await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible();
      expect(personal.splice(0)).toEqual([site.origin + '/lgtm.v1.SessionService/GetServer']);
      await page.addInitScript(() => {
        Object.assign(window, { studioConnect: { open: (address: string) => Reflect.get(window, 'openStudioServer')(address) } });
      });
      await page.goto(site.origin);
      const connect = page.getByRole('button', { name: 'Connect', exact: true });
      await connect.click({ timeout: 5000 });
      const input = page.getByLabel('Server address', { exact: true });
      await expect(input).toHaveValue('');
      const address = 'http://studio.example.test:8790';
      await input.fill(address);
      for (let i = 1; i <= 2; i++) {
        await connect.click();
        await expect.poll(() => opened.length).toBe(i);
        await expect(input).toHaveValue(address);
        await expect(page.getByRole('alert')).toBeVisible();
      }
      expect(opened).toEqual([address, address]);
      // Submitting in the same event as a paste must not retry the old address.
      await input.evaluate((element: HTMLInputElement) => {
        element.value = '/';
        element.dispatchEvent(new Event('input', { bubbles: true }));
        element.form!.requestSubmit();
      });
      await expect(page.getByRole('alert')).toContainText('Personal');
      expect(personal).toHaveLength(0);
      await page.getByRole('button', { name: 'Personal on this computer' }).click();
      await expect.poll(() => personal.length).toBe(1);
    } finally { await site.stop(); }
  } finally { await rm(directory, { recursive: true, force: true }); }
});
