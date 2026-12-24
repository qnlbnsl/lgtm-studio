import { WEB_CONTRACT } from '@lgtm/api/revision';
import { Code, ConnectError } from '@connectrpc/connect';
import { create } from '@bufbuild/protobuf';
import { expect, type Page } from '@playwright/test';
import { AgentService, AgentRole, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SettingsService } from '@lgtm/api/settings';
import { SignInMachineState, SignInService } from '@lgtm/api/signins';
import { SessionService } from '@lgtm/api/session';
import { ModelDefaultsScopeSchema, WatchModelDefaultsRequestSchema, ModelComplexity as C, ModelWorkKind as K, ModelWorkArea as A } from '@lgtm/api/model_defaults';
import { sampleModels } from './support/studio/models';
import { startSetup } from './support/welcome';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';
import { untilAborted } from './support/final-gaps-pages';
import { withGpt61MediumOnly } from './support/models-limited-effort';

const exact = { exact: true as const };
const matrixName = 'What runs for each kind of work';
const headers = ['Kind of work', 'Low complexity', 'Medium complexity', 'High complexity'];
const work = { kind: K.BUILDER, area: A.BACKEND, complexity: C.MEDIUM };
const modelTest = test.extend<{ noFolder: boolean; limitedEffort: boolean; firstRun: boolean; rig: { origin: string; models: ReturnType<typeof sampleModels>; keys: string[]; fail: (error: ConnectError) => void; signIn: () => void } }>({
  noFolder: [false, { option: true }],
  limitedEffort: [false, { option: true }],
  firstRun: [false, { option: true }],
  rig: async ({ page, website, noFolder, limitedEffort, firstRun }, use) => {
    const web = await serveWebsite(website);
    // On its first run the server has no signed-in agent, until the test signs Claude Code in.
    const models = sampleModels(firstRun ? [] : undefined);
    let signIn = () => {};
    const signedIn = new Promise<void>((resolve) => { signIn = () => { models.setHarnesses(['claude']); resolve(); }; });
    const keys: string[] = [];
    let failure: ConnectError | undefined;
    const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
      router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, SettingsService.typeName, ...(firstRun ? [SignInService.typeName] : [])] }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [{ id: 'workstation', name: 'Workstation', state: RunnerState.ONLINE,
          ...(firstRun && { hostsServer: true, runsAgents: true, harnessesScanned: true, harnesses: [{ harness: 'claude', version: '2.4.1' }] }) }] } } }; await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [{ id: 'lgtm', name: 'Studio repository', tracked: true, folders: noFolder ? [] : [{ id: 'folder', runnerId: 'workstation', resolvedPath: '/fixture/studio' }] }] } } }; await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [{ id: 'console', name: 'Console project', repositoryId: 'lgtm', runnerId: 'workstation', folderId: 'folder', leadAgentId: 'lead' }] } } }; await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) { yield { change: { case: 'all', value: { agents: [{ id: 'lead', name: 'Project lead', projectId: 'console', runnerId: 'workstation', role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, harness: 'claude' }] } } }; await untilAborted(signal); });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [] } } };
        await untilAborted(signal);
      });
      if (firstRun) router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { signIns: [] } } };
        await signedIn;
        yield { change: { case: 'saved', value: { id: 'claude-work', harness: 'claude', name: 'Work', enabled: true, machines: [{ runnerId: 'workstation', state: SignInMachineState.WORKS }] } } };
        await untilAborted(signal);
      });
      router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: !firstRun } }] } } }; await untilAborted(signal);
      });
      models.register(limitedEffort ? withGpt61MediumOnly(router) : router, (ctx) => {
        const key = ctx.requestHeader.get('Lgtm-Request-Key');
        if (!key) return;
        keys.push(key);
        if (failure) { const error = failure; failure = undefined; throw error; }
      });
    } });
    try {
      await page.addInitScript((origin) => { localStorage.setItem('lgtm:server', origin); sessionStorage.setItem('lgtm:welcome', 'server'); }, peer.origin);
      await use({ origin: web.origin, models, keys, fail: (error) => { failure = error; }, signIn });
    } finally { await peer.stop(); await web.stop(); }
  },
});
modelTest.use({ ignoreHTTPSErrors: true });
const noFolderTest = modelTest.extend({ noFolder: true });
const firstRunTest = modelTest.extend({ firstRun: true });
const openModels = async (page: Page, path = '/#/settings?section=models') => {
  await page.goto('/' + path.replace(/^\//, ''));
  await expect(page.getByRole('heading', { name: 'Models', ...exact })).toBeVisible();
  await expect(page.getByRole('table', { name: matrixName, ...exact })).toBeVisible();
};
const matrix = (page: Page) => page.getByRole('table', { name: matrixName, ...exact });
const cell = (page: Page, label: RegExp | string) => matrix(page).getByRole('button', { name: label });
type ModelPage = Page;
function panel(page: ModelPage, heading: string | RegExp = 'Server logic') {
  // The layout follows the width of the Models area, so a wide window may still use the sheet.
  return page.getByRole('complementary', { name: 'Selected work', ...exact }).or(page.getByRole('dialog', { name: heading })).first();
}
const complexityCell = (page: ModelPage, complexity: 'Low' | 'Medium' | 'High') =>
  cell(page, new RegExp(`^Builder · Server logic · ${complexity}:`));
// Select a cell without toggling it off, after showing its complexity column on a narrow screen.
async function pick(page: ModelPage, target: ReturnType<typeof cell>, complexity?: 'Low' | 'Medium' | 'High') {
  await closeSheetForSave(page);
  await expect(matrix(page)).toBeVisible();
  const complexitySwitch = page.getByRole('group', { name: 'Complexity', ...exact });
  if (complexity && await complexitySwitch.count()) await complexitySwitch.getByRole('button', { name: complexity, ...exact }).click();
  if (await target.getAttribute('aria-pressed') !== 'true') await target.click();
}
async function captureWrites(page: ModelPage) {
  const writes: Record<string, unknown>[] = [];
  await page.route('**/lgtm.v1.SettingsService/SetModelDefaults', async (route) => {
    writes.push(route.request().postDataJSON() as Record<string, unknown>);
    await route.continue();
  });
  return writes;
}
const changeCases = (request: Record<string, unknown>) =>
  // Protocol Buffers JSON writes a oneof as its member's own key.
  ((request.edits as Record<string, unknown>[] | undefined) ?? []).map((edit) => ['groupSlot', 'resetGroup', 'workOverride', 'resetWork', 'resetAll'].find((name) => name in edit) ?? 'unknown');
async function closeSheetForSave(page: ModelPage) {
  const done = page.getByRole('dialog').getByRole('button', { name: 'Done', ...exact });
  if (await done.count()) await done.click();
}
async function save(page: ModelPage) {
  await closeSheetForSave(page);
  await page.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
}
async function attemptSave(page: ModelPage) {
  await closeSheetForSave(page);
  await page.getByRole('button', { name: 'Save', ...exact }).click();
}

noFolderTest('repository Models can be configured before its first checkout exists', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await expect(page.getByText('Repository: Studio repository', exact)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Select all of Leads', ...exact })).toBeVisible();
});

modelTest('the matrix exposes its name, headers, five groups, row and cell counts, names and marks', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  const table = matrix(page);
  // Below 760 pixels the matrix shows one complexity column at a time.
  if ((page.viewportSize()?.width ?? 1440) >= 760) for (const header of headers) await expect(table.getByRole('columnheader', { name: header, ...exact })).toBeVisible();
  else await expect(table.getByRole('columnheader', { name: /complexity/ })).toHaveCount(1);
  for (const group of ['Leads', 'Builders', 'Test writers', 'Reviewers', 'Small jobs']) await expect(table.getByRole('button', { name: `Select all of ${group}`, ...exact })).toBeVisible();
  await expect(table.getByRole('row')).toHaveCount(22); // Two headers, five group rows and fifteen work rows.
  await expect(table.getByRole('rowgroup', { name: 'Roles and small jobs' }).getByRole('row')).toHaveCount(7);
  await expect(table.getByRole('rowgroup', { name: 'Work by complexity' }).getByRole('row')).toHaveCount(15);
  await expect(complexityCell(page, 'Medium')).toHaveCount(1);
  await expect(complexityCell(page, 'Medium')).toHaveAccessibleName(/^Builder · Server logic · Medium: /);
  await expect(complexityCell(page, 'Medium')).toHaveAttribute('aria-pressed', 'false');
  for (const filter of ['All work', 'Changed by you', 'Falling back today']) await expect(page.getByRole('button', { name: new RegExp(`^${filter} \\d+$`) })).toBeVisible();
});

modelTest('one cell selects, toggles off, adds with Control, and Escape clears the selection', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The second cell is covered by the sheet after the first selection.');
  await page.goto(rig.origin + '/#/settings?section=models');
  const first = complexityCell(page, 'Low');
  const second = complexityCell(page, 'Medium');
  await first.click();
  await expect(first).toHaveAttribute('aria-pressed', 'true');
  await first.click();
  await expect(first).toHaveAttribute('aria-pressed', 'false');
  await first.click();
  await second.click({ modifiers: ['Control'] });
  await expect((await panel(page, '2 kinds of work')).getByRole('heading', { name: '2 kinds of work', ...exact })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByText('Nothing selected', exact)).toBeVisible();
});

modelTest('row and group names select their cells and filters keep rows intact', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'Selecting more cells requires the matrix to remain exposed beside the sheet.');
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('button', { name: 'Select row: Server logic', ...exact }).click();
  await expect((await panel(page, '3 kinds of work')).getByRole('heading', { name: '3 kinds of work' })).toBeVisible();
  await page.getByRole('button', { name: 'Select all of Test writers', ...exact }).click();
  await expect((await panel(page, '3 kinds of work')).getByRole('heading', { name: '3 kinds of work', ...exact })).toBeVisible();
  await (await panel(page, '3 kinds of work')).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await page.getByRole('button', { name: /^Changed by you/ }).click();
  await expect(matrix(page).getByRole('row', { name: /Test writers/ })).toBeVisible();
  await expect(matrix(page).getByRole('button', { name: /^Test writer · Low:/ })).toBeVisible();
  await expect(matrix(page).getByRole('row', { name: /Builders/ })).toHaveCount(0);
});

modelTest('the side panel reports each scope state and exposes the order controls', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  const aside = panel(page);
  await expect(aside.getByRole('heading', { name: /Server logic/ })).toBeVisible();
  await expect(aside.getByText(/Matches Studio’s pick|Differs from Studio’s pick/)).toBeVisible();
  const order = aside.getByRole('list', { name: 'Order', ...exact });
  await expect(order.getByRole('listitem')).toHaveCount(2);
  await expect(order.getByRole('button', { name: 'Choice 1: GPT-6.1 Sol on Codex. Change model', ...exact })).toBeVisible();
  await expect(order.getByRole('group', { name: 'Effort, choice 1', ...exact })).toBeVisible();
  await expect(order.getByRole('button', { name: 'Move choice 1 down', ...exact })).toBeVisible();
  await expect(order.getByRole('button', { name: 'Remove choice 1', ...exact })).toBeVisible();
  await expect(aside.getByRole('button', { name: 'Add a fallback', ...exact })).toBeVisible();
  await expect(aside.getByRole('heading', { name: 'Studio’s pick', ...exact })).toBeVisible();
});

modelTest('the model menu groups roles, explains disabled choices, supports keyboard and returns focus', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The menu keyboard walk is desktop only while the matrix is behind the sheet.');
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  const aside = panel(page);
  const trigger = aside.getByRole('button', { name: 'Choice 1: GPT-6.1 Sol on Codex. Change model', ...exact });
  await trigger.click();
  const menu = page.getByRole('menu', { name: 'Model for choice 1', ...exact });
  await expect(menu.getByRole('group', { name: 'Codex', ...exact })).toBeVisible();
  await expect(menu.getByRole('menuitemradio', { name: /Studio’s pick/ }).first()).toBeVisible();
  const unavailable = menu.getByRole('menuitemradio', { name: /claude-haiku-5-5/ });
  await expect(unavailable).toBeDisabled();
  await expect(unavailable).toContainText('Missing: ');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Escape');
  await expect(trigger).toBeFocused();
});

modelTest('effort changes, move, remove, fallback limit, and saved preview status follow the contract', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  const aside = panel(page);
  const order = aside.getByRole('list', { name: 'Order', ...exact });
  await order.getByRole('group', { name: 'Effort, choice 1', ...exact }).getByRole('button', { name: 'High' }).click();
  await order.getByRole('button', { name: 'Move choice 1 down', ...exact }).click();
  await expect(order.getByRole('button', { name: /Choice 2:/ })).toBeFocused();
  await order.getByRole('button', { name: 'Remove choice 1', ...exact }).click();
  await expect(order.getByRole('button', { name: /Choice 1:/ })).toBeFocused();
  await expect(aside.getByText('Save to check what runs.', exact)).toBeVisible();
  await expect(order.getByText('Runs now', exact)).toHaveCount(0);
  await aside.getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await expect(order.getByRole('listitem')).toHaveCount(2);
});

modelTest('saved previews name the running and skipped choices, and unsaved edits suspend the preview', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  const order = panel(page).getByRole('list', { name: 'Order', ...exact });
  await expect(order.getByText('Runs now', exact)).toBeVisible();
  await expect(order.getByText(/On Workstation · account/)).toBeVisible();
  await order.getByRole('button', { name: 'Move choice 1 down', ...exact }).click();
  await expect(panel(page).getByText('Save to check what runs.', exact)).toBeVisible();
  await expect(order.getByText('Runs now', exact)).toHaveCount(0);
});

modelTest('editing several cells warns about different orders and keeps explicit settings by default', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The multi-cell walk needs the matrix beside the side panel.');
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await complexityCell(page, 'Medium').click({ modifiers: ['Control'] });
  const aside = panel(page, '2 kinds of work');
  await expect(aside.getByRole('status').filter({ hasText: 'different orders' })).toHaveText('These have different orders today. An edit replaces all 2 with the order below, which starts from Builder · Server logic · Low.');
});

modelTest('Kept as they are lists the own setting, and Also replace these changes the saved edits', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The multi-cell Leads selection requires the desktop matrix beside the panel.');
  await page.goto(rig.origin + '/#/settings?section=models');
  const writes = await captureWrites(page);
  await pick(page, cell(page, /^Project lead:/));
  await panel(page, 'Project lead').getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toEqual(['workOverride']);
  writes.length = 0;
  await page.getByRole('button', { name: 'Select all of Leads', ...exact }).click();
  const aside = panel(page, /kinds of work/);
  await expect(aside.getByRole('heading', { name: 'Kept as they are', ...exact })).toBeVisible();
  await expect(aside.getByRole('listitem').filter({ hasText: 'Project lead' })).toBeVisible();
  const replace = aside.getByRole('checkbox', { name: 'Also replace these', ...exact });
  await expect(replace).not.toBeChecked();
  await aside.getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toEqual(['groupSlot']);
  writes.length = 0;
  await page.getByRole('button', { name: 'Select all of Leads', ...exact }).click();
  const next = panel(page, /kinds of work/);
  await next.getByRole('checkbox', { name: 'Also replace these', ...exact }).check();
  await next.getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toContain('workOverride');
});

modelTest('Guide is read only, Studio’s pick can move first, and filters and scope inheritance work', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'This walk switches views after using the selected-work panel.');
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  const aside = panel(page);
  await aside.getByRole('button', { name: 'Use first: Claude Code', ...exact }).click();
  await expect(aside.getByText('First', exact)).toBeVisible();
  await page.getByRole('button', { name: 'Studio’s guide', ...exact }).click();
  const guide = page.getByRole('table', { name: 'Studio’s guide for each kind of work', ...exact });
  await expect(guide).toBeVisible();
  await expect(guide.getByRole('button')).toHaveCount(0);
  await expect(guide.getByText('Studio’s guide', exact)).toBeVisible();
});

modelTest('repository preview, inheritance, and machine selection are named controls', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await expect(page.getByLabel('Preview in project', exact)).toBeVisible();
  await page.getByLabel('Preview in project', exact).selectOption('console');
  await expect(page.getByText(/Previewing project/)).toContainText('Console project');
  // "On machine" appears only with more than one online runner; this rig has one.
  await expect(page.getByLabel('On machine', exact)).toHaveCount(0);
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  // An inherited cell has no action. A local edit gains "Inherit", and inheriting again empties the draft.
  await expect(panel(page).getByRole('button', { name: /^Inherit from / })).toHaveCount(0);
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await panel(page).getByRole('button', { name: /^Inherit from / }).click();
  await expect(panel(page).getByText(/Inherited from /)).toBeVisible();
  await expect(page.getByRole('status').filter({ hasText: 'No unsaved changes' })).toBeVisible();
});

modelTest('the order stops at 32 choices', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  const aside = panel(page);
  const order = aside.getByRole('list', { name: 'Order', ...exact });
  for (let count = await order.getByRole('listitem').count(); count < 32; count = await order.getByRole('listitem').count()) {
    await aside.getByRole('button', { name: 'Add a fallback', ...exact }).click();
  }
  await expect(order.getByRole('listitem')).toHaveCount(32);
  await expect(aside.getByRole('button', { name: 'Add a fallback', ...exact })).toBeDisabled();
});

modelTest('save is atomic, retains a failed draft, and reviews changes made elsewhere', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, cell(page, /^Repository agent:/));
  await panel(page, 'Repository agent').getByRole('button', { name: 'Add a fallback', ...exact }).click();
  rig.fail(new ConnectError('The server did not answer.', Code.Unavailable));
  await attemptSave(page);
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.getByRole('status').filter({ hasText: '1 unsaved' })).toBeVisible();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await pick(page, cell(page, /^Repository agent:/));
  await panel(page, 'Repository agent').getByRole('button', { name: 'Add a fallback', ...exact }).click();
  rig.models.setHarnesses(['claude']);
  await expect(page.getByRole('alert')).toContainText('Model settings changed elsewhere.');
  await closeSheetForSave(page);
  await page.getByRole('button', { name: 'Review latest choices', ...exact }).click();
  await expect(page.getByRole('dialog', { name: 'Review model changes', ...exact })).toContainText('Latest saved');
});

modelTest('unknown save outcome retries the same request, compares suggestions, and acknowledges list versions', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, cell(page, /^Repository agent:/));
  await panel(page, 'Repository agent').getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await page.route('**/lgtm.v1.SettingsService/SetModelDefaults', async (route) => { await route.fetch(); await route.abort('connectionfailed'); }, { times: 1 });
  await attemptSave(page);
  await expect(page.getByRole('status').filter({ hasText: 'outcome is unknown' })).toBeVisible();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(rig.keys[1]).toBe(rig.keys[0]);
  await page.getByRole('button', { name: 'Compare with Studio’s suggestions', ...exact }).click();
  await expect(page.getByRole('dialog', { name: /Studio’s suggestions/ })).toBeVisible();
  await page.getByRole('dialog', { name: /Studio’s suggestions/ }).getByRole('button', { name: 'Cancel', ...exact }).click();
  await page.getByRole('button', { name: 'Acknowledge list version', ...exact }).click();
});

firstRunTest('the guided first run keeps defaults, saves a draft, and offers its empty state without sign-in', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/setup');
  await startSetup(page);
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await expect(page.getByRole('table', { name: matrixName, ...exact })).toBeVisible();
  await expect(page.getByText('Sign in to an agent to choose models.', exact)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Keep defaults and continue', ...exact })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Continue without changing models', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Back', ...exact }).click();
  const claude = page.getByRole('list', { name: 'Agents', ...exact }).getByRole('listitem').filter({ hasText: 'Claude Code' });
  await expect(claude).toContainText('Needs sign-in');
  rig.signIn();
  await expect(claude).toContainText('Ready');
  await page.getByRole('button', { name: 'Continue', ...exact }).click();
  await page.getByRole('button', { name: 'Select all of Leads', ...exact }).click();
  await panel(page, /kinds of work/).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'unsaved' })).toBeVisible();
  if ((page.viewportSize()?.width ?? 1440) < 1024) await panel(page, /kinds of work/).getByRole('button', { name: 'Done', ...exact }).click();
  await page.getByRole('button', { name: 'Save and continue', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
});

modelTest('a permission-denied save turns the viewer read only', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  rig.fail(new ConnectError('Permission denied.', Code.PermissionDenied));
  await attemptSave(page);
  await expect(matrix(page)).toBeVisible();
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  await expect(panel(page).getByRole('button', { name: 'Add a fallback', ...exact })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Save', ...exact })).toHaveCount(0);
});

modelTest('leaving with a draft asks before discarding', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The navigation guard is tested with the desktop matrix visible.');
  await page.goto(rig.origin + '/#/p/console/settings/models');
  await pick(page, cell(page, /^Project lead:/));
  await panel(page, 'Project lead').getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await closeSheetForSave(page);
  page.once('dialog', (dialog) => dialog.dismiss());
  await page.getByRole('link', { name: 'Home', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'unsaved' })).toBeVisible();
});

for (const width of [1023, 759, 390]) modelTest(`the matrix and panel fit the ${width}px layout`, async ({ page, rig }) => {
  await page.setViewportSize({ width, height: 844 });
  await page.goto(rig.origin + '/#/settings?section=models');
  await expect(matrix(page)).toBeVisible();
  if (width < 1024) {
    await pick(page, complexityCell(page, 'Medium'), 'Medium');
    await expect(panel(page).getByRole('button', { name: 'Done', ...exact })).toBeVisible();
    await panel(page).getByRole('button', { name: 'Done', ...exact }).click();
  }
  if (width < 760) {
    for (const value of ['Low', 'Medium', 'High']) {
      const switchButton = page.getByRole('button', { name: value, ...exact });
      await expect(switchButton).toBeVisible();
      await switchButton.click();
      await expect(matrix(page).getByRole('columnheader', { name: /complexity/i })).toHaveCount(1);
      await expect(cell(page, /^Project lead:/)).toBeVisible();
      await expect(cell(page, /^Commit and pull request messages/)).toBeVisible();
    }
  }
  if (width === 390) expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

modelTest('the page uses order language throughout', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await expect(page.getByText(/Differs from Studio’s pick|Not saved yet|Falling back/).first()).toBeVisible();
  await expect(page.getByText(/\b(ladder|rung|Apply to draft)\b/i)).toHaveCount(0);
});

modelTest('a saved preview marks a rejected first choice and the filter count follows a draft', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The filter bar is covered by the sheet while work is selected.');
  await page.goto(rig.origin + '/#/settings?section=models');
  const changedFilter = () => page.getByRole('button', { name: /^Changed by you \d+$/ });
  const count = async () => Number((await changedFilter().innerText()).match(/\d+/)?.[0]);
  const before = await count();
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await expect.poll(count).toBeGreaterThan(before);
  await page.getByRole('button', { name: /^All work \d+$/ }).click();
  await expect(matrix(page).getByRole('row', { name: /Server logic/ })).toBeVisible();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  rig.models.setHarnesses(['claude']);
  await pick(page, complexityCell(page, 'Low'), 'Low');
  const preview = panel(page).getByRole('list', { name: 'Order', ...exact });
  await expect(preview.getByText('Skipped', exact)).toBeVisible();
  await expect(preview).toContainText('This harness is not signed in.');
  await expect(preview.getByText('Runs now', exact)).toBeVisible();
  rig.models.setHarnesses([]);
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await expect(complexityCell(page, 'Low')).toHaveAccessibleName(/Cannot run/);
});

modelTest('all five accessible cell marks change with saved and draft state', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The mark walk changes selection while keeping the matrix exposed.');
  await page.goto(rig.origin + '/#/settings?section=models');
  const low = complexityCell(page, 'Low');
  await low.click();
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await expect(low).toHaveAccessibleName(/not saved yet/);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await expect(low).toHaveAccessibleName(/Differs from Studio’s pick/);
  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await pick(page, low, 'Low');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await expect(low).toHaveAccessibleName(/Own setting/);
  rig.models.setHarnesses(['claude']);
  await expect(low).toHaveAccessibleName(/Falling back/);
  rig.models.setHarnesses([]);
  await expect(low).toHaveAccessibleName(/Cannot run/);
});

modelTest('the Guide table contains evaluated, provisional and unevaluated cells without controls', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('button', { name: 'Studio’s guide', ...exact }).click();
  const guide = page.getByRole('table', { name: 'Studio’s guide for each kind of work', ...exact });
  await expect(guide.getByRole('cell').filter({ hasText: /Opus 5\.5.*High/ })).not.toHaveCount(0);
  await expect(guide.getByRole('cell', { name: /Provisional/ })).not.toHaveCount(0);
  await expect(guide.getByRole('cell', { name: /Not evaluated/ })).not.toHaveCount(0);
  await expect(guide.getByRole('button')).toHaveCount(0);
});

modelTest('Leads has a bulk action without an extra model row, and expanded leads add nine areas each', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The expanded Leads rows are checked with the desktop matrix exposed.');
  await page.goto(rig.origin + '/#/settings?section=models');
  await expect(cell(page, /^All leads/)).toHaveCount(0);
  await expect(matrix(page).getByRole('rowgroup', { name: 'Roles and small jobs' }).getByText(/complexity/)).toHaveCount(0);
  await expect(cell(page, /^Project lead:/)).toHaveAccessibleName(/Project lead.*inherited/i);
  await page.getByRole('checkbox', { name: 'Show lead work areas', ...exact }).check();
  for (const role of ['Repository agent', 'Project lead', 'Team lead']) {
    await expect(matrix(page).getByRole('button', { name: new RegExp(`^Select row: ${role} · `) })).toHaveCount(9);
  }
});

modelTest('the model menu changes the cell name, keeps an offered effort, and supports keyboard and outside click', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The model menu keyboard walk is desktop only while the sheet covers the matrix.');
  await page.goto(rig.origin + '/#/settings?section=models');
  const selected = complexityCell(page, 'Medium');
  await expect(selected).toHaveAccessibleName(/^Builder · Server logic · Medium: GPT-6\.1 Sol/);
  await selected.click();
  const aside = panel(page);
  await aside.getByRole('group', { name: 'Effort, choice 1', ...exact }).getByRole('button', { name: 'Medium', ...exact }).click();
  const trigger = aside.getByRole('button', { name: 'Choice 1: GPT-6.1 Sol on Codex. Change model', ...exact });
  await trigger.click();
  const menu = page.getByRole('menu', { name: 'Model for choice 1', ...exact });
  const sonnet = menu.getByRole('menuitemradio', { name: /claude-sonnet-5-5/ });
  const menuItems = await menu.getByRole('menuitemradio').all();
  const enabled = [] as number[];
  for (let i = 0; i < menuItems.length; i++) if (await menuItems[i]!.isEnabled()) enabled.push(i);
  let sonnetIndex = -1;
  for (let i = 0; i < menuItems.length; i++) if ((await menuItems[i]!.innerText()).includes('claude-sonnet-5-5')) sonnetIndex = i;
  const nextEnabled = enabled.find((index) => index > sonnetIndex) ?? enabled[0]!;
  await sonnet.focus();
  await page.keyboard.press('ArrowDown');
  await expect(menuItems[nextEnabled]!).toBeFocused();
  await page.keyboard.press('ArrowUp');
  await expect(sonnet).toBeFocused();
  await sonnet.click();
  await expect(aside.getByRole('group', { name: 'Effort, choice 1', ...exact }).getByRole('button', { name: 'Medium', ...exact })).toHaveAttribute('aria-pressed', 'true');
  await expect(selected).toHaveAccessibleName(/Sonnet 5\.5/);
  await expect(selected).not.toHaveAccessibleName(/: GPT-6\.1 Sol/);
  await aside.getByRole('button', { name: /^Choice 1: .* Change model$/ }).click();
  await page.getByRole('heading', { name: 'Models', ...exact }).click();
  await expect(page.getByRole('menu', { name: 'Model for choice 1', ...exact })).toHaveCount(0);
});

const limitedEffortTest = modelTest.extend({ limitedEffort: true });
limitedEffortTest('choosing a model without the current effort moves to its nearest offered effort', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The nearest-effort menu walk is desktop only while the matrix is exposed.');
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  const aside = panel(page);
  await expect(aside.getByRole('group', { name: 'Effort, choice 1', ...exact }).getByRole('button', { name: 'High', ...exact })).toHaveAttribute('aria-pressed', 'true');
  await aside.getByRole('button', { name: 'Choice 1: GPT-6.1 Sol on Codex. Change model', ...exact }).click();
  await page.getByRole('menu', { name: 'Model for choice 1', ...exact }).getByRole('menuitemradio', { name: /gpt-6\.1-sol/ }).click();
  await expect(aside.getByRole('group', { name: 'Effort, choice 1', ...exact }).getByRole('button', { name: 'Medium', ...exact })).toHaveAttribute('aria-pressed', 'true');
});

modelTest('Lead work area keyboard selection and save need no pointer actions', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The keyboard-only full edit is covered on desktop; the phone uses the sheet footer.');
  await page.goto(rig.origin + '/#/settings?section=models');
  const target = complexityCell(page, 'Medium');
  await target.focus();
  const next = complexityCell(page, 'High');
  await page.keyboard.press('ArrowRight');
  await expect(next).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('Enter');
  await expect(target).toHaveAttribute('aria-pressed', 'true');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('status').filter({ hasText: 'unsaved' })).toBeVisible();
  await page.getByRole('button', { name: 'Save', ...exact }).focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
});

modelTest('one cell stages one group slot and sends one request only when Save is pressed', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  const writes = await captureWrites(page);
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  expect(writes).toHaveLength(0);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(writes).toHaveLength(1);
  expect(changeCases(writes[0]!)).toEqual(['groupSlot']);
});

modelTest('a lead row writes its work override, and All leads writes the group slot', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The lead row and group cells are checked with the desktop matrix exposed.');
  await page.goto(rig.origin + '/#/settings?section=models');
  const writes = await captureWrites(page);
  await page.getByRole('button', { name: 'Select row: Project lead', ...exact }).click();
  await panel(page, 'Project lead').getByRole('button', { name: 'Add a fallback', ...exact }).click();
  expect(writes).toHaveLength(0);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toEqual(['workOverride']);
  writes.length = 0;
  await page.getByRole('button', { name: 'Select all of Leads', ...exact }).click();
  await panel(page, /kinds of work/).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  expect(writes).toHaveLength(0);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toEqual(['groupSlot']);
});

modelTest('a multi-cell edit stages every group slot in one saved request', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The multi-cell matrix selection is desktop only.');
  await page.goto(rig.origin + '/#/settings?section=models');
  const writes = await captureWrites(page);
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await complexityCell(page, 'Medium').click({ modifiers: ['Control'] });
  await panel(page, '2 kinds of work').getByRole('button', { name: 'Add a fallback', ...exact }).click();
  expect(writes).toHaveLength(0);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(writes).toHaveLength(1);
  expect(changeCases(writes[0]!)).toEqual(['groupSlot', 'groupSlot']);
});

modelTest('Reset and Inherit confirmation actions stage resetAll edits without sending until Save', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  const writes = await captureWrites(page);
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  writes.length = 0;
  await page.getByRole('button', { name: 'Use all of Studio’s picks', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Reset', ...exact }).click();
  expect(writes).toHaveLength(0);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  // At service scope the reset is followed by Studio's suggested group slots, as before the redesign.
  expect(changeCases(writes[0]!)[0]).toBe('resetAll');
  writes.length = 0;
  await page.goto(rig.origin + '/#/p/console/settings/models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  writes.length = 0;
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  await panel(page).getByRole('button', { name: /^Inherit from / }).click();
  expect(writes).toHaveLength(0);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toEqual(['resetGroup']);
  writes.length = 0;
  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  writes.length = 0;
  await page.getByRole('button', { name: 'Inherit model choices', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Inherit', ...exact }).click();
  expect(writes).toHaveLength(0);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toEqual(['resetAll']);
});

modelTest('Use group default writes resetWork, and Use first writes the selected lead work override', async ({ page, rig }) => {
  test.skip((page.viewportSize()?.width ?? 1440) < 1024, 'The lead work selection stays visible beside the desktop panel.');
  await page.goto(rig.origin + '/#/p/console/settings/models');
  const writes = await captureWrites(page);
  await page.getByRole('button', { name: 'Select row: Project lead', ...exact }).click();
  await panel(page, 'Project lead').getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toEqual(['workOverride']);
  writes.length = 0;
  await pick(page, cell(page, /^Project lead:/));
  await panel(page, 'Project lead').getByRole('button', { name: 'Use group default: Project lead', ...exact }).click();
  expect(writes).toHaveLength(0);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toEqual(['resetWork']);
  writes.length = 0;
  await page.getByRole('button', { name: 'Select row: Project lead', ...exact }).click();
  await panel(page, 'Project lead').getByRole('button', { name: 'Use first: Claude Code', ...exact }).click();
  expect(writes).toHaveLength(0);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(changeCases(writes[0]!)).toEqual(['workOverride']);
});

modelTest('Discard asks for confirmation and leaves no unsaved edits when accepted', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await closeSheetForSave(page);
  page.once('dialog', (dialog) => dialog.accept());
  await page.getByRole('button', { name: 'Discard', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'No unsaved changes.' })).toBeVisible();
});

modelTest('the status line shows the service match, difference action, scoped local state, and inherited state', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await expect(panel(page).getByText('Matches Studio’s pick', exact)).toBeVisible();
  await expect(panel(page).getByRole('button', { name: /^Reset to Studio’s pick:/ })).toHaveCount(0);
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await expect(panel(page).getByText(/Differs from Studio’s pick · not saved yet/)).toBeVisible();
  await expect(panel(page).getByRole('button', { name: /^Reset to Studio’s pick:/ })).toHaveCount(1);
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();

  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await expect(panel(page).getByText(/Inherited from /)).toBeVisible();
  await expect(panel(page).getByRole('button', { name: /^Inherit from / })).toHaveCount(0);
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await expect(panel(page).getByText('Set for this repository', exact)).toBeVisible();
  await expect(panel(page).getByRole('button', { name: /^Inherit from / })).toHaveCount(1);

  await page.goto(rig.origin + '/#/p/console/settings/models');
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await expect(panel(page).getByText(/Inherited from /)).toBeVisible();
  await expect(panel(page).getByText(/An edit sets it for this project only\./)).toBeVisible();
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await pick(page, complexityCell(page, 'Low'), 'Low');
  await expect(panel(page).getByText('Set for this project', exact)).toBeVisible();
  await expect(panel(page).getByRole('button', { name: /^Inherit from / })).toHaveCount(1);

  await closeSheetForSave(page);
  await page.getByRole('button', { name: 'Select all of Leads', ...exact }).click();
  await panel(page, /All leads|kinds of work/).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await pick(page, cell(page, /^Project lead:/));
  await panel(page, 'Project lead').getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await pick(page, cell(page, /^Project lead:/));
  await expect(panel(page, 'Project lead').getByText('Own setting, apart from its group', exact)).toBeVisible();
  await expect(panel(page, 'Project lead').getByRole('button', { name: 'Use group default: Project lead', ...exact })).toHaveCount(1);
});

modelTest('Use all of Studio’s picks and Inherit model choices require confirmation and stage their edits', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await page.getByRole('button', { name: 'Use all of Studio’s picks', ...exact }).click();
  const resetDialog = page.getByRole('dialog');
  await expect(resetDialog).toContainText('Builder');
  await resetDialog.getByRole('button', { name: 'Reset', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'unsaved' })).toBeVisible();
  page.once('dialog', (dialog) => dialog.accept());
  await page.getByRole('button', { name: 'Discard', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'No unsaved changes.' })).toBeVisible();
  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await pick(page, complexityCell(page, 'Medium'), 'Medium');
  await panel(page).getByRole('button', { name: 'Add a fallback', ...exact }).click();
  await save(page);
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await page.getByRole('button', { name: 'Inherit model choices', ...exact }).click();
  await expect(page.getByRole('dialog')).toContainText('Server logic');
  await page.getByRole('dialog').getByRole('button', { name: 'Inherit', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'unsaved' })).toBeVisible();
});

modelTest('a test writer can prefer an independent counterpart and keep it after reload', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  const writer = cell(page, /^Test writer · Medium:/);
  await pick(page, writer, 'Medium');
  const part = panel(page, 'Test writer');
  await part.getByLabel('Builder and effort').selectOption({ index: 1 });
  await part.getByLabel('Preferred test writer').selectOption({ index: 1 });
  await part.getByRole('button', { name: 'Add pairing', ...exact }).click();
  await expect(part.getByRole('button', { name: 'Remove pairing', ...exact })).toBeVisible();
  await save(page);
  await page.reload();
  await pick(page, writer, 'Medium');
  await expect(part.getByRole('button', { name: 'Remove pairing', ...exact })).toBeVisible();
  await part.getByRole('button', { name: 'Remove pairing', ...exact }).click();
  await expect(part.getByRole('button', { name: 'Remove pairing', ...exact })).toHaveCount(0);
});

modelTest('context settings inherit a threshold and reset model overrides separately', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  const writes = await captureWrites(page);
  const open = page.getByRole('button', { name: 'Context management', ...exact });
  const modal = page.getByRole('dialog', { name: 'Context management' });
  const apply = modal.getByRole('button', { name: 'Apply to draft' });
  await open.click();
  await modal.getByLabel('Automatic compaction').selectOption('custom');
  await modal.getByRole('spinbutton').fill('310000');
  await modal.getByLabel('Model to override').selectOption({ index: 1 });
  await modal.getByRole('button', { name: 'Add override' }).click();
  await modal.getByRole('spinbutton').last().fill('145000');
  await apply.click();
  await save(page);
  expect(writes[0]).toMatchObject({ edits: [{ contextPolicy: { tokens: 310000, models: [{ tokens: 145000 }] } }] });
  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await open.click();
  await expect(modal.getByLabel('Automatic compaction')).toContainText(/310.?000/);
  await modal.getByLabel('Automatic compaction').selectOption('native');
  await apply.click();
  await save(page);
  expect(writes[1]).toMatchObject({ edits: [{ contextPolicy: { tokens: 0 } }] });
  await open.click();
  await modal.getByRole('button', { name: 'Reset context to inherited settings' }).click();
  await apply.click();
  await save(page);
  expect(writes[2]?.edits).toEqual([{ contextPolicy: {} }]);
});
