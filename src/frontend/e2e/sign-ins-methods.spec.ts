import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentService } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  SignInKind, SignInMachineState, SignInService,
  type AddSignInRequest, type HarnessSignInMethods, type ReplaceSignInSecretRequest,
} from '@lgtm/api/signins';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = {
  id: 'desk', name: 'Desk', state: RunnerState.ONLINE, harnessesScanned: true,
  harnesses: [{ harness: 'claude', version: 'fixture' }, { harness: 'codex', version: 'fixture' }],
};
const methods: Pick<HarnessSignInMethods, 'harness' | 'kinds' | 'platforms'>[] = [
  { harness: 'claude', kinds: [SignInKind.SUBSCRIPTION, SignInKind.KEY, SignInKind.PLATFORM], platforms: [
    { $typeName: 'lgtm.v1.PlatformFields', platform: 'bedrock', variables: ['AWS_REGION'], secretVariables: [], credentialsFile: false },
    { $typeName: 'lgtm.v1.PlatformFields', platform: 'vertex', variables: ['ANTHROPIC_VERTEX_PROJECT_ID', 'GCLOUD_TOKEN'], secretVariables: ['GCLOUD_TOKEN'], credentialsFile: true },
    { $typeName: 'lgtm.v1.PlatformFields', platform: 'foundry', variables: ['ANTHROPIC_FOUNDRY_RESOURCE'], secretVariables: [], credentialsFile: false },
  ] },
  { harness: 'codex', kinds: [SignInKind.SUBSCRIPTION, SignInKind.KEY], platforms: [] },
];

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const calls = {
    add: [] as { body: AddSignInRequest; key: string | null }[],
    replace: [] as { body: ReplaceSignInSecretRequest; key: string | null }[],
    start: [] as string[],
  };
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [] } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.watchSignInMethods, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { harnesses: methods } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { signIns: [
        { id: 'codex-key', harness: 'codex', name: 'Codex work', kind: SignInKind.KEY, enabled: true,
          machines: [{ runnerId: machine.id, state: SignInMachineState.SIGNED_OUT }] },
        { id: 'claude-cloud', harness: 'claude', name: 'Claude work', kind: SignInKind.PLATFORM, platform: 'vertex', enabled: true,
          machines: [{ runnerId: machine.id, state: SignInMachineState.WORKS }] },
      ] } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.addSignIn, (body, { requestHeader }) => {
      calls.add.push({ body, key: requestHeader.get('Lgtm-Request-Key') });
      return { signIn: { id: 'added', harness: body.harness, name: body.name } };
    });
    router.rpc(SignInService.method.replaceSignInSecret, (body, { requestHeader }) => {
      calls.replace.push({ body, key: requestHeader.get('Lgtm-Request-Key') });
      return {};
    });
    router.rpc(SignInService.method.startMachineSignIn, (body) => {
      calls.start.push(body.signInId);
      return {};
    });
  } });
  return { ...server, calls };
}

const methodTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await page.goto(`${web.origin}/#/harnesses`);
        await use(server);
      } finally {
        await server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
methodTest.use({ ignoreHTTPSErrors: true });

async function addAccount(page: Page, harness: string, name: string) {
  const add = page.getByRole('region', { name: harness, ...exact }).getByRole('button', { name: 'Add account', ...exact });
  await expect(add).toBeVisible({ timeout: 20_000 });
  await add.click();
  const dialog = page.getByRole('dialog', { name: `Add account · ${harness}`, ...exact });
  await dialog.getByRole('textbox', { name: 'Name', ...exact }).fill(name);
  return dialog;
}

methodTest('Codex adds a key and signs a signed-out key account back in without a device sign-in', async ({ page, rig }) => {
  const dialog = await addAccount(page, 'Codex', 'Another key');
  const kind = dialog.getByLabel('Kind', exact);
  await expect(kind.getByRole('option')).toHaveText(['Subscription', 'Key']);
  await kind.selectOption({ label: 'Key' });
  const input = dialog.getByLabel('Key', exact);
  await expect(input).toHaveAttribute('type', 'password');
  await expect(dialog.getByLabel('Machine', exact)).toHaveCount(0);
  await expect(dialog.getByText('Login folder', exact)).toHaveCount(0);
  const add = dialog.getByRole('button', { name: 'Add account', ...exact });
  await input.fill('spaces are invalid');
  await expect(add).toBeDisabled();
  await input.fill('fixture-key');
  await add.click();
  await expect(dialog).toHaveCount(0);
  expect(rig.calls.add[0]).toMatchObject({ body: { harness: 'codex', name: 'Another key', secret: { case: 'apiKey', value: 'fixture-key' } }, key: expect.any(String) });

  const row = page.getByRole('group', { name: 'Codex work', ...exact });
  await expect(row.getByText('Key', exact)).toBeVisible();
  await row.getByRole('button', { name: 'Sign in', ...exact }).click();
  const replace = page.getByRole('dialog', { name: 'Replace key · Codex work', ...exact });
  await expect(replace.getByLabel('Key', exact)).toHaveValue('');
  await replace.getByLabel('Key', exact).fill('fixture-new-key');
  await replace.getByRole('button', { name: 'Replace key', ...exact }).click();
  await expect(replace).toHaveCount(0);
  expect(rig.calls.replace[0]).toMatchObject({ body: { signInId: 'codex-key', secret: { case: 'apiKey', value: 'fixture-new-key' } }, key: expect.any(String) });
  expect(rig.calls.start).toEqual([]);
});

methodTest('Claude Code offers the reported platform fields and replaces credentials on the same platform', async ({ page, rig }) => {
  const dialog = await addAccount(page, 'Claude Code', 'Another cloud account');
  const kind = dialog.getByLabel('Kind', exact);
  await expect(kind.getByRole('option')).toHaveText(['Subscription', 'Key', 'Cloud platform']);
  await kind.selectOption({ label: 'Cloud platform' });
  const platform = dialog.getByLabel('Cloud platform', exact);
  await expect(platform.getByRole('option')).toHaveText(['Amazon Bedrock', 'Google Vertex AI', 'Microsoft Foundry']);
  await platform.selectOption({ label: 'Amazon Bedrock' });
  await dialog.getByLabel('AWS_REGION', exact).fill('fixture-region');
  await expect(dialog.getByLabel('Credentials file', exact)).toHaveCount(0);
  await platform.selectOption({ label: 'Google Vertex AI' });
  await expect(dialog.getByLabel('AWS_REGION', exact)).toHaveCount(0);
  await dialog.getByLabel('ANTHROPIC_VERTEX_PROJECT_ID', exact).fill('fixture-project');
  await expect(dialog.getByLabel('GCLOUD_TOKEN', exact)).toHaveAttribute('type', 'password');
  await dialog.getByLabel('GCLOUD_TOKEN', exact).fill('fixture-cloud-token');
  const file = dialog.getByLabel('Credentials file', exact);
  await file.setInputFiles({ name: 'fixture.json', mimeType: 'application/json', buffer: Buffer.alloc(32_769) });
  const add = dialog.getByRole('button', { name: 'Add account', ...exact });
  await expect(add).toBeDisabled();
  const credentials = Buffer.from([0x7b, 0x7d, 0x0a]);
  await file.setInputFiles({ name: 'fixture.json', mimeType: 'application/json', buffer: credentials });
  await add.click();
  await expect(dialog).toHaveCount(0);
  const secret = rig.calls.add[0]?.body.secret;
  expect(secret).toMatchObject({ case: 'platform', value: { platform: 'vertex', variables: [
    { name: 'ANTHROPIC_VERTEX_PROJECT_ID', value: 'fixture-project' }, { name: 'GCLOUD_TOKEN', value: 'fixture-cloud-token' },
  ] } });
  expect(secret?.case === 'platform' && Buffer.from(secret.value.credentialsFile ?? [])).toEqual(credentials);

  const row = page.getByRole('group', { name: 'Claude work', ...exact });
  await expect(row.getByText('Cloud platform · Google Vertex AI', exact)).toBeVisible();
  await row.getByRole('button', { name: 'Actions for Claude work', ...exact }).click();
  await page.getByRole('menuitem', { name: 'Replace credentials', ...exact }).click();
  const replace = page.getByRole('dialog', { name: 'Replace credentials · Claude work', ...exact });
  await expect(replace.getByRole('combobox')).toHaveCount(0);
  await expect(replace.getByText('Google Vertex AI', exact)).toBeVisible();
  await expect(replace.getByLabel('GCLOUD_TOKEN', exact)).toHaveValue('');
  await replace.getByLabel('GCLOUD_TOKEN', exact).fill('fixture-replacement');
  await replace.getByRole('button', { name: 'Replace credentials', ...exact }).click();
  await expect(replace).toHaveCount(0);
  expect(rig.calls.replace[0]).toMatchObject({ body: { signInId: 'claude-cloud', secret: { case: 'platform', value: {
    platform: 'vertex', variables: [{ name: 'GCLOUD_TOKEN', value: 'fixture-replacement' }],
  } } }, key: expect.any(String) });
  expect(rig.calls.start).toEqual([]);
});
