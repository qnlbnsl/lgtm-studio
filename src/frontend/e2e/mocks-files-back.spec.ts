import { expect, type Page } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

const sample = test.extend<{ web: string }>({
  web: async ({ website }, use, info) => {
    test.skip(info.project.name !== 'desktop', 'The checks use the wide layout.');
    const web = await serveWebsite(website);
    try { await use(web.origin); } finally { await web.stop(); }
  },
});

async function openSample(page: Page, web: string, path: string) {
  await page.goto(web + '/?sample=1#/home');
  await page.getByRole('button', { name: 'Use sample data' }).click();
  await page.evaluate((path) => { location.hash = path; }, path);
}

async function leaveDesign(page: Page) {
  await page.keyboard.press('Control+k');
  const dialog = page.getByRole('dialog', { name: 'Find project or agent' });
  await dialog.getByRole('textbox').fill('Review team console');
  await expect(dialog.getByRole('option').first()).toContainText('Review team');
  await page.keyboard.press('Enter');
  await page.getByRole('button', { name: 'Back to Design' }).click();
}

sample('Back returns to the open mock comparison', async ({ page, web }) => {
  await openSample(page, web, '/p/console/design/changes');
  await page.getByText('Compare', { exact: true }).click();
  await expect(page.locator('.mk-cmprow')).toBeVisible();
  await leaveDesign(page);
  await expect(page.locator('.mk-cmprow')).toBeVisible();
});

sample('Back returns to the chosen mock data filter', async ({ page, web }) => {
  await openSample(page, web, '/p/console/design/data');
  const filter = page.getByRole('button', { name: /^Differs/ });
  await filter.click();
  await expect(filter).toHaveAttribute('aria-pressed', 'true');
  await leaveDesign(page);
  await expect(filter).toHaveAttribute('aria-pressed', 'true');
});

sample('the browser goes Back through files picked in the wide tree', async ({ page, web }) => {
  await openSample(page, web, '/p/console/files');
  const files = page.getByRole('tree');
  const paths = files.getByRole('treeitem').filter({ has: page.locator('button.fx-row') });
  const first = paths.filter({ hasText: 'README.md' }).last().locator('button.fx-row').first();
  const second = paths.filter({ hasText: 'Sidebar.tsx' }).last().locator('button.fx-row').first();
  await first.click();
  await expect(page).toHaveURL(/f=README.md$/);
  await second.click();
  await expect(page).toHaveURL(/f=.*Sidebar.tsx$/);
  await page.goBack();
  await expect(page).toHaveURL(/#\/p\/console\/files\?f=README.md$/);
});

sample('a link that opens after a reply still offers Back', async ({ page, web }) => {
  await page.clock.install();
  await openSample(page, web, '/p/console/center');
  const sprint = page.locator('.cc a.cc-row.sprint').first();
  await sprint.evaluate((link: HTMLAnchorElement) => {
    link.addEventListener('click', (event) => {
      event.preventDefault();
      setTimeout(() => { location.hash = link.hash; }, 1100);
    }, { once: true });
  });
  await sprint.click();
  await page.clock.fastForward(1200);
  await expect(page).toHaveURL(/#\/p\/console\/sprint\//);
  await page.locator('.tk-titlerow .back-btn').click();
  await expect(page).toHaveURL(/#\/p\/console\/center$/);
});

// A row such as an agent's row in Agents is a list item, not a link or a button, and it changes the address on a click.
sample('a click on a row that is no link or button still offers Back', async ({ page, web }) => {
  await openSample(page, web, '/p/console/center');
  const tile = page.locator('.cc .cc-w').first();
  await expect(tile).toBeVisible();
  await tile.evaluate((row: HTMLElement) => {
    const target = document.querySelector<HTMLAnchorElement>('.cc a.cc-row.sprint')!.hash;
    row.addEventListener('click', () => { location.hash = target; }, { once: true });
  });
  await tile.dispatchEvent('click');
  await expect(page).toHaveURL(/#\/p\/console\/sprint\//);
  await page.locator('.tk-titlerow .back-btn').click();
  await expect(page).toHaveURL(/#\/p\/console\/center$/);
});
