import { create, toBinary, toJson, type MessageInitShape } from '@bufbuild/protobuf';
import { ConnectionService } from '@lgtm/api/connections';
import { RunnerSchema, RunnerState, type Runner, type WatchRunnersResponseSchema } from '@lgtm/api/runners';
import {
  AddRepositoryResponseSchema, CreateRepositoryResponseSchema, InspectFolderResponseSchema, ProjectService, RepositoryFolderSchema,
  RepositorySchema, type Repository, type WatchRepositoriesResponseSchema,
} from '@lgtm/api/projects';
import { expect, type Locator, type Page } from '@playwright/test';
import {
  controlledWatch, observeWebsite, procedure, serveRepositorySession,
  serveWebsite, sessionRegistry, test,
} from './support/repository-server';
import { passWelcome } from './support/welcome';

const exact = { exact: true };
const inspectPath = '/' + ProjectService.typeName + '/' + ProjectService.method.inspectFolder.name;
const addPath = '/' + ProjectService.typeName + '/' + ProjectService.method.addRepository.name;
// The Machines page also reads the requests to add a computer.
const reads: readonly string[] = [procedure.discovery, procedure.signIn, procedure.machines, procedure.repositories, '/lgtm.v1.RunnerService/ListRunnerInvitations'];

const machine = (id: string, name: string, state = RunnerState.ONLINE) =>
  create(RunnerSchema, { id, name, state, workspace: '/workspaces/' + id });
const offline = machine('offline', 'Offline build machine', RunnerState.OFFLINE);
const first = machine('studio', 'Online machine for repository integration and build verification');
const second = machine('worker', 'Online machine for cross-platform checkout and browser verification');
const waiting = machine('waiting', 'Machine awaiting approval', RunnerState.WAITING_FOR_APPROVAL);
const fleet = [offline, first, second, waiting];
const namedRepository = (id: string, name: string) => create(RepositorySchema, { id, name, mainBranch: 'trunk' });

function checkout(repository: Repository, id: string, runnerId: string, resolvedPath: string) {
  const folder = create(RepositoryFolderSchema, { id, runnerId, resolvedPath });
  return { repository: create(RepositorySchema, { ...repository, folders: [...repository.folders, folder] }), folder };
}

const projects = namedRepository('018f2ad2-abcd-7456-8123-000000000101', 'Repository for reviewing watched attachments and restored project forms');
const existing = checkout(projects, '018f2ad2-abcd-7456-8123-000000000102', first.id, '/workspaces/studio/project');

type MachineFrame = MessageInitShape<typeof WatchRunnersResponseSchema>;
type RepositoryFrame = MessageInitShape<typeof WatchRepositoriesResponseSchema>;
type Rig = {
  web: string;
  origin: string;
  machines: ReturnType<typeof controlledWatch<MachineFrame>>;
  repositories: ReturnType<typeof controlledWatch<RepositoryFrame>>;
};

const entryTest = test.extend<{ rig: Rig }>({
  rig: async ({ website }, use) => {
    const web = await serveWebsite(website);
    const machines = controlledWatch<MachineFrame>();
    const repositories = controlledWatch<RepositoryFrame>();
    try {
      const server = await serveRepositorySession({
        pageOrigin: web.origin, hostname: '127.0.0.1', listener: 'entry', registry: sessionRegistry(),
        controlled: { services: [ProjectService.typeName, ConnectionService.typeName], machines: machines.read, repositories: repositories.read },
      });
      try {
        await use({ web: web.origin, origin: server.origin, machines, repositories });
      } finally {
        await server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});

type Trace = Awaited<ReturnType<typeof observeWebsite>>;

const addDialog = (page: Page) => page.getByRole('dialog', { name: /^Add (?:repository$|.+ to a machine$)/ });
const projectDialog = (page: Page) => page.getByRole('dialog', { name: 'New project', ...exact });
const machineChoice = (form: Locator, name: 'Machine' | 'Run on') => form.getByRole('combobox', { name, ...exact });
const repositoryChoice = (form: Locator) => form.getByRole('combobox', { name: 'Repository', ...exact });
const goalField = (form: Locator) => form.getByRole('textbox', { name: 'Goal', ...exact });
const createButton = (form: Locator) => form.getByRole('button', { name: 'Create project', ...exact });
const addButton = (form: Locator) => form.getByRole('button', { name: 'Add repository', ...exact });
const plus = (page: Page) => page.getByRole('button', { name: 'Add a repository', ...exact });
const cancel = (form: Locator) => form.getByRole('button', { name: 'Cancel', ...exact });
const attachButton = (form: Locator) => form.getByRole('button', { name: /^Add to(?: |$)/ });
const fact = (form: Locator, label: string) => form.getByText(label, exact).locator('+ dd');

async function signIn(page: Page, origin: string) {
  await passWelcome(page);
  await page.getByLabel('Server address', exact).fill(origin);
  await page.getByRole('button', { name: 'Connect', ...exact }).click();
  await page.getByLabel('Password', exact).fill('browser fixture input');
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
}

async function snapshot(rig: Rig, clients: Runner[], repositories: Repository[], index = 0) {
  await expect.poll(() => rig.machines.attempts.length).toBe(index + 1);
  await expect.poll(() => rig.repositories.attempts.length).toBe(index + 1);
  rig.machines.attempts[index]!.send({ change: { case: 'all', value: { runners: clients } }, position: { value: 1n } });
  rig.repositories.attempts[index]!.send({ change: { case: 'all', value: { repositories } }, position: { value: 1n } });
}

async function visit(page: Page, rig: Rig, address: string, clients: Runner[], repos: Repository[] = []) {
  const trace = await observeWebsite(page, [rig.web, rig.origin]);
  await page.goto(rig.web + '/#/home');
  await signIn(page, rig.origin);
  await snapshot(rig, clients, repos);
  await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
  await page.evaluate((address) => { location.hash = address; }, address);
  return trace;
}

async function openNavigation(page: Page) {
  const open = page.getByRole('button', { name: 'Open navigation', ...exact });
  if (page.viewportSize()?.width === 390 && !await page.locator('.drawer-open').count()) {
    await open.click();
    await expect(page.locator('.drawer-open')).toBeVisible();
  }
}

async function expectLayout(page: Page, form: Locator, ...controls: Locator[]) {
  await page.clock.runFor(48);
  await expect(page.locator('[role="dialog"]'), 'Exactly one dialog is mounted.').toHaveCount(1);
  await expect(form.locator(':focus'), 'Focus is visible inside the active dialog.').toBeInViewport();
  const overflow = await form.evaluate((dialog) => {
    const regions = { page: document.documentElement, dialog, body: dialog.querySelector('.dialog-body')! };
    return Object.entries(regions).flatMap(([name, { scrollWidth, clientWidth }]) =>
      scrollWidth <= clientWidth + 1 ? [] : [{ name, scrollWidth, clientWidth }]);
  });
  expect.soft(overflow, 'The page, dialog and dialog body fit horizontally.').toEqual([]);
  for (const control of controls) {
    await control.scrollIntoViewIfNeeded();
    await expect(control).toBeInViewport({ ratio: 0.9 });
  }
}

async function finishDialogRender(page: Page) {
  await page.clock.runFor(80);
  await expect(page.locator('.app')).not.toHaveAttribute('inert', '');
}

async function expectCalls(page: Page, trace: Trace, folderCalls: string[] = []) {
  await page.clock.runFor(1000);
  expect(trace.calls.filter((path) => !reads.includes(path)), 'Only the planned folder calls can leave the page.').toEqual(folderCalls);
  expect(trace.errors, 'The browser reports no asynchronous error.').toEqual([]);
  expect(await page.evaluate(() => window.lgtm.store.state.projects.length), 'No project is created in the browser store.').toBe(0);
}

async function saveFolder(page: Page, rig: Rig, value: ReturnType<typeof checkout>, options: {
  typed: string;
  position: bigint;
  target?: string;
  clean: boolean;
  requestKeys: Set<string>;
}) {
  const form = addDialog(page);
  const { folder, repository } = value;
  const remote = 'https://example.invalid/repositories/' + folder.resolvedPath.split('/').at(-1) + '.git';
  const inspectReply = create(InspectFolderResponseSchema, {
    facts: { mainBranch: 'trunk', checkedOutBranch: 'review', clean: options.clean, remote, resolvedPath: folder.resolvedPath },
  });
  const reply = create(AddRepositoryResponseSchema, value);
  const inspectUrl = rig.origin + inspectPath;
  const addUrl = rig.origin + addPath;
  await page.route(inspectUrl, (route) => route.fulfill({ json: toJson(InspectFolderResponseSchema, inspectReply) }));
  let release!: () => void;
  const allowed = new Promise<void>((resolve) => { release = resolve; });
  await page.route(addUrl, async (route) => {
    await allowed;
    await route.fulfill({ json: toJson(AddRepositoryResponseSchema, reply) });
  });
  try {
    const inspect = page.waitForRequest(inspectUrl);
    await form.getByRole('textbox', { name: /^Folder on / }).fill(options.typed);
    await page.clock.runFor(800);
    const inspection = (await inspect).postDataJSON();
    expect(inspection.runnerId === folder.runnerId && inspection.path === options.typed,
      'The inspection uses the selected machine and exact path.').toBe(true);
    await expect(fact(form, 'Base branch')).toHaveText('trunk');
    await expect(fact(form, 'Remote')).toHaveText(remote);
    await expect(fact(form, 'Status')).toHaveText(options.clean
      ? 'A git repository with a clean working tree' : 'This Git repository has uncommitted changes.');
    const pending = page.waitForRequest(addUrl);
    await addButton(form).click();
    const request = await pending;
    const key = request.headers()['lgtm-request-key'];
    expect(Boolean(key && !options.requestKeys.has(key)), 'Each save has its own nonempty request key.').toBe(true);
    if (key) options.requestKeys.add(key);
    const add = request.postDataJSON();
    expect(add.runnerId === folder.runnerId && add.path === options.typed && add.repositoryId === options.target,
      'The save uses the selected machine, exact path and optional target.').toBe(true);
    rig.repositories.attempts[0]!.send({ change: { case: 'saved', value: repository }, position: { value: options.position } });
    await expect.poll(() => page.evaluate(({ repositoryId, folderId }) =>
      window.lgtm.store.state.repos.find((row) => row.id === repositoryId)?.folderRecords?.find((row) => row.id === folderId),
    { repositoryId: repository.id, folderId: folder.id })).toMatchObject({
      id: folder.id, runnerId: folder.runnerId, resolvedPath: folder.resolvedPath,
    });
    await expect(form.getByRole('button', { name: 'Adding…', ...exact })).toBeDisabled();
    release();
    await expect(form).toHaveCount(0);
  } finally {
    release();
    await page.unroute(inspectUrl);
    await page.unroute(addUrl);
  }
}

async function opensSavedCheckout(page: Page, value: ReturnType<typeof checkout>) {
  const { repository, folder } = value;
  const address = '/r/' + repository.id;
  await openNavigation(page);
  const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
  const link = tree.getByRole('link', { name: repository.name, ...exact });
  await expect(link).toHaveCount(1);
  await expect(link).toHaveAttribute('href', '#' + address);
  await link.click();
  await expect(page.getByText(folder.resolvedPath, exact)).toBeVisible();

  await page.evaluate(() => { location.hash = '/home'; });
  await expect(page).toHaveURL(/#\/home$/);
  await page.keyboard.press('ControlOrMeta+k');
  const switcher = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  const search = switcher.getByRole('textbox');
  await search.fill(repository.name);
  const option = switcher.getByRole('option').filter({ has: page.getByText(repository.name, exact) });
  await expect(option).toHaveCount(1);
  await option.click();
  await expect(switcher).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp('#' + address + '(?:/center)?$'));
  await expect(page.getByText(folder.resolvedPath, exact)).toBeVisible();
  await expect(page.locator('.main').getByText('No projects', exact)).toBeVisible();
  await expect(page.locator('.term, .term-none, [aria-label="Terminal sessions"], [aria-label="Project views"]')).toHaveCount(0);
}

entryTest('add uses the sidebar or the opening machine', async ({ page, rig }) => {
  const trace = await visit(page, rig, '/machines', fleet);
  const form = addDialog(page);
  const a = checkout(namedRepository('018f2ad2-abcd-7456-8123-000000000111', 'Sidebar checkout'),
    '018f2ad2-abcd-7456-8123-000000000112', second.id, '/workspaces/worker/sidebar-resolved');
  const b = checkout(namedRepository('018f2ad2-abcd-7456-8123-000000000121', 'Machines checkout'),
    '018f2ad2-abcd-7456-8123-000000000122', second.id, '/workspaces/worker/machines-resolved');
  const requestKeys = new Set<string>();
  const chooser = machineChoice(form, 'Machine');

  await page.getByRole('button', { name: 'Show details for ' + second.name, ...exact }).click();
  await page.getByRole('button', { name: 'Add repository', ...exact }).click();
  await expect(chooser, 'The opened machine takes precedence over the first online machine.').toHaveValue(second.id);
  await cancel(form).click();
  await finishDialogRender(page);
  await page.getByRole('button', { name: 'Actions for ' + second.name, ...exact }).click();
  await page.getByRole('menuitem', { name: 'Add repository', ...exact }).click();
  await expect(chooser, 'The machine menu supplies its own opener.').toHaveValue(second.id);
  await saveFolder(page, rig, b, { typed: '/workspaces/worker/machines alias', position: 2n, clean: false, requestKeys });
  await finishDialogRender(page);

  await openNavigation(page);
  await expect(plus(page)).toHaveAttribute('data-tip', 'Add a repository');
  await plus(page).click();
  await page.getByRole('menuitem', { name: 'Import an existing repository' }).click();
  await expect(form, 'Import opens the existing Add repository dialog.').toBeVisible();
  await expect(chooser).toHaveValue(first.id);
  await expect(chooser.getByRole('option', { name: waiting.name })).toHaveCount(0);
  await chooser.selectOption(second.id);
  const unrelated = machine('unrelated', 'Newly watched unrelated machine');
  rig.machines.attempts[0]!.send({ change: { case: 'saved', value: unrelated }, position: { value: 2n } });
  await expect(chooser.getByRole('option', { name: unrelated.name, ...exact })).toHaveCount(1);
  await expect(chooser).toHaveValue(second.id);
  await expectLayout(page, form, chooser, addButton(form), cancel(form));
  await saveFolder(page, rig, a, { typed: '/workspaces/worker/sidebar alias', position: 3n, clean: true, requestKeys });

  await page.reload();
  await snapshot(rig, fleet, [a.repository, b.repository], 1);
  for (const value of [a, b]) await opensSavedCheckout(page, value);
  await expectCalls(page, trace, [inspectPath, addPath, inspectPath, addPath]);
});

for (const [name, initial] of [['zero machines', []], ['offline-only machines', [offline, waiting]]] as const) {
  entryTest('both dialogs have an empty machine choice with ' + name, async ({ page, rig }) => {
    const trace = await visit(page, rig, '/projects', [...initial], [existing.repository]);
    const form = projectDialog(page);
    const add = addDialog(page);
    const addMachine = machineChoice(add, 'Machine');
    const runOn = machineChoice(form, 'Run on');
    const newProject = page.locator('.main').getByRole('button', { name: 'New project', ...exact });
    // Item 6 already supplies the folder form. The sidebar entry is tested separately.
    await page.evaluate(() => window.lgtm.act.openDialog({ type: 'add-repository' }));
    const path = add.getByRole('textbox', { name: 'Folder', ...exact });
    await expect(addMachine).toHaveValue('');
    await expect(addMachine.locator('option:checked')).toHaveText('');
    expect(await path.getAttribute('placeholder') ?? '').toBe('');
    await expect(path).toBeEditable();
    await path.fill('/workspaces/machine-not-yet-online');
    await expect(addButton(add)).toBeDisabled();
    await path.press('Enter');
    await expectLayout(page, add, path, addButton(add));
    await expectCalls(page, trace);
    await path.fill('');
    rig.machines.attempts[0]!.send({ change: { case: 'saved', value: second }, position: { value: 2n } });
    await expect(addMachine).toHaveValue(second.id);
    await cancel(add).click();
    await finishDialogRender(page);
    rig.machines.attempts[0]!.send({ change: { case: 'removedId', value: second.id }, position: { value: 3n } });
    await expect.poll(() => page.evaluate((id) => window.lgtm.store.state.machines.some((row) => row.id === id), second.id)).toBe(false);

    await newProject.click();
    await expect(form, 'New project remains usable with no eligible machine.').toBeVisible();
    await expect(runOn).toHaveValue('');
    await expect(runOn.locator('option:checked')).toHaveText('');
    await expect(runOn.getByRole('option', { name: waiting.name })).toHaveCount(0);
    await expect(createButton(form)).toBeDisabled();
    await expect(attachButton(form).and(form.locator(':enabled'))).toHaveCount(0);
    await goalField(form).fill('Keep this goal when a machine becomes available.');
    await goalField(form).press('Enter');
    await expect(form, 'Enter creates nothing without a machine.').toBeVisible();
    await expectLayout(page, form, goalField(form), createButton(form));
    await expectCalls(page, trace);

    // The first worker is deliberately not the first online one in the list.
    const watch = rig.machines.attempts[0]!;
    watch.send({ change: { case: 'saved', value: second }, position: { value: 4n } });
    await expect(runOn.getByRole('option', { name: second.name, ...exact })).toHaveCount(1);
    await page.clock.runFor(48);
    await expect(runOn).toHaveValue(second.id);
    watch.send({ change: { case: 'saved', value: first }, position: { value: 5n } });
    await runOn.selectOption(first.id);
    await expect(runOn).toHaveValue(first.id);
    const unrelated = machine('unrelated', 'Newly watched unrelated machine');
    watch.send({ change: { case: 'saved', value: unrelated }, position: { value: 6n } });
    await expect(runOn.getByRole('option', { name: unrelated.name, ...exact })).toHaveCount(1);
    await page.clock.runFor(48);
    await expect(runOn, 'A later watch save preserves a still-present manual choice.').toHaveValue(first.id);

    await page.keyboard.press('Escape');
    await finishDialogRender(page);
    await newProject.click();
    await expect(runOn, 'Generic New project chooses the first online machine.').toHaveValue(second.id);
    await page.keyboard.press('Escape');
    await finishDialogRender(page);
    // A restored form can carry a machine and a repository in its dialog intent.
    await page.evaluate(({ machine, repo }) => window.lgtm.act.openDialog({ type: 'new-project', machine, repo }),
      { machine: first.id, repo: existing.repository.id });
    await expect(runOn, 'New project prefers its registered opener.').toHaveValue(first.id);
    await expect(repositoryChoice(form)).toHaveValue(existing.repository.id);
    await expectCalls(page, trace);
  });
}

const creationURL = '/' + ProjectService.typeName + '/' + ProjectService.method.createRepository.name;
async function openCreation(page: Page) {
  await openNavigation(page);
  await plus(page).click();
  await expect(page.getByRole('menuitem', { name: 'Import an existing repository' })).toBeVisible();
  await page.getByRole('menuitem', { name: 'Create a new repository' }).click();
  const dialog = page.getByRole('dialog', { name: 'Create a new repository' });
  await expect(dialog).toBeVisible();
  expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
  return dialog;
}

for (const starter of [false, true]) {
  entryTest('Plus menu creates ' + (starter ? 'reviewed boilerplate' : 'an empty repository'), async ({ page, rig }) => {
    await visit(page, rig, '/home', fleet);
    const form = await openCreation(page);
    const calls: { runnerId: string; name: string; checkOnly?: boolean; setup: { parentFolder: string; files?: Record<string, string> } }[] = [];
    const destination = '/source/demo';
    await page.route(rig.origin + creationURL, route => {
      const body = route.request().postDataJSON();
      calls.push(body);
      return route.fulfill({ json: body.checkOnly ? { destination } : {
        destination, folderCreated: true, folder: { id: 'new-folder', runnerId: second.id, resolvedPath: destination },
        repository: { id: 'new-repository', name: 'demo' },
      } });
    });
    await form.getByLabel('Repository name').fill('demo');
    await machineChoice(form, 'Machine').selectOption(second.id);
    await form.getByLabel('Parent folder').fill('/source');
    if (starter) {
      await form.getByLabel('Start with boilerplate').check();
      await form.getByLabel('What are you building?').fill('A Python calculator');
      await form.getByRole('combobox', { name: 'Starter', ...exact }).selectOption('python');
      await expect(form.getByText('main.py', exact)).toBeVisible();
      await form.getByText('.gitignore', exact).click();
      await expect(form.getByLabel('.gitignore')).toHaveValue(/__pycache__/);
      await form.getByText('main.py', exact).click();
      await form.getByLabel('main.py', exact).fill('print(2 + 2)');
    } else {
      await expect(form.getByLabel('Start clean')).toBeChecked();
      await expect(form.getByText('Files to create')).toHaveCount(0);
    }
    expect(calls).toHaveLength(0);
    await form.getByRole('button', { name: 'Check destination' }).click();
    await expect(form.getByText(destination)).toBeVisible();
    expect(calls).toHaveLength(1);
    expect(calls[0]?.checkOnly).toBe(true);
    await form.getByRole('button', { name: 'Create repository', ...exact }).click();
    await expect(form.getByText('Saved in Studio')).toBeVisible();
    expect(calls).toHaveLength(2);
    expect(calls[1]).toMatchObject({ name: 'demo', runnerId: second.id, setup: { parentFolder: '/source' } });
    expect(calls[1]?.setup).toEqual(calls[0]?.setup);
    if (starter) expect(calls[1]?.setup.files).toMatchObject({ 'main.py': 'print(2 + 2)', 'README.md': expect.stringContaining('calculator') });
    else expect(calls[1]?.setup.files ?? {}).toEqual({});
  });
}

entryTest('An offline creation draft stays on the chosen machine after reopening', async ({ page, rig }) => {
  await visit(page, rig, '/home', fleet);
  const form = await openCreation(page);
  await machineChoice(form, 'Machine').selectOption(second.id);
  await form.getByLabel('Repository name').fill('my-draft');
  await form.getByLabel('Parent folder').fill('/kept');
  rig.machines.attempts[0]!.send({ change: { case: 'saved', value: machine(second.id, second.name, RunnerState.OFFLINE) }, position: { value: 2n } });
  await expect(form.getByText(/Draft saved/)).toBeVisible();
  await expect(form.getByRole('button', { name: 'Check destination' })).toBeDisabled();
  await form.getByRole('button', { name: 'Close', ...exact }).click();
  await openCreation(page);
  await expect(machineChoice(form, 'Machine')).toHaveValue(second.id);
  await expect(form.getByLabel('Repository name')).toHaveValue('my-draft');
  await expect(form.getByLabel('Parent folder')).toHaveValue('/kept');
});

entryTest('Cancel shows a completed folder without starting another creation', async ({ page, rig }) => {
  await visit(page, rig, '/home', fleet);
  const form = await openCreation(page);
  let started = '';
  let observed = '';
  await page.route(rig.origin + creationURL, async route => {
    const body = route.request().postDataJSON();
    const key = route.request().headers()['lgtm-request-key']!;
    const destination = '/source/partial';
    if (body.checkOnly) return route.fulfill({ json: { destination } });
    if (body.statusOnly) {
      observed = key;
      return route.fulfill({ json: { destination, folderCreated: true } });
    }
    started = key;
    await new Promise(resolve => setTimeout(resolve, 1200));
    await route.abort().catch(() => {});
  });
  await form.getByLabel('Repository name').fill('partial');
  await form.getByRole('button', { name: 'Check destination' }).click();
  await form.getByRole('button', { name: 'Create repository', ...exact }).click();
  await expect.poll(() => started).toBeTruthy();
  await cancel(form).click();
  const stopped = page.getByRole('dialog', { name: 'Creation canceled' });
  await expect(stopped.getByText('Folder created · /source/partial')).toBeVisible();
  expect(observed).toBe(started);
  await expect(stopped.getByRole('button', { name: 'Retry' })).toBeVisible();
});

entryTest('A GitHub destination keeps publication separate and pins the checked parent', async ({ page, rig }) => {
  await visit(page, rig, '/home', fleet);
  const form = await openCreation(page);
  await page.route(rig.origin + '/' + ConnectionService.typeName + '/' + ConnectionService.method.listGitHubAccounts.name,
    route => route.fulfill({ json: { accounts: [{ login: 'Octo' }] } }));
  let sent: unknown;
  await page.route(rig.origin + creationURL, route => {
    const body = route.request().postDataJSON();
    const destination = '/checked/hosted';
    if (body.checkOnly) return route.fulfill({ json: { destination } });
    sent = body.setup;
    return route.fulfill({ json: { destination, folderCreated: true, remoteCreated: 'Team/hosted',
      folder: { runnerId: body.runnerId }, repository: { id: 'hosted', name: 'hosted' } } });
  });
  await form.getByLabel('Repository name').fill('hosted');
  await form.getByLabel('Start with boilerplate').check();
  await form.getByLabel('What are you building?').fill('A page');
  await form.getByRole('combobox', { name: 'Host', ...exact }).selectOption('github.com');
  await page.clock.runFor(80);
  await form.getByRole('combobox', { name: 'GitHub account' }).selectOption('Octo');
  await form.getByLabel('Owner or organization').fill('Team');
  const remote = form.getByLabel('Create the remote repository');
  const publish = form.getByLabel('Publish the reviewed commit');
  await expect(publish).toBeDisabled();
  await remote.check();
  await publish.check();
  await form.getByRole('combobox', { name: 'Visibility' }).selectOption('public');
  await expect(publish).not.toBeChecked();
  await expect(remote).not.toBeChecked();
  await remote.check();
  await form.getByRole('button', { name: 'Check destination' }).click();
  await expect(form.getByLabel('Parent folder')).toHaveValue('/checked');
  await form.getByRole('button', { name: 'Create repository', ...exact }).click();
  await expect(form.getByText('Remote created · Team/hosted')).toBeVisible();
  expect(sent).toMatchObject({ host: 'github.com', account: 'Octo', owner: 'Team', public: true, createRemote: true, parentFolder: '/checked' });
  expect(sent).not.toMatchObject({ publish: true });
});

entryTest('A definite refusal keeps the setup editable and a failed push leaves a local repository', async ({ page, rig }) => {
  await visit(page, rig, '/home', fleet);
  const form = await openCreation(page);
  await expect(form.getByLabel('Repository name')).toBeFocused();
  await cancel(form).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await openCreation(page);
  await page.route(rig.origin + '/' + ConnectionService.typeName + '/' + ConnectionService.method.listGitHubAccounts.name,
    route => route.fulfill({ json: { accounts: [{ login: 'Octo' }] } }));
  const keys: string[] = [];
  const destination = '/checked/demo';
  await page.route(rig.origin + creationURL, route => {
    const body = route.request().postDataJSON();
    if (body.checkOnly) return route.fulfill({ json: { destination } });
    keys.push(route.request().headers()['lgtm-request-key']!);
    if (keys.length === 1) return route.fulfill({ status: 403, json: { code: 'permission_denied', message: 'This GitHub account lacks permission for this owner.' } });
    expect(body.setup.previousKey).toBe(keys[0]);
    expect(body.setup.files['src/main.py']).toBe('print(2)');
    return route.fulfill({ json: { destination, folderCreated: true, remoteCreated: 'Octo/demo', publicationFailed: true,
      repository: { id: 'demo', name: 'demo' }, folder: { runnerId: body.runnerId } } });
  });
  await form.getByLabel('Start with boilerplate').check();
  await form.getByLabel('File name', exact).fill('src/main.py');
  await form.getByRole('button', { name: 'Add file', ...exact }).click();
  await form.getByText('src/main.py', exact).click();
  await form.getByLabel('src/main.py', exact).fill('print(2)');
  await form.getByLabel('Repository name').fill('demo');
  await form.getByLabel('What are you building?').fill('A calculator');
  await form.getByText('README.md', exact).click();
  await expect(form.getByLabel('README.md', exact)).toHaveValue('# demo\n\nA calculator\n');
  page.once('dialog', dialog => dialog.dismiss());
  await form.getByRole('combobox', { name: 'Starter', ...exact }).selectOption('go');
  await expect(form.getByRole('combobox', { name: 'Starter', ...exact })).toHaveValue('web');
  await form.getByRole('combobox', { name: 'Host', ...exact }).selectOption('github.com');
  await page.clock.runFor(80);
  await form.getByRole('combobox', { name: 'GitHub account' }).selectOption('Octo');
  for (const owner of ['Team', 'Octo']) {
    await form.getByLabel('Owner or organization').fill(owner);
    await form.getByLabel('Create the remote repository').check();
    await form.getByLabel('Publish the reviewed commit').check();
    await form.getByRole('button', { name: 'Check destination' }).click();
    const confirm = form.getByRole('button', { name: 'Create repository', ...exact });
    await expect(confirm).toBeFocused();
    await confirm.click();
    if (owner === 'Team') {
      await expect(form.getByRole('alert')).toContainText('permission');
      await expect(form.getByText('The result is still unknown.')).toHaveCount(0);
      await expect(form.getByLabel('What are you building?')).toHaveValue('A calculator');
      await expect(form.getByLabel('src/main.py', exact)).toHaveValue('print(2)');
      await expect(form.getByRole('button', { name: 'Retry' })).toBeEnabled();
    }
  }
  await expect(form.getByText('Saved in Studio')).toBeVisible();
  await form.getByRole('button', { name: 'Retry' }).click();
  await expect.poll(() => keys.length).toBe(3);
  expect(keys[0]).not.toBe(keys[1]);
  expect(keys[1]).toBe(keys[2]);
  await form.getByRole('button', { name: 'Keep local' }).click();
  await expect(form).toHaveCount(0);
});

entryTest('An unavailable machine keeps the setup editable after an empty status', async ({ page, rig }) => {
  await visit(page, rig, '/home', fleet);
  const form = await openCreation(page);
  let key = '';
  let pending = true;
  await page.route(rig.origin + creationURL, route => {
    const body = route.request().postDataJSON();
    const destination = '/checked/demo';
    if (body.checkOnly) return route.fulfill({ json: { destination } });
    if (body.statusOnly) {
      expect(route.request().headers()['lgtm-request-key']).toBe(key);
      return route.fulfill({ json: { destination, pending } });
    }
    key = route.request().headers()['lgtm-request-key']!;
    return route.fulfill({ status: 503, json: { code: 'unavailable', message: 'The machine is not connected.' } });
  });
  await form.getByLabel('Start with boilerplate').check();
  await form.getByLabel('Repository name').fill('demo');
  await form.getByLabel('What are you building?').fill('A calculator');
  await form.getByText('README.md', exact).click();
  await form.getByLabel('README.md', exact).fill('My edited file');
  await form.getByRole('button', { name: 'Check destination' }).click();
  await form.getByRole('button', { name: 'Create repository', ...exact }).click();
  const status = form.getByRole('button', { name: 'Check status' });
  await status.click();
  await expect(form.getByText('The result is still unknown.')).toBeVisible();
  pending = false;
  await status.click();
  await expect(form.getByLabel('Repository name')).toHaveValue('demo');
  await expect(form.getByRole('alert')).toContainText('The machine is not connected.');
  await expect(form.getByLabel('What are you building?')).toHaveValue('A calculator');
  await expect(form.getByLabel('Parent folder')).toHaveValue('/checked');
  await form.getByText('README.md', exact).click();
  await expect(form.getByLabel('README.md', exact)).toHaveValue('My edited file');
  await expect(machineChoice(form, 'Machine')).toBeEnabled();
});

for (const failure of [
  { status: 409, code: 'already_exists', message: 'That repository name already exists on the machine.' },
  { status: 400, code: 'failed_precondition', message: 'The machine did not take the folder command.' },
]) entryTest(`A changed name leaves the earlier GitHub destination visible after ${failure.code}`, async ({ page, rig }) => {
  await visit(page, rig, '/home', fleet);
  const form = await openCreation(page);
  await page.route(rig.origin + '/' + ConnectionService.typeName + '/' + ConnectionService.method.listGitHubAccounts.name,
    route => route.fulfill({ json: { accounts: [{ login: 'Octo' }] } }));
  const detail = create(CreateRepositoryResponseSchema, { remoteCreated: 'Octo/demo' });
  const value = Buffer.from(toBinary(CreateRepositoryResponseSchema, detail)).toString('base64');
  let unavailable = true;
  await page.route(rig.origin + creationURL, route => {
    const body = route.request().postDataJSON();
    if (body.checkOnly || body.statusOnly) return route.fulfill({ json: { destination: '/checked/demo' } });
    if (unavailable) return route.fulfill({ status: 503, json: { code: 'unavailable', message: 'GitHub is unavailable.' } });
    return route.fulfill({ status: failure.status, json: { code: failure.code, message: failure.message,
      details: [{ type: detail.$typeName, value }] } });
  });
  await form.getByLabel('Repository name').fill('demo');
  await form.getByRole('combobox', { name: 'Host', ...exact }).selectOption('github.com');
  await page.clock.runFor(80);
  await form.getByRole('combobox', { name: 'GitHub account' }).selectOption('Octo');
  await form.getByLabel('Owner or organization').fill('Octo');
  await form.getByLabel('Create the remote repository').check();
  await form.getByRole('button', { name: 'Check destination' }).click();
  await form.getByRole('button', { name: 'Create repository', ...exact }).click();
  await form.getByRole('button', { name: 'Check status' }).click();
  await expect(form.getByRole('alert')).toContainText('GitHub is unavailable.');
  await expect(form.getByLabel('Create the remote repository')).toBeChecked();
  unavailable = false;
  await form.getByRole('button', { name: 'Retry' }).click();
  await expect(form.getByRole('alert')).toContainText(failure.message);
  await expect(form.getByText('The result is still unknown.')).toHaveCount(0);
  await form.getByLabel('Repository name').fill('renamed');
  await expect(form.getByText('Remote created · Octo/demo')).toBeVisible();
});
