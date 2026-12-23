import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code } from '@connectrpc/connect';
import {
  RunnerSchema, RunnerState, FailedRunnerRequestKind as Kind, FailedRunnerRequestSchema,
  type Runner, type WatchRunnersResponseSchema,
} from '@lgtm/api/runners';
import { ProjectService, type WatchRepositoriesResponseSchema } from '@lgtm/api/projects';
import { expect, type Locator, type Page } from '@playwright/test';
import {
  controlledWatch, observeRepositorySession, observeWebsite, serveRepositorySession, serveWebsite,
  procedure, sessionProcedure, sessionRegistry, startStandaloneMock, test,
} from './support/repository-server';
import { passWelcome } from './support/welcome';

type MachineFrame = MessageInitShape<typeof WatchRunnersResponseSchema>;
type RepositoryFrame = MessageInitShape<typeof WatchRepositoriesResponseSchema>;
type FixtureServer = Awaited<ReturnType<typeof serveRepositorySession>>;
const exact = { exact: true };
const minute = 60_000;
const lifetime = 10 * minute;
const longName = 'BuildMachine'.repeat(16);
const refusal = 'The fixture refused this call.';
const ordinaryTitle = 'Choose the log format';
const worker = create(RunnerSchema, { id: 'worker', name: 'Worker', state: RunnerState.ONLINE });
const other = create(RunnerSchema, { id: 'other', name: 'Other machine', state: RunnerState.ONLINE });

const bell = (page: Page) => page.locator('.topbar button.bell');
const menu = (page: Page) => page.getByRole('menu');
const errorCount = (page: Page) => bell(page).locator('.count.error');
const scanLabel = (name: string) => `Scan harnesses on ${name} again`;
const restartLabel = (name: string) => `Restart ${name} again`;
const item = (page: Page, label: string) => menu(page).getByRole('menuitem').filter({ has: page.getByText(label, exact) });
const retryRows = (page: Page) => menu(page).getByRole('menuitem', { name: /^(Scan harnesses on |Restart )/ });

type Rig = {
  web: string; server: FixtureServer; machines: ReturnType<typeof controlledWatch<MachineFrame>>;
  repositories: ReturnType<typeof controlledWatch<RepositoryFrame>>;
};

const bellTest = test.extend<{ rig: Rig }>({
  rig: async ({ website }, use) => {
    const web = await serveWebsite(website);
    const machines = controlledWatch<MachineFrame>();
    const repositories = controlledWatch<RepositoryFrame>();
    try {
      const server = await serveRepositorySession({
        pageOrigin: web.origin, hostname: '127.0.0.1', listener: 'failed-requests', registry: sessionRegistry(),
        controlled: { services: [ProjectService.typeName], machines: machines.read, repositories: repositories.read },
      });
      try {
        await use({ web: web.origin, server, machines, repositories });
      } finally {
        await server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});

function failure(id: string, kind: Kind, failedAt: number) {
  return create(FailedRunnerRequestSchema, { id, kind, failedAt: timestampFromMs(failedAt) });
}

function snapshot(clients: Runner[], position = 1n): MachineFrame {
  return { change: { case: 'all', value: { runners: clients } }, position: { value: position } };
}

function saved(client: Runner, position: bigint): MachineFrame {
  return { change: { case: 'saved', value: client }, position: { value: position } };
}

async function connect(page: Page, origin: string) {
  await passWelcome(page);
  await page.getByLabel('Server address', exact).fill(origin);
  await page.getByRole('button', { name: 'Connect', ...exact }).click();
}

async function signIn(page: Page) {
  await page.getByLabel('Password', exact).fill('browser fixture input');
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
}

async function signOut(page: Page) {
  await page.evaluate(() => window.lgtm.act.signOut());
  await expect(page.getByRole('button', { name: 'Sign in', ...exact })).toBeVisible();
}

async function enter(page: Page, rig: Rig) {
  const trace = await observeRepositorySession(page, [rig.web, rig.server.origin]);
  await page.goto(rig.web + '/#/machines');
  await connect(page, rig.server.origin);
  return trace;
}

async function startSession(page: Page, rig: Rig, clients: Runner[], index = 0) {
  await signIn(page);
  await expect.poll(() => rig.machines.attempts.length).toBe(index + 1);
  const watch = rig.machines.attempts[index]!;
  watch.send(snapshot(clients));
  await expect.poll(() => rig.repositories.attempts.length).toBe(index === 0 ? 1 : 2);
  rig.repositories.attempts.at(-1)!.send({ change: { case: 'all', value: { repositories: [] } }, position: { value: 1n } });
  await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
  return watch;
}

async function ordinaryRequests(page: Page, count = 1) {
  // A controlled repository session starts empty. Use the sample's project and request shape.
  await page.evaluate(({ title, count }) => {
    const { act, store } = window.lgtm;
    const project = 'bell-project';
    store.state.projects.push({ id: project, name: 'Bell project', repo: 'bell-repository', archived: false } as typeof store.state.projects[number]);
    for (let index = 0; index < count; index++) {
      store.state.requests.push({
        id: `bell-question-${index}`, project, agent: 'fixture-agent', kind: 'question', status: 'open',
        title: index ? `Fixture question ${index + 1}` : title, createdAt: Date.now() - (10 - index) * 60_000,
      });
    }
    act.setPref('theme', store.state.prefs.theme);
  }, { title: ordinaryTitle, count });
}

function retryCalls(server: FixtureServer) {
  return server.calls().filter(({ method }) => method === 'scan' || method === 'restart')
    .map(({ method, machineId, cookie }) => ({ method, machineId, cookie }));
}

function accepted(method: 'scan' | 'restart', machineId = worker.id) {
  return { method, machineId, cookie: 'accepted' };
}

async function expectNoRequests(page: Page) {
  await expect(bell(page)).toHaveAccessibleName('No open requests');
  await expect(errorCount(page)).toHaveCount(0);
  await expect(retryRows(page)).toHaveCount(0);
}

async function openBell(page: Page) {
  await bell(page).click();
  await expect(menu(page)).toBeVisible();
}

async function press(page: Page, key: string) {
  await page.keyboard.press(key);
  await page.clock.runFor(128);
}

async function expectFailureRow(row: Locator, label: string, age: string) {
  await expect(row).toBeVisible();
  await expect(row.getByText(label, exact)).toBeVisible();
  await expect(row.getByText(age, exact)).toBeVisible();
  await expect(row).toHaveText(new RegExp(`^${label}\\s*${age.replace('.', '\\.')}$`));
}

async function expectContained(page: Page, label: string) {
  await expect.poll(() => menu(page).evaluate((element, label) => {
    const panel = element.getBoundingClientRect();
    const rows = [...element.querySelectorAll('[role="menuitem"]')];
    const labelNode = rows.flatMap((row) => [...row.querySelectorAll('span')]).find((node) => node.textContent === label);
    if (!labelNode) return false;
    const range = document.createRange();
    range.selectNodeContents(labelNode);
    return element.scrollWidth <= element.clientWidth + 1 && panel.left >= 0 && panel.right <= innerWidth + 1
      && rows.every((row) => {
        const rect = row.getBoundingClientRect();
        return rect.width <= element.clientWidth + 1 && row.scrollWidth <= row.clientWidth + 1;
      })
      && [...range.getClientRects()].every((line) => line.left >= panel.left - 1 && line.right <= panel.right + 1);
  }, label), { message: 'The menu, each row and the unbroken label fit within the viewport.' }).toBe(true);
}

async function expectRowInsideMenu(row: Locator) {
  await expect.poll(() => row.evaluate((element) => {
    const panel = element.closest<HTMLElement>('[role="menu"]')!;
    const top = panel.getBoundingClientRect().top + panel.clientTop;
    const bottom = top + panel.clientHeight;
    const rect = element.getBoundingClientRect();
    return Math.max(0, top - rect.top, rect.bottom - bottom);
  }), { message: 'The focused row fits vertically inside the visible menu.' }).toBeLessThanOrEqual(1);
}

function longFailedMachines(now: number) {
  return [
    create(RunnerSchema, { ...worker, name: longName, failedRequests: [failure('scan-1', Kind.SCAN_HARNESSES, now)] }),
    create(RunnerSchema, { ...other, name: `Other${longName}`, failedRequests: [failure('scan-2', Kind.SCAN_HARNESSES, now)] }),
  ];
}

async function settle(page: Page) {
  await page.evaluate(() => new Promise<void>((done) => {
    const channel = new MessageChannel();
    channel.port1.onmessage = () => { channel.port1.close(); channel.port2.close(); done(); };
    channel.port2.postMessage(null);
  }));
}

bellTest('failed scan retries the watched machine and clears on save', async ({ page, rig }) => {
  await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  const watch = await startSession(page, rig, []);
  await expectNoRequests(page);

  watch.send(saved(create(RunnerSchema, { ...worker, failedRequests: [failure('scan-1', Kind.SCAN_HARNESSES, now - 2 * minute)] }), 2n));
  await expect(errorCount(page)).toHaveText('1');
  await openBell(page);
  const scan = item(page, scanLabel(worker.name));
  await expectFailureRow(scan, scanLabel(worker.name), 'Did not finish 2 min ago.');

  const replied = page.waitForResponse((response) => [sessionProcedure.scan, sessionProcedure.restart]
    .some((path) => response.url() === rig.server.origin + path));
  await scan.click();
  await (await replied).finished();
  await settle(page);
  expect(retryCalls(rig.server)).toEqual([accepted('scan')]);
  await openBell(page);
  await expect(scan, 'A successful call leaves the row until the watch clears it.').toBeVisible();
  watch.send(saved(worker, 3n));
  await expectNoRequests(page);
});

bellTest('failed restart and long names stay inside the bell', async ({ page, rig }) => {
  await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  const named = create(RunnerSchema, { ...worker, name: longName, failedRequests: [
    failure('scan-1', Kind.SCAN_HARNESSES, now - 2 * minute), failure('restart-1', Kind.RESTART, now - 1000),
  ] });
  await startSession(page, rig, [named, other]);
  await ordinaryRequests(page);
  await expect(errorCount(page)).toHaveText('3');
  await expect(bell(page)).toHaveAccessibleName(/\b2\b.*\b1\b|\b1\b.*\b2\b/);
  await openBell(page);
  const scan = scanLabel(longName);
  const restart = restartLabel(longName);
  await expectFailureRow(item(page, scan), scan, 'Did not finish 2 min ago.');
  await expectFailureRow(item(page, restart), restart, 'Did not finish just now.');
  await expect(menu(page).getByText('Open requests, longest wait first', exact)).toBeVisible();
  await expect(menu(page).getByRole('menuitem', { name: 'Open Home', ...exact })).toBeEnabled();
  const ordinary = menu(page).getByRole('menuitem').nth(2);
  await expect(ordinary).toContainText(ordinaryTitle);
  await expect(ordinary).toBeEnabled();
  await expectContained(page, scan);
  await expectContained(page, restart);

  await press(page, 'Home');
  await expect(retryRows(page).first()).toBeFocused();
  if (await retryRows(page).first().textContent() !== await item(page, restart).textContent()) {
    await press(page, 'ArrowDown');
  }
  await expect(item(page, restart)).toBeFocused();
  await page.keyboard.press('Enter');
  await expect.poll(() => retryCalls(rig.server)).toEqual([accepted('restart')]);
});

bellTest('keyboard selection follows the failed command', async ({ page, rig }) => {
  const trace = await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  const scan = failure('scan-1', Kind.SCAN_HARNESSES, now - 2 * minute);
  const restart = failure('restart-1', Kind.RESTART, now - minute);
  const watch = await startSession(page, rig, [create(RunnerSchema, { ...worker, failedRequests: [scan, restart] })]);
  await ordinaryRequests(page);
  await openBell(page);
  const scanRow = item(page, scanLabel(worker.name));
  const restartRow = item(page, restartLabel(worker.name));
  await expect(scanRow).toBeVisible();
  const scanWasFirst = (await retryRows(page).first().textContent()) === await scanRow.textContent();
  await press(page, 'Home');
  if (!scanWasFirst) await press(page, 'ArrowDown');
  await expect(scanRow).toBeFocused();

  // Both the order in the saved record and the order by age are reversed.
  watch.send(saved(create(RunnerSchema, { ...worker, failedRequests: [
    { ...restart, failedAt: scan.failedAt }, { ...scan, failedAt: restart.failedAt },
  ] }), 2n));
  await expect(retryRows(page).first()).toContainText(scanWasFirst ? restartLabel(worker.name) : scanLabel(worker.name));
  await expect(scanRow).toBeFocused();

  watch.send(saved(create(RunnerSchema, { ...worker, failedRequests: [restart] }), 3n));
  await expect(scanRow).toHaveCount(0);
  await page.clock.runFor(128);
  await expect(menu(page)).toBeFocused();
  const url = page.url();
  await page.keyboard.press('Enter');
  await settle(page);
  await expect(menu(page)).toBeVisible();
  expect(page.url()).toBe(url);
  expect(trace.calls.filter((path) => path === sessionProcedure.scan || path === sessionProcedure.restart)).toEqual([]);
  await press(page, 'ArrowDown');
  await expect(restartRow).toBeFocused();
  await page.keyboard.press('Enter');
  await expect.poll(() => retryCalls(rig.server)).toEqual([accepted('restart')]);
});

bellTest('keyboard navigation keeps the focused bell row in view', async ({ page, rig }) => {
  await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  await startSession(page, rig, longFailedMachines(now));
  await ordinaryRequests(page, 6);
  await openBell(page);
  await expect(menu(page).getByRole('menuitem')).toHaveCount(9);
  await expect.poll(() => menu(page).evaluate((panel) => panel.scrollHeight - panel.clientHeight)).toBeGreaterThan(0);

  const footer = menu(page).getByRole('menuitem', { name: 'Open Home', ...exact });
  await press(page, 'End');
  await expect(footer).toBeFocused();
  await expectRowInsideMenu(footer);

  await press(page, 'Home');
  const first = retryRows(page).first();
  await expect(first).toBeFocused();
  await expectRowInsideMenu(first);
});

bellTest('a watch update keeps the focused bell row in view', async ({ page, rig }) => {
  await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  const watch = await startSession(page, rig, [worker, other]);
  await ordinaryRequests(page, 6);
  await openBell(page);

  const footer = menu(page).getByRole('menuitem', { name: 'Open Home', ...exact });
  await press(page, 'End');
  await expect(footer).toBeFocused();
  await expectRowInsideMenu(footer);

  watch.send(snapshot(longFailedMachines(now), 2n));
  await expect(menu(page).getByRole('menuitem')).toHaveCount(9);
  await expect.poll(() => menu(page).evaluate((panel) => panel.scrollHeight - panel.clientHeight)).toBeGreaterThan(0);
  await page.clock.runFor(128);
  await expect(footer).toBeFocused();
  await expectRowInsideMenu(footer);
});

bellTest('keyboard selection follows an ordinary request after a failed scan arrives', async ({ page, rig }) => {
  await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  const watch = await startSession(page, rig, [worker]);
  await ordinaryRequests(page);
  await openBell(page);

  const ordinary = menu(page).getByRole('menuitem').filter({ hasText: ordinaryTitle });
  await press(page, 'Home');
  await expect(ordinary).toBeFocused();

  watch.send(saved(create(RunnerSchema, { ...worker, failedRequests: [failure('scan-1', Kind.SCAN_HARNESSES, now)] }), 2n));
  await expect(menu(page).getByRole('menuitem').first()).toContainText(scanLabel(worker.name));
  await page.clock.runFor(128);
  await expect(ordinary).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#\/p\/bell-project\/conversation\/fixture-agent\?req=bell-question-0$/);
  expect(retryCalls(rig.server)).toEqual([]);
});

bellTest('failed requests follow watch replacement and session loss', async ({ page, rig }) => {
  await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  const failed = create(RunnerSchema, { ...worker, failedRequests: [failure('scan-old', Kind.SCAN_HARNESSES, now)] });
  const backup = create(RunnerSchema, { ...other, failedRequests: [failure('restart-other', Kind.RESTART, now)] });
  const watch = await startSession(page, rig, [failed, backup]);
  await openBell(page);
  const scan = item(page, scanLabel(worker.name));
  const restart = item(page, restartLabel(other.name));
  await expect(scan).toBeVisible();
  await expect(restart).toBeVisible();
  watch.send(saved(worker, 2n));
  await expect(scan).toHaveCount(0);
  await expect(restart).toBeVisible();
  watch.send({ change: { case: 'removedId', value: other.id }, position: { value: 3n } });
  await expectNoRequests(page);

  watch.send(saved(failed, 4n));
  await expect(scan).toBeVisible();
  watch.send(Code.Aborted);
  await expect.poll(async () => {
    await page.clock.runFor(500);
    return rig.machines.attempts.length;
  }).toBe(2);
  const replacement = rig.machines.attempts[1]!;
  replacement.send(snapshot([], 4n));
  await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
  await expectNoRequests(page);

  replacement.send(saved(failed, 5n));
  await expect(scan).toBeVisible();
  const oldRow = await scan.elementHandle();
  rig.server.refuse('scan', Code.FailedPrecondition);
  const held = await page.evaluateHandle(({ origin, match }) => window.repositorySessionProbe.hold(origin, match),
    { origin: rig.server.origin, match: sessionProcedure.scan });
  await scan.click();
  await expect.poll(() => held.evaluate((reply) => reply.ready)).toBe(true);
  expect(retryCalls(rig.server)).toEqual([accepted('scan')]);

  await signOut(page);
  await startSession(page, rig, [], 2);
  await expectNoRequests(page);
  const fresh = rig.machines.attempts[2]!;
  // Matching identifiers in the fresh scope cannot make the old rendered row valid again.
  fresh.send(saved(failed, 2n));
  await openBell(page);
  await expect(scan).toBeVisible();
  await held.evaluate((reply) => reply.release());
  await settle(page);
  expect(await page.evaluate(() => window.lgtm.store.state.toasts.length), 'The old retry did not add a notice to the fresh session.').toBe(0);
  const callsBefore = await page.evaluate(() => window.repositorySessionProbe.requests.length);
  await oldRow.evaluate((element: HTMLElement) => element.click());
  await settle(page);
  expect(await page.evaluate(() => window.repositorySessionProbe.requests.length)).toBe(callsBefore);
  expect(retryCalls(rig.server)).toEqual([accepted('scan')]);

  await scan.click();
  await expect(page.getByText(refusal, exact)).toBeVisible();
  expect(retryCalls(rig.server)).toEqual([accepted('scan'), accepted('scan')]);
  await openBell(page);
  await expect(scan).toBeVisible();
});

bellTest('an expiring failed request leaves on the watch', async ({ page, rig }) => {
  const trace = await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  const watch = await startSession(page, rig, [create(RunnerSchema, { ...worker, failedRequests: [
    failure('expiring-scan', Kind.SCAN_HARNESSES, now - 9 * minute),
  ] })]);
  await openBell(page);
  const entry = item(page, scanLabel(worker.name));
  await expect(entry).toBeVisible();
  await page.clock.runFor(minute - 1);
  await expect(entry).toBeVisible();
  await page.clock.runFor(1);
  await expect(entry, 'The browser waits for the watch even at the deadline.').toBeVisible();
  watch.send(saved(worker, 2n));
  await expect(menu(page)).toBeVisible();
  await expectNoRequests(page);
  expect(retryCalls(rig.server)).toEqual([]);
  expect(trace.calls.filter((call) => call === procedure.discovery)).toHaveLength(1);
  expect(trace.calls.filter((call) => call === procedure.machines)).toHaveLength(1);
});

bellTest('malformed failed requests leave no retry and a future age is bounded', async ({ page, rig }) => {
  await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  const invalid = create(RunnerSchema, { ...worker, failedRequests: [
    failure('unknown', Kind.UNSPECIFIED, now), failure('', Kind.SCAN_HARNESSES, now),
    create(FailedRunnerRequestSchema, { id: 'no-time', kind: Kind.RESTART }),
  ] });
  const watch = await startSession(page, rig, [invalid, other]);
  await openBell(page);
  await expectNoRequests(page);
  watch.send(saved(create(RunnerSchema, { ...worker, failedRequests: [failure('future', Kind.SCAN_HARNESSES, now + minute)] }), 2n));
  const scan = item(page, scanLabel(worker.name));
  await expectFailureRow(scan, scanLabel(worker.name), 'Did not finish just now.');
  watch.send(saved(worker, 3n));
  await expectNoRequests(page);
  expect(retryCalls(rig.server)).toEqual([]);
});

bellTest('failed requests do not use the six ordinary menu slots', async ({ page, rig }) => {
  await enter(page, rig);
  const now = await page.evaluate(() => Date.now());
  await startSession(page, rig, [create(RunnerSchema, { ...worker, failedRequests: [failure('scan-1', Kind.SCAN_HARNESSES, now)] })]);
  await ordinaryRequests(page, 7);
  await expect(errorCount(page)).toHaveText('8');
  await openBell(page);
  await expect(menu(page).getByRole('menuitem').first()).toContainText(scanLabel(worker.name));
  await expect(menu(page).getByRole('menuitem')).toHaveCount(8);
  await expect(menu(page).getByRole('menuitem', { name: /Fixture question 6/ })).toBeVisible();
  await expect(menu(page).getByRole('menuitem', { name: /Fixture question 7/ })).toHaveCount(0);
  await expect(menu(page).getByRole('menuitem', { name: 'View all 7', ...exact })).toBeVisible();
});

async function openSample(page: Page, web: string, origin?: string) {
  const trace = await observeWebsite(page, origin ? [web, origin] : [web]);
  await page.addInitScript(() => localStorage.setItem('lgtm-mock:session', JSON.stringify('out')));
  await page.goto(web + '/#/machines');
  if (origin) await connect(page, origin);
  else await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await signIn(page);
  await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
  return trace;
}

async function seeLongSampleEntry(page: Page) {
  await page.keyboard.press('Escape');
  await page.evaluate(() => { location.hash = '/machines'; });
  await page.getByRole('button', { name: 'Actions for Buildbox', ...exact }).click();
  await menu(page).getByRole('menuitem', { name: 'Rename', ...exact }).click();
  const rename = page.getByRole('dialog', { name: 'Rename Buildbox', ...exact });
  await rename.getByRole('textbox').fill(longName);
  await rename.getByRole('button', { name: 'Rename', ...exact }).click();
  await expect(rename).toHaveCount(0);
  await expect(page.getByRole('button', { name: `Actions for ${longName}`, ...exact })).toBeVisible();
  await page.clock.runFor(3600);
  await openBell(page);
  const label = scanLabel(longName);
  const entry = item(page, label);
  await expect(entry).toBeVisible();
  await expect(menu(page).getByText('Open requests, longest wait first', exact)).toBeVisible();
  await expectContained(page, label);
  return entry;
}

test('the mock Buildbox offers one failed scan', async ({ page, browser, website }) => {
  const web = await serveWebsite(website);
  try {
    const server = await startStandaloneMock(web.origin);
    try {
      const trace = await openSample(page, web.origin, server.origin);
      await openBell(page);
      const entry = item(page, scanLabel('Buildbox'));
      await expect(entry).toBeVisible();
      await expect(retryRows(page)).toHaveCount(1);
      const renamed = await seeLongSampleEntry(page);
      const replied = page.waitForResponse(server.origin + sessionProcedure.scan);
      await renamed.click();
      expect((await replied).ok()).toBe(true);
      await expect(errorCount(page)).toHaveCount(0);
      await openBell(page);
      await expect(retryRows(page)).toHaveCount(0);
      expect(trace.calls.filter((call) => call === sessionProcedure.scan)).toHaveLength(1);
    } finally {
      await server.stop();
    }

    const context = await browser.newContext({ viewport: page.viewportSize(), serviceWorkers: 'block' });
    try {
      const sample = await context.newPage();
      await openSample(sample, web.origin);
      await openBell(sample);
      await expect(item(sample, scanLabel('Buildbox'))).toBeVisible();
      await expect(retryRows(sample)).toHaveCount(1);
      await seeLongSampleEntry(sample);
    } finally {
      await context.close();
    }
  } finally {
    await web.stop();
  }
});

test('the in-page sample expires a failed scan', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    await openSample(page, web.origin);
    await openBell(page);
    const entry = item(page, scanLabel('Buildbox'));
    await expect(entry).toBeVisible();
    await page.clock.fastForward(lifetime - 1);
    await expect(entry).toBeVisible();
    await page.clock.runFor(1);
    await expect(entry).toHaveCount(0);
    await expect(errorCount(page)).toHaveCount(0);
    await expect(menu(page)).toBeVisible();
    await signOut(page);
    await signIn(page);
    await expect(page.getByRole('button', { name: 'Connection: Live', ...exact })).toBeVisible();
    await expect(errorCount(page)).toHaveCount(0);
    await openBell(page);
    await expect(retryRows(page)).toHaveCount(0);
    expect(await page.evaluate((scan) => window.discoveryProbe.calls.filter((call) => call === scan), sessionProcedure.scan)).toHaveLength(0);
  } finally {
    await web.stop();
  }
});
