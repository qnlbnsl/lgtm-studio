import { expect } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

test('the agent task table fits beside the conversation at 1440 pixels', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The check measures the side-by-side layout.');
  const web = await serveWebsite(website);
  try {
    await page.goto(web.origin + '/?sample=1#/home');
    await page.getByRole('button', { name: 'Use sample data' }).click();
    await expect(page.locator('.app')).toBeVisible();
    await page.evaluate(() => {
      const { state } = window.lgtm.store;
      state.tasks.find((task) => task.id === 't19')!.title = 'Keep the scroll position when returning to a conversation and keep the Latest button in reach';
      state.agents.find((agent) => agent.id === 'threads-tw')!.name = 'Website navigation test writer';
      location.hash = '/p/console/conversation/threads-lead';
    });
    const table = page.locator('.agp table');
    await expect(page.locator('.mc-talk')).toBeVisible();
    await expect(table.getByRole('columnheader', { name: 'Size' })).toBeVisible();
    const fits = await table.evaluate((element) => {
      const page = element.closest('.agp')!.getBoundingClientRect();
      const wrapper = element.parentElement!;
      const right = Math.min(page.right, wrapper.getBoundingClientRect().right);
      const cells = [...element.querySelectorAll('td:last-child, td:nth-child(4)')];
      return {
        table: Math.ceil(element.getBoundingClientRect().right - right),
        clipped: cells.some((cell) => cell.scrollWidth > cell.clientWidth || cell.getBoundingClientRect().right > right),
      };
    });
    expect(fits.table).toBeLessThanOrEqual(0);
    expect(fits.clipped).toBe(false);
  } finally {
    await web.stop();
  }
});
