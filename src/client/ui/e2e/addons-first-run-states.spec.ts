// The add-on step of the guided first run on a server (docs/specs/2026-12-14-addons-home-and-fonts-ui.md, "The first-run
// step"), where the catalog comes over the network and the states of the step can be driven one at a time.
//
// - A server that does not offer add-ons says so, and Continue still works.
// - A catalog that has not arrived shows a spinner, and a slow one says that it is slow.
// - A catalog without any add-on says so under both lists.
// - A thousand add-ons with very long names stay fast, six cards at a time, and nothing scrolls sideways at 400 pixels.
// - A call that the server refuses tells the person, and a key that the server refuses stays in its field with the reason.
// - A key that is saved turns the add-on on, and what was typed stays while the save is slow or refused.
// - One approval waits at a time, and a refused or revised plan reopens the dialog with the current plan.
// - Recommended follows the index, falls back to All, and a list that cannot be read says so.
// - An add-on that waits for several add-ons turns them on with one plan, and says so when a record is absent.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { AddonService, type AddonSchema } from '@lgtm/api/addons';
import { AgentService } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';
import { desktopAddons } from './support/studio/server';
import { startSetup } from './support/welcome';

const exact = { exact: true };
type Init = MessageInitShape<typeof AddonSchema>;

const guided = test.extend<{ web: string }>({
  web: async ({ website }, use) => {
    const served = await serveWebsite(website);
    try { await use(served.origin); } finally { await served.stop(); }
  },
});
guided.use({ ignoreHTTPSErrors: true });

const machine = { id: 'machine', name: 'Build machine', state: RunnerState.ONLINE, workspace: '~/studio-test' };

function addon(id: string, name: string, extra: Partial<Init> = {}): Init {
  return { id, listed: true, manifest: { id, name, kind: 'widget', line: 'Shows ' + name + '.', by: 'LGTM Studio' }, ...extra };
}

interface Served {
  /** What the catalog stream answers: the add-ons, or nothing at all while the stream stays open. */
  catalog?: { addons: Init[]; recommended?: string[]; index?: 'current' | 'stale' | 'missing' | 'off' };
  offered?: boolean;
  routes?: (router: Parameters<Parameters<typeof serveAgentServer>[0]['routes']>[0]) => void;
}

/** Serves a server with one machine, and walks the sample first run to the add-on step. */
async function stepOn(page: Page, web: string, served: Served) {
  await desktopAddons(page);
  const server = await serveAgentServer({ pageOrigin: web, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, SettingsService.typeName, ...(served.offered === false ? [] : [AddonService.typeName])] }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [machine] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: [] } } };
      await untilAborted(signal);
    });
    router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: false } }] } } };
      await untilAborted(signal);
    });
    router.rpc(AddonService.method.watchAddons, async function* (_, { signal }) {
      if (served.catalog) yield { change: { case: 'all', value: { index: { state: served.catalog.index ?? 'current' }, recommended: served.catalog.recommended ?? [], addons: served.catalog.addons } } };
      await untilAborted(signal);
    });
    served.routes?.(router);
  } });
  await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
  await page.goto(web + '/#/setup');
  await startSetup(page);
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Models for your work', ...exact })).toBeVisible();
  await expect(page.getByRole('alert').or(page.getByRole('table', { name: 'What runs for each kind of work', ...exact })).first()).toBeVisible();
  await page.getByRole('button', { name: /^(Keep defaults and continue|Continue without changing models)$/ }).first().click();
  await expect(page.getByRole('heading', { name: 'Add repositories', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await expect(page.getByRole('heading', { name: 'Choose your add-ons', ...exact })).toBeVisible();
  return server;
}

const noSideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth);

guided('a server that does not offer add-ons says so, and Continue still works', async ({ page, web }) => {
  const server = await stepOn(page, web, { offered: false });
  try {
    await expect(page.getByRole('status').filter({ hasText: 'This server does not offer add-ons.' })).toBeVisible();
    await page.getByRole('button', { name: 'Continue', ...exact }).click();
    await expect(page.getByRole('button', { name: 'Open Home', ...exact })).toBeVisible();
  } finally { await server.stop(); }
});

guided('a catalog that has not arrived shows a spinner, then says that it is slow, and Continue still works', async ({ page, web }) => {
  await page.clock.install();
  const server = await stepOn(page, web, {});
  try {
    await expect(page.getByRole('status').filter({ hasText: 'Reading the add-ons' })).toBeVisible();
    await page.clock.fastForward(13_000);
    await expect(page.getByRole('status').filter({ hasText: /taking longer than usual/i })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Continue', ...exact })).toBeEnabled();
    await page.getByRole('button', { name: 'Continue', ...exact }).click();
    await expect(page.getByRole('button', { name: 'Open Home', ...exact })).toBeVisible();
  } finally { await server.stop(); }
});

guided('a catalog without any add-on says so under both lists', async ({ page, web }) => {
  const server = await stepOn(page, web, { catalog: { addons: [] } });
  try {
    await expect(page.getByRole('listitem').filter({ hasText: 'No add-on is on this server yet.' })).toBeVisible();
    await expect(page.getByRole('status').filter({ hasText: 'There is nothing more to add.' })).toBeVisible();
    await expect(page.getByRole('list', { name: 'Add more add-ons', ...exact })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Add-on from a folder or Git link', ...exact })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Continue', ...exact })).toBeEnabled();
  } finally { await server.stop(); }
});

guided('a thousand add-ons with very long names stay fast, six at a time, with no sideways scroll', async ({ page, web }) => {
  const long = 'Add-on with a name that goes on and on and on and on and on and on and on and on and on ';
  const installed = Array.from({ length: 40 }, (_, i) => addon('in' + i, `${long}installed ${i}`, {
    installed: { desired: 'off', effective: 'off', madeByMe: false, missingNeeds: [] },
  }));
  const offered = Array.from({ length: 1000 }, (_, i) => addon('of' + i, `${long}${i}`, {
    manifest: { id: 'of' + i, name: `${long}${i}`, kind: ['control', 'voice', 'widget', 'dashboard'][i % 4]!, line: long.repeat(3), by: 'an-author-with-a-very-long-name-' + i },
  }));
  const server = await stepOn(page, web, { catalog: { addons: [...installed, ...offered], recommended: offered.slice(0, 30).map((a) => a.id!) } });
  try {
    const cards = page.getByRole('list', { name: 'Add more add-ons', ...exact }).getByRole('listitem');
    await expect(cards).toHaveCount(6);
    await expect(page.getByText('Showing 6 of 30', exact)).toBeVisible();
    await expect(page.getByRole('button', { name: /^All 1000$/ })).toBeVisible();
    expect(await noSideways(page)).toBe(true);
    const started = Date.now();
    await page.getByRole('button', { name: /^All 1000$/ }).click();
    await expect(page.getByText('Showing 6 of 1000', exact)).toBeVisible();
    await page.getByRole('searchbox', { name: 'Search add-ons', ...exact }).fill('long-name-999');
    await expect(cards).toHaveCount(1);
    await expect(page.getByText(/^Showing /)).toHaveCount(0);
    await page.getByRole('searchbox', { name: 'Search add-ons', ...exact }).fill('number-that-nobody-has');
    await expect(page.getByText('No add-on matches.')).toBeVisible();
    expect(Date.now() - started).toBeLessThan(5000);
    await page.getByRole('button', { name: 'Clear', ...exact }).click();
    await expect(page.getByRole('searchbox', { name: 'Search add-ons', ...exact })).toBeFocused();
    await page.getByRole('button', { name: 'Show more', ...exact }).click();
    await expect(cards).toHaveCount(12);
    expect(await noSideways(page)).toBe(true);
    // The rows of the server stay in one column of the page, and the names end in an ellipsis instead of pushing out the foot.
    const foot = await page.getByRole('button', { name: 'Continue', ...exact }).boundingBox();
    const view = page.viewportSize()!;
    expect(foot!.x + foot!.width).toBeLessThanOrEqual(view.width);
  } finally { await server.stop(); }
});

guided('a call that the server refuses tells the person, and a refused key keeps its field and the reason', async ({ page, web }) => {
  const voice = addon('voice', 'Voice add-on', {
    shipped: true, manifest: { id: 'voice', name: 'Voice add-on', kind: 'voice', line: 'Talk.', by: 'LGTM Studio', key: { label: 'Voice key', vendor: 'Vendor', get: '', pattern: '' } },
    installed: { desired: 'on', effective: 'needs_key', madeByMe: false, missingNeeds: [] },
  });
  const widget = addon('widget', 'Widget add-on', { shipped: true, installed: { desired: 'off', effective: 'off', madeByMe: false, missingNeeds: [] } });
  const server = await stepOn(page, web, { catalog: { addons: [voice, widget] }, routes(router) {
    router.rpc(AddonService.method.setAddonOn, () => { throw new ConnectError('The add-on folder cannot be read.', Code.FailedPrecondition); });
    router.rpc(AddonService.method.saveAddonKey, () => { throw new ConnectError('That key was refused by the vendor.', Code.InvalidArgument); });
  } });
  try {
    await page.getByRole('button', { name: 'Turn on Widget add-on', ...exact }).click();
    await expect(page.getByText('The add-on folder cannot be read.')).toBeVisible();
    const row = page.getByRole('list', { name: 'Add-ons on this server', ...exact }).getByRole('listitem').filter({ hasText: 'Voice add-on' });
    await expect(row).toContainText('Needs a key');
    const key = row.getByLabel('Voice key', exact);
    await key.fill('not-a-key');
    await row.getByRole('button', { name: 'Save key', ...exact }).click();
    await expect(row.getByRole('alert')).toContainText('That key was refused by the vendor.');
    await expect(key).toHaveValue('not-a-key');
    await expect(row.getByRole('button', { name: 'Save key', ...exact })).toBeEnabled();
    expect(await noSideways(page)).toBe(true);
  } finally { await server.stop(); }
});

const staged = (digest: string, ...names: string[]) => ({ digest, activations: names.map((name) => ({ id: name.toLowerCase().replace(/ add-on$/, '').replace(/\W+/g, '-'), name })) });
const dialog = (page: Page, name: string) => page.getByRole('dialog', { name, ...exact });
const voiceRow = (page: Page) => page.getByRole('list', { name: 'Add-ons on this server', ...exact }).getByRole('listitem').filter({ hasText: 'Voice add-on' });
const waitsForKey = () => addon('voice', 'Voice add-on', {
  shipped: true, manifest: { id: 'voice', name: 'Voice add-on', kind: 'voice', line: 'Talk.', by: 'LGTM Studio', key: { label: 'Voice key', vendor: 'Vendor', get: 'https://vendor.example/keys', pattern: '' } },
  installed: { desired: 'off', effective: 'needs_key', madeByMe: false, missingNeeds: [] },
});
const off = (id: string, name: string) => addon(id, name, { shipped: true, installed: { desired: 'off', effective: 'off', madeByMe: false, missingNeeds: [] } });

guided('Save key turns the add-on on when its desired state is off, and the plan it returns is approved', async ({ page, web }) => {
  const calls: string[] = [];
  const server = await stepOn(page, web, { catalog: { addons: [waitsForKey()] }, routes(router) {
    router.rpc(AddonService.method.saveAddonKey, (req) => { calls.push('key:' + req.id + ':' + req.value); return {}; });
    router.rpc(AddonService.method.setAddonOn, (req) => { calls.push(`on:${req.id}:${req.on}:${req.approve ?? ''}`); return req.approve ? {} : { staged: staged('k1', 'Voice add-on') }; });
  } });
  try {
    await expect(voiceRow(page).getByRole('link', { name: 'Get a key', ...exact })).toHaveAttribute('href', 'https://vendor.example/keys');
    await voiceRow(page).getByLabel('Voice key', exact).fill('sk-test');
    await voiceRow(page).getByRole('button', { name: 'Save key', ...exact }).click();
    await expect(dialog(page, 'Turn on Voice add-on')).toBeVisible();
    expect(calls).toEqual(['key:voice:sk-test', 'on:voice:true:']);
    await dialog(page, 'Turn on Voice add-on').getByRole('button', { name: 'Turn on', ...exact }).click();
    await expect(dialog(page, 'Turn on Voice add-on')).toHaveCount(0);
    expect(calls).toEqual(['key:voice:sk-test', 'on:voice:true:', 'on:voice:true:k1']);
    await expect(page.getByText('Voice add-on is on.')).toBeAttached();
  } finally { await server.stop(); }
});

guided('what was typed stays while a key is saved slowly, and when the save is refused', async ({ page, web }) => {
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => { release = resolve; });
  let refuse = false;
  const server = await stepOn(page, web, { catalog: { addons: [waitsForKey()] }, routes(router) {
    router.rpc(AddonService.method.saveAddonKey, async () => {
      await held;
      if (refuse) throw new ConnectError('That key was refused by the vendor.', Code.InvalidArgument);
      return {};
    });
    router.rpc(AddonService.method.setAddonOn, () => ({}));
  } });
  try {
    const key = voiceRow(page).getByLabel('Voice key', exact);
    await key.fill('first');
    await voiceRow(page).getByRole('button', { name: 'Save key', ...exact }).click();
    await key.fill('first-and-more');
    refuse = true;
    release();
    await expect(voiceRow(page).getByRole('alert')).toContainText('That key was refused by the vendor.');
    await expect(key).toHaveValue('first-and-more');
    await expect(key).toBeFocused();
  } finally { await server.stop(); }
});

guided('a refused digest reopens the dialog with the new plan, and so does a revised plan', async ({ page, web }) => {
  const calls: string[] = [];
  let round = 0;
  const server = await stepOn(page, web, { catalog: { addons: [off('widget', 'Widget add-on')] }, routes(router) {
    router.rpc(AddonService.method.setAddonOn, (req) => {
      calls.push(`${req.on}:${req.approve ?? ''}`);
      if (!req.approve) return { staged: staged(round === 0 ? 'd1' : 'd3', 'Widget add-on', 'Mcp helper') };
      if (req.approve === 'd1') { round = 1; throw new ConnectError('The add-on approval has changed. Review it again.', Code.FailedPrecondition); }
      if (req.approve === 'd3') return { staged: staged('d4', 'Widget add-on', 'Mcp helper', 'Third add-on') };
      return {};
    });
  } });
  try {
    await page.getByRole('button', { name: 'Turn on Widget add-on', ...exact }).click();
    await dialog(page, 'Turn on Widget add-on').getByRole('button', { name: 'Turn on', ...exact }).click();
    // The digest was refused: the dialog stays, with the plan that is current now.
    await expect(dialog(page, 'Turn on Widget add-on').getByRole('status')).toContainText('The plan changed');
    await expect(dialog(page, 'Turn on Widget add-on')).toContainText('Mcp helper');
    await expect(dialog(page, 'Turn on Widget add-on')).not.toContainText('Third add-on');
    await dialog(page, 'Turn on Widget add-on').getByRole('button', { name: 'Turn on', ...exact }).click();
    // The server answered with a revised plan: the dialog shows that one.
    await expect(dialog(page, 'Turn on Widget add-on')).toContainText('Third add-on');
    await dialog(page, 'Turn on Widget add-on').getByRole('button', { name: 'Turn on', ...exact }).click();
    await expect(dialog(page, 'Turn on Widget add-on')).toHaveCount(0);
    expect(calls).toEqual(['true:', 'true:d1', 'true:', 'true:d3', 'true:d4']);
  } finally { await server.stop(); }
});

guided('only one approval waits at a time: a second add-on is not started while the first is prepared or read', async ({ page, web }) => {
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => { release = resolve; });
  const calls: string[] = [];
  const server = await stepOn(page, web, { catalog: { addons: [off('widget', 'Widget add-on'), off('gauge', 'Gauge add-on')] }, routes(router) {
    router.rpc(AddonService.method.setAddonOn, async (req) => {
      calls.push(req.id);
      if (req.id === 'widget') await gate;
      return req.approve ? {} : { staged: staged('w1', req.id === 'widget' ? 'Widget add-on' : 'Gauge add-on') };
    });
  } });
  try {
    await page.getByRole('button', { name: 'Turn on Widget add-on', ...exact }).click();
    await expect(page.getByRole('button', { name: 'Turn on Gauge add-on', ...exact })).toBeDisabled();
    release();
    await expect(dialog(page, 'Turn on Widget add-on')).toBeVisible();
    await expect(dialog(page, 'Turn on Gauge add-on')).toHaveCount(0);
    expect(calls).toEqual(['widget']);
  } finally { await server.stop(); }
});

guided('Recommended follows the order of the index', async ({ page, web }) => {
  const offered = ['alpha', 'bravo', 'charlie', 'delta'].map((id) => addon(id, id[0]!.toUpperCase() + id.slice(1) + ' add-on'));
  const server = await stepOn(page, web, { catalog: { addons: offered, recommended: ['charlie', 'alpha'] } });
  try {
    const cards = page.getByRole('list', { name: 'Add more add-ons', ...exact }).getByRole('listitem');
    await expect(cards).toHaveCount(2);
    await expect(cards.nth(0)).toContainText('Charlie add-on');
    await expect(cards.nth(1)).toContainText('Alpha add-on');
    await expect(page.getByRole('button', { name: /^Recommended 2$/ })).toHaveAttribute('aria-pressed', 'true');
  } finally { await server.stop(); }
});

guided('with no eligible recommendation the grid falls back to the first six of All', async ({ page, web }) => {
  const offered = Array.from({ length: 9 }, (_, i) => addon('n' + i, 'Number ' + i + ' add-on'));
  const server = await stepOn(page, web, { catalog: { addons: offered, recommended: ['not-in-the-catalog'] } });
  try {
    const cards = page.getByRole('list', { name: 'Add more add-ons', ...exact }).getByRole('listitem');
    await expect(cards).toHaveCount(6);
    await expect(page.getByRole('button', { name: /^Recommended 6$/ })).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('button', { name: /^All 9$/ })).toBeVisible();
  } finally { await server.stop(); }
});

for (const [state, message] of [['stale', 'The add-on list is out of date.'], ['missing', 'The add-on list could not be read.'], ['off', 'The add-on list is switched off on this server.']] as const) {
  guided(`a ${state} index says so in place of an empty catalog`, async ({ page, web }) => {
    let checked = 0;
    const server = await stepOn(page, web, { catalog: { addons: [], index: state }, routes(router) {
      router.rpc(AddonService.method.reportAddonCatalog, () => { checked++; return {}; });
    } });
    try {
      await expect(page.getByRole('status').filter({ hasText: message })).toBeVisible();
      await expect(page.getByText('There is nothing more to add.')).toHaveCount(0);
      const again = page.getByRole('button', { name: 'Try again', ...exact });
      if (state === 'off') { await expect(again).toHaveCount(0); return; }
      // The desktop reads a list that nobody has read yet by itself.
      const before = checked;
      await again.click();
      await expect.poll(() => checked).toBeGreaterThan(before);
      await expect(page.getByRole('button', { name: 'Continue', ...exact })).toBeEnabled();
    } finally { await server.stop(); }
  });
}

guided('an add-on that waits for several add-ons turns them all on with one plan', async ({ page, web }) => {
  const calls: string[] = [];
  const bot = addon('bot', 'Bot add-on', { shipped: true, installed: {
    desired: 'on', effective: 'needs', madeByMe: false, missingNeeds: [{ id: 'mcp', name: 'Studio MCP' }, { id: 'tts', name: 'Speech' }],
  } });
  const server = await stepOn(page, web, { catalog: { addons: [bot, addon('mcp', 'Studio MCP'), addon('tts', 'Speech')] }, routes(router) {
    router.rpc(AddonService.method.setAddonOn, (req) => { calls.push(`${req.id}:${req.on}:${req.approve ?? ''}`); return req.approve ? {} : { staged: staged('n1', 'Studio MCP', 'Speech', 'Bot add-on') }; });
  } });
  try {
    const needs = page.getByText('Needs Studio MCP and Speech', exact);
    await expect(needs.locator('.addons-needs-mark')).toBeVisible();
    await expect(needs.locator('.addons-needs-mark')).toHaveAttribute('aria-hidden', 'true');
    const turnOn = page.getByRole('button', { name: 'Turn on Studio MCP, Speech', ...exact });
    await expect(turnOn).toHaveText('Turn on');
    await turnOn.click();
    await expect(dialog(page, 'Turn on Bot add-on')).toContainText('Speech');
    await dialog(page, 'Turn on Bot add-on').getByRole('button', { name: 'Turn on', ...exact }).click();
    await expect(dialog(page, 'Turn on Bot add-on')).toHaveCount(0);
    expect(calls).toEqual(['bot:true:', 'bot:true:n1']);
  } finally { await server.stop(); }
});

guided('an add-on that waits for an add-on that is not on the list says so, and offers no button', async ({ page, web }) => {
  const bot = addon('bot', 'Bot add-on', { shipped: true, installed: {
    desired: 'on', effective: 'needs', madeByMe: false, missingNeeds: [{ id: 'gone', name: 'Gone add-on' }],
  } });
  const server = await stepOn(page, web, { catalog: { addons: [bot] } });
  try {
    await expect(page.getByText('Not on the list of this server: Gone add-on.', exact)).toBeVisible();
    await expect(page.getByRole('button', { name: /^Turn on Gone add-on/ })).toHaveCount(0);
  } finally { await server.stop(); }
});

guided('the approval of a folder add-on takes focus, names the add-on, and Escape closes it and returns focus', async ({ page, web }) => {
  const server = await stepOn(page, web, { catalog: { addons: [] }, routes(router) {
    router.rpc(AddonService.method.addAddonFromSource, () => ({ id: 'mine', staged: staged('s1', 'Mine add-on') }));
  } });
  try {
    const open = page.getByRole('button', { name: 'Add-on from a folder or Git link', ...exact });
    await open.click();
    await page.getByLabel('Git link', exact).fill('https://example.test/mine.git');
    await page.getByRole('button', { name: 'Review add-on', ...exact }).click();
    const approval = dialog(page, 'Turn on Mine add-on');
    await expect(approval).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(1);
    await expect(approval.getByRole('button', { name: 'Turn on', ...exact })).toBeEnabled();
    await expect(approval.locator(':focus')).toHaveCount(1);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(open).toBeFocused();
  } finally { await server.stop(); }
});

guided('the approval shows new processes, what is sent and whether the key goes with it, as the Add-ons page does', async ({ page, web }) => {
  const speaker = off('speaker', 'Speaker add-on');
  speaker.manifest = { ...speaker.manifest!, id: 'speaker', name: 'Speaker add-on', kind: 'voice', network: [
    { host: 'api.vendor.example', sends: 'audio', to: 'Vendor' }, { host: 'logs.example', sends: 'error counts', to: 'Logs' },
  ], key: { label: 'Vendor key', vendor: 'Vendor', get: '', pattern: '', inject: { host: 'api.vendor.example' } } } as typeof speaker.manifest;
  const server = await stepOn(page, web, { catalog: { addons: [speaker] }, routes(router) {
    router.rpc(AddonService.method.setAddonOn, (req) => req.approve ? {} : { staged: {
      digest: 'p1', activations: [{ id: 'speaker', name: 'Speaker add-on' }], newPermissions: ['microphone', 'tasks.read'],
      newProcesses: [{ id: 'speaker', machineName: 'Studio PC' }],
      newNetwork: [{ host: 'api.vendor.example', sends: 'audio', to: 'Vendor' }, { host: 'logs.example', sends: 'error counts', to: 'Logs' }],
      keysNeeded: ['speaker'],
    } });
  } });
  try {
    await page.getByRole('button', { name: 'Turn on Speaker add-on', ...exact }).click();
    const approval = dialog(page, 'Turn on Speaker add-on');
    await expect(approval.getByText('Run its own program on Studio PC (Speaker add-on)', exact)).toBeVisible();
    await expect(approval.getByText('Send audio to Vendor (api.vendor.example) with your key', exact)).toBeVisible();
    await expect(approval.getByText('Send error counts to Logs (logs.example) without your key', exact)).toBeVisible();
    await expect(approval.getByText('Vendor key for Speaker add-on', exact)).toBeVisible();
    await expect(approval.getByText('Use the microphone during a voice call', exact)).toBeVisible();
  } finally { await server.stop(); }
});
