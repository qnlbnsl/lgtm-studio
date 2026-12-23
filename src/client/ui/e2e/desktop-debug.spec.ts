import { expect } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

test('Debug is desktop-only and Show logs follows the native capture and window state', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    await page.addInitScript(() => localStorage.setItem('lgtm:server', 'sample'));
    await page.goto(web.origin + '/#/settings?section=debug');
    await expect(page.getByRole('link', { name: 'Appearance' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Debug' })).toHaveCount(0);
    await page.addInitScript(() => {
      let enabled = false, showing = false, address = '';
      Object.assign(window, { studioDebug: { async command(action: string, value?: string) {
        if (action === 'enable') enabled = true;
        if (action === 'disable') { enabled = showing = false; address = ''; }
        if (action === 'show') showing = enabled;
        if (action === 'hide') showing = false;
        if (action === 'connect') address = value || '';
        if (action === 'disconnect') address = '';
        return { enabled, showing, address, remote: !!address, status: address ? 'Connected' : enabled ? 'Local only' : 'Off' };
      } } });
    });
    await page.goto(web.origin + '/#/settings?section=debug');
    await page.reload();
    const pane = page.locator('.desktop-debug');
    const enable = pane.getByRole('checkbox', { name: 'Enable debug' });
    const show = pane.getByRole('checkbox', { name: 'Show logs' });
    const dest = pane.getByLabel('Collector IP address and port');
    await expect(enable).toBeEnabled();
    await expect(show).toBeDisabled();
    await expect(dest).toBeDisabled();
    await enable.check();
    await show.check();
    await dest.fill('127.0.0.1:4444');
    await pane.getByRole('button', { name: 'Choose pairing file…' }).click();
    await expect(pane.getByRole('status')).toHaveText('Connected');
    await expect(dest).toBeDisabled();
    expect(await pane.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    await page.evaluate(() => window.studioDebug!.command('hide'));
    await expect(show).not.toBeChecked();
    await pane.getByRole('button', { name: 'Disconnect' }).click();
    await expect(pane.getByRole('status')).toHaveText('Local only');
    await show.check();
    await enable.uncheck();
    await expect(show).not.toBeChecked();
    await expect(show).toBeDisabled();
  } finally { await web.stop(); }
});
