// Stage 2, part 6, item s2-signin-web-2: the composer's Subscription menu, "Sign in on {machine}" in the composer of a
// lead whose start was refused for its sign-in, and the sign-in's name on an account row of live usage, against a
// scripted server that offers the SignInService.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  AgentFailureReason, AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind,
  type AgentSchema, type ThreadItemSchema,
} from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SignInMachineState, SignInService, type SignInSchema, type WatchSignInsResponseSchema } from '@lgtm/api/signins';
import { UsageService, type WatchAccountUsageResponseSchema } from '@lgtm/api/usage';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

type SignInInit = MessageInitShape<typeof SignInSchema>;
type Agent = MessageInitShape<typeof AgentSchema>;
type Item = MessageInitShape<typeof ThreadItemSchema>;
type AccountFrame = MessageInitShape<typeof WatchAccountUsageResponseSchema>;
const exact = { exact: true };
const NOW = Date.parse('2026-12-02T09:00:00Z');
const MIN = 60_000;
const ts = (ms: number) => timestampFromMs(ms);

const desk = { id: 'desk', name: 'Desk machine', state: RunnerState.ONLINE, agentLimit: 4, harnessesScanned: true, harnesses: [{ harness: 'claude', version: '2.4.1' }] };
const laptop = { id: 'laptop', name: 'Laptop machine', state: RunnerState.ONLINE, agentLimit: 4, harnessesScanned: true, harnesses: [{ harness: 'claude', version: '2.4.1' }] };
const folder = { id: 'composer-folder', runnerId: desk.id, resolvedPath: '/fixture/composer' };
const repository = { id: 'composer-repo', name: 'Composer repository', mainBranch: 'main', folders: [folder] };
const project = {
  id: 'composer-project', name: 'Composer project', goal: 'Pick the account of the lead.', leadAgentId: 'composer-lead',
  repositoryId: repository.id, folderId: folder.id, runnerId: desk.id,
};
const choice = {
  id: 'desk-claude', runnerId: desk.id, harness: 'claude',
  result: { case: 'description' as const, value: { signedIn: true, models: [{ id: 'opus', label: 'Opus 5.5', efforts: [{ id: 'high', label: 'High' }, { id: 'low', label: 'Low' }] }] } },
};

const MAX = '11111111-1111-4111-8111-111111111111';
const TEAM = '22222222-2222-4222-8222-222222222222';
const SPARE = '33333333-3333-4333-8333-333333333333';
const OFF = '55555555-5555-4555-8555-555555555555';
const max: SignInInit = {
  id: MAX, harness: 'claude', name: 'Max', enabled: true, position: 0,
  machines: [{ runnerId: desk.id, state: SignInMachineState.WORKS, preferred: true }, { runnerId: laptop.id, state: SignInMachineState.REFUSED }],
};
const team: SignInInit = { id: TEAM, harness: 'claude', name: 'Team', enabled: true, position: 1, machines: [{ runnerId: desk.id, state: SignInMachineState.SIGNED_OUT }] };
const spare: SignInInit = { id: SPARE, harness: 'claude', name: 'Spare', enabled: true, position: 2,
  machines: [{ runnerId: desk.id, state: SignInMachineState.WORKS, description: choice.result.value }] };
const off: SignInInit = { id: OFF, harness: 'claude', name: 'Old', enabled: false, position: 3, machines: [{ runnerId: desk.id, state: SignInMachineState.WORKS }] };
const codex: SignInInit = { id: '66666666-6666-4666-8666-666666666666', harness: 'codex', name: 'Codex work', enabled: true, position: 0 };

const lead: Agent = {
  id: project.leadAgentId, name: 'Composer lead', role: AgentRole.PROJECT_LEAD, projectId: project.id, runnerId: desk.id,
  harness: 'claude', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, state: AgentState.IDLE, threadRevision: 1n,
  modelId: 'opus', effortId: 'high', signInId: MAX, startedAt: ts(NOW - 30 * MIN),
};
const goal: Item = { number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.USER, content: { case: 'text', value: project.goal } };

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string) {
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  const choices = controlledAgentUnary(AgentService.method.setAgentChoices);
  const signIns = controlledWatch<MessageInitShape<typeof WatchSignInsResponseSchema>>();
  const accounts = controlledWatch<AccountFrame>();
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, SignInService.typeName, UsageService.typeName],
      }));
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
        yield { change: { case: 'all', value: { choices: [{ ...choice, signInId: MAX }] } } };
        await untilAborted(signal);
      });
      for (const endpoint of [agents, thread, choices]) endpoint.register(router);
      router.rpc(SignInService.method.watchSignIns, (_, { signal }) => signIns.read(signal));
      router.rpc(UsageService.method.watchAccountUsage, (_, { signal }) => accounts.read(signal));
      router.rpc(UsageService.method.getUsage, () => ({ groups: [] }));
      router.rpc(UsageService.method.listUsageFindings, () => ({ findings: [] }));
    },
  });
  return { origin: server.origin, close: server.stop, agents, thread, choices, signIns, accounts };
}

type Rig = Awaited<ReturnType<typeof peer>> & { websiteOrigin: string };
const composerTest = test.extend<{ rig: Rig }>({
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
composerTest.use({ ignoreHTTPSErrors: true });

/** Opens the lead's conversation, answers its watches, and returns once the thread shows the goal. */
async function openLead(page: Page, rig: Rig, agent: Agent, list: SignInInit[]) {
  await page.goto(`${rig.websiteOrigin}/#/p/${project.id}/conversation/${lead.id}`);
  // The website is built and started for each test, which takes longer than the default poll on a loaded machine.
  await expect.poll(() => rig.agents.attempts.length, { timeout: 20_000 }).toBe(1);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [agent] } } });
  await expect.poll(() => rig.thread.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.thread.attempts.at(-1)!.send({ change: { case: 'all', value: { threadRevision: agent.threadRevision!, items: [goal] } }, position: { value: 500n } });
  await expect.poll(() => rig.signIns.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.signIns.attempts.at(-1)!.send({ change: { case: 'all', value: { signIns: list } } });
}
function saveAgent(rig: Rig, agent: Agent) {
  rig.agents.attempts[0]!.send({ change: { case: 'saved', value: agent } });
}
async function call<T>(calls: readonly T[], index: number, label: string): Promise<T> {
  await expect.poll(() => calls.length, { message: label }).toBeGreaterThan(index);
  return calls[index]!;
}
const composer = (page: Page) => page.locator('.composer-wrap');
const subscription = (page: Page) => composer(page).getByRole('button', { name: /\(Subscription\)$/ });
const option = (page: Page, name: string) => page.getByRole('menuitemradio', { name: new RegExp('^Claude Code · ' + name) });

composerTest('the Subscription menu lists the sign-ins of the harness and sends the pick with the model and effort', async ({ page, rig }) => {
  await openLead(page, rig, lead, [max, team, spare, off, codex]);
  await expect(composer(page).getByRole('button', { name: 'Max (Subscription)', ...exact })).toBeVisible();

  await subscription(page).click();
  await expect(page.locator('.menu .menu-label').filter({ hasText: 'Subscription' })).toBeVisible();
  // Only the sign-ins of the agent's harness are listed, each with its state on the agent's machine.
  await expect(page.getByRole('menuitemradio')).toHaveCount(4);
  await expect(option(page, 'Max')).toHaveAttribute('aria-checked', 'true');
  await expect(option(page, 'Team'), 'A sign-in that is signed out on the machine cannot be picked.').toBeDisabled();
  await expect(option(page, 'Team')).toContainText('Signed out');
  await expect(option(page, 'Old'), 'A sign-in that is turned off cannot be picked.').toBeDisabled();
  await expect(option(page, 'Old')).toContainText('Turned off');
  await expect(option(page, 'Spare')).toBeEnabled();
  await option(page, 'Spare').click();

  // Until s2-signin-server-starts lands, the server answers unimplemented, and the composer shows its sentence.
  const first = await call(rig.choices.calls, 0, 'SetAgentChoices with the picked sign-in');
  expect(first.body).toMatchObject({ agentId: lead.id, modelId: 'opus', effortId: 'high', signInId: SPARE });
  expect(first.requestKey).toMatch(/\S/);
  expect(first.refuse(new ConnectError('The sign-in of an agent cannot be changed yet.', Code.Unimplemented))).toBe(true);
  await expect(page.getByText('The sign-in of an agent cannot be changed yet.', exact).last()).toBeVisible();
  await expect(subscription(page), 'A refused pick leaves the sign-in.').toHaveText('Max');

  await subscription(page).click();
  await option(page, 'Spare').click();
  const second = await call(rig.choices.calls, 1, 'A second SetAgentChoices');
  expect(second.body).toMatchObject({ agentId: lead.id, modelId: 'opus', effortId: 'high', signInId: SPARE });
  expect(second.requestKey).not.toBe(first.requestKey);
  expect(second.reply({})).toBe(true);
  saveAgent(rig, { ...lead, signInId: SPARE, threadRevision: 2n });
  await expect(subscription(page), 'The menu follows the stored sign-in.').toHaveText('Spare');

  // A change of model keeps the sign-in out of the request.
  await composer(page).getByRole('button', { name: /\(Effort\)$/ }).click();
  await page.getByRole('menuitemradio', { name: 'Low', ...exact }).click();
  const third = await call(rig.choices.calls, 2, 'SetAgentChoices with a new effort');
  expect(third.body).toMatchObject({ agentId: lead.id, modelId: 'opus', effortId: 'low' });
  expect(third.body.signInId).toBeUndefined();
});

const separate: SignInInit = { ...spare, registryId: 'claude-acp', machines: [{
  runnerId: desk.id, state: SignInMachineState.WORKS,
  description: { signedIn: true, models: [{ id: 'sonnet', label: 'Sonnet', efforts: [{ id: 'medium', label: 'Medium' }] }] },
}] };

composerTest('a new account with different models waits for an explicit choice in the composer', async ({ page, rig }) => {
  await openLead(page, rig, lead, [max, separate]);
  await composer(page).getByRole('textbox', { name: 'Message', ...exact }).fill('Keep this draft.');
  await subscription(page).click();
  await option(page, 'Spare').click();
  await expect(subscription(page)).toHaveText('Spare');
  await expect(composer(page).getByRole('button', { name: 'Send', ...exact })).toBeDisabled();
  await composer(page).getByRole('button', { name: 'Cancel', ...exact }).click();
  await expect(subscription(page)).toHaveText('Max');
  await subscription(page).click();
  await option(page, 'Spare').click();
  const model = composer(page).getByRole('button', { name: /\(Model\)$/ });
  await model.click();
  await expect(page.getByRole('menuitemradio')).toHaveText(['Sonnet']);
  expect(rig.choices.calls).toHaveLength(0);
  await page.getByRole('menuitemradio', { name: 'Sonnet', ...exact }).click();
  const picked = await call(rig.choices.calls, 0, 'The selected account and its model');
  expect(picked.body).toMatchObject({ agentId: lead.id, modelId: 'sonnet', signInId: SPARE });
  expect(picked.body.effortId).toBeUndefined();
  picked.reply({});
  saveAgent(rig, { ...lead, signInId: SPARE, modelId: 'sonnet', effortId: 'medium', threadRevision: 2n });
  await expect(model).toHaveText('Sonnet');
  await expect(page.locator('.chat-head')).toContainText('Claude Code · Sonnet · Medium');
  await expect(composer(page).getByRole('button', { name: 'Medium (Effort)', ...exact })).toBeVisible();
});

composerTest('the composer omits the old effort when the new account offers only another effort', async ({ page, rig }) => {
  await openLead(page, rig, lead, [max, { ...spare, machines: [{ runnerId: desk.id, state: SignInMachineState.WORKS,
    description: { signedIn: true, models: [{ id: 'opus', efforts: [{ id: 'medium' }] }] } }] }]);
  await subscription(page).click();
  await option(page, 'Spare').click();
  const picked = await call(rig.choices.calls, 0, 'The new account and its shared model');
  expect(picked.body).toMatchObject({ agentId: lead.id, modelId: 'opus', signInId: SPARE });
  expect(picked.body.effortId).toBeUndefined();
  picked.reply({});
});

composerTest('project settings keep an account that was chosen as soon as the page appeared', async ({ page, rig }) => {
  await openLead(page, rig, lead, [max, separate]);
  await expect(subscription(page)).toHaveText('Max');
  await page.evaluate(({ id, account }) => {
    new MutationObserver((_, observer) => {
      const select = document.querySelector<HTMLSelectElement>('#ps-sub');
      if (!select || select.disabled || ![...select.options].some((o) => o.value === account && !o.disabled)) return;
      observer.disconnect();
      select.value = account;
      select.dispatchEvent(new Event('change', { bubbles: true }));
    }).observe(document.body, { childList: true, subtree: true, attributes: true });
    location.hash = '#/p/' + id + '/settings/agents';
  }, { id: project.id, account: SPARE });
  await expect(page.getByRole('combobox', { name: 'Lead subscription', ...exact })).toHaveValue(SPARE);
  await expect(page.getByRole('combobox', { name: 'Lead model', ...exact }).locator('option:enabled')).toHaveText(['Sonnet']);
});

composerTest('project settings use the selected account’s models and discard an incompatible effort', async ({ page, rig }) => {
  await openLead(page, rig, lead, [max, separate]);
  await expect(subscription(page)).toHaveText('Max');
  await page.evaluate((id) => { location.hash = '#/p/' + id + '/settings/agents'; }, project.id);
  const account = page.getByRole('combobox', { name: 'Lead subscription', ...exact });
  const model = page.getByRole('combobox', { name: 'Lead model', ...exact });
  await account.selectOption(SPARE);
  await expect(model.locator('option:enabled')).toHaveText(['Sonnet']);
  expect(rig.choices.calls).toHaveLength(0);
  await model.selectOption('sonnet');
  const picked = await call(rig.choices.calls, 0, 'The selected account and its model');
  expect(picked.body).toMatchObject({ agentId: lead.id, modelId: 'sonnet', signInId: SPARE });
  expect(picked.body.effortId).toBeUndefined();
  picked.reply({});
});

composerTest('a lead whose start was refused for its sign-in offers "Sign in on {machine}" in its composer', async ({ page, rig }) => {
  const refused: Agent = { ...lead, state: AgentState.FAILED, threadRevision: 1n, failure: { beforeStart: true, reason: AgentFailureReason.SIGNED_OUT } };
  await openLead(page, rig, refused, [max, team, spare]);
  const state = composer(page).locator('.composer-state');
  await expect(state).toContainText(lead.name + ' errored while starting.');
  // The failed lead keeps the Subscription menu, so the owner can pick another sign-in for its next start.
  await expect(subscription(page)).toHaveText('Max');
  await state.getByRole('button', { name: 'Sign in on Desk machine', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Sign in · Max', ...exact });
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('combobox', { name: 'Machine', ...exact }), 'The dialog opens on the machine of the refused start.').toHaveValue(desk.id);
});

composerTest('an account row of live usage is named after its sign-in', async ({ page, rig }) => {
  await page.goto(`${rig.websiteOrigin}/#/usage`);
  await expect.poll(() => rig.agents.attempts.length, { timeout: 20_000 }).toBe(1);
  rig.agents.attempts[0]!.send({ change: { case: 'all', value: { agents: [] } } });
  await expect.poll(() => rig.accounts.attempts.length, { timeout: 20_000 }).toBe(1);
  rig.accounts.attempts[0]!.send({ change: { case: 'all', value: { accounts: [
    { id: 'desk/claude', accountId: 'a'.repeat(64), runnerId: desk.id, harness: 'claude', signedIn: true, signInId: MAX, observedAt: ts(NOW - MIN) },
    { id: 'laptop/claude', accountId: 'b'.repeat(64), runnerId: laptop.id, harness: 'claude', signedIn: true, observedAt: ts(NOW - MIN) },
  ] } } });
  await expect.poll(() => rig.signIns.attempts.length, { timeout: 20_000 }).toBeGreaterThan(0);
  rig.signIns.attempts.at(-1)!.send({ change: { case: 'all', value: { signIns: [max, team, spare] } } });
  const names = page.locator('.usg-name');
  await expect(names).toHaveText(['Max', 'Laptop machine']);
});
