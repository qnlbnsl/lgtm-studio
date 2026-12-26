// A harness whose sign-in does not work says so where the owner chooses it, on an import that stopped, in the bell and on
// Home. The cases run at the width of a laptop and at 900 pixels, against a scripted server.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentFailureReason, AgentRole, AgentService, AgentState, HarnessDescriptionFailure, type AgentSchema, type HarnessChoiceSchema } from '@lgtm/api/agents';
import { ChatService } from '@lgtm/api/chats';
import { FileService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { ImportStatus, ProjectKind, ProjectService, type ProjectSchema } from '@lgtm/api/projects';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { SessionService } from '@lgtm/api/session';
import {
  RegistryCheckFailure, SignInAttemptState, SignInMachineState, SignInService, type SignInMachineSchema, type SignInSchema, type WatchSignInsResponseSchema,
} from '@lgtm/api/signins';
import { WorkService } from '@lgtm/api/work';
import { WorkflowService } from '@lgtm/api/workflows';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test } from './support/repository-server';

type SignIn = MessageInitShape<typeof SignInSchema>;
type Machine = Omit<MessageInitShape<typeof SignInMachineSchema>, '$typeName' | 'runnerId'>;
type AgentRow = MessageInitShape<typeof AgentSchema>;
type ProjectRow = MessageInitShape<typeof ProjectSchema>;
const exact = { exact: true };
const SHOTS = process.env.LGTM_SHOTS;
const CODEX = '11111111-1111-4111-8111-111111111111';
const CLAUDE = '22222222-2222-4222-8222-222222222222';
const SPARE = '44444444-4444-4444-8444-444444444444';
const both = [{ harness: 'codex', version: '1.0.0' }, { harness: 'claude', version: '2.4.1' }];
const studio = { id: 'studio', name: 'Studio machine', state: RunnerState.ONLINE, agentLimit: 6, workspace: '/checkouts', harnessesScanned: true, harnesses: both };
const laptop = { ...studio, id: 'laptop', name: 'Laptop machine' };
const repository = { id: 'shop', name: 'Shop', mainBranch: 'main', remote: 'github.com/acme/shop', folders: [{ id: 'folder', runnerId: studio.id, resolvedPath: '/checkouts/shop' }] };
const description = { signedIn: true, models: [{ id: 'best', label: 'Best', efforts: [{ id: 'high', label: 'High' }] }] };
const at = (minute: number) => timestampFromMs(Date.UTC(2026, 11, 25, 9, minute));

const works: Machine = { state: SignInMachineState.WORKS, preferred: true, checkedAt: at(1), description };
/** The machine confirmed the sign-in, and its list of models is on its way. */
const preparing = (minute: number, more: Omit<Machine, 'state'> = {}): Machine => ({ state: SignInMachineState.WORKS, preferred: true, checkedAt: at(minute), profilePending: true, ...more });
const doubtful: Machine = { ...works, refusedElsewhere: true };
const refused: Machine = { state: SignInMachineState.REFUSED, checkedAt: at(5), checkFailure: RegistryCheckFailure.AUTH_REQUIRED };
const codex = (here: Machine, there: Machine = works): SignIn => ({
  id: CODEX, harness: 'codex', registryId: 'codex-acp', name: 'Work', enabled: true, position: 0, addedAt: at(0), secretChangedAt: at(0),
  machines: [{ ...here, runnerId: studio.id }, { ...there, runnerId: laptop.id }],
});
const claudeWith = (here: Machine): SignIn => ({
  id: CLAUDE, harness: 'claude', registryId: 'claude-acp', name: 'Home', enabled: true, position: 0, machines: [{ ...here, runnerId: studio.id }],
});
const claude = claudeWith(works);
const spare = (here: Machine): SignIn => ({ ...codex(here), id: SPARE, name: 'Spare', position: 1 });
const importProject: ProjectRow = { id: 'import', name: 'Import Shop', kind: ProjectKind.IMPORT, repositoryId: repository.id, folderId: 'folder', runnerId: studio.id, leadAgentId: 'lead' };
const lead = (more: Omit<AgentRow, '$typeName'>): AgentRow => ({
  id: 'lead', projectId: 'import', name: 'Import lead', runnerId: studio.id, role: AgentRole.PROJECT_LEAD, harness: 'codex', signInId: CODEX, threadRevision: 1n, canResume: true, ...more,
});
const signInFailure = { state: AgentState.FAILED, failure: { reason: AgentFailureReason.ACCOUNT_CHANGED, beforeStart: true } };

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function servePeer(pageOrigin: string) {
  const state = {
    signIns: [codex(works), claude] as SignIn[], runners: [studio, laptop] as (typeof studio)[], projects: [] as ProjectRow[], agents: [] as AgentRow[],
    leads: ['codex', 'claude'], chats: false, imported: false, head: 'a'.repeat(40), workflows: [] as string[], choices: [] as MessageInitShape<typeof HarnessChoiceSchema>[],
    /** Why the start of the lead waits, and whether the list of the sign-ins can be read. */
    waits: '', signInsDown: false,
  };
  const signIns = controlledWatch<MessageInitShape<typeof WatchSignInsResponseSchema>>();
  const agentWatch = controlledWatch<any>();
  const check = controlledAgentUnary(SignInService.method.checkSignIn);
  const signIn = controlledAgentUnary(SignInService.method.startMachineSignIn);
  const update = controlledAgentUnary(SignInService.method.updateSignIn);
  const createProject = controlledAgentUnary(ProjectService.method.createProject);
  const resume = controlledAgentUnary(AgentService.method.resumeAgent);
  const actions: any[] = [];
  let answer: (() => ConnectError | string) | undefined;
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService, AgentService, WorkService, SignInService, FileService, WorkflowService, ...(state.chats ? [ChatService] : [])].map((x) => x.typeName),
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: state.runners } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: state.projects } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: state.agents } } };
      yield* agentWatch.read(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: state.choices } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
      if (state.signInsDown) throw new ConnectError('The list is not available.', Code.Unavailable);
      yield { change: { case: 'all', value: { signIns: state.signIns } } };
      yield* signIns.read(signal);
    });
    router.rpc(FileService.method.repositorySetup, (body) => {
      const reply = { directImport: true, inventory: { head: state.head, branch: 'main', setupRead: RepositorySetupRead.MISSING, studioWorkflows: state.workflows.map((path) => ({ path })) }, importLeadHarnesses: state.leads,
        ...(state.imported && { state: 'ready', summary: 'The shop.' }) };
      if (!body.action) return reply;
      actions.push(body);
      const result = answer?.();
      if (result instanceof ConnectError) throw result;
      return { ...reply, activeImportProjectId: result ?? '' };
    });
    router.rpc(WorkflowService.method.listDefinitions, () => ({}));
    router.rpc(WorkflowService.method.watchWorkflowRun, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runs: [{ id: 'run', projectId: 'import', queue: state.waits ? [{ id: 'waiting', agent: 'lead', reason: state.waits }] : [] }] } } };
      await untilAborted(signal);
    });
    router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { stages: [{ id: 'import', phaseId: 'define' }] } } };
      await untilAborted(signal);
    });
    for (const method of ['watchSprints', 'watchTasks', 'watchTeams', 'watchChannels', 'watchPosts'] as const) controlledAgentWatch(WorkService.method[method]).register(router);
    controlledAgentWatch(AgentService.method.watchThread).register(router);
    router.rpc(ChatService.method.listChats, () => ({ chats: [] }));
    router.rpc(ProjectService.method.listSessionBackups, () => ({ backups: [] }));
    for (const call of [check, signIn, update, createProject, resume]) call.register(router);
  } });
  return {
    state, check, signIn, update, createProject, resume, actions, origin: server.origin, close: server.stop,
    onStart(next: () => ConnectError | string) { answer = next; },
    /** Ends the list of the sign-ins. It stays away until `restoreSignIns`. */
    dropSignIns() { state.signInsDown = true; signIns.attempts.at(-1)!.send('end'); },
    restoreSignIns() { state.signInsDown = false; },
    saveSignIn(row: SignIn) {
      state.signIns = state.signIns.map((x) => (x.id === row.id ? row : x));
      signIns.attempts.at(-1)!.send({ change: { case: 'saved', value: row } });
    },
    saveAgent(row: AgentRow) { state.agents = [row]; agentWatch.attempts.at(-1)!.send({ change: { case: 'saved', value: row } }); },
  };
}
type Peer = Awaited<ReturnType<typeof servePeer>> & { web: string };
const noticeTest = test.extend<{ peer: Peer }>({
  peer: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const peer = await servePeer(web.origin);
      try {
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ ...peer, web: web.origin });
      } finally { await peer.close(); }
    } finally { await web.stop(); }
  },
});
noticeTest.use({ ignoreHTTPSErrors: true });

const panel = (page: Page) => page.locator('[data-start-import]');
const start = (page: Page) => panel(page).getByRole('button', { name: 'Start importing', ...exact });
const choice = (page: Page) => panel(page).getByLabel('Import lead', exact);
const notice = (page: Page, standing: string) => page.locator(`[data-standing="${standing}"]`);
const status = (page: Page) => page.locator('.ic-status');
const overflow = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

for (const width of [1440, 900]) noticeTest.describe(`${width} pixels`, () => {
  noticeTest.beforeEach(async ({ page }, info) => {
    noticeTest.skip(info.project.name !== 'desktop', 'The cases set their own width.');
    await page.setViewportSize({ width, height: 900 });
  });
  const shot = async (page: Page, name: string) => {
    expect(await overflow(page), 'The page does not scroll sideways.').toBeLessThanOrEqual(0);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}-${width}.png`, animations: 'disabled' });
  };

  noticeTest('a refused sign-in holds the import at the choice, and the sign-in there releases it', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused), claudeWith(refused)];
    await page.goto(peer.web + '/#/r/shop');
    const refusal = panel(page).locator('[data-standing="refused"]');
    await expect(refusal).toContainText('Codex sign-in refused on Studio machine');
    await expect(choice(page)).toHaveValue('codex');
    await expect(choice(page).locator('option')).toHaveText(['Codex · Sign-in refused', 'Claude Code · Sign-in refused']);
    await expect(start(page)).toBeDisabled();
    await shot(page, 'start-refused');

    // Another harness of the order leads without the owner, so it releases the start at once.
    peer.saveSignIn(claude);
    await expect(choice(page)).toHaveValue('claude');
    await expect(start(page)).toBeEnabled();
    await expect(page.locator('[data-import-lead] [data-standing]')).toHaveCount(0);
    await choice(page).selectOption('codex');
    await expect(start(page)).toBeDisabled();

    await panel(page).getByRole('button', { name: 'Sign in on Studio machine', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'Sign in to Codex', ...exact });
    await expect(dialog.getByRole('combobox', { name: 'Machine', ...exact })).toHaveValue(studio.id);
    await dialog.getByRole('button', { name: 'Sign in', ...exact }).click();
    await expect.poll(() => peer.signIn.calls.length).toBe(1);
    expect(peer.signIn.calls[0]!.body).toMatchObject({ signInId: CODEX, runnerId: studio.id });
    const attempt = '33333333-3333-4333-8333-333333333333';
    peer.signIn.calls[0]!.reply({ attemptId: attempt });
    peer.saveSignIn({ ...codex({ ...works, checkedAt: at(9) }), secretChangedAt: at(9), attempt: { id: attempt, runnerId: studio.id, state: SignInAttemptState.SIGNED_IN } });
    await dialog.getByRole('button', { name: 'Done', ...exact }).click();
    await expect(refusal).toHaveCount(0);
    await expect(choice(page), 'The choice of the owner stays.').toHaveValue('codex');
    peer.onStart(() => new ConnectError('Codex is signed out on Studio machine. The provider refused the sign-in Work.', Code.FailedPrecondition));
    await start(page).click();
    await expect.poll(() => peer.actions.length).toBe(1);
    expect(peer.actions[0]).toMatchObject({ action: 'start_import', importLead: { harness: 'codex' } });
    // The server decides last, and the page shows its reason where the owner pressed Start.
    await expect(panel(page).getByRole('alert')).toContainText('Codex is signed out on Studio machine.');
    await shot(page, 'start-server-refused');
  });

  for (const outcome of ['works', 'refused'] as const) noticeTest(`a sign-in that another machine refused is checked here first, and it ${outcome === 'works' ? 'works' : 'is refused'}`, async ({ page, peer }) => {
    peer.state.signIns = [codex(doubtful, refused), claudeWith(refused)];
    await page.goto(peer.web + '/#/r/shop');
    await expect(notice(page, 'checking').first()).toContainText('Checking Codex sign-in on Studio machine…');
    await expect(start(page)).toBeDisabled();
    await expect.poll(() => peer.check.calls.length).toBe(1);
    expect(peer.check.calls[0]!.body).toMatchObject({ signInId: CODEX, runnerId: studio.id });
    if (outcome === 'works') await shot(page, 'start-checking');
    peer.check.calls[0]!.reply({});
    peer.saveSignIn(outcome === 'works' ? codex({ ...works, checkedAt: at(9) }, refused) : codex({ ...refused, checkedAt: at(9) }, refused));
    if (outcome === 'works') {
      await expect(start(page)).toBeEnabled();
      await expect(page.locator('[data-import-lead] [data-standing]')).toHaveCount(0);
      await shot(page, 'start-works');
    } else {
      await expect(notice(page, 'refused').first()).toBeVisible();
      await expect(start(page)).toBeDisabled();
    }
    expect(peer.check.calls, 'The machine is asked once.').toHaveLength(1);
    expect(peer.actions).toHaveLength(0);
  });

  noticeTest('a machine that does not answer holds the import for 30 seconds, and the import then waits for the answer', async ({ page, peer }) => {
    peer.state.signIns = [codex(doubtful, refused), claude];
    await page.clock.install();
    await page.goto(peer.web + '/#/r/shop');
    await expect.poll(() => peer.check.calls.length).toBe(1);
    peer.check.calls[0]!.reply({});
    await expect(start(page)).toBeDisabled();
    await page.clock.runFor(31_000);
    await expect(notice(page, 'checking').first()).toContainText('Checking Codex sign-in on Studio machine…');
    await expect(panel(page).getByText('Check again', exact)).toHaveCount(0);
    await expect(start(page)).toBeEnabled();
    await shot(page, 'start-no-answer');
    peer.onStart(() => 'import');
    await start(page).click();
    await expect.poll(() => peer.actions.length).toBe(1);
  });

  noticeTest('renewal keeps the check open and turning the account off ends it', async ({ page, peer }) => {
    peer.state.leads = ['codex'];
    peer.state.signIns = [codex(doubtful, refused), { ...spare(refused), enabled: false }];
    await page.goto(peer.web + '/#/r/shop');
    const lead = panel(page).locator('[data-import-lead]');
    const again = lead.getByRole('button', { name: 'Check again', ...exact });
    await expect.poll(() => peer.check.calls.length).toBe(1);
    peer.check.calls[0]!.reply({});
    await expect(lead).toContainText('Checking Codex sign-in Work');
    // The changed name confirms that the page has processed the renewal frame.
    const renewed = { ...codex({ state: SignInMachineState.NOT_CHECKED }), name: 'Personal', secretChangedAt: at(2) };
    peer.saveSignIn(renewed);
    await expect(lead).toContainText('Checking Codex sign-in Personal');
    await expect(again).toHaveCount(0);
    peer.saveSignIn({ ...renewed, enabled: false });
    await expect(lead.locator('[data-standing]')).toHaveCount(0);
    peer.saveSignIn(renewed);
    await expect(again).toBeEnabled();
    expect(peer.check.calls).toHaveLength(1);
  });

  noticeTest('a slow check releases the start, expires and can be tried again', async ({ page, peer }) => {
    await page.emulateMedia({ colorScheme: 'dark' });
    peer.state.runners = [{ ...studio, name: 'buildserver' }];
    peer.state.signIns = [codex({ state: SignInMachineState.NOT_CHECKED })];
    peer.state.leads = ['codex'];
    await page.clock.install();
    await page.goto(peer.web + '/#/r/shop');
    await expect.poll(() => peer.check.calls.length).toBe(1);
    peer.check.calls[0]!.reply({});
    await expect(start(page)).toBeDisabled();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    const again = panel(page).getByRole('button', { name: 'Check again', ...exact });
    const text = panel(page).locator('[data-standing] .grow');
    await page.clock.fastForward(125_000);
    await expect(start(page)).toBeEnabled();
    await expect(text).toHaveText('Checking Codex sign-in on buildserver…');
    await expect(again).toHaveCount(0);
    await shot(page, 'checking');
    await page.clock.fastForward(176_000);
    await expect(text).toHaveText('Codex sign-in on buildserver not checked yet');
    await expect(again).toBeEnabled();
    await shot(page, 'unknown');
    await again.click();
    await expect.poll(() => peer.check.calls.length).toBe(2);
    peer.check.calls[1]!.reply({});
    await expect(again).toHaveCount(0);
    await expect(start(page)).toBeEnabled();
    peer.saveSignIn(codex({ ...refused, checkFailure: RegistryCheckFailure.RUNTIME }));
    await expect(text).toHaveText('Codex sign-in check errored on buildserver. The runner could not prepare the harness runtime.');
    await shot(page, 'errored');
    await again.click();
    await expect.poll(() => peer.check.calls.length).toBe(3);
    peer.check.calls[2]!.reply({});
    peer.saveSignIn(codex({ ...refused, checkedAt: at(8) }));
    await expect(text).toHaveText('Codex sign-in refused on buildserver');
    await expect(start(page)).toBeDisabled();
    await shot(page, 'refused');
  });

  noticeTest('the start names the refused account when there are two accounts of the same harness', async ({ page, peer }) => {
    await page.emulateMedia({ colorScheme: 'dark' });
    peer.state.runners = [{ ...studio, name: 'buildserver' }];
    peer.state.signIns = [codex(refused), spare(refused)];
    peer.state.leads = ['codex'];
    await page.goto(peer.web + '/#/r/shop');
    await expect(panel(page).locator('[data-standing] .grow')).toHaveText('Codex sign-in Work refused on buildserver');
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await shot(page, 'two-accounts');
  });

  noticeTest('several checks after each other hold the import for 30 seconds in total', async ({ page, peer }) => {
    // The machine never checked the sign-in. It then confirms it, and it fails to list its models again and again.
    peer.state.signIns = [codex({ state: SignInMachineState.NOT_CHECKED }, works), claudeWith(refused)];
    await page.clock.install();
    await page.goto(peer.web + '/#/r/shop');
    await expect(notice(page, 'checking').first()).toBeVisible();
    await expect(start(page)).toBeDisabled();
    for (const [i, here] of [preparing(2), preparing(3), preparing(4)].entries()) {
      await page.clock.runFor(8_000);
      peer.saveSignIn(codex(here, works));
      await expect(notice(page, 'checking').first(), `The answer ${i + 1} is no end of the wait.`).toBeVisible();
      await expect(start(page)).toBeDisabled();
    }
    await page.clock.runFor(8_000);
    await expect(start(page)).toBeEnabled();
    await expect(notice(page, 'checking').first()).toBeVisible();
    expect(peer.check.calls).toHaveLength(1);
    peer.saveSignIn(codex(preparing(5, { profilePending: false }), works));
    await expect(notice(page, 'unknown').first()).toBeVisible();
    await page.clock.runFor(1_000);
    await expect(start(page), 'Another answer does not begin another wait.').toBeEnabled();
    peer.saveSignIn(codex({ ...works, checkedAt: at(6) }, works));
    await expect(page.locator('[data-import-lead] [data-standing]')).toHaveCount(0);
    await expect(start(page)).toBeEnabled();
  });

  noticeTest('a second harness that takes over after a refusal gets no second 30 seconds', async ({ page, peer }) => {
    peer.state.signIns = [codex(doubtful, refused), claudeWith({ state: SignInMachineState.NOT_CHECKED })];
    await page.clock.install();
    await page.goto(peer.web + '/#/r/shop');
    await expect(notice(page, 'checking').first()).toContainText('Checking Codex sign-in on Studio machine…');
    await expect(start(page)).toBeDisabled();
    await page.clock.runFor(27_000);
    await expect(start(page)).toBeDisabled();
    peer.saveSignIn(codex(refused, refused));
    await expect(choice(page)).toHaveValue('claude');
    await expect(notice(page, 'checking').first()).toContainText('Checking Claude Code sign-in on Studio machine…');
    await expect.poll(() => peer.check.calls.map((x) => (x.body as { signInId: string }).signInId)).toEqual([CODEX, CLAUDE]);
    await page.clock.runFor(4_000);
    await expect(start(page), 'The wait ends 30 seconds after it began.').toBeEnabled();
    await page.clock.runFor(1_000);
    await expect(start(page)).toBeEnabled();
    peer.onStart(() => 'import');
    await start(page).click();
    await expect.poll(() => peer.actions.length).toBe(1);
    expect(peer.actions[0].importLead).toBeUndefined();
  });

  noticeTest('the harness, the triggers and the text stay after a refused start, and the retry sends them', async ({ page, peer }) => {
    peer.state.leads = ['claude', 'codex'];
    peer.state.workflows = ['.github/workflows/check.yml'];
    await page.goto(peer.web + '/#/r/shop');
    await expect(choice(page)).toHaveValue('claude');
    await choice(page).selectOption('codex');
    await panel(page).getByRole('button', { name: 'Add trigger', ...exact }).click();
    await panel(page).getByLabel('Studio event', exact).selectOption({ label: 'Review finished' });
    // The conversation stands beside the panel only at the width of a laptop.
    const message = page.locator('section.mc-talk[aria-label="Repository agent"]').getByLabel('Message', exact);
    if (width === 1440) await message.fill('How is it tested?');
    const kept = async () => {
      await expect(choice(page)).toHaveValue('codex');
      await expect(panel(page).getByLabel('Studio event', exact)).toHaveValue('studio:review_finished');
      if (width === 1440) await expect(message).toHaveValue('How is it tested?');
    };

    // The server knows of a refusal that the page has not seen. The page scans the repository again.
    const refusal = 'Codex is signed out on Studio machine. The provider refused the sign-in Work.';
    peer.onStart(() => { peer.saveSignIn(codex(refused)); return new ConnectError(refusal, Code.FailedPrecondition); });
    await start(page).click();
    await expect(panel(page).locator('[data-standing="refused"]')).toContainText('Codex sign-in refused on Studio machine');
    await expect(start(page)).toHaveText('Start importing');
    await expect(panel(page).getByText(refusal), 'The server and the notice describe the same refusal.').toHaveCount(0);
    await kept();
    await shot(page, 'start-kept-after-refusal');

    // The list of the sign-ins goes away and comes back with a sign-in that works.
    peer.dropSignIns();
    await page.waitForTimeout(700);
    await kept();
    await expect(start(page)).toBeDisabled();
    peer.state.signIns = [codex({ ...works, checkedAt: at(9) }), claude];
    peer.restoreSignIns();
    await expect(start(page)).toBeEnabled({ timeout: 15_000 });
    await expect(panel(page).getByRole('alert')).toHaveCount(0);
    await kept();

    // Another page of the repository and a commit that arrives keep them as well.
    peer.state.head = 'b'.repeat(40);
    await page.goto(peer.web + '/#/projects');
    await page.goto(peer.web + '/#/r/shop');
    await expect(choice(page)).toHaveValue('codex');
    await expect(panel(page).getByLabel('Studio event', exact)).toHaveValue('studio:review_finished');
    peer.onStart(() => 'import');
    await start(page).click();
    await expect.poll(() => peer.actions.length).toBe(2);
    for (const sent of peer.actions) expect(sent).toMatchObject({ action: 'start_import', importLead: { harness: 'codex' },
      actionTriggers: [{ event: 'studio:review_finished', workflow: '.github/workflows/check.yml' }] });
    expect(peer.actions[1].head).toBe('b'.repeat(40));
  });

  noticeTest('the import lead that the owner did not choose is not sent', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused), claude];
    await page.goto(peer.web + '/#/r/shop');
    await expect(choice(page), 'The first harness that can lead is shown.').toHaveValue('claude');
    await expect(choice(page).locator('option')).toHaveText(['Codex · Sign-in refused', 'Claude Code']);
    peer.onStart(() => 'import');
    await start(page).click();
    await expect.poll(() => peer.actions.length).toBe(1);
    expect(peer.actions[0].importLead).toBeUndefined();
  });

  noticeTest('another sign-in of the harness that works holds nothing', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused), spare(works), claudeWith(refused)];
    await page.goto(peer.web + '/#/r/shop');
    await expect(choice(page)).toHaveValue('codex');
    await expect(choice(page).locator('option')).toHaveText(['Codex', 'Claude Code · Sign-in refused']);
    await expect(start(page)).toBeEnabled();
    await expect(page.locator('[data-import-lead] [data-standing]')).toHaveCount(0);

    peer.state.projects = [importProject];
    peer.state.agents = [lead(signInFailure)];
    await page.goto(peer.web + '/#/projects');
    await page.reload();
    await page.goto(peer.web + '/#/p/import/center');
    await expect(status(page)).toContainText('The Codex sign-in Spare works on Studio machine.');
    await expect(status(page).getByRole('button', { name: 'Resume', ...exact })).toBeEnabled();
    await shot(page, 'stopped-second-account');
  });

  noticeTest('a harness that says it is signed out needs a sign-in, also without one in Studio', async ({ page, peer }) => {
    peer.state.signIns = [];
    peer.state.leads = ['codex'];
    peer.state.choices = [{ id: 'choice', runnerId: studio.id, harness: 'codex', result: { case: 'failure', value: HarnessDescriptionFailure.SIGNED_OUT } }];
    await page.goto(peer.web + '/#/r/shop');
    await expect(notice(page, 'signed_out').first()).toHaveText(/^Codex is signed out on Studio machine\./);
    await expect(start(page)).toBeDisabled();
    await panel(page).getByRole('button', { name: 'Sign in on Studio machine', ...exact }).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await page.keyboard.press('Escape');

    peer.state.projects = [importProject];
    peer.state.agents = [lead({ ...signInFailure, signInId: undefined, canResume: false })];
    await page.goto(peer.web + '/#/projects');
    await page.reload();
    await page.goto(peer.web + '/#/p/import/center');
    await expect(status(page)).toContainText('Codex is signed out on Studio machine.');
    await expect(status(page)).not.toContainText('works on');
    await expect(status(page).getByRole('button', { name: 'Sign in on Studio machine', ...exact })).toHaveClass(/primary/);
    await expect(status(page).getByRole('button', { name: 'Resume', ...exact })).toBeDisabled();
  });

  noticeTest('an import that waits for the answer about its sign-in says so, and names the refusal', async ({ page, peer }) => {
    peer.state.signIns = [codex(doubtful, refused)];
    peer.state.projects = [importProject];
    peer.state.agents = [lead({ state: AgentState.STARTING })];
    peer.state.waits = 'The sign-in Work is being checked on Studio machine.';
    await page.goto(peer.web + '/#/p/import/center');
    await expect(status(page)).toHaveText('Import waits · The sign-in Work is being checked on Studio machine.');
    await shot(page, 'waits');
    peer.saveSignIn(codex(refused, refused));
    peer.saveAgent(lead({ state: AgentState.FAILED, failure: { reason: AgentFailureReason.SIGNED_OUT, beforeStart: true } }));
    await expect(status(page)).toContainText('Import stopped · Codex sign-in refused on Studio machine');
    await expect(status(page).getByRole('button', { name: 'Sign in on Studio machine', ...exact })).toBeEnabled();
    await expect(status(page).getByRole('button', { name: 'Resume', ...exact })).toBeVisible();
    await shot(page, 'waited-refused');
  });

  noticeTest('an import that stopped for its sign-in names it, and Resume follows the sign-in', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused, refused)];
    peer.state.projects = [importProject];
    peer.state.agents = [lead({ ...signInFailure, canResume: false })];
    await page.goto(peer.web + '/#/p/import/center');
    await expect(status(page)).toContainText('Import stopped · Codex sign-in refused on Studio machine');
    const signIn = status(page).getByRole('button', { name: 'Sign in on Studio machine', ...exact });
    const resume = status(page).getByRole('button', { name: 'Resume', ...exact });
    await expect(signIn).toHaveClass(/primary/);
    await expect(resume).toBeDisabled();
    await shot(page, 'stopped-refused');

    await signIn.click();
    await expect(page.getByRole('dialog', { name: 'Sign in to Codex', ...exact })).toBeVisible();
    await page.keyboard.press('Escape');
    peer.saveSignIn({ ...codex({ ...works, checkedAt: at(9) }, { ...works, checkedAt: at(9) }), secretChangedAt: at(9) });
    peer.saveAgent(lead(signInFailure));
    await expect(status(page)).toContainText('The Codex sign-in Work works on Studio machine.');
    await expect(signIn).toHaveCount(0);
    await expect(resume).toHaveClass(/primary/);
    await shot(page, 'stopped-signed-in');
    await resume.click();
    await expect.poll(() => peer.resume.calls.length).toBe(1);
    expect(peer.resume.calls[0]!.body).toMatchObject({ agentId: 'lead' });
    peer.resume.calls[0]!.reply({ turn: 2n });
    peer.saveAgent(lead({ state: AgentState.WORKING }));
    await expect(status(page)).toHaveText('Import in progress');
  });

  noticeTest('Resume of a stopped import is offered whenever the server accepts it', async ({ page, peer }) => {
    // The page knows only refusals and an answer that is on its way. The server knows what the lead would really use.
    peer.state.projects = [importProject];
    peer.state.agents = [lead(signInFailure)];
    const resume = status(page).getByRole('button', { name: 'Resume', ...exact });
    for (const row of [codex(refused, refused), codex(doubtful, refused)]) {
      peer.state.signIns = [row];
      await page.goto(peer.web + '/#/projects');
      await page.reload();
      await page.goto(peer.web + '/#/p/import/center');
      await expect(status(page).getByRole('button').first()).toBeVisible();
      await expect(resume).toBeEnabled();
    }
    peer.saveAgent(lead({ ...signInFailure, canResume: false }));
    await expect(resume).toBeDisabled();
    peer.saveAgent(lead(signInFailure));
    await resume.click();
    await expect.poll(() => peer.resume.calls.length).toBe(1);
  });

  noticeTest('an import that stopped for another reason names the reason and the machine', async ({ page, peer }) => {
    peer.state.projects = [importProject];
    peer.state.agents = [lead({ state: AgentState.FAILED, failure: { reason: AgentFailureReason.MEMORY_LIMIT } })];
    await page.goto(peer.web + '/#/p/import/center');
    await expect(status(page)).toContainText('Import stopped · Studio machine: ');
    await expect(status(page)).toContainText(/memory/i);
    await expect(status(page).getByRole('button', { name: 'Resume', ...exact })).toHaveClass(/primary/);
    await expect(status(page).getByRole('button', { name: 'Resume', ...exact })).toBeEnabled();
    await expect(status(page).getByRole('button', { name: /^Sign in/ })).toHaveCount(0);
    await shot(page, 'stopped-other');
  });

  noticeTest('a refused sign-in is one entry in the bell and on Home, opens Harnesses there, and goes away', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused, refused), claude];
    peer.state.projects = [importProject];
    peer.state.agents = [lead(signInFailure)];
    await page.goto(peer.web + '/#/');
    const text = 'Codex is signed out on Studio machine, Laptop machine';
    const row = page.locator('tr').filter({ hasText: text });
    await expect(row).toHaveCount(1);
    await shot(page, 'home');
    const bell = page.getByRole('button', { name: /1 refused sign-in/ });
    await bell.click();
    const entry = page.getByRole('menuitem').filter({ hasText: text });
    await expect(entry).toHaveCount(1);
    await shot(page, 'bell');
    await entry.click();
    await expect(page).toHaveURL(new RegExp(`#/harnesses\\?sign-in=${CODEX}&machine=studio`));
    await expect(page.locator('li[aria-current="true"]')).toContainText('Studio machine');
    await expect(page.locator('li[aria-current="true"]')).toBeInViewport();
    await shot(page, 'harnesses');

    peer.saveSignIn({ ...codex({ ...works, checkedAt: at(9) }, { ...works, checkedAt: at(9) }), secretChangedAt: at(9) });
    await expect(bell).toHaveCount(0);
    await page.goto(peer.web + '/#/');
    await expect(page.locator('h1').first()).toBeVisible();
    await expect(row).toHaveCount(0);
  });

  noticeTest('a machine without the harness has no entry about its sign-in', async ({ page, peer }) => {
    peer.state.runners = [studio, { ...laptop, harnesses: [both[1]!] }];
    peer.state.signIns = [codex(works, refused), claudeWith(refused)];
    await page.goto(peer.web + '/#/');
    await expect(page.locator('tr').filter({ hasText: 'Claude Code is signed out on Studio machine' })).toHaveCount(1);
    await expect(page.locator('tr').filter({ hasText: 'Codex is signed out' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: /1 refused sign-in/ })).toBeVisible();
  });

  noticeTest('New project holds a refused harness and keeps the text of the owner through the sign-in', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused, refused)];
    await page.goto(peer.web + '/#/');
    await page.getByRole('button', { name: 'Fold the sidebar', ...exact }).click();
    await page.getByRole('button', { name: 'New project', ...exact }).click();
    const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
    await dialog.locator('textarea').first().fill('Add a wishlist to the shop.');
    await expect(dialog.locator('[data-standing="refused"]')).toBeVisible();
    await shot(page, 'new-project');
    await dialog.getByRole('button', { name: 'Sign in on Studio machine', ...exact }).click();
    await expect(page.getByRole('dialog', { name: 'Sign in to Codex', ...exact })).toBeVisible();
    await page.getByRole('button', { name: 'Cancel', ...exact }).click();
    await expect(dialog.locator('textarea').first()).toHaveValue('Add a wishlist to the shop.');
    expect(peer.createProject.calls).toHaveLength(0);
  });

  for (const place of ['a new project', 'the repository agent'] as const) noticeTest(`${place} keeps the account that the owner picked`, async ({ page, peer }) => {
    peer.state.signIns = [codex(works), spare(works)];
    peer.state.leads = [];
    await page.clock.install();
    await page.goto(peer.web + '/#/r/shop');
    const project = place === 'a new project';
    let box = page.locator('section.mc-talk[aria-label="Repository agent"]');
    if (project) {
      await page.getByRole('button', { name: 'Fold the sidebar', ...exact }).click();
      await page.getByRole('button', { name: 'New project', ...exact }).click();
      box = page.getByRole('dialog', { name: 'New project', ...exact });
      await box.getByRole('button', { name: 'Work (Account)', ...exact }).click();
      await page.getByRole('menuitemradio', { name: 'Spare', ...exact }).click();
    } else {
      await expect(start(page)).toBeVisible();
      const show = page.getByRole('button', { name: 'Show the conversation with the repository agent', ...exact });
      if (await show.count()) await show.click();
      await box.getByRole('button', { name: 'Settings', ...exact }).click();
      await box.getByLabel('Subscription', exact).selectOption({ label: 'Spare' });
    }
    await box.locator('textarea').first().fill('How is it tested?');
    const send = box.getByRole('button', { name: project ? 'Create project' : 'Send', ...exact });
    const named = () => project ? expect(box.getByRole('button', { name: 'Spare (Account)', ...exact })).toBeVisible()
      : expect(box.getByLabel('Subscription', exact).locator('option:checked')).toHaveText('Spare');
    await expect(send).toBeEnabled();

    // Work stays usable all the time, and it never takes the place of Spare.
    peer.saveSignIn(spare({ ...refused, checkedAt: at(6) }));
    await expect(box.locator('[data-standing="refused"]')).toContainText('Codex sign-in Spare refused on Studio machine');
    await named();
    await expect(send).toBeDisabled();
    await shot(page, (project ? 'new-project' : 'repository-agent') + '-picked-refused');
    await box.getByRole('button', { name: 'Sign in on Studio machine', ...exact }).click();
    await expect(page.getByRole('dialog', { name: 'Sign in to Codex', ...exact })).toBeVisible();
    await page.getByRole('button', { name: 'Cancel', ...exact }).click();
    await named();

    peer.saveSignIn({ ...spare(works), enabled: false });
    await expect(box.locator('[data-standing="off"]')).toContainText('The sign-in Spare is turned off.');
    await named();
    await expect(send).toBeDisabled();
    await shot(page, (project ? 'new-project' : 'repository-agent') + '-picked-off');
    await box.getByRole('button', { name: 'Turn on', ...exact }).click();
    await expect.poll(() => peer.update.calls.length).toBe(1);
    expect(peer.update.calls[0]!.body).toMatchObject({ signInId: SPARE, enabled: true });
    peer.update.calls[0]!.reply({});

    peer.saveSignIn(spare({ state: SignInMachineState.NOT_CHECKED }));
    await expect(box.locator('[data-standing="checking"]')).toContainText('Checking Codex sign-in Spare on Studio machine…');
    await named();
    await expect(send).toBeDisabled();
    await page.clock.runFor(31_000);
    await expect(send).toBeEnabled();
    await send.click();
    await expect.poll(() => peer.createProject.calls.length).toBe(1);
    const sent = peer.createProject.calls[0]!.body;
    expect(sent).toMatchObject({ harness: 'codex', signInId: SPARE });
    expect(sent.signInPreferred ?? false).toBe(false);
  });

  for (const place of ['a new project', 'the repository agent'] as const) noticeTest(`${place} starts without the answer about its sign-in and leaves the model to the server`, async ({ page, peer }) => {
    peer.state.signIns = [codex({ state: SignInMachineState.NOT_CHECKED }, works)];
    peer.state.leads = [];
    await page.clock.install();
    await page.goto(peer.web + '/#/r/shop');
    let box = page.locator('section.mc-talk[aria-label="Repository agent"]');
    if (place === 'a new project') {
      await page.getByRole('button', { name: 'Fold the sidebar', ...exact }).click();
      await page.getByRole('button', { name: 'New project', ...exact }).click();
      box = page.getByRole('dialog', { name: 'New project', ...exact });
    } else {
      await expect(start(page)).toBeVisible();
      const show = page.getByRole('button', { name: 'Show the conversation with the repository agent', ...exact });
      if (await show.count()) await show.click();
    }
    await box.locator('textarea').first().fill('How is it tested?');
    const send = box.getByRole('button', { name: place === 'a new project' ? 'Create project' : 'Send', ...exact });
    await expect(box.locator('[data-standing="checking"]')).toBeVisible();
    await expect(send).toBeDisabled();
    await page.clock.runFor(31_000);
    await expect(box.locator('[data-standing="checking"]')).toBeVisible();
    await expect(send).toBeEnabled();
    await send.click();
    await expect.poll(() => peer.createProject.calls.length).toBe(1);
    const sent = peer.createProject.calls[0]!.body;
    expect(sent).toMatchObject({ harness: 'codex', signInId: CODEX, signInPreferred: true, goal: 'How is it tested?' });
    expect([sent.modelId, sent.effortId]).toEqual([undefined, undefined]);
    peer.createProject.calls[0]!.reply({ projectId: 'new', leadAgentId: 'new-lead' });
  });

  noticeTest('another import from the settings of the repository has the same choice', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused, refused), claudeWith(refused)];
    peer.state.imported = true;
    peer.state.projects = [{ ...importProject, importStatus: ImportStatus.COMPLETE }];
    peer.state.agents = [lead({ state: AgentState.STOPPED })];
    await page.goto(peer.web + '/#/r/shop/settings/import');
    const settings = page.locator('[data-import-lead]');
    await expect(settings.locator('[data-standing="refused"]')).toBeVisible();
    const again = page.getByRole('button', { name: 'Start importing', ...exact });
    await expect(again).toBeDisabled();
    await settings.scrollIntoViewIfNeeded();
    await shot(page, 'settings-refused');
    peer.saveSignIn(claude);
    await expect(settings.getByLabel('Import lead', exact)).toHaveValue('claude');
    await expect(again).toBeEnabled();
    // A choice of the owner stays over a new scan of a later commit.
    await settings.getByLabel('Import lead', exact).selectOption('codex');
    await expect(again).toBeDisabled();
    peer.state.head = 'b'.repeat(40);
    await page.getByRole('button', { name: 'Refresh scan', ...exact }).click();
    await expect(page.getByRole('button', { name: 'Refresh scan', ...exact })).toBeEnabled();
    await expect(settings.getByLabel('Import lead', exact)).toHaveValue('codex');
    await settings.getByLabel('Import lead', exact).selectOption('claude');
    await expect(again).toBeEnabled();
    peer.onStart(() => 'import');
    await again.click();
    await expect.poll(() => peer.actions.length).toBe(1);
    expect(peer.actions[0]).toMatchObject({ action: 'start_import', importLead: { harness: 'claude' } });
  });

  noticeTest('the repository agent holds a refused harness and keeps the first message', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused, refused)];
    peer.state.leads = [];
    await page.goto(peer.web + '/#/r/shop');
    const column = page.locator('section.mc-talk[aria-label="Repository agent"]');
    const show = page.getByRole('button', { name: 'Show the conversation with the repository agent', ...exact });
    // The list of import leads is empty here, so the import shows no choice and the server decides alone.
    await expect(start(page)).toBeEnabled();
    await expect(choice(page)).toHaveCount(0);
    if (await show.count()) await show.click();
    await column.getByLabel('Message', exact).fill('How is it tested?');
    await expect(column.locator('[data-standing="refused"]')).toBeVisible();
    await expect(column.getByRole('button', { name: 'Send', ...exact })).toBeDisabled();
    await shot(page, 'repository-agent');
    peer.saveSignIn({ ...codex({ ...works, checkedAt: at(9) }), secretChangedAt: at(9) });
    await expect(column.locator('[data-standing]')).toHaveCount(0);
    await expect(column.getByLabel('Message', exact)).toHaveValue('How is it tested?');
    await expect(column.getByRole('button', { name: 'Send', ...exact })).toBeEnabled();
  });

  noticeTest('the global chat holds a refused harness and starts after the sign-in', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused, refused)];
    peer.state.chats = true;
    await page.goto(peer.web + '/#/projects');
    await page.getByRole('button', { name: 'Open Studio chat' }).click();
    await expect(notice(page, 'refused')).toBeVisible();
    await shot(page, 'global-chat');
    peer.saveSignIn({ ...codex({ ...works, checkedAt: at(9) }), secretChangedAt: at(9) });
    await expect(notice(page, 'refused')).toHaveCount(0);
  });
});
