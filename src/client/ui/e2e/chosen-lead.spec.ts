import { expect } from '@playwright/test';
import { openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

const test = studioTest(() => workspace());
test.use({ ignoreHTTPSErrors: true });

test('the lead switch stays in reach and a reload restores the chosen conversation', async ({ page, studio }) => {
  await openStudio(page, studio, '/p/console/center');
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
  expect.soft(inReach, 'The switch stays in view when the row is scrolled to its end.').toBe(true);
  await pick.click();
  await page.getByRole('menuitemradio', { name: /Build lead.*Threads/i }).click();
  await expect(page).toHaveURL(/#\/p\/console\/center\?lead=threads-lead$/);
  await expect(pick).toHaveAccessibleName(/Threads/i);
  await page.reload();
  await expect(pick).toHaveAccessibleName(/Threads/i);
  await expect(page.locator('.mc-talk')).toContainText('Build lead');
});

test('arranging widgets removes dimmed links from keyboard focus', async ({ page, studio }, info) => {
  test.skip(info.project.name !== 'desktop', 'Widget arrangement is available in the wide view.');
  await openStudio(page, studio, '/p/console/center');
  await page.getByRole('button', { name: /Widgets/i }).click();
  await page.getByRole('menuitem', { name: 'Arrange widgets' }).click();
  const dimmed = page.locator('.cc-w.edit a').first();
  await expect(dimmed).toBeAttached();
  expect(await dimmed.evaluate((link: HTMLElement) => {
    link.focus();
    return document.activeElement === link;
  })).toBe(false);
});
