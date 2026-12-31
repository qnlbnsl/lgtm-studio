import { create } from '@bufbuild/protobuf';
import { Code } from '@connectrpc/connect';
import { ServiceSettingsSchema } from '@lgtm/api/settings';
import { expect, type Page } from '@playwright/test';
import { observeRepositorySession, serveRepositorySession, serveWebsite, sessionProcedure, sessionRegistry, test } from './support/repository-server';

const draft = 'Keep the draft across reconnect.';
const exact = { exact: true };
const badge = (page: Page, status: string) => page.getByRole('button', { name: `Connection: ${status}`, ...exact });

const connectionTest = test.extend<{
  rig: { origin: string; service: Awaited<ReturnType<typeof serveRepositorySession>>; registry: ReturnType<typeof sessionRegistry> };
}>({
  rig: async ({ website, page }, use) => {
    const web = await serveWebsite(website, '127.0.0.1');
    const registry = sessionRegistry();
    const service = await serveRepositorySession({
      pageOrigin: web.origin, hostname: '127.0.0.1', listener: 'connection', registry,
      // A finished first run keeps the server without repositories on Remote access instead of opening setup.
      websiteSettings: create(ServiceSettingsSchema, { revision: 1n, sitePort: 8787, siteEnabled: true, siteCheckIntervalSeconds: 15, firstRunDone: true }),
    });
    try {
      await observeRepositorySession(page, [web.origin, service.origin]);
      await use({ origin: web.origin, service, registry });
    } finally {
      await Promise.all([web.stop(), service.stop()]);
    }
  },
});

async function enter(page: Page, origin: string, service: string) {
  await page.goto(origin + '/#/settings?section=remote');
  await expect.poll(() => page.evaluate(() => typeof window.repositorySessionProbe.bridge?.connect)).toBe('function');
  await page.evaluate((address) => window.repositorySessionProbe.bridge!.connect(address), service);
  await page.evaluate(() => window.lgtm.act.signIn('browser fixture input'));
  await expect(badge(page, 'Live')).toBeVisible();
  await expect(page.getByLabel('Requested website port', exact)).toHaveValue('8787');
}

async function reconnect(page: Page, status: string) {
  await badge(page, status).click();
  await page.getByRole('menuitem', { name: 'Reconnect now', ...exact }).click();
}

function state(page: Page) {
  return page.evaluate(() => {
    const { conn, drafts } = window.lgtm.store.state;
    return { status: conn.status, lastHeard: conn.lastHeard, draft: drafts['thread:connection'] };
  });
}

connectionTest('reconnect keeps a draft and waits for authenticated snapshots', async ({ page, rig }) => {
  await page.clock.install();
  await enter(page, rig.origin, rig.service.origin);
  await page.evaluate((text) => { window.lgtm.store.state.drafts['thread:connection'] = text; }, draft);
  const before = await state(page);
  const calls = () => rig.service.calls().filter((call) => call.method === 'discovery').length;
  const initialCalls = calls();

  const failedDiscovery = page.waitForEvent('requestfailed', (request) => request.url().endsWith(sessionProcedure.discovery));
  await page.route(rig.service.origin + sessionProcedure.discovery, (route) => route.abort('internetdisconnected'), { times: 1 });
  await reconnect(page, 'Live');
  await failedDiscovery;
  await expect.poll(() => state(page)).toEqual({ ...before, status: 'reconnecting' });

  const discovery = rig.service.hold('discovery');
  const snapshot = rig.service.hold('watch');
  await reconnect(page, 'Reconnecting');
  await discovery.arrived;
  await reconnect(page, 'Reconnecting');
  expect(calls()).toBe(initialCalls + 1);
  discovery.release();
  await snapshot.arrived;
  await expect(badge(page, 'Reconnecting')).toBeVisible();
  snapshot.release();
  await expect(badge(page, 'Live')).toBeVisible();
  await expect.poll(() => state(page)).toMatchObject({ draft });
});

connectionTest('a saved browser interval changes quiet checks without applying the requested port', async ({ page, rig }) => {
  await page.clock.install();
  await enter(page, rig.origin, rig.service.origin);
  const calls = () => rig.service.calls().filter((call) => call.method === 'discovery').length;
  const initialCalls = calls();
  await page.getByLabel('Check-in', exact).fill('5');
  await page.getByLabel('Requested website port', exact).fill('18887');
  await page.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(page.getByText('Website changes take effect at the next server start.', exact)).toBeVisible();
  await expect(page.getByText('8787', exact)).toBeVisible();
  await page.clock.runFor(4_000);
  expect(calls()).toBe(initialCalls);
  await page.clock.runFor(1_100);
  await expect.poll(calls).toBe(initialCalls + 1);
  await expect(badge(page, 'Live')).toBeVisible();
});

connectionTest('a refused discovery uses sign-in and an old reply cannot restore a signed-out session', async ({ page, rig }) => {
  await enter(page, rig.origin, rig.service.origin);
  const discovery = await page.evaluateHandle(({ origin, path }) => window.repositorySessionProbe.hold(origin, path),
    { origin: rig.service.origin, path: sessionProcedure.discovery });
  await reconnect(page, 'Live');
  await expect.poll(() => discovery.evaluate((reply) => reply.ready)).toBe(true);
  await page.evaluate(() => window.lgtm.act.signOut());
  await discovery.evaluate((reply) => reply.release());
  await discovery.dispose();
  await expect(page.getByRole('button', { name: 'Sign in', ...exact })).toBeVisible();
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.session.status)).toBe('out');

  // Sign-out opened the sign-in page, so the form signs in again and leaves it.
  await page.getByLabel('Password', exact).fill('browser fixture input');
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
  await expect(badge(page, 'Live')).toBeVisible();
  await page.evaluate((text) => { window.lgtm.store.state.drafts['thread:connection'] = text; }, draft);
  rig.service.refuse('discovery', Code.Unauthenticated);
  await reconnect(page, 'Live');
  await expect(page.getByRole('button', { name: 'Sign in', ...exact })).toBeVisible();
  await expect.poll(() => state(page)).toMatchObject({ draft });
});

connectionTest('a first snapshot that takes longer than the check interval is received whole', async ({ page, rig }) => {
  await page.addInitScript((path) => {
    const received = window.fetch;
    const probe = Object.assign(window, { slowReplies: 0 });
    // A slow connection: the reply arrives in 12 pieces, one every two seconds.
    window.fetch = async (input, init) => {
      const reply = await received(input, init);
      if (!String(input instanceof Request ? input.url : input).endsWith(path)) return reply;
      probe.slowReplies++;
      const pieces = reply.body!.pipeThrough(new TransformStream<Uint8Array, Uint8Array>({
        async transform(chunk, output) {
          const size = Math.ceil(chunk.length / 12);
          for (let at = 0; at < chunk.length; at += size) {
            await new Promise((done) => setTimeout(done, 2_000));
            output.enqueue(chunk.slice(at, at + size));
          }
        },
      }));
      return new Response(pieces, { status: reply.status, headers: reply.headers });
    };
  }, '/lgtm.v1.RunnerService/WatchRunners');
  await page.clock.install();
  await page.goto(rig.origin + '/#/settings?section=remote');
  await expect.poll(() => page.evaluate(() => typeof window.repositorySessionProbe.bridge?.connect)).toBe('function');
  await page.evaluate((address) => window.repositorySessionProbe.bridge!.connect(address), rig.service.origin);
  await page.evaluate(() => window.lgtm.act.signIn('browser fixture input'));
  const slowReplies = () => page.evaluate(() => (window as unknown as { slowReplies: number }).slowReplies);
  await expect.poll(slowReplies).toBe(1);
  for (let second = 0; second < 30; second++) await page.clock.runFor(1_000);
  await expect(badge(page, 'Live')).toBeVisible();
  expect(await slowReplies()).toBe(1);
});
