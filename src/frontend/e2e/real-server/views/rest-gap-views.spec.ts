import { request } from 'node:http';
import { expect, test } from '@playwright/test';
import { exact, signIn } from '../support';

function readDisplay(url: URL): Promise<{ status: number; headers: Record<string, string>; body: Buffer }> {
  return new Promise((resolve, reject) => {
    const upstream = request({ socketPath: process.env.LGTM_REST_GAP_DISPLAY_SOCKET,
      path: url.pathname + url.search, headers: { host: url.host } }, (res) => {
      const chunks: Buffer[] = [];
      res.on('data', (chunk: Buffer) => chunks.push(chunk));
      res.on('error', reject);
      res.on('end', () => {
        const headers = Object.fromEntries(Object.entries(res.headers).flatMap(([name, value]) =>
          value === undefined ? [] : [[name, Array.isArray(value) ? value.join(', ') : value]]));
        resolve({ status: res.statusCode ?? 502, headers, body: Buffer.concat(chunks) });
      });
    });
    upstream.on('error', reject);
    upstream.setTimeout(10_000, () => upstream.destroy(new Error('The display server did not answer.')));
    upstream.end();
  });
}

test('the website shows checkout work, a recorded flow and Command center evidence', async ({ page }) => {
  const { project, repository, worker, lead, sprint, handoff, hash } = JSON.parse(process.env.LGTM_REST_GAP_VIEWS!) as Record<string, string>;
  await page.route(/^http:\/\/127\.0\.0\.1:(?:879\d|880\d)\//, async (route) => {
    await route.fulfill(await readDisplay(new URL(route.request().url())));
  });
  const root = `/p/${project}`;
  // The sign-in screen opens Home afterwards (issue 1898), so the check goes to the page after it.
  await signIn(page);
  await page.goto(`/#${root}/conversation/${worker}`);
  const agent = page.locator('.agp');
  await expect(agent.getByRole('link', { name: /Current checkout task/ }).first()).toBeVisible();
  await expect(agent.locator(`a[href="#${root}/team/${lead}"]`)).toBeVisible();
  await expect(agent.getByRole('row', { name: /Current checkout task/ })).toBeVisible();
  await page.getByRole('button', { name: /^M tracked src / }).click();
  await expect(page.getByText('A local change in the worker checkout.', { exact: false })).toBeVisible();
  await expect(page.getByRole('link', { name: /^Worker handoff commit/ })).toBeVisible();

  await page.goto(`/#${root}/sprint/${sprint}/tasks/${handoff}`);
  const task = page.locator('article.tkd');
  await expect(task).toContainText('Continue with the next file.');
  await expect(task.getByRole('list', { name: 'History', ...exact }).getByRole('link', { name: hash!.slice(0, 12), ...exact })).toBeVisible();
  await task.getByRole('link', { name: 'src/handoff.txt', ...exact }).click();
  await expect(page.getByRole('textbox', { name: /handoff\.txt/ })).toContainText('Contents of the recorded handoff.');
  await page.goBack();
  await task.getByRole('link', { name: hash!, ...exact }).click();
  const commit = page.getByRole('heading', { name: 'Worker handoff commit', ...exact });
  await expect(commit).toBeVisible();
  await page.reload();
  await expect(commit).toBeVisible();

  await page.goto(`/#/r/${repository}/design/file`);
  const flow = page.locator('.dz-flow');
  await flow.getByRole('button', { name: 'Inbox / Empty', ...exact }).click();
  await expect(flow.locator('iframe').contentFrame().getByRole('heading', { name: 'Recorded empty state' })).toBeVisible();
  await flow.getByRole('button', { name: 'Inbox / Filled', ...exact }).click();
  await expect(flow.locator('iframe').contentFrame().getByRole('heading', { name: 'Recorded filled state' })).toBeVisible();

  await page.goto(`/#${root}/center`);
  await expect(page.getByRole('region', { name: 'Checks', ...exact })).toContainText('Passed');
  await expect(page.getByRole('region', { name: 'Usage by project', ...exact })).toContainText('12K');
  await page.getByRole('region', { name: 'Recent commits', ...exact }).getByRole('link', { name: /^Fixture/ }).click();
  await expect(page.getByRole('heading', { name: 'Fixture', ...exact })).toBeVisible();

  await page.goto(`/#/r/${repository}/center`);
  const full = page.getByRole('region', { name: 'Full runs', ...exact });
  await expect(full).toContainText('100%');
  await full.getByRole('button', { name: 'Show the numbers', ...exact }).click();
  await expect(full.getByRole('row')).toHaveCount(12);
  await expect(full.getByRole('row').first().getByRole('cell')).toHaveText('1');
});
