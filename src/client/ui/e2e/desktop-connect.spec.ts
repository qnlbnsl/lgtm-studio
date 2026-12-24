import { expect, test, type Page } from '@playwright/test';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { build } from 'vite';
import { serveWebsite } from './support/repository-server';

// The desktop ships the fixed-origin interface, so this builds it the same way.
let directory: string, site: Awaited<ReturnType<typeof serveWebsite>>;
test.beforeAll(async () => {
  test.setTimeout(120_000);
  directory = await mkdtemp(join(tmpdir(), 'studio-connect-'));
  const web = process.env.STUDIO_TEST_WEB;
  if (!web) await build({
    root: resolve(import.meta.dirname, '..'),
    define: { 'import.meta.env.VITE_LGTM_SERVER': JSON.stringify('/') },
    build: { outDir: directory }, logLevel: 'error',
  });
  site = await serveWebsite(web || directory);
});
test.afterAll(async () => {
  await site?.stop();
  await rm(directory, { recursive: true, force: true });
});

/** A window of the desktop. `replies` answers each command, and the calls come back in order. */
async function openDesktop(page: Page, kind: 'choice' | 'personal' | 'server', replies: Record<string, object> = {}) {
  const calls: unknown[][] = [], asked: string[] = [];
  await page.route('**/lgtm.v1.SessionService/GetServer', route => { asked.push(route.request().url()); return route.abort(); });
  await page.exposeFunction('desktopCommand', (action: string, value: unknown) => {
    if (action !== 'list') calls.push(value === undefined || value === null ? [action] : [action, value]);
    return replies[action] ?? {};
  });
  await page.addInitScript((kind) => {
    const command = (action: string, value: unknown) => Reflect.get(window, 'desktopCommand')(action, value);
    Object.assign(window, { studioDesktop: { site: kind, command, listen(callback: unknown) { Object.assign(window, { offerUpdate: callback }); return () => {}; } } });
  }, kind);
  await page.goto(site.origin);
  return { calls, asked, replies };
}
const exact = { exact: true };

test('a page outside the desktop asks the server that served it', async ({ page }) => {
  const asked: string[] = [];
  await page.route('**/lgtm.v1.SessionService/GetServer', route => { asked.push(route.request().url()); return route.abort(); });
  await page.goto(site.origin);
  await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible();
  expect(asked).toEqual([site.origin + '/lgtm.v1.SessionService/GetServer']);
});

test('the first window asks for Personal or a server, and calls no server itself', async ({ page }) => {
  const { calls, asked, replies } = await openDesktop(page, 'choice', { personal: { error: 'The local Studio website port is busy.' } });
  await page.getByRole('region', { name: 'Personal', ...exact }).getByRole('button').click();
  await expect(page.getByRole('alert')).toContainText('port is busy');
  delete replies.personal;
  await page.getByRole('region', { name: 'Personal', ...exact }).getByRole('button').click();
  await expect.poll(() => calls).toEqual([['personal'], ['personal']]);
  await expect(page.getByRole('alert')).toHaveCount(0);

  await page.getByRole('region', { name: 'Studio server', ...exact }).getByRole('button', { name: 'Connect', ...exact }).click();
  const input = page.getByLabel('Server address', exact), connect = page.getByRole('button', { name: 'Connect', ...exact });
  await expect(input).toHaveValue('');
  calls.length = 0;
  replies.server = { error: 'Studio could not reach this server.' };
  const address = 'http://studio.example.test:8790';
  await input.fill(address);
  for (let i = 1; i <= 2; i++) {
    await connect.click();
    await expect.poll(() => calls.length).toBe(i);
    await expect(input).toHaveValue(address);
    await expect(page.getByRole('alert')).toContainText('could not reach');
  }
  expect(calls).toEqual([['server', address], ['server', address]]);
  // Submitting in the same event as a paste must not retry the old address.
  await input.evaluate((element: HTMLInputElement) => {
    element.value = '/';
    element.dispatchEvent(new Event('input', { bubbles: true }));
    element.form!.requestSubmit();
  });
  await expect(page.getByRole('alert')).toContainText('Personal');
  await page.getByRole('button', { name: 'Personal on this computer' }).click();
  await expect.poll(() => calls.length).toBe(3);
  expect(calls[2]).toEqual(['personal']);
  expect(asked).toEqual([]);
});

test('a remembered server that does not answer comes back with its address and the reason', async ({ page }) => {
  const { asked } = await openDesktop(page, 'choice', { list: { failure: { key: 'https://studio.example.test/', message: 'Studio could not reach this server.' } } });
  await expect(page.getByLabel('Server address', exact)).toHaveValue('https://studio.example.test/');
  await expect(page.getByRole('alert')).toContainText('could not reach');
  expect(asked).toEqual([]);
});

test('a window of an open installation connects to its own address without asking', async ({ page }) => {
  const { asked } = await openDesktop(page, 'server');
  await expect(page.getByLabel('Server address', exact)).toBeVisible();
  expect(asked).toEqual([site.origin + '/lgtm.v1.SessionService/GetServer']);
});

test('an update waits for the owner and can be put off', async ({ page }) => {
  const { calls } = await openDesktop(page, 'choice', { list: { update: { version: '1.3.0', installed: false } } });
  await expect(page.getByText('LGTM Studio 1.3.0 is available')).toBeVisible();
  await page.getByRole('button', { name: 'Download', ...exact }).click();
  await page.evaluate(() => Reflect.get(window, 'offerUpdate')({ update: { version: '1.3.0', installed: true } }));
  await page.getByRole('button', { name: 'Restart', ...exact }).click();
  await page.getByRole('button', { name: 'Later', ...exact }).click();
  await page.evaluate(() => Reflect.get(window, 'offerUpdate')({}));
  await expect(page.getByText('LGTM Studio 1.3.0')).toHaveCount(0);
  expect(calls).toEqual([['update'], ['update'], ['later']]);
});
