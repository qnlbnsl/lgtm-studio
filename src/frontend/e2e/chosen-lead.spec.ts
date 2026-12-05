import { expect, type Page } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

const sample = test.extend<{ web: string }>({
  web: async ({ website }, use) => {
    const web = await serveWebsite(website);
    try { await use(web.origin); } finally { await web.stop(); }
  },
});

async function openSample(page: Page, url: string) {
  await page.goto(url);
  const enter = page.getByRole('button', { name: 'Use sample data' });
  if (await enter.isVisible()) await enter.click();
}

sample('the lead switch stays in reach and a reload restores the chosen conversation', async ({ page, web }) => {
  await openSample(page, web + '/?sample=1#/p/console/center');
  const row = page.getByRole('navigation', { name: 'Project views' });
  const pick = row.getByRole('button', { name: /Switch lead/ });
  await expect(pick).toBeVisible();
  const inReach = await pick.evaluate((button) => {
    const row = button.closest('nav')!;
    row.scrollLeft = row.scrollWidth;
    const pick = button.getBoundingClientRect();
    const bounds = row.getBoundingClientRect();
    return pick.left >= bounds.left && pick.right <= bounds.right;
  });
  expect(inReach).toBe(true);
  await pick.click();
  await page.getByRole('menuitemradio', { name: /Build lead.*Threads/i }).click();
  await expect(page).toHaveURL(/#\/p\/console\/center\?lead=threads-lead$/);
  await expect(pick).toHaveAccessibleName(/Threads/i);
  await page.reload();
  await expect(pick).toHaveAccessibleName(/Threads/i);
  await expect(page.locator('.mc-talk')).toContainText('Build lead');
});

sample('arranging widgets removes dimmed links from keyboard focus', async ({ page, web }, info) => {
  test.skip(info.project.name !== 'desktop', 'Widget arrangement is available in the wide view.');
  await openSample(page, web + '/?sample=1#/p/console/center');
  await page.getByRole('button', { name: /Widgets/i }).click();
  await page.getByRole('menuitem', { name: 'Arrange widgets' }).click();
  const dimmed = page.locator('.cc-w.edit a').first();
  await expect(dimmed).toBeAttached();
  expect(await dimmed.evaluate((link: HTMLElement) => {
    link.focus();
    return document.activeElement === link;
  })).toBe(false);
});
