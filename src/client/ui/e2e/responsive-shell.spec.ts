import { expect, type Locator } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

async function fits(elements: Locator) {
  await expect(elements.first()).toBeVisible();
  expect(await elements.evaluateAll((items) => items
    .filter((el) => el.scrollWidth > el.clientWidth + 1 || el.getBoundingClientRect().right > innerWidth + 1)
    .map((el) => el.className))).toEqual([]);
}

test('the shell fits the space left by the sidebar, including after a resize', async ({ page, website }, info) => {
  const web = await serveWebsite(website);
  try {
    const desktop = info.project.name === 'desktop';
    await page.setViewportSize(desktop ? { width: 861, height: 520 } : { width: 320, height: 540 });
    await page.goto(web.origin + '/#/home');
    await fits(page.locator('.gs-body, .gs-foot'));
    await page.getByRole('button', { name: 'Use sample data' }).click();
    await fits(page.locator('.home, .home-recent .btn span, .home-filters .seg'));
    await expect(page.locator('.rq-title .truncate').first()).toBeVisible();
    await page.locator('.bell').click();
    await fits(page.getByRole('menu'));
    await page.keyboard.press('Escape');
    await page.evaluate(() => { location.hash = '/projects'; });
    await fits(page.locator('.project-list'));
    await fits(page.locator('.view-body, .project-list tr.click'));
    await page.locator('.home-head button').click();
    await fits(page.locator('.dialog, .dialog-body, .dialog-foot, .new-project-lead-row'));
    await page.keyboard.press('Escape');
    await page.evaluate(() => { location.hash = '/usage'; });
    await fits(page.locator('.usg .table-wrap'));

    await page.setViewportSize({ width: 1024, height: 650 });
    await fits(page.locator('.usg .table-wrap'));
    await page.getByRole('button', { name: 'Fold the sidebar', exact: true }).click();
    await page.setViewportSize({ width: 768, height: 420 });
    const open = page.getByRole('button', { name: 'Open navigation' });
    await open.click();
    await page.locator('.side-top').getByRole('button', { name: 'Find project or agent' }).click();
    await fits(page.getByRole('dialog'));
    await expect(page.locator('.drawer-open')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await open.click();
    await page.setViewportSize({ width: 1024, height: 650 });
    await expect(page.locator('.app.folded')).toBeVisible();
    await expect(page.locator('.app > .drawer-scrim')).toHaveCount(0);
    await fits(page.locator('.main'));
  } finally {
    await web.stop();
  }
});
