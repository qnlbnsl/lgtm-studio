import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentService } from '@lgtm/api/agents';
import { RunnerService, RunnerState, type WatchRunnersResponseSchema } from '@lgtm/api/runners';
import { HarnessInstallState, HarnessSettingsService, type FollowHarnessInstallResponseSchema } from '@lgtm/api/harness_settings';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInMachineState, SignInService, type WatchSignInsResponseSchema } from '@lgtm/api/signins';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

const machine = { id: 'desk', name: 'Studio', state: RunnerState.ONLINE, harnessesScanned: true };
const installId = 'b902011c-9f05-4163-bec7-587077064af3';
const exact = { exact: true };

const installTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> & { website: string } }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const rig = await peer(web.origin);
      try {
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), rig.server.origin);
        await use({ ...rig, website: web.origin });
      } finally {
        await rig.server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
installTest.use({ ignoreHTTPSErrors: true });

async function peer(pageOrigin: string) {
  const inventory = controlledWatch<MessageInitShape<typeof WatchRunnersResponseSchema>>();
  const install = controlledWatch<MessageInitShape<typeof FollowHarnessInstallResponseSchema>>();
  const signIns = controlledWatch<MessageInitShape<typeof WatchSignInsResponseSchema>>();
  const watched: string[] = [];
  const updates: boolean[] = [];
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, HarnessSettingsService.typeName, SignInService.typeName],
    }));
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAborted(signal);
    });
    router.rpc(RunnerService.method.watchRunners, (_, { signal }) => inventory.read(signal));
    router.rpc(SignInService.method.watchSignIns, (_, { signal }) => signIns.read(signal));
    router.rpc(HarnessSettingsService.method.installHarness, ({ runnerId, harness, update }) => {
      updates.push(update);
      expect([runnerId, harness]).toEqual([machine.id, 'codex']);
      return { installId };
    });
    router.rpc(HarnessSettingsService.method.followHarnessInstall, (body, { signal }) => {
      watched.push(body.installId);
      return install.read(signal);
    });
  } });
  return { server, inventory, install, signIns, watched, updates };
}

function untilAborted(signal: AbortSignal): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) done();
    else signal.addEventListener('abort', () => done(), { once: true });
  });
}

async function start(page: Page, rig: Awaited<ReturnType<typeof peer>> & { website: string }) {
  await page.goto(rig.website + '/#/harnesses');
  await expect.poll(() => rig.inventory.attempts.length).toBeGreaterThan(0);
  rig.inventory.attempts.at(-1)!.send({ change: { case: 'all', value: { runners: [machine] } } });
  await page.getByRole('region', { name: 'Codex', ...exact }).getByRole('button', { name: 'Install on Studio', ...exact }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('group', { name: 'Codex', ...exact }).getByText('0.172.0', exact)).toBeVisible();
  await dialog.getByRole('button', { name: 'Install', ...exact }).click();
  await expect.poll(() => rig.watched).toEqual([installId]);
  return dialog;
}

installTest('a machine without the harness reports that it is not installed and offers no sign-in check', async ({ page, rig }) => {
  await page.goto(rig.website + '/#/harnesses');
  await expect.poll(() => rig.inventory.attempts.length).toBeGreaterThan(0);
  rig.inventory.attempts.at(-1)!.send({ change: { case: 'all', value: { runners: [
    { ...machine, harnesses: [{ harness: 'codex' }] },
  ] } } });
  await expect.poll(() => rig.signIns.attempts.length).toBeGreaterThan(0);
  rig.signIns.attempts.at(-1)!.send({ change: { case: 'all', value: { signIns: [{
    id: 'fixture-sign-in', name: 'Work account', harness: 'codex', enabled: true,
    machines: [{ runnerId: machine.id, state: SignInMachineState.REFUSED }],
  }] } } });

  const codex = page.getByRole('region', { name: 'Codex', ...exact });
  const studio = codex.getByRole('group', { name: machine.name, ...exact });
  await expect(studio.getByText('Not checked', exact)).toBeVisible();
  await expect(studio.getByText('Codex is not installed on this machine.', exact)).toBeVisible();
  await expect(studio.getByRole('button', { name: 'Install on Studio', ...exact })).toBeVisible();
  const account = codex.getByRole('group', { name: 'Work account', ...exact });
  await expect(account.getByText('Not checked', exact)).toBeVisible();
  await expect(account.getByText('Codex is not installed on this machine.', exact)).toBeVisible();
  await account.getByRole('button', { name: 'Actions for Work account', ...exact }).click();
  await expect(page.getByRole('menuitem', { name: 'Check sign-in again', ...exact })).toHaveCount(0);
  await expect(page.getByRole('menuitem', { name: 'Sign in on Studio', ...exact })).toHaveCount(0);
  await page.keyboard.press('Escape');

  await page.evaluate(() => { location.hash = '#/machines'; });
  await page.getByRole('button', { name: 'Show details for Studio', ...exact }).click();
  const codexDetail = page.locator('.svc-lines li').filter({ has: page.getByText('Codex', exact) });
  await expect(codexDetail.getByText('Not checked · Not installed', exact)).toBeVisible();
});

installTest('Update harness verifies the installed bundle and waits for a new receipt', async ({ page, rig }) => {
  await page.goto(rig.website + '/#/harnesses');
  await expect.poll(() => rig.inventory.attempts.length).toBeGreaterThan(0);
  rig.inventory.attempts.at(-1)!.send({ change: { case: 'all', value: { runners: [
    { ...machine, harnesses: [{ harness: 'codex', version: '0.170.0', path: '/usr/bin/codex' }] },
  ] } } });
  const card = page.getByRole('region', { name: 'Codex', ...exact });
  await card.getByRole('button', { name: 'Update harness', ...exact }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('Studio');
  await expect(dialog).toContainText('0.172.0');
  await expect(dialog).toContainText('0.170.0');
  expect(rig.updates).toEqual([]);
  await dialog.getByRole('button', { name: 'Update harness', ...exact }).click();
  await expect.poll(() => rig.watched).toEqual([installId]);
  expect(rig.updates).toEqual([true]);
  await expect(dialog.getByRole('button', { name: 'Done', ...exact })).toHaveCount(0);
  rig.install.attempts[0]!.send({ state: HarnessInstallState.INSTALLED });
  await expect(dialog.getByRole('button', { name: 'Done', ...exact })).toBeVisible();
  await expect(dialog.getByRole('button', { name: /Import/ })).toHaveCount(0);
});

installTest('Install on shows growing output and keeps it at the final import step', async ({ page, rig }) => {
  const dialog = await start(page, rig);
  const feed = rig.install.attempts[0]!;
  const output = dialog.getByText('Downloading the archive.', exact);
  feed.send({ state: HarnessInstallState.RUNNING, output: new TextEncoder().encode('Downloading the archive.\n') });
  await expect(output).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Skip', ...exact })).toHaveCount(0);
  feed.send('end');
  await expect.poll(() => rig.watched).toEqual([installId, installId]);
  rig.inventory.attempts.at(-1)!.send({ change: { case: 'all', value: { runners: [
    { ...machine, harnesses: [{ harness: 'codex', version: '0.172.0' }] },
  ] } } });
  rig.install.attempts[1]!.send({
    state: HarnessInstallState.INSTALLED, output: new TextEncoder().encode('Downloading the archive.\nInstalled.\n'),
  });
  await expect(dialog.getByRole('button', { name: 'Skip', ...exact })).toBeVisible();
  await expect(dialog.getByText('Downloading the archive. Installed.', exact)).toBeVisible();
});

installTest('a failed installation keeps the output and offers another attempt', async ({ page, rig }) => {
  const dialog = await start(page, rig);
  rig.install.attempts[0]!.send({
    state: HarnessInstallState.FAILED, output: new TextEncoder().encode('The archive check failed.\n'),
  });
  await expect(dialog.getByRole('alert')).toHaveText('The installation errored.');
  await expect(dialog.getByText('The archive check failed.', exact)).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Install', ...exact })).toBeEnabled();
});
