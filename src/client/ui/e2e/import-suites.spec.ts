// The tests cells of Extras show what an import runs.
//
// - The suites that run stand beside Save with their commands, whatever row has the focus.
// - A tests cell on Now names the suites that do not run.
// - Save waits until every command that runs was on the screen, also when the focus jumped past some.
// - Finish confirms the definition on the screen. Another definition comes back for a new confirmation.
// - Without a definition the cell says so.
import { ImportPart, type ArchitectureComponent } from '@lgtm/api/checkouts';
import { RequestService } from '@lgtm/api/requests';
import { ProjectService } from '@lgtm/api/projects';
import { Code, ConnectError } from '@connectrpc/connect';
import { expect, type Page } from '@playwright/test';
import { goTo, openStudio, studioTest } from './support/studio/server';
import { importWorkspace } from './support/studio/import-projects';

const shots = process.env.LGTM_IMPORT_SCREENSHOTS;
const wizard = studioTest(importWorkspace);
wizard.use({ ignoreHTTPSErrors: true });

const components = [
  { name: 'services/api', tests: 162 }, { name: 'packages/sdk', tests: 88 }, { name: 'apps/web', tests: 232, screens: 38 },
] as ArchitectureComponent[];
const folders = (root: string) => Array.from({ length: 40 }, (_, i) => `${root}/internal/area-${String(i + 1).padStart(2, '0')}`);
/** Three suites whose definition has five kilobytes. The browser suite has no fixed components. */
const suites = (timeout: string) => {
  const entries = [
    { key: 'api', kind: 'go', os: ['linux', 'macos'], needs: { tools: ['go>=1.26', 'git'] }, services: { postgres: { variable: 'API_DATABASE' } },
      prepare: ['go mod download', 'go generate ./services/api/...'], env: { API_MODE: 'test' }, paths: folders('services/api'),
      go: { packages: ['./services/api/...'], race: true, tags: ['integration'], flags: ['-test.timeout=' + timeout] } },
    { key: 'sdk', kind: 'go', needs: { tools: ['go>=1.26'] }, network: 'loopback', paths: folders('packages/sdk'), go: { packages: ['./packages/sdk/...'] } },
    { key: 'browser', kind: 'playwright', needs: { tools: ['node>=26', 'pnpm>=12'] }, prepare: ['pnpm install --frozen-lockfile', 'pnpm exec playwright install chromium'],
      paths: folders('apps/web') },
  ];
  const settings = entries.map((entry) => JSON.stringify(entry, null, 2));
  return { bytes: settings.join('').length, list: [
    { key: 'api', components: ['services/api'], prepare: entries[0]!.prepare, needs: ['go>=1.26', 'git', 'PostgreSQL (API_DATABASE)'], environment: ['API_MODE=test'],
      commands: [`go test -race -tags=integration ./services/api/... -test.timeout=${timeout}`], platforms: ['linux', 'macos'], settings: settings[0]! },
    { key: 'sdk', components: ['packages/sdk'], needs: ['go>=1.26'], commands: ['go test ./packages/sdk/...'], loopback: true, platforms: ['linux'], settings: settings[1]! },
    { key: 'browser', prepare: entries[2]!.prepare, needs: ['node>=26', 'pnpm>=12'], commands: ['playwright test'], platforms: ['linux'], settings: settings[2]! },
  ] };
};
const suite = (page: Page, key: string) => page.locator(`.ex-side [data-suite="${key}"]`);
const save = (page: Page) => page.getByRole('button', { name: 'Save and start import', exact: true });
const more = (page: Page) => page.getByRole('button', { name: 'Show more commands', exact: true });
/** Reads the commands beside Save to their end. */
const readToSave = async (page: Page) => {
  await expect(async () => {
    if (await more(page).count()) await more(page).click({ timeout: 500 });
    await expect(save(page)).toBeEnabled({ timeout: 200 });
  }).toPass();
};
const inventory = (testSuites: ReturnType<typeof suites>['list'], testDefinitionSha256: string) => ({
  inventory: { components }, componentPaths: components.map((c) => c.name), allowedParts: [ImportPart.TESTS, ImportPart.INTERFACE], testSuites, testDefinitionSha256,
});
const tests = (page: Page, component: string, choice: string) => page.getByRole('radio', { name: `${choice} for Tests of ${component}`, exact: true });

for (const width of [1440, 900]) wizard(`a tests cell shows the commands that the save confirms at ${width} pixels`, async ({ page, studio }, info) => {
  wizard.skip(info.project.name !== 'desktop', 'The case sets its own widths.');
  await page.setViewportSize({ width, height: 900 });
  const { server } = studio;
  let timeout = '10m';
  const confirmed: string[] = [];
  expect(suites(timeout).bytes).toBeGreaterThan(5000);
  server.answer(RequestService.method.getImportExtrasInventory, () => inventory(suites(timeout).list, timeout));
  server.answer(RequestService.method.finishImportExtras, ({ projectId, extras, testDefinitionSha256 }) => {
    confirmed.push(testDefinitionSha256);
    if (testDefinitionSha256 !== timeout) throw new ConnectError('The test settings differ from the ones on the screen.', Code.FailedPrecondition);
    const saved = { ...extras!, suites: ['api'] };
    server.change(ProjectService.method.watchProjects, projectId, { settings: { importExtras: saved } });
    return { extras: saved };
  });
  await openStudio(page, studio);
  await goTo(page, '/p/importlgtm/center/extras');
  // Every extra starts at Now. A click shows the row in the panel.
  await expect(tests(page, 'services/api', 'Now')).toBeChecked();
  await tests(page, 'services/api', 'Now').click();
  for (const text of ['Runs in this import', 'go mod download', 'go generate ./services/api/...', 'go test -race -tags=integration ./services/api/... -test.timeout=10m',
    'PostgreSQL (API_DATABASE)', 'API_MODE=test', 'Linux, macOS']) await expect(suite(page, 'api')).toContainText(text);
  await tests(page, 'packages/sdk', 'Now').click();
  await expect(page.locator('.ex-foot')).toContainText('2 suites run: api, sdk');
  await expect(suite(page, 'sdk')).toContainText('Runs in this import');
  await expect(suite(page, 'browser')).toContainText('Does not run');
  await expect(suite(page, 'browser')).not.toHaveAttribute('open');
  await expect(page.locator('.ex-side [data-suite]')).toHaveCount(3);
  if (shots) {
    await page.screenshot({ path: `${shots}/extras-suites-${width}.png` });
    await page.locator('.ex-side').screenshot({ path: `${shots}/extras-suites-panel-${width}.png` });
  }
  await suite(page, 'browser').locator('> summary').click();
  await expect(suite(page, 'browser')).toContainText('playwright test');
  await suite(page, 'browser').locator('details summary').click();
  await expect(suite(page, 'browser')).toContainText('"kind": "playwright"');
  // No command widens the panel.
  expect(await page.locator('.ex-side').evaluate((side) => side.scrollWidth <= side.clientWidth)).toBe(true);

  await tests(page, 'packages/sdk', 'Skip').check();
  await expect(page.locator('.ex-foot')).toContainText('1 suite runs: api');
  // The settings change after the page loaded them. The new commands take the place of the old ones.
  timeout = '90m';
  await readToSave(page);
  await save(page).click();
  await expect(page.locator('.ex-foot').getByRole('alert')).toHaveText('The test settings changed. The new commands are not confirmed yet.');
  await expect(suite(page, 'api')).toContainText('-test.timeout=90m');
  await expect(tests(page, 'packages/sdk', 'Skip')).toBeChecked();
  await readToSave(page);
  await save(page).click();
  await expect(tests(page, 'services/api', 'Now')).toBeDisabled();
  expect(confirmed).toEqual(['10m', '90m']);
});

for (const width of [1440, 900]) wizard(`the save stands beside every command that runs at ${width} pixels`, async ({ page, studio }, info) => {
  wizard.skip(info.project.name !== 'desktop', 'The case sets its own widths.');
  await page.setViewportSize({ width, height: 900 });
  const { server } = studio;
  let timeout = '10m';
  const confirmed: string[] = [];
  server.answer(RequestService.method.getImportExtrasInventory, () => inventory(suites(timeout).list, timeout));
  server.answer(RequestService.method.finishImportExtras, ({ testDefinitionSha256 }) => {
    confirmed.push(testDefinitionSha256);
    throw new ConnectError('The test settings differ from the ones on the screen.', Code.FailedPrecondition);
  });
  await openStudio(page, studio);
  await goTo(page, '/p/importlgtm/center/extras');
  // The focus rests on an interface row, and every extra starts at Now.
  await page.locator('.ex-table').getByRole('button', { name: 'User interface of apps/web', exact: true }).click();
  await expect(page.locator('.ex-head')).toContainText('User interface');
  await expect(suite(page, 'api')).toContainText('-test.timeout=10m');
  await expect(suite(page, 'sdk')).toContainText('go test ./packages/sdk/...');
  // Both suites are longer than their place, so Save waits until the last command was on the screen.
  await expect(save(page)).toBeDisabled();
  await expect(more(page)).toBeVisible();
  await readToSave(page);
  await expect(suite(page, 'sdk')).toBeInViewport();
  timeout = '90m';
  await save(page).click();
  // Save comes back only after the replacement was on the screen.
  await expect(suite(page, 'api')).toContainText('-test.timeout=90m');
  await expect(save(page)).toBeDisabled();
  await expect(suite(page, 'api').getByText('-test.timeout=90m').first()).toBeInViewport();
  await readToSave(page);
  await more(page).waitFor({ state: 'detached' });
  // The summary and the commands leave room for the details of the extra.
  if (width === 1440) expect((await page.locator('.ex-side-body').boundingBox())!.height).toBeGreaterThanOrEqual(200);
  if (shots) await page.screenshot({ path: `${shots}/extras-beside-save-${width}.png`, animations: 'disabled' });
  await save(page).click();
  await expect.poll(() => confirmed).toEqual(['10m', '90m']);
});

/** Eight preparations: seven of them are taller than their place, and the short fifth one stands between them. */
const preparations = Array.from({ length: 8 }, (_, i) => i === 4 ? 'echo prepare-4'
  : [`echo prepare-${i}`, ...Array.from({ length: 96 }, (_, n) => `part-${i}-${n}`), ...i === 7 ? [`--list=${'0123456789'.repeat(60)}`] : [], `end-${i}`].join(' '));
/** Records which marks of the commands beside Save were ever on the screen. */
const watchMarks = (page: Page) => page.evaluate(() => {
  const seen = new Set<string>();
  (window as unknown as { marks: Set<string> }).marks = seen;
  const look = () => {
    const box = document.querySelector('.ex-foot [tabindex="0"]')?.getBoundingClientRect();
    if (box) for (const word of document.querySelectorAll('.ex-foot .ex-code span')) {
      if (!/^(prepare|end)-\d$/.test(word.textContent!)) continue;
      const at = word.getBoundingClientRect();
      if (at.height && at.top >= Math.max(box.top, 0) - 1 && at.bottom <= Math.min(box.bottom, innerHeight) + 1) seen.add(word.textContent!);
    }
    requestAnimationFrame(look);
  };
  look();
});
const marks = (page: Page) => page.evaluate(() => [...(window as unknown as { marks: Set<string> }).marks].sort());

for (const width of [1440, 900]) wizard(`a jump of the focus past a command keeps the save off at ${width} pixels`, async ({ page, studio }, info) => {
  wizard.skip(info.project.name !== 'desktop', 'The case sets its own widths.');
  await page.setViewportSize({ width, height: 900 });
  const [api] = suites('10m').list;
  studio.server.answer(RequestService.method.getImportExtrasInventory, () => inventory([{ ...api!, prepare: preparations, needs: ['go>=1.26', preparations[0]!] }], 'tall'));
  await openStudio(page, studio);
  await goTo(page, '/p/importlgtm/center/extras');
  await tests(page, 'services/api', 'Skip').check();
  await watchMarks(page);
  await tests(page, 'services/api', 'Now').focus();
  await page.keyboard.press('Space');
  await expect(save(page)).toBeDisabled();
  // The next stop after the commands is the summary of the settings, below all of them.
  await page.locator('.ex-foot').getByRole('group', { name: 'What runs' }).focus();
  await page.keyboard.press('Tab');
  await expect(suite(page, 'api').locator('details > summary')).toBeFocused();
  await expect(suite(page, 'api').locator('details > summary')).toBeInViewport();
  expect(await marks(page)).not.toContain('prepare-4');
  await page.waitForTimeout(300);
  await expect(save(page)).toBeDisabled();
  if (shots) await page.screenshot({ path: `${shots}/extras-focus-jump-${width}.png`, animations: 'disabled' });
  await readToSave(page);
  expect(await marks(page)).toEqual([...preparations.flatMap((_, i) => i === 4 ? ['prepare-4'] : [`end-${i}`, `prepare-${i}`])].sort());
  await expect(more(page)).toHaveCount(0);
  if (shots) await page.screenshot({ path: `${shots}/extras-all-read-${width}.png`, animations: 'disabled' });
  // Another selection starts again.
  await tests(page, 'services/api', 'Skip').check();
  await expect(save(page)).toBeEnabled();
});

wizard('a tests cell without a definition says that no test runs', async ({ page, studio }, info) => {
  wizard.skip(info.project.name !== 'desktop', 'One width is enough.');
  studio.server.answer(RequestService.method.getImportExtrasInventory, () => inventory([], ''));
  await openStudio(page, studio);
  await goTo(page, '/p/importlgtm/center/extras');
  await tests(page, 'services/api', 'Now').click();
  await expect(page.locator('.ex-side')).toContainText('No test definition. No test runs in this import.');
  await expect(page.locator('.ex-foot')).not.toContainText('suite');
  if (shots) await page.screenshot({ path: `${shots}/extras-no-definition.png` });
});
