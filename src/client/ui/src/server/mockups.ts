import { useEffect, useRef, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import { DesignRoomService } from '@lgtm/api/design_room';
import { MockupService, type DesignFile, type DesignFlow, type MockupFrame, type MockupState } from '@lgtm/api/mockups';
import { t } from '../texts';
import { actionOptions, actionReplayWindow, requestKey } from './agent-actions';
import { relayDrawing } from './design-room';
import { offers } from './api';
import { displayAnswers, relayFrame } from './display';
import { captureSession, expireSession, reason, type SessionScope } from './sync';

export const mockupsOffered = (): boolean => offers(MockupService.typeName);

export type MockupPlace = { projectId: string; repositoryId?: never } | { repositoryId: string; projectId?: never };

type RecordWatch<T> = (scope: SessionScope, id: string, signal: AbortSignal) => AsyncIterable<T | null>;
type WatchState<T> = {
  id: string; scope: SessionScope; watch: RecordWatch<T>; attempt: number;
  value?: T | null; error?: string; frameVersion?: number;
};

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

function useRecord<T>(id: string, enabled: boolean, watch: RecordWatch<T>) {
  const scope = captureSession();
  const [state, setState] = useState<WatchState<T>>();
  const [attempt, setAttempt] = useState(0);
  const active = useRef<AbortController>(null);
  const refresh = () => {
    active.current?.abort();
    setAttempt((n) => n + 1);
  };
  useEffect(() => {
    if (!scope || !enabled) return;
    const controller = new AbortController();
    active.current = controller;
    const signal = AbortSignal.any([scope.signal, controller.signal]);
    const identity = { id, scope, watch, attempt };
    void (async () => {
      for (let delay = 500; !signal.aborted; delay = Math.min(delay * 2, 8000)) {
        try {
          let answered = false;
          for await (const value of watch(scope, id, signal)) {
            if (signal.aborted) return;
            answered = true;
            delay = 500;
            setState({ ...identity, value, frameVersion: attempt });
          }
          if (!answered && !signal.aborted) throw new Error(t('server.sync.reason.the_server_did_not_answer'));
        } catch (e) {
          if (signal.aborted || expireSession(scope, e)) return;
          const { code, cause, rawMessage } = ConnectError.from(e);
          const offline = code === Code.Unavailable || code === Code.DeadlineExceeded ||
            (code === Code.Unknown && (cause instanceof TypeError || /^network error$/i.test(rawMessage)));
          setState((old) => {
            const previous = old?.id === id && old.scope === scope && old.watch === watch ? old : undefined;
            // The editor and the header already report a lost connection.
            const quiet = offline && previous?.value != null && watch === watchDesignWithFonts;
            return { ...previous, ...identity, error: quiet ? undefined : reason(e) };
          });
        }
        await retryAfter(signal, delay);
      }
    })();
    return () => controller.abort();
  }, [id, scope, enabled, watch, attempt]);
  const current = enabled && state?.id === id && state.scope === scope && state.watch === watch ? state : undefined;
  return {
    value: current?.value,
    error: current?.attempt === attempt ? current.error : undefined,
    pending: enabled && !!scope && current?.attempt !== attempt,
    frameVersion: current?.frameVersion ?? 0,
    refresh,
  };
}

const projectPlace = (projectId: string): MockupPlace => ({ projectId });
const repositoryPlace = (repositoryId: string): MockupPlace => ({ repositoryId });

const mockWatch = (place: (id: string) => MockupPlace): RecordWatch<MockupState> =>
  async function* (scope, id, signal) {
    let initialized = false;
    for await (const { change } of scope.clients.mockups.watchMockups(place(id), { signal })) {
      if (change.case === 'all') { initialized = true; yield change.value.states[0] ?? null; }
      else if (initialized && change.case === 'saved') yield change.value;
      else if (initialized && change.case === 'removedId') yield null;
    }
  };
const watchProjectMocks = mockWatch(projectPlace);
const watchRepositoryMocks = mockWatch(repositoryPlace);

const watchFile = (inspectFonts: boolean): RecordWatch<DesignFile> => async function* (scope, repositoryId, signal) {
  let initialized = false;
  for await (const { change } of scope.clients.mockups.watchDesignFile({ repositoryId, inspectFonts }, { signal })) {
    if (change.case === 'all') { initialized = true; yield change.value.files[0] ?? null; }
    else if (initialized && change.case === 'saved') yield change.value;
    else if (initialized && change.case === 'removedId') yield null;
  }
};

export const useMockups = (place: MockupPlace, enabled: boolean) =>
  useRecord<MockupState>(place.repositoryId ?? place.projectId, enabled, place.repositoryId ? watchRepositoryMocks : watchProjectMocks);
const watchDesignRecord = watchFile(false);
const watchDesignWithFonts = watchFile(true);
export const useDesignFile = (repositoryId: string, enabled = true, inspectFonts = false) =>
  useRecord(repositoryId, enabled, inspectFonts ? watchDesignWithFonts : watchDesignRecord);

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
export const createDesignFile = (repositoryId: string, importExisting = false) =>
  change(['createDesignFile', repositoryId, importExisting], (s, o) => s.clients.mockups.createDesignFile({ repositoryId, importExisting }, o));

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

export type MockPage = { screenId: string; rev?: number; state?: string } | { componentId: string };

async function releaseFrame(scope: SessionScope, id: string) {
  if (scope.signal.aborted) return;
  try { await scope.clients.mockups.releaseMockFrame({ id }, { signal: scope.signal, timeoutMs: 6000 }); }
  catch { /* The address also expires on the server. */ }
}

type MountedEditor = { place: MockupPlace; signal?: AbortSignal; onDisconnected?: () => void };

// A mounted editor needs its original file URL for saves. Never replace it
// during renewal, even after a disconnect, so the owner can recover edits.
async function renewEditor(scope: SessionScope, editor: MountedEditor, initial: MockupFrame, signal: AbortSignal) {
  const interval = 5 * 60_000;
  const expiry = (frame: MockupFrame) => frame.expiresAt ? timestampMs(frame.expiresAt) : Date.now() + 10 * 60_000;
  let deadline = expiry(initial);
  let delay = interval;
  while (!signal.aborted) {
    await retryAfter(signal, Math.min(delay, deadline - Date.now()));
    if (signal.aborted || !scope.isCurrent()) return;
    const remaining = deadline - Date.now();
    if (remaining <= 0) break;
    try {
      const { frame } = await scope.clients.mockups.openDesignEditor(
        { ...editor.place, renewFrameId: initial.id }, { signal, timeoutMs: Math.min(30_000, remaining) });
      if (frame?.id !== initial.id) {
        if (frame?.id) void releaseFrame(scope, frame.id);
        break;
      }
      deadline = expiry(frame);
      delay = interval;
    } catch (e) {
      if (signal.aborted || expireSession(scope, e)) return;
      const code = ConnectError.from(e).code;
      if (Date.now() >= deadline || (code !== Code.Unavailable && code !== Code.DeadlineExceeded && code !== Code.Unknown)) break;
      delay = 30_000;
    }
  }
  if (!signal.aborted && scope.isCurrent()) editor.onDisconnected?.();
}

/**
 * Opens a frame and returns its address. A recorded page is at a path of the server and shows in a
 * sandbox without an origin. The server's address is the one that the calls use, so the browser
 * reaches it. The design editor keeps its own origin, which must differ from the website's.
 */
async function openFrame(scope: SessionScope, call: (options: CallOptions) => Promise<{ frame?: MockupFrame }>, editor?: MountedEditor) {
  let frame: MockupFrame | undefined;
  const renewal = editor && new AbortController();
  const release = async () => {
    renewal?.abort();
    if (frame?.id) await releaseFrame(scope, frame.id);
  };
  try {
    ({ frame } = await call({ signal: scope.signal, timeoutMs: 30_000 }));
    scope.signal.throwIfAborted();
    let url: URL | undefined;
    const ownPath = !editor && !!frame?.url.startsWith('/frames/');
    try { if (frame?.url) url = new URL(ownPath ? scope.url.replace(/\/+$/, '') + frame.url : frame.url, scope.url); } catch { /* The reply has an invalid URL. */ }
    if (!frame?.id || !url || (url.protocol !== 'http:' && url.protocol !== 'https:') ||
        !ownPath && (url.origin === location.origin || url.origin === new URL(scope.url).origin) || url.username || url.password) {
      throw new ConnectError(t('mocks.server.frame_unavailable'), Code.FailedPrecondition);
    }
    if (editor && renewal) {
      const signal = AbortSignal.any([scope.signal, renewal.signal, ...(editor.signal ? [editor.signal] : [])]);
      signal.throwIfAborted();
      const address = window.studioFrames
        ? await relayFrame(frame.relayPath ?? '', signal, url)
        : await displayAnswers(url.href, signal) && url.href;
      signal.throwIfAborted();
      if (!address) throw new ConnectError(t('mocks.server.frame_unavailable'), Code.Unavailable);
      void renewEditor(scope, editor, frame, signal);
      const editorURL = new URL(address);
      const file = editorURL.searchParams.get('file');
      if (offers(DesignRoomService.typeName) && file && /\.fig$/i.test(new URL(file, editorURL).pathname)) {
        editorURL.searchParams.set('lgtm_room', location.origin);
      }
      return { url: editorURL.href, release };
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

export function openDesignEditor(place: MockupPlace, onDisconnected?: () => void, signal?: AbortSignal) {
  const scope = session();
  return openFrame(scope, (options) => scope.clients.mockups.openDesignEditor(place, options), { place, onDisconnected, signal });
}

export function openDesignFlowFrame(repositoryId: string, commit: string, flow: Pick<DesignFlow, 'screen' | 'state' | 'path'>) {
  const scope = session();
  return openFrame(scope, (options) => scope.clients.mockups.openDesignFlowFrame({ repositoryId, commit, ...flow }, options));
}

// The frame signals readiness once its listener is installed. Never transfer
// a port to another window on the display host or a navigated frame.
export function bridgeDesignRoom(frame: HTMLIFrameElement, place: MockupPlace, url: string) {
  const address = new URL(url);
  const scope = captureSession();
  if (!scope || address.searchParams.get('lgtm_room') !== location.origin) return;
  const controller = new AbortController();
  const signal = AbortSignal.any([controller.signal, scope.signal]);
  function ready(event: MessageEvent) {
    const target = frame.contentWindow;
    if (!scope || !target || event.source !== target || event.origin !== address.origin || event.data !== 'lgtm-design-ready') return;
    removeEventListener('message', ready);
    const { port1, port2 } = new MessageChannel();
    target.postMessage('lgtm-design-port', address.origin, [port2]);
    void relayDrawing(scope.clients.designRooms, place, port1, signal, e => expireSession(scope, e))
      .finally(() => port1.close());
  }
  addEventListener('message', ready, { signal });
  return () => controller.abort();
}
