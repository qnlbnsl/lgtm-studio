import { expect, test } from '@playwright/test';
import { exact, machine, signIn } from './support';

test('the browser shows the Codex stand-in address and code, then the signed-in machine', async ({ page, request }) => {
  const client = await machine(request);
  await signIn(page, '/harnesses');
  const harness = page.getByRole('region', { name: 'Codex', ...exact });
  await harness.getByRole('button', { name: 'Add account', ...exact }).click();

  const dialog = page.getByRole('dialog', { name: 'Add account · Codex', ...exact });
  await dialog.getByRole('textbox', { name: 'Name', ...exact }).fill('Browser sign-in');
  await dialog.getByRole('combobox', { name: 'Machine', ...exact }).selectOption(client.id);
  await dialog.getByRole('radio', { name: 'A separate sign-in', ...exact }).check();
  await dialog.getByRole('button', { name: 'Add account', ...exact }).click();

  const address = 'https://auth.openai.com/codex/device';
  const link = dialog.getByRole('link', { name: address, ...exact });
  const code = dialog.getByText('BROWSER-7', exact);
  await expect(link).toHaveAttribute('href', address);
  await expect(code).toBeVisible();

  expect((await request.post('/.harness/approve-codex-device')).status()).toBe(204);
  await expect(dialog.getByRole('status')).toHaveText('Signed in');
  await expect(link).toHaveCount(0);
  await expect(code).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Done', ...exact }).click();
  // The account's row shows the machine and its state in their own columns.
  const account = harness.getByRole('group', { name: 'Browser sign-in', ...exact });
  await expect(account).toContainText(client.name);
  await expect(account.getByText('Works', exact)).toBeVisible();
});
