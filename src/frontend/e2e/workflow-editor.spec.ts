// Settings → Stall watch, Settings → Workflow and the Workflows page on a server (item s2-rest-D-W of
// docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The website is the real build. A fixture server answers the watches that the pages need, SettingsService and
// WorkflowService, and keeps the overrides and their versions in memory, so each check sees what the website sent and
// what it drew. The paired checks D1 to D5 run the real server and client; these checks cover the website's half.
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { GithubAs, ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { MoveActor, PhaseScope, ReviewVendorRule, SprintLane, WorkService, type Workflow } from '@lgtm/api/work';
import { WorkflowScope, WorkflowService } from '@lgtm/api/workflows';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'wf-machine', name: 'Studio host', state: ClientState.ONLINE, agentLimit: 4, hostsServer: true };
const folder = { id: 'wf-folder', clientId: machine.id, resolvedPath: '/fixture/wf' };
const repository = { id: 'wf-repo', name: 'Workflow repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'wf-project', name: 'Workflow project', goal: 'Edit the build loop.', leadAgentId: 'wf-lead', repositoryId: repository.id, folderId: folder.id,
  clientId: machine.id, branch: 'lgtm/workflow-project', kind: ProjectKind.WORK, archived: false, settings: { autoMergeFix: true, nightlyFullRun: true } };
const lead = { id: 'wf-lead', name: 'Project lead', projectId: project.id, clientId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.STOPPED, threadRevision: 1n };

// The shipped workflow of the fixture: a phase of the project and three of a sprint, none with blocks.
const shipped = {
  version: 1, name: 'Build loop',
  phases: [
    { id: 'define', name: 'Define', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED, steps: 'Agree the end result.', first: true },
    { id: 'plan', name: 'Plan', scope: PhaseScope.SPRINT, lane: SprintLane.PLANNED, steps: 'Write the plan.', first: true },
    { id: 'build', name: 'Build', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS, steps: 'Build the plan.' },
    { id: 'done', name: 'Done', scope: PhaseScope.SPRINT, lane: SprintLane.DONE, steps: '' },
  ],
  moves: [
    { fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.LEAD, label: 'Plans agreed' },
    { fromPhaseId: 'build', toPhaseId: 'plan', by: MoveActor.LEAD, label: 'Plan wrong' },
    { fromPhaseId: 'build', toPhaseId: 'done', by: MoveActor.LEAD, gate: 'tasks_done', label: 'All teams merged' },
  ],
  settings: { tests: true, agentReview: true, planReview: true, reviewVendor: ReviewVendorRule.OTHER_PREFERRED, testsFirst: true,
    leadCapPoints: 0, stuckPoints: 12, stuckSharePercent: 30, stuckRounds: 3, fullRounds: 3, approvalFromRound: 5, mockupApprovalBeforePlanning: true },
};
// The mock's values of the stall watch.
const stall = { on: true, workerMinutes: 10, leadMinutes: 20, assignedMinutes: 5, wakeOnce: true, replaceAfter: 3, usageWaitMinutes: 5, usageTries: 12, crashRestarts: 1, teamIdleMinutes: 60 };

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
interface Kept { version: number; savedAt: number; workflow: Workflow }

// The checks of the fixture's validation, a few of the server's rules with the server's sentences.
function problemsOf(w: Workflow): string[] {
  const problems: string[] = [];
  const phases = new Set(w.phases.map((p) => p.id));
  for (const p of w.phases) {
    if (!p.name.trim()) problems.push(`The phase "${p.id}" has a name that is missing or not valid.`);
    for (const b of p.blocks) if (!b.name.trim()) problems.push(`The block "${b.id}" has a name that is missing or not valid.`);
  }
  w.moves.forEach((m, i) => { if (!phases.has(m.fromPhaseId) || !phases.has(m.toPhaseId)) problems.push(`Move ${i + 1} names a phase that the workflow does not have.`); });
  return problems;
}

function fixture() {
  const calls: Call[] = [];
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    calls.push({ method, key: context.requestHeader.get('Lgtm-Request-Key'), body });
  };
  const state = {
    settings: { revision: 7n, removeAgentCredits: false, publicAddress: '', githubAs: GithubAs.UNSPECIFIED, stall: { ...stall } } as Record<string, unknown> & { revision: bigint },
    // The overrides by their place: 'service', or the identifier of a repository.
    overrides: new Map<string, Kept[]>(),
    clock: Date.parse('2026-12-02T09:00:00Z'),
  };
  const settingsFeed = feed<object>();
  const view = () => ({ settings: state.settings, effectivePublicAddress: 'https://127.0.0.1:8443' });
  const placeOf = (scope: WorkflowScope, repositoryId?: string) => {
    if (scope === WorkflowScope.SERVICE) return 'service';
    if (scope === WorkflowScope.REPOSITORY && repositoryId === repository.id) return repository.id;
    if (scope === WorkflowScope.REPOSITORY) throw new ConnectError('The repository was not found.', Code.NotFound);
    return null;
  };
  const latest = (place: string) => state.overrides.get(place)?.at(-1);
  const save = (place: string, workflow: Workflow) => {
    const kept = state.overrides.get(place) ?? [];
    const version = (kept.at(-1)?.version ?? 0) + 1;
    state.clock += 60_000;
    state.overrides.set(place, [...kept, { version, savedAt: state.clock, workflow }].slice(-20));
    return version;
  };
  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: 1, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, SettingsService.typeName, WorkflowService.typeName],
    }));
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [machine] } } };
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
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [lead] } } };
      await untilAborted(signal);
    });
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts,
      WorkService.method.watchProjectStages, AgentService.method.watchThread, AgentService.method.watchHarnessChoices]) {
      controlledAgentWatch(method).register(router);
    }
    router.rpc(WorkService.method.getWorkflow, () => ({ workflow: shipped }));

    router.service(SettingsService, {
      watchServiceSettings: (_, { signal }) => settingsFeed.open(() => ({ change: { case: 'all', value: { views: [view()] } } }), signal),
      setServiceSettings: (request, context) => {
        record('setServiceSettings', context, { baseRevision: request.baseRevision, settings: request.settings });
        if (request.baseRevision !== state.settings.revision) throw new ConnectError('The settings changed since you opened them.', Code.Aborted);
        state.settings = { ...request.settings, revision: state.settings.revision + 1n } as typeof state.settings;
        settingsFeed.send({ change: { case: 'saved', value: view() } });
        return { settings: state.settings };
      },
    });

    router.service(WorkflowService, {
      listWorkflows: (_, context) => {
        record('listWorkflows', context, {});
        const entries: object[] = [{ scope: WorkflowScope.SHIPPED, name: shipped.name, version: 0, projects: state.overrides.size ? 0 : 1 }];
        const service = latest('service');
        if (service) entries.push({ scope: WorkflowScope.SERVICE, name: service.workflow.name, version: service.version, savedAt: timestampFromMs(service.savedAt), projects: latest(repository.id) ? 0 : 1 });
        const own = latest(repository.id);
        if (own) entries.push({ scope: WorkflowScope.REPOSITORY, repositoryId: repository.id, name: own.workflow.name, version: own.version, savedAt: timestampFromMs(own.savedAt), projects: 1 });
        return { entries };
      },
      getWorkflowDefinition: (request) => {
        const place = placeOf(request.scope, request.repositoryId);
        if (!place) return { workflow: shipped, version: 0, versions: [] };
        const kept = state.overrides.get(place);
        if (!kept?.length) throw new ConnectError('The workflow was not found.', Code.NotFound);
        const one = request.version === undefined ? kept.at(-1)! : kept.find((k) => k.version === request.version);
        if (!one) throw new ConnectError('That version is no longer kept.', Code.NotFound);
        return { workflow: one.workflow, version: one.version, versions: [...kept].reverse().map((k) => ({ version: k.version, savedAt: timestampFromMs(k.savedAt) })) };
      },
      validateWorkflow: (request, context) => {
        record('validateWorkflow', context, { workflow: request.workflow });
        return { problems: problemsOf(request.workflow!).map((reason) => ({ reason })) };
      },
      saveWorkflow: (request, context) => {
        record('saveWorkflow', context, { scope: request.scope, repositoryId: request.repositoryId, baseVersion: request.baseVersion, workflow: request.workflow });
        const place = placeOf(request.scope, request.repositoryId);
        if (!place) throw new ConnectError('The default workflow is read-only.', Code.InvalidArgument);
        if ((latest(place)?.version ?? 0) !== request.baseVersion) throw new ConnectError('The workflow changed since you opened it.', Code.Aborted);
        if (problemsOf(request.workflow!).length) throw new ConnectError('The workflow is not valid.', Code.InvalidArgument);
        return { version: save(place, request.workflow!) };
      },
      deleteWorkflow: (request, context) => {
        record('deleteWorkflow', context, { scope: request.scope, repositoryId: request.repositoryId });
        const place = placeOf(request.scope, request.repositoryId);
        if (place) state.overrides.delete(place);
        return {};
      },
    });
  }
  return {
    routes, calls, state,
    callsOf: (method: string) => calls.filter((c) => c.method === method),
    /** Another page saves a version of the place, as a second browser would. */
    saveElsewhere(place: string, edit: (w: Workflow) => void) {
      const w = structuredClone(latest(place)!.workflow);
      edit(w);
      save(place, w);
    },
  };
}

type Fixture = ReturnType<typeof fixture>;
const workflowTest = test.extend<{ site: { origin: string; server: Fixture } }>({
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
workflowTest.use({ ignoreHTTPSErrors: true });
workflowTest.beforeEach(({}, info) => {
  workflowTest.skip(info.project.name === 'phone', 'The phone draws the same pages in one column; the desktop run covers the calls.');
});

const stallSaved = (server: Fixture) => server.callsOf('setServiceSettings').map((c) => (c.body.settings as { stall: typeof stall }).stall);
const saves = (server: Fixture) => server.callsOf('saveWorkflow');
const status = (page: Page) => page.locator('.wfl-state');

workflowTest('Stall watch shows the mock\'s values from the server and saves each change on the revision that the page read', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/settings?section=stall-watch`);
  const values: [string, number][] = [['Assigned, not started', 5], ['Worker, no output', 10], ['Lead, no output', 20], ['Replace the worker', 3],
    ['Wait after a usage limit', 5], ['Try again', 12], ['Restart after a crash', 1], ['Close an idle team', 60]];
  for (const [name, value] of values) await expect(page.getByRole('spinbutton', { name, ...exact })).toHaveValue(String(value));
  await expect(page.getByRole('switch', { name: 'Stall watch', ...exact })).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByRole('switch', { name: 'Wake it once first', ...exact })).toHaveAttribute('aria-checked', 'true');

  // A number is saved when the field is left, with every other value as the server sent it.
  const worker = page.getByRole('spinbutton', { name: 'Worker, no output', ...exact });
  await worker.fill('15');
  await worker.press('Tab');
  await expect.poll(() => stallSaved(site.server).length).toBe(1);
  expect(stallSaved(site.server)[0]).toMatchObject({ ...stall, workerMinutes: 15 });
  expect(site.server.callsOf('setServiceSettings')[0]!.body.baseRevision).toBe(7n);
  expect(site.server.callsOf('setServiceSettings')[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  await expect(worker).toHaveValue('15');

  // A value outside the contract's range is not sent, and the field shows the stored value again.
  const idle = page.getByRole('spinbutton', { name: 'Close an idle team', ...exact });
  await idle.fill('2');
  await idle.press('Tab');
  await expect(idle).toHaveValue('60');

  // Switches save at once, on the revision that the last save made.
  await page.getByRole('switch', { name: 'Wake it once first', ...exact }).click();
  await expect.poll(() => stallSaved(site.server).length).toBe(2);
  expect(stallSaved(site.server)[1]).toMatchObject({ workerMinutes: 15, wakeOnce: false });
  expect(site.server.callsOf('setServiceSettings')[1]!.body.baseRevision).toBe(8n);
  await page.getByRole('switch', { name: 'Stall watch', ...exact }).click();
  await expect.poll(() => stallSaved(site.server).length).toBe(3);
  expect(stallSaved(site.server)[2]).toMatchObject({ on: false });
  await expect(page.getByRole('switch', { name: 'Stall watch', ...exact })).toHaveAttribute('aria-checked', 'false');
});

workflowTest('Settings → Workflow shows the order and sets the defaults of the service\'s override, cloning the shipped workflow first', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/settings?section=workflow`);
  const overrides = page.getByRole('list', { name: 'Your overrides', ...exact });
  await expect(overrides).toContainText('Not found. The default is used.');
  const repositories = page.getByRole('list', { name: 'One repository', ...exact });
  await expect(repositories.getByRole('link', { name: 'Workflow repository', ...exact })).toBeVisible();
  await expect(repositories).toContainText('No .lgtm folder');
  await expect(page.getByRole('switch', { name: 'Agent review', ...exact })).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByRole('spinbutton', { name: 'Review rounds', ...exact })).toHaveValue('3');

  // The first change clones the shipped workflow as the service's override, with the change.
  await page.getByRole('switch', { name: 'Agent review', ...exact }).click();
  await expect.poll(() => saves(site.server).length).toBe(1);
  const first = saves(site.server)[0]!;
  expect(first.body).toMatchObject({ scope: WorkflowScope.SERVICE, baseVersion: 0 });
  expect(first.key).toMatch(/^[0-9a-f]{32}$/);
  const clone = first.body.workflow as Workflow;
  expect(clone.phases.map((p) => p.id)).toEqual(['define', 'plan', 'build', 'done']);
  expect(clone.settings).toMatchObject({ agentReview: false, testsFirst: true, fullRounds: 3 });
  await expect(overrides).toContainText('Version 1');
  await expect(page.getByRole('switch', { name: 'Agent review', ...exact })).toHaveAttribute('aria-checked', 'false');

  // The next change edits that override's latest version.
  const rounds = page.getByRole('spinbutton', { name: 'Review rounds', ...exact });
  await rounds.fill('5');
  await rounds.press('Tab');
  await expect.poll(() => saves(site.server).length).toBe(2);
  expect(saves(site.server)[1]!.body).toMatchObject({ scope: WorkflowScope.SERVICE, baseVersion: 1 });
  expect((saves(site.server)[1]!.body.workflow as Workflow).settings).toMatchObject({ agentReview: false, fullRounds: 5 });
  await expect(overrides).toContainText('Version 2');

  // A repository's own override shows after "Check again", which reads the files again.
  site.server.state.overrides.set(repository.id, [{ version: 1, savedAt: Date.now(), workflow: clone }]);
  const before = site.server.callsOf('listWorkflows').length;
  await page.getByRole('button', { name: 'Check again', ...exact }).click();
  await expect.poll(() => site.server.callsOf('listWorkflows').length).toBe(before + 1);
  await expect(repositories).toContainText('.lgtm/build-loop.json');
});

workflowTest('The Workflows page clones, edits, checks, saves, restores and deletes a repository\'s override', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/workflows`);
  const list = page.getByRole('list', { name: 'Workflows', ...exact });
  await expect(list.getByRole('button', { name: 'Build loop', ...exact })).toBeVisible();
  await expect(list).toContainText('Default, read-only');
  // The shipped phases are drawn, each without blocks as one block of its lead.
  const picture = page.getByRole('region', { name: 'Workflow phases', ...exact });
  await expect(picture.locator('.wfl-phase h3')).toHaveText(['1. Define →', '2. Plan →', '3. Build →', '4. Done →']);
  await expect(picture.locator('.wfl-phase').nth(0).locator('.wfl-block')).toContainText('Project lead');
  await expect(picture.locator('.wfl-phase').nth(2).locator('.wfl-block')).toContainText('Team lead');
  await expect(picture.locator('.wfl-phase').nth(2)).toContainText('All teams merged');
  await expect(page.getByRole('button', { name: 'Save', ...exact })).toHaveCount(0);

  // Clone the shipped workflow as the repository's override.
  await page.getByRole('combobox', { name: 'Repository', ...exact }).selectOption({ label: 'Workflow repository' });
  await page.getByRole('button', { name: 'Clone', ...exact }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: 'Workflow name', ...exact }).fill('Repository loop');
  await dialog.getByRole('combobox', { name: 'Save in', ...exact }).selectOption({ label: 'This repository: Workflow repository' });
  await dialog.getByRole('button', { name: 'Create copy', ...exact }).click();
  await expect.poll(() => saves(site.server).length).toBe(1);
  expect(saves(site.server)[0]!.body).toMatchObject({ scope: WorkflowScope.REPOSITORY, repositoryId: repository.id, baseVersion: 0 });
  expect((saves(site.server)[0]!.body.workflow as Workflow).name).toBe('Repository loop');
  await expect(list.getByRole('button', { name: 'Repository loop', ...exact })).toHaveAttribute('aria-current', 'true');
  await expect(page.locator('.wfl-content .wfl-toolbar').first()).toContainText('Version 1');

  // Add a phase after Build, with a block of a reviewer and its steps.
  await picture.getByRole('button', { name: '3. Build →', ...exact }).click();
  await page.getByRole('button', { name: 'Add phase', ...exact }).click();
  await page.getByRole('textbox', { name: 'Phase name', ...exact }).fill('Check');
  await page.getByRole('textbox', { name: 'Block name', ...exact }).fill('Read the change');
  await page.getByRole('combobox', { name: 'Role', ...exact }).selectOption({ label: 'Reviewer' });
  await page.getByRole('textbox', { name: 'Block steps', ...exact }).fill('Read every changed file.');
  await expect(picture.locator('.wfl-phase h3')).toHaveText(['1. Define →', '2. Plan →', '3. Build →', '4. Check →', '5. Done →']);

  // A problem shows before a save, and the save waits until it is gone.
  await page.getByRole('textbox', { name: 'Phase name', ...exact }).fill('');
  await expect(status(page)).toContainText('has a name that is missing or not valid.');
  await expect(page.getByRole('button', { name: 'Save as version 2', ...exact })).toBeDisabled();
  await page.getByRole('textbox', { name: 'Phase name', ...exact }).fill('Check');
  await expect(status(page)).toHaveText('Unsaved changes');

  // A move from Build to the new block, with a gate and the owner, and a changed setting.
  await page.getByRole('combobox', { name: 'Move from', ...exact }).selectOption({ label: 'Build' });
  await page.getByRole('combobox', { name: 'Move to', ...exact }).selectOption({ label: 'Check: Read the change' });
  await page.getByRole('textbox', { name: 'Move when', ...exact }).fill('Built');
  await page.getByRole('combobox', { name: 'Gate', ...exact }).selectOption({ label: 'tasks_done' });
  await page.getByRole('combobox', { name: 'Moved by', ...exact }).selectOption({ label: 'The owner' });
  await page.getByRole('button', { name: 'Add move', ...exact }).click();
  await page.getByRole('checkbox', { name: 'Agent review', ...exact }).uncheck();
  const mockupApproval = page.getByRole('checkbox', { name: 'Approve mockups before planning', ...exact });
  await expect(mockupApproval).toBeChecked();
  await mockupApproval.uncheck();
  await expect(status(page)).toHaveText('Unsaved changes');

  await page.getByRole('button', { name: 'Save as version 2', ...exact }).click();
  await expect(status(page)).toHaveText('Saved as version 2');
  const second = saves(site.server)[1]!;
  expect(second.body).toMatchObject({ scope: WorkflowScope.REPOSITORY, repositoryId: repository.id, baseVersion: 1 });
  const saved = second.body.workflow as Workflow;
  expect(saved.phases.map((p) => p.name)).toEqual(['Define', 'Plan', 'Build', 'Check', 'Done']);
  const check = saved.phases[3]!;
  expect(check.scope).toBe(PhaseScope.SPRINT);
  expect(check.blocks).toHaveLength(1);
  expect(check.blocks[0]).toMatchObject({ name: 'Read the change', role: AgentRole.REVIEWER, steps: 'Read every changed file.' });
  expect(saved.moves.at(-1)).toMatchObject({ fromPhaseId: 'build', fromBlockId: '', toPhaseId: check.id, toBlockId: check.blocks[0]!.id,
    label: 'Built', gate: 'tasks_done', by: MoveActor.OWNER });
  expect(saved.settings?.agentReview).toBe(false);
  expect(saved.settings?.mockupApprovalBeforePlanning).toBe(false);
  await expect(mockupApproval).not.toBeChecked();

  // Another page saves version 3. A save on version 2 is refused with the server's sentence.
  site.server.saveElsewhere(repository.id, (w) => { w.name = 'Changed elsewhere'; });
  await page.getByRole('textbox', { name: 'Workflow name', ...exact }).fill('Repository loop, again');
  await page.getByRole('button', { name: 'Save as version 3', ...exact }).click();
  await expect(page.locator('.wfl').getByRole('alert')).toHaveText('The workflow changed since you opened it.');

  // Discarding edits belongs to the page.
  await page.getByRole('button', { name: 'Discard changes', ...exact }).click();
  await expect(page.getByRole('textbox', { name: 'Workflow name', ...exact })).toHaveValue('Repository loop');
  await expect(status(page)).toHaveText('No unsaved changes');

  // Opening the override again reads version 3. Restoring version 1 is an ordinary save of its copy.
  await list.getByRole('button', { name: 'Build loop', ...exact }).click();
  await list.getByRole('button', { name: 'Changed elsewhere', ...exact }).click();
  await page.getByRole('button', { name: 'Version 3', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Version 1/ }).click();
  await expect(status(page)).toHaveText('Version 1 is in the editor, not saved');
  await expect(picture.locator('.wfl-phase h3')).toHaveText(['1. Define →', '2. Plan →', '3. Build →', '4. Done →']);
  await page.getByRole('button', { name: 'Save as version 4', ...exact }).click();
  await expect(status(page)).toHaveText('Saved as version 4');
  const restored = saves(site.server).at(-1)!;
  expect(restored.body).toMatchObject({ baseVersion: 3 });
  expect((restored.body.workflow as Workflow).name).toBe('Repository loop');
  expect((restored.body.workflow as Workflow).phases).toHaveLength(4);

  // Deleting the override removes it, and the page opens the next workflow.
  await page.getByRole('button', { name: 'Delete', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete workflow', ...exact }).click();
  await expect.poll(() => site.server.callsOf('deleteWorkflow').length).toBe(1);
  expect(site.server.callsOf('deleteWorkflow')[0]!.body).toMatchObject({ scope: WorkflowScope.REPOSITORY, repositoryId: repository.id });
  expect(site.server.callsOf('deleteWorkflow')[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  await expect(list.getByRole('button')).toHaveText(['Build loop']);
  await expect(list.getByRole('button', { name: 'Build loop', ...exact })).toHaveAttribute('aria-current', 'true');
});
