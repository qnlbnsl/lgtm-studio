import { useEffect, useRef, useState } from 'preact/hooks';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import { MockupService, type DesignFile, type DesignFlow, type MockupState } from '@lgtm/api/mockups';
import type { MapFrame } from '@lgtm/api/map';
import { t } from '../texts';
import { actionOptions, actionReplayWindow, requestKey } from './agent-actions';
import { offers } from './api';
import { captureSession, expireSession, reason, type SessionScope } from './sync';

export const mockupsOffered = (): boolean => offers(MockupService.typeName);

export type MockupPlace = { projectId: string; repositoryId?: never } | { repositoryId: string; projectId?: never };

type RecordWatch<T> = (scope: SessionScope, id: string, signal: AbortSignal) => AsyncIterable<T | null>;
type WatchState<T> = { value?: T | null; error?: string };

function retryAfter(signal: AbortSignal, delay: number): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) { done(); return; }
    const timer = setTimeout(finish, delay);
    signal.addEventListener('abort', finish, { once: true });
    function finish() {
      clearTimeout(timer);
      signal.removeEventListener('abort', finish);
      done();
    }
  });
}

function useRecord<T>(id: string, enabled: boolean, watch: RecordWatch<T>): WatchState<T> {
  const scope = captureSession();
  const [state, setState] = useState<WatchState<T> & { id: string; scope: SessionScope }>();
  useEffect(() => {
    if (!scope || !enabled) return;
    const controller = new AbortController();
    const signal = AbortSignal.any([scope.signal, controller.signal]);
    void (async () => {
      for (let delay = 500; !signal.aborted; delay = Math.min(delay * 2, 8000)) {
        try {
          for await (const value of watch(scope, id, signal)) {
            if (signal.aborted) return;
            delay = 500;
            setState({ id, scope, value });
          }
        } catch (e) {
          if (signal.aborted || expireSession(scope, e)) return;
          setState((old) => ({ ...(old?.id === id && old.scope === scope ? old : {}), id, scope, error: reason(e) }));
        }
        await retryAfter(signal, delay);
      }
    })();
    return () => controller.abort();
  }, [id, scope, enabled, watch]);
  return enabled && state?.id === id && state.scope === scope ? state : {};
}

const projectPlace = (projectId: string): MockupPlace => ({ projectId });
const repositoryPlace = (repositoryId: string): MockupPlace => ({ repositoryId });

const mockWatch = (place: (id: string) => MockupPlace): RecordWatch<MockupState> =>
  async function* (scope, id, signal) {
    for await (const { change } of scope.clients.mockups.watchMockups(place(id), { signal })) {
      if (change.case === 'all') yield change.value.states[0] ?? null;
      if (change.case === 'saved') yield change.value;
      if (change.case === 'removedId') yield null;
    }
  };
const watchProjectMocks = mockWatch(projectPlace);
const watchRepositoryMocks = mockWatch(repositoryPlace);

const watchFile: RecordWatch<DesignFile> = async function* (scope, repositoryId, signal) {
  for await (const { change } of scope.clients.mockups.watchDesignFile({ repositoryId }, { signal })) {
    if (change.case === 'all') yield change.value.files[0] ?? null;
    if (change.case === 'saved') yield change.value;
    if (change.case === 'removedId') yield null;
  }
};

export const useMockups = (place: MockupPlace, enabled: boolean) =>
  useRecord<MockupState>(place.repositoryId ?? place.projectId, enabled, place.repositoryId ? watchRepositoryMocks : watchProjectMocks);
export const useDesignFile = (repositoryId: string) => useRecord(repositoryId, true, watchFile);

type Receipt = { key: string; at: number };
const intents = new WeakMap<SessionScope, Map<string, Receipt>>();

function session(): SessionScope {
  const scope = captureSession();
  if (!scope) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Unauthenticated);
  return scope;
}

async function change(intent: unknown[], call: (scope: SessionScope, options: CallOptions) => Promise<unknown>): Promise<void> {
  const scope = session();
  const keys = intents.get(scope) ?? new Map<string, Receipt>();
  intents.set(scope, keys);
  const now = Date.now();
  for (const [id, receipt] of keys) if (now - receipt.at >= actionReplayWindow) keys.delete(id);
  const id = JSON.stringify(intent);
  const receipt = keys.get(id) ?? { key: requestKey(), at: now };
  keys.set(id, receipt);
  try {
    await call(scope, { ...actionOptions(scope, receipt.key, scope.signal), timeoutMs: 30_000 });
    keys.delete(id);
    scope.signal.throwIfAborted();
  } catch (e) {
    expireSession(scope, e);
    if (e instanceof ConnectError && e.code !== Code.Unavailable && e.code !== Code.DeadlineExceeded &&
        !(e.code === Code.Unknown && e.cause instanceof TypeError)) keys.delete(id);
    throw e;
  }
}

export const approveScreen = (projectId: string, screenId: string, rev: number) =>
  change(['approveScreen', projectId, screenId, rev], (s, o) => s.clients.mockups.approveScreen({ projectId, screenId, rev }, o));
export const approveDesign = (projectId: string, revision: number) =>
  change(['approveDesign', projectId, revision], (s, o) => s.clients.mockups.approveDesign({ projectId, revision }, o));
export const sendFeedback = (projectId: string, screenId: string | undefined, text: string) =>
  change(['feedback', projectId, screenId, text], (s, o) => s.clients.mockups.sendMockFeedback({ projectId, ...(screenId ? { screenId } : {}), text }, o));
export const markSeen = (projectId: string, changeIds: string[]) =>
  change(['markSeen', projectId, [...changeIds].sort()], (s, o) => s.clients.mockups.markMockChangesSeen({ projectId, changeIds }, o));
export const createDesignFile = (repositoryId: string) =>
  change(['createDesignFile', repositoryId], (s, o) => s.clients.mockups.createDesignFile({ repositoryId }, o));

export const feedbackFits = (text: string): boolean =>
  !!text.trim() && new TextEncoder().encode(text.trim()).length <= 4096;

/** Holds a form or button while its request is pending and keeps any refusal visible. */
export function useMockAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const pending = useRef(false);
  const run = async (action: () => Promise<void>): Promise<boolean> => {
    if (pending.current) return false;
    pending.current = true;
    setBusy(true);
    setError('');
    try { await action(); return true; }
    catch (e) { setError(reason(e)); return false; }
    finally { pending.current = false; setBusy(false); }
  };
  return { busy, error, run };
}

export type MockPage = { screenId: string; rev: number; state?: string } | { componentId: string };

async function openFrame(scope: SessionScope, call: (options: CallOptions) => Promise<{ frame?: MapFrame }>) {
  let frame: MapFrame | undefined;
  const release = async () => {
    if (!frame?.id || scope.signal.aborted) return;
    try { await scope.clients.mockups.releaseMockFrame({ id: frame.id }, { signal: scope.signal, timeoutMs: 6000 }); }
    catch { /* The address also expires on the server. */ }
  };
  try {
    ({ frame } = await call({ signal: scope.signal, timeoutMs: 30_000 }));
    scope.signal.throwIfAborted();
    let url: URL | undefined;
    try { if (frame?.url) url = new URL(frame.url, scope.url); } catch { /* The reply has an invalid URL. */ }
    if (!frame?.id || !url || (url.protocol !== 'http:' && url.protocol !== 'https:') ||
        url.origin === location.origin || url.origin === new URL(scope.url).origin || url.username || url.password) {
      throw new ConnectError(t('mocks.server.frame_unavailable'), Code.FailedPrecondition);
    }
    return { url: url.href, release };
  } catch (e) {
    expireSession(scope, e);
    void release();
    throw e;
  }
}

export function openMockFrame(place: MockupPlace, page: MockPage) {
  const scope = session();
  return openFrame(scope, (options) => scope.clients.mockups.openMockFrame({ ...place, ...page }, options));
}

export function openDesignEditor(place: MockupPlace) {
  const scope = session();
  return openFrame(scope, (options) => scope.clients.mockups.openDesignEditor(place, options));
}

export function openDesignFlowFrame(repositoryId: string, commit: string, flow: Pick<DesignFlow, 'screen' | 'state' | 'path'>) {
  const scope = session();
  return openFrame(scope, (options) => scope.clients.mockups.openDesignFlowFrame({ repositoryId, commit, ...flow }, options));
}
