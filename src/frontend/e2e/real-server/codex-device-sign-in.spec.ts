import { expect, test } from '@playwright/test';
import { seedSignInAccount } from './sign-in-fixtures';
import { exact, machine, signIn } from './support';

test('the browser shows the Codex stand-in address and code, then the signed-in machine', async ({ page, request }) => {
  const client = await machine(request);
  await signIn(page, '/harnesses');
  const harness = page.getByRole('region', { name: 'Codex', ...exact });
  await harness.getByRole('button', { name: 'Add account', ...exact }).click();
  const registry = page.getByRole('dialog', { name: 'Add another Codex account', ...exact });
  await expect(registry.getByRole('textbox', { name: 'Name', ...exact })).toHaveValue('Codex');
  await expect(registry.getByText(`On ${client.name}`, exact)).toBeVisible();
  await expect(registry.getByText('Studio installs the harness on this client and starts its login.', exact)).toBeVisible();
  await expect(registry.getByLabel('Token', exact)).toHaveCount(0);
  await expect(registry.getByRole('button', { name: 'Sign in', ...exact })).toBeEnabled();
  await registry.getByRole('button', { name: 'Cancel', ...exact }).click();
  await expect(registry).toHaveCount(0);

  // The stand-in implements the device sign-in for existing Codex accounts.
  const name = 'Browser sign-in';
  await seedSignInAccount(page, 'codex', name);
  const account = harness.getByRole('group', { name, ...exact });
  const state = account.locator(`[data-machine="${client.id}"]`);
  await expect(state).toHaveText('No session');
  await account.getByRole('button', { name: 'Sign in', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: `Sign in · ${name}`, ...exact });
  await expect(dialog.getByRole('combobox', { name: 'Machine', ...exact })).toHaveValue(client.id);
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();

  const address = 'https://auth.openai.com/codex/device';
  const link = dialog.getByRole('link', { name: address, ...exact });
  const code = dialog.getByText('BROWSER-7', exact);
  await expect(dialog.getByRole('status')).toHaveText('Waiting for approval');
  await expect(link).toHaveAttribute('href', address);
  await expect(link).toHaveAttribute('target', '_blank');
  await expect(code).toBeVisible();

  expect((await request.post('/.harness/approve-codex-device')).status()).toBe(204);
  await expect(dialog.getByRole('status')).toHaveText('Signed in');
  await expect(link).toHaveCount(0);
  await expect(code).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Done', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  await expect(account).toContainText(client.name);
  await expect(state).toHaveText('Works');
  await page.reload();
  await expect(state).toHaveText('Works');
});
