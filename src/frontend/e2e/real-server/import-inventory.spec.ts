import { expect, test } from '@playwright/test';
import { exact, plan, signIn, text } from './support';

test('Start import reconciles the checkout with Studio before asking for approval', async ({ page, request }) => {
  await signIn(page);
  const repo = page.getByRole('navigation', { name: 'Repositories', ...exact })
    .getByRole('link', { name: 'browser-repository', ...exact });
  await repo.click();
  await plan(request, { turns: [[
    { call: { tool: 'set_read_up', result: 'summary', arguments: { text: 'The checkout already contains app.fig.' } } },
    { call: { tool: 'ask_owner', result: 'proposal', arguments: {
      question: 'Start?', import_deliverables: ['Remove stray builder report'],
    } } },
  ]] });
  await page.getByRole('button', { name: 'Start import', ...exact }).click();
  const dock = page.locator('[data-waiting-dock]');
  await expect(dock).toContainText('Record design sources');
  await expect(dock).toContainText('Record sample-data mockups');
  await expect(dock).not.toContainText('builder report');
  await plan(request, { turns: [[text('Review the draft.')]] });
  await dock.getByRole('radio', { name: /Start import project/ }).check();
  await dock.getByRole('button', { name: 'Send answer', ...exact }).click();
  const draft = page.getByRole('complementary', { name: 'Import requirements' });
  await expect(draft).toContainText('Record design sources');
  await expect(draft).toContainText('Record sample-data mockups');
  await expect(draft).toContainText('interactive demo');
  await expect(draft).not.toContainText('builder report');
});
