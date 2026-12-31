import { LocalModelFailure } from '@lgtm/api/model_defaults';
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentService, type HarnessChoiceSchema } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { HarnessInstallState, HarnessSettingsService } from '@lgtm/api/harness_settings';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  SignInAttemptState, SignInKind, SignInMachineState, SignInMethod, SignInService,
  type AddSignInRequest, type ReplaceSignInSecretRequest, type StartMachineSignInRequest,
} from '@lgtm/api/signins';
import { UsageService } from '@lgtm/api/usage';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const harnesses = ['opencode', 'cursor', 'antigravity', 'codex', 'claude'];
const names = ['Claude Code', 'Codex', 'Antigravity CLI', 'Cursor', 'OpenCode'];
const desk = { id: 'desk', name: 'Desk', os: 'Linux', arch: 'amd64', state: RunnerState.ONLINE, harnessesScanned: true,
  harnesses: harnesses.map((harness) => ({ harness, version: 'fixture' })) };
const laptop = { ...desk, id: 'laptop', name: 'Laptop', harnesses: desk.harnesses.filter(({ harness }) => harness !== 'antigravity') };
const office = { ...desk, id: 'office', name: 'Office', harnesses: [{ harness: 'antigravity', version: '1.5.23' }] };
const efforts = ['Low', 'Medium', 'High', 'Extra high'].map((label, i) => ({ id: ['low', 'medium', 'high', 'xhigh'][i], label }));
const methods = [
  { harness: 'antigravity', kinds: [SignInKind.SUBSCRIPTION, SignInKind.KEY, SignInKind.PLATFORM],
    platforms: [{ platform: 'vertex', variables: ['GOOGLE_CLOUD_PROJECT', 'GOOGLE_CLOUD_LOCATION'], credentialsFile: true }] },
  { harness: 'cursor', kinds: [SignInKind.SUBSCRIPTION, SignInKind.KEY] },
];
const choices: MessageInitShape<typeof HarnessChoiceSchema>[] = harnesses.map((harness) => ({
  id: `${desk.id}-${harness}`, runnerId: desk.id, harness,
  signInId: harness === 'antigravity' ? 'antigravity-work' : undefined,
  result: { case: 'description', value: { signedIn: true, models: harness === 'antigravity'
    ? [{ id: 'gemini-4-hydrogen', label: 'Gemini 4 Hydrogen', efforts }]
    : [{ id: `${harness}-model`, label: `${harness} model` }] } },
}));

choices.push({ id: 'laptop-opencode', runnerId: laptop.id, harness: 'opencode',
  result: { case: 'description', value: { signedIn: false, localModelFailure: LocalModelFailure.PUBLIC_ADDRESS } } });

function untilAborted(signal: AbortSignal): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) done();
    else signal.addEventListener('abort', () => done(), { once: true });
  });
}

async function peer(pageOrigin: string) {
  const calls = { add: [] as AddSignInRequest[], replace: [] as ReplaceSignInSecretRequest[], start: [] as StartMachineSignInRequest[], input: [] as string[], check: [] as string[], install: [] as string[][] };
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName, HarnessSettingsService.typeName, UsageService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [desk, laptop, office] } } };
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
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.watchSignInMethods, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { harnesses: methods } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
      const onDesk = { runnerId: desk.id, state: SignInMachineState.WORKS };
      yield { change: { case: 'all', value: { signIns: [
        { id: 'antigravity-work', harness: 'antigravity', name: 'Google work', enabled: true, kind: SignInKind.SUBSCRIPTION,
          machines: [{ ...onDesk, preferred: true }, { runnerId: office.id, state: SignInMachineState.NO_SESSION }] },
        { id: 'antigravity-platform', harness: 'antigravity', name: 'Platform work', enabled: true, kind: SignInKind.PLATFORM,
          platform: 'vertex', machines: [onDesk] },
        { id: 'cursor-work', harness: 'cursor', name: 'Cursor work', enabled: true, kind: SignInKind.KEY, machines: [onDesk] },
      ] } } };
      await untilAborted(signal);
    });
    router.rpc(UsageService.method.watchAccountUsage, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { accounts: [
        { id: 'google-usage', accountId: 'google-usage', harness: 'antigravity', signInId: 'antigravity-work',
          signedIn: true, ordinaryUsageAllowed: false },
      ] } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.addSignIn, (body) => {
      calls.add.push(body);
      return { signIn: { id: 'added', harness: body.harness, name: body.name } };
    });
    router.rpc(SignInService.method.replaceSignInSecret, (body) => { calls.replace.push(body); return {}; });
    router.rpc(SignInService.method.startMachineSignIn, (body) => {
      calls.start.push(body);
      return body.method === SignInMethod.TERMINAL && body.signInId === 'added' && calls.add.at(-1)?.harness === 'antigravity'
        ? { attempt: { id: 'google-terminal', runnerId: body.runnerId, state: SignInAttemptState.WAITING_FOR_OWNER } }
        : {};
    });
    router.rpc(SignInService.method.followSignInOutput, async function* (_, { signal }) {
      yield { offset: 0n, data: new TextEncoder().encode('https://sign-in.example.test/authorize\r\n'), authorizationUrl: 'https://sign-in.example.test/authorize' };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.sendSignInInput, (body) => {
      calls.input.push(new TextDecoder().decode(body.data));
      return {};
    });
    router.rpc(SignInService.method.cancelMachineSignIn, () => ({}));
    router.rpc(SignInService.method.checkSignIn, (body) => { calls.check.push(body.signInId); return {}; });
    router.rpc(HarnessSettingsService.method.installHarness, (body) => {
      if (body.harness === 'opencode') expect(body.localModelKey === 'fixture-value').toBeTruthy();
      expect(body.update).toBe(body.harness === 'opencode' && body.runnerId !== office.id);
      calls.install.push([body.runnerId, body.harness, ...(body.localModelUrl ? [body.localModelUrl] : [])]);
      return { installId: 'install-antigravity' };
    });
    router.rpc(HarnessSettingsService.method.followHarnessInstall, async function* () {
      yield { state: HarnessInstallState.INSTALLED };
    });
  } });
  return { ...server, calls };
}

const harnessTest = test.extend<{ rig: Awaited<ReturnType<typeof peer>> }>({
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
harnessTest.use({ ignoreHTTPSErrors: true });

async function addAccount(page: Page, harness: string, name: string) {
  const button = page.getByRole('region', { name: harness, ...exact }).getByRole('button', { name: 'Add account', ...exact });
  await expect(button).toBeVisible({ timeout: 20_000 });
  await button.click();
  const dialog = page.getByRole('dialog', { name: `Add account · ${harness}`, ...exact });
  await dialog.getByRole('textbox', { name: 'Name', ...exact }).fill(name);
  return dialog;
}

async function replace(page: Page, name: string, action: string) {
  await page.getByRole('button', { name: `Actions for ${name}`, ...exact }).click();
  await page.getByRole('menuitem', { name: action, ...exact }).click();
  return page.getByRole('dialog', { name: `${action} · ${name}`, ...exact });
}

harnessTest('the harnesses appear in order on the page and in New project', async ({ page, rig }) => {
  await expect(page.locator('.svc-harness h2')).toHaveText(names, { timeout: 20_000 });
  await page.evaluate((machine) => {
    (window as unknown as { lgtm: { act: { openDialog(d: object): void } } }).lgtm.act.openDialog({ type: 'new-project', machine });
  }, desk.id);
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await dialog.getByRole('button', { name: /\(Harness\)$/ }).click();
  // Claude Code's machine login is visible on Settings, but cannot launch a lead.
  await expect(page.getByRole('menuitemradio')).toHaveText(names.slice(1));
  await page.getByRole('menuitemradio', { name: 'OpenCode', ...exact }).click();
  await expect(dialog.getByRole('button', { name: /\(Account\)$/ })).toHaveCount(0);
  await dialog.getByRole('button', { name: /\(Model\)$/ }).click();
  await expect(page.getByRole('menuitemradio')).toHaveText(['Harness default', 'opencode model']);
  await page.getByRole('menuitemradio', { name: 'opencode model', ...exact }).click();
  await dialog.getByRole('button', { name: /\(Harness\)$/ }).click();
  await page.getByRole('menuitemradio', { name: 'Antigravity CLI', ...exact }).click();
  await dialog.getByRole('button', { name: /\(Model\)$/ }).click();
  await expect(page.getByRole('menuitemradio', { name: 'Gemini 4 Hydrogen', ...exact })).toBeVisible();
  await page.getByRole('menuitemradio', { name: 'Gemini 4 Hydrogen', ...exact }).click();
  await dialog.getByRole('button', { name: /\(Effort\)$/ }).click();
  await expect(page.getByRole('menuitemradio').filter({ hasText: /^(Low|Medium|High|Extra high)$/ })).toHaveText(efforts.map(({ label }) => label));
  await page.keyboard.press('Escape');
  await dialog.getByRole('button', { name: /\(Account\)$/ }).click();
  await page.getByRole('menuitemradio', { name: 'Platform work', ...exact }).click();
  await expect(dialog.getByRole('button', { name: /\(Model\)$/ })).toBeDisabled();
  await expect(dialog.getByRole('button', { name: /\(Effort\)$/ })).toBeDisabled();
  await dialog.getByRole('button', { name: /\(Account\)$/ }).click();
  await page.getByRole('menuitemradio', { name: 'Google work', ...exact }).click();
  await dialog.getByRole('button', { name: /\(Model\)$/ }).click();
  await expect(page.getByRole('menuitemradio', { name: 'Gemini 4 Hydrogen', ...exact })).toBeVisible();
  await page.keyboard.press('Escape');
  await dialog.getByRole('button', { name: 'Close', ...exact }).click();
});

harnessTest('machine details and search find the selected harness on narrow screens', async ({ page, rig }) => {
  await expect(page.locator('.svc-harness h2')).toHaveText(names);
  await page.evaluate(() => { location.hash = '#/machines'; });
  await page.getByRole('button', { name: 'Show details for Laptop', ...exact }).click();
  const rows = page.locator('.svc-detail h3:text-is("Harnesses") + ul').getByRole('listitem');
  await expect(rows.locator('b')).toHaveText(names);
  await expect(rows.filter({ hasText: 'Antigravity CLI' })).toContainText('Not installed');

  await page.keyboard.press('ControlOrMeta+k');
  const switcher = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  const search = switcher.getByRole('textbox');
  await search.fill('harnesses');
  const results = switcher.getByRole('option').getByText(/^(Claude Code|Codex|Antigravity CLI|Cursor|OpenCode)$/);
  await expect(results).toHaveText(names);
  await search.fill('cursor');
  await expect(switcher.getByRole('option', { name: /^Cursor\b/ })).toBeVisible();
  await search.press('Enter');
  await expect(switcher).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Cursor', ...exact })).toBeInViewport();
});

harnessTest('OpenCode configures a local model server without a sign-in', async ({ page, rig }) => {
  const card = page.getByRole('region', { name: 'OpenCode', ...exact });
  await expect(card.getByText('Models available', exact)).toBeVisible();
  await expect(card.getByText('The server name resolves to a non-private address.', exact)).toBeVisible();
  await expect(card.getByRole('button', { name: 'Add account', ...exact })).toHaveCount(0);
  await card.getByRole('button', { name: 'Install on Office', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Install OpenCode', ...exact });
  const url = rig.origin + '/v1';
  await dialog.getByLabel('Server key', { exact: false }).fill('fixture-value');
  await dialog.getByLabel('Local model base URL', { exact: false }).fill(url);
  await dialog.getByRole('button', { name: 'Configure and test', ...exact }).click();
  await expect.poll(() => rig.calls.install).toEqual([[office.id, 'opencode', url]]);
  await expect(dialog.getByRole('button', { name: 'Done', ...exact })).toBeVisible();
  expect(rig.calls.start).toHaveLength(0);
});

harnessTest('OpenCode configuration still selects one installed machine and tests its address', async ({ page, rig }) => {
  const card = page.getByRole('region', { name: 'OpenCode', ...exact });
  await card.getByRole('button', { name: 'Configure and test' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('button', { name: 'Desk' })).toBeVisible();
  await expect(dialog.getByText('Office')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Laptop' }).click();
  const url = rig.origin + '/v1';
  await dialog.getByLabel('Server key').fill('fixture-value');
  await dialog.getByLabel('Local model base URL').fill(url);
  await dialog.getByRole('button', { name: 'Configure and test' }).click();
  await expect(dialog.getByRole('button', { name: 'Done' })).toBeVisible();
  expect(rig.calls.install).toEqual([[laptop.id, 'opencode', url]]);
});

harnessTest('Antigravity installs the pinned release on the chosen machine', async ({ page, rig }) => {
  const card = page.getByRole('region', { name: 'Antigravity CLI', ...exact });
  await card.getByRole('button', { name: 'Install on Laptop', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Install Antigravity CLI', ...exact });
  await expect(dialog.getByText('1.5.23', exact)).toBeVisible();
  await dialog.getByRole('button', { name: 'Install', ...exact }).click();
  await expect(dialog.getByRole('status')).toHaveText('Installed on Laptop');
  expect(rig.calls.install).toEqual([['laptop', 'antigravity']]);
});

harnessTest('Google sign-in and import belong to the chosen machine', async ({ page, rig }) => {
  const account = page.getByRole('group', { name: 'Google work', ...exact });
  await expect(account.getByText('Desk · Works', exact)).toBeVisible();
  await expect(account.getByText('Office · No session', exact)).toBeVisible();
  await expect(account.getByText('Limit reached', exact)).toBeVisible();
  await expect(account.getByText('Not reported', exact)).toHaveCount(2);
  await page.getByRole('button', { name: 'Actions for Google work', ...exact }).click();
  await page.getByRole('menuitem', { name: 'Sign in on Office', ...exact }).click();
  const existing = page.getByRole('dialog', { name: 'Sign in · Google work', ...exact });
  await existing.getByRole('button', { name: 'Check again', ...exact }).click();
  await existing.getByRole('button', { name: 'Use my existing sign-in', ...exact }).click();
  await expect.poll(() => rig.calls.check).toEqual(['antigravity-work']);
  await expect.poll(() => rig.calls.start[0]).toMatchObject({ signInId: 'antigravity-work', runnerId: office.id, method: SignInMethod.EXISTING_FOLDER });
  await existing.getByRole('button', { name: 'Done', ...exact }).click();

  const dialog = await addAccount(page, 'Antigravity CLI', 'Google account');
  await expect(dialog.getByLabel('Kind', exact).getByRole('option')).toHaveText(['Google sign-in', 'Gemini API key', 'Cloud platform']);
  await dialog.getByLabel('Machine', exact).selectOption(office.id);
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
  await expect(dialog.getByRole('link', { name: 'Open the sign-in page of Google', ...exact })).toHaveAttribute('href', 'https://sign-in.example.test/authorize');
  await expect(dialog.locator('.xterm')).toHaveCount(0);
  await dialog.getByLabel('Authorization code', exact).fill('fixture-google-code');
  await dialog.getByRole('button', { name: 'Finish sign-in', ...exact }).click();
  await expect.poll(() => rig.calls.input).toEqual(['fixture-google-code\r']);
  expect(rig.calls.add).toMatchObject([{ harness: 'antigravity', name: 'Google account', secret: { case: undefined } }]);
  expect(rig.calls.start[1]).toMatchObject({ signInId: 'added', runnerId: office.id, method: SignInMethod.TERMINAL });
  expect(rig.calls.replace).toEqual([]);
});

harnessTest('Antigravity still imports an existing sign-in when adding an account', async ({ page, rig }) => {
  const dialog = await addAccount(page, 'Antigravity CLI', 'Imported Google account');
  await dialog.getByLabel('Machine', exact).selectOption(office.id);
  await dialog.getByRole('button', { name: 'Use my existing sign-in', ...exact }).click();
  await expect.poll(() => rig.calls.start[0]).toMatchObject({
    signInId: 'added', runnerId: office.id, method: SignInMethod.EXISTING_FOLDER,
  });
  expect(rig.calls.start[0]!.loginFolder).toBeUndefined();
  expect(rig.calls.add).toMatchObject([{ harness: 'antigravity', name: 'Imported Google account' }]);
});

harnessTest('Cursor adds and replaces a masked key', async ({ page, rig }) => {
  const dialog = await addAccount(page, 'Cursor', 'Cursor key account');
  await expect(dialog.getByRole('button', {name: 'Sign in here', ...exact})).toBeVisible();
  await dialog.getByLabel('Kind', exact).selectOption({ label: 'Key' });
  const input = dialog.getByLabel('Cursor key', exact);
  await expect(input).toHaveAttribute('type', 'password');
  const add = dialog.getByRole('button', { name: 'Add account', ...exact });
  await input.fill('invalid key');
  await expect(add).toBeDisabled();
  await input.fill('fixture-key');
  await add.click();
  await expect(dialog).toHaveCount(0);
  expect(rig.calls.add).toMatchObject([{ harness: 'cursor', name: 'Cursor key account', secret: { case: 'apiKey', value: 'fixture-key' } }]);

  const replacement = await replace(page, 'Cursor work', 'Replace key');
  const field = replacement.getByLabel('Cursor key', exact);
  await expect(field).toHaveValue('');
  await expect(field).toHaveAttribute('type', 'password');
  await field.fill('replacement-key');
  await replacement.getByRole('button', { name: 'Replace key', ...exact }).click();
  await expect(replacement).toHaveCount(0);
  expect(rig.calls.replace).toMatchObject([{ signInId: 'cursor-work', secret: { case: 'apiKey', value: 'replacement-key' } }]);
  expect(rig.calls.start).toEqual([]);
});

harnessTest('Antigravity uses the reported fields for its key and cloud platform', async ({ page, rig }) => {
  const key = await addAccount(page, 'Antigravity CLI', 'Key account');
  await key.getByLabel('Kind', exact).selectOption({ label: 'Gemini API key' });
  const input = key.getByLabel('Gemini API key', exact);
  await expect(input).toHaveAttribute('type', 'password');
  await input.fill('fixture-google-key');
  await key.getByRole('button', { name: 'Add account', ...exact }).click();
  await expect(key).toHaveCount(0);
  expect(rig.calls.add[0]).toMatchObject({ harness: 'antigravity', secret: { case: 'apiKey', value: 'fixture-google-key' } });
  await expect(page.locator('body')).not.toContainText('fixture-google-key');

  const dialog = await addAccount(page, 'Antigravity CLI', 'Cloud account');
  await dialog.getByLabel('Kind', exact).selectOption({ label: 'Cloud platform' });
  await expect(dialog.getByLabel('Cloud platform', exact).getByRole('option')).toHaveText(['Gemini Enterprise Agent Platform']);
  await expect(dialog.getByLabel('GOOGLE_API_KEY', exact)).toHaveCount(0);
  await dialog.getByLabel('GOOGLE_CLOUD_PROJECT', exact).fill('fixture-project');
  await dialog.getByLabel('GOOGLE_CLOUD_LOCATION', exact).fill('global');
  await dialog.getByLabel('Credentials file', exact).setInputFiles({
    name: 'credentials.json', mimeType: 'application/json', buffer: Buffer.from('{"fixture":true}'),
  });
  await dialog.getByRole('button', { name: 'Add account', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  expect(rig.calls.add[1]).toMatchObject({ harness: 'antigravity', secret: { case: 'platform', value: {
    platform: 'vertex', variables: [
      { name: 'GOOGLE_CLOUD_PROJECT', value: 'fixture-project' },
      { name: 'GOOGLE_CLOUD_LOCATION', value: 'global' },
    ],
    credentialsFile: new TextEncoder().encode('{"fixture":true}'),
  } } });

  const replacement = await replace(page, 'Platform work', 'Replace credentials');
  await expect(replacement.getByText('Gemini Enterprise Agent Platform', exact)).toBeVisible();
  await expect(replacement.getByLabel('GOOGLE_CLOUD_LOCATION', exact)).toHaveValue('');
  await replacement.getByLabel('GOOGLE_CLOUD_PROJECT', exact).fill('replacement-project');
  await replacement.getByLabel('GOOGLE_CLOUD_LOCATION', exact).fill('global');
  await replacement.getByLabel('Credentials file', exact).setInputFiles({
    name: 'credentials.json', mimeType: 'application/json', buffer: Buffer.from('{"fixture":"replacement"}'),
  });
  await replacement.getByRole('button', { name: 'Replace credentials', ...exact }).click();
  await expect(replacement).toHaveCount(0);
  expect(rig.calls.replace).toMatchObject([{ signInId: 'antigravity-platform', secret: { case: 'platform', value: {
    platform: 'vertex', variables: [
      { name: 'GOOGLE_CLOUD_PROJECT', value: 'replacement-project' },
      { name: 'GOOGLE_CLOUD_LOCATION', value: 'global' },
    ],
    credentialsFile: new TextEncoder().encode('{"fixture":"replacement"}'),
  } } }]);
});
