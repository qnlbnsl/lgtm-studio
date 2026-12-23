// Session-scoped reads for first run, Add-ons and Home. Reading starts one watch per service.
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import { AddonService, HomeService, type AddonCatalog, type CommandCenters } from '@lgtm/api/addons';
import { t } from '../texts';
import { offers, type Api } from './api';
import { captureSession, expireSession, followWatch, reason, type SessionScope, type WatchFeed } from './sync';

export type {
  Addon, AddonCatalog, CommandCenter, CommandCenters, Installation, Manifest, Staged, View, WidgetEntry,
} from '@lgtm/api/addons';

export const addonsOffered = () => offers(AddonService.typeName);
export const commandCentersOffered = () => offers(HomeService.typeName);
export const addonFailure = (error: unknown) => reason(error);

interface Held {
  addonFeed?: WatchFeed;
  homeFeed?: WatchFeed;
  catalog?: AddonCatalog;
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
  return state.catalog;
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
  return state.home;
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

export const addAddon = (input: AddonInput<'addAddon'>) => call((api, options) => api.addons.addAddon(input, options));
export const addAddonFromSource = (input: AddonInput<'addAddonFromSource'>) => call((api, options) => api.addons.addAddonFromSource(input, options));
export const createFromTemplate = (input: AddonInput<'createFromTemplate'>) => call((api, options) => api.addons.createFromTemplate(input, options));
export const setAddonOn = (input: AddonInput<'setAddonOn'>) => call((api, options) => api.addons.setAddonOn(input, options));
export const saveAddonKey = (input: AddonInput<'saveAddonKey'>) => call((api, options) => api.addons.saveAddonKey(input, options));
export const removeAddonKey = (input: AddonInput<'removeAddonKey'>) => call((api, options) => api.addons.removeAddonKey(input, options));
export const removeAddon = (input: AddonInput<'removeAddon'>) => call((api, options) => api.addons.removeAddon(input, options));
export const checkForAddonUpdates = () => call((api, options) => api.addons.checkForAddonUpdates({}, options));
export const updateAddon = (input: AddonInput<'updateAddon'>) => call((api, options) => api.addons.updateAddon(input, options));
export const refreshFolderAddon = (input: AddonInput<'refreshFolderAddon'>) => call((api, options) => api.addons.refreshFolderAddon(input, options));
export const listMcpCallers = () => call((api, options) => api.addons.listMcpCallers({}, options));
export const createMcpCaller = (input: AddonInput<'createMcpCaller'>) => call((api, options) => api.addons.createMcpCaller(input, options));
export const revokeMcpCaller = (input: AddonInput<'revokeMcpCaller'>) => call((api, options) => api.addons.revokeMcpCaller(input, options));

export const createCommandCenter = (input: HomeInput<'createCommandCenter'>) => call((api, options) => api.home.createCommandCenter(input, options));
export const saveCommandCenter = (input: HomeInput<'saveCommandCenter'>) => call((api, options) => api.home.saveCommandCenter(input, options));
export const deleteCommandCenter = (input: HomeInput<'deleteCommandCenter'>) => call((api, options) => api.home.deleteCommandCenter(input, options));
