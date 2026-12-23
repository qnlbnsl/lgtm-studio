import { create } from '@bufbuild/protobuf';
import { RunnerSchema, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { expect, type Page } from '@playwright/test';
import { observeWebsite, serveRepositoryDiscovery, serveWebsite, test } from './support/repository-server';
import { passWelcome } from './support/welcome';

const watchedWorker = (id: string, version?: string) => create(RunnerSchema, {
  id, name: id, state: RunnerState.ONLINE, agentLimit: 2, harnessesScanned: true,
  harnesses: [version === undefined ? { harness: 'codex' } : { harness: 'codex', version }],
});
type Discovery = Awaited<ReturnType<typeof serveRepositoryDiscovery>>;

function navigate(page: Page, route: string) {
  return page.evaluate((hash) => { location.hash = hash; }, route);
}

async function selectServer(page: Page, server: Discovery) {
  await passWelcome(page);
  await page.getByLabel('Server address', { exact: true }).fill(server.origin);
  await page.getByRole('button', { name: 'Connect', exact: true }).click();
  await server.discoveryRequested;
  server.releaseDiscovery();
  await page.getByLabel('Password', { exact: true }).fill('browser fixture input');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await server.machinesRequested;
  server.releaseMachines();
  await expect.poll(() => page.evaluate(() => {
    const s = window.lgtm.store.state;
    return s.server.synced && s.session.status === 'in';
  })).toBe(true);
}

async function leaveServer(page: Page) {
  await page.evaluate(() => window.lgtm.act.signOut());
  await page.getByRole('button', { name: /^Change the server\./ }).click();
}

test('post-1b 4: the Codex row uses the first available watched version', async ({ page, website }) => {
  const web = await serveWebsite(website);
  const alternatives: Discovery[] = [];
  try {
    const cases = [
      { first: '1.2.3', second: '9.8.7' },
      { first: undefined, second: '9.8.7' },
    ];
    for (const { first, second } of cases) {
      alternatives.push(await serveRepositoryDiscovery(web.origin, { services: [ProjectService.typeName] }, [
        watchedWorker('First watched worker', first),
        watchedWorker('Second watched worker', second),
      ]));
    }
    const trace = await observeWebsite(page, [web.origin, ...alternatives.map((server) => server.origin)]);
    await page.goto(web.origin + '/#/home');
    for (const [index, { first, second }] of cases.entries()) {
      await test.step(first ? 'Both workers report versions' : 'The first worker omits its version', async () => {
        const server = alternatives[index]!;
        await selectServer(page, server);
        expect(await page.evaluate(() => window.lgtm.store.state.machines.map(({ harnesses }) => harnesses?.codex)))
          .toEqual([first ?? null, second]);
        await navigate(page, '/machines');
        const detail = page.locator('.svc-detail');
        const heading = detail.getByRole('heading', { name: 'Harnesses', exact: true });
        const installed = heading.locator('..').locator('h3:text-is("Harnesses") + ul').getByRole('listitem');
        for (const [name, version] of [['First watched worker', first], ['Second watched worker', second]] as const) {
          await page.getByRole('button', { name: `Show details for ${name}`, exact: true }).click();
          await expect(heading).toBeVisible();
          const codex = installed.filter({ hasText: 'Codex' });
          if (version === undefined) await expect.soft(codex).not.toContainText(/\d+\.\d+/, { timeout: 1800 });
          else await expect.soft(codex).toContainText(version, { timeout: 1800 });
          await page.getByRole('button', { name: `Hide details for ${name}`, exact: true }).click();
          await expect(detail).toHaveCount(0);
        }
        if (index === 0) await leaveServer(page);
      });
    }
    expect(trace.errors).toEqual([]);
  } finally {
    await Promise.all([web.stop(), ...alternatives.map((server) => server.stop())]);
  }
});
