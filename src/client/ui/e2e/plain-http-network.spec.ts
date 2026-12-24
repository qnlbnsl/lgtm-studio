// The owner decided on 2026-12-06 that plain HTTP on the local network is a normal way to host LGTM Studio. A page
// at http://studio.example.test, a name that is not loopback, is not a secure context: the browser gives it no
// clipboard call, no crypto.subtle and no crypto.randomUUID. The sign-in still works, and a copy button copies.
import { ProjectService } from '@lgtm/api/projects';
import { SettingsService } from '@lgtm/api/settings';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { observeRepositorySession, serveRepositorySession, serveWebsite, sessionRegistry, test } from './support/repository-server';
import { openStudio, StudioServer } from './support/studio/server';

const host = 'studio.example.test';
const exact = { exact: true };

// Chromium resolves the name of the network to the loopback listeners of the fixtures.
test.use({ launchOptions: { args: [`--host-resolver-rules=MAP ${host} 127.0.0.1`] } });

test('a page over plain HTTP at a network name signs in', async ({ page, website }) => {
  const web = await serveWebsite(website, host);
  const registry = sessionRegistry();
  const service = await serveRepositorySession({ pageOrigin: web.origin, hostname: host, listener: 'network', registry });
  try {
    await observeRepositorySession(page, [web.origin, service.origin]);
    await page.goto(web.origin + '/#/login');
    expect(await page.evaluate(() => [window.isSecureContext, typeof navigator.clipboard, typeof crypto.subtle])).toEqual([false, 'undefined', 'undefined']);
    await expect.poll(() => page.evaluate(() => typeof window.repositorySessionProbe.bridge?.connect)).toBe('function');
    await page.evaluate((address) => window.repositorySessionProbe.bridge!.connect(address), service.origin);
    await page.evaluate(() => { location.hash = '/login'; });
    await page.getByLabel('Password', exact).fill('browser fixture input');
    await page.getByRole('button', { name: 'Sign in', ...exact }).click();
    await expect.poll(() => service.calls().some((call) => call.method === 'signIn')).toBe(true);
    await expect(page.getByRole('alert')).toHaveCount(0);
  } finally {
    await Promise.all([web.stop(), service.stop()]);
  }
});

test('a copy button copies on a page over plain HTTP at a network name', async ({ page, website }) => {
  const web = await serveWebsite(website, host);
  const studio = new StudioServer([ProjectService, SettingsService])
    .set(SettingsService.method.watchServiceSettings, [{ settings: { revision: 1n, firstRunDone: true }, effectiveSiteEnabled: true, effectiveSitePort: 8787 }]);
  const peer = await serveAgentServer({ pageOrigin: web.origin, routes: studio.routes });
  try {
    const address = peer.origin.replace('127.0.0.1', host);
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), address);
    await openStudio(page, { origin: web.origin, address, server: studio });
    await page.evaluate(() => {
      document.addEventListener('copy', (event) => {
        (window as unknown as { copied: string }).copied = (event.target as HTMLTextAreaElement).value;
      });
      location.hash = '/settings?section=remote';
    });
    const command = page.locator('.svc-cmd').first();
    const text = await command.locator('code').innerText();
    expect(text).toMatch(/^ssh -L /);
    await command.getByRole('button', { name: 'Copy the command', ...exact }).click();
    await expect.poll(() => page.evaluate(() => (window as unknown as { copied?: string }).copied)).toBe(text);
  } finally {
    await Promise.all([web.stop(), peer.stop()]);
  }
});
