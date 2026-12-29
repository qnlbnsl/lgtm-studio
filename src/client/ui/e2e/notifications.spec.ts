// Settings → Notifications with ntfy only, the invitation on Home, and the first run's repository handoff on a server (item s2-rest-E-W of docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The website is the real build. A fixture server answers the watches that the pages need, SettingsService,
// NotificationService, and the folder and project calls of the first run, so each check sees what the website sent
// and what it drew. The paired checks E1 to E5 run the real server and runner; these checks cover the website's half.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { create, toBinary } from '@bufbuild/protobuf';
import { ModelDefaultsSchema } from '@lgtm/api/model_defaults';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentService } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { DeliveryState, NotificationService, NotifyCarrier, NotifyEvent } from '@lgtm/api/notifications';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService, SetServiceSettingsRequestSchema } from '@lgtm/api/settings';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';
import { startSetup } from './support/welcome';

const exact = { exact: true };
const machine = { id: 'nt-machine', name: 'Studio host', state: RunnerState.ONLINE, agentLimit: 4, hostsServer: true };
const folder = { id: 'nt-folder', runnerId: machine.id, resolvedPath: '/work/app' };
const repository = { id: 'nt-repo', name: 'app', mainBranch: 'main', folders: [folder] };

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

// A watch that sends its snapshot on open, then every frame that the fixture sends to all open watches.
function feed<F>() {
  const subscribers = new Set<(frame: F) => void>();
  return {
    send(frame: F) { for (const s of subscribers) s(frame); },
    async *open(first: () => F, signal: AbortSignal): AsyncGenerator<F> {
      const queue: F[] = [first()];
      let wake = () => {};
      const subscriber = (frame: F) => { queue.push(frame); wake(); };
      subscribers.add(subscriber);
      try {
        while (!signal.aborted) {
          while (queue.length) yield queue.shift()!;
          await Promise.race([new Promise<void>((done) => { wake = done; }), untilAborted(signal)]);
        }
      } finally { subscribers.delete(subscriber); }
    },
  };
}

interface Call { method: string; key: string | null; body: Record<string, unknown> }
type Row = Record<string, unknown> & { id: string };
const at = (iso: string) => timestampFromMs(Date.parse(iso));

function fixture({ fresh = false } = {}) {
  const calls: Call[] = [];
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    calls.push({ method, key: context.requestHeader.get('Lgtm-Request-Key'), body });
  };
  const largePolicy = create(ModelDefaultsSchema, { groupSlots: [{ ladder: {
    rungs: Array.from({ length: 32 }, (_, i) => ({
      rungId: String(i), evidenceIds: Array.from({ length: 16 }, (_, j) => String(j).padStart(80, 'x')),
    })),
  } }] });
  const state = {
    service: { revision: 5n, phoneOfferDismissed: false, firstRunDone: !fresh,
      modelDefaults: fresh ? largePolicy : undefined,
    } as Record<string, unknown> & { revision: bigint },
    notify: {
      revision: 1n,
      ntfy: { enabled: false, server: '', topic: '', tokenSet: false },
      events: [NotifyEvent.QUESTION, NotifyEvent.APPROVAL, NotifyEvent.MERGE, NotifyEvent.AGENT_FAILED, NotifyEvent.ACCOUNT_LIMIT],
      quiet: { on: false, start: '22:00', end: '07:00', timeZone: 'UTC', urgentBypass: false },
    } as Record<string, unknown> & { revision: bigint },
    tests: [{ accepted: false, reason: 'The ntfy server answered 401: the token was refused.' }, { accepted: true, reason: '' }],
    repositories: fresh ? [] as Row[] : [repository] as Row[],
    projects: [] as Row[],
    notifications: [
      { id: 'n-question', event: NotifyEvent.QUESTION, title: 'Which database should the importer use?', route: '/machines',
        createdAt: at('2026-12-02T09:30:00Z'), read: false, state: DeliveryState.SENT,
        deliveries: [{ carrier: NotifyCarrier.NTFY, state: DeliveryState.SENT, reason: '', at: at('2026-12-02T09:30:01Z') }] },
      { id: 'n-failed', event: NotifyEvent.AGENT_FAILED, title: 'Builder 1 stopped', route: '/home',
        createdAt: at('2026-12-02T09:00:00Z'), read: false, state: DeliveryState.FAILED,
        deliveries: [{ carrier: NotifyCarrier.NTFY, state: DeliveryState.FAILED, reason: 'Connection refused', at: at('2026-12-02T09:01:00Z') }] },
    ] as Row[],
  };
  const serviceFeed = feed<object>();
  const notifyFeed = feed<object>();
  const historyFeed = feed<object>();
  const repositoriesFeed = feed<object>();
  const projectsFeed = feed<object>();
  const view = () => ({ settings: state.service, effectivePublicAddress: 'https://127.0.0.1:9443' });
  const saveNotification = (row: Row) => {
    state.notifications = state.notifications.map((n) => n.id === row.id ? row : n);
    historyFeed.send({ change: { case: 'saved', value: row } });
  };
  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, SettingsService.typeName, NotificationService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, (_, { signal }) =>
      repositoriesFeed.open(() => ({ change: { case: 'all', value: { repositories: state.repositories } } }), signal));
    router.rpc(ProjectService.method.watchProjects, (_, { signal }) =>
      projectsFeed.open(() => ({ change: { case: 'all', value: { projects: state.projects } } }), signal));
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [{
        id: 'nt-choice', runnerId: machine.id, harness: 'claude',
        result: { case: 'description', value: { signedIn: true, models: [
          { id: 'claude-haiku-5-5', label: 'Haiku 5.5', efforts: [] },
          { id: 'claude-sonnet-5-5', label: 'Sonnet 5.5', efforts: [] },
        ] } },
      }] } } };
      await untilAborted(signal);
    });
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts,
      WorkService.method.watchProjectStages, AgentService.method.watchThread]) {
      controlledAgentWatch(method).register(router);
    }

    router.service(SettingsService, {
      watchServiceSettings: (_, { signal }) => serviceFeed.open(() => ({ change: { case: 'all', value: { views: [view()] } } }), signal),
      setServiceSettings: (request, context) => {
        if (toBinary(SetServiceSettingsRequestSchema, request).length > 32768) {
          throw new ConnectError('Settings request exceeds 32 KiB.', Code.ResourceExhausted);
        }
        record('setServiceSettings', context, { baseRevision: request.baseRevision, settings: request.settings });
        if (request.baseRevision !== state.service.revision) throw new ConnectError('The settings changed since you opened them.', Code.Aborted);
        state.service = { ...request.settings, modelDefaults: state.service.modelDefaults, revision: state.service.revision + 1n } as typeof state.service;
        serviceFeed.send({ change: { case: 'saved', value: view() } });
        return { settings: state.service };
      },
    });

    router.service(NotificationService, {
      watchNotificationSettings: (_, { signal }) => notifyFeed.open(() => ({ change: { case: 'all', value: { settings: [state.notify] } } }), signal),
      setNotificationSettings: (request, context) => {
        record('setNotificationSettings', context, {
          baseRevision: request.baseRevision, settings: request.settings, ntfyToken: request.ntfyToken, clearNtfyToken: request.clearNtfyToken,
        });
        if (request.baseRevision !== state.notify.revision) throw new ConnectError('The settings changed since you opened them.', Code.Aborted);
        const ntfy = request.settings!.ntfy!;
        const tokenSet = request.clearNtfyToken ? false : request.ntfyToken !== undefined ? !!request.ntfyToken : (state.notify.ntfy as { tokenSet: boolean }).tokenSet;
        state.notify = { ...request.settings, ntfy: { ...ntfy, tokenSet }, revision: state.notify.revision + 1n } as typeof state.notify;
        notifyFeed.send({ change: { case: 'saved', value: state.notify } });
        return { settings: state.notify };
      },
      sendTestNotification: (request, context) => {
        record('sendTestNotification', context, { carrier: request.carrier });
        return state.tests.shift() ?? { accepted: true, reason: '' };
      },
      watchNotifications: (_, { signal }) => historyFeed.open(() => ({ change: { case: 'all', value: { notifications: state.notifications } } }), signal),
      retryNotification: (request, context) => {
        record('retryNotification', context, { id: request.id });
        const row = state.notifications.find((n) => n.id === request.id)!;
        saveNotification({ ...row, state: DeliveryState.SENT,
          deliveries: [{ carrier: NotifyCarrier.NTFY, state: DeliveryState.SENT, reason: '', at: at('2026-12-02T10:00:00Z') }] });
        return {};
      },
      markNotificationsRead: (request, context) => {
        record('markNotificationsRead', context, { ids: request.ids, all: request.all });
        for (const row of state.notifications) if (request.all || request.ids.includes(row.id)) saveNotification({ ...row, read: true });
        return {};
      },
    });

    router.rpc(ProjectService.method.inspectFolder, (request, context) => {
      record('inspectFolder', context, { runnerId: request.runnerId, path: request.path });
      if (request.path !== '/work/app') throw new ConnectError('The folder is not a Git repository.', Code.FailedPrecondition);
      return { facts: { resolvedPath: '/work/app', name: 'app', mainBranch: 'main', checkedOutBranch: 'main', remote: 'github.com/example/app', clean: true } };
    });
    router.rpc(ProjectService.method.scanFolders, (request, context) => {
      record('scanFolders', context, { runnerId: request.runnerId, folders: request.folders });
      return { folders: request.folders.map((path) => ({ path, resolvedPath: '/work', repositories: [
        { path: '/work/app', name: 'app', detailsUnavailable: true },
      ] })) };
    });
    router.rpc(ProjectService.method.addRepository, (request, context) => {
      record('addRepository', context, { runnerId: request.runnerId, path: request.path });
      state.repositories = [repository];
      repositoriesFeed.send({ change: { case: 'saved', value: repository } });
      return { repository, folder };
    });
    router.rpc(ProjectService.method.createProject, (request, context) => {
      record('createProject', context, { runnerId: request.runnerId, repositoryId: request.repositoryId, goal: request.goal, harness: request.harness });
      const project = { id: 'nt-project', name: 'First project', goal: request.goal, leadAgentId: 'nt-lead', repositoryId: repository.id, folderId: folder.id,
        runnerId: machine.id, branch: 'lgtm/first-project', kind: ProjectKind.WORK, archived: false, settings: { autoMergeFix: true, nightlyFullRun: true } };
      state.projects = [project];
      projectsFeed.send({ change: { case: 'saved', value: project } });
      return { projectId: project.id, leadAgentId: 'nt-lead', branch: project.branch };
    });
  }
  return {
    routes, calls, state,
    callsOf: (method: string) => calls.filter((c) => c.method === method),
    turnNtfyOn() {
      state.notify = { ...state.notify, revision: state.notify.revision + 1n, ntfy: { enabled: true, server: 'https://ntfy.example', topic: 'lgtm-alerts', tokenSet: false } };
      notifyFeed.send({ change: { case: 'saved', value: state.notify } });
    },
  };
}

type Fixture = ReturnType<typeof fixture>;
const notificationsTest = test.extend<{ fresh: boolean; site: { origin: string; server: Fixture } }>({
  fresh: [false, { option: true }],
  site: async ({ page, website, fresh }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = fixture({ fresh });
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ origin: web.origin, server });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
notificationsTest.use({ ignoreHTTPSErrors: true });
notificationsTest.beforeEach(({}, info) => {
  notificationsTest.skip(info.project.name === 'phone', 'The phone draws the same pages in one column; the desktop run covers the calls.');
});

const toast = (page: Page) => page.locator('.toasts');
const notifySaved = (server: Fixture) => server.callsOf('setNotificationSettings').map((c) => c.body);
const serviceSaved = (server: Fixture) => server.callsOf('setServiceSettings').map((c) => c.body.settings as Record<string, unknown>);

notificationsTest('Settings → Notifications sets up ntfy only, keeps its token secret and sends a test', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/notifications`);
  const main = page.locator('.svc-page');
  await expect(main.getByRole('heading', { name: 'ntfy', ...exact })).toBeVisible();
  await expect(main.getByRole('heading', { name: 'Email', ...exact }), 'Email is not built on a server.').toHaveCount(0);
  await expect(main.getByRole('textbox', { name: 'SMTP host' })).toHaveCount(0);
  await expect(main.locator('.page-head')).toContainText('Not set up');

  const address = main.getByRole('textbox', { name: 'ntfy server', ...exact });
  await address.fill('http://ntfy.example');
  await main.getByRole('textbox', { name: 'Topic', ...exact }).fill('lgtm-alerts');
  await expect(main.getByText('Start the address with https://', exact)).toBeVisible();
  await expect(main.getByRole('button', { name: 'Turn on', ...exact })).toBeDisabled();
  await address.fill('https://ntfy.example');
  await main.getByLabel('Access token · optional').fill('tk_secret');
  await main.getByRole('button', { name: 'Turn on', ...exact }).click();

  await expect(main.locator('.page-head')).toContainText('Sending to lgtm-alerts');
  const saved = notifySaved(site.server)[0]!;
  expect(saved.baseRevision).toBe(1n);
  expect(saved.ntfyToken).toBe('tk_secret');
  expect(saved.settings).toMatchObject({ ntfy: { enabled: true, server: 'https://ntfy.example', topic: 'lgtm-alerts' } });
  expect(site.server.callsOf('setNotificationSettings')[0]!.key, 'A change carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  const token = main.getByLabel('Access token · optional');
  await expect(token).toHaveValue('');
  await expect(token).toHaveAttribute('placeholder', 'Token is set. Enter a replacement.');

  // The test goes through ntfy. A refusal shows the ntfy server's reason, and a test carries no request key.
  await main.getByRole('button', { name: 'Send a test', ...exact }).click();
  await expect(toast(page)).toContainText('The ntfy server answered 401: the token was refused.');
  await main.getByRole('button', { name: 'Send a test', ...exact }).click();
  await expect(toast(page)).toContainText('Test sent to lgtm-alerts');
  const tests = site.server.callsOf('sendTestNotification');
  expect(tests.map((c) => c.body.carrier)).toEqual([NotifyCarrier.NTFY, NotifyCarrier.NTFY]);
  expect(tests[0]!.key).toBeNull();

  // Clearing the token keeps the server and the topic.
  await main.getByRole('button', { name: 'Clear token', ...exact }).click();
  await expect(main.getByRole('button', { name: 'Clear token', ...exact })).toHaveCount(0);
  expect(notifySaved(site.server).at(-1)).toMatchObject({ clearNtfyToken: true, settings: { ntfy: { server: 'https://ntfy.example', topic: 'lgtm-alerts' } } });
});

notificationsTest('the events and the quiet hours are saved on the server', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/notifications`);
  const main = page.locator('.svc-page');
  // As in the mock, the events wait while no carrier sends.
  await expect(main.locator('.svc-rows.svc-off')).toHaveCount(1);
  site.server.turnNtfyOn();
  await expect(main.locator('.svc-rows.svc-off')).toHaveCount(0);
  const sprint = main.getByRole('switch', { name: 'Sprint finished', ...exact });
  await expect(sprint).toHaveAttribute('aria-checked', 'false');
  await expect(main.getByRole('switch', { name: 'Question from an agent', ...exact })).toHaveAttribute('aria-checked', 'true');
  await expect(main.getByRole('switch', { name: 'Account attention', ...exact })).toHaveAttribute('aria-checked', 'true');
  await expect(main.getByRole('switch', { name: 'Board post awaiting reply', ...exact })).toHaveAttribute('aria-checked', 'false');
  await expect(main.getByRole('switch', { name: 'Project stalled', ...exact })).toBeVisible();
  await sprint.click();
  await expect(sprint).toHaveAttribute('aria-checked', 'true');
  expect((notifySaved(site.server).at(-1)!.settings as { events: number[] }).events).toContain(NotifyEvent.SPRINT_DONE);

  const quiet = main.getByRole('form', { name: 'Quiet hours', ...exact });
  await quiet.getByRole('switch', { name: 'Quiet hours', ...exact }).click();
  await quiet.getByLabel('From', exact).fill('23:00');
  await quiet.getByLabel('Quiet hours end', exact).fill('06:30');
  await quiet.getByLabel('Time zone', exact).fill('Europe/Berlin');
  await quiet.getByRole('switch', { name: 'Let urgent alerts through', ...exact }).click();
  await quiet.getByRole('button', { name: 'Save quiet hours', ...exact }).click();
  await expect.poll(() => (notifySaved(site.server).at(-1)?.settings as { quiet?: unknown } | undefined)?.quiet)
    .toMatchObject({ on: true, start: '23:00', end: '06:30', timeZone: 'Europe/Berlin', urgentBypass: true });
  expect(notifySaved(site.server).at(-1)!.baseRevision).toBe(3n);
});

notificationsTest('the history retries a failed delivery, opens the work and marks notifications read', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/notifications`);
  const history = page.locator('.svc-notes');
  const failed = history.locator('.svc-note', { hasText: 'Builder 1 stopped' });
  await expect(failed.locator('.del')).toContainText('Failed');
  await expect(failed.locator('.del')).toHaveAttribute('title', /Connection refused/);
  await failed.getByRole('button', { name: 'Retry', ...exact }).click();
  await expect(failed.locator('.del')).toContainText('Sent');
  const retry = site.server.callsOf('retryNotification')[0]!;
  expect(retry.body.id).toBe('n-failed');
  expect(retry.key).toMatch(/^[0-9a-f]{32}$/);

  await history.getByRole('link', { name: 'Which database should the importer use?', ...exact }).click();
  await expect(page).toHaveURL(/#\/machines$/);
  expect(site.server.callsOf('markNotificationsRead')[0]!.body).toMatchObject({ ids: ['n-question'], all: false });

  await page.goto(`${site.origin}/#/notifications`);
  await page.getByRole('button', { name: 'Mark all read', ...exact }).click();
  await expect(page.getByRole('button', { name: 'Mark all read', ...exact })).toBeDisabled();
  expect(site.server.callsOf('markNotificationsRead').at(-1)!.body).toMatchObject({ all: true });
});

notificationsTest('Home invites the owner to set up phone alerts until ntfy is on or the invitation is dismissed', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/home`);
  const offer = page.getByRole('note').filter({ hasText: 'Notifications are off' });
  await expect(offer).toBeVisible();
  await expect(offer.getByRole('link', { name: 'Set up', ...exact })).toHaveAttribute('href', '#/notifications');
  site.server.turnNtfyOn();
  await expect(offer).toHaveCount(0);

  site.server.state.notify = { ...site.server.state.notify, ntfy: { enabled: false, server: '', topic: '', tokenSet: false } };
  await page.reload();
  await expect(offer).toBeVisible();
  await offer.getByRole('button', { name: 'Dismiss', ...exact }).click();
  await expect(offer).toHaveCount(0);
  expect(serviceSaved(site.server).at(-1)).toMatchObject({ phoneOfferDismissed: true });
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Needs attention' })).toBeVisible();
  await expect(offer).toHaveCount(0);
});

notificationsTest.describe('a fresh server', () => {
  notificationsTest.use({ fresh: true });

  notificationsTest('opens the first run, adds the repository, opens repository chat and does not open again', async ({ page, site }) => {
    await page.goto(`${site.origin}/#/home`);
    await expect(page).toHaveURL(/#\/setup$/);
    await startSetup(page);
    await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
    await expect(page.getByRole('button', { name: 'Refresh', ...exact })).toBeVisible();
    await page.getByRole('button', { name: 'Continue without changing models', ...exact }).click();

    // The step Repositories: ScanFolders lists the repositories of the Studio folder, and the add sends AddRepository.
    await expect(page.getByRole('checkbox', { name: /^app/ })).toHaveAttribute('aria-checked', 'false');
    await expect(page.getByRole('checkbox', { name: /^app/ })).toContainText('Repository details unavailable');
    await page.getByRole('checkbox', { name: /^app/ }).click();
    expect(site.server.callsOf('scanFolders').at(-1)!.body).toEqual({ runnerId: machine.id, folders: ['~/studio-test'] });
    await page.getByRole('button', { name: 'Add 1 repository', ...exact }).click();
    // The step Add-ons comes before Done. This server offers none, so the person goes on without choosing.
    await expect(page.getByRole('heading', { name: 'Choose your add-ons', ...exact })).toBeVisible();
    await page.getByRole('button', { name: 'Continue', ...exact }).click();
    await expect(page.getByRole('heading', { name: 'app is ready', ...exact })).toBeVisible();
    const added = site.server.callsOf('addRepository');
    expect(added.map((c) => c.body)).toEqual([{ runnerId: machine.id, path: '/work/app' }]);
    expect(added[0]!.key).toMatch(/^[0-9a-f]{32}$/);
    await page.getByRole('button', { name: 'Talk to a repository', ...exact }).click();
    await expect(page).toHaveURL(/#\/r\/nt-repo$/);
    await expect(page.getByRole('region', { name: 'Repository agent', ...exact })).toBeVisible();
    expect(site.server.callsOf('createProject')).toHaveLength(0);
    expect(serviceSaved(site.server).at(-1)).toMatchObject({ firstRunDone: true });

    await page.goto(`${site.origin}/#/home`);
    await expect(page.getByRole('heading', { name: 'Needs attention' })).toBeVisible();
    await expect(page).toHaveURL(/#\/home$/);
  });

  notificationsTest('Skip setup marks the first run done and opens Home', async ({ page, site }) => {
    await page.goto(`${site.origin}/#/home`);
    await expect(page).toHaveURL(/#\/setup$/);
    await startSetup(page);
    await page.getByRole('button', { name: 'Skip setup', ...exact }).click();
    await expect(page).toHaveURL(/#\/home$/);
    expect(serviceSaved(site.server).at(-1)).toMatchObject({ firstRunDone: true });
    expect(serviceSaved(site.server).at(-1)?.modelDefaults).toBeUndefined();
    await page.reload();
    await expect(page.getByRole('heading', { name: 'Needs attention' })).toBeVisible();
    await page.getByRole('region', { name: 'Recent repositories' }).getByRole('button', { name: 'Add repositories' }).click();
    await expect(page.getByRole('dialog', { name: 'Add repository', ...exact })).toBeVisible();
    await expect(page).toHaveURL(/#\/home$/);
  });
});
