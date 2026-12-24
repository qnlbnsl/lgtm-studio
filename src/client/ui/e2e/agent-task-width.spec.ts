import { AgentService } from '@lgtm/api/agents';
import { TaskState, WorkService } from '@lgtm/api/work';
import { expect } from '@playwright/test';
import { openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

const test = studioTest(() => workspace());
test.use({ ignoreHTTPSErrors: true });

test('the agent task table fits beside the conversation at 1440 pixels', async ({ page, studio }, info) => {
  test.skip(info.project.name !== 'desktop', 'The check measures the side-by-side layout.');
  studio.server.change(WorkService.method.watchTasks, 't19', { title: 'Keep the scroll position when returning to a conversation and keep the Latest button in reach' });
  studio.server.change(AgentService.method.watchAgents, 'threads-tw', { name: 'Website navigation test writer' });
  await openStudio(page, studio, '/p/console/conversation/threads-lead');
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
});

test('widgets resolve sprint and task links without showing a missing task as instructions', async ({ page, studio }) => {
  studio.server.change(WorkService.method.watchSprints, 'sp2', { name: 'Verify configured test suites' });
  studio.server.change(AgentService.method.watchAgents, 'threads-lead', { task: 'Act as team lead.\n\nRead fixtures/internal.txt.' });
  studio.server.change(AgentService.method.watchAgents, 'threads-tw', { assignmentSprintId: undefined });
  studio.server.change(WorkService.method.watchTasks, 't19', { state: TaskState.DONE });
  studio.server.change(WorkService.method.watchTasks, 't18', { title: 'Thread navigation ' + '界'.repeat(160) });
  await openStudio(page, studio, '/p/console/center');
  const workers = page.locator('.cc-workers > li');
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
});
