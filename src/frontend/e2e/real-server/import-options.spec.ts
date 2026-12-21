import { expect, test } from '@playwright/test';
import { exact, plan, signIn } from './support';

test('import choices show the actual test commands and accept a Figma export', async ({ page, request }) => {
  await signIn(page);
  await page.getByRole('navigation', { name: 'Repositories', ...exact })
    .getByRole('link', { name: 'browser-repository', ...exact }).click();
  await plan(request, { turns: [[
    { call: { tool: 'ask_owner', result: 'testing-choice', arguments: {
      question: 'The project has a Go suite.', import_choice: 'testing',
    } } },
  ], [
    { call: { tool: 'ask_owner', result: 'design-choice', arguments: {
      question: 'There is no design file.', import_choice: 'design_source',
    } } },
  ]] });
  await page.getByRole('button', { name: 'Start importing', ...exact }).click();
  const dock = page.locator('[data-waiting-dock]');
  await dock.getByText('Review test settings and setup commands').click();
  await expect(dock.locator('pre')).toContainText('go>=1.22');
  await dock.getByText('Configure testing', exact).click();
  await dock.getByRole('button', { name: /Send/ }).click();
  await expect(dock.getByText('I have a Figma file or link', exact)).toBeVisible();
  await dock.getByLabel('Import Figma file').setInputFiles({
    name: 'source.fig', mimeType: 'application/octet-stream', buffer: Buffer.from('fig-kiwi-test'),
  });
  await expect(dock.getByText(/source\.fig/)).toBeVisible();
  await dock.getByRole('button', { name: /Send/ }).click();
  await expect(dock).toHaveCount(0);
  await expect(page.getByText(/Use the attached Figma export/).first()).toBeVisible();
});
