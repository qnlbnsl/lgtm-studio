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

test('sample widgets resolve sprint and task links without showing a missing task as instructions', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    await page.goto(web.origin + '/?sample=1#/home');
    await page.getByRole('button', { name: 'Use sample data' }).click();
    await expect(page.locator('.app')).toBeVisible();
    await page.evaluate(() => {
      const { state } = window.lgtm.store;
      state.sprints.find(sp => sp.id === 'sp2')!.name = 'Verify configured test suites';
      state.agents.find(a => a.id === 'threads-lead')!.task = 'Act as team lead.\n\nRead fixtures/internal.txt.';
      state.tasks.find(task => task.id === 't19')!.state = 'done';
      state.tasks.find(task => task.id === 't18')!.title = 'Thread navigation ' + '界'.repeat(160);
      location.hash = '/p/console/center';
    });
    const workers = page.locator('.cc-rows > li').filter({ has: page.locator('.cc-row.agent') });
    const lead = workers.filter({ has: page.locator('a[href="#/p/console/conversation/threads-lead"]') });
    await expect(lead.locator('.work-label')).toHaveText('Verify configured test suites');
    await expect(lead.locator('.work-label')).toHaveAttribute('href', '#/p/console/sprint/sp2');
    await expect(lead).not.toContainText('internal.txt');
    const writer = workers.filter({ has: page.locator('a[href="#/p/console/conversation/threads-tw"]') });
    await expect(writer.locator('.work-label')).toHaveText('Write tests');
    const task = workers.locator('.work-label[href="#/p/console/sprint/sp2/tasks/t18"]');
    await expect(task).toContainText('LS-A01-18 Thread navigation');
    expect(await task.locator('.truncate').evaluate(el => el.scrollWidth > el.clientWidth)).toBe(true);
    const body = page.locator('.view-body').filter({ has: task });
    await task.evaluate(el => el.scrollIntoView({ block: 'center' }));
    const top = await body.evaluate(el => el.scrollTop);
    await task.click();
    await expect(page.locator('.tkd-title')).toContainText('界'.repeat(160));
    await page.goBack();
    await expect(task).toBeVisible();
    await expect.poll(() => body.evaluate(el => el.scrollTop)).toBe(top);
  } finally {
    await web.stop();
  }
});
