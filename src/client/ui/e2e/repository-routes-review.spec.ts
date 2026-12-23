import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { RunnerSchema, RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { expect, type Page } from '@playwright/test';
import {
  observeWebsite, serveRepositoryDiscovery, serveRepositorySession, serveWebsite, sessionRegistry, test,
} from './support/repository-server';
import { passWelcome } from './support/welcome';

const exact = { exact: true };
const check = { timeout: 1800 };
const reconnectProcedure = `/${RunnerService.typeName}/${RunnerService.method.reconnectRunner.name}`;
const connected = create(RunnerSchema, {
  id: 'review-worker', name: 'Route review worker', state: RunnerState.ONLINE, agentLimit: 3,
  connectedAt: timestampFromMs(Date.parse('2026-11-27T11:30:00Z')),
});

const reviewTest = test.extend<{ web: string }>({
  web: async ({ website }, use) => {
    const web = await serveWebsite(website);
    try { await use(web.origin); } finally { await web.stop(); }
  },
});

async function openMachines(page: Page, web: string, address: string) {
  await page.goto(web + '/#/home');
  await passWelcome(page);
  await page.getByLabel('Server address', exact).fill(address);
  await page.getByRole('button', { name: 'Connect', ...exact }).click();
  await page.getByLabel('Password', exact).fill('browser fixture input');
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
  await expect.poll(() => page.evaluate(() => {
    const { server, session } = window.lgtm.store.state;
    return { synced: server.synced, session: session.status };
  })).toEqual({ synced: true, session: 'in' });
  await page.evaluate(() => { location.hash = '/machines'; });
  await expect(page.getByRole('heading', { name: 'Machines', ...exact })).toBeVisible();
}

const machineActions = (page: Page, name: string) => page.getByRole('button', { name: `Actions for ${name}`, ...exact });
const machineRow = (page: Page, name: string) => page.locator('.svc-machines tbody > tr').filter({ has: machineActions(page, name) });
const calling = (page: Page, name: string) => page.locator('.toasts').getByText(`Calling ${name}…`, exact);

async function recordReconnect(page: Page, address: string, web: string) {
  const requestedIds: string[] = [];
  await page.route(address + reconnectProcedure, async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    requestedIds.push(route.request().postDataJSON().id);
    await route.fulfill({ json: {}, headers: {
      'Access-Control-Allow-Origin': web, 'Access-Control-Allow-Credentials': 'true',
    } });
  });
  return requestedIds;
}

reviewTest('post-4 1: watched machines offer neither reconnect nor restart', async ({ page, web }) => {
  const server = await serveRepositorySession({ pageOrigin: web, listener: 'routes-review',
    registry: sessionRegistry(), clients: [connected] });
  try {
    const trace = await observeWebsite(page, [web, server.origin]);
    const requestedIds = await recordReconnect(page, server.origin, web);
    await openMachines(page, web, server.origin);
    const row = machineRow(page, connected.name);
    const menu = page.getByRole('menu');
    const reconnectAction = menu.getByRole('menuitem', { name: /\b(?:reconnect|restart)\b/i });

    for (const status of ['Online', 'Offline'] as const) {
      await test.step(`Watch reports the machine ${status.toLowerCase()}`, async () => {
        if (status === 'Offline') {
          server.send({ case: 'saved', value: create(RunnerSchema, {
            ...connected, state: RunnerState.OFFLINE, connectedAt: undefined,
          }) });
        }
        await expect(row.getByText(status, exact)).toBeVisible();
        await machineActions(page, connected.name).click();
        await expect(menu.getByRole('menuitem', { name: 'Rename', ...exact })).toBeEnabled();
        await expect.soft(reconnectAction, `${status} watched machine has no reconnect or restart entry.`).toHaveCount(0, check);
        // Exercise a leaked action so the test can also observe its side effects.
        if (await reconnectAction.count() === 1 && await reconnectAction.isEnabled()) await reconnectAction.click();
        await expect.soft(calling(page, connected.name), `${status} watched machine has no calling toast.`).toHaveCount(0, check);
        await page.keyboard.press('Escape');
        await expect(menu).toHaveCount(0);
        expect.soft(requestedIds, `${status} watched machine receives no reconnect request.`).toEqual([]);
      });
    }
    expect(trace.errors).toEqual([]);
  } finally {
    await server.stop();
  }
});

async function readings(page: Page, name: string) {
  const labels = await page.locator('.svc-machines thead th').allTextContents();
  const row = machineRow(page, name);
  await expect(row).toBeVisible();
  return Object.fromEntries(['CPU', 'Memory', 'Last seen'].map((label) => {
    const column = labels.indexOf(label);
    expect(column, `The Machines table has a ${label} column.`).toBeGreaterThanOrEqual(0);
    // These columns are hidden by the existing phone layout.
    return [label, row.locator('td').nth(column)];
  }));
}

reviewTest('post-4 2: watched machine readings preserve omitted values and measured zero', async ({ page, web }) => {
  const server = await serveRepositoryDiscovery(web, { services: [ProjectService.typeName] }, [
    create(RunnerSchema, { ...connected, id: 'no-processor', name: 'No processor reading', memoryPercent: 0 }),
    create(RunnerSchema, { ...connected, id: 'no-memory', name: 'No memory reading', cpuPercent: 0 }),
    create(RunnerSchema, { id: 'no-contact', name: 'No last contact', state: RunnerState.OFFLINE }),
    create(RunnerSchema, { id: 'with-contact', name: 'Reported last contact', state: RunnerState.OFFLINE,
      lastSeen: timestampFromMs(Date.parse('2026-11-27T11:46:00Z')) }),
  ]);
  try {
    const trace = await observeWebsite(page, [web, server.origin]);
    server.releaseDiscovery();
    server.releaseMachines();
    await openMachines(page, web, server.origin);

    const noProcessor = await readings(page, 'No processor reading');
    const noMemory = await readings(page, 'No memory reading');
    await expect.soft(noProcessor.CPU, 'An omitted processor measurement is shown as a dash.').toHaveText('—', check);
    await expect.soft(noProcessor.Memory, 'Measured zero memory use is shown as zero percent.').toHaveText('0%', check);
    await expect.soft(noMemory.CPU, 'Measured zero processor use is shown as zero percent.').toHaveText('0%', check);
    await expect.soft(noMemory.Memory, 'An omitted memory measurement is shown as a dash.').toHaveText('—', check);

    const noContact = await readings(page, 'No last contact');
    const reportedContact = await readings(page, 'Reported last contact');
    await expect.soft(noContact['Last seen'], 'An omitted last contact has no elapsed time.').toHaveText(/^(?:—)?$/, check);
    // The fixture clock is paused at 12:01 UTC.
    await expect(reportedContact['Last seen']).toHaveText('15 min ago');
    expect(trace.errors).toEqual([]);
  } finally {
    await server.stop();
  }
});
