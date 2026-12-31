import { useEffect } from 'preact/hooks';
import { clone } from '@bufbuild/protobuf';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import {
  HarnessInstallState, HarnessSettingsSchema, HarnessSettingsService, InteractiveSupport,
  type HarnessSettings,
  type FollowHarnessInstallResponse, type FollowHarnessUpdateResponse,
} from '@lgtm/api/harness_settings';
import { update } from '../lib';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { expireSession, followWatch, waitForRetry, type SessionScope, type WatchFeed } from './sync';

export const harnessSettingsOffered = () => offers(HarnessSettingsService.typeName);

interface SettingsWatch {
  scope: SessionScope;
  feed: WatchFeed;
  settings?: HarnessSettings;
}

let settingsWatch: SettingsWatch | undefined;

/** The settings page and New project share the same settings watch for this session. */
export function useHarnessSettings(scope: SessionScope | null): HarnessSettings | undefined {
  const enabled = harnessSettingsOffered();
  useEffect(() => {
    if (!enabled || !scope || settingsWatch?.scope === scope) return;
    settingsWatch?.feed.controller.abort();
    const watched: SettingsWatch = { scope, feed: { controller: new AbortController() } };
    settingsWatch = watched;
    scope.signal.addEventListener('abort', () => {
      if (settingsWatch === watched) settingsWatch = undefined;
    }, { once: true });
    void followWatch(scope, watched.feed, (signal) => scope.clients.harnessSettings.watchHarnessSettings({}, { signal }), (_, { change }) => {
      if (change.case === 'all') watched.settings = change.value.settings[0];
      else if (change.case === 'saved') watched.settings = change.value;
      else if (change.case === 'removedId') watched.settings = undefined;
    });
  }, [enabled, scope]);
  return enabled && settingsWatch?.scope === scope ? settingsWatch?.settings : undefined;
}

const pendingKeys = new WeakMap<SessionScope, Map<string, string>>();

async function mutate<T>(scope: SessionScope, intent: unknown[], call: (options: CallOptions) => Promise<T>): Promise<T> {
  let keys = pendingKeys.get(scope);
  if (!keys) {
    keys = new Map();
    pendingKeys.set(scope, keys);
  }
  const id = JSON.stringify(intent);
  const key = keys.get(id) ?? requestKey();
  keys.set(id, key);
  try {
    const reply = await call(actionOptions(scope, key, scope.signal));
    keys.delete(id);
    return reply;
  } catch (error) {
    if (!agentActionUnresolved(error)) keys.delete(id);
    expireSession(scope, error);
    throw error;
  }
}

export async function setHarnessSettings(scope: SessionScope, settings: HarnessSettings) {
  const before = settingsWatch?.settings;
  const requested = clone(HarnessSettingsSchema, settings);
  for (const entry of requested.harnesses) entry.interactiveSupport = InteractiveSupport.UNSPECIFIED;
  const reply = await mutate(scope, ['settings', requested], (options) =>
    scope.clients.harnessSettings.setHarnessSettings({ settings: requested }, options));
  if (reply.settings && settingsWatch?.scope === scope && settingsWatch.settings === before) {
    const watched = settingsWatch;
    update(() => { watched.settings = reply.settings; });
  }
}

export const installHarness = (scope: SessionScope, runnerId: string, harness: string, configure: boolean, localModelUrl = '', localModelKey = '') =>
  mutate(scope, [configure ? 'configure' : 'install', runnerId, harness, localModelUrl], (options) => scope.clients.harnessSettings.installHarness({ runnerId, harness, update: configure, localModelUrl, localModelKey }, options));

export const updateHarness = (scope: SessionScope, harness: string) =>
  mutate(scope, ['update', harness], (options) => scope.clients.harnessSettings.updateHarness({ harness }, options));

export const retryHarnessUpdate = (scope: SessionScope, updateId: string, runnerId: string) =>
  mutate(scope, ['retry', updateId, runnerId], (options) => scope.clients.harnessSettings.retryHarnessUpdate({ updateId, runnerId }, options));

export function followHarnessInstall(scope: SessionScope, installId: string, signal: AbortSignal,
    show: (snapshot: FollowHarnessInstallResponse) => void) {
  return followSnapshots(scope, signal, (signal) => scope.clients.harnessSettings.followHarnessInstall({ installId }, { signal }),
    show, (snapshot) => snapshot.state !== HarnessInstallState.RUNNING);
}

export function followHarnessUpdate(scope: SessionScope, updateId: string, signal: AbortSignal,
    show: (snapshot: FollowHarnessUpdateResponse) => void) {
  return followSnapshots(scope, signal, (signal) => scope.clients.harnessSettings.followHarnessUpdate({ updateId }, { signal }), show);
}

/** Each opening reads a full snapshot. An update stays open for retries. */
async function followSnapshots<T>(scope: SessionScope, signal: AbortSignal, open: (signal: AbortSignal) => AsyncIterable<T>,
    show: (snapshot: T) => void, finished?: (snapshot: T) => boolean): Promise<void> {
  const both = AbortSignal.any([scope.signal, signal]);
  for (let delay = 500; !both.aborted; delay = Math.min(delay * 2, 8000)) {
    try {
      for await (const snapshot of open(both)) {
        if (both.aborted) return;
        show(snapshot);
        if (finished?.(snapshot)) return;
        delay = 500;
      }
    } catch (error) {
      if (both.aborted || expireSession(scope, error)) return;
      const code = ConnectError.from(error).code;
      if (code !== Code.Unavailable && code !== Code.Aborted && code !== Code.DeadlineExceeded) throw error;
    }
    await waitForRetry(both, delay);
  }
}

export async function readOwnSettings(scope: SessionScope, runnerId: string, harness: string, signal: AbortSignal) {
  try {
    return await scope.clients.harnessSettings.readOwnSettings({ runnerId, harness }, { signal: AbortSignal.any([scope.signal, signal]) });
  } catch (error) {
    if (!signal.aborted) expireSession(scope, error);
    throw error;
  }
}
