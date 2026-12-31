// The settings of the service and of a project on a server (item s2-rest-B-W of
// docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The website is the real build. A fixture server answers the watches that the pages need, SettingsService, the calls
// of a project and of a machine, and Git's generated message, so each check sees what the website sent and what it
// drew. The paired checks B1 to B6 run the real server and runner; these checks cover the website's half of them.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { CheckoutKind, FileService, GitService } from '@lgtm/api/checkouts';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { GithubAs, ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService, UpdateCheck, VaultState } from '@lgtm/api/settings';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'st-machine', name: 'Studio host', state: RunnerState.ONLINE, agentLimit: 4, hostsServer: true };
const folder = { id: 'st-folder', runnerId: machine.id, resolvedPath: '/fixture/st' };
const repository = { id: 'st-repo', name: 'Settings repository', mainBranch: 'main', folders: [folder] };
const newSettings = { autoMergeFix: true, nightlyFullRun: true };
const lead = (id: string, projectId: string) => ({
  id, name: 'Project lead', projectId, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.STOPPED, threadRevision: 1n,
});
const leadRef = { place: { case: 'agentId', value: 'st-lead' } } as const;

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
type ProjectRow = { id: string; name: string; goal: string; leadAgentId: string; repositoryId: string; folderId: string; runnerId: string; branch: string;
  kind: ProjectKind; archived: boolean; settings: Record<string, unknown> };

function fixture() {
  const calls: Call[] = [];
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    calls.push({ method, key: context.requestHeader.get('Lgtm-Request-Key'), body });
  };
  const state = {
    settings: { revision: 3n, removeAgentCredits: false, squashImports: true, publicAddress: '', githubAs: GithubAs.UNSPECIFIED } as Record<string, unknown> & { revision: bigint },
    effective: 'https://127.0.0.1:8443',
    updates: [UpdateCheck.NO_SOURCE, UpdateCheck.NEWER],
    restartReply: Promise.resolve(),
    localStorage: false,
    restartRefused: false,
    generateRefused: false,
    projects: new Map<string, ProjectRow>([
      ['st-project', { id: 'st-project', name: 'Settings project', goal: 'Make the settings real.', leadAgentId: 'st-lead', repositoryId: repository.id, folderId: folder.id,
        runnerId: machine.id, branch: 'lgtm/settings-project', kind: ProjectKind.WORK, archived: false, settings: { ...newSettings } }],
      ['st-old', { id: 'st-old', name: 'Old project', goal: 'An earlier goal.', leadAgentId: 'st-old-lead', repositoryId: repository.id, folderId: folder.id,
        runnerId: machine.id, branch: 'lgtm/old-project', kind: ProjectKind.WORK, archived: true, settings: { ...newSettings } }],
      ['st-older', { id: 'st-older', name: 'Older project', goal: 'The oldest goal.', leadAgentId: 'st-older-lead', repositoryId: repository.id, folderId: folder.id,
        runnerId: machine.id, branch: 'lgtm/older-project', kind: ProjectKind.WORK, archived: true, settings: { ...newSettings } }],
    ]),
  };
  const settingsFeed = feed<object>();
  const projectsFeed = feed<object>();
  const view = () => ({ settings: state.settings, effectivePublicAddress: state.settings.publicAddress || state.effective });
  const saveProject = (row: ProjectRow) => { state.projects.set(row.id, row); projectsFeed.send({ change: { case: 'saved', value: row } }); return row; };
  const projectOf = (id: string) => {
    const row = state.projects.get(id);
    if (!row) throw new ConnectError('The project does not exist.', Code.NotFound);
    return row;
  };
  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, FileService.typeName, GitService.typeName, SettingsService.typeName],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine, { id: 'st-laptop', name: 'Laptop', state: RunnerState.OFFLINE, agentLimit: 2 }] } } };
      await untilAborted(signal);
    });
    router.rpc(RunnerService.method.setResourceUsage, (request, context) => { record('setResourceUsage', context, { id: request.id, level: request.level, projectId: request.projectId }); return {}; });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, (_, { signal }) => projectsFeed.open(() => ({ change: { case: 'all', value: { projects: [...state.projects.values()] } } }), signal));
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [lead('st-lead', 'st-project'), lead('st-old-lead', 'st-old'), lead('st-older-lead', 'st-older')] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [{
        id: 'st-choice', runnerId: machine.id, harness: 'claude',
        result: { case: 'description', value: { signedIn: true, models: [
          { id: 'claude-haiku-5-5', label: 'Haiku 5.5', efforts: [{ id: 'low', label: 'Low' }, { id: 'high', label: 'High' }] },
          { id: 'claude-sonnet-5-5', label: 'Sonnet 5.5', efforts: [] },
        ] } },
      }] } } };
      await untilAborted(signal);
    });
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts,
      WorkService.method.watchProjectStages, AgentService.method.watchThread]) {
      controlledAgentWatch(method).register(router);
    }
    router.rpc(WorkService.method.getWorkflow, () => ({
      workflow: { version: 1, name: 'Build loop', settings: { agentReview: true, fullRounds: 3, stuckPoints: 9 } },
    }));

    router.service(SettingsService, {
      watchServiceSettings: (_, { signal }) => settingsFeed.open(() => ({ change: { case: 'all', value: { views: [view()] } } }), signal),
      setServiceSettings: (request, context) => {
        record('setServiceSettings', context, { baseRevision: request.baseRevision, settings: request.settings });
        if (request.baseRevision !== state.settings.revision) throw new ConnectError('The settings changed since you opened them.', Code.Aborted);
        state.settings = { ...request.settings, revision: state.settings.revision + 1n } as typeof state.settings;
        settingsFeed.send({ change: { case: 'saved', value: view() } });
        return { settings: state.settings };
      },
      getServerStatus: () => ({
        localStorage: state.localStorage,
        version: '0.9.0', contract: WEB_CONTRACT, startedAt: timestampFromMs(Date.parse('2026-12-02T08:00:00Z')), databaseOk: true, vault: VaultState.READY,
        machinesOnline: 1, machines: 2, dataFolder: '~/.local/share/lgtm', licence: 'Apache License 2.0',
      }),
      checkForUpdate: () => {
        const result = state.updates.shift() ?? UpdateCheck.UP_TO_DATE;
        return { result, newestVersion: result === UpdateCheck.NEWER ? '1.0.0' : '' };
      },
      restartServer: async (_, context) => {
        record('restartServer', context, {});
        await state.restartReply;
        if (state.restartRefused) throw new ConnectError('The server could not restart.', Code.FailedPrecondition);
        return {};
      },
    });

    router.rpc(ProjectService.method.updateProject, (request, context) => {
      record('updateProject', context, { projectId: request.projectId, name: request.name, goal: request.goal, mergeTarget: request.mergeTarget });
      const row = projectOf(request.projectId);
      return { project: saveProject({ ...row, ...(request.name !== undefined && { name: request.name }), ...(request.goal !== undefined && { goal: request.goal }) }) };
    });
    router.rpc(ProjectService.method.setProjectSettings, (request, context) => {
      record('setProjectSettings', context, { projectId: request.projectId, settings: request.settings });
      const row = projectOf(request.projectId);
      return { project: saveProject({ ...row, settings: { ...request.settings } }) };
    });
    router.rpc(ProjectService.method.restoreProject, (request, context) => {
      record('restoreProject', context, { projectId: request.projectId });
      return { project: saveProject({ ...projectOf(request.projectId), archived: false }) };
    });
    router.rpc(ProjectService.method.deleteProject, (request, context) => {
      record('deleteProject', context, { projectId: request.projectId });
      const row = projectOf(request.projectId);
      if (!row.archived) throw new ConnectError('Only an archived project can be deleted.', Code.FailedPrecondition);
      state.projects.delete(row.id);
      projectsFeed.send({ change: { case: 'removedId', value: row.id } });
      return {};
    });

    router.service(FileService, {
      listCheckouts: () => ({ checkouts: [{ ref: leadRef, label: 'lgtm/settings-project', kind: CheckoutKind.PROJECT, branch: 'lgtm/settings-project',
        runnerId: machine.id, runnerName: machine.name, agentId: 'st-lead', parentRef: 'main', online: true, projectId: 'st-project' }] }),
    });
    router.service(GitService, {
      getGitStatus: () => ({ status: { branch: 'lgtm/settings-project', head: 'a'.repeat(40), ahead: 1, behind: 0,
        changes: [{ path: 'src/app.ts', index: 'M', worktree: ' ', added: 2, deleted: 1, binary: false }] } }),
      getGitDiff: () => ({ binary: false, large: false, patch: '@@ -1 +1 @@\n-export const answer = 41;\n+export const answer = 42;\n' }),
      listCommits: () => ({ commits: [], more: false }),
      checkIntegration: () => ({ blockers: [] }),
      generateCommitMessage: (request, context) => {
        record('generateCommitMessage', context, { checkout: request.checkout?.place });
        if (state.generateRefused) throw new ConnectError('The model for Git messages is not available on this machine.', Code.FailedPrecondition);
        return { message: 'Change the answer to 42' };
      },
    });
  }
  return {
    routes, calls, state,
    callsOf: (method: string) => calls.filter((c) => c.method === method),
    sendSettings() { settingsFeed.send({ change: { case: 'saved', value: view() } }); },
    removeProject(id: string) { state.projects.delete(id); projectsFeed.send({ change: { case: 'removedId', value: id } }); },
  };
}

type Fixture = ReturnType<typeof fixture>;
const settingsTest = test.extend<{ site: { origin: string; server: Fixture } }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = fixture();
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
settingsTest.use({ ignoreHTTPSErrors: true });
settingsTest.beforeEach(({}, info) => {
  settingsTest.skip(info.project.name === 'phone', 'The phone draws the same pages in one column; the desktop run covers the calls.');
});

const toast = (page: Page) => page.locator('.toasts');
const settingsSaved = (server: Fixture) => server.callsOf('setServiceSettings').map((c) => c.body.settings as Record<string, unknown>);

settingsTest('Defaults, Remote access, Git messages and Connections read and write the service settings', async ({ page, site }) => {
  // Defaults: the removal of credits is saved on the revision that the page read.
  await page.goto(`${site.origin}/#/settings?section=defaults`);
  const credits = page.getByRole('switch', { name: 'Remove agent credits when merging', ...exact });
  await expect(credits).toHaveAttribute('aria-checked', 'false');
  await credits.click();
  await expect(credits).toHaveAttribute('aria-checked', 'true');
  const first = site.server.callsOf('setServiceSettings')[0]!;
  expect(first.body.baseRevision).toBe(3n);
  expect(first.key, 'A change carries a request key.').toMatch(/^[0-9a-f]{32}$/);
  expect(settingsSaved(site.server)[0]).toMatchObject({ removeAgentCredits: true });
  const squash = page.getByRole('switch', { name: 'Squash import commits', ...exact });
  await expect(squash).toHaveAttribute('aria-checked', 'true');
  await squash.click();
  await expect(squash).toHaveAttribute('aria-checked', 'false');
  expect(settingsSaved(site.server)[1]).toMatchObject({ removeAgentCredits: true, squashImports: false });

  // Remote access: without a public address, the page shows the forwarding of its own port to the server's machine.
  await page.goto(`${site.origin}/#/settings?section=remote`);
  await expect(page.locator('.svc-cmd code')).toHaveText(/^ssh -L (\d+):127\.0\.0\.1:\1 studio host$/);
  await expect(page.locator('.svc-row', { hasText: 'Address in links' })).toContainText('https://127.0.0.1:8443');
  await page.getByRole('switch', { name: 'Behind your HTTPS proxy', ...exact }).click();
  const address = page.getByRole('textbox', { name: 'Public address', ...exact });
  await address.fill('ftp://lgtm.example');
  await expect(page.locator('.svc-err')).toHaveText('The public address must start with http:// or https://.');
  await expect(page.getByRole('button', { name: 'Save', ...exact })).toBeDisabled();
  await address.fill('https://lgtm.example/some//path');
  await expect(page.locator('.svc-err')).toHaveText('The public address names a host, and a path only of letters, digits and . _ ~ -.');
  await expect(page.getByRole('button', { name: 'Save', ...exact })).toBeDisabled();
  // A plain HTTP address of the network and the path of a proxy are public addresses, decided on 2026-12-06.
  await address.fill('http://studio.example.test:8787');
  await expect(page.locator('.svc-err')).toHaveCount(0);
  await address.fill('https://lgtm.example/lgtm');
  await expect(page.locator('.svc-err')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Save', ...exact })).toBeEnabled();
  await address.fill('https://lgtm.example');
  await page.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(page.locator('.svc-row', { hasText: 'Address in links' })).toContainText('https://lgtm.example');
  expect(settingsSaved(site.server).at(-1)).toMatchObject({ publicAddress: 'https://lgtm.example', removeAgentCredits: true });

  // A change made on an older revision is refused with the server's sentence.
  site.server.state.settings = { ...site.server.state.settings, revision: site.server.state.settings.revision + 1n };
  await page.goto(`${site.origin}/#/settings?section=connections`);
  await page.getByRole('group', { name: 'Pushes and pull requests appear as', ...exact }).getByRole('button', { name: 'Me', ...exact }).click();
  await expect(toast(page)).toContainText('The settings changed since you opened them.');
  site.server.sendSettings();
  await page.getByRole('group', { name: 'Pushes and pull requests appear as', ...exact }).getByRole('button', { name: 'Me', ...exact }).click();
  await expect(page.getByRole('button', { name: 'Me', ...exact })).toHaveAttribute('aria-pressed', 'true');
  expect(settingsSaved(site.server).at(-1)).toMatchObject({ githubAs: GithubAs.OWNER, publicAddress: 'https://lgtm.example' });

  // Git messages opens the single Small jobs ladder.
  await page.goto(`${site.origin}/#/settings?section=git`);
  await expect(page.getByRole('link', { name: 'Small jobs ladder', ...exact })).toHaveAttribute('href', '#/settings?section=models');
  await expect(page.getByRole('combobox', { name: 'Model', ...exact })).toHaveCount(0);
});

settingsTest('About shows local storage even with a second client', async ({ page, site }) => {
  site.server.state.localStorage = true;
  await page.goto(`${site.origin}/#/settings?section=about`);
  const pane = page.locator('.svc-pane');
  await expect(pane.locator('.svc-row', { hasText: 'SQLite' })).toContainText('Answers');
  await expect(pane.locator('.svc-row', { hasText: 'Local secret storage' })).toContainText('Ready');
  await expect(pane).not.toContainText('OpenBao');
});

settingsTest('About shows the server, checks for an update and restarts the server', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/settings?section=about`);
  const pane = page.locator('.svc-pane');
  await expect(pane).toContainText('LGTM Studio 0.9.0');
  await expect(pane.locator('.svc-row', { hasText: 'Data folder' })).toContainText('~/.local/share/lgtm');
  await expect(pane.locator('.svc-row', { hasText: 'PostgreSQL' })).toContainText('Answers');
  await expect(pane.locator('.svc-row', { hasText: 'OpenBao' })).toContainText('Ready');
  await expect(pane.locator('.svc-row', { hasText: 'Machines' })).toContainText('1 of 2 online');
  await expect(pane.locator('.svc-row', { hasText: 'Licence' })).toContainText('Apache License 2.0');
  await page.getByRole('button', { name: 'Check for an update', ...exact }).click();
  await expect(pane).toContainText('No release source is set');
  await page.getByRole('button', { name: 'Check for an update', ...exact }).click();
  await expect(pane).toContainText('LGTM Studio 1.0.0 is available');
  await page.getByRole('button', { name: 'Restart', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Restart', ...exact }).click();
  await expect(toast(page)).toContainText('The server is restarting.');
  expect(site.server.callsOf('restartServer')).toHaveLength(1);
});

settingsTest('restart stays pending until either reply and closes after it', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/settings?section=about`);
  const dialog = page.getByRole('dialog', { name: 'Restart the service?', ...exact });
  const restart = page.getByRole('button', { name: 'Restart', ...exact });
  for (const refused of [false, true]) {
    let releaseReply!: () => void;
    site.server.state.restartRefused = refused;
    site.server.state.restartReply = new Promise<void>((resolve) => { releaseReply = resolve; });
    try {
      await restart.click();
      await dialog.getByRole('button', { name: 'Restart', ...exact }).click();
      await expect.poll(() => site.server.callsOf('restartServer').length).toBe(refused ? 2 : 1);
      await expect(dialog.getByRole('button', { name: 'The server is restarting.', ...exact })).toBeDisabled();
    } finally {
      releaseReply();
    }
    await expect(dialog).toHaveCount(0);
    await expect(toast(page)).toContainText(refused ? 'The server could not restart.' : 'The server is restarting.');
  }
});

settingsTest('the machine budget explains the admission targets and keeps headroom at Maximum', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/machines`);
  await page.getByRole('button', { name: 'Show details for Studio host', ...exact }).click();
  const level = page.getByRole('combobox', { name: 'Resource usage on Studio host', ...exact });
  await expect(level).toHaveValue('balanced');
  await expect(level.locator('option')).toHaveText(['Low', 'Balanced', 'High', 'Maximum']);
  const info = page.getByRole('button', { name: 'About resource usage', ...exact });
  const help = page.getByRole('tooltip');
  await info.hover();
  await expect(help).toContainText('90% CPU');
  await page.mouse.move(0, 0);
  await expect(help).toBeHidden();
  await info.focus();
  await expect(help).toContainText('at least 10%');
  await info.press('Escape');
  await expect(help).toBeHidden();
  await info.click();
  await page.mouse.move(0, 0);
  await expect(help).toContainText('30% disk stall');
  await info.click();
  await expect(help).toBeHidden();
  await level.selectOption('maximum');
  await expect(toast(page)).toContainText('Studio host now uses Maximum.');
  expect(site.server.callsOf('setResourceUsage').map(c => c.body)).toEqual([{ id: machine.id, level: 'maximum', projectId: '' }]);
});

settingsTest('the machine budget uses a fresh key after a lost reply and an intervening selection', async ({ page, site }) => {
  await page.route(`**/${RunnerService.typeName}/SetResourceUsage`, async route => {
    expect((await route.fetch()).ok()).toBe(true);
    await route.abort('connectionfailed');
  }, { times: 1 });
  await page.goto(`${site.origin}/#/machines`);
  await page.getByRole('button', { name: 'Show details for Studio host', ...exact }).click();
  const level = page.getByRole('combobox', { name: 'Resource usage on Studio host', ...exact });
  await level.selectOption('low');
  await expect(toast(page).locator('.toast.error')).toBeVisible();
  await level.selectOption('high');
  await expect(toast(page)).toContainText('Studio host now uses High.');
  await level.selectOption('low');
  await expect(toast(page)).toContainText('Studio host now uses Low.');
  const changes = site.server.callsOf('setResourceUsage');
  expect(changes.map(c => c.body.level)).toEqual(['low', 'high', 'low']);
  expect(changes[2]!.key).toMatch(/^[0-9a-f]{32}$/);
  expect(changes[2]!.key).not.toBe(changes[0]!.key);
});

settingsTest('composing a project name keeps the draft until the owner confirms the rename', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/p/st-project/settings`);
  const name = page.getByRole('textbox', { name: 'Name', ...exact });
  await name.fill('設定');
  for (const key of ['Enter', 'Escape']) {
    await name.dispatchEvent('keydown', { key, isComposing: true, bubbles: true });
    await expect(name).toBeFocused();
    await expect(name).toHaveValue('設定');
  }
  expect(site.server.callsOf('updateProject')).toHaveLength(0);

  await name.fill('設定の同期');
  await name.press('Enter');
  await expect(toast(page)).toContainText('Renamed to 設定の同期');
  expect(site.server.callsOf('updateProject').map((c) => c.body)).toEqual([
    { projectId: 'st-project', name: '設定の同期', goal: undefined, mergeTarget: '' },
  ]);
  await expect(page.getByRole('textbox', { name: 'Goal', ...exact })).toHaveValue('Make the settings real.');
});

settingsTest('a project is renamed, its goal changed, its account chosen, and an archived project restored and deleted', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/p/st-project/settings`);
  await expect(page.getByRole('navigation', { name: 'Settings pages', ...exact }).getByRole('link')).toHaveText(['General', 'Agents', 'Models', 'Workflow']);
  const name = page.getByRole('textbox', { name: 'Name', ...exact });
  await expect(name).toHaveValue('Settings project');
  await name.fill('Real settings');
  await name.press('Enter');
  await expect(toast(page)).toContainText('Renamed to Real settings');
  await page.getByRole('textbox', { name: 'Goal', ...exact }).fill('Make every setting real.');
  await page.getByRole('button', { name: 'Save goal', ...exact }).click();
  await expect(toast(page)).toContainText('Goal saved. The project lead was told.');
  expect(site.server.callsOf('updateProject').map((c) => c.body)).toEqual([
    { projectId: 'st-project', name: 'Real settings', goal: undefined, mergeTarget: '' },
    { projectId: 'st-project', name: undefined, goal: 'Make every setting real.', mergeTarget: '' },
  ]);
  await page.getByRole('combobox', { name: 'On GitHub, appear as', ...exact }).selectOption({ label: 'Me' });
  await expect.poll(() => site.server.callsOf('setProjectSettings').length).toBe(1);
  expect(site.server.callsOf('setProjectSettings')[0]!.body.settings).toMatchObject({ githubAs: GithubAs.OWNER, autoMergeFix: true, nightlyFullRun: true });
  // An active project cannot be deleted.
  await expect(page.getByRole('button', { name: 'Delete project', ...exact })).toBeDisabled();

  // An archived project is restored from its settings.
  await page.goto(`${site.origin}/#/p/st-older/settings`);
  await page.locator('.svc-danger').getByRole('button', { name: 'Restore', ...exact }).click();
  await expect(toast(page)).toContainText('Restored Older project');
  expect(site.server.callsOf('restoreProject').map((c) => c.body)).toEqual([{ projectId: 'st-older' }]);
  await expect(page.getByRole('button', { name: 'Delete project', ...exact })).toBeDisabled();

  // An archived project is deleted, leaves every list, and the page moves to its repository.
  await page.goto(`${site.origin}/#/p/st-old/settings`);
  await page.getByRole('button', { name: 'Delete project', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete project', ...exact }).click();
  await expect(page).toHaveURL(/#\/r\/st-repo$/);
  expect(site.server.callsOf('deleteProject').map((c) => c.body)).toEqual([{ projectId: 'st-old' }]);
  await page.getByRole('link', { name: 'All projects', ...exact }).click();
  await page.getByRole('group', { name: 'Status', ...exact }).getByRole('button', { name: /^Archived/ }).click();
  await expect(page.locator('table')).not.toContainText('Old project');
});

settingsTest('a project removed by the watch leaves its open page', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/p/st-old/settings`);
  await expect(page.getByRole('textbox', { name: 'Name', ...exact })).toHaveValue('Old project');
  site.server.removeProject('st-old');
  await expect(page).toHaveURL(/#\/r\/st-repo$/);
});

settingsTest('a project’s Workflow page sets review and merging over the workflow’s values', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/p/st-project/settings/workflow`);
  const review = page.getByRole('switch', { name: 'Agent review', ...exact });
  await expect(review, 'The workflow’s value shows while the project sets none.').toHaveAttribute('aria-checked', 'true');
  const rounds = page.getByRole('button', { name: 'One round more', ...exact }).locator('..');
  await expect(rounds).toHaveText('3');
  // A lead has no cap of points since the owner's decision of 2026-12-06 (issue 1635).
  await expect(page.getByRole('spinbutton')).toHaveCount(0);
  await expect(page.locator('.page')).not.toContainText('cap of points');
  await review.click();
  await expect(review).toHaveAttribute('aria-checked', 'false');
  await page.getByRole('button', { name: 'One round more', ...exact }).click();
  await expect(rounds).toHaveText('4');
  await page.getByRole('switch', { name: 'Fix sprints merge on their own', ...exact }).click();
  await expect.poll(() => site.server.callsOf('setProjectSettings').length).toBe(3);
  const sent = site.server.callsOf('setProjectSettings').map((c) => c.body.settings);
  expect(sent[0]).toMatchObject({ agentReview: false, autoMergeFix: true });
  expect(sent[1]).toMatchObject({ agentReview: false, fullRounds: 4 });
  expect(sent[2]).toMatchObject({ agentReview: false, fullRounds: 4, autoMergeFix: false });
  expect(new Set(site.server.calls.map((c) => c.key)).size, 'Every change has its own request key.').toBe(site.server.calls.length);
});

settingsTest('All projects restores an archived project from its row', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/projects`);
  await page.getByRole('group', { name: 'Status', ...exact }).getByRole('button', { name: /^Archived/ }).click();
  await page.getByRole('button', { name: 'Restore Old project', ...exact }).click();
  await expect(toast(page)).toContainText('Restored Old project');
  expect(site.server.callsOf('restoreProject').map((c) => c.body)).toEqual([{ projectId: 'st-old' }]);
  await expect(page.getByRole('button', { name: 'Restore Old project', ...exact })).toHaveCount(0);
});

settingsTest('Generate in Git writes a commit message, and a refusal shows its sentence', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/p/st-project/git`);
  const message = page.getByRole('textbox', { name: 'Commit message', ...exact });
  await expect(page.locator('.git-groups')).toContainText('app.ts');
  await page.getByRole('button', { name: 'Generate', ...exact }).click();
  await expect(message).toHaveValue('Change the answer to 42');
  expect(site.server.callsOf('generateCommitMessage')[0]!.body).toEqual({ checkout: { case: 'agentId', value: 'st-lead' } });
  site.server.state.generateRefused = true;
  await page.getByRole('button', { name: 'Generate', ...exact }).click();
  await expect(toast(page)).toContainText('The model for Git messages is not available on this machine.');
});
