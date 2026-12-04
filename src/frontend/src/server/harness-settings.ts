import { useEffect, useState } from 'preact/hooks';
import { clone, type MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import {
  HarnessInstallState, HarnessSettingsSchema, HarnessSettingsService, InteractiveSupport,
  type HarnessSettings, type ModelRow, type ModelRowSchema, type ModelTable,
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

export function useModelTable(scope: SessionScope | null, projectId?: string): ModelTable | undefined {
  const [view, setView] = useState<{ scope: SessionScope; projectId?: string; table?: ModelTable }>();
  const enabled = harnessSettingsOffered();
  useEffect(() => {
    if (!scope || !enabled) return;
    const feed = { controller: new AbortController() };
    void followWatch(scope, feed, (signal) => scope.clients.harnessSettings.watchModels({ projectId }, { signal }), (_, { change }) => {
      if (change.case === 'all') setView({ scope, projectId, table: change.value.tables[0] });
      else if (change.case === 'saved') setView({ scope, projectId, table: change.value });
      else if (change.case === 'removedId') setView({ scope, projectId });
    });
    return () => feed.controller.abort();
  }, [enabled, projectId, scope]);
  return enabled && view?.scope === scope && view.projectId === projectId ? view.table : undefined;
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

export const saveModelRow = (scope: SessionScope, projectId: string | undefined, baseRevision: bigint, row: MessageInitShape<typeof ModelRowSchema>) =>
  mutate(scope, ['save', projectId, String(baseRevision), row], (options) =>
    scope.clients.harnessSettings.saveModelRow({ projectId, baseRevision, row }, options));

export async function decideModelRow(scope: SessionScope, projectId: string, { harness, role, complexity }: ModelRow, approve: boolean): Promise<void> {
  const body = { projectId, harness, role, complexity };
  await mutate(scope, ['decide', body, approve], async (options) => {
    if (approve) await scope.clients.harnessSettings.approveModelRow(body, options);
    else await scope.clients.harnessSettings.refuseModelRow(body, options);
  });
}

export const installHarness = (scope: SessionScope, clientId: string, harness: string) =>
  mutate(scope, ['install', clientId, harness], (options) => scope.clients.harnessSettings.installHarness({ clientId, harness }, options));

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

export async function readOwnSettings(scope: SessionScope, clientId: string, harness: string, signal: AbortSignal) {
  try {
    return await scope.clients.harnessSettings.readOwnSettings({ clientId, harness }, { signal: AbortSignal.any([scope.signal, signal]) });
  } catch (error) {
    if (!signal.aborted) expireSession(scope, error);
    throw error;
  }
}
