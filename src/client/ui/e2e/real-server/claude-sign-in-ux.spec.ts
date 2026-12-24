import { expect, test, type Page } from '@playwright/test';
import { seedSignInAccount, setFixtureSignInEnabled } from './sign-in-fixtures';
import { exact, machine, signIn } from './support';

const widths = [1440, 390];
const registryName = 'Claude Agent';
const claudeCard = (page: Page) => page.getByRole('region', { name: 'Claude Code', ...exact });
const addAccountDialog = (page: Page) => page.getByRole('dialog', { name: `Add another ${registryName} account`, ...exact });

for (const width of widths) {
  test(`Claude Code explains its machine login and validates a registry sign-in at ${width} pixels`, async ({ page, request }) => {
    await page.setViewportSize({ width, height: 900 });
    const client = await machine(request);
    await signIn(page, '/harnesses');
    const card = claudeCard(page);
    const personal = card.getByRole('group', { name: 'Personal', ...exact });
    await expect(personal.locator(`[data-machine="${client.id}"]`)).toHaveText('Works');
    const rowId = await personal.getAttribute('id');
    expect(rowId).toMatch(/^sign-in-/);
    const signInId = rowId!.slice('sign-in-'.length);

    // The fixture seeds Personal before Playwright starts. Turn it off to expose the machine login.
    await setFixtureSignInEnabled(page, signInId, false);
    try {
      const local = card.getByRole('group', { name: client.name, ...exact })
        .filter({ has: page.getByRole('heading', { name: client.name, ...exact }) });
      await expect(local).toContainText('Signed in on this machine. Studio needs its own sign-in to run agents.');
      await expect(card.getByText('Signed in on 0 machines', exact)).toBeVisible();
      await local.getByRole('button', { name: 'Log in from the terminal', ...exact }).click();

      const dialog = addAccountDialog(page);
      const name = dialog.getByRole('textbox', { name: 'Name', ...exact });
      const login = dialog.getByRole('button', { name: 'Sign in', ...exact });
      await expect(name).toHaveValue(registryName);
      await expect(dialog.getByText(`On ${client.name}`, exact)).toBeVisible();
      await expect(dialog.getByRole('list', { name: 'Ways to sign in', ...exact }).getByRole('listitem')).toHaveCount(1);
      await expect(dialog.getByText('Studio installs the harness on this runner and starts its login.', exact)).toBeVisible();
      await expect(dialog.getByLabel('Token', exact)).toHaveCount(0);
      await expect(login).toBeEnabled();

      await name.fill('');
      await expect(login).toBeDisabled();
      await expect(dialog.getByRole('status')).toHaveText('Give the account a name.');
      await name.fill(' Personal ');
      await expect(login).toBeDisabled();
      await expect(dialog.getByRole('status')).toHaveText('This harness already has an account with that name.');
      await name.fill(registryName);
      await expect(login).toBeEnabled();
      expect(await dialog.evaluate((el) => el.scrollWidth)).toBeLessThanOrEqual(width);
      await dialog.getByRole('button', { name: 'Cancel', ...exact }).click();
      await expect(dialog).toHaveCount(0);
      await expect(card.getByRole('group', { name: registryName, ...exact })).toHaveCount(0);
    } finally {
      await setFixtureSignInEnabled(page, signInId, true);
    }
  });
}

test('Claude Code verifies a saved fixture account and suggests the next unique registry account name', async ({ page, request }) => {
  const client = await machine(request);
  await signIn(page, '/harnesses');
  await seedSignInAccount(page, 'claude', registryName);
  const card = claudeCard(page);
  const account = card.getByRole('group', { name: registryName, ...exact });
  const state = account.locator(`[data-machine="${client.id}"]`);
  await expect(state).toHaveText('Not checked');
  await account.getByRole('button', { name: `Actions for ${registryName}`, ...exact }).click();
  await page.getByRole('menuitem', { name: 'Check sign-in again', ...exact }).click();
  await expect(state).toHaveText('Works');
  await expect(card.getByText('Signed in on 1 machine', exact)).toBeVisible();

  for (const width of widths) {
    await page.setViewportSize({ width, height: 900 });
    await card.getByRole('button', { name: 'Add account', ...exact }).click();
    const dialog = addAccountDialog(page);
    await expect(dialog.getByRole('textbox', { name: 'Name', ...exact })).toHaveValue(`${registryName} 2`);
    await expect(dialog.getByRole('button', { name: 'Sign in', ...exact })).toBeEnabled();
    await dialog.getByRole('button', { name: 'Cancel', ...exact }).click();
    await expect(dialog).toHaveCount(0);
  }
});
