import { expect } from '@playwright/test';
import { desktopAddons, goTo, openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

const test = studioTest(() => workspace());
test.use({ ignoreHTTPSErrors: true });

const own = /^My queue/;

test('community add-ons stay off on this device until its owner turns them on', async ({ page, studio }) => {
  await desktopAddons(page, { on: false });
  await openStudio(page, studio, '/settings?section=addons');
  const community = page.getByRole('switch', { name: 'Community add-ons on this device' });
  await expect(community).not.toBeChecked();
  const row = page.getByRole('table', { name: 'Add-ons' }).getByRole('row').filter({ has: page.getByRole('button', { name: own }) });
  await expect(row).toContainText('Off on this device');

  await community.click();
  await expect(community).toBeChecked();
  await expect(row).not.toContainText('Off on this device');
  await expect(row).toContainText('On');
  // The choice belongs to the desktop, so a reload keeps it.
  await page.reload();
  await expect(community).toBeChecked();
  await community.click();
  await expect(row).toContainText('Off on this device');
});

test('a community dashboard leaves Home while the switch is off, and returns with it', async ({ page, studio }, info) => {
  await desktopAddons(page, { on: true });
  await openStudio(page, studio, '/settings?section=addons');
  await page.getByRole('button', { name: 'Add Night shift', exact: true }).click();
  const panel = page.getByRole(info.project.name === 'phone' ? 'dialog' : 'complementary', { name: 'Night shift', exact: true });
  await expect(panel.getByRole('switch')).toBeChecked();
  const tab = page.locator('.hc-tabs').getByRole('link', { name: /^Night shift/ });
  const community = page.getByRole('switch', { name: 'Community add-ons on this device' });
  await goTo(page, '/home');
  await expect(tab).toBeVisible();
  await goTo(page, '/settings?section=addons');
  await community.click();
  await goTo(page, '/home');
  await expect(page.locator('.hc-tabs')).toBeVisible();
  await expect(tab).toHaveCount(0);
  await goTo(page, '/settings?section=addons');
  await community.click();
  await goTo(page, '/home');
  await expect(tab).toBeVisible();
});

for (const [reason, text] of [['failed', 'Off after repeated failed starts'], ['reinstalled', 'Off after an update or reinstallation']] as const) {
  test(`the page says why the switch is off: ${reason}`, async ({ page, studio }) => {
    await desktopAddons(page, { on: false, reason });
    await openStudio(page, studio, '/settings?section=addons');
    await expect(page.getByText(text, { exact: true })).toBeVisible();
    await page.getByRole('switch', { name: 'Community add-ons on this device' }).click();
    await expect(page.getByText(text, { exact: true })).toHaveCount(0);
  });
}
