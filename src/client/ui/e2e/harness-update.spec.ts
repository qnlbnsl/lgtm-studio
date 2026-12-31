import { Code } from '@connectrpc/connect';
import { HarnessSettingsService, HarnessUpdateStep as Step } from '@lgtm/api/harness_settings';
import { expect, type Locator, type Page } from '@playwright/test';
import { complete, eight, harnessUpdateServer, updating, withError } from './support/studio/harness-update';
import { openStudio, studioTest } from './support/studio/server';

const test = studioTest(harnessUpdateServer);
const { method } = HarnessSettingsService;
const start = (page: Page) => page.getByRole('region', { name: 'Codex', exact: true }).getByRole('button', { name: 'Update harness' }).click();
const heights = (dialog: Locator) => dialog.getByRole('listitem').evaluateAll(rows => rows.map(row => (row as HTMLElement).offsetHeight));

test('Update starts on every machine, continues after Close and retries only the errored machine', async ({ page, studio }) => {
  const server = studio.server as ReturnType<typeof harnessUpdateServer>;
  await openStudio(page, studio, '/harnesses');
  await start(page);
  const dialog = page.getByRole('dialog', { name: 'Update Codex' });
  const total = dialog.getByRole('status');
  await expect(total).toContainText('1 of 3 machines updated');
  await expect(dialog.getByRole('progressbar', { name: 'Update Codex' })).toHaveAttribute('aria-valuenow', '65');
  expect(server.callsOf(method.updateHarness)).toMatchObject([{ request: { harness: 'codex' }, key: expect.any(String) }]);
  expect(server.followed).toEqual(['update-codex']);
  await expect(dialog.getByRole('listitem')).toHaveText([/Buildserver/, /MacBook/, /Mac mini/]);
  const build = dialog.getByRole('listitem').first();
  await expect(build).toContainText('0.171.0');
  await expect(build).toContainText('0.172.0');
  await expect(build.getByRole('progressbar')).toHaveCount(3);
  await expect(build.getByRole('progressbar', { name: 'Download' })).toHaveAttribute('aria-valuenow', '100');
  await expect(build.getByRole('progressbar', { name: 'Check models' })).toHaveAttribute('aria-valuenow', '100');
  await expect(build.getByRole('progressbar', { name: 'Restart agents' })).toHaveAttribute('aria-valuenow', '37.5');
  for (const text of ['6s', '11s', '3/8']) await expect(build.getByText(text)).toBeVisible();
  const laptop = dialog.getByRole('listitem').nth(1);
  await expect(laptop.getByRole('progressbar', { name: 'Download' })).toHaveAttribute('aria-valuenow', '45');
  await expect(laptop.getByText('42s')).toBeVisible();
  expect(await heights(dialog)).toEqual([69, 69, 37]);
  await dialog.locator('.dialog-foot').getByRole('button', { name: 'Close' }).click();
  await expect(dialog).toHaveCount(0);
  await expect.poll(() => server.updates.attempts[0]?.aborted).toBe(true);
  server.show([{ ...updating[0], agentsRestarted: 5 }, ...updating.slice(1)]);
  await start(page);
  await expect(build.getByText('5/8')).toBeVisible();
  expect(server.followed).toEqual(['update-codex', 'update-codex']);
  server.updates.attempts[1]!.send(Code.Unavailable);
  await expect.poll(() => server.followed).toEqual(['update-codex', 'update-codex', 'update-codex']);
  expect(server.callsOf(method.updateHarness)).toHaveLength(2);
  server.show(withError);
  await expect(total).toContainText('2 of 3 machines updated');
  await expect(total).toContainText('1 errored');
  await expect(build).toContainText('8 agents restarted');
  await expect(build).toContainText('2m 04s');
  await expect(laptop).toContainText('Download errored');
  expect(await heights(dialog)).toEqual([37, 37, 37]);
  const retry = laptop.getByRole('button', { name: 'Retry' });
  await retry.click();
  await expect(retry).toBeDisabled();
  server.acceptRetry();
  await expect(laptop.getByRole('progressbar', { name: 'Download' })).toHaveAttribute('aria-valuenow', '0');
  expect(server.callsOf(method.retryHarnessUpdate)).toMatchObject([{ request: { updateId: 'update-codex', runnerId: 'macbook' }, key: expect.any(String) }]);
  server.show(complete);
  await expect(total).toHaveText('3 of 3 machines updated');
  await expect(dialog.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '100');
  await expect(laptop).toContainText('1 agent restarted');
  await expect(dialog.getByRole('listitem').last()).not.toContainText('restarted');
  await dialog.getByRole('button', { name: 'Done' }).click();
  await expect(dialog).toHaveCount(0);
});

test('Eight machines keep the total visible while the rows scroll', async ({ page, studio }) => {
  const server = studio.server as ReturnType<typeof harnessUpdateServer>;
  server.show(eight);
  await openStudio(page, studio, '/harnesses');
  await start(page);
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('status')).toContainText('4 of 8 machines updated');
  expect(await heights(dialog)).toEqual([69, 37, 37, 37, 69, 69, 37, 37]);
  await page.setViewportSize({ width: 390, height: 490 });
  await dialog.getByText('Mac Studio').scrollIntoViewIfNeeded();
  await expect(dialog.getByText('Buildserver')).not.toBeInViewport();
  await expect(dialog.getByRole('status')).toBeInViewport();
  await expect(dialog.getByText('Mac Studio')).toBeInViewport();
  await expect(dialog.locator('.dialog-foot')).toBeInViewport();
});

test('An unknown version, missing times and long names keep the same heights', async ({ page, studio }) => {
  const server = studio.server as ReturnType<typeof harnessUpdateServer>;
  server.show([
    { ...updating[1], toVersion: '', downloadPercent: undefined, machineName: 'Long'.repeat(80) },
    { ...withError[1], runnerId: 'check', step: Step.CHECK_MODELS },
    { ...withError[1], runnerId: 'restart', step: Step.RESTART_AGENTS },
    { ...complete[2], endedAt: undefined, toVersion: '1.2.3-'.repeat(40) },
  ]);
  await openStudio(page, studio, '/harnesses');
  await start(page);
  const dialog = page.getByRole('dialog');
  const download = dialog.getByRole('progressbar', { name: 'Download' });
  await expect(download).toBeVisible();
  await expect(download).not.toHaveAttribute('aria-valuenow');
  await expect(download.locator('i')).not.toHaveCSS('animation-name', 'none');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect(download.locator('i')).toHaveCSS('animation-name', 'none');
  await expect(dialog.getByRole('listitem').first()).not.toContainText('0.172.0');
  await expect(dialog.getByText('Check models errored')).toBeVisible();
  await expect(dialog.getByText('Restart agents errored')).toBeVisible();
  expect(await heights(dialog)).toEqual([69, 37, 37, 37]);
  expect(await dialog.getByRole('listitem').evaluateAll(rows => rows.every(row => row.scrollWidth <= row.clientWidth))).toBe(true);
});
