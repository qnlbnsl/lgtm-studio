import { expect, type Page } from '@playwright/test';

export async function checkShippedAgentFiles(page: Page) {
  const check = expect.configure({ timeout: 15_000 });
  for (const name of ['Claude Code settings', 'Codex configuration', 'Gemini settings', 'Cursor settings']) {
    const region = page.getByRole('region', { name, exact: true });
    const fixed = region.getByRole('group', { name: `LGTM Studio's keys of ${name}`, exact: true });
    await check(fixed.locator('pre')).toHaveText(/\S/);
    await check(fixed.getByRole('textbox')).toHaveCount(0);
  }
  const gemini = page.getByRole('textbox', { name: 'Gemini settings', exact: true });
  await check(gemini).toHaveValue(/"usageStatisticsEnabled":\s*false/);
}
