import { expect } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

test('the sample Claude Code account dialog also omits login folders', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    await page.goto(web.origin + '/?sample=1#/home');
    await page.getByRole('button', { name: 'Use sample data' }).click();
    await page.evaluate(() => { location.hash = '/harnesses'; });
    await page.getByRole('region', { name: 'Claude Code', exact: true })
      .getByRole('button', { name: 'Add account', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Add account · Claude Code', exact: true });
    await expect(dialog.locator('.signin-folders')).toHaveCount(0);
    await expect(dialog.getByLabel('Name', { exact: true })).toHaveValue('Personal');
    const terminal = dialog.getByRole('button', { name: 'Log in from the terminal', exact: true });
    await expect(terminal).toBeEnabled();
    await dialog.getByLabel('Name', { exact: true }).fill('');
    await expect(terminal).toBeDisabled();
    await expect(terminal).toHaveAccessibleDescription('Give the account a name.');
    await expect(dialog.getByText('Use “Log in from the terminal” for Claude Code. Existing login folders cannot be used safely.', { exact: true })).toBeVisible();
  } finally {
    await web.stop();
  }
});
