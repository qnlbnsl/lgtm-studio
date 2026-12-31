import { WEB_CONTRACT } from '@lgtm/api/revision';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentFilesService, LevelMode, type SaveDocumentRequest } from '@lgtm/api/agent_files';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { HarnessSettingsService, InteractiveSupport, RunMode } from '@lgtm/api/harness_settings';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInService } from '@lgtm/api/signins';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

const claude = { harness: 'claude', version: '2.4.1', path: '/fixture/bin/claude' };
const desk = { id: 'desk', name: 'Studio', state: RunnerState.ONLINE, harnessesScanned: true, harnesses: [claude] };
const offline = { id: 'offline', name: 'Offline machine', state: RunnerState.OFFLINE, harnessesScanned: true };
const folder = { id: 'folder', runnerId: desk.id, resolvedPath: '/fixture/work' };
const repo = { id: 'repo', name: 'Repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'project', name: 'Project', goal: 'Build the workspace.', runnerId: desk.id, repositoryId: repo.id, folderId: folder.id, leadAgentId: 'lead' };
const leadAgent = { id: project.leadAgentId, name: 'Lead', projectId: project.id, runnerId: desk.id, role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, harness: 'claude' };
const merged = 'check_for_update_on_startup = false\n';
const interactiveRefusal = 'Interactive is not available for this harness.';
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const machines = controlledWatch<{ change: { case: 'all'; value: { runners: (typeof desk | typeof offline)[] } } }>();
  const documents: SaveDocumentRequest[] = [];
  const installs: string[] = [];
  const updates: string[] = [];
  const scans: string[] = [];
  const reads: string[] = [];
  const keys: (string | null)[] = [];
  let codexSupport = InteractiveSupport.AVAILABLE;
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, HarnessSettingsService.typeName, AgentFilesService.typeName, SignInService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, (_, { signal }) => machines.read(signal));
      router.rpc(RunnerService.method.scanRunnerHarnesses, ({ id }) => { scans.push(id); return {}; });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repo] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [leadAgent] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: ['claude', 'codex'].map((harness) => ({
          id: desk.id + '-' + harness, runnerId: desk.id, harness,
          interactiveSupport: harness === 'codex' ? codexSupport : InteractiveSupport.HARNESS_UNPROVEN,
          result: { case: 'description' as const, value: {
            signedIn: true, models: [{ id: harness + '-model', label: harness === 'codex' ? 'Codex model' : 'Claude model', efforts: [{ id: 'high', label: 'High' }] }],
          } },
        })) } } };
        await untilAborted(signal);
      });
      router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [] } } };
        await untilAborted(signal);
      });
      router.rpc(HarnessSettingsService.method.watchHarnessSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { settings: [{
          harnesses: [{ harness: 'codex', runMode: RunMode.ACP, interactiveSupport: codexSupport }],
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(HarnessSettingsService.method.setHarnessSettings, (body, { requestHeader }) => {
        keys.push(requestHeader.get('Lgtm-Request-Key'));
        if (codexSupport === InteractiveSupport.HARNESS_UNPROVEN &&
            body.settings?.harnesses.some((entry) => entry.harness === 'codex' && entry.runMode === RunMode.INTERACTIVE)) {
          throw new ConnectError(interactiveRefusal, Code.FailedPrecondition);
        }
        return { settings: body.settings };
      });
      router.rpc(HarnessSettingsService.method.updateHarness, ({ harness }, { requestHeader }) => {
        keys.push(requestHeader.get('Lgtm-Request-Key'));
        updates.push(harness);
        throw new ConnectError('No connected machine has this harness.', Code.FailedPrecondition);
      });
      router.rpc(HarnessSettingsService.method.installHarness, (body, { requestHeader }) => {
        keys.push(requestHeader.get('Lgtm-Request-Key'));
        installs.push([body.runnerId, body.harness].join('/'));
        machines.attempts.at(-1)?.send({ change: { case: 'all', value: { runners: [
          { ...desk, harnesses: [claude, { harness: body.harness, version: '0.172.0', path: '/fixture/bin/codex' }] }, offline,
        ] } } });
        return {};
      });
      router.rpc(HarnessSettingsService.method.readOwnSettings, (body) => {
        reads.push([body.runnerId, body.harness].join('/'));
        return { found: true, merged, leftOut: ['model', 'mcp_servers.fixture.env.TOKEN'], source: 'config.toml', baseRevision: 7n };
      });
      router.rpc(AgentFilesService.method.saveDocument, (body, { requestHeader }) => {
        keys.push(requestHeader.get('Lgtm-Request-Key'));
        documents.push(body);
        return {};
      });
    },
  });
  // Let the server learn of the change before its watches deliver it to the page.
  const withdrawCodexSupport = () => { codexSupport = InteractiveSupport.HARNESS_UNPROVEN; };
  return { server, machines, documents, installs, updates, scans, reads, keys, withdrawCodexSupport };
}

const harnessTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> & { origin: string } }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const rig = await peer(web.origin);
      try {
        await page.route('**/*', (route) => [web.origin, rig.server.origin].includes(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), rig.server.origin);
        await use({ ...rig, origin: web.origin });
      } finally {
        await rig.server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
harnessTest.use({ ignoreHTTPSErrors: true });

harnessTest('Harness settings keep the run mode when an Interactive save uses stale support', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/harnesses');
  await expect.poll(() => rig.machines.attempts.length).toBeGreaterThan(0);
  rig.machines.attempts[0]!.send({ change: { case: 'all', value: { runners: [desk, offline] } } });
  await expect(page.getByLabel(/Default (model|effort)/)).toHaveCount(0);
  await expect(page.getByText('/fixture/bin/claude', { exact: true })).toBeVisible();
  const codex = page.getByRole('region', { name: 'Codex', exact: true });
  const mode = codex.getByLabel('Run mode');
  await expect(mode.locator('option', { hasText: 'Interactive' })).toBeEnabled();
  await expect(mode).toHaveValue(String(RunMode.ACP));
  rig.withdrawCodexSupport();
  await mode.selectOption({ label: 'Interactive' });
  await expect(codex.getByRole('alert')).toHaveText(interactiveRefusal);
  await expect(mode).toHaveValue(String(RunMode.ACP));
  expect(rig.keys).toEqual([expect.stringMatching(/./)]);
});

harnessTest('Installation from Add account previews the filtered import and saves the global revision', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/harnesses');
  await expect.poll(() => rig.machines.attempts.length).toBeGreaterThan(0);
  rig.machines.attempts[0]!.send({ change: { case: 'all', value: { runners: [desk, offline] } } });
  const codex = page.getByRole('region', { name: 'Codex', exact: true });
  await expect(codex.getByRole('button', { name: 'Install on Studio' })).toBeVisible();
  await expect(codex.getByRole('button', { name: 'Install on Offline machine' })).toHaveCount(0);
  await codex.getByRole('button', { name: 'Add account', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Install on Studio' }).click();
  await expect(dialog.getByRole('group', { name: 'Codex', exact: true }).getByText('0.172.0', { exact: true })).toBeVisible();
  await dialog.getByRole('button', { name: 'Install', exact: true }).click();
  await dialog.getByRole('button', { name: 'Import settings from Studio' }).click();
  await expect(dialog.getByText('mcp_servers.fixture.env.TOKEN', { exact: true })).toBeVisible();
  await expect(dialog.getByText(merged.trim(), { exact: true })).toBeVisible();
  expect(rig.documents).toHaveLength(0);
  await dialog.getByRole('button', { name: 'Import', exact: true }).click();
  await expect(dialog.getByLabel('Name', { exact: true })).toBeVisible();
  expect(rig.installs).toEqual(['desk/codex']);
  expect(rig.reads).toEqual(['desk/codex']);
  expect(rig.documents).toMatchObject([{ harness: 'codex', baseRevision: 7n, text: merged, mode: LevelMode.UNSPECIFIED }]);
  expect(rig.documents[0]?.projectId).toBeUndefined();
  expect(rig.keys.every(Boolean)).toBe(true);
});

harnessTest('Project settings have no alternate editor when Models is unavailable', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/p/' + project.id + '/settings/agents');
  await expect.poll(() => rig.machines.attempts.length).toBeGreaterThan(0);
  rig.machines.attempts[0]!.send({ change: { case: 'all', value: { runners: [desk, offline] } } });
  await expect(page.getByRole('heading', { name: 'Permissions' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Models of each kind of work' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Approve assignment' })).toHaveCount(0);
});

harnessTest('Both rescan controls report the changes from the machine feed', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/harnesses');
  await expect.poll(() => rig.machines.attempts.length).toBe(1);
  const feed = rig.machines.attempts[0]!;
  feed.send({ change: { case: 'all', value: { runners: [desk, offline] } } });
  await expect(page.getByText(claude.version, { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Scan harnesses again', exact: true }).click();
  await expect.poll(() => rig.scans).toEqual([desk.id]);
  await expect(page.getByText('Scan requested for Studio.', { exact: true })).toBeVisible();

  const upgraded = { ...claude, version: '2.5.0', path: '/fixture/tools/claude' };
  const codex = { harness: 'codex', version: '0.172.0', path: '/fixture/bin/codex' };
  feed.send({ change: { case: 'all', value: { runners: [{ ...desk, harnesses: [upgraded, codex] }, offline] } } });
  await expect(page.getByText('Studio: Claude Code 2.4.1 → 2.5.0. Claude Code installation location changed. Added Codex 0.172.0.', { exact: true })).toBeVisible();

  await page.evaluate(() => { location.hash = '/machines'; });
  await page.getByRole('button', { name: 'Actions for Studio', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Scan harnesses again', exact: true }).click();
  await expect.poll(() => rig.scans).toEqual([desk.id, desk.id]);
  feed.send({ change: { case: 'all', value: { runners: [{ ...desk, harnesses: [codex] }, offline] } } });
  await expect(page.getByText('Studio: Removed Claude Code.', { exact: true })).toBeVisible();
});

harnessTest('Update shows the server refusal without starting an installation', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/harnesses');
  await expect.poll(() => rig.machines.attempts.length).toBeGreaterThan(0);
  rig.machines.attempts[0]!.send({ change: { case: 'all', value: { runners: [desk, offline] } } });
  await page.getByRole('region', { name: 'Claude Code', exact: true }).getByRole('button', { name: 'Update harness' }).click();
  const dialog = page.getByRole('dialog', { name: 'Update Claude Code' });
  await expect(dialog.getByRole('alert')).toHaveText('No connected machine has this harness.');
  expect(rig.updates).toEqual(['claude']);
  expect(rig.keys).toEqual([expect.stringMatching(/./)]);
  expect(rig.installs).toHaveLength(0);
  await dialog.locator('.dialog-head').getByRole('button', { name: 'Close' }).click();
  await expect(dialog).toHaveCount(0);
});
