import type { MessageInitShape } from '@bufbuild/protobuf';
import { ClientState, type WatchClientsResponseSchema } from '@lgtm/api/clients';
import { ProjectService, type WatchRepositoriesResponseSchema } from '@lgtm/api/projects';
import { expect, type Locator } from '@playwright/test';
import { controlledWatch, observeWebsite, serveRepositorySession, serveWebsite, sessionRegistry, test } from './support/repository-server';
import { passWelcome } from './support/welcome';

// Issue 1713: a machine name of 53 characters made the Machines table as wide as the name, and the detail below the
// row took the same width, so the watched folders ran past the right edge of a phone.
const exact = { exact: true };
const longName = 'deployed-repository-check-build-host-number-one-of-two';
const machine = { id: 'long-host', name: longName, state: ClientState.ONLINE, hostsServer: true };
const other = { id: 'short-host', name: 'Spare', state: ClientState.ONLINE };
const path = '/srv/checkouts/deployed-repository-check/watched-folder-of-the-long-machine';
const repository = {
  id: 'long-repository', name: 'Long repository', mainBranch: 'main',
  folders: [{ id: 'long-folder', clientId: machine.id, resolvedPath: path }],
};

const right = async (locator: Locator) => {
  const box = (await locator.boundingBox())!;
  return box.x + box.width;
};

test('a long machine name stays inside the screen, and the detail stays readable', async ({ page, website }) => {
  const web = await serveWebsite(website);
  const machines = controlledWatch<MessageInitShape<typeof WatchClientsResponseSchema>>();
  const repositories = controlledWatch<MessageInitShape<typeof WatchRepositoriesResponseSchema>>();
  try {
    const server = await serveRepositorySession({
      pageOrigin: web.origin, hostname: '127.0.0.1', listener: 'machine-long-name', registry: sessionRegistry(),
      controlled: { services: [ProjectService.typeName], machines: machines.read, repositories: repositories.read },
    });
    try {
      const trace = await observeWebsite(page, [web.origin, server.origin]);
      await page.goto(web.origin + '/#/home');
      await passWelcome(page);
      await page.getByLabel('Server address', exact).fill(server.origin);
      await page.getByRole('button', { name: 'Connect', ...exact }).click();
      await page.getByLabel('Password', exact).fill('browser fixture input');
      await page.getByRole('button', { name: 'Sign in', ...exact }).click();
      await expect.poll(() => machines.attempts.length).toBe(1);
      await expect.poll(() => repositories.attempts.length).toBe(1);
      machines.attempts[0]!.send({ change: { case: 'all', value: { clients: [machine, other] } }, position: { value: 1n } });
      repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } }, position: { value: 1n } });
      await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
      await page.evaluate(() => { location.hash = '/machines'; });
      await expect(page.getByRole('heading', { name: 'Machines', ...exact })).toBeVisible();

      const wrap = page.locator('.table-wrap', { has: page.getByRole('table') });
      const row = page.getByRole('row').filter({ has: page.getByRole('button', { name: `Actions for ${longName}`, ...exact }) });
      const width = page.viewportSize()!.width;
      const edge = await right(wrap);
      expect(edge).toBeLessThanOrEqual(width);
      // Every column of the row stays in view: the table does not scroll sideways.
      expect(await wrap.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
      expect(await right(row.getByRole('button', { name: `Actions for ${longName}`, ...exact }))).toBeLessThanOrEqual(edge);

      // The name is shortened in the table and keeps its full text on hover.
      const name = row.getByTitle(longName, exact);
      await expect(name).toBeVisible();
      await expect(name).toHaveText(longName);
      expect(await right(name)).toBeLessThanOrEqual(edge);

      // The detail shows the full name and the watched folder inside the screen.
      await row.getByRole('button', { name: `Show details for ${longName}`, ...exact }).click();
      const detail = row.locator('+ tr');
      const fullName = detail.getByText(longName, exact);
      await expect(fullName).toBeVisible();
      await expect(detail.getByText(path, exact)).toBeVisible();
      expect(await wrap.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
      expect(await right(detail)).toBeLessThanOrEqual(edge);
      expect(await right(fullName)).toBeLessThanOrEqual(edge);
      expect(await right(detail.getByText(path, exact))).toBeLessThanOrEqual(edge);
      // A machine without a connection time adds no stray text between the terms and their values.
      expect(await detail.locator('dl.dl').evaluate((dl) => [...dl.childNodes].filter((n) => n.nodeType === Node.TEXT_NODE && n.textContent!.trim()).map((n) => n.textContent))).toEqual([]);
      expect(trace.errors).toEqual([]);
    } finally {
      await server.stop();
    }
  } finally {
    await web.stop();
  }
});
