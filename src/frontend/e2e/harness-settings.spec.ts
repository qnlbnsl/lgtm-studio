import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentFilesService, LevelMode, type SaveDocumentRequest } from '@lgtm/api/agent_files';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { HarnessSettingsService, InteractiveSupport, RunMode, type ModelTableSchema, type SaveModelRowRequest } from '@lgtm/api/harness_settings';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInService } from '@lgtm/api/signins';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

type Table = MessageInitShape<typeof ModelTableSchema>;
const claude = { harness: 'claude', version: '2.4.1', path: '/fixture/bin/claude' };
const desk = { id: 'desk', name: 'Studio', state: ClientState.ONLINE, harnessesScanned: true, harnesses: [claude] };
const offline = { id: 'offline', name: 'Offline machine', state: ClientState.OFFLINE, harnessesScanned: true };
const folder = { id: 'folder', clientId: desk.id, resolvedPath: '/fixture/work' };
const repo = { id: 'repo', name: 'Repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'project', name: 'Project', goal: 'Build the workspace.', clientId: desk.id, repositoryId: repo.id, folderId: folder.id, leadAgentId: 'lead' };
const leadAgent = { id: project.leadAgentId, name: 'Lead', projectId: project.id, clientId: desk.id, role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, harness: 'claude' };
const base = { harness: 'codex', role: 'builder', complexity: 'medium' };
const active = { ...base, choices: [{ modelId: 'codex-model', effortId: 'high' }] };
const proposal = { ...base, proposed: true, proposedBy: 'lead', choices: [{ modelId: 'proposed-model', effortId: '' }] };
const merged = 'check_for_update_on_startup = false\n';
const interactiveRefusal = 'Interactive is not available for this harness.';
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const machines = controlledWatch<{ change: { case: 'all'; value: { clients: (typeof desk | typeof offline)[] } } }>();
  const tables = controlledWatch<{ change: { case: 'all'; value: { tables: Table[] } } | { case: 'saved'; value: Table } }>();
  const documents: SaveDocumentRequest[] = [];
  const resets: SaveModelRowRequest[] = [];
  const installs: string[] = [];
  const scans: string[] = [];
  const approvals: string[] = [];
  const reads: string[] = [];
  const keys: (string | null)[] = [];
  let codexSupport = InteractiveSupport.AVAILABLE;
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: 1, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, HarnessSettingsService.typeName, AgentFilesService.typeName, SignInService.typeName],
      }));
      router.rpc(ClientService.method.watchClients, (_, { signal }) => machines.read(signal));
      router.rpc(ClientService.method.scanClientHarnesses, ({ id }) => { scans.push(id); return {}; });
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
          id: desk.id + '-' + harness, clientId: desk.id, harness,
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
          leadHarness: 'codex', leadModelId: 'codex-model', leadEffortId: 'high',
          harnesses: [{ harness: 'codex', modelId: 'codex-model', effortId: 'high', runMode: RunMode.ACP, interactiveSupport: codexSupport }],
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
      router.rpc(HarnessSettingsService.method.watchModels, (_, { signal }) => tables.read(signal));
      router.rpc(HarnessSettingsService.method.saveModelRow, (body, { requestHeader }) => {
        keys.push(requestHeader.get('Lgtm-Request-Key'));
        resets.push(body);
        tables.attempts.at(-1)?.send({ change: { case: 'saved', value: { revision: 11n, effective: [active], overrides: [] } } });
        return {};
      });
      router.rpc(HarnessSettingsService.method.approveModelRow, (body, { requestHeader }) => {
        keys.push(requestHeader.get('Lgtm-Request-Key'));
        approvals.push([body.projectId, body.harness, body.role, body.complexity].join('/'));
        const approved = { ...proposal, proposed: false };
        tables.attempts.at(-1)?.send({ change: { case: 'saved', value: { revision: 10n, effective: [approved], overrides: [approved] } } });
        return {};
      });
      router.rpc(HarnessSettingsService.method.installHarness, (body, { requestHeader }) => {
        keys.push(requestHeader.get('Lgtm-Request-Key'));
        installs.push([body.clientId, body.harness].join('/'));
        machines.attempts.at(-1)?.send({ change: { case: 'all', value: { clients: [
          { ...desk, harnesses: [claude, { harness: body.harness, version: '0.172.0', path: '/fixture/bin/codex' }] }, offline,
        ] } } });
        return {};
      });
      router.rpc(HarnessSettingsService.method.readOwnSettings, (body) => {
        reads.push([body.clientId, body.harness].join('/'));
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
  return { server, machines, tables, documents, resets, installs, scans, approvals, reads, keys, withdrawCodexSupport };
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

harnessTest('Harness settings preserve the defaults when an Interactive save uses stale support', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/harnesses');
  await expect.poll(() => rig.machines.attempts.length).toBeGreaterThan(0);
  rig.machines.attempts[0]!.send({ change: { case: 'all', value: { clients: [desk, offline] } } });
  await expect(page.getByRole('heading', { name: 'Defaults for new project leads' })).toBeVisible();
  await expect(page.getByText('/fixture/bin/claude', { exact: true })).toBeVisible();
  const codex = page.getByRole('region', { name: 'Codex', exact: true });
  const mode = codex.getByLabel('Run mode');
  await expect(mode.locator('option', { hasText: 'Interactive' })).toBeEnabled();
  await expect(mode).toHaveValue(String(RunMode.ACP));
  rig.withdrawCodexSupport();
  await mode.selectOption({ label: 'Interactive' });
  await expect(codex.getByRole('alert')).toHaveText(interactiveRefusal);
  await expect(mode).toHaveValue(String(RunMode.ACP));
  await page.evaluate(() => window.lgtm.act.openDialog({ type: 'new-project', machine: 'desk' }));
  const lead = page.getByRole('group', { name: 'Project lead' });
  await expect(lead.getByRole('button', { name: 'Codex (Harness)', exact: true })).toContainText('Codex');
  await expect(lead.getByRole('button', { name: 'Codex model (Model)', exact: true })).toContainText('Codex model');
  await expect(lead.getByRole('button', { name: 'High (Effort)', exact: true })).toContainText('High');
  expect(rig.keys).toEqual([expect.stringMatching(/./)]);
});

harnessTest('Installation from Add account previews the filtered import and saves the global revision', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/harnesses');
  await expect.poll(() => rig.machines.attempts.length).toBeGreaterThan(0);
  rig.machines.attempts[0]!.send({ change: { case: 'all', value: { clients: [desk, offline] } } });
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

harnessTest('A proposed project assignment is shown alongside the active model, then can be approved and reset', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/p/' + project.id + '/settings/agents');
  await expect.poll(() => rig.machines.attempts.length).toBeGreaterThan(0);
  rig.machines.attempts[0]!.send({ change: { case: 'all', value: { clients: [desk] } } });
  await expect(page.getByRole('heading', { name: 'Models of each kind of work' })).toBeVisible();
  await expect.poll(() => rig.tables.attempts.length).toBeGreaterThan(0);
  rig.tables.attempts.at(-1)!.send({ change: { case: 'all', value: { tables: [{ revision: 9n, effective: [active], overrides: [proposal] }] } } });
  const cell = page.getByRole('cell').filter({ hasText: 'Proposed by the project lead' });
  await expect(cell).toContainText('Codex model');
  await expect(cell).toContainText('proposed-model');
  await cell.getByRole('button', { name: 'Approve assignment' }).click();
  const approved = page.getByRole('cell').filter({ hasText: 'Approved by you' });
  await expect(approved).toContainText('proposed-model');
  await approved.getByRole('button', { name: 'Reset' }).click();
  await expect(approved).toHaveCount(0);
  expect(rig.approvals).toEqual(['project/codex/builder/medium']);
  expect(rig.resets).toMatchObject([{ projectId: 'project', baseRevision: 10n, row: { ...base, choices: [] } }]);
  expect(rig.keys.every(Boolean)).toBe(true);
});

harnessTest('Both rescan controls report the changes from the machine feed', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/harnesses');
  await expect.poll(() => rig.machines.attempts.length).toBe(1);
  const feed = rig.machines.attempts[0]!;
  feed.send({ change: { case: 'all', value: { clients: [desk, offline] } } });
  await expect(page.getByText(claude.version, { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Scan harnesses again', exact: true }).click();
  await expect.poll(() => rig.scans).toEqual([desk.id]);
  await expect(page.getByText('Scan requested for Studio.', { exact: true })).toBeVisible();

  const upgraded = { ...claude, version: '2.5.0', path: '/fixture/tools/claude' };
  const codex = { harness: 'codex', version: '0.172.0', path: '/fixture/bin/codex' };
  feed.send({ change: { case: 'all', value: { clients: [{ ...desk, harnesses: [upgraded, codex] }, offline] } } });
  await expect(page.getByText('Studio: Claude Code 2.4.1 → 2.5.0. Claude Code installation location changed. Added Codex 0.172.0.', { exact: true })).toBeVisible();

  await page.evaluate(() => { location.hash = '/machines'; });
  await page.getByRole('button', { name: 'Actions for Studio', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Scan harnesses again', exact: true }).click();
  await expect.poll(() => rig.scans).toEqual([desk.id, desk.id]);
  feed.send({ change: { case: 'all', value: { clients: [{ ...desk, harnesses: [codex] }, offline] } } });
  await expect(page.getByText('Studio: Removed Claude Code.', { exact: true })).toBeVisible();
});
