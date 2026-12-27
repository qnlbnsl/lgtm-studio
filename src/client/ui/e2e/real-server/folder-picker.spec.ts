import { expect, test } from '@playwright/test';
import { exact, signIn } from './support';

// The normal real-server project has one desktop viewport. This spec also runs the complete walk on a phone.
for (const [name, width, height] of [['desktop', 1440, 900], ['phone', 390, 844]] as const) {
 test(`the Go runner folder picker navigates, adds and distinguishes missing paths on ${name}`, async ({ page, request }) => {
  await page.setViewportSize({ width, height });
  await signIn(page, '/setup');
  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
  // A fixture has a repository already, but setup can still be visited until it is completed.
  const ready = page.getByRole('button', { name: /^(Skip for now|Continue)$/ }).first();
  await expect(ready).toBeVisible();
  await ready.click();
  await expect(page.getByRole('heading', { name: 'Models for your work', ...exact })).toBeVisible();
  await page.getByRole('button', { name: /^(Keep defaults and continue|Continue with saved choices|Continue without changing models)$/ }).first().click();
  await page.getByRole('button', { name: 'Add folder', ...exact }).click();
  const picker = page.getByRole('dialog', { name: 'Add folder', ...exact });
  const response = await request.get('/.harness/picker');
  expect(response.ok()).toBe(true);
  const { root } = await response.json() as { root: string };
  const path = picker.getByLabel('Folder on Browser machine', exact);
  await path.fill(root);
  await picker.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(picker.getByRole('button', { name: 'Open nested', ...exact })).toBeVisible();
  await expect(picker.getByRole('button', { name: 'Open .hidden', ...exact })).toHaveCount(0);
  await picker.getByLabel('Show hidden folders', exact).check();
  await expect(picker.getByRole('button', { name: 'Open .hidden', ...exact })).toBeVisible();
  await picker.getByRole('button', { name: 'Open nested', ...exact }).click();
  await expect(path).toBeFocused();
  await expect(picker.getByText('Git repository', exact)).toBeVisible();
  await picker.getByRole('button', { name: 'Open picker-repository', ...exact }).click();
  await picker.getByRole('button', { name: 'Up', ...exact }).click();
  await expect(path).toBeFocused();
  await picker.getByRole('navigation', { name: 'Folder breadcrumbs', ...exact }).getByRole('button', { name: 'picker-folders', ...exact }).click();
  for (const [suffix, message] of [
   ['/missing', `Nothing exists at ${root}/missing on Browser machine.`],
   ['/file', `${root}/file is not a folder on Browser machine.`],
  ]) {
   await path.fill(root + suffix);
   await picker.getByRole('button', { name: 'Go', ...exact }).click();
   await expect(picker.getByRole('alert')).toHaveText(message!);
  }
  await path.fill(root + '/nested');
  await picker.getByRole('button', { name: 'Go', ...exact }).click();
  await expect(picker.getByRole('button', { name: 'Add this folder', ...exact })).toBeEnabled();
  if (name === 'phone') {
   const box = await picker.boundingBox(); expect(box?.x).toBe(0); expect(box?.y).toBe(0); expect(box?.width).toBe(width); expect(box?.height).toBe(height);
  }
  await picker.getByRole('button', { name: 'Add this folder', ...exact }).click();
  await expect(picker).toHaveCount(0);
  await expect(page.getByRole('checkbox', { name: /^picker-repository/ })).toBeVisible();
 });
}

test('the Go runner picker shows a disconnected runner plainly', async ({ page, request }) => {
 await page.setViewportSize({ width: 1440, height: 900 });
 await signIn(page, '/setup');
  await expect(page.getByRole('heading', { name: 'Choose your agents', ...exact })).toBeVisible();
 await page.getByRole('button', { name: /^(Skip for now|Continue)$/ }).first().click();
 await page.getByRole('button', { name: /^(Keep defaults and continue|Continue with saved choices|Continue without changing models)$/ }).first().click();
 await page.getByRole('button', { name: 'Add folder', ...exact }).click();
 const picker = page.getByRole('dialog', { name: 'Add folder', ...exact });
 await expect(picker.getByRole('button', { name: 'Add this folder', ...exact })).toBeEnabled();
 expect((await request.post('/.harness/picker-disconnect')).status()).toBe(204);
 for (const viewport of [{ width: 1440, height: 900 }, { width: 390, height: 844 }]) {
  await page.setViewportSize(viewport);
  await expect(picker.getByRole('alert')).toHaveText('Browser machine is disconnected. Reconnect the machine to browse its folders.');
  await expect(picker.getByRole('button', { name: 'Add this folder', ...exact })).toBeDisabled();
 }
});
