import { WEB_CONTRACT } from '@lgtm/api/revision';
import { readFile } from 'node:fs/promises';
import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { RunnerService } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { ServiceSettingsSchema, SettingsService, type RestorePortableSetupRequest, type WatchServiceSettingsResponseSchema } from '@lgtm/api/settings';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { controlledWatch, procedure, serveWebsite, test } from './support/repository-server';

const backup = {
  version: 1, siteCheckIntervalSeconds: 20,
  checklist: { harnesses: ['claude', 'codex'], repositories: [{ letters: 'LS', tracked: true }] },
};
const file = (buffer: Buffer) => ({ name: 'setup.json', mimeType: 'application/json', buffer });
const exact = { exact: true };
const background = new Set([procedure.discovery, procedure.machines, procedure.repositories, '/' + RunnerService.typeName + '/ListRunnerInvitations', '/' + SettingsService.typeName + '/WatchServiceSettings']);
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});
type Restore = { body: RestorePortableSetupRequest; key: string | null };
type Site = { requests: string[]; restores: Restore[]; changeInterval(): void };

async function fixture(pageOrigin: string) {
  const settings = create(ServiceSettingsSchema, {
    revision: 3n, firstRunDone: true, siteCheckIntervalSeconds: 15, workspaceFolder: '/fixture/private-workspace',
    publicAddress: 'https://private.example.invalid', terminalsEnabled: true,
  });
  const views = controlledWatch<MessageInitShape<typeof WatchServiceSettingsResponseSchema>>();
  const restores: Restore[] = [];
  const publish = () => {
    settings.revision++;
    views.attempts.at(-1)!.send({ change: { case: 'saved', value: { settings } } });
  };
  const peer = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, SettingsService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [
          { id: 'source', name: 'Local sample', letters: 'LS', mainBranch: 'private-branch', tracked: true, cloneLink: 'https://example.invalid/private' },
        ] } } };
        await untilAborted(signal);
      });
      router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
        const changes = views.read(signal);
        yield { change: { case: 'all', value: { views: [{ settings }] } } };
        yield* changes;
      });
      router.rpc(SettingsService.method.getPortableSetup, () => ({ setup: backup }));
      router.rpc(SettingsService.method.restorePortableSetup, (body, context) => {
        restores.push({ body, key: context.requestHeader.get('Lgtm-Request-Key') });
        if (body.setup) settings.siteCheckIntervalSeconds = body.setup.siteCheckIntervalSeconds;
        settings.setupChecklist = body.setup?.checklist;
        publish();
        return { revision: settings.revision };
      });
    },
  });
  return {
    ...peer, restores,
    changeInterval() {
      settings.siteCheckIntervalSeconds = 45;
      publish();
    },
  };
}

const setupTest = test.extend<{ site: Site }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await fixture(web.origin);
      try {
        const requests: string[] = [];
        await page.route('**/*', (route) => {
          const url = new URL(route.request().url());
          const method = route.request().method();
          if (method !== 'OPTIONS' && (url.origin !== web.origin || method !== 'GET') && !background.has(url.pathname)) requests.push(url.pathname);
          if (url.origin !== web.origin && url.origin !== server.origin) return route.abort();
          return route.continue();
        });
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await page.goto(web.origin + '/#/settings');
        await page.getByRole('link', { name: 'Portable backup', ...exact }).click();
        await expect(page).toHaveURL(/#\/settings\?section=backup$/);
        await expect(page.getByRole('heading', { name: 'Portable backup', ...exact })).toBeVisible();
        await expect(page.getByRole('button', { name: 'Download backup', ...exact })).toBeEnabled();
        await use({ requests, restores: server.restores, changeInterval: server.changeInterval });
      } finally { await server.stop(); }
    } finally { await web.stop(); }
  },
});
setupTest.use({ ignoreHTTPSErrors: true });

setupTest('Review and cancel a download, then confirm a restore and a replacement', async ({ page, site }) => {
  const lookup = page.locator('.portable-backup details');
  await lookup.locator('summary').click();
  await expect(lookup.getByRole('listitem')).toHaveText(['LS Local sample']);
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    page.getByRole('button', { name: 'Download backup', ...exact }).click(),
  ]);
  const bytes = await readFile(await download.path());
  expect(JSON.parse(bytes.toString())).toEqual(backup);
  expect(site.requests).toEqual(['/' + SettingsService.typeName + '/GetPortableSetup']);
  site.requests.length = 0;

  const input = page.getByLabel('Choose backup', exact);
  const review = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Review backup', ...exact }) });
  const restore = page.getByRole('button', { name: 'Restore setup', ...exact });
  const checklist = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Setup checklist', ...exact }) });
  await input.setInputFiles(file(bytes));
  await expect(review).toBeVisible();
  await expect(review).toContainText('Claude Code, Codex');
  await expect(review.getByRole('listitem')).toHaveText(['LS Tracked by link']);
  await expect(review).toContainText(/15 seconds.*20 seconds/);
  await expect(review).toContainText('grants no access');
  await expect(restore).toBeEnabled();
  await page.getByRole('button', { name: 'Cancel', ...exact }).click();
  await expect(review).toBeHidden();
  await expect(restore).toBeHidden();
  await input.setInputFiles(file(bytes));
  await expect(review).toBeVisible();
  expect(site.requests).toEqual([]);
  await restore.click();
  await expect(review).toBeHidden();
  await expect(checklist).toBeVisible();
  await expect(checklist.getByRole('listitem')).toHaveText(['LS Tracked by link']);
  await expect(checklist).toContainText('Claude Code, Codex');
  await expect(checklist.getByRole('link', { name: 'Harnesses' })).toHaveAttribute('href', '#/harnesses');
  await expect(checklist.getByRole('link', { name: 'Machines' })).toHaveAttribute('href', '#/machines');
  expect(site.restores).toMatchObject([{
    body: { baseRevision: 3n, setup: backup, replaceChecklist: false, clearChecklist: false }, key: expect.stringMatching(/^[0-9a-f]{32}$/),
  }]);

  const replacement = { ...backup, checklist: { harnesses: ['codex'], repositories: [{ letters: 'AB', tracked: false }] } };
  await input.setInputFiles(file(Buffer.from(JSON.stringify(replacement))));
  await expect(review).toBeVisible();
  await expect(review.getByRole('listitem')).toHaveText(['AB Local only']);
  await expect(checklist.getByRole('listitem')).toHaveText(['LS Tracked by link']);
  await expect(restore).toBeHidden();
  expect(site.restores).toHaveLength(1);
  await page.getByRole('button', { name: 'Replace checklist and restore', ...exact }).click();
  await expect(review).toBeHidden();
  await expect(checklist.getByRole('listitem')).toHaveText(['AB Local only']);
  expect(site.restores[1]?.body).toMatchObject({ baseRevision: 4n, setup: replacement, replaceChecklist: true });
  expect(site.requests).toEqual(Array(2).fill('/' + SettingsService.typeName + '/RestorePortableSetup'));
});

for (const lost of [false, true]) {
  setupTest(`The settings watch arrives before a ${lost ? 'lost' : 'successful'} restore reply`, async ({ page, site }) => {
    const pane = page.locator('.portable-backup');
    const restore = pane.getByRole('button', { name: 'Restore setup', ...exact });
    const alert = pane.getByRole('alert');
    const status = pane.getByRole('status');
    let release!: () => void;
    const held = new Promise<void>(resolve => { release = resolve; });
    await page.route('**/lgtm.v1.SettingsService/RestorePortableSetup', async route => {
      const response = await route.fetch();
      await held;
      if (lost) await route.abort('connectionfailed');
      else await route.fulfill({ response });
    }, { times: 1 });

    try {
      await pane.getByLabel('Choose backup', exact).setInputFiles(file(Buffer.from(JSON.stringify(backup))));
      await restore.click();
      // Seeing the saved checklist proves the watch advanced while the reply is held.
      await expect(pane.getByRole('heading', { name: 'Setup checklist', ...exact })).toBeVisible();
      await expect(restore).toBeDisabled();
      expect.soft(await alert.allTextContents()).toEqual([]);
      await expect(status).toHaveCount(0);
    } finally {
      release();
    }

    if (lost) {
      await expect(alert).toContainText('Studio could not confirm the change.');
      await expect(status).toHaveCount(0);
      await expect(restore).toBeDisabled();
      await expect(pane.getByRole('button', { name: 'Cancel', ...exact })).toBeEnabled();
      site.changeInterval();
      await expect(alert).toContainText('Settings changed during review.');
      await expect(restore).toBeDisabled();
    } else {
      await expect(status).toHaveText('Studio saved the browser interval and setup checklist.');
      await expect(alert).toHaveCount(0);
      await expect(restore).toBeHidden();
    }
    expect(site.restores).toHaveLength(1);
  });
}

setupTest('A later settings change replaces an earlier restore error and requires a fresh review', async ({ page, site }) => {
  const pane = page.locator('.portable-backup');
  const restore = pane.getByRole('button', { name: 'Restore setup', ...exact });
  const alert = pane.getByRole('alert');
  const input = pane.getByLabel('Choose backup', exact);
  const bytes = Buffer.from(JSON.stringify(backup));
  await page.route('**/lgtm.v1.SettingsService/RestorePortableSetup', route => route.abort('connectionfailed'), { times: 1 });
  await input.setInputFiles(file(bytes));
  await restore.click();
  await expect(alert).toContainText('Studio could not confirm the change.');
  await expect(restore).toBeEnabled();

  site.changeInterval();
  await expect(restore).toBeDisabled();
  await expect(alert).toHaveText('Settings changed during review. Cancel and review the latest settings before continuing.');
  await pane.getByRole('button', { name: 'Cancel', ...exact }).click();
  await input.setInputFiles(file(bytes));
  await expect(restore).toBeEnabled();
  await expect(alert).toHaveCount(0);
  await expect(pane).toContainText(/45 seconds.*20 seconds/);
  expect(site.restores).toHaveLength(0);
});

setupTest('Invalid backups never leave the browser or expose their contents', async ({ page, site }) => {
  const valid = JSON.stringify(backup);
  const input = page.getByLabel('Choose backup', exact);
  const alert = page.getByRole('alert');
  for (const invalid of [
    '{',
    JSON.stringify({ ...backup, version: 2 }),
    JSON.stringify({ ...backup, siteCheckIntervalSeconds: 0 }),
    JSON.stringify({ ...backup, checklist: { ...backup.checklist, harnesses: ['fixture-secret'] } }),
    JSON.stringify({ ...backup, checklist: { ...backup.checklist, harnesses: ['codex', 'codex'] } }),
    JSON.stringify({ ...backup, checklist: { ...backup.checklist, token: 'fixture-secret' } }),
    valid.replace('"LS"', '"/fixture-secret"'),
    valid.replace('"tracked":true', '"tracked":"true"'),
    valid.replace('"tracked":true', '"tracked":true,"url":"fixture-secret"'),
    valid.replace('"version":1', '"version":1,"__proto__":{}'),
    valid.replace('"version":1', '"version":2,"version":1'),
    valid.padEnd(65_537),
  ]) {
    await input.setInputFiles(file(Buffer.from(valid)));
    await expect(page.getByRole('heading', { name: 'Review backup', ...exact })).toBeVisible();
    await expect(alert).toBeHidden();
    await input.setInputFiles(file(Buffer.from(invalid)));
    await expect(alert).toBeVisible();
    await expect(page.getByRole('button', { name: 'Restore setup', ...exact })).toBeHidden();
    await expect(page.locator('body')).not.toContainText('fixture-secret');
  }
  expect(site.requests).toEqual([]);
});

setupTest('A change during review requires a new review, and clearing the checklist requires confirmation', async ({ page, site }) => {
  const input = page.getByLabel('Choose backup', exact);
  const restore = page.getByRole('button', { name: 'Restore setup', ...exact });
  const cancel = page.getByRole('button', { name: 'Cancel', ...exact });
  const checklist = page.getByRole('heading', { name: 'Setup checklist', ...exact });
  const bytes = Buffer.from(JSON.stringify(backup));
  await input.setInputFiles(file(bytes));
  await expect(restore).toBeEnabled();
  site.changeInterval();
  await expect(page.getByRole('alert')).toContainText('Settings changed during review.');
  await expect(restore).toBeDisabled();
  await cancel.click();
  await input.setInputFiles(file(bytes));
  await expect(restore).toBeEnabled();
  expect(site.requests).toEqual([]);
  await restore.click();
  await expect(checklist).toBeVisible();
  expect(site.restores[0]?.body).toMatchObject({ baseRevision: 4n, setup: backup });

  const clear = page.getByRole('button', { name: 'Clear checklist', ...exact });
  const confirm = page.getByRole('button', { name: 'Confirm removal', ...exact });
  await clear.click();
  await expect(confirm).toBeEnabled();
  await cancel.click();
  await expect(confirm).toBeHidden();
  await expect(checklist).toBeVisible();
  await clear.click();
  expect(site.restores).toHaveLength(1);
  await confirm.click();
  await expect(checklist).toBeHidden();
  expect(site.restores[1]?.body).toMatchObject({ baseRevision: 5n, clearChecklist: true, replaceChecklist: false });
  expect(site.restores[1]?.body.setup).toBeUndefined();
  expect(site.requests).toEqual(Array(2).fill('/' + SettingsService.typeName + '/RestorePortableSetup'));
});
