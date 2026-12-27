import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { expect, type Page } from '@playwright/test';
import { openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

// A machine that starts for the first time after its approval, and the label of the computer that the person sits at.
const { method } = RunnerService;
const exact = { exact: true };
const facts = { address: '192.0.2.7', os: 'Linux', cores: 78, memoryGigabytes: 100 };
const waiting = { id: 'tower', name: 'tower.example', state: RunnerState.WAITING_FOR_APPROVAL, tokenId: 'tower-token', ...facts };
const starting = (approvedAt = Date.now()) => ({ id: 'tower', name: 'Tower', state: RunnerState.JOINING, runsAgents: true, agentLimit: 4, ...facts,
  start: { hostName: 'tower.example', approvedAt: timestampFromMs(approvedAt) } });
const ready = { ...starting(), state: RunnerState.ONLINE, harnessesScanned: true, start: undefined };

// The test server answers only the calls that it knows when it starts.
const studio = studioTest(() => {
  const server = workspace();
  return server.answer(method.approveRunner, () => { server.save(method.watchRunners, starting()); return {}; })
    .answer(method.removeRunner, ({ id }) => { server.remove(method.watchRunners, id); return {}; });
});
const list = (page: Page) => page.getByRole('region', { name: 'Waiting for approval', ...exact });
const tableRow = (page: Page, name: string) => page.getByRole('row').filter({ has: page.getByText(name, exact) });
/** The machines that a dialog offers. */
async function offered(page: Page, type: string, label: string) {
  await page.evaluate((type) => window.lgtm.act.openDialog({ type }), type);
  const names = await page.getByRole('dialog').getByRole('combobox', { name: new RegExp('^' + label) }).locator('option').allTextContents();
  await page.evaluate(() => window.lgtm.act.closeDialog());
  return names.map((name) => name.trim()).filter(Boolean);
}

studio('an approved machine starts in the waiting list and moves to the table when it is ready', async ({ page, studio: site }) => {
  const { server } = site;
  server.save(method.watchRunners, waiting);
  await openStudio(page, site, '/machines');
  await list(page).getByRole('button', { name: 'Approve as Tower', ...exact }).click();
  await expect(list(page).getByRole('status')).toHaveText('Starting Tower…');
  expect(server.callsOf(method.approveRunner).map((call) => call.request)).toMatchObject([{ id: 'tower', name: 'Tower' }]);
  await expect(list(page).getByText('tower.example', exact)).toBeVisible();
  await expect(list(page).locator('.auth-spin')).toBeVisible();
  await expect(list(page).getByRole('button')).toHaveCount(0);
  await expect(list(page).getByRole('textbox')).toHaveCount(0);
  await expect(tableRow(page, 'Tower')).toHaveCount(0);

  // The server holds the state, so a reload and a second window show it.
  await page.reload();
  await expect(list(page).getByRole('status')).toHaveText('Starting Tower…');
  await expect(tableRow(page, 'Tower')).toHaveCount(0);

  const choices = [['new-project', 'Run on'], ['add-repository', 'Machine'], ['create-repository', 'Machine']] as const;
  for (const [type, label] of choices) {
    const names = await offered(page, type, label);
    expect(names).toContain('Buildbox');
    expect(names).not.toContain('Tower');
  }
  server.save(method.watchRunners, ready);
  await expect(tableRow(page, 'Tower').getByRole('cell', { name: 'Online', ...exact })).toBeVisible();
  await expect(list(page)).toHaveCount(0);
  for (const [type, label] of choices) expect(await offered(page, type, label)).toContain('Tower');

  // An established machine that goes away stays in the table.
  server.change(method.watchRunners, 'tower', { state: RunnerState.OFFLINE });
  await expect(tableRow(page, 'Tower').getByRole('cell', { name: 'Offline', ...exact })).toBeVisible();
  await expect(list(page)).toHaveCount(0);
});

studio('a machine that is not ready within a minute says so and can be removed', async ({ page, studio: site }) => {
  const { server } = site;
  await openStudio(page, site, '/machines');
  server.save(method.watchRunners, starting(Date.now() - 54_000));
  await expect(list(page).getByRole('status')).toHaveText('Starting Tower…');
  await expect(list(page).getByRole('status')).toHaveText('Tower has not connected', { timeout: 10_000 });
  await expect(list(page).getByRole('status')).toHaveClass(/warn-text/);
  await expect(list(page).locator('.auth-spin')).toHaveCount(0);

  // A machine that is ready later still moves to the table.
  server.save(method.watchRunners, ready);
  await expect(tableRow(page, 'Tower')).toBeVisible();
  await expect(list(page)).toHaveCount(0);

  server.save(method.watchRunners, starting(Date.now() - 120_000));
  await list(page).getByRole('button', { name: 'Remove Tower', ...exact }).click();
  await page.getByRole('dialog', { name: 'Remove Tower?', ...exact }).getByRole('button', { name: 'Remove machine', ...exact }).click();
  await expect(list(page)).toHaveCount(0);
  expect(server.callsOf(method.removeRunner).map((call) => call.request)).toMatchObject([{ id: 'tower' }]);
});

studio('the machine that hosts the server can be removed only before its approval', async ({ page, studio: site }) => {
  const { server } = site;
  server.set(method.watchRunners, [{ ...waiting, hostsServer: true }]);
  await openStudio(page, site, '/machines');
  await expect(list(page).getByRole('button', { name: 'Approve as Tower', ...exact })).toBeVisible();
  // The installer asks for this after a join that failed on the machine itself.
  await expect(list(page).getByRole('button', { name: 'Remove tower.example', ...exact })).toBeVisible();
  server.save(method.watchRunners, { ...starting(Date.now() - 120_000), hostsServer: true });
  await expect(list(page).getByRole('status')).toHaveText('Tower has not connected');
  await expect(list(page).getByRole('button')).toHaveCount(0);
});

for (const [where, site, computer, labelled] of [
  ['a browser', undefined, {}, []],
  ['the desktop on a worker', 'server', { runnerId: 'buildbox', running: true }, ['Buildbox']],
  ['the desktop on a computer that is no machine', 'server', {}, []],
  ['Personal', 'personal', {}, ['Workstation']],
] as const) {
  studio(`in ${where}, This computer marks ${labelled[0] ?? 'no machine'}`, async ({ page, studio: peer }, info) => {
    // A phone hides the label in the table.
    studio.skip(info.project.name === 'phone');
    if (site) await page.addInitScript(({ site, computer, address }) => {
      // The window of a desktop calls its own address, which reaches the test server.
      const send = window.fetch.bind(window);
      window.fetch = (input, init) => {
        const url = new URL(input instanceof Request ? input.url : String(input), location.href);
        return url.pathname.startsWith('/lgtm.v1.') ? send(address + url.pathname + url.search, init) : send(input, init);
      };
      Object.assign(window, { studioDesktop: { site, listen: () => () => {}, command: async (action: string) => action === 'computer' ? computer : {} } });
    }, { site, computer, address: peer.address });
    await openStudio(page, peer, '/machines');
    await expect(tableRow(page, 'Workstation')).toContainText('Master');
    await expect(tableRow(page, 'Buildbox')).toContainText('Worker');
    for (const name of ['Workstation', 'Buildbox', 'Laptop']) {
      await expect(tableRow(page, name).getByText('This computer', exact)).toHaveCount(labelled.some((one) => one === name) ? 1 : 0);
    }
    for (const [type, label] of [['new-project', 'Run on'], ['add-repository', 'Machine']] as const) {
      expect((await offered(page, type, label)).filter((name) => /this computer/i.test(name)).map((name) => name.split(' ')[0])).toEqual(labelled);
    }
    await page.evaluate(() => window.lgtm.act.openDialog({ type: 'create-repository' }));
    await expect(page.getByRole('dialog').getByRole('combobox', { name: /^Machine/ })).toHaveValue(labelled[0] === 'Buildbox' ? 'buildbox' : 'studio');
  });
}
