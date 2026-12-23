// The add-on step of the guided first run (docs/specs/2026-12-14-addons-home-and-fonts-ui.md, "The first-run step") on a
// server with a catalog of add-ons. Each case runs at the desk and on a phone, in light and in dark.
//
// - The step is the fourth of five and opens with nothing on. Recommended shows six cards, and each kind has a count.
// - Adding ChatGPT Live voice opens the key field under its row, and saving the key turns it on.
// - Adding an add-on that needs another shows what will turn on, and turns both on.
// - Search reaches the whole list, filters and "Show more" narrow and widen it, and a search with no hit says so.
// - "Continue" and "Skip for now" both go to Done without choosing anything, and Back from Done returns here.
// - No sideways scroll at 400 pixels.
import { expect, type Page } from '@playwright/test';
import { mkdirSync } from 'node:fs';
import { resolve } from 'node:path';
import { SettingsService } from '@lgtm/api/settings';
import { studioTest, type StudioSite } from './support/studio/server';
import { workspace } from './support/studio/workspace';
import { startSetup } from './support/welcome';

const exact = { exact: true };
// Pictures are written only when LGTM_ADDONS_SCREENSHOTS names a folder, so an ordinary run leaves tracked files alone.
const shots = process.env.LGTM_ADDONS_SCREENSHOTS;

const guided = studioTest(() => workspace({ freshAddons: true })
  .set(SettingsService.method.watchServiceSettings, [{ settings: { revision: 1n, firstRunDone: false } }]));
guided.use({ ignoreHTTPSErrors: true });

/** Walks the first run of a new server to the add-on step. */
async function addonStep(page: Page, studio: StudioSite) {
  await page.goto(studio.origin + '/#/setup');
  await startSetup(page);
  // The workspace has a signed-in agent, so the agent step offers Continue instead of a skip.
  await page.getByRole('button', { name: 'Continue', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Models for your work', ...exact })).toBeVisible();
  await expect(page.getByRole('alert').or(page.getByRole('table', { name: 'What runs for each kind of work', ...exact })).first()).toBeVisible();
  await page.getByRole('button', { name: /^(Keep defaults and continue|Continue without changing models)$/ }).first().click();
  await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Choose your add-ons', ...exact })).toBeVisible();
}

const rows = (page: Page) => page.getByRole('list', { name: 'Add-ons on this server', ...exact });
const row = (page: Page, name: string) => rows(page).getByRole('listitem').filter({ has: page.getByText(name, exact) });
const cards = (page: Page) => page.getByRole('list', { name: 'Add more add-ons', ...exact }).getByRole('listitem');
const kind = (page: Page, name: string) => page.getByRole('group', { name: 'Kind', ...exact }).getByRole('button', { name: new RegExp('^' + name + ' \\d+$') });

for (const scheme of ['light', 'dark'] as const) {
  guided.describe(scheme, () => {
    guided.use({ colorScheme: scheme });

    guided('the step opens with nothing on, and Recommended shows six cards with counts', async ({ page, studio }, info) => {
      await addonStep(page, studio);
      await expect(page.locator('html')).toHaveAttribute('data-theme', scheme);
      if (info.project.name === 'desktop') await expect(page.getByRole('list', { name: /steps|progress/i }).or(page.locator('.gs-rail')).first()).toContainText('Add-ons');
      else await expect(page.locator('.gs-mstep')).toContainText('4 of 5');
      await expect(row(page, 'Studio MCP server')).toContainText('Off');
      await expect(row(page, 'Studio MCP server').getByRole('button', { name: 'Turn on Studio MCP server', ...exact })).toBeVisible();
      await expect(row(page, 'ChatGPT Live voice')).toHaveCount(0);
      await expect(page.getByText(/On this server · 0 on/i)).toBeVisible();
      await expect(page.getByRole('button', { name: /^Recommended \d+$/ })).toHaveAttribute('aria-pressed', 'true');
      await expect(cards(page)).toHaveCount(6);
      await expect(cards(page).filter({ hasText: 'ChatGPT Live voice' })).toContainText('Voice · Built in');
      await expect(cards(page).filter({ hasText: 'Release watch' })).toContainText('by tomas-lind');
      for (const name of ['Control', 'Voice', 'Widget', 'Dashboard', 'All']) await expect(kind(page, name)).toBeVisible();
      await expect(page.getByRole('button', { name: 'Add-on from a folder or Git link', ...exact })).toBeVisible();
      await expect(page.getByRole('button', { name: 'Continue', ...exact })).toBeEnabled();
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
      if (info.project.name === 'desktop' && shots) {
        mkdirSync(shots, { recursive: true });
        await page.screenshot({ path: resolve(shots, `T4-first-run-${scheme}.png`), animations: 'disabled' });
      }
    });

    guided('an add-on that wants a key opens the key field, and saving the key turns it on', async ({ page, studio }) => {
      await addonStep(page, studio);
      const voice = row(page, 'ChatGPT Live voice');
      await page.getByRole('button', { name: 'Add ChatGPT Live voice', ...exact }).click();
      const sheet = page.getByRole('dialog', { name: 'Turn on ChatGPT Live voice', ...exact });
      await expect(sheet).toContainText('api.openai.com');
      await sheet.getByRole('button', { name: 'Turn on', ...exact }).click();
      await expect(voice).toContainText('Needs a key');
      await expect(page.getByRole('button', { name: 'Add ChatGPT Live voice', ...exact })).toHaveCount(0);
      const key = voice.getByLabel('OpenAI API key', exact);
      await expect(key).toBeVisible();
      await expect(voice.getByRole('button', { name: 'Save key', ...exact })).toBeDisabled();
      await key.fill('sk-test');
      await voice.getByRole('button', { name: 'Save key', ...exact }).click();
      await expect(voice).toContainText('On');
      await expect(key).toHaveCount(0);
      await expect(page.getByText(/\b1 on\b/)).toBeVisible();
      await voice.getByRole('button', { name: 'Turn off ChatGPT Live voice', ...exact }).click();
      await expect(voice).toContainText('Off');
    });

    guided('adding an add-on that needs another shows what turns on and turns both on', async ({ page, studio }) => {
      await addonStep(page, studio);
      const card = cards(page).filter({ hasText: 'Grok bot' });
      await expect(card).toContainText('needs Studio MCP server');
      await expect(card.locator('.addons-needs-mark')).toBeVisible();
      await expect(card.locator('.addons-needs-mark')).toHaveAttribute('aria-hidden', 'true');
      await page.getByRole('button', { name: 'Add Grok bot', ...exact }).click();
      const sheet = page.getByRole('dialog', { name: 'Turn on Grok bot', ...exact });
      await expect(sheet).toContainText('Studio MCP server');
      await expect(sheet).toContainText('Grok bot');
      await sheet.getByRole('button', { name: 'Turn on', ...exact }).click();
      await expect(sheet).toHaveCount(0);
      await expect(row(page, 'Grok bot')).toBeVisible();
      await expect(row(page, 'Studio MCP server')).toContainText(/On|Needs/);
      await expect(page.getByRole('button', { name: 'Add Grok bot', ...exact })).toHaveCount(0);
    });
  });
}

guided('search reaches the whole list, filters and Show more change it, and an empty search says so', async ({ page, studio }) => {
  await addonStep(page, studio);
  const search = page.getByRole('searchbox', { name: 'Search add-ons', ...exact });
  await search.fill('built in');
  await expect(cards(page)).toHaveCount(3);
  await expect(cards(page).filter({ hasText: 'ChatGPT Live voice' })).toBeVisible();
  await search.fill('mira');
  await expect(cards(page)).toHaveCount(2);
  await expect(cards(page).filter({ hasText: 'Review heatmap' })).toBeVisible();
  await search.fill('zzz nothing');
  await expect(page.getByText('No add-on matches.')).toBeVisible();
  await page.getByRole('button', { name: 'Clear', ...exact }).click();
  await expect(search).toHaveValue('');
  await expect(cards(page)).toHaveCount(6);
  await kind(page, 'Widget').click();
  await expect(kind(page, 'Widget')).toHaveAttribute('aria-pressed', 'true');
  await expect(cards(page).first()).toContainText('Widget');
  await page.getByRole('button', { name: /^All \d+$/ }).click();
  await expect(cards(page)).toHaveCount(6);
  await page.getByRole('button', { name: 'Show more', ...exact }).click();
  expect(await cards(page).count()).toBeGreaterThan(6);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
});

guided('Continue and Skip for now both go to Done without an add-on, and Back returns', async ({ page, studio }) => {
  await addonStep(page, studio);
  await page.getByRole('button', { name: 'Continue', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Choose your add-ons', ...exact })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Open Home', ...exact })).toBeVisible();
  await page.getByRole('button', { name: /^(Back|Add repositories)$/ }).click();
  await expect(page.getByRole('heading', { name: 'Choose your add-ons', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await expect(page.getByRole('button', { name: 'Open Home', ...exact })).toBeVisible();
});

guided('the step can be used with the keyboard', async ({ page, studio }) => {
  await addonStep(page, studio);
  const turnOn = row(page, 'Studio MCP server').getByRole('button', { name: 'Turn on Studio MCP server', ...exact });
  await turnOn.focus();
  await page.keyboard.press('Enter');
  const sheet = page.getByRole('dialog', { name: 'Turn on Studio MCP server', ...exact });
  await expect(sheet).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(sheet).toHaveCount(0);
  await expect(turnOn).toBeVisible();
  await expect(row(page, 'Studio MCP server')).toContainText('Off');
});
