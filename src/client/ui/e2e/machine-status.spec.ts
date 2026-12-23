import { create, fromBinary, toBinary, type MessageInitShape } from '@bufbuild/protobuf';
import { RunnerSchema, RunnerState, type Runner, type WatchRunnersResponseSchema } from '@lgtm/api/runners';
import { ProjectService, type WatchRepositoriesResponseSchema } from '@lgtm/api/projects';
import { expect } from '@playwright/test';
import { controlledWatch, observeWebsite, serveRepositorySession, serveWebsite, sessionRegistry, test } from './support/repository-server';
import { passWelcome } from './support/welcome';

const exact = { exact: true };
const diagnosis = "This machine's saved history is older than the server's.";

function withOldWarning(init: MessageInitShape<typeof RunnerSchema>): Runner {
  const bytes = toBinary(RunnerSchema, create(RunnerSchema, init));
  // Field 19 has wire type 0 and is set to true. This stays valid after the field is reserved.
  return fromBinary(RunnerSchema, Uint8Array.of(...bytes, 0x98, 0x01, 0x01));
}

test.use({ timezoneId: 'UTC' });

test('machines show their ordinary state without a history warning', async ({ page, website }) => {
  const worker = withOldWarning({
    id: 'offline-worker', name: 'Offline worker', state: RunnerState.OFFLINE, lastSeen: { seconds: 1795780000n },
  });
  const host = withOldWarning({ id: 'host', name: 'Service host', state: RunnerState.ONLINE, hostsServer: true });
  const waiting = withOldWarning({ id: 'waiting', name: 'Waiting machine', state: RunnerState.WAITING_FOR_APPROVAL, tokenId: 'pair-1' });
  const web = await serveWebsite(website);
  const machines = controlledWatch<MessageInitShape<typeof WatchRunnersResponseSchema>>();
  const repositories = controlledWatch<MessageInitShape<typeof WatchRepositoriesResponseSchema>>();
  try {
    const server = await serveRepositorySession({
      pageOrigin: web.origin, hostname: '127.0.0.1', listener: 'machine-status', registry: sessionRegistry(),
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
      const watch = machines.attempts[0]!;
      watch.send({ change: { case: 'all', value: { runners: [worker, host, waiting] } }, position: { value: 1n } });
      repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [] } }, position: { value: 1n } });
      await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
      await page.evaluate(() => { location.hash = '/machines'; });
      await expect(page.getByRole('heading', { name: 'Machines', ...exact })).toBeVisible();

      const row = (name: string) => page.getByRole('row').filter({ has: page.getByText(name, exact) });
      const count = (online: number) => page.getByText(`${online} of 2 online`, exact).and(page.locator(':visible')).first();
      const warning = page.getByText('Out of sync', exact);
      const reason = page.getByText(diagnosis, exact);
      await expect(count(1)).toBeVisible();
      await expect(warning, 'The old wire warning does not change the displayed status.').toHaveCount(0);
      await expect(row(worker.name).getByRole('cell', { name: 'Offline', ...exact })).toBeVisible();
      await expect(row(host.name).getByRole('cell', { name: 'Online', ...exact })).toBeVisible();
      await expect(row(waiting.name)).toHaveCount(0);
      await row(worker.name).getByRole('button', { name: `Show details for ${worker.name}`, ...exact }).click();
      await expect(row(worker.name).locator('+ tr').getByText(`${worker.name} stopped answering at 11:46.`, exact)).toBeVisible();
      await expect(reason).toHaveCount(0);

      const menu = page.getByRole('menu');
      await row(host.name).getByRole('button', { name: `Actions for ${host.name}`, ...exact }).click();
      const blocked = menu.getByRole('menuitem', { name: /Remove machine/ });
      await expect(blocked).toBeDisabled();
      await expect(blocked.getByText('The master runs the service and cannot be removed.', exact)).toBeVisible();
      await page.keyboard.press('Escape');
      await row(worker.name).getByRole('button', { name: `Actions for ${worker.name}`, ...exact }).click();
      await menu.getByRole('menuitem', { name: 'Remove machine', ...exact }).click();
      const removal = page.getByRole('dialog', { name: `Remove ${worker.name}?`, ...exact });
      await expect(removal.locator('.dialog-body')).toHaveText(`${worker.name} is disconnected and forgotten. Its folders stay on its disk. Agents on this machine end when it next reaches the server.`);
      await removal.getByRole('button', { name: 'Cancel', ...exact }).click();

      await page.getByRole('button', { name: 'Add runner', ...exact }).click();
      await page.getByRole('button', { name: 'Confirm address', exact: true }).click();
      const pairing = page.getByRole('dialog', { name: 'Add a runner', ...exact });
      await expect.poll(async () => {
        await page.clock.runFor(16);
        return pairing.getByText('Code matched', exact).isVisible();
      }).toBe(true);
      await expect(pairing.getByText(waiting.name, exact)).toBeVisible();
      await pairing.getByRole('button', { name: 'Cancel', ...exact }).click();

      watch.send({ change: { case: 'saved', value: withOldWarning({
        id: worker.id, name: worker.name, state: RunnerState.ONLINE, lastSeen: worker.lastSeen,
      }) }, position: { value: 2n } });
      await expect(count(2)).toBeVisible();
      await expect(row(worker.name).getByRole('cell', { name: 'Online', ...exact })).toBeVisible();
      await expect(warning).toHaveCount(0);
      await expect(reason).toHaveCount(0);
      expect(trace.errors).toEqual([]);
    } finally {
      await server.stop();
    }
  } finally {
    await web.stop();
  }
});
