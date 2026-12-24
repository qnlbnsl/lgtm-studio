import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentService } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { RequestService } from '@lgtm/api/requests';
import { SettingsService } from '@lgtm/api/settings';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { observeWebsite, serveRepositoryDiscovery, serveWebsite, test } from './support/repository-server';
import { StudioServer, studioTest } from './support/studio/server';
import { passWelcome } from './support/welcome';

const projectService = 'lgtm.v1.ProjectService';
const workerId = 'discovery-worker';

const listSlices = [
  'machines', 'joining', 'repos', 'projects', 'teams', 'agents', 'requests', 'tasks', 'epics', 'sprints',
  'channels', 'posts', 'subscriptions', 'notifications',
] as const;
const countSlices = [...listSlices, 'threads', 'usage rows', 'usage limits', 'usage findings'];

async function workspaceCounts(page: Page) {
  return page.evaluate((keys) => {
    const state = window.lgtm.store.state;
    return {
      ...Object.fromEntries(keys.map((key) => [key, state[key]?.length ?? 0])),
      threads: Object.keys(state.threads ?? {}).length,
      'usage rows': state.usage?.rows?.length ?? 0,
      'usage limits': Object.keys(state.usage?.limits ?? {}).length,
      'usage findings': state.usage?.review?.findings?.length ?? 0,
    };
  }, listSlices);
}

function emptyCounts(watchedMachines = 0) {
  return { ...Object.fromEntries(countSlices.map((name) => [name, 0])), machines: watchedMachines };
}

test.describe('discovery checks the server', () => {
  for (const invalid of [{ product: 'unrelated-product' }, { contract: WEB_CONTRACT - 1 }, { contract: WEB_CONTRACT + 1 }]) {
    test(`validates ${'product' in invalid ? 'product' : `revision ${invalid.contract}`} before loading a workspace`, async ({ page, website }) => {
      const web = await serveWebsite(website);
      const server = await serveRepositoryDiscovery(web.origin, { services: [projectService], ...invalid });
      try {
        await observeWebsite(page, [web.origin, server.origin]);
        await page.goto(web.origin + '/#/home');
        server.releaseDiscovery();
        await passWelcome(page);
        await page.getByLabel('Server address', { exact: true }).fill(server.origin);
        await page.getByRole('button', { name: 'Connect', exact: true }).click();
        await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.status)).toBe('unreachable');
        expect(await workspaceCounts(page)).toEqual(emptyCounts());
      } finally {
        await server.stop();
        await web.stop();
      }
    });
  }
});

const reloadTest = studioTest(() => {
  const server = new StudioServer([ProjectService, AgentService, WorkService, RequestService, SettingsService])
    .set(RunnerService.method.watchRunners, [{ id: workerId, name: 'Discovery worker', state: RunnerState.ONLINE, agentLimit: 3 }])
    .set(SettingsService.method.watchServiceSettings, [{ settings: { revision: 1n, firstRunDone: true, phoneOfferDismissed: true } }]);
  server.signedIn = false;
  return server;
});
reloadTest.use({ ignoreHTTPSErrors: true });

reloadTest('a reload shows only watched records and drops in-memory drafts', async ({ page, studio }) => {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(error.message));
  await page.goto(studio.origin + '/#/home');
  await page.getByLabel('Password', { exact: true }).fill('browser fixture input');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  const machines = () => page.evaluate(() => window.lgtm?.store.state.machines.map((machine) => machine.id));
  await expect.poll(machines).toEqual([workerId]);
  const draft = await page.evaluate(() => {
    const { act, store } = window.lgtm;
    act.setPref('theme', 'dark');
    act.setDraft('thread:discovery-fixture', 'in-memory draft');
    return {
      kept: store.state.drafts['thread:discovery-fixture'] === 'in-memory draft',
      stored: Object.values(sessionStorage).some((value) => value.includes('in-memory draft')),
    };
  });
  expect.soft(draft).toEqual({ kept: true, stored: false });
  await page.reload();
  await expect.poll(machines).toEqual([workerId]);
  expect.soft(await workspaceCounts(page)).toEqual(emptyCounts(1));
  const settings = await page.evaluate(() => ({
    hasDraft: !!window.lgtm.store.state.drafts['thread:discovery-fixture'],
    theme: window.lgtm.store.state.prefs.theme,
  }));
  expect.soft(settings).toEqual({ hasDraft: false, theme: 'dark' });
  expect(errors).toEqual([]);
});
