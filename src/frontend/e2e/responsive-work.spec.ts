import { expect } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

test('project tools fit a phone or a narrow pane beside the conversation', async ({ page, website }, info) => {
  const web = await serveWebsite(website);
  try {
    const phone = info.project.name === 'phone';
    await page.setViewportSize({ width: phone ? 320 : 1101, height: 720 });
    await page.goto(web.origin + '/?sample=1#/home');
    await page.getByRole('button', { name: 'Use sample data' }).click();
    await expect(page.locator('.app')).toBeVisible();

    // The lanes, file contents, diffs and logs have their own scroll areas. The controls must stay in the pane.
    const visit = async (path: string, ...selectors: string[]) => {
      await page.evaluate((route) => { location.hash = '/' + route; }, path);
      const pane = page.locator('.mc-pane');
      for (const selector of selectors) {
        const area = pane.locator(selector).first();
        await expect(area).toBeVisible();
        await expect.poll(() => area.evaluate((el) => el.scrollWidth - el.clientWidth), path + ' ' + selector).toBeLessThanOrEqual(1);
      }
      await expect.poll(() => pane.locator(':scope > .view-body').evaluate((el) => el.scrollWidth - el.clientWidth), path).toBeLessThanOrEqual(1);
    };
    await visit('p/console/board', '.board-bar', '.status-link');
    if (!phone) await expect(page.locator('.mc-talk')).toBeVisible();
    await visit('p/console/message-board', '.mb-stream', '.mb-filters', '.board-composer .tools-row');
    await expect(page.locator('.board-composer .send')).toBeInViewport({ ratio: 1 });
    await expect(page.locator('.mb-list')).toBeHidden();
    expect(await page.locator('.mb-stream').evaluate((el) => el.parentElement!.clientWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    await visit('p/console/status', '.wf-strip', '.wf-body');
    await visit('p/console/status/review', '.wf-rounds');
    await visit('p/console/actions', '.wf-bar', '.wf-runhead');
    await visit('p/console/design/data', '.wf-bar');
    await visit('p/console/design/file', '.dz-bar');
    await visit('p/console/design/screen/request', '.mk-stagebar');
    await visit('p/console/git', '.git-bar', '.git-pick', '.git-commit');
    await visit('p/console/files?f=README.md', '.fx-head');
    await visit('r/lgtm/center', '.cc-table tbody tr');
    const first = page.locator('.cc-table tbody tr').first();
    expect(await first.evaluate((row) => row.getBoundingClientRect().height)).toBeLessThan(100);
  } finally {
    await web.stop();
  }
});
