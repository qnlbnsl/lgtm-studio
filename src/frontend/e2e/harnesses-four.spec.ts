import type { MessageInitShape } from '@bufbuild/protobuf';
import { AgentService, type HarnessChoiceSchema } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  SignInKind, SignInMachineState, SignInMethod, SignInService,
  type AddSignInRequest, type ReplaceSignInSecretRequest, type StartMachineSignInRequest,
} from '@lgtm/api/signins';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const harnesses = ['cursor', 'gemini', 'codex', 'claude'];
const names = ['Claude Code', 'Codex', 'Gemini CLI', 'Cursor'];
const desk = { id: 'desk', name: 'Desk', state: ClientState.ONLINE, harnessesScanned: true,
  harnesses: harnesses.map((harness) => ({ harness, version: 'fixture' })) };
const laptop = { ...desk, id: 'laptop', name: 'Laptop', harnesses: desk.harnesses.filter(({ harness }) => harness !== 'gemini') };
const methods = [
  { harness: 'gemini', kinds: [SignInKind.SUBSCRIPTION, SignInKind.KEY, SignInKind.PLATFORM],
    platforms: [{ platform: 'vertex', variables: ['GOOGLE_CLOUD_PROJECT'], credentialsFile: true }] },
  { harness: 'cursor', kinds: [SignInKind.SUBSCRIPTION, SignInKind.KEY] },
];
const choices: MessageInitShape<typeof HarnessChoiceSchema>[] = harnesses.map((harness) => ({
  id: `${desk.id}-${harness}`, clientId: desk.id, harness,
  result: { case: 'description', value: { signedIn: true, models: [{ id: `${harness}-model`, label: `${harness} model` }] } },
}));

function untilAborted(signal: AbortSignal): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) done();
    else signal.addEventListener('abort', () => done(), { once: true });
  });
}

async function peer(pageOrigin: string) {
  const calls = { add: [] as AddSignInRequest[], replace: [] as ReplaceSignInSecretRequest[], start: [] as StartMachineSignInRequest[] };
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: 1, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName],
    }));
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [desk, laptop] } } };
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
      const machines = [{ clientId: desk.id, state: SignInMachineState.WORKS }];
      yield { change: { case: 'all', value: { signIns: [
        { id: 'gemini-work', harness: 'gemini', name: 'Gemini work', enabled: true, kind: SignInKind.SUBSCRIPTION, machines },
        { id: 'cursor-work', harness: 'cursor', name: 'Cursor work', enabled: true, kind: SignInKind.KEY, machines },
      ] } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.addSignIn, (body) => {
      calls.add.push(body);
      return { signIn: { id: 'added', harness: body.harness, name: body.name } };
    });
    router.rpc(SignInService.method.replaceSignInSecret, (body) => { calls.replace.push(body); return {}; });
    router.rpc(SignInService.method.startMachineSignIn, (body) => { calls.start.push(body); return {}; });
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

harnessTest('the harnesses appear in order on the page, in New project, on a machine and in search', async ({ page, rig }) => {
  await expect(page.locator('.svc-harness h2')).toHaveText(names, { timeout: 20_000 });
  await page.evaluate((machine) => {
    (window as unknown as { lgtm: { act: { openDialog(d: object): void } } }).lgtm.act.openDialog({ type: 'new-project', machine });
  }, desk.id);
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await dialog.getByRole('button', { name: 'Harness', ...exact }).click();
  await expect(page.getByRole('menuitemradio')).toHaveText(names);
  await page.getByRole('menuitemradio', { name: 'Gemini CLI', ...exact }).click();
  await expect(dialog.getByRole('button', { name: 'Effort', ...exact })).toBeDisabled();
  await dialog.getByRole('button', { name: 'Model', ...exact }).click();
  await expect(page.getByRole('menuitemradio', { name: 'gemini model', ...exact })).toBeVisible();
  await page.getByRole('menuitemradio', { name: 'gemini model', ...exact }).click();
  await dialog.getByRole('button', { name: 'Cancel', ...exact }).click();

  await page.evaluate(() => { location.hash = '#/machines'; });
  await page.getByRole('button', { name: 'Show details for Laptop', ...exact }).click();
  const rows = page.locator('.svc-detail h3:text-is("Harnesses") + ul').getByRole('listitem');
  await expect(rows.locator('b')).toHaveText(names);
  await expect(rows.filter({ hasText: 'Gemini CLI' })).toContainText('Not installed');

  await page.keyboard.press('ControlOrMeta+k');
  const switcher = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  const search = switcher.getByRole('textbox');
  await search.fill('harnesses');
  const results = switcher.getByRole('option').getByText(/^(Claude Code|Codex|Gemini CLI|Cursor)$/);
  await expect(results).toHaveText(names);
  await search.fill('cursor');
  await expect(switcher.getByRole('option', { name: /^Cursor\b/ })).toBeVisible();
  await search.press('Enter');
  await expect(switcher).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'Cursor', ...exact })).toBeInViewport();
});

harnessTest('Gemini adds and replaces a sign-in document', async ({ page, rig }) => {
  const dialog = await addAccount(page, 'Gemini CLI', 'Gemini document');
  await expect(dialog.getByLabel('Kind', exact).getByRole('option')).toHaveText(['Subscription', 'Key', 'Cloud platform']);
  await expect(dialog.getByText('gemini', exact)).toBeVisible();
  const input = dialog.getByLabel('Sign-in document', exact);
  const add = dialog.getByRole('button', { name: 'Add account', ...exact });
  await input.fill('{"refresh_token":""}');
  await expect(add).toBeDisabled();
  const document = '{\n  "refresh_token": "fixture-refresh"\n}';
  await input.fill(document);
  await add.click();
  await expect(dialog).toHaveCount(0);
  expect(rig.calls.add).toMatchObject([{ harness: 'gemini', name: 'Gemini document', secret: { case: 'geminiDocument', value: document } }]);

  const replacement = await replace(page, 'Gemini work', 'Replace sign-in document');
  const newDocument = '{"refresh_token":"replacement"}';
  await expect(replacement.getByLabel('Sign-in document', exact)).toHaveValue('');
  await replacement.getByLabel('Sign-in document', exact).fill(newDocument);
  await replacement.getByRole('button', { name: 'Replace sign-in document', ...exact }).click();
  await expect(replacement).toHaveCount(0);
  expect(rig.calls.replace).toMatchObject([{ signInId: 'gemini-work', secret: { case: 'geminiDocument', value: newDocument } }]);
  expect(rig.calls.start).toEqual([]);
  await expect(page.locator('body')).not.toContainText('fixture-refresh');
});

harnessTest('Cursor adds and replaces a masked key', async ({ page, rig }) => {
  const dialog = await addAccount(page, 'Cursor', 'Cursor key account');
  await expect(dialog.getByText('agent login', exact)).toBeVisible();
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

harnessTest('Gemini offers the reported key and Vertex AI fields, and both harnesses request terminal sign-in', async ({ page, rig }) => {
  for (const [name, command] of [['Gemini CLI', 'gemini'], ['Cursor', 'agent login']] as const) {
    const dialog = await addAccount(page, name, `${name} terminal`);
    await expect(dialog.getByText(command, exact)).toBeVisible();
    await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
    await expect.poll(() => rig.calls.start.length).toBe(name === 'Gemini CLI' ? 1 : 2);
    await dialog.getByRole('button', { name: 'Done', ...exact }).click();
  }
  expect(rig.calls.start).toMatchObject([
    { clientId: desk.id, method: SignInMethod.TERMINAL }, { clientId: desk.id, method: SignInMethod.TERMINAL },
  ]);
  expect(rig.calls.add.map((call) => [call.harness, call.secret.case])).toEqual([['gemini', undefined], ['cursor', undefined]]);

  const dialog = await addAccount(page, 'Gemini CLI', 'Gemini Vertex');
  const kind = dialog.getByLabel('Kind', exact);
  await kind.selectOption({ label: 'Key' });
  await expect(dialog.getByLabel('Gemini key', exact)).toHaveAttribute('type', 'password');
  await kind.selectOption({ label: 'Cloud platform' });
  await expect(dialog.getByLabel('Cloud platform', exact).getByRole('option')).toHaveText(['Vertex AI']);
  await dialog.getByLabel('GOOGLE_CLOUD_PROJECT', exact).fill('fixture-project');
  await dialog.getByRole('button', { name: 'Add account', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  expect(rig.calls.add[2]).toMatchObject({ harness: 'gemini', name: 'Gemini Vertex', secret: { case: 'platform', value: {
    platform: 'vertex', variables: [{ name: 'GOOGLE_CLOUD_PROJECT', value: 'fixture-project' }],
  } } });
});
