// Recent work: a refresh after a team's task lists the changed files under that task, with what was asked for and what
// was done, a Recent work board shows the changed files together with the note of each change, and a switch hides
// the highlights of recent changes.
//
// The website is the real build, and the server is the sample workspace of the mock server (see
// support/architecture-site.ts). The sample graph of `dockside` already names the task behind two of its changes.
import { expect, type Page } from '@playwright/test';
import { architectureSample as sample, architectureTest as test, shot } from './support/architecture-site';

const exact = { exact: true };
const repository = sample.saved.id;
const card = (page: Page, id: string) => page.locator(`.archb-card[data-id="${id}"]`);
const toolbar = (page: Page) => page.locator('.archb-tools');
const place = (page: Page) => new URL('http://page' + new URL(page.url()).hash.slice(1)).searchParams;
const recentList = (page: Page) => page.getByRole('complementary', { name: 'Recent changes', ...exact });
const overflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

async function openRecentChanges(page: Page): Promise<void> {
  if (await recentList(page).count()) return;
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Recent changes/ }).click();
  await expect(recentList(page)).toBeVisible();
}

const QUEUE_TASK = {
  taskId: 'task-queue', label: '5.2', title: 'Show the import queue', asked: 'The page shows the queue of approved imports.',
  done: 'The imports client reads the queue.', commits: ['2'.repeat(40)], paths: ['web/src/api/imports.ts', 'server/imports/approve.go'],
};

test('a refresh after a team task groups its files under the task, and the Recent work board shows each card with its note', async ({ page, site }, info) => {
  const phone = info.project.name === 'phone';
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  // A team's task finished with commits that touched two files. A third file changed without any task.
  site.control.finishTask(repository, QUEUE_TASK);
  site.control.stale(repository, ['server/imports/approve.go', 'web/src/api/imports.ts', 'docs/imports.md']);
  const strip = page.locator('.arch-fresh');
  await expect(strip).toHaveClass(/stale/);
  await strip.getByRole('button', { name: 'Refresh', ...exact }).click();
  await page.getByRole('form', { name: 'Refresh the graph', ...exact }).getByRole('button', { name: 'Start the refresh', ...exact }).click();
  const job = page.getByRole('status', { name: 'Refreshing the graph', ...exact });
  await expect(job).toContainText('Refreshing.');
  expect(site.control.jobs()).toHaveLength(1);
  site.control.advance(2);
  await expect(job).toContainText(/files reused/);
  site.control.advance(20);
  await expect(job).toHaveCount(0);
  await expect(strip).toContainText('The checkout has not changed since.');

  await openRecentChanges(page);
  const task = recentList(page).getByRole('region', { name: 'Task 5.2: Show the import queue', ...exact });
  await expect(task).toContainText('Asked for The page shows the queue of approved imports.');
  await expect(task).toContainText('Done The imports client reads the queue.');
  await expect(task.locator('.arch-row-title')).toHaveText(['server/imports/approve.go', 'web/src/api/imports.ts']);
  const other = recentList(page).getByRole('region', { name: 'Other changes', ...exact });
  await expect(other.locator('.arch-row-title')).toHaveText(['docs/imports.md']);
  expect(await overflow(page)).toBeLessThanOrEqual(0);
  await shot(page, info, 'recent-work-list-' + (phone ? 'phone' : 'desktop'));

  // The Recent work board holds the changed files together, and each card says what its task did.
  await recentList(page).getByRole('button', { name: 'Recent work board', ...exact }).click();
  await expect(page.getByRole('region', { name: 'Recent work board', ...exact })).toContainText('Recent work: 2 changed files, grouped by task.');
  expect(place(page).get('rw')).toBe('1');
  for (const id of ['f:server/imports/approve.go', 'f:web/src/api/imports.ts']) {
    await expect(card(page, id).locator('[data-change-note]')).toHaveText('The imports client reads the queue.');
    await expect(card(page, id)).toHaveAttribute('data-change-task', 'task-queue');
  }
  await expect(page.locator('.archb-card.inside')).toHaveCount(2);
  // On a phone the list gives its room to the board.
  if (phone) await expect(recentList(page)).toHaveCount(0);
  expect(await overflow(page)).toBeLessThanOrEqual(0);
  await shot(page, info, 'recent-work-board-' + (phone ? 'phone' : 'desktop'));

  // A reload keeps the board, and closing it returns to the usual boards.
  await page.reload();
  await expect(card(page, 'f:web/src/api/imports.ts').locator('[data-change-note]')).toHaveText('The imports client reads the queue.');
  await page.getByRole('region', { name: 'Recent work board', ...exact }).getByRole('button', { name: 'Close and stay here', ...exact }).click();
  expect(place(page).get('rw')).toBeNull();
  await expect(page.locator('[data-change-note]')).toHaveCount(0);
  expect(site.control.jobs()).toHaveLength(1);
});

test('the switch hides the highlights of recent changes and their notes, and the address keeps the choice', async ({ page, site }, info) => {
  const phone = info.project.name === 'phone';
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web').locator('.archb-card-flag.changed')).toHaveText('1');
  await openRecentChanges(page);
  // The sample's own task explains two of its three changes.
  await expect(recentList(page).getByRole('region', { name: 'Task 4.2: Approve an import from the review screen', ...exact }).locator('.arch-row-title'))
    .toHaveText(['web/src/screens/import-review.tsx', 'server/imports/approve.go']);
  const highlight = recentList(page).getByRole('switch', { name: 'Highlight changes', ...exact });
  await expect(highlight).toHaveAttribute('aria-checked', 'true');
  await highlight.click();
  await expect(highlight).toHaveAttribute('aria-checked', 'false');
  expect(place(page).get('hc')).toBe('0');
  await page.getByRole('button', { name: 'Close Recent changes', ...exact }).click();
  await expect(page.locator('.archb-card-flag.changed')).toHaveCount(0);
  await expect(page.locator('.archb-card.changed')).toHaveCount(0);
  await shot(page, info, 'recent-work-quiet-' + (phone ? 'phone' : 'desktop'));

  // The Recent work board shows no notes while the highlights are off, and the choice outlives a reload.
  await openRecentChanges(page);
  await recentList(page).getByRole('button', { name: 'Recent work board', ...exact }).click();
  await expect(card(page, 'f:server/imports/approve.go')).toBeVisible();
  await expect(page.locator('[data-change-note]')).toHaveCount(0);
  await page.reload();
  await expect(card(page, 'f:server/imports/approve.go')).toBeVisible();
  await expect(page.locator('[data-change-note]')).toHaveCount(0);

  // Turned on again, the notes and the marks come back.
  await openRecentChanges(page);
  await recentList(page).getByRole('switch', { name: 'Highlight changes', ...exact }).click();
  expect(place(page).get('hc')).toBeNull();
  if (phone) await page.getByRole('button', { name: 'Close Recent changes', ...exact }).click();
  await expect(card(page, 'f:server/imports/approve.go').locator('[data-change-note]'))
    .toHaveText('The review screen sends the decision, and the server applies an approved import.');
  expect(site.control.jobs()).toEqual([]);
});
