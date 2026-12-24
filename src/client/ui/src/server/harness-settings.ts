import { useEffect } from 'preact/hooks';
import { clone } from '@bufbuild/protobuf';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import {
  HarnessInstallState, HarnessSettingsSchema, HarnessSettingsService, InteractiveSupport,
  type HarnessSettings,
  type FollowHarnessInstallResponse,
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

export const installHarness = (scope: SessionScope, runnerId: string, harness: string, update = false, localModelUrl = '', localModelKey = '') =>
  mutate(scope, [update ? 'update' : 'install', runnerId, harness, localModelUrl], (options) => scope.clients.harnessSettings.installHarness({ runnerId, harness, update, localModelUrl, localModelKey }, options));

/** Each opening reads a full snapshot, so reconnecting continues without repeating output. */
export async function followHarnessInstall(scope: SessionScope, installId: string, signal: AbortSignal,
    show: (snapshot: FollowHarnessInstallResponse) => void): Promise<void> {
  const both = AbortSignal.any([scope.signal, signal]);
  for (let delay = 500; !both.aborted; delay = Math.min(delay * 2, 8000)) {
    try {
      for await (const snapshot of scope.clients.harnessSettings.followHarnessInstall({ installId }, { signal: both })) {
        if (both.aborted) return;
        show(snapshot);
        if (snapshot.state !== HarnessInstallState.RUNNING) return;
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
