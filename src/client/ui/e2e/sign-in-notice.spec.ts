// A harness whose sign-in does not work says so where the owner chooses it, on an import that stopped, in the bell and on
// Home. The cases run at the width of a laptop and at 900 pixels, against a scripted server.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentFailureReason, AgentRole, AgentService, AgentState, type AgentSchema } from '@lgtm/api/agents';
import { ChatService } from '@lgtm/api/chats';
import { FileService, RepositorySetupRead } from '@lgtm/api/checkouts';
import { ImportStatus, ProjectKind, ProjectService, type ProjectSchema } from '@lgtm/api/projects';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { SessionService } from '@lgtm/api/session';
import {
  RegistryCheckFailure, SignInAttemptState, SignInMachineState, SignInService, type SignInMachineSchema, type SignInSchema, type WatchSignInsResponseSchema,
} from '@lgtm/api/signins';
import { WorkService } from '@lgtm/api/work';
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
const both = [{ harness: 'codex', version: '1.0.0' }, { harness: 'claude', version: '2.4.1' }];
const studio = { id: 'studio', name: 'Studio machine', state: RunnerState.ONLINE, agentLimit: 6, workspace: '/checkouts', harnessesScanned: true, harnesses: both };
const laptop = { ...studio, id: 'laptop', name: 'Laptop machine' };
const repository = { id: 'shop', name: 'Shop', mainBranch: 'main', remote: 'github.com/acme/shop', folders: [{ id: 'folder', runnerId: studio.id, resolvedPath: '/checkouts/shop' }] };
const description = { signedIn: true, models: [{ id: 'best', label: 'Best', efforts: [{ id: 'high', label: 'High' }] }] };
const at = (minute: number) => timestampFromMs(Date.UTC(2026, 11, 25, 9, minute));

const works: Machine = { state: SignInMachineState.WORKS, preferred: true, checkedAt: at(1), description };
const doubtful: Machine = { ...works, refusedElsewhere: true };
const refused: Machine = { state: SignInMachineState.REFUSED, checkedAt: at(5), checkFailure: RegistryCheckFailure.AUTH_REQUIRED };
const codex = (here: Machine, there: Machine = works): SignIn => ({
  id: CODEX, harness: 'codex', registryId: 'codex-acp', name: 'Work', enabled: true, position: 0, addedAt: at(0), secretChangedAt: at(0),
  machines: [{ ...here, runnerId: studio.id }, { ...there, runnerId: laptop.id }],
});
const claude: SignIn = {
  id: CLAUDE, harness: 'claude', registryId: 'claude-acp', name: 'Home', enabled: true, position: 0, machines: [{ ...works, runnerId: studio.id }],
};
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
    leads: ['codex', 'claude'], chats: false, imported: false,
  };
  const signIns = controlledWatch<MessageInitShape<typeof WatchSignInsResponseSchema>>();
  const agentWatch = controlledWatch<any>();
  const check = controlledAgentUnary(SignInService.method.checkSignIn);
  const signIn = controlledAgentUnary(SignInService.method.startMachineSignIn);
  const createProject = controlledAgentUnary(ProjectService.method.createProject);
  const resume = controlledAgentUnary(AgentService.method.resumeAgent);
  const actions: any[] = [];
  let answer: (() => ConnectError | string) | undefined;
  const server = await serveAgentServer({ pageOrigin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService, AgentService, WorkService, SignInService, FileService, ...(state.chats ? [ChatService] : [])].map((x) => x.typeName),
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
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { signIns: state.signIns } } };
      yield* signIns.read(signal);
    });
    router.rpc(FileService.method.repositorySetup, (body) => {
      const reply = { directImport: true, inventory: { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING }, importLeadHarnesses: state.leads,
        ...(state.imported && { state: 'ready', summary: 'The shop.' }) };
      if (!body.action) return reply;
      actions.push(body);
      const result = answer?.();
      if (result instanceof ConnectError) throw result;
      return { ...reply, activeImportProjectId: result ?? '' };
    });
    router.rpc(WorkService.method.watchProjectStages, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { stages: [{ id: 'import', phaseId: 'define' }] } } };
      await untilAborted(signal);
    });
    for (const method of ['watchSprints', 'watchTasks', 'watchTeams', 'watchChannels', 'watchPosts'] as const) controlledAgentWatch(WorkService.method[method]).register(router);
    controlledAgentWatch(AgentService.method.watchThread).register(router);
    router.rpc(ChatService.method.listChats, () => ({ chats: [] }));
    router.rpc(ProjectService.method.listSessionBackups, () => ({ backups: [] }));
    for (const call of [check, signIn, createProject, resume]) call.register(router);
  } });
  return {
    state, check, signIn, createProject, resume, actions, origin: server.origin, close: server.stop,
    onStart(next: () => ConnectError | string) { answer = next; },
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
    peer.state.signIns = [codex(refused), claude];
    await page.goto(peer.web + '/#/r/shop');
    await expect(notice(page, 'refused')).toContainText('Codex is signed out on Studio machine. The provider refused the sign-in Work.');
    await expect(choice(page)).toHaveValue('codex');
    await expect(choice(page).locator('option')).toHaveText(['Codex · Sign-in refused', 'Claude Code']);
    await expect(start(page)).toBeDisabled();
    await shot(page, 'start-refused');

    // Another harness releases the start at once.
    await choice(page).selectOption('claude');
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
    await expect(notice(page, 'refused')).toHaveCount(0);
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
    peer.state.signIns = [codex(doubtful, refused), claude];
    await page.goto(peer.web + '/#/r/shop');
    await expect(notice(page, 'checking').first()).toContainText('Studio machine checks the Codex sign-in Work.');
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

  noticeTest('a machine that does not answer the check does not hold the import', async ({ page, peer }) => {
    peer.state.signIns = [codex(doubtful, refused), claude];
    await page.clock.install();
    await page.goto(peer.web + '/#/r/shop');
    await expect.poll(() => peer.check.calls.length).toBe(1);
    peer.check.calls[0]!.reply({});
    await expect(start(page)).toBeDisabled();
    await page.clock.runFor(31_000);
    await expect(notice(page, 'silent').first()).toContainText('Studio machine did not answer. It is not known whether the Codex sign-in Work works there.');
    await expect(start(page)).toBeEnabled();
    await shot(page, 'start-no-answer');
    peer.onStart(() => 'import');
    await start(page).click();
    await expect.poll(() => peer.actions.length).toBe(1);
  });

  noticeTest('an import that stopped for its sign-in names it, and Resume follows the sign-in', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused, refused), claude];
    peer.state.projects = [importProject];
    peer.state.agents = [lead(signInFailure)];
    await page.goto(peer.web + '/#/p/import/center');
    await expect(status(page)).toContainText('Import stopped · Codex is signed out on Studio machine. The provider refused the sign-in Work.');
    const signIn = status(page).getByRole('button', { name: 'Sign in on Studio machine', ...exact });
    const resume = status(page).getByRole('button', { name: 'Resume', ...exact });
    await expect(signIn).toHaveClass(/primary/);
    await expect(resume).toBeDisabled();
    await shot(page, 'stopped-refused');

    await signIn.click();
    await expect(page.getByRole('dialog', { name: 'Sign in to Codex', ...exact })).toBeVisible();
    await page.keyboard.press('Escape');
    peer.saveSignIn({ ...codex({ ...works, checkedAt: at(9) }, { ...works, checkedAt: at(9) }), secretChangedAt: at(9) });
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

  noticeTest('another import from the settings of the repository has the same choice', async ({ page, peer }) => {
    peer.state.signIns = [codex(refused, refused), claude];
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
