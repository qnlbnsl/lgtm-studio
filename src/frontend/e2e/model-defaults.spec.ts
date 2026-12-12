import { Code, ConnectError } from '@connectrpc/connect';
import { create } from '@bufbuild/protobuf';
import { expect } from '@playwright/test';
import { AgentService, AgentRole, AgentState } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SettingsService } from '@lgtm/api/settings';
import { SessionService } from '@lgtm/api/session';
import { ModelDefaultsScopeSchema, WatchModelDefaultsRequestSchema } from '@lgtm/api/model_defaults';
import { sampleModels } from '../../mock-server/src/models';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';
import { untilAborted } from './support/final-gaps-pages';

const exact = { exact: true };
const modelTest = test.extend<{ noFolder: boolean; rig: { origin: string; models: ReturnType<typeof sampleModels>; keys: string[]; fail: (error: ConnectError) => void } }>({
  noFolder: [false, { option: true }],
  rig: async ({ page, website, noFolder }, use) => {
    const web = await serveWebsite(website);
    const models = sampleModels();
    const keys: string[] = [];
    let failure: ConnectError | undefined;
    const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
      router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: 1, signedIn: true,
        services: [ProjectService.typeName, AgentService.typeName, SettingsService.typeName] }));
      router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { clients: [{ id: 'workstation', name: 'Workstation', state: ClientState.ONLINE }] } } }; await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [{ id: 'lgtm', name: 'Studio repository', tracked: true, folders: noFolder ? [] : [{ id: 'folder', clientId: 'workstation', resolvedPath: '/fixture/studio' }] }] } } }; await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [{ id: 'console', name: 'Console project', repositoryId: 'lgtm', clientId: 'workstation', folderId: 'folder', leadAgentId: 'lead' }] } } }; await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) { yield { change: { case: 'all', value: { agents: [{ id: 'lead', name: 'Project lead', projectId: 'console', clientId: 'workstation', role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE, harness: 'claude' }] } } }; await untilAborted(signal); });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) { yield { change: { case: 'all', value: { choices: [] } } }; await untilAborted(signal); });
      router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: true } }] } } }; await untilAborted(signal);
      });
      models.register(router, (ctx) => {
        const key = ctx.requestHeader.get('Lgtm-Request-Key');
        if (!key) return;
        keys.push(key);
        if (failure) { const error = failure; failure = undefined; throw error; }
      });
    } });
    try {
      await page.addInitScript((origin) => { localStorage.setItem('lgtm:server', origin); sessionStorage.setItem('lgtm:welcome', 'server'); }, peer.origin);
      await use({ origin: web.origin, models, keys, fail: (error) => { failure = error; } });
    } finally { await peer.stop(); await web.stop(); }
  },
});
modelTest.use({ ignoreHTTPSErrors: true });

const noFolderTest = modelTest.extend({ noFolder: true });
noFolderTest('repository Models can be configured before its first checkout exists', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await expect(page.getByText('Repository: Studio repository', exact)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Override group: Leads', ...exact })).toBeVisible();
});

modelTest('Models has a read-only Guide and prefilled ranked Defaults at both widths', async ({ page, rig }, info) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await expect(page.getByRole('heading', { name: 'Models for your work', ...exact })).toBeVisible();
  const guide = page.getByRole('region', { name: 'Guide', ...exact });
  await expect(guide.locator(info.project.name === 'desktop' ? '.model-guide-table' : '.model-guide-cards').getByText('Claude Code', exact).first()).toBeVisible();
  await expect(guide.locator('select')).toHaveCount(0);
  await expect(guide.locator(info.project.name === 'desktop' ? 'table' : '.model-guide-cards')).toBeVisible();
  const defaults = page.getByRole('region', { name: 'Defaults', ...exact });
  for (const name of ['Leads', 'Builders', 'Test writers', 'Reviewers', 'Small jobs']) await expect(defaults.getByRole('heading', { name, ...exact })).toBeVisible();
  await expect(defaults).toContainText('Claude Code · claude-opus-5-5 · Medium effort');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.screenshot({ path: info.outputPath('models.png'), fullPage: true });
});

modelTest('a group edit preserves its work override and keeps keyboard ordering controls', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('button', { name: 'Override this work: Project lead', ...exact }).click();
  const editor = page.getByRole('dialog');
  await editor.getByRole('button', { name: 'Move down: Project lead, rung 1', ...exact }).click();
  await editor.getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.getByRole('button', { name: 'Edit group: Leads', ...exact }).click();
  await expect(editor).toContainText('Preserved overrides');
  await expect(editor).toContainText('Project lead');
  await editor.getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  const view = rig.models.view(create(WatchModelDefaultsRequestSchema, { scope: create(ModelDefaultsScopeSchema, { target: { case: 'serviceId', value: 'service' } }) }));
  expect(view.local?.workOverrides[0]?.ladder?.rungs[0]?.selection?.harness).toBe('codex');
});

modelTest('a scoped unavailable override stays overridden while its lower-scope fallback is visible', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/p/console/settings/models');
  await expect(page.getByText('Project: Console project', exact)).toBeVisible();
  await page.getByRole('button', { name: 'Override group: Leads', ...exact }).click();
  const editor = page.getByRole('dialog');
  await editor.getByRole('button', { name: 'Remove: Leads, rung 2', ...exact }).click();
  await editor.getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  rig.models.setHarnesses(['codex']);
  const leads = page.getByRole('group', { name: 'Leads', ...exact });
  await expect(leads).toContainText('Overridden for this project');
  await expect(leads).toContainText('Using fallback from');
  await expect(leads).toContainText('Studio would use Codex');
  await expect(leads).toContainText('This harness is not signed in.');
});

modelTest('repository Models offers a labelled project preview and local inheritance actions', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await expect(page.getByText('Repository: Studio repository', exact)).toBeVisible();
  await expect(page.getByLabel('Preview in project', exact)).toBeVisible();
  await page.getByLabel('Preview in project', exact).selectOption('console');
  await expect(page.getByText('Previewing project: Console project', exact)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Inherit all', ...exact })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

modelTest('an inherited work override has its own preview beside a different group choice', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/r/lgtm/settings/models');
  await page.getByRole('button', { name: 'Override this work: Project lead', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Move down: Project lead, rung 1', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await page.goto(rig.origin + '/#/p/console/settings/models');
  const work = page.locator('.model-work').filter({ has: page.getByRole('heading', { name: 'Project lead', ...exact }) });
  await expect(work).toContainText('Inherits from repository');
  await expect(work).toContainText('Studio would use Codex');
  await expect(page.getByRole('button', { name: 'Override this work: Project lead', ...exact })).toBeVisible();
});

modelTest('repository choices save while previewing a project with its own revision', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/p/console/settings/models');
  await page.getByRole('button', { name: 'Override group: Leads', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await page.evaluate(() => { location.hash = '/r/lgtm/settings/models'; });
  await page.getByLabel('Preview in project', exact).selectOption('console');
  await expect(page.getByText('Previewing project: Console project', exact)).toBeVisible();
  await page.getByRole('button', { name: 'Override group: Leads', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  const req = create(WatchModelDefaultsRequestSchema, { scope: { target: { case: 'repositoryId', value: 'lgtm' } }, previewProjectId: 'console' });
  const view = rig.models.view(req);
  expect(view.local?.revision).toBe(2n);
  expect(view.sources?.projectRevision).toBe(0n);
  expect(view.previews[0]?.resolution?.sources?.projectRevision).toBe(2n);
});

modelTest('list comparison accepts a group suggestion while preserving explicit work overrides after reload', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('button', { name: 'Override this work: Project lead', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Move down: Project lead, rung 1', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await page.getByRole('button', { name: 'Use Studio’s suggestions', ...exact }).first().click();
  const compare = page.getByRole('dialog');
  await expect(compare).toContainText('Explicit work overrides remain unchanged.');
  await compare.getByRole('button', { name: 'Accept selected suggestions', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('button', { name: 'Edit: Project lead', ...exact })).toBeVisible();
  const view = rig.models.view(create(WatchModelDefaultsRequestSchema, { scope: { target: { case: 'serviceId', value: 'service' } } }));
  expect(view.local?.workOverrides[0]?.ladder?.rungs[0]?.selection?.harness).toBe('codex');
  expect(view.local?.groupSlots[0]?.ladder?.rungs[0]?.selection?.harness).toBe('claude');
});

test('Models keeps a draft through Agents and visits its empty state after skipping sign-in', async ({ page, website }) => {
  // The in-page sample animates sign-ins without calling any provider.
  const web = await serveWebsite(website);
  try {
    await page.goto(web.origin + '/#/setup');
    await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
    await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
    await expect(page.getByRole('region', { name: 'Guide', ...exact })).toContainText('Sign in to an agent to see its evaluation.');
    await expect(page.getByRole('button', { name: 'Keep defaults and continue', ...exact })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Continue without changing models', ...exact })).toBeVisible();
    await page.getByRole('button', { name: 'Back', ...exact }).click();
    const claude = page.getByRole('list', { name: 'Detected harnesses', ...exact }).getByRole('listitem').first();
    await claude.getByRole('button', { name: 'Sign in', ...exact }).click();
    await expect(claude).toContainText('Ready', { timeout: 5000 });
    await page.getByRole('button', { name: 'Continue', ...exact }).click();
    const footer = page.locator('.model-footer');
    await expect(footer.getByRole('button', { name: 'Keep defaults and continue', ...exact })).toBeVisible();
    const gap = () => footer.evaluate(el => Math.abs(innerHeight - el.getBoundingClientRect().bottom));
    await expect.poll(gap).toBeLessThan(1);
    const body = page.locator('.gs-body');
    await body.evaluate(el => { el.scrollTop = el.scrollHeight / 2; });
    await expect.poll(gap).toBeLessThan(1);
    await body.evaluate(el => { el.scrollTop = el.scrollHeight; });
    await expect.poll(gap).toBeLessThan(1);
    await page.getByRole('button', { name: 'Edit group: Leads', ...exact }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Remove: Leads, rung 1', ...exact }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
    await page.getByRole('button', { name: 'Back', ...exact }).click();
    await page.getByRole('button', { name: 'Continue', ...exact }).click();
    await expect(page.getByRole('status').filter({ hasText: '1 unsaved change.' })).toBeVisible();
    await page.getByRole('button', { name: 'Save and continue', ...exact }).click();
    await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
    await page.getByRole('button', { name: 'Back', ...exact }).click();
    await expect(page.getByRole('heading', { name: 'Models for your work', ...exact })).toBeVisible();
  } finally { await web.stop(); }
});

modelTest('a failed save retains the draft and an uncertain retry keeps its request key', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('button', { name: 'Edit group: Leads', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Move down: Leads, rung 1', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  rig.fail(new ConnectError('The server did not answer.', Code.Unavailable));
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('alert')).toContainText('Your model choices were not saved. Try again.');
  await expect(page.getByRole('status').filter({ hasText: '1 unsaved change.' })).toBeVisible();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(rig.keys).toHaveLength(2);
  expect(rig.keys[1]).toBe(rig.keys[0]);
});

modelTest('Inherit previews the replacement and removes only the project override', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/p/console/settings/models');
  await page.getByRole('button', { name: 'Override group: Leads', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  await page.getByRole('button', { name: 'Inherit group: Leads', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Inherit: Leads', ...exact });
  await expect(dialog).toContainText('The configured replacement comes from');
  await expect(dialog).toContainText('Claude Code');
  await dialog.getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  const view = rig.models.view(create(WatchModelDefaultsRequestSchema, { scope: { target: { case: 'projectId', value: 'console' } } }));
  expect(view.local?.groupSlots).toEqual([]);
});

modelTest('a scope change asks to discard the draft and never saves it to the repository', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/p/console/settings/models');
  await page.getByRole('button', { name: 'Override group: Leads', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  page.once('dialog', (dialog) => dialog.dismiss());
  await page.evaluate(() => { location.hash = '/r/lgtm/settings/models'; });
  await expect(page).toHaveURL(/#\/p\/console\/settings\/models$/);
  await expect(page.getByRole('status').filter({ hasText: '1 unsaved change.' })).toBeVisible();
  page.once('dialog', (dialog) => dialog.accept());
  await page.evaluate(() => { location.hash = '/r/lgtm/settings/models'; });
  await expect(page.getByText('Repository: Studio repository', exact)).toBeVisible();
  expect(rig.keys).toHaveLength(0);
});

modelTest('inventory changes require an explicit review while preserving the draft', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('button', { name: 'Edit group: Leads', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Move down: Leads, rung 1', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  rig.models.setHarnesses(['codex']);
  await expect(page.getByRole('alert')).toContainText('Model settings changed elsewhere.');
  await expect(page.getByRole('button', { name: 'Save model choices', ...exact })).toBeDisabled();
  await page.getByRole('button', { name: 'Review latest choices', ...exact }).first().click();
  const dialog = page.getByRole('dialog', { name: 'Review model changes', ...exact });
  await expect(dialog).toContainText('Your draft');
  await expect(dialog).toContainText('Latest saved ladder');
  await dialog.getByRole('button', { name: 'Keep draft with latest revisions', ...exact }).click();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  const view = rig.models.view(create(WatchModelDefaultsRequestSchema, { scope: { target: { case: 'serviceId', value: 'service' } } }));
  expect(view.local?.groupSlots[0]?.ladder?.rungs.map((r) => r.selection?.harness)).toEqual(['codex', 'claude']);
});

for (const failure of ['lost reply', 'internal error']) for (const review of [false, true]) modelTest(`a committed save with ${failure === 'internal error' ? 'an' : 'a'} ${failure} replays once${review ? ' after keeping the reviewed draft' : ''}`, async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('button', { name: 'Edit group: Leads', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Move down: Leads, rung 1', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.route('**/lgtm.v1.SettingsService/SetModelDefaults', async (route) => {
    await route.fetch(); // The server commits and publishes before the browser loses the reply.
    if (failure === 'lost reply') await route.abort('connectionfailed');
    else await route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ code: 'internal', message: 'The reply could not be delivered.' }) });
  }, { times: 1 });
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('alert').filter({ hasText: 'Try again' })).toBeVisible();
  const req = create(WatchModelDefaultsRequestSchema, { scope: { target: { case: 'serviceId', value: 'service' } } });
  expect(rig.models.view(req).local?.revision).toBe(2n);
  if (review) {
    await page.getByRole('button', { name: 'Review latest choices', ...exact }).first().click();
    await page.getByRole('dialog').getByRole('button', { name: 'Keep draft with latest revisions', ...exact }).click();
  }
  await expect(page.getByRole('button', { name: 'Save model choices', ...exact })).toBeEnabled();
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  expect(rig.keys).toHaveLength(2);
  expect(rig.keys[1]).toBe(rig.keys[0]);
  expect(rig.models.view(req).local?.revision).toBe(2n);
});

modelTest('an unapplied ladder edit guards scope navigation and survives a cancelled discard', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/p/console/settings/models');
  await page.getByRole('button', { name: 'Override group: Leads', ...exact }).click();
  const editor = page.getByRole('dialog');
  await editor.getByRole('button', { name: 'Move down: Leads, rung 1', ...exact }).click();
  const first = editor.getByLabel('Model for Leads, rung 1', exact);
  const reordered = await first.inputValue();
  page.once('dialog', (dialog) => dialog.dismiss());
  await page.evaluate(() => { location.hash = '/r/lgtm/settings/models'; });
  await expect(page).toHaveURL(/#\/p\/console\/settings\/models$/);
  await expect(first).toHaveValue(reordered);
  page.once('dialog', (dialog) => dialog.accept());
  await page.evaluate(() => { location.hash = '/r/lgtm/settings/models'; });
  await expect(page.getByText('Repository: Studio repository', exact)).toBeVisible();
  await expect(editor).toHaveCount(0);
  expect(rig.keys).toHaveLength(0);
});

modelTest('Test writers disables a choice missing Writes tests and explains its tags', async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('heading', { name: 'Test writers', ...exact }).click();
  await page.getByRole('button', { name: 'Edit group: Test writers', ...exact }).click();
  const editor = page.getByRole('dialog');
  const option = editor.getByLabel('Add a model to Test writers', exact).locator('option').filter({ hasText: 'claude-haiku' }).first();
  await expect(option).toBeDisabled();
  await expect(option).toContainText('Missing: Writes tests');
  await editor.getByText('Choice capabilities and availability', exact).click();
  await expect(editor.locator('details').filter({ has: page.getByText('Choice capabilities and availability', exact) }).getByRole('listitem').filter({ hasText: 'claude-haiku' }).first()).toContainText('Tags:');
  await expect(editor.locator('details').filter({ has: page.getByText('Choice capabilities and availability', exact) }).getByRole('listitem').filter({ hasText: 'claude-haiku' }).first()).toContainText('Missing: Writes tests');
});

modelTest('the phone ladder editor fills the viewport as a sheet', async ({ page, rig }, info) => {
  test.skip(info.project.name !== 'phone', 'The sheet is the phone layout.');
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('button', { name: 'Edit group: Leads', ...exact }).click();
  const editor = page.getByRole('dialog');
  await expect(editor).toBeVisible();
  await expect.poll(() => editor.evaluate((el) => {
    const box = el.getBoundingClientRect();
    return { width: Math.round(box.width), height: Math.round(box.height), x: Math.round(box.x), y: Math.round(box.y), radius: getComputedStyle(el).borderRadius };
  })).toEqual({ width: 390, height: 844, x: 0, y: 0, radius: '0px' });
  await expect(editor.getByRole('button', { name: 'Apply to draft', ...exact })).toBeInViewport();
});

for (const omitLocal of [false, true]) modelTest(`a bounded save receipt restores the full watch projection${omitLocal ? ' without a local record' : ''}`, async ({ page, rig }) => {
  await page.goto(rig.origin + '/#/settings?section=models');
  await page.getByRole('button', { name: 'Edit group: Leads', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Move down: Leads, rung 1', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Apply to draft', ...exact }).click();
  await page.route('**/lgtm.v1.SettingsService/SetModelDefaults', async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    for (const field of ['guide', 'previews', 'suggestedUpdates', 'inherited', ...(omitLocal ? ['local'] : [])]) delete body.view[field];
    await route.fulfill({ response, json: body });
  }, { times: 1 });
  await page.getByRole('button', { name: 'Save model choices', ...exact }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Model choices saved.' })).toBeVisible();
  const leads = page.getByRole('group', { name: 'Leads', ...exact });
  await expect(leads).toContainText('Studio would use Codex');
  await page.getByRole('button', { name: 'Edit group: Leads', ...exact }).click();
  const editor = page.getByRole('dialog');
  await expect(editor.getByLabel('Model for Leads, rung 1', exact)).toHaveValue(/Codex/);
  await expect(editor.getByLabel('Add a model to Leads', exact).locator('option:not([disabled])')).not.toHaveCount(0);
  await editor.getByRole('button', { name: 'Cancel', ...exact }).click();
});
