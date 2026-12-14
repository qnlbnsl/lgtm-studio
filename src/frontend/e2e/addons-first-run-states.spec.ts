// The add-on step of the guided first run on a server (docs/specs/2026-12-14-addons-home-and-fonts-ui.md, "The first-run
// step"), where the catalog comes over the network and the states of the step can be driven one at a time.
//
// - A server that does not offer add-ons says so, and Continue still works.
// - A catalog that has not arrived shows a spinner, and a slow one says that it is slow.
// - A catalog without any add-on says so under both lists.
// - A thousand add-ons with very long names stay fast, six cards at a time, and nothing scrolls sideways at 400 pixels.
// - A call that the server refuses tells the person, and a key that the server refuses stays in its field with the reason.
import type { MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { AddonService, type AddonSchema } from '@lgtm/api/addons';
import { AgentService } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';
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

const machine = { id: 'machine', name: 'Build machine', state: ClientState.ONLINE, workspace: '~/studio-test' };

function addon(id: string, name: string, extra: Partial<Init> = {}): Init {
  return { id, listed: true, manifest: { id, name, kind: 'widget', line: 'Shows ' + name + '.', by: 'LGTM Studio' }, ...extra };
}

interface Served {
  /** What the catalog stream answers: the add-ons, or nothing at all while the stream stays open. */
  catalog?: { addons: Init[]; recommended?: string[] };
  offered?: boolean;
  routes?: (router: Parameters<Parameters<typeof serveAgentServer>[0]['routes']>[0]) => void;
}

/** Serves a server with one machine, and walks the sample first run to the add-on step. */
async function stepOn(page: Page, web: string, served: Served) {
  const server = await serveAgentServer({ pageOrigin: web, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: 1, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, SettingsService.typeName, ...(served.offered === false ? [] : [AddonService.typeName])] }));
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [machine] } } };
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
      if (served.catalog) yield { change: { case: 'all', value: { index: { state: 'current' }, recommended: served.catalog.recommended ?? [], addons: served.catalog.addons } } };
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
    await expect(page.getByText('Showing 1 of 1', exact)).toBeVisible();
    await page.getByRole('searchbox', { name: 'Search add-ons', ...exact }).fill('number-that-nobody-has');
    await expect(page.getByText('No add-on matches.')).toBeVisible();
    expect(Date.now() - started).toBeLessThan(5000);
    await page.getByRole('button', { name: 'Clear', ...exact }).click();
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
