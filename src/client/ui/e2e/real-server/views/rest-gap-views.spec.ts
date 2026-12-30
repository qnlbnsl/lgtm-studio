import { once } from 'node:events';
import { createServer, request } from 'node:http';
import type { AddressInfo } from 'node:net';
import { chromium, expect, test } from '@playwright/test';
import { exact, signIn } from '../support';

// A reverse proxy in front of the server, as an owner runs one: it forwards one port and names the loopback address
// in Host and Origin. The browser reaches nothing else, because its network namespace holds no display port.
async function rewritingProxy(target: URL) {
  const proxy = createServer((req, res) => {
    const headers = { ...req.headers, host: target.host, ...(req.headers.origin && { origin: target.origin }) };
    const upstream = request(target, { path: req.url, method: req.method, headers }, (answer) => {
      res.writeHead(answer.statusCode!, answer.headers);
      res.flushHeaders();
      answer.pipe(res);
    });
    upstream.on('error', () => res.destroy());
    res.on('close', () => upstream.destroy());
    req.pipe(upstream);
  });
  proxy.listen(0, '127.0.0.1');
  await once(proxy, 'listening');
  return { port: (proxy.address() as AddressInfo).port, close: () => { proxy.close(); proxy.closeAllConnections(); } };
}

test('a proxy with one port and another host name shows the recorded screens', async ({ baseURL }) => {
  const { repository } = JSON.parse(process.env.LGTM_REST_GAP_VIEWS!) as Record<string, string>;
  const host = 'studio.example.test';
  const proxy = await rewritingProxy(new URL(baseURL!));
  const browser = await chromium.launch({ args: [`--host-resolver-rules=MAP ${host} 127.0.0.1`] });
  try {
    const origin = `http://${host}:${proxy.port}`;
    const context = await browser.newContext({ baseURL: origin, viewport: { width: 1440, height: 900 } });
    const page = await context.newPage();
    await signIn(page);
    await page.goto(`/#/r/${repository}/design/screen/inbox`);
    const frame = page.locator('iframe[title="Inbox preview"]');
    const heading = frame.contentFrame().getByRole('heading', { name: 'Recorded screen', ...exact });
    await expect(heading).toBeVisible();
    // The stylesheet beside the page arrives too, without a cookie.
    await expect(heading).toHaveCSS('color', 'rgb(1, 2, 3)');
    const address = await frame.getAttribute('src');
    expect(address).toMatch(new RegExp(`^${origin}/frames/[a-z2-7]{52}/`));
    await page.screenshot({ path: test.info().outputPath('repository-design.png') });

    const nav = page.getByRole('navigation', { name: 'Design views' });
    await expect(nav.getByRole('link', { name: 'Previews', ...exact })).toHaveAttribute('aria-current', 'page');
    await page.getByRole('combobox', { name: 'Preview source' }).selectOption({ label: 'Components' });
    await page.getByRole('button', { name: 'Button preview', ...exact }).click();
    await expect(page.locator('iframe[title="Button preview"]').contentFrame().getByRole('button', { name: 'Recorded button' })).toBeVisible();

    // In a tab of its own the page still has no part in the website: no origin, no cookie and no storage.
    await page.goto(`/#/r/${repository}/design/screen/inbox`);
    await expect(heading).toBeVisible();
    const alone = await context.newPage();
    expect((await alone.goto((await frame.getAttribute('src'))!))?.status()).toBe(200);
    await expect(alone.getByRole('heading', { name: 'Recorded screen' })).toBeVisible();
    expect(await alone.evaluate(() => {
      let storage = 'open';
      try { void localStorage.length; } catch { storage = 'refused'; }
      return [self.origin, storage];
    })).toEqual(['null', 'refused']);
  } finally {
    await browser.close();
    proxy.close();
  }
});

test('the website shows checkout work, a recorded flow and Command center evidence', async ({ page }) => {
  const { project, repository, worker, lead, sprint, handoff, hash } = JSON.parse(process.env.LGTM_REST_GAP_VIEWS!) as Record<string, string>;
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

  await page.goto(`/#/r/${repository}/design/screens`);
  const flow = page.getByRole('region', { name: 'Recorded flows', ...exact });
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
