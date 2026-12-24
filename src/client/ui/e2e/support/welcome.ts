// The welcome of the guided first run shows before the connection screen while no server is chosen.
// Specs that type a server address pass it with "Studio server", as a person who runs their own server does.
import { expect, type Page } from '@playwright/test';

export async function passWelcome(page: Page): Promise<void> {
  const address = page.getByLabel('Server address', { exact: true });
  const card = page.getByRole('region', { name: 'Studio server', exact: true });
  await expect(address.or(card).first()).toBeVisible();
  if (await card.isVisible()) await card.getByRole('button', { name: 'Connect', exact: true }).click();
}

/** Starts the guided first run at its welcome step with "Personal", which opens the agent step. */
export async function startSetup(page: Page): Promise<void> {
  await page.getByRole('region', { name: 'Personal', exact: true }).getByRole('button', { name: 'Start', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Choose your agents', exact: true })).toBeVisible();
}
