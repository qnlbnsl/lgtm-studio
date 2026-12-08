import { expect, test } from '@playwright/test';
import { exact, machine, signIn } from './support';

for (const width of [1440, 390]) {
  test(`Claude Code explains its machine login and disabled sign-in controls at ${width} pixels`, async ({ page, request }) => {
    await page.setViewportSize({ width, height: 900 });
    const client = await machine(request);
    await signIn(page, '/harnesses');
    const card = page.getByRole('region', { name: 'Claude Code', ...exact });
    const local = card.getByRole('group', { name: client.name, ...exact })
      .filter({ has: page.getByRole('heading', { name: client.name, ...exact }) });
    await expect(local).toContainText('Signed in on this machine. Studio needs its own sign-in to run agents.');
    await expect(card.locator('.badge').first()).toHaveText('Signed in on 0 machines');
    await local.getByRole('button', { name: 'Log in from the terminal', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'Add account · Claude Code', ...exact });
    const name = dialog.getByLabel('Name', exact);
    const terminal = dialog.getByRole('button', { name: 'Log in from the terminal', ...exact });
    const add = dialog.getByRole('button', { name: 'Add account', ...exact });
    await expect(name).toHaveValue('Personal');
    await expect(dialog.getByLabel('Machine', exact)).toHaveValue(client.id);
    await expect(terminal).toBeEnabled();
    await expect(add).toHaveAccessibleDescription('Paste a token to add the account, or log in from the terminal.');
    await name.fill('');
    await expect(terminal).toBeDisabled();
    await expect(terminal).toHaveAccessibleDescription('Give the account a name.');
    await expect(add).toHaveAccessibleDescription('Give the account a name.');
    await name.fill('Personal');
    await dialog.getByLabel('Token', exact).fill('fixture-setup-token');
    await expect(add).toBeEnabled();
    expect(await dialog.evaluate((el) => el.scrollWidth)).toBeLessThanOrEqual(width);
    await dialog.getByRole('button', { name: 'Cancel', ...exact }).click();
  });
}

test('a saved Studio account makes Claude Code ready and leaves the next suggested name unique', async ({ page }) => {
  await signIn(page, '/harnesses');
  const card = page.getByRole('region', { name: 'Claude Code', ...exact });
  await card.getByRole('button', { name: 'Add account', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Add account · Claude Code', ...exact });
  await dialog.getByLabel('Token', exact).fill('fixture-setup-token');
  await dialog.getByRole('button', { name: 'Add account', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  await expect(card.getByRole('group', { name: 'Personal', ...exact })).toContainText('Works');
  await expect(card.locator('.badge').first()).toHaveText('Signed in on 1 machine');
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await card.getByRole('button', { name: 'Add account', ...exact }).click();
    await expect(dialog.getByLabel('Name', exact)).toHaveValue('Personal 2');
    await expect(dialog.getByRole('button', { name: 'Log in from the terminal', ...exact })).toBeEnabled();
    await dialog.getByRole('button', { name: 'Cancel', ...exact }).click();
  }
});
