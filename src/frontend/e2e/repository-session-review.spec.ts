import { create } from '@bufbuild/protobuf';
import { ClientSchema, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { WorkflowScope, WorkflowService } from '@lgtm/api/workflows';
import { expect, type Page } from '@playwright/test';
import { observeRepositorySession, observeWebsite, serveRepositoryDiscovery, serveWebsite, test } from './support/repository-server';
import { passWelcome } from './support/welcome';

const watchedWorker = (id: string, version?: string) => create(ClientSchema, {
  id, name: id, state: ClientState.ONLINE, agentLimit: 2, harnessesScanned: true,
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
    return s.server.repositoryMode && s.server.synced && s.session.status === 'in';
  })).toBe(true);
}

async function leaveServer(page: Page) {
  await page.evaluate(() => window.lgtm.act.signOut());
  await page.getByRole('button', { name: /^Change the server\./ }).click();
}

function workflowStorage(page: Page) {
  return page.evaluate(() => ['lgtm-mock:workflows', 'lgtm-mock:workflow-history']
    .map((key) => localStorage.getItem(key) !== null));
}

test('post-1b 2: a held sample workflow clone cannot write after switching servers', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const real = await serveRepositoryDiscovery(web.origin, { services: [ProjectService.typeName] }, [
      watchedWorker('Review worker', '1.2.3'),
    ]);
    try {
      const trace = await observeRepositorySession(page, [web.origin, real.origin]);
      await page.clock.resume();
      await page.goto(web.origin + '/#/home');
      await page.getByRole('button', { name: 'Use sample data', exact: true }).click();
      await expect.poll(() => page.evaluate(() => {
        const s = window.lgtm.store.state;
        return s.session.status === 'in' && s.server.synced && !s.server.repositoryMode;
      })).toBe(true);
      await navigate(page, '/workflows');
      const shipped = page.getByRole('row').filter({ has: page.getByRole('link', { name: 'Build loop', exact: true }) });
      await shipped.getByRole('button', { name: 'Workflow actions', exact: true }).click();
      await page.getByRole('menuitem', { name: 'Copy to…', exact: true }).click();
      const clone = page.getByRole('dialog', { name: 'Copy to…', exact: true });
      const name = 'Clone from the departed workspace';
      await clone.getByRole('combobox', { name: 'A repository', exact: true }).selectOption({ label: 'lgtm-studio' });
      await clone.getByLabel('Name', { exact: true }).fill(name);
      const reply = await page.evaluateHandle(({ readPath, scope }) => {
        let release!: () => void;
        const gate = new Promise<void>((done) => { release = done; });
        const reply = { ready: false, release };
        window.discoveryProbe.holdLocalReply = (path, request) => {
          if (path !== readPath || (request as { scope?: number }).scope !== scope) return;
          delete window.discoveryProbe.holdLocalReply;
          reply.ready = true;
          return gate;
        };
        return reply;
      }, { readPath: `/${WorkflowService.typeName}/${WorkflowService.method.getWorkflowDefinition.name}`, scope: WorkflowScope.SHIPPED });
      const createCopy = clone.getByRole('button', { name: 'Create', exact: true });
      await expect(createCopy).toBeEnabled();
      await createCopy.click();
      await expect.poll(() => reply.evaluate((held) => held.ready)).toBe(true);
      await expect(createCopy).toBeDisabled();
      expect(await workflowStorage(page)).toEqual([false, false]);

      await leaveServer(page);
      await selectServer(page, real);
      expect(await workflowStorage(page)).toEqual([false, false]);
      await navigate(page, '/workflows');
      const unavailable = page.getByText('Workflows is not connected yet', { exact: true });
      await expect(unavailable).toBeVisible();
      await reply.evaluate((held) => new Promise<void>((done) => {
        // Let the delivered reply and its promise continuations reach the application.
        const channel = new MessageChannel();
        channel.port1.onmessage = () => { channel.port1.close(); channel.port2.close(); done(); };
        held.release();
        channel.port2.postMessage(null);
      }));
      await reply.dispose();
      await expect(page).toHaveURL(/#\/workflows$/);
      await expect(unavailable).toBeVisible();
      expect.soft(await workflowStorage(page), 'The released sample clone leaves both storage records absent.').toEqual([false, false]);
      const savePath = `/${WorkflowService.typeName}/${WorkflowService.method.saveWorkflow.name}`;
      const saves = await page.evaluate((path) => ({
        sample: window.discoveryProbe.calls.filter((call) => call === path),
        remote: window.repositorySessionProbe.requests.filter((call) => call.endsWith(path)),
      }), savePath);
      expect(saves).toEqual({ sample: [], remote: [] });
      await expect(page.getByText(name, { exact: true })).toHaveCount(0);
      expect(trace.errors).toEqual([]);
    } finally {
      await real.stop();
    }
  } finally {
    await web.stop();
  }
});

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
        const harnesses = heading.locator('..');
        const installed = harnesses.locator('h3:text-is("Harnesses") + ul').getByRole('listitem');
        for (const [name, version] of [['First watched worker', first], ['Second watched worker', second]] as const) {
          await page.getByRole('button', { name: `Show details for ${name}`, exact: true }).click();
          await expect(heading).toBeVisible();
          const expected = version === undefined ? [] : [`Codex ${version}`];
          const renderedText = { useInnerText: true, timeout: 1800 };
          await expect.soft(installed).toHaveText(expected, renderedText);
          await expect.soft(harnesses, 'The Harnesses section has no text outside the watched rows and its heading.')
            .toHaveText(['HARNESSES', ...expected, 'REPOSITORIES', 'No repositories', 'Add repository'].join(' '), renderedText);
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
