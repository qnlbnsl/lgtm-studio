// Stage 2, part 6, item s2-signin-web: the sign-ins that the server holds, on the Harnesses page, in New project, in
// a refused start's thread and on a machine's details, against a scripted server that offers the SignInService.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { readFileSync } from 'node:fs';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  AgentFailureReason, AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind, ThreadNoteKind,
  type AgentSchema, type HarnessChoiceSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService, type CreateProjectRequest } from '@lgtm/api/projects';
import { SettingsService } from '@lgtm/api/settings';
import { SessionService } from '@lgtm/api/session';
import {
  RegistryCheckFailure, SignInAttemptState, SignInMachineState, SignInMethod, SignInService,
  type AddSignInRequest, type CancelMachineSignInRequest, type SendSignInInputRequest, type SignInSchema, type StartMachineSignInRequest, type WatchSignInsResponseSchema,
} from '@lgtm/api/signins';
import { AccountLimitSignal } from '@lgtm/api/usage';
import { expect, type Locator, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

type SignInInit = MessageInitShape<typeof SignInSchema>;
type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
const exact = { exact: true };
const capture: { output: string; url: string } = JSON.parse(readFileSync(new URL(
  '../../../runner/internal/agents/testdata/signin-terminal/claude-2.1.331.json', import.meta.url,
), 'utf8'));
const address = capture.url + 'x'.repeat(512);
const terminalOutput = new TextEncoder().encode(capture.output.replaceAll(capture.url, address));
const NOW = Date.parse('2026-12-02T09:00:00Z');
const MIN = 60_000;
const ts = (ms: number) => timestampFromMs(ms);

const desk = { id: 'desk', name: 'Desk machine', state: RunnerState.ONLINE, agentLimit: 4, harnessesScanned: true, harnesses: [{ harness: 'claude', version: '2.4.1' }] };
const laptop = { id: 'laptop', name: 'Laptop machine', state: RunnerState.ONLINE, agentLimit: 4, harnessesScanned: true, harnesses: [{ harness: 'claude', version: '2.4.1' }] };
const folder = { id: 'sign-in-folder', runnerId: desk.id, resolvedPath: '/fixture/sign-ins' };
const repository = { id: 'sign-in-repo', name: 'Sign-in repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'sign-in-project', name: 'Sign-in project', goal: 'Show the sign-ins.', leadAgentId: 'sign-in-lead',
  repositoryId: repository.id, folderId: folder.id, runnerId: desk.id,
};
const description = (runnerId: string, studioSignIn: boolean): MessageInitShape<typeof HarnessChoiceSchema> => ({
  id: runnerId + '-claude', runnerId, harness: 'claude',
  signInId: studioSignIn ? MAX : undefined,
  result: { case: 'description', value: { signedIn: true, adapterVersion: '0.31.0', modes: [{ id: 'auto', label: 'Auto' }], defaultModelEfforts: [], models: [{ id: 'opus', label: 'Opus 5.5', efforts: [] }] } },
});

const MAX = '11111111-1111-4111-8111-111111111111';
const TEAM = '22222222-2222-4222-8222-222222222222';
const SPARE = '33333333-3333-4333-8333-333333333333';
const max: SignInInit = {
  id: MAX, harness: 'claude', name: 'Max', enabled: true, position: 0, addedAt: ts(NOW - 60 * MIN),
  machines: [
    { runnerId: desk.id, state: SignInMachineState.WORKS, account: 'owner@example.com', preferred: true, checkedAt: ts(NOW - 2 * MIN) },
    { runnerId: laptop.id, state: SignInMachineState.REFUSED, checkedAt: ts(NOW - 2 * MIN) },
  ],
  limits: [
    { key: 'five_hour', windowMinutes: 300, usedBasisPoints: 3400, observedAt: ts(NOW - MIN), resetsAt: ts(NOW + 90 * MIN), signal: AccountLimitSignal.ALLOWED },
    { key: 'seven_day', windowMinutes: 10080, usedBasisPoints: 6700, observedAt: ts(NOW - MIN), resetsAt: ts(NOW + 3 * 24 * 60 * MIN), signal: AccountLimitSignal.ALLOWED },
  ],
};
const team: SignInInit = {
  id: TEAM, harness: 'claude', name: 'Team', enabled: true, position: 1,
  machines: [{ runnerId: desk.id, state: SignInMachineState.SIGNED_OUT }, { runnerId: laptop.id, state: SignInMachineState.SIGNED_OUT }],
};
const spare: SignInInit = {
  id: SPARE, harness: 'claude', name: 'Spare', enabled: true, position: 2,
  machines: [
    { runnerId: desk.id, state: SignInMachineState.WORKS,
      description: { signedIn: true, models: [{ id: 'spare-model', label: 'Spare model' }] } },
    { runnerId: laptop.id, state: SignInMachineState.NOT_CHECKED },
  ],
};

const lead: Agent = {
  id: project.leadAgentId, name: 'Sign-in lead', role: AgentRole.PROJECT_LEAD, projectId: project.id, runnerId: desk.id,
  harness: 'claude', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, state: AgentState.IDLE, threadRevision: 1n, signInId: MAX,
  startedAt: ts(NOW - 30 * MIN),
};

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

interface Recorded<T> { body: T; key: string | null }
async function peer(pageOrigin: string) {
  const agentWatches = new Set<AbortSignal>();
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const signIns = controlledWatch<MessageInitShape<typeof WatchSignInsResponseSchema>>();
  // A new connection starts with the current snapshot, even if the previous
  // stream disconnected while the test was publishing a change.
  let accounts: SignInInit[] | undefined;
  const snapshot = () => {
    if (accounts) signIns.attempts.at(-1)!.send({ change: { case: 'all', value: { signIns: accounts } } });
  };
  const replace = (list: SignInInit[]) => { accounts = list; snapshot(); };
  const save = (account: SignInInit) => {
    accounts = [...(accounts ?? []).filter(row => row.id !== account.id), account];
    signIns.attempts.at(-1)!.send({ change: { case: 'saved', value: account } });
  };
  const output = controlledWatch<{ offset: bigint; data: Uint8Array; authorizationUrl?: string; authMethods?: string[] }>();
  const replies = {
    agents: [] as Agent[], update: Promise.resolve(), studioSignIn: false, registry: false, setup: false,
    backups: Promise.resolve(),
    checkpoint: { agentId: 'source', backupId: 'checkpoint', disconnectedStartId: 'offline-start', projectName: 'Earlier work', machineName: 'Travel laptop', savedAt: ts(NOW) },
  };
  const calls = {
    add: [] as Recorded<AddSignInRequest>[], update: [] as Recorded<unknown>[], remove: [] as Recorded<unknown>[],
    preferred: [] as Recorded<unknown>[], start: [] as Recorded<StartMachineSignInRequest>[], input: [] as Recorded<SendSignInInputRequest>[],
    cancel: [] as Recorded<CancelMachineSignInRequest>[], project: [] as Recorded<CreateProjectRequest>[], check: [] as Recorded<unknown>[],
  };
  const key = (header: Headers) => header.get('Lgtm-Request-Key');
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName,
          ...(replies.setup ? [SettingsService.typeName] : [])],
      }));
      router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: false } }] } } };
        await untilAborted(signal);
      });
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [desk, laptop] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [description(desk.id, replies.studioSignIn), description(laptop.id, replies.studioSignIn)] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        agentWatches.add(signal);
        try {
          yield { change: { case: 'all', value: { agents: replies.agents } } };
          await untilAborted(signal);
        } finally {
          agentWatches.delete(signal);
        }
      });
      thread.register(router);
      router.rpc(SignInService.method.listRegistryAgents, () => ({agents: replies.registry ? [{id:"example-acp",name:"Example harness",version:"1"}] : []}));
      router.rpc(SignInService.method.watchSignIns, (_, { signal }) => {
        const stream = signIns.read(signal);
        snapshot();
        return stream;
      });
      router.rpc(SignInService.method.addSignIn, (body, context) => {
        calls.add.push({ body, key: key(context.requestHeader) });
        return { signIn: { id: '44444444-4444-4444-8444-444444444444', harness: body.harness, name: body.name, enabled: true, position: 3 } };
      });
      router.rpc(SignInService.method.updateSignIn, async (body, context) => {
        calls.update.push({ body, key: key(context.requestHeader) });
        await replies.update;
        return {};
      });
      router.rpc(SignInService.method.removeSignIn, (body, context) => { calls.remove.push({ body, key: key(context.requestHeader) }); return {}; });
      router.rpc(SignInService.method.checkSignIn, (body, context) => { calls.check.push({ body, key: key(context.requestHeader) }); return {}; });
      router.rpc(SignInService.method.setMachinePreferred, (body, context) => { calls.preferred.push({ body, key: key(context.requestHeader) }); return {}; });
      router.rpc(SignInService.method.startMachineSignIn, (body, context) => {
        calls.start.push({ body, key: key(context.requestHeader) });
        return { attempt: { id: 'attempt-' + calls.start.length, runnerId: body.runnerId, state: SignInAttemptState.STARTING, expiresAt: ts(NOW + 15 * MIN) } };
      });
      router.rpc(SignInService.method.followSignInOutput, (_, { signal }) => output.read(signal));
      router.rpc(SignInService.method.sendSignInInput, (body, context) => {
        calls.input.push({ body, key: key(context.requestHeader) });
        return {};
      });
      router.rpc(SignInService.method.cancelMachineSignIn, (body, context) => {
        calls.cancel.push({ body, key: key(context.requestHeader) });
        return {};
      });
      router.rpc(ProjectService.method.listSessionBackups, async (body) => {
        await replies.backups;
        return { backups: body.repositoryId === repository.id && body.signInId === MAX && body.harness === 'claude' && body.includeDisconnected
          ? [replies.checkpoint] : [] };
      });
      router.rpc(ProjectService.method.createProject, (body, context) => {
        calls.project.push({ body, key: key(context.requestHeader) });
        throw new ConnectError('The fixture keeps no project.', Code.FailedPrecondition);
      });
    },
  });
  return { origin: server.origin, close: server.stop, agentWatches, thread, signIns, replace, save, output, calls, replies };
}

type Rig = Awaited<ReturnType<typeof peer>> & { websiteOrigin: string };
const signInTest = test.extend<{ rig: Rig }>({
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
signInTest.use({ ignoreHTTPSErrors: true });

async function enter(page: Page, rig: Rig, path: string, agents: Agent[] = [lead], list: SignInInit[] | null = [max, team, spare]) {
  rig.replies.agents = agents;
  await page.goto(`${rig.websiteOrigin}/#${path}`);
  await expect.poll(() => rig.agentWatches.size, { timeout: 20_000 }).toBe(1);
  if (list) await answerSignIns(rig, list);
}
async function answerSignIns(rig: Rig, list: SignInInit[]) {
  await expect.poll(() => rig.signIns.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.replace(list);
}
async function recorded<T>(list: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => list.length, { message: label }).toBeGreaterThan(index);
  return list[index]!;
}
const claudeCard = (page: Page) => page.getByRole('region', { name: 'Claude Code', ...exact });
const row = (page: Page, name: string) => claudeCard(page).getByRole('group', { name, ...exact });

signInTest('a new account has a unique name and disabled sign-in buttons explain why', async ({ page, rig }) => {
  await enter(page, rig, '/harnesses', [], [
    { ...max, name: 'Personal' }, { ...team, name: 'Personal 2' },
  ]);
  await claudeCard(page).getByRole('button', { name: 'Add account', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Add account · Claude Code', ...exact });
  const name = dialog.getByRole('textbox', { name: 'Name', ...exact });
  const terminal = dialog.getByRole('button', { name: 'Sign in here', ...exact });
  const add = dialog.getByRole('button', { name: 'Add account', ...exact });
  await expect(name).toHaveValue('Personal 3');
  await expect(terminal).toBeEnabled();
  await expect(add).toHaveCount(0);
  await expect(dialog.getByLabel('Token', exact)).toHaveCount(0);
  await name.fill('');
  await expect(terminal).toBeDisabled();
  await expect(terminal).toHaveAccessibleDescription('Give the account a name.');
  await expect(dialog.getByText('Give the account a name.', exact).first()).toBeVisible();
  await name.fill('Personal');
  await expect(terminal).toHaveAccessibleDescription('This harness already has an account with that name.');
});

signInTest('a machine Claude login needs a Studio sign-in beside the machine row', async ({ page, rig }) => {
  await enter(page, rig, '/harnesses', [], []);
  const card = claudeCard(page);
  await expect(card.locator('.badge').first()).toHaveText('Signed in on 0 machines');
  const machine = card.getByRole('group', { name: desk.name, ...exact });
  await expect(machine).toContainText('Signed in on this machine. Studio needs its own sign-in to run agents.');
  await machine.getByRole('button', { name: 'Log in from the terminal', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Add account · Claude Code', ...exact });
  await expect(dialog.getByLabel('Name', exact)).toHaveValue('Personal');
  await expect(dialog.getByLabel('Machine', exact)).toHaveValue(desk.id);
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
  expect((await recorded(rig.calls.start, 0, 'The machine row leads to terminal sign-in.')).body)
    .toMatchObject({ runnerId: desk.id, method: SignInMethod.TERMINAL });
});

signInTest('a late account list updates the suggested name and preserves an edited name', async ({ page, rig }) => {
  await enter(page, rig, '/harnesses', [], null);
  await claudeCard(page).getByRole('button', { name: 'Add account', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Add account · Claude Code', ...exact });
  const name = dialog.getByLabel('Name', exact);
  const terminal = dialog.getByRole('button', { name: 'Sign in here', ...exact });
  await expect(name).toHaveValue('Personal');
  await expect(terminal).toBeDisabled();
  await expect(terminal).toHaveAccessibleDescription('Loading accounts…');
  // Publish while the first watch is disconnecting. The next watch needs a snapshot.
  await recorded(rig.signIns.attempts, 0, 'The account watch opened.');
  const before = rig.signIns.attempts.length;
  rig.signIns.attempts.at(-1)!.send(Code.Unavailable);
  await answerSignIns(rig, [{ ...max, name: 'Personal' }]);
  await expect(name).toHaveValue('Personal 2');
  expect(rig.signIns.attempts.length).toBeGreaterThan(before);
  await expect(terminal).toBeEnabled();
  await name.fill('My account');
  await answerSignIns(rig, [{ ...max, name: 'Personal' }, { ...team, name: 'Personal 2' }]);
  await expect(page.locator('#sign-in-' + TEAM)).toHaveAttribute('aria-label', 'Personal 2');
  await expect(name).toHaveValue('My account');
});

signInTest('agent setup waits for a verified chat profile without offering a second login', async ({ page, rig }) => {
  rig.replies.setup = true;
  rig.replies.registry = true;
  const saved = { ...max, registryId: 'claude-acp' };
  const machine = { runnerId: desk.id, state: SignInMachineState.WORKS };
  await page.addInitScript(() => sessionStorage.setItem('lgtm:welcome-passed', '1'));
  await enter(page, rig, '/setup', [], [{ ...saved, machines: [{ ...machine, profilePending: true }] }]);
  const agent = page.getByRole('listitem').filter({ hasText: 'Claude Code' });
  await expect(agent).toContainText('Signed in · Preparing chat on this machine');
  await expect(agent.getByRole('button', { name: 'Sign in', ...exact })).toHaveCount(0);
  await answerSignIns(rig, [{ ...saved, machines: [{ ...machine, description: { signedIn: true } }] }]);
  await expect(agent).toContainText('Ready');
});

signInTest('a saved registry session must verify its chat profile and a refused machine can sign in separately', async ({ page, rig }) => {
  rig.replies.studioSignIn = true;
  const saved: SignInInit = { ...max, registryId: 'claude-acp',
    attempt: { id: 'old-login', runnerId: desk.id, state: SignInAttemptState.SIGNED_IN },
    machines: [{ runnerId: desk.id, state: SignInMachineState.WORKS }] };
  await enter(page, rig, '/harnesses', [], [saved]);
  const card = claudeCard(page);
  const account = row(page, 'Max');
  const badge = card.locator('.badge').first();
  const machine = card.getByRole('group', { name: desk.name, ...exact });
  await answerSignIns(rig, [{ ...saved, machines: [
    { runnerId: desk.id, state: SignInMachineState.WORKS, profilePending: true }] }]);
  await expect(account).toContainText('Signed in · Preparing chat on this machine');
  await expect(machine).toContainText('Preparing chat');
  await expect(account.getByRole('button', { name: 'Check sign-in again', ...exact })).toHaveCount(0);
  await expect(account.getByRole('button', { name: 'Sign in', ...exact })).toHaveCount(0);
  await answerSignIns(rig, [saved]);
  await expect(machine).toContainText('Chat profile unverified');
  await expect(badge).toHaveText('Signed in on 0 machines');
  await expect(account).toContainText('Chat profile unverified');
  await expect(account).not.toContainText('Signed in');
  const signIn = account.getByRole('button', { name: 'Sign in', ...exact });
  await expect(signIn).toHaveCount(0);
  await account.getByRole('button', { name: 'Check sign-in again', ...exact }).click();
  expect((await recorded(rig.calls.check, 0, 'Recheck unverified profile')).body).toMatchObject({ signInId: MAX });

  await answerSignIns(rig, [{ ...saved, machines: [
    { runnerId: desk.id, state: SignInMachineState.REFUSED, checkFailure: RegistryCheckFailure.AUTH_STATUS }] }]);
  await expect(account).toContainText('Sign-in check failed');
  await expect(account.getByRole('button', { name: 'Check sign-in again', ...exact })).toBeVisible();
  await expect(signIn).toHaveCount(0);

  const ready = { state: SignInMachineState.WORKS, description: { signedIn: true } };
  await answerSignIns(rig, [{ ...saved, machines: [{ runnerId: laptop.id, ...ready },
    { runnerId: desk.id, state: SignInMachineState.REFUSED, checkFailure: RegistryCheckFailure.AUTH_REQUIRED }] }]);
  await expect(machine).toContainText('Sign-in required');
  await expect(badge).toHaveText('Signed in on 1 machine');
  await expect(account).toContainText(desk.name + ' · Sign-in required');
  await signIn.click();
  const dialog = page.getByRole('dialog');
  const picker = dialog.getByRole('combobox', { name: 'Machine', ...exact });
  await expect(picker).toHaveValue(desk.id);
  await picker.selectOption(laptop.id);
  await expect(dialog.getByRole('button', { name: 'Done', ...exact })).toBeVisible();
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await picker.selectOption(desk.id);
  await expect(dialog.getByRole('alert')).toContainText('Sign in again to use this account on this machine.');
  await answerSignIns(rig, [{ ...saved, machines: [{ runnerId: laptop.id, ...ready },
    { runnerId: desk.id, state: SignInMachineState.WORKS, profilePending: true }] }]);
  await expect(dialog.getByRole('status')).toContainText('Signed in · Preparing chat on this machine');
  await expect(dialog.getByRole('alert')).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Sign in', ...exact })).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Done', ...exact })).toBeVisible();
  await answerSignIns(rig, [{ ...saved, machines: [{ runnerId: laptop.id, ...ready }, { runnerId: desk.id, ...ready }] }]);
  await expect(dialog.getByRole('button', { name: 'Done', ...exact })).toBeVisible();
  await expect(badge).toHaveText('Signed in on 2 machines');
  await expect(account).not.toContainText('Sign-in required');
  await answerSignIns(rig, [{ ...saved, enabled: false, machines: [{ runnerId: desk.id, ...ready }] }]);
  await expect(badge).toHaveText('Signed in on 0 machines');
});

signInTest('an account check failure preserves the safe diagnostic without claiming the user changed accounts', async ({ page, rig }) => {
  const failed: Agent = { ...lead, state: AgentState.FAILED, threadRevision: 2n,
    failure: { beforeStart: true, reason: AgentFailureReason.ACCOUNT_CHANGED } };
  await enter(page, rig, `/p/${project.id}/conversation/${lead.id}`, [failed], null);
  await expect.poll(() => rig.thread.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  const diagnostic = 'The harness could not read the selected account.';
  const goal: Item = { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.USER, content: { case: 'text', value: project.goal } };
  const note: Item = { number: 2n, turn: 1n, threadRevision: 2n, kind: ThreadItemKind.NOTE,
    content: { case: 'note', value: { kind: ThreadNoteKind.AGENT_FAILED, subject: diagnostic } } };
  rig.thread.attempts.at(-1)!.send({ change: { case: 'all', value: { threadRevision: 2n, items: [goal, note] } }, position: { value: 500n } });
  await expect(page.getByText(diagnostic, exact)).toBeVisible();
  await expect(page.getByText(/Studio could not verify the selected account on this machine/).first()).toBeVisible();
});

signInTest('Settings counts enabled Studio sign-ins that work on the machine', async ({ page, rig }) => {
  await enter(page, rig, '/harnesses', [], [max]);
  const card = claudeCard(page);
  await expect(card.locator('.badge').first()).toHaveText('Signed in on 1 machine');
  await expect(card.getByRole('group', { name: desk.name, ...exact }).getByText('Signed in', exact)).toBeVisible();
  await answerSignIns(rig, [{ ...max, enabled: false }]);
  await expect(card.locator('.badge').first()).toHaveText('Signed in on 0 machines');
  await expect(card.getByRole('group', { name: desk.name, ...exact })).toContainText('Studio needs its own sign-in');
});

for (const first of [true, false]) {
  signInTest(`Claude Code ${first ? 'first' : 'additional'} account offers terminal sign-in without a login folder`, async ({ page, rig }) => {
    await enter(page, rig, '/harnesses', [], first ? [] : [max]);
    await claudeCard(page).getByRole('button', { name: 'Add account', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'Add account · Claude Code', ...exact });
    await expect(dialog.locator('.signin-folders')).toHaveCount(0);
    await expect(dialog.getByRole('radio', { name: 'Use my existing sign-in', ...exact })).toHaveCount(0);
    await expect(dialog.getByRole('button', { name: 'Use my existing sign-in', ...exact })).toHaveCount(0);
    await expect(dialog.getByText('Advanced login folder', exact)).toHaveCount(0);
    await expect(dialog.getByLabel('Token', exact)).toHaveCount(0);
    await dialog.getByRole('textbox', { name: 'Name', ...exact }).fill('Terminal account');
    await dialog.getByRole('combobox', { name: 'Machine', ...exact }).selectOption(laptop.id);
    await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
    const start = await recorded(rig.calls.start, 0, 'Claude Code terminal sign-in');
    expect(start.body).toMatchObject({ runnerId: laptop.id, method: SignInMethod.TERMINAL });
    expect(start.body.loginFolder).toBeUndefined();
    expect(rig.calls.add).toHaveLength(1);
    expect(rig.calls.add[0]!.body.secret.case).toBeUndefined();
  });
}

signInTest('a late sign-in rename leaves the newer dialog open', async ({ page, rig }) => {
  await enter(page, rig, '/harnesses');
  let releaseReply!: () => void;
  rig.replies.update = new Promise<void>((resolve) => { releaseReply = resolve; });
  const switcher = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  try {
    await row(page, 'Max').getByRole('button', { name: 'Actions for Max', ...exact }).click();
    await page.getByRole('menuitem', { name: 'Rename', ...exact }).click();
    const rename = page.getByRole('dialog', { name: 'Rename account', ...exact });
    await rename.getByRole('textbox', { name: 'Name', ...exact }).fill('Primary account');
    await rename.getByRole('button', { name: 'Rename', ...exact }).click();
    expect((await recorded(rig.calls.update, 0, 'The rename reached the server.')).body)
      .toMatchObject({ signInId: MAX, name: 'Primary account' });
    await expect(rename.getByRole('button', { name: 'Renaming…', ...exact })).toBeDisabled();

    await page.keyboard.press('ControlOrMeta+k');
    await expect(switcher).toBeVisible();
    const reply = page.waitForResponse((response) => response.url().endsWith('/UpdateSignIn'));
    releaseReply();
    await (await reply).finished();
    await page.evaluate(() => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
    await expect(switcher).toBeVisible();
  } finally {
    releaseReply();
  }
});

signInTest('the Harnesses page lists each sign-in with its machines, and a pasted token is sent once and never shown', async ({ page, rig }) => {
  await enter(page, rig, '/harnesses');
  const maxRow = row(page, 'Max');
  await expect(maxRow).toContainText('Desk machine · Works');
  await expect(maxRow).toContainText('Laptop machine · Refused');
  await expect(maxRow).toContainText('owner@example.com');
  await expect(maxRow).toContainText('34%');
  await expect(maxRow).toContainText('67%');
  await expect(maxRow.getByText('Default', exact)).toBeVisible();
  await expect(maxRow.getByRole('button', { name: 'Used by 1 agent', ...exact })).toBeVisible();
  await expect(row(page, 'Team')).toContainText('Desk machine · Signed out');
  await expect(row(page, 'Spare')).toContainText('Laptop machine · Not checked');

  // The order of the rows is the order of the harness's sign-ins.
  await expect(claudeCard(page).locator('.svc-sub b').filter({ hasText: /^(Max|Team|Spare)$/ })).toHaveText(['Max', 'Team', 'Spare']);

  await claudeCard(page).getByRole('button', { name: 'Add account', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Add account · Claude Code', ...exact });
  await dialog.getByRole('textbox', { name: 'Name', ...exact }).fill('Home');
  await expect(dialog.getByRole('radio')).toHaveCount(0);
  const token = 'sk-ant-oat01-fixture-token';
  await dialog.getByText('Use an existing token', exact).click();
  await dialog.getByLabel('Token', exact).fill('has a space');
  await expect(dialog.getByText('A token is printable characters without spaces, at most 4,096 bytes.', exact)).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Add account', ...exact })).toBeDisabled();
  await dialog.getByLabel('Token', exact).fill(token);
  await dialog.getByRole('button', { name: 'Add account', ...exact }).click();
  const add = await recorded(rig.calls.add, 0, 'AddSignIn reached the server.');
  expect(add.body).toMatchObject({ harness: 'claude', name: 'Home', secret: { case: 'claudeToken', value: token } });
  expect(add.key, 'The change carries a request key.').toBeTruthy();
  await expect(dialog).toHaveCount(0);

  const home: SignInInit = { id: '44444444-4444-4444-8444-444444444444', harness: 'claude', name: 'Home', enabled: true, position: 3,
    machines: [{ runnerId: desk.id, state: SignInMachineState.WORKS }, { runnerId: laptop.id, state: SignInMachineState.WORKS }] };
  rig.save(home);
  await expect(row(page, 'Home')).toContainText('Desk machine · Works');
  await expect(page.getByText(token)).toHaveCount(0);
  expect(await page.content(), 'The page holds no form of the token.').not.toContain(token);

  // A machine's details count the sign-ins that work there. A change of page keeps the open watch and its list.
  const before = rig.signIns.attempts.length;
  await page.evaluate(() => { location.hash = '#/machines'; });
  await page.getByRole('button', { name: 'Show details for Desk machine', ...exact }).click();
  await expect(page.locator('[data-sign-ins="claude"]').first()).toHaveText('· 3 sign-ins work');
  expect(rig.signIns.attempts.length, 'The change of page opened no second watch.').toBe(before);
});

signInTest('the row\'s actions reach the server, and a removal names the agents that stop', async ({ page, rig }) => {
  const worker: Agent = { ...lead, id: 'sign-in-worker', name: 'Builder 1', role: AgentRole.BUILDER, startedByAgentId: lead.id, state: AgentState.WORKING };
  const stopped: Agent = { ...lead, id: 'sign-in-old', name: 'Builder 2', role: AgentRole.BUILDER, startedByAgentId: lead.id, state: AgentState.STOPPED };
  await enter(page, rig, '/harnesses', [lead, worker, stopped]);
  const maxRow = row(page, 'Max');
  await expect(maxRow.getByRole('button', { name: 'Used by 3 agents', ...exact })).toBeVisible();
  const menu = async (label: string) => {
    await maxRow.getByRole('button', { name: 'Actions for Max', ...exact }).click();
    await page.getByRole('menuitem', { name: label }).or(page.getByRole('menuitemcheckbox', { name: label })).or(page.getByRole('menuitemradio', { name: label })).first().click();
  };

  await menu('Turn off');
  expect((await recorded(rig.calls.update, 0, 'Turn off')).body).toMatchObject({ signInId: MAX, enabled: false });
  await menu('Use for new agents on Laptop machine');
  expect((await recorded(rig.calls.preferred, 0, 'The mark for new agents')).body).toMatchObject({ signInId: MAX, runnerId: laptop.id, preferred: true });
  await menu('Move down');
  expect((await recorded(rig.calls.update, 1, 'Move down')).body).toMatchObject({ signInId: MAX, position: 1 });
  await maxRow.getByRole('combobox', { name: 'Model for new agents on Max', ...exact }).selectOption({ label: 'Opus 5.5' });
  expect((await recorded(rig.calls.update, 2, 'The model for new agents')).body).toMatchObject({ signInId: MAX, defaultModelId: 'opus' });
  await menu('Check sign-in again');
  expect((await recorded(rig.calls.check, 0, 'Check')).body).toMatchObject({ signInId: MAX });

  await menu('Remove');
  const dialog = page.getByRole('dialog', { name: 'Remove Claude Code · Max?', ...exact });
  await expect(dialog.getByText('The 2 active agents on it will stop.', exact)).toBeVisible();
  const stopping = dialog.getByRole('list', { name: 'Agents that stop', ...exact });
  await expect(stopping.getByRole('link')).toHaveText(['Sign-in lead', 'Builder 1']);
  await dialog.getByRole('button', { name: 'Remove sign-in', ...exact }).click();
  const removal = await recorded(rig.calls.remove, 0, 'RemoveSignIn reached the server.');
  expect(removal.body).toMatchObject({ signInId: MAX });
  expect(removal.key).toBeTruthy();
  await expect(dialog).toHaveCount(0);
});

signInTest('Claude Code has two sign-in steps and submits a pasted code once', async ({ page, rig }) => {
  await enter(page, rig, '/harnesses');
  await row(page, 'Team').getByRole('button', { name: 'Sign in', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Sign in · Team', ...exact });
  await expect(dialog.getByRole('button', { name: 'Use my existing sign-in', ...exact })).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
  const start = await recorded(rig.calls.start, 0, 'StartMachineSignIn reached the server.');
  expect(start.body).toMatchObject({ signInId: TEAM, runnerId: desk.id, method: SignInMethod.TERMINAL });
  await expect(dialog.getByText('Starting sign-in…', exact)).toBeVisible();
  await expect(dialog.locator('ol')).toHaveCSS('list-style-type', 'decimal');
  await expect(dialog.locator('ol > li')).toHaveCount(2);
  const open = dialog.getByRole('link', { name: 'Open the sign-in page of Claude Code', ...exact });
  await expect(open).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Show terminal', ...exact })).toBeVisible();
  await expect(dialog.locator('.xterm')).toHaveCount(0);

  await expect.poll(() => rig.output.attempts.length).toBe(1);
  rig.output.attempts[0]!.send({ offset: 0n, data: terminalOutput, authorizationUrl: address });
  await expect(open).toHaveAttribute('href', address);
  await expect(open).toHaveAttribute('target', '_blank');
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: (value: string) => Promise.resolve(sessionStorage.setItem('copied', value)) },
    });
  });
  await dialog.getByRole('button', { name: 'Copy', ...exact }).click();
  expect(await page.evaluate(() => sessionStorage.getItem('copied'))).toBe(address);
  expect(await dialog.evaluate((el) => el.scrollWidth)).toBeLessThanOrEqual(await page.evaluate(() => innerWidth));

  const field = dialog.getByLabel('Authorization code', exact);
  await expect(field).toHaveAttribute('type', 'password');
  await field.evaluate((input) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData('text/plain', 'fixture-authorization-code\r\n');
    input.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
  });
  await expect(field).toHaveValue('fixture-authorization-code');
  expect(rig.calls.input).toHaveLength(0);
  const finish = dialog.getByRole('button', { name: 'Finish sign-in', ...exact });
  await finish.evaluate((button: HTMLButtonElement) => { button.click(); button.click(); });
  const sent = await recorded(rig.calls.input, 0, 'The authorization code');
  expect([sent.body.sequence, new TextDecoder().decode(sent.body.data), sent.body.authorizationCode]).toEqual([1n, 'fixture-authorization-code\r', true]);
  expect(rig.calls.input).toHaveLength(1);
  await expect(field).toHaveValue('');
  const exchanging = dialog.getByRole('status', { name: 'Signing in…', ...exact });
  await expect(exchanging).toBeVisible();
  await expect(exchanging.locator('.auth-spin')).toBeVisible();

  await dialog.getByRole('button', { name: 'Done', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  expect(rig.calls.cancel, 'Closing the dialog keeps the terminal sign-in running.').toHaveLength(0);

  rig.save({
    ...team, machines: [{ runnerId: desk.id, state: SignInMachineState.WORKS, account: 'owner@example.com' }],
    attempt: { id: 'attempt-1', runnerId: desk.id, state: SignInAttemptState.SIGNED_IN, expiresAt: ts(NOW + 15 * MIN) },
  });
  await expect(row(page, 'Team')).toContainText('Signed in');
});

signInTest('closing Claude Code while its start is slow keeps the late attempt and its outcome', async ({ page, rig }) => {
  await enter(page, rig, '/harnesses');
  await row(page, 'Team').getByRole('button', { name: 'Sign in', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Sign in · Team', ...exact });
  // Hold the completed reply outside the shared watch connection. A network
  // change must not turn a deliberately slow start into a failed request.
  const start = rig.origin + '/lgtm.v1.SignInService/StartMachineSignIn';
  let release!: () => void;
  const held = new Promise<void>(done => { release = done; });
  await page.route(start, async route => {
    const response = await route.fetch();
    await held;
    await route.fulfill({ response });
  }, { times: 1 });
  const reply = page.waitForResponse(start);
  try {
    await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
    await recorded(rig.calls.start, 0, 'The slow start reached the server.');
    await expect(dialog.getByText('Starting sign-in…', exact)).toBeVisible();
    await dialog.getByRole('button', { name: 'Done', ...exact }).click();
    await expect(dialog).toHaveCount(0);
  } finally {
    release();
  }
  const response = await reply;
  expect(response.ok()).toBe(true);
  expect(await response.finished()).toBeNull();

  rig.save({
    ...team,
    attempt: { id: 'attempt-1', runnerId: desk.id, state: SignInAttemptState.SIGNED_IN, expiresAt: ts(NOW + 15 * MIN) },
  });
  await expect(row(page, 'Team')).toContainText('Signed in');
  expect(rig.output.attempts, 'The closed dialog never followed private terminal output.').toHaveLength(0);
  expect(rig.calls.cancel, 'The late reply did not cancel the attempt after the dialog closed.').toHaveLength(0);
});

signInTest('account status, usage, model and actions fit the Harnesses panel as its width changes', async ({ page, rig }, info) => {
  await enter(page, rig, '/harnesses');
  const accounts = claudeCard(page).locator('.svc-subs');
  await expect(accounts).toContainText('67%');
  const sidebar = page.getByRole('separator', { name: 'Fold or resize the sidebar' });
  const widths = info.project.name === 'phone' ? [320, 390] : [861, 1024, 1200, 1281, 1440, 1680, 1440];
  for (const width of widths) {
    await page.setViewportSize({ width, height: 800 });
    const clipped = await accounts.evaluate(list => {
      const bounds = list.getBoundingClientRect();
      if (bounds.left < 0 || bounds.right > innerWidth) return ['account list'];
      return [...list.querySelectorAll<HTMLElement>('.svc-sub-row:not(.svc-sub-head) > div, .svc-meter, button, select')]
        .filter(el => {
          const rect = el.getBoundingClientRect();
          return !rect.width || rect.left < bounds.left || rect.right > bounds.right || el.scrollWidth > el.clientWidth + 1;
        })
        .map(el => el.className);
    });
    expect(clipped, `All account fields fit at ${width}px.`).toEqual([]);
    if (width === 1680) {
      for (let step = 0; step < 10; step++) await sidebar.press('ArrowRight');
      await expect(sidebar).toHaveAttribute('aria-valuenow', '420');
    }
  }
});

signInTest('the sign-in list names every terminal attempt outcome', async ({ page, rig }) => {
  const outcomes: SignInInit[] = [
    { ...team, id: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa1', name: 'Signed in result', attempt: {
      id: 'attempt-signed-in', runnerId: desk.id, state: SignInAttemptState.SIGNED_IN, expiresAt: ts(NOW + MIN),
    } },
    { ...team, id: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa2', name: 'Refused result', attempt: {
      id: 'attempt-refused', runnerId: desk.id, state: SignInAttemptState.FAILED, expiresAt: ts(NOW + MIN),
      errorMessage: 'The provider refused this sign-in.',
    } },
    { ...team, id: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa3', name: 'Cancelled result', attempt: {
      id: 'attempt-cancelled', runnerId: desk.id, state: SignInAttemptState.CANCELLED, expiresAt: ts(NOW + MIN),
    } },
    { ...team, id: 'aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaa4', name: 'Timed out result', attempt: {
      id: 'attempt-timed-out', runnerId: desk.id, state: SignInAttemptState.EXPIRED, expiresAt: ts(NOW - MIN),
    } },
  ];
  await enter(page, rig, '/harnesses', [lead], outcomes);
  await expect(row(page, 'Signed in result')).toContainText('Signed in');
  await expect(row(page, 'Refused result')).toContainText('Refused · The provider refused this sign-in.');
  await expect(row(page, 'Cancelled result')).toContainText('Cancelled');
  await expect(row(page, 'Timed out result')).toContainText('Timed out');
  for (const account of outcomes) {
    const accountRow = row(page, account.name!);
    expect(await accountRow.evaluate((el) => el.scrollWidth)).toBeLessThanOrEqual(await page.evaluate(() => innerWidth));
    const name = await accountRow.locator('.c-name').boundingBox();
    const state = await accountRow.locator('.c-state').boundingBox();
    expect(name!.x + name!.width <= state!.x || name!.y + name!.height <= state!.y, 'The outcome must not overlap the account name.').toBe(true);
  }
});

signInTest('Claude Code opens the real terminal on demand and sends its keys', async ({ page, rig }) => {
  await enter(page, rig, '/harnesses');
  await row(page, 'Team').getByRole('button', { name: 'Sign in', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Sign in · Team', ...exact });
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
  await expect.poll(() => rig.output.attempts.length).toBe(1);
  rig.output.attempts[0]!.send({ offset: 0n, data: terminalOutput, authorizationUrl: address });
  await expect(dialog.locator('.xterm')).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Show terminal', ...exact }).click();
  const terminal = dialog.getByRole('region', { name: 'Sign-in terminal', ...exact });
  await expect(terminal).toBeVisible();
  const viewport = await recorded(rig.calls.input, 0, 'The resized terminal.');
  expect(viewport.body.cols).toBeLessThanOrEqual(100);
  expect(viewport.body.rows).toBeGreaterThan(0);
  const keys = terminal.locator('.xterm-helper-textarea');
  await keys.press('ArrowLeft');
  await expect.poll(() => rig.calls.input.some(({ body }) => new TextDecoder().decode(body.data) === '\x1b[D')).toBe(true);
  await expect(terminal.locator('.xterm-rows')).toContainText('Paste code here if prompted');
  await expect(terminal.locator('.xterm-rows')).toContainText('╭');
  await dialog.getByRole('button', { name: 'Hide terminal', ...exact }).click();
  await expect(terminal).toBeHidden();
});

test('Sample New project restores the saved account and prefers a usable subscription when switching harnesses', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    await page.route('**/*', (route) => new URL(route.request().url()).origin === web.origin ? route.continue() : route.abort());
    await page.goto(web.origin + '/?sample=1#/home');
    await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
    await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toBeVisible();
    await page.evaluate(() => {
      const { store, act } = window.lgtm;
      const base = { machine: 'studio', enabled: true, signedIn: true, usage: null };
      store.state.subscriptions.unshift(
        { ...base, harness: 'codex', id: 'personal', name: 'Personal' },
        { ...base, harness: 'codex', id: 'expired', name: 'Expired', useForNew: true, signedIn: false },
      );
      store.state.subscriptions.push({ ...base, harness: 'claude', id: 'saved', name: 'Saved' });
      store.state.settings.projectLead = { harness: 'claude', account: { _tag: 'named', accountId: 'saved' } };
      act.openDialog({ type: 'new-project', machine: 'studio' });
    });
    const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
    const harness = dialog.getByRole('button', { name: /\(Harness\)$/ });
    const subscription = dialog.getByRole('button', { name: /\(Subscription\)$/ });
    await expect(subscription).toHaveText('Saved');
    await harness.click();
    await dialog.getByRole('menuitemradio', { name: 'Codex', ...exact }).click();
    await expect(subscription).toHaveText('Pro');
    await harness.click();
    await dialog.getByRole('menuitemradio', { name: 'Claude Code', ...exact }).click();
    await expect(subscription).toHaveText('Saved');
  } finally {
    await web.stop();
  }
});

signInTest('New project chooses the preferred sign-in, and a refused start names its sign-in in the thread', async ({ page, rig }) => {
  rig.replies.studioSignIn = true;
  const refused: Agent = { ...lead, state: AgentState.FAILED, threadRevision: 2n, failure: { beforeStart: true, reason: AgentFailureReason.SIGNED_OUT } };
  await enter(page, rig, `/p/${project.id}/conversation/${lead.id}`, [refused], null);
  await expect.poll(() => rig.thread.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  const renewed: Item = { number: 2n, turn: 1n, threadRevision: 2n, kind: ThreadItemKind.NOTE, content: { case: 'note', value: { kind: ThreadNoteKind.SIGN_IN_RENEWED, subject: 'Max' } } };
  const goal: Item = { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.USER, content: { case: 'text', value: project.goal } };
  rig.thread.attempts.at(-1)!.send({ change: { case: 'all', value: { threadRevision: 2n, items: [goal, renewed] } }, position: { value: 500n } });

  await expect(page.getByText('The new sign-in of Max took effect.', exact)).toBeVisible();
  // The note of the refused start reads the sign-ins once the thread shows the failed start.
  await answerSignIns(rig, [max, team, { ...spare, machines: [{ runnerId: desk.id, state: SignInMachineState.WORKS }] }]);
  const note = page.getByRole('note', { name: 'Sign-in refused', ...exact });
  await expect(note).toContainText('The harness on Desk machine refused the sign-in Max.');
  await expect(note.getByRole('link', { name: 'Max', ...exact })).toHaveAttribute('href', `#/harnesses?sign-in=${MAX}`);
  await note.getByRole('button', { name: 'Sign in on Desk machine', ...exact }).click();
  await expect(page.getByRole('dialog', { name: 'Sign in · Max', ...exact })).toBeVisible();
  await page.getByRole('dialog', { name: 'Sign in · Max', ...exact }).getByRole('button', { name: 'Done', ...exact }).click();

  await note.getByRole('link', { name: 'Max', ...exact }).click();
  await expect(row(page, 'Max')).toHaveClass(/usg-here/);

  await page.evaluate((opener) => (window as unknown as { lgtm: { act: { openDialog(d: object): void } } }).lgtm.act.openDialog(opener), { type: 'new-project', machine: desk.id, repo: repository.id });
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Start with the spare sign-in.');
  const account = dialog.getByRole('button', { name: /\(Account\)$/ });
  await expect(account, 'The preferred sign-in on the machine is chosen.').toHaveText('Max');
  await account.click();
  // A sign-in that is signed out on the machine is not offered.
  await expect(page.getByRole('menuitemradio', { name: 'Team', ...exact })).toHaveCount(0);
  await page.getByRole('menuitemradio', { name: 'Spare', ...exact }).click();
  const create = dialog.getByRole('button', { name: 'Create project', ...exact });
  await expect(account).toHaveText('Spare');
  await expect(create, 'The machine report names Max, so it cannot authorize Spare.').toBeDisabled();
  rig.save(spare);
  await expect(create).toBeEnabled();
  await create.click();
  const created = await recorded(rig.calls.project, 0, 'CreateProject reached the server.');
  expect(created.body).toMatchObject({ runnerId: desk.id, repositoryId: repository.id, harness: 'claude', signInId: SPARE });
});

signInTest('an errored sign-in shows the screened cause and can be retried', async ({ page, rig }) => {
  const message = 'Device approval was refused for [redacted].';
  await enter(page, rig, '/harnesses');
  await row(page, 'Team').getByRole('button', { name: 'Sign in', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Sign in · Team', ...exact });
  await dialog.getByRole('button', { name: 'Sign in here', ...exact }).click();
  await recorded(rig.calls.start, 0, 'The first sign-in starts.');
  rig.save({
    ...team, attempt: { id: 'attempt-1', runnerId: desk.id, state: SignInAttemptState.FAILED, expiresAt: ts(NOW + MIN), errorMessage: message },
  });
  const error = dialog.getByRole('alert');
  await expect(error).toContainText(message);
  await error.getByRole('button', { name: 'Try again', ...exact }).click();
  const retry = await recorded(rig.calls.start, 1, 'Retry starts a terminal.');
  expect(retry.body).toMatchObject({ signInId: TEAM, runnerId: desk.id, method: SignInMethod.TERMINAL });
  await expect(dialog.getByLabel('Authorization code', exact)).toHaveValue('');
});

signInTest('a registry-only harness can start a second account on a runner with an empty inventory for that harness', async ({ page, rig }) => {
  rig.replies.registry = true;
  await enter(page, rig, '/harnesses', [], [{id:MAX, harness:'example-acp', registryId:'example-acp', name:'Example harness', enabled:true}]);
  const picker = page.locator('#registry-agent');
  await expect(picker).toBeVisible();
  await picker.selectOption('example-acp');
  await picker.locator('..').getByRole('button', {name:'Sign in',exact:true}).click();
  const dialog = page.getByRole('dialog');
  await dialog.locator('#registry-runner').selectOption(laptop.id);
  await dialog.getByRole('button',{name:'Sign in',exact:true}).click();
  const {body:account}=await recorded(rig.calls.add,0,'created a second registry account');
  expect([account.name, account.harness, account.registryId, account.syncSession,account.secret.case]).toEqual(['Example harness 2','example-acp','example-acp',true,undefined]);
  const {body:start}=await recorded(rig.calls.start,0,'started registry authentication on the selected runner');
  expect([start.method,start.runnerId]).toEqual([SignInMethod.REGISTRY,laptop.id]);
  await expect.poll(() => rig.output.attempts.length).toBe(1);
  const prompt = new TextEncoder().encode('Choose a sign-in method.');
  const menu = {offset: 0n, data: prompt, authMethods: ['Device approval', 'Browser login']};
  rig.output.attempts[0]!.send(menu);
  await dialog.getByRole('button',{name:'Device approval',exact:true}).click();
  await expect.poll(() => rig.calls.input.some(({body}) => body.registryChoice === 1 && new TextDecoder().decode(body.data) === '1\r')).toBe(true);
  rig.output.attempts[0]!.send(Code.Unavailable);
  await expect.poll(() => rig.output.attempts.length).toBe(2);
  rig.output.attempts[1]!.send(menu);
  rig.output.attempts[1]!.send({ ...menu, offset: BigInt(prompt.length) });
  await dialog.getByRole('button',{name:'Browser login',exact:true}).click();
  await expect.poll(() => rig.calls.input.some(({body}) => body.registryChoice === 2 && new TextDecoder().decode(body.data) === '2\r')).toBe(true);
  rig.output.attempts[1]!.send({ offset: BigInt(2 * prompt.length), data: new TextEncoder().encode('Approve in your browser.'),
    authorizationUrl: 'https://accounts.example.test/authorize', authMethods: ['I have approved the sign-in'] });
  await expect(dialog.getByRole('link', {name: /Open the sign-in page/})).toHaveAttribute('href', 'https://accounts.example.test/authorize');
  await expect(dialog.getByRole('button', {name: 'Device approval', exact:true})).toHaveCount(0);

  await page.setViewportSize({ ...page.viewportSize()!, height: 540 });
  const keys = dialog.locator('.xterm-helper-textarea');
  await keys.focus();
  await dialog.locator('.signin-xterm').evaluate(el => el.scrollIntoView({ block: 'start' }));
  // A browser paste can run microtasks between capture and xterm's own listener.
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  await page.evaluate(() => navigator.clipboard.writeText('example-approval'));
  await keys.press(process.platform === 'darwin' ? 'Meta+v' : 'Control+Shift+v');
  await expect.poll(() => rig.calls.input.some(({body}) => new TextDecoder().decode(body.data).includes('example-approval'))).toBe(true);
  await expect(dialog.getByText('Pasted. Press Enter to submit.')).toBeInViewport();
  const mask = dialog.getByText('********', { exact: true });
  await expect(mask).toBeInViewport();
  await expect(dialog).not.toContainText('example-approval');
  await keys.press('Enter');
  await expect(mask).toHaveCount(0);
  await expect(dialog.getByText('Pasted. Press Enter to submit.')).toHaveCount(0);
});

// A checkpoint is picked from the conversation chip's menu, where it shows its machine, its age and that the machine is offline.
async function pickCheckpoint(page: Page, conversation: Locator) {
  await conversation.click();
  const row = page.getByRole('menuitemradio').filter({ hasText: 'Earlier work' });
  await expect(row).toContainText('Travel laptop · saved');
  await expect(row).toContainText('Offline');
  await row.click();
}

signInTest('New project pins the offline checkpoint and clears it when the account changes', async ({ page, rig }) => {
  rig.replies.studioSignIn = true;
  await enter(page, rig, '/harnesses');
  await page.evaluate((opener) => (window as unknown as { lgtm: { act: { openDialog(d: object): void } } }).lgtm.act.openDialog(opener),
    { type: 'new-project', machine: desk.id, repo: repository.id });
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  const conversation = dialog.getByRole('button', { name: /\(Conversation\)$/ });
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Continue from the saved turn.');
  await pickCheckpoint(page, conversation);
  await expect(dialog.getByRole('alert')).toContainText('Travel laptop is offline');
  const account = dialog.getByRole('button', { name: /\(Account\)$/ });
  await account.click();
  await page.getByRole('menuitemradio', { name: 'Spare', ...exact }).click();
  await conversation.click();
  await expect(page.getByRole('menu')).toContainText('No checkpoint is ready');
  await page.keyboard.press('Escape');
  await account.click();
  await page.getByRole('menuitemradio', { name: 'Max', ...exact }).click();
  await expect(conversation).toHaveAccessibleName('Fresh conversation (Conversation)');
  await pickCheckpoint(page, conversation);
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  const request = await recorded(rig.calls.project, 0, 'The selected checkpoint reached the project service.');
  expect(request.body).toMatchObject({ signInId: MAX, recoverAgentId: 'source', recoverBackupId: 'checkpoint', recoverDisconnectedStartId: 'offline-start' });
});

for (const [scenario, change] of [
  ['keeps a checkpoint when the machine is renamed', { machineName: 'Renamed laptop' }],
  ['rejects a newer checkpoint', { backupId: 'later' }],
  ['rejects a different source', { agentId: 'another' }],
  ['rejects a different offline start', { disconnectedStartId: 'different' }],
  ['rejects a change from offline to released', { disconnectedStartId: '' }],
] as const) {
  signInTest(`New project ${scenario} after account verification returns`, async ({ page, rig }) => {
    rig.replies.studioSignIn = true;
    const checking = { ...max, machines: [{ runnerId: desk.id, state: SignInMachineState.NOT_CHECKED, preferred: true }] };
    await enter(page, rig, '/harnesses', [lead], [max]);
    await page.evaluate((opener) => (window as unknown as { lgtm: { act: { openDialog(d: object): void } } }).lgtm.act.openDialog(opener),
      { type: 'new-project', machine: desk.id, repo: repository.id });
    const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
    const conversation = dialog.getByRole('button', { name: /\(Conversation\)$/ });
    const create = dialog.getByRole('button', { name: 'Create project', ...exact });
    await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Keep this checkpoint.');
    await pickCheckpoint(page, conversation);
    await expect(create).toBeEnabled();

    rig.save(checking);
    await expect(dialog.getByText(/Verify the same account/)).toBeVisible();
    await expect(create).toBeDisabled();
    Object.assign(rig.replies.checkpoint, change);
    let release!: () => void;
    rig.replies.backups = new Promise<void>((done) => { release = done; });
    try {
      rig.save(max);
      await expect(dialog.getByText(/Checking for saved conversations/)).toBeVisible();
      await expect(create).toBeDisabled();
    } finally {
      release();
    }
    if (!('machineName' in change)) {
      await expect(dialog.getByRole('alert')).toContainText('no longer available');
      await expect(create).toBeDisabled();
      expect(rig.calls.project).toHaveLength(0);
      return;
    }
    await expect(dialog.getByRole('alert')).toContainText('Renamed laptop is offline');
    await expect(conversation).toHaveAccessibleName('Continue Earlier work (Conversation)');
    await create.click();
    const request = await recorded(rig.calls.project, 0, 'The original checkpoint was submitted.');
    expect(request.body).toMatchObject({ signInId: MAX, recoverAgentId: 'source', recoverBackupId: 'checkpoint', recoverDisconnectedStartId: 'offline-start' });
  });
}
