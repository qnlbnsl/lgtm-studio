import { expect } from '@playwright/test';
import { observeRepositorySession, serveWebsite, test } from './support/repository-server';

declare global {
  interface Window {
    pendingScreenCopy?: () => void;
  }
}

test('a new workspace has its own file drafts and ignores the old clipboard reply', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'The wide layout keeps Files and Terminal together.');
  const web = await serveWebsite(website);
  try {
    await observeRepositorySession(page, [web.origin]);
    await page.addInitScript(() => {
      Object.defineProperty(navigator, 'clipboard', {
        value: { writeText: () => new Promise<void>((done) => { window.pendingScreenCopy = done; }) },
      });
    });
    await page.goto(web.origin + '/?sample=1#/home');
    await page.clock.resume();
    await page.getByRole('button', { name: 'Use sample data' }).click();
    await page.evaluate(() => { location.hash = '/p/console/files?f=README.md'; });
    const editor = page.locator('.cm-content');
    await expect(editor).toBeEditable();
    const draft = 'Unsaved text from the departing workspace';
    await editor.fill(draft);
    await expect(editor).toHaveText(draft);

    await page.getByRole('button', { name: /^Terminal/ }).first().click();
    await page.getByRole('button', { name: 'Session actions' }).click();
    await page.getByRole('menuitem', { name: 'Copy all output' }).click();
    await expect.poll(() => page.evaluate(() => Boolean(window.pendingScreenCopy))).toBe(true);
    await page.evaluate(() => window.repositorySessionProbe.bridge!.remount());
    await expect(editor).toBeEditable();
    await page.evaluate(async () => {
      window.pendingScreenCopy!();
      await new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done())));
    });
    expect.soft(await page.getByText('Copied the session output', { exact: true }).count()).toBe(0);
    await expect(editor).not.toHaveText(draft);
  } finally {
    await web.stop();
  }
});
