// Stage 2, part 6, item s2-signin-web-codex: the device sign-in of Codex on the website. "Add account" and "Sign in on"
// a machine start the device sign-in on the chosen machine, the dialog shows the vendor's address as a link and the
// one-time code, and the owner can cancel a waiting attempt. The server is scripted and offers the SignInService.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentService } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  SignInAttemptState, SignInMachineState, SignInMethod, SignInService,
  type AddSignInRequest, type CancelMachineSignInRequest, type SignInAttemptSchema, type SignInSchema,
  type StartMachineSignInRequest, type WatchSignInsResponseSchema,
} from '@lgtm/api/signins';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

type SignInInit = MessageInitShape<typeof SignInSchema>;
type AttemptInit = MessageInitShape<typeof SignInAttemptSchema>;
const exact = { exact: true };
const NOW = Date.parse('2026-12-02T09:00:00Z');
const MIN = 60_000;
const ts = (ms: number) => timestampFromMs(ms);

const harnesses = [{ harness: 'claude', version: '2.4.1' }, { harness: 'codex', version: '0.172.0' }];
const desk = { id: 'desk', name: 'Desk machine', state: ClientState.ONLINE, agentLimit: 4, harnessesScanned: true, harnesses };
const laptop = { id: 'laptop', name: 'Laptop machine', state: ClientState.ONLINE, agentLimit: 4, harnessesScanned: true, harnesses };

const WORK = '55555555-5555-4555-8555-555555555555';
const ADDED = '66666666-6666-4666-8666-666666666666';
const FIRST_ATTEMPT = '77777777-7777-4777-8777-777777777777';
const SECOND_ATTEMPT = '88888888-8888-4888-8888-888888888888';
const ADDRESS = 'https://auth.openai.example/codex/device';
const CODE = 'QTRX-7H2M';

const work: SignInInit = {
  id: WORK, harness: 'codex', name: 'Work', enabled: true, position: 0, addedAt: ts(NOW - 60 * MIN),
  machines: [
    { clientId: desk.id, state: SignInMachineState.WORKS, account: 'owner@example.com', checkedAt: ts(NOW - 2 * MIN) },
    { clientId: laptop.id, state: SignInMachineState.NO_SESSION },
  ],
};

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

interface Recorded<T> { body: T; key: string | null }
async function peer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const signIns = controlledWatch<MessageInitShape<typeof WatchSignInsResponseSchema>>();
  const output = controlledWatch<{ offset: bigint; data: Uint8Array }>();
  const calls = {
    add: [] as Recorded<AddSignInRequest>[], start: [] as Recorded<StartMachineSignInRequest>[],
    cancel: [] as Recorded<CancelMachineSignInRequest>[],
  };
  const attemptIds = [FIRST_ATTEMPT, SECOND_ATTEMPT];
  const key = (header: Headers) => header.get('Lgtm-Request-Key');
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName],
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
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [] } } };
        await untilAborted(signal);
      });
      agents.register(router);
      router.rpc(SignInService.method.watchSignIns, (_, { signal }) => signIns.read(signal));
      router.rpc(SignInService.method.addSignIn, (body, context) => {
        calls.add.push({ body, key: key(context.requestHeader) });
        return { signIn: { id: ADDED, harness: body.harness, name: body.name, enabled: true, position: 1 } };
      });
      router.rpc(SignInService.method.startMachineSignIn, (body, context) => {
        calls.start.push({ body, key: key(context.requestHeader) });
        const id = attemptIds[calls.start.length - 1] ?? SECOND_ATTEMPT;
        return { attempt: { id, clientId: body.clientId, state: SignInAttemptState.STARTING, expiresAt: ts(NOW + 15 * MIN) } };
      });
      router.rpc(SignInService.method.cancelMachineSignIn, (body, context) => {
        calls.cancel.push({ body, key: key(context.requestHeader) });
        return {};
      });
      router.rpc(SignInService.method.followSignInOutput, (_, { signal }) => output.read(signal));
    },
  });
  return { origin: server.origin, close: server.stop, agents, signIns, output, calls };
}

type Rig = Awaited<ReturnType<typeof peer>> & { websiteOrigin: string };
const codexTest = test.extend<{ rig: Rig }>({
  rig: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await page.clock.setFixedTime(NOW);
        await use({ ...server, websiteOrigin: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});
codexTest.use({ ignoreHTTPSErrors: true });

async function enter(page: Page, rig: Rig) {
  await page.goto(`${rig.websiteOrigin}/#/harnesses`);
  // The website is built and started for each test, which takes longer than the default poll on a loaded machine.
  await expect.poll(() => rig.agents.attempts.length, { timeout: 20_000 }).toBe(1);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [] } } });
  await expect.poll(() => rig.signIns.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.signIns.attempts.at(-1)!.send({ change: { case: 'all', value: { signIns: [work] } } });
}
const save = (rig: Rig, value: SignInInit) => rig.signIns.attempts.at(-1)!.send({ change: { case: 'saved', value } });

for (const advanced of [false, true]) {
  codexTest(`Codex still imports ${advanced ? 'an advanced' : 'the existing'} login folder`, async ({ page, rig }) => {
    await enter(page, rig);
    await codexCard(page).getByRole('button', { name: 'Add account', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'Add account · Codex', ...exact });
    await dialog.getByRole('textbox', { name: 'Name', ...exact }).fill('Imported account');
    await dialog.getByRole('combobox', { name: 'Machine', ...exact }).selectOption(laptop.id);
    if (advanced) {
      await dialog.getByText('Advanced login folder', exact).click();
      await dialog.getByRole('textbox', { name: 'Absolute login folder', ...exact }).fill('/fixture/codex-login');
    } else {
      await dialog.getByRole('radio', { name: 'Use my existing sign-in', ...exact }).check();
    }
    await dialog.getByRole('button', { name: 'Add account', ...exact }).click();
    const start = await recorded(rig.calls.start, 0, 'Codex folder import');
    expect(start.body).toMatchObject({ clientId: laptop.id, method: SignInMethod.EXISTING_FOLDER });
    expect(start.body.loginFolder).toBe(advanced ? '/fixture/codex-login' : undefined);
  });
}
async function recorded<T>(list: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => list.length, { message: label }).toBeGreaterThan(index);
  return list[index]!;
}
const codexCard = (page: Page) => page.getByRole('region', { name: 'Codex', ...exact });
const row = (page: Page, name: string) => codexCard(page).getByRole('group', { name, ...exact });
const waiting = (id: string, clientId: string): AttemptInit => ({
  id, clientId, state: SignInAttemptState.WAITING_FOR_OWNER, verificationUrl: ADDRESS, userCode: CODE, expiresAt: ts(NOW + 15 * MIN),
});

codexTest('"Add account" for Codex starts the device sign-in on the chosen machine and shows the address and the code', async ({ page, rig }) => {
  await enter(page, rig);
  await expect(row(page, 'Work')).toContainText('Laptop machine · No session');

  await codexCard(page).getByRole('button', { name: 'Add account', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Add account · Codex', ...exact });
  await dialog.getByRole('textbox', { name: 'Name', ...exact }).fill('Home');
  await dialog.getByRole('combobox', { name: 'Machine', ...exact }).selectOption(laptop.id);
  await dialog.getByRole('radio', { name: 'A separate sign-in', ...exact }).check();
  // A Codex sign-in holds a session for each machine, so the dialog asks for no token.
  await expect(dialog.getByLabel('Token', exact)).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();

  const add = await recorded(rig.calls.add, 0, 'AddSignIn reached the server.');
  expect(add.body).toMatchObject({ harness: 'codex', name: 'Home' });
  expect(add.body.secret.case, 'A Codex subscription carries no secret.').toBeUndefined();
  const start = await recorded(rig.calls.start, 0, 'StartMachineSignIn reached the server.');
  expect(start.body).toMatchObject({ signInId: ADDED, clientId: laptop.id, method: SignInMethod.DEVICE_CODE });
  expect(start.body.loginFolder, 'The device sign-in names no login folder.').toBeUndefined();
  expect(start.key, 'The change carries a request key.').toBeTruthy();
  // The device sign-in has no terminal: no output is followed and no terminal is shown.
  await expect(dialog.getByRole('region', { name: 'Sign-in terminal', ...exact })).toHaveCount(0);
  expect(rig.output.attempts.length).toBe(0);
  await expect(dialog).toBeVisible();

  const home: SignInInit = { id: ADDED, harness: 'codex', name: 'Home', enabled: true, position: 1,
    machines: [{ clientId: desk.id, state: SignInMachineState.NO_SESSION }, { clientId: laptop.id, state: SignInMachineState.NO_SESSION }] };
  save(rig, { ...home, attempt: waiting(FIRST_ATTEMPT, laptop.id) });
  await expect(dialog.getByRole('status')).toHaveText('Waiting for approval');
  const link = dialog.getByRole('link', { name: ADDRESS, ...exact });
  await expect(link).toHaveAttribute('href', ADDRESS);
  await expect(link).toHaveAttribute('target', '_blank');
  await expect(dialog.getByText(CODE, exact)).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Cancel sign-in', ...exact })).toBeVisible();

  save(rig, { ...home, machines: [home.machines![0]!, { clientId: laptop.id, state: SignInMachineState.WORKS }],
    attempt: { ...waiting(FIRST_ATTEMPT, laptop.id), state: SignInAttemptState.SIGNED_IN } });
  await expect(dialog.getByRole('status')).toHaveText('Signed in');
  await expect(dialog.getByRole('button', { name: 'Cancel sign-in', ...exact })).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Done', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  await expect(row(page, 'Home')).toContainText('Laptop machine · Works');
  expect(rig.calls.cancel.length, 'A finished sign-in is not cancelled.').toBe(0);
});

codexTest('"Sign in on" a machine runs the device sign-in there, and the owner cancels a waiting attempt', async ({ page, rig }) => {
  await enter(page, rig);
  const workRow = row(page, 'Work');
  await workRow.getByRole('button', { name: 'Actions for Work', ...exact }).click();
  // A Codex sign-in has no token to replace.
  await expect(page.getByRole('menuitem', { name: 'Replace token', ...exact })).toHaveCount(0);
  await page.getByRole('menuitem', { name: 'Sign in on Laptop machine', ...exact }).click();

  const dialog = page.getByRole('dialog', { name: 'Sign in · Work', ...exact });
  await expect(dialog.getByRole('combobox', { name: 'Machine', ...exact })).toHaveValue(laptop.id);
  await expect(dialog.getByLabel('Token', exact)).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
  const start = await recorded(rig.calls.start, 0, 'StartMachineSignIn reached the server.');
  expect(start.body).toMatchObject({ signInId: WORK, clientId: laptop.id, method: SignInMethod.DEVICE_CODE });
  await expect(dialog.getByRole('button', { name: 'Sign in here', ...exact }), 'A second attempt waits for the first.').toBeDisabled();

  save(rig, { ...work, attempt: waiting(FIRST_ATTEMPT, laptop.id) });
  await expect(dialog.getByRole('link', { name: ADDRESS, ...exact })).toHaveAttribute('href', ADDRESS);
  await expect(dialog.getByText(CODE, exact)).toBeVisible();

  // Closing the dialog leaves the attempt waiting, because the owner may approve the code in another tab.
  await dialog.getByRole('button', { name: 'Done', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  expect(rig.calls.cancel.length, 'Closing the dialog cancels nothing.').toBe(0);

  // The dialog opened again finds the waiting attempt and can cancel it.
  await workRow.getByRole('button', { name: 'Actions for Work', ...exact }).click();
  await page.getByRole('menuitem', { name: 'Sign in on Laptop machine', ...exact }).click();
  await expect(dialog.getByText(CODE, exact)).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Sign in here', ...exact })).toBeDisabled();
  await dialog.getByRole('button', { name: 'Cancel sign-in', ...exact }).click();
  const cancel = await recorded(rig.calls.cancel, 0, 'CancelMachineSignIn reached the server.');
  expect(cancel.body).toMatchObject({ attemptId: FIRST_ATTEMPT });
  expect(cancel.key, 'The change carries a request key.').toBeTruthy();

  save(rig, { ...work, attempt: { ...waiting(FIRST_ATTEMPT, laptop.id), state: SignInAttemptState.CANCELLED } });
  await expect(dialog.getByRole('status')).toHaveText('Cancelled');
  await expect(dialog.getByRole('button', { name: 'Cancel sign-in', ...exact })).toHaveCount(0);
  await expect(dialog.getByText(CODE, exact), 'An ended attempt shows no code.').toHaveCount(0);
  await expect(workRow).toContainText('Laptop machine · No session');

  // A new attempt after the cancellation is a new request.
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
  const again = await recorded(rig.calls.start, 1, 'The second StartMachineSignIn reached the server.');
  expect(again.body).toMatchObject({ signInId: WORK, clientId: laptop.id, method: SignInMethod.DEVICE_CODE });
  expect(again.key).not.toBe(start.key);
});
