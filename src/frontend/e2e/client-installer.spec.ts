import type { MessageInitShape } from '@bufbuild/protobuf';
import { ClientState, type WatchClientsResponseSchema } from '@lgtm/api/clients';
import { ProjectService, type WatchRepositoriesResponseSchema } from '@lgtm/api/projects';
import { expect, type Page } from '@playwright/test';
import { installCommand, probeLimit } from '../src/server/client-installer';
import { controlledWatch, observeWebsite, serveRepositorySession, serveWebsite, sessionRegistry, test } from './support/repository-server';
import { passWelcome } from './support/welcome';

// Step 1 of "Add machine" shows the installer that the server hands out, and a build from a
// checkout when the server carries no client (issue 1661).
const exact = { exact: true };
const build = 'go build -o ~/.local/bin/lgtm-client ./src/client/cmd/lgtm-client';
const filled = "#!/usr/bin/env bash\nserved_sha256='lgtm-client-linux-amd64=" + 'a'.repeat(64) + "'\nmain \"$@\"\n";
// The token names the server's public address, which differs from the page's own address.
const tokenAddress = 'http://studio.example.test:8787';

test.use({ timezoneId: 'UTC' });

type Answer = { status: number; body: string; headers?: Record<string, string> } | 'never';

async function openAddMachine(page: Page, website: string, installer: Answer) {
  const web = await serveWebsite(website);
  const machines = controlledWatch<MessageInitShape<typeof WatchClientsResponseSchema>>();
  const repositories = controlledWatch<MessageInitShape<typeof WatchRepositoriesResponseSchema>>();
  const server = await serveRepositorySession({
    pageOrigin: web.origin, hostname: '127.0.0.1', listener: 'client-installer', registry: sessionRegistry(), tokenAddress,
    controlled: { services: [ProjectService.typeName], machines: machines.read, repositories: repositories.read },
  });
  const stop = async () => { await server.stop(); await web.stop(); };
  try {
    const trace = await observeWebsite(page, [web.origin, server.origin]);
    const fetched: string[] = [];
    await page.route(`${server.origin}/install/**`, (route) => {
      fetched.push(new URL(route.request().url()).pathname);
      // A server that never answers keeps the request open until the page closes.
      if (installer === 'never') return new Promise<void>(() => {});
      return route.fulfill({ status: installer.status, body: installer.body, contentType: 'text/plain; charset=utf-8',
        headers: { 'Access-Control-Allow-Origin': '*', ...installer.headers } });
    });
    await page.goto(web.origin + '/#/home');
    await passWelcome(page);
    await page.getByLabel('Server address', exact).fill(server.origin);
    await page.getByRole('button', { name: 'Connect', ...exact }).click();
    await page.getByLabel('Password', exact).fill('browser fixture input');
    await page.getByRole('button', { name: 'Sign in', ...exact }).click();
    await expect.poll(() => machines.attempts.length).toBe(1);
    await expect.poll(() => repositories.attempts.length).toBe(1);
    machines.attempts[0]!.send({ change: { case: 'all', value: { clients: [
      { id: 'host', name: 'Service host', state: ClientState.ONLINE, hostsServer: true },
    ] } }, position: { value: 1n } });
    repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [] } }, position: { value: 1n } });
    await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
    await page.evaluate(() => { location.hash = '/machines'; });
    await page.getByRole('button', { name: 'Add machine', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'Add a machine', ...exact });
    await expect(dialog).toBeVisible();
    // The page's clock is paused; the dialog's calls settle while it runs.
    await expect.poll(async () => {
      await page.clock.runFor(16);
      return dialog.locator('.svc-steps > li').nth(1).locator('code').textContent();
    }).toMatch(/ join \S+/);
    return { dialog, server: server.origin, fetched, trace, stop };
  } catch (error) {
    await stop();
    throw error;
  }
}

test('step 1 shows the command that installs the client from the server', async ({ page, website }) => {
  const opened = await openAddMachine(page, website, { status: 200, body: filled });
  try {
    const steps = opened.dialog.locator('.svc-steps > li');
    // The page asks its own address for the installer, and both lines name the token's address.
    await expect(steps.nth(0).locator('code')).toHaveText(installCommand(tokenAddress));
    await expect(opened.dialog.getByText(build, exact)).toHaveCount(0);
    expect(opened.fetched).toContain('/install/lgtm-client.sh');
    // Step 2 names the client where the installer from the server writes it.
    await expect(steps.nth(1).locator('code')).toHaveText(`~/.local/bin/lgtm-client join '${tokenAddress}' ''`);
    expect(opened.trace.errors).toEqual([]);
  } finally {
    await opened.stop();
  }
});

test('step 1 shows a build from a checkout when the server hands out no client', async ({ page, website }) => {
  const opened = await openAddMachine(page, website, { status: 404, body: '' });
  try {
    const steps = opened.dialog.locator('.svc-steps > li');
    await expect(steps.nth(0).locator('code')).toHaveText(build);
    await expect(opened.dialog.getByText('/install/lgtm-client.sh')).toHaveCount(0);
    await expect(steps.nth(1).locator('code')).toHaveText(/^lgtm-client join '[^']+' '[^']*'$/);
    expect(opened.trace.errors).toEqual([]);
  } finally {
    await opened.stop();
  }
});

test('step 1 counts only a filled-in installer, not a page at the same path', async ({ page, website }) => {
  const opened = await openAddMachine(page, website, { status: 200, body: '<!doctype html><title>LGTM Studio</title>' });
  try {
    await expect(opened.dialog.locator('.svc-steps > li').nth(0).locator('code')).toHaveText(build);
  } finally {
    await opened.stop();
  }
});

test('step 1 shows a build from a checkout when the installer does not answer in time', async ({ page, website }) => {
  const opened = await openAddMachine(page, website, 'never');
  try {
    const first = opened.dialog.locator('.svc-steps > li').nth(0).locator('code');
    await expect(first).toHaveCount(0);
    await page.clock.runFor(probeLimit);
    await expect(first).toHaveText(build);
  } finally {
    await opened.stop();
  }
});
