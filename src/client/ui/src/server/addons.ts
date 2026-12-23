// Session-scoped reads for first run, Add-ons and Home. Reading starts one watch per service.
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { AddonService, HomeService, type AddonCatalog, type CommandCenters } from '@lgtm/api/addons';
import { t } from '../texts';
import { offers, type Api } from './api';
import { community, downloadList, downloadPackage, isCommunity } from './community';
import { captureSession, expireSession, followWatch, reason, type SessionScope, type WatchFeed } from './sync';

export type {
  Addon, AddonCatalog, CommandCenter, CommandCenters, Installation, Manifest, Staged, View, WidgetEntry,
} from '@lgtm/api/addons';

export const addonsOffered = () => offers(AddonService.typeName);
export const commandCentersOffered = () => offers(HomeService.typeName);
export const addonFailure = (error: unknown) => error instanceof ConnectError || !(error instanceof Error) ? reason(error) : error.message;

interface Held {
  addonFeed?: WatchFeed;
  homeFeed?: WatchFeed;
  catalog?: AddonCatalog;
  /** The list that this device shows, and what it was made from. */
  shown?: { from: AddonCatalog; catalog: AddonCatalog };
  checked?: boolean;
  home?: CommandCenters;
}
const held = new WeakMap<SessionScope, Held>();

function sessionState(scope: SessionScope): Held {
  const existing = held.get(scope);
  if (existing) return existing;
  const next: Held = {};
  held.set(scope, next);
  return next;
}

function saved<T>(items: T[], record: T, match: (item: T) => boolean): T[] {
  return items.some(match) ? items.map((item) => match(item) ? record : item) : [...items, record];
}

const DAY = 24 * 60 * 60 * 1000;

/** The catalog as this device uses it: a community add-on that is on elsewhere can be off here. */
function onThisDevice(state: Held): AddonCatalog | undefined {
  const { catalog } = state;
  if (!catalog) return undefined;
  const { on, offered } = community();
  if (offered && !state.checked) {
    state.checked = true;
    const readAt = catalog.index?.readAt;
    if (!readAt || Date.now() - timestampMs(readAt) > DAY) void checkForAddonUpdates().catch(() => {});
  }
  if (on) return catalog;
  if (state.shown?.from !== catalog) {
    state.shown = { from: catalog, catalog: { ...catalog, addons: catalog.addons.map((addon) =>
      isCommunity(addon.id) && addon.installed?.effective === 'on'
        ? { ...addon, installed: { ...addon.installed, effective: 'device_off' } } : addon) } };
  }
  return state.shown.catalog;
}

/** Use in a component subscribed to the website store. Undefined until the first snapshot arrives. */
export function watchAddons(): AddonCatalog | undefined {
  const scope = captureSession();
  if (!scope || !addonsOffered()) return undefined;
  const state = sessionState(scope);
  if (!state.addonFeed) {
    const feed: WatchFeed = { controller: new AbortController() };
    state.addonFeed = feed;
    void followWatch(scope, feed, (signal) => scope.clients.addons.watchAddons({}, { signal }), (_s, { change }) => {
      const catalog = state.catalog;
      if (change.case === 'all') state.catalog = change.value;
      else if (catalog && change.case === 'saved') {
        state.catalog = { ...catalog, addons: saved(catalog.addons, change.value, (addon) => addon.id === change.value.id) };
      } else if (catalog && change.case === 'removedId') {
        state.catalog = { ...catalog, addons: catalog.addons.filter((addon) => addon.id !== change.value),
          recommended: catalog.recommended.filter((id) => id !== change.value) };
      }
    });
  }
  return onThisDevice(state);
}

/** The registry includes all sample entries. Filter by available before offering a widget to the person. */
export function watchCommandCenters(): CommandCenters | undefined {
  const scope = captureSession();
  if (!scope || !commandCentersOffered()) return undefined;
  const state = sessionState(scope);
  if (!state.homeFeed) {
    const feed: WatchFeed = { controller: new AbortController() };
    state.homeFeed = feed;
    void followWatch(scope, feed, (signal) => scope.clients.home.watchCommandCenters({}, { signal }), (_s, { change }) => {
      const home = state.home;
      if (change.case === 'all') state.home = change.value;
      else if (home && change.case === 'saved') {
        const centers = saved(home.centers, change.value, (center) => center.key === change.value.key);
        centers.sort((a, b) => Number(a.origin === 'person') - Number(b.origin === 'person'));
        state.home = { ...home, centers };
      } else if (home && change.case === 'removedId') {
        state.home = { ...home, centers: home.centers.filter((center) => center.key !== change.value) };
      }
    });
  }
  const { home } = state;
  if (!home || community().on) return home;
  return { ...home,
    widgets: home.widgets.map((entry) => entry.addonId && isCommunity(entry.addonId) ? { ...entry, available: false } : entry),
    centers: home.centers.map((center) => center.origin === 'addon' && isCommunity(center.key.split('/')[0]!) ? { ...center, shown: false } : center) };
}

async function call<T>(run: (clients: Api, options: CallOptions) => Promise<T>): Promise<T> {
  const scope = captureSession();
  if (!scope) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Unauthenticated);
  try {
    return await run(scope.clients, { signal: scope.signal, timeoutMs: 15_000 });
  } catch (error) {
    expireSession(scope, error);
    throw error;
  }
}

type AddonInput<K extends keyof Api['addons']> = Parameters<Api['addons'][K]>[0];
type HomeInput<K extends keyof Api['home']> = Parameters<Api['home'][K]>[0];

type Packages = Awaited<ReturnType<typeof downloadPackage>>[];
/** The server names the packages it needs, and this desktop downloads and checks them before it asks again. */
async function withPackages<T extends { needed: { gitLink: string; commit: string; sha256: string }[] }>(run: (packages: Packages) => Promise<T>) {
  const reply = await run([]);
  if (!reply.needed?.length) return reply;
  return run(await Promise.all(reply.needed.map(({ gitLink, commit, sha256 }) => downloadPackage({ gitLink, commit, sha256 }))));
}
type Activation = { id: string; approve?: string };
export const addAddon = (input: Activation) => withPackages((packages) => call((api, options) => api.addons.addAddon({ ...input, packages }, options)));
export async function addAddonFromSource(input: { gitLink: string } | { machineId: string; folder: string }) {
  const source = 'gitLink' in input ? { package: await downloadPackage(input) } : input;
  return call((api, options) => api.addons.addAddonFromSource(source, options));
}
export const createFromTemplate = (input: AddonInput<'createFromTemplate'>) => call((api, options) => api.addons.createFromTemplate(input, options));
export const setAddonOn = (input: Activation & { on: boolean }) => withPackages((packages) => call((api, options) => api.addons.setAddonOn({ ...input, packages }, options)));
export const saveAddonKey = (input: AddonInput<'saveAddonKey'>) => call((api, options) => api.addons.saveAddonKey(input, options));
export const removeAddonKey = (input: AddonInput<'removeAddonKey'>) => call((api, options) => api.addons.removeAddonKey(input, options));
export const removeAddon = (input: AddonInput<'removeAddon'>) => call((api, options) => api.addons.removeAddon(input, options));
/** Reads the public list and every installed Git add-on on this desktop, and tells the server what it found. */
export async function checkForAddonUpdates() {
  const scope = captureSession();
  const installed = scope && held.get(scope)?.catalog?.addons.filter((addon) => addon.installed?.origin === 'git') || [];
  const [list, ...found] = await Promise.allSettled([downloadList(), ...installed.map((addon) => downloadPackage({ gitLink: addon.installed!.sourceLabel }))]);
  const read = list.status === 'fulfilled' ? list.value : undefined;
  await call((api, options) => api.addons.reportAddonCatalog({ state: read?.state ?? 'missing', list: new TextEncoder().encode(read?.list ?? ''),
    packages: found.flatMap((item) => item.status === 'fulfilled' ? [item.value] : []) }, options));
  for (const item of [list, ...found]) if (item.status === 'rejected') throw item.reason;
}
export const updateAddon = (input: Activation) => withPackages((packages) => call((api, options) => api.addons.updateAddon({ ...input, packages }, options)));
export const refreshFolderAddon = (input: AddonInput<'refreshFolderAddon'>) => call((api, options) => api.addons.refreshFolderAddon(input, options));
export const listMcpCallers = () => call((api, options) => api.addons.listMcpCallers({}, options));
export const createMcpCaller = (input: AddonInput<'createMcpCaller'>) => call((api, options) => api.addons.createMcpCaller(input, options));
export const revokeMcpCaller = (input: AddonInput<'revokeMcpCaller'>) => call((api, options) => api.addons.revokeMcpCaller(input, options));

export const createCommandCenter = (input: HomeInput<'createCommandCenter'>) => call((api, options) => api.home.createCommandCenter(input, options));
export const saveCommandCenter = (input: HomeInput<'saveCommandCenter'>) => call((api, options) => api.home.saveCommandCenter(input, options));
export const deleteCommandCenter = (input: HomeInput<'deleteCommandCenter'>) => call((api, options) => api.home.deleteCommandCenter(input, options));
